package api

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/tmac1973/llama-toolchest/internal/config"
	"github.com/tmac1973/llama-toolchest/internal/containerapi"
	"github.com/tmac1973/llama-toolchest/internal/endpoints"
	"github.com/tmac1973/llama-toolchest/internal/monitor"
	"github.com/tmac1973/llama-toolchest/internal/process"
	"github.com/tmac1973/llama-toolchest/internal/radiance"
	"github.com/tmac1973/llama-toolchest/internal/radiance/radiancetest"
	"github.com/tmac1973/llama-toolchest/internal/testutil"
)

// fakeRadiance answers /v1/models, /admin/fleet, /metrics and
// /admin/reload with the key "remote-key", and records the requests.
type fakeRadiance struct {
	srv *httptest.Server
	mu  sync.Mutex
	got []string
}

func newFakeRadiance(t *testing.T) *fakeRadiance {
	f := &fakeRadiance{}
	f.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer remote-key" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		f.mu.Lock()
		f.got = append(f.got, r.Method+" "+r.URL.Path)
		f.mu.Unlock()
		switch r.URL.Path {
		case "/admin/fleet":
			fmt.Fprint(w, `{"models":[{"id":"inkling","state":"resident","in_flight":2,"waiting":1,"charge_bytes_per_card":32212254720},
				{"id":"minicpm","state":"cold","in_flight":0,"waiting":0},
				{"id":"qwen","state":"loading","doing":"loading","in_flight":0,"waiting":0},
				{"id":"glm","state":"parked","doing":"restoring","in_flight":0,"waiting":0}]}`)
		case "/v1/models":
			fmt.Fprint(w, `{"data":[{"id":"inkling","state":"resident"},{"id":"minicpm","state":"cold"}]}`)
		case "/metrics":
			fmt.Fprint(w, "# HELP radiance:kv_cache_max_tokens Tokens of context the KV cache holds.\n"+
				"radiance:kv_cache_max_tokens{model_name=\"inkling\",engine=\"0\"} 412160\n"+
				"vllm:num_requests_running{model_name=\"inkling\",engine=\"0\"} 2\n")
		default:
			fmt.Fprint(w, `{}`)
		}
	}))
	t.Cleanup(f.srv.Close)
	return f
}

func (f *fakeRadiance) saw(req string) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, g := range f.got {
		if g == req {
			return true
		}
	}
	return false
}

// radianceUIServer is radianceServer with a fake Radiance that has a
// fleet, two Hub tags (2.5.0 newer than 2.4.1), and model files.
func radianceUIServer(t *testing.T) (*Server, *radiancetest.FakeEngine, *fakeRadiance) {
	t.Helper()
	s, eng, _ := radianceServer(t)
	fake := newFakeRadiance(t)
	s.radianceMgr.SetTestHooks(fake.srv.URL, 10*time.Millisecond)
	day := time.Date(2026, 11, 29, 0, 0, 0, 0, time.UTC)
	s.radianceTagsFn = func(context.Context) ([]containerapi.Tag, error) {
		return []containerapi.Tag{{Name: "2.5.0", Updated: day}, {Name: "2.4.1", Updated: day.AddDate(0, 0, -7)}}, nil
	}
	for _, f := range []string{"o--r/inkling.rad", "o--r/minicpm.rad"} {
		p := filepath.Join(s.cfg.DataDir, "models", "rad", f)
		os.MkdirAll(filepath.Dir(p), 0o755)
		os.WriteFile(p, []byte("rad"), 0o644)
	}
	return s, eng, fake
}

func radianceHTMX(s *Server, method, path string, form url.Values) *httptest.ResponseRecorder {
	var body io.Reader
	if form != nil {
		body = strings.NewReader(form.Encode())
	}
	req := httptest.NewRequest(method, path, body)
	req.Header.Set("HX-Request", "true")
	if form != nil {
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	}
	rec := httptest.NewRecorder()
	s.buildRouter().ServeHTTP(rec, req)
	return rec
}

// radianceForm is the dialog's fields for "main" on the given GPUs.
func radianceForm(tag string, gpus ...string) url.Values {
	return url.Values{
		"id": {"main"}, "gpu": gpus, "image_tag": {tag}, "image_other": {""},
		"model_name": {"inkling", "minicpm"}, "model_file": {"o--r/inkling.rad", "o--r/minicpm.rad"},
		"model_file_other": {"", ""}, "model_tp": {"1", "1"}, "model_context_k": {"64", ""},
		"model_yaml": {"", ""}, "model_curated": {"", ""},
	}
}

var saveToken = regexp.MustCompile(`/api/radiance/instances/save/([0-9a-f]+)`)

// waitRadianceSave polls a save until it is done and returns the last
// answer.
func waitRadianceSave(t *testing.T, s *Server, rec *httptest.ResponseRecorder) *httptest.ResponseRecorder {
	t.Helper()
	m := saveToken.FindStringSubmatch(rec.Body.String())
	if m == nil {
		t.Fatalf("no save in progress: %d %s", rec.Code, rec.Body)
	}
	testutil.EventuallyMsg(t, func() bool {
		rec = radianceHTMX(s, "GET", "/api/radiance/instances/save/"+m[1], nil)
		return !saveToken.MatchString(rec.Body.String()) || strings.Contains(rec.Body.String(), "radiance-edit-form")
	}, func() string { return "save not done: " + rec.Body.String() })
	return rec
}

