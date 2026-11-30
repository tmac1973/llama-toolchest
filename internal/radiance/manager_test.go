package radiance

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/tmac1973/llama-toolchest/internal/containerapi"
	"github.com/tmac1973/llama-toolchest/internal/monitor"
	"github.com/tmac1973/llama-toolchest/internal/process"
)

// fakeEngine is an in-memory container engine.
type fakeEngine struct {
	mu       sync.Mutex
	version  containerapi.Version
	rootless bool
	self     containerapi.SelfInfo
	images   map[string]bool
	pullErr  error
	n        int
	ctrs     map[string]*fakeCtr
	calls    []string
	// checkExit and checkLogs are a --check container's result.
	checkExit int
	checkLogs []string
}

type fakeCtr struct {
	id, name string
	spec     containerapi.CreateSpec
	running  bool
	started  time.Time
	exit     chan int
	logs     chan string
	history  []string
}

func newFakeEngine(dataDir string) *fakeEngine {
	return &fakeEngine{
		version: containerapi.Version{Engine: "podman", Version: "6.2.0", APIVersion: "1.44", SupportsSubpath: true},
		self: containerapi.SelfInfo{ID: "self", Name: "llama-toolchest",
			Mounts: []containerapi.Mount{{Type: "volume", Source: "llama-toolchest-data", Target: dataDir}}},
		images: map[string]bool{"radiance:1": true},
		ctrs:   map[string]*fakeCtr{},
	}
}

func (f *fakeEngine) call(s string) {
	f.mu.Lock()
	f.calls = append(f.calls, s)
	f.mu.Unlock()
}

func (f *fakeEngine) called(prefix string) int {
	f.mu.Lock()
	defer f.mu.Unlock()
	n := 0
	for _, c := range f.calls {
		if strings.HasPrefix(c, prefix) {
			n++
		}
	}
	return n
}

func (f *fakeEngine) find(ref string) *fakeCtr {
	if c, ok := f.ctrs[ref]; ok {
		return c
	}
	for _, c := range f.ctrs {
		if c.name == ref {
			return c
		}
	}
	return nil
}

func notFound() error {
	return &containerapi.APIError{Status: http.StatusNotFound, Message: "no such container"}
}

func (f *fakeEngine) Version(context.Context) (containerapi.Version, error) { return f.version, nil }
func (f *fakeEngine) Info(context.Context) (containerapi.EngineInfo, error) {
	return containerapi.EngineInfo{Rootless: f.rootless}, nil
}
func (f *fakeEngine) Self(context.Context) (containerapi.SelfInfo, bool, error) {
	return f.self, true, nil
}

func (f *fakeEngine) ImageExists(_ context.Context, ref string) (bool, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.images[ref], nil
}

func (f *fakeEngine) PullImage(_ context.Context, ref string, progress func(containerapi.PullProgress)) error {
	f.call("pull " + ref)
	f.mu.Lock()
	err := f.pullErr
	f.mu.Unlock()
	if err != nil {
		return err
	}
	for _, cur := range []int64{0, 5, 12, 50, 51, 100} {
		progress(containerapi.PullProgress{ID: "abc", Status: "Downloading", Current: cur, Total: 100})
	}
	f.mu.Lock()
	f.images[ref] = true
	f.mu.Unlock()
	return nil
}

func (f *fakeEngine) Create(_ context.Context, spec containerapi.CreateSpec) (string, error) {
	f.call("create " + spec.Name)
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.find(spec.Name) != nil {
		return "", errors.New("name in use")
	}
	f.n++
	c := &fakeCtr{id: fmt.Sprintf("c%d", f.n), name: spec.Name, spec: spec, exit: make(chan int, 1), logs: make(chan string, 64)}
	f.ctrs[c.id] = c
	return c.id, nil
}

func (f *fakeEngine) Start(_ context.Context, id string) error {
	f.call("start " + id)
	f.mu.Lock()
	defer f.mu.Unlock()
	c := f.find(id)
	if c == nil {
		return notFound()
	}
	c.running, c.started = true, time.Now()
	if c.spec.Labels[LabelCheck] != "" {
		c.history = f.checkLogs
		c.running = false
		c.exit <- f.checkExit
	}
	return nil
}

// exitCtr ends a container as if its process exited.
func (f *fakeEngine) exitCtr(id string, code int) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if c := f.find(id); c != nil && c.running {
		c.running = false
		c.exit <- code
		close(c.logs)
	}
}

