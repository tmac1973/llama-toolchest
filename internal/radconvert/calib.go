package radconvert

import (
	"bytes"
	"context"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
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
// already covers them, they combine into a single pass over the source model.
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

	needCalib := job.RunCalibration && (!hasRec || !rec.Complete)
	needKLDRec := job.RunKLD && (!hasRec || !rec.HasKLDRef || rec.KLDRefDir == "")

	if job.RunCalibration && !needCalib && !stageDone(job, StageCalibrate) {
		r.markStage(job, StageCalibrate, StageCompleted, "Reused saved calibration "+rec.ID)
	}
	if job.RunKLD && !needKLDRec && !stageDone(job, StageKLDRecord) {
		r.markStage(job, StageKLDRecord, StageCompleted, "Reused saved KLD reference "+rec.ID)
	}
	if !needCalib && !needKLDRec {
		return nil
	}
	// From here on, an error belongs to these stages.
	if needCalib {
		r.markStage(job, StageCalibrate, StageRunning, "")
	}
	if needKLDRec {
		r.markStage(job, StageKLDRecord, StageRunning, "")
	}

	if err := radiance.EnsureImage(ctx, r.eng, job.Image, logf); err != nil {
		return err
	}
	corpusPath, corpusName, err := ResolveCorpusPath(r.dataDir, r.store, job.CorpusID)
	if err != nil {
		return fmt.Errorf("resolve calibration corpus: %w", err)
	}

	if !hasRec {
		calID := NewJobID("cal")
		srcKey := job.Source.LocalPath
		if srcKey == "" {
			srcKey = SanitizeSlug(job.Source.Repo)
		}
		rec = CalibrationRecord{
			ID:        calID,
			Name:      fmt.Sprintf("%s (%s)", job.OutputSlug, corpusName),
			SourceKey: srcKey,
			CorpusID:  job.CorpusID,
			DirPath:   CalibDir(r.dataDir, calID),
			CreatedAt: time.Now().UTC(),
		}
	}
	if needKLDRec && rec.KLDRefDir == "" {
		rec.KLDRefDir = KLDDir(r.dataDir, rec.ID+"-ref")
	}

	// Determine layer chunks for calibration.
	var chunks []LayerRange
	if needCalib {
		if chunks, err = calibrationChunks(*job, checkpointDir, &rec); err != nil {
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

	// If runJobStages packed a temporary BF16 .rad container (required by Radiance
	// for PLE/n-gram models that cannot be served directly from safetensors),
	// pass that .rad file to Radiance while still reading config.json from checkpointDir.
	serveModelPath := checkpointDir
	refPath := bf16RefContainerPath(r.modelsDir, job.ID)
	if info, err := os.Stat(refPath); err == nil && info.Size() > 0 {
		serveModelPath = refPath
	}

	if needKLDRec {
		r.markStage(job, StageKLDRecord, StageRunning, corpusName)
	}

	// Case 1: Run calibration (with KLD reference piggybacked onto the first pass if also requested).
	if needCalib {
		r.markStage(job, StageCalibrate, StageRunning, fmt.Sprintf("%d pass(es)", len(chunks)))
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
			recordKLDNow := needKLDRec && idx == 0
			pass := gpuPass{
				name:   fmt.Sprintf("cal%d", idx),
				model:  serveModelPath,
				corpus: corpusPath,
				out:    []string{rec.DirPath},
			}
			what := "calibration"
			if recordKLDNow {
				pass.out = append(pass.out, rec.KLDRefDir)
				what = "combined calibration + KLD reference"
			}
			if pass.config, err = WriteCalibConfig(serveModelPath, len(job.GPUs), corpusPath, rec.DirPath, layerRange, recordKLDNow, rec.KLDRefDir); err != nil {
				return err
			}
			logf(fmt.Sprintf("[llama-toolchest] Running %s pass (%s)", what, label))
			if err := r.runGPUPass(ctx, *job, p, gpus, pass, logf); err != nil {
				return err
			}
			rec.LayersCompleted = append(rec.LayersCompleted, ch)
			rec.SizeBytes = DirSize(rec.DirPath)
			if recordKLDNow {
				rec.HasKLDRef = true
				needKLDRec = false
				r.markStage(job, StageKLDRecord, StageCompleted, "Recorded alongside calibration")
			}
			saveRec()
		}
		rec.Complete = true
		rec.SizeBytes = DirSize(rec.DirPath)
		saveRec()
		r.markStage(job, StageCalibrate, StageCompleted, fmt.Sprintf("%.2f GiB saved (%s)", float64(rec.SizeBytes)/(1<<30), rec.ID))
	}

	// Case 2: Standalone kld-record (when calibration was skipped or reused without KLD ref).
	if needKLDRec {
		config, err := WriteCalibConfig(serveModelPath, len(job.GPUs), corpusPath, "", "", true, rec.KLDRefDir)
		if err != nil {
			return err
		}
		logf("[llama-toolchest] Recording KLD reference log-probabilities")
		err = r.runGPUPass(ctx, *job, p, gpus, gpuPass{
			name:   "kldrec",
			config: config,
			model:  serveModelPath,
			corpus: corpusPath,
			out:    []string{rec.KLDRefDir},
		}, logf)
		if err != nil {
			return err
		}
		rec.HasKLDRef = true
		saveRec()
		r.markStage(job, StageKLDRecord, StageCompleted, rec.ID)
	}
	return nil
}

// calibrationChunks returns the layer ranges to calibrate one after the other:
// the ones the user set, else as many as the host's RAM needs. It notes the
// model's layers in rec.
func calibrationChunks(job Job, checkpointDir string, rec *CalibrationRecord) ([]LayerRange, error) {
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
	name   string
	config []byte
	// model is a checkpoint folder or a .rad file, corpus a JSONL file and
	// ref a recorded KLD reference. The container only reads them.
	model, corpus, ref string
	// out are the folders that the container writes.
	out []string
}

func (r *Runner) runGPUPass(ctx context.Context, job Job, p radiance.Placement, gpus []monitor.GPUInfo, pass gpuPass, logf func(string)) error {
	cfgDir := ConfigsDir(r.dataDir, job.ID)
	mounts, err := CalibKLDMounts(p, pass.model, cfgDir, pass.corpus, pass.ref, pass.out...)
	if err != nil {
		return err
	}
	cfgPath := filepath.Join(cfgDir, pass.name+".yaml")
	if err := atomicfile.WriteMode(cfgPath, pass.config, 0o644); err != nil {
		return err
	}
	spec := jobContainer(job, "-"+pass.name, p, mounts)
	spec.Cmd = []string{"--config", cfgPath}
	if err := useGPUs(&spec, p, job.GPUs, gpus); err != nil {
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
