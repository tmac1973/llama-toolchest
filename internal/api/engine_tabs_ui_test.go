package api

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/tmac1973/llama-toolchest/internal/endpoints"
	"github.com/tmac1973/llama-toolchest/internal/forks"
)

// With only llama.cpp, the page has one tab, and its panel holds the
// Server card, the engine notes and the server log.
func TestServerPageLlamaOnlyTab(t *testing.T) {
	page := renderServerPage(t, newTestServer(t))
	if n := strings.Count(page, `role="tab" `); n != 1 {
		t.Errorf("%d tabs, want 1", n)
	}
	panel := page[strings.Index(page, `id="panel-llama"`):]
	for _, want := range []string{`class="server-card"`, `id="engine-notes-llama"`, `hx-get="/api/service/notes/strip?engine=llama"`, `id="service-logs"`, `id="traffic-open"`} {
		if !strings.Contains(panel, want) {
			t.Errorf("llama.cpp panel lacks %s", want)
		}
	}
	for _, unwanted := range []string{`id="panel-generation"`, `id="panel-radiance"`, `class="fork-instances"`, "+ Fork"} {
		if strings.Contains(page, unwanted) {
			t.Errorf("llama.cpp-only page has %s", unwanted)
		}
	}
	if !strings.Contains(page, `hx-headers='{"X-Engine-Tabs": "llama"}'`) {
		t.Error("the tab bar does not send its tab IDs")
	}
}

// Each engine that is on has its tab and panel; its lists poll only while
// it is open.
func TestServerPageEngineTabs(t *testing.T) {
	s, _ := runningFork(t)
	setupRadiance(t, s)
	s.cfg.GenerationEnabled = true
	s.gen = instanceServer(t).gen
	page := renderServerPage(t, s)
	for _, want := range []string{
		`role="tab" id="llama"`, `role="tab" id="generation"`, `role="tab" id="radiance"`, `role="tab" id="fork-avalon"`,
		// Only the open-tab check of each poll trigger: the rest of the
		// condition is the panel's own business.
		`id="panel-generation"`, `[engineTabs.isOpen('generation')`,
		// The Generation tab's Add instance button opens the Models page tab.
		`<a href="/models#generation" role="button" class="outline"`,
		`id="panel-radiance"`, `[engineTabs.isOpen('radiance')`,
		`id="panel-fork-avalon"`, `[engineTabs.isOpen('fork-avalon')`,
		`class="log-panel instance-log" data-engine="generation"`, `class="log-panel instance-log" data-engine="radiance"`,
		`class="log-panel instance-log" data-engine="fork"`,
		`engine-tab-shown from:closest [role=tabpanel]`, "+ Fork",
	} {
		if !strings.Contains(page, want) {
			t.Errorf("page lacks %s", want)
		}
	}
	// Tab IDs are unique on the page: the old Radiance article id is gone.
	if n := strings.Count(page, `id="radiance"`); n != 1 {
		t.Errorf(`id="radiance" %d times, want once (the tab)`, n)
	}
}

// The tab bar route answers the bar, or a reload when the page's tabs are
// not the current ones.
func TestEngineTabsRoute(t *testing.T) {
	s := newTestServer(t)
	get := func(have string) *httptest.ResponseRecorder {
		r := httptest.NewRequest("GET", "/api/engine-tabs", nil)
		r.Header.Set("HX-Request", "true")
		if have != "" {
			r.Header.Set("X-Engine-Tabs", have)
		}
		rec := httptest.NewRecorder()
		s.handleEngineTabs(rec, r)
		return rec
	}
	if rec := get("llama"); rec.Code != http.StatusOK || rec.Header().Get("HX-Refresh") != "" || !strings.Contains(rec.Body.String(), `role="tab" id="llama"`) {
		t.Errorf("same tabs: %d %q %s", rec.Code, rec.Header().Get("HX-Refresh"), rec.Body)
	}
	if rec := get("llama,generation"); rec.Header().Get("HX-Refresh") != "true" {
		t.Errorf("changed tabs: no reload (%d)", rec.Code)
	}
}

