package api

import (
	"errors"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/tmac1973/llama-toolchest/internal/endpoints"
	"github.com/tmac1973/llama-toolchest/internal/forks"
	"github.com/tmac1973/llama-toolchest/internal/generation"
	"github.com/tmac1973/llama-toolchest/internal/jsonstore"
)

// Damaged settings files do not stop toolchest: each store opens
// read-only, the pages say why, and changes are refused with the reason.
// The files on disk are not touched.
func TestDamagedStoresAreReadOnly(t *testing.T) {
	s := newTestServer(t)
	dir := s.cfg.DataDir
	s.cfg.GenerationEnabled = true
	s.cfg.ForksEnabled = true
	broken := []byte(`{"schema_version": 1, `)
	for _, p := range []string{generation.StorePath(dir), forks.StorePath(dir), endpoints.StorePath(dir)} {
		os.MkdirAll(filepath.Dir(p), 0o755)
		if err := os.WriteFile(p, broken, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	s.gen = generation.Load(dir)
	s.forks = forks.Load(dir)
	s.endpoints = endpoints.Load(dir)

	notes := s.storeNotices(false)
	if len(notes) != 2 || !strings.Contains(notes[0], "generation.json could not be parsed") ||
		!strings.Contains(notes[1], "forks.json could not be parsed") {
		t.Errorf("page notices %q", notes)
	}
	if all := s.storeNotices(true); len(all) != 3 {
		t.Errorf("startup notices %q, want 3", all)
	}

	rec := httptest.NewRecorder()
	s.handleModelsPage(rec, httptest.NewRequest("GET", "/models", nil))
	if body := rec.Body.String(); !strings.Contains(body, "generation.json could not be parsed") ||
		!strings.Contains(body, `role="alert"`) {
		t.Errorf("models page has no warning")
	}
	if v := s.endpointsView(t.Context()); !strings.Contains(v.ReadOnly, "endpoints.json could not be parsed") {
		t.Errorf("endpoints card: %q", v.ReadOnly)
	}

	if err := s.gen.AddModelSet(generation.ModelSet{ID: "x"}); !errors.Is(err, jsonstore.ErrReadOnly) ||
		!strings.Contains(err.Error(), "Generation settings will not be saved") {
		t.Errorf("AddModelSet = %v", err)
	}
	if _, err := s.endpoints.Put(endpoints.Endpoint{ID: "e", BaseURL: "http://h:1", Models: []string{"m"}}, false); !errors.Is(err, jsonstore.ErrReadOnly) {
		t.Errorf("endpoints Put = %v", err)
	}
	for _, p := range []string{generation.StorePath(dir), forks.StorePath(dir), endpoints.StorePath(dir)} {
		if b, _ := os.ReadFile(p); string(b) != string(broken) {
			t.Errorf("%s was changed: %s", p, b)
		}
	}
}

// Stores whose files are fine give no notices.
func TestStoreNoticesNone(t *testing.T) {
	s := newTestServer(t)
	s.cfg.GenerationEnabled = true
	s.gen = generation.Load(s.cfg.DataDir)
	if n := s.storeNotices(true); len(n) != 0 {
		t.Errorf("notices %q", n)
	}
}
