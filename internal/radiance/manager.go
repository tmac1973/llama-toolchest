package radiance

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/tmac1973/llama-toolchest/internal/atomicfile"
	"github.com/tmac1973/llama-toolchest/internal/broadcast"
	"github.com/tmac1973/llama-toolchest/internal/containerapi"
	"github.com/tmac1973/llama-toolchest/internal/monitor"
	"github.com/tmac1973/llama-toolchest/internal/process"
	"github.com/tmac1973/llama-toolchest/internal/syncmap"
)

const (
	// stopTimeout is how long a container gets after SIGTERM.
	stopTimeout = 60 * time.Second
	// startTimeout is how long a new server may take to answer
	// readyPath: upstream's healthcheck start period.
	startTimeout = 15 * time.Minute
	// reloadTimeout is how long a server may take to answer a reload. It
	// answers when the changed models are unloaded: each one first gets
	// 30 s (upstream's drain-timeout) to finish its requests, and a large
	// model then takes about 10 s to leave the cards.
	reloadTimeout = 10 * time.Minute
	pollInterval  = 2 * time.Second
	logHistory    = 500
	tailLines     = 20
	// errLines is how many errors of a start a failure message shows. The
	// first ones name the cause.
	errLines = 8
	// logDrainTimeout is how long an exit waits for the log stream to
	// deliver its last lines: the engine can report the exit first, and
	// those lines hold the error for the failure message.
	logDrainTimeout = 2 * time.Second
	// p2pPhrase is in the log line where Radiance says its GPUs reach
	// each other's memory directly.
	p2pPhrase = "reach each other's memory directly"
	// noP2PPhrase is in the log line where Radiance says its GPUs do not.
	// Radiance writes both lines when it loads a model, not when it
	// starts: a server whose models are all cold has said neither yet.
	noP2PPhrase = "no peer-to-peer access between cards"
	// NoP2P is Status.P2P after the noP2PPhrase line.
	NoP2P = "no peer-to-peer"
	// servedFile holds the hash of the config the running container
	// serves; Reload changes it without a new container.
	servedFile = "served.sha256"
	// launchEndTimeout is how long a stop waits for a start it cancelled
	// to end. That takes a moment, unless the engine hangs.
	launchEndTimeout = 90 * time.Second
	// discardTimeout is how long the engine may take to remove the
	// container of an instance that is gone.
	discardTimeout = 30 * time.Second
)

// Status is an instance's state, shaped like a fork instance's.
type Status struct {
	process.Status
	ContainerID string `json:"container_id,omitempty"`
	// P2P is Radiance's line about peer-to-peer GPU memory access, or
	// NoP2P; "" until Radiance loads a model and on one-GPU instances.
	P2P string `json:"p2p,omitempty"`
}

// Manager runs Radiance containers: one per instance, watched through
// the engine's logs and wait calls and Radiance's model list.
type Manager struct {
	eng  Engine
	http *http.Client
	// baseURL is where an instance answers; tests replace it.
	baseURL      func(Instance, Placement) string
	pollInterval time.Duration
	startTimeout time.Duration
	// reloadTimeout is the const; tests shorten it.
	reloadTimeout time.Duration

	mu    sync.Mutex
	insts map[string]*instance

	// fitHook gets each model's fit that a run's log gives (fitlog.go).
	fitHook func(inst Instance, fit Fit)
	// fits carries the log's numbers from one run to the next.
	fits fitMemo

	// pluginTables holds what PluginTable read, and pluginTurns lets it
	// read one at a time, both by image and environment.
	pluginTables syncmap.Map[string, pluginRead]
	pluginTurns  syncmap.Map[string, chan struct{}]
}

// SetFitHook sets the function that gets the KV cache fits read from
// the instances' logs: the most context a model's cache can hold with
// the instance as it ran. Call it before anything starts.
func (m *Manager) SetFitHook(f func(inst Instance, fit Fit)) { m.fitHook = f }

type instance struct {
	logs *broadcast.Broadcaster[string]

	mu     sync.Mutex
	status Status
	run    *run
}

