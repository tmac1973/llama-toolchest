package api

import (
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/tmac1973/llama-toolchest/internal/forks"
	"github.com/tmac1973/llama-toolchest/internal/models"
	"github.com/tmac1973/llama-toolchest/internal/process"
	"github.com/tmac1973/llama-toolchest/internal/strata"
)

// Engine states, for the status dot of an engine in the Engines card and
// on its tab.
const (
	engineRunning = "running"
	enginePartial = "partial"
	engineStopped = "stopped"
	engineError   = "error"
)

// Engine tab kinds. A fixed tab's ID is its kind; a fork tab's ID is
// forkTabID(fork ID). The templates compare engineTab.Kind with the same
// strings.
const (
	tabLlama      = "llama"
	tabGeneration = "generation"
	tabRadiance   = "radiance"
	tabBasalt     = "basalt"
	tabStrata     = "strata"
	tabFork       = "fork"
	tabEndpoints  = "endpoints"
)

// forkTabID is a fork tab's ID: "fork-<fork ID>".
func forkTabID(forkID string) string { return "fork-" + forkID }

// engineTabLabels names the fixed tabs. A fork tab shows the fork's name.
var engineTabLabels = map[string]string{
	tabLlama:      "llama.cpp",
	tabGeneration: "Generation",
	tabRadiance:   "Radiance",
	tabBasalt:     "Basalt",
	tabStrata:     "Strata",
	tabEndpoints:  "Endpoints",
}

// fixedTab is the tab of kind, before its state and counts are filled in.
func fixedTab(kind string) engineTab {
	return engineTab{ID: kind, Label: engineTabLabels[kind], Kind: kind}
}

// engineTab is one engine the Server and Models pages show: llama.cpp
// always, then each engine that is on and in use.
type engineTab struct {
	// ID is the tab's URL hash and DOM id: "llama", "generation",
	// "radiance", "basalt", "strata", "fork-<fork ID>" or "endpoints".
	ID    string
	Label string
	// Kind is "llama", "generation", "radiance", "basalt", "strata", "fork"
	// or "endpoints": what the tab's panel holds. ForkID is the fork's ID
	// for a fork tab.
	Kind   string
	ForkID string
	// State is engineRunning, enginePartial, engineStopped or engineError.
	State string
	// Summary is one line for the Engines card, such as "Running 2h36m"
	// or "2 of 6 running".
	Summary string
	// Count is the tab's badge, such as "1 loaded" or "2 / 6".
	Count string
	// Models is how many model names clients can call on this engine now.
	Models int
}

// ModelsText is Models as the Engines card shows it.
func (t engineTab) ModelsText() string {
	if t.Models == 1 {
		return "1 model"
	}
	return fmt.Sprintf("%d models", t.Models)
}

// engineTabBar is the data of the engine_tab_bar partial.
type engineTabBar struct {
	// Page is "server" or "models": the Models page shows model counts
	// and no "+ Fork" button.
	Page string
	Tabs []engineTab
	// MoreForks are the curated forks without a tab; the Server page's
	// "+ Fork" button shows while there are any. Unset on the Models
	// page: fork model sets are downloaded on Download Models.
	MoreForks []forks.Fork
}

// IDs is the tab IDs joined with commas: the page sends them back with
// each poll, so a change in the set of tabs reloads the page.
func (b engineTabBar) IDs() string {
	ids := make([]string, len(b.Tabs))
	for i, t := range b.Tabs {
		ids[i] = t.ID
	}
	return strings.Join(ids, ",")
}

// engineTabBarData is the tab bar as the page shows it now.
func (s *Server) engineTabBarData() engineTabBar {
	return engineTabBar{Page: "server", Tabs: s.engineTabs(), MoreForks: s.moreForks()}
}

// modelsTabBar is the Models page's tab bar: the engine tabs with how many
// models each holds as their count. A fork has a tab there while it has
// an instance or any model set on disk, a part-downloaded one too, so
// every set can be deleted.
func (s *Server) modelsTabBar() engineTabBar {
	bar := engineTabBar{Page: "models", Tabs: s.engineTabsWith(s.modelsForkTabs())}
	for i := range bar.Tabs {
		t := &bar.Tabs[i]
		switch t.Kind {
		case tabLlama:
			t.Count = count(len(s.registry.List()), "model", "models")
		case tabGeneration:
			t.Count = count(len(s.gen.ModelSets()), "set", "sets")
		case tabRadiance:
			t.Count = count(len(s.radianceModelsView()), "model", "models")
		case tabBasalt:
			t.Count = count(len(s.basaltFileRows()), "model", "models")
		case tabStrata:
			cfg := s.cfgCopy()
			t.Count = count(len(strata.Downloads(cfg.ModelsPath())), "file", "files")
		case tabFork:
			// Every set the tab lists, part-downloaded ones too.
			n := 0
			for _, ms := range s.forks.ModelSets() {
				if ms.ForkID == t.ForkID {
					n++
				}
			}
			t.Count = count(n, "set", "sets")
		case tabEndpoints:
			n := 0
			for _, ep := range s.endpoints.List() {
				if !ep.Disabled {
					n += len(ep.Models)
				}
			}
			t.Count = count(n, "model", "models")
		}
	}
	return bar
}

