package api

import (
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/tmac1973/llama-toolchest/internal/config"
	"github.com/tmac1973/llama-toolchest/internal/generation"
	"github.com/tmac1973/llama-toolchest/internal/process"
	"github.com/tmac1973/llama-toolchest/internal/radiance"
)

// testClock is a clock tests move by hand.
type testClock struct {
	mu sync.Mutex
	t  time.Time
}

func newTestClock() *testClock { return &testClock{t: time.Date(2026, 12, 12, 9, 0, 0, 0, time.UTC)} }

func (c *testClock) now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.t
}

func (c *testClock) add(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.t = c.t.Add(d)
}

// idleRadiance is radianceServer with "main" on GPU 0, idle stop at 5
// minutes, running, and a clock the test moves.
func idleRadiance(t *testing.T) (*Server, *testClock) {
	t.Helper()
	s, _, _ := radianceServer(t)
	clock := newTestClock()
	s.wholeUse.now = clock.now
	body := strings.Replace(radianceMainJSON, `"gpus":[0],`, `"gpus":[0],"idle_stop_min":5,`, 1)
	if rec := radianceAPI(s, "POST", "/api/radiance/instances", body); rec.Code != http.StatusCreated {
		t.Fatalf("add: %d %s", rec.Code, rec.Body)
	}
	if rec := radianceAPI(s, "POST", "/api/radiance/instances/main/start", ""); rec.Code != http.StatusAccepted {
		t.Fatalf("start: %d %s", rec.Code, rec.Body)
	}
	waitRadianceState(t, s, "main", process.StateRunning)
	// The loop's first look starts the run's idle clock.
	s.idleStopOnce()
	return s, clock
}

