package autotune

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/tmac1973/llama-toolchest/internal/benchmark"
	"github.com/tmac1973/llama-toolchest/internal/models"
)

// Deps is what the runner needs from the server around it.
type Deps struct {
	Store    *Store
	Runs     *benchmark.Store
	Jobs     *benchmark.JobQueue
	Registry *models.Registry
	// ActiveBuild is the llama.cpp build the stages run on.
	ActiveBuild func() string
	// Hardware reports how many GPUs a profile with config cfg puts the
	// model on and how many logical cores the machine has, which decide
	// whether some settings are worth measuring at all.
	Hardware func(cfg models.ModelConfig) (cards, cores int)
	// PerfCores is the number of performance cores on a CPU that also
	// has efficiency cores (Apple Silicon), 0 when it has one kind. Nil
	// is 0.
	PerfCores func() int
	// MoECache is the largest MoE cache, in MiB, that fits beside a
	// profile on this machine with the active build (PlanInput.MoECacheMiB);
	// nil or 0 skips the expert-cache stage.
	MoECache func(m *models.Model, base models.ModelConfig) int
	// TensorSplitRefused reports whether the active build refuses to load
	// a model of this architecture with a tensor split
	// (PlanInput.NoTensorSplit). Nil means not known.
	TensorSplitRefused func(arch string) bool
	// MoECacheCPUShare reports whether the active build takes
	// --moe-cache-cpu-share (PlanInput.MoECacheCPUShare). Nil means no.
	MoECacheCPUShare func() bool
	// Busy returns a plain-language reason the GPU cannot be used now, or
	// "" — a benchmark job, or an autoconfigure run.
	Busy func() string
	// ReleaseGPUs gives back the GPUs the stages kept for the run
	// (benchmark.JobEnv.ReleaseGPUs, owner benchmark.AutotuneGPUOwner), once
	// the last stage is done. Nil does nothing.
	ReleaseGPUs func(owner string)
}

// Runner drives an autotune: it submits one ordinary benchmark job per
// stage, reads the results, and carries the winners forward.
type Runner struct {
	deps Deps

	mu     sync.Mutex
	active string             // the running record's ID, "" when idle
	cancel context.CancelFunc // cancels the running stage
}

// NewRunner wires a runner up. It holds no goroutines until Start.
func NewRunner(d Deps) *Runner { return &Runner{deps: d} }

// ErrBusy is returned when something else holds the GPU.
var ErrBusy = errors.New("busy")

// profileNamePrefix starts every profile autotune writes.
const profileNamePrefix = "Autotune"

// Start plans a run and begins it in the background.
func (r *Runner) Start(modelID, profileName string, uc UseCase, depth Depth) (*Autotune, error) {
	if _, ok := Workloads[uc]; !ok {
		return nil, fmt.Errorf("unknown use case %q", uc)
	}
	if depth != DepthQuick {
		depth = DepthThorough
	}
	m, err := r.deps.Registry.Get(modelID)
	if err != nil {
		return nil, err
	}
	profile, err := r.deps.Registry.GetProfile(modelID, profileName)
	if err != nil {
		return nil, fmt.Errorf("the profile %q was not found for this model", profileName)
	}
	// The same check restoring a profile runs: a profile naming a draft
	// file that is gone would fail every cell, minutes apart.
	if err := models.ValidateProfileConfig(profile.Config); err != nil {
		return nil, fmt.Errorf("the profile %q cannot be run: %w", profileName, err)
	}
	if reason := r.busyReason(); reason != "" {
		return nil, fmt.Errorf("%w: %s", ErrBusy, reason)
	}

	buildID := r.deps.ActiveBuild()
	if buildID == "" {
		return nil, errors.New("no llama.cpp build is available — build llama.cpp first, then try again")
	}

	rec := &Autotune{
		ID:          fmt.Sprintf("at-%d", time.Now().UnixMilli()),
		ModelID:     modelID,
		BaseProfile: profile.Name,
		UseCase:     uc,
		Depth:       depth,
		BuildID:     buildID,
		Status:      StatusPlanned,
		CreatedAt:   time.Now().UTC(),
	}
	if err := r.deps.Store.Save(rec); err != nil {
		return nil, err
	}
	slog.Info("autotune starting", "run", rec.ID, "model", modelID, "profile", profile.Name,
		"use_case", uc, "depth", depth, "model_name", m.PublicName())
	if err := r.begin(rec); err != nil {
		return nil, err
	}
	return rec, nil
}

