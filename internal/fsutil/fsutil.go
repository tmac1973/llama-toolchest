// Package fsutil holds small file system checks that several packages
// share.
package fsutil

import "os"

// IsFile reports whether path exists and is a regular file. A symlink
// counts as what it points to.
func IsFile(path string) bool {
	info, err := os.Stat(path)
	return err == nil && info.Mode().IsRegular()
}

// IsNotDir reports whether path exists and is not a directory: a regular
// file, or a device, pipe or socket. A symlink counts as what it points
// to.
func IsNotDir(path string) bool {
	info, err := os.Stat(path)
	return err == nil && !info.IsDir()
}