func (f *fakeEngine) emit(id, line string) {
	f.mu.Lock()
	c := f.find(id)
	f.mu.Unlock()
	c.logs <- line
}

func (f *fakeEngine) Stop(_ context.Context, id string, _ time.Duration) error {
	f.call("stop " + id)
	f.exitCtr(id, 143)
	return nil
}

func (f *fakeEngine) Wait(ctx context.Context, id string) (int, error) {
	f.mu.Lock()
	c := f.find(id)
	f.mu.Unlock()
	if c == nil {
		return -1, notFound()
	}
	select {
	case code := <-c.exit:
		c.exit <- code
		return code, nil
	case <-ctx.Done():
		return -1, ctx.Err()
	}
}

func (f *fakeEngine) Remove(_ context.Context, id string, _ bool) error {
	f.mu.Lock()
	c := f.find(id)
	f.mu.Unlock()
	if c == nil {
		return nil
	}
	f.call("remove " + c.name)
	f.exitCtr(id, 137)
	f.mu.Lock()
	delete(f.ctrs, c.id)
	f.mu.Unlock()
	return nil
}

func (f *fakeEngine) Inspect(_ context.Context, id string) (containerapi.ContainerInfo, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	c := f.find(id)
	if c == nil {
		return containerapi.ContainerInfo{}, notFound()
	}
	return containerapi.ContainerInfo{ID: c.id, Name: c.name, Image: c.spec.Image, Labels: c.spec.Labels, Running: c.running, StartedAt: c.started}, nil
}

func (f *fakeEngine) List(_ context.Context, key string) ([]containerapi.ContainerSummary, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []containerapi.ContainerSummary
	for _, c := range f.ctrs {
		if _, ok := c.spec.Labels[key]; ok {
			st := "exited"
			if c.running {
				st = "running"
			}
			out = append(out, containerapi.ContainerSummary{ID: c.id, Name: c.name, Image: c.spec.Image, State: st, Labels: c.spec.Labels})
		}
	}
	return out, nil
}

func (f *fakeEngine) Logs(ctx context.Context, id string, follow bool, _ time.Time) (<-chan string, error) {
	f.mu.Lock()
	c := f.find(id)
	f.mu.Unlock()
	if c == nil {
		return nil, notFound()
	}
	if !follow {
		out := make(chan string, len(c.history))
		for _, l := range c.history {
			out <- l
		}
		close(out)
		return out, nil
	}
	return c.logs, nil
}

func (f *fakeEngine) EnsureNetwork(_ context.Context, name string) error {
	f.call("network " + name)
	return nil
}

func (f *fakeEngine) ConnectNetwork(_ context.Context, network, container string) error {
	f.call("connect " + network + " " + container)
	return nil
}

// --- helpers ---

type rig struct {
	t     *testing.T
	eng   *fakeEngine
	m     *Manager
	p     Placement
	gpus  []monitor.GPUInfo
	ping  atomic.Bool
	paths []string
	mu    sync.Mutex
}

func newRig(t *testing.T) *rig {
	t.Helper()
	data := t.TempDir()
	r := &rig{t: t, eng: newFakeEngine(data)}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		r.mu.Lock()
		r.paths = append(r.paths, req.Method+" "+req.URL.Path+" "+req.Header.Get("Authorization"))
		r.mu.Unlock()
		if req.URL.Path == "/ping" && !r.ping.Load() {
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		w.Write([]byte(`{"status":"ok"}`))
	}))
	t.Cleanup(srv.Close)
	r.m = NewManager(r.eng)
	r.m.baseURL = func(Instance, Placement) string { return srv.URL }
	r.m.pingInterval = 10 * time.Millisecond
	p, err := NewContainerPlacement(context.Background(), r.eng, data, filepath.Join(data, "models"))
	if err != nil {
		t.Fatal(err)
	}
	r.p = p
	r.gpus = []monitor.GPUInfo{{Index: 0, UniqueID: "00000000000000aa"}, {Index: 1, UniqueID: "00000000000000bb"}}
	return r
}

func testInstance(gpus ...int) Instance {
	return Instance{ID: "main", GPUs: gpus, Image: "radiance:1", APIKey: "k",
		Models: []ModelEntry{{Name: "m", File: "o--r/m.rad", TP: 1}}}
}

func (r *rig) waitState(id, want string) Status {
	r.t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		if st := r.m.Status(id); st.State == want {
			return st
		}
		time.Sleep(5 * time.Millisecond)
	}
	r.t.Fatalf("state %q, want %q", r.m.Status(id).State, want)
	return Status{}
}

