package api

import (
	"bytes"
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/tmac1973/llama-toolchest/internal/config"
	"github.com/tmac1973/llama-toolchest/internal/huggingface"
	"github.com/tmac1973/llama-toolchest/internal/modelscope"
	"github.com/tmac1973/llama-toolchest/internal/modelsource"
	"github.com/tmac1973/llama-toolchest/internal/presets"
)

// renderSettings renders the settings page with the two token flags set
// as given. The struct mirrors the handler's anonymous one; a mismatch
// shows up here as a template execution error.
func renderSettings(t *testing.T, hasHF, hasMS bool) string {
	t.Helper()
	base := testTemplates(t, "templates/layout.html", "templates/settings.html", "templates/partials/*.html")
	data := struct {
		pageData
		ProxyEndpoint     string
		LlamaPort         int
		HasAPIKey         bool
		HasHFToken        bool
		HasMSToken        bool
		DefaultSource     string
		HasExtURL         bool
		ExternalURL       string
		ExternalURLEnv    string
		ExternalURLInUse  string
		DataDir           string
		ModelsDir         string
		DefaultModelsDir  string
		AutoStart         bool
		UIAgent           bool
		UIAgentOption     bool
		RuntimeEnvOpts    []config.RuntimeEnvOption
		RuntimeEnv        map[string]string
		RuntimeEnvExtra   string
		EnvBackends       []string
		ActiveBackend     string
		EnvWarnings       []string
		EffectiveEnv      []envLine
		GenerationEnabled bool
		ForksEnabled      bool
		RadianceEnabled   bool
		RadianceSupported bool
		RadianceNote      string
		Eviction          evictionView
		GenPortStart      int
		GenPortEnd        int
		GenPortCount      int
		InContainer       bool
		GenPortsPublished bool
	}{HasHFToken: hasHF, HasMSToken: hasMS}

	var buf bytes.Buffer
	if err := base.ExecuteTemplate(&buf, "content", data); err != nil {
		t.Fatalf("execute settings page: %v", err)
	}
	return buf.String()
}

// newSettingsServer builds the minimum Server that handleUpdateSettings
// needs: a config, somewhere to persist it, and the live clients whose
// credentials a save now pushes into.
func newSettingsServer(t *testing.T, cfg *config.Config) *Server {
	t.Helper()
	s := newTestServer(t)
	dir := s.cfg.DataDir
	cfg.DataDir = dir
	s.cfg = cfg
	s.configPath = filepath.Join(dir, "llama-toolchest.yaml")
	s.hfClient = huggingface.NewClient(cfg.HFToken)
	s.msClient = modelscope.NewClient(cfg.MSToken)
	s.presets = presets.NewFetcher(filepath.Join(dir, "cache"), cfg.HFToken)
	s.downloader = huggingface.NewDownloader(dir, dir, cfg.HFToken)
	s.downloader.RegisterProvider(modelsource.SourceModelScope, huggingface.Provider{
		URL:   s.msClient.DownloadURL,
		Token: cfg.MSToken,
	})
	return s
}

func TestSettingsPageHasBothTokenFields(t *testing.T) {
	out := renderSettings(t, false, false)
	for _, want := range []string{`name="hf_token"`, `name="ms_token"`} {
		if !strings.Contains(out, want) {
			t.Errorf("settings page missing %s", want)
		}
	}
}

// A set token is never echoed back into the page — only its presence is,
// via the placeholder. Rendering the value would leak it to anyone who
// can view the page or a screenshot of it.
func TestSettingsPagePlaceholdersReportPresenceOnly(t *testing.T) {
	set := renderSettings(t, true, true)
	if strings.Count(set, "(token is set)") != 2 {
		t.Errorf("both fields should report a set token; got %d occurrences", strings.Count(set, "(token is set)"))
	}
	unset := renderSettings(t, false, false)
	if strings.Contains(unset, "(token is set)") {
		t.Error("unset tokens should not claim to be set")
	}
	if !strings.Contains(unset, "ms_...") {
		t.Error("unset ModelScope field should show its placeholder hint")
	}
}

