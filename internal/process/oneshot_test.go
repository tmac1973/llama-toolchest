package process

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"slices"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/tmac1973/llama-toolchest/internal/testutil"
)

// oneShot is a program that does one piece of work and ends. Its address
// fails the test when something asks it: a one-shot program has no health
// check.
func oneShot(t *testing.T, body string) SupervisorConfig {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
		t.Error("a one-shot program got a health request")
	}))
	t.Cleanup(srv.Close)
	return SupervisorConfig{
		Name: "fake", BinaryPath: fakeProgram(t, body), Env: os.Environ(), OneShot: true,
		HealthURL: srv.URL, HealthInterval: time.Millisecond, StopTimeout: 5 * time.Second,
		OnReady: func() { t.Error("OnReady was called for a one-shot program") },
	}
}

func TestOneShotStates(t *testing.T) {
	for name, tc := range map[string]struct {
		body   string
		state  string
		reason string
		status int
	}{
		"exit 0": {"echo done", StateStopped, "", 0},
		"exit 1": {"echo cannot read the mesh\nexit 1", StateFailed, "exit status 1", 1},
	} {
		t.Run(name, func(t *testing.T) {
			s := NewSupervisor("Fake", 50)
			exited := make(chan ExitInfo, 1)
			cfg := oneShot(t, "sleep 0.1\n"+tc.body)
			cfg.OnExit = func(i ExitInfo) { exited <- i }
			if err := s.Start(cfg); err != nil {
				t.Fatal(err)
			}
			// Running at once, with the PID that the memory reading uses.
			if st := s.GetStatus(); st.State != StateRunning || st.PID == 0 || !s.IsRunning() {
				t.Errorf("status after Start = %+v, want running", st)
			}
			info := <-exited
			if info.Stopped || info.Status != tc.status {
				t.Errorf("exit = %+v, want status %d", info, tc.status)
			}
			// The state is set before OnExit, so a caller that waits for the
			// end can start the next program.
			if st := s.GetStatus(); st.State != tc.state || st.Error != tc.reason {
				t.Errorf("status after the end = %+v, want %s %q", st, tc.state, tc.reason)
			}
			if s.PID() != 0 {
				t.Error("PID() != 0 after the end")
			}
		})
	}
}

// Stop returns only after OnExit has run, and until then the program
// counts as running: a start in between is refused.
func TestOneShotStopWaitsForOnExit(t *testing.T) {
	s := NewSupervisor("Fake", 50)
	entered, release := make(chan ExitInfo, 1), make(chan struct{})
	cfg := oneShot(t, "exec sleep 30")
	cfg.OnExit = func(i ExitInfo) {
		entered <- i
		<-release
	}
	if err := s.Start(cfg); err != nil {
		t.Fatal(err)
	}
	stopped := make(chan error, 1)
	go func() { stopped <- s.Stop() }()
	if info := <-entered; !info.Stopped {
		t.Errorf("exit = %+v, want stopped", info)
	}
	if err := s.Start(oneShot(t, "exit 0")); err == nil {
		t.Error("a start while the stop was under way was not refused")
	}
	select {
	case <-stopped:
		t.Error("Stop returned before OnExit")
	case <-time.After(50 * time.Millisecond):
	}
	close(release)
	if err := <-stopped; err != nil {
		t.Fatal(err)
	}
	if st := s.GetStatus(); st.State != StateStopped {
		t.Errorf("state after Stop = %q", st.State)
	}
}

// The program ends by itself just as Stop is called, and the next one
// starts before Stop is done. Stop leaves the new program alone.
func TestStopLeavesTheNextProgramAlone(t *testing.T) {
	s := NewSupervisor("Fake", 50)
	release := make(chan struct{})
	first := oneShot(t, "exit 0")
	first.OnExit = func(ExitInfo) { <-release }
	if err := s.Start(first); err != nil {
		t.Fatal(err)
	}
	testutil.WaitFor(t, "the first program to end", func() bool { return !s.IsRunning() })

	stopped := make(chan error, 1)
	go func() { stopped <- s.Stop() }()
	testutil.WaitFor(t, "Stop to take the first program", func() bool {
		s.mu.Lock()
		defer s.mu.Unlock()
		return s.stopping != nil
	})
	if err := s.Start(oneShot(t, "exec sleep 30")); err != nil {
		t.Fatal(err)
	}
	pid := s.PID()
	close(release)
	if err := <-stopped; err != nil {
		t.Fatal(err)
	}
	if st := s.GetStatus(); st.State != StateRunning || st.PID != pid || pid == 0 {
		t.Errorf("status of the second program = %+v, want running with PID %d", st, pid)
	}
	if logs := s.RecentLogs(); slices.Contains(logs, "==> Fake stopped") {
		t.Errorf("the second program's log = %q", logs)
	}
	// It can still be stopped.
	if err := s.Stop(); err != nil {
		t.Fatal(err)
	}
	if st := s.GetStatus(); st.State != StateStopped {
		t.Errorf("state after the second Stop = %q", st.State)
	}
}

// The same with real timing: programs that end at any moment around the
// Stop, from several callers, and a start as soon as one is possible.
func TestOneShotStopAndStartRace(t *testing.T) {
	m := NewInstances(50)
	short, long := oneShot(t, "exit 0"), oneShot(t, "exec sleep 30")
	rounds := 60
	if testing.Short() {
		rounds = 10
	}
	for i := range rounds {
		var exits atomic.Int32
		ended := make(chan struct{}, 1)
		short.OnExit = func(ExitInfo) { exits.Add(1); ended <- struct{}{} }
		if err := m.Start("rig", "Fake", short); err != nil {
			t.Fatalf("round %d: %v", i, err)
		}
		var wg sync.WaitGroup
		for n := range 3 {
			wg.Go(func() {
				time.Sleep(time.Duration(i*n) * 40 * time.Microsecond)
				if m.PID("rig") == 0 {
					return
				}
				if err := m.Stop("rig"); err != nil && err.Error() != "fake not running" {
					t.Error(err)
				}
			})
		}
		<-ended
		wg.Wait()
		if n := exits.Load(); n != 1 {
			t.Fatalf("round %d: OnExit ran %d times", i, n)
		}
		if m.IsActive("rig") {
			t.Fatalf("round %d: still active: %+v", i, m.Status("rig"))
		}

		long.OnExit = nil
		if err := m.Start("rig", "Fake", long); err != nil {
			t.Fatalf("round %d: %v", i, err)
		}
		if st := m.Status("rig"); st.State != StateRunning {
			t.Fatalf("round %d: the next program is %s", i, fmt.Sprint(st))
		}
		if err := m.Stop("rig"); err != nil {
			t.Fatal(err)
		}
	}
}