func (r *rig) start(inst Instance) string {
	r.t.Helper()
	if err := r.m.Start(context.Background(), inst, r.p, r.gpus); err != nil {
		r.t.Fatal(err)
	}
	return r.m.Status(inst.ID).ContainerID
}

// --- tests ---

func TestPlanMounts(t *testing.T) {
	podman := containerapi.Version{Engine: "podman", Version: "6.2.0", SupportsSubpath: true}
	t.Run("asmodean", func(t *testing.T) {
		self := containerapi.SelfInfo{Mounts: []containerapi.Mount{
			{Type: "volume", Source: "llama-toolchest-data", Target: "/data"},
			{Type: "bind", Source: "/home/tim/llm", Target: "/data/models"},
		}}
		got, err := PlanMounts(self, podman, "/data", "/data/models", "main")
		if err != nil {
			t.Fatal(err)
		}
		want := MountPlan{
			{Type: "bind", Source: "/home/tim/llm", Target: "/data/models", ReadOnly: true},
			{Type: "volume", Source: "llama-toolchest-data", Target: "/data/radiance/main", ReadOnly: true, Subpath: "radiance/main"},
		}
		if !slices.Equal(got, want) {
			t.Errorf("got %+v\nwant %+v", got, want)
		}
	})
	t.Run("default", func(t *testing.T) {
		self := containerapi.SelfInfo{Mounts: []containerapi.Mount{{Type: "volume", Source: "llama-toolchest-data", Target: "/data"}}}
		got, err := PlanMounts(self, podman, "/data", "/data/models", "main")
		if err != nil {
			t.Fatal(err)
		}
		if got[0].Subpath != "models" || got[1].Subpath != "radiance/main" || !got[0].ReadOnly {
			t.Errorf("got %+v", got)
		}
	})
	t.Run("bind below", func(t *testing.T) {
		self := containerapi.SelfInfo{Mounts: []containerapi.Mount{{Type: "bind", Source: "/srv/tc", Target: "/data"}}}
		got, err := PlanMounts(self, containerapi.Version{Engine: "docker", Version: "24.0"}, "/data", "/data/models", "main")
		if err != nil {
			t.Fatal(err)
		}
		if got[0].Source != "/srv/tc/models" || got[1].Source != "/srv/tc/radiance/main" {
			t.Errorf("got %+v", got)
		}
	})
	t.Run("old engine", func(t *testing.T) {
		self := containerapi.SelfInfo{Mounts: []containerapi.Mount{{Type: "volume", Source: "v", Target: "/data"}}}
		_, err := PlanMounts(self, containerapi.Version{Engine: "docker", Version: "24.0.7"}, "/data", "/data/models", "main")
		if err == nil || !strings.Contains(err.Error(), "Docker 26 or Podman 5") || !strings.Contains(err.Error(), "docker 24.0.7") {
			t.Errorf("err = %v", err)
		}
	})
	t.Run("not mounted", func(t *testing.T) {
		if _, err := PlanMounts(containerapi.SelfInfo{}, podman, "/data", "/data/models", "main"); err == nil {
			t.Error("no error")
		}
	})
}

func TestPrepareNetwork(t *testing.T) {
	r := newRig(t)
	if err := r.m.PrepareNetwork(context.Background(), "llama-toolchest"); err != nil {
		t.Fatal(err)
	}
	if r.eng.called("network "+NetworkName) != 1 || r.eng.called("connect "+NetworkName+" llama-toolchest") != 1 {
		t.Errorf("calls %v", r.eng.calls)
	}
}

