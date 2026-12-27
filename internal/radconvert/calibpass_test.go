package radconvert

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/tmac1973/llama-toolchest/internal/containerapi"
	"github.com/tmac1973/llama-toolchest/internal/monitor"
)

// calibJob is gpuJob with a recipe that reads calibration data, and with the
// calibration.
func (g *runnerRig) calibJob() Job {
	job := g.gpuJob()
	job.RunCalibration, job.RecipeText = true, calibRecipe
	return job
}

func hasEnv(spec containerapi.CreateSpec, want string) bool { return slices.Contains(spec.Env, want) }

// The first pass starts twice: once to count the tokens of the corpus, and
// once to record exactly that many. Later passes know the number.
func TestCalibrationTellsRadianceTheTokensOfTheCorpus(t *testing.T) {
	g := newRunnerRig(t)
	counted := false
	g.setOnStart(func(spec containerapi.CreateSpec) (bool, int, []string) {
		if strings.HasSuffix(spec.Name, "-cal0") && !counted {
			counted = true
			// Radiance goes on with the model until it is stopped.
			return false, 0, []string{"I calib: 32 documents, 1218 tokens from /c/corpus.jsonl"}
		}
		return g.writeResults(spec)
	})
	g.Start()
	job := g.calibJob()
	job.CalibLayersOverride = "0:1,1:2"
	done := g.waitFor(g.enqueue(job).ID, JobStatusCompleted)

	specs, names := g.specs()
	if !slices.Equal(names, []string{"cal0", "cal0", "cal1", ""}) {
		t.Fatalf("containers = %q", names)
	}
	dir := "RADIANCE_CALIB_DIR=" + CalibDir(g.dataDir, done.CalibrationID)
	for i, layers := range []string{"0:1", "0:1", "1:2"} {
		first := strings.Split(layers, ":")[0]
		for _, want := range []string{
			dir, "RADIANCE_CALIB_LAYERS=" + first + "-" + first, "RADIANCE_SPARK_CALIB_LAYERS=" + layers,
			"RADIANCE_G3_CALIB_LAYERS=" + layers, "RADIANCE_G4_CALIB_LAYERS=" + layers,
		} {
			if !hasEnv(specs[i], want) {
				t.Errorf("container %d has no %s: %q", i, want, specs[i].Env)
			}
		}
		if got := hasEnv(specs[i], "RADIANCE_CALIB_TOKENS=1218"); got != (i > 0) {
			t.Errorf("container %d: has the number of tokens = %v", i, got)
		}
	}
	if rec, err := g.store.Calibration(done.CalibrationID); err != nil || rec.CorpusTokens != 1218 {
		t.Errorf("record = %+v, %v; want the number of tokens", rec, err)
	}
	if st := stage(t, done, StageCalibrate); !strings.Contains(st.Message, "The corpus is small: 1218 tokens") {
		t.Errorf("stage = %+v; want a warning about the corpus", st)
	}
	calib := CalibDir(g.dataDir, done.CalibrationID)
	for _, name := range []string{"CALIB", "EXPCALIB", "MTP_CALIB"} {
		if !hasEnv(specs[3], name+"="+calib) {
			t.Errorf("rad-convert has no %s: %q", name, specs[3].Env)
		}
	}
}

func TestFewTokens(t *testing.T) {
	// A calibration of an older toolchest has no number.
	for tokens, want := range map[int64]bool{0: false, 1218: true, enoughCorpusTokens: false} {
		if got := (CalibrationRecord{CorpusTokens: tokens}).FewTokens(); got != want {
			t.Errorf("%d tokens: few = %v", tokens, got)
		}
	}
}

