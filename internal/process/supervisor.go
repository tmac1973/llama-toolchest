package process

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/exec"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/tmac1973/llama-toolchest/internal/broadcast"
	"github.com/tmac1973/llama-toolchest/internal/libpath"
)

// Default timings for a supervised process.
const (
	// outputWaitDelay is how long Wait keeps copying output after the
	// program has exited, for a child process still holding it open.
	outputWaitDelay = 2 * time.Second

	defaultHealthInterval = 2 * time.Second
	defaultHealthTimeout  = 5 * time.Minute
	defaultStopTimeout    = 30 * time.Second
)

// SupervisorConfig describes one program run by a Supervisor.
type SupervisorConfig struct {
	// Name identifies the program in the service log, e.g.
	// "llama-server router" or "sd-server:ming-image".
	Name       string
	BinaryPath string
	Args       []string
	// Env is the complete child environment; see BuildEnv.
	Env     []string
	WorkDir string
	// HealthURL is polled until it answers 200; the process is "running"
	// from then on.
	HealthURL      string
	HealthInterval time.Duration
	HealthTimeout  time.Duration
	StopTimeout    time.Duration
	// OneShot says that the program does one piece of work and ends; it
	// has no health check, and counts as running from its start. The
	// Health fields and OnReady are not used.
	OneShot bool

	// OnReady and OnExit, when set, are called once for this start:
	// OnReady when the health check first passes, OnExit once the
	// program has ended and its last lines are in the log. They run on
	// the supervisor's own goroutines and must not call back into it
	// while holding it up for long. Stop waits for the OnExit of a
	// OneShot program, so that one must not call Stop.
	OnReady func()
	OnExit  func(ExitInfo)
}

// ExitInfo is how a supervised program ended.
type ExitInfo struct {
	// Err is the error the program exited with: nil for exit status 0.
	Err error
	// Status is the exit status, or 128 plus the signal number for a
	// program a signal ended (137 for SIGKILL), as a shell reports it.
	Status int
	// Stopped is true when Stop asked the program to end.
	Stopped bool
	// Lines are the log lines kept for this start, oldest first.
	Lines []string
}

// Supervisor starts one child process, streams its output to log
// subscribers, polls its health endpoint until it is ready, and stops it
// gracefully.
type Supervisor struct {
	// label starts the "==> ..." lines added to the program's log and,
	// in lower case, its error messages, e.g. "Router".
	label string

	mu        sync.Mutex
	cmd       *exec.Cmd
	cancel    context.CancelFunc
	status    Status
	config    *SupervisorConfig
	healthURL string
	done      chan struct{}
	// stopping is the process Stop was asked to end, so its exit is not
	// mistaken for one nobody asked for.
	stopping *exec.Cmd

	logs *broadcast.Broadcaster[string]
}

// NewSupervisor returns a stopped supervisor that keeps the last
// logHistory output lines for new log subscribers. label names the program
// in its log lines and error messages, e.g. "Router".
func NewSupervisor(label string, logHistory int) *Supervisor {
	return &Supervisor{
		label:  label,
		status: Status{State: StateStopped},
		logs:   broadcast.New[string](logHistory, 256),
	}
}

// BuildEnv returns the environment for a child whose binary and shared
// libraries live in binDir: the inherited environment, the library path
// pointed at binDir, CUDA devices in PCI bus order, and the extra
// KEY=VALUE pairs (inherited values win).
func BuildEnv(binDir string, extra []string) []string {
	return applyExtraEnv(pinCUDADeviceOrder(libpath.Prepend(os.Environ(), binDir)), extra)
}

// noun is the lower-case name used in error messages, e.g. "router".
func (s *Supervisor) noun() string {
	return strings.ToLower(s.label)
}

func (c SupervisorConfig) withDefaults() SupervisorConfig {
	if c.HealthInterval <= 0 {
		c.HealthInterval = defaultHealthInterval
	}
	if c.HealthTimeout <= 0 {
		c.HealthTimeout = defaultHealthTimeout
	}
	if c.StopTimeout <= 0 {
		c.StopTimeout = defaultStopTimeout
	}
	return c
}

