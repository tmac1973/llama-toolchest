package benchmark

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/tmac1973/llama-toolchest/internal/evaluate"
	"github.com/tmac1973/llama-toolchest/internal/models"
	"github.com/tmac1973/llama-toolchest/internal/monitor"
)

// ErrJobAlreadyRunning is returned by Submit when a job is in flight.
var ErrJobAlreadyRunning = errors.New("a benchmark job is already running")

// JobEnv is the integration point the JobRunner needs from outside the
// benchmark package. The api layer implements it against the Server so
// this package stays free of imports for builder / models / process.
type JobEnv interface {
	// CheckBuildRunnable returns nil if the build's binary can satisfy
	// its dynamic-linker dependencies on this host, or an error
	// describing what's missing. Lets the cell loop fail fast on stale
	// builds (e.g. ROCm SONAME bumps that strand older llama-server
	// binaries) instead of restarting the router and watching it crash.
	CheckBuildRunnable(ctx context.Context, buildID string) error

	// EnsureBuildActive switches the router to the build identified by
	// buildID, restarting llama-server when the running build differs.
	// Blocks until the router is reachable.
	//
	// configFollows tells the implementation that the caller will apply
	// a config override immediately afterwards, which restarts the
	// router anyway. It may then record the build and skip its own
	// restart so the pair costs one reload instead of two — the first of
	// which would otherwise serve the previous cell's config on the new
	// build for no purpose.
	//
	// modelIDs are the models the job still has to measure on this build.
	// A router already on buildID is restarted anyway when one of them was
	// turned on after it started, since its preset does not list it yet.
	EnsureBuildActive(ctx context.Context, buildID string, modelIDs []string, configFollows bool) error

	// ResolveModel returns everything the cell needs about a model from
	// the registry (HF repo id for tokenizer, router-served name, saved
	// config to apply overrides on top of, display fields).
	ResolveModel(modelID string) (ModelInfo, error)

	// ResolveModelPath returns the file of an installed model, for a
	// sweep value that names a draft model by its registry ID.
	ResolveModelPath(modelID string) (string, error)

	// ApplyEphemeralConfig makes modelID run under cfg, restarting the
	// router so it takes effect. Implementations must not persist the
	// change: the user's saved config has to survive a job that is
	// cancelled or crashes. Blocks until the router is reachable.
	// base replaces the model's saved config as what cfg is layered
	// onto, so a job measuring a saved profile runs that profile's
	// settings whole. Nil keeps the model's saved config.
	ApplyEphemeralConfig(ctx context.Context, modelID string, cfg ConfigSnapshot, base *models.ModelConfig) error

	// ClaimGPUs prepares the GPUs for one cell measuring modelID under cfg
	// (layered on base, as for ApplyEphemeralConfig). It returns an error
	// when the cell's settings would not fit beside GPU memory set aside
	// for other programs on those GPUs (image and music backends), and
	// otherwise takes the GPUs from anything else that must not run beside
	// a measurement, waiting for it to finish. Who names the job for
	// anyone waiting. release gives the GPUs back to other measurements,
	// but the GPUs stay kept for owner (JobGPUOwner) until ReleaseGPUs:
	// an image or music job waiting for them would otherwise start in the
	// gap before the next cell. makeRoom stops the backends in the way
	// instead, with auto-evict on (BenchmarkJob.MakeRoom).
	ClaimGPUs(ctx context.Context, modelID string, cfg ConfigSnapshot, base *models.ModelConfig, who, owner string, makeRoom bool) (release func(), err error)

	// ReleaseGPUs ends what ClaimGPUs kept for owner, so image and music
	// jobs waiting for those GPUs start. A no-op when nothing is kept.
	ReleaseGPUs(owner string)

	// ClearEphemeralConfig drops any active override and restarts the
	// router onto saved config. Must be a no-op when nothing is active.
	//
	// Eval-stop case: when the job stopped the router for a capability
	// cell via StopRouterForEval, "not running" means THIS job stopped
	// it, not the user — ClearEphemeralConfig restarts the router
	// (restoring the pre-job state) instead of leaving it stopped. Only
	// when the router was already stopped before the job started does
	// the user-stop semantics apply and cleanup leave it stopped.
	ClearEphemeralConfig(ctx context.Context) error

	// ResolveBuild returns the snapshot for buildID. Empty struct means
	// the build no longer exists; the cell will fail.
	ResolveBuild(buildID string) BuildSnapshot

	// CurrentMetrics returns the latest GPU metrics for snapshotting.
	CurrentMetrics() monitor.Metrics

	// RouterURL returns the base URL the runner should target.
	RouterURL() string

	// HFToken returns the configured HuggingFace token (empty when
	// unset). Forwarded to llama-benchy as HF_TOKEN so anonymous
	// rate limiting doesn't sink mid-batch tokenizer fetches.
	HFToken() string

	// HFCacheDir returns a persistent directory for the HuggingFace
	// cache. Forwarded as HF_HOME so the tokenizer downloads once
	// and is reused across every benchmark in a batch.
	HFCacheDir() string

	// StopRouterForEval stops llama-server so an evaluation can own the
	// GPU. It records that THIS JOB stopped a RUNNING router — when the
	// router was already stopped (by the user, before the job) nothing
	// is recorded, so cleanup will not start a server the user had
	// turned off. Idempotent.
	StopRouterForEval(ctx context.Context) error

	// EvalBinary returns the llama-perplexity path for a build, or an
	// error naming the fix ("rebuild") when the build predates the
	// binary's installation.
	EvalBinary(buildID string) (string, error)

	// EnsureEvalData downloads/verifies the dataset for a mode.
	EnsureEvalData(ctx context.Context, mode evaluate.Mode) (path string, err error)

	// ResolveKLReference picks the reference for a model: the override
	// when set, else the largest installed quant (by SizeBytes) sharing
	// the model's HF repo. Returns an error when no distinct candidate
	// exists (the model is the only installed quant of its repo).
	ResolveKLReference(modelID, overrideID string) (ModelInfo, error)

	// EvalFlags builds the complete llama-perplexity flag list for a
	// cell: merges the snapshot onto the model's saved config
	// (applySnapshotToConfig), validates the merged config the same
	// way ApplyEphemeralConfig does (ValidateBatchSizes — a -ub > -b
	// sweep fails with the named message, not the loader's raw error),
	// resolves GPU assignment (resolveGPUAssignment), fills
	// evaluate.SnapshotSubset (plain fields + PlacementFlags via
	// models.GPUPlacementFlags with the build's backend), and returns
	// evaluate.MapConfigFlags's output.
	// The single place config becomes CLI flags — phase 01 step 2.
	EvalFlags(modelID string, snap ConfigSnapshot, buildID string) ([]string, error)

	// EnsureKLBase returns the cached logits path for (reference,
	// dataset, chunks, ctx), generating it first when absent. The
	// progress callback receives plain-language status lines; the
	// runner wires it to the run's ProgressDetail through the store —
	// the same transport performance runs already use — which is what
	// makes generation the overview's "visible job step". Progress
	// SOURCE: the generation's own output is newline-less fragments, so
	// the implementation polls the growing .kld.partial file's size on
	// a ticker and reports "generating reference logits: 2.1 of
	// ~4.6 GiB" against the phase 02 estimate — no output parsing. On
	// failure or cancel the partial is deleted, never cached.
	// Generation takes the reference's own placement, threads and GPU
	// layers — so a large reference is not pushed onto the CPU — but
	// every setting that changes the arithmetic from underTest, the
	// config the comparison cell will run at (EvalReferenceConfig).
	// Both sides must be measured the same way or the difference is
	// not attributable to the compression being studied. Enforces the
	// phase 02 disk guard before generating.
	EnsureKLBase(ctx context.Context, ref ModelInfo, underTest ConfigSnapshot, chunks int, buildID string, progress func(string)) (string, error)

	// EvalEnv returns the KEY=VALUE pairs an evaluation on a build needs
	// so that the devices in EvalFlags are toolchest's GPUs.
	EvalEnv(buildID string) []string

	// RunEval executes one evaluation and returns parsed scores.
	RunEval(ctx context.Context, spec evaluate.Spec) (evaluate.Result, error)

	// MeasuredMemory returns what the model's current load allocated, as
	// llama.cpp reported it while loading. False when nothing was
	// measured: the report appears only at log verbosity 4, and the
	// model may have been loaded before the reader was watching.
	MeasuredMemory(modelID string) (MemorySnapshot, bool)

	// RecentServerLog returns the llama-server log lines still held,
	// oldest first. A failed cell reads it to record what the server
	// said about the failure.
	RecentServerLog() []string

	// ResolveInstance describes a fork, Radiance, Basalt or Strata target for a
	// cell. It fails when the instance, or the model it served, no longer
	// exists.
	ResolveInstance(t Target) (InstanceInfo, error)

	// StartInstance starts the target's instance when it is stopped and
	// waits until it answers. started is true only when this call started
	// it, and may be true with an error: the instance was started and
	// then failed, and must still be stopped. A fork's start first unloads
	// the idle router models on its GPUs.
	StartInstance(ctx context.Context, t Target) (started bool, err error)

	// StopInstance stops the target's instance.
	StopInstance(ctx context.Context, t Target) error

	// ClaimInstanceGPUs holds gpus from image and music jobs for owner,
	// as ClaimGPUs does for a router model. release gives them back to
	// other measurements; they stay kept for owner until ReleaseGPUs.
	ClaimInstanceGPUs(ctx context.Context, gpus []int, who, owner string, makeRoom bool) (release func(), err error)

	// ProxyURL is the toolchest's own address, whose /v1 API sends a
	// fork, Radiance, Basalt or Strata model name to its instance, and ProxyAPIKey
	// the key that API requires ("" when it requires none).
	ProxyURL() string
	ProxyAPIKey() string

	// InstanceLog returns the instance's recent log lines, oldest first.
	InstanceLog(t Target) []string
}

