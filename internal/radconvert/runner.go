package radconvert

import (
	"cmp"
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/tmac1973/llama-toolchest/internal/atomicfile"
	"github.com/tmac1973/llama-toolchest/internal/broadcast"
	"github.com/tmac1973/llama-toolchest/internal/monitor"
	"github.com/tmac1973/llama-toolchest/internal/radiance"
)

const (
	// LabelJob marks a conversion, calibration, or KLD container owned by Runner.
	LabelJob       = "llama-toolchest.radconvert-job"
	logHistorySize = 1000
	ctrStopTimeout = 30 * time.Second

	// interruptedError and interruptedStage are the texts of a job, and of
	// its stage, that ended because toolchest stopped.
	interruptedError = "Interrupted by llama-toolchest restart. Click Resume to retry from this stage."
	interruptedStage = "Interrupted by restart"
)

var (
	// errShutdown is the cancel cause of the job that Stop interrupts.
	errShutdown = errors.New("llama-toolchest is shutting down")
	// errNotQueued says that a job left the queue in the meantime.
	errNotQueued = errors.New("job is not queued")
)

// canceledError is the cancel cause of a job that Cancel stopped. Its text
// becomes the job's error text.
type canceledError string

func (e canceledError) Error() string { return string(e) }

// PlacementFunc resolves the current Radiance placement and GPU inventory.
type PlacementFunc func(ctx context.Context) (radiance.Placement, []monitor.GPUInfo, error)

// StageHook is an extension hook invoked inside the active SwapWindow before
// rad-convert or after promote (used by calibration and KLD stages).
type StageHook func(ctx context.Context, r *Runner, job *Job, p radiance.Placement, gpus []monitor.GPUInfo, checkpointDir string, logf func(string)) error

// Runner executes Radiance conversion jobs serially in a background worker,
// managing container lifecycle, log broadcasting, restart recovery, and the
// single-swap GPU window.
type Runner struct {
	store     *Store
	eng       radiance.Engine
	placement PlacementFunc
	coord     GPUCoordinator
	fetcher   CheckpointFetcher
	dataDir   string
	modelsDir string

	// ctx is the worker's life, and the parent of each job's context. stop
	// ends it with a cause.
	ctx  context.Context
	stop context.CancelCauseFunc

	mu            sync.Mutex
	logs          map[string]*broadcast.Broadcaster[string]
	activeJobID   string
	activeCancel  context.CancelCauseFunc
	wakeCh        chan struct{}
	stoppedCh     chan struct{}
	started       bool
	preConvertFn  StageHook
	postPromoteFn StageHook
}

// NewRunner creates a Runner for store and eng. Call Start to begin processing
// queued jobs.
func NewRunner(store *Store, eng radiance.Engine, placement PlacementFunc, coord GPUCoordinator, fetcher CheckpointFetcher, dataDir, modelsDir string) *Runner {
	ctx, stop := context.WithCancelCause(context.Background())
	return &Runner{
		ctx:           ctx,
		stop:          stop,
		store:         store,
		eng:           eng,
		placement:     placement,
		coord:         coord,
		fetcher:       fetcher,
		dataDir:       dataDir,
		modelsDir:     modelsDir,
		logs:          map[string]*broadcast.Broadcaster[string]{},
		wakeCh:        make(chan struct{}, 1),
		stoppedCh:     make(chan struct{}),
		preConvertFn:  preConvertGPUStage,
		postPromoteFn: postPromoteKLDStage,
	}
}

// SetStageHooks registers pre-convert (calibration/kld_record) and post-promote
// (kld_ref) GPU-window hooks.
func (r *Runner) SetStageHooks(preConvert, postPromote StageHook) {
	r.mu.Lock()
	r.preConvertFn = preConvert
	r.postPromoteFn = postPromote
	r.mu.Unlock()
}

// Start launches the serialized background worker loop. It does nothing
// after Stop, so a shutdown that comes before Start is safe.
func (r *Runner) Start() {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.started || r.ctx.Err() != nil {
		return
	}
	r.started = true
	go r.loop()
}

// Stop interrupts the active job and waits for the worker goroutine to exit.
// The interrupted job can be resumed, and queued jobs stay queued for the
// next start of toolchest.
func (r *Runner) Stop() {
	r.stop(errShutdown)
	r.mu.Lock()
	started := r.started
	r.mu.Unlock()
	if started {
		<-r.stoppedCh
	}
}

// NewJobID returns a short unique random identifier.
func NewJobID(prefix string) string {
	var b [6]byte
	_, _ = rand.Read(b[:])
	return prefix + "-" + hex.EncodeToString(b[:])
}

// NeedsGPUWindow reports whether job requires acquiring GPUs (calibration, KLD,
// or GPU-accelerated rad-convert).
func NeedsGPUWindow(job Job) bool {
	return job.RunCalibration || job.RunKLD || job.UseGPUConvert
}

// RecoverOnStartup cleans up after a toolchest that ended while it converted:
// it removes the containers left behind, marks the interrupted job failed (it
// can be resumed) and starts the paused Radiance instances again. It goes on
// after an error and returns all of them. Call it before Start. It leaves the
// job alone that the worker runs, so a later call does no harm.
func (r *Runner) RecoverOnStartup(ctx context.Context) error {
	var errs []error
	if r.eng != nil {
		for _, label := range []string{LabelJob, LabelProbe} {
			list, err := r.eng.List(ctx, label)
			if err != nil {
				errs = append(errs, fmt.Errorf("look for old converter containers: %w", err))
				continue
			}
			for _, c := range list {
				if r.isActive(c.Labels[LabelJob]) {
					continue
				}
				slog.Info("removing orphaned Radiance converter container", "container", c.Name)
				if err := removeContainer(ctx, r.eng, c.ID); err != nil {
					errs = append(errs, fmt.Errorf("remove the old container %s, which can still hold a GPU: %w", c.Name, err))
				}
			}
		}
	}
	if r.store == nil {
		return errors.Join(errs...)
	}
	for _, job := range r.store.Jobs() {
		if r.isActive(job.ID) {
			continue
		}
		if job.Status == JobStatusRunning {
			err := r.store.updateJobAlways(job.ID, func(j *Job) {
				if j.Status == JobStatusRunning {
					endJob(j, errShutdown, errShutdown)
				}
			})
			if err != nil {
				errs = append(errs, fmt.Errorf("mark job %s as interrupted: %w", job.ID, err))
			}
		}
		if err := r.RestoreJobGPUs(ctx, job.ID); err != nil {
			errs = append(errs, fmt.Errorf("start the Radiance instances again that job %s paused: %w", job.ID, err))
		}
	}
	return errors.Join(errs...)
}

