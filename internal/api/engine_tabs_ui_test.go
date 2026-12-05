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
		`id="panel-generation"`, `[engineTabs.isOpen('generation') &amp;&amp; !genInstancesBusy()]`,
		`id="panel-radiance"`, `[engineTabs.isOpen('radiance') &amp;&amp; !this.querySelector('.instance-menu[open]')]`,
		`id="panel-fork-avalon"`, `[engineTabs.isOpen('fork-avalon') &amp;&amp; !this.querySelector('.instance-menu[open]')]`,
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

	r := forkForm("POST", "/api/forks/instances", url.Values{"id": {"second"}, "fork": {"avalon"}, "gpu": {"0"}})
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