func TestRadianceSectionStates(t *testing.T) {
	s, _, _ := radianceUIServer(t)

	// Switched off: the page has no section and the list is empty.
	s.cfg.RadianceEnabled = false
	if rec := radianceHTMX(s, "GET", "/api/radiance/instances", nil); rec.Body.Len() != 0 {
		t.Errorf("switched off: %s", rec.Body)
	}
	s.cfg.RadianceEnabled = true

	// No engine: the callout with the setup.sh question.
	s.engine, s.engineErr = nil, errors.New("no container engine socket answered (/run/llama-toolchest/engine.sock: not found)")
	s.inContainerFn = func() bool { return true }
	body := radianceHTMX(s, "GET", "/api/radiance/instances", nil).Body.String()
	for _, want := range []string{"cannot reach the container engine", "engine.sock: not found", "Let llama-toolchest start Radiance containers?", "guides/radiance/#engine-access"} {
		if !strings.Contains(body, want) {
			t.Errorf("engine missing: lacks %q:\n%s", want, body)
		}
	}
}

func TestRadianceTableWithFleet(t *testing.T) {
	s, eng, _ := radianceUIServer(t)
	inst := radiance.Instance{ID: "main", GPUs: []int{0, 1}, Image: "stilldeadcode/radiance:2.4.1", APIKey: "remote-key",
		Models: []radiance.ModelEntry{{Name: "inkling", File: "o--r/inkling.rad", TP: 2, MaxModelLen: 524288}}}
	if _, err := s.radiance.Add(inst); err != nil {
		t.Fatal(err)
	}
	if rec := radianceHTMX(s, "POST", "/api/radiance/instances/main/start", nil); rec.Code != http.StatusOK {
		t.Fatalf("start: %d %s", rec.Code, rec.Body)
	}
	waitRadianceState(t, s, "main", process.StateRunning)
	eng.Emit(s.radianceMgr.Status("main").ContainerID, "W device: no peer-to-peer access between cards 0,1. The collectives exchange through host memory")
	testutil.Eventually(t, func() bool { return s.radianceMgr.Status("main").P2P != "" }, "no P2P state")
	body := radianceHTMX(s, "GET", "/api/radiance/instances", nil).Body.String()
	for _, want := range []string{"<kbd>2.4.1</kbd>", "update available: 2.5.0", `hx-post="/api/radiance/instances/main/update"`, ">Update</button>",
		"Then the instance restarts, and its models unload. Roll back goes back to 2.4.1.", `data-copy="inkling" onclick="copyFromButton(this)"`, "no peer-to-peer", "30.0 GiB", "resident", "cold", ">Stop<", ">Restart<",
		"512K", ">402K usable</small>"} {
		if !strings.Contains(body, want) {
			t.Errorf("table lacks %q:\n%s", want, body)
		}
	}
	if strings.Contains(body, "remote-key") || strings.Contains(body, ">Delete<") {
		t.Errorf("table shows the key or Delete while running:\n%s", body)
	}
	// A loading model says so once; another task shows next to its state.
	if !strings.Contains(body, "<td>loading</td>") || strings.Contains(body, "(loading)") || !strings.Contains(body, "parked <small>(restoring)</small>") {
		t.Errorf("fleet states:\n%s", body)
	}
	// The GPU map shows it as whole GPUs.
	if got := s.radianceReservationAllocations(0); len(got) != 1 || len(got[0].GPUs) != 2 || !got[0].Reserved {
		t.Errorf("GPU map %+v", got)
	}
	// So does the sidebar's map, as a running backend on both cards.
	side := s.sidebarMapData(monitor.Metrics{GPU: []monitor.GPUInfo{{Index: 0, VRAMTotalMiB: 32768}, {Index: 1, VRAMTotalMiB: 32768}}})
	for _, g := range side.GPUs {
		if len(g.Segments) != 1 || g.Segments[0].Kind != sidebarGen || !strings.Contains(g.Segments[0].Title, "Radiance instance, running") {
			t.Errorf("sidebar map GPU %d = %+v, want the running Radiance instance", g.Index, g.Segments)
		}
	}

	// The Add dialog: both GPUs busy, the Hub tags with the newest
	// chosen, Other image, the curated models.
	form := radianceHTMX(s, "GET", "/api/radiance/instances/form", nil).Body.String()
	for _, want := range []string{
		`value="0" class="radiance-gpu" onchange="radianceLimitTP()" disabled`,
		`title="In use by main (Radiance)."`,
		`<option value="2.5.0" selected>2.5.0 (2026-11-29)</option>`,
		`<option value="other">Other image…</option>`,
		`id="radiance-curated-inkling-2-mini"`,
		`Inkling 2 Mini (IQ4R-V4, DFlash2 drafter, vision) (not downloaded)`,
		`o--r/inkling.rad (3 B)`,
		// The curated picker has its own Add; the empty row is apart.
		`<label for="radiance-curated"`,
		`.value)">Add</button>`,
		`onclick="radianceAddEntry('radiance-entry-new')">Add other model</button>`,
		`One instance can serve several models.`,
	} {
		if !strings.Contains(form, want) {
			t.Errorf("form lacks %q", want)
		}
	}
	// The Edit dialog of the running instance keeps its own GPUs on.
	form = radianceHTMX(s, "GET", "/api/radiance/instances/form?id=main", nil).Body.String()
	if !strings.Contains(form, `value="0" class="radiance-gpu" onchange="radianceLimitTP()" checked>`) || strings.Contains(form, "remote-key") {
		t.Errorf("edit form:\n%s", form)
	}
	// The context is in K, with what the cache of the running model holds
	// and no advice to lower it.
	for _, want := range []string{`name="model_context_k" value="512"`, "The model works, for prompts up to 402K"} {
		if !strings.Contains(form, want) {
			t.Errorf("edit form lacks %q", want)
		}
	}
	if strings.Contains(form, "data-k=") {
		t.Errorf("edit form offers a lower context:\n%s", form)
	}
	// The dialog warns about a context over the one that loaded, and not
	// about that one or one within the fit.
	edit := url.Values{"id": {"main"}, "gpu": {"0", "1"}, "model_name": {"inkling"}, "model_file": {"o--r/inkling.rad"},
		"model_tp": {"2"}, "model_context_k": {"1024"}}
	if body := radianceHTMX(s, "POST", "/api/radiance/instances/warnings", edit).Body.String(); !strings.Contains(body, "a context of 1024K is more than the 402K that fits") {
		t.Errorf("no context warning:\n%s", body)
	}
	for _, k := range []string{"512", "402"} {
		edit["model_context_k"] = []string{k}
		if body := radianceHTMX(s, "POST", "/api/radiance/instances/warnings", edit).Body.String(); strings.Contains(body, "a context of") {
			t.Errorf("context warning at %sK:\n%s", k, body)
		}
	}
	// Other settings can change what fits, so the fit is not shown.
	edit["model_tp"] = []string{"1"}
	if body := radianceHTMX(s, "POST", "/api/radiance/instances/warnings", edit).Body.String(); strings.Contains(body, "a context of") {
		t.Errorf("context warning for other settings:\n%s", body)
	}
	s.radianceMgr.Stop("main")
}

