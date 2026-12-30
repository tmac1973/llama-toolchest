//go:build !windows

package coredump

import "syscall"

// setLimit sets this process's own core dump limit, which each program it
// starts inherits. It changes the soft limit only: the hard limit, which
// cannot be raised again, stays, so dumps can be turned back on.
func setLimit(on bool) error {
	var lim syscall.Rlimit
	if err := syscall.Getrlimit(syscall.RLIMIT_CORE, &lim); err != nil {
		return err
	}
	lim.Cur = 0
	if on {
		lim.Cur = lim.Max
	}
	return syscall.Setrlimit(syscall.RLIMIT_CORE, &lim)
}
