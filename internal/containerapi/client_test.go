package containerapi

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"maps"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/tmac1973/llama-toolchest/internal/config"
	"github.com/tmac1973/llama-toolchest/internal/coredump"
)

// fakeEngine is a Docker Engine API on a unix socket. Each test adds the
// routes it needs; every request is recorded.
type fakeEngine struct {
	socket string
	mux    *http.ServeMux
	mu     sync.Mutex
	got    []fakeRequest
	// version is the body of GET /version.
	version string
}

type fakeRequest struct {
	Method, Path, Query string
	Body                map[string]any
}

// newFakeEngine serves /_ping and /version (API 1.44, Podman 6.2) plus
// the routes the test adds to its mux.
func newFakeEngine(t *testing.T) *fakeEngine {
	t.Helper()
	// Unix socket paths are short (108 bytes); t.TempDir can be longer.
	dir, err := os.MkdirTemp("", "ce")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	f := &fakeEngine{socket: filepath.Join(dir, "e.sock"), mux: http.NewServeMux(),
		version: `{"Version":"6.2.0","ApiVersion":"1.44","Components":[{"Name":"Podman Engine","Version":"6.2.0"}]}`}
	f.mux.HandleFunc("GET /_ping", func(w http.ResponseWriter, r *http.Request) { io.WriteString(w, "OK") })
	f.mux.HandleFunc("GET /version", func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		v := f.version
		f.mu.Unlock()
		io.WriteString(w, v)
	})
	l, err := net.Listen("unix", f.socket)
	if err != nil {
		t.Fatal(err)
	}
	srv := &httptest.Server{Listener: l, Config: &http.Server{Handler: http.HandlerFunc(f.serve)}}
	srv.Start()
	t.Cleanup(srv.Close)
	return f
}

func (f *fakeEngine) serve(w http.ResponseWriter, r *http.Request) {
	var body map[string]any
	raw, _ := io.ReadAll(r.Body)
	json.Unmarshal(raw, &body)
	f.mu.Lock()
	f.got = append(f.got, fakeRequest{Method: r.Method, Path: r.URL.Path, Query: r.URL.RawQuery, Body: body})
	f.mu.Unlock()
	f.mux.ServeHTTP(w, r)
}

func (f *fakeEngine) requests() []fakeRequest {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Clone(f.got)
}

func (f *fakeEngine) last(path string) fakeRequest {
	for _, r := range slices.Backward(f.requests()) {
		if r.Path == path {
			return r
		}
	}
	return fakeRequest{}
}

func TestDiscover(t *testing.T) {
	f := newFakeEngine(t)
	missing := filepath.Join(t.TempDir(), "nope.sock")
	notSocket := filepath.Join(t.TempDir(), "file")
	os.WriteFile(notSocket, nil, 0o600)

	c, err := discover(context.Background(), []string{missing, notSocket, f.socket})
	if err != nil || c.Socket() != f.socket {
		t.Fatalf("discover = %v, %v; want the fake's socket", c, err)
	}
	_, err = discover(context.Background(), []string{missing, notSocket})
	if err == nil || !strings.Contains(err.Error(), missing+": not found") || !strings.Contains(err.Error(), notSocket+": ") {
		t.Errorf("no socket: %v; want each path with its reason", err)
	}

	t.Setenv(EnvSocket, f.socket)
	if got := SocketCandidates(); got[0] != f.socket || got[1] != MountedSocket {
		t.Errorf("candidates = %v; want the env path, then the mounted one", got)
	}
}

// Requests use the engine's own API version, so newer fields (volume
// subpaths, 1.45) are not dropped; an older engine gets the minimum.
func TestAPIVersionPath(t *testing.T) {
	f := newFakeEngine(t)
	f.mux.HandleFunc("GET /v1.44/info", func(w http.ResponseWriter, r *http.Request) {
		io.WriteString(w, `{"SecurityOptions":["name=seccomp,profile=default","name=rootless","name=selinux"]}`)
	})
	c := New(f.socket)
	info, err := c.Info(context.Background())
	if err != nil || !info.Rootless {
		t.Fatalf("Info = %+v, %v; want rootless", info, err)
	}

	if v := versionPathFor(t, `{"ApiVersion":"1.40"}`); v != "v1.41" {
		t.Errorf("API 1.40: path %q, want v1.41", v)
	}
	if v := versionPathFor(t, `{"ApiVersion":"1.47"}`); v != "v1.47" {
		t.Errorf("API 1.47: path %q", v)
	}
}