func TestRadianceSaveChecksTheConfig(t *testing.T) {
	s, eng, _ := radianceUIServer(t)

	// A clash is refused at once, with the form kept.
	if _, err := s.endpoints.Put(endpoints.Endpoint{ID: "ext", BaseURL: "http://x", Models: []string{"minicpm"}}, false); err != nil {
		t.Fatal(err)
	}
	rec := radianceHTMX(s, "POST", "/api/radiance/instances", radianceForm("2.4.1", "0"))
	if !strings.Contains(rec.Body.String(), "routed to the endpoint ext") || !strings.Contains(rec.Body.String(), `value="inkling"`) {
		t.Errorf("clash: %s", rec.Body)
	}
	s.endpoints.Delete("ext")

	// A config Radiance refuses keeps the dialog open with its message;
	// the image was pulled first.
	eng.CheckExit = 2
	eng.CheckLogs = []string{"E radiance.check.yaml:9: bogus is not a model key"}
	rec = waitRadianceSave(t, s, radianceHTMX(s, "POST", "/api/radiance/instances", radianceForm("2.4.1", "0")))
	if !strings.Contains(rec.Body.String(), "bogus is not a model key") || !strings.Contains(rec.Body.String(), "radiance-edit-form") {
		t.Errorf("failed check: %s", rec.Body)
	}
	if eng.Called("pull stilldeadcode/radiance:2.4.1") != 1 {
		t.Errorf("image not pulled: %v", eng.Calls)
	}
	if _, err := s.radiance.Instance("main"); err == nil {
		t.Error("saved although the check failed")
	}

	// A good config is saved, and the dialog is told to close.
	eng.CheckExit = 0
	rec = waitRadianceSave(t, s, radianceHTMX(s, "POST", "/api/radiance/instances", radianceForm("2.4.1", "0")))
	if !strings.Contains(rec.Header().Get("HX-Trigger"), "radianceFormDone") {
		t.Errorf("done: %v %s", rec.Header(), rec.Body)
	}
	inst, err := s.radiance.Instance("main")
	if err != nil || inst.Image != "stilldeadcode/radiance:2.4.1" || len(inst.Models) != 2 || inst.Models[0].MaxModelLen != 65536 || inst.APIKey == "" {
		t.Fatalf("saved %+v %v", inst, err)
	}
}

