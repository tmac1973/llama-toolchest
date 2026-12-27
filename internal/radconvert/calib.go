package radconvert

import (
	"bytes"
	"cmp"
	"context"
	"fmt"
	"log/slog"
	"math"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/tmac1973/llama-toolchest/internal/atomicfile"
	"github.com/tmac1973/llama-toolchest/internal/monitor"
	"github.com/tmac1973/llama-toolchest/internal/radiance"
	"go.yaml.in/yaml/v3"
)

// defaultKLDTop caps the recorded per-position vocabulary distribution to
// top-64 exact tokens + tail mass so KLD ref dirs stay compact while keeping
// KL divergence and top-1 agreement accurate.
const defaultKLDTop = 64

// preConvertGPUStage runs calibration (calib-corpus/calib-dir with optional
// calib-layers chunking) and/or kld-record inside the active SwapWindow.
// When both RunCalibration and RunKLD are enabled and no reusable record
// already covers them, they combine into a single pass over the source model if
// they use the same corpus. Radiance runs one corpus per pass, so two corpora
// take two passes.
func preConvertGPUStage(ctx context.Context, r *Runner, job *Job, p radiance.Placement, gpus []monitor.GPUInfo, checkpointDir string, logf func(string)) error {
	if !job.RunCalibration && !job.RunKLD {
		return nil
	}

	// Check if an existing completed CalibrationRecord covers calibration (and KLD ref if requested).
	var rec CalibrationRecord
	hasRec := false
	if job.CalibrationID != "" {
		existing, err := r.store.Calibration(job.CalibrationID)
		if err != nil && !job.RunCalibration && !job.StripCalib {
			// A new record would take the place of the one the user chose.
			return fmt.Errorf("the saved calibration of this job is gone: %w", err)
		}
		if err == nil {
			rec = existing
			hasRec = true
		}
	}

	needCalib := job.RunCalibration && job.UsesCalibration() && (!hasRec || !rec.Complete)
	needKLDRec := job.RunKLD && (!hasRec || !rec.HasKLDRef || rec.KLDRefDir == "")

	r.markReused(job, rec, logf)
	if !needCalib && !needKLDRec {
		return nil
	}
	// A calibration that has begun goes on with its own text: its passes must
	// all see the same tokens.
	if needCalib && rec.CorpusTokens == 0 && len(rec.LayersCompleted) == 0 {
		rec.CorpusID = job.CorpusID
	}
	onePass := needCalib && needKLDRec && corpusKey(rec.CorpusID) == job.kldCorpus()
	// From here on, an error belongs to these stages. A KLD reference with a
	// pass of its own comes after the calibration.
	if needCalib {
		r.markStage(job, StageCalibrate, StageRunning, "")
	}
	if needKLDRec && (onePass || !needCalib) {
		r.markStage(job, StageKLDRecord, StageRunning, "")
	}

	if err := radiance.EnsureImage(ctx, r.eng, job.Image, logf); err != nil {
		return err
	}
	var corpusPath, corpusName, kldCorpusPath, kldCorpusName string
	var err error
	if needCalib {
		if corpusPath, corpusName, err = ResolveCorpusPath(r.dataDir, r.store, rec.CorpusID); err != nil {
			return fmt.Errorf("resolve calibration corpus: %w", err)
		}
	}
	if needKLDRec {
		if kldCorpusPath, kldCorpusName, err = ResolveCorpusPath(r.dataDir, r.store, job.kldCorpus()); err != nil {
			return fmt.Errorf("resolve KLD corpus: %w", err)
		}
	}

	if !hasRec {
		calID := NewJobID("cal")
		srcKey := job.Source.LocalPath
		if srcKey == "" {
			srcKey = SanitizeSlug(job.Source.Repo)
		}
		rec = CalibrationRecord{
			ID:        calID,
			Name:      fmt.Sprintf("%s (%s)", job.OutputSlug, cmp.Or(corpusName, kldCorpusName)),
			SourceKey: srcKey,
			CorpusID:  job.CorpusID,
			DirPath:   CalibDir(r.dataDir, calID),
			CreatedAt: time.Now().UTC(),
		}
	}
	if needKLDRec && rec.KLDRefDir == "" {
		rec.KLDRefDir = KLDDir(r.dataDir, rec.ID+"-ref")
	}

	// If runJobStages packed a temporary BF16 .rad container (required by Radiance
	// for PLE/n-gram models that cannot be served directly from safetensors),
	// pass that .rad file to Radiance while still reading config.json from checkpointDir.
	serveModelPath := checkpointDir
	refPath := bf16RefContainerPath(r.modelsDir, job.ID)
	if info, err := os.Stat(refPath); err == nil && info.Size() > 0 {
		serveModelPath = refPath
	}

	// Determine layer chunks for calibration.
	var chunks []LayerRange
	if needCalib {
		if chunks, err = calibrationChunks(*job, gpus, checkpointDir, modelBytes(serveModelPath), &rec); err != nil {
			return err
		}
	}
	// Before the long passes: without the record, their files would be lost.
	if err := r.store.UpsertCalibration(rec); err != nil {
		return fmt.Errorf("save the calibration record: %w", err)
	}
	job.CalibrationID = rec.ID
	// After a pass, its files are there and the job can use them, so a failed
	// save does not end the job.
	saveRec := func() {
		if err := r.store.UpsertCalibration(rec); err != nil {
			slog.Warn("could not save a calibration record", "job", job.ID, "calibration", rec.ID, "error", err)
			logf("[llama-toolchest] Could not save the calibration record: " + err.Error())
		}
	}

	kldRecorded := func(message string) {
		rec.HasKLDRef, rec.KLDCorpusID = true, job.kldCorpus()
		needKLDRec = false
		saveRec()
		r.markStage(job, StageKLDRecord, StageCompleted, message)
	}

	// Case 1: Run calibration (with the KLD reference piggybacked onto the first
	// pass, if it uses the same corpus).
	if needCalib {
		if onePass {
			r.markStage(job, StageKLDRecord, StageRunning, kldCorpusName)
		}
		r.markStage(job, StageCalibrate, StageRunning, fmt.Sprintf("%d pass(es)", len(chunks)))
		weights := 0
		for idx, ch := range chunks {
			if slices.Contains(rec.LayersCompleted, ch) {
				logf(fmt.Sprintf("[llama-toolchest] Skipping already completed calibration chunk %s", ch.Format()))
				continue
			}
			layerRange, label := "", "full model"
			if ch.End > ch.Start && ch != (LayerRange{Start: 0, End: rec.TotalLayers}) {
				layerRange = ch.Format()
				label = "layers " + layerRange
			}
			recordKLDNow := onePass && needKLDRec
			pass := gpuPass{
				name:   fmt.Sprintf("cal%d", idx),
				model:  serveModelPath,
				corpus: corpusPath,
				out:    []string{rec.DirPath},
				env:    calibrationEnv(rec.DirPath, ch, layerRange != ""),
				config: func(tp int) ([]byte, error) {
					return WriteCalibConfig(serveModelPath, tp, corpusPath, rec.DirPath, layerRange, recordKLDNow, rec.KLDRefDir)
				},
			}
			what := "calibration"
			if recordKLDNow {
				pass.out = append(pass.out, rec.KLDRefDir)
				pass.fresh = rec.KLDRefDir
				what = "combined calibration + KLD reference"
			}
			logf(fmt.Sprintf("[llama-toolchest] Running %s pass (%s)", what, label))
			if err := r.runCalibrationPass(ctx, *job, p, gpus, pass, &rec.CorpusTokens, logf); err != nil {
				return err
			}
			if recordKLDNow {
				kldRecorded("Recorded alongside calibration")
			}
			before := weights
			if weights, err = finishCalibrationDir(ctx, rec.DirPath); err != nil {
				return err
			}
			if weights == 0 {
				return errNoCalibrationData(rec.ModelType)
			}
			if weights == before {
				logf(fmt.Sprintf("[llama-toolchest] The calibration pass (%s) saved no new data", label))
			}
			rec.LayersCompleted = append(rec.LayersCompleted, ch)
			rec.SizeBytes = DirSize(rec.DirPath)
			saveRec()
		}
		if weights, err = finishCalibrationDir(ctx, rec.DirPath); err != nil {
			return err
		}
		if weights == 0 {
			return errNoCalibrationData(rec.ModelType)
		}
		rec.Complete = true
		rec.SizeBytes = DirSize(rec.DirPath)
		saveRec()
		done := fmt.Sprintf("%d weights, %.2f GiB saved (%s)", weights, float64(rec.SizeBytes)/(1<<30), rec.ID)
		if rec.FewTokens() {
			done += fmt.Sprintf(". The corpus is small: %d tokens", rec.CorpusTokens)
		}
		r.markStage(job, StageCalibrate, StageCompleted, done)
	}

	// Case 2: Standalone kld-record (when calibration was skipped, reused without
	// KLD ref, or used another corpus).
	if needKLDRec {
		r.markStage(job, StageKLDRecord, StageRunning, kldCorpusName)
		logf("[llama-toolchest] Recording KLD reference log-probabilities: " + kldCorpusName)
		err = r.runGPUPass(ctx, *job, p, gpus, gpuPass{
			name: "kldrec",
			config: func(tp int) ([]byte, error) {
				return WriteCalibConfig(serveModelPath, tp, kldCorpusPath, "", "", true, rec.KLDRefDir)
			},
			model:  serveModelPath,
			corpus: kldCorpusPath,
			out:    []string{rec.KLDRefDir},
			fresh:  rec.KLDRefDir,
		}, logf)
		if err != nil {
			return err
		}
		kldRecorded(rec.ID)
	}
	return nil
}