// Saving one token must not blank the other: the form posts both fields
// and an empty one means "leave it alone", not "clear it". Getting this
// wrong would wipe a working HuggingFace token the first time someone
// saved a ModelScope one.
func TestUpdateSettingsLeavesTheOtherTokenAlone(t *testing.T) {
	s := newSettingsServer(t, &config.Config{HFToken: "hf_existing", MSToken: "ms_existing"})

	form := url.Values{"ms_token": {"ms_new"}, "hf_token": {""}}
	req := httptest.NewRequest("PUT", "/api/settings", strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	s.handleUpdateSettings(httptest.NewRecorder(), req)

	if s.cfg.MSToken != "ms_new" {
		t.Errorf("MSToken = %q, want ms_new", s.cfg.MSToken)
	}
	if s.cfg.HFToken != "hf_existing" {
		t.Errorf("HFToken = %q, want the existing value kept", s.cfg.HFToken)
	}
}

// The JSON path treats a present key as authoritative, including an
// explicit empty string, which is how a token gets cleared.
func TestUpdateSettingsJSONSetsAndClears(t *testing.T) {
	s := newSettingsServer(t, &config.Config{MSToken: "ms_existing"})
	put := func(body string) {
		req := httptest.NewRequest("PUT", "/api/settings", strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		s.handleUpdateSettings(httptest.NewRecorder(), req)
	}

	put(`{"ms_token":"ms_new"}`)
	if s.cfg.MSToken != "ms_new" {
		t.Errorf("MSToken = %q, want ms_new", s.cfg.MSToken)
	}
	put(`{"ms_token":""}`)
	if s.cfg.MSToken != "" {
		t.Errorf("MSToken = %q, want it cleared by an explicit empty value", s.cfg.MSToken)
	}
	// An absent key leaves the value alone.
	s.cfg.MSToken = "ms_kept"
	put(`{"llama_port":9999}`)
	if s.cfg.MSToken != "ms_kept" {
		t.Errorf("MSToken = %q, want it untouched when the key is absent", s.cfg.MSToken)
	}
}

// The token must reach the config file, or it is forgotten on restart.
func TestUpdateSettingsPersistsMSToken(t *testing.T) {
	s := newSettingsServer(t, &config.Config{})
	path := s.configPath

	req := httptest.NewRequest("PUT", "/api/settings", strings.NewReader(`{"ms_token":"ms_persisted"}`))
	req.Header.Set("Content-Type", "application/json")
	s.handleUpdateSettings(httptest.NewRecorder(), req)

	saved, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("config not written: %v", err)
	}
	if !strings.Contains(string(saved), "ms_persisted") {
		t.Errorf("ms_token missing from the saved config:\n%s", saved)
	}
}

func TestSettingsPageDefaultSourceSelect(t *testing.T) {
	base := testTemplates(t, "templates/layout.html", "templates/settings.html", "templates/partials/*.html")
	render := func(def string) string {
		data := struct {
			pageData
			ProxyEndpoint     string
			LlamaPort         int
			HasAPIKey         bool
			HasHFToken        bool
			HasMSToken        bool
			DefaultSource     string
			HasExtURL         bool
			ExternalURL       string
			ExternalURLEnv    string
			ExternalURLInUse  string
			DataDir           string
			ModelsDir         string
			DefaultModelsDir  string
			AutoStart         bool
			UIAgent           bool
			UIAgentOption     bool
			RuntimeEnvOpts    []config.RuntimeEnvOption
			RuntimeEnv        map[string]string
			RuntimeEnvExtra   string
			EnvBackends       []string
			ActiveBackend     string
			EnvWarnings       []string
			EffectiveEnv      []envLine
			GenerationEnabled bool
			ForksEnabled      bool
			RadianceEnabled   bool
			RadianceSupported bool
			RadianceNote      string
			Eviction          evictionView
			GenPortStart      int
			GenPortEnd        int
			GenPortCount      int
			InContainer       bool
		}{DefaultSource: def}
		var buf bytes.Buffer
		if err := base.ExecuteTemplate(&buf, "content", data); err != nil {
			t.Fatalf("execute (default=%q): %v", def, err)
		}
		return buf.String()
	}

	// The selected option must reflect the stored preference, or saving
	// the form would silently reset it to HuggingFace.
	ms := render("modelscope")
	if !strings.Contains(ms, `value="modelscope" selected`) {
		t.Error("ModelScope preference not preselected on the settings page")
	}
	if strings.Contains(ms, `value="hf" selected`) {
		t.Error("both options marked selected")
	}
	hf := render("")
	if !strings.Contains(hf, `value="hf" selected`) {
		t.Error("unset preference should preselect HuggingFace")
	}
	if !strings.Contains(hf, `name="default_model_source"`) {
		t.Error("settings page missing the default source control")
	}
}

// The preference round-trips through the settings API, and an
// unrecognized value is normalized rather than stored.
func TestUpdateSettingsDefaultSource(t *testing.T) {
	s := newSettingsServer(t, &config.Config{})
	put := func(body string) {
		req := httptest.NewRequest("PUT", "/api/settings", strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		s.handleUpdateSettings(httptest.NewRecorder(), req)
	}

	put(`{"default_model_source":"modelscope"}`)
	if s.cfg.DefaultModelSource != "modelscope" {
		t.Errorf("DefaultModelSource = %q, want modelscope", s.cfg.DefaultModelSource)
	}
	put(`{"default_model_source":"nonsense"}`)
	if s.cfg.DefaultModelSource != "hf" {
		t.Errorf("DefaultModelSource = %q, want an unrecognized value normalized to hf", s.cfg.DefaultModelSource)
	}

	// Form path: a select always posts, so presence means chosen.
	form := url.Values{"default_model_source": {"modelscope"}}
	req := httptest.NewRequest("PUT", "/api/settings", strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	s.handleUpdateSettings(httptest.NewRecorder(), req)
	if s.cfg.DefaultModelSource != "modelscope" {
		t.Errorf("form path: DefaultModelSource = %q, want modelscope", s.cfg.DefaultModelSource)
	}
}

// The point of applying credentials on save: a token set in Settings must
// reach the next outbound request, not the next restart. Assert on the
// Authorization header a client actually sends, since that is the only
// thing that decides whether a gated repo downloads.
func TestSavedTokenReachesTheWire(t *testing.T) {
	var gotAuth string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotAuth = r.Header.Get("Authorization")
		w.Write([]byte(`{"Code":200,"Success":true,"Data":{"Model":{"Models":[]}}}`))
	}))
	defer srv.Close()

	s := newSettingsServer(t, &config.Config{})
	ms := modelscope.NewClient("")
	ms.SetHTTPClientForTest(srv.Client(), srv.URL)
	s.msClient = ms

	// Before: no credential.
	if _, err := ms.Search(context.Background(), "q"); err != nil {
		t.Fatalf("search: %v", err)
	}
	if gotAuth != "" {
		t.Fatalf("unexpected Authorization before a token was set: %q", gotAuth)
	}

	// Save a token through the real handler.
	req := httptest.NewRequest("PUT", "/api/settings", strings.NewReader(`{"ms_token":"ms_live"}`))
	req.Header.Set("Content-Type", "application/json")
	s.handleUpdateSettings(httptest.NewRecorder(), req)

	// After: the very next request carries it, with no restart.
	if _, err := ms.Search(context.Background(), "q"); err != nil {
		t.Fatalf("search after save: %v", err)
	}
	if gotAuth != "Bearer ms_live" {
		t.Errorf("Authorization = %q, want the token saved a moment ago", gotAuth)
	}
}

