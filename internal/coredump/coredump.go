// Package coredump decides whether an engine that crashes leaves a core
// dump: a file with a copy of its memory.
//
// A dump of an engine is many gigabytes. Where the kernel writes dumps to
// the program's working folder (kernel.core_pattern=core, as on Debian),
// and in a Docker container, which sets no limit, each crash adds one to
// the data folder and nothing removes it. So dumps are off unless the user
// turns them on to debug a crash (config.CoreDumps).
package coredump

import "sync/atomic"

// allowed is process-wide, as the limit that Allow sets is.
var allowed atomic.Bool

// Allow turns core dumps on or off for the programs and containers that
// are started from now on. One that already runs keeps what it started
// with.
func Allow(on bool) error {
	allowed.Store(on)
	return setLimit(on)
}

// Allowed reports whether core dumps are on. They are off before the
// first call of Allow.
func Allowed() bool { return allowed.Load() }