func versionPathFor(t *testing.T, version string) string {
	t.Helper()
	f := newFakeEngine(t)
	f.mu.Lock()
	f.version = version
	f.mu.Unlock()
	v, err := New(f.socket).version(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	return v
}

func TestInfoRootful(t *testing.T) {
	f := newFakeEngine(t)
	f.mux.HandleFunc("GET /v1.44/info", func(w http.ResponseWriter, r *http.Request) {
		io.WriteString(w, `{"SecurityOptions":["name=apparmor","name=seccomp,profile=builtin"]}`)
	})
	if info, err := New(f.socket).Info(context.Background()); err != nil || info.Rootless {
		t.Errorf("rootful Docker: %+v, %v", info, err)
	}
}

func TestVersionParse(t *testing.T) {
	podman := func(v string) rawVersion {
		r := rawVersion{Version: v, APIVersion: "1.44"}
		r.Components = append(r.Components, struct {
			Name    string `json:"Name"`
			Version string `json:"Version"`
		}{"Podman Engine", v})
		return r
	}
	cases := []struct {
		raw     rawVersion
		engine  string
		subpath bool
		cdi     bool
		gateway bool
	}{
		{rawVersion{Version: "24.0.7"}, "docker", false, false, false},
		{rawVersion{Version: "25.0.5"}, "docker", false, true, false},
		{rawVersion{Version: "26.1.4"}, "docker", true, true, false},
		{rawVersion{Version: "27.5.1"}, "docker", true, true, false},
		{rawVersion{Version: "29.10.2"}, "docker", true, true, true},
		{podman("4.9.3"), "podman", false, false, false},
		{podman("5.0.0"), "podman", true, false, false},
		{podman("5.3.2"), "podman", true, false, false},
		{podman("5.4.2"), "podman", true, true, false},
		{podman("6.2.0"), "podman", true, true, false},
	}
	for _, c := range cases {
		v := c.raw.parse()
		if v.Engine != c.engine || v.SupportsSubpath != c.subpath || v.SupportsCDI != c.cdi || v.SupportsIsolatedGateway != c.gateway {
			t.Errorf("%+v: engine %q subpath %v CDI %v isolated gateway %v; want %q %v %v %v",
				c.raw, v.Engine, v.SupportsSubpath, v.SupportsCDI, v.SupportsIsolatedGateway, c.engine, c.subpath, c.cdi, c.gateway)
		}
	}
}

func TestPullImage(t *testing.T) {
	f := newFakeEngine(t)
	f.mux.HandleFunc("POST /v1.44/images/create", func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("tag") == "9.9.9" {
			io.WriteString(w, `{"status":"Trying to pull"}`+"\n"+`{"error":"manifest unknown","errorDetail":{"message":"manifest unknown"}}`+"\n")
			return
		}
		io.WriteString(w, `{"status":"Pulling fs layer","id":"abc"}`+"\n"+
			`{"status":"Downloading","id":"abc","progressDetail":{"current":50,"total":100}}`+"\n"+
			`not json`+"\n"+`{"status":"Download complete","id":"abc"}`+"\n")
	})
	c := New(f.socket)
	var lines []PullProgress
	if err := c.PullImage(context.Background(), "stilldeadcode/radiance:2.4.1", func(p PullProgress) { lines = append(lines, p) }); err != nil {
		t.Fatal(err)
	}
	if len(lines) != 3 || lines[1].Current != 50 || lines[1].Total != 100 || lines[1].ID != "abc" {
		t.Errorf("progress = %+v", lines)
	}
	if q := f.last("/v1.44/images/create").Query; q != "fromImage=docker.io%2Fstilldeadcode%2Fradiance&tag=2.4.1" {
		t.Errorf("query = %q", q)
	}
	// An exact image: the digest goes where the tag goes.
	if err := c.PullImage(context.Background(), "quay.io/x/radiance@sha256:abc", nil); err != nil {
		t.Fatal(err)
	}
	if q := f.last("/v1.44/images/create").Query; q != "fromImage=quay.io%2Fx%2Fradiance&tag=sha256%3Aabc" {
		t.Errorf("query of a digest = %q", q)
	}
	err := c.PullImage(context.Background(), "stilldeadcode/radiance:9.9.9", nil)
	if err == nil || !strings.Contains(err.Error(), "manifest unknown") {
		t.Errorf("missing tag: %v", err)
	}
}

// TestEnsureImageProgress shows the download of a layer and then how it is
// unpacked, with a line for each tenth.
func TestEnsureImageProgress(t *testing.T) {
	f := newFakeEngine(t)
	f.mux.HandleFunc("GET /v1.44/images/{ref}/json", http.NotFound)
	f.mux.HandleFunc("POST /v1.44/images/create", func(w http.ResponseWriter, _ *http.Request) {
		for _, line := range []string{
			`{"status":"Pulling fs layer","id":"abc"}`,
			`{"status":"Downloading","id":"abc","progressDetail":{"current":50,"total":100}}`,
			`{"status":"Downloading","id":"abc","progressDetail":{"current":52,"total":100}}`,
			`{"status":"Downloading","id":"abc","progressDetail":{"current":100,"total":100}}`,
			`{"status":"Download complete","id":"abc","progressDetail":{"hidecounts":true}}`,
			`{"status":"Extracting","id":"abc","progressDetail":{"current":30,"total":100}}`,
			`{"status":"Extracting","id":"abc","progressDetail":{"current":100,"total":100}}`,
			`{"status":"Extracting","id":"def","progressDetail":{"current":1,"units":"s"}}`,
			`{"status":"Extracting","id":"def","progressDetail":{"current":2,"units":"s"}}`,
			`{"status":"Pull complete","id":"def"}`,
		} {
			io.WriteString(w, line+"\n")
		}
	})
	var got []string
	if err := EnsureImage(context.Background(), New(f.socket), "x/y:1", func(line string) { got = append(got, line) }); err != nil {
		t.Fatal(err)
	}
	want := []string{"Pulling image x/y:1", "Downloading: layer abc 50%", "Downloading: layer abc 100%",
		"Extracting: layer abc 30%", "Extracting: layer abc 100%", "Extracting: layer def", "Pulled image x/y:1"}
	if !slices.Equal(got, want) {
		t.Errorf("lines:\n%s", strings.Join(got, "\n"))
	}
}

