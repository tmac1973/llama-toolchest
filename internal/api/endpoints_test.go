package api

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/tmac1973/llama-toolchest/internal/benchmark"
	"github.com/tmac1973/llama-toolchest/internal/endpoints"
	"github.com/tmac1973/llama-toolchest/internal/forks"
	"github.com/tmac1973/llama-toolchest/internal/models"
	"github.com/tmac1973/llama-toolchest/internal/radiance"
	"github.com/tmac1973/llama-toolchest/internal/testutil"
)

// fakeEndpoint stands in for an external server such as Radiance: its
// /v1/models lists "inkling" (cold) and "minicpm" (resident) and needs the
// key "remote-key"; chat answers carry llama.cpp's timings.
type fakeEndpoint struct {
	upstreamLog
	srv *httptest.Server
}

func newFakeEndpoint(t *testing.T) *fakeEndpoint {
	t.Helper()
	f := &fakeEndpoint{}
	f.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer remote-key" {
			w.WriteHeader(http.StatusUnauthorized)
			fmt.Fprint(w, `{"error":{"message":"bad key"}}`)
			return
		}
		if r.URL.Path == "/v1/models" {
			fmt.Fprint(w, `{"object":"list","data":[
				{"id":"inkling","state":"cold","max_model_len":65536,"capabilities":{"image":true}},
				{"id":"minicpm","state":"resident"}]}`)
			return
		}
		body := f.record(r)
		writeChatAnswer(w, body, `{"prompt_n":12,"prompt_per_second":6000,"predicted_n":40,"predicted_per_second":200}`)
	}))
	t.Cleanup(f.srv.Close)
	return f
}

// endpointServer is a test server with one endpoint, "rad", that routes
// "inkling" and "minicpm" to a fake endpoint.
func endpointServer(t *testing.T) (*Server, *fakeEndpoint) {
	t.Helper()
	s := newTestServer(t)
	s.bench = benchmark.NewStore(t.TempDir(), nil)
	s.endpoints = endpoints.Load(s.cfg.DataDir)
	fake := newFakeEndpoint(t)
	if _, err := s.endpoints.Put(endpoints.Endpoint{ID: "rad", BaseURL: fake.srv.URL + "/v1", APIKey: "remote-key", Models: []string{"inkling", "minicpm"}}, false); err != nil {
		t.Fatal(err)
	}
	return s, fake
}

func TestEndpointChatGoesToTheEndpointWithItsOwnKey(t *testing.T) {
	s, fake := endpointServer(t)
	req := httptest.NewRequest("POST", "/v1/chat/completions", strings.NewReader(`{"model":"inkling","stream":true,"messages":[{"role":"user","content":"hi"}]}`))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer toolchest-key")
	req.Header.Set("X-Api-Key", "toolchest-key")
	rec := httptest.NewRecorder()
	s.newProxyHandler().ServeHTTP(rec, req)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "[DONE]") {
		t.Fatalf("chat: %d %s", rec.Code, rec.Body)
	}
	got := fake.requests()
	if len(got) != 1 || got[0].Path != "/v1/chat/completions" || got[0].Body["model"] != "inkling" {
		t.Fatalf("endpoint got %+v", got)
	}
	// The client's key for toolchest never reaches the endpoint.
	if got[0].Auth != "Bearer remote-key" || got[0].XAPIKey != "" {
		t.Errorf("endpoint auth = %q, X-Api-Key %q", got[0].Auth, got[0].XAPIKey)
	}
	// No sampling defaults are added.
	if _, ok := got[0].Body["top_k"]; ok {
		t.Errorf("body was changed: %v", got[0].Body)
	}

	// The stream's timings reach Live Performance, under the model name.
	waitForTiming(t, s, "inkling")

	// Other JSON paths go there too, and a whole (not streamed) answer's
	// timings are read as well.
	proxyPost(s, "/v1/embeddings", `{"model":"minicpm","input":"x"}`)
	if got := fake.requests(); len(got) != 2 || got[1].Path != "/v1/embeddings" {
		t.Errorf("embeddings: %+v", got[len(got)-1])
	}
	proxyPost(s, "/v1/chat/completions", `{"model":"minicpm","messages":[]}`)
	waitForTiming(t, s, "minicpm")
}

