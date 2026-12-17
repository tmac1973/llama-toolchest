package process

import "context"

// Runner is one instance's program, as Instances drives it: a child
// process (Supervisor) or something else with the same life cycle, such
// as a container. A Runner is kept after its program stops, so its last
// log lines stay readable, and is started again with a new config.
type Runner interface {
	// GetStatus returns the program's state.
	GetStatus() Status
	// IsRunning reports whether the program has passed its health check.
	IsRunning() bool
	// PID is the program's process ID while it is starting or running,
	// and 0 otherwise or when no host process stands for it.
	PID() int
	// Stop ends the program and waits for it.
	Stop() error
	// WaitRunning waits until the program passes its health check,
	// stops, fails, or ctx ends.
	WaitRunning(ctx context.Context) error
	// Subscribe returns the program's log lines, starting with the
	// buffered history.
	Subscribe() chan string
	Unsubscribe(ch chan string)
	// RecentLogs returns the log lines since the program last started.
	RecentLogs() []string
}

// Starter is a Runner that starts with a config of type C.
type Starter[C any] interface {
	Runner
	Start(cfg C) error
}

var _ Starter[SupervisorConfig] = (*Supervisor)(nil)