func TestQualifyAndSplitRef(t *testing.T) {
	for in, want := range map[string]string{
		"stilldeadcode/radiance:2.4.1":     "docker.io/stilldeadcode/radiance:2.4.1",
		"radiance:2.4.1":                   "docker.io/library/radiance:2.4.1",
		"ghcr.io/x/radiance:1":             "ghcr.io/x/radiance:1",
		"localhost/radiance:2.4.1":         "localhost/radiance:2.4.1",
		"registry.lan:5000/radiance:2":     "registry.lan:5000/radiance:2",
		"docker.io/stilldeadcode/radiance": "docker.io/stilldeadcode/radiance",
	} {
		if got := QualifyRef(in); got != want {
			t.Errorf("QualifyRef(%q) = %q, want %q", in, got, want)
		}
	}
	const digest = "sha256:d6271c8935f69d95fac8a3d15a3087d7880fc9c75740492ee23438087c17be4e"
	for in, want := range map[string][2]string{
		"stilldeadcode/radiance:2.4.1":               {"stilldeadcode/radiance", "2.4.1"},
		"registry.lan:5000/radiance:2":               {"registry.lan:5000/radiance", "2"},
		"registry.lan:5000/radiance":                 {"registry.lan:5000/radiance", ""},
		"quay.io/x/radiance@" + digest:               {"quay.io/x/radiance", digest},
		"registry.lan:5000/radiance@" + digest:       {"registry.lan:5000/radiance", digest},
		"registry.lan:5000/radiance:2@" + digest:     {"registry.lan:5000/radiance", digest},
		"docker.io/stilldeadcode/radiance@" + digest: {"docker.io/stilldeadcode/radiance", digest},
	} {
		if name, tag := SplitRef(in); name != want[0] || tag != want[1] {
			t.Errorf("SplitRef(%q) = %q, %q, want %q", in, name, tag, want)
		}
	}
}

func TestImageExists(t *testing.T) {
	f := newFakeEngine(t)
	f.mux.HandleFunc("GET /v1.44/images/{ref...}", func(w http.ResponseWriter, r *http.Request) {
		if strings.Contains(r.URL.Path, "2.4.1") {
			io.WriteString(w, `{"Id":"x"}`)
			return
		}
		w.WriteHeader(http.StatusNotFound)
		io.WriteString(w, `{"message":"no such image"}`)
	})
	c := New(f.socket)
	if ok, err := c.ImageExists(context.Background(), "stilldeadcode/radiance:2.4.1"); !ok || err != nil {
		t.Errorf("present: %v %v", ok, err)
	}
	if ok, err := c.ImageExists(context.Background(), "stilldeadcode/radiance:1.0"); ok || err != nil {
		t.Errorf("absent: %v %v", ok, err)
	}
}

func TestCreateBody(t *testing.T) {
	f := newFakeEngine(t)
	f.mux.HandleFunc("POST /v1.44/containers/create", func(w http.ResponseWriter, r *http.Request) {
		io.WriteString(w, `{"Id":"c1","Warnings":[]}`)
	})
	spec := CreateSpec{
		Name: "llama-toolchest-radiance-rad0", Image: "stilldeadcode/radiance:2.4.1",
		Cmd: []string{"--config", "/data/radiance/rad0/radiance.yaml"}, Env: []string{"RADIANCE_API_KEY=k"},
		Labels: map[string]string{"llama-toolchest.instance": "rad0"}, Init: true,
		NetworkMode: "llama-toolchest-radiance", Devices: []string{"/dev/kfd", "/dev/dri"},
		GroupAdd: []string{"105", "39"}, Annotations: map[string]string{"run.oci.keep_original_groups": "1"}, SecurityOpt: []string{"label=disable"}, MemlockUnlimited: true,
		Mounts: []Mount{
			{Type: "bind", Source: "/home/tim/llm", Target: "/data/models", ReadOnly: true},
			{Type: "volume", Source: "llama-toolchest-data", Target: "/data/radiance/rad0", ReadOnly: true, Subpath: "radiance/rad0"},
		},
		StopTimeout: 60,
	}
	id, err := New(f.socket).Create(context.Background(), spec)
	if err != nil || id != "c1" {
		t.Fatalf("Create = %q, %v", id, err)
	}
	req := f.last("/v1.44/containers/create")
	if req.Query != "name=llama-toolchest-radiance-rad0" {
		t.Errorf("query = %q", req.Query)
	}
	got, _ := json.Marshal(req.Body)
	for _, want := range []string{
		`"RestartPolicy":{"Name":"no"}`,
		`"Ulimits":[{"Hard":-1,"Name":"memlock","Soft":-1},{"Hard":0,"Name":"core","Soft":0}]`,
		`"VolumeOptions":{"Subpath":"radiance/rad0"}`,
		`{"ReadOnly":true,"Source":"/home/tim/llm","Target":"/data/models","Type":"bind"}`,
		`"NetworkMode":"llama-toolchest-radiance"`,
		`"PathInContainer":"/dev/kfd"`,
		`"GroupAdd":["105","39"]`,
		`"Annotations":{"run.oci.keep_original_groups":"1"}`,
		`"StopTimeout":60`,
		`"Init":true`,
	} {
		if !strings.Contains(string(got), want) {
			t.Errorf("create body lacks %s:\n%s", want, got)
		}
	}
	// A bind mount never gets a subpath.
	if strings.Count(string(got), "VolumeOptions") != 1 {
		t.Errorf("VolumeOptions on a bind: %s", got)
	}
}

