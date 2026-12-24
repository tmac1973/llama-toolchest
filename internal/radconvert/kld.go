package radconvert

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"strings"

	"github.com/tmac1973/llama-toolchest/internal/atomicfile"
	"github.com/tmac1973/llama-toolchest/internal/monitor"
	"github.com/tmac1973/llama-toolchest/internal/radiance"
	"go.yaml.in/yaml/v3"
)

// postPromoteKLDStage scores the newly promoted .rad file against the recorded
// KLD reference inside the same active SwapWindow, before suspended Radiance
// instances are restored.
func postPromoteKLDStage(ctx context.Context, r *Runner, job *Job, p radiance.Placement, gpus []monitor.GPUInfo, _ string, logf func(string)) error {
	if !job.RunKLD || stageDone(job, StageKLDRef) {
		return nil
	}
	if job.OutputRelPath == "" {
		return errors.New("cannot run kld-ref before output .rad is promoted")
	}
	cal, err := r.store.Calibration(job.CalibrationID)
	if err != nil || cal.KLDRefDir == "" {
		err = errors.New("KLD reference directory is missing")
		r.markStage(job, StageKLDRef, StageFailed, err.Error())
		return err
	}
	r.markStage(job, StageKLDRef, StageRunning, job.OutputRelPath)

	promotedPath := filepath.Join(r.modelsDir, "rad", job.OutputRelPath)
	kldOutDir := KLDDir(r.dataDir, job.ID)
	if err := os.MkdirAll(kldOutDir, 0o755); err != nil {
		r.markStage(job, StageKLDRef, StageFailed, err.Error())
		return err
	}
	kldOutPath := filepath.Join(kldOutDir, "kld.json")

	cfgBytes, err := WriteKLDRefConfig(promotedPath, len(job.GPUs), cal.KLDRefDir, kldOutPath)
	if err != nil {
		r.markStage(job, StageKLDRef, StageFailed, err.Error())
		return err
	}
	cfgDir := ConfigsDir(r.dataDir, job.ID)
	if err := os.MkdirAll(cfgDir, 0o755); err != nil {
		r.markStage(job, StageKLDRef, StageFailed, err.Error())
		return err
	}
	cfgPath := filepath.Join(cfgDir, "kld-ref.yaml")
	if err := atomicfile.WriteMode(cfgPath, cfgBytes, 0o644); err != nil {
		r.markStage(job, StageKLDRef, StageFailed, err.Error())
		return err
	}

	mounts, err := CalibKLDMounts(p, promotedPath, cfgDir, "", cal.KLDRefDir, kldOutDir)
	if err != nil {
		r.markStage(job, StageKLDRef, StageFailed, err.Error())
		return err
	}
	spec, err := buildGPUContainerSpec(
		fmt.Sprintf("llama-toolchest-radconv-%s-kldref", job.ID),
		job.Image, job.ID, cfgPath, job.GPUs, gpus, p, mounts,
	)
	if err != nil {
		r.markStage(job, StageKLDRef, StageFailed, err.Error())
		return err
	}

	logf(fmt.Sprintf("[llama-toolchest] Scoring %s against KLD reference", job.OutputRelPath))
	if err := r.runContainer(ctx, spec, logf); err != nil {
		r.markStage(job, StageKLDRef, StageFailed, err.Error())
		return err
	}

	raw, err := os.ReadFile(kldOutPath)
	if err != nil {
		err = fmt.Errorf("read KLD report %s: %w", kldOutPath, err)
		r.markStage(job, StageKLDRef, StageFailed, err.Error())
		return err
	}
	report, err := ParseKLDReport(raw)
	if err != nil {
		r.markStage(job, StageKLDRef, StageFailed, err.Error())
		return err
	}
	_, corpusName, _ := ResolveCorpusPath(r.dataDir, r.store, job.CorpusID)
	report.CorpusName = corpusName

	// Copy the JSON report next to the promoted .rad for Hugging Face publish provenance.
	stem := strings.TrimSuffix(job.OutputFilename, ".rad")
	siblingPath := filepath.Join(OutputDir(r.modelsDir, job.OutputSlug), stem+".kld.json")
	if err := atomicfile.WriteMode(siblingPath, raw, 0o644); err != nil {
		r.markStage(job, StageKLDRef, StageFailed, err.Error())
		return err
	}
	report.ReportRelPath = path.Join("local--"+job.OutputSlug, stem+".kld.json")
	job.KLD = &report

	summary := fmt.Sprintf("mean KLD %.4f, top-1 %.1f%%", report.MeanKLD, report.Top1Agreement*100)
	logf("[llama-toolchest] KLD verification complete: " + summary)
	r.markStage(job, StageKLDRef, StageCompleted, summary)
	return nil
}