// Resume continues a run that was cancelled, interrupted by a restart, or
// stopped by a failure. Stages that finished are not measured again.
func (r *Runner) Resume(id string) (*Autotune, error) {
	rec, ok := r.deps.Store.Get(id)
	if !ok {
		return nil, fmt.Errorf("autotune run %s not found", id)
	}
	switch rec.Status {
	case StatusRunning:
		return nil, errors.New("that autotune run is already going")
	case StatusDone:
		return nil, errors.New("that autotune run has already finished")
	}
	if reason := r.busyReason(); reason != "" {
		return nil, fmt.Errorf("%w: %s", ErrBusy, reason)
	}
	// Re-resolve the build: the one from the original run may have been
	// deleted or replaced since.
	buildID := r.deps.ActiveBuild()
	if buildID == "" {
		return nil, errors.New("no llama.cpp build is available — build llama.cpp first, then try again")
	}
	if rec.BuildID != buildID {
		slog.Info("autotune resume: build changed", "run", rec.ID, "old", rec.BuildID, "new", buildID)
		rec.BuildID = buildID
	}
	rec.Error = ""
	slog.Info("autotune resuming", "run", rec.ID, "from_status", rec.Status)
	if err := r.begin(rec); err != nil {
		return nil, err
	}
	return rec, nil
}

// begin takes the run slot and starts the stages in the background.
func (r *Runner) begin(rec *Autotune) error {
	r.mu.Lock()
	if r.active != "" {
		r.mu.Unlock()
		return fmt.Errorf("%w: autotune is already running for another model", ErrBusy)
	}
	ctx, cancel := context.WithCancel(context.Background())
	r.active, r.cancel = rec.ID, cancel
	r.mu.Unlock()

	rec.Status = StatusRunning
	if err := r.deps.Store.Save(rec); err != nil {
		r.release(rec.ID)
		cancel()
		return err
	}
	go func() {
		defer cancel()
		defer r.release(rec.ID)
		// The stages keep their GPUs from one to the next, so an image or
		// music job waiting for them runs once the whole run is over.
		if r.deps.ReleaseGPUs != nil {
			defer r.deps.ReleaseGPUs(benchmark.AutotuneGPUOwner(rec.ID))
		}
		r.run(ctx, rec)
	}()
	return nil
}

func (r *Runner) release(id string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.active == id {
		r.active, r.cancel = "", nil
	}
}

// busyReason reports what is holding the GPU, including autotune itself.
func (r *Runner) busyReason() string {
	r.mu.Lock()
	active := r.active
	r.mu.Unlock()
	if active != "" {
		return "another autotune run is going"
	}
	if r.deps.Busy != nil {
		return r.deps.Busy()
	}
	return ""
}

// Active returns the ID of the run in progress, or "".
func (r *Runner) Active() string {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.active
}

// Cancel stops a running autotune after the cell in flight. Stages that
// finished are kept, so Resume continues from there.
func (r *Runner) Cancel(id string) error {
	r.mu.Lock()
	active, cancel := r.active, r.cancel
	r.mu.Unlock()
	if active != id || cancel == nil {
		return fmt.Errorf("autotune run %s is not going", id)
	}
	rec, ok := r.deps.Store.Get(id)
	if ok {
		if st := runningStage(rec); st != nil && st.JobID != "" {
			if err := r.deps.Jobs.Cancel(st.JobID); err != nil {
				slog.Warn("could not cancel the autotune stage's benchmark job", "job", st.JobID, "error", err)
			}
		}
	}
	cancel()
	return nil
}

func runningStage(rec *Autotune) *StageRecord {
	for i := range rec.Stages {
		if rec.Stages[i].Status == StatusRunning {
			return &rec.Stages[i]
		}
	}
	return nil
}

