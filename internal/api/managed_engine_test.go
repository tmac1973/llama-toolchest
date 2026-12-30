package api

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/tmac1973/llama-toolchest/internal/config"
	"github.com/tmac1973/llama-toolchest/internal/containerapi"
	"github.com/tmac1973/llama-toolchest/internal/instancestore"
	"github.com/tmac1973/llama-toolchest/internal/managed"
	"github.com/tmac1973/llama-toolchest/internal/monitor"
	"github.com/tmac1973/llama-toolchest/internal/process"
	"github.com/tmac1973/llama-toolchest/internal/radiance"
	"github.com/tmac1973/llama-toolchest/internal/testutil"
)

// duoInst is an instance of Duo, an engine that only the tests have. It
// has what Basalt's instances do not have: several GPUs, and one model that
// loads with the start.
type duoInst struct {
	ID          string `json:"id"`
	GPUs        []int  `json:"gpus"`
	Image       string `json:"image"`
	PrevImage   string `json:"prev_image,omitempty"`
	APIKey      string `json:"api_key"`
	Port        int    `json:"port,omitempty"`
	AutoStart   bool   `json:"auto_start,omitempty"`
	IdleStopMin int    `json:"idle_stop_min,omitempty"`
	Locked      bool   `json:"locked,omitempty"`
	Model       string `json:"model"`
	Context     int    `json:"context,omitempty"`
}

// duoRig is a test server with Basalt and Duo.
type duoRig struct {
	*basaltRig
	duo   *managedEngine[duoInst]
	store *instancestore.Store[duoInst]
	log   *upstreamLog
	// refuse is why the work before the store fails; "" when it does not.
	refuse string
	off    bool
}

const duoImage = "ghcr.io/duo/duo:0.2.9-cuda13"

func newDuoRig(t *testing.T) *duoRig {
	t.Helper()
	r := &duoRig{basaltRig: newBasaltRig(t), log: &upstreamLog{}}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, q *http.Request) {
		switch {
		case q.URL.Path == "/health":
			fmt.Fprint(w, "ready")
		case q.Header.Get("Authorization") != "Bearer duo-key":
			w.WriteHeader(http.StatusUnauthorized)
		case q.URL.Path == "/v1/models":
			fmt.Fprint(w, `{"object":"list","data":[{"id":"both","owned_by":"duo","status":{"value":"loaded"},"context_length":4096}]}`)
		default:
			writeChatAnswer(w, r.log.record(q), "{}")
		}
	}))
	t.Cleanup(srv.Close)
	r.eng.Images[duoImage] = true
	r.eng.Images["ghcr.io/duo/duo:0.2.44-cuda13"] = true
	r.store = instancestore.Load(instancestore.Kind[duoInst]{
		Engine: "Duo",
		Of: func(inst *duoInst) instancestore.Parts {
			return instancestore.Parts{ID: inst.ID, APIKey: &inst.APIKey, Models: []string{inst.Model}}
		},
		Clone: func(inst duoInst) duoInst {
			inst.GPUs = slices.Clone(inst.GPUs)
			return inst
		},
		Validate: func(inst duoInst) error { return instancestore.ValidateID(inst.ID) },
	}, r.cfg.DataDir)
	kind := managedKind[duoInst]{
		managedInfo: managedInfo{Name: "Duo", Prefix: "duo:", On: func(config.Config) bool { return !r.off }},
		Store:       func() *instancestore.Store[duoInst] { return r.store },
		View: func(inst duoInst) managedView {
			return managedView{ID: inst.ID, GPUs: inst.GPUs, Image: inst.Image, PrevImage: inst.PrevImage, APIKey: inst.APIKey,
				Port: inst.Port, AutoStart: inst.AutoStart, IdleStopMin: inst.IdleStopMin, Locked: inst.Locked, Models: []string{inst.Model}}
		},
		Set: func(inst *duoInst, v managedView) {
			inst.ID, inst.Image, inst.PrevImage, inst.APIKey, inst.Port, inst.Locked = v.ID, v.Image, v.PrevImage, v.APIKey, v.Port, v.Locked
		},
		Validate: func(inst duoInst) error { return instancestore.ValidateID(inst.ID) },
		Served: func(inst duoInst) []managedServed {
			return []managedServed{{Name: inst.Model, Context: inst.Context, Parallel: 2}}
		},
		EngineNeeded: "Duo needs a container engine.",
		Place:        func(p radiance.Placement) (managed.Place, error) { return managed.NewPlace(p), nil },
		CheckGPU:     func(monitor.GPUInfo) error { return nil },
		CheckStart:   func(duoInst, managed.Place) error { return nil },
		BeforeLaunch: func(_ context.Context, inst duoInst, p managed.Place) error {
			return managed.WriteFolder(managed.Folders("duo").Dir(p.DataDir, inst.ID), nil, -1, -1)
		},
		Spec: func(inst duoInst, p managed.Place, gpus []monitor.GPUInfo) (containerapi.CreateSpec, error) {
			spec := p.LimitedSpec("duo-"+inst.ID, inst.Image)
			for _, g := range gpus {
				spec.CDIDevices = append(spec.CDIDevices, g.CDIDevice())
			}
			return spec, nil
		},
		HealthReady:  func(body []byte) (bool, error) { return string(body) == "ready", nil },
		StartTimeout: time.Minute, StopTimeout: time.Second,
		Releases:     func(duoInst) managed.Releases { return managed.Releases{Repo: "ghcr.io/duo/duo", Suffix: "-cuda13"} },
		DefaultImage: func(duoInst) string { return duoImage },
		Folders:      "duo",
		Prepare: func(context.Context, duoInst, managed.Place) error {
			if r.refuse != "" {
				return errors.New(r.refuse)
			}
			return nil
		},
		NeedsRestart:  func(old, now duoInst) bool { return !slices.Equal(old.GPUs, now.GPUs) || old.Image != now.Image },
		ChangedModels: func(old, _ duoInst) []string { return []string{old.Model} },
		JSON: func(inst duoInst, v managedJSON) any {
			inst.APIKey = ""
			return struct {
				duoInst
				managedJSON
			}{inst, v}
		},
	}
	r.duo = newManagedEngine(r.Server, kind, &managedTest{url: srv.URL, poll: 10 * time.Millisecond, keepOwner: true,
		tags: func(_ context.Context, repo string) ([]string, error) {
			if repo != "duo/duo" {
				return nil, fmt.Errorf("asked for the tags of %s", repo)
			}
			return []string{"latest-cuda13", "0.2.9-cuda13", "0.2.44-cuda13", "0.2.45-rocm"}, nil
		}})
	r.testManaged = []anyManagedEngine{r.duo}
	t.Cleanup(r.duo.stopAll)
	return r
}

