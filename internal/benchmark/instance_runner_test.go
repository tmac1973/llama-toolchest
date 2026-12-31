package benchmark

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"sync"
	"testing"
	"time"
)

// Instance models follow every router cell, one cell per preset with no
// build, and router cells keep their order.
func TestExpandCellsPutsInstanceCellsLast(t *testing.T) {
	models := []string{"fork:f1", "a", "radiance:r1/m1", "b"}
	cells := ExpandCells(models, []string{"b1", "b2"}, []string{"internal-quick", "benchy-quick"})
	var got []string
	for _, c := range cells {
		got = append(got, c.BuildID+"|"+c.ModelID+"|"+c.Preset)
	}
	want := []string{
		"b1|a|internal-quick", "b1|a|benchy-quick", "b1|b|internal-quick", "b1|b|benchy-quick",
		"b2|a|internal-quick", "b2|a|benchy-quick", "b2|b|internal-quick", "b2|b|benchy-quick",
		"|fork:f1|internal-quick", "|fork:f1|benchy-quick",
		"|radiance:r1/m1|internal-quick", "|radiance:r1/m1|benchy-quick",
	}
	if !slices.Equal(got, want) {
		t.Errorf("cells:\n got %v\nwant %v", got, want)
	}
}

// A job of instance models only needs no build.
func TestExpandCellsInstanceOnlyWithoutBuilds(t *testing.T) {
	cells := ExpandCells([]string{"fork:f1"}, nil, []string{"internal-quick"})
	if len(cells) != 1 || cells[0].ModelID != "fork:f1" || cells[0].BuildID != "" || cells[0].Status != CellStatusPending {
		t.Errorf("cells = %+v", cells)
	}
	// Router models without builds still give no cells.
	if cells := ExpandCells([]string{"a"}, nil, []string{"internal-quick"}); len(cells) != 0 {
		t.Errorf("router cells without a build: %+v", cells)
	}
}

// proxyServer stands in for the toolchest's /v1 API: it answers chat
// requests with timings and records every path and Authorization header.
type proxyServer struct {
	*httptest.Server
	mu    sync.Mutex
	paths []string
	auth  []string
}

func newProxyServer(t *testing.T) *proxyServer {
	t.Helper()
	p := &proxyServer{}
	p.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		p.mu.Lock()
		p.paths = append(p.paths, r.URL.Path)
		p.auth = append(p.auth, r.Header.Get("Authorization"))
		p.mu.Unlock()
		if r.URL.Path != "/v1/chat/completions" {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "text/event-stream")
		io.WriteString(w, `data: {"choices":[],"timings":{"cache_n":13,"prompt_n":499,"prompt_ms":100,"prompt_per_second":5120,"predicted_n":32,"predicted_ms":400,"predicted_per_second":80}}`+"\n\ndata: [DONE]\n\n")
	}))
	t.Cleanup(p.Close)
	return p
}

// An instance cell sends no router request (no unload, no load) and
// sends the key with every chat request.
func TestRunnerInstanceModeSkipsTheRouter(t *testing.T) {
	proxy := newProxyServer(t)
	store := NewStore(t.TempDir(), nil)
	run := BenchmarkRun{ID: "r1", Status: StatusRunning, CreatedAt: time.Now(), ModelID: "fork:f1"}
	store.Save(run)
	NewRunner(store).Run(context.Background(), RunConfig{
		Run:        run,
		Preset:     GetPreset("internal-quick"),
		RouterURL:  proxy.URL,
		RouterName: "f1",
		Instance:   true,
		APIKey:     "toolchest-key",
	}, nil)

	got, err := store.Get("r1")
	if err != nil {
		t.Fatal(err)
	}
	if got.Status != StatusCompleted {
		t.Fatalf("run = %s %q", got.Status, got.Error)
	}
	for _, res := range got.Results {
		if res.PromptTokens != 499 || res.CachedTokens != 13 {
			t.Errorf("result = %+v, want 499 tokens read and 13 from the cache", res)
		}
	}
	if len(got.Results) == 0 || got.Summary.PerSize[0].PromptTokens != 512 {
		t.Errorf("results = %+v, want one row of 512 tokens", got.Summary)
	}
	proxy.mu.Lock()
	defer proxy.mu.Unlock()
	for i, p := range proxy.paths {
		if p != "/v1/chat/completions" {
			t.Errorf("instance cell sent %s", p)
		}
		if proxy.auth[i] != "Bearer toolchest-key" {
			t.Errorf("request %d auth = %q", i, proxy.auth[i])
		}
	}
	if len(proxy.paths) < 2 {
		t.Errorf("requests = %v, want the warmup and the tests", proxy.paths)
	}
}

// Without a key, no Authorization header is sent: the router has none.
func TestRunnerSendsNoAuthWithoutAKey(t *testing.T) {
	proxy := newProxyServer(t)
	r := &Runner{}
	if _, err := r.sendCompletionWithTimings(context.Background(), proxy.URL, "m", 64, 16, 0, SamplingParams{}, "", promptOptions{}); err != nil {
		t.Fatal(err)
	}
	proxy.mu.Lock()
	defer proxy.mu.Unlock()
	if len(proxy.auth) != 1 || proxy.auth[0] != "" {
		t.Errorf("auth = %v", proxy.auth)
	}
}
