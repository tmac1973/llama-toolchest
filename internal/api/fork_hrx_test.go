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

	"github.com/tmac1973/llama-toolchest/internal/forks"
)

// Downloading an Avalon set fetches the HRX library. A failure there
// does not fail the set download. A fork without HRX does not fetch it.
func TestAvalonDownloadFetchesHRX(t *testing.T) {
	s, _ := forkServer(t)
	var dirs []string
	installForkHRX = func(dir string) error {
		dirs = append(dirs, dir)
		return fmt.Errorf("no network")
	}
	rec := httptest.NewRecorder()
	s.handleForkModelDownload(rec, withFork(htmxReq("POST", "/", nil), "avalon"))
	if rec.Code != http.StatusOK {
		t.Fatalf("download: %d %s", rec.Code, rec.Body)
	}
	if len(dirs) != 1 || dirs[0] != s.cfg.DataDir {
		t.Fatalf("HRX download dirs %v, want %s", dirs, s.cfg.DataDir)
	}
}

func TestForkWithoutHRXSkipsLibrary(t *testing.T) {
	plain := testFork()
	plain.HRX = false
	s, _ := forkServerFor(t, plain)
	called := false
	installForkHRX = func(string) error {
		called = true
		return nil
	}
	rec := httptest.NewRecorder()
	s.handleForkModelDownload(rec, withFork(htmxReq("POST", "/", nil), "avalon"))
	if rec.Code != http.StatusOK {
		t.Fatalf("download: %d %s", rec.Code, rec.Body)
	}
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
	lib := forks.HRXPath(s.cfg.DataDir)
	installForkHRX = func(dir string) error {
		if err := os.MkdirAll(filepath.Dir(forks.HRXPath(dir)), 0o755); err != nil {
			return err
		}
		return os.WriteFile(forks.HRXPath(dir), []byte("not an elf"), 0o644)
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
	if _, err := s.startForkInstance(inst.ID); err == nil || !strings.Contains(err.Error(), "hipHRXSetDeviceEventSink") {
		t.Fatalf("build without HRX: %v", err)
	}
	bin := filepath.Join(s.cfg.DataDir, "llama-server")
	f, err := os.OpenFile(bin, os.O_APPEND|os.O_WRONLY, 0)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.WriteString("\n# hipHRXSetDeviceEventSink\n"); err != nil {
		f.Close()
		t.Fatal(err)
	}
	f.Close()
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
