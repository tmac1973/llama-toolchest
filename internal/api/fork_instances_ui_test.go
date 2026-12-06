package api

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/tmac1973/llama-toolchest/internal/config"
	"github.com/tmac1973/llama-toolchest/internal/forks"
)

func renderServerPage(t *testing.T, s *Server) string {
	t.Helper()
	rec := httptest.NewRecorder()
	s.handleServerPage(rec, httptest.NewRequest("GET", "/", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("server page: %d", rec.Code)
	}
	return rec.Body.String()
}

func TestServerPageForkCard(t *testing.T) {
	s, _ := forkInstanceServer(t)
	s.forks.AddInstance(forks.Instance{ID: "avalon-qwen", ForkID: "avalon", SetID: "iq3ks", GPU: 1, Port: 1})
	s.cfg.ForksEnabled = false
	if page := renderServerPage(t, s); strings.Contains(page, `class="fork-instances"`) || strings.Contains(page, `<dialog id="fork-form-dialog"`) {
		t.Error("fork tab shown with forks off")
	}
	s.cfg.ForksEnabled = true
	page := renderServerPage(t, s)
	// The tab, its panel and its log panel are checked in
	// TestServerPageEngineTabs; this checks what is inside the panel.
	for _, want := range []string{`class="fork-instances" data-fork="avalon"`,
		`hx-get="/api/forks/instances?fork=avalon"`, `<dialog id="fork-form-dialog"`, `onclick="openForkForm('avalon')"`} {
		if !strings.Contains(page, want) {
			t.Errorf("server page lacks %s", want)
		}
	}
}

func forkTable(t *testing.T, s *Server) string {
	t.Helper()
	rec := httptest.NewRecorder()
	s.handleForkInstances(rec, htmxReq("GET", "/api/forks/instances", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("table: %d %s", rec.Code, rec.Body)
	}
	return rec.Body.String()
}

func TestForkInstancesTable(t *testing.T) {
	s, port := forkInstanceServer(t)
	if body := forkTable(t, s); !strings.Contains(body, "No fork instances yet") {
		t.Errorf("empty table:\n%s", body)
	}
	s.forks.AddInstance(forks.Instance{ID: "avalon-qwen", ForkID: "avalon", SetID: "iq3ks", GPU: 1, Port: port, AutoStart: true})
	body := forkTable(t, s)
	for _, want := range []string{"avalon-qwen", "Avalon", "auto-start", "avalon-ad2c6e7-rocm", "stopped", `hx-post="/api/forks/instances/avalon-qwen/start?fork=avalon"`, "Edit", "Delete"} {
		if !strings.Contains(body, want) {
			t.Errorf("stopped row lacks %q", want)
		}
	}
	if strings.Contains(body, "Open web UI") {
		t.Error("stopped row offers the web UI")
	}
	// Forks have no pinned commit, so no build is marked untested.
	if strings.Contains(body, "untested") {
		t.Error("fork build marked untested")
	}

	// Started from the card: the table comes back with the start's
	// warnings, Stop instead of Start, and no Edit or Delete.
	s.testForkHostInfo = &forks.HostInfo{RAMGiB: 16}
	s.cfg.ExternalURL = "http://asmodean:3000"
	s.inContainerFn = func() bool { return false }
	rec := httptest.NewRecorder()
	s.handleForkInstanceAction(rec, withIDAction(htmxReq("POST", "/", nil), "avalon-qwen", "start"))
	if rec.Code != http.StatusOK {
		t.Fatalf("start: %d %s", rec.Code, rec.Body)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	s.forkMgr.WaitRunning(ctx, "avalon-qwen")
	body = forkTable(t, s)
	for _, want := range []string{"16 GiB of RAM", `hx-post="/api/forks/instances/avalon-qwen/stop?fork=avalon"`, "Open web UI", fmt.Sprintf(`href="http://asmodean:%d"`, port)} {
		if !strings.Contains(body, want) {
			t.Errorf("running row lacks %q:\n%s", want, body)
		}
	}
	if strings.Contains(body, "/start\"") || strings.Contains(body, "Edit</button>") {
		t.Error("running row still offers Start or Edit")
	}

	// Stopping clears the warnings.
	rec = httptest.NewRecorder()
	s.handleForkInstanceAction(rec, withIDAction(htmxReq("POST", "/", nil), "avalon-qwen", "stop"))
	if strings.Contains(forkTable(t, s), "16 GiB of RAM") {
		t.Error("warnings kept after stop")
	}
}

func TestForkInstanceForm(t *testing.T) {
	s, port := forkInstanceServer(t)
	get := func(target string) *httptest.ResponseRecorder {
		rec := httptest.NewRecorder()
		s.handleForkInstanceForm(rec, htmxReq("GET", target, nil))
		return rec
	}
	add := get("/api/forks/instances/form")
	for _, want := range []string{`hx-post="/api/forks/instances"`, `name="id"`, `value="avalon"`, ">avalon-ad2c6e7-rocm</option>", `name="extra_env"`, `id="fork-needs"`,
		`value="iq3ks"`, `value="qwen4"`, "Qwen3.8-Flash-Next Avalon IQ3_KS", "Qwen4-35B-A3B Avalon IQ4_K"} {
		if !strings.Contains(add.Body.String(), want) {
			t.Errorf("add form lacks %q", want)
		}
	}

	s.forks.AddInstance(forks.Instance{ID: "q", ForkID: "avalon", SetID: "iq3ks", GPU: 1, Port: port,
		ExtraArgs: []string{"-c", "32768", "--alias", "two words"}, ExtraEnv: []string{"A=1", "B=2"}, AutoStart: true})
	edit := get("/api/forks/instances/form?id=q").Body.String()
	for _, want := range []string{`hx-put="/api/forks/instances/q"`, `value="q" disabled`, `-c 32768 --alias &#39;two words&#39;`, "A=1\nB=2", "checked", "Save changes"} {
		if !strings.Contains(edit, want) {
			t.Errorf("edit form lacks %q:\n%s", want, edit)
		}
	}
	// The saved arguments read back the same through the form.
	form := url.Values{"fork": {"avalon"}, "set": {"iq3ks"}, "gpu": {"1"}, "extra_args": {"-c 32768 --alias 'two words'"}, "extra_env": {"A=1\nB=2"}}
	rec := httptest.NewRecorder()
	s.handleForkEditInstance(rec, withID(forkForm("PUT", "/", form), "q"))
	if got, _ := s.forks.Instance("q"); rec.Code != http.StatusOK || len(got.ExtraArgs) != 4 || got.ExtraArgs[3] != "two words" {
		t.Errorf("edit round trip: %d %+v", rec.Code, got.ExtraArgs)
	}

	// A secret-looking value is masked in the form and the JSON list, and
	// a masked line keeps the stored value on save.
	s.forks.UpdateInstance(func() forks.Instance {
		i, _ := s.forks.Instance("q")
		i.ExtraEnv = []string{"HF_TOKEN=hf_secret", "A=1"}
		return i
	}())
	edit = get("/api/forks/instances/form?id=q").Body.String()
	if strings.Contains(edit, "hf_secret") || !strings.Contains(edit, "HF_TOKEN="+config.EnvSecretMask) {
		t.Errorf("edit form shows the secret:\n%s", edit)
	}
	list := httptest.NewRecorder()
	s.handleForkInstances(list, httptest.NewRequest("GET", "/api/forks/instances", nil))
	if strings.Contains(list.Body.String(), "hf_secret") || !strings.Contains(list.Body.String(), "HF_TOKEN="+config.EnvSecretMask) {
		t.Errorf("JSON list shows the secret: %s", list.Body)
	}
	form.Set("extra_env", "HF_TOKEN="+config.EnvSecretMask+"\nA=2")
	rec = httptest.NewRecorder()
	s.handleForkEditInstance(rec, withID(forkForm("PUT", "/", form), "q"))
	if got, _ := s.forks.Instance("q"); rec.Code != http.StatusOK || !slices.Equal(got.ExtraEnv, []string{"HF_TOKEN=hf_secret", "A=2"}) {
		t.Errorf("masked save: %d %q", rec.Code, got.ExtraEnv)
	}

	if rec := get("/api/forks/instances/form?id=nope"); rec.Code != http.StatusNotFound {
		t.Errorf("form for an unknown instance: %d", rec.Code)
	}
}

func TestForkNeedsBox(t *testing.T) {
	s, _ := forkInstanceServer(t)
	get := func() string {
		rec := httptest.NewRecorder()
		s.handleForkNeeds(rec, htmxReq("GET", "/api/forks/needs?fork=avalon&set=iq3ks&gpu=1", nil))
		return rec.Body.String()
	}
	s.testForkHostInfo = &forks.HostInfo{RAMGiB: 128, AVX2Known: true, AVX2: true, GPUArchs: []string{"gfx1100"}}
	if body := strings.TrimSpace(get()); body != "" {
		t.Errorf("a host that meets all needs got:\n%s", body)
	}
	s.testForkHostInfo = &forks.HostInfo{RAMGiB: 16, GPUArchs: []string{"gfx1201"}}
	body := get()
	for _, want := range []string{"16 GiB of RAM", "gfx1201", "You can still start it"} {
		if !strings.Contains(body, want) {
			t.Errorf("needs box lacks %q:\n%s", want, body)
		}
	}
	// Without a set only the fork's needs count: no RAM line.
	rec := httptest.NewRecorder()
	s.handleForkNeeds(rec, htmxReq("GET", "/api/forks/needs?fork=avalon&gpu=1", nil))
	if body := rec.Body.String(); strings.Contains(body, "GiB of RAM") || !strings.Contains(body, "gfx1201") {
		t.Errorf("needs box without a set:\n%s", body)
	}
}

// A running fork instance shows on the GPU map as its whole GPU.
func TestForkOnGPUMap(t *testing.T) {
	s, port := forkInstanceServer(t)
	s.forks.AddInstance(forks.Instance{ID: "q", ForkID: "avalon", SetID: "iq3ks", GPU: 1, Port: port})
	if got := s.forkReservationAllocations(0); len(got) != 0 {
		t.Errorf("stopped instance on the map: %+v", got)
	}
	if _, err := s.startForkInstance("q"); err != nil {
		t.Fatal(err)
	}
	got := s.forkReservationAllocations(3)
	if len(got) != 1 || got[0].GPUs[0] != 1 || got[0].TotalGB < 23 || !got[0].Reserved || !strings.Contains(got[0].ModelName, "whole GPU") {
		t.Errorf("map entry = %+v", got)
	}
}

// presetFork is Avalon with presets on its set, as llamAmpere's sets have.
func presetFork(t *testing.T) {
	t.Helper()
	f, _ := forks.Find("avalon")
	f.Sets[0].Presets = []forks.Preset{
		{Name: "24dense", Label: "24 GB card", MinVRAMMiB: 23000, Headless: true},
		{Name: "16dense", Label: "16 GB card", MinVRAMMiB: 15000, Headless: true},
		{Name: "12dense", Label: "12 GB card", MinVRAMMiB: 11000},
	}
	old := curatedForks
	curatedForks = func() []forks.Fork { return []forks.Fork{f} }
	t.Cleanup(func() { curatedForks = old })
}

// The preset field suggests the preset for the smallest chosen GPU,
// keeps a stored one, and is empty for a set without presets.
func TestForkPresetField(t *testing.T) {
	s, _ := forkInstanceServer(t)
	get := func(q string) string {
		rec := httptest.NewRecorder()
		s.handleForkPreset(rec, htmxReq("GET", "/api/forks/preset?"+q, nil))
		if rec.Code != http.StatusOK {
			t.Fatalf("%s: %d %s", q, rec.Code, rec.Body)
		}
		return rec.Body.String()
	}
	if body := strings.TrimSpace(get("fork=avalon&set=iq3ks&gpu=0")); body != "" {
		t.Errorf("a set without presets got a field:\n%s", body)
	}
	presetFork(t)
	selected := func(body string) string {
		for _, name := range []string{"24dense", "16dense", "12dense"} {
			if strings.Contains(body, `value="`+name+`" data-headless="`) &&
				strings.Contains(body, `value="`+name+`" data-headless="true" selected`) ||
				strings.Contains(body, `value="`+name+`" data-headless="false" selected`) {
				return name
			}
		}
		if strings.Contains(body, `<option value="" data-headless="false" selected>`) {
			return "none"
		}
		return "?"
	}
	// The test machine has two 24 GB cards.
	if got := selected(get("fork=avalon&set=iq3ks&gpu=0")); got != "24dense" {
		t.Errorf("24 GB card: %s", got)
	}
	s.testHardware.GPUs[1].VRAMTotalMiB = 15352
	body := get("fork=avalon&set=iq3ks&gpu=0&second_gpu=1")
	if got := selected(body); got != "16dense" {
		t.Errorf("24 GB + 16 GB cards: %s", got)
	}
	if strings.Contains(body, "made for") {
		t.Errorf("a fitting preset got a note:\n%s", body)
	}
	body = get("fork=avalon&set=iq3ks&gpu=1&preset=24dense&headless=true")
	if got := selected(body); got != "24dense" || !strings.Contains(body, "checked") || !strings.Contains(body, "made for a 24 GB card") {
		t.Errorf("stored 24dense on a 16 GB card: %s\n%s", got, body)
	}
	if got := selected(get("fork=avalon&set=iq3ks&gpu=1&preset=")); got != "none" {
		t.Errorf("stored None: %s", got)
	}
	if got := selected(get("fork=avalon&set=iq3ks&gpu=1&preset=8dense")); got != "16dense" {
		t.Errorf("an unknown stored preset falls back to the suggestion: %s", got)
	}
	body = get("fork=avalon&set=iq3ks&gpu=1&preset=12dense&headless=true")
	if strings.Contains(body, "checked") || !strings.Contains(body, `id="fork-form-headless-label" style="align-self:end;" title="Use when no screen is connected to this GPU. The fork then uses more of its memory." hidden`) {
		t.Errorf("a preset without the variant shows the box:\n%s", body)
	}
}

// The store refuses a preset the set does not have, and the no-display
// box alone saves nothing. (Saving a real preset is tested with
// llamAmpere, whose sets have them.)
func TestForkAddInstancePresetRefused(t *testing.T) {
	s, _ := forkInstanceServer(t)
	add := func(id string, form url.Values) int {
		form.Set("id", id)
		form.Set("fork", "avalon")
		form.Set("set", "iq3ks")
		form.Set("gpu", "1")
		rec := httptest.NewRecorder()
		s.handleForkAddInstance(rec, forkForm("POST", "/", form))
		return rec.Code
	}
	if code := add("q2", url.Values{"preset": {"16dense"}}); code != http.StatusBadRequest {
		t.Errorf("Avalon has no presets, but 16dense saved: %d", code)
	}
	if code := add("q3", url.Values{"headless": {"on"}}); code != http.StatusOK {
		t.Errorf("no preset with the box ticked: %d", code)
	} else if inst, _ := s.forks.Instance("q3"); inst.Headless || inst.Preset != "" {
		t.Errorf("saved %+v", inst)
	}
}
