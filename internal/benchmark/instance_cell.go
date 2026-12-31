package benchmark

import (
	"context"
	"fmt"
	"log/slog"
)

// activeInstance is the fork, Radiance, Basalt or Strata instance a job's current
// cells measure.
type activeInstance struct {
	set    bool
	key    string
	target Target
	// started is true when this job started the instance, which it then
	// stops again.
	started bool
}

// instanceKey names the instance a target runs on: two models of one
// Radiance or Basalt instance share it, so the instance is started once
// for both. "" for a router target.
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

// runInstanceCell measures one fork, Radiance, Basalt or Strata cell through the
// toolchest's /v1 API. The instance is started the first time one of its
// cells runs (and stopped by the job loop when it moves on); the cell
// holds the instance's GPUs from image and music jobs while it measures.
func (q *JobQueue) runInstanceCell(ctx context.Context, job *BenchmarkJob, cell *JobCell, t Target, active *activeInstance) error {
	preset := GetPreset(cell.Preset)
	if preset.EffectiveSource() == PresetSourceCapability {
		return fmt.Errorf("capability benchmarks need llama.cpp router models; %s is a fork, Radiance, Basalt or Strata model", cell.ModelID)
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
	// Again, now that the instance runs: only then does it say which build
	// it started from, or which context the engine chose.
	if info, err = q.env.ResolveInstance(t); err != nil {
		return err
	}

	release, err := q.env.ClaimInstanceGPUs(ctx, info.Engine.GPUs, job.Name, JobGPUOwner(job), job.MakeRoom)
	if err != nil {
		return err
	}
	defer release()

	sampling := samplingForCell(nil, cellOv)
	engine := info.Engine
	// No Config: the instance's settings are its own, not the job's. The
	// sampling values the job sent are its overrides.
	run := q.newCellRun(job, cell, preset, info.Build)
	run.ModelName, run.Quant, run.Engine = info.DisplayName, info.Quant, &engine

	// The instance is still up when the run ends: what is left on its
	// cards then is what it leaves for other use.
	return q.executeCellRun(ctx, job, cell, RunConfig{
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
		Speech:     info.Speech,
		ServerLog:  func() []string { return q.env.InstanceLog(t) },
	}, func(*BenchmarkRun) []CardMemory {
		return CardsOnGPUs(q.env.CurrentMetrics(), info.Engine.GPUs)
	})
}
