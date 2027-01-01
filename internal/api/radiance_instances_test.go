package api

import (
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/tmac1973/llama-toolchest/internal/benchmark"
	"github.com/tmac1973/llama-toolchest/internal/containerapi"
	"github.com/tmac1973/llama-toolchest/internal/endpoints"
	"github.com/tmac1973/llama-toolchest/internal/generation"
	"github.com/tmac1973/llama-toolchest/internal/models"
	"github.com/tmac1973/llama-toolchest/internal/monitor"
	"github.com/tmac1973/llama-toolchest/internal/process"
	"github.com/tmac1973/llama-toolchest/internal/radconvert"
	"github.com/tmac1973/llama-toolchest/internal/radiance"
	"github.com/tmac1973/llama-toolchest/internal/radiance/radiancetest"
	"github.com/tmac1973/llama-toolchest/internal/testutil"
)

// radianceServer is a test server with Radiance on, two R9700s, a fake
// engine, and every instance answering at a fake Radiance (the endpoint
// fake: models "inkling" and "minicpm", key "remote-key").
func radianceServer(t *testing.T) (*Server, *radiancetest.FakeEngine, *fakeEndpoint) {
	t.Helper()
	s := newTestServer(t)
	eng, fake := setupRadiance(t, s)
	return s, eng, fake
}

// setupRadiance turns Radiance on in s, with radianceServer's GPUs,
// engine and fake Radiance.
func setupRadiance(t *testing.T, s *Server) (*radiancetest.FakeEngine, *fakeEndpoint) {
	t.Helper()
	// A container install, as the fake engine's SelfOK says; host
	// install tests set inContainerFn and SelfOK themselves.
	s.inContainerFn = func() bool { return true }
	s.bench = benchmark.NewStore(t.TempDir(), nil)
	s.cfg.RadianceEnabled = true
	gpus := []monitor.GPUInfo{
		{Index: 0, Arch: "gfx1201", UniqueID: "00000000000000aa", VRAMTotalMiB: 32624, VRAMUsedMiB: 31000},
		{Index: 1, Arch: "gfx1201", UniqueID: "00000000000000bb", VRAMTotalMiB: 32624, VRAMUsedMiB: 100},
	}
	s.testGPUReadings = func() []monitor.GPUInfo { return gpus }
	s.testHardware = &models.Hardware{GPUs: []models.GPUSpec{{Index: 0, VRAMTotalMiB: 32624}, {Index: 1, VRAMTotalMiB: 32624}}}
	s.radiance = radiance.Load(s.cfg.DataDir)
	s.endpoints = endpoints.Load(s.cfg.DataDir)
	eng := radiancetest.NewFakeEngine(s.cfg.DataDir)
	s.engine = eng
	fake := newFakeEndpoint(t)
	s.radianceMgr = radiance.NewManager(eng)
	s.radianceMgr.SetFitHook(s.radianceFitFromLog)
	s.radianceMgr.SetTestHooks(fake.srv.URL, 10*time.Millisecond)
	return eng, fake
}

const radianceMainJSON = `{"id":"main","gpus":[0],"image":"radiance:1","api_key":"remote-key",
	"models":[{"name":"inkling","file":"o--r/inkling.rad","tp":1},{"name":"minicpm","file":"o--r/minicpm.rad","tp":1}]}`

func radianceAPI(s *Server, method, path, body string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	rec := httptest.NewRecorder()
	s.buildRouter().ServeHTTP(rec, req)
	return rec
}

func waitRadianceState(t *testing.T, s *Server, id, want string) {
	t.Helper()
	testutil.EventuallyMsg(t, func() bool { return s.radianceStatus(id).State == want },
		func() string { return fmt.Sprintf("instance %s is %+v, want %s", id, s.radianceStatus(id), want) })
}

// waitRadianceContainer waits until a background start has its container.
// The start writes the instance's files to the data folder, and the
// container ID is set after the last of them: a test that ends earlier
// races the folder's removal. It works for an instance the fake Radiance
// refuses (another API key), which stays "starting".
func waitRadianceContainer(t *testing.T, s *Server, id string) {
	t.Helper()
	testutil.EventuallyMsg(t, func() bool { return s.radianceStatus(id).ContainerID != "" },
		func() string { return fmt.Sprintf("instance %s has no container: %+v", id, s.radianceStatus(id)) })
}

// addAndStartRadiance adds "main" on GPU 0 through the API and waits
// until it runs.
func addAndStartRadiance(t *testing.T, s *Server) {
	t.Helper()
	if rec := radianceAPI(s, "POST", "/api/radiance/instances", radianceMainJSON); rec.Code != http.StatusCreated {
		t.Fatalf("add: %d %s", rec.Code, rec.Body)
	}
	if rec := radianceAPI(s, "POST", "/api/radiance/instances/main/start", ""); rec.Code != http.StatusAccepted {
		t.Fatalf("start: %d %s", rec.Code, rec.Body)
	}
	waitRadianceState(t, s, "main", process.StateRunning)
}