func waitForTiming(t *testing.T, s *Server, model string) {
	t.Helper()
	var engine string
	testutil.Eventually(t, func() bool {
		for _, sample := range s.bench.Timings(model) {
			if sample.GenTokPerSec == 200 {
				engine = sample.Engine
				return true
			}
		}
		return false
	}, "no timing recorded for %s", model)
	if !strings.HasPrefix(engine, "endpoint:") && !strings.HasPrefix(engine, "radiance:") && !strings.HasPrefix(engine, "basalt:") {
		t.Errorf("%s: engine = %q, want the upstream's target", model, engine)
	}
}

func TestEndpointOtherNamesStillGoToTheRouter(t *testing.T) {
	s, fake := endpointServer(t)
	rec := proxyPost(s, "/v1/chat/completions", `{"model":"some-llm","messages":[]}`)
	if !strings.Contains(rec.Body.String(), "router") {
		t.Errorf("other model: %d %s", rec.Code, rec.Body)
	}
	// A disabled endpoint routes nothing.
	ep, _ := s.endpoints.Get("rad")
	ep.Disabled = true
	if _, err := s.endpoints.Put(ep, true); err != nil {
		t.Fatal(err)
	}
	proxyPost(s, "/v1/chat/completions", `{"model":"inkling","messages":[]}`)
	if len(fake.requests()) != 0 {
		t.Error("the endpoint got a request it does not route")
	}
}

func TestEndpointThatDoesNotAnswer(t *testing.T) {
	s, fake := endpointServer(t)
	fake.srv.Close()
	rec := proxyPost(s, "/v1/chat/completions", `{"model":"inkling","messages":[]}`)
	if rec.Code != http.StatusBadGateway || !strings.Contains(rec.Body.String(), "External endpoint rad") {
		t.Errorf("closed endpoint: %d %s", rec.Code, rec.Body)
	}
	// A closed endpoint's models are not offered.
	rec = httptest.NewRecorder()
	s.handleV1Models(rec, httptest.NewRequest("GET", "/v1/models", nil))
	if strings.Contains(rec.Body.String(), "inkling") {
		t.Errorf("/v1/models lists a closed endpoint's model: %s", rec.Body)
	}
}

