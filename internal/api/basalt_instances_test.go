package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math/rand/v2"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/tmac1973/llama-toolchest/internal/basalt"
	"github.com/tmac1973/llama-toolchest/internal/benchmark"
	"github.com/tmac1973/llama-toolchest/internal/containerapi"
	"github.com/tmac1973/llama-toolchest/internal/endpoints"
	"github.com/tmac1973/llama-toolchest/internal/forks"
	"github.com/tmac1973/llama-toolchest/internal/generation"
	"github.com/tmac1973/llama-toolchest/internal/models"
	"github.com/tmac1973/llama-toolchest/internal/monitor"
	"github.com/tmac1973/llama-toolchest/internal/process"
	"github.com/tmac1973/llama-toolchest/internal/radiance"
	"github.com/tmac1973/llama-toolchest/internal/radiance/radiancetest"
	"github.com/tmac1973/llama-toolchest/internal/testutil"
)

// fakeBasalt is a Basalt server with the models qwen4 and gemma, whose key
// is "remote-key".
type fakeBasalt struct {
	upstreamLog
	srv *httptest.Server
	mu  sync.Mutex
	// list is the answer of /v1/models.
	list string
	// metrics is the answer of /metrics; "" answers with an error.
	metrics string
	// onLoad, when set, runs during POST /v1/load.
	onLoad func()
	// timings, when set, makes the timings of a chat answer.
	timings func(body map[string]any) string
}

// The rows are as Basalt 0.11.0 lists them, without what toolchest does
// not read.
const (
	basaltListed = `{"object":"list","data":[
		{"id":"qwen4","owned_by":"basalt","status":{"value":"loaded"},"asleep":false,"context_length":98304,
		 "architecture":{"input_modalities":["text","image"]},
		 "reasoning":{"supported_efforts":["high","low","none"],"default_effort":"high"}},
		{"id":"gemma","owned_by":"basalt","status":{"value":"unloaded"},"context_length":32768,
		 "architecture":{"input_modalities":["text"]},"reasoning":{"supported_efforts":["none"]}}]}`
	basaltListedAtStart = `{"object":"list","data":[
		{"id":"qwen4","owned_by":"basalt","status":{"value":"starting"}},
		{"id":"gemma","owned_by":"basalt","status":{"value":"starting"}}]}`
)

func newFakeBasalt(t *testing.T) *fakeBasalt {
	t.Helper()
	f := &fakeBasalt{list: basaltListed}
	f.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/health" {
			fmt.Fprint(w, `{"status":"ok","loaded":false}`)
			return
		}
		if r.Header.Get("Authorization") != "Bearer remote-key" {
			w.WriteHeader(http.StatusUnauthorized)
			fmt.Fprint(w, `{"error":{"message":"bad key"}}`)
			return
		}
		if r.URL.Path == "/v1/models" {
			f.mu.Lock()
			defer f.mu.Unlock()
			fmt.Fprint(w, f.list)
			return
		}
		if r.URL.Path == "/metrics" {
			f.mu.Lock()
			defer f.mu.Unlock()
			if f.metrics == "" {
				w.WriteHeader(http.StatusInternalServerError)
			}
			fmt.Fprint(w, f.metrics)
			return
		}
		body := f.record(r)
		if r.URL.Path == "/v1/load" {
			f.mu.Lock()
			hook := f.onLoad
			f.mu.Unlock()
			if hook != nil {
				hook()
			}
			fmt.Fprint(w, `{"status":"loaded"}`)
			return
		}
		timings := `{"prompt_n":12,"prompt_per_second":6000,"predicted_n":40,"predicted_per_second":200}`
		if f.timings != nil {
			timings = f.timings(body)
		}
		writeChatAnswer(w, body, timings)
	}))
	t.Cleanup(f.srv.Close)
	return f
}

func (f *fakeBasalt) setList(list string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.list = list
}

// basaltRig is a test server with Basalt on, as a container install with
// two Blackwell GPUs (0 and 1) and an older one (2).
type basaltRig struct {
	*Server
	eng  *radiancetest.FakeEngine
	fake *fakeBasalt
	// refuse is what Basalt's config check says; "" accepts the config.
	// checks counts the checks. Both are under eng.Mu.
	refuse string
	checks int
	// tags is the tag list of GHCR, or tagsErr why there is none, and
	// tagReads counts its reads. They are under eng.Mu too.
	tags     []string
	tagsErr  error
	tagReads int
}

func newBasaltRig(t *testing.T) *basaltRig {
	t.Helper()
	return setupBasalt(t, newTestServer(t))
}

