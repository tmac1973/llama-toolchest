package api

import (
	"context"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/tmac1973/llama-toolchest/internal/endpoints"
	"github.com/tmac1973/llama-toolchest/internal/forks"
	"github.com/tmac1973/llama-toolchest/internal/generation"
)

func tabIDs(tabs []engineTab) []string {
	var ids []string
	for _, t := range tabs {
		ids = append(ids, t.ID)
	}
	return ids
}

func findTab(t *testing.T, tabs []engineTab, id string) engineTab {
	t.Helper()
	for _, tab := range tabs {
		if tab.ID == id {
			return tab
		}
	}
	t.Fatalf("no %s tab in %v", id, tabIDs(tabs))
	return engineTab{}
}

// With nothing else on, llama.cpp is the only engine.
func TestEngineTabsLlamaOnly(t *testing.T) {
	s := newTestServer(t)
	tabs := s.engineTabs()
	if ids := tabIDs(tabs); !slices.Equal(ids, []string{"llama"}) {
		t.Fatalf("tabs = %v, want only llama", ids)
	}
	if l := tabs[0]; l.Label != "llama.cpp" || l.State != engineStopped || l.Summary != "Stopped" || l.Count != "0 loaded" || l.Models != 0 {
		t.Errorf("llama tab = %+v", l)
	}
}

// Generation counts its enabled instances; a measured one is a model
// clients can call even while stopped.
func TestEngineTabsGeneration(t *testing.T) {
	s := vramServer(t)
	runFakeInstance(t, s, "ming", "ming-image", 0, newFakeBackend(t, 0))
	addInstance(t, s, generation.Instance{ID: "idle", GPU: 0, Port: 1, Enabled: true})
	addInstance(t, s, generation.Instance{ID: "off", GPU: 0, Port: 2})
	g := findTab(t, s.engineTabs(), "generation")
	if g.State != enginePartial || g.Count != "1 / 2" || g.Summary != "1 of 2 running" || g.Models != 1 {
		t.Errorf("generation tab = %+v", g)
	}
	groups := s.otherModelGroups(context.Background())
	if len(groups) != 1 || groups[0].TabID != "generation" || len(groups[0].Rows) != 1 {
		t.Fatalf("groups = %+v", groups)
	}
	if r := groups[0].Rows[0]; r.PublicName != "ming" || r.State != "loaded" || !r.NoLoad || r.Kind != "image" {
		t.Errorf("row = %+v", r)
	}
}

// A fork has a tab once it has an instance or a complete model set; the
// others are left for the "+ Fork" choice. Order: llama, radiance, forks.
func TestEngineTabsForksAndRadiance(t *testing.T) {
	s, _ := runningFork(t)
	setupRadiance(t, s)
	tabs := s.engineTabs()
	if ids := tabIDs(tabs); !slices.Equal(ids, []string{"llama", "radiance", "fork-avalon"}) {
		t.Fatalf("tabs = %v", ids)
	}
	if r := findTab(t, tabs, "radiance"); r.State != engineStopped || r.Count != "0 / 0" {
		t.Errorf("radiance tab with no instance = %+v", r)
	}
	if f := findTab(t, tabs, "fork-avalon"); f.Label != "Avalon" || f.State != engineRunning || f.Count != "1 / 1" || f.Models != 1 {
		t.Errorf("fork tab = %+v", f)
	}
	for _, f := range s.moreForks() {
		if f.ID == "avalon" {
			t.Error("moreForks lists avalon, which has a tab")
		}
	}
	var avalon *availableModelGroup
	for _, g := range s.otherModelGroups(context.Background()) {
		if g.TabID == "fork-avalon" {
			avalon = &g
		}
	}
	if avalon == nil || avalon.Label != "Avalon" || len(avalon.Rows) != 1 || avalon.Rows[0].PublicName != "qwen-next" {
		t.Errorf("Avalon group = %+v", avalon)
	}
}

