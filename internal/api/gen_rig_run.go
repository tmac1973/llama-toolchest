package api

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/tmac1973/llama-toolchest/internal/generation"
	"github.com/tmac1973/llama-toolchest/internal/process"
)

// Rigging (kind skintokens) has no server. Its engine, skintokens-cli, is
// started once for each 3D model and ends with it. A run has two parts.
// prepareRig checks the instance and makes room on its GPU, for a job;
// Measure does that in its own way. runRig then runs the program. The caller
// has the GPU's turn for both.
//
// A user can disable, edit or delete the instance at any moment. genRigMu
// makes that safe: a run looks at the instance one last time and starts its
// program under the lock, and the handlers change the instance under it. So
// a change comes either before that look, which then refuses the run, or
// after the start, when the handler sees a program that works.

var (
	errRigOff      = errors.New("generation is switched off")
	errRigDeleted  = errors.New("the instance was deleted")
	errRigDisabled = errors.New("the instance is disabled")
	errRigMoved    = errors.New("the instance moved to another GPU; send the job again")
	errRigOtherSet = errors.New("the instance now uses another model set; send the job again")
	// errRigStopped is a run that somebody else ended: the instance was
	// disabled, generation was switched off, or llama-toolchest shuts down.
	errRigStopped = errors.New("the instance was stopped while it worked")
	errRigCPU     = errors.New("the engine found no GPU that it can use; the log on the Server page shows what it found")
	errRigUnknown = errors.New("this skin-tokens.cpp build does not have toolchest's patch; build it again")
	// errRigWorks refuses a change of an instance during a run.
	errRigWorks     = errors.New("the instance is rigging a model; wait for the job or cancel it")
	errRigMeasuring = errors.New("the instance is being measured; wait until that is done")
)

// genCannotStart says why inst cannot run now, for the reasons that do not
// depend on free GPU memory. Nothing is stopped or unloaded for such an
// instance.
func (s *Server) genCannotStart(inst generation.Instance) error {
	if err := s.genMove.busy(); err != nil {
		return err
	}
	if s.genMgr.IsMeasuring(inst.ID) {
		return fmt.Errorf("instance %s is being measured", inst.Name)
	}
	if inst.ReservedMiB == 0 {
		return fmt.Errorf("instance %s has no VRAM reservation yet; press Measure to work one out", inst.Name)
	}
	return nil
}

// rigInstance reads an instance and its model set from the store, and checks
// that it can rig a model on gpu.
func (s *Server) rigInstance(id string, gpu int) (generation.Instance, generation.ModelSet, error) {
	var set generation.ModelSet
	if !s.genEnabled() {
		return generation.Instance{}, set, errRigOff
	}
	inst, err := s.gen.Instance(id)
	if errors.Is(err, generation.ErrNotFound) {
		return inst, set, errRigDeleted
	}
	if err != nil {
		return inst, set, err
	}
	if !inst.Enabled {
		return inst, set, errRigDisabled
	}
	if set, err = s.gen.ModelSet(inst.ModelSetID); err != nil {
		return inst, set, err
	}
	if !set.Kind.PerJob() {
		return inst, set, errRigOtherSet
	}
	if inst.GPU != gpu {
		return inst, set, errRigMoved
	}
	return inst, set, s.genCannotStart(inst)
}

// prepareRig makes the instance id ready for the run of a job, which has the
// turn of gpu. It returns the instance as it is now, which the caller gives
// to runRig: making room can wait for minutes until the requests to an LLM
// are done, and the instance can change in that time.
func (s *Server) prepareRig(ctx context.Context, id string, gpu int) (generation.Instance, generation.ModelSet, error) {
	refuse := func(err error) (generation.Instance, generation.ModelSet, error) {
		return generation.Instance{}, generation.ModelSet{}, err
	}
	// First, so that a job that is refused unloads nothing.
	inst, set, err := s.rigInstance(id, gpu)
	if err != nil {
		return refuse(err)
	}
	var noRoom error
	if s.genEvictOn() {
		noRoom = s.makeRoomForGen(ctx, inst)
	}
	if err := ctx.Err(); err != nil {
		return refuse(err)
	}
	if inst, set, err = s.rigInstance(id, gpu); err != nil {
		return refuse(err)
	}
	if noRoom != nil {
		return refuse(noRoom)
	}
	if err := s.genFitCheck(inst, inst.ReservedMiB); err != nil {
		return refuse(err)
	}
	return inst, set, nil
}

// rigRunsDir is the folder that holds a folder for each run of an instance.
func (s *Server) rigRunsDir(id string) string {
	return filepath.Join(generation.InstanceDir(s.cfg.DataDir, id), "rig")
}

// clearRigRuns removes what a stop of llama-toolchest in the middle of a run
// left behind. At start nothing runs.
func (s *Server) clearRigRuns() {
	if s.gen == nil {
		return
	}
	for _, inst := range s.gen.Instances() {
		if err := os.RemoveAll(s.rigRunsDir(inst.ID)); err != nil {
			slog.Warn("remove the files of old rigging runs", "instance", inst.ID, "error", err)
		}
	}
}