func TestRadianceInstanceRoutesAndHoldsItsGPU(t *testing.T) {
	s, eng, fake := radianceServer(t)
	addAndStartRadiance(t, s)

	// The list never shows the key.
	rec := radianceAPI(s, "GET", "/api/radiance/instances", "")
	if rec.Code != http.StatusOK || strings.Contains(rec.Body.String(), "remote-key") || !strings.Contains(rec.Body.String(), `"state":"running"`) {
		t.Errorf("list: %d %s", rec.Code, rec.Body)
	}
	if spec, ok := eng.Spec(radiance.ContainerName("main")); !ok || !strings.Contains(strings.Join(spec.Env, " "), "ROCR_VISIBLE_DEVICES=GPU-00000000000000aa") {
		t.Errorf("container spec %+v", spec)
	}

	// A chat request goes to the instance with its own key, and its
	// timings reach Live Performance.
	rec = proxyPost(s, "/v1/chat/completions", `{"model":"inkling","messages":[{"role":"user","content":"hi"}]}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("chat: %d %s", rec.Code, rec.Body)
	}
	var chat []upstreamRequest
	for _, r := range fake.requests() {
		if r.Path == "/v1/chat/completions" {
			chat = append(chat, r)
		}
	}
	if len(chat) != 1 || chat[0].Auth != "Bearer remote-key" {
		t.Errorf("Radiance got %+v", chat)
	}
	waitForTiming(t, s, "inkling")

	// GPU 0 is held whole: forks see it busy, an LLM or a generation
	// instance planned there is refused, GPU 1 stays free.
	if got := strings.Join(s.gpuOccupants(0, "", "", "", false), ", "); got != "main (Radiance)" {
		t.Errorf("occupants of GPU 0: %q", got)
	}
	if got := s.gpuOccupants(1, "", "", "", false); len(got) != 0 {
		t.Errorf("occupants of GPU 1: %v", got)
	}
	if v := s.genVRAMByGPU("")[0]; v == nil || v.Reserved < 32624 || v.Using != 31000 {
		t.Errorf("GPU 0 reservation %+v", v)
	}
	hw := s.hardware()
	if err := s.reservationFitError(hw, map[int]int{0: 1024}, false); err == nil || !strings.Contains(err.Error(), "main (Radiance, whole GPU)") {
		t.Errorf("LLM on GPU 0: %v", err)
	}
	if err := s.reservationFitError(hw, map[int]int{1: 1024}, false); err != nil {
		t.Errorf("LLM on GPU 1: %v", err)
	}
	s.cfg.GenerationEnabled = true
	s.gen = generation.Load(s.cfg.DataDir)
	if err := s.genFitCheck(generation.Instance{ID: "flux", Name: "flux", GPU: 0}, 1024); err == nil {
		t.Error("a generation instance fits on the Radiance GPU")
	}

	// A second instance on the same GPU is refused; deleting a running
	// one is too.
	second := strings.Replace(strings.Replace(radianceMainJSON, `"main"`, `"two"`, 1), `"inkling"`, `"other"`, 1)
	second = strings.Replace(second, `"minicpm"`, `"other2"`, 1)
	if rec := radianceAPI(s, "POST", "/api/radiance/instances", second); rec.Code != http.StatusCreated {
		t.Fatalf("add two: %d %s", rec.Code, rec.Body)
	}
	if rec := radianceAPI(s, "POST", "/api/radiance/instances/two/start", ""); rec.Code != http.StatusConflict || !strings.Contains(rec.Body.String(), "GPU 0 holds main (Radiance)") {
		t.Errorf("second start: %d %s", rec.Code, rec.Body)
	}
	if rec := radianceAPI(s, "DELETE", "/api/radiance/instances/main", ""); rec.Code != http.StatusConflict {
		t.Errorf("delete running: %d %s", rec.Code, rec.Body)
	}

	// After a stop all of it is free again, and requests get a 503.
	if rec := radianceAPI(s, "POST", "/api/radiance/instances/main/stop", ""); rec.Code != http.StatusOK {
		t.Fatalf("stop: %d %s", rec.Code, rec.Body)
	}
	if got := s.gpuOccupants(0, "", "", "", false); len(got) != 0 {
		t.Errorf("occupants after stop: %v", got)
	}
	if v := s.genVRAMByGPU("")[0]; v != nil && v.Reserved > 0 {
		t.Errorf("reservation after stop %+v", v)
	}
	rec = proxyPost(s, "/v1/chat/completions", `{"model":"inkling","messages":[]}`)
	if rec.Code != http.StatusServiceUnavailable || !strings.Contains(rec.Body.String(), "is not running. Start it on the Server page") {
		t.Errorf("stopped: %d %s", rec.Code, rec.Body)
	}
	if eng.Containers() != 0 {
		t.Errorf("%d containers left", eng.Containers())
	}
	if rec := radianceAPI(s, "DELETE", "/api/radiance/instances/main", ""); rec.Code != http.StatusNoContent {
		t.Errorf("delete stopped: %d %s", rec.Code, rec.Body)
	}
}

// storeRadianceInstance writes radiance.json with one instance of any ID,
// also one the store refuses now, and puts files in the data folder that
// no delete or rename of an instance may take. The check it returns
// reports the ones that are gone. The data folder is a t.TempDir().
func storeRadianceInstance(t *testing.T, s *Server, id string) (check func()) {
	t.Helper()
	path := radiance.StorePath(s.cfg.DataDir)
	inst := strings.Replace(radianceMainJSON, `"main"`, fmt.Sprintf("%q", id), 1)
	files := map[string]string{
		path: `{"schema_version": 1, "instances": [` + inst + `]}`,
		filepath.Join(s.cfg.DataDir, "models", "a.gguf"):                           "x",
		filepath.Join(radconvert.CorporaDir(s.cfg.DataDir), "c.jsonl"):             "x",
		filepath.Join(radiance.ConfigDir(s.cfg.DataDir, "other"), "radiance.yaml"): "x",
	}
	for f, text := range files {
		if err := os.MkdirAll(filepath.Dir(f), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(f, []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	s.radiance = radiance.Load(s.cfg.DataDir)
	if _, err := s.radiance.Instance(id); err != nil {
		t.Fatal(err)
	}
	return func() {
		t.Helper()
		for f := range files {
			if _, err := os.Stat(f); err != nil {
				t.Errorf("%s is gone: %v", f, err)
			}
		}
	}
}

// A name whose folder is not the instance's own is refused for a new
// instance, in the API and in the dialog.
func TestRadianceRefusesFolderNames(t *testing.T) {
	s, _, _ := radianceUIServer(t)
	for id, want := range map[string]string{
		".": "needs a letter or a digit", "..": "needs a letter or a digit", "convert": "used by llama-toolchest itself",
	} {
		body := strings.Replace(radianceMainJSON, `"main"`, fmt.Sprintf("%q", id), 1)
		if rec := radianceAPI(s, "POST", "/api/radiance/instances", body); rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), want) {
			t.Errorf("add %q: %d %s", id, rec.Code, rec.Body)
		}
		form := radianceForm("2.4.1", "0")
		form.Set("id", id)
		if rec := radianceHTMX(s, "POST", "/api/radiance/instances", form); !strings.Contains(rec.Body.String(), want) {
			t.Errorf("add %q in the dialog: %d %s", id, rec.Code, rec.Body)
		}
	}
	if list := s.radiance.Instances(); len(list) != 0 {
		t.Errorf("instances = %+v, want none", list)
	}
}

// An instance stored with such a name before it was refused can be
// deleted and renamed, and takes nothing with it but itself.
func TestRadianceStoredFolderNames(t *testing.T) {
	for _, id := range []string{".", "..", "convert"} {
		t.Run("delete "+id, func(t *testing.T) {
			s, _, _ := radianceServer(t)
			check := storeRadianceInstance(t, s, id)
			if rec := radianceAPI(s, "DELETE", "/api/radiance/instances/"+id, ""); rec.Code != http.StatusNoContent {
				t.Fatalf("delete: %d %s", rec.Code, rec.Body)
			}
			if list := s.radiance.Instances(); len(list) != 0 {
				t.Errorf("instances = %+v, want none", list)
			}
			check()
		})
		t.Run("rename "+id, func(t *testing.T) {
			s, eng, _ := radianceServer(t)
			eng.Images["radiance:1"] = true
			check := storeRadianceInstance(t, s, id)
			if rec := radianceAPI(s, "PUT", "/api/radiance/instances/"+id, radianceMainJSON); rec.Code != http.StatusOK {
				t.Fatalf("rename: %d %s", rec.Code, rec.Body)
			}
			if list := s.radiance.Instances(); len(list) != 1 || list[0].ID != "main" {
				t.Errorf("instances = %+v, want main alone", list)
			}
			check()
		})
	}
}

// A stopped instance's folder goes with it, and nothing else does.
func TestRadianceDeleteRemovesConfigDir(t *testing.T) {
	s, _, _ := radianceServer(t)
	check := storeRadianceInstance(t, s, "main")
	if err := radiance.SaveConfig(s.cfg.DataDir, "main", []byte("x")); err != nil {
		t.Fatal(err)
	}
	if rec := radianceAPI(s, "DELETE", "/api/radiance/instances/main", ""); rec.Code != http.StatusNoContent {
		t.Fatalf("delete: %d %s", rec.Code, rec.Body)
	}
	if _, err := os.Stat(radiance.ConfigDir(s.cfg.DataDir, "main")); !os.IsNotExist(err) {
		t.Errorf("main's folder is still there: %v", err)
	}
	check()
}

// A failed instance's container stays, so that its log can be read. It goes
// when the instance is deleted or gets another name.
func TestRadianceFailedContainerGoesWithItsName(t *testing.T) {
	for _, tc := range []struct{ method, body string }{
		{"DELETE", ""},
		{"PUT", strings.Replace(radianceMainJSON, `"main"`, `"big"`, 1)},
	} {
		t.Run(tc.method, func(t *testing.T) {
			s, eng, _ := radianceServer(t)
			if rec := radianceAPI(s, "POST", "/api/radiance/instances", radianceMainJSON); rec.Code != http.StatusCreated {
				t.Fatal(rec.Body)
			}
			radianceAPI(s, "POST", "/api/radiance/instances/main/start", "")
			waitRadianceState(t, s, "main", process.StateRunning)
			cid := s.radianceStatus("main").ContainerID
			eng.ExitCtr(cid, 1)
			waitRadianceState(t, s, "main", process.StateFailed)
			if _, err := eng.Inspect(context.Background(), cid); err != nil {
				t.Fatalf("the failed container is gone too early: %v", err)
			}
			if rec := radianceAPI(s, tc.method, "/api/radiance/instances/main", tc.body); rec.Code/100 != 2 {
				t.Fatalf("%s: %d %s", tc.method, rec.Code, rec.Body)
			}
			if _, err := eng.Inspect(context.Background(), cid); !containerapi.IsNotFound(err) {
				t.Errorf("the failed container is still there (%v)", err)
			}
			if st := s.radianceStatus("main"); st.State != process.StateStopped {
				t.Errorf("state %q, want stopped", st.State)
			}
		})
	}
}

func TestRadianceStartingAnswers503(t *testing.T) {
	s, _, _ := radianceServer(t)
	// Nothing answers, so the instance stays starting.
	s.radianceMgr.SetTestHooks("http://127.0.0.1:1", 10*time.Millisecond)
	if rec := radianceAPI(s, "POST", "/api/radiance/instances", radianceMainJSON); rec.Code != http.StatusCreated {
		t.Fatal(rec.Body)
	}
	radianceAPI(s, "POST", "/api/radiance/instances/main/start", "")
	waitRadianceState(t, s, "main", process.StateStarting)
	testutil.Eventually(t, func() bool { return s.radianceStatus("main").ContainerID != "" }, "no container for main")
	rec := proxyPost(s, "/v1/chat/completions", `{"model":"inkling","messages":[]}`)
	if rec.Code != http.StatusServiceUnavailable || rec.Header().Get("Retry-After") != "30" || !strings.Contains(rec.Body.String(), "is loading") {
		t.Errorf("starting: %d %v %s", rec.Code, rec.Header(), rec.Body)
	}
	// Its models are listed as loading.
	found := false
	for _, m := range s.upstreamModels(context.Background()) {
		if m.Name == "inkling" && endpointModelState(m.Remote.State) == "loading" {
			found = true
		}
	}
	if !found {
		t.Errorf("starting models: %+v", s.upstreamModels(context.Background()))
	}
	s.radianceMgr.Stop("main")
}

func TestRadianceModelLists(t *testing.T) {
	s, _, _ := radianceServer(t)
	addAndStartRadiance(t, s)

	rec := httptest.NewRecorder()
	s.handleV1Models(rec, httptest.NewRequest("GET", "/v1/models?kind=text", nil))
	var out struct {
		Data []map[string]any `json:"data"`
	}
	json.Unmarshal(rec.Body.Bytes(), &out)
	var ink map[string]any
	for _, d := range out.Data {
		if d["id"] == "inkling" {
			ink = d
		}
	}
	if ink == nil {
		t.Fatalf("models = %s", rec.Body)
	}
	meta := ink["meta"].(map[string]any)
	if ink["owned_by"] != "radiance:main" || meta["radiance"] != "main" || meta["state"] != "unloaded" ||
		meta["context_size"] != float64(65536) || meta["endpoint"] != nil {
		t.Errorf("inkling = %v", ink)
	}
	// No max-num-seqs in the entry: Radiance's default, one shared pool.
	// The stub lists inkling with image input.
	if meta["parallel"] != float64(radianceDefaultSeqs) || meta["context_shared"] != true ||
		!strings.Contains(fmt.Sprint(meta["capabilities"]), "vision") ||
		!strings.Contains(fmt.Sprint(meta["architecture"]), "image") {
		t.Errorf("inkling parallel/vision meta = %v", meta)
	}
	rec = httptest.NewRecorder()
	s.handleV1Model(rec, withChiParam(httptest.NewRequest("GET", "/v1/models/inkling", nil), "model", "inkling"))
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"radiance":"main"`) {
		t.Errorf("/v1/models/inkling: %d %s", rec.Code, rec.Body)
	}

	rec = httptest.NewRecorder()
	s.renderLoadedModelsJSON(rec)
	var loaded struct {
		Models []struct {
			ID           string         `json:"id"`
			Status       string         `json:"status"`
			Capabilities map[string]any `json:"capabilities"`
		} `json:"models"`
	}
	json.Unmarshal(rec.Body.Bytes(), &loaded)
	if len(loaded.Models) != 2 || loaded.Models[0].ID != "inkling" || loaded.Models[0].Capabilities["vision"] != true || loaded.Models[1].Status != "loaded" {
		t.Errorf("loaded models = %s", rec.Body)
	}
	if c := loaded.Models[0].Capabilities; c["parallel"] != float64(radianceDefaultSeqs) || c["context_shared"] != true {
		t.Errorf("inkling capabilities = %v", c)
	}
	s.radianceMgr.Stop("main")
}