// duoCall sends a request for the instances of Duo, whose routes are the
// shared ones, and wants the status code and the text in the answer.
func (r *duoRig) duoCall(t *testing.T, method, path, body string, code int, text string) string {
	t.Helper()
	m := chi.NewRouter()
	m.Get("/", r.duo.handleList)
	m.Post("/", r.duo.handleAdd)
	m.Put("/{id}", r.duo.handleEdit)
	m.Delete("/{id}", r.duo.handleDelete)
	m.Post("/{id}/{action}", r.duo.handleAction)
	rec := httptest.NewRecorder()
	m.ServeHTTP(rec, httptest.NewRequest(method, cmp.Or(path, "/"), strings.NewReader(body)))
	if rec.Code != code || !strings.Contains(rec.Body.String(), text) {
		t.Fatalf("%s %s: %d %s\nwant %d with %q", method, path, rec.Code, rec.Body, code, text)
	}
	return rec.Body.String()
}

func (r *duoRig) duoWait(t *testing.T, id, state string) {
	t.Helper()
	testutil.EventuallyMsg(t, func() bool { return r.duo.status(id).State == state },
		func() string { return fmt.Sprintf("instance %s is %+v, want %s", id, r.duo.status(id), state) })
}

func duoJSON(id string, gpus, model string) string {
	return fmt.Sprintf(`{"id":%q,"gpus":[%s],"api_key":"duo-key","model":%q,"context":8192}`, id, gpus, model)
}

