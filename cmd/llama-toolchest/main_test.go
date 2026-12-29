package main

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/tmac1973/llama-toolchest/internal/containerapi"
	"github.com/tmac1973/llama-toolchest/internal/evaluate"
)

// envRunMain makes the test binary run main, so that a test can start
// llama-toolchest as a process of its own.
const envRunMain = "LLAMA_TOOLCHEST_TEST_RUN_MAIN"

func TestMain(m *testing.M) {
	if os.Getenv(envRunMain) == "1" {
		main()
		return
	}
	os.Exit(m.Run())
}

// ended is how a start of llama-toolchest ended.
type ended struct {
	code   int
	output string
	engine int64 // requests to the container engine
}

// start starts llama-toolchest with a container engine that counts its
// requests, and waits until the program has ended by itself.
func start(t *testing.T, home string, args ...string) ended {
	t.Helper()
	// Unix socket paths are short (108 bytes); t.TempDir can be longer.
	dir, err := os.MkdirTemp("", "lt")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	socket := filepath.Join(dir, "e.sock")
	l, err := net.Listen("unix", socket)
	if err != nil {
		t.Fatal(err)
	}
	var requests atomic.Int64
	srv := &httptest.Server{Listener: l, Config: &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		fmt.Fprint(w, "[]")
	})}}
	srv.Start()
	t.Cleanup(srv.Close)

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, os.Args[0], args...)
	cmd.Env = []string{envRunMain + "=1", "HOME=" + home, "PATH=" + os.Getenv("PATH"), containerapi.EnvSocket + "=" + socket}
	out, err := cmd.CombinedOutput()
	if ctx.Err() != nil {
		t.Fatalf("llama-toolchest %v still runs after 30 s:\n%s", args, out)
	}
	var exit *exec.ExitError
	if err != nil && !errors.As(err, &exit) {
		t.Fatal(err)
	}
	return ended{code: cmd.ProcessState.ExitCode(), output: string(out), engine: requests.Load()}
}

func files(t *testing.T, dir string) []string {
	t.Helper()
	var got []string
	err := filepath.WalkDir(dir, func(path string, d os.DirEntry, err error) error {
		if err == nil && !d.IsDir() {
			rel, _ := filepath.Rel(dir, path)
			got = append(got, rel)
		}
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return got
}

// "llama-toolchest version" is not --version. It started a second server,
// which removed the containers of the first.
func TestUnknownArgument(t *testing.T) {
	home := t.TempDir()
	for _, args := range [][]string{{"version"}, {"--version", "now"}, {"--config", filepath.Join(home, "none.yaml"), "start"}} {
		got := start(t, home, args...)
		if got.code != 2 || !strings.Contains(got.output, "unknown argument") || !strings.Contains(got.output, "-version") {
			t.Errorf("%v: exit status %d\n%s", args, got.code, got.output)
		}
		if got.engine != 0 || len(files(t, home)) != 0 {
			t.Errorf("%v: %d requests to the container engine, files %v", args, got.engine, files(t, home))
		}
	}
	if got := start(t, home, "--version"); got.code != 0 || !strings.HasPrefix(got.output, "llama-toolchest dev") {
		t.Errorf("--version: exit status %d\n%s", got.code, got.output)
	}
}

// A second start finds the port in use and ends before it touches the
// containers and the files of the first.
func TestPortInUse(t *testing.T) {
	first, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer first.Close()
	home := t.TempDir()
	data := filepath.Join(home, "data")
	// The first server is writing this file.
	partial := filepath.Join(evaluate.LogitsDir(evaluate.EvalDataRoot(data)), "base.kld.partial")
	cfg := filepath.Join(home, "config.yaml")
	if err := os.MkdirAll(filepath.Dir(partial), 0o755); err != nil {
		t.Fatal(err)
	}
	for path, text := range map[string]string{partial: "half", cfg: fmt.Sprintf("listen_addr: %q\ndata_dir: %q\n", first.Addr(), data)} {
		if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	before := files(t, home)
	got := start(t, home, "--config", cfg)
	if got.code != 1 || !strings.Contains(got.output, "failed to open the port") {
		t.Errorf("exit status %d\n%s", got.code, got.output)
	}
	if got.engine != 0 {
		t.Errorf("%d requests to the container engine", got.engine)
	}
	if after := files(t, home); strings.Join(after, " ") != strings.Join(before, " ") {
		t.Errorf("files before %v, after %v", before, after)
	}
}