func TestV1ModelsListsEndpointModels(t *testing.T) {
	s, _ := endpointServer(t)
	rec := httptest.NewRecorder()
	s.handleV1Models(rec, httptest.NewRequest("GET", "/v1/models?kind=text", nil))
	var out struct {
		Data []map[string]any `json:"data"`
	}
	json.Unmarshal(rec.Body.Bytes(), &out)
	byID := map[string]map[string]any{}
	for _, d := range out.Data {
		byID[d["id"].(string)] = d
	}
	ink, ok := byID["inkling"]
	if !ok || byID["minicpm"] == nil {
		t.Fatalf("models = %s", rec.Body)
	}
	meta := ink["meta"].(map[string]any)
	if ink["owned_by"] != "endpoint:rad" || meta["kind"] != "text" || meta["endpoint"] != "rad" ||
		meta["state"] != "unloaded" || meta["context_size"] != float64(65536) {
		t.Errorf("inkling = %v", ink)
	}
	// An endpoint does not say how many requests it takes at once.
	if meta["parallel"] != float64(1) || meta["context_shared"] != false || !strings.Contains(fmt.Sprint(meta["capabilities"]), "vision") {
		t.Errorf("inkling parallel/vision meta = %v", meta)
	}
	if st := byID["minicpm"]["meta"].(map[string]any)["state"]; st != "loaded" {
		t.Errorf("minicpm state = %v", st)
	}
	// Not listed for another kind.
	rec = httptest.NewRecorder()
	s.handleV1Models(rec, httptest.NewRequest("GET", "/v1/models?kind=image", nil))
	if strings.Contains(rec.Body.String(), "inkling") {
		t.Errorf("kind=image lists an endpoint model: %s", rec.Body)
	}
	// One model by name.
	rec = httptest.NewRecorder()
	s.handleV1Model(rec, withChiParam(httptest.NewRequest("GET", "/v1/models/inkling", nil), "model", "inkling"))
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"endpoint":"rad"`) {
		t.Errorf("/v1/models/inkling: %d %s", rec.Code, rec.Body)
	}
}

func TestLoadedModelsListsEndpointModels(t *testing.T) {
	s, _ := endpointServer(t)
	rec := httptest.NewRecorder()
	s.renderLoadedModelsJSON(rec)
	var out struct {
		Running bool `json:"running"`
		Models  []struct {
			ID           string         `json:"id"`
			Status       string         `json:"status"`
			Capabilities map[string]any `json:"capabilities"`
		} `json:"models"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	if !out.Running || len(out.Models) != 2 {
		t.Fatalf("loaded models = %s", rec.Body)
	}
	ink := out.Models[0]
	if ink.ID != "inkling" || ink.Status != "unloaded" || ink.Capabilities["context_size"] != float64(65536) || ink.Capabilities["vision"] != true {
		t.Errorf("inkling = %+v", ink)
	}
	if out.Models[1].Status != "loaded" || out.Models[1].Capabilities != nil {
		t.Errorf("minicpm = %+v", out.Models[1])
	}
}

// A Basalt server added as an endpoint shows its context, vision,
// reasoning levels and state in both model lists.
func TestEndpointBasaltModels(t *testing.T) {
	recorded, err := os.ReadFile(filepath.Join("..", "endpoints", "testdata", "basalt-models.json"))
	if err != nil {
		t.Fatal(err)
	}
	for remote, want := range map[string]string{
		"loaded": "loaded", "loading": "loading", "starting": "loading", "unloaded": "unloaded", "failed": "unloaded", "asleep": "unloaded",
	} {
		answer := strings.ReplaceAll(string(recorded), `"value": "loaded"`, `"value": "`+remote+`"`)
		if remote == "asleep" { // listed as loaded, with a mark
			answer = strings.ReplaceAll(string(recorded), `"asleep": false`, `"asleep": true`)
		}
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { fmt.Fprint(w, answer) }))
		s := newTestServer(t)
		s.endpoints = endpoints.Load(s.cfg.DataDir)
		if _, err := s.endpoints.Put(endpoints.Endpoint{ID: "bas", BaseURL: srv.URL, Models: []string{"qwen4-35b-a3b"}}, false); err != nil {
			t.Fatal(err)
		}

		rec := httptest.NewRecorder()
		s.handleV1Models(rec, httptest.NewRequest("GET", "/v1/models?kind=text", nil))
		type row struct {
			ID   string `json:"id"`
			Meta struct {
				State        string   `json:"state"`
				ContextSize  int      `json:"context_size"`
				Capabilities []string `json:"capabilities"`
				Levels       []string `json:"reasoning_effort_levels"`
			} `json:"meta"`
		}
		var list struct {
			Data []row `json:"data"`
		}
		json.Unmarshal(rec.Body.Bytes(), &list)
		i := slices.IndexFunc(list.Data, func(m row) bool { return m.ID == "qwen4-35b-a3b" })
		if i < 0 {
			t.Fatalf("%s: /v1/models = %s", remote, rec.Body)
		}
		meta := list.Data[i].Meta
		if meta.State != want || meta.ContextSize != 131072 || !slices.Contains(meta.Capabilities, "vision") ||
			!slices.Equal(meta.Levels, []string{"none", "low", "high", "xhigh"}) {
			t.Errorf("%s: /v1/models meta = %+v, want state %s", remote, meta, want)
		}

		rec = httptest.NewRecorder()
		s.renderLoadedModelsJSON(rec)
		var loaded struct {
			Models []struct {
				Status       string `json:"status"`
				Capabilities struct {
					ContextSize int                         `json:"context_size"`
					Vision      bool                        `json:"vision"`
					Reasoning   *models.ReasoningCapability `json:"reasoning"`
				} `json:"capabilities"`
			} `json:"models"`
		}
		json.Unmarshal(rec.Body.Bytes(), &loaded)
		if len(loaded.Models) != 1 {
			t.Fatalf("%s: loaded models = %s", remote, rec.Body)
		}
		m := loaded.Models[0]
		r := m.Capabilities.Reasoning
		if m.Status != want || m.Capabilities.ContextSize != 131072 || !m.Capabilities.Vision || r == nil || !r.Supported ||
			!r.DefaultEnabled || r.Toggle != models.ReasoningToggleChatTemplateKwargs || r.Kwarg != "enable_thinking" {
			t.Errorf("%s: loaded models = %s", remote, rec.Body)
		}
		srv.Close()
	}
}

