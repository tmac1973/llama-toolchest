// Package containerrun runs one instance's program as a container, with the
// life cycle process.Supervisor gives a child process: start, a health
// check, logs, stop, and a report when it ends. process.Instances holds it
// like a supervisor, so a generation backend that ships as an image is
// started, stopped, evicted and logged like one that ships as a binary.
package containerrun

import (
	"context"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/tmac1973/llama-toolchest/internal/broadcast"
	"github.com/tmac1973/llama-toolchest/internal/containerapi"
	"github.com/tmac1973/llama-toolchest/internal/process"
)

// Default timings.
const (
	defaultHealthInterval = 2 * time.Second
	defaultHealthTimeout  = 5 * time.Minute
	defaultStopTimeout    = 30 * time.Second
	// logDrainTimeout is how long the last log lines may take to arrive
	// after the container ended; they usually hold the error.
	logDrainTimeout = 2 * time.Second
	// removeTimeout bounds removing an ended container.
	removeTimeout = 30 * time.Second
)

// Engine is the part of the container engine API a Runner uses.
// *containerapi.Client implements it; tests use a fake.
type Engine interface {
	containerapi.ImagePuller
	Create(ctx context.Context, spec containerapi.CreateSpec) (string, error)
	Start(ctx context.Context, id string) error
	Stop(ctx context.Context, id string, timeout time.Duration) error
	Wait(ctx context.Context, id string) (int, error)
	Remove(ctx context.Context, id string, force bool) error
	Logs(ctx context.Context, id string, follow bool, since time.Time) (<-chan string, error)
}

var _ Engine = (*containerapi.Client)(nil)

// Config is one start of a container.
type Config struct {
	// Spec is the container to create. Its Name is removed first if a
	// container of that name is left from an earlier run.
	Spec containerapi.CreateSpec
	// HealthURL is polled until it answers 200; the instance is
	// "running" from then on. The time to pull the image does not count
	// toward HealthTimeout.
	HealthURL string
	// HealthReady, when set, reads a 200 answer's body: true when the
	// program is ready, false to keep polling, an error when it failed
	// to start (the container is then stopped). Without it, any 200
	// answer means ready.
	HealthReady func(body []byte) (bool, error)
	// Started, when set, is called once when the container has started, and
	// returns the HealthURL, for a server whose address is not known before.
	// An error ends the start.
	Started        func(ctx context.Context, id string) (healthURL string, err error)
	HealthInterval time.Duration
	HealthTimeout  time.Duration
	// StopTimeout is how long the engine waits after SIGTERM before it
	// kills the container.
	StopTimeout time.Duration

	// OnReady and OnExit, when set, are called once for this start, as
	// process.SupervisorConfig describes.
	OnReady func()
	OnExit  func(process.ExitInfo)
	// ErrorHint, when set, may add a sentence on what to do to an error
	// the engine gave when it created or started the container; "" adds
	// nothing.
	ErrorHint func(error) string
}

// explain adds ErrorHint's sentence to err.
func (c Config) explain(err error) error {
	if c.ErrorHint != nil {
		if hint := c.ErrorHint(err); hint != "" {
			return fmt.Errorf("%w; %s", err, hint)
		}
	}
	return err
}

