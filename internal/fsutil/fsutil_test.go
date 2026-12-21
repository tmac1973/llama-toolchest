package fsutil

import (
	"os"
	"path/filepath"
	"testing"
)

func TestIsFileIsNotDir(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "f")
	if err := os.WriteFile(file, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	missing := filepath.Join(dir, "missing")
	for _, c := range []struct {
		path         string
		file, notDir bool
	}{
		{file, true, true},
		{dir, false, false},
		{missing, false, false},
	} {
		if got := IsFile(c.path); got != c.file {
			t.Errorf("IsFile(%s) = %v, want %v", c.path, got, c.file)
		}
		if got := IsNotDir(c.path); got != c.notDir {
			t.Errorf("IsNotDir(%s) = %v, want %v", c.path, got, c.notDir)
		}
	}
}