// An instance with idle stop runs until it has had no request for its
// idle time; a request then wakes it and goes through.
func TestRadianceIdleStopAndWake(t *testing.T) {
	s, clock := idleRadiance(t)

	clock.add(4 * time.Minute)
	s.idleStopOnce()
	if s.radianceStatus("main").State != process.StateRunning {
		t.Fatal("stopped before its idle time")
	}
	// A request restarts the idle time.
	if rec := proxyPost(s, "/v1/chat/completions", `{"model":"inkling","messages":[]}`); rec.Code != http.StatusOK {
		t.Fatalf("chat: %d %s", rec.Code, rec.Body)
	}
	clock.add(4 * time.Minute)
	s.idleStopOnce()
	if s.radianceStatus("main").State != process.StateRunning {
		t.Fatal("stopped 4 minutes after a request")
	}
	clock.add(2 * time.Minute)
	s.idleStopOnce()
	if st := s.radianceStatus("main").State; st != process.StateStopped {
		t.Fatalf("after 6 idle minutes the instance is %s", st)
	}
	if got := s.gpuOccupants(0, "", "", "", false); len(got) != 0 {
		t.Errorf("GPU 0 still held after the idle stop: %v", got)
	}

	// The wake: the request waits for the start and goes through.
	s.testWakeHold = 10 * time.Second
	rec := proxyPost(s, "/v1/chat/completions", `{"model":"inkling","messages":[]}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("wake: %d %s", rec.Code, rec.Body)
	}
	if st := s.radianceStatus("main").State; st != process.StateRunning {
		t.Errorf("after the wake the instance is %s", st)
	}
	s.radianceMgr.Stop("main")
}

// A request in flight keeps the instance running, however long it takes.
func TestBusyInstanceIsNotIdleStopped(t *testing.T) {
	s, clock := idleRadiance(t)
	end := s.wholeUse.begin(radianceKey("main"))
	clock.add(time.Hour)
	s.idleStopOnce()
	if s.radianceStatus("main").State != process.StateRunning {
		t.Fatal("stopped with a request in flight")
	}
	end()
	clock.add(6 * time.Minute)
	s.idleStopOnce()
	if st := s.radianceStatus("main").State; st != process.StateStopped {
		t.Errorf("6 minutes after the request ended the instance is %s", st)
	}
}

// The Stop button keeps requests from waking the instance; Start lets
// them again.
func TestUserStoppedInstanceIsNotWoken(t *testing.T) {
	s, _ := idleRadiance(t)
	if rec := radianceAPI(s, "POST", "/api/radiance/instances/main/stop", ""); rec.Code != http.StatusOK {
		t.Fatalf("stop: %d %s", rec.Code, rec.Body)
	}
	rec := proxyPost(s, "/v1/chat/completions", `{"model":"inkling","messages":[]}`)
	if rec.Code != http.StatusServiceUnavailable || !strings.Contains(rec.Body.String(), "is not running. Start it on the Server page") {
		t.Errorf("after Stop: %d %s", rec.Code, rec.Body)
	}
	if st := s.radianceStatus("main").State; st != process.StateStopped {
		t.Errorf("a request started an instance the user stopped: %s", st)
	}
	if rec := radianceAPI(s, "POST", "/api/radiance/instances/main/start", ""); rec.Code != http.StatusAccepted {
		t.Fatalf("start: %d %s", rec.Code, rec.Body)
	}
	waitRadianceState(t, s, "main", process.StateRunning)
	if !s.wakeable(s.radianceWhole(mustRadiance(t, s, "main"))) {
		t.Error("not wakeable after Start")
	}
	s.radianceMgr.Stop("main")
}

func mustRadiance(t *testing.T, s *Server, id string) radiance.Instance {
	t.Helper()
	inst, err := s.radiance.Instance(id)
	if err != nil {
		t.Fatal(err)
	}
	return inst
}

// A locked instance is never idle-stopped, and holds its GPUs while it
// is stopped. Locking a stopped instance whose GPU is taken is refused.
func TestLockedRadianceHoldsItsGPUs(t *testing.T) {
	s, clock := idleRadiance(t)
	if rec := radianceAPI(s, "POST", "/api/radiance/instances/main/lock", ""); rec.Code != http.StatusOK {
		t.Fatalf("lock: %d %s", rec.Code, rec.Body)
	}
	clock.add(time.Hour)
	s.idleStopOnce()
	if s.radianceStatus("main").State != process.StateRunning {
		t.Fatal("a locked instance was idle-stopped")
	}
	// An edit keeps the lock.
	if rec := radianceAPI(s, "PUT", "/api/radiance/instances/main", radianceMainJSON); rec.Code != http.StatusOK {
		t.Fatalf("edit: %d %s", rec.Code, rec.Body)
	}
	if !mustRadiance(t, s, "main").Locked {
		t.Fatal("the edit dropped the lock")
	}

	radianceAPI(s, "POST", "/api/radiance/instances/main/stop", "")
	if got := strings.Join(s.gpuOccupants(0, "", "", "", false), ", "); got != "main (Radiance)" {
		t.Errorf("occupants of stopped, locked GPU 0: %q", got)
	}
	if v := s.genVRAMByGPU("")[0]; v == nil || v.Reserved < 32624 || v.Using != 0 {
		t.Errorf("GPU 0 reservation while stopped and locked: %+v", v)
	}
	if err := s.reservationFitError(s.hardware(), map[int]int{0: 1024}, false); err == nil {
		t.Error("an LLM fits on the GPU of a stopped, locked instance")
	}
	if len(s.radianceReservationAllocations(0)) != 1 {
		t.Error("the GPU map does not show the locked instance")
	}

	if rec := radianceAPI(s, "POST", "/api/radiance/instances/main/unlock", ""); rec.Code != http.StatusOK {
		t.Fatalf("unlock: %d %s", rec.Code, rec.Body)
	}
	if got := s.gpuOccupants(0, "", "", "", false); len(got) != 0 {
		t.Errorf("GPU 0 held after unlock: %v", got)
	}

	// A second instance on GPU 0 runs; locking main now is refused.
	second := strings.Replace(strings.Replace(radianceMainJSON, `"main"`, `"two"`, 1), `"inkling"`, `"other"`, 1)
	second = strings.Replace(second, `"minicpm"`, `"other2"`, 1)
	radianceAPI(s, "POST", "/api/radiance/instances", second)
	if rec := radianceAPI(s, "POST", "/api/radiance/instances/two/start", ""); rec.Code != http.StatusAccepted {
		t.Fatalf("start two: %d %s", rec.Code, rec.Body)
	}
	waitRadianceState(t, s, "two", process.StateRunning)
	if rec := radianceAPI(s, "POST", "/api/radiance/instances/main/lock", ""); rec.Code != http.StatusConflict || !strings.Contains(rec.Body.String(), "GPU 0 holds two (Radiance)") {
		t.Errorf("lock with GPU 0 taken: %d %s", rec.Code, rec.Body)
	}
	s.radianceMgr.Stop("two")
}

// With taking turns on, a wake stops an unlocked generation backend on
// the instance's GPU; a locked one stays, and the wake is refused.
func TestWakeStopsGenerationBackends(t *testing.T) {
	s, clock := idleRadiance(t)
	clock.add(6 * time.Minute)
	s.idleStopOnce()
	waitRadianceState(t, s, "main", process.StateStopped)

	s.cfg.GenerationEnabled = true
	s.cfg.GenEvict, s.cfg.Eviction = true, config.EvictionToolchest
	s.gen = generation.Load(s.cfg.DataDir)
	if err := s.gen.AddModelSet(generation.ModelSet{ID: "ming-image", Name: "Ming-Image", Kind: generation.KindSD, Complete: true,
		Components: []generation.Component{{Slot: "diffusion_model", Path: "/m/dit.gguf"}}}); err != nil {
		t.Fatal(err)
	}
	runFakeInstance(t, s, "ming", "ming-image", 0, newFakeBackend(t, 0))
	setReservation(t, s, "ming", 8000, true)

	s.testWakeHold = 10 * time.Second
	rec := proxyPost(s, "/v1/chat/completions", `{"model":"inkling","messages":[]}`)
	if rec.Code != http.StatusServiceUnavailable || !strings.Contains(rec.Body.String(), "could not start") || !strings.Contains(rec.Body.String(), "ming (generation)") {
		t.Errorf("wake past a locked backend: %d %s", rec.Code, rec.Body)
	}
	if !s.genMgr.IsActive("ming") {
		t.Fatal("the wake stopped a locked backend")
	}

	setReservation(t, s, "ming", 8000, false)
	rec = proxyPost(s, "/v1/chat/completions", `{"model":"inkling","messages":[]}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("wake: %d %s", rec.Code, rec.Body)
	}
	if s.genMgr.IsActive("ming") {
		t.Error("the backend on GPU 0 still runs")
	}
	s.radianceMgr.Stop("main")
}