// Each list shows an embedding model and a reranker of Radiance as what they
// are, and not as chat models: while the model is loaded, after Radiance
// unloaded it (a cold model is listed without its capabilities), and while
// the instance starts again. A model of which Radiance says nothing is a chat
// model, as before.
func TestRadianceModelsThatDoNotChat(t *testing.T) {
	const loaded = `{"object":"list","data":[
		{"id":"embed","state":"resident","max_model_len":32768,"capabilities":{"chat":false,"tools":false,"reasoning":false,"embedding":true,"image":true,"decision":null}},
		{"id":"ranker","state":"resident","max_model_len":32768,"capabilities":{"chat":false,"tools":false,"reasoning":false,"embedding":false,"rerank":true,"image":false}},
		{"id":"painter","state":"resident","max_model_len":32768,"capabilities":{"chat":false,"tools":false,"reasoning":false,"embedding":false,"image":false,"image_generation":true}},
		{"id":"talker","state":"resident","max_model_len":32768,"capabilities":{"chat":true,"tools":true,"reasoning":false,"embedding":false,"image":false}},
		{"id":"silent","state":"resident","max_model_len":32768}]}`
	const cold = `{"object":"list","data":[{"id":"embed","state":"cold"},{"id":"ranker","state":"cold"},
		{"id":"painter","state":"cold"},{"id":"talker","state":"cold"},{"id":"silent","state":"cold"}]}`
	var answer atomic.Value // "" is a server that does not answer yet
	answer.Store(loaded)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if answer.Load() == "" {
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		fmt.Fprint(w, answer.Load())
	}))
	t.Cleanup(srv.Close)

	s, _, _ := radianceServer(t)
	s.radianceMgr.SetTestHooks(srv.URL, 10*time.Millisecond)
	if rec := radianceAPI(s, "POST", "/api/radiance/instances", `{"id":"main","gpus":[0],"image":"radiance:1","models":[
		{"name":"embed","file":"o--r/embed.rad","tp":1},{"name":"ranker","file":"o--r/ranker.rad","tp":1},
		{"name":"painter","file":"o--r/painter.rad","tp":1},{"name":"talker","file":"o--r/talker.rad","tp":1},
		{"name":"silent","file":"o--r/silent.rad","tp":1}]}`); rec.Code != http.StatusCreated {
		t.Fatalf("add: %d %s", rec.Code, rec.Body)
	}
	t.Cleanup(func() { s.radianceMgr.Stop("main") })
	start := func(state string) {
		t.Helper()
		if rec := radianceAPI(s, "POST", "/api/radiance/instances/main/start", ""); rec.Code != http.StatusAccepted {
			t.Fatalf("start: %d %s", rec.Code, rec.Body)
		}
		waitRadianceState(t, s, "main", state)
		waitRadianceContainer(t, s, "main")
	}

	check := func(when, state string) {
		t.Helper()
		// What /v1/models?kind=text gives, and the kind on the Server page.
		rec := httptest.NewRecorder()
		s.handleV1Models(rec, httptest.NewRequest("GET", "/v1/models?kind=text", nil))
		var list struct {
			Data []struct {
				ID   string `json:"id"`
				Meta struct {
					Kind         string   `json:"kind"`
					State        string   `json:"state"`
					Capabilities []string `json:"capabilities"`
				} `json:"meta"`
			} `json:"data"`
		}
		json.Unmarshal(rec.Body.Bytes(), &list)
		words := map[string][]string{}
		for _, d := range list.Data {
			words[d.ID] = d.Meta.Capabilities
			if d.Meta.Kind != "text" || d.Meta.State != state {
				t.Errorf("%s: %s has kind %q, state %q; want text, %s", when, d.ID, d.Meta.Kind, d.Meta.State, state)
			}
		}
		if want := map[string][]string{"embed": {"embedding", "vision"}, "ranker": {"rerank"}, "painter": {},
			"talker": {"chat"}, "silent": {"chat"}}; !reflect.DeepEqual(words, want) {
			t.Errorf("%s: capabilities %v, want %v", when, words, want)
		}
		kinds := map[string]string{}
		for _, g := range s.otherModelGroups(context.Background()) {
			for _, row := range g.Rows {
				kinds[row.PublicName] = row.Kind
			}
		}
		if want := map[string]string{"embed": "embedding", "ranker": "reranking", "painter": "", "talker": "", "silent": ""}; !maps.Equal(kinds, want) {
			t.Errorf("%s: kinds on the Server page %v, want %v", when, kinds, want)
		}

		rec = httptest.NewRecorder()
		s.renderLoadedModelsJSON(rec)
		var out struct {
			Models []struct {
				ID           string         `json:"id"`
				Capabilities map[string]any `json:"capabilities"`
			} `json:"models"`
		}
		json.Unmarshal(rec.Body.Bytes(), &out)
		if len(out.Models) != 5 {
			t.Fatalf("%s: loaded models = %s", when, rec.Body)
		}
		for _, m := range out.Models {
			for key, want := range map[string]bool{"chat": m.ID == "talker" || m.ID == "silent", "embedding": m.ID == "embed", "rerank": m.ID == "ranker"} {
				if m.Capabilities[key] != want {
					t.Errorf("%s: loaded models: %s has %s = %v, want %v", when, m.ID, key, m.Capabilities[key], want)
				}
			}
		}

		// Toolchest itself sends chat requests only to models that chat.
		var bench, assistants []string
		for _, g := range s.jobFormInstanceGroups() {
			for _, m := range g.Models {
				bench = append(bench, m.ID)
			}
		}
		if want := []string{"radiance:main/talker", "radiance:main/silent"}; !slices.Equal(bench, want) {
			t.Errorf("%s: benchmark forms offer %v, want %v", when, bench, want)
		}
		for _, o := range s.ListAssistantModels() {
			if o.Engine == "Radiance" {
				assistants = append(assistants, o.Ref)
			}
		}
		if want := []string{"radiance:main:talker", "radiance:main:silent"}; !slices.Equal(assistants, want) {
			t.Errorf("%s: converter assistant offers %v, want %v", when, assistants, want)
		}
	}

	start(process.StateRunning)
	check("loaded", "loaded")
	answer.Store(cold)
	s.endpointProber.Forget(radianceKey("main"))
	check("cold", "unloaded")

	if err := s.radianceMgr.Stop("main"); err != nil {
		t.Fatal(err)
	}
	waitRadianceState(t, s, "main", process.StateStopped)
	answer.Store("")
	start(process.StateStarting)
	check("starting", "loading")
}