func setupBasalt(t *testing.T, s *Server) *basaltRig {
	t.Helper()
	r := &basaltRig{Server: s, eng: radiancetest.NewFakeEngine(s.cfg.DataDir), fake: newFakeBasalt(t)}
	s.inContainerFn = func() bool { return true }
	s.bench = benchmark.NewStore(t.TempDir(), nil)
	s.cfg.BasaltEnabled = true
	gpus := []monitor.GPUInfo{
		{Index: 0, Arch: basaltArch, VRAMTotalMiB: 16303, VRAMUsedMiB: 15000},
		{Index: 1, Arch: basaltArch, VRAMTotalMiB: 16303, VRAMUsedMiB: 100},
		{Index: 2, Arch: "sm_89", VRAMTotalMiB: 16303, VRAMUsedMiB: 100},
	}
	s.testGPUReadings = func() []monitor.GPUInfo { return gpus }
	s.testHardware = &models.Hardware{}
	for _, g := range gpus {
		s.testHardware.GPUs = append(s.testHardware.GPUs, models.GPUSpec{Index: g.Index, VRAMTotalMiB: g.VRAMTotalMiB})
	}
	s.endpoints = endpoints.Load(s.cfg.DataDir)
	s.radiance = radiance.Load(s.cfg.DataDir)
	s.engine = r.eng
	s.radianceMgr = radiance.NewManager(r.eng)
	s.testBasalt.tags = func(_ context.Context, repo string) ([]string, error) {
		r.eng.Mu.Lock()
		defer r.eng.Mu.Unlock()
		r.tagReads++
		if repo != "tmac1973/basalt" {
			return nil, fmt.Errorf("asked for the tags of %s", repo)
		}
		if r.tagsErr != nil {
			return nil, r.tagsErr
		}
		return r.tags, nil
	}
	s.testBasalt.url, s.testBasalt.poll, s.testBasalt.keepOwner = r.fake.srv.URL, 10*time.Millisecond, true
	r.eng.Images = map[string]bool{"basalt:1": true}
	r.eng.OnStart = func(spec containerapi.CreateSpec) (bool, int, []string) {
		if spec.Labels[basalt.LabelCheck] == "" {
			return false, 0, nil
		}
		r.checks++
		if r.refuse != "" {
			return true, 1, []string{"{", fmt.Sprintf(`"ok": false, "errors": [{"path": "engine", "message": %q}]`, r.refuse), "}"}
		}
		return true, 0, []string{"{", `"ok": true, "errors": []`, "}"}
	}
	s.initBasalt(s.cfg.DataDir)
	t.Cleanup(s.basaltMgr.StopAll)
	for _, f := range []string{"q4.basalt", "gemma.basalt", "other.basalt"} {
		writeBasaltFile(t, s, f)
	}
	return r
}

func writeBasaltFile(t *testing.T, s *Server, name string) {
	t.Helper()
	dir := basalt.ModelsDir(s.cfg.ModelsPath())
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, name), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
}

const basaltMainJSON = `{"id":"main","gpu":0,"image":"basalt:1","api_key":"remote-key","models":[
	{"name":"qwen4","file":"q4.basalt","max_context":131072,"kv":"int8","vision":"dynamic"},
	{"name":"gemma","file":"gemma.basalt","extra_json":"{\"max_running\": 4}"}]}`

const basaltOtherJSON = `{"id":"two","gpu":0,"image":"basalt:1","api_key":"remote-key","models":[{"name":"other","file":"other.basalt"}]}`

// call sends a request to the API and wants the status code and, when it
// is not empty, the text in the answer.
func (r *basaltRig) call(t *testing.T, method, path, body string, code int, text string) string {
	t.Helper()
	rec := radianceAPI(r.Server, method, "/api/basalt/instances"+path, body)
	if rec.Code != code || !strings.Contains(rec.Body.String(), text) {
		t.Fatalf("%s %s: %d %s\nwant %d with %q", method, path, rec.Code, rec.Body, code, text)
	}
	return rec.Body.String()
}

func (r *basaltRig) wait(t *testing.T, id, state string) {
	t.Helper()
	testutil.EventuallyMsg(t, func() bool { return r.basaltStatus(id).State == state },
		func() string { return fmt.Sprintf("instance %s is %+v, want %s", id, r.basaltStatus(id), state) })
}

// run adds an instance and waits until it runs.
func (r *basaltRig) run(t *testing.T, id, body string) {
	t.Helper()
	r.call(t, "POST", "", body, http.StatusCreated, "")
	r.call(t, "POST", "/"+id+"/start", "", http.StatusAccepted, `"state":"starting"`)
	r.wait(t, id, process.StateRunning)
}

func (r *basaltRig) chat(model string) *httptest.ResponseRecorder {
	return proxyPost(r.Server, "/v1/chat/completions", `{"model":"`+model+`","messages":[{"role":"user","content":"hi"}]}`)
}

