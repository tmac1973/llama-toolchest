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
	"testing/synctest"
	"time"

	"github.com/tmac1973/llama-toolchest/internal/containerapi"
	"github.com/tmac1973/llama-toolchest/internal/monitor"
	"github.com/tmac1973/llama-toolchest/internal/process"
	"github.com/tmac1973/llama-toolchest/internal/radiance/radiancetest"
	"github.com/tmac1973/llama-toolchest/internal/testutil"
)

// --- helpers ---

type rig struct {
	t    *testing.T
	eng  *radiancetest.FakeEngine
	m    *Manager
	p    Placement
	gpus []monitor.GPUInfo
	up   atomic.Bool // the server answers readyPath
	// reloadWait is how long the server takes to answer a reload.
	reloadWait atomic.Int64
	paths      []string
	mu         sync.Mutex
}

func newRig(t *testing.T) *rig {
	t.Helper()
	data := t.TempDir()
	r := &rig{t: t, eng: radiancetest.NewFakeEngine(data)}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		r.mu.Lock()
		r.paths = append(r.paths, req.Method+" "+req.URL.Path+" "+req.Header.Get("Authorization"))
		r.mu.Unlock()
		// A server with several models refuses a /ping that names none,
		// so the manager must not depend on it.
		if req.URL.Path == "/ping" {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		if req.URL.Path == readyPath && !r.up.Load() {
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		if req.URL.Path == "/admin/reload" {
			select {
			case <-time.After(time.Duration(r.reloadWait.Load())):
			case <-req.Context().Done():
				return
			}
		}
		w.Write([]byte(`{"status":"ok"}`))
	}))
	t.Cleanup(srv.Close)
	r.m = NewManager(r.eng)
	r.m.baseURL = func(Instance, Placement) string { return srv.URL }
	r.m.pollInterval = 10 * time.Millisecond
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
	var st Status
	testutil.EventuallyMsg(r.t, func() bool { st = r.m.Status(id); return st.State == want },
		func() string { return fmt.Sprintf("state %q, want %q", st.State, want) })
	return st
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
			{Type: "volume", Source: "llama-toolchest-data", Target: "/data", HostPath: "/home/tim/.local/share/containers/storage/volumes/llama-toolchest-data/_data"},
			{Type: "bind", Source: "/home/tim/llm", Target: "/data/models", HostPath: "/home/tim/llm"},
		}}
		got, err := PlanMounts(self, podman, "/data", "/data/models", "main")
		if err != nil {
			t.Fatal(err)
		}
		// Podman's API ignores a volume subpath: the config folder is a
		// bind mount of the volume's folder on the host.
		want := MountPlan{
			{Type: "bind", Source: "/home/tim/llm", Target: "/data/models", ReadOnly: true},
			{Type: "bind", Source: "/home/tim/.local/share/containers/storage/volumes/llama-toolchest-data/_data/radiance/main", Target: "/data/radiance/main", ReadOnly: true},
		}
		if !slices.Equal(got, want) {
			t.Errorf("got %+v\nwant %+v", got, want)
		}
	})
	t.Run("podman volume, host folder unknown", func(t *testing.T) {
		self := containerapi.SelfInfo{Mounts: []containerapi.Mount{{Type: "volume", Source: "llama-toolchest-data", Target: "/data"}}}
		if _, err := PlanMounts(self, podman, "/data", "/data/models", "main"); err == nil || !strings.Contains(err.Error(), "host folder") {
			t.Errorf("err = %v", err)
		}
	})
	t.Run("docker default", func(t *testing.T) {
		self := containerapi.SelfInfo{Mounts: []containerapi.Mount{{Type: "volume", Source: "llama-toolchest-data", Target: "/data", HostPath: "/var/lib/docker/volumes/llama-toolchest-data/_data"}}}
		got, err := PlanMounts(self, containerapi.Version{Engine: "docker", Version: "27.3.1", SupportsSubpath: true}, "/data", "/data/models", "main")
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
		if err == nil || !strings.Contains(err.Error(), "Docker 26 or newer, or Podman") || !strings.Contains(err.Error(), "docker 24.0.7") {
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
	if r.eng.Called("network "+NetworkName) != 1 || r.eng.Called("connect "+NetworkName+" llama-toolchest") != 1 {
		t.Errorf("calls %v", r.eng.Calls)
	}
}

func TestBuildSpec(t *testing.T) {
	r := newRig(t)
	inst := testInstance(1, 0)
	inst.Models[0].TP = 2

	r.eng.Rootless = true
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
	if _, ok := spec.Labels[LabelEnv]; ok {
		t.Errorf("env label with no extra env: %v", spec.Labels)
	}
	if spec.Name != "llama-toolchest-radiance-main" || spec.NetworkMode != NetworkName || !spec.Init || !spec.MemlockUnlimited || spec.StopTimeout != 60 {
		t.Errorf("spec %+v", spec)
	}
	if !slices.Equal(spec.Cmd, []string{"--config", filepath.Join(r.p.DataDir, "radiance/main/radiance.yaml")}) {
		t.Errorf("cmd %v", spec.Cmd)
	}
	// Podman opens the profile as a file on its host: the data volume's
	// folder there.
	if !slices.Equal(spec.SecurityOpt, []string{"seccomp=/host/volumes/llama-toolchest-data/_data/radiance/seccomp-radiance.json"}) {
		t.Errorf("podman security opts %v", spec.SecurityOpt)
	}
	if b, err := os.ReadFile(SeccompPath(r.p.DataDir)); err != nil || !strings.Contains(string(b), `"io_uring_setup"`) {
		t.Errorf("seccomp profile file: %v", err)
	}
	if !strings.Contains(string(config), "host: 0.0.0.0") || !strings.Contains(string(config), "port: 8000") {
		t.Errorf("config:\n%s", config)
	}

	r.eng.Rootless = false
	r.eng.VersionInfo.Engine = "docker"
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
	// Docker takes the profile's JSON text.
	if !strings.HasPrefix(spec.SecurityOpt[0], `seccomp={`) || !strings.Contains(spec.SecurityOpt[0], `"io_uring_setup"`) {
		t.Errorf("docker security opts %.80v", spec.SecurityOpt)
	}

	// Extra variables come first, so toolchest's own win.
	inst.Env = []string{"RADIANCE_DS41_CHAIN=1"}
	spec, _, _ = BuildSpec(inst, p, r.gpus)
	if len(spec.Env) != 3 || spec.Env[0] != "RADIANCE_DS41_CHAIN=1" || !strings.HasPrefix(spec.Env[1], "RADIANCE_API_KEY=") {
		t.Errorf("env with extra %v", spec.Env)
	}
	if spec.Labels[LabelEnv] != EnvHash(inst.Env) || spec.Labels[LabelEnv] == "" || strings.Contains(spec.Labels[LabelEnv], "CHAIN") {
		t.Errorf("env label %q", spec.Labels[LabelEnv])
	}
	inst.Env = nil

	inst.GPUs = []int{0, 5}
	if _, _, err := BuildSpec(inst, p, r.gpus); err == nil || !strings.Contains(err.Error(), "GPU 5") {
		t.Errorf("missing GPU: %v", err)
	}
}

func TestHostGPUGroups(t *testing.T) {
	file := filepath.Join(t.TempDir(), "group")
	os.WriteFile(file, []byte("root:x:0:\nvideo:x:44:tim\nrender:x:105:\n"), 0o644)
	got := hostGPUGroups("", "39", file)
	if !slices.Equal(got, []string{"105", "39"}) {
		t.Errorf("got %v", got)
	}
	if got := hostGPUGroups("", "", filepath.Join(t.TempDir(), "none")); len(got) != 0 {
		t.Errorf("no file: %v", got)
	}
}

func TestStartRunningAndStop(t *testing.T) {
	r := newRig(t)
	r.up.Store(true)
	inst := testInstance(0)
	cid := r.start(inst)
	st := r.waitState("main", process.StateRunning)
	if st.ContainerID != cid || !st.HealthOK || st.P2P != "" {
		t.Errorf("status %+v", st)
	}
	if b, err := os.ReadFile(ConfigPath(r.p.DataDir, "main")); err != nil || !strings.Contains(string(b), "o--r/m.rad") {
		t.Errorf("config %s %v", b, err)
	}
	if r.eng.Called("connect "+NetworkName+" llama-toolchest") != 1 {
		t.Errorf("not connected: %v", r.eng.Calls)
	}
	r.mu.Lock()
	if !slices.Contains(r.paths, "GET /v1/models Bearer k") {
		t.Errorf("requests %v", r.paths)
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
	if r.eng.Called("remove llama-toolchest-radiance-main") != 1 {
		t.Errorf("calls %v", r.eng.Calls)
	}
	time.Sleep(30 * time.Millisecond) // the wait goroutine must not mark it failed
	if st := r.m.Status("main"); st.State != process.StateStopped {
		t.Errorf("later %+v", st)
	}
}

func TestStartPullsImage(t *testing.T) {
	r := newRig(t)
	r.up.Store(true)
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

// holdCalls makes the engine's next call that starts with prefix wait: for
// its context when byCtx (as a pull does), else for release only (as an
// engine that is busy with it). held closes when the call has begun.
func (r *rig) holdCalls(prefix string, byCtx bool) (held chan struct{}, release func()) {
	held, free := make(chan struct{}), make(chan struct{})
	var once, onceFree sync.Once
	r.eng.OnCall = func(ctx context.Context, call string) error {
		first := false
		if strings.HasPrefix(call, prefix) {
			once.Do(func() { first = true })
		}
		if !first {
			return nil
		}
		close(held)
		var done <-chan struct{}
		if byCtx {
			done = ctx.Done()
		}
		select {
		case <-free:
			return nil
		case <-done:
			return ctx.Err()
		}
	}
	return held, func() { onceFree.Do(func() { close(free) }) }
}

// wantStopped checks that nothing is left of a stopped start: the state
// is stopped without an error, and the engine has no container. It looks
// twice, since a start that went on would show a moment later.
func (r *rig) wantStopped(id string) {
	r.t.Helper()
	for range 2 {
		if st := r.m.Status(id); st.State != process.StateStopped || st.Error != "" {
			r.t.Errorf("after the stop: %+v", st)
		}
		if n := r.eng.Containers(); n != 0 {
			r.t.Errorf("%d containers left: %v", n, r.eng.Calls)
		}
		time.Sleep(30 * time.Millisecond)
	}
}

// A stop while the start is still at work cancels it, whatever engine
// call it is in, and a start right after it works.
func TestStopDuringStart(t *testing.T) {
	for _, tc := range []struct {
		name, call string
		byCtx      bool
		started    int
	}{
		{"pull", "pull ", true, 0},
		// The engine finishes a create, so the stop waits for it and the
		// container is removed.
		{"create", "create ", false, 0},
		{"start", "start ", true, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := newRig(t)
			r.up.Store(true)
			inst := testInstance(0)
			inst.Image = "radiance:2"
			held, release := r.holdCalls(tc.call, tc.byCtx)
			defer release()
			if err := r.m.StartAsync(inst, r.p, r.gpus); err != nil {
				t.Fatal(err)
			}
			<-held
			stopped := make(chan error, 1)
			go func() { stopped <- r.m.Stop("main") }()
			if !tc.byCtx {
				// Until the engine is done, the instance still counts as
				// active and a new start is refused.
				select {
				case err := <-stopped:
					t.Fatalf("stop returned (%v) during the %s", err, tc.name)
				case <-time.After(30 * time.Millisecond):
				}
				if err := r.m.StartAsync(inst, r.p, r.gpus); err == nil {
					t.Error("start allowed while the old one ends")
				}
				release()
			}
			select {
			case err := <-stopped:
				if err != nil {
					t.Errorf("stop: %v", err)
				}
			case <-time.After(5 * time.Second):
				t.Fatal("stop did not return")
			}
			release() // a call the stop did not cancel goes on now
			r.wantStopped("main")
			if n := r.eng.Called("start "); n != tc.started {
				t.Errorf("%d container starts, want %d: %v", n, tc.started, r.eng.Calls)
			}

			cid := r.start(inst)
			st := r.waitState("main", process.StateRunning)
			if st.ContainerID != cid || r.eng.Containers() != 1 {
				t.Errorf("new start: %+v, %d containers", st, r.eng.Containers())
			}
		})
	}
}

// Start, unlike StartAsync, tells its caller that a stop ended it.
func TestStopDuringStartReturnsError(t *testing.T) {
	r := newRig(t)
	inst := testInstance(0)
	inst.Image = "radiance:2"
	held, release := r.holdCalls("pull ", true)
	defer release()
	started := make(chan error, 1)
	go func() { started <- r.m.Start(context.Background(), inst, r.p, r.gpus) }()
	<-held
	if err := r.m.Stop("main"); err != nil {
		t.Fatal(err)
	}
	if err := <-started; err == nil || !strings.Contains(err.Error(), "was stopped while it started") {
		t.Errorf("start: %v", err)
	}
	r.wantStopped("main")
}

// A caller that gives up during a start (a cancelled benchmark) fails it,
// and leaves no container.
func TestStartCallerGivesUp(t *testing.T) {
	r := newRig(t)
	held, release := r.holdCalls("create ", false)
	defer release()
	ctx, cancel := context.WithCancel(context.Background())
	started := make(chan error, 1)
	go func() { started <- r.m.Start(ctx, testInstance(0), r.p, r.gpus) }()
	<-held
	cancel()
	release()
	if err := <-started; !errors.Is(err, context.Canceled) {
		t.Errorf("start: %v", err)
	}
	if st := r.m.Status("main"); st.State != process.StateFailed || r.eng.Containers() != 0 {
		t.Errorf("%+v, %d containers", st, r.eng.Containers())
	}
}

// Restarting an instance whose start still pulls replaces that start: one
// container runs, on the new image.
func TestRestartDuringPull(t *testing.T) {
	for name, restart := range map[string]func(*rig, Instance) error{
		"Restart": func(r *rig, inst Instance) error {
			return r.m.Restart(context.Background(), inst, r.p, r.gpus)
		},
		"RestartAsync": func(r *rig, inst Instance) error { return r.m.RestartAsync(inst, r.p, r.gpus) },
		"ChangeImage": func(r *rig, inst Instance) error {
			return r.m.ChangeImage(context.Background(), inst, inst.Image, r.p, r.gpus)
		},
	} {
		t.Run(name, func(t *testing.T) {
			r := newRig(t)
			r.up.Store(true)
			inst := testInstance(0)
			inst.Image = "radiance:2"
			held, release := r.holdCalls("pull radiance:2", true)
			defer release()
			if err := r.m.StartAsync(inst, r.p, r.gpus); err != nil {
				t.Fatal(err)
			}
			<-held
			inst.Image = "radiance:3"
			if err := restart(r, inst); err != nil {
				t.Fatal(err)
			}
			st := r.waitState("main", process.StateRunning)
			release()
			time.Sleep(30 * time.Millisecond) // the old start must not come back
			if n := r.eng.Containers(); n != 1 || r.eng.Image(st.ContainerID) != "radiance:3" {
				t.Errorf("%d containers, image %q: %v", n, r.eng.Image(st.ContainerID), r.eng.Calls)
			}
			if now := r.m.Status("main"); now.State != process.StateRunning || now.ContainerID != st.ContainerID {
				t.Errorf("later %+v, was %+v", now, st)
			}
		})
	}
}

func TestStopAllDuringPull(t *testing.T) {
	r := newRig(t)
	r.up.Store(true)
	r.start(testInstance(0))
	r.waitState("main", process.StateRunning)
	held, release := r.holdCalls("pull ", true)
	defer release()
	b := testInstance(1)
	b.ID, b.Image = "b", "radiance:2"
	if err := r.m.StartAsync(b, r.p, r.gpus); err != nil {
		t.Fatal(err)
	}
	<-held
	if err := r.m.StopAll(context.Background()); err != nil {
		t.Fatal(err)
	}
	release()
	r.wantStopped("main")
	r.wantStopped("b")
}

// Two stops of one run, as from the Stop button and the converter, both
// succeed: the container the first one is about to stop may be gone.
func TestStopTwiceAtOnce(t *testing.T) {
	r := newRig(t)
	r.up.Store(true)
	r.start(testInstance(0))
	r.waitState("main", process.StateRunning)
	held, release := r.holdCalls("stop ", false)
	defer release()
	first := make(chan error, 1)
	go func() { first <- r.m.Stop("main") }()
	<-held
	if err := r.m.Stop("main"); err != nil {
		t.Errorf("second stop: %v", err)
	}
	release()
	if err := <-first; err != nil {
		t.Errorf("first stop: %v", err)
	}
	r.wantStopped("main")
}

// An engine that hangs in the start does not hang the stop for good: the
// stop gives up with an error, and the container goes when the engine
// answers.
func TestStopGivesUpOnHungStart(t *testing.T) {
	r := newRig(t)
	synctest.Test(t, func(t *testing.T) {
		held, release := r.holdCalls("create ", false)
		if err := r.m.StartAsync(testInstance(0), r.p, r.gpus); err != nil {
			t.Fatal(err)
		}
		<-held
		before := time.Now()
		if err := r.m.Stop("main"); err == nil || !strings.Contains(err.Error(), "did not end the start") {
			t.Errorf("stop: %v", err)
		}
		if waited := time.Since(before); waited != launchEndTimeout {
			t.Errorf("stop took %s, want %s", waited, launchEndTimeout)
		}
		if st := r.m.Status("main"); st.State != process.StateStopped || st.Error == "" {
			t.Errorf("status %+v", st)
		}
		release()
		synctest.Wait()
		if n := r.eng.Containers(); n != 0 || r.eng.Called("start ") != 0 {
			t.Errorf("%d containers left: %v", n, r.eng.Calls)
		}
		if st := r.m.Status("main"); st.State != process.StateStopped {
			t.Errorf("later %+v", st)
		}
	})
}

func TestUnaskedExitFails(t *testing.T) {
	r := newRig(t)
	r.up.Store(true)
	cid := r.start(testInstance(0))
	r.waitState("main", process.StateRunning)
	r.eng.Emit(cid, "loading model")
	r.eng.Emit(cid, "HIP error: out of memory")
	r.eng.ExitCtr(cid, 134)
	st := r.waitState("main", process.StateFailed)
	if !strings.Contains(st.Error, "code 134") || !strings.Contains(st.Error, "HIP error: out of memory") {
		t.Errorf("error %q", st.Error)
	}
}

// Radiance logs its hardware report after the error that ends a start, and
// that report is longer than the lines a failure message ends with.
func TestFailedStartShowsTheErrors(t *testing.T) {
	const cause = "no architecture plugin claims 'mistrallarge5' at quantisation 'ktq'"
	fail := func(t *testing.T, lines ...string) string {
		t.Helper()
		r := newRig(t) // the server does not answer: the instance stays starting
		cid := r.start(testInstance(0))
		for _, l := range lines {
			r.eng.Emit(cid, l)
		}
		r.eng.ExitCtr(cid, 1)
		return r.waitState("main", process.StateFailed).Error
	}
	var report []string
	for i := range 40 {
		report = append(report, fmt.Sprintf("  report line %d", i))
	}

	got := fail(t, slices.Concat([]string{"I loading", "E " + cause}, report)...)
	want := "Radiance exited with code 1:\n" + cause + "\n" + strings.Join(report[len(report)-tailLines:], "\n")
	if got != want {
		t.Errorf("an early error: got\n%s\nwant\n%s", got, want)
	}

	// A line that names its model, and lines that only look like errors.
	got = fail(t, slices.Concat([]string{"E[inkling] cannot load", "Error: x", "EXL3 y", "W z"}, report)...)
	if !strings.HasPrefix(got, "Radiance exited with code 1:\n[inkling] cannot load\n  report line 20\n") {
		t.Errorf("an error of one model:\n%s", got)
	}

	// An error among the last lines shows once.
	if got = fail(t, "I loading", "E "+cause); got != "Radiance exited with code 1:\n"+cause+"\nI loading" {
		t.Errorf("a late error:\n%s", got)
	}

	// What did not fit in the GPUs is not an error line, and the error that
	// ends the start does not say it.
	const short = "all_vram needs 21.78 GiB of weights against a weights pool of 19.23 GiB: 2.55 GiB short"
	got = fail(t, slices.Concat([]string{
		"  encoder tower            -      3.11 GiB   (--vision-tower-placement ram)",
		"",
		"  DID NOT FIT",
		"    " + short,
		"I STARTUP REPORT -- radiance 2.14.0 -- STARTUP STOPPED; this is what it had resolved when it did",
		"    not in the list",
		"E startup stopped: out of memory (the reason is said above the startup report)",
	}, report)...)
	want = "Radiance exited with code 1:\n" + short +
		"\nstartup stopped: out of memory (the reason is said above the startup report)\n  report line 20\n"
	if !strings.HasPrefix(got, want) {
		t.Errorf("a model that does not fit: got\n%s\nwant the start\n%s", got, want)
	}

	// What comes after the list is not in it.
	for _, end := range []string{"  next part", "", "      "} {
		got = fail(t, slices.Concat([]string{"  DID NOT FIT", "    a", "    b", end, "    c"}, report)...)
		if want = "Radiance exited with code 1:\na\nb\n  report line 20\n"; !strings.HasPrefix(got, want) {
			t.Errorf("a list that ends with %q: got\n%s\nwant the start\n%s", end, got, want)
		}
	}

	var many []string
	for i := range 30 {
		many = append(many, fmt.Sprintf("E error %d", i))
	}
	got = fail(t, slices.Concat(many, report)...)
	if !strings.HasPrefix(got, "Radiance exited with code 1:\nerror 0\n") ||
		!strings.Contains(got, "\nerror 7\n… and 22 more. The log has all errors.\n  report line 20\n") {
		t.Errorf("30 errors:\n%s", got)
	}
}

// An error that did not end the start does not explain a crash after it.
func TestCrashAfterTheStartLeavesOutItsErrors(t *testing.T) {
	r := newRig(t)
	cid := r.start(testInstance(0))
	r.eng.Emit(cid, "E tune cache is not readable")
	testutil.Eventually(t, func() bool { return slices.Contains(r.m.RecentLogs("main"), "E tune cache is not readable") }, "the line did not arrive")
	r.up.Store(true)
	r.waitState("main", process.StateRunning)
	for i := range tailLines {
		r.eng.Emit(cid, fmt.Sprintf("I step %d", i))
	}
	r.eng.ExitCtr(cid, 139)
	if st := r.waitState("main", process.StateFailed); strings.Contains(st.Error, "tune cache") || !strings.Contains(st.Error, "I step 19") {
		t.Errorf("error:\n%s", st.Error)
	}
}

func TestDiscard(t *testing.T) {
	r := newRig(t)
	if err := r.m.Discard("main"); err != nil {
		t.Errorf("an instance that never ran: %v", err)
	}
	r.up.Store(true)
	cid := r.start(testInstance(0))
	r.waitState("main", process.StateRunning)
	if err := r.m.Discard("main"); err == nil || !r.m.IsActive("main") {
		t.Errorf("a running instance was discarded (%v)", err)
	}
	if _, err := r.eng.Inspect(context.Background(), cid); err != nil {
		t.Fatalf("its container is gone: %v", err)
	}

	r.eng.ExitCtr(cid, 1)
	r.waitState("main", process.StateFailed)
	if err := r.m.Discard("main"); err != nil {
		t.Fatal(err)
	}
	if _, err := r.eng.Inspect(context.Background(), cid); !containerapi.IsNotFound(err) {
		t.Errorf("the failed container is still there (%v)", err)
	}
	if st := r.m.Status("main"); st.State != process.StateStopped || st.Error != "" || len(r.m.RecentLogs("main")) != 0 {
		t.Errorf("status %+v, log %q", st, r.m.RecentLogs("main"))
	}
	// The name is free for a new instance.
	r.start(testInstance(0))
	r.waitState("main", process.StateRunning)
}

func TestP2P(t *testing.T) {
	t.Run("line", func(t *testing.T) {
		r := newRig(t)
		cid := r.start(testInstance(0, 1))
		line := "  cards 0,1 reach each other's memory directly (xGMI)  "
		r.eng.Emit(cid, line)
		testutil.Eventually(t, func() bool { return slices.Contains(r.m.RecentLogs("main"), line) },
			"the P2P line never reached the instance log")
		r.up.Store(true)
		st := r.waitState("main", process.StateRunning)
		if st.P2P != "cards 0,1 reach each other's memory directly (xGMI)" {
			t.Errorf("P2P %q", st.P2P)
		}
	})
	// Radiance says nothing about P2P until it loads a model: a running
	// server without the line is not yet known to lack it.
	t.Run("not yet", func(t *testing.T) {
		r := newRig(t)
		r.up.Store(true)
		r.start(testInstance(0, 1))
		if st := r.waitState("main", process.StateRunning); st.P2P != "" {
			t.Errorf("P2P %q", st.P2P)
		}
	})
	t.Run("none", func(t *testing.T) {
		r := newRig(t)
		r.up.Store(true)
		cid := r.start(testInstance(0, 1))
		r.waitState("main", process.StateRunning)
		r.eng.Emit(cid, "W[qwen4] device: no peer-to-peer access between cards 0,1. The collectives exchange through host memory")
		testutil.Eventually(t, func() bool { return r.m.Status("main").P2P == NoP2P },
			"the no-P2P line did not set NoP2P")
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
	testutil.EventuallyMsg(t, func() bool {
		return r.eng.Called("remove llama-toolchest-radiance-main") > 0
	}, func() string { return fmt.Sprintf("container not removed: %v", r.eng.Calls) })
}

func TestCheck(t *testing.T) {
	r := newRig(t)
	inst := testInstance(0)
	if err := r.m.Check(context.Background(), inst, r.p); err != nil {
		t.Fatal(err)
	}
	r.eng.CheckExit = 1
	r.eng.CheckLogs = []string{"reading config", "radiance.check.yaml:12: unknown key 'bogus'"}
	err := r.m.Check(context.Background(), inst, r.p)
	if err == nil || !strings.Contains(err.Error(), "unknown key 'bogus'") || !strings.Contains(err.Error(), "exit code 1") {
		t.Errorf("err = %v", err)
	}
	if _, err := os.Stat(filepath.Join(ConfigDir(r.p.DataDir, "main"), "radiance.check.yaml")); !os.IsNotExist(err) {
		t.Errorf("check file left: %v", err)
	}
	left := r.eng.Containers()
	if left != 0 {
		t.Errorf("%d check containers left", left)
	}
}

// A key that the instance's image does not have, such as a newer
// release's key from a model card: the error says which image and what to
// do. Other refusals stay as Radiance wrote them.
func TestCheckUnknownKeyHint(t *testing.T) {
	r := newRig(t)
	inst := testInstance(0)
	r.eng.CheckExit = 2
	for line, hint := range map[string]bool{
		"E radiance.check.yaml:9: models.m.preload is not a key":                                      true,
		"E radiance.check.yaml:9: models.m.prefill-staging is not a key (did you mean prefill-span?)": true,
		"E radiance.check.yaml:5: plugin-options is not a top-level key":                              true,
		"E radiance.check.yaml:5: memory.host-floor-mib is not a memory key":                          true,
		"E --lora wants NAME=PATH, got '/models/a.safetensors'":                                       false,
		"E --prefill-room-gate was removed: the scheduler now serves the tuned defaults":              false,
		"E radiance.check.yaml:9: models.m.preload takes auto, true or false, not 'sometimes'":        false,
	} {
		r.eng.CheckLogs = []string{line}
		err := r.m.Check(context.Background(), inst, r.p)
		if err == nil || !strings.Contains(err.Error(), line) {
			t.Fatalf("%s: err = %v", line, err)
		}
		if got := strings.Contains(err.Error(), "The image "+inst.Image+" does not have this key."); got != hint {
			t.Errorf("hint %v, want %v, in %q", got, hint, err)
		}
	}
}

// The engine finishes a create whose client went away, so a check that is
// cancelled then still removes its container.
func TestCheckCancelledDuringTheCreate(t *testing.T) {
	r := newRig(t)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	r.eng.OnCall = func(_ context.Context, call string) error {
		if strings.HasPrefix(call, "create ") {
			cancel()
		}
		return nil
	}
	if err := r.m.Check(ctx, testInstance(0), r.p); !errors.Is(err, context.Canceled) {
		t.Errorf("err = %v", err)
	}
	if n := r.eng.Containers(); n != 0 {
		t.Errorf("%d check containers left", n)
	}
}

// A check container must not have the name of another instance's container:
// Check removes a container of that name first.
func TestCheckLeavesOtherInstances(t *testing.T) {
	r := newRig(t)
	r.up.Store(true)
	others := []string{"main-check", "check-main", "check-radiance-main"}
	for _, id := range others {
		inst := testInstance(0)
		inst.ID = id
		r.start(inst)
		r.waitState(id, process.StateRunning)
	}
	if err := r.m.Check(context.Background(), testInstance(0), r.p); err != nil {
		t.Errorf("check of main: %v", err)
	}
	for _, id := range others {
		if n := r.eng.Called("remove " + ContainerName(id)); n != 0 {
			t.Errorf("the check of main removed the container of %s", id)
		}
		info, err := r.eng.Inspect(context.Background(), ContainerName(id))
		if err != nil || !info.Running {
			t.Errorf("container of %s: running %v, err %v", id, info.Running, err)
		}
	}
}

func TestChangeImagePullFails(t *testing.T) {
	r := newRig(t)
	r.up.Store(true)
	inst := testInstance(0)
	cid := r.start(inst)
	r.waitState("main", process.StateRunning)
	r.eng.PullErr = errors.New("manifest unknown")
	if err := r.m.ChangeImage(context.Background(), inst, "radiance:9", r.p, r.gpus); err == nil {
		t.Fatal("no error")
	}
	if st := r.m.Status("main"); st.State != process.StateRunning || st.ContainerID != cid {
		t.Errorf("status %+v", st)
	}
	if r.eng.Called("stop ") != 0 {
		t.Errorf("container touched: %v", r.eng.Calls)
	}

	r.eng.PullErr = nil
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
	r.up.Store(true)
	keep, changed, deleted, stopped := testInstance(0), testInstance(1), testInstance(0), testInstance(1)
	keep.ID, changed.ID, deleted.ID, stopped.ID = "keep", "changed", "gone", "stopped"
	for _, inst := range []Instance{keep, changed, deleted, stopped} {
		r.start(inst)
		r.waitState(inst.ID, process.StateRunning)
	}
	stoppedCID := r.m.Status("stopped").ContainerID
	r.eng.ExitCtr(stoppedCID, 0)

	// A new toolchest: a fresh manager sees the same engine.
	m2 := NewManager(r.eng)
	m2.baseURL = r.m.baseURL
	m2.pollInterval = r.m.pollInterval
	changed.Models[0].MaxModelLen = 4096
	creates := r.eng.Called("create ")
	if err := m2.Adopt(context.Background(), []Instance{keep, changed, stopped}, r.p, r.gpus); err != nil {
		t.Fatal(err)
	}
	r.m = m2
	if st := r.waitState("keep", process.StateRunning); st.ContainerID == "" {
		t.Errorf("keep %+v", st)
	}
	if r.eng.Called("create ") != creates {
		t.Error("adopt created a container")
	}
	for _, name := range []string{"changed", "gone", "stopped"} {
		if r.eng.Called("remove "+ContainerName(name)) != 1 {
			t.Errorf("%s not removed: %v", name, r.eng.Calls)
		}
	}
	if logs := strings.Join(m2.RecentLogs("changed"), "\n"); !strings.Contains(logs, "config changed") {
		t.Errorf("changed log:\n%s", logs)
	}
	if logs := strings.Join(m2.RecentLogs("stopped"), "\n"); !strings.Contains(logs, "stopped container") {
		t.Errorf("stopped log:\n%s", logs)
	}
}

// A build is run, checked and found again by its digest, and the tag on the
// disk is not used.
func TestRunByDigest(t *testing.T) {
	r := newRig(t)
	r.up.Store(true)
	inst := testInstance(0)
	inst.Image, inst.ImageDigest = "x/radiance-lab:latest", "sha256:"+strings.Repeat("a", 64)
	ref := "docker.io/x/radiance-lab@" + inst.ImageDigest
	r.eng.Images[inst.Image] = true
	if err := r.m.Check(context.Background(), inst, r.p); err != nil {
		t.Fatal(err)
	}
	r.start(inst)
	r.waitState("main", process.StateRunning)
	if r.eng.Called("pull "+ref) != 1 || r.eng.Called("pull ") != 1 {
		t.Errorf("pulls: %v", r.eng.Calls)
	}
	spec, _, err := BuildSpec(inst, r.p, r.gpus)
	if err != nil || spec.Image != ref || spec.Labels[LabelImage] != ref {
		t.Errorf("spec: image %s, labels %v, %v", spec.Image, spec.Labels, err)
	}

	m2 := NewManager(r.eng)
	m2.baseURL, m2.pollInterval = r.m.baseURL, r.m.pollInterval
	if err := m2.Adopt(context.Background(), []Instance{inst}, r.p, r.gpus); err != nil || r.eng.Called("remove "+ContainerName("main")) != 0 {
		t.Errorf("not adopted: %v, %v", err, r.eng.Calls)
	}
	inst.ImageDigest = "sha256:" + strings.Repeat("b", 64)
	m2 = NewManager(r.eng)
	m2.baseURL, m2.pollInterval = r.m.baseURL, r.m.pollInterval
	if err := m2.Adopt(context.Background(), []Instance{inst}, r.p, r.gpus); err != nil || r.eng.Called("remove "+ContainerName("main")) != 1 {
		t.Errorf("another build adopted: %v, %v", err, r.eng.Calls)
	}
}

func TestReloadKeepsAdoption(t *testing.T) {
	r := newRig(t)
	r.up.Store(true)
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
	m2.pollInterval = r.m.pollInterval
	if err := m2.Adopt(context.Background(), []Instance{inst}, r.p, r.gpus); err != nil {
		t.Fatal(err)
	}
	if r.eng.Called("remove ") != 0 {
		t.Errorf("reloaded container removed: %v", r.eng.Calls)
	}
}

// Radiance answers a reload when the changed models are unloaded, which
// takes longer than the short client timeout for a large model.
func TestReloadWaitsForSlowServer(t *testing.T) {
	r := newRig(t)
	r.up.Store(true)
	inst := testInstance(0)
	r.start(inst)
	r.waitState("main", process.StateRunning)
	r.m.http.Timeout = 100 * time.Millisecond
	r.reloadWait.Store(int64(400 * time.Millisecond))
	inst.Models[0].MaxModelLen = 4096
	if err := r.m.Reload(context.Background(), inst, r.p); err != nil {
		t.Fatal(err)
	}
	config, err := r.p.Config(inst)
	if err != nil {
		t.Fatal(err)
	}
	if got := readServed(r.p.DataDir, "main"); got != ConfigHash(config) {
		t.Errorf("served hash %q is not the reloaded config's", got)
	}
}

// A server that never answers a reload fails it after reloadTimeout.
func TestReloadGivesUp(t *testing.T) {
	r := newRig(t)
	r.up.Store(true)
	inst := testInstance(0)
	r.start(inst)
	r.waitState("main", process.StateRunning)
	r.m.reloadTimeout = 50 * time.Millisecond
	r.reloadWait.Store(int64(time.Minute))
	if err := r.m.Reload(context.Background(), inst, r.p); !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("got %v, want a deadline error", err)
	}
}

// After a reload the log is read with the reloaded config: a model the
// reload added gets its fit, for the instance as reloaded.
func TestReloadReadsLogWithNewConfig(t *testing.T) {
	r := newRig(t)
	r.up.Store(true)
	type got struct {
		inst Instance
		fit  Fit
	}
	fits := make(chan got, 4)
	r.m.SetFitHook(func(inst Instance, fit Fit) { fits <- got{inst, fit} })
	inst := testInstance(0)
	cid := r.start(inst)
	r.waitState("main", process.StateRunning)
	inst.Models = append(inst.Models, ModelEntry{Name: "m2", File: "o--r/m2.rad", TP: 1, MaxModelLen: 8192})
	if err := r.m.Reload(context.Background(), inst, r.p); err != nil {
		t.Fatal(err)
	}
	r.eng.Emit(cid, "W[m2] kv group 'attn' holds 4096 tokens but the context limit is 8192")
	select {
	case g := <-fits:
		if g.fit.Model != "m2" || g.fit.Tokens != 4096 || len(g.inst.Models) != 2 {
			t.Errorf("got %+v", g)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("no fit for the reloaded model")
	}
}

func TestStopAll(t *testing.T) {
	r := newRig(t)
	r.up.Store(true)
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
	n := r.eng.Containers()
	if n != 0 {
		t.Errorf("%d containers left", n)
	}
}

// The status shows the P2P line without Radiance's log prefix.
func TestP2PText(t *testing.T) {
	for in, want := range map[string]string{
		"I[inkling-tp2] device: the 2 cards reach each other's memory directly (peer to peer)": "the 2 cards reach each other's memory directly (peer to peer)",
		"I device: cards 0,1 reach each other's memory directly (xGMI)":                        "cards 0,1 reach each other's memory directly (xGMI)",
		"  cards 0,1 reach each other's memory directly (xGMI)  ":                              "cards 0,1 reach each other's memory directly (xGMI)",
	} {
		if got := p2pText(in); got != want {
			t.Errorf("p2pText(%q) = %q, want %q", in, got, want)
		}
	}
}

// A host install's containers run on the host network, listen on
// 127.0.0.1 at the instance's port, and bind-mount the config and models
// folders at their own paths; a symlinked models folder is mounted from
// its target. SELinux labels go off when SELinux enforces.
func TestHostPlacementSpec(t *testing.T) {
	root := t.TempDir()
	real := filepath.Join(root, "disk", "models")
	if err := os.MkdirAll(real, 0o755); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(root, "models")
	if err := os.Symlink(real, link); err != nil {
		t.Fatal(err)
	}
	data := filepath.Join(root, "data")
	eng := radiancetest.NewFakeEngine(data)
	eng.SelfOK = false
	p, err := NewHostPlacement(context.Background(), eng, data, link)
	if err != nil {
		t.Fatal(err)
	}
	p.LabelDisable = true
	inst := testInstance(0)
	inst.Port = 8095
	if p.BaseURL(inst) != "http://127.0.0.1:8095" {
		t.Errorf("base URL %s", p.BaseURL(inst))
	}
	spec, config, err := BuildSpec(inst, p, []monitor.GPUInfo{{Index: 0, UniqueID: "00000000000000aa"}})
	if err != nil {
		t.Fatal(err)
	}
	if spec.NetworkMode != "host" {
		t.Errorf("network %q", spec.NetworkMode)
	}
	want := []containerapi.Mount{
		{Type: "bind", Source: real, Target: link, ReadOnly: true},
		{Type: "bind", Source: ConfigDir(data, "main"), Target: ConfigDir(data, "main"), ReadOnly: true},
	}
	if !slices.Equal(spec.Mounts, want) {
		t.Errorf("mounts %+v\nwant %+v", spec.Mounts, want)
	}
	if !slices.Contains(spec.SecurityOpt, "label=disable") {
		t.Errorf("security %v", spec.SecurityOpt)
	}
	for _, line := range []string{"host: 127.0.0.1", "port: 8095", "model: " + link + "/rad/o--r/m.rad"} {
		if !strings.Contains(string(config), line) {
			t.Errorf("config has no %q:\n%s", line, config)
		}
	}

	// Without SELinux enforcing, labels stay on unless the instance asks
	// for io_uring.
	p.LabelDisable = false
	spec, _, _ = BuildSpec(inst, p, []monitor.GPUInfo{{Index: 0, UniqueID: "00000000000000aa"}})
	if slices.Contains(spec.SecurityOpt, "label=disable") {
		t.Errorf("security %v", spec.SecurityOpt)
	}
}

func TestSELinuxEnforcing(t *testing.T) {
	dir := t.TempDir()
	for content, want := range map[string]bool{"1\n": true, "0\n": false} {
		f := filepath.Join(dir, "enforce")
		os.WriteFile(f, []byte(content), 0o644)
		if got := selinuxEnforcing(f); got != want {
			t.Errorf("%q: %v", content, got)
		}
	}
	if selinuxEnforcing(filepath.Join(dir, "missing")) {
		t.Error("no SELinux: enforcing")
	}
}

func TestAdoptMismatchEnv(t *testing.T) {
	r := newRig(t)
	inst := testInstance(0)
	inst.Env = []string{"RADIANCE_DS41_CHAIN=1"}
	spec, _, err := BuildSpec(inst, r.p, r.gpus)
	if err != nil {
		t.Fatal(err)
	}
	if why := r.m.adoptMismatch(inst, spec.Labels, r.p, r.gpus); why != "" {
		t.Errorf("same env: %q", why)
	}
	for _, env := range [][]string{nil, {"RADIANCE_DS41_CHAIN=0"}} {
		other := inst
		other.Env = env
		if why := r.m.adoptMismatch(other, spec.Labels, r.p, r.gpus); why != "environment changed" {
			t.Errorf("env %q: %q", env, why)
		}
	}
	// A container from before extra variables has no env label, and an
	// instance with none still matches it.
	inst.Env = nil
	spec, _, _ = BuildSpec(inst, r.p, r.gpus)
	if why := r.m.adoptMismatch(inst, spec.Labels, r.p, r.gpus); why != "" {
		t.Errorf("no env: %q", why)
	}
}