func TestRadianceEditRunningInstance(t *testing.T) {
	s, eng, fake := radianceUIServer(t)
	if _, err := s.radiance.Add(radiance.Instance{ID: "main", GPUs: []int{0}, Image: "stilldeadcode/radiance:2.4.1", APIKey: "remote-key",
		Models: []radiance.ModelEntry{{Name: "inkling", File: "o--r/inkling.rad", TP: 1}}}); err != nil {
		t.Fatal(err)
	}
	radianceHTMX(s, "POST", "/api/radiance/instances/main/start", nil)
	waitRadianceState(t, s, "main", process.StateRunning)

	// Only the models change: Radiance reloads.
	rec := waitRadianceSave(t, s, radianceHTMX(s, "PUT", "/api/radiance/instances/main", radianceForm("2.4.1", "0")))
	if !strings.Contains(rec.Body.String(), "Radiance reloaded its config") || !fake.saw("POST /admin/reload") {
		t.Errorf("reload: %s", rec.Body)
	}
	if inst, _ := s.radiance.Instance("main"); inst.APIKey != "remote-key" {
		t.Errorf("key changed: %q", inst.APIKey)
	}

	// The environment changes: asked to restart, and the check ran with it.
	withEnv := radianceForm("2.4.1", "0")
	withEnv["env"] = []string{"RADIANCE_DS41_CHAIN=1\n"}
	rec = waitRadianceSave(t, s, radianceHTMX(s, "PUT", "/api/radiance/instances/main", withEnv))
	if !strings.Contains(rec.Body.String(), "Restart main now to apply? Its models unload.") {
		t.Errorf("env restart question: %s", rec.Body)
	}
	if inst, _ := s.radiance.Instance("main"); !slices.Equal(inst.Env, []string{"RADIANCE_DS41_CHAIN=1"}) {
		t.Errorf("saved env %q", inst.Env)
	}
	if !slices.Contains(eng.CheckEnv, "RADIANCE_DS41_CHAIN=1") {
		t.Errorf("check env %q", eng.CheckEnv)
	}
	if body := radianceHTMX(s, "GET", "/api/radiance/instances/form?id=main", nil).Body.String(); !strings.Contains(body, "RADIANCE_DS41_CHAIN=1\n</textarea>") {
		t.Errorf("dialog does not show the env:\n%s", body)
	}

	// The GPUs change: asked to restart.
	rec = waitRadianceSave(t, s, radianceHTMX(s, "PUT", "/api/radiance/instances/main", radianceForm("2.4.1", "0", "1")))
	if !strings.Contains(rec.Body.String(), "Restart main now to apply? Its models unload.") {
		t.Errorf("restart question: %s", rec.Body)
	}

	// A new image replaces the container, and Roll back returns.
	rec = waitRadianceSave(t, s, radianceHTMX(s, "PUT", "/api/radiance/instances/main", radianceForm("2.5.0", "0", "1")))
	if !strings.Contains(rec.Body.String(), "restarts on stilldeadcode/radiance:2.5.0") {
		t.Errorf("image change: %s", rec.Body)
	}
	waitRadianceState(t, s, "main", process.StateRunning)
	if img := eng.Image(radiance.ContainerName("main")); img != "stilldeadcode/radiance:2.5.0" {
		t.Errorf("container image %q", img)
	}
	if inst, _ := s.radiance.Instance("main"); inst.PrevImage != "stilldeadcode/radiance:2.4.1" {
		t.Errorf("prev image %q", inst.PrevImage)
	}
	if body := radianceHTMX(s, "GET", "/api/radiance/instances", nil).Body.String(); !strings.Contains(body, ">Roll back<") {
		t.Errorf("no Roll back:\n%s", body)
	}
	if rec := radianceHTMX(s, "POST", "/api/radiance/instances/main/rollback", nil); rec.Code != http.StatusOK {
		t.Fatalf("rollback: %d %s", rec.Code, rec.Body)
	}
	inst, _ := s.radiance.Instance("main")
	if inst.Image != "stilldeadcode/radiance:2.4.1" || inst.PrevImage != "stilldeadcode/radiance:2.5.0" {
		t.Errorf("after rollback %+v", inst)
	}
	waitRadianceState(t, s, "main", process.StateRunning)
	if img := eng.Image(radiance.ContainerName("main")); img != "stilldeadcode/radiance:2.4.1" {
		t.Errorf("container image after rollback %q", img)
	}
	s.radianceMgr.Stop("main")
}

// Update moves an instance to the newest Hub tag with the same pull,
// check and save as an edit, then Roll back can go back.
func TestRadianceUpdateImage(t *testing.T) {
	s, eng, _ := radianceUIServer(t)
	if _, err := s.radiance.Add(radiance.Instance{ID: "main", GPUs: []int{0}, Image: "docker.io/stilldeadcode/radiance:2.4.1", APIKey: "remote-key",
		Models: []radiance.ModelEntry{{Name: "inkling", File: "o--r/inkling.rad", TP: 1}}}); err != nil {
		t.Fatal(err)
	}

	// A check that fails opens the form with the error; nothing changes.
	eng.CheckExit = 2
	eng.CheckLogs = []string{"E radiance.check.yaml:9: bogus is not a model key"}
	rec := waitRadianceSave(t, s, radianceHTMX(s, "POST", "/api/radiance/instances/main/update", nil))
	if !strings.Contains(rec.Body.String(), "bogus is not a model key") || !strings.Contains(rec.Body.String(), `<option value="2.5.0" selected>`) {
		t.Errorf("failed check: %s", rec.Body)
	}
	if inst, _ := s.radiance.Instance("main"); inst.Image != "docker.io/stilldeadcode/radiance:2.4.1" || inst.PrevImage != "" {
		t.Errorf("changed although the check failed: %+v", inst)
	}

	// A stopped instance is saved on the new image, keeping its key and
	// registry, and stays stopped.
	eng.CheckExit = 0
	rec = waitRadianceSave(t, s, radianceHTMX(s, "POST", "/api/radiance/instances/main/update", nil))
	if !strings.Contains(rec.Header().Get("HX-Trigger"), "radianceFormDone") {
		t.Errorf("done: %v %s", rec.Header(), rec.Body)
	}
	inst, _ := s.radiance.Instance("main")
	if inst.Image != "docker.io/stilldeadcode/radiance:2.5.0" || inst.PrevImage != "docker.io/stilldeadcode/radiance:2.4.1" || inst.APIKey != "remote-key" {
		t.Errorf("after update %+v", inst)
	}
	if s.radianceActive("main") {
		t.Error("a stopped instance started")
	}

	// On the newest image there is nothing to update.
	if rec := radianceHTMX(s, "POST", "/api/radiance/instances/main/update", nil); rec.Code != http.StatusConflict || !strings.Contains(rec.Body.String(), "already runs the newest image") {
		t.Errorf("newest: %d %s", rec.Code, rec.Body)
	}

	// A running instance restarts on the new image (JSON API).
	radianceHTMX(s, "POST", "/api/radiance/instances/main/rollback", nil)
	radianceHTMX(s, "POST", "/api/radiance/instances/main/start", nil)
	waitRadianceState(t, s, "main", process.StateRunning)
	req := httptest.NewRequest("POST", "/api/radiance/instances/main/update", nil)
	jrec := httptest.NewRecorder()
	s.buildRouter().ServeHTTP(jrec, req)
	if jrec.Code != http.StatusOK || !strings.Contains(jrec.Body.String(), `"image":"docker.io/stilldeadcode/radiance:2.5.0"`) {
		t.Errorf("JSON update: %d %s", jrec.Code, jrec.Body)
	}
	waitRadianceState(t, s, "main", process.StateRunning)
	if img := eng.Image(radiance.ContainerName("main")); img != "docker.io/stilldeadcode/radiance:2.5.0" {
		t.Errorf("container image %q", img)
	}
	s.radianceMgr.Stop("main")
}

