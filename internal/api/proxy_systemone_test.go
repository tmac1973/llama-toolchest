package api

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
)

// POST /v1/systemone, the decision models' route, goes through the /v1
// catch-all to llama-server behind the API key, with the model loaded
// first and the body as the client sent it.
func TestSystemOneRoute(t *testing.T) {
	s, f, m := startFakeRouter(t)
	s.cfg.APIKey = "secret"
	router := s.buildRouter()
	f.reset(map[string]string{m.ID: "unloaded"}, func(f *fakeRouter, n int) {
		if f.status[m.ID] == "loading" {
			f.status[m.ID] = "loaded"
		}
	})
	var mu sync.Mutex
	var paths []string
	var bodies []map[string]json.RawMessage
	f.mu.Lock()
	f.v1 = func(w http.ResponseWriter, r *http.Request) {
		var body map[string]json.RawMessage
		json.NewDecoder(r.Body).Decode(&body)
		mu.Lock()
		paths = append(paths, r.URL.Path)
		bodies = append(bodies, body)
		mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		io.WriteString(w, `{"answers":{"angry":{"type":"noul","noul":0.76}},"usage":{"input_tokens":40,"output_tokens":0}}`)
	}
	f.mu.Unlock()

	body := `{"model":"` + m.PublicName() + `","state":"I was charged twice.","questions":{"angry":{"type":"noul","instructions":"Is the customer angry?"}}}`
	post := func(key string) *httptest.ResponseRecorder {
		r := httptest.NewRequest(http.MethodPost, "/v1/systemone", strings.NewReader(body))
		r.Header.Set("Content-Type", "application/json")
		if key != "" {
			r.Header.Set("Authorization", "Bearer "+key)
		}
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, r)
		return rec
	}

	if rec := post(""); rec.Code != http.StatusUnauthorized {
		t.Errorf("without the key: status %d, want 401", rec.Code)
	}
	rec := post("secret")
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"noul":0.76`) {
		t.Fatalf("status %d: %s", rec.Code, rec.Body)
	}
	mu.Lock()
	defer mu.Unlock()
	if len(paths) != 1 || paths[0] != "/v1/systemone" {
		t.Fatalf("router got %v, want one call to /v1/systemone", paths)
	}
	if _, ok := bodies[0]["questions"]; !ok {
		t.Errorf("the questions did not reach the router: %v", bodies[0])
	}
	if loads := f.loadCalls(); len(loads) != 1 {
		t.Errorf("load calls = %v, want one", loads)
	}
}