func TestRadianceModelParallel(t *testing.T) {
	inst := radiance.Instance{ID: "q", Models: []radiance.ModelEntry{
		{Name: "qwen4", ExtraYAML: "kv-cache-dtype: i8\nmax-num-seqs: 16\n"},
		{Name: "plain"},
	}}
	for _, tc := range []struct {
		m        endpointModel
		parallel int
		shared   bool
	}{
		{endpointModel{Name: "qwen4", Kind: "radiance", Radiance: inst}, 16, true},
		{endpointModel{Name: "plain", Kind: "radiance", Radiance: inst}, radianceDefaultSeqs, true},
		{endpointModel{Name: "ext", Kind: "endpoint"}, 1, false},
	} {
		if p, sh := tc.m.parallel(); p != tc.parallel || sh != tc.shared {
			t.Errorf("%s: parallel = %d, %v; want %d, %v", tc.m.Name, p, sh, tc.parallel, tc.shared)
		}
	}
}

func TestRadianceNameClashes(t *testing.T) {
	s, _, _ := radianceServer(t)
	if _, err := s.endpoints.Put(endpoints.Endpoint{ID: "ext", BaseURL: "http://x", Models: []string{"minicpm"}}, false); err != nil {
		t.Fatal(err)
	}
	rec := radianceAPI(s, "POST", "/api/radiance/instances", radianceMainJSON)
	if rec.Code != http.StatusConflict || !strings.Contains(rec.Body.String(), "routed to the endpoint ext") {
		t.Errorf("add over an endpoint name: %d %s", rec.Code, rec.Body)
	}
	s.endpoints.Delete("ext")
	if rec := radianceAPI(s, "POST", "/api/radiance/instances", radianceMainJSON); rec.Code != http.StatusCreated {
		t.Fatalf("add: %d %s", rec.Code, rec.Body)
	}
	if what := s.endpointNameClash("inkling"); what != "a model of the Radiance instance main" {
		t.Errorf("endpoint clash = %q", what)
	}
	// An instance's own names are no clash when it is saved again.
	if rec := radianceAPI(s, "PUT", "/api/radiance/instances/main", radianceMainJSON); rec.Code != http.StatusOK {
		t.Errorf("edit: %d %s", rec.Code, rec.Body)
	}
}