// markReused completes the stages of a job whose results the saved record rec
// has. A saved KLD reference can use another corpus than the job asks for, so
// the message names it.
func (r *Runner) markReused(job *Job, rec CalibrationRecord, logf func(string)) {
	reused := func(stage, msg string) {
		if !stageDone(job, stage) {
			logf("[llama-toolchest] " + msg)
			r.markStage(job, stage, StageCompleted, msg)
		}
	}
	if job.RunCalibration && job.UsesCalibration() && rec.Complete {
		reused(StageCalibrate, "Reused saved calibration "+rec.ID)
	}
	if job.RunKLD && rec.HasKLDRef && rec.KLDRefDir != "" {
		msg := "Reused saved KLD reference " + rec.ID
		if _, name, err := ResolveCorpusPath(r.dataDir, r.store, rec.kldCorpus()); err == nil {
			msg += " (" + name + ")"
		}
		reused(StageKLDRecord, msg)
	}
}

// UsesCalibration reports whether the conversion of a job reads calibration
// data.
func (j *Job) UsesCalibration() bool {
	return !j.StripCalib && recipeReadsCalibration(j.RecipeText)
}

func errNoCalibrationData(modelType string) error {
	if modelType == "" {
		modelType = "unknown"
	}
	return fmt.Errorf("Radiance saved no calibration data: this image cannot calibrate the model type %q. Turn on Strip calibration and resume the job, or choose a recipe that needs no calibration", modelType)
}