// isActive reports whether the worker runs the job with this ID.
func (r *Runner) isActive(id string) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	return id != "" && r.activeJobID == id
}

// Enqueue validates and persists a new conversion job and wakes the worker.
// It uses only what a client may choose: the ID, the state and the results in
// job are replaced.
func (r *Runner) Enqueue(job Job) (Job, error) {
	if r.store == nil {
		return Job{}, errors.New("converter store is unavailable")
	}
	clearServerFields(&job)
	job.ID = NewJobID("conv")
	if strings.TrimSpace(job.Image) == "" {
		return Job{}, errors.New("Radiance image is required")
	}
	if job.Source.Kind != SourceLocalCheckpoint && job.Source.Kind != SourceHFRepo {
		return Job{}, fmt.Errorf("invalid source kind %q", job.Source.Kind)
	}
	if job.Source.Kind == SourceHFRepo && strings.TrimSpace(job.Source.Repo) == "" {
		return Job{}, errors.New("Hugging Face repository is required")
	}
	if job.Source.Kind == SourceLocalCheckpoint && strings.TrimSpace(job.Source.LocalPath) == "" {
		return Job{}, errors.New("local checkpoint path is required")
	}
	for _, rel := range []string{job.Source.LocalPath, job.ReuseRADPath} {
		if rel == "" {
			continue
		}
		if err := checkRadPath(rel); err != nil {
			return Job{}, err
		}
	}
	if job.CalibrationID != "" {
		if _, err := r.store.Calibration(job.CalibrationID); err != nil {
			return Job{}, fmt.Errorf("the saved calibration %q does not exist", job.CalibrationID)
		}
	}
	// Only a new job gets the defaults: see corpusKey and Job.kldCorpus.
	job.CorpusID = cmp.Or(job.CorpusID, GeneralCorpusID)
	job.KLDCorpusID = cmp.Or(job.KLDCorpusID, ScoreCorpusID)
	for _, id := range []string{job.CorpusID, job.KLDCorpusID} {
		if _, _, ok := builtinCorpus(id); ok {
			continue
		}
		if _, err := r.store.Corpus(id); err != nil {
			return Job{}, fmt.Errorf("the corpus %q does not exist", id)
		}
	}
	if job.RunCalibration {
		if err := r.checkCalibLayers(job.CalibLayersOverride, job.Source); err != nil {
			return Job{}, err
		}
	}
	if job.DraftSource != nil {
		if err := validateDraftSource(*job.DraftSource); err != nil {
			return Job{}, err
		}
	}
	if err := validateExtraSetFlags(job.ExtraSetFlags); err != nil {
		return Job{}, err
	}
	if err := ValidateRecipe(job.RecipeText); err != nil {
		return Job{}, fmt.Errorf("recipe: %w", err)
	}
	if job.OutputSlug == "" {
		base := job.Source.Repo
		if base == "" {
			base = job.Source.LocalPath
		}
		job.OutputSlug = SanitizeSlug(base)
	}
	if job.OutputFilename == "" {
		job.OutputFilename = job.OutputSlug + ".rad"
	}
	if err := ValidateOutputNames(job.OutputSlug, job.OutputFilename); err != nil {
		return Job{}, err
	}
	if NeedsGPUWindow(job) && len(job.GPUs) == 0 {
		return Job{}, errors.New("select at least one AMD GPU for calibration or KLD stages")
	}
	if job.Name == "" {
		job.Name = job.OutputFilename
	}
	job.Status = JobStatusQueued
	job.CreatedAt = time.Now().UTC()
	job.Stages = buildInitialStages(job)
	if err := r.store.AddJob(job); err != nil {
		return Job{}, err
	}
	r.wake()
	return job, nil
}

// clearServerFields removes what only the server sets on a job. Some of it
// names files and Radiance instances that later steps act on.
func clearServerFields(job *Job) {
	job.ID = ""
	job.OutputRelPath = ""
	job.OutputSizeBytes = 0
	job.SuspendedRadianceIDs = nil
	job.Status = ""
	job.CurrentStage = ""
	job.Stages = nil
	job.KLD = nil
	job.Error = ""
	job.CreatedAt = time.Time{}
	job.StartedAt = time.Time{}
	job.FinishedAt = time.Time{}
	job.Publish = nil
}

// checkCalibLayers checks the layer ranges that a user set for calibration.
// The checkpoint gives the number of layers. When it is not downloaded yet,
// only the form is checked here, and the calibration stage checks the rest.
func (r *Runner) checkCalibLayers(override string, src SourceSpec) error {
	const moreThanAnyModel = 4096
	layers := moreThanAnyModel
	if dir, err := radPath(r.modelsDir, src.LocalPath); err == nil {
		if spec, err := ReadLocalConfigJSON(dir); err == nil {
			layers = spec.NumLayers
		}
	}
	_, err := ParseCalibLayersOverride(override, layers)
	return err
}

func buildInitialStages(job Job) []JobStage {
	var stages []JobStage
	if job.Source.Kind == SourceHFRepo || (job.DraftSource != nil && job.DraftSource.Kind == SourceHFRepo) {
		stages = append(stages, JobStage{Name: StageDownload, Status: StagePending})
	}
	if job.RunCalibration {
		stages = append(stages, JobStage{Name: StageCalibrate, Status: StagePending})
	}
	if job.RunKLD {
		stages = append(stages, JobStage{Name: StageKLDRecord, Status: StagePending})
	}
	stages = append(stages,
		JobStage{Name: StageConvert, Status: StagePending},
		JobStage{Name: StagePromote, Status: StagePending},
	)
	if job.RunKLD {
		stages = append(stages, JobStage{Name: StageKLDRef, Status: StagePending})
	}
	return stages
}

