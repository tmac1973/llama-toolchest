package radconvert

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
)

// RadianceConflictInfo describes one running or starting Radiance instance
// holding GPUs that a conversion/calibration job wants.
type RadianceConflictInfo struct {
	ID       string   `json:"id"`
	GPUs     []int    `json:"gpus"`
	Models   []string `json:"models,omitempty"`
	Locked   bool     `json:"locked"`
	InFlight int      `json:"in_flight"`
}

// GPUConflictReport summarizes everything currently holding the target GPUs.
type GPUConflictReport struct {
	GPUs               []int                  `json:"gpus"`
	RadianceInstances  []RadianceConflictInfo `json:"radiance_instances,omitempty"`
	IdleRouterModels   []string               `json:"idle_router_models,omitempty"`
	BlockingOccupants  []string               `json:"blocking_occupants,omitempty"`
	HasLockedRadiance  bool                   `json:"has_locked_radiance,omitempty"`
	HasActiveInFlight  bool                   `json:"has_active_in_flight,omitempty"`
	CanAcquireWithStop bool                   `json:"can_acquire_with_stop"`
}

// GPUCoordinator bridges the converter runner to toolchest's whole-GPU
// reservations, router idle-LLM eviction, and Radiance instance pause/restore.
type GPUCoordinator interface {
	CheckConflicts(gpus []int) (GPUConflictReport, error)
	AcquireGPUs(ctx context.Context, jobID string, gpus []int, pauseRadianceIDs []string) (suspendedIDs []string, err error)
	ReleaseGPUs(ctx context.Context, jobID string, restoreIDs []string) error
	ActiveJobGPUs() (jobID string, gpus []int)
	WaitRadianceReady(ctx context.Context, instanceID string) error
}

// CheckpointFetcher bridges inline Hugging Face checkpoint downloads into
// toolchest's resumable downloader.
type CheckpointFetcher interface {
	EnsureCheckpoint(ctx context.Context, repo string, logf func(string)) (localDir string, err error)
}

// SwapWindow manages a single batched GPU acquisition/release window for one
// job so conflicting Radiance servers (e.g. a tp=4 main server) are paused at
// most once and restored at most once per conversion job.
type SwapWindow struct {
	store     *Store
	coord     GPUCoordinator
	jobID     string
	gpus      []int
	suspended []string
	opened    bool
	logf      func(string)
}

// Open acquires whole-GPU reservation, unloads idle router/helper LLMs, pauses
// confirmed conflicting unlocked Radiance instances, and persists
// SuspendedRadianceIDs to Store BEFORE any GPU container launches.
func (w *SwapWindow) Open(ctx context.Context, job Job) error {
	if w.coord == nil {
		return nil
	}
	report, err := w.coord.CheckConflicts(job.GPUs)
	if err != nil {
		return err
	}
	if len(report.BlockingOccupants) > 0 {
		return fmt.Errorf("cannot acquire GPUs %v: blocked by %s", job.GPUs, strings.Join(report.BlockingOccupants, "; "))
	}
	if report.HasLockedRadiance {
		var locked []string
		for _, r := range report.RadianceInstances {
			if r.Locked {
				locked = append(locked, r.ID)
			}
		}
		return fmt.Errorf("cannot pause locked Radiance instance(s) %s; unlock them on the Server page first", strings.Join(locked, ", "))
	}
	if report.HasActiveInFlight {
		return errors.New("cannot pause Radiance instance while requests are actively in flight; try again when idle")
	}

	var toPause []string
	for _, r := range report.RadianceInstances {
		toPause = append(toPause, r.ID)
	}
	if len(toPause) > 0 && !job.PauseConflictingRadiance {
		return fmt.Errorf("GPUs %v are held by running Radiance instance(s) %s; enable 'Pause for GPU stages & restore when done' or stop them first",
			job.GPUs, strings.Join(toPause, ", "))
	}
	if len(toPause) > 0 && w.logf != nil {
		w.logf("Pausing conflicting Radiance instance(s) for GPU stages: " + strings.Join(toPause, ", "))
	}

	suspended, err := w.coord.AcquireGPUs(ctx, job.ID, job.GPUs, toPause)
	if err != nil {
		return err
	}
	w.jobID = job.ID
	w.gpus = slices.Clone(job.GPUs)
	w.suspended = slices.Clone(suspended)
	w.opened = true

	if len(suspended) > 0 && w.store != nil {
		_, _ = w.store.UpdateJob(job.ID, func(j *Job) error {
			j.SuspendedRadianceIDs = slices.Clone(suspended)
			return nil
		})
	}
	return nil
}

// Close releases the whole-GPU reservation and restores suspended Radiance
// instances once — unless failed && keepGPUsOnFailure is true (in which case
// GPUs stay free for an immediate retry and SuspendedRadianceIDs remain
// persisted for RestoreJobGPUs / RestoreInstance).
func (w *SwapWindow) Close(ctx context.Context, failed, keepGPUsOnFailure bool) error {
	if !w.opened || w.coord == nil {
		return nil
	}
	w.opened = false
	restoreIDs := w.suspended
	if failed && keepGPUsOnFailure {
		if w.logf != nil && len(restoreIDs) > 0 {
			w.logf("Keeping GPUs free for retry (suspended Radiance instance(s) held: " + strings.Join(restoreIDs, ", ") + ")")
		}
		// Release the active job GPU lock without restarting the suspended Radiance instances.
		return w.coord.ReleaseGPUs(ctx, w.jobID, nil)
	}
	if len(restoreIDs) > 0 && w.logf != nil {
		w.logf("Restoring paused Radiance instance(s): " + strings.Join(restoreIDs, ", "))
	}
	err := w.coord.ReleaseGPUs(ctx, w.jobID, restoreIDs)
	if w.store != nil && len(restoreIDs) > 0 {
		_, _ = w.store.UpdateJob(w.jobID, func(j *Job) error {
			j.SuspendedRadianceIDs = nil
			return nil
		})
	}
	w.suspended = nil
	return err
}
