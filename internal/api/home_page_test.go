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
		`href="/server"`,
		`href="/models"`,
		`href="/models/browse"`,
		`href="/builds"`,
		`href="/benchmarks"`,
		`href="/settings"`,
		`href="/help"`,
		`class="nav-hint"`,
		`id="monitor-bar"`,
	} {
		if !strings.Contains(body, want) {
			t.Errorf("home page missing %q", want)
		}
	}
	// The head script and the @media rule must use the same query, or a
	// window could get the launcher with no phone shell (or the reverse).
	const query = "(max-width: 768px), (max-width: 960px) and (pointer: coarse)"
	if n := strings.Count(body, query); n != 2 {
		t.Errorf("phone query %q appears %d times, want 2 (head script and @media)", query, n)
	}
	if strings.Contains(body, `class="phone-bar"`) {
		t.Error("the home screen should not have the Sections bar")
	}
}

func TestSectionPageHasPhoneBar(t *testing.T) {
	s := newTestServer(t)
	rec := httptest.NewRecorder()
	s.render(rec, "help.html", pageData{Title: "Help", Nav: "help"})
	body := rec.Body.String()
	for _, want := range []string{`class="phone-bar"`, `class="phone-back"`, `class="phone-summary"`} {
		if !strings.Contains(body, want) {
			t.Errorf("section page missing %q", want)
		}
	}
	if strings.Contains(body, "location.replace") {
		t.Error("only the home screen should send wide windows to Server")
	}
}