func TestBuildSpec(t *testing.T) {
	r := newRig(t)
	inst := testInstance(1, 0)
	inst.Models[0].TP = 2

	r.eng.rootless = true
	p, _ := NewContainerPlacement(context.Background(), r.eng, r.p.DataDir, r.p.ModelsDir)
	spec, config, err := BuildSpec(inst, p, r.gpus)
	if err != nil {
		t.Fatal(err)
	}
	if len(spec.GroupAdd) != 0 || spec.Annotations["run.oci.keep_original_groups"] != "1" {
		t.Errorf("rootless podman GroupAdd = %v, annotations %v", spec.GroupAdd, spec.Annotations)
	}
	if !slices.Contains(spec.Env, "ROCR_VISIBLE_DEVICES=GPU-00000000000000bb,GPU-00000000000000aa") || !slices.Contains(spec.Env, "RADIANCE_API_KEY=k") {
		t.Errorf("env %v", spec.Env)
	}
	if spec.Labels[LabelConfig] != ConfigHash(config) || spec.Labels[LabelInstance] != "main" || spec.Labels[LabelImage] != "radiance:1" {
		t.Errorf("labels %v", spec.Labels)
	}
	if spec.Name != "llama-toolchest-radiance-main" || spec.NetworkMode != NetworkName || !spec.Init || !spec.MemlockUnlimited || spec.StopTimeout != 60 {
		t.Errorf("spec %+v", spec)
	}
	if !slices.Equal(spec.Cmd, []string{"--config", filepath.Join(r.p.DataDir, "radiance/main/radiance.yaml")}) {
		t.Errorf("cmd %v", spec.Cmd)
	}
	if len(spec.SecurityOpt) != 1 || !strings.HasPrefix(spec.SecurityOpt[0], `seccomp={`) || !strings.Contains(spec.SecurityOpt[0], `"io_uring_setup"`) {
		t.Errorf("security opts %.80v", spec.SecurityOpt)
	}
	if !strings.Contains(string(config), "host: 0.0.0.0") || !strings.Contains(string(config), "port: 8000") {
		t.Errorf("config:\n%s", config)
	}

	r.eng.rootless = false
	r.eng.version.Engine = "docker"
	t.Setenv("HOST_RENDER_GID", "989")
	t.Setenv("HOST_VIDEO_GID", "39")
	p, _ = NewContainerPlacement(context.Background(), r.eng, r.p.DataDir, r.p.ModelsDir)
	inst.AllowIOURing = true
	spec, _, _ = BuildSpec(inst, p, r.gpus)
	if !slices.Equal(spec.GroupAdd, []string{"989", "39"}) || spec.Annotations != nil {
		t.Errorf("docker GroupAdd = %v", spec.GroupAdd)
	}
	if !slices.Contains(spec.SecurityOpt, "label=disable") {
		t.Errorf("io_uring: %d opts", len(spec.SecurityOpt))
	}

	inst.GPUs = []int{0, 5}
	if _, _, err := BuildSpec(inst, p, r.gpus); err == nil || !strings.Contains(err.Error(), "GPU 5") {
		t.Errorf("missing GPU: %v", err)
	}
}

func TestHostGPUGroups(t *testing.T) {
	file := filepath.Join(t.TempDir(), "group")
	os.WriteFile(file, []byte("root:x:0:\nvideo:x:44:tim\nrender:x:105:\n"), 0o644)
	env := map[string]string{"HOST_VIDEO_GID": "39"}
	got := hostGPUGroups(func(k string) string { return env[k] }, file)
	if !slices.Equal(got, []string{"105", "39"}) {
		t.Errorf("got %v", got)
	}
	if got := hostGPUGroups(func(string) string { return "" }, filepath.Join(t.TempDir(), "none")); len(got) != 0 {
		t.Errorf("no file: %v", got)
	}
}

func TestStartRunningAndStop(t *testing.T) {
	r := newRig(t)
	r.ping.Store(true)
	inst := testInstance(0)
	cid := r.start(inst)
	st := r.waitState("main", process.StateRunning)
	if st.ContainerID != cid || !st.HealthOK || st.P2P != "" {
		t.Errorf("status %+v", st)
	}
	if b, err := os.ReadFile(ConfigPath(r.p.DataDir, "main")); err != nil || !strings.Contains(string(b), "o--r/m.rad") {
		t.Errorf("config %s %v", b, err)
	}
	if r.eng.called("connect "+NetworkName+" llama-toolchest") != 1 {
		t.Errorf("not connected: %v", r.eng.calls)
	}
	r.mu.Lock()
	if !slices.Contains(r.paths, "GET /ping Bearer k") {
		t.Errorf("pings %v", r.paths)
	}
	r.mu.Unlock()
	if err := r.m.Start(context.Background(), inst, r.p, r.gpus); err == nil {
		t.Error("second start allowed")
	}

	if err := r.m.Stop("main"); err != nil {
		t.Fatal(err)
	}
	if st := r.m.Status("main"); st.State != process.StateStopped || st.Error != "" {
		t.Errorf("after stop %+v", st)
	}
	if r.eng.called("remove llama-toolchest-radiance-main") != 1 {
		t.Errorf("calls %v", r.eng.calls)
	}
	time.Sleep(30 * time.Millisecond) // the wait goroutine must not mark it failed
	if st := r.m.Status("main"); st.State != process.StateStopped {
		t.Errorf("later %+v", st)
	}
}