// An instance with two GPUs starts only when both are free, holds both
// while it runs, and gives both back.
func TestManagedHoldsEachOfItsGPUs(t *testing.T) {
	r := newDuoRig(t)
	r.duoCall(t, "POST", "", duoJSON("pair", "0, 1", "both"), http.StatusCreated, `"message":"Saved."`)
	r.call(t, "POST", "", basaltMainJSON, http.StatusCreated, "")
	one := strings.Replace(basaltOtherJSON, `"gpu":0`, `"gpu":1`, 1)
	r.call(t, "POST", "", one, http.StatusCreated, "")

	r.call(t, "POST", "/two/start", "", http.StatusAccepted, "")
	r.wait(t, "two", process.StateRunning)
	r.duoCall(t, "POST", "/pair/start", "", http.StatusConflict, "GPU 1 holds two (Basalt). A Duo instance uses each of its GPUs whole")
	if got := r.gpuHolders(0, "", false); len(got) != 0 || r.duo.active("pair") {
		t.Errorf("after the refusal GPU 0 holds %v", got)
	}
	r.duoCall(t, "POST", "/pair/lock", "", http.StatusConflict, "GPU 1 holds two (Basalt)")
	r.call(t, "POST", "/two/stop", "", http.StatusOK, "")

	r.duoCall(t, "POST", "/pair/start", "", http.StatusAccepted, "")
	r.duoWait(t, "pair", process.StateRunning)
	if spec, ok := r.eng.Spec("duo-pair"); !ok || !slices.Equal(spec.CDIDevices, []string{"nvidia.com/gpu=0", "nvidia.com/gpu=1"}) {
		t.Errorf("container %+v", spec)
	}
	reserved := r.genVRAMByGPU("")
	for gpu, using := range map[int]int{0: 15000, 1: 100} {
		if got := r.gpuHolders(gpu, "", false); !slices.Equal(got, []string{"pair (Duo)"}) {
			t.Errorf("GPU %d holds %v", gpu, got)
		}
		if got := r.gpuHolders(gpu, "duo:pair", false); len(got) != 0 {
			t.Errorf("GPU %d without the instance itself: %v", gpu, got)
		}
		if v := reserved[gpu]; v == nil || v.Reserved != 16303 || v.Using != using || !slices.Equal(v.Names, []string{"pair (Duo, whole GPU)"}) {
			t.Errorf("reservation on GPU %d: %+v", gpu, v)
		}
	}
	if reserved[2] != nil {
		t.Errorf("reservation on GPU 2: %+v", reserved[2])
	}
	allocs := r.managedReservationAllocations(0)
	if len(allocs) != 1 || allocs[0].ModelID != "duo:pair" || !slices.Equal(allocs[0].GPUs, []int{0, 1}) {
		t.Errorf("GPU map = %+v", allocs)
	}
	if note := r.recommendEnginesNote(); !strings.Contains(note, "Duo pair on GPUs 0 and 1") {
		t.Errorf("recommendations note = %q", note)
	}
	r.call(t, "POST", "/main/start", "", http.StatusConflict, "GPU 0 holds pair (Duo). A Basalt instance uses its GPU whole")

	r.duoCall(t, "POST", "/pair/stop", "", http.StatusOK, "")
	for gpu := range 2 {
		if got := r.gpuHolders(gpu, "", false); len(got) != 0 {
			t.Errorf("after the stop GPU %d holds %v", gpu, got)
		}
	}
	// A lock keeps both, also while the instance is stopped, but not while
	// the engine is off.
	r.duoCall(t, "POST", "/pair/lock", "", http.StatusOK, `"locked":true`)
	r.call(t, "POST", "/two/start", "", http.StatusConflict, "GPU 1 holds pair (Duo)")
	r.off = true
	if got := r.gpuHolders(1, "", false); len(got) != 0 {
		t.Errorf("with Duo off GPU 1 holds %v", got)
	}
}

