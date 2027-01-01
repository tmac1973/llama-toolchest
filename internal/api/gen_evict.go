package api

import (
	"context"
	"fmt"
	"log/slog"
	"slices"
	"sync"
	"time"

	"github.com/tmac1973/llama-toolchest/internal/generation"
	"github.com/tmac1973/llama-toolchest/internal/models"
)

// Taking turns (Settings → Eviction, config.GenEvictOn): when an LLM
// and a generation backend do not both fit on a GPU, the newest request
// gets the card. A chat request for an LLM that is not loaded stops the
// backends in its way (makeRoomForLLM), and a job for a stopped backend
// unloads LLMs and starts it (genReady). Neither side cuts work short:
// the LLM side holds the GPU's job queue, which waits for the running
// job, and the backend side waits for the LLM's requests in progress
// (llmUse). A reservation counts only while its backend runs
// (genFitVRAMByGPU), so a stopped backend is not in the way. Making room
// stops only as many backends as it needs, largest first, and never one
// marked keep-running (Instance.KeepRunning), whose reservation always
// counts.
//
// In toolchest memory mode (llm_room.go) a load runs loadLLMWithRoom
// first: it unloads idle LLMs, least recently used first, and comes here
// to stop backends only when that is not enough.

// genStartTimeout caps how long a job waits for its backend to start.
// Loading an image model set from disk can take a minute or two.
const genStartTimeout = 5 * time.Minute

// llmUnloadTimeout caps how long an unload may take before the router
// still reports the model as loaded.
const llmUnloadTimeout = time.Minute

// genEvictOn reports whether LLMs and generation backends take turns on a GPU.
func (s *Server) genEvictOn() bool {
	if s.gen == nil || s.genMgr == nil {
		return false
	}
	cfg := s.cfgCopy()
	return cfg.GenEvictOn()
}

// genFitVRAMByGPU is genVRAMByGPU as the fit checks count it: with
// eviction on, only the backends that are running or kept running, since
// any other stopped one gives its memory up.
func (s *Server) genFitVRAMByGPU(exclude string) map[int]*genVRAM {
	return s.genVRAM(exclude, s.genEvictOn())
}

// llmUse counts the requests in progress for each LLM (by registry ID),
// so an unload for a backend waits for them, and holds new ones back
// while the model is being unloaded. It also keeps when each LLM was last
// used, so the least recently used one can be unloaded first.
type llmUse struct {
	mu       sync.Mutex
	n        map[string]int
	evicting map[string]bool
	lastUsed map[string]time.Time
	// changed is closed and replaced whenever a count or an eviction
	// ends, waking the waiters.
	changed chan struct{}
	// waiters counts the callers blocked in waitLocked, so a test can
	// tell that a request is waiting.
	waiters int
	// now is the clock for lastUsed; nil means time.Now. Tests set it so
	// two uses get different times without a sleep.
	now func() time.Time
}

func (u *llmUse) nowLocked() time.Time {
	if u.now != nil {
		return u.now()
	}
	return time.Now()
}

func (u *llmUse) initLocked() {
	if u.n == nil {
		u.n, u.evicting, u.changed = map[string]int{}, map[string]bool{}, make(chan struct{})
		u.lastUsed = map[string]time.Time{}
	}
}

func (u *llmUse) notifyLocked() {
	close(u.changed)
	u.changed = make(chan struct{})
}

// waitLocked waits, with u.mu held, until ready() or ctx ends.
func (u *llmUse) waitLocked(ctx context.Context, ready func() bool) error {
	for !ready() {
		ch := u.changed
		u.waiters++
		u.mu.Unlock()
		select {
		case <-ch:
			u.mu.Lock()
			u.waiters--
		case <-ctx.Done():
			u.mu.Lock()
			u.waiters--
			return ctx.Err()
		}
	}
	return nil
}

// waiting returns how many callers wait for a count or an unload to end.
func (u *llmUse) waiting() int {
	u.mu.Lock()
	defer u.mu.Unlock()
	return u.waiters
}