// A model is better on the text that it was calibrated with, so the result
// says when it was measured on that text.
func TestKLDSaysWhenItUsesTheCalibrationText(t *testing.T) {
	for _, tt := range []struct {
		name, kldCorpus, reportCorpus string
		calibrate, want               bool
	}{
		{"same corpus", GeneralCorpusID, "/data/corpora/general.jsonl", true, true},
		{"a report without a corpus", GeneralCorpusID, "", true, true},
		{"the default score text", "", "/data/corpora/score.jsonl", true, false},
		{"the default score text and a report without a corpus", "", "", true, false},
		{"a reference of another corpus", GeneralCorpusID, "/data/corpora/corp-1.jsonl", true, false},
		{"no calibration", GeneralCorpusID, "/data/corpora/general.jsonl", false, false},
	} {
		t.Run(tt.name, func(t *testing.T) {
			g := newRunnerRig(t)
			g.setOnStart(func(spec containerapi.CreateSpec) (bool, int, []string) {
				handled, code, lines := g.writeResults(spec)
				if strings.HasSuffix(spec.Name, "-kldref") {
					for _, m := range spec.Mounts {
						if !m.ReadOnly {
							writeFile(t, filepath.Join(m.Target, "kld.json"), fmt.Sprintf(`{"corpus":%q,"all":{"positions":9,"top1_agreement":0.9,"kld":{"mean":0.01}}}`, tt.reportCorpus))
						}
					}
				}
				return handled, code, lines
			})
			g.Start()
			job := g.calibJob()
			job.RunKLD, job.RunCalibration, job.KLDCorpusID = true, tt.calibrate, tt.kldCorpus
			done := g.waitFor(g.enqueue(job).ID, JobStatusCompleted)
			if done.KLD == nil || done.KLD.CalibrationText != tt.want {
				t.Fatalf("KLD = %+v, want calibration text = %v", done.KLD, tt.want)
			}
			card, err := os.ReadFile(filepath.Join(OutputDir(g.modelsDir, "demo"), "README.md"))
			if got := strings.Contains(string(card), "Measured on the text that the model was calibrated with"); err != nil || got != tt.want {
				t.Errorf("the model card says so = %v, %v", got, err)
			}
		})
	}
}

// corpusOf returns the ID of the corpus in the config of a pass, and whether
// the pass records calibration data and a KLD reference.
func corpusOf(t *testing.T, spec containerapi.CreateSpec) (id string, calibrates, recordsKLD bool) {
	t.Helper()
	raw, err := os.ReadFile(spec.Cmd[1])
	if err != nil {
		t.Fatal(err)
	}
	m := regexp.MustCompile(`(?:calib|kld)-corpus: .*/(.+)\.jsonl`).FindStringSubmatch(string(raw))
	if m == nil {
		t.Fatalf("no corpus in %s", raw)
	}
	return m[1], strings.Contains(string(raw), "calib-dir:"), strings.Contains(string(raw), "kld-record:")
}

// Radiance runs one corpus per pass, so the KLD reference has a pass of its
// own unless it uses the corpus of the calibration.
func TestKLDReferenceOnItsOwnText(t *testing.T) {
	type pass struct {
		name, corpus      string
		calibrates, kldRe bool
	}
	for _, tt := range []struct {
		name, corpus, kldCorpus string
		want                    []pass
		wantKLD                 string
	}{
		{"the defaults", "", "", []pass{{"cal0", GeneralCorpusID, true, false}, {"kldrec", ScoreCorpusID, false, true}}, ScoreCorpusID},
		{"one corpus for both", StarterCorpusID, StarterCorpusID, []pass{{"cal0", StarterCorpusID, true, true}}, StarterCorpusID},
	} {
		t.Run(tt.name, func(t *testing.T) {
			g := newRunnerRig(t)
			g.Start()
			job := g.calibJob()
			job.RunKLD, job.CorpusID, job.KLDCorpusID = true, tt.corpus, tt.kldCorpus
			done := g.waitFor(g.enqueue(job).ID, JobStatusCompleted)
			specs, names := g.specs()
			var got []pass
			for i, name := range names {
				if name == "" || name == "kldref" {
					continue
				}
				p := pass{name: name}
				p.corpus, p.calibrates, p.kldRe = corpusOf(t, specs[i])
				got = append(got, p)
			}
			if !slices.Equal(got, tt.want) {
				t.Errorf("passes = %+v, want %+v", got, tt.want)
			}
			rec, err := g.store.Calibration(done.CalibrationID)
			if err != nil || !rec.Complete || !rec.HasKLDRef || rec.CorpusID != tt.want[0].corpus || rec.KLDCorpusID != tt.wantKLD {
				t.Errorf("record = %+v, %v", rec, err)
			}
			for _, name := range []string{StageCalibrate, StageKLDRecord, StageKLDRef} {
				if st := stage(t, done, name); st.Status != StageCompleted {
					t.Errorf("stage = %+v", st)
				}
			}
		})
	}
}