// A fork's list keeps only its instances, and its row buttons keep the
// filter; a new instance's event names its fork.
func TestForkInstancesPerFork(t *testing.T) {
	s, port := forkInstanceServer(t)
	s.forks.AddInstance(forks.Instance{ID: "avalon-qwen", ForkID: "avalon", SetID: "iq3ks", GPU: 1, Port: port})
	list := func(target string) string {
		rec := httptest.NewRecorder()
		s.handleForkInstances(rec, htmxReq("GET", target, nil))
		return rec.Body.String()
	}
	if body := list("/api/forks/instances?fork=avalon"); !strings.Contains(body, "avalon-qwen") || !strings.Contains(body, `hx-target="closest .fork-instances"`) {
		t.Errorf("avalon list:\n%s", body)
	}
	if body := list("/api/forks/instances?fork=llamampere"); strings.Contains(body, "avalon-qwen") {
		t.Errorf("another fork's list shows avalon-qwen:\n%s", body)
	}

	r := forkForm("POST", "/api/forks/instances", url.Values{"id": {"second"}, "fork": {"avalon"}, "set": {"iq3ks"}, "gpu": {"0"}})
	r.Header.Set("HX-Request", "true")
	rec := httptest.NewRecorder()
	s.handleForkAddInstance(rec, r)
	if rec.Code != http.StatusOK || rec.Header().Get("HX-Trigger") != `{"forkInstancesChanged":{"fork":"avalon"}}` {
		t.Errorf("add: %d, HX-Trigger %q, %s", rec.Code, rec.Header().Get("HX-Trigger"), rec.Body)
	}
}

// The Add form opens with the fork of the tab it was opened from.
func TestForkFormPreselect(t *testing.T) {
	s, _ := forkInstanceServer(t)
	rec := httptest.NewRecorder()
	s.handleForkInstanceForm(rec, httptest.NewRequest("GET", "/api/forks/instances/form?fork=llamampere", nil))
	if !strings.Contains(rec.Body.String(), `<option value="llamampere" selected>`) || strings.Contains(rec.Body.String(), `<option value="avalon" selected>`) {
		t.Errorf("form does not preselect llamampere:\n%s", rec.Body)
	}
}

// The Endpoints tab lists each endpoint read-only, with a Settings link.
func TestEndpointsStatus(t *testing.T) {
	s := newTestServer(t)
	s.endpoints = endpoints.Load(s.cfg.DataDir)
	rec := httptest.NewRecorder()
	s.handleEndpointsStatus(rec, httptest.NewRequest("GET", "/api/endpoints/status", nil))
	if !strings.Contains(rec.Body.String(), "No endpoints") {
		t.Errorf("empty:\n%s", rec.Body)
	}
	s.endpoints.Put(endpoints.Endpoint{ID: "vllm", BaseURL: "http://127.0.0.1:1", Models: []string{"m1"}, Disabled: true}, false)
	rec = httptest.NewRecorder()
	s.handleEndpointsStatus(rec, httptest.NewRequest("GET", "/api/endpoints/status", nil))
	for _, want := range []string{"<strong>vllm</strong>", "<kbd>m1</kbd>", ">off<", `href="/settings#endpoints"`} {
		if !strings.Contains(rec.Body.String(), want) {
			t.Errorf("status lacks %s:\n%s", want, rec.Body)
		}
	}
}

// The Models page has the same tabs, with model counts, a panel per
// engine, and the per-fork filter on fork lists.
func TestModelsPageTabs(t *testing.T) {
	s := newTestServer(t)
	page := func() string {
		rec := httptest.NewRecorder()
		s.handleModelsPage(rec, httptest.NewRequest("GET", "/models", nil))
		return rec.Body.String()
	}
	p := page()
	for _, want := range []string{`role="tab" id="llama"`, `id="panel-llama"`, `id="model-list"`, `id="embedding-list"`, `id="rerank-list"`, "0 models", `engineTabs.init(document.getElementById('engine-tabs-root'))`} {
		if !strings.Contains(p, want) {
			t.Errorf("llama.cpp-only Models page lacks %s", want)
		}
	}
	if strings.Contains(p, `id="panel-generation"`) || strings.Contains(p, `id="more-forks"`) || strings.Contains(p, `<span class="engine-dot`) {
		t.Error("llama.cpp-only Models page has another engine, or status dots")
	}
}

// A fork's model list keeps only its sets, and its buttons keep the filter.
func TestForkModelsFilter(t *testing.T) {
	s, _ := forkServer(t)
	a, b := testFork(), testFork()
	b.ID, b.Name = "other", "Other fork"
	curatedForks = func() []forks.Fork { return []forks.Fork{a, b} }
	for _, id := range []string{a.ID, b.ID} {
		if err := s.forks.PutModelSet(forks.ModelSet{ForkID: id, SetID: "iq3ks", Dir: s.forkSetDir(testSet()), Complete: true}); err != nil {
			t.Fatal(err)
		}
	}
	rec := httptest.NewRecorder()
	s.handleForkModels(rec, htmxReq("GET", "/api/forks/models?fork=other", nil))
	body := rec.Body.String()
	if strings.Contains(body, "/api/forks/models/"+a.ID+"/") || !strings.Contains(body, `/api/forks/models/other/iq3ks?fork=other"`) || !strings.Contains(body, `hx-target="closest .fork-model-sets"`) {
		t.Errorf("filtered list:\n%s", body)
	}
}
