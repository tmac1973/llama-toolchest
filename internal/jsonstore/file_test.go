package jsonstore

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"testing"
)

type item struct {
	ID   string
	Tags []string
}

var (
	errNotFound = errors.New("not found")
	errTaken    = errors.New("taken")
	items       = List[item]{
		Name:     "item",
		ID:       func(it item) string { return it.ID },
		Clone:    func(it item) item { it.Tags = slices.Clone(it.Tags); return it },
		NotFound: errNotFound,
		Taken:    errTaken,
	}
)

type itemFile struct {
	SchemaVersion int    `json:"schema_version"`
	Items         []item `json:"items"`
}

// Open with no file is the empty store and writes nothing; Update saves,
// and a second Open reads it back.
func TestFileOpenUpdate(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config", "items.json")
	f, err := Open(path, "item store", 1, itemFile{SchemaVersion: 1})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(path); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("Open wrote the file: %v", err)
	}
	if err := f.Update(func(d *itemFile) error { return items.Add(&d.Items, item{ID: "a"}) }); err != nil {
		t.Fatal(err)
	}
	// An error from fn is returned and nothing is saved.
	boom := errors.New("boom")
	if err := f.Update(func(*itemFile) error { return boom }); err != boom {
		t.Errorf("Update = %v, want boom", err)
	}
	g, err := Open(path, "item store", 1, itemFile{SchemaVersion: 1})
	if err != nil {
		t.Fatal(err)
	}
	var got []item
	g.View(func(d *itemFile) { got = items.All(d.Items) })
	if len(got) != 1 || got[0].ID != "a" {
		t.Errorf("reopened: %+v", got)
	}
	if _, err := Open(path, "item store", 2, itemFile{SchemaVersion: 2}); err == nil {
		t.Error("Open read a file of another schema version")
	}
}

// Under -race: View and Update from several goroutines.
func TestFileConcurrent(t *testing.T) {
	f := New(filepath.Join(t.TempDir(), "items.json"), "item store", itemFile{SchemaVersion: 1})
	var wg sync.WaitGroup
	for i := range 8 {
		wg.Add(2)
		go func() {
			defer wg.Done()
			f.Update(func(d *itemFile) error { items.Put(&d.Items, item{ID: string(rune('a' + i))}); return nil })
		}()
		go func() {
			defer wg.Done()
			f.View(func(d *itemFile) { _ = items.All(d.Items) })
		}()
	}
	wg.Wait()
	var n int
	f.View(func(d *itemFile) { n = len(d.Items) })
	if n != 8 {
		t.Errorf("%d items, want 8", n)
	}
}

func TestList(t *testing.T) {
	var s []item
	if err := items.Add(&s, item{ID: "a", Tags: []string{"x"}}); err != nil {
		t.Fatal(err)
	}
	if err := items.Add(&s, item{ID: "a"}); !errors.Is(err, errTaken) || err.Error() != `item "a": taken` {
		t.Errorf("Add twice = %v", err)
	}
	got, err := items.Get(s, "a")
	if err != nil {
		t.Fatal(err)
	}
	got.Tags[0] = "changed" // a copy: the stored item keeps its tags
	if s[0].Tags[0] != "x" {
		t.Error("Get returned the stored slice")
	}
	if _, err := items.Get(s, "b"); !errors.Is(err, errNotFound) || err.Error() != `item "b": not found` {
		t.Errorf("Get missing = %v", err)
	}
	if err := items.Replace(&s, item{ID: "b"}); !errors.Is(err, errNotFound) {
		t.Errorf("Replace missing = %v", err)
	}
	if err := items.Replace(&s, item{ID: "a", Tags: []string{"y"}}); err != nil || s[0].Tags[0] != "y" {
		t.Errorf("Replace = %v, %+v", err, s)
	}
	items.Put(&s, item{ID: "b"})
	items.Put(&s, item{ID: "b", Tags: []string{"z"}})
	if len(s) != 2 || s[1].Tags[0] != "z" {
		t.Errorf("Put: %+v", s)
	}
	if err := items.Edit(&s, "b", func(it *item) { it.Tags = append(it.Tags, "w") }); err != nil || len(s[1].Tags) != 2 {
		t.Errorf("Edit = %v, %+v", err, s)
	}
	if err := items.Edit(&s, "c", func(*item) {}); !errors.Is(err, errNotFound) {
		t.Errorf("Edit missing = %v", err)
	}
	if err := items.Delete(&s, "a"); err != nil || len(s) != 1 || s[0].ID != "b" {
		t.Errorf("Delete = %v, %+v", err, s)
	}
	if err := items.Delete(&s, "a"); !errors.Is(err, errNotFound) {
		t.Errorf("Delete twice = %v", err)
	}
}