// When the pass of the KLD reference fails, a resumed job keeps the
// calibration.
func TestResumeAfterTheKLDReferenceFailed(t *testing.T) {
	g := newRunnerRig(t)
	g.setOnStart(func(spec containerapi.CreateSpec) (bool, int, []string) {
		if strings.HasSuffix(spec.Name, "-kldrec") {
			return true, 1, []string{"E kld: no"}
		}
		return g.writeResults(spec)
	})
	g.Start()
	job := g.calibJob()
	job.RunKLD = true
	id := g.enqueue(job).ID
	failed := g.waitFor(id, JobStatusFailed)
	if cal, kld := stage(t, failed, StageCalibrate), stage(t, failed, StageKLDRecord); cal.Status != StageCompleted || kld.Status != StageFailed {
		t.Errorf("stages = %+v, %+v", cal, kld)
	}
	g.waitIdle()
	g.specs()
	g.setOnStart(g.writeResults)
	if _, err := g.Resume(id); err != nil {
		t.Fatal(err)
	}
	g.waitFor(id, JobStatusCompleted)
	if _, names := g.specs(); !slices.Equal(names, []string{"kldrec", "", "kldref"}) {
		t.Errorf("containers = %q", names)
	}
}

// Jobs and calibrations of an older toolchest have one corpus for both, and
// no ID means the starter corpus.
func TestOldJobsKeepTheirCorpus(t *testing.T) {
	for _, tt := range []struct {
		job  Job
		rec  CalibrationRecord
		want string
	}{
		{Job{}, CalibrationRecord{}, StarterCorpusID},
		{Job{CorpusID: "corpus-1"}, CalibrationRecord{CorpusID: "corpus-1"}, "corpus-1"},
		{Job{CorpusID: GeneralCorpusID, KLDCorpusID: ScoreCorpusID}, CalibrationRecord{CorpusID: GeneralCorpusID, KLDCorpusID: ScoreCorpusID}, ScoreCorpusID},
	} {
		if got := tt.job.kldCorpus(); got != tt.want {
			t.Errorf("job %+v scores on %q, want %q", tt.job, got, tt.want)
		}
		if got := tt.rec.kldCorpus(); got != tt.want {
			t.Errorf("record %+v has a reference on %q, want %q", tt.rec, got, tt.want)
		}
	}

	// A saved reference is used as it is, and the job says what text it has.
	g := newRunnerRig(t)
	rec := CalibrationRecord{
		ID: "cal-old", Complete: true, LayersCompleted: []LayerRange{{0, 2}}, HasKLDRef: true,
		DirPath: CalibDir(g.dataDir, "cal-old"), KLDRefDir: KLDDir(g.dataDir, "cal-old-ref"),
	}
	writeFile(t, gramPath(rec.DirPath, "blk.0.attn_q"), "HESSIAN")
	writeFile(t, filepath.Join(rec.KLDRefDir, "kld.json"), "{}")
	if err := g.store.UpsertCalibration(rec); err != nil {
		t.Fatal(err)
	}
	g.Start()
	job := g.job()
	job.RecipeText, job.CalibrationID, job.RunKLD, job.GPUs = calibRecipe, rec.ID, true, []int{0}
	done := g.waitFor(g.enqueue(job).ID, JobStatusCompleted)
	if _, names := g.specs(); !slices.Equal(names, []string{"", "kldref"}) {
		t.Errorf("containers = %q", names)
	}
	starter, _, _ := builtinCorpus(StarterCorpusID)
	if st := stage(t, done, StageKLDRecord); !strings.Contains(st.Message, starter) {
		t.Errorf("stage = %+v, want the name %q", st, starter)
	}
}

func TestCalibrationWithoutDataFailsTheJob(t *testing.T) {
	g := newRunnerRig(t)
	g.setOnStart(func(spec containerapi.CreateSpec) (bool, int, []string) {
		if strings.HasSuffix(spec.Name, "-cal0") {
			return true, 0, []string{"recorded"}
		}
		return g.writeResults(spec)
	})
	g.Start()
	id := g.enqueue(g.calibJob()).ID
	got := g.waitFor(id, JobStatusFailed)
	if st := stage(t, got, StageCalibrate); st.Status != StageFailed || !strings.Contains(st.Message, `cannot calibrate the model type "gemma4"`) {
		t.Errorf("stage = %+v", st)
	}
	if rec, err := g.store.Calibration(got.CalibrationID); err != nil || rec.Complete {
		t.Errorf("record = %+v, %v; want one that is not complete", rec, err)
	}

	// The way out that the error names.
	g.waitIdle()
	g.specs()
	strip := true
	if _, err := g.UpdateJobForResume(id, JobPatch{StripCalib: &strip}); err != nil {
		t.Fatal(err)
	}
	if _, err := g.Resume(id); err != nil {
		t.Fatal(err)
	}
	got = g.waitFor(id, JobStatusCompleted)
	if st := stage(t, got, StageCalibrate); st.Status != StageSkipped {
		t.Errorf("stage = %+v, want skipped", st)
	}
	if _, names := g.specs(); !slices.Equal(names, []string{""}) {
		t.Errorf("containers = %q", names)
	}
}