// Fork instances stop when idle and wake on a request the same way.
func TestForkIdleStopAndWake(t *testing.T) {
	s, _ := runningFork(t)
	clock := newTestClock()
	s.wholeUse.now = clock.now
	inst, err := s.forks.Instance("qwen-next")
	if err != nil {
		t.Fatal(err)
	}
	inst.IdleStopMin = 10
	if err := s.forks.UpdateInstance(inst); err != nil {
		t.Fatal(err)
	}
	s.idleStopOnce()
	clock.add(11 * time.Minute)
	s.idleStopOnce()
	if s.forkMgr.IsActive("qwen-next") {
		t.Fatal("the idle fork instance still runs")
	}
	if got := s.gpuOccupants(1, "", "", "", false); len(got) != 0 {
		t.Errorf("GPU 1 held after the idle stop: %v", got)
	}

	s.testWakeHold = 10 * time.Second
	if rec := proxyPost(s, "/v1/chat/completions", `{"model":"qwen-next","messages":[{"role":"user","content":"hi"}]}`); rec.Code != http.StatusOK {
		t.Fatalf("wake: %d %s", rec.Code, rec.Body)
	}
	if !s.forkMgr.IsRunning("qwen-next") {
		t.Error("not running after the wake")
	}

	// Locked: held while stopped.
	inst.Locked = true
	s.forks.UpdateInstance(inst)
	s.forkMgr.Stop("qwen-next")
	if got := strings.Join(s.gpuOccupants(1, "", "", "", false), ", "); got != "qwen-next (fork)" {
		t.Errorf("occupants of a stopped, locked fork's GPU: %q", got)
	}
}

func TestIdleStopFromForm(t *testing.T) {
	for raw, want := range map[string]int{"": 0, " 0 ": 0, "15": 15} {
		if got, err := idleStopFromForm(raw); err != nil || got != want {
			t.Errorf("%q = %d, %v; want %d", raw, got, err, want)
		}
	}
	for _, raw := range []string{"-1", "ten", "1.5"} {
		if _, err := idleStopFromForm(raw); err == nil {
			t.Errorf("%q accepted", raw)
		}
	}
}
