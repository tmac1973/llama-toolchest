package instancestore

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// The stores of the Radiance and Basalt packages have their own tests of
// what an instance is and of the file's keys.

type inst struct {
	ID     string   `json:"id"`
	APIKey string   `json:"api_key"`
	Models []string `json:"models"`
}

var kind = Kind[inst]{
	Engine: "Test",
	Of:     func(i *inst) Parts { return Parts{ID: i.ID, APIKey: &i.APIKey, Models: i.Models} },
	Clone:  func(i inst) inst { i.Models = slices.Clone(i.Models); return i },
	Validate: func(i inst) error {
		if len(i.Models) == 0 {
			return errors.New("add a model")
		}
		return ValidateID(i.ID)
	},
	CheckNewID: func(id string) error {
		if id == "reserved" {
			return errors.New("used by llama-toolchest itself")
		}
		return nil
	},
}

// The store refuses the same things on an add and on a rename, and then
// has what it had.
func TestRefusals(t *testing.T) {
	s := Load(kind, t.TempDir())
	for _, i := range []inst{{ID: "a", Models: []string{"one"}}, {ID: "b", Models: []string{"two"}}} {
		if _, err := s.Add(i); err != nil {
			t.Fatal(err)
		}
	}
	before := s.Instances()
	for _, tc := range []struct {
		inst inst
		want string
		is   error
	}{
		{inst{ID: "b", Models: []string{"three"}}, "already in use", ErrIDTaken},
		{inst{ID: "reserved", Models: []string{"three"}}, "itself", nil},
		{inst{ID: "A", Models: []string{"three"}}, "lowercase", nil},
		{inst{ID: "..", Models: []string{"three"}}, "needs a letter", nil},
		{inst{ID: "c"}, "add a model", nil},
		{inst{ID: "c", Models: []string{"three", "two"}}, `model name "two" is already served by Test instance "b"`, nil},
	} {
		_, addErr := s.Add(tc.inst)
		_, renameErr := s.Rename("a", tc.inst)
		for _, err := range []error{addErr, renameErr} {
			if err == nil || !strings.Contains(err.Error(), tc.want) || tc.is != nil && !errors.Is(err, tc.is) {
				t.Errorf("%+v: %v, want %q", tc.inst, err, tc.want)
			}
		}
	}
	if _, err := s.Rename("none", inst{ID: "c", Models: []string{"three"}}); !errors.Is(err, ErrNotFound) {
		t.Errorf("rename of nothing: %v", err)
	}
	if got := s.Instances(); !slices.EqualFunc(got, before, func(a, b inst) bool { return a.ID == b.ID && slices.Equal(a.Models, b.Models) }) {
		t.Errorf("the store has %+v, had %+v", got, before)
	}
}

// A stored name that is refused for new instances can still be changed,
// and an instance that has no key gets one.
func TestOldInstance(t *testing.T) {
	dir := t.TempDir()
	path := kind.Path(dir)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(`{"schema_version": 1, "instances": [{"id": "reserved", "models": ["one"]}]}`), 0o600); err != nil {
		t.Fatal(err)
	}
	got, err := Load(kind, dir).Update(inst{ID: "reserved", Models: []string{"two"}})
	if err != nil || len(got.APIKey) < 40 {
		t.Errorf("update: %+v, %v", got, err)
	}
	if stored, err := Load(kind, dir).Instance("reserved"); err != nil || stored.APIKey != got.APIKey || !slices.Equal(stored.Models, []string{"two"}) {
		t.Errorf("stored: %+v, %v", stored, err)
	}
}

// A change that cannot be written is not in the store either.
func TestFailedWrite(t *testing.T) {
	dir := t.TempDir()
	s := Load(kind, dir)
	first, err := s.Add(inst{ID: "a", Models: []string{"one"}})
	if err != nil {
		t.Fatal(err)
	}
	// A folder in the file's place, which also root cannot replace.
	path := kind.Path(dir)
	if err := errors.Join(os.Remove(path), os.MkdirAll(filepath.Join(path, "x"), 0o755)); err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{"a", "b"} {
		if _, err := s.Rename("a", inst{ID: id, Models: []string{"two"}}); err == nil {
			t.Fatalf("saving as %s: no error", id)
		}
		if got := s.Instances(); len(got) != 1 || got[0].ID != "a" || got[0].APIKey != first.APIKey || !slices.Equal(got[0].Models, []string{"one"}) {
			t.Errorf("after a failed save as %s: %+v", id, got)
		}
	}
}