// run is one container's life, from start or adoption to its end.
type run struct {
	inst Instance
	// config is the instance as Radiance last read it: inst at the
	// start, then what a Reload gave it. The log's fits are for it.
	// Guarded by the instance's mu.
	config Instance
	// ctx is for the engine calls of the start, the pull included;
	// cancelStart, which a stop calls, ends it.
	ctx         context.Context
	cancelStart context.CancelFunc
	// launched closes when the start is over: the container is watched,
	// or there is none.
	launched chan struct{}
	// containerID and cancel, which ends the watchers, are set when the
	// container runs. Guarded by the instance's mu.
	containerID string
	cancel      context.CancelFunc
	// stopping is set when the stop was asked for.
	stopping bool
	// tail is the last lines of the log. errs is the first lines of the
	// start that say what is wrong, and moreErrs how many came after them:
	// Radiance can log more than tailLines lines after the error that ends
	// it. Both are empty once it runs. Guarded by the instance's mu.
	tail     []string
	errs     []string
	moreErrs int
	// unfit reads the list of what did not fit in the GPUs. Only
	// followLogs uses it.
	unfit unfitList
}

// NewManager returns a manager with nothing running.
func NewManager(eng Engine) *Manager {
	return &Manager{
		eng:           eng,
		http:          &http.Client{Timeout: 5 * time.Second},
		baseURL:       func(inst Instance, p Placement) string { return p.BaseURL(inst) },
		pollInterval:  pollInterval,
		startTimeout:  startTimeout,
		reloadTimeout: reloadTimeout,
		insts:         map[string]*instance{},
	}
}

func (m *Manager) instance(id string) *instance {
	m.mu.Lock()
	defer m.mu.Unlock()
	in, ok := m.insts[id]
	if !ok {
		in = &instance{logs: broadcast.New[string](logHistory, 256), status: Status{Status: process.Status{State: process.StateStopped}}}
		m.insts[id] = in
	}
	return in
}

func (m *Manager) existing(id string) *instance {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.insts[id]
}

// logf returns a function that writes toolchest's own lines to the
// instance's log.
func (m *Manager) logf(id string) func(string) {
	in := m.instance(id)
	return func(s string) { in.logs.Broadcast("[llama-toolchest] " + s) }
}

// PrepareNetwork creates the Radiance network when missing and connects
// toolchest's own container to it. It is called before each start too,
// since a re-created toolchest container is not on it yet.
func (m *Manager) PrepareNetwork(ctx context.Context, selfName string) error {
	if err := m.eng.EnsureNetwork(ctx, NetworkName); err != nil {
		return fmt.Errorf("create network %s: %w", NetworkName, err)
	}
	if err := m.eng.ConnectNetwork(ctx, NetworkName, selfName); err != nil {
		return fmt.Errorf("connect %s to network %s: %w", selfName, NetworkName, err)
	}
	return nil
}

// Status returns an instance's state; stopped when it never ran.
func (m *Manager) Status(id string) Status {
	in := m.existing(id)
	if in == nil {
		return Status{Status: process.Status{State: process.StateStopped}}
	}
	in.mu.Lock()
	defer in.mu.Unlock()
	st := in.status
	if st.State == process.StateRunning && !st.StartedAt.IsZero() {
		st.Uptime = time.Since(st.StartedAt).Round(time.Second).String()
	}
	return st
}

// IsActive reports whether the instance is starting or running.
func (m *Manager) IsActive(id string) bool {
	st := m.Status(id).State
	return st == process.StateStarting || st == process.StateRunning
}

// Subscribe returns the instance's log lines, starting with its recent
// history.
func (m *Manager) Subscribe(id string) chan string { return m.instance(id).logs.Subscribe() }

// Unsubscribe ends a Subscribe.
func (m *Manager) Unsubscribe(id string, ch chan string) { m.instance(id).logs.Unsubscribe(ch) }

// RecentLogs returns the instance's log history.
func (m *Manager) RecentLogs(id string) []string { return m.instance(id).logs.History() }

// WaitRunning waits until the instance is running, has stopped or
// failed, or ctx ends.
func (m *Manager) WaitRunning(ctx context.Context, id string) error {
	t := time.NewTicker(200 * time.Millisecond)
	defer t.Stop()
	for {
		switch st := m.Status(id); st.State {
		case process.StateRunning:
			return nil
		case process.StateFailed:
			return errors.New(st.Error)
		case process.StateStopped:
			return errors.New("Radiance instance stopped")
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-t.C:
		}
	}
}

