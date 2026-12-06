package api

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"strings"
	"testing"

	"github.com/tmac1973/llama-toolchest/internal/backup"
	"github.com/tmac1973/llama-toolchest/internal/config"
	"github.com/tmac1973/llama-toolchest/internal/forks"
)

func TestForksSwitchSavesAndReloads(t *testing.T) {
	s := newSettingsServer(t, &config.Config{LlamaPort: 8080, ListenAddr: ":3000"})
	put := func(form url.Values) string {
		req := httptest.NewRequest("PUT", "/api/settings", strings.NewReader(form.Encode()))
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		req.Header.Set("HX-Request", "true")
		rec := httptest.NewRecorder()
		s.handleUpdateSettings(rec, req)
		return rec.Header().Get("HX-Refresh")
	}
	on := url.Values{"forks_touched": {"1"}, "forks_enabled": {"on"}}

	if got := put(on); got != "true" || !s.cfg.ForksEnabled {
		t.Fatalf("switched on: forks %v, HX-Refresh %q", s.cfg.ForksEnabled, got)
	}
	cfg, err := config.Load(s.configPath)
	if err != nil {
		t.Fatal(err)
	}
	if !cfg.ForksEnabled {
		t.Error("ForksEnabled not persisted to the config file")
	}
	if got := put(on); got != "" {
		t.Errorf("saved while on: HX-Refresh %q, want none", got)
	}
	// An unchecked switch posts only the marker.
	if got := put(url.Values{"forks_touched": {"1"}}); got != "true" || s.cfg.ForksEnabled {
		t.Errorf("switched off: forks %v, HX-Refresh %q", s.cfg.ForksEnabled, got)
	}
}

func TestForksSwitchJSON(t *testing.T) {
	s := newSettingsServer(t, &config.Config{LlamaPort: 8080, ListenAddr: ":3000"})
	req := httptest.NewRequest(http.MethodPut, "/api/settings", strings.NewReader(`{"forks_enabled":true}`))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	s.handleUpdateSettings(rec, req)
	if rec.Code != http.StatusOK || !s.cfg.ForksEnabled {
		t.Fatalf("PUT: %d, forks %v", rec.Code, s.cfg.ForksEnabled)
	}
	rec = httptest.NewRecorder()
	s.handleGetSettings(rec, httptest.NewRequest(http.MethodGet, "/api/settings", nil))
	if !strings.Contains(rec.Body.String(), `"forks_enabled":true`) {
		t.Errorf("GET does not report forks_enabled: %s", rec.Body)
	}
}

// Forks hold GPUs the router cannot see, as generation backends do.
// llama.cpp stays chosen with forks on, can be chosen then, and a restore
// keeps it: toolchest decides what to unload from the next start.
func TestForksKeepLlamaCppEviction(t *testing.T) {
	s := newSettingsServer(t, &config.Config{ModelsMax: 1, Eviction: config.EvictionOff})
	putSettings(t, s, url.Values{"eviction": {"llamacpp"}})
	putSettings(t, s, url.Values{"forks_touched": {"1"}, "forks_enabled": {"on"}})
	if !s.cfg.ForksEnabled || s.cfg.Eviction != config.EvictionLlamaCpp {
		t.Fatalf("forks on: forks %v, eviction %q; want on and llamacpp", s.cfg.ForksEnabled, s.cfg.Eviction)
	}
	if v := s.evictionInfo(); v.Checked != config.EvictionToolchest || v.LlamaCppBlocked != "Not with llama.cpp forks on" {
		t.Errorf("forks on: %+v; want toolchest in effect", v)
	}

	putSettings(t, s, url.Values{"eviction": {"off"}})
	if rec := putSettingsJSON(t, s, `{"eviction":"llamacpp"}`); rec.Code != http.StatusOK || s.cfg.Eviction != config.EvictionLlamaCpp {
		t.Errorf("JSON with forks on: %d, eviction %q; want llamacpp", rec.Code, s.cfg.Eviction)
	}

	s.cfg.Eviction = config.EvictionOff
	on := true
	if _, err := s.restoreDeps().ApplySettings(backup.Settings{RouterMemory: &on}); err != nil {
		t.Fatal(err)
	}
	if s.cfg.Eviction != config.EvictionLlamaCpp {
		t.Errorf("restore of an old backup: eviction %q, want llamacpp", s.cfg.Eviction)
	}
	tc := config.EvictionToolchest
	if _, err := s.restoreDeps().ApplySettings(backup.Settings{Eviction: &tc, RouterMemory: &on}); err != nil {
		t.Fatal(err)
	}
	if s.cfg.Eviction != config.EvictionToolchest {
		t.Errorf("restore: eviction %q, want toolchest (eviction wins)", s.cfg.Eviction)
	}
}

