package api

import (
	"context"
	"fmt"
	"log/slog"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/tmac1973/llama-toolchest/internal/basalt"
	"github.com/tmac1973/llama-toolchest/internal/forks"
	"github.com/tmac1973/llama-toolchest/internal/process"
	"github.com/tmac1973/llama-toolchest/internal/radiance"
)

// Idle stop and wake (#895). A Radiance, Basalt or fork instance with idle stop
// set (IdleStopMin) is stopped once no request has reached it for that
// many minutes, so its GPUs are free for LLMs and generation backends. A
// request for it then starts it again: the wake makes room the way a
// start does (idle LLMs unloaded), and with taking turns on it also stops
// the generation backends in the way that run no job and are not locked.
// The request waits for the instance up to wakeHold, and gets a 503 with
// Retry-After when the load takes longer. A locked instance (Locked) is
// never stopped for idleness, and its GPUs stay reserved while it is
// stopped. An instance the user stopped with the Stop button is not
// woken: a request gets the "not running" answer.

// idleStopTick is how often the idle-stop loop looks at the instances.
const idleStopTick = 30 * time.Second

// wakeHold is how long a request waits for an instance it woke (or that
// was starting already) before it gets a 503 with Retry-After. A fork or
// Basalt instance usually starts in that time; a Radiance instance usually
// does not.
// Server.testWakeHold replaces it in tests.
const wakeHold = 2 * time.Minute

// wholeUse counts the requests in flight to each Radiance, Basalt and fork
// instance (by radianceKey, basaltKey or forkKey), keeps when each was last used,
// and which ones the user stopped. Its zero value is ready to use.
type wholeUse struct {
	mu   sync.Mutex
	n    map[string]int
	last map[string]time.Time
	// running is when the idle-stop loop first saw the current run of an
	// instance running, by key; run is that run's start time, so a new
	// run is told apart.
	running map[string]time.Time
	run     map[string]time.Time
	// userStopped is set by the Stop button and cleared by a start.
	userStopped map[string]bool
	// gates serialize the decisions about one instance: a wake, an idle
	// stop, and a request's look at the instance's state.
	gates map[string]*sync.Mutex
	// now is the clock; nil means time.Now.
	now func() time.Time
}

func (u *wholeUse) nowLocked() time.Time {
	if u.now != nil {
		return u.now()
	}
	return time.Now()
}

func (u *wholeUse) initLocked() {
	if u.n == nil {
		u.n = map[string]int{}
		u.last = map[string]time.Time{}
		u.running = map[string]time.Time{}
		u.run = map[string]time.Time{}
		u.userStopped = map[string]bool{}
		u.gates = map[string]*sync.Mutex{}
	}
}

// gate returns the instance's decision lock.
func (u *wholeUse) gate(key string) *sync.Mutex {
	u.mu.Lock()
	defer u.mu.Unlock()
	u.initLocked()
	g := u.gates[key]
	if g == nil {
		g = &sync.Mutex{}
		u.gates[key] = g
	}
	return g
}

// begin counts a request in flight; end, called once, counts it done.
// Both count as a use.
func (u *wholeUse) begin(key string) (end func()) {
	u.mu.Lock()
	defer u.mu.Unlock()
	u.initLocked()
	u.n[key]++
	u.last[key] = u.nowLocked()
	var once sync.Once
	return func() {
		once.Do(func() {
			u.mu.Lock()
			defer u.mu.Unlock()
			u.n[key]--
			u.last[key] = u.nowLocked()
		})
	}
}

// busy reports whether a request for the instance is in flight.
func (u *wholeUse) busy(key string) bool {
	u.mu.Lock()
	defer u.mu.Unlock()
	return u.n[key] > 0
}

// idleFor is how long the instance has been running with no request:
// since its last use, or since the loop first saw this run running
// (startedAt tells the runs apart).
func (u *wholeUse) idleFor(key string, startedAt time.Time) time.Duration {
	u.mu.Lock()
	defer u.mu.Unlock()
	u.initLocked()
	now := u.nowLocked()
	if !u.run[key].Equal(startedAt) || u.running[key].IsZero() {
		u.run[key] = startedAt
		u.running[key] = now
	}
	since := u.running[key]
	if last := u.last[key]; last.After(since) {
		since = last
	}
	return now.Sub(since)
}