// runRig runs the engine once: it gives inst's program the GLB file mesh,
// which comes from glb.Mesh.EngineFile, and returns the file that the program
// makes. inst is what prepareRig returned. When ctx ends, it stops the
// program and returns the error of ctx. When it returns, the program is gone,
// the card shows its memory as free, and the instance can run again.
func (s *Server) runRig(ctx context.Context, inst generation.Instance, set generation.ModelSet, mesh []byte, seed int) ([]byte, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	before := s.gpuUsedMiB(inst.GPU)
	// Room for one value: the program can end before anybody waits for it.
	exited := make(chan process.ExitInfo, 1)
	dir, err := s.startRig(inst, set, mesh, seed, func(info process.ExitInfo) { exited <- info })
	if dir != "" {
		defer os.RemoveAll(dir)
	}
	if err != nil {
		return nil, err
	}

	info := s.waitRig(ctx, inst.ID, exited)
	ended := time.Now()
	runErr := rigError(ctx.Err(), info)
	var out []byte
	if runErr == nil {
		// Before the wait below: once the program has ended, the instance can
		// be deleted, and its folder with it.
		if out, err = os.ReadFile(filepath.Join(dir, rigOutputFile)); err != nil {
			runErr = errors.New("the engine reported success but wrote no file")
		}
	}
	if runErr != nil && !errors.Is(runErr, context.Canceled) {
		// The next run empties the instance's log.
		slog.Warn("a rigging run failed", "instance", inst.ID, "exit_status", info.Status, "error", runErr,
			"log", strings.Join(info.Lines[max(0, len(info.Lines)-rigLogLines):], "\n"))
	}
	// Otherwise the next job's fit check counts this program's memory as
	// another program's.
	s.waitGPUFreed(inst.GPU, ended, s.gpuUsedMiB(inst.GPU), before, generation.SkinTokensNeedMiB)
	return out, runErr
}

// rigLogLines is how many of a failed run's last lines go to toolchest's own
// log.
const rigLogLines = 20

// The files of a run, in its own folder.
const (
	rigInputFile  = "in.glb"
	rigOutputFile = "out.glb"
)

// startRig writes the input of a run to a new folder and starts the program.
// The folder is for the caller to remove, also when there is an error.
func (s *Server) startRig(inst generation.Instance, set generation.ModelSet, mesh []byte, seed int, onExit func(process.ExitInfo)) (dir string, err error) {
	s.genRigMu.Lock()
	defer s.genRigMu.Unlock()
	now, err := s.gen.Instance(inst.ID)
	switch {
	case !s.genEnabled():
		return "", errRigOff
	case errors.Is(err, generation.ErrNotFound):
		return "", errRigDeleted
	case err != nil:
		return "", err
	case inst.Enabled && !now.Enabled:
		// Measure also runs an instance that is disabled from the start.
		return "", errRigDisabled
	case now.ModelSetID != inst.ModelSetID:
		return "", errRigOtherSet
	case now.GPU != inst.GPU:
		return "", errRigMoved
	case inst.ReservedMiB > 0 && now.ReservedMiB == 0:
		// Another build clears the reservation.
		return "", s.genCannotStart(now)
	}

	runs := s.rigRunsDir(inst.ID)
	if err := os.MkdirAll(runs, 0o755); err != nil {
		return "", err
	}
	if dir, err = os.MkdirTemp(runs, ""); err != nil {
		return "", err
	}
	run := generation.RigRun{Input: filepath.Join(dir, rigInputFile), Output: filepath.Join(dir, rigOutputFile), Seed: seed}
	if err := os.WriteFile(run.Input, mesh, 0o600); err != nil {
		return dir, err
	}
	return dir, s.launchGenInstance(now, set, generation.LaunchOptions{Rig: &run, OnExit: onExit})
}

// waitRig waits until the program of a run has ended. It stops the program
// when ctx ends, or when the program says that it works on the CPU: that
// would take many minutes. Afterwards the instance's state is no longer
// "running", so another run can start.
func (s *Server) waitRig(ctx context.Context, id string, exited <-chan process.ExitInfo) process.ExitInfo {
	lines := s.genMgr.Subscribe(id)
	defer s.genMgr.Unsubscribe(id, lines)
	// Stop returns once the program has ended, which fills exited. When
	// somebody else is stopping the program, the state stays "running" for a
	// moment after its end; Stop waits for that too.
	defer s.genMgr.Stop(id)
	// The log keeps only the last lines, and this one is among the first.
	backend := ""
	end := func(info process.ExitInfo) process.ExitInfo {
		if backend != "" && !slices.Contains(info.Lines, backend) {
			info.Lines = slices.Insert(slices.Clone(info.Lines), 0, backend)
		}
		return info
	}
	for {
		select {
		case info := <-exited:
			return end(info)
		case line := <-lines:
			if gpu, ok := rigBackend(line); ok {
				backend = line
				if !gpu {
					s.genMgr.Stop(id)
					return end(<-exited)
				}
			}
		case <-ctx.Done():
			s.genMgr.Stop(id)
			return end(<-exited)
		}
	}
}