// UpdateJobForResume patches a failed or canceled job before calling Resume.
func (r *Runner) UpdateJobForResume(id string, patch JobPatch) (Job, error) {
	if patch.RecipeText != nil {
		if err := ValidateRecipe(*patch.RecipeText); err != nil {
			return Job{}, fmt.Errorf("recipe: %w", err)
		}
	}
	if patch.CalibLayersOverride != nil {
		job, err := r.store.Job(id)
		if err != nil {
			return Job{}, err
		}
		if err := r.checkCalibLayers(*patch.CalibLayersOverride, job.Source); err != nil {
			return Job{}, err
		}
	}
	return r.store.UpdateJob(id, func(j *Job) error {
		if j.Status != JobStatusFailed && j.Status != JobStatusCanceled {
			return fmt.Errorf("cannot edit job %s while status is %s", id, j.Status)
		}
		if patch.RecipeText != nil {
			j.RecipeText = *patch.RecipeText
		}
		if patch.StripCalib != nil {
			j.StripCalib = *patch.StripCalib
			if j.StripCalib {
				j.RunCalibration = false
			}
		}
		if patch.CalibLayersOverride != nil {
			j.CalibLayersOverride = *patch.CalibLayersOverride
		}
		if patch.Image != nil && strings.TrimSpace(*patch.Image) != "" {
			j.Image = strings.TrimSpace(*patch.Image)
		}
		if patch.DraftSource != nil {
			if patch.DraftSource.Kind == "" && patch.DraftSource.Repo == "" && patch.DraftSource.LocalPath == "" {
				j.DraftSource = nil
			} else {
				if err := validateDraftSource(*patch.DraftSource); err != nil {
					return err
				}
				cp := *patch.DraftSource
				j.DraftSource = &cp
			}
		}
		if patch.ExtraSetFlags != nil {
			if err := validateExtraSetFlags(patch.ExtraSetFlags); err != nil {
				return err
			}
			j.ExtraSetFlags = slices.Clone(patch.ExtraSetFlags)
		}
		if patch.Target != nil {
			j.Target = *patch.Target
		}
		if patch.PlannedHostPoolMiB != nil {
			j.PlannedHostPoolMiB = *patch.PlannedHostPoolMiB
		}
		if patch.UseGPUConvert != nil {
			j.UseGPUConvert = *patch.UseGPUConvert
		}
		if len(patch.GPUs) > 0 {
			j.GPUs = slices.Clone(patch.GPUs)
		}
		if patch.KeepGPUsOnFailure != nil {
			j.KeepGPUsOnFailure = *patch.KeepGPUsOnFailure
		}
		if patch.ServeHints != nil {
			j.ServeHints = patch.ServeHints
		}
		return nil
	})
}

// Resume re-queues a failed or canceled job, resetting incomplete stages while
// keeping already-completed stages intact.
func (r *Runner) Resume(id string) (Job, error) {
	updated, err := r.store.UpdateJob(id, func(j *Job) error {
		if j.Status != JobStatusFailed && j.Status != JobStatusCanceled {
			return fmt.Errorf("job %s is %s and cannot be resumed", id, j.Status)
		}
		j.Status = JobStatusQueued
		j.Error = ""
		j.FinishedAt = time.Time{}
		for i := range j.Stages {
			if j.Stages[i].Status != StageCompleted {
				j.Stages[i].Status = StagePending
				j.Stages[i].Message = ""
				j.Stages[i].FinishedAt = time.Time{}
			}
		}
		return nil
	})
	if err != nil {
		return Job{}, err
	}
	r.wake()
	return updated, nil
}

// Cancel stops a queued or currently running job cleanly, as asked by the
// user.
func (r *Runner) Cancel(id string) error {
	return r.CancelWithReason(id, "Canceled by user")
}

// CancelAll cancels every queued job and then the active one, so that the
// worker finds nothing to go on with. The jobs show reason as their error.
func (r *Runner) CancelAll(reason string) error {
	if r.store == nil {
		return nil
	}
	var errs []error
	for _, status := range []string{JobStatusQueued, JobStatusRunning} {
		for _, job := range r.store.Jobs() {
			if job.Status != status {
				continue
			}
			err := r.CancelWithReason(job.ID, reason)
			if err == nil {
				continue
			}
			// No error for a job that ended by itself, or that was deleted.
			if now, getErr := r.store.Job(job.ID); getErr == nil && (now.Status == JobStatusQueued || now.Status == JobStatusRunning) {
				errs = append(errs, err)
			}
		}
	}
	return errors.Join(errs...)
}

// CancelWithReason is Cancel with the text that the job then shows as the
// reason.
func (r *Runner) CancelWithReason(id, reason string) error {
	_, err := r.store.UpdateJob(id, func(j *Job) error {
		if j.Status != JobStatusQueued {
			return errNotQueued
		}
		j.Status = JobStatusCanceled
		j.Error = reason
		j.FinishedAt = time.Now().UTC()
		return nil
	})
	if !errors.Is(err, errNotQueued) {
		return err
	}
	r.mu.Lock()
	cancel, active := r.activeCancel, r.activeJobID == id
	r.mu.Unlock()
	if active {
		// The worker stops and removes the job's container.
		cancel(canceledError(reason))
		return nil
	}
	job, err := r.store.Job(id)
	if err != nil {
		return err
	}
	return fmt.Errorf("job %s is not active or queued (status: %s)", id, job.Status)
}

// Delete removes a finished/failed/canceled job record and its log file.
func (r *Runner) Delete(id string) error {
	job, err := r.store.Job(id)
	if err != nil {
		return err
	}
	if job.Status == JobStatusRunning || job.Status == JobStatusQueued {
		return fmt.Errorf("cannot delete %s job %s; cancel it first", job.Status, id)
	}
	if err := r.store.writable(); err != nil {
		return err
	}
	// The job is the only record of the instances it paused.
	if err := r.RestoreJobGPUs(context.Background(), id); err != nil {
		return fmt.Errorf("cannot delete job %s: could not start its paused Radiance instance(s) %s again: %w",
			id, strings.Join(job.SuspendedRadianceIDs, ", "), err)
	}
	r.removeStaging(id)
	removeAll(JobLogPath(r.dataDir, id))
	return r.store.DeleteJob(id)
}

