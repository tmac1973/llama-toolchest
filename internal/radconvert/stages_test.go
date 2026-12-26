package radconvert

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/tmac1973/llama-toolchest/internal/containerapi"
)

// jobLog is the text of a job's log.
func (g *runnerRig) jobLog(id string) string {
	return strings.Join(g.RecentLogs(id), "\n")
}

// failing returns an onStart that fails the container whose name ends in
// suffix, and lets the others work.
func (g *runnerRig) failing(suffix string, code int, logs ...string) func(containerapi.CreateSpec) (bool, int, []string) {
	return func(spec containerapi.CreateSpec) (bool, int, []string) {
		if strings.HasSuffix(spec.Name, spec.Labels[LabelJob]+suffix) {
			if i := slices.Index(spec.Cmd, "-o"); i >= 0 {
				writeFile(g.t, spec.Cmd[i+1], "HALF")
			}
			return true, code, logs
		}
		return g.writeResults(spec)
	}
}

func TestFailedContainerCleansUpAndRestoresGPUs(t *testing.T) {
	for _, keep := range []bool{false, true} {
		g := newRunnerRig(t)
		g.setOnStart(g.failing("", 3, "converting layer 0", "E out of memory on layer 1", "bye"))
		g.Start()
		job := g.gpuJob()
		job.KeepGPUsOnFailure = keep
		id := g.enqueue(job).ID
		got := g.waitFor(id, JobStatusFailed)
		g.waitIdle()

		if !strings.Contains(got.Error, "exited with code 3:\nE out of memory on layer 1") || strings.Contains(got.Error, "bye") {
			t.Errorf("error = %q, want the exit code and only the line with the reason", got.Error)
		}
		if st := stage(t, got, StageConvert); st.Status != StageFailed || st.Message != got.Error || st.FinishedAt.IsZero() {
			t.Errorf("stage = %+v", st)
		}
		if exists(StagingDir(g.modelsDir, id)) || g.eng.Containers() != 0 {
			t.Errorf("left: staging folder %v, %d containers", exists(StagingDir(g.modelsDir, id)), g.eng.Containers())
		}
		if active, _ := g.coord.ActiveJobGPUs(); active != "" {
			t.Error("the job still holds the GPUs")
		}
		if keep {
			if got := g.saved(id).SuspendedRadianceIDs; len(g.coord.restored) != 0 || !slices.Equal(got, []string{"main-tp4"}) {
				t.Errorf("restored = %v, on record = %v; want main-tp4 only on record", g.coord.restored, got)
			}
			if err := g.RestoreJobGPUs(context.Background(), id); err != nil {
				t.Fatal(err)
			}
		}
		if got := g.saved(id).SuspendedRadianceIDs; !slices.Equal(g.coord.restored, []string{"main-tp4"}) || len(got) != 0 {
			t.Errorf("keep %v: restored = %v, on record = %v", keep, g.coord.restored, got)
		}
	}
}

func TestInstancesStayOnRecordWhenTheirRestartFails(t *testing.T) {
	g := newRunnerRig(t)
	g.coord.releaseErr = errors.New("the image is gone")
	g.Start()
	id := g.enqueue(g.gpuJob()).ID
	// The conversion itself worked.
	g.waitFor(id, JobStatusCompleted)
	g.waitIdle()
	if got := g.saved(id).SuspendedRadianceIDs; !slices.Equal(got, []string{"main-tp4"}) {
		t.Errorf("on record = %v", got)
	}
	if log := g.jobLog(id); !strings.Contains(log, "the image is gone") || !strings.Contains(log, "Restore GPUs") {
		t.Errorf("the log hides the failure:\n%s", log)
	}
}