// InstanceInfo is what a fork, Radiance, Basalt or Strata cell needs about its
// target.
type InstanceInfo struct {
	Engine EngineSnapshot
	// Build is the fork build the instance runs; empty for the others.
	Build BuildSnapshot
	// Quant is the quantization of a Strata model, such as "UD_Q4_K_XL" or
	// "Compact"; "" for the others.
	Quant string
	// DisplayName is "<model> · <instance>".
	DisplayName string
	// HFRepoID is the Hugging Face repo llama-benchy reads the tokenizer
	// from.
	HFRepoID string
	// ServedName is the model name requests send.
	ServedName string
	// Speech is set when the instance runs a router model that only
	// speaks. The cell then checks it with a speech request.
	Speech bool
}

// ModelInfo bundles registry data for a single model so the JobRunner
// doesn't have to know about the models package.
type ModelInfo struct {
	ID          string // registry model ID
	HFRepoID    string // model.ModelID — passed to llama-benchy --tokenizer
	Quant       string
	SizeGiB     float64
	SizeBytes   int64          // kept alongside the display-oriented SizeGiB
	FilePath    string         // path to the GGUF on disk
	DisplayName string         // short, human-readable name for the run
	RouterName  string         // identifier the router responds to
	Config      ConfigSnapshot // saved baseline; ConfigOverrides overlay on this
	// SavedConfig is the model's whole live config, which Config is a
	// snapshot of: what a cell measuring the current settings records
	// as its LaunchConfig.
	SavedConfig models.ModelConfig
	// Reasoning is how this model's thinking mode is turned off, detected
	// from its chat template. The recall workload needs it; nothing else
	// does.
	Reasoning ReasoningControl
	// Speech is set when the model only speaks. The cell then checks it
	// with a speech request instead of a chat completion.
	Speech bool
	// DecisionOnly is set for a decision model that makes no text. It
	// answers only on /v1/systemone, so no preset can measure it.
	DecisionOnly bool
}

// JobQueue serializes job execution: only one job runs at a time. Submit
// returns ErrJobAlreadyRunning when the queue is busy.
type JobQueue struct {
	mu      sync.Mutex
	store   *Store
	env     JobEnv
	runner  *Runner
	current *runningJob
	// done holds one channel per job submitted in this process, closed
	// when the job finishes. Wait reads them; a caller that waits on a
	// job this process never ran falls back to the stored status.
	done map[string]chan struct{}
}

type runningJob struct {
	id     string
	cancel context.CancelFunc
	done   chan struct{}
}

// NewJobQueue wires up the queue. The returned queue holds no goroutines
// until Submit is called.
func NewJobQueue(store *Store, env JobEnv) *JobQueue {
	return &JobQueue{
		store:  store,
		env:    env,
		runner: NewRunner(store),
	}
}

// Status returns the currently running job (if any).
func (q *JobQueue) Status() (*BenchmarkJob, bool) {
	q.mu.Lock()
	defer q.mu.Unlock()
	if q.current == nil {
		return nil, false
	}
	job, err := q.store.GetJob(q.current.id)
	if err != nil {
		return nil, false
	}
	return job, true
}

// Submit accepts a new job and starts it in a background goroutine.
// Returns ErrJobAlreadyRunning when another job is in flight.
func (q *JobQueue) Submit(job BenchmarkJob) error {
	// A job run against a read-only store would be recorded in memory only
	// and lost at the next restart.
	if err := q.store.Writable(); err != nil {
		return err
	}
	q.mu.Lock()
	if q.current != nil {
		q.mu.Unlock()
		return ErrJobAlreadyRunning
	}
	if len(job.Cells) == 0 {
		q.mu.Unlock()
		return errors.New("job has no cells")
	}
	job.Status = JobStatusPending
	// The run writes each cell's status as it goes. It gets its own copy
	// of the cells, so the caller can still read the job it passed in (the
	// HTTP handlers answer with it) without a data race.
	job.Cells = slices.Clone(job.Cells)
	q.store.SaveJob(job)

	ctx, cancel := context.WithCancel(context.Background())
	rj := &runningJob{id: job.ID, cancel: cancel, done: make(chan struct{})}
	if q.done == nil {
		q.done = map[string]chan struct{}{}
	}
	q.done[job.ID] = rj.done
	q.current = rj
	q.mu.Unlock()

	go q.run(ctx, job, rj)
	return nil
}