func TestRadianceRefusals(t *testing.T) {
	s, eng, _ := radianceServer(t)
	radianceAPI(s, "POST", "/api/radiance/instances", radianceMainJSON)

	eng.SelfInfo.NetworkMode = "host"
	rec := radianceAPI(s, "POST", "/api/radiance/instances/main/start", "")
	if rec.Code != http.StatusConflict || !strings.Contains(rec.Body.String(), "bridge network") {
		t.Errorf("host network: %d %s", rec.Code, rec.Body)
	}
	eng.SelfInfo.NetworkMode = ""
	s.engine = nil
	rec = radianceAPI(s, "POST", "/api/radiance/instances/main/start", "")
	if rec.Code != http.StatusConflict || !strings.Contains(rec.Body.String(), "--radiance-socket") {
		t.Errorf("no engine: %d %s", rec.Code, rec.Body)
	}
	s.cfg.RadianceEnabled = false
	if rec := radianceAPI(s, "GET", "/api/radiance/instances", ""); rec.Code != http.StatusConflict {
		t.Errorf("switched off: %d %s", rec.Code, rec.Body)
	}
	if _, ok := s.routeTarget("inkling"); ok {
		t.Error("routed while switched off")
	}
}

func TestRadianceStartupAdoptsAndAutoStarts(t *testing.T) {
	s, eng, _ := radianceServer(t)
	addAndStartRadiance(t, s)
	auto := strings.Replace(strings.Replace(radianceMainJSON, `"main"`, `"auto"`, 1), `"gpus":[0]`, `"gpus":[1],"auto_start":true`, 1)
	auto = strings.Replace(strings.Replace(auto, `"inkling"`, `"a1"`, 1), `"minicpm"`, `"a2"`, 1)
	if rec := radianceAPI(s, "POST", "/api/radiance/instances", auto); rec.Code != http.StatusCreated {
		t.Fatal(rec.Body)
	}

	// A new toolchest process: a fresh manager on the same engine.
	creates := eng.Called("create ")
	s.radianceMgr = radiance.NewManager(eng)
	s.radianceMgr.SetTestHooks(newFakeEndpoint(t).srv.URL, 10*time.Millisecond)
	s.startRadiance(false)
	waitRadianceState(t, s, "main", process.StateRunning)
	waitRadianceState(t, s, "auto", process.StateRunning)
	if got := eng.Called("create "); got != creates+1 {
		t.Errorf("%d creates, want 1 (the auto-start one only)", got-creates)
	}
	if eng.Called("network "+radiance.NetworkName) == 0 || eng.Called("connect "+radiance.NetworkName+" llama-toolchest") == 0 {
		t.Errorf("network not prepared: %v", eng.Calls)
	}

	// Switching Radiance off stops them all.
	s.cfg.RadianceEnabled = false
	s.radianceSwitched(true, false)
	testutil.EventuallyMsg(t, func() bool { return eng.Containers() == 0 },
		func() string { return fmt.Sprintf("%d containers left after switching off", eng.Containers()) })
}

