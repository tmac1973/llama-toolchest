package process

import (
	"context"
	"fmt"
	"sort"
	"sync"
)

// Instances runs a set of named instances, one Runner each: the
// generation backends and the fork llama-servers. It knows nothing about
// their stores or builds; callers hand it a ready launch config.
type Instances struct {
	history int // log lines each runner keeps for new viewers

	mu   sync.Mutex
	sups map[string]Runner
}

// NewInstances returns a set with nothing running, whose runners keep
// history log lines.
func NewInstances(history int) *Instances {
	return &Instances{history: history, sups: map[string]Runner{}}
}

// History is the number of log lines each runner should keep.
func (m *Instances) History() int {
	return m.history
}

func (m *Instances) existing(id string) Runner {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.sups[id]
}

// Start runs an instance as a child process with the given launch config.
// label names the process in its log lines; it is set the first time the
// instance starts.
func (m *Instances) Start(id, label string, cfg SupervisorConfig) error {
	return StartWith(m, id, func() Starter[SupervisorConfig] {
		return NewSupervisor(label, m.history)
	}, cfg)
}

// StartWith runs an instance with a runner of the kind create makes. The
// instance's runner is kept between starts, so its log viewers stay; a
// stopped runner of another kind is replaced (the instance changed how it
// runs). A runner of another kind that is still active is an error.
func StartWith[C any](m *Instances, id string, create func() Starter[C], cfg C) error {
	m.mu.Lock()
	r, ok := m.sups[id].(Starter[C])
	if !ok {
		if old := m.sups[id]; old != nil && active(old) {
			m.mu.Unlock()
			return fmt.Errorf("instance %s is already %s", id, old.GetStatus().State)
		}
		r = create()
		m.sups[id] = r
	}
	m.mu.Unlock()
	return r.Start(cfg)
}

// Stop stops an instance. Stopping one that is not running is not an
// error.
func (m *Instances) Stop(id string) error {
	s := m.existing(id)
	if s == nil || !active(s) {
		return nil
	}
	return s.Stop()
}

// Status returns an instance's process status; stopped when it never ran.
func (m *Instances) Status(id string) Status {
	if s := m.existing(id); s != nil {
		return s.GetStatus()
	}
	return Status{State: StateStopped}
}

// IsRunning reports whether the instance has passed its health check.
func (m *Instances) IsRunning(id string) bool {
	s := m.existing(id)
	return s != nil && s.IsRunning()
}

// IsActive reports whether the instance is starting or running.
func (m *Instances) IsActive(id string) bool {
	s := m.existing(id)
	return s != nil && active(s)
}

func active(s Runner) bool {
	st := s.GetStatus().State
	return st == StateStarting || st == StateRunning
}

// BinaryPath returns the binary a starting or running instance runs; ""
// when it is stopped. A benchmark reads it to name the build that
// answered, which is not always the newest one.
func (m *Instances) BinaryPath(id string) string {
	s, ok := m.existing(id).(*Supervisor)
	if !ok || !active(s) {
		return ""
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.config == nil {
		return ""
	}
	return s.config.BinaryPath
}

// PID returns the instance's process ID, or 0 when it is not running.
func (m *Instances) PID(id string) int {
	if s := m.existing(id); s != nil {
		return s.PID()
	}
	return 0
}

// WaitRunning waits until the instance passes its health check, stops, or
// ctx ends.
func (m *Instances) WaitRunning(ctx context.Context, id string) error {
	if s := m.existing(id); s != nil {
		return s.WaitRunning(ctx)
	}
	return nil
}

// Subscribe returns the instance's log lines, starting with its recent
// history; nil when the instance never ran.
func (m *Instances) Subscribe(id string) chan string {
	if s := m.existing(id); s != nil {
		return s.Subscribe()
	}
	return nil
}

// Unsubscribe removes a log subscriber.
func (m *Instances) Unsubscribe(id string, ch chan string) {
	if s := m.existing(id); s != nil {
		s.Unsubscribe(ch)
	}
}

// RecentLogs returns the instance's buffered log lines, oldest first:
// what it printed since it last started. Nil when it never ran.
func (m *Instances) RecentLogs(id string) []string {
	if s := m.existing(id); s != nil {
		return s.RecentLogs()
	}
	return nil
}

// Forget drops a stopped instance's runner, after the instance is
// deleted.
func (m *Instances) Forget(id string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if s, ok := m.sups[id]; ok && !active(s) {
		delete(m.sups, id)
	}
}

// StopAll stops every running instance, for shutdown or when the feature
// is switched off.
func (m *Instances) StopAll() {
	m.mu.Lock()
	ids := make([]string, 0, len(m.sups))
	for id := range m.sups {
		ids = append(ids, id)
	}
	m.mu.Unlock()
	sort.Strings(ids)
	var wg sync.WaitGroup
	for _, id := range ids {
		wg.Add(1)
		go func() {
			defer wg.Done()
			m.Stop(id)
		}()
	}
	wg.Wait()
}