// calibrationEnv is the environment of a calibration pass. Some architecture
// plugins of Radiance read what to record from the config, and some only from
// these variables.
func calibrationEnv(dir string, layers LayerRange, partial bool) []string {
	env := []string{"RADIANCE_CALIB_DIR=" + dir}
	if !partial {
		return env
	}
	// This one names the last layer; the others name the layer after it.
	env = append(env, fmt.Sprintf("RADIANCE_CALIB_LAYERS=%d-%d", layers.Start, layers.End-1))
	for _, plugin := range []string{"SPARK", "G3", "G4"} {
		env = append(env, "RADIANCE_"+plugin+"_CALIB_LAYERS="+layers.Format())
	}
	return env
}

// enoughCorpusTokens is how much text Radiance records when nobody sets a
// number. A corpus with fewer tokens than a weight has columns says nothing
// about most of its directions, and the conversion hides its error there: the
// result is good for the corpus only.
const enoughCorpusTokens = 65536

// FewTokens reports whether the calibration had too little text.
func (c CalibrationRecord) FewTokens() bool {
	return c.CorpusTokens > 0 && c.CorpusTokens < enoughCorpusTokens
}

// corpusTokensLine is what Radiance prints about the corpus before it loads
// the model, for example "calib: 32 documents, 1218 tokens from corpus.jsonl".
var corpusTokensLine = regexp.MustCompile(`\bcalib: .*?(\d+) tokens from `)