// Requests go to the instance with its own key, and no two instances of
// any engine have the same model name.
func TestManagedRoutesAndNames(t *testing.T) {
	r := newDuoRig(t)
	r.duoCall(t, "POST", "", duoJSON("pair", "0, 1", "both"), http.StatusCreated, "")
	r.call(t, "POST", "", basaltMainJSON, http.StatusCreated, "")
	r.duoCall(t, "POST", "", duoJSON("other", "2", "qwen4"), http.StatusConflict, "already a model of the Basalt instance main")
	r.call(t, "POST", "", strings.Replace(basaltOtherJSON, `"name":"other"`, `"name":"both"`, 1), http.StatusConflict, "already a model of the Duo instance pair")
	r.duoCall(t, "PUT", "/pair", duoJSON("pair", "0, 1", "both"), http.StatusOK, "") // its own name is free

	if rec := r.chat("both"); rec.Code != http.StatusServiceUnavailable {
		t.Errorf("a stopped instance answers %d %s", rec.Code, rec.Body)
	}
	r.duoCall(t, "POST", "/pair/start", "", http.StatusAccepted, "")
	r.duoWait(t, "pair", process.StateRunning)
	if rec := r.chat("both"); rec.Code != http.StatusOK {
		t.Fatalf("chat: %d %s", rec.Code, rec.Body)
	}
	if got := r.log.requests(); len(got) != 1 || got[0].Auth != "Bearer duo-key" {
		t.Errorf("Duo got %+v", got)
	}
	if got := r.fake.requests(); len(got) != 0 {
		t.Errorf("Basalt got %+v", got)
	}
	i := slices.IndexFunc(r.upstreamModels(context.Background()), func(m endpointModel) bool { return m.Name == "both" })
	if i < 0 {
		t.Fatal("the model is not in the list")
	}
	entry := endpointV1Model(r.upstreamModels(context.Background())[i])
	meta := entry["meta"].(map[string]any)
	if meta["duo"] != "pair" || !slices.Equal(meta["gpus"].([]int), []int{0, 1}) || meta["parallel"] != 2 || meta["context_size"] != 4096 {
		t.Errorf("model entry %+v", meta)
	}
	// It has one model, which loads with the start.
	r.duoCall(t, "POST", "/pair/load", "", http.StatusNotFound, "unknown action load")
	r.duoCall(t, "DELETE", "/pair", "", http.StatusConflict, "Duo instance pair is running; stop it first.")
	r.duoCall(t, "POST", "/pair/stop", "", http.StatusOK, "")
	r.duoCall(t, "DELETE", "/pair", "", http.StatusNoContent, "")
	if body := r.duoCall(t, "GET", "", "", http.StatusOK, "[]"); strings.Contains(body, "pair") {
		t.Errorf("after the delete: %s", body)
	}
}

// A save that the engine refuses leaves the instance as it was. A change of
// the GPUs of a running instance looks at each new one.
func TestManagedSaves(t *testing.T) {
	r := newDuoRig(t)
	r.duoCall(t, "POST", "", duoJSON("pair", "0, 1", "both"), http.StatusCreated, `"image":"`+duoImage+`"`)
	r.duoCall(t, "POST", "/pair/start", "", http.StatusAccepted, "")
	r.duoWait(t, "pair", process.StateRunning)

	r.refuse = "Duo does not know this model."
	r.duoCall(t, "PUT", "/pair", duoJSON("pair", "0", "both"), http.StatusBadRequest, r.refuse)
	if inst, _ := r.store.Instance("pair"); !slices.Equal(inst.GPUs, []int{0, 1}) || r.duo.status("pair").State != process.StateRunning {
		t.Errorf("after a refused save: %+v, %+v", inst, r.duo.status("pair"))
	}
	r.refuse = ""

	r.duoCall(t, "POST", "", duoJSON("last", "2", "third"), http.StatusCreated, "")
	r.duoCall(t, "POST", "/last/start", "", http.StatusAccepted, "")
	r.duoWait(t, "last", process.StateRunning)
	r.duoCall(t, "PUT", "/pair", duoJSON("pair", "1, 2", "both"), http.StatusConflict, "GPU 2 holds last (Duo)")
	r.duoCall(t, "PUT", "/pair", duoJSON("pair", "0, 7", "both"), http.StatusBadRequest, "GPU 7 does not exist")
	r.duoCall(t, "POST", "/last/stop", "", http.StatusOK, "")

	// The newest release of the same build, and the way back.
	r.duoCall(t, "POST", "/pair/update", "", http.StatusOK, "The instance starts again with the change")
	r.duoWait(t, "pair", process.StateRunning)
	if inst, _ := r.store.Instance("pair"); inst.Image != "ghcr.io/duo/duo:0.2.44-cuda13" || inst.PrevImage != duoImage {
		t.Errorf("after the update: %+v", inst)
	}
	r.duoCall(t, "POST", "/pair/update", "", http.StatusConflict, "Duo instance pair has the newest image already.")
	r.duoCall(t, "POST", "/pair/rollback", "", http.StatusOK, `"image":"`+duoImage+`"`)
	r.duoWait(t, "pair", process.StateRunning)

	// A new name keeps the key and the models, and the old one is free.
	r.duoCall(t, "PUT", "/pair", duoJSON("big", "1, 2", "both"), http.StatusOK, `"id":"big"`)
	if got := r.gpuHolders(0, "", false); len(got) != 0 {
		t.Errorf("GPU 0 holds %v after the change", got)
	}
	if u, ok := r.routeTarget("both"); !ok || u.Target() != "duo:big" || u.APIKey != "duo-key" {
		t.Errorf("route = %+v", u)
	}
}