// Start runs an instance: pulls its image when needed, writes its
// config, and creates and starts its container. It returns once the
// container runs; the state becomes running when Radiance answers. An
// instance whose plugin set is not there is refused (CheckPluginSet).
func (m *Manager) Start(ctx context.Context, inst Instance, p Placement, gpus []monitor.GPUInfo) error {
	in, r, err := m.begin(ctx, inst, p)
	if err != nil {
		return err
	}
	return m.launch(in, r, p, gpus)
}

// StartAsync is Start that returns once the state is starting; the pull
// and the container start go on in the background, until a Stop cancels
// them. A failure shows in the status.
func (m *Manager) StartAsync(inst Instance, p Placement, gpus []monitor.GPUInfo) error {
	in, r, err := m.begin(context.Background(), inst, p)
	if err != nil {
		return err
	}
	go m.launch(in, r, p, gpus)
	return nil
}

// begin sets an instance starting, refusing one that is active or whose
// plugin set is not there. ctx is for the start's engine calls.
func (m *Manager) begin(ctx context.Context, inst Instance, p Placement) (*instance, *run, error) {
	if err := CheckPluginSet(p.ModelsDir, inst); err != nil {
		return nil, nil, err
	}
	in := m.instance(inst.ID)
	in.mu.Lock()
	if s := in.status.State; s == process.StateStarting || s == process.StateRunning {
		in.mu.Unlock()
		return nil, nil, fmt.Errorf("Radiance instance %s is already %s", inst.ID, s)
	}
	r := &run{inst: inst, config: inst, launched: make(chan struct{})}
	r.ctx, r.cancelStart = context.WithCancel(ctx)
	in.run = r
	in.status = Status{Status: process.Status{State: process.StateStarting, StartedAt: time.Now()}}
	in.mu.Unlock()
	in.logs.ClearHistory()
	return in, r, nil
}

// launch does the engine side of a start begun by begin. When a stop
// cancelled the start, the state is left to the Stop that waits for it.
func (m *Manager) launch(in *instance, r *run, p Placement, gpus []monitor.GPUInfo) error {
	defer close(r.launched)
	defer r.cancelStart()
	cid, err := m.create(r.ctx, r.inst, p, gpus)
	if err != nil {
		in.mu.Lock()
		stopping := r.stopping
		in.mu.Unlock()
		if stopping {
			m.logf(r.inst.ID)("Cancelled the start")
			return fmt.Errorf("Radiance instance %s was stopped while it started", r.inst.ID)
		}
		m.finish(in, r, process.StateFailed, err.Error())
		return err
	}
	in.mu.Lock()
	r.containerID = cid
	if in.run == r {
		in.status.ContainerID = cid
	}
	in.mu.Unlock()
	m.watch(in, r, p, time.Time{})
	return nil
}

// create does the engine side of Start. When ctx ends it leaves no
// container.
func (m *Manager) create(ctx context.Context, inst Instance, p Placement, gpus []monitor.GPUInfo) (string, error) {
	logf := m.logf(inst.ID)
	spec, config, err := BuildSpec(inst, p, gpus)
	if err != nil {
		return "", err
	}
	if p.Mode == PlaceContainer {
		if err := m.PrepareNetwork(ctx, p.SelfName); err != nil {
			return "", err
		}
	}
	if err := EnsureImage(ctx, m.eng, inst.ImageRef(), logf); err != nil {
		return "", err
	}
	if err := SaveConfig(p.DataDir, inst.ID, config); err != nil {
		return "", fmt.Errorf("write config: %w", err)
	}
	if err := m.eng.Remove(ctx, spec.Name, true); err != nil {
		return "", fmt.Errorf("remove old container: %w", err)
	}
	// The end of ctx does not cut the create short: the engine could
	// still make the container, and nothing here would know its ID.
	cid, err := m.eng.Create(context.WithoutCancel(ctx), spec)
	if err != nil {
		return "", fmt.Errorf("create container: %w", err)
	}
	if err = ctx.Err(); err == nil {
		err = m.eng.Start(ctx, cid)
	}
	if err != nil {
		if rerr := m.eng.Remove(context.WithoutCancel(ctx), cid, true); rerr != nil {
			logf("Could not remove container " + spec.Name + ": " + rerr.Error())
		}
		return "", fmt.Errorf("start container: %w", err)
	}
	writeServed(p.DataDir, inst.ID, spec.Labels[LabelConfig])
	logf(fmt.Sprintf("Started container %s (%s) on %s", spec.Name, spec.Image, spec.Labels[LabelGPUs]))
	return cid, nil
}