func TestBasaltRoutesAndHoldsItsGPU(t *testing.T) {
	r := newBasaltRig(t)
	if body := r.call(t, "POST", "", basaltMainJSON, http.StatusCreated, `"message":"Saved."`); strings.Contains(body, "remote-key") {
		t.Errorf("the answer to the add has the key: %s", body)
	}
	if r.checks != 1 {
		t.Errorf("%d config checks for one add", r.checks)
	}
	r.call(t, "POST", "/main/start", "", http.StatusAccepted, "")
	r.wait(t, "main", process.StateRunning)
	if body := r.call(t, "GET", "", "", http.StatusOK, `"state":"running"`); strings.Contains(body, "remote-key") {
		t.Errorf("the list has the key: %s", body)
	}
	spec, ok := r.eng.Spec(basalt.ContainerName("main"))
	if !ok || spec.NetworkMode != radiance.NetworkName || !slices.Equal(spec.CDIDevices, []string{"nvidia.com/gpu=0"}) {
		t.Errorf("container %+v", spec)
	}
	if r.eng.Called("connect "+radiance.NetworkName) == 0 {
		t.Error("toolchest did not join the container network")
	}

	// Each API goes to the instance with its own key, never the client's.
	paths := []string{"/v1/chat/completions", "/v1/completions", "/v1/responses", "/v1/messages"}
	for _, path := range paths {
		req := httptest.NewRequest("POST", path, strings.NewReader(`{"model":"qwen4","input":"hi","messages":[]}`))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Authorization", "Bearer client-key")
		req.Header.Set("X-Api-Key", "client-key")
		rec := httptest.NewRecorder()
		r.newProxyHandler().ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Errorf("%s: %d %s", path, rec.Code, rec.Body)
		}
	}
	got := r.fake.requests()
	if len(got) != len(paths) {
		t.Fatalf("Basalt got %+v", got)
	}
	for i, q := range got {
		if q.Path != paths[i] || q.Auth != "Bearer remote-key" || q.XAPIKey != "" || q.Body["model"] != "qwen4" {
			t.Errorf("Basalt got %+v for %s", q, paths[i])
		}
	}
	// The speeds of both chat APIs are recorded, the other two paths' not.
	testutil.Eventually(t, func() bool { return len(r.bench.Timings("qwen4")) == 2 }, "the speeds of two chats")
	waitForTiming(t, r.Server, "qwen4")
	if got := r.engineLabel("basalt:main"); got != "Basalt · main" {
		t.Errorf("label = %q", got)
	}

	// GPU 0 is held whole, GPU 1 is free.
	if got := strings.Join(r.gpuOccupants(0, "", "", "", false), ", "); got != "main (Basalt)" {
		t.Errorf("occupants of GPU 0: %q", got)
	}
	if got := r.gpuOccupants(1, "", "", "", false); len(got) != 0 {
		t.Errorf("occupants of GPU 1: %v", got)
	}
	if v := r.genVRAMByGPU("")[0]; v == nil || v.Reserved != 16303 || v.Using != 15000 {
		t.Errorf("reservation on GPU 0: %+v", v)
	}
	if note := r.recommendEnginesNote(); !strings.Contains(note, "Basalt main on GPU 0") {
		t.Errorf("recommendations note = %q", note)
	}
	allocs := r.gpuMapAllocations(3, nil)
	if len(allocs) != 1 || allocs[0].ModelName != "main (Basalt, whole GPU)" || !slices.Equal(allocs[0].GPUs, []int{0}) {
		t.Fatalf("GPU map %+v", allocs)
	}
	running := map[string]bool{}
	markWholeGPURunning(allocs, running)
	if m := buildSidebarMap(r.gpuReadings(), allocs, nil, running); len(m.GPUs[0].Segments) != 1 || !strings.Contains(m.GPUs[0].Segments[0].Title, "Basalt instance, running") {
		t.Errorf("sidebar map %+v", m.GPUs)
	}
	hw := r.hardware()
	if err := r.reservationFitError(hw, map[int]int{0: 1024}, false); err == nil || !strings.Contains(err.Error(), "main (Basalt, whole GPU)") {
		t.Errorf("LLM on GPU 0: %v", err)
	}
	if err := r.reservationFitError(hw, map[int]int{1: 1024}, false); err != nil {
		t.Errorf("LLM on GPU 1: %v", err)
	}
	r.cfg.GenerationEnabled = true
	r.gen = generation.Load(r.cfg.DataDir)
	flux := generation.Instance{ID: "main", Name: "flux", GPU: 0}
	if err := r.genFitCheck(flux, 1024); err == nil {
		t.Error("a generation instance fits on the Basalt GPU")
	}

	r.call(t, "POST", "", basaltOtherJSON, http.StatusCreated, "")
	r.call(t, "POST", "/two/start", "", http.StatusConflict, "GPU 0 holds main (Basalt)")
	r.call(t, "DELETE", "/main", "", http.StatusConflict, "stop it first")

	// After a stop all of it is free again, and requests get a 503.
	r.call(t, "POST", "/main/stop", "", http.StatusOK, `"state":"stopped"`)
	if got := r.gpuOccupants(0, "", "", "", false); len(got) != 0 {
		t.Errorf("occupants after the stop: %v", got)
	}
	if err := r.reservationFitError(r.hardware(), map[int]int{0: 1024}, false); err != nil {
		t.Errorf("LLM on GPU 0 after the stop: %v", err)
	}
	if err := r.genFitCheck(flux, 1024); err != nil {
		t.Errorf("generation instance on GPU 0 after the stop: %v", err)
	}
	if rec := r.chat("qwen4"); rec.Code != http.StatusServiceUnavailable || !strings.Contains(rec.Body.String(), "Basalt instance main is not running") {
		t.Errorf("stopped: %d %s", rec.Code, rec.Body)
	}
	if n := r.eng.Containers(); n != 0 {
		t.Errorf("%d containers left", n)
	}
	dir := basalt.Dir(r.cfg.DataDir, "main")
	if _, err := os.Stat(dir); err != nil {
		t.Fatal(err)
	}
	r.call(t, "DELETE", "/main", "", http.StatusNoContent, "")
	if _, err := os.Stat(dir); !os.IsNotExist(err) {
		t.Errorf("main's folder after the delete: %v", err)
	}
	r.call(t, "GET", "/main/logs", "", http.StatusNotFound, "")
}