func TestRadianceImageWithTag(t *testing.T) {
	for in, want := range map[string]string{
		"stilldeadcode/radiance:2.4.1":           "stilldeadcode/radiance:2.5.0",
		"docker.io/stilldeadcode/radiance:2.4.1": "docker.io/stilldeadcode/radiance:2.5.0",
		"stilldeadcode/radiance":                 "stilldeadcode/radiance:2.5.0",
	} {
		if got := radianceImageWithTag(in, "2.5.0"); got != want {
			t.Errorf("%s: %s", in, got)
		}
	}
}

// A start that fails because the context does not fit still gives the
// fit, read from Radiance's log, and the table names the models.
func TestRadianceFitFromFailedStart(t *testing.T) {
	s, eng, _ := radianceUIServer(t)
	inst := radiance.Instance{ID: "main", GPUs: []int{0}, Image: "stilldeadcode/radiance:2.4.1", APIKey: "remote-key",
		Models: []radiance.ModelEntry{{Name: "inkling2mini", File: "o--r/inkling.rad", TP: 1, MaxModelLen: 262144}}}
	if _, err := s.radiance.Add(inst); err != nil {
		t.Fatal(err)
	}
	// Before any start: the name and context, no fit.
	body := radianceHTMX(s, "GET", "/api/radiance/instances", nil).Body.String()
	if !strings.Contains(body, "<code>inkling2mini</code>") || !strings.Contains(body, ">256K<") || strings.Contains(body, " fits</small>") || strings.Contains(body, ">fits ") {
		t.Errorf("table before a start:\n%s", body)
	}
	if rec := radianceHTMX(s, "POST", "/api/radiance/instances/main/start", nil); rec.Code != http.StatusOK {
		t.Fatalf("start: %d %s", rec.Code, rec.Body)
	}
	waitRadianceState(t, s, "main", process.StateRunning)
	cid := s.radianceMgr.Status("main").ContainerID
	eng.Emit(cid, "I model inkling2mini: loading on card(s) 0")
	eng.Emit(cid, "W one --max-model-len sequence's cache (54.52 GiB) leaves the experts -31501861128 B, short of the 11.58 GiB the pinned host pool cannot hold: raise --host-pool-mib or lower --max-model-len")
	eng.Emit(cid, "  elastic             25.19 GiB   the experts keep what the host pool cannot hold; the cache takes the rest")
	eng.Emit(cid, "    kv cache          25.19 GiB   100% of it -- 1% backing of the worst case (256 sequences all at 262144 tokens): 2.9 full-length")
	eng.ExitCtr(cid, 1)
	waitRadianceState(t, s, "main", process.StateFailed)

	// Radiance's default of 256 sequences fills the card: fewer keep the
	// context.
	body = radianceHTMX(s, "GET", "/api/radiance/instances", nil).Body.String()
	if !strings.Contains(body, "<code>inkling2mini</code>") || !strings.Contains(body, ">needs max-num-seqs 16</small>") {
		t.Errorf("table after the failed start:\n%s", body)
	}
	form := radianceHTMX(s, "GET", "/api/radiance/instances/form?id=main", nil).Body.String()
	if !strings.Contains(form, "256 of them leave too little for a context of 256K") || !strings.Contains(form, `data-seqs="16"`) || strings.Contains(form, "data-k=") {
		t.Errorf("edit form lacks the sequences to use:\n%s", form)
	}

	// A lower context with the same sequences fails too, and the two
	// starts give the exact context that fits.
	inst.Models[0].MaxModelLen = 63 * 1024
	if _, err := s.radiance.Update(inst); err != nil {
		t.Fatal(err)
	}
	if rec := radianceHTMX(s, "POST", "/api/radiance/instances/main/start", nil); rec.Code != http.StatusOK {
		t.Fatalf("second start: %d %s", rec.Code, rec.Body)
	}
	waitRadianceState(t, s, "main", process.StateRunning)
	cid = s.radianceMgr.Status("main").ContainerID
	eng.Emit(cid, "I model inkling2mini: loading on card(s) 0")
	eng.Emit(cid, "W one --max-model-len sequence's cache (14.57 GiB) leaves the experts 10.82 GiB, short of the 11.58 GiB the pinned host pool cannot hold: raise --host-pool-mib or lower --max-model-len")
	eng.Emit(cid, "  elastic             25.39 GiB   the experts keep what the host pool cannot hold; the cache takes the rest")
	eng.Emit(cid, "    kv cache          14.57 GiB   57% of it -- 2% backing of the worst case (256 sequences all at 64512 tokens): 6.0 full-length")
	eng.ExitCtr(cid, 1)
	waitRadianceState(t, s, "main", process.StateFailed)

	body = radianceHTMX(s, "GET", "/api/radiance/instances", nil).Body.String()
	if !strings.Contains(body, "only 59K fits") {
		t.Errorf("table after the second failed start:\n%s", body)
	}
	form = radianceHTMX(s, "GET", "/api/radiance/instances/form?id=main", nil).Body.String()
	if !strings.Contains(form, "Fits up to 59K") || !strings.Contains(form, "Use 59K") {
		t.Errorf("edit form lacks Fits up to 59K:\n%s", form)
	}
}

