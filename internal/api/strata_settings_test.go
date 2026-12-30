package api

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"strings"
	"testing"

	"github.com/tmac1973/llama-toolchest/internal/config"
	"github.com/tmac1973/llama-toolchest/internal/models"
	"github.com/tmac1973/llama-toolchest/internal/monitor"
	"github.com/tmac1973/llama-toolchest/internal/radiance/radiancetest"
	"github.com/tmac1973/llama-toolchest/internal/testutil"
)

func TestStrataOnNeedsSupport(t *testing.T) {
	s := newTestServer(t)
	s.testGPUReadings = func() []monitor.GPUInfo { return []monitor.GPUInfo{{Arch: "sm_89", Driver: "580.95.05"}} }
	if s.strataOn() {
		t.Error("on with the switch off")
	}
	s.cfg.StrataEnabled = true
	if !s.strataOn() {
		t.Error("off on an RTX 4090 with the switch on")
	}
	s.testGPUReadings = func() []monitor.GPUInfo { return []monitor.GPUInfo{{Arch: "sm_89", Driver: "575.51.03"}} }
	if s.strataOn() {
		t.Error("on with a driver that is too old")
	}
}

func TestStrataSwitchSavesAndReloads(t *testing.T) {
	s := newSettingsServer(t, &config.Config{LlamaPort: 8080, ListenAddr: ":3000"})
	put := func(contentType, body string) *httptest.ResponseRecorder {
		t.Helper()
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

	// Another card's form leaves the switch alone and adds no key.
	put(form, url.Values{"basalt_touched": {"1"}}.Encode())
	if data, err := os.ReadFile(s.configPath); err != nil || s.cfg.StrataEnabled || strings.Contains(string(data), "strata") {
		t.Errorf("another form: strata %v, %v, config:\n%s", s.cfg.StrataEnabled, err, data)
	}
	load := func() bool {
		t.Helper()
		cfg, err := config.Load(s.configPath)
		if err != nil {
			t.Fatal(err)
		}
		return cfg.StrataEnabled
	}
	if load() {
		t.Error("a config without the key loads as on")
	}

	on := url.Values{"strata_touched": {"1"}, "strata_enabled": {"on"}}.Encode()
	if got := put(form, on).Header().Get("HX-Refresh"); got != "true" || !s.cfg.StrataEnabled || !load() {
		t.Errorf("switched on: strata %v, saved %v, HX-Refresh %q", s.cfg.StrataEnabled, load(), got)
	}
	if got := put(form, on).Header().Get("HX-Refresh"); got != "" {
		t.Errorf("saved while on: HX-Refresh %q, want none", got)
	}
	off := url.Values{"strata_touched": {"1"}}.Encode()
	if got := put(form, off).Header().Get("HX-Refresh"); got != "true" || s.cfg.StrataEnabled || load() {
		t.Errorf("switched off: strata %v, saved %v, HX-Refresh %q", s.cfg.StrataEnabled, load(), got)
	}

	// The JSON API sets and reports it too, and leaves it alone when a
	// request does not name it.
	put("application/json", `{"strata_enabled":true}`)
	put("application/json", `{"basalt_enabled":false}`)
	rec := httptest.NewRecorder()
	s.handleGetSettings(rec, httptest.NewRequest(http.MethodGet, "/api/settings", nil))
	if !s.cfg.StrataEnabled || !strings.Contains(rec.Body.String(), `"strata_enabled":true`) {
		t.Errorf("JSON: strata %v, GET %s", s.cfg.StrataEnabled, rec.Body)
	}
}

// The request that turns Strata on ends, although it holds the lock of the
// settings, which the scan of the library that follows it takes too.
func TestStrataSwitchScans(t *testing.T) {
	r := setupStrata(t, newSettingsServer(t, &config.Config{LlamaPort: 8080, ListenAddr: ":3000"}))
	r.cfg.StrataEnabled = false
	r.registry.Add(&models.Model{ID: "g", ModelID: "o/g", Filename: "glimmer.gguf", FilePath: r.cfg.ModelsPath() + "/g/glimmer.gguf", Arch: "x"})
	turn := func(body string) {
		t.Helper()
		done := make(chan struct{})
		go func() {
			defer close(done)
			req := httptest.NewRequest("PUT", "/api/settings", strings.NewReader(body))
			req.Header.Set("Content-Type", "application/json")
			r.handleUpdateSettings(httptest.NewRecorder(), req)
		}()
		await(t, done)
	}
	turn(`{"strata_enabled":true}`)
	testutil.Eventually(t, func() bool {
		lib, err := r.strataLibrary.json()
		return err == nil && len(lib.Builds) == 1
	}, "the scan after the switch")
	turn(`{"strata_enabled":false}`)
	if r.strataEngine.enabled() {
		t.Error("still on")
	}
}

// The card shows on hosts with a GPU that Strata supports, says what keeps
// it from running, and stays on any host while the switch is on.
func TestStrataCardOnSettingsPage(t *testing.T) {
	s := newTestServer(t)
	// card is the text of the card, "" when the page has none.
	card := func(gpus ...monitor.GPUInfo) string {
		t.Helper()
		s.testGPUReadings = func() []monitor.GPUInfo { return gpus }
		rec := httptest.NewRecorder()
		s.handleSettingsPage(rec, httptest.NewRequest("GET", "/settings", nil))
		if rec.Code != http.StatusOK {
			t.Fatalf("settings page: %d %s", rec.Code, rec.Body)
		}
		_, text, _ := strings.Cut(rec.Body.String(), `<article id="strata">`)
		text, _, _ = strings.Cut(text, "</article>")
		return text
	}
	gpu := func(arch string) monitor.GPUInfo { return monitor.GPUInfo{Arch: arch} }
	const noEngine, untested, driver = "no container engine answered", "Not tested on RX 7000 yet.", "Strata needs NVIDIA driver 580 or newer. This machine has 575.51.03."
	old4090 := monitor.GPUInfo{Arch: "sm_89", Driver: "575.51.03"}

	// "Find a setting" reads the text, so the names of the cards are in it.
	if text := card(gpu("sm_89")); !strings.Contains(text, "RTX 4090") || !strings.Contains(text, noEngine) || !strings.Contains(text, `name="strata_enabled"`) {
		t.Errorf("without an engine: no card, or no note about the engine:\n%s", text)
	}
	s.engine = radiancetest.NewFakeEngine(t.TempDir())
	for name, tc := range map[string]struct {
		gpus           []monitor.GPUInfo
		show, untested bool
	}{
		"RTX 4090":                       {[]monitor.GPUInfo{{Arch: "sm_89", Driver: "580.95.05"}}, true, false},
		"RTX 5080":                       {[]monitor.GPUInfo{gpu("sm_120")}, true, false},
		"R9700":                          {[]monitor.GPUInfo{gpu("gfx1201")}, true, false},
		"RX 7900 XTX":                    {[]monitor.GPUInfo{gpu("gfx1100")}, true, true},
		"RX 7900 XTX next to an R9700":   {[]monitor.GPUInfo{gpu("gfx1100"), gpu("gfx1201")}, true, false},
		"RX 7900 XTX and a GPU in a CPU": {[]monitor.GPUInfo{{Arch: "gfx1036", IsIGPU: true}, gpu("gfx1100")}, true, true},
		"RTX 4090 with an old driver":    {[]monitor.GPUInfo{old4090}, false, false},
		"Strix Halo":                     {[]monitor.GPUInfo{{Arch: "gfx1151", IsIGPU: true}}, false, false},
		"Apple":                          {[]monitor.GPUInfo{{Name: "Apple M4"}}, false, false},
		"no GPU":                         {nil, false, false},
	} {
		text := card(tc.gpus...)
		if (text != "") != tc.show || strings.Contains(text, untested) != tc.untested || strings.Contains(text, `class="callout"`) != tc.untested {
			t.Errorf("%s: card shows %v, want %v; not tested %v, want %v:\n%s", name, text != "", tc.show, strings.Contains(text, untested), tc.untested, text)
		}
	}

	s.cfg.StrataEnabled = true
	for want, gpus := range map[string][]monitor.GPUInfo{
		driver: {{Arch: "gfx1036", IsIGPU: true}, old4090},
		"Strata does not support this GPU (gfx1030).":                        {gpu("gfx1030")},
		"Strata needs a GPU, and llama-toolchest sees none on this machine.": nil,
	} {
		if text := card(gpus...); !strings.Contains(text, want+" You can turn it off.") || !strings.Contains(text, "checked") || strings.Contains(text, untested) {
			t.Errorf("switched on without a GPU for it: no card, or no reason %q:\n%s", want, text)
		}
	}
}