// watch follows a running container: its logs (since, when not zero),
// its exit, and readyPath until it answers.
func (m *Manager) watch(in *instance, r *run, p Placement, since time.Time) {
	ctx, cancel := context.WithCancel(context.Background())
	in.mu.Lock()
	r.cancel = cancel
	in.mu.Unlock()

	logsDone := make(chan struct{})
	if ch, err := m.eng.Logs(ctx, r.containerID, true, since); err == nil {
		go func() {
			m.followLogs(in, r, ch)
			close(logsDone)
		}()
	} else {
		close(logsDone)
		m.logf(r.inst.ID)("Cannot read the container's log: " + err.Error())
	}
	go func() {
		code, err := m.eng.Wait(ctx, r.containerID)
		if ctx.Err() != nil {
			return
		}
		// The last log lines can come after the exit; they hold the
		// error, and a fit for fitHook.
		select {
		case <-logsDone:
		case <-time.After(logDrainTimeout):
		case <-ctx.Done():
			return
		}
		in.mu.Lock()
		stopping := r.stopping
		msg := r.exitMessage(code, err)
		in.mu.Unlock()
		if stopping || ctx.Err() != nil {
			return
		}
		m.finish(in, r, process.StateFailed, msg)
		cancel()
	}()
	go m.pollReady(ctx, in, r, p)
}

// p2pText is the P2P log line without Radiance's log prefix: the level,
// the model in brackets and the subsystem, as in
// "I[inkling] device: the 2 cards reach each other's memory directly".
func p2pText(line string) string {
	line = strings.TrimSpace(line)
	if first, rest, ok := strings.Cut(line, " "); ok && logLevelTag.MatchString(first) {
		line = strings.TrimSpace(rest)
	}
	return strings.TrimPrefix(line, "device: ")
}

// logLevelTag matches the level letter that starts a Radiance log line,
// with the model it is about: "I", "W[inkling-tp2]".
var logLevelTag = regexp.MustCompile(`^[A-Z](\[[^\]]*\])?$`)

// errorLine reads a line that Radiance logged as an error, "E text" or
// "E[model] text", without its level: "text", "[model] text".
func errorLine(line string) (text string, ok bool) {
	first, _, _ := strings.Cut(strings.TrimSpace(line), " ")
	if !strings.HasPrefix(first, "E") || !logLevelTag.MatchString(first) {
		return "", false
	}
	tag, text := splitLogLine(line)
	if tag != "" {
		text = "[" + tag + "] " + text
	}
	return text, true
}

// didNotFit heads the list of what was too large for the GPUs, in the
// placement plan of a model that Radiance cannot load:
//
//	DID NOT FIT
//	  all_vram needs 21.78 GiB of weights against a weights pool of 19.23 GiB: 2.55 GiB short
//
// The error that ends the start says only "out of memory", and that the
// reason is further up.
const didNotFit = "DID NOT FIT"

// unfitList finds the lines of that list: those below the heading that are
// indented more than it is.
type unfitList struct {
	in     bool
	indent int // the heading's
}

// line reports whether the log's next line is one of the list.
func (u *unfitList) line(l string) bool {
	text := strings.TrimLeft(l, " \t")
	indent := len(l) - len(text)
	if strings.TrimSpace(text) == didNotFit {
		u.in, u.indent = true, indent
		return false
	}
	u.in = u.in && text != "" && indent > u.indent
	return u.in
}

// exitMessage says how the run ended: the exit code, or err when it is
// not known, then the errors of the start and the last lines of the log.
// The caller holds the instance's mu.
func (r *run) exitMessage(code int, err error) string {
	msg := fmt.Sprintf("Radiance exited with code %d", code)
	if err != nil {
		msg = "Lost track of the Radiance container: " + err.Error()
	}
	var lines []string
	for _, l := range r.errs {
		text, ok := errorLine(l)
		if !ok { // from the list of what did not fit
			text = strings.TrimSpace(l)
		}
		lines = append(lines, text)
	}
	if r.moreErrs > 0 {
		lines = append(lines, fmt.Sprintf("… and %d more. The log has all errors.", r.moreErrs))
	}
	for _, l := range r.tail {
		if !slices.Contains(r.errs, l) {
			lines = append(lines, l)
		}
	}
	if len(lines) > 0 {
		msg += ":\n" + strings.Join(lines, "\n")
	}
	return msg
}