func TestRadianceWarnings(t *testing.T) {
	s, _, _ := radianceUIServer(t)
	s.testHardware.RAMTotalMiB = 16 * 1024
	form := radianceForm("2.4.1", "0", "1")
	form["model_yaml"] = []string{"host-pool-mib: 12288", ""}
	body := radianceHTMX(s, "POST", "/api/radiance/instances/warnings", form).Body.String()
	for _, want := range []string{"about 20 GiB needed, 16 GiB in this machine", "Each model uses only one of the GPUs"} {
		if !strings.Contains(body, want) {
			t.Errorf("warnings lack %q:\n%s", want, body)
		}
	}
	form = radianceForm("2.4.1", "0")
	if body := radianceHTMX(s, "POST", "/api/radiance/instances/warnings", form).Body.String(); strings.Contains(body, "<li>") {
		t.Errorf("unexpected warnings:\n%s", body)
	}
}

// A curated model that needs a newer release than the image is noted; latest
// and local builds are not checked.
func TestRadianceImageTooOld(t *testing.T) {
	st, _ := radiance.FindCurated("qwen4-35b-a3b")
	for _, c := range []struct {
		image string
		warn  bool
	}{
		{"stilldeadcode/radiance:2.4.1", true},
		{"docker.io/stilldeadcode/radiance:2.5.0", false},
		{"stilldeadcode/radiance:2.6.0", false},
		{"stilldeadcode/radiance:latest", false},
		{"radiance:2.4.1", false},
	} {
		inst := radiance.Instance{Image: c.image, Models: []radiance.ModelEntry{st.Entry}}
		got := radianceImageTooOld(inst)
		if (len(got) > 0) != c.warn {
			t.Errorf("%s: %q", c.image, got)
		}
	}
	other, _ := radiance.FindCurated("minicpm5-2b")
	if got := radianceImageTooOld(radiance.Instance{Image: "stilldeadcode/radiance:2.0.0", Models: []radiance.ModelEntry{other.Entry}}); len(got) > 0 {
		t.Errorf("minicpm5-2b on 2.0.0: %q", got)
	}
}

func TestRadianceFormLeavesOutIGPUs(t *testing.T) {
	s, _, _ := radianceUIServer(t)
	gpus := []monitor.GPUInfo{
		{Index: 0, Name: "RX 9070 XT", Arch: "gfx1201"},
		{Index: 1, Name: "Ryzen iGPU", Arch: "gfx1036", IsIGPU: true},
	}
	s.testGPUReadings = func() []monitor.GPUInfo { return gpus }
	form := radianceHTMX(s, "GET", "/api/radiance/instances/form", nil).Body.String()
	if !strings.Contains(form, "0: RX 9070 XT") || strings.Contains(form, "Ryzen iGPU") {
		t.Errorf("GPU choices:\n%s", form)
	}
}

func TestRadianceImageInfo(t *testing.T) {
	day := time.Date(2026, 11, 29, 0, 0, 0, 0, time.UTC)
	tags := []containerapi.Tag{{Name: "2.5.0", Updated: day}, {Name: "2.4.1", Updated: day.AddDate(0, 0, -1)}}
	for _, c := range []struct{ image, label, update string }{
		{"stilldeadcode/radiance:2.4.1", "2.4.1", "2.5.0"},
		{"docker.io/stilldeadcode/radiance:2.5.0", "2.5.0", ""},
		{"stilldeadcode/radiance:old", "old", ""},
		{"radiance:2.4.1", "radiance:2.4.1", ""},
	} {
		if label, update := radianceImageInfo(c.image, tags); label != c.label || update != c.update {
			t.Errorf("%s: %q %q", c.image, label, update)
		}
	}
}

