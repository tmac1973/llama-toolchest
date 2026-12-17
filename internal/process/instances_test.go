package process

import (
	"context"
	"testing"
)

// An instance that never ran reads as stopped, with no logs and nothing
// to stop, wait for or forget.
func TestInstancesNeverRun(t *testing.T) {
	m := NewInstances(10)
	if st := m.Status("x"); st.State != StateStopped {
		t.Errorf("Status = %q, want stopped", st.State)
	}
	if m.IsActive("x") || m.IsRunning("x") || m.PID("x") != 0 {
		t.Error("a never-run instance reads as active, running or with a PID")
	}
	if m.Subscribe("x") != nil || m.RecentLogs("x") != nil {
		t.Error("a never-run instance has logs")
	}
	if err := m.Stop("x"); err != nil {
		t.Errorf("Stop: %v", err)
	}
	if err := m.WaitRunning(context.Background(), "x"); err != nil {
		t.Errorf("WaitRunning: %v", err)
	}
	m.Forget("x")
	m.StopAll()
}

// fakeRunner is a Runner started with a string config.
type fakeRunner struct {
	state   string
	started []string
}

func (f *fakeRunner) Start(cfg string) error {
	f.started = append(f.started, cfg)
	f.state = StateRunning
	return nil
}
func (f *fakeRunner) GetStatus() Status                 { return Status{State: f.state} }
func (f *fakeRunner) IsRunning() bool                   { return f.state == StateRunning }
func (f *fakeRunner) PID() int                          { return 0 }
func (f *fakeRunner) Stop() error                       { f.state = StateStopped; return nil }
func (f *fakeRunner) WaitRunning(context.Context) error { return nil }
func (f *fakeRunner) Subscribe() chan string            { return nil }
func (f *fakeRunner) Unsubscribe(chan string)           {}
func (f *fakeRunner) RecentLogs() []string              { return nil }

// StartWith keeps an instance's runner between starts, and replaces a
// stopped runner of another kind, but not an active one.
func TestStartWithRunners(t *testing.T) {
	m := NewInstances(10)
	made := 0
	create := func() Starter[string] { made++; return &fakeRunner{state: StateStopped} }

	if err := StartWith(m, "x", create, "one"); err != nil {
		t.Fatal(err)
	}
	if !m.IsRunning("x") || m.PID("x") != 0 {
		t.Error("the fake runner is not running, or has a PID")
	}
	m.Stop("x")
	if err := StartWith(m, "x", create, "two"); err != nil {
		t.Fatal(err)
	}
	if made != 1 {
		t.Errorf("made %d runners, want 1: the runner is kept between starts", made)
	}
	if got := m.existing("x").(*fakeRunner).started; len(got) != 2 || got[1] != "two" {
		t.Errorf("starts = %v, want [one two]", got)
	}

	// An active runner of another kind blocks a start.
	err := m.Start("x", "Test", SupervisorConfig{BinaryPath: "/bin/true"})
	if err == nil {
		t.Fatal("Start replaced an active runner of another kind")
	}
	if m.BinaryPath("x") != "" {
		t.Error("BinaryPath answers for a runner that is not a supervisor")
	}

	// A stopped one is replaced.
	m.Stop("x")
	sleep := SupervisorConfig{BinaryPath: "/bin/sleep", Args: []string{"30"}, HealthURL: "http://127.0.0.1:1/"}
	if err := m.Start("x", "Test", sleep); err != nil {
		t.Fatalf("Start after the other runner stopped: %v", err)
	}
	defer m.StopAll()
	if _, ok := m.existing("x").(*Supervisor); !ok {
		t.Error("the stopped fake runner was not replaced by a supervisor")
	}
	if m.BinaryPath("x") != "/bin/sleep" {
		t.Errorf("BinaryPath = %q", m.BinaryPath("x"))
	}
}
