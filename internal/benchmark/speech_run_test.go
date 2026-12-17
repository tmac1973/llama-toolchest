package benchmark

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
)

// speechRouter stands in for llama-server. Chat completions are refused
// the way a loaded text-to-speech model refuses them. Speech answers
// with a short audio body, unless speechStatus says otherwise.
type speechRouter struct {
	*httptest.Server
	mu     sync.Mutex
	paths  []string
	bodies []map[string]any
	auth   []string
	speech int
}

func newSpeechRouter(t *testing.T, speechStatus int) *speechRouter {
	t.Helper()
	sr := &speechRouter{}
	mux := http.NewServeMux()
	mux.HandleFunc("/models", func(w http.ResponseWriter, r *http.Request) {
		io.WriteString(w, `{"data":[],"object":"list"}`)
	})
	mux.HandleFunc("/models/load", func(w http.ResponseWriter, r *http.Request) {})
	mux.HandleFunc("/v1/chat/completions", func(w http.ResponseWriter, r *http.Request) {
		sr.record(r)
		w.WriteHeader(http.StatusNotImplemented)
		io.WriteString(w, `{"error":{"code":501,"message":"this server does not support chat/completions","type":"not_supported_error"}}`)
	})
	mux.HandleFunc("/v1/audio/speech", func(w http.ResponseWriter, r *http.Request) {
		sr.record(r)
		sr.mu.Lock()
		sr.speech++
		sr.mu.Unlock()
		if speechStatus != http.StatusOK {
			w.WriteHeader(speechStatus)
			io.WriteString(w, `{"error":{"message":"speech failed"}}`)
			return
		}
		w.Header().Set("Content-Type", "audio/wav")
		io.WriteString(w, "RIFF")
	})
	sr.Server = httptest.NewServer(mux)
	t.Cleanup(sr.Close)
	return sr
}

func (sr *speechRouter) record(r *http.Request) {
	var body map[string]any
	json.NewDecoder(r.Body).Decode(&body)
	sr.mu.Lock()
	defer sr.mu.Unlock()
	sr.paths = append(sr.paths, r.URL.Path)
	sr.bodies = append(sr.bodies, body)
	sr.auth = append(sr.auth, r.Header.Get("Authorization"))
}

// A speech-only cell loads the model and speaks. It never sends a chat
// completion, and it does not invent tokens per second from the audio.
func TestSpeechOnlyCellUsesSpeechEndpoint(t *testing.T) {
	router := newSpeechRouter(t, http.StatusOK)
	env := &fakeEnv{
		routerURL: router.URL,
		saved:     ConfigSnapshot{GPULayers: 999},
		models: map[string]ModelInfo{
			"m": {DisplayName: "Qwen3-TTS", RouterName: "tts", Speech: true},
		},
	}
	j := oneCellJob(nil)
	j.Presets = []string{"autoconfig-check"}
	j.Cells = ExpandCells(j.ModelIDs, j.BuildIDs, j.Presets)
	job, store := runJob(t, j, env)
	if job.Cells[0].Status != CellStatusCompleted {
		t.Fatalf("cell = %s %q", job.Cells[0].Status, job.Cells[0].Error)
	}
	run, err := store.Get(job.Cells[0].BenchmarkRunID)
	if err != nil {
		t.Fatal(err)
	}
	if len(run.Results) != 0 || run.Summary != nil {
		t.Errorf("results = %+v summary = %+v, want none (audio is not a token rate)", run.Results, run.Summary)
	}
	router.mu.Lock()
	defer router.mu.Unlock()
	if router.speech != 2 { // warmup, then the one autoconfig repetition
		t.Errorf("speech requests = %d, want 2", router.speech)
	}
	for i, p := range router.paths {
		if p != "/v1/audio/speech" {
			t.Errorf("request %d path = %s, want /v1/audio/speech", i, p)
		}
		body := router.bodies[i]
		if body["model"] != "tts" || body["input"] != speechCheckInput {
			t.Errorf("body = %v", body)
		}
		if _, ok := body["speed"]; ok {
			t.Errorf("body sent speed: %v", body)
		}
	}
}