// The limits go in HostConfig. A spec without them sends the same JSON as
// before they existed.
func TestCreateBodyLimits(t *testing.T) {
	spec := CreateSpec{
		Name: "n", Image: "radiance:2", Cmd: []string{"--config", "/c.yaml"}, User: "1000:1000", Init: true,
		NetworkMode: "net", Devices: []string{"/dev/kfd"}, GroupAdd: []string{"105"},
		SecurityOpt: []string{"label=disable"}, MemlockUnlimited: true,
		Mounts:      []Mount{{Type: "bind", Source: "/m", Target: "/models", ReadOnly: true}},
		StopTimeout: 60,
	}
	const before = `{"Cmd":["--config","/c.yaml"],"HostConfig":{"Devices":[{"CgroupPermissions":"rwm","PathInContainer":"/dev/kfd","PathOnHost":"/dev/kfd"}],"GroupAdd":["105"],"Init":true,"Mounts":[{"ReadOnly":true,"Source":"/m","Target":"/models","Type":"bind"}],"NetworkMode":"net","RestartPolicy":{"Name":"no"},"SecurityOpt":["label=disable"],"Ulimits":[{"Hard":-1,"Name":"memlock","Soft":-1},{"Hard":0,"Name":"core","Soft":0}]},"Image":"radiance:2","StopTimeout":60,"User":"1000:1000"}`
	if got, _ := json.Marshal(spec.createBody()); string(got) != before {
		t.Errorf("without limits:\n%s\nwant\n%s", got, before)
	}

	spec.ReadOnlyRootfs, spec.CapDrop, spec.PidsLimit = true, []string{"ALL"}, 2048
	spec.Tmpfs = map[string]string{"/tmp": "", "/run": "size=16m"}
	got, _ := json.Marshal(spec.createBody())
	for _, want := range []string{
		`"ReadonlyRootfs":true`, `"CapDrop":["ALL"]`, `"PidsLimit":2048`, `"Tmpfs":{"/run":"size=16m","/tmp":""}`,
	} {
		if !strings.Contains(string(got), want) {
			t.Errorf("create body lacks %s:\n%s", want, got)
		}
	}
}

// A container gets no core dumps, unless the user turned them on: then the
// container engine's own limit applies.
func TestCreateBodyCoreDumps(t *testing.T) {
	const none = `"Ulimits":[{"Hard":0,"Name":"core","Soft":0}]`
	if got, _ := json.Marshal(CreateSpec{Image: "i"}.createBody()); !strings.Contains(string(got), none) {
		t.Errorf("dumps off: the body lacks %s:\n%s", none, got)
	}
	t.Cleanup(func() { coredump.Allow(false) })
	if err := coredump.Allow(true); err != nil {
		t.Fatal(err)
	}
	if got, _ := json.Marshal(CreateSpec{Image: "i"}.createBody()); strings.Contains(string(got), "Ulimits") {
		t.Errorf("dumps on: the body sets a limit:\n%s", got)
	}
}

// CDI devices go in one device request of the "cdi" driver; a spec with
// none sends no device requests.
func TestCreateBodyShmAndWorkingDir(t *testing.T) {
	plain, _ := json.Marshal(CreateSpec{Image: "a:1"}.createBody())
	if want := `{"HostConfig":{"Init":false,"RestartPolicy":{"Name":"no"},"Ulimits":[{"Hard":0,"Name":"core","Soft":0}]},"Image":"a:1"}`; string(plain) != want {
		t.Errorf("without the options: %s\nwant %s", plain, want)
	}
	got, _ := json.Marshal(CreateSpec{Image: "a:1", ShmSizeBytes: 8 << 30, WorkingDir: "/work"}.createBody())
	if want := `{"HostConfig":{"Init":false,"RestartPolicy":{"Name":"no"},"ShmSize":8589934592,"Ulimits":[{"Hard":0,"Name":"core","Soft":0}]},"Image":"a:1","WorkingDir":"/work"}`; string(got) != want {
		t.Errorf("with the options: %s\nwant %s", got, want)
	}
}

func TestCreateBodyCDIDevices(t *testing.T) {
	got, _ := json.Marshal(CreateSpec{Image: "i", CDIDevices: []string{"nvidia.com/gpu=2"}}.createBody())
	if want := `"DeviceRequests":[{"DeviceIDs":["nvidia.com/gpu=2"],"Driver":"cdi"}]`; !strings.Contains(string(got), want) {
		t.Errorf("create body lacks %s:\n%s", want, got)
	}
	if strings.Contains(string(got), `"Devices"`) {
		t.Errorf("CDI devices also sent as device paths: %s", got)
	}
	none, _ := json.Marshal(CreateSpec{Image: "i"}.createBody())
	if strings.Contains(string(none), "DeviceRequests") {
		t.Errorf("device requests in a spec without any: %s", none)
	}
}

// Published ports go in ExposedPorts and HostConfig.PortBindings; a
// spec with none sends neither.
func TestCreateBodyPorts(t *testing.T) {
	body := CreateSpec{Image: "i", Ports: []PortBinding{{HostIP: "127.0.0.1", HostPort: 8083, ContainerPort: 8080}}}.createBody()
	got, _ := json.Marshal(body)
	for _, want := range []string{
		`"ExposedPorts":{"8080/tcp":{}}`,
		`"PortBindings":{"8080/tcp":[{"HostIp":"127.0.0.1","HostPort":"8083"}]}`,
	} {
		if !strings.Contains(string(got), want) {
			t.Errorf("create body lacks %s:\n%s", want, got)
		}
	}
	none, _ := json.Marshal(CreateSpec{Image: "i"}.createBody())
	if strings.Contains(string(none), "Ports") {
		t.Errorf("ports in a spec without any: %s", none)
	}
}