// removeStaging deletes what a job left in the staging folder.
func (r *Runner) removeStaging(jobID string) {
	// The ID of a job from an older version can be anything, also "..".
	if !safeSlugRe.MatchString(jobID) {
		slog.Warn("did not delete the staging folder of a Radiance conversion with an unsafe ID", "job", jobID)
		return
	}
	removeAll(StagingDir(r.modelsDir, jobID))
}

// removeAll deletes a file or folder whose record goes away too. An error is
// logged, since the disk space stays in use.
func removeAll(path string) {
	if path == "" {
		return
	}
	if err := os.RemoveAll(path); err != nil {
		slog.Warn("could not delete a file of the Radiance converter", "path", path, "error", err)
	}
}

// DeleteCalibration removes a saved calibration directory (and any KLD ref
// folder attached to it) after checking no queued or running job uses it.
func (r *Runner) DeleteCalibration(id string) error {
	if r.store == nil {
		return errors.New("converter store is unavailable")
	}
	rec, err := r.store.Calibration(id)
	if err != nil {
		return err
	}
	for _, j := range r.store.Jobs() {
		if j.CalibrationID == id && (j.Status == JobStatusQueued || j.Status == JobStatusRunning) {
			return fmt.Errorf("calibration %s is in use by %s job %s", id, j.Status, j.ID)
		}
	}
	if err := r.store.writable(); err != nil {
		return err
	}
	removeAll(rec.DirPath)
	removeAll(rec.KLDRefDir)
	return r.store.DeleteCalibration(id)
}

// DeleteCorpus removes a custom or blended corpus file after checking no queued
// or running job uses it.
func (r *Runner) DeleteCorpus(id string) error {
	if _, _, ok := builtinCorpus(id); ok {
		return errors.New("a built-in corpus cannot be deleted")
	}
	if r.store == nil {
		return errors.New("converter store is unavailable")
	}
	entry, err := r.store.Corpus(id)
	if err != nil {
		return err
	}
	for _, j := range r.store.Jobs() {
		if (j.CorpusID == id || j.KLDCorpusID == id) && (j.Status == JobStatusQueued || j.Status == JobStatusRunning) {
			return fmt.Errorf("corpus %s is in use by %s job %s", id, j.Status, j.ID)
		}
	}
	if err := r.store.writable(); err != nil {
		return err
	}
	removeAll(entry.Path)
	return r.store.DeleteCorpus(id)
}

// RestoreJobGPUs starts all Radiance instances again that jobID paused. The
// job keeps them on record until that worked.
func (r *Runner) RestoreJobGPUs(ctx context.Context, jobID string) error {
	job, err := r.store.Job(jobID)
	if err != nil {
		return err
	}
	return r.restore(ctx, job.ID, job.SuspendedRadianceIDs)
}

// RestoreInstance finds any job holding instID in SuspendedRadianceIDs and
// restores that Radiance instance immediately.
func (r *Runner) RestoreInstance(ctx context.Context, instID string) error {
	if r.store == nil || instID == "" {
		return nil
	}
	for _, job := range r.store.Jobs() {
		if slices.Contains(job.SuspendedRadianceIDs, instID) {
			return r.restore(ctx, job.ID, []string{instID})
		}
	}
	return nil
}

func (r *Runner) restore(ctx context.Context, jobID string, instIDs []string) error {
	if len(instIDs) == 0 {
		return nil
	}
	if r.coord != nil {
		if err := r.coord.ReleaseGPUs(ctx, jobID, instIDs); err != nil {
			return err
		}
	}
	return r.store.forgetPaused(jobID, instIDs)
}

// Status returns the current active job ID (or "") and total queued jobs.
func (r *Runner) Status() (activeID string, queued int) {
	r.mu.Lock()
	activeID = r.activeJobID
	r.mu.Unlock()
	if r.store != nil {
		for _, j := range r.store.Jobs() {
			if j.Status == JobStatusQueued {
				queued++
			}
		}
	}
	return activeID, queued
}

// broadcaster returns or creates a job's live log broadcaster.
func (r *Runner) broadcaster(id string) *broadcast.Broadcaster[string] {
	r.mu.Lock()
	defer r.mu.Unlock()
	b, ok := r.logs[id]
	if !ok {
		b = broadcast.New[string](logHistorySize, 256)
		r.logs[id] = b
	}
	return b
}

func (r *Runner) SubscribeLogs(id string) chan string       { return r.broadcaster(id).Subscribe() }
func (r *Runner) UnsubscribeLogs(id string, ch chan string) { r.broadcaster(id).Unsubscribe(ch) }
func (r *Runner) RecentLogs(id string) []string {
	lines := r.broadcaster(id).History()
	if len(lines) > 0 {
		return lines
	}
	raw, err := os.ReadFile(JobLogPath(r.dataDir, id))
	if err != nil {
		return nil
	}
	all := strings.Split(strings.TrimRight(string(raw), "\n"), "\n")
	if len(all) > logHistorySize {
		all = all[len(all)-logHistorySize:]
	}
	return all
}

func (r *Runner) wake() {
	select {
	case r.wakeCh <- struct{}{}:
	default:
	}
}

func (r *Runner) loop() {
	defer close(r.stoppedCh)
	for r.ctx.Err() == nil {
		// executeJob takes the job out of the queue in every case, so this
		// does not spin.
		if next, ok := r.nextQueuedJob(); ok {
			r.executeJob(next.ID)
			continue
		}
		select {
		case <-r.ctx.Done():
		case <-r.wakeCh:
		}
	}
}

func (r *Runner) nextQueuedJob() (Job, bool) {
	if r.store == nil {
		return Job{}, false
	}
	jobs := r.store.Jobs()
	// Jobs() is newest-first; pick oldest queued job (FIFO).
	for i := len(jobs) - 1; i >= 0; i-- {
		if jobs[i].Status == JobStatusQueued {
			return jobs[i], true
		}
	}
	return Job{}, false
}

