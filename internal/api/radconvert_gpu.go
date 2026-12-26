package api

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/tmac1973/llama-toolchest/internal/models"
	"github.com/tmac1973/llama-toolchest/internal/monitor"
	"github.com/tmac1973/llama-toolchest/internal/process"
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

	// recovery runs the startup recovery once (recoverRadConvert).
	recovery sync.Once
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
			inFlight, unknown := s.radianceInFlight(inst)
			if unknown != "" && !inst.Locked {
				report.BlockingOccupants = append(report.BlockingOccupants, fmt.Sprintf(
					"Radiance instance %s: toolchest cannot see if it is busy (%s) Try again, or stop the instance on the Server page",
					inst.ID, unknown))
			}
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

// AcquireGPUs unloads the idle router models on gpus, stops the Radiance
// instances pauseRadianceIDs and holds gpus for the job. It returns the
// instances it stopped. When a stop fails it starts those instances again;
// the IDs it then returns with the error are the ones that are still down.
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
			err = fmt.Errorf("pause Radiance instance %s: %w", instID, err)
			// A stop that fails can leave the instance down too.
			down, downErr := c.startAgain(ctx, append(suspended, instID))
			if len(down) == 0 {
				return nil, err
			}
			slog.Warn("Radiance instances stopped for a conversion job could not start again",
				"job", jobID, "instances", down, "error", downErr)
			return down, fmt.Errorf("%w. These Radiance instances are stopped and could not start again: %s (%w)",
				err, strings.Join(down, ", "), downErr)
		}
		suspended = append(suspended, instID)
	}

	c.mu.Lock()
	c.activeJob = jobID
	c.activeGPUs = slices.Clone(gpus)
	c.mu.Unlock()
	return suspended, nil
}

// startAgain starts the instances ids that are down, and returns the ones
// that did not start, with the reasons.
func (c *radConvertGPUCoord) startAgain(ctx context.Context, ids []string) (down []string, err error) {
	var errs []error
	for _, id := range ids {
		if err := c.s.startRadianceInstance(context.WithoutCancel(ctx), id); err != nil {
			down = append(down, id)
			errs = append(errs, fmt.Errorf("%s: %w", id, err))
		}
	}
	return down, errors.Join(errs...)
}

func (c *radConvertGPUCoord) ReleaseGPUs(ctx context.Context, jobID string, restoreIDs []string) error {
	c.mu.Lock()
	if c.activeJob == jobID || jobID == "" {
		c.activeJob = ""
		c.activeGPUs = nil
	}
	c.mu.Unlock()

	if !c.s.radianceEnabled() {
		// Switching Radiance off stopped every instance, so the paused ones
		// stay stopped as well.
		return nil
	}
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

// radianceInFlight returns how many requests a Radiance instance is
// working on. unknown is not "" when a running instance does not say: it is
// the reason, and the instance can be busy. An instance that is still
// starting answers nothing yet, so it is busy only when toolchest holds a
// request for it.
func (s *Server) radianceInFlight(inst radiance.Instance) (n int, unknown string) {
	state := s.radianceStatus(inst.ID).State
	if state != process.StateStarting && state != process.StateRunning {
		return 0, ""
	}
	if s.wholeUse.busy(radianceKey(inst.ID)) {
		n = 1
	}
	if state == process.StateStarting {
		return n, ""
	}
	fleet, fleetErr := s.radianceFleet(context.Background(), inst)
	if fleetErr != "" {
		if n > 0 {
			return n, ""
		}
		return 0, fleetErr
	}
	total := 0
	for _, m := range fleet {
		total += m.InFlight + m.Waiting
	}
	return max(n, total), ""
}

// radConvertFetcher downloads a Hugging Face checkpoint into <models>/rad/<Owner>--<repo>/
// through toolchest's existing resumable Radiance downloader.
type radConvertFetcher struct {
	s *Server
	// poll is how often it looks at a running download, 0 for each second.
	poll time.Duration
}

// checkpointSettle is how many looks in a row must find that nothing
// downloads and the checkpoint is still not complete, before the download
// counts as ended.
const checkpointSettle = 3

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
	t := time.NewTicker(cmp.Or(f.poll, time.Second))
	defer t.Stop()
	lastPct, idle := -1, 0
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
			idle = 0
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
			if idle++; idle >= checkpointSettle {
				return "", fmt.Errorf("checkpoint download %s ended, but its folder has no config.json, or has an unfinished file", repo)
			}
		}
		select {
		case <-ctx.Done():
			return "", ctx.Err()
		case <-t.C:
		}
	}
}

// initRadConvert initializes the converter store, GPU coordinator, and
// runner. The runner's worker starts later, in startRadiance.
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
	if s.engine == nil || s.radianceMgr == nil {
		// startRadiance stops before it recovers then. The jobs that the
		// restart interrupted must still not stay "running".
		s.recoverRadConvert()
	}
}

// recoverRadConvert cleans up what a restart left: converter containers,
// jobs marked running, and paused Radiance instances. The worker must start
// after it, so a job that was queued before the restart does not lose its
// container to the recovery.
//
// startRadiance calls it at toolchest's start, and again each time the user
// switches Radiance on. The recovery runs only the first time: later, a
// converter container can belong to a job of this process.
func (s *Server) recoverRadConvert() {
	if s.radConvertRunner == nil {
		return
	}
	s.radConvertCoord.recovery.Do(func() {
		if err := s.radConvertRunner.RecoverOnStartup(context.Background()); err != nil {
			slog.Warn("Radiance converter startup recovery failed", "error", err)
		}
	})
}

// startRadConvertWorker lets the queued conversion jobs run. Without a
// container engine, or while Radiance is off, they stay queued.
func (s *Server) startRadConvertWorker() {
	if s.radConvertRunner == nil {
		return
	}
	if s.engine != nil && s.radianceOn() {
		s.radConvertRunner.Start()
	}
}

// radConvertActiveGPUs returns the GPUs held by an active GPU conversion job.
func (s *Server) radConvertActiveGPUs() (string, []int) {
	if s.radConvertCoord == nil {
		return "", nil
	}
	return s.radConvertCoord.ActiveJobGPUs()
}