// runCalibrationPass runs a calibration pass. The plugins that read the
// environment save their data when they have seen RADIANCE_CALIB_TOKENS tokens,
// so the number must be the size of the corpus. Only Radiance can count that:
// it depends on the model's tokenizer. The first pass therefore starts twice.
// The first start ends as soon as Radiance has printed the number, which is
// before it loads the model.
func (r *Runner) runCalibrationPass(ctx context.Context, job Job, p radiance.Placement, gpus []monitor.GPUInfo, pass gpuPass, corpusTokens *int64, logf func(string)) error {
	if *corpusTokens == 0 {
		countCtx, stop := context.WithCancel(ctx)
		defer stop()
		err := r.runGPUPass(countCtx, job, p, gpus, pass, func(line string) {
			logf(line)
			if m := corpusTokensLine.FindStringSubmatch(line); m != nil && *corpusTokens == 0 {
				if *corpusTokens, _ = strconv.ParseInt(m[1], 10, 64); *corpusTokens > 0 {
					stop()
				}
			}
		})
		// Without a number, the pass went on to its end.
		if *corpusTokens == 0 || ctx.Err() != nil {
			return err
		}
		logf(fmt.Sprintf("[llama-toolchest] The corpus has %d tokens. Starting Radiance again to record them", *corpusTokens))
		if *corpusTokens < enoughCorpusTokens {
			logf(fmt.Sprintf("[llama-toolchest] Warning: this is little text. A calibration needs about %d tokens or more. With less, the model gets better for this text, but hardly for any other", enoughCorpusTokens))
		}
	}
	pass.env = append(slices.Clip(pass.env), fmt.Sprintf("RADIANCE_CALIB_TOKENS=%d", *corpusTokens))
	return r.runGPUPass(ctx, job, p, gpus, pass, logf)
}

// calibrationChunks returns the layer ranges to calibrate one after the other:
// the ones the user set, else as many as the memory needs. It notes the
// model's layers in rec.
func calibrationChunks(job Job, hostGPUs []monitor.GPUInfo, checkpointDir string, modelSize int64, rec *CalibrationRecord) ([]LayerRange, error) {
	override := strings.TrimSpace(job.CalibLayersOverride)
	spec, err := ReadLocalConfigJSON(checkpointDir)
	if err != nil {
		if override != "" {
			return nil, fmt.Errorf("the calibration layers %q cannot be checked: %w", override, err)
		}
		return []LayerRange{{Start: 0, End: 0}}, nil // single full-model pass
	}
	rec.ModelType = spec.ModelType
	rec.TotalLayers = spec.NumLayers
	if override != "" {
		return ParseCalibLayersOverride(override, spec.NumLayers)
	}
	if calibratesOnGPU(spec) {
		n := enoughGPUs(job.GPUs, hostGPUs, modelSize)
		if free := freeVRAMMiB(job.GPUs[:n], hostGPUs, modelSize); free > 0 {
			return splitLayers(spec.NumLayers, calibLayerMiB(spec, 4), float64(free)*0.8), nil
		}
	}
	availRAM := job.Target.HostRAMBudgetMiB
	if availRAM <= 0 {
		availRAM = 64 * 1024
	}
	chunks, _ := PlanCalibLayerChunks(spec, availRAM)
	return chunks, nil
}

// gpuPass is one run of Radiance on the job's GPUs with a config of its own: a
// calibration pass, a KLD recording or a KLD scoring.
type gpuPass struct {
	// name is the end of the container's name, and the config file's name.
	name string
	// config writes the config for a number of GPUs.
	config func(tp int) ([]byte, error)
	env    []string
	// model is a checkpoint folder or a .rad file, corpus a JSONL file and
	// ref a recorded KLD reference. The container only reads them.
	model, corpus, ref string
	// out are the folders that the container writes.
	out []string
	// fresh is the one of them that must be empty: Radiance refuses to record
	// over an older KLD reference, which a stopped job can leave.
	fresh string
}

// runGPUPass runs a pass on as few of the job's GPUs as its model needs. Some
// architecture plugins do not run, or do not calibrate, a small model that is
// spread over several GPUs.
func (r *Runner) runGPUPass(ctx context.Context, job Job, p radiance.Placement, gpus []monitor.GPUInfo, pass gpuPass, logf func(string)) error {
	for n := enoughGPUs(job.GPUs, gpus, modelBytes(pass.model)); ; n *= 2 {
		if n < len(job.GPUs) {
			logf(fmt.Sprintf("[llama-toolchest] This pass uses %d of the %d selected GPUs", n, len(job.GPUs)))
		}
		err := r.runGPUPassOn(ctx, job, p, gpus, job.GPUs[:n], pass, logf)
		if err == nil || ctx.Err() != nil || 2*n > len(job.GPUs) || !isMemoryError(err) {
			return err
		}
		logf(fmt.Sprintf("[llama-toolchest] The memory of %d GPU(s) is not enough. Trying %d", n, 2*n))
	}
}

func isMemoryError(err error) bool {
	msg := strings.ToLower(err.Error())
	return strings.Contains(msg, "did not fit") || strings.Contains(msg, "out of memory")
}

// passMarginMiB is what a pass needs on each GPU besides the weights: the KV
// cache of one short sequence and the buffers of the kernels.
const passMarginMiB = 2048