func (c Config) withDefaults() Config {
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

// Runner runs one instance's container. It satisfies process.Starter, so
// process.StartWith can hold it.
type Runner struct {
	// label starts the "==> ..." log lines and, in lower case, error
	// messages, e.g. "ACE Music".
	label string
	eng   Engine

	mu     sync.Mutex
	status process.Status
	cur    *run

	logs *broadcast.Broadcaster[string]
}

var _ process.Starter[Config] = (*Runner)(nil)

// run is one start of the container.
type run struct {
	cfg    Config
	ctx    context.Context
	cancel context.CancelFunc
	// id is the container's ID once it is created.
	id string
	// stopping is set by Stop, so the end is not taken for a failure.
	stopping bool
	// done closes once the container is gone and OnExit has run.
	done chan struct{}
}

// New returns a stopped runner that keeps the last logHistory log lines
// for new subscribers.
func New(label string, eng Engine, logHistory int) *Runner {
	return &Runner{
		label:  label,
		eng:    eng,
		status: process.Status{State: process.StateStopped},
		logs:   broadcast.New[string](logHistory, 256),
	}
}

func (r *Runner) noun() string { return strings.ToLower(r.label) }

// hideKeys takes the API keys in a container's environment out of its log.
// Strata writes its settings, with the key, into the log when its engine
// stops, and a user can copy the log into a bug report.
func hideKeys(env []string) *strings.Replacer {
	var pairs []string
	for _, e := range env {
		if name, value, _ := strings.Cut(e, "="); strings.HasSuffix(name, "API_KEY") && value != "" {
			pairs = append(pairs, value, "(hidden)")
		}
	}
	return strings.NewReplacer(pairs...)
}

func (r *Runner) broadcast(line string) { r.logs.Broadcast(line) }

// Start pulls the image if needed and starts the container, in the
// background: it returns once the start is under way.
func (r *Runner) Start(cfg Config) error {
	cfg = cfg.withDefaults()
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.status.State == process.StateStarting || r.status.State == process.StateRunning {
		return fmt.Errorf("%s already %s", r.noun(), r.status.State)
	}
	r.logs.ClearHistory()
	ctx, cancel := context.WithCancel(context.Background())
	cur := &run{cfg: cfg, ctx: ctx, cancel: cancel, done: make(chan struct{})}
	r.cur = cur
	r.status = process.Status{State: process.StateStarting, StartedAt: time.Now()}
	go r.launch(cur)
	slog.Info("container starting", "name", cfg.Spec.Name, "image", cfg.Spec.Image)
	return nil
}

// launch runs one start from the pull to the container's end.
func (r *Runner) launch(cur *run) {
	spec := cur.cfg.Spec
	code, err := -1, error(nil)
	defer func() { r.end(cur, code, err) }()

	if err = containerapi.EnsureImage(cur.ctx, r.eng, spec.Image, r.broadcast); err != nil {
		return
	}
	// A crash or a killed toolchest can leave a container of this name.
	if rmErr := r.eng.Remove(cur.ctx, spec.Name, true); rmErr != nil {
		slog.Warn("removing a leftover container", "name", spec.Name, "error", rmErr)
	}
	id, cerr := r.eng.Create(cur.ctx, spec)
	if cerr != nil {
		err = cur.cfg.explain(fmt.Errorf("create container: %w", cerr))
		return
	}
	r.mu.Lock()
	cur.id = id
	stopping := cur.stopping
	r.mu.Unlock()
	if stopping {
		return
	}

	if serr := r.eng.Start(cur.ctx, id); serr != nil {
		err = cur.cfg.explain(fmt.Errorf("start container: %w", serr))
		return
	}
	r.broadcast("==> " + r.label + " container started")
	// Follow the log after the start: Docker and Podman both end the stream
	// of a container that has not started. It has every line so far.
	logsDone := make(chan struct{})
	if ch, lerr := r.eng.Logs(cur.ctx, id, true, time.Time{}); lerr == nil {
		go func() {
			defer close(logsDone)
			hide := hideKeys(spec.Env)
			for line := range ch {
				r.broadcast(hide.Replace(line))
			}
		}()
	} else {
		close(logsDone)
		r.broadcast("==> cannot read the container's log: " + lerr.Error())
	}
	go r.pollHealth(cur)

	code, err = r.eng.Wait(cur.ctx, id)
	if err == nil && code != 0 {
		err = fmt.Errorf("exit status %d", code)
	}
	select {
	case <-logsDone:
	case <-time.After(logDrainTimeout):
	}
}

// end records how a start ended, removes the container, and calls
// OnExit.
func (r *Runner) end(cur *run, code int, err error) {
	r.mu.Lock()
	stopped := cur.stopping
	if stopped {
		// An aborted pull or a cancelled wait is the stop, not a fault.
		err = nil
	}
	if r.cur == cur && !stopped {
		switch {
		case r.status.State == process.StateFailed:
			// The health check failed and stopped it; keep that reason.
		case err != nil:
			r.status.State = process.StateFailed
			r.status.Error = err.Error()
			r.broadcast(fmt.Sprintf("==> %s exited with error: %v", r.label, err))
		default:
			r.status.State = process.StateStopped
			r.broadcast("==> " + r.label + " exited normally")
		}
		r.status.HealthOK = false
	}
	id := cur.id
	r.mu.Unlock()

	if id != "" {
		ctx, cancel := context.WithTimeout(context.Background(), removeTimeout)
		if rmErr := r.eng.Remove(ctx, id, true); rmErr != nil {
			slog.Warn("removing an ended container", "name", cur.cfg.Spec.Name, "error", rmErr)
		}
		cancel()
	}
	cur.cancel()
	if cur.cfg.OnExit != nil {
		cur.cfg.OnExit(process.ExitInfo{Err: err, Status: code, Stopped: stopped, Lines: r.logs.History()})
	}
	close(cur.done)
}

// pollHealth waits for the health URL to answer 200. On timeout the
// instance fails and its container is stopped.
func (r *Runner) pollHealth(cur *run) {
	cfg := cur.cfg
	if cfg.Started != nil {
		r.mu.Lock()
		id := cur.id
		r.mu.Unlock()
		var err error
		if cfg.HealthURL, err = cfg.Started(cur.ctx, id); cur.ctx.Err() != nil {
			return // stopped
		} else if err != nil {
			r.failStart(cur, err.Error(), "==> "+r.label+" failed to start: "+err.Error()+"; stopping it")
			return
		}
	}
	client := &http.Client{Timeout: 2 * time.Second}
	deadline := time.Now().Add(cfg.HealthTimeout)
	for time.Now().Before(deadline) {
		select {
		case <-cur.ctx.Done():
			return
		case <-time.After(cfg.HealthInterval):
		}
		if !r.starting(cur) {
			return
		}
		resp, err := client.Get(cfg.HealthURL)
		if err != nil {
			continue
		}
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
		resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			continue
		}
		if cfg.HealthReady != nil {
			ready, err := cfg.HealthReady(body)
			if err != nil {
				r.failStart(cur, err.Error(), "==> "+r.label+" failed to start: "+err.Error()+"; stopping it")
				return
			}
			if !ready {
				continue
			}
		}
		r.mu.Lock()
		if r.cur != cur || r.status.State != process.StateStarting {
			r.mu.Unlock()
			return
		}
		r.status.State = process.StateRunning
		r.status.HealthOK = true
		r.mu.Unlock()
		r.broadcast("==> " + r.label + " health check passed — ready")
		if cfg.OnReady != nil {
			cfg.OnReady()
		}
		return
	}

	r.failStart(cur, "health check timeout", "==> "+r.label+" did not answer its health check in time; stopping it")
}