// followLogs copies the container's log lines to the instance log,
// keeping the errors of the start and the last lines for a failure
// message, and the P2P line, and passing the fits the lines give to
// fitHook.
func (m *Manager) followLogs(in *instance, r *run, ch <-chan string) {
	fits := newFitScanner(r.inst, &m.fits)
	for line := range ch {
		unfit := r.unfit.line(line)
		in.mu.Lock()
		config := r.config
		in.mu.Unlock()
		fits.use(config)
		if fit, ok := fits.line(line); ok && m.fitHook != nil {
			m.fitHook(config, fit)
		}
		in.mu.Lock()
		r.tail = append(r.tail, line)
		if len(r.tail) > tailLines {
			r.tail = r.tail[len(r.tail)-tailLines:]
		}
		if in.run == r {
			if _, ok := errorLine(line); (ok || unfit) && in.status.State == process.StateStarting {
				if len(r.errs) < errLines {
					r.errs = append(r.errs, line)
				} else {
					r.moreErrs++
				}
			}
			switch {
			case strings.Contains(line, p2pPhrase):
				in.status.P2P = p2pText(line)
			case strings.Contains(line, noP2PPhrase):
				in.status.P2P = NoP2P
			}
		}
		in.mu.Unlock()
		in.logs.Broadcast(line)
	}
}

// readyPath is what toolchest asks to learn that Radiance is up. The
// front of a server with several models answers it itself, without
// loading anything. /ping and /health are not used: with several models
// /ping is passed on to one model and is refused (400) unless the request
// names it, and /health is 503 while a model it must load is not loaded.
const readyPath = "/v1/models"

