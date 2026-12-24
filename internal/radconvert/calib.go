package radconvert

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"time"

	"github.com/tmac1973/llama-toolchest/internal/atomicfile"
	"github.com/tmac1973/llama-toolchest/internal/containerapi"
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
	if err := radiance.EnsureImage(ctx, r.eng, job.Image, logf); err != nil {
		return err
	}
	corpusPath, corpusName, err := ResolveCorpusPath(r.dataDir, r.store, job.CorpusID)
	if err != nil {
		return fmt.Errorf("resolve calibration corpus: %w", err)
	}

	// Check if an existing completed CalibrationRecord covers calibration (and KLD ref if requested).
	var rec CalibrationRecord
	hasRec := false
	if job.CalibrationID != "" {
		if existing, err := r.store.Calibration(job.CalibrationID); err == nil {
			rec = existing
			hasRec = true
		}
	}

	needCalib := job.RunCalibration && (!hasRec || !rec.Complete)
	needKLDRec := job.RunKLD && (!hasRec || !rec.HasKLDRef || rec.KLDRefDir == "")

	if !needCalib && !needKLDRec {
		if job.RunCalibration && !stageDone(job, StageCalibrate) {
			r.markStage(job, StageCalibrate, StageCompleted, "Reused saved calibration "+rec.ID)
		}
		if job.RunKLD && !stageDone(job, StageKLDRecord) {
			r.markStage(job, StageKLDRecord, StageCompleted, "Reused saved KLD reference "+rec.ID)
		}
		return nil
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
		job.CalibrationID = calID
		_ = r.store.UpsertCalibration(rec)
	}
	if needKLDRec && rec.KLDRefDir == "" {
		rec.KLDRefDir = KLDDir(r.dataDir, rec.ID+"-ref")
		_ = r.store.UpsertCalibration(rec)
	}

	// If runJobStages packed a temporary BF16 .rad container (required by Radiance
	// for PLE/n-gram models that cannot be served directly from safetensors),
	// pass that .rad file to Radiance while still reading config.json from checkpointDir.
	serveModelPath := checkpointDir
	if refPath := bf16RefContainerPath(r.modelsDir, job.ID); refPath != "" {
		if info, serr := os.Stat(refPath); serr == nil && info.Size() > 0 {
			serveModelPath = refPath
		}
	}

	// Determine layer chunks for calibration.
	var chunks []LayerRange
	if needCalib {
		spec, serr := ReadLocalConfigJSON(checkpointDir)
		if serr == nil && spec.NumLayers > 0 {
			rec.ModelType = spec.ModelType
			rec.TotalLayers = spec.NumLayers
			availRAM := job.Target.HostRAMBudgetMiB
			if availRAM <= 0 {
				availRAM = 64 * 1024
			}
			chunks, _ = PlanCalibLayerChunks(spec, availRAM, job.CalibLayersOverride)
		}
		if len(chunks) == 0 {
			chunks = []LayerRange{{Start: 0, End: 0}} // single full-model pass
		}
	}

	if needCalib {
		r.markStage(job, StageCalibrate, StageRunning, fmt.Sprintf("%d pass(es)", len(chunks)))
	}
	if needKLDRec {
		r.markStage(job, StageKLDRecord, StageRunning, corpusName)
	}

	// Case 1: Run calibration (with KLD reference piggybacked onto the first pass if also requested).
	if needCalib {
		if err := os.MkdirAll(rec.DirPath, 0o755); err != nil {
			r.markStage(job, StageCalibrate, StageFailed, err.Error())
			return err
		}
		for idx, ch := range chunks {
			if slices.Contains(rec.LayersCompleted, ch) {
				logf(fmt.Sprintf("[llama-toolchest] Skipping already completed calibration chunk %s", ch.Format()))
				continue
			}
			recordKLDNow := needKLDRec && idx == 0
			if recordKLDNow {
				if err := os.MkdirAll(rec.KLDRefDir, 0o755); err != nil {
					r.markStage(job, StageKLDRecord, StageFailed, err.Error())
					return err
				}
			}
			layerRange := ""
			if len(chunks) > 1 && ch.End > ch.Start {
				layerRange = ch.Format()
			}
			cfgBytes, err := WriteCalibConfig(serveModelPath, len(job.GPUs), corpusPath, rec.DirPath, layerRange, recordKLDNow, rec.KLDRefDir)
			if err != nil {
				r.markStage(job, StageCalibrate, StageFailed, err.Error())
				return err
			}
			cfgDir := ConfigsDir(r.dataDir, job.ID)
			if err := os.MkdirAll(cfgDir, 0o755); err != nil {
				return err
			}
			cfgPath := filepath.Join(cfgDir, fmt.Sprintf("calib-%d.yaml", idx))
			if err := atomicfile.WriteMode(cfgPath, cfgBytes, 0o644); err != nil {
				return err
			}
			outMounts := rec.DirPath
			mounts, err := CalibKLDMounts(p, serveModelPath, cfgDir, corpusPath, "", outMounts)
			if err != nil {
				r.markStage(job, StageCalibrate, StageFailed, err.Error())
				return err
			}
			if recordKLDNow {
				kldMount, merr := p.MountAt(rec.KLDRefDir, rec.KLDRefDir, false)
				if merr != nil {
					r.markStage(job, StageKLDRecord, StageFailed, merr.Error())
					return merr
				}
				mounts = append(mounts, kldMount)
			}
			spec, err := buildGPUContainerSpec(
				fmt.Sprintf("llama-toolchest-radconv-%s-cal%d", job.ID, idx),
				job.Image, job.ID, cfgPath, job.GPUs, gpus, p, mounts,
			)
			if err != nil {
				r.markStage(job, StageCalibrate, StageFailed, err.Error())
				return err
			}
			label := "full model"
			if layerRange != "" {
				label = "layers " + layerRange
			}
			if recordKLDNow {
				logf(fmt.Sprintf("[llama-toolchest] Running combined calibration + KLD reference pass (%s)", label))
			} else {
				logf(fmt.Sprintf("[llama-toolchest] Running calibration pass (%s)", label))
			}
			if err := r.runContainer(ctx, spec, logf); err != nil {
				r.markStage(job, StageCalibrate, StageFailed, err.Error())
				if recordKLDNow {
					r.markStage(job, StageKLDRecord, StageFailed, err.Error())
				}
				return err
			}
			rec.LayersCompleted = append(rec.LayersCompleted, ch)
			rec.SizeBytes = DirSize(rec.DirPath)
			if recordKLDNow {
				rec.HasKLDRef = true
				needKLDRec = false
				r.markStage(job, StageKLDRecord, StageCompleted, "Recorded alongside calibration")
			}
			_ = r.store.UpsertCalibration(rec)
		}
		rec.Complete = true
		rec.SizeBytes = DirSize(rec.DirPath)
		_ = r.store.UpsertCalibration(rec)
		r.markStage(job, StageCalibrate, StageCompleted, fmt.Sprintf("%.2f GiB saved (%s)", float64(rec.SizeBytes)/(1<<30), rec.ID))
	}

	// Case 2: Standalone kld-record (when calibration was skipped or reused without KLD ref).
	if needKLDRec {
		if err := os.MkdirAll(rec.KLDRefDir, 0o755); err != nil {
			r.markStage(job, StageKLDRecord, StageFailed, err.Error())
			return err
		}
		cfgBytes, err := WriteCalibConfig(serveModelPath, len(job.GPUs), corpusPath, "", "", true, rec.KLDRefDir)
		if err != nil {
			r.markStage(job, StageKLDRecord, StageFailed, err.Error())
			return err
		}
		cfgDir := ConfigsDir(r.dataDir, job.ID)
		if err := os.MkdirAll(cfgDir, 0o755); err != nil {
			return err
		}
		cfgPath := filepath.Join(cfgDir, "kld-record.yaml")
		if err := atomicfile.WriteMode(cfgPath, cfgBytes, 0o644); err != nil {
			return err
		}
		mounts, err := CalibKLDMounts(p, serveModelPath, cfgDir, corpusPath, "", rec.KLDRefDir)
		if err != nil {
			r.markStage(job, StageKLDRecord, StageFailed, err.Error())
			return err
		}
		spec, err := buildGPUContainerSpec(
			fmt.Sprintf("llama-toolchest-radconv-%s-kldrec", job.ID),
			job.Image, job.ID, cfgPath, job.GPUs, gpus, p, mounts,
		)
		if err != nil {
			r.markStage(job, StageKLDRecord, StageFailed, err.Error())
			return err
		}
		logf("[llama-toolchest] Recording KLD reference log-probabilities")
		if err := r.runContainer(ctx, spec, logf); err != nil {
			r.markStage(job, StageKLDRecord, StageFailed, err.Error())
			return err
		}
		rec.HasKLDRef = true
		_ = r.store.UpsertCalibration(rec)
		r.markStage(job, StageKLDRecord, StageCompleted, rec.ID)
	}
	return nil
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
		"memory": map[string]any{"gpu-headroom-mib": radianceGPUHeadroomMiB},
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