// handleEngineTabs answers GET /api/engine-tabs with the tab bar. When the
// tabs differ from the ones the page has (X-Engine-Tabs), it asks htmx to
// reload the page instead, so the page gets the new panels.
func (s *Server) handleEngineTabs(w http.ResponseWriter, r *http.Request) {
	bar := s.engineTabBarData()
	if have := r.Header.Get("X-Engine-Tabs"); have != "" && have != bar.IDs() {
		w.Header().Set("HX-Refresh", "true")
		w.WriteHeader(http.StatusNoContent)
		return
	}
	respondHTML(w)
	s.renderPartial(w, "engine_tab_bar", bar)
}

// handleEndpointsStatus answers GET /api/endpoints/status: the Server
// page's read-only Endpoints tab.
func (s *Server) handleEndpointsStatus(w http.ResponseWriter, r *http.Request) {
	respondHTML(w)
	s.renderPartial(w, "endpoints_status", s.endpointsView(r.Context()))
}

// engineTabs lists the engines in page order: llama.cpp, Generation,
// Radiance, Basalt, Strata, each fork in use (in curated order), Endpoints.
// It reads only what toolchest holds in memory or on disk; it sends no
// requests.
func (s *Server) engineTabs() []engineTab {
	return s.engineTabsWith(s.forkTabs())
}

// engineTabsWith is engineTabs with the given fork tabs.
func (s *Server) engineTabsWith(forkTabs []engineTab) []engineTab {
	tabs := []engineTab{s.llamaTab()}
	if t, ok := s.generationTab(); ok {
		tabs = append(tabs, t)
	}
	if t, ok := s.radianceTab(); ok {
		tabs = append(tabs, t)
	}
	if s.basaltOn() {
		tabs = addManagedTab(tabs, tabBasalt, s.basaltEngine)
	}
	if s.strataOn() {
		tabs = addManagedTab(tabs, tabStrata, s.strataEngine)
	}
	tabs = append(tabs, forkTabs...)
	if t, ok := s.endpointsTab(); ok {
		tabs = append(tabs, t)
	}
	return tabs
}

func (s *Server) llamaTab() engineTab {
	t := fixedTab(tabLlama)
	st := s.process.GetStatus()
	switch st.State {
	case process.StateRunning:
		t.State, t.Summary = engineRunning, "Running"
		if !st.StartedAt.IsZero() {
			t.Summary += " " + shortDuration(time.Since(st.StartedAt))
		}
	case process.StateStarting:
		t.State, t.Summary = engineRunning, "Starting"
	case process.StateFailed:
		t.State, t.Summary = engineError, "Failed"
	default:
		t.State, t.Summary = engineStopped, "Stopped"
	}
	loaded := 0
	for _, kind := range []models.ModelKind{models.KindChat, models.KindEmbedding, models.KindRerank} {
		// routerServedModels: text-to-speech-only models count too.
		for _, sm := range s.routerServedModels(kind) {
			t.Models++
			if sm.State == "loaded" {
				loaded++
			}
		}
	}
	t.Count = fmt.Sprintf("%d loaded", loaded)
	return t
}

func (s *Server) generationTab() (engineTab, bool) {
	if !s.genEnabled() {
		return engineTab{}, false
	}
	t := fixedTab(tabGeneration)
	enabled, running := 0, 0
	for _, inst := range s.gen.Instances() {
		if !inst.Enabled {
			continue
		}
		enabled++
		// An instance of a per-job kind runs only during a job. It counts as
		// running while it is ready for one.
		if s.genMgr.IsRunning(inst.ID) || inst.ReservedMiB > 0 && s.genPerJob(inst) {
			running++
		}
		if inst.ReservedMiB > 0 {
			t.Models++ // served: it starts on its first request
		}
	}
	t.State = groupState(running, enabled)
	t.Summary = fmt.Sprintf("%d of %d running", running, enabled)
	t.Count = fmt.Sprintf("%d / %d", running, enabled)
	return t, true
}

func (s *Server) radianceTab() (engineTab, bool) {
	if !s.radianceEnabled() {
		return engineTab{}, false
	}
	t := fixedTab(tabRadiance)
	insts := s.radiance.Instances()
	running := 0
	for _, inst := range insts {
		if s.radianceStatus(inst.ID).State == process.StateRunning {
			running++
			t.Models += len(inst.Models)
		}
	}
	t.State = groupState(running, len(insts))
	t.Summary = fmt.Sprintf("%d of %d running", running, len(insts))
	t.Count = fmt.Sprintf("%d / %d", running, len(insts))
	return t, true
}