// pollReady asks readyPath every pollInterval until Radiance answers,
// and fails the start when it does not within startTimeout.
func (m *Manager) pollReady(ctx context.Context, in *instance, r *run, p Placement) {
	deadline := time.Now().Add(m.startTimeout)
	t := time.NewTicker(m.pollInterval)
	defer t.Stop()
	for {
		if m.answers(ctx, r.inst, p) {
			in.mu.Lock()
			if in.run == r && in.status.State == process.StateStarting {
				in.status.State = process.StateRunning
				in.status.HealthOK = true
				// Errors that did not end the start do not explain a
				// crash after it.
				r.errs, r.moreErrs = nil, 0
			}
			in.mu.Unlock()
			m.logf(r.inst.ID)("Radiance answers at " + m.baseURL(r.inst, p))
			return
		}
		if time.Now().After(deadline) {
			msg := fmt.Sprintf("Radiance did not answer within %s", m.startTimeout)
			m.logf(r.inst.ID)(msg + "; stopping its container")
			if m.finish(in, r, process.StateFailed, msg) {
				m.removeContainer(in, r)
			}
			return
		}
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

func (m *Manager) answers(ctx context.Context, inst Instance, p Placement) bool {
	resp, err := m.Do(ctx, inst, p, http.MethodGet, readyPath)
	if err != nil {
		return false
	}
	io.Copy(io.Discard, resp.Body)
	resp.Body.Close()
	return resp.StatusCode == http.StatusOK
}

// finish ends run r with state and msg, unless another run replaced it
// or it already ended. It reports whether it did.
func (m *Manager) finish(in *instance, r *run, state, msg string) bool {
	in.mu.Lock()
	defer in.mu.Unlock()
	if in.run != r {
		return false
	}
	if s := in.status.State; s != process.StateStarting && s != process.StateRunning {
		return false
	}
	in.status.State = state
	in.status.Error = msg
	in.status.HealthOK = false
	if state == process.StateFailed {
		slog.Warn("radiance instance failed", "instance", r.inst.ID, "error", firstLine(msg))
	}
	return true
}

func firstLine(s string) string {
	line, _, _ := strings.Cut(s, "\n")
	return line
}

// removeContainer stops and removes a run's container, and ends its
// watchers.
func (m *Manager) removeContainer(in *instance, r *run) error {
	in.mu.Lock()
	cid, endWatch := r.containerID, r.cancel
	in.mu.Unlock()
	ctx, cancel := context.WithTimeout(context.Background(), stopTimeout+30*time.Second)
	defer cancel()
	var err error
	if cid != "" {
		// Another stop of the same run may have removed it already.
		if err = m.eng.Stop(ctx, cid, stopTimeout); containerapi.IsNotFound(err) {
			err = nil
		}
		if rerr := m.eng.Remove(ctx, cid, true); err == nil {
			err = rerr
		}
	}
	if endWatch != nil {
		endWatch()
	}
	return err
}

// Stop stops an instance's container and removes it. A start still under
// way, its image pull included, is cancelled. Stopping an instance that
// is not running is not an error.
//
// The state stays starting or running until the container is gone and the
// start has ended, so a new start does not overlap the old one. Only an
// engine that hangs in the start (launchEndTimeout) ends that wait early.
func (m *Manager) Stop(id string) error {
	in := m.existing(id)
	if in == nil {
		return nil
	}
	in.mu.Lock()
	r := in.run
	if r == nil || (in.status.State != process.StateStarting && in.status.State != process.StateRunning) {
		in.mu.Unlock()
		return nil
	}
	r.stopping = true
	in.mu.Unlock()
	m.logf(id)("Stopping container " + ContainerName(id))
	r.cancelStart()
	var err error
	select {
	case <-r.launched:
		err = m.removeContainer(in, r)
	case <-time.After(launchEndTimeout):
		err = fmt.Errorf("the container engine did not end the start within %s", launchEndTimeout)
		go func() {
			<-r.launched
			m.removeContainer(in, r)
		}()
	}
	in.mu.Lock()
	if in.run == r {
		in.status.State = process.StateStopped
		in.status.HealthOK = false
		in.status.Error = ""
		if err != nil {
			in.status.Error = err.Error()
		}
	}
	in.mu.Unlock()
	return err
}

// Discard removes the container that an instance which failed left, and
// forgets its state and its log. It is for an instance that is deleted
// or has another name now; one that is starting or running is an error.
func (m *Manager) Discard(id string) error {
	in := m.existing(id)
	if in == nil {
		return nil
	}
	in.mu.Lock()
	if s := in.status.State; s == process.StateStarting || s == process.StateRunning {
		in.mu.Unlock()
		return fmt.Errorf("Radiance instance %s is %s", id, s)
	}
	r := in.run
	var cid string
	var endWatch context.CancelFunc
	if r != nil {
		cid, endWatch = r.containerID, r.cancel
	}
	in.run = nil
	in.status = Status{Status: process.Status{State: process.StateStopped}}
	in.mu.Unlock()
	in.logs.ClearHistory()
	if endWatch != nil {
		endWatch()
	}
	if cid == "" {
		return nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), discardTimeout)
	defer cancel()
	// By its ID: a new instance can have the name already.
	return m.eng.Remove(ctx, cid, true)
}

// Restart stops and starts an instance. One whose plugin set is not there
// is not stopped.
func (m *Manager) Restart(ctx context.Context, inst Instance, p Placement, gpus []monitor.GPUInfo) error {
	if err := CheckPluginSet(p.ModelsDir, inst); err != nil {
		return err
	}
	if err := m.Stop(inst.ID); err != nil {
		return err
	}
	return m.Start(ctx, inst, p, gpus)
}

// RestartAsync is Restart with StartAsync.
func (m *Manager) RestartAsync(inst Instance, p Placement, gpus []monitor.GPUInfo) error {
	if err := CheckPluginSet(p.ModelsDir, inst); err != nil {
		return err
	}
	if err := m.Stop(inst.ID); err != nil {
		return err
	}
	return m.StartAsync(inst, p, gpus)
}

// ChangeImage pulls newImage, then restarts the instance on it. When the
// pull fails the running container is left alone. The caller stores the
// image and PrevImage.
func (m *Manager) ChangeImage(ctx context.Context, inst Instance, newImage string, p Placement, gpus []monitor.GPUInfo) error {
	if err := EnsureImage(ctx, m.eng, newImage, m.logf(inst.ID)); err != nil {
		return err
	}
	inst.Image, inst.ImageDigest = newImage, ""
	return m.Restart(ctx, inst, p, gpus)
}

// Reload writes the instance's config and asks the running server to
// read it again (POST /admin/reload). The caller uses it when only model
// entries or other reloadable keys changed; see the plan's Phase 08. It
// returns when Radiance has unloaded the changed models, which can take
// minutes (reloadTimeout).
func (m *Manager) Reload(ctx context.Context, inst Instance, p Placement) error {
	config, err := p.Config(inst)
	if err != nil {
		return err
	}
	if err := SaveConfig(p.DataDir, inst.ID, config); err != nil {
		return err
	}
	// Radiance loads the changed models while it answers, so their log
	// lines can come before the answer: the log is read with the new
	// config from now on, and with the old one again if it is refused.
	restore := m.setConfig(inst)
	ctx, cancel := context.WithTimeout(ctx, m.reloadTimeout)
	defer cancel()
	resp, err := m.doSlow(ctx, inst, p, http.MethodPost, "/admin/reload")
	if err != nil {
		restore()
		return fmt.Errorf("reload Radiance: %w", err)
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
	if resp.StatusCode/100 != 2 {
		restore()
		return fmt.Errorf("Radiance refused the reload (HTTP %d): %s", resp.StatusCode, strings.TrimSpace(string(body)))
	}
	writeServed(p.DataDir, inst.ID, ConfigHash(config))
	m.logf(inst.ID)("Reloaded the config")
	return nil
}

// setConfig makes inst the config the running container's log is read
// with, and returns the function that puts the one before it back.
func (m *Manager) setConfig(inst Instance) (restore func()) {
	in := m.instance(inst.ID)
	in.mu.Lock()
	defer in.mu.Unlock()
	r := in.run
	if r == nil {
		return func() {}
	}
	old := r.config
	r.config = inst
	return func() {
		in.mu.Lock()
		defer in.mu.Unlock()
		if in.run == r {
			r.config = old
		}
	}
}

// Adopt runs once at startup. A running container whose instance still
// exists with the same config, image and GPUs is taken back as it is, so
// its models stay loaded; every other labelled container is stopped and
// removed.
func (m *Manager) Adopt(ctx context.Context, insts []Instance, p Placement, gpus []monitor.GPUInfo) error {
	list, err := m.eng.List(ctx, LabelInstance)
	if err != nil {
		return err
	}
	byID := map[string]Instance{}
	for _, inst := range insts {
		byID[inst.ID] = inst
	}
	for _, c := range list {
		id := c.Labels[LabelInstance]
		inst, ok := byID[id]
		reason := ""
		switch {
		case !ok:
			reason = "instance deleted"
		case c.State != "running":
			reason = "stopped container"
		default:
			reason = m.adoptMismatch(inst, c.Labels, p, gpus)
		}
		if reason == "" && m.adopt(ctx, inst, c.ID, p) == nil {
			continue
		}
		if reason == "" {
			reason = "cannot attach"
		}
		slog.Info("removing a Radiance container", "container", c.Name, "reason", reason)
		if ok {
			m.logf(id)("Removing container " + c.Name + ": " + reason)
		}
		if err := m.eng.Stop(ctx, c.ID, stopTimeout); err != nil && !strings.Contains(err.Error(), "not running") {
			slog.Warn("could not stop the Radiance container", "container", c.Name, "error", err)
		}
		if err := m.eng.Remove(ctx, c.ID, true); err != nil {
			slog.Warn("could not remove the Radiance container", "container", c.Name, "error", err)
		}
	}
	return nil
}

// adoptMismatch says why a running container does not match its
// instance, or "" when it does.
func (m *Manager) adoptMismatch(inst Instance, labels map[string]string, p Placement, gpus []monitor.GPUInfo) string {
	spec, _, err := BuildSpec(inst, p, gpus)
	if err != nil {
		return "cannot build its spec: " + err.Error()
	}
	served := readServed(p.DataDir, inst.ID)
	if served == "" {
		served = labels[LabelConfig]
	}
	switch {
	case labels[LabelImage] != spec.Labels[LabelImage]:
		return "image changed"
	case labels[LabelGPUs] != spec.Labels[LabelGPUs]:
		return "GPUs changed"
	case served != spec.Labels[LabelConfig]:
		return "config changed"
	case labels[LabelEnv] != spec.Labels[LabelEnv]:
		return "environment changed"
	}
	return ""
}

// adopt attaches to a running container of inst.
func (m *Manager) adopt(ctx context.Context, inst Instance, cid string, p Placement) error {
	info, err := m.eng.Inspect(ctx, cid)
	if err != nil {
		return err
	}
	in := m.instance(inst.ID)
	r := &run{inst: inst, config: inst, containerID: info.ID, launched: make(chan struct{}), cancelStart: func() {}}
	defer close(r.launched)
	in.mu.Lock()
	in.run = r
	in.status = Status{Status: process.Status{State: process.StateStarting, StartedAt: info.StartedAt}, ContainerID: info.ID}
	in.mu.Unlock()
	m.logf(inst.ID)("Adopted running container " + ContainerName(inst.ID))
	m.watch(in, r, p, info.StartedAt)
	return nil
}

// StopAll stops every Radiance container in parallel, tracked or not.
// Only switching Radiance off calls it: toolchest's own shutdown leaves
// the containers running so Adopt can take them back.
func (m *Manager) StopAll(ctx context.Context) error {
	m.mu.Lock()
	ids := make([]string, 0, len(m.insts))
	for id := range m.insts {
		ids = append(ids, id)
	}
	m.mu.Unlock()
	var wg sync.WaitGroup
	errs := make([]error, len(ids))
	for i, id := range ids {
		wg.Add(1)
		go func() {
			defer wg.Done()
			errs[i] = m.Stop(id)
		}()
	}
	wg.Wait()
	// Containers no instance tracks (left from an earlier run).
	if list, err := m.eng.List(ctx, LabelInstance); err == nil {
		for _, c := range list {
			wg.Add(1)
			go func() {
				defer wg.Done()
				m.eng.Stop(ctx, c.ID, stopTimeout)
				m.eng.Remove(ctx, c.ID, true)
			}()
		}
		wg.Wait()
	} else {
		errs = append(errs, err)
	}
	return errors.Join(errs...)
}

// writeServed records the hash of the config the instance's container
// serves.
func writeServed(dataDir, id, hash string) {
	if err := atomicfile.WriteMode(filepath.Join(ConfigDir(dataDir, id), servedFile), []byte(hash+"\n"), 0o644); err != nil {
		slog.Warn("could not write the Radiance served config hash", "instance", id, "error", err)
	}
}

func readServed(dataDir, id string) string {
	b, err := os.ReadFile(filepath.Join(ConfigDir(dataDir, id), servedFile))
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(b))
}

// Do sends a request with the instance's API key to path on its server,
// and gives the response; the caller closes its body.
func (m *Manager) Do(ctx context.Context, inst Instance, p Placement, method, path string) (*http.Response, error) {
	return m.send(ctx, m.http, inst, p, method, path)
}

// doSlow is Do for a request Radiance answers only when its work is done:
// ctx bounds the wait, not the short client timeout.
func (m *Manager) doSlow(ctx context.Context, inst Instance, p Placement, method, path string) (*http.Response, error) {
	return m.send(ctx, &http.Client{Transport: m.http.Transport}, inst, p, method, path)
}

func (m *Manager) send(ctx context.Context, client *http.Client, inst Instance, p Placement, method, path string) (*http.Response, error) {
	req, err := http.NewRequestWithContext(ctx, method, m.baseURL(inst, p)+path, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+inst.APIKey)
	return client.Do(req)
}

// LoadModel asks a running instance to load one of its models now, with
// Radiance's POST /admin/models/<name>/load. Radiance parks other models
// if it needs the room, and answers when the model is resident, which can
// take many minutes: ctx bounds the wait.
func (m *Manager) LoadModel(ctx context.Context, inst Instance, p Placement, name string) error {
	resp, err := m.doSlow(ctx, inst, p, http.MethodPost, "/admin/models/"+url.PathEscape(name)+"/load")
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode/100 != 2 {
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 2048))
		return fmt.Errorf("radiance answered HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(body)))
	}
	return nil
}

// BaseURL is where toolchest reaches the instance's server: the
// placement's address, or the test hook's.
func (m *Manager) BaseURL(inst Instance, p Placement) string { return m.baseURL(inst, p) }

// SetTestHooks points every instance at baseURL and asks it whether it
// is up every poll. Tests only.
func (m *Manager) SetTestHooks(baseURL string, poll time.Duration) {
	m.baseURL = func(Instance, Placement) string { return baseURL }
	m.pollInterval = poll
}
