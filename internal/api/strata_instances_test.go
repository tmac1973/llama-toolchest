package api

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/tmac1973/llama-toolchest/internal/basalt"
	"github.com/tmac1973/llama-toolchest/internal/benchmark"
	"github.com/tmac1973/llama-toolchest/internal/containerapi"
	"github.com/tmac1973/llama-toolchest/internal/endpoints"
	"github.com/tmac1973/llama-toolchest/internal/forks"
	"github.com/tmac1973/llama-toolchest/internal/generation"
	"github.com/tmac1973/llama-toolchest/internal/huggingface"
	"github.com/tmac1973/llama-toolchest/internal/models"
	"github.com/tmac1973/llama-toolchest/internal/monitor"
	"github.com/tmac1973/llama-toolchest/internal/presets"
	"github.com/tmac1973/llama-toolchest/internal/process"
	"github.com/tmac1973/llama-toolchest/internal/radiance"
	"github.com/tmac1973/llama-toolchest/internal/radiance/radiancetest"
	"github.com/tmac1973/llama-toolchest/internal/strata"
	"github.com/tmac1973/llama-toolchest/internal/testutil"
)

// Images of Strata for the GPUs of the rig.
var (
	strataImage    = strata.Image(strata.TestedVersion, strata.FlavorCUDA)
	strataNewImage = strata.Image("0.3.0", strata.FlavorCUDA)
	strataAMDImage = strata.Image(strata.TestedVersion, strata.FlavorRDNA4)
)

// strataListed is the answer of /v1/models as the code of Strata 0.2.44 makes
// it. The name is Strata's own.
const strataListed = `{"object":"list","data":[{"id":"qwen3.6-35b-a3b","object":"model","created":1,"owned_by":"strata",
	"status":{"value":"loaded"},"max_model_len":98304,"context_length":98304,"max_context_length":98304,
	"limit":{"context":98304,"output":98240},"meta":{"n_ctx":98304,"llamaswap":{"max_output_tokens":98240}},
	"architecture":{"input_modalities":["text","image"],"output_modalities":["text"]}}]}`

// strataRig is a test server with Strata on, as a container install with two
// RTX 40 GPUs (0 and 1), a Radeon RX 9000 (2) and a GPU that Strata does not
// run on (3). Its container engine does what Strata's scan and setup do, and
// all instances are one fake server with the key "remote-key".
type strataRig struct {
	*Server
	t   *testing.T
	eng *radiancetest.FakeEngine
	upstreamLog
	// notReady keeps the server's health check from passing.
	notReady atomic.Bool
	// onChat, when set, runs during a chat request.
	onChat atomic.Value
	// timings, when set, makes the timings of a chat answer.
	timings func(body map[string]any) string

	// The rest is under eng.Mu. needs are the prepared files that an image
	// makes besides the usual one, and preparedBytes is what the scan says
	// they take.
	needs         map[string]string
	preparedBytes int64
	// missing are more files that the scan calls missing, by the name of a
	// file of the model.
	missing map[string][]map[string]any
	// setup and scan count the containers. setupFails is why the setup
	// fails, and onSetup runs in it without the lock. setupEnv is what the
	// last one had.
	setups, scans int
	setupEnv      []string
	setupFails    string
	onSetup       func(id string)
	// oneGPU is a model that Strata's setup does not split.
	oneGPU   bool
	noImages bool // setup turns image input off
}

func newStrataRig(t *testing.T) *strataRig {
	t.Helper()
	return setupStrata(t, newTestServer(t))
}