func postEndpointForm(s *Server, path string, form url.Values) *httptest.ResponseRecorder {
	req := httptest.NewRequest("POST", path, strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	rec := httptest.NewRecorder()
	switch path {
	case "/api/endpoints":
		s.handleEndpointSave(rec, req)
	default:
		s.handleEndpointReadModels(rec, req)
	}
	return rec
}

func TestEndpointSaveForm(t *testing.T) {
	s, fake := endpointServer(t)
	// A new endpoint, enabled.
	rec := postEndpointForm(s, "/api/endpoints", url.Values{
		"id": {"lan"}, "base_url": {"http://10.0.0.5:8000/v1/"}, "models": {"qwen3.8-27b\nother"}, "enabled": {"on"},
	})
	if !strings.Contains(rec.Body.String(), "Endpoint lan saved.") {
		t.Fatalf("add: %s", rec.Body)
	}
	if e, err := s.endpoints.Get("lan"); err != nil || e.BaseURL != "http://10.0.0.5:8000" || e.Disabled || len(e.Models) != 2 {
		t.Errorf("saved = %+v, %v", e, err)
	}
	// The card never shows a stored key.
	if strings.Contains(rec.Body.String(), "remote-key") {
		t.Error("the card shows an API key")
	}

	// Editing with a blank key keeps the stored one.
	rec = postEndpointForm(s, "/api/endpoints", url.Values{
		"editing": {"1"}, "id": {"rad"}, "base_url": {fake.srv.URL}, "models": {"inkling"}, "enabled": {"on"},
	})
	if e, _ := s.endpoints.Get("rad"); e.APIKey != "remote-key" || len(e.Models) != 1 {
		t.Errorf("edit: %+v; %s", e, rec.Body)
	}
	// A blank key on another host is refused: the stored key is not sent
	// there, and the stored endpoint is unchanged.
	rec = postEndpointForm(s, "/api/endpoints", url.Values{
		"editing": {"1"}, "id": {"rad"}, "base_url": {"http://10.9.9.9:8000"}, "models": {"inkling"}, "enabled": {"on"},
	})
	if !strings.Contains(rec.Body.String(), "It is not sent to another host") {
		t.Errorf("other host: %s", rec.Body)
	}
	if e, _ := s.endpoints.Get("rad"); e.BaseURL != fake.srv.URL || e.APIKey != "remote-key" {
		t.Errorf("other host changed the endpoint: %+v", e)
	}
	// A new key typed for the new host is saved.
	postEndpointForm(s, "/api/endpoints", url.Values{
		"editing": {"1"}, "id": {"rad"}, "base_url": {"http://10.9.9.9:8000"}, "api_key": {"new-key"}, "models": {"inkling"}, "enabled": {"on"},
	})
	if e, _ := s.endpoints.Get("rad"); e.BaseURL != "http://10.9.9.9:8000" || e.APIKey != "new-key" {
		t.Errorf("new host with new key: %+v", e)
	}
	postEndpointForm(s, "/api/endpoints", url.Values{
		"editing": {"1"}, "id": {"rad"}, "base_url": {fake.srv.URL}, "api_key": {"remote-key"}, "models": {"inkling"}, "enabled": {"on"},
	})
	// ...unless the key is removed.
	postEndpointForm(s, "/api/endpoints", url.Values{
		"editing": {"1"}, "id": {"rad"}, "base_url": {fake.srv.URL}, "models": {"inkling"}, "clear_key": {"on"},
	})
	if e, _ := s.endpoints.Get("rad"); e.APIKey != "" || !e.Disabled {
		t.Errorf("clear key and switch off: %+v", e)
	}

	// A name that belongs to something else is refused, and the form keeps
	// what was typed.
	s.forks = forks.Load(s.cfg.DataDir)
	s.forks.AddInstance(forks.Instance{ID: "qwen-next", ForkID: "avalon", SetID: "iq3ks", GPU: 0, Port: 1})
	for name, want := range map[string]string{"qwen-next": "a fork instance", "default": "the default model name"} {
		rec = postEndpointForm(s, "/api/endpoints", url.Values{"id": {"new"}, "base_url": {"http://h:1"}, "models": {name}})
		if !strings.Contains(rec.Body.String(), "is already "+want) || !strings.Contains(rec.Body.String(), "http://h:1") {
			t.Errorf("clash with %s: %s", name, rec.Body)
		}
	}
	if _, err := s.endpoints.Get("new"); err == nil {
		t.Error("a clashing endpoint was saved")
	}
	// A bad URL is refused with the reason.
	rec = postEndpointForm(s, "/api/endpoints", url.Values{"id": {"new"}, "base_url": {"localhost:1"}, "models": {"x"}})
	if !strings.Contains(rec.Body.String(), "must be an http:// or https:// address") {
		t.Errorf("bad URL: %s", rec.Body)
	}
}

func TestEndpointReadModels(t *testing.T) {
	s, fake := endpointServer(t)
	// A blank key uses the stored endpoint's key.
	rec := postEndpointForm(s, "/api/endpoints/read-models", url.Values{"id": {"rad"}, "base_url": {fake.srv.URL}, "field": {"endpoint-models-rad"}})
	body := rec.Body.String()
	if !strings.Contains(body, `id="endpoint-models-rad"`) || !strings.Contains(body, "inkling\nminicpm</textarea>") || !strings.Contains(body, "lists 2 models") {
		t.Errorf("read models: %s", body)
	}
	// The stored key is not sent to a URL on another host.
	other := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "" {
			t.Errorf("another host got the key: %q", r.Header.Get("Authorization"))
		}
		w.WriteHeader(http.StatusUnauthorized)
	}))
	defer other.Close()
	rec = postEndpointForm(s, "/api/endpoints/read-models", url.Values{"id": {"rad"}, "base_url": {other.URL}, "field": {"endpoint-models-rad"}})
	if body := rec.Body.String(); !strings.Contains(body, "It is not sent to another host") {
		t.Errorf("read models on another host: %s", body)
	}
	// A new endpoint without the key gets the refusal.
	rec = postEndpointForm(s, "/api/endpoints/read-models", url.Values{"base_url": {fake.srv.URL}, "field": {"endpoint-models-new"}, "models": {"typed"}})
	if body := rec.Body.String(); !strings.Contains(body, "refused the API key") || !strings.Contains(body, "typed</textarea>") {
		t.Errorf("read models without key: %s", body)
	}
}