// Start launches the program described by cfg.
func (s *Supervisor) Start(cfg SupervisorConfig) error {
	cfg = cfg.withDefaults()

	s.mu.Lock()
	defer s.mu.Unlock()

	if s.status.State == StateRunning || s.status.State == StateStarting {
		return fmt.Errorf("%s already %s", s.noun(), s.status.State)
	}

	s.logs.ClearHistory()

	ctx, cancel := context.WithCancel(context.Background())
	cmd := exec.CommandContext(ctx, cfg.BinaryPath, cfg.Args...)
	cmd.Env = cfg.Env
	cmd.Dir = cfg.WorkDir

	// exec copies the output into out, and Wait returns only once the copy
	// is done, so the last lines of a program that dies are not lost. A
	// child process that keeps the output open after the program exits
	// would hold Wait up; WaitDelay ends the copy then.
	out := &lineWriter{emit: s.broadcast}
	cmd.Stdout, cmd.Stderr = out, out
	cmd.WaitDelay = outputWaitDelay

	if err := cmd.Start(); err != nil {
		cancel()
		return fmt.Errorf("start: %w", err)
	}

	done := make(chan struct{})
	s.cmd = cmd
	s.cancel = cancel
	s.config = &cfg
	s.done = done
	s.healthURL = cfg.HealthURL
	s.status = Status{
		State:     StateStarting,
		PID:       cmd.Process.Pid,
		StartedAt: time.Now(),
	}

	go s.monitorProcess(cmd, out, done, cfg)
	if cfg.OneShot {
		s.status.State = StateRunning
	} else {
		go s.pollHealth(cmd, cfg)
	}

	slog.Info("process started", "name", cfg.Name, "pid", cmd.Process.Pid)
	return nil
}

// Stop asks the program to exit (SIGTERM), waits up to StopTimeout, then
// kills it. When the program had already ended by itself and another one
// has started since, that one is left alone.
func (s *Supervisor) Stop() error {
	s.mu.Lock()
	if s.cmd == nil || s.cmd.Process == nil {
		s.mu.Unlock()
		return fmt.Errorf("%s not running", s.noun())
	}
	cmd := s.cmd
	cancel := s.cancel
	done := s.done
	cfg := *s.config
	s.stopping = cmd
	s.mu.Unlock()

	if err := terminate(cmd.Process); err != nil && !errors.Is(err, os.ErrProcessDone) {
		slog.Warn("failed to send SIGTERM", "name", s.label, "error", err)
	}

	select {
	case <-done:
	case <-time.After(cfg.StopTimeout):
		cmd.Process.Kill()
		<-done
	}

	cancel()

	s.mu.Lock()
	if s.cmd == cmd {
		s.status = Status{State: StateStopped}
		s.cmd = nil
		s.cancel = nil
		s.config = nil
		s.broadcast("==> " + s.label + " stopped")
	}
	s.mu.Unlock()

	slog.Info("process stopped", "name", cfg.Name)
	return nil
}

// Restart stops then starts with the current config.
func (s *Supervisor) Restart() error {
	s.mu.Lock()
	cfg := s.config
	s.mu.Unlock()

	if cfg == nil {
		return errors.New("no config to restart with")
	}
	cfgCopy := *cfg

	if err := s.Stop(); err != nil {
		slog.Warn("failed to stop before restart", "name", s.label, "error", err)
	}

	time.Sleep(500 * time.Millisecond)
	return s.Start(cfgCopy)
}

// GetStatus returns the process status.
func (s *Supervisor) GetStatus() Status {
	s.mu.Lock()
	defer s.mu.Unlock()

	st := s.status
	if st.State == StateRunning && !st.StartedAt.IsZero() {
		st.Uptime = time.Since(st.StartedAt).Truncate(time.Second).String()
	}
	return st
}

// IsRunning returns true once the process has passed its health check.
func (s *Supervisor) IsRunning() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.status.State == StateRunning
}

// PID returns the process ID while the process is starting or running,
// and 0 otherwise.
func (s *Supervisor) PID() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.status.State != StateStarting && s.status.State != StateRunning {
		return 0
	}
	return s.status.PID
}

// WaitRunning blocks until the process has passed its first health check
// (IsRunning turns true), the process stops or fails, or ctx ends. This is
// the one meaning of "the process is up" that callers should wait on: a
// passing health ping alone can come before the state flips.
func (s *Supervisor) WaitRunning(ctx context.Context) error {
	for {
		s.mu.Lock()
		state, reason := s.status.State, s.status.Error
		s.mu.Unlock()
		noun := s.noun()

		switch state {
		case StateRunning:
			return nil
		case StateStopped:
			return fmt.Errorf("%s stopped before it was ready", noun)
		case StateFailed:
			if reason == "" {
				reason = "unknown error"
			}
			return fmt.Errorf("%s failed to start: %s", noun, reason)
		}

		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(500 * time.Millisecond):
		}
	}
}

// Subscribe returns a channel that receives log lines, starting with the
// buffered history.
func (s *Supervisor) Subscribe() chan string {
	return s.logs.Subscribe()
}

// Unsubscribe removes a log subscriber.
func (s *Supervisor) Unsubscribe(ch chan string) {
	s.logs.Unsubscribe(ch)
}

// RecentLogs returns the buffered log lines, oldest first. The buffer is
// emptied every time the process starts, so after a restart it holds only
// what the new process has printed.
func (s *Supervisor) RecentLogs() []string {
	return s.logs.History()
}

// ClearLogs discards the buffered log history so it won't be replayed to new subscribers.
func (s *Supervisor) ClearLogs() {
	s.logs.ClearHistory()
}