func (r *Runner) makeLogger(jobID string) (func(string), func()) {
	b := r.broadcaster(jobID)
	err := privateDir(LogsDir(r.dataDir))
	var f *os.File
	if err == nil {
		f, err = os.OpenFile(JobLogPath(r.dataDir, jobID), os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
	}
	if err != nil {
		slog.Warn("could not open the log file of a Radiance conversion", "job", jobID, "error", err)
		b.Broadcast("[llama-toolchest] This log is not saved to a file: " + err.Error())
		return b.Broadcast, func() {}
	}
	logf := func(line string) {
		b.Broadcast(line)
		_, _ = f.WriteString(line + "\n")
	}
	return logf, func() { _ = f.Close() }
}

// setActive records which job the worker has; "" for none.
func (r *Runner) setActive(id string, cancel context.CancelCauseFunc) {
	r.mu.Lock()
	r.activeJobID, r.activeCancel = id, cancel
	r.mu.Unlock()
}

// executeJob runs a queued job to its end.
func (r *Runner) executeJob(id string) {
	ctx, cancel := context.WithCancelCause(r.ctx)
	// Before the job leaves the queue, so that a cancel finds it either
	// queued or active.
	r.setActive(id, cancel)
	defer func() {
		r.setActive("", nil)
		cancel(nil)
	}()
	if ctx.Err() != nil {
		return
	}

	job, err := r.store.UpdateJob(id, func(j *Job) error {
		if j.Status != JobStatusQueued {
			return errNotQueued
		}
		j.Status = JobStatusRunning
		j.Error = ""
		if j.StartedAt.IsZero() {
			j.StartedAt = time.Now().UTC()
		}
		return nil
	})
	if errors.Is(err, errNotQueued) || errors.Is(err, ErrNotFound) {
		return
	}
	logf, closeLog := r.makeLogger(id)
	defer closeLog()
	if err != nil {
		r.saveOutcome(id, func(j *Job) {
			j.Status = JobStatusFailed
			j.Error = "The job could not start, because its state could not be saved: " + err.Error()
			j.FinishedAt = time.Now().UTC()
		})
		slog.Error("a Radiance conversion could not start", "job", id, "error", err)
		return
	}

	runErr := r.runJobStages(ctx, &job, logf)
	r.saveOutcome(id, func(j *Job) {
		j.CurrentStage = ""
		j.OutputRelPath = job.OutputRelPath
		j.OutputSizeBytes = job.OutputSizeBytes
		j.CalibrationID = job.CalibrationID
		j.StripCalib = job.StripCalib
		j.KLD = job.KLD
		j.Stages = job.Stages
		endJob(j, runErr, context.Cause(ctx))
		job = *j
	})
	switch {
	case job.Status == JobStatusCompleted:
	case context.Cause(ctx) != nil:
		slog.Info("Radiance conversion stopped", "job", id, "reason", context.Cause(ctx))
	default:
		slog.Warn("Radiance conversion failed", "job", id, "error", runErr)
	}
}

// endJob sets the end state of a job whose stages returned runErr. cause is
// why the job was stopped, nil when it was not. A stage that still runs is
// where the job failed.
func endJob(j *Job, runErr, cause error) {
	j.FinishedAt = time.Now().UTC()
	stage := ""
	switch {
	case runErr == nil:
		j.Status, j.Error = JobStatusCompleted, ""
		return
	case errors.Is(cause, errShutdown):
		j.Status, j.Error, stage = JobStatusFailed, interruptedError, interruptedStage
	case cause != nil:
		j.Status, j.Error, stage = JobStatusCanceled, cause.Error(), cause.Error()
	default:
		j.Status, j.Error, stage = JobStatusFailed, runErr.Error(), runErr.Error()
	}
	for i := range j.Stages {
		if j.Stages[i].Status == StageRunning {
			j.Stages[i].Status = StageFailed
			j.Stages[i].Message = stage
			j.Stages[i].FinishedAt = j.FinishedAt
		}
	}
}

// saveOutcome saves the end state of a job. When it cannot be saved, it
// stays in memory: the page shows it, and the worker does not take the job
// again.
func (r *Runner) saveOutcome(id string, fn func(*Job)) {
	if err := r.store.updateJobAlways(id, fn); err != nil {
		slog.Error("could not save the state of a Radiance conversion", "job", id, "error", err)
	}
}

// runJobStages runs what is left of a job. It marks the stages that it starts
// and completes; endJob marks the one that an error ends.
func (r *Runner) runJobStages(ctx context.Context, job *Job, logf func(string)) (err error) {
	// Stage 1: Checkpoint (and optional draft model) acquisition (no GPUs required;
	// main Radiance stays running).
	checkpointDir, draftDir, err := r.resolveCheckpoints(ctx, job, logf)
	if err != nil {
		return err
	}

	p, gpus, err := r.placement(ctx)
	if err != nil {
		return err
	}

	if !job.RunCalibration || !job.UsesCalibration() {
		r.skipStage(job, StageCalibrate, "Not needed")
	}

	// Determine which GPU phases actually still need to run (accounting for
	// completed stages on Resume and already-saved calibrations).
	needPreGPU := r.needsPreConvertGPU(job)
	needConvertGPU := job.UseGPUConvert && !stageDone(job, StageConvert) && len(job.GPUs) > 0
	needPostGPU := job.RunKLD && !stageDone(job, StageKLDRef)

	// If calibration or KLD recording is needed for a checkpoint with a PLE/n-gram
	// table (e.g. Qwen4-35B-A3B), Radiance requires a .rad container mapping to
	// serve it. Pack a temporary unquantized BF16 .rad on CPU *before* opening the
	// GPU swap window so running Radiance instances stay hot during packing.
	bf16RefPath := ""
	if needPreGPU && r.needsBF16RefContainer(job, checkpointDir) {
		bf16RefPath, err = r.ensureBF16RefContainer(ctx, *job, p, checkpointDir, logf)
		if err != nil {
			return err
		}
		defer func() {
			if bf16RefPath != "" {
				_ = os.Remove(bf16RefPath)
			}
		}()
	}

	var swap *SwapWindow
	openSwap := func() error {
		if swap != nil {
			return nil
		}
		w := &SwapWindow{store: r.store, coord: r.coord, logf: logf}
		if err := w.Open(ctx, *job); err != nil {
			return err
		}
		swap = w
		return nil
	}
	closeSwap := func(failed bool) {
		var cerr error
		if errors.Is(context.Cause(ctx), errShutdown) {
			// A start would not end before toolchest does. The next start of
			// toolchest finds the instances on record and starts them.
			cerr = swap.hold(context.WithoutCancel(ctx), "Leaving Radiance paused until llama-toolchest starts again")
		} else {
			cerr = swap.Close(context.WithoutCancel(ctx), failed, job.KeepGPUsOnFailure)
		}
		if cerr != nil {
			slog.Warn("could not start the Radiance instances again after a conversion", "job", job.ID, "error", cerr)
			logf("[llama-toolchest] Could not start the paused Radiance instance(s) again: " + cerr.Error() + ". Click Restore GPUs to try again.")
		}
		swap = nil
	}
	defer func() {
		if swap != nil {
			closeSwap(err != nil && ctx.Err() == nil)
		}
	}()

	r.mu.Lock()
	preHook := r.preConvertFn
	postHook := r.postPromoteFn
	r.mu.Unlock()

	if needPreGPU && preHook != nil {
		if err = openSwap(); err != nil {
			return err
		}
		if err = preHook(ctx, r, job, p, gpus, checkpointDir, logf); err != nil {
			return err
		}
		// Remove temporary BF16 reference container as soon as GPU recording finishes
		// to free staging space before writing the quantized output .rad.
		if bf16RefPath != "" {
			_ = os.Remove(bf16RefPath)
			bf16RefPath = ""
		}
		// If neither convert nor post-promote KLD uses GPUs, restore Radiance right
		// away so serving stays hot during CPU-only rad-convert.
		if !needConvertGPU && !needPostGPU && swap != nil {
			closeSwap(false)
		}
	} else if rec, err := r.store.Calibration(job.CalibrationID); err == nil {
		r.markReused(job, rec, logf)
	}

	if !stageDone(job, StageConvert) && job.UsesCalibration() {
		calibDir, err := r.calibrationDir(*job)
		if err != nil {
			return err
		}
		if calibDir == "" {
			// From here on, this is a job with Strip calibration on: the saved
			// recipe and the model card must say what rad-convert did.
			logf("[llama-toolchest] This job has no calibration data. The calibration options of the recipe are left out, so each value is rounded to the nearest one")
			job.StripCalib = true
		}
	}

	// Convert stage (GPU-accelerated rad-convert --gpus when UseGPUConvert is enabled,
	// otherwise CPU-only rad-convert --cpu).
	if !stageDone(job, StageConvert) {
		if needConvertGPU {
			if err = openSwap(); err != nil {
				return err
			}
		}
		r.markStage(job, StageConvert, StageRunning, "")
		var uncalibrated int
		if uncalibrated, err = r.runConvertStage(ctx, *job, p, gpus, checkpointDir, draftDir, logf); err != nil {
			r.removeStaging(job.ID)
			return err
		}
		msg := ""
		if uncalibrated > 0 {
			msg = fmt.Sprintf("%d weight(s) had no calibration data and were rounded to the nearest value", uncalibrated)
			logf("[llama-toolchest] " + msg)
		}
		r.markStage(job, StageConvert, StageCompleted, msg)
	}

	// Promote stage (atomic rename into <models>/rad/local--<slug>/).
	if !stageDone(job, StagePromote) {
		r.markStage(job, StagePromote, StageRunning, "")
		effRecipe := job.RecipeText
		if job.StripCalib {
			effRecipe = StripCalibration(effRecipe)
		}
		rel, size, err := PromoteStagedOutput(r.modelsDir, job.ID, job.OutputSlug, job.OutputFilename, effRecipe)
		if err != nil {
			return err
		}
		job.OutputRelPath = rel
		job.OutputSizeBytes = size
		cardMD := GenerateModelCard(*job, "")
		_ = atomicfile.WriteMode(filepath.Join(OutputDir(r.modelsDir, job.OutputSlug), "README.md"), []byte(cardMD), 0o644)
		logf(fmt.Sprintf("[llama-toolchest] Promoted %s (%.2f GiB)", rel, float64(size)/(1<<30)))
		r.markStage(job, StagePromote, StageCompleted, rel)
	}

	if needPostGPU && postHook != nil {
		if err = openSwap(); err != nil {
			return err
		}
		if err = postHook(ctx, r, job, p, gpus, checkpointDir, logf); err != nil {
			return err
		}
		// Refresh local README.md so KLD metrics are included in the local card.
		if job.OutputSlug != "" {
			cardMD := GenerateModelCard(*job, "")
			_ = atomicfile.WriteMode(filepath.Join(OutputDir(r.modelsDir, job.OutputSlug), "README.md"), []byte(cardMD), 0o644)
		}
	}

	return nil
}

func validateDraftSource(ds SourceSpec) error {
	switch ds.Kind {
	case SourceHFRepo:
		if strings.TrimSpace(ds.Repo) == "" {
			return errors.New("draft Hugging Face repository is required")
		}
	case SourceLocalCheckpoint:
		if strings.TrimSpace(ds.LocalPath) == "" {
			return errors.New("draft local checkpoint path is required")
		}
	default:
		return fmt.Errorf("invalid draft source kind %q", ds.Kind)
	}
	if ds.LocalPath != "" {
		return checkRadPath(ds.LocalPath)
	}
	return nil
}

func validateExtraSetFlags(flags []string) error {
	for _, f := range flags {
		k, v, ok := strings.Cut(strings.TrimSpace(f), "=")
		if !ok || k == "" || v == "" || strings.ContainsAny(f, " \t\n\r") {
			return fmt.Errorf("invalid --set flag %q (expected key=value)", f)
		}
	}
	return nil
}

// resolveCheckpoints returns the folders of the model and of the draft model
// ("" without one), after it downloaded what is not there yet.
func (r *Runner) resolveCheckpoints(ctx context.Context, job *Job, logf func(string)) (mainDir, draftDir string, err error) {
	if mainDir, err = r.checkpointHere(job.Source, "local checkpoint"); err != nil {
		return "", "", err
	}
	download := job.Source.Kind == SourceHFRepo
	repos := []string{}
	if download {
		repos = append(repos, job.Source.Repo)
	}
	if job.DraftSource != nil {
		if draftDir, err = r.checkpointHere(*job.DraftSource, "local draft checkpoint"); err != nil {
			return "", "", err
		}
		if job.DraftSource.Kind == SourceHFRepo {
			download = true
			repos = append(repos, "draft "+job.DraftSource.Repo)
		}
	}
	allHere := mainDir != "" && (job.DraftSource == nil || draftDir != "")
	if !download || (allHere && stageDone(job, StageDownload)) {
		return mainDir, draftDir, nil
	}

	r.markStage(job, StageDownload, StageRunning, strings.Join(repos, " + "))
	if mainDir == "" {
		if mainDir, err = r.fetchCheckpoint(ctx, &job.Source, logf); err != nil {
			return "", "", err
		}
	}
	if job.DraftSource != nil && draftDir == "" {
		logf("[llama-toolchest] Acquiring draft model checkpoint: " + job.DraftSource.Repo)
		if draftDir, err = r.fetchCheckpoint(ctx, job.DraftSource, logf); err != nil {
			return "", "", err
		}
	}
	doneMsg := job.Source.LocalPath
	if job.DraftSource != nil && job.DraftSource.LocalPath != "" {
		doneMsg += " + " + job.DraftSource.LocalPath
	}
	r.markStage(job, StageDownload, StageCompleted, doneMsg)
	return mainDir, draftDir, nil
}

// checkpointHere returns the folder of a checkpoint that is on this machine.
// It returns "" for a Hugging Face one that is not here in full. A local one
// must exist; label names it in the error.
func (r *Runner) checkpointHere(src SourceSpec, label string) (string, error) {
	dir, err := radPath(r.modelsDir, src.LocalPath)
	if src.Kind == SourceHFRepo {
		if err != nil || !radiance.CheckpointComplete(dir) {
			return "", nil
		}
		return dir, nil
	}
	if err != nil {
		return "", fmt.Errorf("%s: %w", label, err)
	}
	if _, err := os.Stat(dir); err != nil {
		return "", fmt.Errorf("%s %s not found: %w", label, src.LocalPath, err)
	}
	return dir, nil
}

// fetchCheckpoint downloads a Hugging Face checkpoint, and notes in src where
// it is.
func (r *Runner) fetchCheckpoint(ctx context.Context, src *SourceSpec, logf func(string)) (string, error) {
	if r.fetcher == nil {
		return "", errors.New("checkpoint downloader is not configured")
	}
	dir, err := r.fetcher.EnsureCheckpoint(ctx, src.Repo, logf)
	if err != nil {
		return "", err
	}
	if rel, err := filepath.Rel(radDir(r.modelsDir), dir); err == nil && filepath.IsLocal(rel) {
		src.LocalPath = filepath.ToSlash(rel)
	}
	return dir, nil
}

func (r *Runner) needsPreConvertGPU(job *Job) bool {
	needCal := job.RunCalibration && job.UsesCalibration() && !stageDone(job, StageCalibrate)
	needKLD := job.RunKLD && !stageDone(job, StageKLDRecord)
	if !needCal && !needKLD {
		return false
	}
	if job.CalibrationID != "" && r.store != nil {
		if rec, err := r.store.Calibration(job.CalibrationID); err == nil {
			if rec.Complete {
				needCal = false
			}
			if rec.HasKLDRef && rec.KLDRefDir != "" {
				needKLD = false
			}
		}
	}
	return needCal || needKLD
}

func (r *Runner) needsBF16RefContainer(job *Job, checkpointDir string) bool {
	if !r.needsPreConvertGPU(job) {
		return false
	}
	spec, err := ReadLocalConfigJSON(checkpointDir)
	return err == nil && spec.HasNGramTable
}

func bf16RefContainerPath(modelsDir, jobID string) string {
	return filepath.Join(StagingDir(modelsDir, jobID), "bf16-ref.rad")
}

func (r *Runner) ensureBF16RefContainer(ctx context.Context, job Job, p radiance.Placement, checkpointDir string, logf func(string)) (string, error) {
	outPath := bf16RefContainerPath(r.modelsDir, job.ID)
	if info, err := os.Stat(outPath); err == nil && info.Size() > 0 {
		logf("[llama-toolchest] Reusing existing temporary BF16 .rad container for calibration/KLD")
		return outPath, nil
	}
	if err := radiance.EnsureImage(ctx, r.eng, job.Image, logf); err != nil {
		return "", err
	}
	stagingDir := StagingDir(r.modelsDir, job.ID)
	mounts, err := ConvertMounts(p, checkpointDir, "", RecipesDir(r.dataDir), "", "", stagingDir)
	if err != nil {
		return "", err
	}
	spec := jobContainer(job, "-bf16ref", p, mounts)
	spec.Entrypoint = []string{"rad-convert"}
	spec.Cmd = []string{checkpointDir, "-o", outPath, "--cpu", "--max-ctx", "8192", "--max-seqs", "1", "--kv-cache-dtype", "i8"}
	useCPU(&spec, p)
	logf("[llama-toolchest] Model has a PLE/n-gram table: packing temporary BF16 .rad container on CPU before GPU swap...")
	if err := r.runContainer(ctx, spec, logf); err != nil {
		_ = os.Remove(outPath)
		return "", fmt.Errorf("pack temporary BF16 .rad for calibration: %w", err)
	}
	return outPath, nil
}

// noCalibrationLine is in the warning that rad-convert prints for a weight
// whose rule asks for calibration data that is not there.
const noCalibrationLine = "no calibration for '"

// runConvertStage runs rad-convert. It returns how many weights had no
// calibration data although the recipe asks for it.
func (r *Runner) runConvertStage(ctx context.Context, job Job, p radiance.Placement, hostGPUs []monitor.GPUInfo, checkpointDir, draftDir string, logf func(string)) (uncalibrated int, err error) {
	if err := radiance.EnsureImage(ctx, r.eng, job.Image, logf); err != nil {
		return 0, err
	}
	effRecipe := job.RecipeText
	if job.StripCalib {
		effRecipe = StripCalibration(effRecipe)
	}
	if err := os.MkdirAll(RecipesDir(r.dataDir), 0o755); err != nil {
		return 0, err
	}
	recipePath := filepath.Join(RecipesDir(r.dataDir), job.ID+".recipe")
	if err := atomicfile.WriteMode(recipePath, []byte(effRecipe), 0o644); err != nil {
		return 0, err
	}

	calibDir, err := r.calibrationDir(job)
	if err != nil {
		return 0, err
	}
	if calibDir != "" {
		// A calibration of an older version of toolchest is not finished yet.
		weights, err := finishCalibrationDir(ctx, calibDir)
		if err != nil {
			return 0, err
		}
		if weights == 0 {
			return 0, fmt.Errorf("the saved calibration %s has no data that rad-convert can read", job.CalibrationID)
		}
	}
	reuseFile := ""
	if job.ReuseRADPath != "" {
		if reuseFile, err = radPath(r.modelsDir, job.ReuseRADPath); err != nil {
			return 0, err
		}
	}
	stagingDir := StagingDir(r.modelsDir, job.ID)
	mounts, err := ConvertMounts(p, checkpointDir, draftDir, RecipesDir(r.dataDir), calibDir, reuseFile, stagingDir)
	if err != nil {
		return 0, err
	}

	outPath := filepath.Join(stagingDir, job.OutputFilename)
	useGPU := job.UseGPUConvert && len(job.GPUs) > 0
	cmd := []string{checkpointDir, "--recipe", recipePath, "-o", outPath}
	if draftDir != "" {
		cmd = append(cmd, "--draft-model", draftDir)
	}
	for _, kv := range job.ExtraSetFlags {
		if kv = strings.TrimSpace(kv); kv != "" {
			cmd = append(cmd, "--set", kv)
		}
	}
	spec := jobContainer(job, "", p, mounts)
	spec.Entrypoint = []string{"rad-convert"}
	if calibDir != "" {
		// Recipes expand $CALIB; do NOT set RADIANCE_CALIB_DIR here, as Radiance's
		// architecture declare checks treat RADIANCE_CALIB_DIR as active calibration
		// recording mode and reject quantized/rotated expert formats.
		// Some recipes have names of their own for the data of the experts and
		// of the MTP layers. One calibration here holds all of it.
		for _, name := range []string{"CALIB", "EXPCALIB", "MTP_CALIB"} {
			spec.Env = append(spec.Env, name+"="+calibDir)
		}
	}
	if useGPU {
		// rad-convert numbers the GPUs that the container sees from 0.
		seen := make([]int, len(job.GPUs))
		for i := range seen {
			seen[i] = i
		}
		cmd = append(cmd, "--gpus", joinInts(seen))
		if err := useGPUs(&spec, p, job.GPUs, hostGPUs); err != nil {
			return 0, err
		}
	} else {
		cmd = append(cmd, "--cpu")
		useCPU(&spec, p)
	}
	if job.Target.TargetContextTokens > 0 {
		cmd = append(cmd, "--max-ctx", fmt.Sprintf("%d", job.Target.TargetContextTokens))
		if job.Target.TargetContextTokens > 262144 {
			cmd = append(cmd, "--max-tok", "2048")
		}
	}
	if job.Target.KVCacheDType == "i8" || job.Target.KVCacheDType == "bf16" {
		cmd = append(cmd, "--kv-cache-dtype", job.Target.KVCacheDType)
	}
	if reuseFile != "" {
		cmd = append(cmd, "--reuse", reuseFile)
	}
	spec.Cmd = cmd
	if useGPU {
		logf(fmt.Sprintf("[llama-toolchest] Running GPU-accelerated rad-convert on GPU(s) %v (%s) -> %s", job.GPUs, job.Image, job.OutputFilename))
	} else {
		logf(fmt.Sprintf("[llama-toolchest] Running rad-convert (%s) -> %s", job.Image, job.OutputFilename))
	}
	err = r.runContainer(ctx, spec, func(line string) {
		logf(line)
		if strings.Contains(line, noCalibrationLine) {
			uncalibrated++
		}
	})
	return uncalibrated, err
}

// calibrationDir returns the folder that $CALIB stands for in the job's
// recipe; "" when the job has no calibration, or its recipe reads none.
func (r *Runner) calibrationDir(job Job) (string, error) {
	if !job.UsesCalibration() || job.CalibrationID == "" {
		return "", nil
	}
	rec, err := r.store.Calibration(job.CalibrationID)
	switch {
	case err != nil:
		return "", fmt.Errorf("the saved calibration of this job is gone: %w", err)
	case rec.Complete || len(rec.LayersCompleted) > 0:
		return rec.DirPath, nil
	case rec.HasKLDRef:
		// A job that only checks the quality records a KLD reference alone.
		return "", nil
	}
	return "", fmt.Errorf("the saved calibration %s has no data", rec.ID)
}

func stageDone(job *Job, name string) bool {
	for _, s := range job.Stages {
		if s.Name == name {
			return s.Status == StageCompleted
		}
	}
	return false
}

// skipStage marks a stage that a job has but does not need. A stage that ran
// keeps its result.
func (r *Runner) skipStage(job *Job, name, msg string) {
	i := slices.IndexFunc(job.Stages, func(s JobStage) bool { return s.Name == name })
	if i >= 0 && job.Stages[i].Status != StageCompleted && job.Stages[i].Status != StageSkipped {
		r.markStage(job, name, StageSkipped, msg)
	}
}

func (r *Runner) markStage(job *Job, name, status, msg string) {
	now := time.Now().UTC()
	found := false
	for i := range job.Stages {
		if job.Stages[i].Name == name {
			found = true
			job.Stages[i].Status = status
			job.Stages[i].Message = msg
			if status == StageRunning {
				job.Stages[i].StartedAt = now
				job.CurrentStage = name
			} else if status == StageCompleted || status == StageFailed || status == StageSkipped {
				job.Stages[i].FinishedAt = now
			}
			break
		}
	}
	if !found {
		st := JobStage{Name: name, Status: status, Message: msg}
		if status == StageRunning {
			st.StartedAt = now
			job.CurrentStage = name
		} else {
			st.FinishedAt = now
		}
		job.Stages = append(job.Stages, st)
	}
	if r.store != nil {
		_, err := r.store.UpdateJob(job.ID, func(j *Job) error {
			j.CurrentStage = job.CurrentStage
			j.Stages = slices.Clone(job.Stages)
			j.Source = job.Source
			if job.DraftSource != nil {
				cp := *job.DraftSource
				j.DraftSource = &cp
			}
			j.OutputRelPath = job.OutputRelPath
			j.OutputSizeBytes = job.OutputSizeBytes
			j.CalibrationID = job.CalibrationID
			j.KLD = job.KLD
			return nil
		})
		if err != nil {
			slog.Warn("could not save the progress of a Radiance conversion", "job", job.ID, "stage", name, "error", err)
		}
	}
}