// addManagedTab adds the tab of a managed engine to tabs, while the engine
// is on.
func addManagedTab(tabs []engineTab, kind string, e anyManagedEngine) []engineTab {
	if !e.enabled() {
		return tabs
	}
	t := fixedTab(kind)
	insts := e.views()
	running := 0
	for _, inst := range insts {
		if e.status(inst.ID).State == process.StateRunning {
			running++
			t.Models += len(inst.Models)
		}
	}
	t.State = groupState(running, len(insts))
	t.Summary = fmt.Sprintf("%d of %d running", running, len(insts))
	t.Count = fmt.Sprintf("%d / %d", running, len(insts))
	return append(tabs, t)
}

// forkTabs is a tab for each curated fork with an instance or a complete
// model set.
func (s *Server) forkTabs() []engineTab {
	if !s.forksEnabled() {
		return nil
	}
	var tabs []engineTab
	for _, f := range s.forksInUse() {
		t := engineTab{ID: forkTabID(f.ID), Label: f.Name, Kind: tabFork, ForkID: f.ID}
		total, running := 0, 0
		for _, inst := range s.forkInstances() {
			if inst.ForkID != f.ID {
				continue
			}
			total++
			if s.forkMgr.Status(inst.ID).State == process.StateRunning {
				running++
				t.Models++
			}
		}
		t.State = groupState(running, total)
		t.Summary = fmt.Sprintf("%d of %d running", running, total)
		t.Count = fmt.Sprintf("%d / %d", running, total)
		tabs = append(tabs, t)
	}
	return tabs
}

// forksInUse are the curated forks with an instance or a complete model
// set, in curated order.
func (s *Server) forksInUse() []forks.Fork {
	used := map[string]bool{}
	for _, inst := range s.forks.Instances() {
		used[inst.ForkID] = true
	}
	var out []forks.Fork
	for _, f := range s.onForks() {
		if s.completeForkSets(f) > 0 {
			used[f.ID] = true
		}
		if used[f.ID] {
			out = append(out, f)
		}
	}
	return out
}

// modelsForkTabs is a Models page tab for each fork that is switched on
// and has an instance or a model set in the store, complete or not.
func (s *Server) modelsForkTabs() []engineTab {
	if !s.forksEnabled() {
		return nil
	}
	used := map[string]bool{}
	for _, inst := range s.forks.Instances() {
		used[inst.ForkID] = true
	}
	for _, ms := range s.forks.ModelSets() {
		used[ms.ForkID] = true
	}
	var tabs []engineTab
	for _, f := range s.onForks() {
		if used[f.ID] {
			tabs = append(tabs, engineTab{ID: forkTabID(f.ID), Label: f.Name, Kind: tabFork, ForkID: f.ID})
		}
	}
	return tabs
}

// moreForks are the curated forks without a tab, in curated order; nil
// when forks are off.
func (s *Server) moreForks() []forks.Fork {
	if !s.forksEnabled() {
		return nil
	}
	used := map[string]bool{}
	for _, f := range s.forksInUse() {
		used[f.ID] = true
	}
	var out []forks.Fork
	for _, f := range s.onForks() {
		if !used[f.ID] {
			out = append(out, f)
		}
	}
	return out
}

// endpointsTab is there when an enabled endpoint exists. Its state comes
// from each endpoint's last probe; an endpoint not probed yet counts as
// stopped.
func (s *Server) endpointsTab() (engineTab, bool) {
	if !s.hasEndpoints() {
		return engineTab{}, false
	}
	t := fixedTab(tabEndpoints)
	total, up, probed := 0, 0, 0
	for _, ep := range s.endpoints.List() {
		if ep.Disabled {
			continue
		}
		total++
		st, ok := s.endpointProber.Last(ep.ID)
		if !ok {
			continue
		}
		probed++
		if st.Reachable() {
			up++
			t.Models += len(ep.Models)
		}
	}
	switch {
	case probed == 0:
		t.State = engineStopped
	case up == total:
		t.State = engineRunning
	case up > 0:
		t.State = enginePartial
	default:
		t.State = engineError
	}
	t.Summary = fmt.Sprintf("%d of %d answering", up, total)
	t.Count = fmt.Sprintf("%d", total)
	return t, true
}

// groupState is the state of an engine with running of total instances
// running: stopped when none run (or there are none), running when all
// do, partial otherwise.
func groupState(running, total int) string {
	switch {
	case running == 0:
		return engineStopped
	case running == total:
		return engineRunning
	}
	return enginePartial
}

// shortDuration writes d as "2h36m", "41m" or "12s".
func shortDuration(d time.Duration) string {
	d = d.Round(time.Second)
	h, m := int(d.Hours()), int(d.Minutes())%60
	switch {
	case h > 0:
		return fmt.Sprintf("%dh%02dm", h, m)
	case m > 0:
		return fmt.Sprintf("%dm", m)
	}
	return fmt.Sprintf("%ds", int(d.Seconds()))
}