// failStart marks a start that is still starting as failed with msg,
// logs line, and stops the container.
func (r *Runner) failStart(cur *run, msg, line string) {
	cfg := cur.cfg
	r.mu.Lock()
	if r.cur != cur || r.status.State != process.StateStarting {
		r.mu.Unlock()
		return
	}
	r.status.State = process.StateFailed
	r.status.Error = msg
	id := cur.id
	r.mu.Unlock()
	r.broadcast(line)
	ctx, cancel := context.WithTimeout(context.Background(), cfg.StopTimeout+removeTimeout)
	defer cancel()
	if err := r.eng.Stop(ctx, id, cfg.StopTimeout); err != nil {
		slog.Warn("stopping a container that failed its health check", "name", cfg.Spec.Name, "error", err)
	}
}

func (r *Runner) starting(cur *run) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.cur == cur && r.status.State == process.StateStarting
}

// Stop stops the container (or the pull before it) and waits until the
// container is gone.
func (r *Runner) Stop() error {
	r.mu.Lock()
	cur := r.cur
	if cur == nil || (r.status.State != process.StateStarting && r.status.State != process.StateRunning) {
		r.mu.Unlock()
		return fmt.Errorf("%s not running", r.noun())
	}
	cur.stopping = true
	id := cur.id
	timeout := cur.cfg.StopTimeout
	r.mu.Unlock()

	if id != "" {
		// SIGTERM, then SIGKILL after the timeout: the program ends
		// cleanly when it can.
		ctx, cancel := context.WithTimeout(context.Background(), timeout+removeTimeout)
		if err := r.eng.Stop(ctx, id, timeout); err != nil && !containerapi.IsNotFound(err) {
			slog.Warn("stopping a container", "name", cur.cfg.Spec.Name, "error", err)
		}
		cancel()
	}
	// Cancel the run in every case: it aborts a pull, a container that
	// was created but not started yet does not start, and launch's Wait
	// returns. end then removes the container, by force.
	cur.cancel()
	select {
	case <-cur.done:
	case <-time.After(timeout + 2*removeTimeout):
		cur.cancel()
		<-cur.done
	}

	r.mu.Lock()
	if r.cur == cur {
		r.status = process.Status{State: process.StateStopped}
	}
	r.mu.Unlock()
	r.broadcast("==> " + r.label + " stopped")
	slog.Info("container stopped", "name", cur.cfg.Spec.Name)
	return nil
}

// GetStatus returns the instance's state.
func (r *Runner) GetStatus() process.Status {
	r.mu.Lock()
	defer r.mu.Unlock()
	st := r.status
	if st.State == process.StateRunning && !st.StartedAt.IsZero() {
		st.Uptime = time.Since(st.StartedAt).Truncate(time.Second).String()
	}
	return st
}

// IsRunning reports whether the container has passed its health check.
func (r *Runner) IsRunning() bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.status.State == process.StateRunning
}

// PID is always 0: the container's processes are not toolchest's
// children, and in a container install they are not even visible.
func (r *Runner) PID() int { return 0 }

// WaitRunning blocks until the container passes its health check, stops
// or fails, or ctx ends.
func (r *Runner) WaitRunning(ctx context.Context) error {
	for {
		r.mu.Lock()
		state, reason := r.status.State, r.status.Error
		r.mu.Unlock()
		switch state {
		case process.StateRunning:
			return nil
		case process.StateStopped:
			return fmt.Errorf("%s stopped before it was ready", r.noun())
		case process.StateFailed:
			if reason == "" {
				reason = "unknown error"
			}
			return fmt.Errorf("%s failed to start: %s", r.noun(), reason)
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(500 * time.Millisecond):
		}
	}
}

// Subscribe returns a channel of log lines, starting with the history.
func (r *Runner) Subscribe() chan string { return r.logs.Subscribe() }

// Unsubscribe removes a log subscriber.
func (r *Runner) Unsubscribe(ch chan string) { r.logs.Unsubscribe(ch) }

// RecentLogs returns the log lines since the last start, oldest first.
func (r *Runner) RecentLogs() []string { return r.logs.History() }
