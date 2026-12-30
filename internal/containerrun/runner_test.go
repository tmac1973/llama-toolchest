package containerrun

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/tmac1973/llama-toolchest/internal/containerapi"
	"github.com/tmac1973/llama-toolchest/internal/process"
	"github.com/tmac1973/llama-toolchest/internal/testutil"
)

// fakeEngine runs one pretend container at a time. Exit ends it with a
// code; Stop ends it with 143, as SIGTERM would.
type fakeEngine struct {
	mu       sync.Mutex
	hasImage bool
	pulled   []string
	created  []containerapi.CreateSpec
	started  []string
	stopped  []string
	removed  []string
	lines    []string
	exit     chan int
	startErr error
}

func newFakeEngine(hasImage bool) *fakeEngine {
	return &fakeEngine{hasImage: hasImage, exit: make(chan int, 1)}
}

func (f *fakeEngine) ImageExists(context.Context, string) (bool, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.hasImage, nil
}

func (f *fakeEngine) PullImage(_ context.Context, ref string, progress func(containerapi.PullProgress)) error {
	f.mu.Lock()
	f.pulled = append(f.pulled, ref)
	f.hasImage = true
	f.mu.Unlock()
	progress(containerapi.PullProgress{Status: "Pulling from " + ref})
	return nil
}

func (f *fakeEngine) Create(_ context.Context, spec containerapi.CreateSpec) (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.created = append(f.created, spec)
	return "cid-" + spec.Name, nil
}

func (f *fakeEngine) Start(_ context.Context, id string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.started = append(f.started, id)
	return f.startErr
}

func (f *fakeEngine) Stop(_ context.Context, id string, _ time.Duration) error {
	f.mu.Lock()
	f.stopped = append(f.stopped, id)
	f.mu.Unlock()
	select {
	case f.exit <- 143:
	default:
	}
	return nil
}

func (f *fakeEngine) Wait(ctx context.Context, _ string) (int, error) {
	select {
	case code := <-f.exit:
		return code, nil
	case <-ctx.Done():
		return -1, ctx.Err()
	}
}

func (f *fakeEngine) Remove(_ context.Context, id string, _ bool) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.removed = append(f.removed, id)
	return nil
}

// Logs ends at once for a container that has not started, as Docker and
// Podman do.
func (f *fakeEngine) Logs(_ context.Context, id string, _ bool, _ time.Time) (<-chan string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	ch := make(chan string, len(f.lines))
	if slices.Contains(f.started, id) {
		for _, l := range f.lines {
			ch <- l
		}
	}
	close(ch)
	return ch, nil
}

func (f *fakeEngine) snapshot() fakeEngine {
	f.mu.Lock()
	defer f.mu.Unlock()
	return fakeEngine{
		pulled:  slices.Clone(f.pulled),
		created: slices.Clone(f.created),
		started: slices.Clone(f.started),
		stopped: slices.Clone(f.stopped),
		removed: slices.Clone(f.removed),
	}
}

// exits collects OnExit calls.
type exits struct {
	mu  sync.Mutex
	got []process.ExitInfo
}

func (e *exits) add(info process.ExitInfo) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.got = append(e.got, info)
}

func (e *exits) list() []process.ExitInfo {
	e.mu.Lock()
	defer e.mu.Unlock()
	return slices.Clone(e.got)
}

func testConfig(url string, ex *exits, ready *atomic.Int32) Config {
	return Config{
		Spec:           containerapi.CreateSpec{Name: "music-1", Image: "example/image:1"},
		HealthURL:      url,
		HealthInterval: 10 * time.Millisecond,
		HealthTimeout:  2 * time.Second,
		StopTimeout:    time.Second,
		OnReady:        func() { ready.Add(1) },
		OnExit:         ex.add,
	}
}

// receive waits for one value from ch, failing the test after
// testutil.EventuallyTimeout.
func receive[T any](t *testing.T, ch <-chan T, what string) T {
	t.Helper()
	select {
	case v := <-ch:
		return v
	case <-time.After(testutil.EventuallyTimeout):
		t.Fatalf("timed out waiting for %s", what)
		var zero T
		return zero
	}
}