func buildGPUContainerSpec(name, image, jobID, cfgPath string, jobGPUs []int, hostGPUs []monitor.GPUInfo, p radiance.Placement, mounts []containerapi.Mount) (containerapi.CreateSpec, error) {
	devs, err := radiance.ROCrDevices(radiance.Instance{GPUs: jobGPUs}, hostGPUs)
	if err != nil {
		// Fall back to numeric indices if test hostGPUs is empty.
		if len(hostGPUs) == 0 && len(jobGPUs) > 0 {
			parts := make([]string, len(jobGPUs))
			for i, g := range jobGPUs {
				parts[i] = fmt.Sprintf("%d", g)
			}
			devs = ""
			for i, pt := range parts {
				if i > 0 {
					devs += ","
				}
				devs += pt
			}
		} else {
			return containerapi.CreateSpec{}, err
		}
	}
	var secOpts []string
	if so, serr := p.SeccompOpt(); serr == nil && so != "" {
		secOpts = append(secOpts, so)
	}
	spec := containerapi.CreateSpec{
		Name:             name,
		Image:            image,
		Cmd:              []string{"--config", cfgPath},
		Env:              []string{"ROCR_VISIBLE_DEVICES=" + devs},
		User:             ContainerUser(p),
		Labels:           map[string]string{LabelJob: jobID},
		Init:             true,
		NetworkMode:      "none",
		SecurityOpt:      secOpts,
		MemlockUnlimited: true,
		Mounts:           mounts,
	}
	p.GPUAccess(&spec)
	return spec, nil
}
