package api

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"strings"
	"testing"

	"github.com/tmac1973/llama-toolchest/internal/config"
	"github.com/tmac1973/llama-toolchest/internal/monitor"
	"github.com/tmac1973/llama-toolchest/internal/radiance/radiancetest"
)

func TestBasaltSupportedOn(t *testing.T) {
	gpu := func(arch string) monitor.GPUInfo { return monitor.GPUInfo{Arch: arch} }
	cases := []struct {
		name string
		gpus []monitor.GPUInfo
		want bool
	}{
		{"no GPU", nil, false},
		{"RTX 5080", []monitor.GPUInfo{gpu("sm_120")}, true},
		{"RTX 4090", []monitor.GPUInfo{gpu("sm_89")}, false},
		{"RTX 5090 next to an RTX 3090", []monitor.GPUInfo{gpu("sm_86"), gpu("sm_120")}, true},
		{"RTX 5080 next to an AMD iGPU", []monitor.GPUInfo{{Arch: "gfx1036", IsIGPU: true}, gpu("sm_120")}, true},
		{"AMD", []monitor.GPUInfo{gpu("gfx1201")}, false},
		{"Apple, or an architecture the monitor cannot read", []monitor.GPUInfo{{Name: "Apple M4"}}, false},
	}
	for _, c := range cases {
		if got := basaltSupportedOn(c.gpus); got != c.want {
			t.Errorf("%s: %v, want %v", c.name, got, c.want)
		}
	}
}

func TestBasaltOnNeedsSupport(t *testing.T) {
	s := newTestServer(t)
	s.testGPUReadings = func() []monitor.GPUInfo { return []monitor.GPUInfo{{Arch: "sm_120"}} }
	if s.basaltOn() {
		t.Error("on with the switch off")
	}
	s.cfg.BasaltEnabled = true
	if !s.basaltOn() {
		t.Error("off on a Blackwell host with the switch on")
	}
	s.testGPUReadings = func() []monitor.GPUInfo { return []monitor.GPUInfo{{Arch: "sm_86"}} }
	if s.basaltOn() {
		t.Error("on without a Blackwell GPU")
	}
}

func TestBasaltSwitchSavesAndReloads(t *testing.T) {
	s := newSettingsServer(t, &config.Config{LlamaPort: 8080, ListenAddr: ":3000"})
	put := func(contentType, body string) *httptest.ResponseRecorder {
		req := httptest.NewRequest("PUT", "/api/settings", strings.NewReader(body))
		req.Header.Set("Content-Type", contentType)
		if contentType != "application/json" {
			req.Header.Set("HX-Request", "true")
		}
		rec := httptest.NewRecorder()
		s.handleUpdateSettings(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("PUT %s: %d %s", body, rec.Code, rec.Body)
		}
		return rec
	}
	const form = "application/x-www-form-urlencoded"
	saved := func() string {
		data, err := os.ReadFile(s.configPath)
		if err != nil {
			t.Fatal(err)
		}
		return string(data)
	}

	// Another card's form leaves the switch alone and adds no key.
	put(form, url.Values{"radiance_touched": {"1"}}.Encode())
	if s.cfg.BasaltEnabled || strings.Contains(saved(), "basalt") {
		t.Errorf("another form: basalt %v, config:\n%s", s.cfg.BasaltEnabled, saved())
	}

	on := url.Values{"basalt_touched": {"1"}, "basalt_enabled": {"on"}}.Encode()
	if got := put(form, on).Header().Get("HX-Refresh"); got != "true" || !s.cfg.BasaltEnabled {
		t.Fatalf("switched on: basalt %v, HX-Refresh %q", s.cfg.BasaltEnabled, got)
	}
	cfg, err := config.Load(s.configPath)
	if err != nil {
		t.Fatal(err)
	}
	if !cfg.BasaltEnabled {
		t.Error("BasaltEnabled not saved in the config file")
	}
	if got := put(form, on).Header().Get("HX-Refresh"); got != "" {
		t.Errorf("saved while on: HX-Refresh %q, want none", got)
	}
	off := url.Values{"basalt_touched": {"1"}}.Encode()
	if got := put(form, off).Header().Get("HX-Refresh"); got != "true" || s.cfg.BasaltEnabled {
		t.Errorf("switched off: basalt %v, HX-Refresh %q", s.cfg.BasaltEnabled, got)
	}

	// The JSON API sets and reports it too, and leaves it alone when a
	// request does not name it.
	put("application/json", `{"basalt_enabled":true}`)
	put("application/json", `{"radiance_enabled":false}`)
	rec := httptest.NewRecorder()
	s.handleGetSettings(rec, httptest.NewRequest(http.MethodGet, "/api/settings", nil))
	if !s.cfg.BasaltEnabled || !strings.Contains(rec.Body.String(), `"basalt_enabled":true`) {
		t.Errorf("JSON: basalt %v, GET %s", s.cfg.BasaltEnabled, rec.Body)
	}
}

// The card shows on hosts with a Blackwell GPU, says when no container
// engine answered, and stays on any host while the switch is on.
func TestBasaltCardOnSettingsPage(t *testing.T) {
	s := newTestServer(t)
	page := func(arch string) string {
		s.testGPUReadings = func() []monitor.GPUInfo { return []monitor.GPUInfo{{Arch: arch}} }
		rec := httptest.NewRecorder()
		s.handleSettingsPage(rec, httptest.NewRequest("GET", "/settings", nil))
		if rec.Code != http.StatusOK {
			t.Fatalf("settings page: %d %s", rec.Code, rec.Body)
		}
		return rec.Body.String()
	}
	const card, noEngine, noGPU = `id="basalt"`, "no container engine answered", "no NVIDIA Blackwell GPU"
	for _, arch := range []string{"sm_89", "gfx1201", ""} {
		if strings.Contains(page(arch), card) {
			t.Errorf("the card shows on a host with GPU %q", arch)
		}
	}
	body := page("sm_120")
	if !strings.Contains(body, card) || !strings.Contains(body, `name="basalt_enabled"`) || !strings.Contains(body, noEngine) {
		t.Error("Blackwell without an engine: no card, or no note about the engine")
	}
	s.engine = radiancetest.NewFakeEngine(t.TempDir())
	if body := page("sm_120"); !strings.Contains(body, card) || strings.Contains(body, noEngine) || strings.Contains(body, noGPU) {
		t.Error("Blackwell with an engine: no card, or a note")
	}
	s.cfg.BasaltEnabled = true
	if body := page("sm_89"); !strings.Contains(body, card) || !strings.Contains(body, noGPU) {
		t.Error("switched on without a Blackwell GPU: the switch cannot be turned off")
	}
}