// begin counts a request for model id, after any unload of it under way
// has finished. end must be called when the request is done.
func (u *llmUse) begin(ctx context.Context, id string) (end func(), err error) {
	u.mu.Lock()
	defer u.mu.Unlock()
	u.initLocked()
	if err := u.waitLocked(ctx, func() bool { return !u.evicting[id] }); err != nil {
		return nil, err
	}
	u.n[id]++
	u.lastUsed[id] = u.nowLocked()
	var once sync.Once
	return func() {
		once.Do(func() {
			u.mu.Lock()
			defer u.mu.Unlock()
			// Used until its reply ends, so a long chat is not the
			// least recently used model while it streams.
			u.lastUsed[id] = u.nowLocked()
			if u.n[id]--; u.n[id] <= 0 {
				delete(u.n, id)
			}
			u.notifyLocked()
		})
	}, nil
}

// evict waits until model id has no requests in progress, then holds new
// ones back until done is called.
func (u *llmUse) evict(ctx context.Context, id string) (done func(), err error) {
	u.mu.Lock()
	defer u.mu.Unlock()
	u.initLocked()
	if err := u.waitLocked(ctx, func() bool { return u.n[id] == 0 && !u.evicting[id] }); err != nil {
		return nil, err
	}
	return u.markEvictingLocked(id), nil
}

// tryEvict is evict without the wait: it holds new requests for model id
// back until done is called, but only when no request uses it now and no
// other unload of it is under way. Otherwise ok is false at once.
func (u *llmUse) tryEvict(id string) (done func(), ok bool) {
	u.mu.Lock()
	defer u.mu.Unlock()
	u.initLocked()
	if u.n[id] > 0 || u.evicting[id] {
		return nil, false
	}
	return u.markEvictingLocked(id), true
}

// markEvictingLocked marks model id as being unloaded, with u.mu held,
// and returns the func that ends it.
func (u *llmUse) markEvictingLocked(id string) (done func()) {
	u.evicting[id] = true
	var once sync.Once
	return func() {
		once.Do(func() {
			u.mu.Lock()
			defer u.mu.Unlock()
			delete(u.evicting, id)
			u.notifyLocked()
		})
	}
}

// touch counts model id as used now, as a load does: a model loaded and
// not yet asked anything is then not the first to be unloaded.
func (u *llmUse) touch(id string) {
	u.mu.Lock()
	defer u.mu.Unlock()
	u.initLocked()
	u.lastUsed[id] = u.nowLocked()
}

// lastUse is when model id was last used; zero when never.
func (u *llmUse) lastUse(id string) time.Time {
	u.mu.Lock()
	defer u.mu.Unlock()
	return u.lastUsed[id]
}

// busy reports whether a request uses model id now, or an unload of it
// is under way.
func (u *llmUse) busy(id string) bool {
	u.mu.Lock()
	defer u.mu.Unlock()
	return u.n[id] > 0 || u.evicting[id]
}

// requestModelID is the registry ID of the model a proxied request body
// names, or "" when it names none we know.
func (s *Server) requestModelID(body []byte) string {
	if m, _ := s.modelFromBody(body); m != nil {
		return m.ID
	}
	return ""
}

