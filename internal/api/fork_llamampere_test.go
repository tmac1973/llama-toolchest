package api

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/tmac1973/llama-toolchest/internal/benchmark"
	"github.com/tmac1973/llama-toolchest/internal/forks"
	"github.com/tmac1973/llama-toolchest/internal/models"
	"github.com/tmac1973/llama-toolchest/internal/process"
)

// addLlamampere posts the add form for a llamAmpere instance on GPU 1.
func addLlamampere(s *Server, id string, form url.Values) *httptest.ResponseRecorder {
	form.Set("id", id)
	form.Set("fork", "llamampere")
	form.Set("gpu", "1")
	rec := httptest.NewRecorder()
	s.handleForkAddInstance(rec, forkForm("POST", "/", form))
	return rec
}

// A llamAmpere set instance saves its card preset and no-display choice,
// and the Server row shows them.
func TestLlamampereInstancePreset(t *testing.T) {
	s, _ := forkInstanceServer(t)
	if rec := addLlamampere(s, "qwen", url.Values{"set": {"qwen27b-ai3"}, "preset": {"16dense"}, "headless": {"on"}}); rec.Code != http.StatusOK {
		t.Fatalf("add: %d %s", rec.Code, rec.Body)
	}
	inst, _ := s.forks.Instance("qwen")
	if inst.SetID != "qwen27b-ai3" || inst.Preset != "16dense" || !inst.Headless || inst.ModelID != "" {
		t.Errorf("saved %+v", inst)
	}
	if rec := addLlamampere(s, "ink", url.Values{"set": {"inkling-12gb"}, "preset": {"16dense"}}); rec.Code != http.StatusBadRequest {
		t.Errorf("a preset of another set: %d", rec.Code)
	}
	for _, r := range s.forkRows(s.forks) {
		if r.ID == "qwen" && (r.PresetLabel != "16dense, no display" || !strings.HasPrefix(r.SetName, "Qwen3.8 27B")) {
			t.Errorf("row = %q %q", r.SetName, r.PresetLabel)
		}
	}
}

// A llamAmpere instance saves its refusal removal switch, and the edit
// form shows it; a fork without refusal removal never saves it.
func TestForkInstanceDecensor(t *testing.T) {
	s, _ := forkInstanceServer(t)
	if rec := addLlamampere(s, "qwen", url.Values{"set": {"qwen27b-ai3"}, "decensor": {"on"}}); rec.Code != http.StatusOK {
		t.Fatalf("add: %d %s", rec.Code, rec.Body)
	}
	if inst, _ := s.forks.Instance("qwen"); !inst.Decensor {
		t.Errorf("decensor not saved: %+v", inst)
	}
	rec := httptest.NewRecorder()
	s.handleForkInstanceForm(rec, httptest.NewRequest("GET", "/api/forks/instances/form?id=qwen", nil))
	if body := rec.Body.String(); !strings.Contains(body, `name="decensor" id="fork-form-decensor" checked`) ||
		!strings.Contains(body, `data-fork="llamampere" data-max-gpus="2" data-decensor="true"`) {
		t.Errorf("edit form lacks the checked switch:\n%s", body)
	}
	if rec := addLlamampere(s, "plain", url.Values{"set": {"qwen27b-ai3"}}); rec.Code != http.StatusOK {
		t.Fatalf("add: %d %s", rec.Code, rec.Body)
	}
	if inst, _ := s.forks.Instance("plain"); inst.Decensor {
		t.Errorf("decensor saved with the switch off: %+v", inst)
	}
	avalon, _ := forks.Find("avalon")
	if avalon.Decensor {
		t.Fatal("test expects Avalon without refusal removal")
	}
	form := url.Values{"id": {"av"}, "fork": {"avalon"}, "set": {"iq3ks"}, "gpu": {"1"}, "decensor": {"on"}}
	rec = httptest.NewRecorder()
	s.handleForkAddInstance(rec, forkForm("POST", "/", form))
	if rec.Code != http.StatusOK {
		t.Fatalf("add avalon: %d %s", rec.Code, rec.Body)
	}
	if inst, _ := s.forks.Instance("av"); inst.Decensor {
		t.Errorf("Avalon saved refusal removal: %+v", inst)
	}
}