// run walks the stages in order. Each one is an ordinary benchmark job,
// so it appears in the benchmark history and can be read there.
func (r *Runner) run(ctx context.Context, rec *Autotune) {
	for _, stage := range StageOrder {
		if st, ok := rec.Stage(stage.Key); ok && st.Status == StatusDone {
			continue // already measured, on an earlier attempt
		}
		if laterStageDone(rec, stage.Key) {
			// A stage added since the run started: what came after it
			// was measured without it, and is kept as it is.
			continue
		}
		if err := r.runStage(ctx, rec, stage.Key); err != nil {
			// A stage's job can be stopped from outside Autotune too — from
			// the Benchmarks page, or by the server shutting down for an
			// upgrade. That is a stop, not a failure: what was measured is
			// kept and the run can be continued, the same as Cancel here.
			if ctx.Err() != nil || errors.Is(err, context.Canceled) {
				rec.Status = StatusCancelled
				slog.Info("autotune cancelled", "run", rec.ID, "stage", stage.Key)
			} else {
				rec.Status, rec.Error = StatusFailed, err.Error()
				slog.Warn("autotune failed", "run", rec.ID, "stage", stage.Key, "error", err)
			}
			r.save(rec)
			return
		}
	}
	r.conclude(rec)
}

// runStage measures one stage and records what it found.
func (r *Runner) runStage(ctx context.Context, rec *Autotune, stageKey string) error {
	in, err := r.planInput(rec)
	if err != nil {
		return err
	}
	cells, axes, skipped := PlanStage(stageKey, in)
	if stageKey == StageSpec {
		rec.Skipped = skipped
	}

	stage := StageRecord{Key: stageKey, Title: StageTitle(stageKey), Status: StatusRunning}
	if old, ok := rec.Stage(stageKey); ok {
		stage.JobID = old.JobID
	}
	// A stage with nothing to measure carries the previous finalists on:
	// a model with no speculative decoding has no draft settings to tune.
	if len(cells) == 0 || (len(cells) == 1 && len(cells[0]) == 0 && stageKey != StageBatch) {
		stage.Status = StatusDone
		stage.Finalists = in.Finalists[previousStage(stageKey)]
		rec.SetStage(stage)
		return r.save(rec)
	}

	profile, err := r.deps.Registry.GetProfile(rec.ModelID, rec.BaseProfile)
	if err != nil {
		return err
	}
	name := rec.ModelID
	if m, err := r.deps.Registry.Get(rec.ModelID); err == nil {
		name = m.PublicName()
	}
	if stage.JobID == "" {
		stage.JobID = fmt.Sprintf("%s-%s", rec.ID, stageKey)
	}
	job := BuildStageJob(rec, stageKey, StageJobInput{
		Profile:   benchmark.BaseProfile{Name: profile.Name, Config: profile.Config},
		Cells:     cells,
		Axes:      axes,
		ModelName: name,
		JobID:     stage.JobID,
	})

	// An earlier attempt may have measured part of this stage. Carry its
	// completed cells over, and the job runner skips them: a resumed
	// stage picks up where it stopped rather than measuring again.
	if existing, err := r.deps.Runs.GetJob(job.ID); err == nil && existing != nil {
		carryCompleted(&job, existing)
	}

	rec.SetStage(stage)
	if err := r.save(rec); err != nil {
		return err
	}
	slog.Info("autotune stage starting", "run", rec.ID, "stage", stageKey, "cells", len(job.Cells))
	if err := r.deps.Jobs.Submit(job); err != nil {
		return fmt.Errorf("starting the %s stage: %w", StageTitle(stageKey), err)
	}
	done, err := r.deps.Jobs.Wait(ctx, job.ID)
	if err != nil {
		if ctx.Err() != nil {
			// Cancelled. Cancel has told the stage's job to stop too; wait
			// for it to finish, so the run ends only once the job queue is
			// free and a resume can start at once.
			r.deps.Jobs.Cancel(job.ID)
			r.deps.Jobs.Wait(context.Background(), job.ID)
		}
		return err
	}

	cands, failed := r.readStage(rec, done)
	stage.Candidates, stage.Failed = cands, failed
	stage.Finalists = finalists(cands, r.baseSnapshot(rec), stageKey)
	stage.Status = StatusDone
	if done.Status == benchmark.JobStatusCanceled {
		stage.Status = StatusCancelled
	}
	rec.SetStage(stage)
	if stageKey == StageBatch && rec.SecondsPerCell == 0 && done.Status == benchmark.JobStatusCompleted {
		// Only a stage that ran to the end divides its time by its cells;
		// a stage stopped after two of forty would put the time per cell
		// out by an order of magnitude, and it is never recomputed.
		rec.SecondsPerCell = secondsPerCell(done)
	}
	if err := r.save(rec); err != nil {
		return err
	}
	if stage.Status == StatusCancelled {
		return context.Canceled
	}
	if len(cands) == 0 {
		// Every cell failing almost always means one thing went wrong for
		// all of them — the model would not load at all, say. Put that
		// reason in the message rather than making the reader open the
		// list of failures to find it.
		if why := commonFailure(stage.Failed); why != "" {
			return fmt.Errorf("the %s stage measured nothing: every setting failed, each with the same problem — %s",
				StageTitle(stageKey), why)
		}
		return fmt.Errorf("the %s stage measured nothing: every setting failed", StageTitle(stageKey))
	}
	slog.Info("autotune stage done", "run", rec.ID, "stage", stageKey,
		"measured", len(cands), "failed", len(failed))
	return nil
}