// makeRoomForLLM checks that m fits beside the generation reservations,
// as checkLLMFitsReservations does. With eviction on, when it does not,
// it holds the job queues of every GPU the LLMs would use, so their
// running jobs finish and no new one starts, and stops backends on them
// until m fits. Every GPU, not only the ones short now: while the hold
// waits for one job, a job arriving for another of the model's GPUs would
// otherwise start there and leave the load short again.
// release ends the hold; call it once the load has finished, so a job
// waiting for those GPUs cannot take them back before the model is in.
func (s *Server) makeRoomForLLM(ctx context.Context, m *models.Model) (release func(), err error) {
	noop := func() {}
	hw, need, replacing := s.llmReservationNeed(m)
	short := s.reservationShortGPUs(hw, need)
	if len(short) == 0 {
		// A measurement on one of its GPUs holds that GPU
		// (makeRoomForMeasure) and may grow into any of its room, so with
		// eviction on the load waits for it even when it fits beside what
		// is there now.
		if !s.genEvictOn() {
			return noop, nil
		}
		on := s.measuringOn(m)
		if on == nil {
			return noop, nil
		}
		// need is nil when no reservation counts yet, as before the
		// measured backend has started.
		need = on
	}
	err = s.reservationFitError(hw, need, !replacing)
	if !s.genEvictOn() || s.genQueue == nil {
		// No taking turns: generation backends stay, but in toolchest
		// memory mode idle Radiance, Basalt and fork instances with idle
		// stop may still go (stopWholeUntil).
		if err != nil && s.toolchestMemory() && s.stopWholeForLLM(m, short) > 0 {
			err = s.checkLLMFitsReservations(m)
		}
		return noop, err
	}
	var gpus []int
	for gpu, mib := range need {
		if mib > 0 {
			gpus = append(gpus, gpu)
		}
	}
	release, herr := s.genQueue.Hold(ctx, gpus, "loading "+m.PublicName())
	if herr != nil {
		return noop, herr
	}
	for _, gpu := range gpus {
		s.stopGenUntil(gpu, "", "loading "+m.PublicName(), func() bool {
			hw, need, _ := s.llmReservationNeed(m)
			return !slices.Contains(s.reservationShortGPUs(hw, need), gpu)
		})
	}
	// Whole-GPU instances go last, after the backends.
	s.stopWholeForLLM(m, gpus)
	// Checked again whether or not anything was stopped: the hold waited
	// for a job that was starting its backend, which may have failed to
	// start, and then there is room with nothing to stop.
	if err := s.checkLLMFitsReservations(m); err != nil {
		release()
		return noop, err
	}
	return release, nil
}

// stopWholeForLLM stops idle Radiance, Basalt and fork instances on gpus while m
// is still short of room there (stopWholeUntil), and returns how many it
// stopped.
func (s *Server) stopWholeForLLM(m *models.Model, gpus []int) int {
	stopped := 0
	for _, gpu := range gpus {
		stopped += s.stopWholeUntil(gpu, "loading "+m.PublicName(), func() bool {
			hw, need, _ := s.llmReservationNeed(m)
			return !slices.Contains(s.reservationShortGPUs(hw, need), gpu)
		})
	}
	return stopped
}

// makeRoomForConfig is makeRoomForLLM for a benchmark cell, m under cfg
// alone, whose job holds gpus already: it stops backends on them until
// the cell fits, and refuses it only when it still does not.
func (s *Server) makeRoomForConfig(m *models.Model, cfg *models.ModelConfig, gpus []int, reason string) error {
	for _, gpu := range gpus {
		s.stopGenUntil(gpu, "", reason, func() bool {
			hw, need := s.configReservationNeed(m, cfg)
			return !slices.Contains(s.reservationShortGPUs(hw, need), gpu)
		})
	}
	return s.checkConfigFitsReservations(m, cfg)
}

// measuringOn returns m's planned GPU memory per GPU (as a load
// replacing the loaded models) when an instance is being measured on one
// of those GPUs, and nil otherwise. Only with generation backends set up
// (genEvictOn checks it).
func (s *Server) measuringOn(m *models.Model) map[int]int {
	var on map[int]int
	for _, inst := range s.gen.Instances() {
		if !s.genMgr.IsMeasuring(inst.ID) {
			continue
		}
		if on == nil {
			on = s.loadedLLMMiB(models.RoomOf(s.idleHardware()), m.ID, true)
		}
		if on[inst.GPU] > 0 {
			return on
		}
	}
	return nil
}

