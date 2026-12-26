package api

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"path/filepath"
	"slices"
	"sync"
	"time"

	"github.com/tmac1973/llama-toolchest/internal/models"
	"github.com/tmac1973/llama-toolchest/internal/monitor"
	"github.com/tmac1973/llama-toolchest/internal/radconvert"
	"github.com/tmac1973/llama-toolchest/internal/radiance"
)

// radConvertGPUCoord connects radconvert.Runner to toolchest's whole-GPU
// reservations, idle router eviction, and Radiance instance pause/restore.
type radConvertGPUCoord struct {
	s *Server

	mu         sync.Mutex
	activeJob  string
	activeGPUs []int
}

func (c *radConvertGPUCoord) ActiveJobGPUs() (string, []int) {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.activeJob, slices.Clone(c.activeGPUs)
}

func (c *radConvertGPUCoord) CheckConflicts(gpus []int) (radconvert.GPUConflictReport, error) {
	s := c.s
	readings := s.gpuReadings()
	report := radconvert.GPUConflictReport{GPUs: slices.Clone(gpus)}

	for _, gpu := range gpus {
		if len(readings) > 0 && !slices.ContainsFunc(readings, func(g monitor.GPUInfo) bool { return g.Index == gpu }) {
			return report, fmt.Errorf("GPU %d does not exist on this host", gpu)
		}
	}

	// Collect conflicting Radiance instances (running, starting, or locked).
	seenInst := map[string]bool{}
	if s.radiance != nil {
		for _, inst := range s.radiance.Instances() {
			if !s.radianceHolds(inst) {
				continue
			}
			overlap := false
			for _, g := range gpus {
				if slices.Contains(inst.GPUs, g) {
					overlap = true
					break
				}
			}
			if !overlap || seenInst[inst.ID] {
				continue
			}
			seenInst[inst.ID] = true
			var modelNames []string
			for _, m := range inst.Models {
				modelNames = append(modelNames, m.Name)
			}
			inFlight := int(s.radianceInFlightCount(inst.ID))
			info := radconvert.RadianceConflictInfo{
				ID:       inst.ID,
				GPUs:     slices.Clone(inst.GPUs),
				Models:   modelNames,
				Locked:   inst.Locked,
				InFlight: inFlight,
			}
			report.RadianceInstances = append(report.RadianceInstances, info)
			if inst.Locked {
				report.HasLockedRadiance = true
			}
			if inFlight > 0 {
				report.HasActiveInFlight = true
			}
		}
	}

	// Idle router models that will be evicted automatically when GPU stages start.
	for _, idle := range s.radianceIdleLLMs(gpus) {
		if m, err := s.registry.Get(idle.id); err == nil && m != nil {
			report.IdleRouterModels = append(report.IdleRouterModels, m.PublicName())
		}
	}

	// Non-Radiance blocking occupants (busy router models, generation, forks,
	// Basalt).
	for _, gpu := range gpus {
		for _, occ := range s.gpuOccupants(gpu, "", "", "", true) {
			// Skip Radiance entries (already captured in RadianceInstances) and self.
			if isRadianceOccupantLabel(occ) {
				continue
			}
			report.BlockingOccupants = append(report.BlockingOccupants, fmt.Sprintf("GPU %d: %s", gpu, occ))
		}
	}

	report.CanAcquireWithStop = len(report.BlockingOccupants) == 0 && !report.HasLockedRadiance && !report.HasActiveInFlight
	return report, nil
}

func isRadianceOccupantLabel(occ string) bool {
	return len(occ) > 11 && occ[len(occ)-11:] == " (Radiance)"
}

func (c *radConvertGPUCoord) AcquireGPUs(ctx context.Context, jobID string, gpus []int, pauseRadianceIDs []string) ([]string, error) {
	s := c.s
	// Unload idle llama-server models (including the 4B helper model) first.
	if err := s.unloadIdleRouterLLMsOn(ctx, gpus, "Radiance Convert job "+jobID); err != nil {
		return nil, err
	}

	// Pause conflicting unlocked Radiance instances once.
	var suspended []string
	for _, instID := range pauseRadianceIDs {
		if !s.radianceActive(instID) {
			continue
		}
		if err := s.radianceMgr.Stop(instID); err != nil {
			// Best-effort restore any instances we already stopped on partial failure.
			for _, prev := range suspended {
				_ = s.startRadianceInstance(context.WithoutCancel(ctx), prev)
			}
			return nil, fmt.Errorf("pause Radiance instance %s: %w", instID, err)
		}
		suspended = append(suspended, instID)
	}

	c.mu.Lock()
	c.activeJob = jobID
	c.activeGPUs = slices.Clone(gpus)
	c.mu.Unlock()
	return suspended, nil
}

