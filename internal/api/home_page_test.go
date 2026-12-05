package api

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestHomePageIsPhoneLauncher(t *testing.T) {
	s := newTestServer(t)
	rec := httptest.NewRecorder()
	s.handleIndex(rec, httptest.NewRequest(http.MethodGet, "/", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("status %d, want 200", rec.Code)
	}
	body := rec.Body.String()
	for _, want := range []string{
		`data-nav="home"`,
		`class="phone-back"`,
		`href="/server"`,
		`href="/models"`,
		`href="/models/browse"`,
		`href="/builds"`,
		`href="/benchmarks"`,
		`href="/settings"`,
		`href="/help"`,
		`class="nav-hint"`,
		`min-width: 961px`,
		`id="monitor-bar"`,
	} {
		if !strings.Contains(body, want) {
			t.Errorf("home page missing %q", want)
		}
	}
}