func TestStopWaitRemove(t *testing.T) {
	f := newFakeEngine(t)
	f.mux.HandleFunc("POST /v1.44/containers/{id}/start", func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusNotModified) // already running
	})
	f.mux.HandleFunc("POST /v1.44/containers/{id}/stop", func(w http.ResponseWriter, r *http.Request) {
		if r.PathValue("id") == "gone" {
			w.WriteHeader(http.StatusNotModified)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	})
	f.mux.HandleFunc("POST /v1.44/containers/{id}/wait", func(w http.ResponseWriter, r *http.Request) {
		io.WriteString(w, `{"StatusCode":137}`)
	})
	f.mux.HandleFunc("DELETE /v1.44/containers/{id}", func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusNotFound)
		io.WriteString(w, `{"message":"no such container"}`)
	})
	c := New(f.socket)
	ctx := context.Background()
	if err := c.Start(ctx, "c1"); err != nil {
		t.Errorf("start when running: %v", err)
	}
	if err := c.Stop(ctx, "c1", 60*time.Second); err != nil {
		t.Errorf("stop: %v", err)
	}
	if q := f.last("/v1.44/containers/c1/stop").Query; q != "t=60" {
		t.Errorf("stop query = %q", q)
	}
	if err := c.Stop(ctx, "gone", time.Second); err != nil {
		t.Errorf("stop when stopped: %v", err)
	}
	if code, err := c.Wait(ctx, "c1"); code != 137 || err != nil {
		t.Errorf("wait = %d, %v", code, err)
	}
	if err := c.Remove(ctx, "c1", true); err != nil {
		t.Errorf("remove of a gone container: %v", err)
	}
	if q := f.last("/v1.44/containers/c1").Query; q != "force=true&v=true" {
		t.Errorf("remove query = %q", q)
	}
}

func TestAPIErrorMessage(t *testing.T) {
	f := newFakeEngine(t)
	f.mux.HandleFunc("POST /v1.44/containers/create", func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusConflict)
		io.WriteString(w, `{"cause":"x","message":"the container name is already in use","response":409}`)
	})
	_, err := New(f.socket).Create(context.Background(), CreateSpec{Name: "x", Image: "y"})
	if err == nil || !strings.Contains(err.Error(), "already in use (HTTP 409)") {
		t.Errorf("error = %v", err)
	}
}

// frame is one multiplexed log frame.
func frame(stream byte, s string) []byte {
	hdr := make([]byte, 8)
	hdr[0] = stream
	binary.BigEndian.PutUint32(hdr[4:], uint32(len(s)))
	return append(hdr, s...)
}

func TestLogs(t *testing.T) {
	f := newFakeEngine(t)
	f.mux.HandleFunc("GET /v1.44/containers/{id}/logs", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/vnd.docker.raw-stream")
		var all []byte
		all = append(all, frame(1, "I model inkling: ready\nI server: list")...)
		all = append(all, frame(2, "ening on http://:::8000\r\n")...)
		all = append(all, frame(1, "last line without newline")...)
		// Written in small pieces, so frames and lines are split across
		// reads.
		for len(all) > 0 {
			n := min(5, len(all))
			w.Write(all[:n])
			w.(http.Flusher).Flush()
			all = all[n:]
		}
	})
	c := New(f.socket)
	ch, err := c.Logs(context.Background(), "c1", true, time.Unix(1700000000, 0))
	if err != nil {
		t.Fatal(err)
	}
	var lines []string
	for l := range ch {
		lines = append(lines, l)
	}
	want := []string{"I model inkling: ready", "I server: listening on http://:::8000", "last line without newline"}
	if !slices.Equal(lines, want) {
		t.Errorf("lines = %q, want %q", lines, want)
	}
	if q := f.last("/v1.44/containers/c1/logs").Query; !strings.Contains(q, "follow=true") || !strings.Contains(q, "since=1700000000") {
		t.Errorf("query = %q", q)
	}
}

func TestListAndInspect(t *testing.T) {
	f := newFakeEngine(t)
	f.mux.HandleFunc("GET /v1.44/containers/json", func(w http.ResponseWriter, r *http.Request) {
		io.WriteString(w, `[{"Id":"c1","Names":["/llama-toolchest-radiance-rad0"],"Image":"docker.io/stilldeadcode/radiance:2.4.1","State":"running","Labels":{"llama-toolchest.instance":"rad0"}}]`)
	})
	f.mux.HandleFunc("GET /v1.44/containers/{id}/json", func(w http.ResponseWriter, r *http.Request) {
		io.WriteString(w, `{"Id":"abc","Name":"/llama-toolchest","Config":{"Image":"llama-toolchest:rocm","Labels":{"a":"b"}},
			"State":{"Status":"running","Running":true,"ExitCode":0,"StartedAt":"2026-11-30T02:15:07.677Z"},
			"HostConfig":{"NetworkMode":"bridge"},
			"NetworkSettings":{"Networks":{"llama-toolchest_default":{"IPAddress":"172.18.0.2"},"llama-toolchest-radiance":{"IPAddress":""}}},
			"Mounts":[{"Type":"volume","Name":"llama-toolchest-data","Source":"/home/tim/.local/share/containers/storage/volumes/llama-toolchest-data/_data","Destination":"/data","RW":true},
			          {"Type":"bind","Source":"/home/tim/llm","Destination":"/data/models","RW":true}]}`)
	})
	c := New(f.socket)
	list, err := c.List(context.Background(), "llama-toolchest.instance")
	if err != nil || len(list) != 1 || list[0].Name != "llama-toolchest-radiance-rad0" || list[0].Labels["llama-toolchest.instance"] != "rad0" {
		t.Fatalf("List = %+v, %v", list, err)
	}
	if q := f.last("/v1.44/containers/json").Query; !strings.Contains(q, "all=1") || !strings.Contains(q, "llama-toolchest.instance") {
		t.Errorf("list query = %q", q)
	}

	// Self: in a container, named by the env variable.
	marker := filepath.Join(t.TempDir(), ".containerenv")
	os.WriteFile(marker, nil, 0o600)
	containerMarkers = []string{marker}
	t.Cleanup(func() { containerMarkers = []string{"/.dockerenv", "/run/.containerenv"} })
	t.Setenv(config.EnvContainerName, "llama-toolchest")
	self, ok, err := c.Self(context.Background())
	if err != nil || !ok || self.Name != "llama-toolchest" || self.NetworkMode != "bridge" {
		t.Fatalf("Self = %+v, %v, %v", self, ok, err)
	}
	if f.last("/v1.44/containers/llama-toolchest/json").Path == "" {
		t.Error("Self did not inspect the container named by the env variable")
	}
	slices.Sort(self.Networks)
	if !slices.Equal(self.Networks, []string{"llama-toolchest-radiance", "llama-toolchest_default"}) {
		t.Errorf("networks = %v", self.Networks)
	}
	if info, err := c.Inspect(context.Background(), "llama-toolchest"); err != nil || !maps.Equal(info.Addresses, map[string]string{"llama-toolchest_default": "172.18.0.2"}) {
		t.Errorf("addresses = %v, %v", info.Addresses, err)
	}
	wantMounts := []Mount{
		{Type: "volume", Source: "llama-toolchest-data", Target: "/data", HostPath: "/home/tim/.local/share/containers/storage/volumes/llama-toolchest-data/_data"},
		{Type: "bind", Source: "/home/tim/llm", Target: "/data/models", HostPath: "/home/tim/llm"},
	}
	if !slices.Equal(self.Mounts, wantMounts) {
		t.Errorf("mounts = %+v", self.Mounts)
	}

	// Not in a container: no engine call.
	containerMarkers = []string{filepath.Join(t.TempDir(), "none")}
	n := len(f.requests())
	if _, ok, err := c.Self(context.Background()); ok || err != nil || len(f.requests()) != n {
		t.Errorf("host: ok %v err %v, %d new requests", ok, err, len(f.requests())-n)
	}
}