// makeRoomForMeasure gives a measurement of inst the GPU the way eviction
// gives it to inst's jobs: it holds the GPU's job queue, stops the other
// backends there (none kept running) and unloads the LLMs on it. The room
// measured is then the room inst gets when a job makes room for it, so
// its reservation is not cut down for an LLM a job would unload anyway
// (ACE-Step 1.5 XL was refused a reservation for a loaded 5.4 GiB LLM on
// an RX 9070 XT, 2026-10-30). The hold also makes an LLM load wait until
// the measurement is over (makeRoomForLLM). release ends the hold. With
// eviction off it does nothing: loaded LLMs keep their memory, and the
// measurement fits beside them.
func (s *Server) makeRoomForMeasure(ctx context.Context, inst generation.Instance) (release func(), err error) {
	noop := func() {}
	if !s.genEvictOn() || s.genQueue == nil {
		return noop, nil
	}
	reason := "measuring " + inst.Name
	release, err = s.genQueue.Hold(ctx, []int{inst.GPU}, reason)
	if err != nil {
		return noop, err
	}
	s.stopGenUntil(inst.GPU, inst.ID, reason, func() bool { return false })
	for _, id := range s.loadedLLMsOn(inst.GPU) {
		if err := s.unloadForGen(ctx, id, inst); err != nil {
			release()
			return noop, err
		}
	}
	return release, nil
}

// stopGenUntil stops running backends on gpu other than except, largest
// first, until fits() reports there is room, waiting after each for the
// card to show its memory free. Backends marked keep-running are never
// stopped. It returns how many it stopped. Its callers hold the GPU's job
// queue, so none is mid-job.
func (s *Server) stopGenUntil(gpu int, except, reason string, fits func() bool) int {
	type candidate struct {
		inst  generation.Instance
		share int
		held  int // measured VRAM, or the reservation when unknown
	}
	var cands []candidate
	for _, inst := range s.gen.Instances() {
		if inst.GPU != gpu || inst.ID == except || inst.KeepRunning || !s.genMgr.IsActive(inst.ID) {
			continue
		}
		share, held := s.genHeldMiB(inst)
		cands = append(cands, candidate{inst, share, held})
	}
	slices.SortStableFunc(cands, func(a, b candidate) int { return b.share - a.share })
	stopped := 0
	for _, c := range cands {
		if fits() {
			break
		}
		if err := s.stopGenFreed(c.inst, c.share, c.held); err != nil {
			slog.Warn("failed to stop generation backend to make room", "instance", c.inst.ID, "error", err)
			continue
		}
		slog.Info("stopped generation backend to make room", "instance", c.inst.ID, "gpu", gpu, "for", reason)
		stopped++
	}
	return stopped
}

// genHeldMiB is the GPU memory a running backend holds: held is its
// measured VRAM, or the reservation when that is unknown, and share the
// larger of the two.
func (s *Server) genHeldMiB(inst generation.Instance) (share, held int) {
	share, held = inst.ReservedMiB, inst.ReservedMiB
	if pid := s.genMgr.PID(inst.ID); pid > 0 {
		if mib, ok := s.genProcVRAM.read(pid); ok {
			share, held = max(share, mib), mib
		}
	}
	return share, held
}

// stopGenFreed stops a backend and waits for the card to show its memory
// free, so a fit check after it does not count that memory as another
// program's. share and held are from genHeldMiB.
func (s *Server) stopGenFreed(inst generation.Instance, share, held int) error {
	before := s.gpuUsedMiB(inst.GPU)
	stoppedAt := time.Now()
	if err := s.genMgr.Stop(inst.ID); err != nil {
		return err
	}
	s.waitGPUFreed(inst.GPU, stoppedAt, before, max(0, before-share), held)
	return nil
}