// A start unloads the idle router models on the instance's GPUs, and
// the dialog offers such a GPU with a note instead of greying it out. A
// model a request is using still refuses the start.
func TestRadianceStartUnloadsIdleLLMs(t *testing.T) {
	s, f, _ := startFakeRouter(t)
	setupRadiance(t, s)
	chat := addRoomModel(t, s, "chat", 4)
	if err := s.registry.SetConfig(chat.ID, &models.ModelConfig{Enabled: true, TensorSplit: "1,0", SplitMode: "layer"}); err != nil {
		t.Fatal(err)
	}
	loaded(t, s, f, "chat")
	if idle := s.radianceIdleLLMs([]int{0}); len(idle) != 1 || idle[0].id != "chat" {
		t.Fatalf("idle on GPU 0 = %+v", idle)
	}
	if rec := radianceAPI(s, "POST", "/api/radiance/instances", radianceMainJSON); rec.Code != http.StatusCreated {
		t.Fatal(rec.Body)
	}

	v := s.radianceFormData(context.Background(), radiance.Instance{}, false)
	if g := v.GPUs[0]; g.Busy != "" || !strings.Contains(g.Note, "chat") {
		t.Errorf("GPU 0 choice %+v", g)
	}

	// Busy: a request uses the model.
	end, err := s.llmUse.begin(context.Background(), "chat")
	if err != nil {
		t.Fatal(err)
	}
	rec := radianceAPI(s, "POST", "/api/radiance/instances/main/start", "")
	if rec.Code != http.StatusConflict || !strings.Contains(rec.Body.String(), "chat (router)") {
		t.Errorf("start beside a busy model: %d %s", rec.Code, rec.Body)
	}
	end()

	// Idle: the start unloads it.
	rec = radianceAPI(s, "POST", "/api/radiance/instances/main/start", "")
	if rec.Code != http.StatusAccepted {
		t.Fatalf("start: %d %s", rec.Code, rec.Body)
	}
	if u := f.unloadCalls(); !slices.Equal(u, []string{s.registry.RouterName("chat")}) {
		t.Errorf("unloads = %v", u)
	}
	waitRadianceState(t, s, "main", process.StateRunning)
}