// WriteKLDRefConfig builds the temporary Radiance YAML config for kld-ref + kld-out.
func WriteKLDRefConfig(radPath string, tp int, kldRefDir, kldOutPath string) ([]byte, error) {
	if tp <= 0 {
		tp = 1
	}
	cards := make([]int, tp)
	for i := range cards {
		cards[i] = i
	}
	cfg := map[string]any{
		"cards":  cards,
		"memory": map[string]any{"gpu-headroom-mib": radianceGPUHeadroomMiB},
		"models": map[string]any{
			"kld-target": map[string]any{
				"model":          radPath,
				"tp":             tp,
				"max-model-len":  8192,
				"kv-cache-dtype": "i8",
				"max-num-seqs":   1,
				"kld-ref":        kldRefDir,
				"kld-out":        kldOutPath,
			},
		},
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

// ParseKLDReport decodes Radiance's --kld-out JSON report into KLDReport.
func ParseKLDReport(raw []byte) (KLDReport, error) {
	if len(bytes.TrimSpace(raw)) == 0 {
		return KLDReport{}, errors.New("KLD report is empty")
	}
	type kldSub struct {
		Mean   *float64 `json:"mean"`
		Median *float64 `json:"median"`
		P99    *float64 `json:"p99"`
		P999   *float64 `json:"p999"`
		P99_9  *float64 `json:"p99_9"`
		P9999  *float64 `json:"p9999"`
		P99_99 *float64 `json:"p99_99"`
	}
	type allSub struct {
		Positions       int64    `json:"positions"`
		ScoredPositions int64    `json:"scored_positions"`
		Top1Agreement   *float64 `json:"top1_agreement"`
		Top1            *float64 `json:"top1"`
		KLD             *kldSub  `json:"kld"`
	}
	var wire struct {
		MeanKLD         *float64 `json:"mean_kld"`
		Mean            *float64 `json:"mean"`
		MedianKLD       *float64 `json:"median_kld"`
		Median          *float64 `json:"median"`
		P99KLD          *float64 `json:"p99_kld"`
		P99             *float64 `json:"p99"`
		P999KLD         *float64 `json:"p999_kld"`
		P999            *float64 `json:"p999"`
		P99_9           *float64 `json:"p99_9"`
		P9999KLD        *float64 `json:"p9999_kld"`
		P9999           *float64 `json:"p9999"`
		P99_99          *float64 `json:"p99_99"`
		Top1Agreement   *float64 `json:"top1_agreement"`
		Top1            *float64 `json:"top1"`
		Positions       int64    `json:"positions"`
		ScoredPositions int64    `json:"scored_positions"`
		KLD             *kldSub  `json:"kld"`
		All             *allSub  `json:"all"`
	}
	if err := json.Unmarshal(raw, &wire); err != nil {
		return KLDReport{}, fmt.Errorf("parse KLD JSON: %w", err)
	}
	pick := func(vals ...*float64) (float64, bool) {
		for _, v := range vals {
			if v != nil {
				return *v, true
			}
		}
		return 0, false
	}
	var sub, allKLD kldSub
	if wire.KLD != nil {
		sub = *wire.KLD
	}
	var all allSub
	if wire.All != nil {
		all = *wire.All
		if all.KLD != nil {
			allKLD = *all.KLD
		}
	}
	mean, okMean := pick(allKLD.Mean, wire.MeanKLD, wire.Mean, sub.Mean)
	top1, okTop1 := pick(all.Top1Agreement, all.Top1, wire.Top1Agreement, wire.Top1)
	if !okMean || !okTop1 {
		return KLDReport{}, errors.New("KLD report missing required mean_kld or top1_agreement fields")
	}
	median, _ := pick(allKLD.Median, wire.MedianKLD, wire.Median, sub.Median)
	p99, _ := pick(allKLD.P99, wire.P99KLD, wire.P99, sub.P99)
	p999, _ := pick(allKLD.P99_9, allKLD.P999, wire.P999KLD, wire.P999, wire.P99_9, sub.P999, sub.P99_9)
	p9999, _ := pick(allKLD.P99_99, allKLD.P9999, wire.P9999KLD, wire.P9999, wire.P99_99, sub.P9999, sub.P99_99)
	pos := all.ScoredPositions
	if pos == 0 {
		pos = all.Positions
	}
	if pos == 0 {
		pos = wire.ScoredPositions
	}
	if pos == 0 {
		pos = wire.Positions
	}
	return KLDReport{
		MeanKLD:         mean,
		MedianKLD:       median,
		P99KLD:          p99,
		P999KLD:         p999,
		P9999KLD:        p9999,
		Top1Agreement:   top1,
		ScoredPositions: pos,
	}, nil
}