// setUserStopped records whether the user stopped the instance.
func (u *wholeUse) setUserStopped(key string, stopped bool) {
	u.mu.Lock()
	defer u.mu.Unlock()
	u.initLocked()
	if stopped {
		u.userStopped[key] = true
	} else {
		delete(u.userStopped, key)
	}
}

func (u *wholeUse) stoppedByUser(key string) bool {
	u.mu.Lock()
	defer u.mu.Unlock()
	return u.userStopped[key]
}

// wholeInst is a Radiance, Basalt or fork instance as idle stop and wake
// see it.
type wholeInst struct {
	key  string // radianceKey, basaltKey or forkKey
	kind string // "Radiance", "Basalt" or "fork"
	id   string
	gpus []int
	// idleStopMin and locked are the instance's settings.
	idleStopMin int
	locked      bool
	status      func() process.Status
	start       func(ctx context.Context) error
	stop        func() error
	waitRunning func(ctx context.Context) error
}

func (wi wholeInst) name() string { return wi.kind + " instance " + wi.id }

// wakeable reports whether a request may start the instance.
func (s *Server) wakeable(wi wholeInst) bool {
	return wi.idleStopMin > 0 && !s.wholeUse.stoppedByUser(wi.key)
}

func (s *Server) radianceWhole(inst radiance.Instance) wholeInst {
	return wholeInst{
		key: radianceKey(inst.ID), kind: "Radiance", id: inst.ID, gpus: inst.GPUs,
		idleStopMin: inst.IdleStopMin, locked: inst.Locked,
		status: func() process.Status { return s.radianceStatus(inst.ID).Status },
		start:  func(ctx context.Context) error { return s.startRadianceAsync(ctx, inst.ID) },
		stop:   func() error { return s.radianceMgr.Stop(inst.ID) },
		waitRunning: func(ctx context.Context) error {
			return s.radianceMgr.WaitRunning(ctx, inst.ID)
		},
	}
}

func (s *Server) basaltWhole(inst basalt.Instance) wholeInst {
	return wholeInst{
		key: basaltKey(inst.ID), kind: "Basalt", id: inst.ID, gpus: []int{inst.GPU},
		idleStopMin: inst.IdleStopMin, locked: inst.Locked,
		status: func() process.Status { return s.basaltStatus(inst.ID) },
		start:  func(ctx context.Context) error { return s.startBasaltInstance(ctx, inst.ID) },
		stop:   func() error { return s.basaltMgr.Stop(inst.ID) },
		waitRunning: func(ctx context.Context) error {
			return s.basaltMgr.WaitRunning(ctx, inst.ID)
		},
	}
}

func (s *Server) forkWhole(inst forks.Instance) wholeInst {
	return wholeInst{
		key: forkKey(inst.ID), kind: "fork", id: inst.ID, gpus: inst.GPUs(),
		idleStopMin: inst.IdleStopMin, locked: inst.Locked,
		status: func() process.Status { return s.forkMgr.Status(inst.ID) },
		start: func(context.Context) error {
			warnings, err := s.startForkInstance(inst.ID)
			if err == nil {
				s.forkNotes.set(inst.ID, warnings)
			}
			return err
		},
		stop: func() error { return s.forkMgr.Stop(inst.ID) },
		waitRunning: func(ctx context.Context) error {
			return s.forkMgr.WaitRunning(ctx, inst.ID)
		},
	}
}

// wholeInstances lists the Radiance, Basalt and fork instances that are on.
func (s *Server) wholeInstances() []wholeInst {
	var out []wholeInst
	if s.radianceEnabled() && s.radianceMgr != nil {
		for _, inst := range s.radiance.Instances() {
			out = append(out, s.radianceWhole(inst))
		}
	}
	if s.basaltEnabled() {
		for _, inst := range s.basalt.Instances() {
			out = append(out, s.basaltWhole(inst))
		}
	}
	if s.forksEnabled() && s.forkMgr != nil {
		for _, inst := range s.forks.Instances() {
			if s.forkOn(inst.ForkID) {
				out = append(out, s.forkWhole(inst))
			}
		}
	}
	return out
}

// watchIdleStop runs idleStopOnce every idleStopTick, for the life of the
// process.
func (s *Server) watchIdleStop() {
	t := time.NewTicker(idleStopTick)
	defer t.Stop()
	for range t.C {
		s.idleStopOnce()
	}
}