// A parked or cold model of a running instance gets a load button on the
// Available Models card. It posts to the instance's load action, which
// asks Radiance to load the model and answers at once.
func TestRadianceLoadFromCard(t *testing.T) {
	s, _, fake := radianceUIServer(t)
	inst := radiance.Instance{ID: "main", GPUs: []int{0, 1}, Image: "stilldeadcode/radiance:2.4.1", APIKey: "remote-key",
		Models: []radiance.ModelEntry{{Name: "inkling", File: "o--r/inkling.rad", TP: 2}, {Name: "minicpm", File: "o--r/minicpm.rad", TP: 1}}}
	if _, err := s.radiance.Add(inst); err != nil {
		t.Fatal(err)
	}
	// A stopped instance's model cannot be loaded from the card.
	if rec := radianceHTMX(s, "POST", "/api/radiance/instances/main/load?model=minicpm", nil); rec.Code != http.StatusConflict || !strings.Contains(rec.Body.String(), "is not running") {
		t.Errorf("load on a stopped instance: %d %s", rec.Code, rec.Body)
	}
	if rec := radianceHTMX(s, "POST", "/api/radiance/instances/main/start", nil); rec.Code != http.StatusOK {
		t.Fatalf("start: %d %s", rec.Code, rec.Body)
	}
	waitRadianceState(t, s, "main", process.StateRunning)
	t.Cleanup(func() { s.radianceMgr.Stop("main") })

	rows := map[string]availableModelRow{}
	for _, g := range s.otherModelGroups(context.Background()) {
		for _, r := range g.Rows {
			rows[r.PublicName] = r
		}
	}
	if r := rows["inkling"]; r.State != "loaded" || !r.NoLoad || r.LoadURL != "" {
		t.Errorf("resident row = %+v", r)
	}
	if r := rows["minicpm"]; r.State != "" || r.NoLoad || r.LoadURL != "/api/radiance/instances/main/load?model=minicpm" {
		t.Errorf("cold row = %+v", r)
	}

	if rec := radianceHTMX(s, "POST", "/api/radiance/instances/main/load?model=nope", nil); rec.Code != http.StatusConflict || !strings.Contains(rec.Body.String(), `no model "nope"`) {
		t.Errorf("load of an unknown model: %d %s", rec.Code, rec.Body)
	}
	if rec := radianceHTMX(s, "POST", "/api/radiance/instances/main/load?model=minicpm", nil); rec.Code != http.StatusAccepted {
		t.Fatalf("load: %d %s", rec.Code, rec.Body)
	}
	testutil.Eventually(t, func() bool { return fake.saw("POST /admin/models/minicpm/load") },
		"Radiance was not asked to load minicpm")
}

func TestRadianceChangedModels(t *testing.T) {
	a := radiance.ModelEntry{Name: "a", File: "o--r/a.rad", TP: 1, MaxModelLen: 65536}
	b := radiance.ModelEntry{Name: "b", File: "o--r/b.rad", TP: 1}
	old := radiance.Instance{ID: "main", GPUs: []int{0}, Models: []radiance.ModelEntry{a, b}}

	now := old
	now.Models = []radiance.ModelEntry{{Name: "a", File: "o--r/a.rad", TP: 1, MaxModelLen: 131072}, b}
	if got := radianceChangedModels(old, now); !slices.Equal(got, []string{"a"}) {
		t.Errorf("context change: %v", got)
	}
	now.Models = []radiance.ModelEntry{a}
	if got := radianceChangedModels(old, now); !slices.Equal(got, []string{"b"}) {
		t.Errorf("removed model: %v", got)
	}
	now.Models = []radiance.ModelEntry{a, b}
	now.ExtraYAML = "memory:\n  queue-reserve: 2\n"
	if got := radianceChangedModels(old, now); !slices.Equal(got, []string{"a", "b"}) {
		t.Errorf("YAML change: %v", got)
	}
	if got := radianceChangedModels(radiance.Instance{}, old); got != nil {
		t.Errorf("new instance: %v", got)
	}
}

// Only a new file or a removed model drops a model's capabilities; a
// context or YAML change keeps them.
func TestRadianceReplacedModels(t *testing.T) {
	a := radiance.ModelEntry{Name: "a", File: "o--r/a.rad", TP: 1}
	b := radiance.ModelEntry{Name: "b", File: "o--r/b.rad", TP: 1}
	old := radiance.Instance{ID: "main", GPUs: []int{0}, Models: []radiance.ModelEntry{a, b}}

	now := old
	now.ExtraYAML = "memory:\n  queue-reserve: 2\n"
	now.Models = []radiance.ModelEntry{{Name: "a", File: "o--r/a.rad", TP: 1, MaxModelLen: 131072}, b}
	if got := radianceReplacedModels(old, now); got != nil {
		t.Errorf("context and YAML change: %v", got)
	}
	now.Models = []radiance.ModelEntry{{Name: "a", File: "o--r/other.rad", TP: 1}}
	if got := radianceReplacedModels(old, now); !slices.Equal(got, []string{"a", "b"}) {
		t.Errorf("new file and removed model: %v", got)
	}
}