func TestFailedAcquireKeepsStoppedInstancesOnRecord(t *testing.T) {
	g := newRunnerRig(t)
	job := g.gpuJob()
	g.coord.acquireErr, g.coord.acquireLeft = errors.New("no memory"), []string{"other"}
	g.Start()
	id := g.enqueue(job).ID
	got := g.waitFor(id, JobStatusFailed)
	if !strings.Contains(got.Error, "no memory") || !slices.Equal(got.SuspendedRadianceIDs, []string{"other"}) {
		t.Errorf("error = %q, on record = %v; want other", got.Error, got.SuspendedRadianceIDs)
	}
	if specs, _ := g.specs(); len(specs) != 0 {
		t.Errorf("%d containers started without GPUs", len(specs))
	}

	// The next run pauses main-tp4 too, and starts both again at its end.
	g.waitIdle()
	g.coord.mu.Lock()
	g.coord.acquireErr = nil
	g.coord.mu.Unlock()
	if _, err := g.Resume(id); err != nil {
		t.Fatal(err)
	}
	g.waitFor(id, JobStatusCompleted)
	g.waitIdle()
	restored := slices.Sorted(slices.Values(g.coord.restored))
	if !slices.Equal(restored, []string{"main-tp4", "other"}) || len(g.saved(id).SuspendedRadianceIDs) != 0 {
		t.Errorf("restored = %v, on record = %v", restored, g.saved(id).SuspendedRadianceIDs)
	}
}

const ngramConfig = `{"model_type":"qwen4","num_hidden_layers":2,"hidden_size":256,"ngram_vocab_size":1000}`

func TestNGramModelIsPackedBeforeTheGPUsAreTaken(t *testing.T) {
	g := newRunnerRig(t)
	dir := g.checkpoint("org--ple", ngramConfig)
	job := g.gpuJob()
	job.Source.LocalPath, job.RunCalibration, job.RecipeText = "org--ple", true, calibRecipe

	var mu sync.Mutex
	heldAt := map[string]string{} // container name: which job had the GPUs
	g.setOnStart(func(spec containerapi.CreateSpec) (bool, int, []string) {
		mu.Lock()
		heldAt[spec.Name], _ = g.coord.ActiveJobGPUs()
		mu.Unlock()
		return g.writeResults(spec)
	})
	g.Start()
	id := g.enqueue(job).ID
	g.waitFor(id, JobStatusCompleted)

	specs, names := g.specs()
	if !slices.Equal(names, []string{"bf16ref", "cal0", ""}) {
		t.Fatalf("containers = %q", names)
	}
	ref := bf16RefContainerPath(g.modelsDir, id)
	if !slices.Contains(specs[0].Cmd, "--cpu") || !slices.Contains(specs[0].Cmd, ref) || heldAt[specs[0].Name] != "" {
		t.Errorf("packed with %q while job %q had the GPUs; want the CPU and no job", specs[0].Cmd, heldAt[specs[0].Name])
	}
	if heldAt[specs[1].Name] != id {
		t.Error("the calibration ran without the GPUs")
	}
	config, err := os.ReadFile(filepath.Join(ConfigsDir(g.dataDir, id), "cal0.yaml"))
	if err != nil || !strings.Contains(string(config), "model: "+ref) {
		t.Errorf("the calibration does not use the packed file: %s, %v", config, err)
	}
	if specs[2].Cmd[0] != dir {
		t.Errorf("rad-convert reads %s, want the checkpoint", specs[2].Cmd[0])
	}
	if exists(ref) {
		t.Error("the temporary file is still there")
	}
}

func TestFailedNGramPackTakesNoGPU(t *testing.T) {
	g := newRunnerRig(t)
	g.checkpoint("org--ple", ngramConfig)
	g.setOnStart(g.failing("-bf16ref", 1, "fatal: disk full"))
	g.Start()
	job := g.gpuJob()
	job.Source.LocalPath, job.RunCalibration, job.RecipeText = "org--ple", true, calibRecipe
	id := g.enqueue(job).ID
	got := g.waitFor(id, JobStatusFailed)
	g.waitIdle()
	if !strings.Contains(got.Error, "pack temporary BF16") || !strings.Contains(got.Error, "disk full") {
		t.Errorf("error = %q", got.Error)
	}
	if g.coord.acquireCalls != 0 || exists(bf16RefContainerPath(g.modelsDir, id)) {
		t.Errorf("%d GPU requests, half file left = %v", g.coord.acquireCalls, exists(bf16RefContainerPath(g.modelsDir, id)))
	}
}

// fakeFetcher puts a checkpoint of two layers in the rad folder.
type fakeFetcher struct {
	g     *runnerRig
	err   error
	calls []string
}