// A refused speech request is the same kind of HTTP error a chat warmup
// reports, and it is not followed by a chat completion.
func TestSpeechRefusalIsAnHTTPError(t *testing.T) {
	router := newSpeechRouter(t, http.StatusNotImplemented)
	err := NewRunner(NewStore(t.TempDir(), nil)).sendSpeech(context.Background(), router.URL, "tts", "")
	if err == nil || !strings.Contains(err.Error(), "HTTP 501") {
		t.Fatalf("err = %v", err)
	}
	router.mu.Lock()
	defer router.mu.Unlock()
	if len(router.paths) != 1 || router.paths[0] != "/v1/audio/speech" {
		t.Errorf("paths = %v", router.paths)
	}
}

// llama-benchy is not started for a model that only speaks.
func TestSpeechOnlyCellRefusesBenchy(t *testing.T) {
	router := newSpeechRouter(t, http.StatusOK)
	env := &fakeEnv{
		routerURL: router.URL,
		saved:     ConfigSnapshot{GPULayers: 999},
		models:    map[string]ModelInfo{"m": {RouterName: "tts", Speech: true}},
	}
	j := oneCellJob(nil)
	j.Presets = []string{"benchy-quick"}
	j.Cells = ExpandCells(j.ModelIDs, j.BuildIDs, j.Presets)
	job, _ := runJob(t, j, env)
	cell := job.Cells[0]
	if cell.Status != CellStatusFailed || !strings.Contains(cell.Error, "llama-benchy") {
		t.Fatalf("cell = %s %q", cell.Status, cell.Error)
	}
	router.mu.Lock()
	defer router.mu.Unlock()
	if router.speech != 0 || len(router.paths) != 0 {
		t.Errorf("benchy refusal still called the server: %v", router.paths)
	}
}

// A fork that serves a speech-only model is checked through the proxy's
// speech route, with the API key, and not through chat.
func TestSpeechInstanceCellUsesSpeechEndpoint(t *testing.T) {
	router := newSpeechRouter(t, http.StatusOK)
	env := &fakeEnv{
		saved: ConfigSnapshot{GPULayers: 999},
		inst: fakeInstances{
			proxyURL: router.URL, proxyKey: "toolchest-key", speech: true,
			running: map[string]bool{"fork:f1": true},
		},
	}
	job, _ := runJob(t, mixedJob([]string{"fork:f1"}, []string{"internal-quick"}), env)
	if job.Cells[0].Status != CellStatusCompleted {
		t.Fatalf("cell = %s %q", job.Cells[0].Status, job.Cells[0].Error)
	}
	router.mu.Lock()
	defer router.mu.Unlock()
	if len(router.paths) < 2 {
		t.Fatalf("paths = %v, want the warmup and the check", router.paths)
	}
	for i, p := range router.paths {
		if p != "/v1/audio/speech" {
			t.Errorf("path = %s", p)
		}
		if router.auth[i] != "Bearer toolchest-key" {
			t.Errorf("auth = %q", router.auth[i])
		}
	}
}

// A decision model that makes no text is refused before the load: every
// preset sends text requests, and llama-server answers them with 501.
func TestDecisionOnlyCellFailsBeforeLoad(t *testing.T) {
	router := newSpeechRouter(t, http.StatusOK)
	env := &fakeEnv{
		routerURL: router.URL,
		saved:     ConfigSnapshot{GPULayers: 999},
		models:    map[string]ModelInfo{"m": {RouterName: "clef", DecisionOnly: true}},
	}
	for _, preset := range []string{"internal-quick", "benchy-quick"} {
		j := oneCellJob(nil)
		j.Presets = []string{preset}
		j.Cells = ExpandCells(j.ModelIDs, j.BuildIDs, j.Presets)
		job, _ := runJob(t, j, env)
		cell := job.Cells[0]
		if cell.Status != CellStatusFailed || !strings.Contains(cell.Error, "/v1/systemone") {
			t.Fatalf("%s: cell = %s %q", preset, cell.Status, cell.Error)
		}
	}
	router.mu.Lock()
	defer router.mu.Unlock()
	if len(router.paths) != 0 {
		t.Errorf("the refused cells still called the server: %v", router.paths)
	}
}
