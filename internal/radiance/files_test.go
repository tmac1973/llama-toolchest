package radiance

import (
	"os"
	"path/filepath"
	"testing"
)

func TestListModelFiles(t *testing.T) {
	models := t.TempDir()
	write := func(rel string, size int) {
		p := filepath.Join(models, "rad", rel)
		os.MkdirAll(filepath.Dir(p), 0o755)
		os.WriteFile(p, make([]byte, size), 0o644)
	}
	write("StillDeadcode--inkling/inkling.rad", 10)
	write("loose.rad", 5)
	write("o--ckpt/config.json", 2)
	write("o--ckpt/model.safetensors", 30)
	write("o--repo/README.md", 1)
	write("a/b/c/deep.rad", 1) // three levels: not listed
	write(".staging/job-1/partial.rad", 20)
	write(".hidden.rad", 7)
	write("o--ckpt-hidden/.nested.rad", 4)
	got := ListModelFiles(models)
	want := []ModelFile{
		{Path: "StillDeadcode--inkling/inkling.rad", SizeBytes: 10},
		{Path: "loose.rad", SizeBytes: 5},
		{Path: "o--ckpt", SizeBytes: 32, IsDir: true},
	}
	if len(got) != len(want) {
		t.Fatalf("got %+v", got)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("%d: got %+v, want %+v", i, got[i], want[i])
		}
	}
	if got := ListModelFiles(filepath.Join(models, "none")); len(got) != 0 {
		t.Errorf("missing folder: %+v", got)
	}
}

// A checkpoint folder is complete when it has a config.json and no .part
// file at any depth.
func TestCheckpointComplete(t *testing.T) {
	dir := t.TempDir()
	write := func(rel string) {
		p := filepath.Join(dir, rel)
		os.MkdirAll(filepath.Dir(p), 0o755)
		os.WriteFile(p, []byte("x"), 0o644)
	}
	if CheckpointComplete(dir) {
		t.Error("a folder with no config.json is complete")
	}
	write("config.json")
	write("sub/model.safetensors")
	if !CheckpointComplete(dir) {
		t.Error("a finished checkpoint is not complete")
	}
	write("sub/model-2.safetensors.part")
	if CheckpointComplete(dir) {
		t.Error("a checkpoint with a .part file is complete")
	}
	if CheckpointComplete(filepath.Join(dir, "none")) {
		t.Error("a missing folder is complete")
	}
}