// genReady makes sure inst is running before its job is sent; the job
// holds inst's GPU turn. A stopped instance is started, and a starting
// one waited for. With eviction off, an enabled instance's reservation
// counts while it is stopped, so starting it takes no memory promised to
// anything else; the fit check in startGenInstance still refuses it when
// another program has taken the room. With eviction on, room is made
// first: by stopping other backends on the GPU (only as many as needed,
// and none kept running), then by unloading LLMs from the GPU, one at a
// time until it fits.
func (s *Server) genReady(ctx context.Context, inst generation.Instance) error {
	if s.genMgr.IsRunning(inst.ID) {
		return nil
	}
	if !s.genMgr.IsActive(inst.ID) {
		if s.genEvictOn() {
			if err := s.makeRoomForGen(ctx, inst); err != nil {
				return err
			}
		}
		slog.Info("starting generation backend for a job", "instance", inst.ID)
		if err := s.startGenInstance(inst.ID); err != nil {
			return err
		}
	}
	wctx, cancel := context.WithTimeout(ctx, genStartTimeout)
	defer cancel()
	if err := s.genMgr.WaitRunning(wctx, inst.ID); err != nil {
		return fmt.Errorf("backend %s did not start: %w", inst.ID, err)
	}
	if !s.genMgr.IsRunning(inst.ID) {
		return fmt.Errorf("backend %s stopped while starting; see its log on the Server page", inst.ID)
	}
	return nil
}

// startGenFromUI starts inst for the Start and Restart buttons. When
// inst fits, or eviction is off, it starts it as before (and is refused
// when it does not fit). With eviction on and inst in the way of an LLM or
// another backend, it makes room the way a job does: it takes the GPU's
// turn in the queue, so no job is mid-run there, stops the backends and
// unloads the LLMs in the way, and starts inst. The turn is kept until
// inst runs, so a chat waiting for its LLM cannot load it into the room
// first.
func (s *Server) startGenFromUI(ctx context.Context, inst generation.Instance) error {
	if s.genPerJob(inst) {
		return generation.ErrRigCannotRun // before anything is stopped for it
	}
	if !s.genEvictOn() || s.genQueue == nil || s.genFitCheck(inst, inst.ReservedMiB) == nil {
		return s.startGenInstance(inst.ID)
	}
	set, err := s.gen.ModelSet(inst.ModelSetID)
	if err != nil {
		return err
	}
	ticket, err := s.genQueue.Submit(inst.GPU, inst.ID, set.Kind)
	if err != nil {
		return err
	}
	if err := ticket.Wait(ctx); err != nil {
		return err
	}
	if err := s.makeRoomForGen(ctx, inst); err != nil {
		ticket.Done()
		return err
	}
	if err := s.startGenInstance(inst.ID); err != nil {
		ticket.Done()
		return err
	}
	go func() {
		defer ticket.Done()
		wctx, cancel := context.WithTimeout(context.Background(), genStartTimeout)
		defer cancel()
		s.genMgr.WaitRunning(wctx, inst.ID)
	}()
	return nil
}

// makeRoomForGen frees inst's GPU until inst's reservation fits: other
// backends first, then LLMs, then idle Radiance and fork instances.
func (s *Server) makeRoomForGen(ctx context.Context, inst generation.Instance) error {
	err := s.genFitCheck(inst, inst.ReservedMiB)
	if err == nil {
		return nil
	}
	fits := func() bool { return s.genFitCheck(inst, inst.ReservedMiB) == nil }
	if s.stopGenUntil(inst.GPU, inst.ID, "starting "+inst.Name, fits) > 0 {
		if err = s.genFitCheck(inst, inst.ReservedMiB); err == nil {
			return nil
		}
	}
	for _, id := range s.loadedLLMsOn(inst.GPU) {
		if uerr := s.unloadForGen(ctx, id, inst); uerr != nil {
			return uerr
		}
		if err = s.genFitCheck(inst, inst.ReservedMiB); err == nil {
			return nil
		}
	}
	// Whole-GPU instances go last: idle Radiance and fork instances with
	// idle stop (stopWholeUntil).
	if s.stopWholeUntil(inst.GPU, "starting "+inst.Name, fits) > 0 {
		err = s.genFitCheck(inst, inst.ReservedMiB)
	}
	return err
}