// Started gives the health check its address once the container has started.
// An error ends the start, and one after a stop does not count.
func TestRunnerStarted(t *testing.T) {
	var healthy atomic.Bool
	healthy.Store(true)
	url := testutil.HealthServer(t, &healthy)
	var ex exits
	var readyCalls atomic.Int32
	start := func(started func(ctx context.Context, id string) (string, error)) (*fakeEngine, *Runner) {
		t.Helper()
		eng := newFakeEngine(true)
		r := New("Strata", eng, 50)
		cfg := testConfig("http://127.0.0.1:1", &ex, &readyCalls)
		cfg.Started = started
		if err := r.Start(cfg); err != nil {
			t.Fatal(err)
		}
		return eng, r
	}

	var eng *fakeEngine
	ids := make(chan string, 1)
	eng, r := start(func(_ context.Context, id string) (string, error) { ids <- id; return url, nil })
	if err := r.WaitRunning(t.Context()); err != nil {
		t.Fatal(err)
	}
	if id := receive(t, ids, "the hook"); !slices.Contains(eng.snapshot().started, id) {
		t.Errorf("container %q had not started: %v", id, eng.snapshot().started)
	}
	if err := r.Stop(); err != nil {
		t.Error(err)
	}

	eng, r = start(func(context.Context, string) (string, error) { return "", errors.New("no address") })
	if err := r.WaitRunning(t.Context()); err == nil || !strings.Contains(err.Error(), "no address") {
		t.Errorf("a hook that fails: %v", err)
	}
	testutil.WaitFor(t, "the container to go", func() bool { return len(eng.snapshot().removed) > 0 })
	if st := r.GetStatus(); st.State != process.StateFailed || st.Error != "no address" {
		t.Errorf("status %+v", st)
	}

	entered := make(chan struct{})
	_, r = start(func(ctx context.Context, _ string) (string, error) {
		close(entered)
		<-ctx.Done()
		return "", ctx.Err()
	})
	receive(t, entered, "the hook")
	if err := r.Stop(); err != nil {
		t.Error(err)
	}
	if st := r.GetStatus(); st.State != process.StateStopped || st.Error != "" {
		t.Errorf("after a stop: %+v", st)
	}
}

// A start pulls a missing image, removes a leftover container of the
// same name, creates and starts the container, and turns running once the
// health check passes. Stop ends it, removes it and reports a stop.
func TestRunnerStartAndStop(t *testing.T) {
	eng := newFakeEngine(false)
	eng.lines = []string{"service starting", "models ready"}
	var healthy atomic.Bool
	url := testutil.HealthServer(t, &healthy)
	var ex exits
	var readyCalls atomic.Int32
	r := New("ACE Music", eng, 50)

	if err := r.Start(testConfig(url, &ex, &readyCalls)); err != nil {
		t.Fatal(err)
	}
	if err := r.Start(testConfig(url, &ex, &readyCalls)); err == nil {
		t.Error("a second Start while starting was not refused")
	}
	testutil.WaitFor(t, "the container start", func() bool { return len(eng.snapshot().started) == 1 })
	if r.IsRunning() {
		t.Error("running before the health check passed")
	}
	healthy.Store(true)
	if err := r.WaitRunning(context.Background()); err != nil {
		t.Fatalf("WaitRunning: %v", err)
	}
	if readyCalls.Load() != 1 {
		t.Errorf("OnReady called %d times", readyCalls.Load())
	}
	if r.PID() != 0 {
		t.Error("PID is not 0")
	}

	s := eng.snapshot()
	if len(s.pulled) != 1 || s.pulled[0] != "example/image:1" {
		t.Errorf("pulled %v", s.pulled)
	}
	// The leftover removal comes before the create.
	if len(s.removed) != 1 || s.removed[0] != "music-1" {
		t.Errorf("removed before start: %v", s.removed)
	}
	logs := strings.Join(r.RecentLogs(), "\n")
	for _, want := range []string{"Pulling image example/image:1", "models ready", "health check passed"} {
		if !strings.Contains(logs, want) {
			t.Errorf("log lacks %q:\n%s", want, logs)
		}
	}

	if err := r.Stop(); err != nil {
		t.Fatalf("Stop: %v", err)
	}
	if st := r.GetStatus(); st.State != process.StateStopped {
		t.Errorf("state after Stop = %q", st.State)
	}
	s = eng.snapshot()
	if len(s.stopped) != 1 || !slices.Contains(s.removed, "cid-music-1") {
		t.Errorf("stop %v, removed %v", s.stopped, s.removed)
	}
	got := ex.list()
	if len(got) != 1 || !got[0].Stopped || got[0].Err != nil {
		t.Errorf("OnExit = %+v, want one stop with no error", got)
	}
	if err := r.Stop(); err == nil {
		t.Error("Stop of a stopped runner is not an error")
	}
}