// idleStopOnce stops each running instance that has idle stop set, is not
// locked, has no request in flight and has had none for its idle time.
func (s *Server) idleStopOnce() {
	for _, wi := range s.wholeInstances() {
		st := wi.status()
		if st.State != process.StateRunning {
			continue
		}
		// Called for every running instance, so the run's clock starts
		// even while idle stop is off.
		idle := s.wholeUse.idleFor(wi.key, st.StartedAt)
		if wi.idleStopMin <= 0 || wi.locked || s.wholeUse.busy(wi.key) {
			continue
		}
		if idle < time.Duration(wi.idleStopMin)*time.Minute {
			continue
		}
		s.idleStop(wi)
	}
}

// idleStop stops wi, unless a request reached it after the loop looked.
// The gate keeps a request from being sent to the instance while it
// stops: the request waits, sees it stopped, and wakes it.
func (s *Server) idleStop(wi wholeInst) {
	g := s.wholeUse.gate(wi.key)
	g.Lock()
	defer g.Unlock()
	if s.wholeUse.busy(wi.key) || wi.status().State != process.StateRunning {
		return
	}
	slog.Info("stopping an idle instance", "instance", wi.name(), "idle_minutes", wi.idleStopMin)
	if err := wi.stop(); err != nil {
		slog.Warn("could not stop an idle instance", "instance", wi.name(), "error", err)
	}
}

// enterWhole prepares a request for wi: it counts the request in flight
// (end counts it done) and, when wi is stopped and may be woken, starts
// it. When wi is starting it waits up to wakeHold. notReady is the 503
// answer when wi is not running then; loading says it is on its way.
func (s *Server) enterWhole(ctx context.Context, wi wholeInst) (end func(), notReady string, loading bool) {
	g := s.wholeUse.gate(wi.key)
	g.Lock()
	end = s.wholeUse.begin(wi.key)
	switch wi.status().State {
	case process.StateRunning:
		g.Unlock()
		return end, "", false
	case process.StateStarting:
	default:
		if !s.wakeable(wi) {
			g.Unlock()
			return end, fmt.Sprintf("%s is not running. Start it on the Server page.", capitalize(wi.name())), false
		}
		if err := s.wake(ctx, wi); err != nil {
			g.Unlock()
			slog.Warn("could not wake an instance for a request", "instance", wi.name(), "error", err)
			return end, fmt.Sprintf("%s is stopped and could not start: %s", capitalize(wi.name()), err), false
		}
	}
	g.Unlock()
	hold := wakeHold
	if s.testWakeHold > 0 {
		hold = s.testWakeHold
	}
	wctx, cancel := context.WithTimeout(ctx, hold)
	defer cancel()
	_ = wi.waitRunning(wctx)
	if wi.status().State == process.StateRunning {
		return end, "", false
	}
	if wi.status().State != process.StateStarting {
		msg := wi.status().Error
		if msg == "" {
			msg = "see its log on the Server page"
		}
		return end, fmt.Sprintf("%s did not start: %s", capitalize(wi.name()), msg), false
	}
	return end, fmt.Sprintf("%s is loading. Try again in a few minutes.", capitalize(wi.name())), true
}

// wake starts wi for a request. With taking turns on, it first holds the
// job queues of wi's GPUs, so no job is mid-run there, and stops the
// generation backends on them that are not locked; the hold ends once
// the start has begun, by when wi's reservation counts. Idle LLMs on its
// GPUs are unloaded. Anything left in the way refuses the start.
func (s *Server) wake(ctx context.Context, wi wholeInst) error {
	slog.Info("starting an instance for a request", "instance", wi.name())
	if s.genEnabled() && s.genEvictOn() && s.genQueue != nil {
		reason := "waking " + wi.name()
		release, err := s.genQueue.Hold(ctx, wi.gpus, reason)
		if err != nil {
			return err
		}
		defer release()
		for _, gpu := range wi.gpus {
			s.stopGenUntil(gpu, "", reason, func() bool { return len(s.genOccupants(gpu)) == 0 })
		}
	}
	if err := s.unloadIdleRouterLLMsOn(ctx, wi.gpus, wi.name()); err != nil {
		return err
	}
	return wi.start(ctx)
}