// freeVRAMMiB returns what is left on the fullest of the GPUs after a model of
// modelSize bytes is spread over them; 0 when a GPU has no reading.
func freeVRAMMiB(use []int, hostGPUs []monitor.GPUInfo, modelSize int64) int64 {
	if len(use) == 0 {
		return 0
	}
	share := modelSize / int64(len(use)) >> 20
	free := int64(math.MaxInt64)
	for _, idx := range use {
		i := slices.IndexFunc(hostGPUs, func(g monitor.GPUInfo) bool { return g.Index == idx })
		if i < 0 || hostGPUs[i].VRAMTotalMiB <= 0 {
			return 0
		}
		free = min(free, int64(hostGPUs[i].VRAMTotalMiB)-radiance.GPUHeadroomMiB-passMarginMiB-share)
	}
	return max(0, free)
}

// enoughGPUs returns how many of the job's GPUs a model of modelSize bytes
// needs: 1, 2, 4 and so on. Without readings of the GPUs it returns the most
// that the job has.
func enoughGPUs(jobGPUs []int, hostGPUs []monitor.GPUInfo, modelSize int64) int {
	n := 1
	for 2*n <= len(jobGPUs) && freeVRAMMiB(jobGPUs[:n], hostGPUs, modelSize) == 0 {
		n *= 2
	}
	return n
}

// modelBytes returns the size of the weights in a checkpoint folder or in a
// .rad file, 0 when it cannot be read.
func modelBytes(path string) int64 {
	info, err := os.Stat(path)
	if err != nil {
		return 0
	}
	if !info.IsDir() {
		return info.Size()
	}
	var total int64
	files, _ := filepath.Glob(filepath.Join(escapeGlob(path), "*.safetensors"))
	for _, f := range files {
		if info, err := os.Stat(f); err == nil {
			total += info.Size()
		}
	}
	return total
}

func (r *Runner) runGPUPassOn(ctx context.Context, job Job, p radiance.Placement, hostGPUs []monitor.GPUInfo, use []int, pass gpuPass, logf func(string)) error {
	config, err := pass.config(len(use))
	if err != nil {
		return err
	}
	if pass.fresh != "" {
		if err := os.RemoveAll(pass.fresh); err != nil {
			return fmt.Errorf("remove an unfinished recording: %w", err)
		}
	}
	cfgDir := ConfigsDir(r.dataDir, job.ID)
	mounts, err := CalibKLDMounts(p, pass.model, cfgDir, pass.corpus, pass.ref, pass.out...)
	if err != nil {
		return err
	}
	cfgPath := filepath.Join(cfgDir, pass.name+".yaml")
	if err := atomicfile.WriteMode(cfgPath, config, 0o644); err != nil {
		return err
	}
	spec := jobContainer(job, "-"+pass.name, p, mounts)
	spec.Cmd = []string{"--config", cfgPath}
	spec.Env = append(spec.Env, pass.env...)
	if err := useGPUs(&spec, p, use, hostGPUs); err != nil {
		return err
	}
	return r.runContainer(ctx, spec, logf)
}

// WriteCalibConfig builds the temporary Radiance YAML config for calibration
// (calib-corpus/calib-dir/calib-layers) and/or kld-record passes.
func WriteCalibConfig(modelPath string, tp int, corpusPath, calibDir, calibLayers string, recordKLD bool, kldRefDir string) ([]byte, error) {
	if tp <= 0 {
		tp = 1
	}
	cards := make([]int, tp)
	for i := range cards {
		cards[i] = i
	}
	entry := map[string]any{
		"model":          modelPath,
		"tp":             tp,
		"max-model-len":  8192,
		"kv-cache-dtype": "i8",
		"max-num-seqs":   1,
	}
	if calibDir != "" {
		entry["calib-dir"] = calibDir
		if !recordKLD {
			entry["calib-corpus"] = corpusPath
		}
		if calibLayers != "" {
			entry["calib-layers"] = calibLayers
		}
	}
	if recordKLD {
		entry["kld-record"] = kldRefDir
		entry["kld-corpus"] = corpusPath
		entry["kld-top"] = defaultKLDTop
	}
	cfg := map[string]any{
		"cards":  cards,
		"memory": map[string]any{"gpu-headroom-mib": radiance.GPUHeadroomMiB},
		"models": map[string]any{"calib-target": entry},
	}
	var buf bytes.Buffer
	enc := yaml.NewEncoder(&buf)
	enc.SetIndent(2)
	if err := enc.Encode(cfg); err != nil {
		return nil, err
	}
	if err := enc.Close(); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}