// On a host install each instance gets a port of the generation range,
// the dialog has a Port field, and the container runs on the host
// network with the folders at their own paths.
func TestRadianceHostInstall(t *testing.T) {
	s, eng, _ := radianceServer(t)
	s.inContainerFn = func() bool { return false }
	eng.SelfOK = false
	cfg := s.cfgCopy()
	start, _ := cfg.GenPorts(false)
	if err := os.MkdirAll(cfg.ModelsPath(), 0o755); err != nil {
		t.Fatal(err)
	}

	rec := radianceAPI(s, "POST", "/api/radiance/instances", radianceMainJSON)
	if rec.Code != http.StatusCreated || !strings.Contains(rec.Body.String(), fmt.Sprintf(`"port":%d`, start)) {
		t.Fatalf("add: %d %s", rec.Code, rec.Body)
	}
	two := `{"id":"two","gpus":[1],"image":"radiance:1","models":[{"name":"other","file":"o--r/other.rad","tp":1}]}`
	if rec := radianceAPI(s, "POST", "/api/radiance/instances", two); rec.Code != http.StatusCreated || !strings.Contains(rec.Body.String(), fmt.Sprintf(`"port":%d`, start+1)) {
		t.Errorf("second: %d %s", rec.Code, rec.Body)
	}
	// Saving again keeps the port; another instance's port is refused.
	if rec := radianceAPI(s, "PUT", "/api/radiance/instances/main", radianceMainJSON); rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), fmt.Sprintf(`"port":%d`, start)) {
		t.Errorf("edit: %d %s", rec.Code, rec.Body)
	}
	taken := strings.Replace(radianceMainJSON, `"id":"main",`, fmt.Sprintf(`"id":"main","port":%d,`, start+1), 1)
	if rec := radianceAPI(s, "PUT", "/api/radiance/instances/main", taken); rec.Code != http.StatusConflict {
		t.Errorf("taken port: %d %s", rec.Code, rec.Body)
	}

	frec := httptest.NewRecorder()
	s.handleRadianceForm(frec, htmxReq("GET", "/api/radiance/instances/form?id=main", nil))
	if !strings.Contains(frec.Body.String(), `name="port"`) || !strings.Contains(frec.Body.String(), fmt.Sprintf(`value="%d"`, start)) {
		t.Errorf("dialog has no port field")
	}

	if rec := radianceAPI(s, "POST", "/api/radiance/instances/main/start", ""); rec.Code != http.StatusAccepted {
		t.Fatalf("start: %d %s", rec.Code, rec.Body)
	}
	waitRadianceState(t, s, "main", process.StateRunning)
	spec, ok := eng.Spec(radiance.ContainerName("main"))
	if !ok || spec.NetworkMode != "host" || len(spec.Mounts) != 2 || spec.Mounts[0].Target != cfg.ModelsPath() || !spec.Mounts[0].ReadOnly {
		t.Errorf("spec %+v", spec)
	}
	if eng.Called("connect "+radiance.NetworkName+" llama-toolchest") != 0 {
		t.Error("a host install joined the Radiance network")
	}
	b, err := os.ReadFile(radiance.ConfigPath(cfg.DataDir, "main"))
	if err != nil || !strings.Contains(string(b), "host: 127.0.0.1") || !strings.Contains(string(b), fmt.Sprintf("port: %d", start)) {
		t.Errorf("config %s %v", b, err)
	}
}
