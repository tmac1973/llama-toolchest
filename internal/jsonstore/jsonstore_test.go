package jsonstore

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

type file struct {
	SchemaVersion int      `json:"schema_version"`
	Items         []string `json:"items"`
}

// Save writes a 0600 file in a folder it creates, and Open reads it back.
func TestSaveAndOpen(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config", "store.json")
	if err := Save(path, "test store", file{SchemaVersion: 1, Items: []string{"a"}}); err != nil {
		t.Fatal(err)
	}
	if fi, err := os.Stat(path); err != nil || fi.Mode().Perm() != 0o600 {
		t.Fatalf("stat: %v, mode %v; want 0600", err, fi.Mode().Perm())
	}
	f := Open(path, "test store", 1, file{SchemaVersion: 1})
	var got file
	f.View(func(d *file) { got = *d })
	if f.ReadOnlyReason() != "" || len(got.Items) != 1 || got.Items[0] != "a" {
		t.Fatalf("Open = %+v, read-only %q", got, f.ReadOnlyReason())
	}
}

// A missing file is the empty store, and it saves.
func TestOpenMissingFile(t *testing.T) {
	f := Open(filepath.Join(t.TempDir(), "none.json"), "test store", 1, file{SchemaVersion: 1})
	if f.ReadOnlyReason() != "" {
		t.Fatalf("missing file is read-only: %s", f.ReadOnlyReason())
	}
	if err := f.Update(func(d *file) error { d.Items = append(d.Items, "a"); return nil }); err != nil {
		t.Fatal(err)
	}
}

// A file that cannot be used opens read-only: Update refuses with the
// reason, and the file on disk is left as it was. A newer file is read as
// far as this version knows it; a broken or older one gives the empty
// store.
func TestOpenReadOnly(t *testing.T) {
	for name, c := range map[string]struct {
		body, reason string
		items        int
	}{
		"newer":  {`{"schema_version": 2, "items": ["x"], "later": true}`, "written by a newer version", 1},
		"older":  {`{"schema_version": 0, "items": ["x"]}`, "schema version 0", 0},
		"broken": {`{"schema_version": 1, `, "could not be parsed", 0},
		"wrong":  {`{"schema_version": 1, "items": "x"}`, "could not be parsed", 0},
	} {
		path := filepath.Join(t.TempDir(), "store.json")
		os.WriteFile(path, []byte(c.body), 0o600)
		f := Open(path, "test store", 1, file{SchemaVersion: 1})
		if r := f.ReadOnlyReason(); !strings.Contains(r, c.reason) || !strings.Contains(r, "store.json") ||
			!strings.Contains(r, "Test store will not be saved") {
			t.Errorf("%s: reason %q", name, r)
		}
		var got file
		f.View(func(d *file) { got = *d })
		if len(got.Items) != c.items {
			t.Errorf("%s: items %v, want %d", name, got.Items, c.items)
		}
		ran := false
		err := f.Update(func(*file) error { ran = true; return nil })
		if !errors.Is(err, ErrReadOnly) || err.Error() != f.ReadOnlyReason() || ran {
			t.Errorf("%s: Update = %v (fn ran: %v), want the read-only reason", name, err, ran)
		}
		if b, _ := os.ReadFile(path); string(b) != c.body {
			t.Errorf("%s: file changed to %s", name, b)
		}
	}
}

// A file that cannot be read (here, a folder in its place) opens
// read-only too.
func TestOpenUnreadable(t *testing.T) {
	path := filepath.Join(t.TempDir(), "store.json")
	os.Mkdir(path, 0o755)
	f := Open(path, "test store", 1, file{SchemaVersion: 1})
	if !strings.Contains(f.ReadOnlyReason(), "could not be read") {
		t.Errorf("reason %q", f.ReadOnlyReason())
	}
}

// OpenUpgrading reads an older file through the upgrade function, keeps
// the result in memory, and writes the new version only at the next
// Update. A failing upgrade gives a read-only store.
func TestOpenUpgrading(t *testing.T) {
	path := filepath.Join(t.TempDir(), "store.json")
	os.WriteFile(path, []byte(`{"schema_version": 1, "items": ["x"]}`), 0o600)
	var from int
	up := func(v int, d *file) error {
		from = v
		d.SchemaVersion = 2
		d.Items = append(d.Items, "upgraded")
		return nil
	}
	f := OpenUpgrading(path, "test store", 2, file{SchemaVersion: 2}, up)
	var got file
	f.View(func(d *file) { got = *d })
	if f.ReadOnlyReason() != "" || from != 1 || got.SchemaVersion != 2 || strings.Join(got.Items, ",") != "x,upgraded" {
		t.Fatalf("upgraded = %+v (from %d), read-only %q", got, from, f.ReadOnlyReason())
	}
	if raw, _ := os.ReadFile(path); !strings.Contains(string(raw), `"schema_version": 1`) {
		t.Fatalf("file written at open: %s", raw)
	}
	if err := f.Update(func(d *file) error { return nil }); err != nil {
		t.Fatal(err)
	}
	if raw, _ := os.ReadFile(path); !strings.Contains(string(raw), `"schema_version": 2`) {
		t.Fatalf("file after update: %s", raw)
	}

	// The current version does not go through the upgrade.
	called := false
	OpenUpgrading(path, "test store", 2, file{SchemaVersion: 2}, func(int, *file) error { called = true; return nil })
	if called {
		t.Fatal("upgrade called for a current file")
	}

	os.WriteFile(path, []byte(`{"schema_version": 1, "items": ["x"]}`), 0o600)
	bad := OpenUpgrading(path, "test store", 2, file{SchemaVersion: 2}, func(int, *file) error { return errors.New("no way") })
	if !strings.Contains(bad.ReadOnlyReason(), "no way") {
		t.Fatalf("failed upgrade reason = %q", bad.ReadOnlyReason())
	}
	if err := bad.Update(func(d *file) error { return nil }); !errors.Is(err, ErrReadOnly) {
		t.Fatalf("update after failed upgrade = %v", err)
	}
}