// Whatever holds the GPU refuses a start, and is named. The other engines
// refuse Basalt's GPU in the same way.
func TestBasaltStartConflicts(t *testing.T) {
	s, f, _ := startFakeRouter(t)
	r := setupBasalt(t, s)
	r.call(t, "POST", "", basaltMainJSON, http.StatusCreated, "")
	refused := func(who string) {
		t.Helper()
		r.call(t, "POST", "/main/start", "", http.StatusConflict, "GPU 0 holds "+who+".")
		r.call(t, "POST", "/main/lock", "", http.StatusConflict, "GPU 0 holds "+who+".")
	}

	enableForks(t, s)
	if err := s.forks.AddInstance(forks.Instance{ID: "qwen-next", ForkID: "avalon", SetID: "iq3ks", GPU: 0, Port: 8090, Locked: true}); err != nil {
		t.Fatal(err)
	}
	refused("qwen-next (fork)")
	if err := s.forks.DeleteInstance("qwen-next"); err != nil {
		t.Fatal(err)
	}

	s.cfg.RadianceEnabled = true
	if _, err := s.radiance.Add(radiance.Instance{ID: "rad", GPUs: []int{0}, Image: "radiance:1", Locked: true,
		Models: []radiance.ModelEntry{{Name: "inkling", File: "o--r/inkling.rad", TP: 1}}}); err != nil {
		t.Fatal(err)
	}
	refused("rad (Radiance)")
	if err := s.radiance.Delete("rad"); err != nil {
		t.Fatal(err)
	}

	s.cfg.GenerationEnabled = true
	s.gen = generation.Load(s.cfg.DataDir)
	if err := s.gen.AddModelSet(generation.ModelSet{ID: "ming-image", Name: "Ming-Image", Kind: generation.KindSD, Complete: true}); err != nil {
		t.Fatal(err)
	}
	addInstance(t, s, generation.Instance{ID: "ming", ModelSetID: "ming-image", GPU: 0, Port: 8091, Enabled: true, ReservedMiB: 4096})
	refused("ming (generation, stopped, but its memory stays reserved: disable it, or turn on eviction in Settings)")
	s.cfg.GenerationEnabled = false

	// A model that a request uses refuses the start; an idle one is
	// unloaded for it.
	chat := addRoomModel(t, s, "chat", 4)
	if err := s.registry.SetConfig(chat.ID, &models.ModelConfig{Enabled: true, TensorSplit: "1,0,0", SplitMode: "layer"}); err != nil {
		t.Fatal(err)
	}
	loaded(t, s, f, "chat")
	end, err := s.llmUse.begin(context.Background(), "chat")
	if err != nil {
		t.Fatal(err)
	}
	refused("chat (router)")
	end()
	r.call(t, "POST", "/main/start", "", http.StatusAccepted, "")
	if u := f.unloadCalls(); !slices.Equal(u, []string{s.registry.RouterName("chat")}) {
		t.Errorf("unloads = %v", u)
	}
	r.wait(t, "main", process.StateRunning)

	if err := s.checkRadianceGPUs(radiance.Instance{ID: "main", GPUs: []int{0}}, false); err == nil || !strings.Contains(err.Error(), "main (Basalt)") {
		t.Errorf("Radiance beside Basalt: %v", err)
	}
}

// With idle stop the instance stops after its idle time, and a request
// starts it again and is answered. A lock keeps it running.
func TestBasaltIdleStopWakeAndLock(t *testing.T) {
	r := newBasaltRig(t)
	clock := newTestClock()
	r.wholeUse.now = clock.now
	r.run(t, "main", strings.Replace(basaltMainJSON, `"gpu":0,`, `"gpu":0,"idle_stop_min":5,`, 1))
	r.idleStopOnce() // starts the run's idle clock

	r.call(t, "POST", "/main/lock", "", http.StatusOK, `"locked":true`)
	clock.add(6 * time.Minute)
	r.idleStopOnce()
	if st := r.basaltStatus("main").State; st != process.StateRunning {
		t.Fatalf("a locked instance is %s after its idle time", st)
	}
	r.call(t, "POST", "/main/unlock", "", http.StatusOK, "")
	r.idleStopOnce()
	if st := r.basaltStatus("main").State; st != process.StateStopped {
		t.Fatalf("after 6 idle minutes the instance is %s", st)
	}
	if got := r.gpuOccupants(0, "", "", "", false); len(got) != 0 {
		t.Errorf("GPU 0 still held: %v", got)
	}

	r.testWakeHold = 10 * time.Second
	if rec := r.chat("gemma"); rec.Code != http.StatusOK {
		t.Fatalf("wake: %d %s", rec.Code, rec.Body)
	}
	if st := r.basaltStatus("main").State; st != process.StateRunning {
		t.Errorf("after the wake the instance is %s", st)
	}

	// Another job may take the GPU of an instance that has been idle a
	// little, since a request wakes it again.
	r.idleStopOnce()
	clock.add(3 * time.Minute)
	if !r.contentionStoppableOn(0) {
		t.Error("an idle Basalt instance does not make room")
	}

	// One that the user stopped stays stopped, but keeps its lock's hold.
	r.call(t, "POST", "/main/stop", "", http.StatusOK, "")
	if rec := r.chat("gemma"); rec.Code != http.StatusServiceUnavailable || !strings.Contains(rec.Body.String(), "not running") {
		t.Errorf("a request to a stopped instance: %d %s", rec.Code, rec.Body)
	}
	r.call(t, "POST", "/main/lock", "", http.StatusOK, "")
	if got := strings.Join(r.gpuOccupants(0, "", "", "", false), ", "); got != "main (Basalt)" {
		t.Errorf("a locked, stopped instance: GPU 0 has %q", got)
	}
	r.cfg.BasaltEnabled = false
	if got := r.gpuOccupants(0, "", "", "", false); len(got) != 0 {
		t.Errorf("a lock holds the GPU while Basalt is off: %v", got)
	}
}