// Wait blocks until the job finishes and returns it as stored. A job
// that already finished, or that this process never ran, returns at once:
// the stored status is the answer either way.
func (q *JobQueue) Wait(ctx context.Context, id string) (*BenchmarkJob, error) {
	q.mu.Lock()
	done := q.done[id]
	q.mu.Unlock()

	if done != nil {
		select {
		case <-done:
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
	return q.store.GetJob(id)
}

// Cancel signals the running job (if it matches id) to stop. It does
// not wait for the cell loop to wind down.
func (q *JobQueue) Cancel(id string) error {
	q.mu.Lock()
	defer q.mu.Unlock()
	if q.current == nil || q.current.id != id {
		return fmt.Errorf("job %s is not running", id)
	}
	q.current.cancel()
	return nil
}

// RetryFailed re-runs only the cells in CellStatusFailed for the given
// job, treating completed cells as already done. The job must not
// currently be running.
func (q *JobQueue) RetryFailed(id string) error {
	job, err := q.store.GetJob(id)
	if err != nil {
		return err
	}
	any := false
	for i := range job.Cells {
		if job.Cells[i].Status == CellStatusFailed {
			job.Cells[i].Status = CellStatusPending
			job.Cells[i].Error = ""
			any = true
		}
	}
	if !any {
		return errors.New("no failed cells to retry")
	}
	return q.Submit(*job)
}

// JobGPUOwner is who keeps the GPUs job's cells claim: its autotune run
// when it is a stage of one, so the GPUs stay kept from one stage to the
// next, and otherwise the job itself.
func JobGPUOwner(job *BenchmarkJob) string {
	if job.AutotuneID != "" {
		return AutotuneGPUOwner(job.AutotuneID)
	}
	return "job:" + job.ID
}

// AutotuneGPUOwner is JobGPUOwner for the stages of autotune run id.
func AutotuneGPUOwner(id string) string { return "autotune:" + id }

// run is the per-job orchestration loop. It assumes job.Cells is already
// ordered builds → models → presets so the prevBuildID amortization
// minimizes router restarts.
func (q *JobQueue) run(ctx context.Context, job BenchmarkJob, rj *runningJob) {
	defer func() {
		q.mu.Lock()
		q.current = nil
		// The channel is closed for whoever is waiting, and dropped: a
		// server that runs jobs for weeks would otherwise keep one per
		// job forever. Wait falls back to the stored status.
		delete(q.done, job.ID)
		q.mu.Unlock()
		close(rj.done)
	}()

	job.Status = JobStatusRunning
	job.StartedAt = time.Now()
	q.store.SaveJob(job)
	slog.Info("benchmark job starting",
		"job", job.ID, "name", job.Name, "cells", len(job.Cells),
		"sweeps", len(job.Sweeps), "has_overrides", job.Overrides != nil)

	var prevBuildID string
	var anyCompleted bool
	var lastApplied appliedConfig
	// The fork, Radiance, Basalt or Strata instance the current cells measure. One
	// this job started is stopped when the job moves on to another target, and
	// at the end (the deferred stop below), so the machine ends as it
	// began.
	var active activeInstance

	// The GPUs the cells claim stay kept until the job ends, and are given
	// back after the router is restored below. An autotune stage leaves
	// them to its run, which has more stages to measure.
	if job.AutotuneID == "" {
		defer q.env.ReleaseGPUs(JobGPUOwner(&job))
	}

	// Whatever ends this job — completion, failure, cancel — the router
	// has to go back to the user's saved config and build. Unconditional:
	// a job with no overrides can still switch builds, and the runner
	// can't see which builds were already active. The implementation
	// no-ops when there is nothing to restore. WithoutCancel because ctx
	// is already dead on the cancel path, which is precisely when
	// restoring matters most.
	defer func() {
		if err := q.env.ClearEphemeralConfig(context.WithoutCancel(ctx)); err != nil {
			slog.Error("failed to restore saved config/build after benchmark job; the router may still be running under benchmark settings",
				"job", job.ID, "error", err)
		}
	}()
	// Registered last so it runs first: an instance this job started
	// gives its GPUs back before the router is restored and before image
	// and music jobs get the GPUs again.
	defer func() { q.stopInstance(context.WithoutCancel(ctx), job.ID, &active) }()

	writeOffs := newWriteOffTracker()

	for i := range job.Cells {
		cell := &job.Cells[i]

		// Already-completed cells (from a prior attempt that's being
		// resumed via RetryFailed) count toward "any completed" but
		// don't re-run.
		if cell.Status == CellStatusCompleted {
			anyCompleted = true
			writeOffs.recordSuccess(cell.SweepValues)
			continue
		}

		if ctx.Err() != nil {
			cell.Status = CellStatusSkipped
			q.store.SaveJob(job)
			continue
		}

		// A setting that has already failed the same way every time it
		// was measured is not measured again.
		if reason, skip := writeOffs.writeOff(cell.SweepValues, anyCompleted); skip {
			cell.Status = CellStatusSkipped
			cell.Error = reason
			q.store.SaveJob(job)
			slog.Info("skipping a cell whose setting has already failed",
				"job", job.ID, "model", cell.ModelID, "sweep", cell.SweepValues)
			continue
		}

		// Leaving an instance: stop it if this job started it, before the
		// next cell needs its GPUs.
		if active.set && active.key != instanceKey(ParseTarget(cell.ModelID)) {
			q.stopInstance(context.WithoutCancel(ctx), job.ID, &active)
		}

		cell.Status = CellStatusRunning
		cell.Attempt++
		cell.Error = ""
		q.store.SaveJob(job)

		cellErr := q.runCell(ctx, &job, cell, &prevBuildID, &lastApplied, &active)

		// A capability cell ran StopRouterForEval (or will on retry), so
		// the router is down and no config is "applied" anymore.
		// Invalidate both caches so the NEXT PERFORMANCE cell
		// unconditionally re-enters EnsureBuildActive/ApplyEphemeralConfig
		// and starts the router back up. Only performance cells ever read
		// those caches — capability cells never call EnsureBuildActive —
		// so consecutive capability cells run back-to-back with the
		// router simply staying stopped: no start/stop churn.
		if GetPreset(cell.Preset).EffectiveSource() == PresetSourceCapability {
			prevBuildID = ""
			lastApplied = appliedConfig{}
		}

		if cellErr != nil {
			cell.Status = CellStatusFailed
			cell.Error = cellErr.Error()
			writeOffs.recordFailure(cell.SweepValues, cell.Error)
			q.store.SaveJob(job)
			slog.Warn("job cell failed", "job", job.ID, "model", cell.ModelID, "build", cell.BuildID, "preset", cell.Preset, "error", cellErr)
			continue
		}

		writeOffs.recordSuccess(cell.SweepValues)
		cell.Status = CellStatusCompleted
		slog.Info("benchmark cell completed",
			"job", job.ID, "model", cell.ModelID, "sweep", cell.SweepValues)
		anyCompleted = true
		q.store.SaveJob(job)
	}

	job.FinishedAt = time.Now()
	switch {
	case ctx.Err() != nil:
		job.Status = JobStatusCanceled
	case anyCompleted:
		job.Status = JobStatusCompleted
	default:
		job.Status = JobStatusFailed
	}
	q.store.SaveJob(job)
}

// runCell drives one (model, build, preset) cell to completion. The
// caller is responsible for setting the cell to running and recording
// the final status; runCell only returns an error or nil.
//
// prevBuildID is updated when this cell's build differs from the
// previous one so the next iteration knows whether a switch already
// happened.
// runSeq disambiguates run IDs. A millisecond timestamp alone collided
// whenever two cells finished inside the same millisecond, and the store
// silently overwrote the earlier run. Sweeps make that far more likely:
// a sampling sweep needs no router restart, so its cells run back to
// back.
var runSeq atomic.Uint64

func newRunID(attempt int) string {
	return fmt.Sprintf("bench-%d-%d-%d", time.Now().UnixMilli(), runSeq.Add(1), attempt)
}

// appliedConfig is what the router is currently running, so consecutive
// cells needing the same thing don't each pay for a reload. Comparable
// by design — ConfigSnapshot is all scalars.
//
// The build is part of it. Keying on (model, config) alone meant two
// cells on different builds with identical config compared equal, the
// apply was skipped, and — since the build switch now defers its restart
// to that apply — the router never switched at all. The second cell then
// measured the previous build while recording the new one.
type appliedConfig struct {
	modelID string
	buildID string
	cfg     ConfigSnapshot
}

// modelsToMeasureOn lists, once each and in cell order, the models of
// the performance cells on buildID that have not completed yet: the ones
// the router has to serve for the rest of the job on that build.
// EnsureBuildActive runs only when the build changes, so it needs them
// all, not just the current cell's.
func (job *BenchmarkJob) modelsToMeasureOn(buildID string) []string {
	var out []string
	for _, c := range job.Cells {
		if c.BuildID != buildID || c.Status == CellStatusCompleted ||
			GetPreset(c.Preset).EffectiveSource() == PresetSourceCapability ||
			slices.Contains(out, c.ModelID) {
			continue
		}
		out = append(out, c.ModelID)
	}
	return out
}

func (q *JobQueue) runCell(ctx context.Context, job *BenchmarkJob, cell *JobCell, prevBuildID *string, lastApplied *appliedConfig, active *activeInstance) error {
	// Logged before anything can fail, so a failure is always preceded by
	// the cell it belongs to.
	slog.Info("benchmark cell starting",
		"job", job.ID, "model", cell.ModelID, "build", cell.BuildID,
		"preset", cell.Preset, "sweep", cell.SweepValues)

	// A fork, Radiance, Basalt or Strata model never touches the router: no build
	// switch, no registry model, no config apply. prevBuildID stays as it
	// is.
	if t := ParseTarget(cell.ModelID); t.IsInstance() {
		return q.runInstanceCell(ctx, job, cell, t, active)
	}

	// Resolved before the build switch so EnsureBuildActive can be told
	// whether a config apply follows it. Fixed overrides form the
	// baseline; this cell's swept values win over them.
	cellOv, err := CellOverrides(job.Overrides, cell.SweepValues)
	if err != nil {
		return fmt.Errorf("resolve cell overrides: %w", err)
	}

	preset := GetPreset(cell.Preset)
	isCapability := preset.EffectiveSource() == PresetSourceCapability

	// The saved profile this cell measures from, if any. A cell with one
	// always applies its config, even with no overrides.
	bp, err := job.cellProfile(*cell)
	if err != nil {
		return err
	}

	// The runnable check applies to every cell; starting the router is
	// performance-only. The two used to share one build-change guard,
	// split so a capability cell verifies the build but never calls
	// EnsureBuildActive — starting llama-server just to stop it again
	// would add a full router restart + health wait between every pair
	// of consecutive capability cells.
	if cell.BuildID != *prevBuildID {
		if err := q.env.CheckBuildRunnable(ctx, cell.BuildID); err != nil {
			return fmt.Errorf("build %s not runnable on this host: %w", cell.BuildID, err)
		}
	}
	if !isCapability && cell.BuildID != *prevBuildID {
		if err := q.env.EnsureBuildActive(ctx, cell.BuildID, job.modelsToMeasureOn(cell.BuildID), cellOv != nil || bp != nil); err != nil {
			return fmt.Errorf("activate build %s: %w", cell.BuildID, err)
		}
		*prevBuildID = cell.BuildID
	}

	if isCapability {
		return q.runCapabilityCell(ctx, job, cell, preset, cellOv, bp)
	}

	modelInfo, err := q.env.ResolveModel(cell.ModelID)
	if err != nil {
		return fmt.Errorf("resolve model %s: %w", cell.ModelID, err)
	}
	buildSnap := q.env.ResolveBuild(cell.BuildID)
	if buildSnap.ID == "" {
		return fmt.Errorf("build %s no longer exists — it may have been deleted or replaced since this job was created", cell.BuildID)
	}

	// A job measuring from a saved profile starts from that profile, not
	// from the model's live config: the live config may have been edited
	// since, and must not be what the numbers describe.
	baseSnap := modelInfo.Config
	var baseConfig *models.ModelConfig
	if bp != nil {
		baseSnap = SnapshotFromConfig(bp.Config, bp.Name, false)
		cfgCopy := bp.Config
		baseConfig = &cfgCopy
	}
	cfg := markProfileEdited(ApplyOverrides(baseSnap, cellOv), baseSnap)
	// A spec value may name its draft file by model ID; turn it into the
	// path the launch reads before anything is applied or recorded. Only
	// a file the cell itself named is touched: the model's own draft
	// model must not be moved into the MTP slot by a cell that merely
	// switched the method.
	if cellOv != nil && cellOv.DraftModelPath != nil {
		if err := resolveSnapshotDraftFile(&cfg, q.env.ResolveModelPath); err != nil {
			return err
		}
	}

	// Before the router restarts with these settings: they must fit beside
	// the memory reserved on their GPUs, and nothing else may run on those
	// GPUs while they are measured.
	release, err := q.env.ClaimGPUs(ctx, cell.ModelID, cfg, baseConfig, job.Name, JobGPUOwner(job), job.MakeRoom)
	if err != nil {
		return err
	}
	defer release()

	// Make the merged config real before measuring anything. Without
	// this the cell benchmarks the model's saved config and then records
	// cfg, which is how overrides silently produced mislabeled results.
	//
	// Costs a router restart. At a build boundary EnsureBuildActive
	// deferred its own restart to this one, so the pair costs a single
	// reload rather than two — the first of which would have served the
	// previous cell's config on the new build for no purpose.
	//
	// Sweeping a value that only affects the request (sampling) must not
	// pay for a reload, and consecutive cells that share a config (e.g.
	// several presets under one sweep point) only need one.
	// A job measuring a profile applies it even when a cell overrides
	// nothing: that cell is the baseline, and the baseline has to be the
	// profile rather than whatever the live config happens to be.
	if cellOv != nil || bp != nil {
		want := appliedConfig{modelID: cell.ModelID, buildID: cell.BuildID, cfg: cfg}
		if *lastApplied != want {
			if err := q.env.ApplyEphemeralConfig(ctx, cell.ModelID, cfg, baseConfig); err != nil {
				return fmt.Errorf("apply config overrides for %s: %w", cell.ModelID, err)
			}
			*lastApplied = want
		} else {
			slog.Info("reusing the running config; no reload needed",
				"model", cell.ModelID, "sweep", cell.SweepValues)
		}
	}

	run := q.newCellRun(job, cell, preset, buildSnap)
	run.ModelName = modelInfo.DisplayName
	run.Quant, run.SizeGiB = modelInfo.Quant, modelInfo.SizeGiB
	run.Config, run.LaunchConfig = cfg, launchConfig(modelInfo, baseConfig, cfg)
	run.SweepValues, run.StartingPoint = cell.SweepValues, startingPoint(bp)

	// The model is still loaded when the run ends: what is left on each
	// card then is what these settings leave for normal use.
	return q.executeCellRun(ctx, job, cell, RunConfig{
		Run:          run,
		Preset:       preset,
		RouterURL:    q.env.RouterURL(),
		RouterName:   modelInfo.RouterName,
		HFRepoID:     modelInfo.HFRepoID,
		HFToken:      q.env.HFToken(),
		HFHome:       q.env.HFCacheDir(),
		Sampling:     samplingForCell(bp, cellOv),
		Reasoning:    modelInfo.Reasoning,
		Speech:       modelInfo.Speech,
		DecisionOnly: modelInfo.DecisionOnly,
		Memory:       q.env.MeasuredMemory,
		ServerLog:    q.env.RecentServerLog,
	}, func(final *BenchmarkRun) []CardMemory {
		return CardsInUse(q.env.CurrentMetrics(), final.Config)
	})
}

// newCellRun is a cell's run as it starts: the fields every kind of cell
// fills the same way. The caller adds the model and its settings.
func (q *JobQueue) newCellRun(job *BenchmarkJob, cell *JobCell, preset Preset, build BuildSnapshot) BenchmarkRun {
	return BenchmarkRun{
		ID:           newRunID(cell.Attempt),
		JobID:        job.ID,
		CreatedAt:    time.Now(),
		Status:       StatusRunning,
		ModelID:      cell.ModelID,
		BuildID:      build.ID,
		BuildRef:     build.GitRef,
		BuildProfile: build.Profile,
		Build:        build,
		GPUs:         GPUSnapshotsFromMetrics(q.env.CurrentMetrics()),
		Preset:       preset.Name,
		PromptTokens: preset.PromptTokens,
		GenTokens:    preset.GenTokens,
	}
}

// executeCellRun saves rc.Run as the cell's run, runs it, and reports how
// it ended: nil when it completed, else its error. On a completed run,
// cardsLeft gives the memory left on the cards while the model is still
// loaded; the run keeps it when there is any.
func (q *JobQueue) executeCellRun(ctx context.Context, job *BenchmarkJob, cell *JobCell, rc RunConfig, cardsLeft func(*BenchmarkRun) []CardMemory) error {
	q.store.Save(rc.Run)
	cell.BenchmarkRunID = rc.Run.ID
	q.store.SaveJob(*job)

	q.runner.Run(ctx, rc, nil)

	final, err := q.store.Get(rc.Run.ID)
	if err != nil {
		return fmt.Errorf("read back run: %w", err)
	}
	if final.Status != StatusCompleted {
		if final.Error != "" {
			return errors.New(final.Error)
		}
		return fmt.Errorf("run ended with status %s", final.Status)
	}
	if cards := cardsLeft(final); len(cards) > 0 {
		final.Cards = cards
		q.store.Save(*final)
	}
	return nil
}

// runCapabilityCell drives one capability cell (a preset whose
// EffectiveSource is "capability") to completion: llama-perplexity runs
// directly against the model, so the router is stopped for the cell's
// duration.
//
// Deliberately unlike the performance path, which creates its run last,
// the run is created and saved FIRST (status running): the KL base
// generation's progress lands on the run's ProgressDetail, which must
// exist and be stored before generation starts. The performance path
// finalizes its run inside Runner.Run, which this branch bypasses — so
// this branch owns the run's WHOLE lifecycle explicitly, on every exit:
//
//   - any sub-step failure (a: binary, b: dataset, c: reference
//     resolve/generation, e: flags, f: eval) sets StatusFailed + Error
//     and saves;
//   - success (f) sets StatusCompleted and saves;
//   - the reference-model skip (c) DELETES the pre-created run and
//     clears cell.BenchmarkRunID, restoring "skipped cell has no run".
//
// No exit may leave a stored StatusRunning run: the run list renders
// those as live and retry would orphan them.
func (q *JobQueue) runCapabilityCell(ctx context.Context, job *BenchmarkJob, cell *JobCell, preset Preset, cellOv *ConfigOverrides, bp *BaseProfile) error {
	modelInfo, err := q.env.ResolveModel(cell.ModelID)
	if err != nil {
		return fmt.Errorf("resolve model %s: %w", cell.ModelID, err)
	}
	buildSnap := q.env.ResolveBuild(cell.BuildID)
	if buildSnap.ID == "" {
		return fmt.Errorf("build %s no longer exists — it may have been deleted or replaced since this job was created", cell.BuildID)
	}

	// The recorded config and the flags that ran share this one source:
	// the same snapshot goes on the run and into EvalFlags, which is
	// what makes a swept gpu_assign measurably reach llama-perplexity —
	// the config-fidelity criterion. EvalConfigSnapshot, not
	// applyOverrides: an evaluation defaults to an f16 KV cache so its
	// score is comparable, unless the job asked for a specific one.
	//
	// A cell measuring a saved profile evaluates the profile's settings,
	// not the model's current ones, for the same reason as runCell.
	baseSnap := modelInfo.Config
	var baseConfig *models.ModelConfig
	if bp != nil {
		baseSnap = SnapshotFromConfig(bp.Config, bp.Name, false)
		cfgCopy := bp.Config
		baseConfig = &cfgCopy
	}
	cfg := markProfileEdited(EvalConfigSnapshot(baseSnap, cellOv), baseSnap)
	release, err := q.env.ClaimGPUs(ctx, cell.ModelID, cfg, baseConfig, job.Name, JobGPUOwner(job), job.MakeRoom)
	if err != nil {
		return err
	}
	defer release()

	run := q.newCellRun(job, cell, preset, buildSnap)
	run.ModelName = modelInfo.DisplayName
	run.Quant, run.SizeGiB = modelInfo.Quant, modelInfo.SizeGiB
	run.Config, run.LaunchConfig = cfg, launchConfig(modelInfo, baseConfig, cfg)
	run.SweepValues, run.StartingPoint = cell.SweepValues, startingPoint(bp)
	// A capability run has no token counts: llama-perplexity reads its
	// dataset, not the preset's prompt.
	run.PromptTokens, run.GenTokens = nil, 0
	q.store.Save(run)
	cell.BenchmarkRunID = run.ID
	q.store.SaveJob(*job)

	fail := func(format string, args ...any) error {
		run.Status = StatusFailed
		run.Error = fmt.Sprintf(format, args...)
		run.ProgressDetail = ""
		q.store.Save(run)
		return errors.New(run.Error)
	}

	// a. The build must carry the evaluation binary. Missing means the
	// build predates the binary's installation; the message names the
	// fix.
	binary, err := q.env.EvalBinary(cell.BuildID)
	if err != nil {
		return fail("capability cell cannot run: %v", err)
	}

	// d. Stop the router before any GPU work. Dataset downloads don't
	// need it, but base generation and the eval do; stopping early keeps
	// the ordering simple and the window deterministic.
	if err := q.env.StopRouterForEval(ctx); err != nil {
		return fail("stop the router for the evaluation: %v", err)
	}

	// b. The dataset the mode runs over, downloaded/verified on first
	// use.
	datasetPath, err := q.env.EnsureEvalData(ctx, preset.EvalMode)
	if err != nil {
		return fail("prepare the %s dataset: %v", preset.EvalMode, err)
	}

	// c. KL only: resolve the reference (the job's override when set,
	// else the largest installed quant of the model's own repo) and make
	// sure its cached logits exist.
	var klBasePath, referenceIdentity, referenceLabel string
	if preset.EvalMode == evaluate.ModeKLDiv {
		ref, err := q.env.ResolveKLReference(cell.ModelID, job.KLReference)
		if err != nil {
			return fail("resolve the KL reference for %s: %v", modelInfo.DisplayName, err)
		}
		if ref.ID == cell.ModelID {
			// The reference model's own cell (the largest quant's own
			// cell in an all-quants job — the flagship flow): its answer
			// is known (zero), so an expensive eval is waste, and a
			// refusal would break the primary use case. Skip, don't
			// fail: mark completed with a reason, delete the
			// pre-created run, and keep the cell run-free.
			//
			// Deliberately NOT CellStatusSkipped — that status means
			// "job canceled before this cell ran" and such cells are
			// re-run on retry, which is correct for them and wrong for
			// a reference cell. NOT a reuse of Error either (retry and
			// error-styling collisions). Completed-with-reason means the
			// existing loop short-circuit, retry selection, and the
			// Done/Total counting all behave with zero changes.
			cell.SkipReason = "this is the reference model — its difference from itself is zero"
			if err := q.store.Delete(run.ID); err != nil {
				slog.Warn("failed to delete the pre-created run for a skipped reference cell",
					"job", job.ID, "run", run.ID, "error", err)
			}
			cell.BenchmarkRunID = ""
			q.store.SaveJob(*job)
			return nil
		}
		referenceIdentity = ref.ID
		// The ID is the stable identity; the label is what the score
		// cell reads out. Without it every KL result renders as
		// "(vs unsloth--Qwen3.5-9B-MTP-GGUF--Qwen3.5-9B-IQ4_NL)".
		referenceLabel = ref.DisplayName
		if ref.Quant != "" {
			referenceLabel += " (" + ref.Quant + ")"
		}
		// Generation runs with the reference model loaded (the router is
		// already stopped — the d ordering above). Its progress lands on
		// the stored run's ProgressDetail through the store, the same
		// transport performance runs use.
		// cfg, not the reference's own config: both sides of the
		// comparison must be measured the same way (EvalReferenceConfig).
		klBasePath, err = q.env.EnsureKLBase(ctx, ref, cfg, preset.EvalChunks, cell.BuildID, func(line string) {
			run.ProgressDetail = line
			q.store.Save(run)
		})
		if err != nil {
			return fail("KL reference logits for %s: %v", ref.DisplayName, err)
		}
	}

	// e. The complete flag list for this cell's config: the single place
	// config becomes CLI flags.
	flags, err := q.env.EvalFlags(cell.ModelID, cfg, cell.BuildID)
	if err != nil {
		return fail("build the evaluation flags: %v", err)
	}

	// f. Run the evaluation and land the parsed scores on the run.
	// Timings fields stay zero; the detail view renders them as absent.
	evalStart := time.Now()
	spec := evaluate.Spec{
		Binary:      binary,
		ModelPath:   modelInfo.FilePath,
		Mode:        preset.EvalMode,
		DatasetPath: datasetPath,
		Tasks:       preset.EvalTasks,
		Chunks:      preset.EvalChunks,
		KLBasePath:  klBasePath,
		Flags:       flags,
		Env:         q.env.EvalEnv(cell.BuildID),
	}
	result, err := q.env.RunEval(ctx, spec)
	if err != nil {
		// The engine's error already carries the tail of the tool's
		// output — keep it in the run's error.
		return fail("%s: %v", preset.EvalMode, err)
	}

	// EvalScores is an alias for evaluate.Result, so the engine's output
	// IS the stored value — no field-by-field copy to fall out of step
	// with the schema. Only the reference identity is the runner's to
	// add.
	result.Reference = referenceIdentity
	result.ReferenceLabel = referenceLabel
	run.Eval = &result
	if w := evalComparabilityWarning(cfg); w != "" {
		run.Warnings = append(run.Warnings, w)
	}
	run.Status = StatusCompleted
	// From when the EVALUATION started, not from when the cell's run
	// record was created: dataset download and reference-logits
	// generation happen in between and can take longer than the
	// evaluation itself, which would make the recorded duration a
	// measure of the prep rather than the work.
	run.DurationMs = time.Since(evalStart).Milliseconds()
	run.ProgressDetail = ""
	q.store.Save(run)
	return nil
}

// launchConfig is the BenchmarkRun.LaunchConfig of a cell: cfg laid over
// base, the profile copy the cell measures, or over the model's live
// config when base is nil.
func launchConfig(m ModelInfo, base *models.ModelConfig, cfg ConfigSnapshot) *models.ModelConfig {
	from := m.SavedConfig
	if base != nil {
		from = *base
	}
	out := ApplySnapshotToConfig(from, cfg)
	return &out
}

// startingPoint is the BenchmarkRun.StartingPoint of a cell measured
// from bp (nil for the model's current settings).
func startingPoint(bp *BaseProfile) string {
	if bp != nil {
		return StartingPointProfile
	}
	return StartingPointCurrent
}

// samplingForCell is the sampling a cell's requests carry: the job's
// overrides, or the profile being measured when it has values and the
// job does not. A profile's sampling is part of what is being measured —
// speculative decoding accepts fewer drafts at a high temperature — so a
// job started from one must not send the live config's values instead.
func samplingForCell(bp *BaseProfile, o *ConfigOverrides) SamplingParams {
	s := samplingFromOverrides(o)
	if bp == nil {
		return s
	}
	c := bp.Config
	if s.Temperature == nil {
		s.Temperature = c.Temperature
	}
	if s.TopP == nil {
		s.TopP = c.TopP
	}
	if s.TopK == nil {
		s.TopK = c.TopK
	}
	if s.MinP == nil {
		s.MinP = c.MinP
	}
	if s.RepeatPenalty == nil {
		s.RepeatPenalty = c.RepeatPenalty
	}
	return s
}

// samplingFromOverrides extracts the per-request generation settings
// from a job's overrides. These deliberately bypass ConfigSnapshot:
// llama-server takes them per chat-completion request, not from the
// preset INI, so they travel with the benchmark request instead of the
// router config. Previously they were accepted by the form, persisted,
// and then dropped on the floor.
func samplingFromOverrides(o *ConfigOverrides) SamplingParams {
	if o == nil {
		return SamplingParams{}
	}
	return SamplingParams{
		Temperature:   o.Temperature,
		TopP:          o.TopP,
		TopK:          o.TopK,
		MinP:          o.MinP,
		RepeatPenalty: o.RepeatPenalty,
	}
}

// applyOverrides returns base with non-nil ConfigOverrides fields
// applied on top. A nil overrides argument returns base unchanged.
// resolveSnapshotDraftFile turns a draft file named by a model ID into
// its path, on the snapshot rather than a config: the same rule as
// ResolveDraftFile, which the profile-saving path uses.
func resolveSnapshotDraftFile(cfg *ConfigSnapshot, resolve func(id string) (string, error)) error {
	tmp := models.ModelConfig{SpecType: cfg.SpecType, DraftModelPath: cfg.DraftModelPath, MtpPath: cfg.MtpPath}
	if err := ResolveDraftFile(&tmp, resolve); err != nil {
		return err
	}
	cfg.DraftModelPath, cfg.MtpPath = tmp.DraftModelPath, tmp.MtpPath
	return nil
}

// EvalConfigSnapshot returns the config a CAPABILITY cell runs at:
// applyOverrides, then the KV cache type reset to the default f16
// unless the job asked for a specific one.
//
// A quantized KV cache changes the answer, not the speed. Inheriting a
// model's saved kv_cache_quant would mean every perplexity figure this
// tool produces was measured through whatever cache type the user
// happened to pick for chat — and those numbers are presented, in the
// preset descriptions and the help page, as comparable to llama.cpp's
// published wikitext-2 figures, which are not. So the evaluation
// default is f16 and the measurement is comparable.
//
// Sweeping or fixing kv_cache_quant still works and still reaches the
// command line: an explicit override is the user asking to measure that
// cache type's quality cost, which is a good question. The rule is only
// that they have to ask.
//
// The returned snapshot is what the run RECORDS as well as what runs,
// so the detail view's KV Quant column shows the cache the score was
// actually measured through.
func EvalConfigSnapshot(base ConfigSnapshot, overrides *ConfigOverrides) ConfigSnapshot {
	cfg := ApplyOverrides(base, overrides)
	if overrides == nil || overrides.KVCacheQuant == nil {
		cfg.KVCacheQuant = ""
	}
	return cfg
}

// evalComparabilityWarning returns the note to attach to a capability
// run whose settings make its score incomparable to figures measured
// elsewhere, or "" when there is nothing to say.
//
// Today that is a compressed KV cache. An evaluation defaults to f16
// (EvalConfigSnapshot) precisely so scores stay comparable, and a job
// that sets kv_cache_quant is taken as asking to measure that cache
// type's quality cost. The trap is that someone reusing their everyday
// chat settings in a benchmark job is not asking that question at all,
// and would otherwise get a number that looks publishable and is not.
// The run says so rather than leaving the reader to notice the config
// column.
func evalComparabilityWarning(cfg ConfigSnapshot) string {
	if cfg.KVCacheQuant == "" {
		return ""
	}
	return fmt.Sprintf(
		"This score was measured with a compressed short-term memory cache (kv_cache_quant = %s), not the uncompressed f16 the evaluations default to. "+
			"That changes the answer, not just the speed, so this number is NOT comparable to published figures or to scores from runs that used f16. "+
			"It is still valid for comparing against other runs that used %s. Remove kv_cache_quant from the job to get a comparable score.",
		cfg.KVCacheQuant, cfg.KVCacheQuant)
}

// EvalReferenceConfig returns the config the KL REFERENCE is measured
// at: the reference model's own placement and performance settings,
// with every setting that changes the ARITHMETIC taken from the model
// under test instead.
//
// Both sides of a KL comparison have to be measured the same way, or
// the difference is not attributable to the compression being studied.
// The reference logits were previously generated at the reference's own
// settings while the comparison ran at the cell's, so a job that set a
// compressed KV cache produced a number mixing two effects — the weight
// compression the user asked about, and a memory-cache difference
// between the two sides — with nothing saying so.
//
// Placement, thread count and GPU layers stay with the reference: they
// decide where and how fast it runs, not what it computes, and a large
// reference must not be pushed onto the CPU because the model under
// test was configured for a smaller card.
func EvalReferenceConfig(ref, underTest ConfigSnapshot) ConfigSnapshot {
	out := ref
	out.KVCacheQuant = underTest.KVCacheQuant
	out.FlashAttention = underTest.FlashAttention
	out.BatchSize = underTest.BatchSize
	out.UBatchSize = underTest.UBatchSize
	return out
}

// ApplyOverrides is applyOverrides for callers outside this package: it
// layers a job cell's overrides onto a config snapshot.
func ApplyOverrides(base ConfigSnapshot, overrides *ConfigOverrides) ConfigSnapshot {
	if overrides == nil {
		return base
	}
	out := base
	if overrides.GPULayers != nil {
		out.GPULayers = *overrides.GPULayers
	}
	if overrides.ContextSize != nil {
		out.ContextSize = *overrides.ContextSize
	}
	if overrides.Threads != nil {
		out.Threads = *overrides.Threads
	}
	if overrides.BatchSize != nil {
		out.BatchSize = *overrides.BatchSize
	}
	if overrides.UBatchSize != nil {
		out.UBatchSize = *overrides.UBatchSize
	}
	if overrides.CPUMoE != nil {
		out.CPUMoE = *overrides.CPUMoE
	}
	if overrides.MoECacheMiB != nil {
		out.MoECacheMiB = *overrides.MoECacheMiB
	}
	if overrides.MoECacheCPUShare != nil {
		out.MoECacheCPUShare = *overrides.MoECacheCPUShare
	}
	if overrides.SplitMode != nil {
		out.SplitMode = *overrides.SplitMode
	}
	if overrides.FlashAttention != nil {
		out.FlashAttention = *overrides.FlashAttention
	}
	if overrides.KVCacheQuant != nil {
		out.KVCacheQuant = *overrides.KVCacheQuant
	}
	if overrides.DirectIO != nil {
		out.DirectIO = *overrides.DirectIO
	}
	if overrides.GPUAssign != nil {
		out.GPUAssign = *overrides.GPUAssign
	}
	if overrides.TensorSplit != nil {
		out.TensorSplit = *overrides.TensorSplit
	}
	if overrides.SpecType != nil {
		out.SpecType = *overrides.SpecType
	}
	if overrides.DraftModelPath != nil {
		out.DraftModelPath = *overrides.DraftModelPath
	}
	if overrides.DraftKVCacheQuant != nil {
		out.DraftKVCacheQuant = *overrides.DraftKVCacheQuant
	}
	if overrides.DraftMax != nil {
		out.DraftMax = *overrides.DraftMax
	}
	if overrides.DraftMin != nil {
		out.DraftMin = *overrides.DraftMin
	}
	if overrides.DraftPMin != nil {
		out.DraftPMin = *overrides.DraftPMin
	}
	if overrides.DraftSampling != nil {
		out.DraftSampling = *overrides.DraftSampling
	}
	if overrides.DraftUBatchSize != nil {
		out.DraftUBatchSize = *overrides.DraftUBatchSize
	}
	if overrides.NgramSizeN != nil {
		out.NgramSizeN = *overrides.NgramSizeN
	}
	if overrides.NgramSizeM != nil {
		out.NgramSizeM = *overrides.NgramSizeM
	}
	if overrides.SpecAssist != nil {
		out.SpecAssist = *overrides.SpecAssist
	}
	if overrides.AssistNMax != nil {
		out.AssistNMax = *overrides.AssistNMax
	}
	if overrides.AssistNMin != nil {
		out.AssistNMin = *overrides.AssistNMin
	}
	if overrides.AssistNMatch != nil {
		out.AssistNMatch = *overrides.AssistNMatch
	}
	if overrides.AssistSizeN != nil {
		out.AssistSizeN = *overrides.AssistSizeN
	}
	if overrides.AssistSizeM != nil {
		out.AssistSizeM = *overrides.AssistSizeM
	}
	if overrides.AssistMinHits != nil {
		out.AssistMinHits = *overrides.AssistMinHits
	}
	if overrides.PLEMode != nil {
		out.PLEMode = *overrides.PLEMode
	}
	if overrides.ExtraFlags != nil {
		out.ExtraFlags = *overrides.ExtraFlags
	}
	// Not normalised here: a job stored before speculative decoding had
	// two slots carries a draftless mode in SpecType with its settings in
	// the legacy fields, and the snapshot keeps that shape verbatim —
	// it is a record of what was requested. models.NormalizeSpec runs on
	// the launch path (specDecodingParams), so such a job launches
	// exactly as it always did without its stored history being rewritten.
	return out
}

// ExpandCells builds the cell matrix in builds → models → presets order.
// Builds is the outermost dimension specifically so EnsureBuildActive
// fires at most once per build per job.
func ExpandCells(modelIDs, buildIDs, presets []string) []JobCell {
	return ExpandCellsWithSweeps(modelIDs, buildIDs, presets, nil)
}

// ExpandCellsWithSweeps builds the cell matrix over the three fixed axes
// plus one axis per sweep, ordered builds → models → sweep combinations
// → presets.
//
// The ordering is about restart cost. Builds stay outermost so
// EnsureBuildActive fires at most once per build. Sweep combinations sit
// above presets because changing a swept config value forces a router
// reload while changing preset does not — so every preset for a given
// config runs before the config changes again. Reversing those two would
// multiply reloads by the preset count.
//
// Capability presets collapse: a capability cell runs only what
// MapConfigFlags lets through, so when the job's sweeps vary parameters
// that never reach the evaluation, each capability preset gets ONE cell
// per distinct eval-reaching configuration, not one per swept value —
// duplicate expensive cells reporting different labels for identical
// runs is the mislabeled-results failure this package guards against
// elsewhere. Performance presets keep the full fan-out from the same
// job.
//
// Capability cells are also GROUPED LAST within each (build, model),
// for the same restart-cost reason the rest of the ordering exists: a
// capability cell stops the router and a performance cell needs it up,
// so interleaving them pays a full stop-load-health-wait cycle at every
// switch. Emitting them in two runs means a mixed job crosses that line
// once per model instead of once per sweep combination.
func ExpandCellsWithSweeps(modelIDs, buildIDs, presets []string, sweeps []SweepAxis) []JobCell {
	return ExpandCellsWithStarts(modelIDs, nil, buildIDs, presets, sweeps)
}

// ExpandCellsWithStarts is ExpandCellsWithSweeps with each model measured
// from one or more starting points: starts maps a model ID to profile
// names, "" meaning the model's current settings. A model missing from
// starts (or a nil map) has only its current settings.
//
// A model's performance cells are grouped by starting point, so the
// router reloads once per profile on each build rather than once per
// cell. Capability cells still come last in the (build, model) group.
//
// Fork, Radiance, Basalt and Strata models (instance targets) follow every router
// cell, in the order listed, one cell per preset with no build, starting point
// or sweep values: none of those reach an instance. Putting them last
// means no router restart follows an instance cell, and each instance's
// cells sit together, so it is started and stopped once.
func ExpandCellsWithStarts(modelIDs []string, starts map[string][]string, buildIDs, presets []string, sweeps []SweepAxis) []JobCell {
	combos := sweepCombinations(sweeps)
	var routerIDs, instanceIDs []string
	for _, m := range modelIDs {
		if IsInstanceID(m) {
			instanceIDs = append(instanceIDs, m)
		} else {
			routerIDs = append(routerIDs, m)
		}
	}
	// The models of one instance go together, in the order the instance
	// first appears, so it is not stopped and started again
	// between them.
	first := map[string]int{}
	for i, m := range instanceIDs {
		if _, ok := first[instanceKey(ParseTarget(m))]; !ok {
			first[instanceKey(ParseTarget(m))] = i
		}
	}
	slices.SortStableFunc(instanceIDs, func(a, b string) int {
		return cmp.Compare(first[instanceKey(ParseTarget(a))], first[instanceKey(ParseTarget(b))])
	})
	cells := make([]JobCell, 0, len(buildIDs)*len(routerIDs)*len(combos)*len(presets)+len(instanceIDs)*len(presets))
	for _, b := range buildIDs {
		for _, m := range routerIDs {
			// One emitted eval config per capability preset for this
			// (model, build, starting point): the first combo carrying a
			// given eval-reaching configuration wins, later combos
			// collapse onto it.
			emitted := map[string]bool{}
			var capabilityCells []JobCell
			for _, start := range StartsFor(starts, m) {
				for _, combo := range combos {
					for _, p := range presets {
						cell := JobCell{
							ModelID: m,
							BuildID: b,
							Preset:  p,
							Profile: start,
							Status:  CellStatusPending,
						}
						if GetPreset(p).EffectiveSource() == PresetSourceCapability {
							key := start + "\x00" + capabilityComboKey(p, combo)
							if emitted[key] {
								continue
							}
							emitted[key] = true
							// Record only the eval-reaching values: the
							// cell ran at those and only those, and two
							// cells that differ in the excluded axes would
							// be byte-identical invocations.
							for k, v := range combo {
								if f, ok := LookupSweepField(k); ok && f.AffectsEval {
									if cell.SweepValues == nil {
										cell.SweepValues = map[string]string{}
									}
									cell.SweepValues[k] = v
								}
							}
							// Held back to the end of this (build, model) group
							// so the router boundary is crossed once.
							capabilityCells = append(capabilityCells, cell)
							continue
						} else if len(combo) > 0 {
							// Copy: every cell owns its own map.
							cell.SweepValues = make(map[string]string, len(combo))
							for k, v := range combo {
								cell.SweepValues[k] = v
							}
						}
						cells = append(cells, cell)
					}
				}
			}
			cells = append(cells, capabilityCells...)
		}
	}
	for _, m := range instanceIDs {
		for _, p := range presets {
			cells = append(cells, JobCell{ModelID: m, Preset: p, Status: CellStatusPending})
		}
	}
	return cells
}

// StartsFor returns the starting points a model is measured from: its
// entry in starts, or only its current settings ("") when it has none.
func StartsFor(starts map[string][]string, modelID string) []string {
	if s := starts[modelID]; len(s) > 0 {
		return s
	}
	return []string{""}
}

// capabilityComboKey renders a combo's eval-reaching point, namespaced by
// preset, so the collapse dedups per capability preset. Unreachable sweep
// fields are ignored by construction — the key IS the set of values that
// reach the evaluation command line.
func capabilityComboKey(preset string, combo map[string]string) string {
	if len(combo) == 0 {
		return preset
	}
	names := make([]string, 0, len(combo))
	for k := range combo {
		if f, ok := LookupSweepField(k); ok && f.AffectsEval {
			names = append(names, k)
		}
	}
	sort.Strings(names)
	var b strings.Builder
	b.WriteString(preset)
	for _, n := range names {
		b.WriteString(";")
		b.WriteString(n)
		b.WriteString("=")
		b.WriteString(combo[n])
	}
	return b.String()
}

// sweepCombinations returns the Cartesian product of the sweep axes as
// field→value maps. With no sweeps it returns a single empty
// combination, so the caller's loop runs exactly once and unswept jobs
// expand exactly as before.
//
// Axes are sorted by field name so cell order is deterministic across
// runs regardless of how the form serialized them.
func sweepCombinations(sweeps []SweepAxis) []map[string]string {
	ordered := make([]SweepAxis, 0, len(sweeps))
	for _, s := range sweeps {
		if len(s.Values) > 0 {
			ordered = append(ordered, s)
		}
	}
	// Axes processed first vary slowest. Put the reload-affecting ones
	// there so a cheap sampling axis cycles inside them rather than
	// forcing a reload on every cell: sweeping temperature × ubatch_size
	// alphabetically made ubatch alternate every cell, costing one reload
	// per cell instead of one per ubatch value.
	slices.SortFunc(ordered, func(a, b SweepAxis) int {
		ra := SweepRestartsRouter([]SweepAxis{a})
		rb := SweepRestartsRouter([]SweepAxis{b})
		if ra != rb {
			if ra {
				return -1
			}
			return 1
		}
		return cmp.Compare(a.Field, b.Field)
	})

	combos := []map[string]string{{}}
	for _, axis := range ordered {
		next := make([]map[string]string, 0, len(combos)*len(axis.Values))
		for _, base := range combos {
			for _, v := range axis.Values {
				merged := make(map[string]string, len(base)+1)
				for k, bv := range base {
					merged[k] = bv
				}
				merged[axis.Field] = v
				next = append(next, merged)
			}
		}
		combos = next
	}
	return combos
}

// failuresBeforeWriteOff is how many times one sweep value has to fail,
// with the same error every time and never a success, before the rest of
// its cells are abandoned. One failure can be a fluke — a router that
// was still settling, a cell cancelled mid-load. Two the same is a
// setting this machine will not run.
const failuresBeforeWriteOff = 2

// writeOffTracker watches sweep values that fail the same way every time
// they are measured. A setting the machine cannot run — a tensor split
// where the GPUs cannot reach each other, say — otherwise costs a model
// load and a timeout once per remaining combination, which on a wide
// sweep is most of an hour spent proving the same thing.
//
// A value is blamed only for cells like the ones it failed in. A draft
// model that runs out of memory with a tensor split can still fit with a
// layer split, so its failures with one split say nothing about the
// other. For each other swept field, a cell is skipped only when its
// value is one the failures were seen with, or when they were seen with
// two or more values of that field, which shows the field makes no
// difference.
type writeOffTracker struct {
	fails     map[string]int
	reason    map[string]string
	succeeded map[string]bool
	// seen holds, per subject, the values of each other field that its
	// current run of failures was measured with.
	seen map[string]map[string]map[string]bool
}

func newWriteOffTracker() *writeOffTracker {
	return &writeOffTracker{
		fails:     map[string]int{},
		reason:    map[string]string{},
		succeeded: map[string]bool{},
		seen:      map[string]map[string]map[string]bool{},
	}
}

// writeOffSubject is one thing a cell's failure can be blamed on: a swept
// value, or something several swept values share.
type writeOffSubject struct {
	key string
	// label names it in the reason a skipped cell carries.
	label string
	// field is the swept field the subject comes from. The other fields
	// are what decide whether a cell is like the ones that failed.
	field string
}

// draftFileField is the key prefix for a draft file, kept apart from the
// sweep fields so it can never collide with one.
const draftFileField = "spec_type draft file"

// writeOffSubjects lists what a cell's sweep values can be blamed for.
// The draft file comes first, so that when it is at fault the reason
// names the file rather than one long speculative-decoding value.
//
// Every swept value is a subject. A speculative-decoding value that loads
// a draft file adds a second one: the method and the file, without the
// n-gram assist or the settings that ride along. Autotune measures a
// draft model on its own and then paired with each n-gram assist, and
// each pairing is a different swept value — so a draft model that cannot
// load used to fail twice per pairing before that pairing was abandoned,
// a dozen loads and timeouts to learn what the first two had shown. With
// the file as a subject of its own, the pairings are skipped as soon as
// the file has failed twice and never worked.
//
// A method that loads no file (draft-mtp drafting from the model's own
// layers) gets no extra subject: there is nothing shared to blame, and
// its cells differ only in settings, which the swept value already covers.
func writeOffSubjects(values map[string]string) []writeOffSubject {
	var out []writeOffSubject
	if raw, ok := values["spec_type"]; ok {
		if sv, err := parseSpecValue(raw); err == nil && sv.mode != "" {
			if file := sv.params[SpecDraftModelKey]; file != "" {
				out = append(out, writeOffSubject{
					key:   draftFileField + "=" + sv.mode + " " + file,
					label: fmt.Sprintf("the %s file %s", sv.mode, file),
					field: "spec_type",
				})
			}
		}
	}
	fields := make([]string, 0, len(values))
	for field := range values {
		fields = append(fields, field)
	}
	sort.Strings(fields)
	for _, field := range fields {
		out = append(out, writeOffSubject{
			key:   field + "=" + values[field],
			label: field + " = " + values[field],
			field: field,
		})
	}
	return out
}

// recordFailure notes that every value this cell carried failed with err.
// A value that fails with a different error each time is not written off:
// the errors have to agree for the value itself to be the cause. They are
// compared without the line quoted from llama-server's log, which can
// differ in detail between two cells that fail for one reason.
func (w *writeOffTracker) recordFailure(values map[string]string, err string) {
	for _, subj := range writeOffSubjects(values) {
		k := subj.key
		if prev, seen := w.reason[k]; seen && failureHeadline(prev) != failureHeadline(err) {
			// A second, different failure. Neither explains the value on
			// its own, so start the count again rather than write it off
			// on the strength of two unrelated problems.
			w.fails[k] = 1
			w.reason[k] = err
			w.seen[k] = nil
			w.see(k, subj.field, values)
			continue
		}
		w.fails[k]++
		w.reason[k] = err
		w.see(k, subj.field, values)
	}
}

// see notes the values of every field but own that a failure of subject
// k was measured with.
func (w *writeOffTracker) see(k, own string, values map[string]string) {
	if w.seen[k] == nil {
		w.seen[k] = map[string]map[string]bool{}
	}
	for field, v := range values {
		if field == own {
			continue
		}
		if w.seen[k][field] == nil {
			w.seen[k][field] = map[string]bool{}
		}
		w.seen[k][field][v] = true
	}
}

// likeFailures reports whether a cell with these values is like the ones
// subject k failed in: for every other field, the cell's value was seen
// in those failures, or two or more values were.
func (w *writeOffTracker) likeFailures(k, own string, values map[string]string) bool {
	fields := map[string]bool{}
	for field := range values {
		fields[field] = true
	}
	for field := range w.seen[k] {
		fields[field] = true
	}
	for field := range fields {
		if field == own {
			continue
		}
		seen := w.seen[k][field]
		if !seen[values[field]] && len(seen) < 2 {
			return false
		}
	}
	return true
}

// recordSuccess clears every value the cell carried: a value that has
// worked once is not the reason anything else failed.
func (w *writeOffTracker) recordSuccess(values map[string]string) {
	for _, subj := range writeOffSubjects(values) {
		w.succeeded[subj.key] = true
	}
}

// writeOff returns the reason to skip this cell, and whether to skip it.
//
// anyCompleted has to be true: until something has been measured, a run
// of failures says the job is wrong — the wrong build, a model that will
// not load at all — rather than any one setting being at fault, and
// blaming a setting would put a misleading reason on every cell.
func (w *writeOffTracker) writeOff(values map[string]string, anyCompleted bool) (string, bool) {
	if !anyCompleted {
		return "", false
	}
	for _, subj := range writeOffSubjects(values) {
		k := subj.key
		if w.succeeded[k] || w.fails[k] < failuresBeforeWriteOff {
			continue
		}
		if !w.likeFailures(k, subj.field, values) {
			continue
		}
		return fmt.Sprintf("not measured: every setting measured with %s failed the same way, "+
			"so the rest were not tried. The error was: %s", subj.label, w.reason[k]), true
	}
	return "", false
}