// Forks on with nothing downloaded and no instance: no fork tab, and
// every curated fork is a "+ Fork" choice.
func TestEngineTabsForkNotInUse(t *testing.T) {
	s := newTestServer(t)
	s.cfg.ForksEnabled = true
	s.forks = forks.Load(s.cfg.DataDir)
	if ids := tabIDs(s.engineTabs()); !slices.Equal(ids, []string{"llama"}) {
		t.Errorf("tabs = %v, want only llama", ids)
	}
	if got, want := len(s.moreForks()), len(curatedForks()); got != want {
		t.Errorf("moreForks = %d forks, want all %d", got, want)
	}
	s.cfg.ForksEnabled = false
	if s.moreForks() != nil {
		t.Error("moreForks with forks off")
	}
}

// An endpoint not probed yet is stopped; its state follows its last probe.
func TestEngineTabsEndpoints(t *testing.T) {
	s := newTestServer(t)
	s.endpoints = endpoints.Load(s.cfg.DataDir)
	if _, err := s.endpoints.Put(endpoints.Endpoint{ID: "vllm", BaseURL: "http://127.0.0.1:1", Models: []string{"m"}}, false); err != nil {
		t.Fatal(err)
	}
	e := findTab(t, s.engineTabs(), "endpoints")
	if e.State != engineStopped || e.Count != "1" {
		t.Errorf("unprobed endpoints tab = %+v", e)
	}
	ep, _ := s.endpoints.Get("vllm")
	s.endpointProber.Status(context.Background(), ep) // nothing listens: an error
	if e := findTab(t, s.engineTabs(), "endpoints"); e.State != engineError || e.Summary != "0 of 1 answering" {
		t.Errorf("endpoints tab after a failed probe = %+v", e)
	}
}

func TestGroupStateAndShortDuration(t *testing.T) {
	for _, c := range []struct {
		running, total int
		want           string
	}{{0, 0, engineStopped}, {0, 3, engineStopped}, {2, 3, enginePartial}, {3, 3, engineRunning}} {
		if got := groupState(c.running, c.total); got != c.want {
			t.Errorf("groupState(%d, %d) = %s, want %s", c.running, c.total, got, c.want)
		}
	}
	for d, want := range map[time.Duration]string{
		12 * time.Second: "12s", 41 * time.Minute: "41m", 2*time.Hour + 36*time.Minute + 52*time.Second: "2h36m",
	} {
		if got := shortDuration(d); got != want {
			t.Errorf("shortDuration(%v) = %s, want %s", d, got, want)
		}
	}
}

// With only llama.cpp, Available Models has no engine heading; other
// engines get a heading each and rows without a load button. The Engines
// card has a row per engine, and the API card holds the inventory.
func TestDashboardEngineGroups(t *testing.T) {
	llama := []availableModelRow{{ID: "q", PublicName: "qwen"}}
	out := renderDashboardCards(t, dashboardCardsData{APIURL: "/v1", Available: llama,
		Engines:    []engineTab{{ID: "llama", Label: "llama.cpp", State: engineRunning, Summary: "Running 5m", Models: 1}},
		BuildCount: 3, ModelCount: 22})
	if strings.Contains(out, `class="available-models-engine"`) {
		t.Errorf("llama.cpp-only card has an engine heading:\n%s", out)
	}
	for _, want := range []string{`<a class="engine-row" data-engine="llama" href="#llama"`, `engine-dot running`, "Running 5m", "1 model",
		`<strong>3</strong> builds · <strong>22</strong> models`, "1 served", "The model name picks the engine."} {
		if !strings.Contains(out, want) {
			t.Errorf("card lacks %q:\n%s", want, out)
		}
	}
	if strings.Contains(out, "<header>Inventory</header>") {
		t.Error("the Inventory card is still there")
	}

	out = renderDashboardCards(t, dashboardCardsData{APIURL: "/v1", Available: llama,
		Groups: []availableModelGroup{{TabID: "radiance", Label: "Radiance", Rows: []availableModelRow{{ID: "ink", PublicName: "inkling", NoLoad: true}}}}})
	for _, want := range []string{`<div class="available-models-engine">llama.cpp</div>`, `<div class="available-models-engine" data-engine="radiance">Radiance</div>`, "<code>inkling</code>", "2 served"} {
		if !strings.Contains(out, want) {
			t.Errorf("card lacks %q:\n%s", want, out)
		}
	}
	if strings.Contains(out, `hx-put="/api/models/ink/activate"`) {
		t.Error("a Radiance model has a llama.cpp load button")
	}
}