// loadedLLMsOn lists the registry IDs of the LLMs the router has loaded
// (or is loading) with planned memory on gpu, largest share first.
func (s *Server) loadedLLMsOn(gpu int) []string {
	if !s.process.IsRunning() {
		return nil
	}
	list, err := s.process.ListModels()
	if err != nil {
		return nil
	}
	room := models.RoomOf(s.idleHardware())
	type entry struct {
		id  string
		mib int
	}
	var out []entry
	for _, rm := range list {
		if rm.Status.Value != "loaded" && rm.Status.Value != "loading" {
			continue
		}
		reg, cfg := s.resolveRouterModel(rm)
		if reg == nil || cfg == nil {
			continue
		}
		on := map[int]int{}
		addLLMMiB(on, reg, cfg, room)
		if on[gpu] > 0 {
			out = append(out, entry{reg.ID, on[gpu]})
		}
	}
	ids := make([]string, 0, len(out))
	for len(out) > 0 {
		best := 0
		for i := range out {
			if out[i].mib > out[best].mib {
				best = i
			}
		}
		ids = append(ids, out[best].id)
		out = append(out[:best], out[best+1:]...)
	}
	return ids
}

// unloadForGen unloads model id for inst once its requests in progress
// have finished, and waits for the router and then the card to show it
// gone. New requests for the model wait until it is gone, then load it
// again, taking their turn on the GPU after inst's job.
func (s *Server) unloadForGen(ctx context.Context, id string, inst generation.Instance) error {
	m, err := s.registry.Get(id)
	if err != nil || m == nil {
		return fmt.Errorf("model %s: %w", id, err)
	}
	done, err := s.llmUse.evict(ctx, id)
	if err != nil {
		return err
	}
	defer done()
	unloaded, err := s.unloadLLMEvicting(ctx, m, "room for "+inst.Name, []int{inst.GPU})
	if unloaded {
		slog.Info("unloaded LLM to make room for a generation backend", "model", m.PublicName(), "instance", inst.ID)
	}
	return err
}

// unloadLLMEvicting unloads m, which the caller holds in llmUse (evict or
// tryEvict), so no request uses it: it saves the prompt cache, notes
// reason for Engine notes, asks the router, waits until the router no
// longer lists it as loaded, and then until each of gpus shows the memory
// free. From llama.cpp b13188 the router's answer already waits for the
// process to exit (routerclient.Unload), so the list check passes at
// once; the GPU wait stays, as the driver can report the memory as used
// for a moment after the exit. unloaded is false when the model was not loaded to begin with.
func (s *Server) unloadLLMEvicting(ctx context.Context, m *models.Model, reason string, gpus []int) (unloaded bool, err error) {
	routerName := s.registry.RouterName(m.ID)
	// Another job's unload may have taken it out while this one waited
	// its turn. Then there is nothing to save or unload, and asking the
	// router for the model's slots would load it again.
	if state, _ := s.lookupRouterState(routerName, m); state != "loaded" && state != "loading" {
		return false, nil
	}
	// Its requests are done and new ones wait, so the slots are idle.
	s.savePromptCache(ctx, m, routerName)
	room := models.RoomOf(s.idleHardware())
	before, planned := map[int]int{}, s.loadedLLMMiB(room, "", false)
	for _, g := range gpus {
		before[g] = s.gpuUsedMiB(g)
	}
	unloadedAt := time.Now()
	s.noteUnloadReason(routerName, reason)
	if err := s.process.UnloadModel(routerName); err != nil {
		return false, err
	}
	deadline := time.Now().Add(llmUnloadTimeout)
	for {
		state, _ := s.lookupRouterState(routerName, m)
		if state != "loaded" && state != "loading" && state != "unloading" {
			break
		}
		if time.Now().After(deadline) {
			return true, fmt.Errorf("model %s was still loaded %s after the unload", m.PublicName(), llmUnloadTimeout)
		}
		select {
		case <-ctx.Done():
			return true, ctx.Err()
		case <-time.After(autoLoadPollInterval):
		}
	}
	after := s.loadedLLMMiB(room, "", false)
	for _, g := range gpus {
		freed := planned[g] - after[g]
		s.waitGPUFreed(g, unloadedAt, before[g], max(0, before[g]-freed), freed)
	}
	return true, nil
}