// On a host install, the instances of all engines share one range of ports.
func TestManagedPorts(t *testing.T) {
	r := newDuoRig(t)
	r.inContainerFn = func() bool { return false }
	r.eng.SelfOK = false
	start := freePorts(t, 2)
	r.cfg.GenPortStart, r.cfg.GenPortCount = start, 2
	r.call(t, "POST", "", basaltMainJSON, http.StatusCreated, fmt.Sprintf(`"port":%d`, start))
	r.duoCall(t, "POST", "", duoJSON("pair", "0, 1", "both"), http.StatusCreated, fmt.Sprintf(`"port":%d`, start+1))
	taken := strings.Replace(duoJSON("pair", "0, 1", "both"), "{", fmt.Sprintf(`{"port":%d,`, start), 1)
	r.duoCall(t, "PUT", "/pair", taken, http.StatusConflict, "main (Basalt)")
	if got := r.portHolders("duo:pair"); len(got) != 1 || got[start] != "main (Basalt)" {
		t.Errorf("ports without the instance itself: %v", got)
	}
	if got := r.portHolders("basalt:main"); len(got) != 1 || got[start+1] != "pair (Duo)" {
		t.Errorf("ports without Basalt's instance: %v", got)
	}
}

// Idle stop and wake, the auto-start and the switch are the same for every
// engine in the list.
func TestManagedIdleStopAndSwitch(t *testing.T) {
	r := newDuoRig(t)
	body := strings.Replace(duoJSON("pair", "0, 1", "both"), "{", `{"idle_stop_min":5,"auto_start":true,`, 1)
	r.duoCall(t, "POST", "", body, http.StatusCreated, "")
	if !r.hasManagedInstances() {
		t.Error("there is an instance, and hasManagedInstances says no")
	}
	r.testWakeHold = 10 * time.Second
	if rec := r.chat("both"); rec.Code != http.StatusOK {
		t.Fatalf("a request does not wake the instance: %d %s", rec.Code, rec.Body)
	}
	i := slices.IndexFunc(r.wholeInstances(), func(wi wholeInst) bool { return wi.key == "duo:pair" })
	if i < 0 || !slices.Equal(r.wholeInstances()[i].gpus, []int{0, 1}) {
		t.Fatalf("idle stop does not know the instance: %+v", r.wholeInstances())
	}

	r.off = true
	r.duo.switched(true, false)
	testutil.Eventually(t, func() bool { return !r.duo.active("pair") }, "the instance still runs with Duo off")
	r.duoCall(t, "GET", "", "", http.StatusConflict, "Duo is switched off; switch it on in Settings.")
	if _, ok := r.routeTarget("both"); ok {
		t.Error("a request still goes to Duo")
	}
	r.off = false
	r.duo.switched(false, true)
	r.duoWait(t, "pair", process.StateRunning)
}

// The static list has every engine, in the order of the pages.
func TestManagedInfos(t *testing.T) {
	r := newBasaltRig(t)
	r.initStrata(r.cfg.DataDir)
	engines := r.managedEngines()
	if len(engines) != len(managedInfos) {
		t.Fatalf("%d engines, and %d in managedInfos", len(engines), len(managedInfos))
	}
	for i, e := range engines {
		if e.info().Name != managedInfos[i].Name || e.info().Prefix != managedInfos[i].Prefix {
			t.Errorf("engine %d is %s, and managedInfos has %s", i, e.info().Name, managedInfos[i].Name)
		}
		if info, id, ok := managedInfoOf(e.info().key("x")); !ok || id != "x" || info.Name != e.info().Name {
			t.Errorf("the key of %s gives %s, %q", e.info().Name, info.Name, id)
		}
	}
	if _, _, ok := managedInfoOf("radiance:main"); ok {
		t.Error("Radiance is not a managed engine")
	}
	if got := wholeGPUInstances(); got != "fork, Radiance, Basalt and Strata instances" {
		t.Errorf("wholeGPUInstances = %q", got)
	}
}