// carryCompleted copies the cells an earlier attempt finished onto a
// freshly planned job, matched by preset and settings. A cell whose
// settings are no longer planned is simply not carried.
func carryCompleted(job *benchmark.BenchmarkJob, prev *benchmark.BenchmarkJob) {
	done := map[string]benchmark.JobCell{}
	for _, c := range prev.Cells {
		if c.Status == benchmark.CellStatusCompleted {
			done[cellKey(c)] = c
		}
	}
	for i := range job.Cells {
		if old, ok := done[cellKey(job.Cells[i])]; ok {
			job.Cells[i] = old
		}
	}
}

func cellKey(c benchmark.JobCell) string {
	return c.ModelID + "\x00" + c.BuildID + "\x00" + c.Preset + "\x00" + Candidate{Values: c.SweepValues}.Key()
}

// laterStageDone reports whether a stage after key has already finished.
func laterStageDone(rec *Autotune, key string) bool {
	after := false
	for _, s := range StageOrder {
		if after {
			if st, ok := rec.Stage(s.Key); ok && st.Status == StatusDone {
				return true
			}
		}
		if s.Key == key {
			after = true
		}
	}
	return false
}

func previousStage(key string) string {
	prev := ""
	for _, s := range StageOrder {
		if s.Key == key {
			return prev
		}
		prev = s.Key
	}
	return prev
}

// planInput gathers what the planner needs for this run.
func (r *Runner) planInput(rec *Autotune) (PlanInput, error) {
	m, err := r.deps.Registry.Get(rec.ModelID)
	if err != nil {
		return PlanInput{}, err
	}
	profile, err := r.deps.Registry.GetProfile(rec.ModelID, rec.BaseProfile)
	if err != nil {
		return PlanInput{}, err
	}
	cards, cores := 1, 0
	if r.deps.Hardware != nil {
		cards, cores = r.deps.Hardware(profile.Config)
	}
	perf := 0
	if r.deps.PerfCores != nil {
		perf = r.deps.PerfCores()
	}
	in := PlanInput{
		Model: m, Base: profile.Config, Cards: cards, Cores: cores, PerfCores: perf,
		DraftCandidates: func(mode string) []models.DraftCandidate {
			return r.deps.Registry.FindDraftCandidates(rec.ModelID, mode)
		},
		Finalists: map[string][]Candidate{},
		Quick:     rec.Depth == DepthQuick,
	}
	if r.deps.MoECache != nil {
		in.MoECacheMiB = r.deps.MoECache(m, profile.Config)
	}
	if r.deps.MoECacheCPUShare != nil {
		in.MoECacheCPUShare = r.deps.MoECacheCPUShare()
	}
	if r.deps.TensorSplitRefused != nil && r.deps.TensorSplitRefused(m.Arch) {
		in.NoTensorSplit = m.Arch
	}
	for _, s := range rec.Stages {
		in.Finalists[s.Key] = s.Finalists
	}
	return in, nil
}

// baseSnapshot is the starting profile as the runs recorded it.
func (r *Runner) baseSnapshot(rec *Autotune) benchmark.ConfigSnapshot {
	profile, err := r.deps.Registry.GetProfile(rec.ModelID, rec.BaseProfile)
	if err != nil {
		return benchmark.ConfigSnapshot{}
	}
	return benchmark.SnapshotFromConfig(profile.Config, profile.Name, false)
}