// Swapping a token while requests are in flight must not race: that is
// the reason the token lives behind a lock inside each client rather than
// the Server swapping client pointers. Run with -race to mean anything.
func TestTokenSwapIsSafeUnderConcurrency(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte(`{"Code":200,"Success":true,"Data":{"Model":{"Models":[]}}}`))
	}))
	defer srv.Close()

	c := modelscope.NewClient("start")
	c.SetHTTPClientForTest(srv.Client(), srv.URL)

	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for j := 0; j < 20; j++ {
				c.Search(context.Background(), "q")
			}
		}()
	}
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			for j := 0; j < 20; j++ {
				c.SetToken("tok")
			}
		}(i)
	}
	wg.Wait()
}

// A JSON body sent with a charset suffix is still JSON. The handlers used
// to match the content type exactly, read this as a form with no fields,
// and change nothing.
func TestUpdateSettingsJSONWithCharset(t *testing.T) {
	s := newSettingsServer(t, &config.Config{MSToken: "ms_existing"})
	req := httptest.NewRequest("PUT", "/api/settings", strings.NewReader(`{"ms_token":"ms_new"}`))
	req.Header.Set("Content-Type", "application/json; charset=utf-8")
	s.handleUpdateSettings(httptest.NewRecorder(), req)

	if s.cfg.MSToken != "ms_new" {
		t.Errorf("MSToken = %q, want ms_new from the JSON body", s.cfg.MSToken)
	}
}

