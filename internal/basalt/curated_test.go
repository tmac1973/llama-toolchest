package basalt

import (
	"path/filepath"
	"strings"
	"testing"
)

// Each curated pack makes a valid instance, goes where a download puts
// it, and is found by its name and size in any folder.
func TestCurated(t *testing.T) {
	all := qwen4()
	all.Models = nil
	ids := map[string]bool{}
	for _, c := range CuratedModels() {
		if c.ID == "" || c.Title == "" || ids[c.ID] {
			t.Errorf("%q: no ID, no title, or an ID that is used twice", c.ID)
		}
		ids[c.ID] = true
		if want := strings.ReplaceAll(c.Repo, "/", "--") + "/" + c.File; c.Entry.File != want || c.Entry.Curated != c.ID {
			t.Errorf("%s: entry %+v, want the file %s", c.ID, c.Entry, want)
		}
		if n := c.Entry.MaxContext; n == 0 || n%1024 != 0 {
			t.Errorf("%s: a context of %d tokens", c.ID, n)
		}
		for _, file := range []string{c.Entry.File, filepath.Base(c.File)} {
			if got, ok := FindCurated(file, c.SizeBytes); !ok || got.ID != c.ID {
				t.Errorf("FindCurated(%s) = %q, %v", file, got.ID, ok)
			}
		}
		if _, ok := FindCurated(c.File, c.SizeBytes-1); ok {
			t.Errorf("%s: a file with another size was found", c.ID)
		}
		all.Models = append(all.Models, c.Entry)
	}
	// One instance with every pack: the entries are valid, and no two have
	// the same model name.
	if err := Validate(all); err != nil {
		t.Error(err)
	}
	if _, ok := FindCurated("other.basalt", 34_384_266_513); ok {
		t.Error("a file with another name was found")
	}
}