// rigBackend reads the line that toolchest's patch makes the engine print:
// "backend: gpu <name>" or "backend: cpu <name>".
func rigBackend(line string) (gpu, ok bool) {
	if strings.HasPrefix(line, "backend: gpu") {
		return true, true
	}
	return false, strings.HasPrefix(line, "backend: cpu")
}

// rigError says why a run failed, in words for the user, or nil. ctxErr is
// the error of the run's context.
func rigError(ctxErr error, info process.ExitInfo) error {
	onGPU, known := false, false
	last := ""
	for _, line := range info.Lines {
		if strings.HasPrefix(line, "==> ") {
			continue // toolchest's own
		}
		if gpu, ok := rigBackend(line); ok {
			onGPU, known = gpu, true
		}
		if line = generation.CleanLogLine(line); line != "" {
			last = line
		}
	}
	switch {
	case ctxErr != nil:
		return ctxErr
	case known && !onGPU:
		return errRigCPU
	case info.Stopped:
		return errRigStopped
	case info.Err == nil && !known:
		// The engine ignores flags that it does not know, so this build also
		// ignored the seed.
		return errRigUnknown
	case info.Err == nil:
		return nil
	case rigOutOfMemory(info):
		return errors.New("the GPU memory ran out; free memory on this GPU")
	case rigSignal(info) != 0:
		return fmt.Errorf("the engine crashed (%s); Engine notes on the Server page have its log", rigSignal(info))
	case info.Status == 1 && last != "":
		return errors.New(last)
	case last != "":
		return fmt.Errorf("the engine ended with status %d: %s", info.Status, last)
	}
	return fmt.Errorf("the engine ended with status %d and did not say why", info.Status)
}

// rigSignal is the signal that ended the program of a run, or 0.
func rigSignal(info process.ExitInfo) syscall.Signal {
	if info.Status <= 128 {
		return 0
	}
	return syscall.Signal(info.Status - 128)
}

// rigOutOfMemory reports whether the program of a failed run ran out of GPU
// memory.
func rigOutOfMemory(info process.ExitInfo) bool {
	return slices.ContainsFunc(info.Lines, func(line string) bool {
		line = strings.ToLower(line)
		return slices.ContainsFunc(oomMarkers, func(m string) bool { return strings.Contains(line, m) })
	})
}

// rigCrashed reports whether a run ended with a fault of the engine, for the
// engine notes. A 3D model that the engine refuses is none, and neither is a
// stop.
func rigCrashed(info process.ExitInfo) bool {
	return info.Err != nil && !info.Stopped && (rigSignal(info) != 0 || rigOutOfMemory(info))
}

// lockRigStarts holds every new rigging run back until unlock is called, once
// or more often.
func (s *Server) lockRigStarts() (unlock func()) {
	s.genRigMu.Lock()
	return sync.OnceFunc(s.genRigMu.Unlock)
}

// rigBusy says why an instance of a per-job kind cannot be edited or deleted
// now, or nil. The caller holds genRigMu, so that no run starts after it.
func (s *Server) rigBusy(inst generation.Instance) error {
	switch {
	case !s.genPerJob(inst):
		return nil
	case s.genMgr.IsMeasuring(inst.ID):
		return errRigMeasuring
	case s.genMgr.IsActive(inst.ID):
		return errRigWorks
	}
	return nil
}

// disableRig disables an instance of a per-job kind and then stops its
// program. In the other order, the next waiting job could still start.
func (s *Server) disableRig(id string) error {
	s.genRigMu.Lock()
	err := s.gen.EditInstance(id, func(inst *generation.Instance) { inst.Enabled = false })
	s.genRigMu.Unlock()
	if err != nil {
		return err
	}
	return s.genMgr.Stop(id)
}

// stopAllGen stops every generation instance, once generation is switched off
// or llama-toolchest shuts down. A rigging run that had looked at that switch
// before, and was about to start its program, has started it when the lock is
// free; every later run sees the switch.
func (s *Server) stopAllGen() {
	s.genRigMu.Lock() // only to wait for it
	s.genRigMu.Unlock()
	s.genMgr.StopAll()
}

// The states of an instance of a per-job kind, in its row.
const (
	rigStateWorks      = "rigging"
	rigStateReady      = "ready"
	rigStateUnmeasured = "not measured"
)

// rigStatus is the process status of an instance of a per-job kind, as the rows
// and /v1/models give it. When the last job failed, the instance did not: the
// next one can work. The job and the log say what happened.
func rigStatus(st process.Status) process.Status {
	if st.State == process.StateFailed {
		st.State, st.Error = process.StateStopped, ""
	}
	return st
}

// rigState is the state of an instance of a per-job kind. Its process state
// would say "stopped" or "failed" between two jobs, though the next job works.
func rigState(inst generation.Instance, st process.Status) string {
	switch {
	case st.State == process.StateRunning:
		return rigStateWorks
	case inst.ReservedMiB > 0:
		return rigStateReady
	}
	return rigStateUnmeasured
}