// readStage turns a stage job's runs into scored candidates, and reports
// the settings that could not be measured.
func (r *Runner) readStage(rec *Autotune, job *benchmark.BenchmarkJob) ([]Candidate, []FailedCell) {
	byKey := map[string]*Candidate{}
	runsByKey := map[string]map[string]*benchmark.BenchmarkRun{}
	failures := map[string]string{}
	var order []string

	// A cell can fail before it produces a run at all — a config this
	// machine refuses never reaches the router — so the cells are read
	// first, and are the only record of those.
	for _, cell := range job.Cells {
		key := Candidate{Values: cell.SweepValues}.Key()
		if _, seen := byKey[key]; !seen {
			byKey[key] = &Candidate{Values: cell.SweepValues, Label: Describe(cell.SweepValues)}
			runsByKey[key] = map[string]*benchmark.BenchmarkRun{}
			order = append(order, key)
		}
		// A skipped cell carries a reason when its setting was written
		// off after failing the same way every time. That belongs in the
		// list of what could not be measured, like any other failure.
		if (cell.Status == benchmark.CellStatusFailed || cell.Status == benchmark.CellStatusSkipped) && cell.Error != "" {
			if _, have := failures[key]; !have {
				failures[key] = cell.Error
			}
		}
	}

	for _, run := range r.deps.Runs.RunsForJob(job.ID) {
		run := run
		key := Candidate{Values: run.SweepValues}.Key()
		if _, seen := byKey[key]; !seen {
			byKey[key] = &Candidate{Values: run.SweepValues, Label: Describe(run.SweepValues)}
			runsByKey[key] = map[string]*benchmark.BenchmarkRun{}
			order = append(order, key)
		}
		byKey[key].Config = run.Config
		if run.Status != benchmark.StatusCompleted {
			if _, have := failures[key]; !have {
				failures[key] = runError(&run)
			}
			continue
		}
		// Settings that pass the test runs with a card nearly full can
		// still run out of memory in normal use, which stops the model.
		// They are not a winner however fast they were.
		if msg := run.MemoryShortfall(); msg != "" {
			if _, have := failures[key]; !have {
				failures[key] = msg
			}
			continue
		}
		runsByKey[key][run.Preset] = &run
	}

	var cands []Candidate
	var failed []FailedCell
	for _, key := range order {
		c := byKey[key]
		c.Scores = map[Goal]Score{}
		for _, g := range Goals {
			if s, err := ScoreRuns(rec.UseCase, g, runsByKey[key]); err == nil {
				c.Scores[g] = s
			}
			if len(Workloads[rec.UseCase]) < 2 {
				continue
			}
			if parts, err := ScoreParts(rec.UseCase, g, runsByKey[key]); err == nil {
				if c.Parts == nil {
					c.Parts = map[Goal][]Score{}
				}
				c.Parts[g] = parts
			}
		}
		if len(c.Scores) == 0 {
			// Nothing usable: a setting this machine cannot run is not a
			// winner, and saying so is more use than leaving it out.
			reason := failures[key]
			if reason == "" {
				reason = "it produced no usable measurements"
			}
			failed = append(failed, FailedCell{Label: c.Label, Error: reason})
			continue
		}
		cands = append(cands, *c)
	}
	return cands, failed
}

func runError(run *benchmark.BenchmarkRun) string {
	if run.Error != "" {
		return run.Error
	}
	return "the run did not finish"
}

// finalists picks the winner for each goal and carries them forward, so
// the next stage builds on at most one setting per goal.
func finalists(cands []Candidate, base benchmark.ConfigSnapshot, stageKey string) []Candidate {
	// Indexes, not pointers: appending to out reallocates it, and a
	// pointer taken before that would update an abandoned copy — the
	// goal would silently vanish from the finalist.
	at := map[string]int{}
	var out []Candidate
	for _, g := range Goals {
		winner, _, ok := Pick(cands, g, base)
		if !ok {
			continue
		}
		k := winner.Key()
		if i, seen := at[k]; seen {
			out[i].Goals = append(out[i].Goals, g)
			continue
		}
		winner.Goals = []Goal{g}
		out = append(out, winner)
		at[k] = len(out) - 1
	}
	return out
}

// secondsPerCell is how long one cell took, measured rather than guessed,
// for the time remaining on the screens.
func secondsPerCell(job *benchmark.BenchmarkJob) float64 {
	if job == nil || job.StartedAt.IsZero() || job.FinishedAt.IsZero() || len(job.Cells) == 0 {
		return 0
	}
	return job.FinishedAt.Sub(job.StartedAt).Seconds() / float64(len(job.Cells))
}