// A container that ends by itself fails the instance with its exit code
// and reports the log tail.
func TestRunnerContainerExits(t *testing.T) {
	eng := newFakeEngine(true)
	eng.lines = []string{"Traceback", "RuntimeError: HIP out of memory"}
	var healthy atomic.Bool
	healthy.Store(true)
	var ex exits
	var readyCalls atomic.Int32
	r := New("ACE Music", eng, 50)
	if err := r.Start(testConfig(testutil.HealthServer(t, &healthy), &ex, &readyCalls)); err != nil {
		t.Fatal(err)
	}
	if err := r.WaitRunning(context.Background()); err != nil {
		t.Fatal(err)
	}
	if len(eng.snapshot().pulled) != 0 {
		t.Error("pulled an image the engine has")
	}
	eng.exit <- 1
	testutil.WaitFor(t, "OnExit", func() bool { return len(ex.list()) == 1 })
	st := r.GetStatus()
	if st.State != process.StateFailed || !strings.Contains(st.Error, "exit status 1") {
		t.Errorf("status = %+v", st)
	}
	info := ex.list()[0]
	if info.Stopped || info.Status != 1 || info.Err == nil {
		t.Errorf("ExitInfo = %+v", info)
	}
	if !slices.Contains(info.Lines, "RuntimeError: HIP out of memory") {
		t.Errorf("ExitInfo lines lack the error: %v", info.Lines)
	}
	if !slices.Contains(eng.snapshot().removed, "cid-music-1") {
		t.Error("the ended container was not removed")
	}
	// A failed runner starts again.
	eng.exit = make(chan int, 1)
	if err := r.Start(testConfig(r.cur.cfg.HealthURL, &ex, &readyCalls)); err != nil {
		t.Fatalf("restart after a failure: %v", err)
	}
	if err := r.WaitRunning(context.Background()); err != nil {
		t.Fatal(err)
	}
	r.Stop()
}

// An engine error at start gets ErrorHint's sentence.
func TestRunnerErrorHint(t *testing.T) {
	eng := newFakeEngine(true)
	eng.startErr = errors.New("unresolvable CDI devices nvidia.com/gpu=2")
	var healthy atomic.Bool
	var ex exits
	var readyCalls atomic.Int32
	r := New("ACE Music", eng, 50)
	cfg := testConfig(testutil.HealthServer(t, &healthy), &ex, &readyCalls)
	cfg.ErrorHint = func(err error) string {
		if strings.Contains(err.Error(), "CDI") {
			return "make the CDI file"
		}
		return ""
	}
	if err := r.Start(cfg); err != nil {
		t.Fatal(err)
	}
	testutil.WaitFor(t, "failure", func() bool { return r.GetStatus().State == process.StateFailed })
	if st := r.GetStatus(); !strings.Contains(st.Error, "start container: unresolvable CDI devices nvidia.com/gpu=2; make the CDI file") {
		t.Errorf("status = %+v", st)
	}
}

// A container that never passes its health check fails with that reason
// and is stopped.
func TestRunnerHealthTimeout(t *testing.T) {
	eng := newFakeEngine(true)
	var healthy atomic.Bool
	var ex exits
	var readyCalls atomic.Int32
	cfg := testConfig(testutil.HealthServer(t, &healthy), &ex, &readyCalls)
	cfg.HealthTimeout = 100 * time.Millisecond
	r := New("ACE Music", eng, 50)
	if err := r.Start(cfg); err != nil {
		t.Fatal(err)
	}
	err := r.WaitRunning(context.Background())
	if err == nil || !strings.Contains(err.Error(), "health check timeout") {
		t.Fatalf("WaitRunning = %v, want a health check timeout", err)
	}
	testutil.WaitFor(t, "OnExit", func() bool { return len(ex.list()) == 1 })
	if st := r.GetStatus(); st.State != process.StateFailed || st.Error != "health check timeout" {
		t.Errorf("status = %+v, want the health check reason kept", st)
	}
	if len(eng.snapshot().stopped) != 1 {
		t.Error("the container was not stopped")
	}
	if readyCalls.Load() != 0 {
		t.Error("OnReady was called")
	}
}

// HealthReady keeps the start waiting while the body says not ready,
// and fails it, stopping the container, on an error.
func TestRunnerHealthReady(t *testing.T) {
	var state atomic.Value
	state.Store("warming")
	// answered gets each body the health check was sent, so the test
	// knows when the runner has read a "warming" answer.
	answered := make(chan string, 64)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		body := state.Load().(string)
		w.Write([]byte(body))
		select {
		case answered <- body:
		default:
		}
	}))
	t.Cleanup(srv.Close)
	ready := func(body []byte) (bool, error) {
		switch string(body) {
		case "ready":
			return true, nil
		case "failed":
			return false, errors.New("the models did not load")
		}
		return false, nil
	}

	eng := newFakeEngine(true)
	var ex exits
	var readyCalls atomic.Int32
	cfg := testConfig(srv.URL, &ex, &readyCalls)
	cfg.HealthReady = ready
	r := New("ACE Music", eng, 50)
	if err := r.Start(cfg); err != nil {
		t.Fatal(err)
	}
	// A second poll comes only after the runner has handled the first
	// "warming" answer, so the state now is the one that answer gave.
	for range 2 {
		if got := receive(t, answered, "a health poll"); got != "warming" {
			t.Fatalf("health poll answered %q, want warming", got)
		}
	}
	if st := r.GetStatus(); st.State != process.StateStarting {
		t.Fatalf("while warming: %+v", st)
	}
	state.Store("ready")
	if err := r.WaitRunning(context.Background()); err != nil {
		t.Fatal(err)
	}
	r.Stop()

	state.Store("failed")
	r = New("ACE Music", eng, 50)
	if err := r.Start(cfg); err != nil {
		t.Fatal(err)
	}
	if err := r.WaitRunning(context.Background()); err == nil || !strings.Contains(err.Error(), "did not load") {
		t.Fatalf("WaitRunning = %v", err)
	}
}

