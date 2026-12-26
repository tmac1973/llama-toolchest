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

// What is there of a download that is not complete: of a model file, its
// .part file, and of a checkpoint folder, everything in it.
func TestUnfinishedBytes(t *testing.T) {
	dir := t.TempDir()
	write := func(rel string, size int) {
		p := filepath.Join(dir, rel)
		os.MkdirAll(filepath.Dir(p), 0o755)
		os.WriteFile(p, make([]byte, size), 0o644)
	}
	write("whole.rad", 9)
	write("half.rad.part", 4)
	write("done/config.json", 1)
	write("part/config.json", 1)
	write("part/a.safetensors", 20)
	write("part/sub/b.safetensors.part", 5)
	write("files/x.rad.part", 5)
	for _, c := range []struct {
		name   string
		folder bool
		want   int64
	}{
		{"whole.rad", false, 0}, {"half.rad", false, 4}, {"none.rad", false, 0},
		{"done", true, 0}, {"part", true, 26}, {"files", true, 0}, {"none", true, 0},
	} {
		if got := UnfinishedBytes(filepath.Join(dir, c.name), c.folder); got != c.want {
			t.Errorf("%s: %d bytes, want %d", c.name, got, c.want)
		}
	}
}
