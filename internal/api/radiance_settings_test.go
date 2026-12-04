package api

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/tmac1973/llama-toolchest/internal/config"
	"github.com/tmac1973/llama-toolchest/internal/monitor"
)

func TestRadianceSupportedOn(t *testing.T) {
	gpu := func(arch string) monitor.GPUInfo { return monitor.GPUInfo{Arch: arch} }
	igpu := func(arch string) monitor.GPUInfo { return monitor.GPUInfo{Arch: arch, IsIGPU: true} }
	cases := []struct {
		name string
		gpus []monitor.GPUInfo
		ok   bool
		note string // a part of the note; "" means no note
	}{
		{"no GPU", nil, false, ""},
		{"NVIDIA", []monitor.GPUInfo{{Name: "RTX A4000"}}, false, ""},
		// The monitor reads NVIDIA architectures too; they are not gfx.
		{"NVIDIA with arch", []monitor.GPUInfo{gpu("sm_86"), gpu("sm_86")}, false, ""},
		{"RDNA4", []monitor.GPUInfo{gpu("gfx1201"), gpu("gfx1201")}, true, ""},
		{"RX 9060", []monitor.GPUInfo{gpu("gfx1200")}, true, ""},
		{"RDNA4 + iGPU", []monitor.GPUInfo{gpu("gfx1201"), igpu("gfx1036")}, true, ""},
		{"RDNA3", []monitor.GPUInfo{gpu("gfx1100")}, true, "less tuned"},
		{"RDNA3 + RDNA4", []monitor.GPUInfo{gpu("gfx1100"), gpu("gfx1201")}, true, "less tuned"},
		{"Strix Halo", []monitor.GPUInfo{igpu("gfx1151")}, true, "no kernels for gfx1151"},
		{"RDNA2", []monitor.GPUInfo{gpu("gfx1030"), gpu("gfx1030")}, true, "no kernels for gfx1030."},
		{"iGPU only", []monitor.GPUInfo{igpu("gfx1036")}, true, "no kernels for gfx1036"},
	}
	for _, c := range cases {
		ok, note := radianceSupportedOn(c.gpus)
		if ok != c.ok {
			t.Errorf("%s: ok = %v, want %v", c.name, ok, c.ok)
		}
		if (c.note == "") != (note == "") || !strings.Contains(note, c.note) {
			t.Errorf("%s: note = %q, want one containing %q", c.name, note, c.note)
		}
	}
}

func TestRadianceOnNeedsSupport(t *testing.T) {
	s := newTestServer(t)
	s.cfg.RadianceEnabled = true
	s.testGPUReadings = func() []monitor.GPUInfo { return []monitor.GPUInfo{{Name: "RTX A4000"}} }
	if s.radianceOn() {
		t.Error("radianceOn on an NVIDIA host")
	}
	s.testGPUReadings = func() []monitor.GPUInfo { return []monitor.GPUInfo{{Arch: "gfx1201"}} }
	if !s.radianceOn() {
		t.Error("radianceOn off on an RDNA4 host with the switch on")
	}
	s.cfg.RadianceEnabled = false
	if s.radianceOn() {
		t.Error("radianceOn with the switch off")
	}
}

func TestRadianceSwitchSavesAndReloads(t *testing.T) {
	s := newSettingsServer(t, &config.Config{LlamaPort: 8080, ListenAddr: ":3000"})
	put := func(form url.Values) string {
		req := httptest.NewRequest("PUT", "/api/settings", strings.NewReader(form.Encode()))
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		req.Header.Set("HX-Request", "true")
		rec := httptest.NewRecorder()
		s.handleUpdateSettings(rec, req)
		return rec.Header().Get("HX-Refresh")
	}
	on := url.Values{"radiance_touched": {"1"}, "radiance_enabled": {"on"}}
	if got := put(on); got != "true" || !s.cfg.RadianceEnabled {
		t.Fatalf("switched on: radiance %v, HX-Refresh %q", s.cfg.RadianceEnabled, got)
	}
	cfg, err := config.Load(s.configPath)
	if err != nil {
		t.Fatal(err)
	}
	if !cfg.RadianceEnabled {
		t.Error("RadianceEnabled not persisted to the config file")
	}
	if got := put(on); got != "" {
		t.Errorf("saved while on: HX-Refresh %q, want none", got)
	}
	if got := put(url.Values{"radiance_touched": {"1"}}); got != "true" || s.cfg.RadianceEnabled {
		t.Errorf("switched off: radiance %v, HX-Refresh %q", s.cfg.RadianceEnabled, got)
	}

	// The JSON API sets and reports it too.
	req := httptest.NewRequest(http.MethodPut, "/api/settings", strings.NewReader(`{"radiance_enabled":true}`))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	s.handleUpdateSettings(rec, req)
	if rec.Code != http.StatusOK || !s.cfg.RadianceEnabled {
		t.Fatalf("JSON PUT: %d, radiance %v", rec.Code, s.cfg.RadianceEnabled)
	}
	rec = httptest.NewRecorder()
	s.handleGetSettings(rec, httptest.NewRequest(http.MethodGet, "/api/settings", nil))
	if !strings.Contains(rec.Body.String(), `"radiance_enabled":true`) {
		t.Errorf("GET does not report radiance_enabled: %s", rec.Body)
	}
}

// The Settings card shows only where Radiance can run, with the host's
// note.
func TestRadianceCardOnSettingsPage(t *testing.T) {
	s := newTestServer(t)
	page := func(gpus ...monitor.GPUInfo) string {
		s.testGPUReadings = func() []monitor.GPUInfo { return gpus }
		rec := httptest.NewRecorder()
		s.handleSettingsPage(rec, httptest.NewRequest("GET", "/settings", nil))
		if rec.Code != http.StatusOK {
			t.Fatalf("settings page: %d %s", rec.Code, rec.Body)
		}
		return rec.Body.String()
	}
	if body := page(monitor.GPUInfo{Name: "RTX A4000"}); strings.Contains(body, `id="radiance"`) {
		t.Error("the Radiance card shows on an NVIDIA host")
	}
	body := page(monitor.GPUInfo{Arch: "gfx1201"})
	if !strings.Contains(body, `id="radiance"`) || !strings.Contains(body, `name="radiance_enabled"`) ||
		strings.Contains(body, "less tuned") {
		t.Error("RDNA4: card missing, or shows a note")
	}
	if body := page(monitor.GPUInfo{Arch: "gfx1100"}); !strings.Contains(body, "less tuned upstream") {
		t.Error("RDNA3: no note")
	}
}