func TestEndpointsCardAndDelete(t *testing.T) {
	s, _ := endpointServer(t)
	rec := httptest.NewRecorder()
	s.handleEndpointsCard(rec, httptest.NewRequest("GET", "/api/endpoints", nil))
	body := rec.Body.String()
	if !strings.Contains(body, `<strong>rad</strong>`) || !strings.Contains(body, "· answers") || !strings.Contains(body, "<kbd>inkling</kbd>") {
		t.Errorf("card: %s", body)
	}
	if strings.Contains(body, "remote-key") {
		t.Error("the card shows an API key")
	}

	rec = httptest.NewRecorder()
	s.handleEndpointDelete(rec, withChiParam(httptest.NewRequest("DELETE", "/api/endpoints/rad", nil), "id", "rad"))
	if !strings.Contains(rec.Body.String(), "Endpoint rad deleted.") {
		t.Errorf("delete: %s", rec.Body)
	}
	if _, ok := s.endpointForModel("inkling"); ok {
		t.Error("a deleted endpoint still routes")
	}
}

// A Radiance model's reasoning block comes from its listing: the thinking
// switch Radiance reads, and the levels it probed from the template.
func TestEndpointReasoningRadiance(t *testing.T) {
	levels := []string{"none", "minimal", "low", "high", "max"}
	m := endpointModel{Name: "nemo", Kind: upstreamRadiance, Radiance: radiance.Instance{ID: "nemochonk"},
		Remote: endpoints.RemoteModel{ID: "nemo", State: "resident", MaxModelLen: 262144,
			Capabilities: endpoints.RemoteCapabilities{ImageKnown: true, ReasoningKnown: true, Image: true, Reasoning: true, ReasoningEfforts: levels}}}

	data, _ := json.Marshal(endpointCapabilities(m))
	var caps struct {
		Reasoning *models.ReasoningCapability `json:"reasoning"`
	}
	json.Unmarshal(data, &caps)
	r := caps.Reasoning
	if r == nil || !r.Supported || !r.DefaultEnabled || r.Toggle != models.ReasoningToggleChatTemplateKwargs ||
		r.Kwarg != "enable_thinking" || !slices.Equal(r.EffortLevels, levels) {
		t.Errorf("reasoning = %s", data)
	}
	meta := endpointV1Model(m)["meta"].(map[string]any)
	if got, _ := meta["reasoning_effort_levels"].([]string); !slices.Equal(got, levels) {
		t.Errorf("/v1/models reasoning_effort_levels = %v", meta["reasoning_effort_levels"])
	}

	// A template that takes any word: thinking, but no levels to offer.
	m.Remote.Capabilities.ReasoningEfforts = nil
	if r := endpointReasoning(m); r == nil || !r.Supported || r.EffortLevels != nil {
		t.Errorf("no levels: %+v", r)
	}
	// No thinking mode.
	m.Remote.Capabilities.Reasoning = false
	if r := endpointReasoning(m); r == nil || r.Supported || r.Toggle != models.ReasoningToggleNone {
		t.Errorf("no reasoning: %+v", r)
	}
	// Not listed (cold, nothing remembered), or not Radiance: unknown.
	m.Remote.Capabilities.ReasoningKnown = false
	if r := endpointReasoning(m); r != nil {
		t.Errorf("not listed: %+v", r)
	}
	m.Remote.Capabilities.ReasoningKnown, m.Kind = true, "endpoint"
	if r := endpointReasoning(m); r != nil {
		t.Errorf("plain endpoint: %+v", r)
	}
	// Basalt as an endpoint, with a model that thinks only when asked to.
	m.Remote.OwnedBy = "basalt"
	m.Remote.Capabilities.Reasoning, m.Remote.Capabilities.DefaultEffort = true, "none"
	if r := endpointReasoning(m); r == nil || !r.Supported || r.DefaultEnabled {
		t.Errorf("Basalt, off by default: %+v", r)
	}
}