// blockingPuller holds the pull until its context ends. It closes
// pulling when the pull starts.
type blockingPuller struct {
	*fakeEngine
	pulling chan struct{}
}

func (b blockingPuller) PullImage(ctx context.Context, _ string, _ func(containerapi.PullProgress)) error {
	close(b.pulling)
	<-ctx.Done()
	return ctx.Err()
}

// Stop during the pull aborts it: no container is created, and the end
// is a stop, not a failure.
func TestRunnerStopDuringPull(t *testing.T) {
	eng := newFakeEngine(false)
	var healthy atomic.Bool
	var ex exits
	var readyCalls atomic.Int32
	pulling := make(chan struct{})
	r := New("ACE Music", blockingPuller{fakeEngine: eng, pulling: pulling}, 50)
	if err := r.Start(testConfig(testutil.HealthServer(t, &healthy), &ex, &readyCalls)); err != nil {
		t.Fatal(err)
	}
	receive(t, pulling, "the pull to start")
	if err := r.Stop(); err != nil {
		t.Fatal(err)
	}
	if len(eng.snapshot().created) != 0 {
		t.Error("a container was created after Stop")
	}
	got := ex.list()
	if len(got) != 1 || !got[0].Stopped || got[0].Err != nil {
		t.Errorf("OnExit = %+v, want a stop", got)
	}
	if st := r.GetStatus(); st.State != process.StateStopped {
		t.Errorf("state = %q", st.State)
	}
}

// process.Instances holds a container runner like a supervisor.
func TestRunnerInInstances(t *testing.T) {
	eng := newFakeEngine(true)
	var healthy atomic.Bool
	healthy.Store(true)
	var ex exits
	var readyCalls atomic.Int32
	m := process.NewInstances(50)
	create := func() process.Starter[Config] { return New("ACE Music", eng, m.History()) }
	if err := process.StartWith(m, "music-1", create, testConfig(testutil.HealthServer(t, &healthy), &ex, &readyCalls)); err != nil {
		t.Fatal(err)
	}
	if err := m.WaitRunning(context.Background(), "music-1"); err != nil {
		t.Fatal(err)
	}
	if !m.IsActive("music-1") || m.PID("music-1") != 0 {
		t.Error("not active, or has a PID")
	}
	m.StopAll()
	if m.IsActive("music-1") {
		t.Error("still active after StopAll")
	}
}

// TestRunnerHidesKeys takes the API keys of a container out of its log.
func TestRunnerHidesKeys(t *testing.T) {
	eng := newFakeEngine(false)
	eng.lines = []string{"switches=STRATA_API_KEY=secret-1 STRATA_THREADS=8", "the key is secret-1.", "no key here"}
	var healthy atomic.Bool
	healthy.Store(true)
	cfg := testConfig(testutil.HealthServer(t, &healthy), &exits{}, &atomic.Int32{})
	cfg.Spec.Env = []string{"STRATA_API_KEY=secret-1", "API_KEY=secret-1", "OTHER_API_KEY=", "STRATA_THREADS=8", "NAME"}
	r := New("Strata", eng, 50)
	if err := r.Start(cfg); err != nil {
		t.Fatal(err)
	}
	defer r.Stop()
	logs := func() string { return strings.Join(r.RecentLogs(), "\n") }
	testutil.WaitFor(t, "the log", func() bool { return strings.Contains(logs(), "no key here") })
	for _, want := range []string{"switches=STRATA_API_KEY=(hidden) STRATA_THREADS=8\n", "the key is (hidden).\n"} {
		if !strings.Contains(logs(), want) {
			t.Errorf("the log has no %q:\n%s", want, logs())
		}
	}
	if strings.Contains(logs(), "secret-1") {
		t.Errorf("the log has the key:\n%s", logs())
	}
}