// Without calibration data, $CALIB has no value and rad-convert refuses the
// recipe.
func TestJobWithoutCalibrationLeavesTheOptionsOut(t *testing.T) {
	g := newRunnerRig(t)
	g.Start()
	job := g.job()
	job.RecipeText, job.RecipeName = calibRecipe, "a.recipe"
	done := g.waitFor(g.enqueue(job).ID, JobStatusCompleted)
	if !done.StripCalib || !strings.Contains(g.jobLog(done.ID), "has no calibration data") {
		t.Errorf("strip = %v, log = %s", done.StripCalib, g.jobLog(done.ID))
	}
	out := OutputDir(g.modelsDir, "demo")
	for _, path := range []string{filepath.Join(RecipesDir(g.dataDir), done.ID+".recipe"), filepath.Join(out, "demo-w4.recipe")} {
		raw, err := os.ReadFile(path)
		if err != nil || recipeReadsCalibration(string(raw)) {
			t.Errorf("%s = %q, %v; want no calib= option", path, raw, err)
		}
	}
	if card, err := os.ReadFile(filepath.Join(out, "README.md")); err != nil || !strings.Contains(string(card), "uncalibrated") {
		t.Errorf("model card = %s, %v", card, err)
	}
}

func TestWeightsWithoutCalibrationAreCounted(t *testing.T) {
	g := newRunnerRig(t)
	g.setOnStart(func(spec containerapi.CreateSpec) (bool, int, []string) {
		handled, code, lines := g.writeResults(spec)
		if slices.Contains(spec.Cmd, "-o") {
			for i := range 3 {
				lines = append(lines, fmt.Sprintf("W libquant: no calibration for 'blk.%d.ffn_down' in /c (looked for ...); it rounds it to nearest", i))
			}
		}
		return handled, code, lines
	})
	g.Start()
	done := g.waitFor(g.enqueue(g.calibJob()).ID, JobStatusCompleted)
	if st := stage(t, done, StageConvert); !strings.HasPrefix(st.Message, "3 weight(s) had no calibration data") {
		t.Errorf("stage = %+v", st)
	}
}

// A saved calibration of toolchest 2.79 has files that rad-convert cannot
// read, or none at all.
func TestOldSavedCalibrations(t *testing.T) {
	g := newRunnerRig(t)
	record := func(id string) CalibrationRecord {
		return CalibrationRecord{ID: id, Complete: true, LayersCompleted: []LayerRange{{0, 2}}, DirPath: CalibDir(g.dataDir, id)}
	}
	for _, id := range []string{"cal-old", "cal-empty"} {
		if err := g.store.UpsertCalibration(record(id)); err != nil {
			t.Fatal(err)
		}
	}
	old := filepath.Join(CalibDir(g.dataDir, "cal-old"), "model.layers.0.input.safetensors")
	writeFile(t, old, string(hessianBytes(t, 4, map[string]string{"k": "4", "rows": "9", "linears": "model.layers.0.self_attn.q_proj"})))
	g.store = LoadStore(g.dataDir)
	g.newRunner(g.eng, nil)
	g.Start()

	if rec, err := g.store.Calibration("cal-empty"); err != nil || rec.Complete || len(rec.LayersCompleted) != 0 {
		t.Errorf("a calibration without files = %+v, %v; want one that is not complete", rec, err)
	}
	job := g.job()
	job.RecipeText, job.CalibrationID = calibRecipe, "cal-old"
	g.waitFor(g.enqueue(job).ID, JobStatusCompleted)
	if exists(old) || !exists(gramPath(filepath.Dir(old), "blk.0.attn_q")) {
		t.Error("the old files were not prepared for rad-convert")
	}
}