func setupStrata(t *testing.T, s *Server) *strataRig {
	t.Helper()
	r := &strataRig{Server: s, t: t, eng: radiancetest.NewFakeEngine(s.cfg.DataDir), needs: map[string]string{}, preparedBytes: 100}
	srv := httptest.NewServer(http.HandlerFunc(r.serve))
	t.Cleanup(srv.Close)
	s.inContainerFn = func() bool { return true }
	s.bench = benchmark.NewStore(t.TempDir(), nil)
	s.cfg.StrataEnabled = true
	gpus := []monitor.GPUInfo{
		{Index: 0, Arch: "sm_89", Driver: "580.95.05", VRAMTotalMiB: 24564, VRAMUsedMiB: 20000},
		{Index: 1, Arch: "sm_89", Driver: "580.95.05", VRAMTotalMiB: 24564, VRAMUsedMiB: 100},
		{Index: 2, Arch: "gfx1201", VRAMTotalMiB: 32624, VRAMUsedMiB: 100},
		{Index: 3, Arch: "gfx1030", VRAMTotalMiB: 16368, VRAMUsedMiB: 100},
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
	if s.downloader == nil {
		s.downloader = huggingface.NewDownloader(s.cfg.DataDir, s.cfg.ModelsPath(), "")
	}
	s.testStrata = managedTest{url: srv.URL, poll: 10 * time.Millisecond, keepOwner: true, tags: strataTags,
		imageSize: func(context.Context, string, string) (int64, error) { return 0, http.ErrNotSupported }}
	r.eng.Images = map[string]bool{strataImage: true, strataNewImage: true, strataAMDImage: true}
	r.eng.OnStart = r.onStart
	// A model that a scan adds gets its sampling settings later. The rig's
	// server has none.
	s.presets = presets.NewFetcher(t.TempDir(), "")
	s.presets.HFBase, s.presets.DocsBase = srv.URL+"/none", srv.URL+"/none"
	pause := presetBackfillPause
	presetBackfillPause = func() {}
	s.initStrata(s.cfg.DataDir)
	t.Cleanup(func() {
		s.strataEngine.stopAll()
		<-s.scanStrataLibrary()
		s.presetBackfills.Wait()
		presetBackfillPause = pause
	})
	for _, f := range []string{"q/qwen.gguf", "q/mmproj-F16.gguf", "g/glimmer.gguf", "u/unknown.gguf", "t/no-table.gguf", "o/no-draft.gguf", "p/nemo.strata"} {
		r.writeModel(f, 1000)
	}
	return r
}

// writeModel writes a model file of a size below the models folder.
func (r *strataRig) writeModel(name string, size int) {
	r.t.Helper()
	file := filepath.Join(r.cfg.ModelsPath(), filepath.FromSlash(name))
	if err := os.MkdirAll(filepath.Dir(file), 0o755); err != nil {
		r.t.Fatal(err)
	}
	if err := os.WriteFile(file, make([]byte, size), 0o644); err != nil {
		r.t.Fatal(err)
	}
}

// serve is the server of every instance.
func (r *strataRig) serve(w http.ResponseWriter, q *http.Request) {
	switch {
	case q.URL.Path == "/health" && r.notReady.Load():
		w.WriteHeader(http.StatusServiceUnavailable)
	case q.URL.Path == "/health":
		fmt.Fprint(w, `{"status":"ok","max_context":98304,"model":"qwen3.6-35b-a3b","api_key":true,"loaded":true,"service":"strata"}`)
	case q.Header.Get("Authorization") != "Bearer remote-key":
		w.WriteHeader(http.StatusUnauthorized)
	case q.URL.Path == "/v1/models":
		fmt.Fprint(w, strataListed)
	default:
		body := r.record(q)
		if f, _ := r.onChat.Load().(func()); f != nil {
			f()
		}
		timings := `{"prompt_n":12,"prompt_per_second":6000,"predicted_n":40,"predicted_per_second":200}`
		if r.timings != nil {
			timings = r.timings(body)
		}
		writeChatAnswer(w, body, timings)
	}
}

// hostDir is the folder of a mount: the rig's data folder is the volume.
func (r *strataRig) hostDir(spec containerapi.CreateSpec, target string) (dir string, readOnly bool) {
	i := slices.IndexFunc(spec.Mounts, func(m containerapi.Mount) bool { return m.Target == target })
	if i < 0 {
		return "", false
	}
	m := spec.Mounts[i]
	if m.Type == "volume" {
		return filepath.Join(r.cfg.DataDir, m.Subpath), m.ReadOnly
	}
	if rest, ok := strings.CutPrefix(m.Source, "/host/volumes/llama-toolchest-data/_data"); ok {
		return filepath.Join(r.cfg.DataDir, rest), m.ReadOnly
	}
	return m.Source, m.ReadOnly
}

// onStart is the work of the scan and of the setup container. The engine's
// lock is held.
func (r *strataRig) onStart(spec containerapi.CreateSpec) (bool, int, []string) {
	switch {
	case spec.Labels[strata.LabelScan] != "":
		r.scans++
		return true, 0, r.scan(spec)
	case spec.Labels[strata.LabelPrepare] != "":
		r.setups++
		r.setupEnv = spec.Env
		if r.onSetup != nil {
			f := r.onSetup
			r.eng.Mu.Unlock()
			f(spec.Labels[strata.LabelPrepare])
			r.eng.Mu.Lock()
		}
		code, lines := r.setup(spec)
		return true, code, lines
	}
	return false, 0, nil
}

// scan is "strata scan" for each folder. What it says depends on the names of
// the files.
func (r *strataRig) scan(spec containerapi.CreateSpec) (lines []string) {
	root, _ := r.hostDir(spec, "/scan")
	folders, err := os.ReadDir(root)
	if err != nil {
		r.t.Error(err)
	}
	type file map[string]any
	for _, folder := range folders {
		names, _ := filepath.Glob(filepath.Join(root, folder.Name(), "*.*"))
		build := map[string]any{"family": "qwen3.6-35b-a3b", "model": "UD-Q4", "title": "Qwen3.6 UD-Q4", "can_start": true,
			"prepared": []file{{"bytes": r.preparedBytes}}}
		var files, missing []file
		answer := map[string]any{"ok": true}
		for _, name := range names {
			name = filepath.Base(name)
			role := "model"
			switch {
			case strings.HasPrefix(name, "mmproj"):
				role = "mmproj"
			case strings.HasPrefix(name, "draft"):
				role = "mtp"
			case name == "unknown.gguf":
				answer["problems"] = []string{"Strata does not support the architecture mystery."}
				build = nil
			case name == "no-table.gguf":
				missing = append(missing, file{"name": "table.gguf", "bytes": 3 << 30, "role": "ple", "source": "Hugging Face o/r"})
				build["can_start"] = false
			case name == "no-draft.gguf":
				missing = append(missing, file{"name": "draft.gguf", "bytes": 100, "role": "mtp", "optional": true})
			case name == "glimmer.gguf":
				build["family"], build["model"], build["title"] = "glimmer", "Q4", "Glimmer Q4"
			case name == "nemo.strata":
				build["family"], build["model"], build["title"], build["prepared"] = "nemochonk", "Compact", "NemoChonk Compact", nil
			}
			files = append(files, file{"role": role, "name": name})
			for _, m := range r.missing[name] {
				if _, err := os.Lstat(filepath.Join(root, folder.Name(), m["name"].(string))); err != nil {
					missing = append(missing, m)
					build["can_start"] = m["optional"]
				}
			}
		}
		if build != nil {
			build["files"], build["missing"] = files, missing
			answer["builds"] = []any{build}
		}
		text, _ := json.Marshal(answer)
		lines = append(lines, folder.Name()+" "+string(text))
	}
	return lines
}

// setup is Strata's setup. A model has a draft model, unless its file is
// no-draft.gguf.
func (r *strataRig) setup(spec containerapi.CreateSpec) (int, []string) {
	if r.setupFails != "" {
		return 1, []string{"  [OK] model files", "  [X] " + r.setupFails}
	}
	data, _ := r.hostDir(spec, "/data")
	needs := []string{"models/trunk.gguf"}
	if more := r.needs[spec.Image]; more != "" {
		needs = append(needs, more)
	}
	for _, file := range needs {
		part, name, _ := strings.Cut(file, "/")
		dir, readOnly := r.hostDir(spec, "/data/Strata-data/"+part)
		if dir == "" {
			dir, readOnly = r.hostDir(spec, "/data/Strata-data")
			dir = filepath.Join(dir, part)
		}
		if _, err := os.Stat(filepath.Join(dir, name)); err == nil {
			continue
		}
		if readOnly {
			return 1, []string{"OSError: [Errno 30] Read-only file system: '" + file + "'"}
		}
		if err := os.WriteFile(filepath.Join(dir, name), make([]byte, 500), 0o644); err != nil {
			r.t.Error(err)
		}
	}
	args := `"--mtp","on"`
	links, _ := r.hostDir(spec, "/model")
	if _, err := os.Lstat(filepath.Join(links, "no-draft.gguf")); err == nil || strings.Contains(strings.Join(spec.Cmd, " "), "--mtp off") {
		args = ""
	}
	if v := slices.Index(spec.Cmd, "--vision"); v >= 0 && spec.Cmd[v+1] != strata.VisionOff && !r.noImages {
		args = strings.TrimPrefix(args+`,"--mmproj","/model/mmproj.gguf"`, ",")
	}
	gpu := "0"
	if i := slices.Index(spec.Cmd, "--gpus"); i >= 0 && !r.oneGPU {
		gpu = "[" + spec.Cmd[i+1] + "]"
	}
	if err := os.WriteFile(filepath.Join(data, "install", "strata-model.json"), []byte(`{"exe":"component:strata-engine","gpu":`+gpu+`,"args":[`+args+`]}`), 0o644); err != nil {
		r.t.Error(err)
	}
	return 0, []string{"  [OK] model files", "All set."}
}

// counts are how often the setup and the scan ran.
func (r *strataRig) counts() (setups, scans int) {
	r.eng.Mu.Lock()
	defer r.eng.Mu.Unlock()
	return r.setups, r.scans
}

// strataJSON is an instance with one model file. More fields replace or
// follow those of the instance, and those of the model go into model.
func strataJSON(id string, gpu int, name, file, more, model string) string {
	return fmt.Sprintf(`{"id":%q,"gpus":[%d],"api_key":"remote-key"%s,"model":{"name":%q,"files":[{"path":%q}]%s}}`, id, gpu, more, name, file, model)
}

var strataMain = strataJSON("main", 0, "qwen", "q/qwen.gguf", "", `,"context":65536,"parallel":2`)

// call sends a request to the API and wants the status code and the text in
// the answer.
func (r *strataRig) call(method, path, body string, code int, text string) string {
	r.t.Helper()
	rec := radianceAPI(r.Server, method, "/api/strata"+path, body)
	if rec.Code != code || !strings.Contains(rec.Body.String(), text) {
		r.t.Fatalf("%s %s: %d %s\nwant %d with %q", method, path, rec.Code, rec.Body, code, text)
	}
	if strings.Contains(rec.Body.String(), "remote-key") {
		r.t.Errorf("%s %s: the answer has the key: %s", method, path, rec.Body)
	}
	return rec.Body.String()
}

func (r *strataRig) add(body string) {
	r.t.Helper()
	r.call("POST", "/instances", body, http.StatusCreated, `"message":"Saved.`)
}

func (r *strataRig) wait(id, state string) {
	r.t.Helper()
	testutil.EventuallyMsg(r.t, func() bool { return r.strataEngine.status(id).State == state },
		func() string {
			return fmt.Sprintf("instance %s is %+v, want %s", id, r.strataEngine.status(id), state)
		})
}

func (r *strataRig) start(id string) {
	r.t.Helper()
	r.call("POST", "/instances/"+id+"/start", "", http.StatusAccepted, `"state":"starting"`)
	r.wait(id, process.StateRunning)
}

func (r *strataRig) instance(id string) strata.Instance {
	r.t.Helper()
	inst, err := r.strata.Instance(id)
	if err != nil {
		r.t.Fatal(err)
	}
	return inst
}

func (r *strataRig) chat(model string) *httptest.ResponseRecorder {
	return proxyPost(r.Server, "/v1/chat/completions", `{"model":"`+model+`","messages":[{"role":"user","content":"hi"}]}`)
}

// prepared lists the folders with prepared files.
func (r *strataRig) prepared() []string {
	r.t.Helper()
	entries, err := os.ReadDir(filepath.Join(strata.ModelsDir(r.cfg.ModelsPath()), strata.PreparedDirName))
	if err != nil && !os.IsNotExist(err) {
		r.t.Fatal(err)
	}
	var names []string
	for _, e := range entries {
		names = append(names, e.Name())
	}
	return names
}

func TestStrataRoutesAndHoldsItsGPU(t *testing.T) {
	r := newStrataRig(t)
	r.add(strataMain)
	inst := r.instance("main")
	if m := inst.Model; m.Family != "qwen3.6-35b-a3b" || m.Build != "UD-Q4" || m.Vision != strata.VisionOff ||
		len(m.Files) != 1 || m.Files[0] != (strata.File{Path: "q/qwen.gguf", Size: 1000, Role: strata.RoleModel}) || inst.Image != strataImage {
		t.Errorf("stored %+v", inst)
	}
	if got := r.prepared(); !slices.Equal(got, []string{inst.Model.Prepared}) {
		t.Errorf("prepared folders %v, and the instance has %q", got, inst.Model.Prepared)
	}
	r.start("main")
	r.call("GET", "/instances", "", http.StatusOK, `"state":"running"`)
	spec, ok := r.eng.Spec(strata.ContainerName("main"))
	if !ok || spec.NetworkMode != strata.Network || !slices.Equal(spec.CDIDevices, []string{"nvidia.com/gpu=0"}) {
		t.Errorf("container %+v", spec)
	}
	if r.eng.Called("isolated network "+strata.Network) != 1 || r.eng.Called("isolated network "+strata.Network+" (host)") != 0 ||
		r.eng.Called("connect "+strata.Network+" llama-toolchest") != 1 {
		t.Errorf("the network: %v", r.eng.Calls)
	}
	if !r.closedNets.has(netip.MustParseAddr(radiancetest.JoinedAddress)) {
		t.Error("toolchest answers on the network of the containers")
	}

	// Each API goes to the instance with its own key, never the client's, and
	// the name of the model goes through.
	paths := []string{"/v1/chat/completions", "/v1/completions", "/v1/responses", "/v1/messages"}
	for _, path := range paths {
		req := httptest.NewRequest("POST", path, strings.NewReader(`{"model":"qwen","input":"hi","messages":[]}`))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Authorization", "Bearer client-key")
		req.Header.Set("X-Api-Key", "client-key")
		rec := httptest.NewRecorder()
		r.newProxyHandler().ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Errorf("%s: %d %s", path, rec.Code, rec.Body)
		}
	}
	got := r.requests()
	if len(got) != len(paths) {
		t.Fatalf("Strata got %+v", got)
	}
	for i, q := range got {
		if q.Path != paths[i] || q.Auth != "Bearer remote-key" || q.XAPIKey != "" || q.Body["model"] != "qwen" {
			t.Errorf("Strata got %+v for %s", q, paths[i])
		}
	}
	waitForTiming(t, r.Server, "qwen")
	if got := r.engineLabel("strata:main"); got != "Strata · main" {
		t.Errorf("label = %q", got)
	}

	// GPU 0 is held whole, and the others are free.
	if got := strings.Join(r.gpuOccupants(0, "", "", "", false), ", "); got != "main (Strata)" {
		t.Errorf("occupants of GPU 0: %q", got)
	}
	if got := r.gpuOccupants(1, "", "", "", false); len(got) != 0 {
		t.Errorf("occupants of GPU 1: %v", got)
	}
	if v := r.genVRAMByGPU("")[0]; v == nil || v.Reserved != 24564 || v.Using != 20000 {
		t.Errorf("reservation on GPU 0: %+v", v)
	}
	if allocs := r.gpuMapAllocations(3, nil); len(allocs) != 1 || allocs[0].ModelName != "main (Strata, whole GPU)" {
		t.Errorf("GPU map %+v", allocs)
	}
	if err := r.reservationFitError(r.hardware(), map[int]int{0: 1024}, false); err == nil || !strings.Contains(err.Error(), "main (Strata, whole GPU)") {
		t.Errorf("LLM on GPU 0: %v", err)
	}
	r.call("DELETE", "/instances/main", "", http.StatusConflict, "stop it first")

	r.call("POST", "/instances/main/stop", "", http.StatusOK, `"state":"stopped"`)
	if rec := r.chat("qwen"); rec.Code != http.StatusServiceUnavailable || !strings.Contains(rec.Body.String(), "Strata instance main is not running") {
		t.Errorf("stopped: %d %s", rec.Code, rec.Body)
	}
	r.call("DELETE", "/instances/main", "", http.StatusOK, `{"freed_bytes":500}`)
	if _, err := os.Stat(strata.Folders.Dir(r.cfg.DataDir, "main")); !os.IsNotExist(err) {
		t.Errorf("main's folder after the delete: %v", err)
	}
	if got := r.prepared(); len(got) != 0 {
		t.Errorf("prepared folders after the delete: %v", got)
	}
	if n := r.eng.Containers(); n != 0 {
		t.Errorf("%d containers left", n)
	}
	r.call("POST", "/instances/main/fly", "", http.StatusNotFound, "")
}