func (c *radConvertGPUCoord) ReleaseGPUs(ctx context.Context, jobID string, restoreIDs []string) error {
	c.mu.Lock()
	if c.activeJob == jobID || jobID == "" {
		c.activeJob = ""
		c.activeGPUs = nil
	}
	c.mu.Unlock()

	var errs []error
	for _, instID := range restoreIDs {
		if c.s.radiance == nil || c.s.radianceMgr == nil {
			continue
		}
		inst, err := c.s.radiance.Instance(instID)
		if err != nil {
			continue
		}
		if c.s.radianceActive(instID) {
			continue
		}
		p, err := c.s.radiancePlacement(ctx)
		if err != nil {
			errs = append(errs, fmt.Errorf("restore %s: %w", instID, err))
			continue
		}
		if err := c.s.radianceMgr.StartAsync(inst, p, c.s.gpuReadings()); err != nil {
			errs = append(errs, fmt.Errorf("restore %s: %w", instID, err))
		}
	}
	return errors.Join(errs...)
}

func (c *radConvertGPUCoord) WaitRadianceReady(ctx context.Context, instanceID string) error {
	if c.s.radianceMgr == nil {
		return errors.New("Radiance manager is unavailable")
	}
	return c.s.radianceMgr.WaitRunning(ctx, instanceID)
}

// radianceInFlightCount returns how many HTTP requests are currently in flight
// to Radiance instance instID.
func (s *Server) radianceInFlightCount(instID string) int64 {
	if s.radiance == nil || s.radianceMgr == nil || !s.radianceActive(instID) {
		return 0
	}
	inst, err := s.radiance.Instance(instID)
	if err != nil {
		return 0
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	fleet, fleetErr := s.radianceFleet(ctx, inst)
	if fleetErr != "" {
		return 0
	}
	var total int64
	for _, m := range fleet {
		total += int64(m.InFlight + m.Waiting)
	}
	return total
}

// radConvertFetcher downloads a Hugging Face checkpoint into <models>/rad/<Owner>--<repo>/
// through toolchest's existing resumable Radiance downloader.
type radConvertFetcher struct {
	s *Server
}

func (f *radConvertFetcher) EnsureCheckpoint(ctx context.Context, repo string, logf func(string)) (string, error) {
	s := f.s
	target := radianceTarget{Repo: repo}
	destDir := filepath.Join(s.radModelsDir(), models.SafeModelID(repo))
	if radiance.CheckpointComplete(destDir) {
		if logf != nil {
			logf("[llama-toolchest] Checkpoint already present: " + destDir)
		}
		return destDir, nil
	}
	if logf != nil {
		logf("[llama-toolchest] Starting Hugging Face checkpoint download: " + repo)
	}
	if err := s.startRadianceDownload(ctx, target); err != nil {
		return "", fmt.Errorf("start checkpoint download for %s: %w", repo, err)
	}
	key := target.Key()
	t := time.NewTicker(1 * time.Second)
	defer t.Stop()
	lastPct := -1
	for {
		st := s.radianceDownloadView(target)
		switch st.State {
		case "done":
			if logf != nil {
				logf("[llama-toolchest] Checkpoint download complete: " + repo)
			}
			return destDir, nil
		case "failed":
			return "", fmt.Errorf("checkpoint download %s failed: %s", repo, st.Error)
		case "downloading":
			if st.Percent >= lastPct+5 && logf != nil {
				lastPct = st.Percent
				logf(fmt.Sprintf("[llama-toolchest] Downloading %s: %d%%", repo, st.Percent))
			}
		default:
			if radiance.CheckpointComplete(destDir) {
				return destDir, nil
			}
			if _, ok := s.radianceDLs.get(key); !ok {
				return "", fmt.Errorf("checkpoint download %s did not complete", repo)
			}
		}
		select {
		case <-ctx.Done():
			return "", ctx.Err()
		case <-t.C:
		}
	}
}

// initRadConvert initializes the converter store, GPU coordinator, and runner.
func (s *Server) initRadConvert(dataDir string) {
	s.radConvert = radconvert.LoadStore(dataDir)
	s.radConvertCoord = &radConvertGPUCoord{s: s}
	cfg := s.cfgCopy()
	s.radConvertRunner = radconvert.NewRunner(
		s.radConvert,
		s.engine,
		func(ctx context.Context) (radiance.Placement, []monitor.GPUInfo, error) {
			p, err := s.radiancePlacement(ctx)
			if err != nil {
				return radiance.Placement{}, nil, err
			}
			return p, s.gpuReadings(), nil
		},
		s.radConvertCoord,
		&radConvertFetcher{s: s},
		dataDir,
		cfg.ModelsPath(),
	)
	s.radConvertRunner.Start()
}

// recoverRadConvert runs startup cleanup for orphaned converter containers and
// suspended Radiance instances.
func (s *Server) recoverRadConvert() {
	if s.radConvertRunner == nil {
		return
	}
	if err := s.radConvertRunner.RecoverOnStartup(context.Background()); err != nil {
		slog.Warn("Radiance converter startup recovery failed", "error", err)
	}
}

// radConvertActiveGPUs returns the GPUs held by an active GPU conversion job.
func (s *Server) radConvertActiveGPUs() (string, []int) {
	if s.radConvertCoord == nil {
		return "", nil
	}
	return s.radConvertCoord.ActiveJobGPUs()
}