// v1Models is the /v1/models list by model name.
func (r *basaltRig) v1Models(t *testing.T) map[string]map[string]any {
	t.Helper()
	rec := httptest.NewRecorder()
	r.handleV1Models(rec, httptest.NewRequest("GET", "/v1/models", nil))
	var list struct {
		Data []struct {
			ID      string         `json:"id"`
			OwnedBy string         `json:"owned_by"`
			Meta    map[string]any `json:"meta"`
		} `json:"data"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &list); err != nil {
		t.Fatal(err)
	}
	out := map[string]map[string]any{}
	for _, m := range list.Data {
		if m.OwnedBy != "basalt:main" {
			t.Errorf("%s is owned by %s", m.ID, m.OwnedBy)
		}
		out[m.ID] = m.Meta
	}
	return out
}

func TestBasaltModelLists(t *testing.T) {
	r := newBasaltRig(t)
	if len(r.v1Models(t)) != 0 {
		t.Fatal("models before any instance")
	}
	expect := func(when, model, state string, context float64) map[string]any {
		t.Helper()
		m := r.v1Models(t)[model]
		if m == nil || m["state"] != state || m["context_size"] != context {
			t.Errorf("%s: %s = %v, want %s with a context of %v", when, model, m, state, context)
		}
		return m
	}

	// An instance that never ran, and that a request starts: what its
	// settings say.
	r.call(t, "POST", "", strings.Replace(basaltMainJSON, `"gpu":0,`, `"gpu":0,"idle_stop_min":5,`, 1), http.StatusCreated, "")
	first := expect("before the first start", "qwen4", "unloaded", 131072)
	if fmt.Sprint(first["capabilities"]) != "[chat vision]" {
		t.Errorf("before the first start: %v", first)
	}

	// Right after its start Basalt lists the names only.
	r.fake.setList(basaltListedAtStart)
	r.call(t, "POST", "/main/start", "", http.StatusAccepted, "")
	expect("while it starts", "qwen4", "loading", 131072)
	r.wait(t, "main", process.StateRunning)
	expect("right after the start", "qwen4", "loading", 131072)

	r.fake.setList(basaltListed)
	r.endpointProber.Forget("basalt:main")
	q := expect("running", "qwen4", "loaded", 98304)
	if q["basalt"] != "main" || fmt.Sprint(q["gpus"]) != "[0]" || q["endpoint"] != nil || q["kind"] != "text" ||
		q["parallel"] != 1.0 || q["context_shared"] != false || fmt.Sprint(q["capabilities"]) != "[chat vision]" ||
		fmt.Sprint(q["reasoning_effort_levels"]) != "[none low high]" {
		t.Errorf("qwen4 = %v", q)
	}
	g := expect("running", "gemma", "unloaded", 32768)
	if g["parallel"] != 4.0 || fmt.Sprint(g["capabilities"]) != "[chat]" {
		t.Errorf("gemma = %v", g)
	}

	// Stopped for being idle: the same details, unloaded.
	if err := r.basaltMgr.Stop("main"); err != nil {
		t.Fatal(err)
	}
	q = expect("idle-stopped", "qwen4", "unloaded", 98304)
	if fmt.Sprint(q["capabilities"]) != "[chat vision]" || fmt.Sprint(q["reasoning_effort_levels"]) != "[none low high]" {
		t.Errorf("idle-stopped qwen4 = %v", q)
	}
	rec := httptest.NewRecorder()
	r.handleV1Model(rec, withChiParam(httptest.NewRequest("GET", "/v1/models/qwen4", nil), "model", "qwen4"))
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"basalt":"main"`) {
		t.Errorf("/v1/models/qwen4: %d %s", rec.Code, rec.Body)
	}
	// A request starts it, so the Server page lists its models too.
	if groups := r.otherModelGroups(context.Background()); len(groups) != 1 || len(groups[0].Rows) != 2 {
		t.Errorf("groups while idle-stopped = %+v", groups)
	}

	// Stopped by the user: not listed.
	r.call(t, "POST", "/main/stop", "", http.StatusOK, "")
	if list := r.v1Models(t); len(list) != 0 {
		t.Errorf("stopped by the user: %v", list)
	}
}