// Whatever holds the GPU refuses a start, and is named. The other engines
// refuse Strata's GPU in the same way.
func TestStrataStartConflicts(t *testing.T) {
	s, f, _ := startFakeRouter(t)
	r := setupStrata(t, s)
	r.add(strataMain)
	refused := func(who string) {
		t.Helper()
		r.call("POST", "/instances/main/start", "", http.StatusConflict, "GPU 0 holds "+who+". A Strata instance uses its GPU whole")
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
	rad := radiance.Instance{ID: "rad", GPUs: []int{0}, Image: "radiance:1", Locked: true, Models: []radiance.ModelEntry{{Name: "inkling", File: "o--r/inkling.rad", TP: 1}}}
	if _, err := s.radiance.Add(rad); err != nil {
		t.Fatal(err)
	}
	refused("rad (Radiance)")
	if err := s.radiance.Delete("rad"); err != nil {
		t.Fatal(err)
	}

	s.cfg.BasaltEnabled = true
	s.initBasalt(s.cfg.DataDir)
	bas := basalt.Instance{ID: "bas", GPU: 0, Image: "basalt:1", Locked: true, Models: []basalt.ModelEntry{{Name: "gemma", File: "g.basalt"}}}
	if _, err := s.basalt.Add(bas); err != nil {
		t.Fatal(err)
	}
	refused("bas (Basalt)")
	// Its names are taken too, in both directions.
	r.call("POST", "/instances", strataJSON("two", 1, "gemma", "g/glimmer.gguf", "", ""), http.StatusConflict, "a model of the Basalt instance bas")
	if what := s.modelNameOwner("qwen", "basalt:bas"); what != "a model of the Strata instance main" {
		t.Errorf("the owner of qwen for Basalt = %q", what)
	}
	if err := s.basalt.Delete("bas"); err != nil {
		t.Fatal(err)
	}

	s.cfg.GenerationEnabled = true
	s.gen = generation.Load(s.cfg.DataDir)
	if err := s.gen.AddModelSet(generation.ModelSet{ID: "ming-image", Name: "Ming-Image", Kind: generation.KindSD, Complete: true}); err != nil {
		t.Fatal(err)
	}
	ming := generation.Instance{ID: "ming", ModelSetID: "ming-image", GPU: 0, Port: 8091, Enabled: true, ReservedMiB: 4096}
	addInstance(t, s, ming)
	refused("ming (generation, stopped, but its memory stays reserved: disable it, or turn on eviction in Settings)")
	s.cfg.GenerationEnabled = false

	r.add(strataJSON("two", 0, "glimmer", "g/glimmer.gguf", "", ""))
	r.start("two")
	refused("two (Strata)")
	r.call("POST", "/instances/two/stop", "", http.StatusOK, "")

	// A model that a request uses refuses the start; an idle one is unloaded
	// for it.
	chat := addRoomModel(t, s, "chat", 4)
	if err := s.registry.SetConfig(chat.ID, &models.ModelConfig{Enabled: true, TensorSplit: "1,0,0,0", SplitMode: "layer"}); err != nil {
		t.Fatal(err)
	}
	loaded(t, s, f, "chat")
	end, err := s.llmUse.begin(t.Context(), "chat")
	if err != nil {
		t.Fatal(err)
	}
	refused("chat (router)")
	end()
	r.start("main")
	if u := f.unloadCalls(); !slices.Equal(u, []string{s.registry.RouterName("chat")}) {
		t.Errorf("unloads = %v", u)
	}

	if err := s.checkRadianceGPUs(rad, false); err == nil || !strings.Contains(err.Error(), "main (Strata)") {
		t.Errorf("Radiance beside Strata: %v", err)
	}
	if err := s.basaltEngine.checkFree([]int{0}, "bas", true); err == nil || !strings.Contains(err.Error(), "main (Strata)") {
		t.Errorf("Basalt beside Strata: %v", err)
	}
	s.cfg.GenerationEnabled = true
	if err := s.genFitCheck(ming, 1024); err == nil {
		t.Error("a generation instance fits on Strata's GPU")
	}
}

// /v1/models lists the model under its own name, with what Strata lists under
// another name.
func TestStrataModelList(t *testing.T) {
	r := newStrataRig(t)
	entry := func() map[string]any {
		t.Helper()
		rec := radianceAPI(r.Server, "GET", "/v1/models", "")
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
		if len(list.Data) == 0 {
			return nil
		}
		if m := list.Data[0]; len(list.Data) != 1 || m.ID != "qwen" || m.OwnedBy != "strata:main" || m.Meta["strata"] != "main" ||
			fmt.Sprint(m.Meta["gpus"]) != "[0]" || m.Meta["parallel"] != 2.0 || m.Meta["context_shared"] != false {
			t.Errorf("list %s", rec.Body)
		}
		return list.Data[0].Meta
	}
	want := func(when, state string, context float64, vision bool) {
		t.Helper()
		m := entry()
		if m["state"] != state || m["context_size"] != context || strings.Contains(fmt.Sprint(m["capabilities"]), "vision") != vision {
			t.Errorf("%s: %v", when, m)
		}
	}

	r.add(strings.Replace(strataMain, `"gpus"`, `"idle_stop_min":5,"gpus"`, 1))
	want("before the first start", "unloaded", 65536, false)
	r.notReady.Store(true)
	r.call("POST", "/instances/main/start", "", http.StatusAccepted, "")
	want("while it starts", "loading", 65536, false)
	r.notReady.Store(false)
	r.wait("main", process.StateRunning)
	want("while it runs", "loaded", 98304, true)

	// Idle: a request wakes it, and what it listed is remembered.
	if err := r.strataEngine.stop("main"); err != nil {
		t.Fatal(err)
	}
	want("after an idle stop", "unloaded", 98304, true)
	// Another context makes that wrong.
	r.call("PUT", "/instances/main", strings.Replace(strings.Replace(strataMain, `"gpus"`, `"idle_stop_min":5,"gpus"`, 1), "65536", "32768", 1), http.StatusOK, "")
	want("after a change of the context", "unloaded", 32768, false)

	r.call("POST", "/instances/main/stop", "", http.StatusOK, "")
	if m := entry(); m != nil {
		t.Errorf("one that the user stopped is listed: %v", m)
	}
	if groups := r.otherModelGroups(t.Context()); len(groups) != 0 { // TestStrataTab has the others
		t.Errorf("Available Models: %+v", groups)
	}
}

// A request that wakes an instance waits for the model, longer than for the
// other engines. An answer in progress ends before the instance stops.
func TestStrataWakeAndIdleStop(t *testing.T) {
	r := newStrataRig(t)
	r.add(strings.Replace(strataMain, `"gpus"`, `"idle_stop_min":5,"gpus"`, 1))
	wi := managedWhole(r.strataEngine, r.strataEngine.views()[0])
	if wi.hold != 5*time.Minute || strataInfo.WakeHold <= wakeHold {
		t.Errorf("a request waits %s", wi.hold)
	}
	clock := newTestClock()
	r.wholeUse.now = clock.now
	r.testWakeHold = 0
	r.notReady.Store(true)
	go func() {
		time.Sleep(200 * time.Millisecond)
		r.notReady.Store(false)
	}()
	if rec := r.chat("qwen"); rec.Code != http.StatusOK {
		t.Fatalf("wake: %d %s", rec.Code, rec.Body)
	}

	r.idleStopOnce() // starts the run's idle clock
	r.onChat.Store(func() {
		clock.add(6 * time.Minute)
		r.idleStopOnce()
		if !r.strataEngine.active("main") {
			t.Error("the instance stopped during an answer")
		}
	})
	if rec := r.chat("qwen"); rec.Code != http.StatusOK {
		t.Errorf("a long answer: %d %s", rec.Code, rec.Body)
	}
	r.onChat.Store(func() {})
	clock.add(6 * time.Minute)
	r.idleStopOnce()
	if r.strataEngine.active("main") {
		t.Error("the instance still runs after its idle time")
	}

	// A model that loads longer than the wait.
	r.testWakeHold = 50 * time.Millisecond
	r.notReady.Store(true)
	rec := r.chat("qwen")
	if rec.Code != http.StatusServiceUnavailable || rec.Header().Get("Retry-After") == "" || !strings.Contains(rec.Body.String(), "is loading") {
		t.Errorf("a slow wake: %d %v %s", rec.Code, rec.Header(), rec.Body)
	}
	r.notReady.Store(false)
	r.wait("main", process.StateRunning)
}

func TestStrataStartRefusals(t *testing.T) {
	r := newStrataRig(t)
	r.call("POST", "/instances", strataJSON("a", 3, "m", "q/qwen.gguf", "", ""), http.StatusBadRequest, "GPU 3: Strata does not support this GPU (gfx1030).")
	r.call("POST", "/instances", strataJSON("a", 7, "m", "q/qwen.gguf", "", ""), http.StatusBadRequest, "GPU 7 does not exist")
	r.call("POST", "/instances", strataJSON("a", 2, "m", "q/qwen.gguf", `,"image":"`+strataImage+`"`, ""), http.StatusBadRequest, "is for NVIDIA GPUs. GPU 2 needs an image for the Radeon RX 9000 series")
	if setups, scans := r.counts(); setups+scans != 0 || r.eng.Called("pull ") != 0 {
		t.Errorf("a refused save ran %d setups and %d scans", setups, scans)
	}
	// The image of a new instance is the one for its GPU. One that is not
	// Strata's own is the user's business.
	r.add(strataJSON("amd", 2, "m", "g/glimmer.gguf", "", ""))
	if got := r.instance("amd").Image; got != strataAMDImage {
		t.Errorf("the image for a Radeon is %s", got)
	}
	r.add(strataJSON("mine", 2, "n", "o/no-draft.gguf", `,"image":"localhost/strata:mine"`, ""))

	r.add(strataMain)
	prepared, err := strata.PreparedDir(r.cfg.ModelsPath(), r.instance("main").Model.Prepared)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(prepared, prepared+"-away"); err != nil {
		t.Fatal(err)
	}
	r.call("POST", "/instances/main/start", "", http.StatusConflict, "The prepared files are missing. Save the instance again to make them.")
	// The same settings again: the files come back.
	r.call("PUT", "/instances/main", strataMain, http.StatusOK, "Saved.")
	r.start("main")
	r.call("POST", "/instances/main/stop", "", http.StatusOK, "")
	r.writeModel("q/qwen.gguf", 1001)
	r.call("POST", "/instances/main/start", "", http.StatusConflict, "The file q/qwen.gguf has changed. Save the instance again")

	r.eng.VersionInfo = containerapi.Version{Engine: "podman", Version: "4.9.3"}
	r.call("POST", "/instances", strataJSON("b", 1, "b", "g/glimmer.gguf", "", ""), http.StatusConflict, "Podman 4.9.3 cannot give an NVIDIA GPU")
	// Without an AMD GPU next to it, the image is a large download for nothing.
	gpus := r.gpuReadings()
	r.testGPUReadings = func() []monitor.GPUInfo { return gpus[:1] }
	pulls := r.eng.Called("pull ")
	r.call("POST", "/image", "", http.StatusConflict, "Podman 4.9.3 cannot give an NVIDIA GPU")
	if r.eng.Called("pull ") != pulls {
		t.Error("an image was pulled")
	}
	r.cfg.StrataEnabled = false
	r.call("GET", "/instances", "", http.StatusConflict, "Strata is switched off; switch it on in Settings.")
	r.call("GET", "/library", "", http.StatusConflict, "Strata is switched off")
	if rec := r.chat("m"); strings.Contains(rec.Body.String(), "Strata") {
		t.Errorf("a request still goes to Strata: %s", rec.Body)
	}
}

// strataHostRig is strataRig as a host install, with two ports for
// instances from start on. The engine's network has the address 127.0.0.1 of
// this host.
func strataHostRig(t *testing.T, engine string, rootless bool) (r *strataRig, start int) {
	r = newStrataRig(t)
	r.inContainerFn = func() bool { return false }
	r.eng.SelfOK, r.eng.Rootless = false, rootless
	r.eng.Subnet = netip.MustParsePrefix("127.0.0.0/8")
	r.eng.VersionInfo = containerapi.Version{Engine: engine, Version: "28.0", SupportsCDI: true}
	start = freePorts(t, 2)
	r.cfg.GenPortStart, r.cfg.GenPortCount = start, 2
	return r, start
}

// A host install with Podman publishes the server's port and joins no
// network.
func TestStrataHostInstallPodman(t *testing.T) {
	r, start := strataHostRig(t, "podman", true)
	r.call("POST", "/instances", strataMain, http.StatusCreated, fmt.Sprintf(`"port":%d`, start))
	r.start("main")
	spec, _ := r.eng.Spec(strata.ContainerName("main"))
	if len(spec.Ports) != 1 || spec.Ports[0].HostPort != start || spec.Ports[0].HostIP != "127.0.0.1" || spec.NetworkMode != strata.Network {
		t.Errorf("container %+v", spec)
	}
	if r.eng.Called("isolated network "+strata.Network) != 1 || r.eng.Called("connect ") != 0 {
		t.Errorf("the network: %v", r.eng.Calls)
	}
	// The host is on the network of a rootful Podman only.
	self := netip.MustParseAddr("127.0.0.1")
	if r.closedNets.has(self) {
		t.Error("toolchest does not answer on an address outside the network")
	}
	// Another port needs a new container, and no other files.
	setups, _ := r.counts()
	r.eng.Rootless = false
	r.call("PUT", "/instances/main", strings.Replace(strataMain, `"gpus"`, fmt.Sprintf(`"port":%d,"gpus"`, start+1), 1), http.StatusOK, "")
	r.wait("main", process.StateRunning)
	if now, _ := r.counts(); r.eng.Called("create "+strata.ContainerName("main")) != 2 || now != setups {
		t.Errorf("after another port: %v", r.eng.Calls)
	}
	if !r.closedNets.has(self) {
		t.Error("the containers can call toolchest")
	}
}

// A host install with Docker calls the container's own address, which can be
// another one after each start. It has no port.
func TestStrataHostInstallDocker(t *testing.T) {
	r, _ := strataHostRig(t, "docker", false)
	r.add(strataMain)
	inst := r.instance("main")
	if inst.Port != 0 {
		t.Errorf("the instance has the port %d", inst.Port)
	}
	for i, want := range []string{"http://127.0.0.3:8080", "http://127.0.0.4:8080"} {
		if i == 0 {
			r.start("main")
		} else {
			r.call("POST", "/instances/main/restart", "", http.StatusAccepted, "")
			r.wait("main", process.StateRunning)
		}
		if got := r.strataBaseURL(inst, false); got != want {
			t.Errorf("start %d: toolchest calls %q, want %q", i+1, got, want)
		}
	}
	spec, _ := r.eng.Spec(strata.ContainerName("main"))
	if len(spec.Ports) != 0 || spec.NetworkMode != "llama-toolchest-isolated-host" {
		t.Errorf("container %+v", spec)
	}
	if r.eng.Called("isolated network llama-toolchest-isolated-host (host)") != 2 || r.eng.Called("connect ") != 0 {
		t.Errorf("the network: %v", r.eng.Calls)
	}
	if !r.closedNets.has(netip.MustParseAddr("127.0.0.1")) {
		t.Error("the containers can call toolchest")
	}
	if form := r.strataEngine.form(inst, "main"); form.HostInstall {
		t.Error("the dialog has a port")
	}

	// With Podman instead, the instance gets a port at the start.
	r.call("POST", "/instances/main/stop", "", http.StatusOK, "")
	r.wait("main", process.StateStopped)
	r.eng.VersionInfo.Engine = "podman"
	r.start("main")
	if inst = r.instance("main"); inst.Port == 0 || r.strataBaseURL(inst, false) != fmt.Sprintf("http://127.0.0.1:%d", inst.Port) {
		t.Errorf("with Podman, toolchest calls %q", r.strataBaseURL(inst, false))
	}
	if form := r.strataEngine.form(inst, "main"); !form.HostInstall {
		t.Error("the dialog has no port with Podman")
	}
}

// A host that cannot reach the containers of a network without internet
// refuses them. Toolchest never uses a network with internet instead.
func TestStrataHostInstallNoAccess(t *testing.T) {
	r, _ := strataHostRig(t, "docker", false)
	r.add(strataMain)
	r.eng.Subnet = netip.MustParsePrefix("203.0.113.0/24") // as with Docker Desktop
	r.call("POST", "/instances/main/start", "", http.StatusConflict, "This machine has no address on the network llama-toolchest-isolated-host")
	r.eng.Rootless = true
	const reason = "Strata needs rootful Docker or Podman on a host install, because rootless Docker cannot give access to a container without internet."
	r.call("POST", "/instances/main/start", "", http.StatusConflict, reason)
	r.call("POST", "/instances", strataJSON("two", 1, "two", "g/glimmer.gguf", "", ""), http.StatusConflict, reason)
	if r.eng.Called("create "+strata.ContainerName("")) != 0 || r.eng.Called("network ") != 0 {
		t.Errorf("containers or networks: %v", r.eng.Calls)
	}
}

// Containers and unfinished folders that an earlier run left go at the start,
// also while Strata is off. Then the auto-start instances start.
func TestStrataLeftoversAndSwitch(t *testing.T) {
	r := newStrataRig(t)
	r.add(strings.Replace(strataMain, `"gpus"`, `"auto_start":true,"gpus"`, 1))
	r.cfg.StrataEnabled = false
	r.eng.OnStart = nil
	for i, label := range []string{strata.LabelInstance, strata.LabelPrepare, strata.LabelScan} {
		if _, err := r.eng.Create(t.Context(), containerapi.CreateSpec{Name: fmt.Sprint("old", i), Image: strataImage, Labels: map[string]string{label: "x"}}); err != nil {
			t.Fatal(err)
		}
	}
	left := strata.Folders.Dir(r.cfg.DataDir, "main") + "+prepare"
	if err := os.MkdirAll(left, 0o755); err != nil {
		t.Fatal(err)
	}
	r.eng.OnStart = r.onStart
	r.initStrata(r.cfg.DataDir)
	if n := r.eng.Containers(); n != 0 {
		t.Errorf("%d containers left", n)
	}
	if _, err := os.Stat(left); !os.IsNotExist(err) {
		t.Errorf("the folder of a save that was killed: %v", err)
	}
	if _, err := os.Stat(strata.Folders.Dir(r.cfg.DataDir, "main")); err != nil {
		t.Error(err)
	}

	turn := func(on bool) { // as a save of the settings does
		r.cfgMu.Lock()
		defer r.cfgMu.Unlock()
		r.cfg.StrataEnabled = on
		r.strataSwitched(!on, on)
	}
	turn(true)
	r.wait("main", process.StateRunning)
	turn(false)
	r.wait("main", process.StateStopped)
}
