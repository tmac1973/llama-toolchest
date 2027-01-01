package process

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/tmac1973/llama-toolchest/internal/testutil"
)

// fakeProgram writes a shell script to a temp dir and returns its path.
func fakeProgram(t *testing.T, body string) string {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("shell-script fakes need a unix shell")
	}
	path := filepath.Join(t.TempDir(), "fake")
	if err := os.WriteFile(path, []byte("#!/bin/sh\n"+body+"\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	return path
}

func testConfig(t *testing.T, body string) SupervisorConfig {
	return SupervisorConfig{
		Name:           "fake",
		BinaryPath:     fakeProgram(t, body),
		Env:            os.Environ(),
		HealthURL:      testutil.HealthServer(t, nil) + "/health",
		HealthInterval: 20 * time.Millisecond,
		HealthTimeout:  5 * time.Second,
		StopTimeout:    5 * time.Second,
	}
}

func TestSupervisorStartRunStop(t *testing.T) {
	s := NewSupervisor("Fake", 50)
	logs := s.Subscribe()
	defer s.Unsubscribe(logs)

	if err := s.Start(testConfig(t, "echo hello from fake\nexec sleep 30")); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := s.WaitRunning(ctx); err != nil {
		t.Fatalf("WaitRunning: %v", err)
	}
	if s.PID() == 0 {
		t.Error("PID() = 0 while running")
	}

	testutil.WaitFor(t, "the fake's output line", func() bool {
		select {
		case line := <-logs:
			return line == "hello from fake"
		default:
			return false
		}
	})

	if err := s.Stop(); err != nil {
		t.Fatalf("Stop: %v", err)
	}
	if st := s.GetStatus(); st.State != StateStopped {
		t.Errorf("state after Stop = %q, want %q", st.State, StateStopped)
	}
	if s.PID() != 0 {
		t.Error("PID() != 0 after Stop")
	}
	if !slices.Contains(s.RecentLogs(), "==> Fake stopped") {
		t.Errorf("logs %q lack the stop line", s.RecentLogs())
	}
}

// A program that ignores SIGTERM is killed once StopTimeout passes.
func TestSupervisorKillsAfterStopTimeout(t *testing.T) {
	s := NewSupervisor("Fake", 50)
	cfg := testConfig(t, "trap '' TERM\necho ready\nwhile true; do sleep 0.1; done")
	cfg.StopTimeout = 300 * time.Millisecond
	if err := s.Start(cfg); err != nil {
		t.Fatal(err)
	}
	testutil.WaitFor(t, "the fake to start", s.IsRunning)
	// Only then does the script ignore SIGTERM.
	testutil.WaitFor(t, "the fake to print ready", func() bool {
		return slices.Contains(s.RecentLogs(), "ready")
	})

	start := time.Now()
	if err := s.Stop(); err != nil {
		t.Fatalf("Stop: %v", err)
	}
	if took := time.Since(start); took < cfg.StopTimeout {
		t.Errorf("Stop returned after %v, before StopTimeout %v: SIGTERM was not ignored", took, cfg.StopTimeout)
	}
	if st := s.GetStatus(); st.State != StateStopped {
		t.Errorf("state after Stop = %q, want %q", st.State, StateStopped)
	}
}

// A program that exits before it is ready leaves the state "failed", with
// its last output still readable.
func TestSupervisorEarlyExitFails(t *testing.T) {
	s := NewSupervisor("Fake", 50)
	cfg := testConfig(t, "echo cannot open model file\nexit 3")
	cfg.HealthURL = "http://127.0.0.1:1/health" // never answers
	if err := s.Start(cfg); err != nil {
		t.Fatal(err)
	}

	err := s.WaitRunning(context.Background())
	if err == nil || !strings.Contains(err.Error(), "fake failed to start") {
		t.Fatalf("WaitRunning: %v, want a failure", err)
	}
	if st := s.GetStatus(); st.State != StateFailed || !strings.Contains(st.Error, "exit status 3") {
		t.Errorf("status = %+v, want failed with exit status 3", st)
	}
	testutil.WaitFor(t, "the fake's output in RecentLogs", func() bool {
		return slices.Contains(s.RecentLogs(), "cannot open model file")
	})
}

// OnReady and OnExit report each start once: a crash, a stop that was
// asked for, and a program a signal ended, each with its last lines.
func TestSupervisorHooks(t *testing.T) {
	run := func(body string, stop bool) (ready bool, info ExitInfo) {
		t.Helper()
		s := NewSupervisor("Fake", 50)
		cfg := testConfig(t, body)
		readyCh, exitCh := make(chan struct{}, 1), make(chan ExitInfo, 1)
		cfg.OnReady = func() { readyCh <- struct{}{} }
		cfg.OnExit = func(i ExitInfo) { exitCh <- i }
		if err := s.Start(cfg); err != nil {
			t.Fatal(err)
		}
		if stop {
			<-readyCh
			ready = true
			if err := s.Stop(); err != nil {
				t.Fatal(err)
			}
		}
		select {
		case info = <-exitCh:
		case <-time.After(5 * time.Second):
			t.Fatal("OnExit was not called")
		}
		select {
		case <-readyCh:
			ready = true
		default:
		}
		return ready, info
	}

	_, crash := run("echo CUDA error: an illegal memory access\nexit 3", false)
	if crash.Err == nil || crash.Status != 3 || crash.Stopped || !slices.Contains(crash.Lines, "CUDA error: an illegal memory access") {
		t.Errorf("crash: %+v", crash)
	}
	ready, stopped := run("exec sleep 30", true)
	if !ready || !stopped.Stopped {
		t.Errorf("stop: ready %v, %+v", ready, stopped)
	}
	_, killed := run("kill -9 $$", false)
	if killed.Status != 137 || killed.Stopped {
		t.Errorf("SIGKILL: %+v", killed)
	}
}

// The log says how a program ended: "stopped" when Stop asked for it,
// however the program reacts, and "exited" only when it ended by itself. The
// engine notes count router stops and router exits by these lines.
func TestSupervisorLogsStopAndExitApart(t *testing.T) {
	onTerm := func(action string) string {
		return "trap '" + action + "' TERM\necho ready\nwhile true; do sleep 0.05; done"
	}
	for name, tc := range map[string]struct {
		body string
		stop bool
		want string
	}{
		"stop, clean exit":       {onTerm("exit 0"), true, "==> Fake stopped"},
		"stop, error status":     {onTerm("exit 3"), true, "==> Fake stopped"},
		"stop, ends by signal":   {"echo ready\nexec sleep 30", true, "==> Fake stopped"},
		"stop, has to be killed": {onTerm(""), true, "==> Fake stopped"},
		"own clean exit":         {"echo ready\nexit 0", false, "==> Fake exited normally"},
		"own error":              {"echo ready\nexit 3", false, "==> Fake exited with error: exit status 3"},
	} {
		t.Run(name, func(t *testing.T) {
			s := NewSupervisor("Fake", 50)
			exited := make(chan ExitInfo, 1)
			cfg := testConfig(t, tc.body)
			cfg.StopTimeout = 300 * time.Millisecond
			cfg.OnExit = func(i ExitInfo) { exited <- i }
			if err := s.Start(cfg); err != nil {
				t.Fatal(err)
			}
			// Only then is the signal handler of the script in place.
			testutil.WaitFor(t, "the fake to print ready", func() bool {
				return slices.Contains(s.RecentLogs(), "ready")
			})
			if tc.stop {
				if err := s.Stop(); err != nil {
					t.Fatal(err)
				}
			}
			select {
			case <-exited:
			case <-time.After(5 * time.Second):
				t.Fatal("OnExit was not called")
			}

			var got []string
			for _, line := range s.RecentLogs() {
				if line == "==> Fake stopped" || strings.HasPrefix(line, "==> Fake exited") {
					got = append(got, line)
				}
			}
			if !slices.Equal(got, []string{tc.want}) {
				t.Errorf("log lines = %q, want only %q", got, tc.want)
			}
			if st := s.GetStatus(); tc.stop && (st.State != StateStopped || st.Error != "") {
				t.Errorf("status after Stop = %+v, want stopped without an error", st)
			}
		})
	}
}

func TestSupervisorStartTwiceRefused(t *testing.T) {
	s := NewSupervisor("Fake", 50)
	cfg := testConfig(t, "exec sleep 30")
	if err := s.Start(cfg); err != nil {
		t.Fatal(err)
	}
	defer s.Stop()

	if err := s.Start(cfg); err == nil || !strings.Contains(err.Error(), "fake already") {
		t.Fatalf("second Start: %v, want an 'already' error", err)
	}
}

func TestSupervisorStopWhenNotRunning(t *testing.T) {
	err := NewManager().Stop()
	if err == nil || err.Error() != "router not running" {
		t.Fatalf("Stop on a fresh Manager: %v, want %q", err, "router not running")
	}
}

func TestBuildEnvAddsLibraryPathAndCUDAOrder(t *testing.T) {
	env := BuildEnv("/opt/builds/b1", []string{"HIP_VISIBLE_DEVICES=1"})
	if n, last := countCUDAOrder(env); n != 1 || last == "" {
		t.Errorf("CUDA_DEVICE_ORDER entries = %d (%q), want exactly one", n, last)
	}
	if !slices.Contains(env, "HIP_VISIBLE_DEVICES=1") && os.Getenv("HIP_VISIBLE_DEVICES") == "" {
		t.Errorf("extra HIP_VISIBLE_DEVICES=1 missing from %v", env)
	}
	found := false
	for _, kv := range env {
		if strings.Contains(kv, "/opt/builds/b1") {
			found = true
		}
	}
	if !found {
		t.Errorf("binary dir missing from the library path in %v", env)
	}
}
