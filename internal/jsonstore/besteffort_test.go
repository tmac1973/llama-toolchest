package jsonstore

import (
	"os"
	"path/filepath"
	"testing"
)

type state struct {
	ID    string `json:"id"`
	Count int    `json:"count"`
}

// A missing file and a file of bad JSON leave v as it was and give
// false.
func TestLoadBestEffortMissingAndBad(t *testing.T) {
	dir := t.TempDir()
	v := state{ID: "keep"}
	if LoadBestEffort(filepath.Join(dir, "missing.json"), &v, "test state unreadable") {
		t.Error("a missing file loaded")
	}
	bad := filepath.Join(dir, "bad.json")
	if err := os.WriteFile(bad, []byte(`{"id": "x", "count": `), 0o644); err != nil {
		t.Fatal(err)
	}
	if LoadBestEffort(bad, &v, "test state unreadable") {
		t.Error("a file of bad JSON loaded")
	}
	if v != (state{ID: "keep"}) {
		t.Errorf("v = %+v, want it unchanged", v)
	}
}

// What SaveBestEffort writes, LoadBestEffort reads back, and the file
// gets the mode asked for.
func TestBestEffortRoundTrip(t *testing.T) {
	path := filepath.Join(t.TempDir(), "sub", "state.json")
	want := state{ID: "a", Count: 3}
	if !SaveBestEffort(path, want, 0o600, "test state not saved") {
		t.Fatal("save failed")
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0o600 {
		t.Errorf("mode %v, want 0600", info.Mode().Perm())
	}
	var got state
	if !LoadBestEffort(path, &got, "test state unreadable") || got != want {
		t.Errorf("loaded %+v, want %+v", got, want)
	}
}

// A save that cannot write gives false.
func TestSaveBestEffortFails(t *testing.T) {
	dir := t.TempDir()
	// A file where the folder should be.
	block := filepath.Join(dir, "block")
	if err := os.WriteFile(block, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	if SaveBestEffort(filepath.Join(block, "state.json"), state{}, 0o644, "test state not saved") {
		t.Error("save under a file succeeded")
	}
}