func TestNetworks(t *testing.T) {
	f := newFakeEngine(t)
	var created bool
	f.mux.HandleFunc("GET /v1.44/networks/{name}", func(w http.ResponseWriter, r *http.Request) {
		if !created {
			w.WriteHeader(http.StatusNotFound)
			io.WriteString(w, `{"message":"network not found"}`)
			return
		}
		io.WriteString(w, `{"Name":"llama-toolchest-radiance"}`)
	})
	f.mux.HandleFunc("POST /v1.44/networks/create", func(w http.ResponseWriter, r *http.Request) {
		created = true
		w.WriteHeader(http.StatusCreated)
		io.WriteString(w, `{"Id":"n1"}`)
	})
	connects := 0
	f.mux.HandleFunc("POST /v1.44/networks/{name}/connect", func(w http.ResponseWriter, r *http.Request) {
		connects++
		if connects > 1 { // Podman's answer for a second connect
			w.WriteHeader(http.StatusInternalServerError)
			io.WriteString(w, `{"message":"container abc is already connected to network \"llama-toolchest-radiance\""}`)
			return
		}
		w.WriteHeader(http.StatusOK)
	})
	c := New(f.socket)
	ctx := context.Background()
	for range 2 {
		if err := c.EnsureNetwork(ctx, "llama-toolchest-radiance"); err != nil {
			t.Fatal(err)
		}
	}
	creates := 0
	for _, r := range f.requests() {
		if r.Path == "/v1.44/networks/create" {
			creates++
			if r.Body["Driver"] != "bridge" || r.Body["Name"] != "llama-toolchest-radiance" {
				t.Errorf("create body = %v", r.Body)
			}
		}
	}
	if creates != 1 {
		t.Errorf("created %d times, want once", creates)
	}
	for range 2 {
		if err := c.ConnectNetwork(ctx, "llama-toolchest-radiance", "llama-toolchest"); err != nil {
			t.Errorf("connect: %v", err)
		}
	}
	body := f.last("/v1.44/networks/llama-toolchest-radiance/connect").Body
	if cfg, _ := body["EndpointConfig"].(map[string]any); body["Container"] != "llama-toolchest" || cfg["GwPriority"] != -1.0 {
		t.Errorf("connect body = %v", body)
	}
}

// networkFake is an engine with one network at most. answer is what it
// says about it, "" when it has none; made is what it says after a create.
func networkFake(t *testing.T, answer, made string, create func(w http.ResponseWriter)) (*fakeEngine, *Client) {
	f := newFakeEngine(t)
	f.mux.HandleFunc("GET /v1.44/version", func(w http.ResponseWriter, r *http.Request) { io.WriteString(w, f.version) })
	f.mux.HandleFunc("GET /v1.44/networks/{name}", func(w http.ResponseWriter, r *http.Request) {
		if answer == "" {
			w.WriteHeader(http.StatusNotFound)
			io.WriteString(w, `{"message":"network not found"}`)
			return
		}
		io.WriteString(w, answer)
	})
	f.mux.HandleFunc("POST /v1.44/networks/create", func(w http.ResponseWriter, r *http.Request) {
		answer = made
		create(w)
	})
	return f, New(f.socket)
}

