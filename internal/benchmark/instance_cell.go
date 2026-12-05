package benchmark

import (
	"context"
	"fmt"
	"log/slog"
	"time"
)

// activeInstance is the fork or Radiance instance a job's current cells
// measure.
type activeInstance struct {
	set    bool
	key    string
	target Target
	// started is true when this job started the instance, which it then
	// stops again.
	started bool
}

// instanceKey names the instance a target runs on: two models of one
// Radiance instance share it, so the instance is started once for both.
// "" for a router target.
func instanceKey(t Target) string {
	if !t.IsInstance() {
		return ""
	}
	return string(t.Kind) + ":" + t.Instance
}

// stopInstance stops the active instance if this job started it, and
// forgets it either way. A failed stop is logged, not a cell failure:
// the measurements are already made.
func (q *JobQueue) stopInstance(ctx context.Context, jobID string, active *activeInstance) {
	if !active.set {
		return
	}
	if active.started {
		slog.Info("benchmark job stopping the instance it started", "job", jobID, "instance", active.key)
		if err := q.env.StopInstance(ctx, active.target); err != nil {
			slog.Error("benchmark job could not stop the instance it started; stop it on its page",
				"job", jobID, "instance", active.key, "error", err)
		}
	}
	*active = activeInstance{}
}

// runInstanceCell measures one fork or Radiance cell through the
// toolchest's /v1 API. The instance is started the first time one of its
// cells runs (and stopped by the job loop when it moves on); the cell
// holds the instance's GPUs from image and music jobs while it measures.
func (q *JobQueue) runInstanceCell(ctx context.Context, job *BenchmarkJob, cell *JobCell, t Target, active *activeInstance) error {
	preset := GetPreset(cell.Preset)
	if preset.EffectiveSource() == PresetSourceCapability {
		return fmt.Errorf("capability benchmarks need llama.cpp router models; %s is a fork or Radiance model", cell.ModelID)
	}
	cellOv, err := CellOverrides(job.Overrides, cell.SweepValues)
	if err != nil {
		return fmt.Errorf("resolve cell overrides: %w", err)
	}

	info, err := q.env.ResolveInstance(t)
	if err != nil {
		return err
	}

	// Every cell makes sure its instance runs: a no-op while it does, and
	// a new start after a failed start or a crash between cells, rather
	// than a warmup against an instance that is not there.
	if !active.set {
		*active = activeInstance{set: true, key: instanceKey(t), target: t}
	}
	started, err := q.env.StartInstance(ctx, t)
	// Kept even on an error: an instance this job started and that then
	// failed must still be stopped.
	active.started = active.started || started
	if err != nil {
		return fmt.Errorf("start %s: %w", info.Engine.Instance, err)
	}

	release, err := q.env.ClaimInstanceGPUs(ctx, info.Engine.GPUs, job.Name, JobGPUOwner(job), job.MakeRoom)
	if err != nil {
		return err
	}
	defer release()

	sampling := samplingForCell(nil, cellOv)
	engine := info.Engine
	run := BenchmarkRun{
		ID:        newRunID(cell.Attempt),
		JobID:     job.ID,
		CreatedAt: time.Now(),
		Status:    StatusRunning,
		ModelID:   cell.ModelID,
		ModelName: info.DisplayName,
		// No Config: the instance's settings are its own, not the job's.
		// The sampling values the job sent are its overrides.
		BuildID:      info.Build.ID,
		BuildRef:     info.Build.GitRef,
		BuildProfile: info.Build.Profile,
		Build:        info.Build,
		Engine:       &engine,
		GPUs:         GPUSnapshotsFromMetrics(q.env.CurrentMetrics()),
		Preset:       preset.Name,
		PromptTokens: preset.PromptTokens,
		GenTokens:    preset.GenTokens,
	}
	q.store.Save(run)
	cell.BenchmarkRunID = run.ID
	q.store.SaveJob(*job)

	q.runner.Run(ctx, RunConfig{
		Run:        run,
		Preset:     preset,
		RouterURL:  q.env.ProxyURL(),
		RouterName: info.ServedName,
		Instance:   true,
		APIKey:     q.env.ProxyAPIKey(),
		HFRepoID:   info.HFRepoID,
		HFToken:    q.env.HFToken(),
		HFHome:     q.env.HFCacheDir(),
		Sampling:   sampling,
		ServerLog:  func() []string { return q.env.InstanceLog(t) },
	}, nil)

	final, err := q.store.Get(run.ID)
	if err != nil {
		return fmt.Errorf("read back run: %w", err)
	}
	if final.Status != StatusCompleted {
		if final.Error != "" {
			return fmt.Errorf("%s", final.Error)
		}
		return fmt.Errorf("run ended with status %s", final.Status)
	}
	// The instance is still up: what is left on its cards is what it
	// leaves for other use.
	if cards := CardsOnGPUs(q.env.CurrentMetrics(), info.Engine.GPUs); len(cards) > 0 {
		final.Cards = cards
		q.store.Save(*final)
	}
	return nil
}