func (r *Runner) save(rec *Autotune) error {
	if err := r.deps.Store.Save(rec); err != nil {
		slog.Warn("failed to save the autotune record", "run", rec.ID, "error", err)
		return err
	}
	return nil
}

// conclude reads the confirming stage and saves a profile per goal. Only
// that stage's numbers decide: they were all measured in the same
// conditions, minutes apart rather than an hour.
func (r *Runner) conclude(rec *Autotune) {
	stage, ok := rec.Stage(StageConfirm)
	if !ok || len(stage.Candidates) == 0 {
		rec.Status, rec.Error = StatusFailed, "the confirming stage measured nothing"
		r.save(rec)
		return
	}
	base := r.baseSnapshot(rec)
	var baseline Candidate
	for _, c := range stage.Candidates {
		if c.Key() == "" {
			baseline = c
		}
	}

	rec.Results = map[Goal]Outcome{}
	winners := map[string][]Goal{}
	byKey := map[string]Candidate{}
	for _, g := range Goals {
		winner, _, ok := Pick(stage.Candidates, g, base)
		if !ok {
			continue
		}
		out := Outcome{Goal: g, Winner: winner, Baseline: baseline}
		if _, measured := baseline.Scores[g]; measured {
			if winner.Key() == "" || !Beats(winner.Scores[g], baseline.Scores[g]) {
				out.Message = fmt.Sprintf("Your %q profile is already the %s.", rec.BaseProfile, GoalLabel(g))
				rec.Results[g] = out
				continue
			}
		}
		// A starting profile with no number of its own for this goal —
		// it would not load, or its warm-up failed — does not stop the
		// winner being saved. The winner was measured, and a profile that
		// runs is worth more than one that does not. What is left out is
		// the comparison: outcomeMessage states the winner's number and
		// says there was nothing to set it against.
		//
		// Saving nothing here is what this replaced. A run on a machine
		// where the starting profile could not warm up measured for two
		// hours, found its fastest settings, and then reported only that
		// there was nothing to compare against.
		out.Saved = true
		rec.Results[g] = out
		winners[winner.Key()] = append(winners[winner.Key()], g)
		byKey[winner.Key()] = winner
	}

	for key, goals := range winners {
		winner := byKey[key]
		name := profileName(goals)
		if err := r.saveProfile(rec, name, winner, baseline, goals, false); err != nil {
			slog.Warn("failed to save an autotune profile", "run", rec.ID, "profile", name, "error", err)
			rec.Error = "the results were measured, but a profile could not be saved: " + err.Error()
			continue
		}
		for _, g := range goals {
			out := rec.Results[g]
			out.ProfileName = name
			out.Message = outcomeMessage(g, winner, baseline, name, rec.BaseProfile)
			rec.Results[g] = out
		}
	}

	rec.Status = StatusDone
	r.save(rec)
	slog.Info("autotune done", "run", rec.ID, "profiles", len(winners))
}

// ErrNoAlternative means a goal has no faster setting to use anyway: the
// run is not finished, the goal saved a profile already, or every other
// setting measured slower than the starting profile.
var ErrNoAlternative = errors.New("no faster setting to use for this goal")

// UseAlternative saves the closest alternative of a goal the starting
// profile kept — a setting that measured faster, but by less than the
// margin of error — as that goal's profile, because the person asked for
// it. The record remembers the profile so the results screen can offer
// it again. Returns the profile's name.
func (r *Runner) UseAlternative(id string, g Goal) (string, error) {
	rec, ok := r.deps.Store.Get(id)
	if !ok {
		return "", fmt.Errorf("autotune run %s not found", id)
	}
	out, ok := rec.Results[g]
	if rec.Status != StatusDone || !ok || out.Saved {
		return "", ErrNoAlternative
	}
	alt, _, ok := ClosestAlternative(rec, g)
	base, measured := out.Baseline.Scores[g]
	if !ok || !measured || alt.Scores[g].Value <= base.Value {
		return "", ErrNoAlternative
	}
	name := profileName([]Goal{g})
	if err := r.saveProfile(rec, name, alt, out.Baseline, []Goal{g}, true); err != nil {
		return "", err
	}
	out.ProfileName = name
	rec.Results[g] = out
	if err := r.save(rec); err != nil {
		return "", err
	}
	return name, nil
}