func TestEnsureInternalNetwork(t *testing.T) {
	const name = "llama-toolchest-isolated"
	const refusal = "The network llama-toolchest-isolated exists and has internet access. Remove it, and llama-toolchest makes it again."
	const podman = `{"Version":"6.2.0","ApiVersion":"1.44","Components":[{"Name":"Podman Engine","Version":"6.2.0"}]}`
	const docker27, docker28 = `{"Version":"27.5.1","ApiVersion":"1.44"}`, `{"Version":"28.0.0","ApiVersion":"1.44"}`
	const subnets = `"IPAM":{"Driver":"default","Options":null,"Config":[{"Subnet":"172.19.0.0/16","Gateway":"172.19.0.1"},{"Subnet":"fd00:19::/64"}]}`
	const internal, open = `{"Internal":true,"Options":{},` + subnets + `}`, `{"Internal":false,` + subnets + `}`
	const closed = `{"Internal":true,"Options":{"com.docker.network.bridge.gateway_mode_ipv4":"isolated"},` + subnets + `}`
	created := func(w http.ResponseWriter) { w.WriteHeader(http.StatusCreated); io.WriteString(w, `{"Id":"n1"}`) }
	refused := func(code int, msg string) func(http.ResponseWriter) {
		return func(w http.ResponseWriter) { w.WriteHeader(code); fmt.Fprintf(w, `{"message":%q}`, msg) }
	}
	body := map[string]any{"Name": name, "Driver": "bridge", "Internal": true, "Labels": map[string]any{"llama-toolchest": "isolated"}}
	closedBody := maps.Clone(body)
	closedBody["Options"] = map[string]any{
		"com.docker.network.bridge.gateway_mode_ipv4": "isolated", "com.docker.network.bridge.gateway_mode_ipv6": "isolated"}
	for _, tc := range []struct {
		name, version, before, after string
		hostAccess                   bool
		create                       func(http.ResponseWriter)
		body                         map[string]any // of the create; nil for none
		err                          string
		warn                         bool
	}{
		{name: "none yet, Podman", version: podman, after: internal, create: created, body: body},
		{name: "none yet, Docker 27", version: docker27, after: internal, create: created, body: body},
		{name: "none yet, Docker 28", version: docker28, after: closed, create: created, body: closedBody},
		{name: "none yet, Docker 28, for the host", version: docker28, hostAccess: true, after: internal, create: created, body: body},
		{name: "there already, Podman", version: podman, before: internal},
		{name: "there already, Docker 28", version: docker28, before: closed},
		{name: "made by Docker 27 before an upgrade", version: docker28, before: internal, warn: true},
		{name: "one with internet", version: podman, before: open, err: refusal},
		{name: "made with internet by somebody else in the meantime", version: docker28, after: open, body: closedBody,
			create: refused(409, "network with name llama-toolchest-isolated already exists"), err: refusal},
		{name: "an engine that ignores the option", version: podman, after: open, create: created, body: body, err: refusal},
		{name: "a subnet that cannot be read", version: podman, before: `{"Internal":true,"IPAM":{"Config":[{"Subnet":"172.19"}]}}`, err: "unknown subnet"},
		{name: "a refused create", version: podman, create: refused(500, "no free subnet"), body: body, err: "no free subnet"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var log bytes.Buffer
			old := slog.Default()
			slog.SetDefault(slog.New(slog.NewTextHandler(&log, nil)))
			defer slog.SetDefault(old)
			f, c := networkFake(t, tc.before, tc.after, tc.create)
			f.version = tc.version
			got, err := c.EnsureInternalNetwork(context.Background(), name, tc.hostAccess)
			if (err == nil) != (tc.err == "") || err != nil && !strings.Contains(err.Error(), tc.err) {
				t.Errorf("err = %v, want %q", err, tc.err)
			}
			if want := []netip.Prefix{netip.MustParsePrefix("172.19.0.0/16"), netip.MustParsePrefix("fd00:19::/64")}; err == nil && !slices.Equal(got, want) {
				t.Errorf("subnets %v, want %v", got, want)
			}
			if warned := strings.Contains(log.String(), "can reach programs of the host"); warned != tc.warn {
				t.Errorf("warning %v, want %v: %s", warned, tc.warn, log.String())
			}
			var bodies []map[string]any
			for _, r := range f.requests() {
				if r.Method == http.MethodGet {
					continue
				}
				if r.Path != "/v1.44/networks/create" {
					t.Errorf("%s %s: an existing network must not change", r.Method, r.Path)
				}
				bodies = append(bodies, r.Body)
			}
			if tc.body == nil && len(bodies) != 0 || tc.body != nil && (len(bodies) != 1 || !reflect.DeepEqual(bodies[0], tc.body)) {
				t.Errorf("creates %v, want %v", bodies, tc.body)
			}
		})
	}
}

// The network of the other engines is made as before, with internet.
func TestEnsureNetworkBody(t *testing.T) {
	f, c := networkFake(t, "", `{}`, func(w http.ResponseWriter) { w.WriteHeader(http.StatusCreated); io.WriteString(w, `{}`) })
	if err := c.EnsureNetwork(context.Background(), "llama-toolchest-radiance"); err != nil {
		t.Fatal(err)
	}
	want := map[string]any{"Name": "llama-toolchest-radiance", "Driver": "bridge", "Labels": map[string]any{"llama-toolchest": "radiance"}}
	if got := f.last("/v1.44/networks/create").Body; !reflect.DeepEqual(got, want) {
		t.Errorf("create body = %v, want %v", got, want)
	}
}