// CheckHealth pings the health endpoint of the most recently started
// process.
func (s *Supervisor) CheckHealth() bool {
	s.mu.Lock()
	url := s.healthURL
	s.mu.Unlock()

	if url == "" {
		return false
	}

	client := &http.Client{Timeout: 2 * time.Second}
	resp, err := client.Get(url)
	if err != nil {
		return false
	}
	resp.Body.Close()

	healthy := resp.StatusCode == http.StatusOK

	s.mu.Lock()
	s.status.HealthOK = healthy
	s.mu.Unlock()

	return healthy
}

func (s *Supervisor) broadcast(line string) {
	s.logs.Broadcast(line)
}

func (s *Supervisor) monitorProcess(cmd *exec.Cmd, out *lineWriter, done chan struct{}, cfg SupervisorConfig) {
	err := cmd.Wait()
	if errors.Is(err, exec.ErrWaitDelay) {
		// The program exited cleanly; only a child kept its output open.
		err = nil
	}
	out.flush() // a last line without a newline
	if cfg.OneShot {
		// Stop waits for OnExit too. So after a Stop the caller that
		// waits for the program's end has its answer, and until then the
		// state is "running" and no other program can start.
		defer close(done)
	} else {
		close(done)
	}

	s.mu.Lock()
	stopped := s.stopping == cmd
	// After a requested stop, Stop sets the state and logs the "stopped"
	// line. An "exited" line here would read as an exit nobody asked for,
	// and the engine notes would count it as one.
	if s.cmd == cmd && !stopped {
		if err != nil {
			s.status.State = StateFailed
			s.status.Error = err.Error()
			s.broadcast(fmt.Sprintf("==> %s exited with error: %v", s.label, err))
		} else {
			s.status.State = StateStopped
			s.broadcast("==> " + s.label + " exited normally")
		}
		s.status.HealthOK = false
	}
	s.mu.Unlock()

	if cfg.OnExit != nil {
		cfg.OnExit(ExitInfo{Err: err, Status: exitStatus(cmd), Stopped: stopped, Lines: s.logs.History()})
	}
}

// exitStatus is the ended program's exit status, as ExitInfo.Status
// describes it.
func exitStatus(cmd *exec.Cmd) int {
	ps := cmd.ProcessState
	if ps == nil {
		return -1
	}
	if code := ps.ExitCode(); code >= 0 {
		return code
	}
	if ws, ok := ps.Sys().(interface{ Signal() syscall.Signal }); ok {
		return 128 + int(ws.Signal())
	}
	return -1
}

func (s *Supervisor) pollHealth(cmd *exec.Cmd, cfg SupervisorConfig) {
	client := &http.Client{Timeout: 2 * time.Second}
	deadline := time.Now().Add(cfg.HealthTimeout)

	for time.Now().Before(deadline) {
		time.Sleep(cfg.HealthInterval)

		s.mu.Lock()
		if s.cmd != cmd || (s.status.State != StateStarting && s.status.State != StateRunning) {
			s.mu.Unlock()
			return
		}
		s.mu.Unlock()

		resp, err := client.Get(cfg.HealthURL)
		if err != nil {
			continue
		}
		resp.Body.Close()

		if resp.StatusCode == http.StatusOK {
			s.mu.Lock()
			if s.cmd != cmd {
				s.mu.Unlock()
				return
			}
			s.status.State = StateRunning
			s.status.HealthOK = true
			s.mu.Unlock()
			s.broadcast("==> " + s.label + " health check passed — ready")
			if cfg.OnReady != nil {
				cfg.OnReady()
			}
			return
		}
	}

	s.mu.Lock()
	if s.cmd == cmd && s.status.State == StateStarting {
		s.status.State = StateFailed
		s.status.Error = "health check timeout"
	}
	s.mu.Unlock()
}

// maxLogLine is the longest output line kept whole; a longer one is
// emitted in pieces of this size.
const maxLogLine = 256 * 1024

// lineWriter splits a program's output into lines and emits each one. exec
// calls Write from one goroutine at a time, even with Stdout and Stderr
// both set to it.
type lineWriter struct {
	emit func(string)
	buf  []byte
}

func (w *lineWriter) Write(p []byte) (int, error) {
	w.buf = append(w.buf, p...)
	for {
		i := bytes.IndexByte(w.buf, '\n')
		if i < 0 {
			break
		}
		w.line(w.buf[:i])
		w.buf = w.buf[i+1:]
	}
	for len(w.buf) >= maxLogLine {
		w.emit(string(w.buf[:maxLogLine]))
		w.buf = w.buf[maxLogLine:]
	}
	return len(p), nil
}

// line emits one line, in pieces of maxLogLine when it is longer.
func (w *lineWriter) line(b []byte) {
	b = bytes.TrimSuffix(b, []byte("\r"))
	for len(b) > maxLogLine {
		w.emit(string(b[:maxLogLine]))
		b = b[maxLogLine:]
	}
	w.emit(string(b))
}

// flush emits a last line that had no newline. Call it after Wait.
func (w *lineWriter) flush() {
	if len(w.buf) > 0 {
		w.line(w.buf)
		w.buf = nil
	}
}