// SaveUnsavedWinners finishes runs that measured a winner and then saved
// nothing because the starting profile had no measurement to compare it
// with — what conclude did before it saved such a winner. The
// measurements are all still in the record, so concluding again costs
// nothing and turns them into the profiles the run was for.
//
// Only the latest run of each model is touched. Profiles are named after
// the goal they won, so concluding an older run again would write over
// what a newer one saved. Returns how many runs were concluded again.
func (r *Runner) SaveUnsavedWinners() int {
	n := 0
	for _, rec := range r.deps.Store.List() {
		if rec.Status != StatusDone || !hasUnsavedWinner(rec) {
			continue
		}
		if latest, ok := r.deps.Store.LatestForModel(rec.ModelID); !ok || latest.ID != rec.ID {
			continue
		}
		slog.Info("autotune: saving the settings a finished run measured but did not save", "run", rec.ID, "model", rec.ModelID)
		r.conclude(rec)
		n++
	}
	return n
}

// hasUnsavedWinner reports whether a finished run has a goal whose winner
// was measured but not saved for want of a measurement of the starting
// profile. A goal left unsaved because the starting profile was already
// the fastest has that measurement, and is not one of these.
func hasUnsavedWinner(rec *Autotune) bool {
	for g, out := range rec.Results {
		if out.Saved {
			continue
		}
		_, won := out.Winner.Scores[g]
		_, compared := out.Baseline.Scores[g]
		if won && !compared {
			return true
		}
	}
	return false
}

// profileName names a profile after the goals it won, so one set of
// settings that wins two goals is saved once.
func profileName(goals []Goal) string {
	labels := make([]string, 0, len(goals))
	for _, g := range goals {
		labels = append(labels, strings.TrimPrefix(GoalLabel(g), "fastest "))
	}
	sort.Strings(labels)
	var joined string
	switch len(labels) {
	case 1:
		joined = labels[0]
	case 2:
		joined = labels[0] + " and " + labels[1]
	default:
		joined = strings.Join(labels[:len(labels)-1], ", ") + " and " + labels[len(labels)-1]
	}
	return fmt.Sprintf("%s – fastest %s", profileNamePrefix, joined)
}

// outcomeMessage is the one-line result the screens show. When the
// starting profile has no measurement for the goal, it gives the winner's
// own number and says why there is no comparison.
func outcomeMessage(g Goal, winner, baseline Candidate, profile, baseProfile string) string {
	w := winner.Scores[g]
	b, compared := baseline.Scores[g]
	if !compared {
		measured := fmt.Sprintf("%.1f tokens per second", w.Value)
		if g == GoalResponse {
			measured = fmt.Sprintf("%.1f seconds", -w.Value)
		}
		return fmt.Sprintf("%s: %s. The %q profile could not be measured, so there is no comparison. Saved as %q.",
			GoalLabel(g), measured, baseProfile, profile)
	}
	switch g {
	case GoalResponse:
		return fmt.Sprintf("%s: %.1f → %.1f seconds (%s). Saved as %q.",
			GoalLabel(g), -b.Value, -w.Value, percentFaster(-b.Value, -w.Value, true), profile)
	default:
		return fmt.Sprintf("%s: %.1f → %.1f tokens per second (%s). Saved as %q.",
			GoalLabel(g), b.Value, w.Value, percentFaster(b.Value, w.Value, false), profile)
	}
}

// percentFaster renders a change as a percentage, in the direction that
// means faster for the measurement.
func percentFaster(from, to float64, lowerIsBetter bool) string {
	if from == 0 {
		return "no baseline"
	}
	change := (to - from) / from * 100
	if lowerIsBetter {
		change = -change
	}
	if change < 0 {
		return fmt.Sprintf("%.0f%% slower", -change)
	}
	return fmt.Sprintf("%.0f%% faster", change)
}