func TestSettingsPageForksSwitch(t *testing.T) {
	out := renderSettings(t, false, false)
	for _, want := range []string{`id="forks"`, `name="forks_touched"`, `name="forks_enabled"`, "llama.cpp forks (experimental)"} {
		if !strings.Contains(out, want) {
			t.Errorf("settings page lacks %s", want)
		}
	}
}

func TestForkSwitchesForm(t *testing.T) {
	s := newSettingsServer(t, &config.Config{LlamaPort: 8080, ListenAddr: ":3000", ForksEnabled: true})
	// Only llamAmpere is checked: Avalon goes off, and the page reloads.
	req := httptest.NewRequest("PUT", "/api/settings", strings.NewReader(url.Values{"fork_off_touched": {"1"}, "fork_on": {"llamampere"}}.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("HX-Request", "true")
	rec := httptest.NewRecorder()
	s.handleUpdateSettings(rec, req)
	if got := rec.Header().Get("HX-Refresh"); got != "true" {
		t.Errorf("HX-Refresh %q, want true", got)
	}
	if !slices.Equal(s.cfg.ForksOff, []string{"avalon"}) || s.cfg.ForkOn("avalon") || !s.cfg.ForkOn("llamampere") {
		t.Fatalf("ForksOff = %v", s.cfg.ForksOff)
	}
	cfg, err := config.Load(s.configPath)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(cfg.ForksOff, []string{"avalon"}) {
		t.Errorf("not persisted: %v", cfg.ForksOff)
	}
	// Saving the main switch leaves the per-fork ones as they are.
	putSettings(t, s, url.Values{"forks_touched": {"1"}, "forks_enabled": {"on"}})
	if !slices.Equal(s.cfg.ForksOff, []string{"avalon"}) {
		t.Errorf("main switch changed ForksOff: %v", s.cfg.ForksOff)
	}
	putSettings(t, s, url.Values{"fork_off_touched": {"1"}, "fork_on": {"avalon", "llamampere"}})
	if s.cfg.ForksOff != nil {
		t.Errorf("all on: ForksOff = %v, want nil", s.cfg.ForksOff)
	}
}

func TestForkSwitchesJSON(t *testing.T) {
	s := newSettingsServer(t, &config.Config{LlamaPort: 8080, ListenAddr: ":3000", ForksEnabled: true})
	if rec := putSettingsJSON(t, s, `{"forks_off":["avalon","avalon"]}`); rec.Code != http.StatusOK || !slices.Equal(s.cfg.ForksOff, []string{"avalon"}) {
		t.Fatalf("PUT: %d, ForksOff %v", rec.Code, s.cfg.ForksOff)
	}
	if rec := putSettingsJSON(t, s, `{"forks_off":["nope"]}`); rec.Code != http.StatusBadRequest || !slices.Equal(s.cfg.ForksOff, []string{"avalon"}) {
		t.Errorf("unknown fork: %d, ForksOff %v", rec.Code, s.cfg.ForksOff)
	}
	rec := httptest.NewRecorder()
	s.handleGetSettings(rec, httptest.NewRequest(http.MethodGet, "/api/settings", nil))
	if !strings.Contains(rec.Body.String(), `"forks_off":["avalon"]`) {
		t.Errorf("GET does not report forks_off: %s", rec.Body)
	}
	if rec := putSettingsJSON(t, s, `{"forks_off":[]}`); rec.Code != http.StatusOK || s.cfg.ForksOff != nil {
		t.Errorf("clear: %d, ForksOff %v", rec.Code, s.cfg.ForksOff)
	}
}

func TestForkSwitchesPartial(t *testing.T) {
	base := testTemplates(t)
	var buf strings.Builder
	sw := []forkSwitch{{Fork: forks.Fork{ID: "avalon", Name: "Avalon"}, On: false}, {Fork: forks.Fork{ID: "llamampere", Name: "llamAmpere"}, On: true}}
	if err := base.ExecuteTemplate(&buf, "fork_switches", sw); err != nil {
		t.Fatal(err)
	}
	out := buf.String()
	for _, want := range []string{`name="fork_off_touched"`, `value="avalon"`, `value="llamampere"`} {
		if !strings.Contains(out, want) {
			t.Errorf("partial lacks %s", want)
		}
	}
	if strings.Count(out, "checked") != 1 {
		t.Errorf("want one checked switch: %s", out)
	}
}