func TestPassesUseAsFewGPUsAsTheModelNeeds(t *testing.T) {
	gpus := []monitor.GPUInfo{{Index: 0, VRAMTotalMiB: 32768}, {Index: 1, VRAMTotalMiB: 32768}, {Index: 3, VRAMTotalMiB: 32768}, {Index: 4, VRAMTotalMiB: 16384}}
	for _, tt := range []struct {
		gib  int64
		use  []int
		want int
	}{
		{4, []int{0, 1}, 1}, {4, []int{0}, 1}, {40, []int{0, 1}, 2}, {40, []int{0}, 1},
		{40, []int{0, 1, 3}, 2}, {90, []int{0, 1, 3, 4}, 4},
		// The small GPU sets the limit.
		{40, []int{0, 4, 1, 3}, 4},
	} {
		if got := enoughGPUs(tt.use, gpus, tt.gib<<30); got != tt.want {
			t.Errorf("%d GiB on %v: %d GPUs, want %d", tt.gib, tt.use, got, tt.want)
		}
	}
	// Without readings, the choice of the user stays.
	if got := enoughGPUs([]int{0, 1}, nil, 4<<30); got != 2 {
		t.Errorf("without readings: %d GPUs, want 2", got)
	}
}

func TestPassThatDoesNotFitGetsMoreGPUs(t *testing.T) {
	for reason, want := range map[string][]string{
		"E model DID NOT FIT: 3 GiB short": {"cal0:0", "cal0:0,1", ":0,1"},
		"E the corpus is not JSON":         {"cal0:0"},
	} {
		g := newRunnerRig(t)
		g.gpus = []monitor.GPUInfo{{Index: 0, VRAMTotalMiB: 32768}, {Index: 1, VRAMTotalMiB: 32768}}
		g.setOnStart(func(spec containerapi.CreateSpec) (bool, int, []string) {
			if strings.HasSuffix(spec.Name, "-cal0") && !strings.Contains(strings.Join(spec.Env, " "), "ROCR_VISIBLE_DEVICES=0,1") {
				return true, 1, []string{reason}
			}
			return g.writeResults(spec)
		})
		g.Start()
		status := JobStatusCompleted
		if len(want) == 1 {
			status = JobStatusFailed
		}
		g.waitFor(g.enqueue(g.calibJob()).ID, status)
		var got []string
		specs, names := g.specs()
		for i, spec := range specs {
			for _, e := range spec.Env {
				if devs, ok := strings.CutPrefix(e, "ROCR_VISIBLE_DEVICES="); ok {
					got = append(got, names[i]+":"+devs)
				}
			}
		}
		if !slices.Equal(got, want) {
			t.Errorf("%s: containers and GPUs = %q, want %q", reason, got, want)
		}
	}
}

func TestCalibrationInGPUMemoryIsSplit(t *testing.T) {
	g := newRunnerRig(t)
	gpus := []monitor.GPUInfo{{Index: 0, VRAMTotalMiB: 32768}}
	job := Job{GPUs: []int{0}, Target: TargetSpec{HostRAMBudgetMiB: 1 << 20}}
	ranges := func(modelType string) int {
		dir := g.checkpoint("m-"+modelType, `{"model_type":"`+modelType+`","num_hidden_layers":60,"hidden_size":4096,"intermediate_size":16384}`)
		var rec CalibrationRecord
		out, err := calibrationChunks(job, gpus, dir, 10<<30, &rec)
		if err != nil || out[0].Start != 0 || out[len(out)-1].End != 60 {
			t.Fatalf("%s: %v, %v", modelType, out, err)
		}
		return len(out)
	}
	// About 1.2 GiB for each layer, and 16 GiB to use.
	if got := ranges("spark2_5"); got != 5 {
		t.Errorf("spark2_5: %d passes, want 5", got)
	}
	// The host has the memory for all layers of this one.
	if got := ranges("qwen3_5"); got != 1 {
		t.Errorf("qwen3_5: %d passes, want 1", got)
	}
}

func TestDirSizeCountsLinkedFilesOnce(t *testing.T) {
	dir := t.TempDir()
	writeFile(t, filepath.Join(dir, "a"), "12345")
	if err := linkFile(filepath.Join(dir, "a"), filepath.Join(dir, "b")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("a", filepath.Join(dir, "c")); err != nil {
		t.Fatal(err)
	}
	if got := DirSize(dir); got != 5 {
		t.Errorf("size = %d, want 5", got)
	}
}