// A model name belongs to one thing, in both directions.
func TestBasaltNames(t *testing.T) {
	r := newBasaltRig(t)
	r.registry.Add(&models.Model{ID: "local", ModelID: "o/local-GGUF", Filename: "local.gguf", FilePath: "/m/local.gguf"})
	if _, err := r.endpoints.Put(endpoints.Endpoint{ID: "ext", BaseURL: "http://x", Models: []string{"gemma"}}, false); err != nil {
		t.Fatal(err)
	}
	if _, err := r.radiance.Add(radiance.Instance{ID: "rad", GPUs: []int{1}, Image: "radiance:1",
		Models: []radiance.ModelEntry{{Name: "qwen4", File: "o--r/q.rad", TP: 1}}}); err != nil {
		t.Fatal(err)
	}
	r.call(t, "POST", "", basaltMainJSON, http.StatusConflict, "a model of the Radiance instance rad")
	if err := r.radiance.Delete("rad"); err != nil {
		t.Fatal(err)
	}
	r.call(t, "POST", "", basaltMainJSON, http.StatusConflict, "routed to the endpoint ext")
	r.endpoints.Delete("ext")
	r.call(t, "POST", "", strings.Replace(basaltMainJSON, `"gemma"`, `"local"`, 1), http.StatusConflict, "the downloaded model")
	r.call(t, "POST", "", basaltMainJSON, http.StatusCreated, "")

	r.call(t, "POST", "", strings.Replace(basaltOtherJSON, `"other"`, `"gemma"`, 1), http.StatusConflict, "a model of the Basalt instance main")
	for _, self := range []string{"", "endpoint", "radiance:main", "basalt:two"} {
		if what := r.modelNameOwner("gemma", self); what != "a model of the Basalt instance main" {
			t.Errorf("owner of gemma for %q = %q", self, what)
		}
	}
	if what := r.modelNameOwner("gemma", "basalt:main"); what != "" {
		t.Errorf("owner of gemma for main itself = %q", what)
	}
}

func TestBasaltStartRefusals(t *testing.T) {
	r := newBasaltRig(t)
	r.call(t, "POST", "", basaltMainJSON, http.StatusCreated, "")
	r.call(t, "POST", "/none/start", "", http.StatusNotFound, "not found")
	r.call(t, "POST", "/main/fly", "", http.StatusNotFound, "unknown action")
	r.call(t, "POST", "", strings.Replace(basaltOtherJSON, `"gpu":0`, `"gpu":2`, 1), http.StatusBadRequest, "GPU 2 is not an NVIDIA Blackwell GPU")
	r.call(t, "POST", "", strings.Replace(basaltOtherJSON, `"gpu":0`, `"gpu":7`, 1), http.StatusBadRequest, "GPU 7 does not exist")

	// A file that went away, and one that is still downloading.
	file := filepath.Join(basalt.ModelsDir(r.cfg.ModelsPath()), "gemma.basalt")
	if err := os.Rename(file, file+".part"); err != nil {
		t.Fatal(err)
	}
	r.call(t, "POST", "/main/start", "", http.StatusConflict, "gemma.basalt is not downloaded in full")
	os.Remove(file + ".part")
	r.call(t, "POST", "/main/start", "", http.StatusConflict, "gemma.basalt is missing")
	writeBasaltFile(t, r.Server, "gemma.basalt")

	r.eng.SelfInfo.NetworkMode = "host"
	r.call(t, "POST", "/main/start", "", http.StatusConflict, "Basalt instances need the llama-toolchest container on a bridge network")
	r.eng.SelfInfo.NetworkMode = ""
	r.engine = nil
	r.call(t, "POST", "/main/start", "", http.StatusConflict, "Basalt runs in a container")
	r.engine = r.eng

	r.cfg.BasaltEnabled = false
	for _, q := range [][2]string{{"GET", ""}, {"POST", ""}, {"PUT", "/main"}, {"DELETE", "/main"}, {"POST", "/main/start"}, {"GET", "/main/logs"}} {
		r.call(t, q[0], q[1], basaltMainJSON, http.StatusConflict, "Basalt is switched off")
	}
	if _, ok := r.routeTarget("qwen4"); ok {
		t.Error("routed while switched off")
	}
	if n := r.eng.Containers(); n != 0 {
		t.Errorf("%d containers after refused starts", n)
	}
}

// A container that ends during its start shows the end of its log.
func TestBasaltFailedStart(t *testing.T) {
	r := newBasaltRig(t)
	r.testBasalt.url = "http://127.0.0.1:1" // never healthy
	r.call(t, "POST", "", basaltMainJSON, http.StatusCreated, "")
	r.call(t, "POST", "/main/start", "", http.StatusAccepted, "")
	name := basalt.ContainerName("main")
	testutil.Eventually(t, func() bool {
		info, err := r.eng.Inspect(context.Background(), name)
		return err == nil && info.Running
	}, "main's container does not run")
	r.eng.Emit(name, "engine: no kernel image is available")
	r.eng.ExitCtr(name, 3)
	r.wait(t, "main", process.StateFailed)
	body := r.call(t, "GET", "", "", http.StatusOK, "exit status 3")
	if !strings.Contains(body, `"last_log":[`) || !strings.Contains(body, "no kernel image is available") {
		t.Errorf("a failed instance: %s", body)
	}
	if got := r.gpuOccupants(0, "", "", "", false); len(got) != 0 {
		t.Errorf("a failed instance holds its GPU: %v", got)
	}
}