// saveProfile writes the winning settings as a profile of the model,
// with what was measured and why each setting is there. withinNoise marks
// settings the person chose although their gain was inside the margin of
// error, so the notes do not claim more than was measured.
func (r *Runner) saveProfile(rec *Autotune, name string, winner, baseline Candidate, goals []Goal, withinNoise bool) error {
	profile, err := r.deps.Registry.GetProfile(rec.ModelID, rec.BaseProfile)
	if err != nil {
		return err
	}
	cfg, err := benchmark.ConfigForValues(profile.Config, winner.Values, r.resolveModelPath)
	if err != nil {
		return err
	}
	models.NormalizeSpec(&cfg)

	goalNames := make([]string, 0, len(goals))
	for _, g := range goals {
		goalNames = append(goalNames, string(g))
	}
	measured := &models.ProfileMeasurement{
		Workload:            string(rec.UseCase),
		PPTokPerSec:         winner.Scores[GoalPrompt].Value,
		TGTokPerSec:         winner.Scores[GoalGeneration].Value,
		ResponseSec:         -winner.Scores[GoalResponse].Value,
		BaselinePP:          baseline.Scores[GoalPrompt].Value,
		BaselineTG:          baseline.Scores[GoalGeneration].Value,
		BaselineResponseSec: -baseline.Scores[GoalResponse].Value,
		Goals:               goalNames,
		AutotuneID:          rec.ID,
	}

	// With no measurement of the starting profile, neither note may say
	// "faster": the settings are the fastest of those that ran, and that
	// is all that was established.
	compared := len(baseline.Scores) > 0
	headline := fmt.Sprintf("Measured against the %q profile on the %s workload: %s.",
		rec.BaseProfile, UseCaseLabel(rec.UseCase), summaryLine(winner, baseline))
	fieldReason := "Measured as faster here: %s."
	if !compared {
		headline = fmt.Sprintf("Measured on the %s workload: %s. The %q profile could not be measured on this machine, so there is no comparison.",
			UseCaseLabel(rec.UseCase), summaryLine(winner, baseline), rec.BaseProfile)
		fieldReason = "The fastest of the settings that could be measured here: %s."
	}
	if withinNoise {
		headline += " The gain was within the margin of error, so it may not be real; these settings were saved because you chose to use them anyway."
		fieldReason = "Measured as faster here, within the margin of error: %s."
	}
	notes := []models.ProfileNote{{Origin: "autotune", Reason: headline}}
	for _, field := range slices.Sorted(maps.Keys(winner.Values)) {
		notes = append(notes, models.ProfileNote{
			Field:  field,
			Origin: "autotune",
			Reason: fmt.Sprintf(fieldReason, DescribeValue(field, winner.Values[field])),
		})
	}

	_, err = r.deps.Registry.SaveProfileFrom(rec.ModelID, name, models.ConfigProfile{
		Config:   cfg,
		Source:   models.ProfileSourceAutotune,
		BuildID:  rec.BuildID,
		Notes:    notes,
		Measured: measured,
	})
	return err
}

// summaryLine is the three measurements in one sentence: each as a change
// from the starting profile, or on its own when the starting profile has
// no measurement to change from.
func summaryLine(winner, baseline Candidate) string {
	var parts []string
	if w, ok := winner.Scores[GoalGeneration]; ok {
		if b, ok := baseline.Scores[GoalGeneration]; ok {
			parts = append(parts, fmt.Sprintf("generation %.1f → %.1f tokens per second", b.Value, w.Value))
		} else {
			parts = append(parts, MeasurementPhrase(GoalGeneration, w))
		}
	}
	if w, ok := winner.Scores[GoalPrompt]; ok {
		if b, ok := baseline.Scores[GoalPrompt]; ok {
			parts = append(parts, fmt.Sprintf("prompt %.0f → %.0f tokens per second", b.Value, w.Value))
		} else {
			parts = append(parts, MeasurementPhrase(GoalPrompt, w))
		}
	}
	if w, ok := winner.Scores[GoalResponse]; ok {
		if b, ok := baseline.Scores[GoalResponse]; ok {
			parts = append(parts, fmt.Sprintf("a full answer %.1f → %.1f seconds", -b.Value, -w.Value))
		} else {
			parts = append(parts, MeasurementPhrase(GoalResponse, w))
		}
	}
	return strings.Join(parts, ", ")
}

// resolveModelPath turns a draft model's registry ID into its file, for
// the settings a winning cell carries.
func (r *Runner) resolveModelPath(id string) (string, error) {
	m, err := r.deps.Registry.Get(id)
	if err != nil {
		return "", err
	}
	return m.FilePath, nil
}

// commonFailure returns the error every failed cell reported, or "" when
// they did not all fail the same way. Used to explain a stage that
// measured nothing.
func commonFailure(failed []FailedCell) string {
	if len(failed) == 0 {
		return ""
	}
	first := strings.TrimSpace(failed[0].Error)
	if first == "" {
		return ""
	}
	for _, f := range failed[1:] {
		if strings.TrimSpace(f.Error) != first {
			return ""
		}
	}
	return first
}