// PUT from the JSON API applies the change as the dialog does: a running
// instance reloads its config, and the answer says so.
func TestRadianceJSONEditReloads(t *testing.T) {
	s, _, fake := radianceUIServer(t)
	if _, err := s.radiance.Add(radiance.Instance{ID: "main", GPUs: []int{0}, Image: "stilldeadcode/radiance:2.4.1", APIKey: "remote-key",
		Models: []radiance.ModelEntry{{Name: "inkling", File: "o--r/inkling.rad", TP: 1}}}); err != nil {
		t.Fatal(err)
	}
	radianceHTMX(s, "POST", "/api/radiance/instances/main/start", nil)
	waitRadianceState(t, s, "main", process.StateRunning)

	body := `{"gpus":[0],"image":"stilldeadcode/radiance:2.4.1",
		"models":[{"name":"inkling","file":"o--r/inkling.rad","tp":1,"max_model_len":131072}]}`
	rec := radianceAPI(s, "PUT", "/api/radiance/instances/main", body)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"message":"Saved. Radiance reloaded its config."`) {
		t.Errorf("PUT: %d %s", rec.Code, rec.Body)
	}
	if !fake.saw("POST /admin/reload") {
		t.Error("no reload")
	}
	if inst, _ := s.radiance.Instance("main"); inst.APIKey != "remote-key" || inst.Models[0].MaxModelLen != 131072 {
		t.Errorf("saved %+v", inst)
	}

	// The GPUs change: saved, and the answer asks for a restart.
	body = strings.Replace(body, `"gpus":[0]`, `"gpus":[0,1]`, 1)
	rec = radianceAPI(s, "PUT", "/api/radiance/instances/main", body)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "Restart the instance to apply the change.") {
		t.Errorf("GPU change: %d %s", rec.Code, rec.Body)
	}
}

// Secret-looking Env values are masked in the JSON API and the dialog,
// and an edit that sends the masked line back keeps the stored value.
func TestRadianceEnvSecretsMasked(t *testing.T) {
	s, _, _ := radianceUIServer(t)
	if _, err := s.radiance.Add(radiance.Instance{ID: "main", GPUs: []int{0}, Image: "stilldeadcode/radiance:2.4.1", APIKey: "remote-key",
		Env:    []string{"HF_TOKEN=hf_secret", "RADIANCE_DS41_CHAIN=1"},
		Models: []radiance.ModelEntry{{Name: "inkling", File: "o--r/inkling.rad", TP: 1}}}); err != nil {
		t.Fatal(err)
	}
	masked := "HF_TOKEN=" + config.EnvSecretMask
	for name, body := range map[string]string{
		"list":   radianceAPI(s, "GET", "/api/radiance/instances", "").Body.String(),
		"dialog": radianceHTMX(s, "GET", "/api/radiance/instances/form?id=main", nil).Body.String(),
	} {
		if strings.Contains(body, "hf_secret") || !strings.Contains(body, masked) || !strings.Contains(body, "RADIANCE_DS41_CHAIN=1") {
			t.Errorf("%s does not mask the env:\n%s", name, body)
		}
	}

	// The dialog sends the masked line back with a changed plain line.
	form := radianceForm("2.4.1", "0")
	form["env"] = []string{masked + "\nRADIANCE_DS41_CHAIN=0\n"}
	waitRadianceSave(t, s, radianceHTMX(s, "PUT", "/api/radiance/instances/main", form))
	if inst, _ := s.radiance.Instance("main"); !slices.Equal(inst.Env, []string{"HF_TOKEN=hf_secret", "RADIANCE_DS41_CHAIN=0"}) {
		t.Errorf("dialog save env %q", inst.Env)
	}

	// The JSON API does the same, and its answer is masked too.
	body := `{"gpus":[0],"image":"stilldeadcode/radiance:2.4.1","env":["` + masked + `"],
		"models":[{"name":"inkling","file":"o--r/inkling.rad","tp":1}]}`
	rec := radianceAPI(s, "PUT", "/api/radiance/instances/main", body)
	if rec.Code != http.StatusOK || strings.Contains(rec.Body.String(), "hf_secret") || !strings.Contains(rec.Body.String(), masked) {
		t.Errorf("PUT: %d %s", rec.Code, rec.Body)
	}
	if inst, _ := s.radiance.Instance("main"); !slices.Equal(inst.Env, []string{"HF_TOKEN=hf_secret"}) {
		t.Errorf("JSON save env %q", inst.Env)
	}
}

// An edit with a field the form cannot read shows the dialog again with
// the reason and saves nothing; the instance lookup must not hide it.
func TestRadianceEditReportsFormError(t *testing.T) {
	s, _, _ := radianceUIServer(t)
	if _, err := s.radiance.Add(radiance.Instance{ID: "main", GPUs: []int{0}, Image: "stilldeadcode/radiance:2.4.1",
		Models: []radiance.ModelEntry{{Name: "inkling", File: "o--r/inkling.rad", TP: 1}}}); err != nil {
		t.Fatal(err)
	}
	form := radianceForm("2.5.0", "0")
	form["idle_stop_min"] = []string{"soon"}
	body := radianceHTMX(s, "PUT", "/api/radiance/instances/main", form).Body.String()
	if !strings.Contains(body, "is not a number of minutes") {
		t.Errorf("no form error in the dialog:\n%s", body)
	}
	if inst, _ := s.radiance.Instance("main"); inst.Image != "stilldeadcode/radiance:2.4.1" {
		t.Errorf("saved despite the error: image %q", inst.Image)
	}
}