// The proxy endpoint shown after a save comes from the configured external
// URL, so it is escaped like every other value put into HTML.
func TestSettingsSaveEscapesTheProxyEndpoint(t *testing.T) {
	s := newSettingsServer(t, &config.Config{ExternalURL: `http://x/<script>alert(1)</script>`})
	req := httptest.NewRequest("PUT", "/api/settings", strings.NewReader(url.Values{"hf_token": {""}}.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("HX-Request", "true")
	rec := httptest.NewRecorder()
	s.handleUpdateSettings(rec, req)

	if strings.Contains(rec.Body.String(), "<script>") {
		t.Errorf("external URL was not escaped:\n%s", rec.Body.String())
	}
}

// The config file holds the tokens and the API key, so only its owner may
// read it.
func TestSettingsFileIsOwnerOnly(t *testing.T) {
	s := newSettingsServer(t, &config.Config{})
	req := httptest.NewRequest("PUT", "/api/settings", strings.NewReader(url.Values{"hf_token": {"hf_new"}}.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	s.handleUpdateSettings(httptest.NewRecorder(), req)

	info, err := os.Stat(s.configPath)
	if err != nil {
		t.Fatal(err)
	}
	if perm := info.Mode().Perm(); perm != 0o600 {
		t.Errorf("config file mode %o, want 600", perm)
	}
}

// A failed save used to be ignored: the page said "Settings saved." and
// the change was gone after a restart.
func TestSettingsSaveFailureIsReported(t *testing.T) {
	s := newSettingsServer(t, &config.Config{})
	s.configPath = filepath.Join(s.configPath, "not-a-dir", "x.yaml") // parent is a file once written
	os.WriteFile(filepath.Dir(filepath.Dir(s.configPath)), []byte("x"), 0o644)

	req := httptest.NewRequest("PUT", "/api/settings", strings.NewReader(url.Values{"hf_token": {"hf_new"}}.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("HX-Request", "true")
	rec := httptest.NewRecorder()
	s.handleUpdateSettings(rec, req)

	if out := rec.Body.String(); !strings.Contains(out, "Settings not saved") || strings.Contains(out, "Settings saved.") {
		t.Errorf("failure not reported:\n%s", out)
	}
}

// A blank secret field keeps the saved value, so the form had no way to
// remove a token or key. The clear_* checkbox removes it; a value typed in
// the field still wins over the checkbox.
func TestUpdateSettingsFormCanClearSecrets(t *testing.T) {
	s := newSettingsServer(t, &config.Config{HFToken: "hf_old", MSToken: "ms_old", APIKey: "sk-old"})
	form := url.Values{
		"hf_token": {""}, "clear_hf_token": {"1"}, // removed
		"ms_token": {""},                               // kept
		"api_key":  {"sk-new"}, "clear_api_key": {"1"}, // typed value wins
	}
	req := httptest.NewRequest("PUT", "/api/settings", strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	s.handleUpdateSettings(httptest.NewRecorder(), req)

	if s.cfg.HFToken != "" || s.cfg.MSToken != "ms_old" || s.cfg.APIKey != "sk-new" {
		t.Errorf("hf %q, ms %q, key %q; want hf removed, ms kept, key replaced", s.cfg.HFToken, s.cfg.MSToken, s.cfg.APIKey)
	}
}

// The clear checkboxes are offered only for a secret that is saved.
func TestSettingsPageOffersClearOnlyWhenSet(t *testing.T) {
	if out := renderSettings(t, true, false); !strings.Contains(out, `name="clear_hf_token"`) || strings.Contains(out, `name="clear_ms_token"`) {
		t.Errorf("HF token set, ModelScope not: clear boxes shown wrong")
	}
}
