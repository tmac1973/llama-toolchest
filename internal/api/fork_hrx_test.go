package api

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/tmac1973/llama-toolchest/internal/builder"
	"github.com/tmac1973/llama-toolchest/internal/forks"
	"github.com/tmac1973/llama-toolchest/internal/testutil"
)

func testHRXSpec() forks.HRXSpec {
	return forks.HRXSpec{
		Tag:    "hrx-test",
		SHA256: "eb68267d2f32e2430efddbaf618796f9f52bda0f708b475eea9b594c4008806b",
		File:   "libamdhip64.so.7",
		URL:    "https://github.com/freriadoc/Avalon/releases/download/hrx-test/libamdhip64.so.7",
	}
}

// plantHRXBuild records a successful Avalon build whose directory holds spec.
func plantHRXBuild(t *testing.T, s *Server, spec forks.HRXSpec) {
	t.Helper()
	dir := filepath.Join(s.cfg.DataDir, "builds", "avalon-hrx")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	bin := filepath.Join(dir, "llama-server")
	if err := os.WriteFile(bin, []byte("x"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := forks.WriteHRXSpec(dir, spec); err != nil {
		t.Fatal(err)
	}
	raw := fmt.Sprintf(`[{"id":"avalon-hrx","project":"avalon","profile":"rocm","git_ref":"x","git_sha":"%s","status":"success","binary_path":%q,"commit_count":1}]`, strings.Repeat("a", 40), bin)
	if err := os.MkdirAll(filepath.Join(s.cfg.DataDir, "config"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(s.cfg.DataDir, "config", "builds.json"), []byte(raw), 0o644); err != nil {
		t.Fatal(err)
	}
	s.builder = builder.NewBuilder(s.cfg.DataDir)
}

// Downloading an Avalon set fetches the HRX library. A failure there
// does not fail the set download. A fork without HRX does not fetch it.
func TestAvalonDownloadSkipsHRXWithoutBuild(t *testing.T) {
	s, _ := forkServer(t)
	called := false
	installForkHRX = func(string, forks.HRXSpec) error {
		called = true
		return nil
	}
	rec := httptest.NewRecorder()
	s.handleForkModelDownload(rec, withFork(htmxReq("POST", "/", nil), "avalon"))
	if rec.Code != http.StatusOK {
		t.Fatalf("download: %d %s", rec.Code, rec.Body)
	}
	waitForkSetComplete(t, s)
	if called {
		t.Error("HRX fetched with no recorded release")
	}
}

func TestAvalonDownloadFetchesHRX(t *testing.T) {
	s, _ := forkServer(t)
	spec := testHRXSpec()
	plantHRXBuild(t, s, spec)
	type call struct {
		dir  string
		spec forks.HRXSpec
	}
	calls := make(chan call, 2)
	installForkHRX = func(dir string, spec forks.HRXSpec) error {
		calls <- call{dir, spec}
		return fmt.Errorf("no network")
	}
	rec := httptest.NewRecorder()
	s.handleForkModelDownload(rec, withFork(htmxReq("POST", "/", nil), "avalon"))
	if rec.Code != http.StatusOK {
		t.Fatalf("download: %d %s", rec.Code, rec.Body)
	}
	waitForkSetComplete(t, s)
	// The HRX download runs in the background; its failure does not
	// stop the set.
	select {
	case got := <-calls:
		if got.dir != s.cfg.DataDir || got.spec != spec {
			t.Fatalf("HRX fetched %+v into %s, want %+v into %s", got.spec, got.dir, spec, s.cfg.DataDir)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("HRX never fetched")
	}
	select {
	case got := <-calls:
		t.Fatalf("HRX fetched twice: %+v", got.spec)
	default:
	}
}

func TestForkWithoutHRXSkipsLibrary(t *testing.T) {
	plain := testFork()
	plain.HRX = false
	s, _ := forkServerFor(t, plain)
	called := false
	installForkHRX = func(string, forks.HRXSpec) error {
		called = true
		return nil
	}
	rec := httptest.NewRecorder()
	s.handleForkModelDownload(rec, withFork(htmxReq("POST", "/", nil), "avalon"))
	if rec.Code != http.StatusOK {
		t.Fatalf("download: %d %s", rec.Code, rec.Body)
	}
	waitForkSetComplete(t, s)
	if called {
		t.Error("HRX downloaded for a fork without it")
	}
}

// The instance dialog saves HRX for Avalon, including with a second GPU,
// and never for a fork that does not have it.
func TestForkInstanceHRXForm(t *testing.T) {
	s, _ := forkInstanceServer(t)
	form := url.Values{"id": {"hrx"}, "fork": {"avalon"}, "set": {"iq3ks"}, "gpu": {"1"}, "second_gpu": {"0"}, "hrx": {"on"}}
	rec := httptest.NewRecorder()
	s.handleForkAddInstance(rec, forkForm("POST", "/", form))
	if rec.Code != http.StatusOK {
		t.Fatalf("add: %d %s", rec.Code, rec.Body)
	}
	inst, _ := s.forks.Instance("hrx")
	if !inst.HRX || len(inst.GPUs()) != 2 {
		t.Fatalf("saved %+v", inst)
	}
	rec = httptest.NewRecorder()
	s.handleForkInstanceForm(rec, httptest.NewRequest("GET", "/api/forks/instances/form?id=hrx", nil))
	body := rec.Body.String()
	if !strings.Contains(body, `name="hrx" id="fork-form-hrx" checked`) ||
		!strings.Contains(body, `data-fork="avalon" data-max-gpus="2" data-decensor="false" data-hrx="true"`) {
		t.Errorf("edit form lacks the checked HRX switch:\n%s", body)
	}
	if rec := addLlamampere(s, "qwen", url.Values{"set": {"qwen27b-ai3"}, "hrx": {"on"}}); rec.Code != http.StatusOK {
		t.Fatalf("add llamampere: %d %s", rec.Code, rec.Body)
	}
	if inst, _ := s.forks.Instance("qwen"); inst.HRX {
		t.Errorf("llamAmpere saved HRX: %+v", inst)
	}
}

// Start refuses HRX on two GPUs and on a build without the HRX symbol,
// and a one-GPU ROCm build preloads the library. Extra environment
// replaces those lines.
func TestForkInstanceHRXStart(t *testing.T) {
	s, port := forkInstanceServer(t)
	spec := testHRXSpec()
	lib := forks.HRXPath(s.cfg.DataDir, spec)
	installForkHRX = func(dir string, got forks.HRXSpec) error {
		if got != spec {
			t.Errorf("start fetched %+v, want %+v", got, spec)
		}
		path := forks.HRXPath(dir, got)
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			return err
		}
		return os.WriteFile(path, []byte("not an elf"), 0o644)
	}
	t.Cleanup(func() { installForkHRX = forks.InstallHRX })

	pair := forks.Instance{ID: "pair", ForkID: "avalon", SetID: "iq3ks", GPU: 0, ExtraGPUs: []int{1}, Port: port, HRX: true}
	if err := s.forks.AddInstance(pair); err != nil {
		t.Fatal(err)
	}
	if _, err := s.startForkInstance(pair.ID); err == nil || !strings.Contains(err.Error(), "one GPU") {
		t.Fatalf("two GPUs: %v", err)
	}
	if s.forkMgr.IsActive(pair.ID) {
		t.Fatal("two-GPU HRX started")
	}

	inst := forks.Instance{ID: "hrx", ForkID: "avalon", SetID: "iq3ks", GPU: 1, Port: port, HRX: true}
	if err := s.forks.AddInstance(inst); err != nil {
		t.Fatal(err)
	}
	if _, err := s.startForkInstance(inst.ID); err == nil || !strings.Contains(err.Error(), "installer") {
		t.Fatalf("build with no recorded release: %v", err)
	}
	if err := forks.WriteHRXSpec(s.cfg.DataDir, spec); err != nil {
		t.Fatal(err)
	}
	if _, err := s.startForkInstance(inst.ID); err == nil || !strings.Contains(err.Error(), "hipHRXSetDeviceEventSink") {
		t.Fatalf("build without HRX: %v", err)
	}
	// llama-server stays a launcher. Avalon keeps the hook in libggml-hip.
	libPath := filepath.Join(s.cfg.DataDir, "libggml-hip.so.0.28.0")
	if err := os.WriteFile(libPath, []byte("hipHRXSetDeviceEventSink\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("libggml-hip.so.0.28.0", filepath.Join(s.cfg.DataDir, "libggml-hip.so")); err != nil {
		t.Fatal(err)
	}
	if _, err := s.startForkInstance(inst.ID); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := s.forkMgr.WaitRunning(ctx, inst.ID); err != nil {
		t.Fatal(err)
	}
	assertEnv(t, s.forkMgr.PID(inst.ID), []string{"LD_PRELOAD=" + lib, "GPU_MAX_HW_QUEUES=6"})

	if err := s.forkMgr.Stop(inst.ID); err != nil {
		t.Fatal(err)
	}
	over := forks.Instance{ID: "over", ForkID: "avalon", SetID: "iq3ks", GPU: 0, Port: port, HRX: true,
		ExtraEnv: []string{"LD_PRELOAD=/other", "GPU_MAX_HW_QUEUES=4"}}
	if err := s.forks.AddInstance(over); err != nil {
		t.Fatal(err)
	}
	if _, err := s.startForkInstance(over.ID); err != nil {
		t.Fatal(err)
	}
	if err := s.forkMgr.WaitRunning(ctx, over.ID); err != nil {
		t.Fatal(err)
	}
	pid := s.forkMgr.PID(over.ID)
	assertEnv(t, pid, []string{"LD_PRELOAD=/other", "GPU_MAX_HW_QUEUES=4"})
	environ, _ := os.ReadFile(fmt.Sprintf("/proc/%d/environ", pid))
	if strings.Contains(string(environ), "LD_PRELOAD="+lib) {
		t.Errorf("HRX library still preloaded:\n%s", environ)
	}
}

func assertEnv(t *testing.T, pid int, wants []string) {
	t.Helper()
	environ, err := os.ReadFile(fmt.Sprintf("/proc/%d/environ", pid))
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range wants {
		if !strings.Contains(string(environ), want+"\x00") {
			t.Errorf("process environment lacks %s", want)
		}
	}
}

// waitForkSetComplete waits for the background download to finish, so it
// does not outlive the test's cleanup.
func waitForkSetComplete(t *testing.T, s *Server) {
	t.Helper()
	testutil.EventuallyMsg(t, func() bool {
		set, _ := s.forks.ModelSet("avalon", "iq3ks")
		return set.Complete
	}, func() string { return "set never completed" })
}