// The server log says why an instance ended, but not when the user stopped
// it.
func TestBasaltExitIsLogged(t *testing.T) {
	log := captureSlog(t)
	r := newBasaltRig(t)
	const ended = `level=WARN msg="a Basalt instance ended" instance=main error=`
	expect := func(when, reason string) {
		t.Helper()
		testutil.EventuallyMsg(t, func() bool { return strings.Contains(log.String(), ended+reason) },
			func() string { return when + ": the server log has no " + reason + ":\n" + log.String() })
		if n := strings.Count(log.String(), ended); n != 1 {
			t.Errorf("%s: %d lines", when, n)
		}
		testutil.Eventually(t, func() bool { return !r.basaltActive("main") }, "main is still active after %s", when)
		log.Reset()
	}
	name := basalt.ContainerName("main")

	r.run(t, "main", basaltMainJSON)
	r.call(t, "POST", "/main/stop", "", http.StatusOK, "")
	if strings.Contains(log.String(), ended) {
		t.Errorf("a stop by the user is in the server log:\n%s", log.String())
	}

	start := func() { r.call(t, "POST", "/main/start", "", http.StatusAccepted, "") }
	start()
	r.wait(t, "main", process.StateRunning)
	r.eng.ExitCtr(name, 3)
	expect("a crash", `"exit status 3"`)

	start()
	r.wait(t, "main", process.StateRunning)
	r.eng.ExitCtr(name, 0)
	expect("an end without an error", `"it stopped by itself, with exit status 0"`)

	r.eng.Mu.Lock()
	r.eng.Images["basalt:1"], r.eng.PullErr = false, errors.New("manifest unknown")
	r.eng.Mu.Unlock()
	start()
	expect("a failed pull", `"pull image basalt:1: manifest unknown"`)
	r.eng.Mu.Lock()
	r.eng.Images["basalt:1"], r.eng.PullErr = true, nil
	r.eng.Mu.Unlock()

	// The container is stopped then; the reason is not its exit status.
	other := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { fmt.Fprint(w, "<html>") }))
	t.Cleanup(other.Close)
	r.testBasalt.url = other.URL
	start()
	expect("a failed health check", `"the /health answer is not JSON`)
}

// Containers that an earlier run left are removed, with Basalt on or off,
// and nothing else is. The auto-start instances then start.
func TestBasaltLeftoversAndAutoStart(t *testing.T) {
	r := newBasaltRig(t)
	r.call(t, "POST", "", strings.Replace(basaltMainJSON, `"gpu":0,`, `"gpu":0,"auto_start":true,`, 1), http.StatusCreated, "")
	r.call(t, "POST", "", strings.Replace(basaltOtherJSON, `"gpu":0`, `"gpu":1`, 1), http.StatusCreated, "")
	ctx := context.Background()
	for _, on := range []bool{false, true} {
		for name, labels := range map[string]map[string]string{
			basalt.ContainerName("main"): {basalt.LabelInstance: "main"},
			"a-check":                    {basalt.LabelCheck: "main"},
			"not-ours":                   {"other": "x"},
		} {
			if _, err := r.eng.Create(ctx, containerapi.CreateSpec{Name: name, Labels: labels}); err != nil {
				t.Fatal(err)
			}
		}
		r.cfg.BasaltEnabled = on
		r.initBasalt(r.cfg.DataDir)
		if _, ok := r.eng.Spec("not-ours"); !ok || r.eng.Containers() != 1 {
			t.Errorf("switch %v: %d containers left", on, r.eng.Containers())
		}
		r.eng.Remove(ctx, "not-ours", true)
	}
	t.Cleanup(r.basaltMgr.StopAll)

	r.startBasalt(false)
	r.wait(t, "main", process.StateRunning)
	if r.basaltActive("two") {
		t.Error("an instance without auto-start was started")
	}
}

func TestBasaltSwitch(t *testing.T) {
	r := newBasaltRig(t)
	r.run(t, "main", strings.Replace(basaltMainJSON, `"gpu":0,`, `"gpu":0,"auto_start":true,`, 1))
	set := func(on bool) {
		t.Helper()
		r.cfgMu.Lock()
		was := r.cfg.BasaltEnabled
		r.cfg.BasaltEnabled = on
		r.cfgMu.Unlock()
		r.basaltSwitched(was, on)
	}
	set(false)
	testutil.Eventually(t, func() bool { return r.eng.Containers() == 0 }, "containers left after switching off")
	set(true)
	r.wait(t, "main", process.StateRunning)
	// Two quick changes end as the last one says, in any order.
	set(false)
	set(true)
	time.Sleep(50 * time.Millisecond)
	r.wait(t, "main", process.StateRunning)
}

// The load action asks Basalt to load a model, and counts as a request in
// flight meanwhile.
func TestBasaltLoadAction(t *testing.T) {
	r := newBasaltRig(t)
	r.call(t, "POST", "", basaltMainJSON, http.StatusCreated, "")
	r.call(t, "POST", "/main/load?model=gemma", "", http.StatusConflict, "is not running")
	r.call(t, "POST", "/main/start", "", http.StatusAccepted, "")
	r.wait(t, "main", process.StateRunning)
	r.call(t, "POST", "/main/load?model=nope", "", http.StatusConflict, `has no model`)

	busy := make(chan bool, 1)
	r.fake.mu.Lock()
	r.fake.onLoad = func() { busy <- r.wholeUse.busy("basalt:main") }
	r.fake.mu.Unlock()
	r.call(t, "POST", "/main/load?model=gemma", "", http.StatusAccepted, "")
	if !<-busy {
		t.Error("the load does not count as a request in flight")
	}
	testutil.Eventually(t, func() bool { return !r.wholeUse.busy("basalt:main") }, "the load never ended")
	got := r.fake.requests()
	if len(got) != 1 || got[0].Path != "/v1/load" || got[0].Auth != "Bearer remote-key" || got[0].Body["model"] != "gemma" {
		t.Errorf("Basalt got %+v", got)
	}
}

// givenPorts are the ports that freePorts has given out.
var givenPorts sync.Map