func (f *fakeFetcher) EnsureCheckpoint(_ context.Context, repo string, logf func(string)) (string, error) {
	f.calls = append(f.calls, repo)
	if f.err != nil {
		return "", f.err
	}
	logf("downloaded " + repo)
	dir := f.g.checkpoint(strings.ReplaceAll(repo, "/", "--"), `{"num_hidden_layers":2,"hidden_size":256}`)
	writeFile(f.g.t, filepath.Join(dir, "model.safetensors"), "weights")
	return dir, nil
}

func TestHuggingFaceCheckpointsAreDownloadedOnce(t *testing.T) {
	g := newRunnerRig(t)
	fetcher := &fakeFetcher{g: g, err: errors.New("hf: 503")}
	g.newRunner(g.eng, fetcher)
	g.Start()
	job := g.job()
	job.Source = SourceSpec{Kind: SourceHFRepo, Repo: "org/big"}
	job.DraftSource = &SourceSpec{Kind: SourceHFRepo, Repo: "org/draft"}
	id := g.enqueue(job).ID

	got := g.waitFor(id, JobStatusFailed)
	if st := stage(t, got, StageDownload); got.Error != "hf: 503" || st.Status != StageFailed || st.Message != "hf: 503" {
		t.Errorf("error = %q, stage = %+v", got.Error, st)
	}

	// The download works now, but the conversion does not.
	g.waitIdle()
	fetcher.err, fetcher.calls = nil, nil
	g.setOnStart(g.failing("", 1))
	if _, err := g.Resume(id); err != nil {
		t.Fatal(err)
	}
	got = g.waitFor(id, JobStatusFailed)
	if st := stage(t, got, StageDownload); st.Status != StageCompleted || st.Message != "org--big + org--draft" {
		t.Errorf("stage = %+v", st)
	}
	if got.Source.LocalPath != "org--big" || got.DraftSource.LocalPath != "org--draft" {
		t.Errorf("source = %+v, draft = %+v", got.Source, got.DraftSource)
	}
	if !strings.Contains(g.jobLog(id), "downloaded org/big") {
		t.Error("the log has no line of the download")
	}

	g.waitIdle()
	g.specs()
	g.setOnStart(g.writeResults)
	if _, err := g.Resume(id); err != nil {
		t.Fatal(err)
	}
	g.waitFor(id, JobStatusCompleted)
	if !slices.Equal(fetcher.calls, []string{"org/big", "org/draft"}) {
		t.Errorf("downloads = %v, want each one once", fetcher.calls)
	}
	specs, _ := g.specs()
	rad := filepath.Join(g.modelsDir, "rad")
	if len(specs) != 1 || specs[0].Cmd[0] != filepath.Join(rad, "org--big") || !slices.Contains(specs[0].Cmd, filepath.Join(rad, "org--draft")) {
		t.Errorf("containers = %+v", specs)
	}
}

func TestMissingLocalCheckpointFailsTheJob(t *testing.T) {
	g := newRunnerRig(t)
	g.Start()
	job := g.job()
	job.Source.LocalPath = "org--gone"
	if got := g.waitFor(g.enqueue(job).ID, JobStatusFailed); !strings.Contains(got.Error, "org--gone not found") {
		t.Errorf("error = %q", got.Error)
	}
}

func TestCalibrationLayersAreCheckedAfterTheDownload(t *testing.T) {
	g := newRunnerRig(t)
	g.newRunner(g.eng, &fakeFetcher{g: g})
	g.Start()
	job := g.gpuJob()
	job.Source = SourceSpec{Kind: SourceHFRepo, Repo: "org/small"}
	job.RunCalibration, job.CalibLayersOverride, job.RecipeText = true, "0:16", calibRecipe
	id := g.enqueue(job).ID
	got := g.waitFor(id, JobStatusFailed)
	if st := stage(t, got, StageCalibrate); st.Status != StageFailed || !strings.Contains(st.Message, "out of bounds (0..2)") {
		t.Errorf("stage = %+v", st)
	}
	if specs, _ := g.specs(); len(specs) != 0 || got.CalibrationID != "" || len(g.store.Calibrations()) != 0 {
		t.Errorf("%d containers, calibration %q; want none", len(specs), got.CalibrationID)
	}

	// The user corrects the layers. One range that is not the full model
	// must reach Radiance.
	g.waitIdle()
	layers := "0:1"
	if _, err := g.UpdateJobForResume(id, JobPatch{CalibLayersOverride: &layers}); err != nil {
		t.Fatal(err)
	}
	if _, err := g.Resume(id); err != nil {
		t.Fatal(err)
	}
	g.waitFor(id, JobStatusCompleted)
	config, err := os.ReadFile(filepath.Join(ConfigsDir(g.dataDir, id), "cal0.yaml"))
	if err != nil || !strings.Contains(string(config), `calib-layers: "0:1"`) {
		t.Errorf("config = %s, %v; want calib-layers 0:1", config, err)
	}
}