func TestStartPullsImage(t *testing.T) {
	r := newRig(t)
	r.ping.Store(true)
	inst := testInstance(0)
	inst.Image = "radiance:2"
	r.start(inst)
	r.waitState("main", process.StateRunning)
	logs := strings.Join(r.m.RecentLogs("main"), "\n")
	for _, want := range []string{"Pulling image radiance:2", "layer abc 0%", "layer abc 10%", "layer abc 50%", "layer abc 100%"} {
		if !strings.Contains(logs, want) {
			t.Errorf("log lacks %q:\n%s", want, logs)
		}
	}
	if strings.Count(logs, "layer abc 50%") != 1 {
		t.Errorf("50%% twice:\n%s", logs)
	}
}

func TestUnaskedExitFails(t *testing.T) {
	r := newRig(t)
	r.ping.Store(true)
	cid := r.start(testInstance(0))
	r.waitState("main", process.StateRunning)
	r.eng.emit(cid, "loading model")
	r.eng.emit(cid, "HIP error: out of memory")
	time.Sleep(20 * time.Millisecond)
	r.eng.exitCtr(cid, 134)
	st := r.waitState("main", process.StateFailed)
	if !strings.Contains(st.Error, "code 134") || !strings.Contains(st.Error, "HIP error: out of memory") {
		t.Errorf("error %q", st.Error)
	}
}

func TestP2P(t *testing.T) {
	t.Run("line", func(t *testing.T) {
		r := newRig(t)
		cid := r.start(testInstance(0, 1))
		r.eng.emit(cid, "  cards 0,1 reach each other's memory directly (xGMI)  ")
		time.Sleep(20 * time.Millisecond)
		r.ping.Store(true)
		st := r.waitState("main", process.StateRunning)
		if st.P2P != "cards 0,1 reach each other's memory directly (xGMI)" {
			t.Errorf("P2P %q", st.P2P)
		}
	})
	t.Run("none", func(t *testing.T) {
		r := newRig(t)
		r.ping.Store(true)
		r.start(testInstance(0, 1))
		if st := r.waitState("main", process.StateRunning); st.P2P != NoP2P {
			t.Errorf("P2P %q", st.P2P)
		}
	})
}

func TestStartTimeout(t *testing.T) {
	r := newRig(t)
	r.m.startTimeout = 50 * time.Millisecond
	r.start(testInstance(0))
	st := r.waitState("main", process.StateFailed)
	if !strings.Contains(st.Error, "did not answer") {
		t.Errorf("error %q", st.Error)
	}
	deadline := time.Now().Add(time.Second)
	for r.eng.called("remove llama-toolchest-radiance-main") == 0 && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
	}
	if r.eng.called("remove llama-toolchest-radiance-main") == 0 {
		t.Errorf("container not removed: %v", r.eng.calls)
	}
}

func TestCheck(t *testing.T) {
	r := newRig(t)
	inst := testInstance(0)
	if err := r.m.Check(context.Background(), inst, r.p); err != nil {
		t.Fatal(err)
	}
	r.eng.checkExit = 1
	r.eng.checkLogs = []string{"reading config", "radiance.check.yaml:12: unknown key 'bogus'"}
	err := r.m.Check(context.Background(), inst, r.p)
	if err == nil || !strings.Contains(err.Error(), "unknown key 'bogus'") || !strings.Contains(err.Error(), "exit code 1") {
		t.Errorf("err = %v", err)
	}
	if _, err := os.Stat(filepath.Join(ConfigDir(r.p.DataDir, "main"), "radiance.check.yaml")); !os.IsNotExist(err) {
		t.Errorf("check file left: %v", err)
	}
	r.eng.mu.Lock()
	left := len(r.eng.ctrs)
	r.eng.mu.Unlock()
	if left != 0 {
		t.Errorf("%d check containers left", left)
	}
}

func TestChangeImagePullFails(t *testing.T) {
	r := newRig(t)
	r.ping.Store(true)
	inst := testInstance(0)
	cid := r.start(inst)
	r.waitState("main", process.StateRunning)
	r.eng.pullErr = errors.New("manifest unknown")
	if err := r.m.ChangeImage(context.Background(), inst, "radiance:9", r.p, r.gpus); err == nil {
		t.Fatal("no error")
	}
	if st := r.m.Status("main"); st.State != process.StateRunning || st.ContainerID != cid {
		t.Errorf("status %+v", st)
	}
	if r.eng.called("stop ") != 0 {
		t.Errorf("container touched: %v", r.eng.calls)
	}

	r.eng.pullErr = nil
	if err := r.m.ChangeImage(context.Background(), inst, "radiance:9", r.p, r.gpus); err != nil {
		t.Fatal(err)
	}
	r.waitState("main", process.StateRunning)
	info, _ := r.eng.Inspect(context.Background(), r.m.Status("main").ContainerID)
	if info.Image != "radiance:9" {
		t.Errorf("image %s", info.Image)
	}
}