// gpuFreedTimeout caps the wait for the card to show memory free after a
// stop or an unload.
const gpuFreedTimeout = 20 * time.Second

// gpuFreedGrace is how long after a stop or an unload the card may show
// no drop before readings that no longer fall count as freed anyway. The
// driver can take a moment to give a process's memory back: on compute2
// two readings just after ming-gpu1 stopped both still showed its 6.5 GiB,
// and the music job that wanted the room was refused (RTX A4000,
// 2026-10-30). The monitor samples every 3 s, so this covers two samples.
const gpuFreedGrace = 5 * time.Second

// waitGPUFreed waits for the card to show what a stopped backend or an
// unloaded LLM held as free, reading the monitor's samples taken after
// since (see gpuFreed). from is the card's used memory from before the
// stop, target what it should fall to, and held what the process held.
// Without GPU readings there is nothing to wait for.
func (s *Server) waitGPUFreed(gpu int, since time.Time, from, target, held int) {
	if len(s.monitor.Current().GPU) == 0 {
		return
	}
	ch := s.monitor.Subscribe()
	defer s.monitor.Unsubscribe(ch)
	readings := make(chan int)
	stop := make(chan struct{})
	defer close(stop)
	go func() {
		for {
			select {
			case m := <-ch:
				// The first snapshot is the latest one, which may be
				// from before the stop.
				if !m.Timestamp.After(since) {
					continue
				}
				for _, g := range m.GPU {
					if g.Index == gpu {
						select {
						case readings <- g.VRAMUsedMiB:
						case <-stop:
							return
						}
					}
				}
			case <-stop:
				return
			}
		}
	}()
	if !gpuFreed(readings, from, target, held, gpuFreedGrace, gpuFreedTimeout) {
		slog.Warn("the card did not show the memory free in time", "gpu", gpu, "used_mib", s.gpuUsedMiB(gpu), "expected_mib", target)
	}
	// The fit check reads other programs' memory from otherVRAM, which
	// its own subscriber works out from the same samples, and may not
	// have yet. Until then, the stopped backend's memory counts as other
	// programs': it no longer counts as the backend's, and the old figure
	// still holds it (compute2, 2026-10-31: the song was refused 1.5 s
	// after ming-gpu1 stopped, with the card already showing it free).
	s.updateOtherVRAM(s.monitor.Current())
}

// gpuFreed takes the card's used memory from readings, each sampled
// after the process exited or the model was unloaded, and reports true
// once a reading is within gpuReleasedSlackMiB of target, or once two
// readings in a row show it no longer falling: the process held less
// than planned (an idle backend holds far less than its reservation,
// which is its peak). The second rule counts only after the readings
// fell more than gpuReleasedSlackMiB below from (or the first reading,
// when that is higher): until then the driver may not have given the
// memory back yet. It also counts when the process held no more than
// gpuReleasedSlackMiB, so no drop will show, or once grace has passed.
// False when timeout passes first.
func gpuFreed(readings <-chan int, from, target, held int, grace, timeout time.Duration) bool {
	deadline := time.After(timeout)
	graceOver := time.After(grace)
	dropped := held <= gpuReleasedSlackMiB
	prev := -1
	for {
		select {
		case used := <-readings:
			if used <= target+gpuReleasedSlackMiB {
				return true
			}
			if prev < 0 {
				from = max(from, used)
			}
			if from-used > gpuReleasedSlackMiB {
				dropped = true
			}
			if dropped && prev >= 0 && used >= prev-gpuReleasedSlackMiB {
				return true
			}
			prev = used
		case <-graceOver:
			dropped = true
		case <-deadline:
			return false
		}
	}
}
