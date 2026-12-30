//go:build windows

package coredump

// setLimit does nothing: Windows has no core dump limit.
func setLimit(bool) error { return nil }