// A llamAmpere instance can run a router chat model: it launches the
// model's file and projector with the fork's options for any model, and
// the model cannot be deleted while the instance exists.
func TestLlamampereRouterModel(t *testing.T) {
	s, _ := forkInstanceServer(t)
	dir := t.TempDir()
	file := filepath.Join(dir, "q.gguf")
	os.WriteFile(file, []byte("x"), 0o644)
	if err := s.registry.Add(&models.Model{ID: "qwen-chat", ModelID: "org/qwen", Filename: "q.gguf", FilePath: file}); err != nil {
		t.Fatal(err)
	}
	if err := s.registry.SetConfig("qwen-chat", &models.ModelConfig{MmprojPath: filepath.Join(dir, "mmproj.gguf")}); err != nil {
		t.Fatal(err)
	}

	// The form lists the chat model for llamAmpere only.
	rec := httptest.NewRecorder()
	s.handleForkInstanceForm(rec, htmxReq("GET", "/api/forks/instances/form", nil))
	body := rec.Body.String()
	if !strings.Contains(body, `value="model:qwen-chat" data-fork="llamampere"`) || strings.Contains(body, `value="model:qwen-chat" data-fork="avalon"`) {
		t.Errorf("form chat models:\n%s", body)
	}

	if rec := addLlamampere(s, "nope", url.Values{"set": {"model:missing"}}); rec.Code != http.StatusBadRequest {
		t.Errorf("an unknown model: %d", rec.Code)
	}
	// The preset fields are dropped for a router model.
	if rec := addLlamampere(s, "chat", url.Values{"set": {"model:qwen-chat"}, "preset": {"16dense"}, "headless": {"on"}}); rec.Code != http.StatusOK {
		t.Fatalf("add: %d %s", rec.Code, rec.Body)
	}
	inst, _ := s.forks.Instance("chat")
	if inst.ModelID != "qwen-chat" || inst.SetID != "" || inst.Preset != "" || inst.Headless {
		t.Errorf("saved %+v", inst)
	}
	// Avalon runs only its own sets.
	form := url.Values{"id": {"av"}, "fork": {"avalon"}, "gpu": {"1"}, "set": {"model:qwen-chat"}}
	rec = httptest.NewRecorder()
	s.handleForkAddInstance(rec, forkForm("POST", "/", form))
	if rec.Code != http.StatusBadRequest {
		t.Errorf("Avalon with a chat model: %d", rec.Code)
	}

	f, _ := findFork("llamampere")
	m, set, workDir, err := s.forkLaunchModel(f, inst)
	if err != nil || set != nil || workDir != dir {
		t.Fatalf("launch model: %+v %v %q %v", m, set, workDir, err)
	}
	args := forks.Args(m, inst)
	want := []string{"--host", "0.0.0.0", "--port", strconv.Itoa(inst.Port), "-m", file, "--mmproj", filepath.Join(dir, "mmproj.gguf"),
		"--fit", "on", "-fa", "on", "--jinja"}
	if !slices.Equal(args, want) {
		t.Errorf("args = %q\nwant %q", args, want)
	}
	// A turned-off projector stays out.
	s.registry.SetConfig("qwen-chat", &models.ModelConfig{MmprojPath: filepath.Join(dir, "mmproj.gguf"), MmprojDisabled: true})
	if m, _, _, _ := s.forkLaunchModel(f, inst); m.MmprojPath != "" {
		t.Errorf("disabled projector given: %q", m.MmprojPath)
	}

	del := httptest.NewRecorder()
	s.handleDeleteModel(del, withChiParam(httptest.NewRequest("DELETE", "/api/models/qwen-chat", nil), "id", "qwen-chat"))
	if del.Code != http.StatusConflict || !strings.Contains(del.Body.String(), "chat") {
		t.Errorf("delete of a model in use: %d %s", del.Code, del.Body)
	}
	if _, err := s.registry.Get("qwen-chat"); err != nil {
		t.Error("the model was deleted")
	}

	// A model gone from the registry gives a clear start error.
	s.forks.DeleteInstance("chat")
	s.registry.Remove("qwen-chat")
	if _, _, _, err := s.forkLaunchModel(f, inst); err == nil || !strings.Contains(err.Error(), "not a downloaded chat model") {
		t.Errorf("missing model: %v", err)
	}
}

// Chat requests to a router-model instance get that model's router
// sampling defaults.
func TestLlamampereRouterModelSampling(t *testing.T) {
	s, _ := forkInstanceServer(t)
	s.bench = benchmark.NewStore(t.TempDir(), nil)
	if err := s.registry.Add(&models.Model{ID: "qwen-chat", ModelID: "org/qwen", Filename: "q.gguf", FilePath: "/m/q.gguf"}); err != nil {
		t.Fatal(err)
	}
	temp := 0.3
	if err := s.registry.SetConfig("qwen-chat", &models.ModelConfig{Temperature: &temp}); err != nil {
		t.Fatal(err)
	}
	fake := newFakeFork(t)
	if err := s.forks.AddInstance(forks.Instance{ID: "chat", ForkID: "llamampere", ModelID: "qwen-chat", GPU: 1, Port: fake.port}); err != nil {
		t.Fatal(err)
	}
	// The test host may have no NVIDIA GPU for a CUDA build, so the
	// fake server is run directly.
	bin := filepath.Join(s.cfg.DataDir, "llama-server")
	if err := s.forkMgr.Start("chat", process.SupervisorConfig{Name: forkKey("chat"), BinaryPath: bin,
		HealthURL: fake.srv.URL + "/health", HealthTimeout: 10 * time.Second}); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := s.forkMgr.WaitRunning(ctx, "chat"); err != nil {
		t.Fatal(err)
	}
	if rec := proxyPost(s, "/v1/chat/completions", `{"model":"chat","messages":[{"role":"user","content":"hi"}]}`); rec.Code != http.StatusOK {
		t.Fatalf("chat: %d %s", rec.Code, rec.Body)
	}
	got := fake.requests()
	if len(got) != 1 || got[0].Body["temperature"] != 0.3 {
		t.Errorf("fork got %+v, want the router model's temperature 0.3", got)
	}
}