// freePorts returns the first of n ports in a row that nothing uses. They
// are below the ports that a system gives to a program that asks for any
// free one, such as the test servers of the tests that run at the same
// time. So they stay free until the test takes them. No port is given
// twice, because tests that run in parallel ask before they take theirs.
func freePorts(t *testing.T, n int) int {
	t.Helper()
	free := func(port int) bool {
		l, err := net.Listen("tcp", fmt.Sprintf("127.0.0.1:%d", port))
		if err != nil {
			return false
		}
		l.Close()
		_, given := givenPorts.LoadOrStore(port, true)
		return !given
	}
	for range 100 {
		start, ok := 20000+rand.IntN(10000), true
		for port := start; ok && port < start+n; port++ {
			ok = free(port)
		}
		if ok {
			return start
		}
	}
	t.Fatalf("found no %d free ports in a row", n)
	return 0
}

// On a host install each instance has a port of the generation range,
// which its container publishes. A start refuses a port that is in use.
func TestBasaltHostInstall(t *testing.T) {
	r := newBasaltRig(t)
	r.inContainerFn = func() bool { return false }
	r.eng.SelfOK = false
	start := freePorts(t, 3)
	r.cfg.GenPortStart, r.cfg.GenPortCount = start, 3

	port := func(n int) string { return fmt.Sprintf(`"port":%d`, n) }
	r.call(t, "POST", "", basaltMainJSON, http.StatusCreated, port(start))
	r.call(t, "POST", "", strings.Replace(basaltOtherJSON, `"gpu":0`, `"gpu":1`, 1), http.StatusCreated, port(start+1))
	r.call(t, "PUT", "/main", basaltMainJSON, http.StatusOK, port(start)) // keeps it
	withPort := func(n int) string { return strings.Replace(basaltMainJSON, `"gpu":0`, `"gpu":0,`+port(n), 1) }
	r.call(t, "PUT", "/main", withPort(start+1), http.StatusConflict, "two (Basalt)")
	r.call(t, "PUT", "/main", withPort(start+9), http.StatusConflict, "outside the generation port range")
	if who := r.instancePorts("", "", "", "main"); len(who) != 1 || who[start+1] != "two (Basalt)" {
		t.Errorf("ports in use = %v", who)
	}

	r.call(t, "POST", "/main/start", "", http.StatusAccepted, "")
	r.wait(t, "main", process.StateRunning)
	spec, _ := r.eng.Spec(basalt.ContainerName("main"))
	if len(spec.Ports) != 1 || spec.Ports[0].HostPort != start || spec.Ports[0].HostIP != "127.0.0.1" || spec.NetworkMode != "" {
		t.Errorf("container %+v", spec)
	}
	r.call(t, "POST", "/main/stop", "", http.StatusOK, "")

	l, err := net.Listen("tcp", fmt.Sprintf("127.0.0.1:%d", start))
	if err != nil {
		t.Fatal(err)
	}
	r.call(t, "POST", "/main/start", "", http.StatusConflict, fmt.Sprintf("Port %d is already used by another program", start))
	l.Close()

	// Two instances with one port, as only an edited store file has.
	inst, _ := r.basalt.Instance("two")
	inst.Port = start
	if _, err := r.basalt.Update(inst); err != nil {
		t.Fatal(err)
	}
	r.call(t, "POST", "/main/start", "", http.StatusConflict, fmt.Sprintf("Port %d is already used by two (Basalt)", start))
	// One added on a container install has no port, and gets one.
	inst.Port = 0
	if _, err := r.basalt.Update(inst); err != nil {
		t.Fatal(err)
	}
	r.call(t, "POST", "/two/start", "", http.StatusAccepted, port(start+1))
}

// An engine that cannot give a container the GPU is refused before
// anything is pulled or saved, and the tab says why.
func TestBasaltRefusesOldEngine(t *testing.T) {
	r := newBasaltRig(t)
	r.call(t, "POST", "", basaltMainJSON, http.StatusCreated, "")
	r.eng.VersionInfo = containerapi.Version{Engine: "podman", Version: "4.9.3"}
	const reason = "Podman 4.9.3 cannot give an NVIDIA GPU"
	r.call(t, "POST", "/main/start", "", http.StatusConflict, reason)
	r.call(t, "POST", "", basaltOtherJSON, http.StatusConflict, reason)
	r.page(t, "GET", "", nil, http.StatusOK, reason)
	if _, ok := r.eng.Spec(basalt.ContainerName("main")); ok {
		t.Error("a container was created")
	}
}

// A start goes on when its client goes away: Docker can drop the client's
// connection when toolchest's container joins the network.
func TestBasaltStartOutlivesItsClient(t *testing.T) {
	r := newBasaltRig(t)
	r.call(t, "POST", "", basaltMainJSON, http.StatusCreated, "")
	gone, leave := context.WithCancel(context.Background())
	r.eng.OnCall = func(ctx context.Context, call string) error {
		if strings.HasPrefix(call, "connect ") {
			leave()
		}
		return ctx.Err()
	}
	req := httptest.NewRequestWithContext(gone, "POST", "/api/basalt/instances/main/start", nil)
	rec := httptest.NewRecorder()
	r.buildRouter().ServeHTTP(rec, req)
	if gone.Err() == nil || rec.Code != http.StatusAccepted {
		t.Errorf("start: %d %s", rec.Code, rec.Body)
	}
	r.wait(t, "main", process.StateRunning)
}