func TestAdopt(t *testing.T) {
	r := newRig(t)
	r.ping.Store(true)
	keep, changed, deleted, stopped := testInstance(0), testInstance(1), testInstance(0), testInstance(1)
	keep.ID, changed.ID, deleted.ID, stopped.ID = "keep", "changed", "gone", "stopped"
	for _, inst := range []Instance{keep, changed, deleted, stopped} {
		r.start(inst)
		r.waitState(inst.ID, process.StateRunning)
	}
	stoppedCID := r.m.Status("stopped").ContainerID
	r.eng.exitCtr(stoppedCID, 0)

	// A new toolchest: a fresh manager sees the same engine.
	m2 := NewManager(r.eng)
	m2.baseURL = r.m.baseURL
	m2.pingInterval = r.m.pingInterval
	changed.Models[0].MaxModelLen = 4096
	creates := r.eng.called("create ")
	if err := m2.Adopt(context.Background(), []Instance{keep, changed, stopped}, r.p, r.gpus); err != nil {
		t.Fatal(err)
	}
	r.m = m2
	if st := r.waitState("keep", process.StateRunning); st.ContainerID == "" {
		t.Errorf("keep %+v", st)
	}
	if r.eng.called("create ") != creates {
		t.Error("adopt created a container")
	}
	for _, name := range []string{"changed", "gone", "stopped"} {
		if r.eng.called("remove "+ContainerName(name)) != 1 {
			t.Errorf("%s not removed: %v", name, r.eng.calls)
		}
	}
	if logs := strings.Join(m2.RecentLogs("changed"), "\n"); !strings.Contains(logs, "config changed") {
		t.Errorf("changed log:\n%s", logs)
	}
	if logs := strings.Join(m2.RecentLogs("stopped"), "\n"); !strings.Contains(logs, "stopped container") {
		t.Errorf("stopped log:\n%s", logs)
	}
}

func TestReloadKeepsAdoption(t *testing.T) {
	r := newRig(t)
	r.ping.Store(true)
	inst := testInstance(0)
	r.start(inst)
	r.waitState("main", process.StateRunning)
	inst.Models = append(inst.Models, ModelEntry{Name: "m2", File: "o--r/m2.rad", TP: 1})
	if err := r.m.Reload(context.Background(), inst, r.p); err != nil {
		t.Fatal(err)
	}
	r.mu.Lock()
	if !slices.Contains(r.paths, "POST /admin/reload Bearer k") {
		t.Errorf("requests %v", r.paths)
	}
	r.mu.Unlock()
	if b, _ := os.ReadFile(ConfigPath(r.p.DataDir, "main")); !strings.Contains(string(b), "m2.rad") {
		t.Errorf("config not written:\n%s", b)
	}
	// The container's label still has the old hash; the served file has
	// the reloaded one, so a restart of toolchest adopts it.
	m2 := NewManager(r.eng)
	m2.baseURL = r.m.baseURL
	m2.pingInterval = r.m.pingInterval
	if err := m2.Adopt(context.Background(), []Instance{inst}, r.p, r.gpus); err != nil {
		t.Fatal(err)
	}
	if r.eng.called("remove ") != 0 {
		t.Errorf("reloaded container removed: %v", r.eng.calls)
	}
}

func TestStopAll(t *testing.T) {
	r := newRig(t)
	r.ping.Store(true)
	a, b := testInstance(0), testInstance(1)
	b.ID = "b"
	b.Models[0].Name = "m-b"
	r.start(a)
	r.start(b)
	r.waitState("main", process.StateRunning)
	r.waitState("b", process.StateRunning)
	if err := r.m.StopAll(context.Background()); err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{"main", "b"} {
		if st := r.m.Status(id); st.State != process.StateStopped {
			t.Errorf("%s %+v", id, st)
		}
	}
	r.eng.mu.Lock()
	n := len(r.eng.ctrs)
	r.eng.mu.Unlock()
	if n != 0 {
		t.Errorf("%d containers left", n)
	}
}