func TestListImages(t *testing.T) {
	const repo = "ghcr.io/niko1221/strata"
	for _, tc := range []struct {
		name, repo, answer string
		want               []LocalImage
	}{
		{name: "Docker", repo: repo, answer: `[
			{"Id":"sha256:a","RepoTags":["ghcr.io/niko1221/strata:0.2.44-cuda13","ghcr.io/niko1221/strata:latest-cuda13","mine:1"],"Size":900},
			{"Id":"sha256:b","RepoTags":["ghcr.io/niko1221/strata:0.2.9-cuda13"],"Size":800},
			{"Id":"sha256:c","RepoTags":["ghcr.io/niko1221/strata-tools:1","ghcr.io/other/strata:1"],"Size":1},
			{"Id":"sha256:d","RepoTags":[],"RepoDigests":["ghcr.io/niko1221/strata@sha256:0"],"Size":2},
			{"Id":"sha256:e","RepoTags":["<none>:<none>"],"Size":3}]`,
			want: []LocalImage{{"sha256:a", []string{"0.2.44-cuda13", "latest-cuda13"}, 900}, {"sha256:b", []string{"0.2.9-cuda13"}, 800}}},
		{name: "Podman", repo: repo, answer: `[
			{"Id":"sha256:a","RepoTags":["ghcr.io/niko1221/strata:0.2.44-rocm"],"Size":900,"Names":["ghcr.io/niko1221/strata:0.2.44-rocm"]},
			{"Id":"sha256:d","RepoTags":null,"Size":2}]`,
			want: []LocalImage{{"sha256:a", []string{"0.2.44-rocm"}, 900}}},
		{name: "Docker Hub on Docker", repo: "docker.io/stilldeadcode/radiance", answer: `[{"Id":"sha256:a","RepoTags":["stilldeadcode/radiance:2.4.1"],"Size":5}]`,
			want: []LocalImage{{"sha256:a", []string{"2.4.1"}, 5}}},
		{name: "Docker Hub on Podman", repo: "stilldeadcode/radiance", answer: `[{"Id":"sha256:a","RepoTags":["docker.io/stilldeadcode/radiance:2.4.1"],"Size":5}]`,
			want: []LocalImage{{"sha256:a", []string{"2.4.1"}, 5}}},
		{name: "a registry with a port", repo: "localhost:5000/strata", answer: `[{"Id":"sha256:a","RepoTags":["localhost:5000/strata:1"],"Size":5}]`,
			want: []LocalImage{{"sha256:a", []string{"1"}, 5}}},
		{name: "none", repo: repo, answer: `[]`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newFakeEngine(t)
			f.mux.HandleFunc("GET /v1.44/images/json", func(w http.ResponseWriter, r *http.Request) { io.WriteString(w, tc.answer) })
			got, err := New(f.socket).ListImages(context.Background(), tc.repo)
			if err != nil || !reflect.DeepEqual(got, tc.want) {
				t.Errorf("ListImages = %+v, %v; want %+v", got, err, tc.want)
			}
		})
	}
}

func TestRemoveImage(t *testing.T) {
	f := newFakeEngine(t)
	var asked []string
	f.mux.HandleFunc("DELETE /v1.44/images/{ref}", func(w http.ResponseWriter, r *http.Request) {
		ref := r.PathValue("ref")
		asked = append(asked, ref+"?"+r.URL.RawQuery)
		switch ref {
		case "gone:1":
			w.WriteHeader(http.StatusNotFound)
			io.WriteString(w, `{"message":"no such image"}`)
		case "used:1":
			w.WriteHeader(http.StatusConflict)
			io.WriteString(w, `{"message":"image is being used by stopped container 1a2b"}`)
		default:
			io.WriteString(w, `[{"Untagged":"`+ref+`"},{"Deleted":"sha256:a"}]`)
		}
	})
	c := New(f.socket)
	for _, ref := range []string{"ghcr.io/niko1221/strata:0.2.44-cuda13", "gone:1"} {
		if err := c.RemoveImage(context.Background(), ref); err != nil {
			t.Errorf("%s: %v", ref, err)
		}
	}
	if err := c.RemoveImage(context.Background(), "used:1"); err == nil || !strings.Contains(err.Error(), "used by stopped container") {
		t.Errorf("an image in use: %v", err)
	}
	// Never by force.
	if want := []string{"ghcr.io/niko1221/strata:0.2.44-cuda13?", "gone:1?", "used:1?"}; !slices.Equal(asked, want) {
		t.Errorf("asked for %v", asked)
	}
}

func TestHubTags(t *testing.T) {
	hub := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v2/repositories/stilldeadcode/radiance/tags" {
			http.NotFound(w, r)
			return
		}
		fmt.Fprint(w, `{"results":[
			{"name":"latest","last_updated":"2026-11-29T23:23:41Z","full_size":339612051},
			{"name":"2.4.0","last_updated":"2026-11-29T17:30:55Z","full_size":339611611},
			{"name":"2.4.1","last_updated":"2026-11-29T23:23:38Z","full_size":339612051},
			{"name":"2.3.0","last_updated":"2026-11-26T15:17:16Z","full_size":297926026}]}`)
	}))
	defer hub.Close()
	hubBase = hub.URL
	t.Cleanup(func() { hubBase = "https://hub.docker.com" })

	tags, err := HubTags(context.Background(), "stilldeadcode/radiance")
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, tg := range tags {
		names = append(names, tg.Name)
	}
	if !slices.Equal(names, []string{"2.4.1", "2.4.0", "2.3.0"}) || tags[0].SizeBytes != 339612051 {
		t.Errorf("tags = %+v", tags)
	}
	if _, err := HubTags(context.Background(), "nobody/none"); err == nil || !strings.Contains(err.Error(), "nobody/none: HTTP 404") {
		t.Errorf("unknown repo: %v", err)
	}
}

func TestInspectImage(t *testing.T) {
	f := newFakeEngine(t)
	f.mux.HandleFunc("GET /v1.44/images/{ref}/json", func(w http.ResponseWriter, r *http.Request) {
		if r.PathValue("ref") == "missing:1" {
			w.WriteHeader(http.StatusNotFound)
			io.WriteString(w, `{"message":"no such image"}`)
			return
		}
		io.WriteString(w, `{"Id":"sha256:abc123def456","RepoDigests":["stilldeadcode/radiance@sha256:deadbeef"]}`)
	})
	c := New(f.socket)
	info, err := c.InspectImage(context.Background(), "stilldeadcode/radiance:2.4.1")
	if err != nil {
		t.Fatalf("InspectImage: %v", err)
	}
	if info.ID != "sha256:abc123def456" || len(info.RepoDigests) != 1 {
		t.Errorf("InspectImage = %+v", info)
	}
	if _, err := c.InspectImage(context.Background(), "missing:1"); !IsNotFound(err) {
		t.Errorf("missing image err = %v; want IsNotFound", err)
	}
}