func TestDeletedCalibrationIsNotIgnored(t *testing.T) {
	g := newRunnerRig(t)
	if err := g.store.UpsertCalibration(CalibrationRecord{ID: "cal-1", Complete: true, DirPath: CalibDir(g.dataDir, "cal-1")}); err != nil {
		t.Fatal(err)
	}
	job := g.job()
	job.CalibrationID, job.RecipeText = "cal-1", calibRecipe
	id := g.enqueue(job).ID
	// This one would record a new calibration in its place.
	withKLD := g.gpuJob()
	withKLD.CalibrationID, withKLD.RunKLD, withKLD.RecipeText = "cal-1", true, calibRecipe
	kldID := g.enqueue(withKLD).ID
	if err := g.store.DeleteCalibration("cal-1"); err != nil {
		t.Fatal(err)
	}
	g.Start()
	for _, id := range []string{id, kldID} {
		if got := g.waitFor(id, JobStatusFailed); !strings.Contains(got.Error, "calibration") {
			t.Errorf("error = %q", got.Error)
		}
	}
	if specs, _ := g.specs(); len(specs) != 0 {
		t.Error("a job went on without the calibration that the user chose")
	}

	// A recipe without calibration does not need it.
	g.waitIdle()
	strip := true
	if _, err := g.UpdateJobForResume(id, JobPatch{StripCalib: &strip}); err != nil {
		t.Fatal(err)
	}
	if _, err := g.Resume(id); err != nil {
		t.Fatal(err)
	}
	g.waitFor(id, JobStatusCompleted)
}

func TestKLDWithoutCalibration(t *testing.T) {
	g := newRunnerRig(t)
	g.Start()
	job := g.gpuJob()
	job.RunKLD = true
	done := g.waitFor(g.enqueue(job).ID, JobStatusCompleted)
	specs, names := g.specs()
	if !slices.Equal(names, []string{"kldrec", "", "kldref"}) || done.KLD == nil {
		t.Fatalf("containers = %q, KLD = %+v", names, done.KLD)
	}
	if slices.ContainsFunc(specs[1].Env, func(e string) bool { return strings.HasPrefix(e, "CALIB=") }) {
		t.Errorf("rad-convert got a calibration that does not exist: %q", specs[1].Env)
	}
	if g.coord.acquireCalls != 1 {
		t.Errorf("the GPUs were taken %d times, want once", g.coord.acquireCalls)
	}
}

// Without these records, a crash would leave the instances down, and the files
// of a calibration would be lost.
func TestGPUStagesNeedTheirRecordsSaved(t *testing.T) {
	for want, conflict := range map[string]bool{
		"save which Radiance instances are paused": true,
		"save the calibration record":              false,
	} {
		g := newRunnerRig(t)
		job := g.gpuJob()
		job.RunCalibration, job.RecipeText = true, calibRecipe
		if !conflict {
			g.coord.report = GPUConflictReport{}
		}
		g.coord.onAcquire = func() { g.breakSaves() }
		id := g.enqueue(job).ID
		g.Start()
		got := g.waitFor(id, JobStatusFailed)
		g.waitIdle()
		if !strings.Contains(got.Error, want) {
			t.Errorf("error = %q, want one with %q", got.Error, want)
		}
		if specs, _ := g.specs(); len(specs) != 0 {
			t.Errorf("%s: %d containers started", want, len(specs))
		}
		if active, _ := g.coord.ActiveJobGPUs(); active != "" || !slices.Equal(g.coord.restored, g.coord.paused) {
			t.Errorf("%s: job %q has the GPUs, paused %v, restored %v", want, active, g.coord.paused, g.coord.restored)
		}
	}
}