// readyRadiance prepares a request for the Radiance upstream u
// (enterWhole) and fills in u's address, or its 503 answer when the
// instance is not running. end counts the request done.
func (s *Server) readyRadiance(ctx context.Context, u *upstream) (end func()) {
	if s.radiance == nil || s.radianceMgr == nil {
		return func() {}
	}
	inst, err := s.radiance.Instance(u.ID)
	if err != nil {
		return func() {}
	}
	end, notReady, loading := s.enterWhole(ctx, s.radianceWhole(inst))
	u.NotReady, u.Loading = notReady, loading
	if notReady == "" {
		u.BaseURL = s.radianceBaseURL(inst)
	}
	return end
}

// readyBasalt is readyRadiance for the Basalt upstream u.
func (s *Server) readyBasalt(ctx context.Context, u *upstream) (end func()) {
	if !s.basaltEnabled() {
		return func() {}
	}
	inst, err := s.basalt.Instance(u.ID)
	if err != nil {
		return func() {}
	}
	end, notReady, loading := s.enterWhole(ctx, s.basaltWhole(inst))
	u.NotReady, u.Loading = notReady, loading
	if notReady == "" {
		u.BaseURL = s.basaltBaseURL(inst)
	}
	return end
}

// idleStopFromForm reads the idle stop field: minutes, "" or 0 for off.
func idleStopFromForm(raw string) (int, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return 0, nil
	}
	n, err := strconv.Atoi(raw)
	if err != nil || n < 0 {
		return 0, fmt.Errorf("idle stop %q is not a number of minutes", raw)
	}
	return n, nil
}

// contentionMinIdle is how long an instance must have had no request
// before an LLM load or a generation job may stop it. A Radiance reload
// takes 10 to 30 minutes, so an instance that answered a moment ago is
// left alone.
const contentionMinIdle = 2 * time.Minute

// contentionStoppable reports whether an LLM load or a generation job
// may stop wi to make room (#895): it has idle stop set (so the next
// request wakes it), is not locked, runs, has no request in flight, and
// has had none for contentionMinIdle.
func (s *Server) contentionStoppable(wi wholeInst) bool {
	st := wi.status()
	if wi.idleStopMin <= 0 || wi.locked || st.State != process.StateRunning || s.wholeUse.busy(wi.key) {
		return false
	}
	return s.wholeUse.idleFor(wi.key, st.StartedAt) >= contentionMinIdle
}

// contentionStoppableOn reports whether gpu has a Radiance, Basalt or fork
// instance that contention may stop (contentionStoppable).
func (s *Server) contentionStoppableOn(gpu int) bool {
	for _, wi := range s.wholeInstances() {
		if slices.Contains(wi.gpus, gpu) && s.contentionStoppable(wi) {
			return true
		}
	}
	return false
}

// stopWholeUntil stops the Radiance, Basalt and fork instances on gpu that
// contention may stop (contentionStoppable), the longest idle first,
// until fits() reports there is room, waiting after each for the card to
// show its memory free. Whole-GPU instances go last: callers try idle
// LLMs and generation backends first. It returns how many it stopped.
func (s *Server) stopWholeUntil(gpu int, reason string, fits func() bool) int {
	type candidate struct {
		wi   wholeInst
		idle time.Duration
	}
	var cands []candidate
	for _, wi := range s.wholeInstances() {
		if !slices.Contains(wi.gpus, gpu) || !s.contentionStoppable(wi) {
			continue
		}
		cands = append(cands, candidate{wi, s.wholeUse.idleFor(wi.key, wi.status().StartedAt)})
	}
	slices.SortStableFunc(cands, func(a, b candidate) int { return int(b.idle - a.idle) })
	stopped := 0
	for _, c := range cands {
		if fits() {
			break
		}
		before := s.gpuUsedMiB(gpu)
		stoppedAt := time.Now()
		if !s.contentionStop(c.wi, reason) {
			continue
		}
		s.waitGPUFreed(gpu, stoppedAt, before, 0, before)
		stopped++
	}
	return stopped
}

// contentionStop stops wi for reason, unless a request reached it after
// it was picked. The gate keeps a request from being sent to it while it
// stops; that request then wakes it again.
func (s *Server) contentionStop(wi wholeInst, reason string) bool {
	g := s.wholeUse.gate(wi.key)
	g.Lock()
	defer g.Unlock()
	if !s.contentionStoppable(wi) {
		return false
	}
	if err := wi.stop(); err != nil {
		slog.Warn("could not stop an instance to make room", "instance", wi.name(), "error", err)
		return false
	}
	slog.Info("stopped an idle instance to make room", "instance", wi.name(), "for", reason)
	return true
}
