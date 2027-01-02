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
	"reflect"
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
	"github.com/tmac1973/llama-toolchest/internal/radconvert"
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
		"model_yaml": {"", ""},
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
	if !strings.Contains(body, `<td data-label="State">loading</td>`) || strings.Contains(body, "(loading)") || !strings.Contains(body, "parked <small>(restoring)</small>") {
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
	// chosen, Other image, the model files.
	form := radianceHTMX(s, "GET", "/api/radiance/instances/form", nil).Body.String()
	for _, want := range []string{
		`value="0" class="radiance-gpu" onchange="radianceGPUsChanged()" disabled`,
		`title="In use by main (Radiance)."`,
		`<option value="2.5.0" selected>2.5.0 (2026-11-29)</option>`,
		`<option value="other">Other image…</option>`,
		`o--r/inkling.rad (3 B)`,
		`onclick="radianceAddEntry()">Add model</button>`,
		`One instance can serve several models.`,
	} {
		if !strings.Contains(form, want) {
			t.Errorf("form lacks %q", want)
		}
	}
	if strings.Contains(form, "curated") || strings.Contains(form, "No Radiance models on the disk") {
		t.Errorf("form:\n%s", form)
	}
	// The Edit dialog of the running instance keeps its own GPUs on.
	form = radianceHTMX(s, "GET", "/api/radiance/instances/form?id=main", nil).Body.String()
	if !strings.Contains(form, `value="0" class="radiance-gpu" onchange="radianceGPUsChanged()" checked>`) || strings.Contains(form, "remote-key") {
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

// A model that no plugin of the image loads is refused at every save, and
// the instance stays as it is.
func TestRadianceSaveNeedsAPlugin(t *testing.T) {
	const refusal = "No plugin of %s can load inkling: it needs one for mistrallarge5 at ktq."
	s, eng, _ := radianceUIServer(t)
	eng.Images["stilldeadcode/radiance:2.4.1"] = true
	eng.PluginsLogs = radiancetest.PluginLines("mistrallarge5 @ (unquantised), mistrallarge5 @ ktq")
	radiancetest.WriteRadFile(t, s.cfg.ModelsPath(), "o--r/inkling.rad", "mistrallarge5", "ktq")

	// The image has the plugin: saved, and started.
	rec := waitRadianceSave(t, s, radianceHTMX(s, "POST", "/api/radiance/instances", radianceForm("2.4.1", "0")))
	if !strings.Contains(rec.Header().Get("HX-Trigger"), "radianceFormDone") {
		t.Fatalf("a model with a plugin: %s", rec.Body)
	}
	stored, _ := s.radiance.Instance("main")
	stored.APIKey = "remote-key" // the fake server's
	stored, err := s.radiance.Update(stored)
	if err != nil {
		t.Fatal(err)
	}
	radianceHTMX(s, "POST", "/api/radiance/instances/main/start", nil)
	waitRadianceState(t, s, "main", process.StateRunning)
	cid := s.radianceStatus("main").ContainerID

	// The next release does not have it.
	eng.PluginsLogs = radiancetest.PluginLines("mistrallarge5 @ (unquantised)")
	check := func(what string) {
		t.Helper()
		if now, _ := s.radiance.Instance("main"); !reflect.DeepEqual(now, stored) {
			t.Errorf("%s changed the instance: %+v", what, now)
		}
		if st := s.radianceStatus("main"); st.State != process.StateRunning || st.ContainerID != cid {
			t.Errorf("%s changed the container: %+v", what, st)
		}
	}

	want := fmt.Sprintf(refusal, "stilldeadcode/radiance:2.5.0")
	rec = waitRadianceSave(t, s, radianceHTMX(s, "PUT", "/api/radiance/instances/main", radianceForm("2.5.0", "0")))
	if body := rec.Body.String(); !strings.Contains(body, want+" There are plugins for mistrallarge5 (unquantised). The radiance-ktq plugin set") || !strings.Contains(body, "radiance-edit-form") {
		t.Errorf("dialog:\n%s", body)
	}
	check("the dialog")

	rec = waitRadianceSave(t, s, radianceHTMX(s, "POST", "/api/radiance/instances/main/update", nil))
	if !strings.Contains(rec.Body.String(), want) {
		t.Errorf("Update:\n%s", rec.Body)
	}
	check("Update")

	// Under another name too, and no folder is left for that name.
	body := strings.NewReplacer(`"main"`, `"big"`, "radiance:1", "stilldeadcode/radiance:2.5.0").Replace(radianceMainJSON)
	if rec := radianceAPI(s, "PUT", "/api/radiance/instances/main", body); rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), want) {
		t.Errorf("JSON PUT: %d %s", rec.Code, rec.Body)
	}
	check("the JSON PUT")
	if _, err := os.Stat(radiance.ConfigDir(s.cfg.DataDir, "big")); !os.IsNotExist(err) {
		t.Errorf("big has a folder (%v)", err)
	}
}

func TestRadianceImageWithTag(t *testing.T) {
	for in, want := range map[string]string{
		"stilldeadcode/radiance:2.4.1":           "stilldeadcode/radiance:2.5.0",
		"docker.io/stilldeadcode/radiance:2.4.1": "docker.io/stilldeadcode/radiance:2.5.0",
		"stilldeadcode/radiance":                 "stilldeadcode/radiance:2.5.0",
		"docker.io/stilldeadcode/radiance@sha256:d6271c8935f69d95fac8a3d15a3087d7880fc9c75740492ee23438087c17be4e": "docker.io/stilldeadcode/radiance:2.5.0",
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

// The dialog says before a save which model has no plugin.
func TestRadianceWarnsOfAMissingPlugin(t *testing.T) {
	s, eng, _ := radianceUIServer(t)
	eng.PluginsLogs = radiancetest.PluginLines("mistrallarge5 @ (unquantised)")
	radiancetest.WriteRadFile(t, s.cfg.ModelsPath(), "o--r/inkling.rad", "mistrallarge5", "ktq")
	const want = "<li><small>No plugin of stilldeadcode/radiance:2.4.1 can load inkling: it needs one for mistrallarge5 at ktq."
	warned := func(change func(url.Values)) bool {
		t.Helper()
		form := radianceForm("2.4.1", "0")
		if change != nil {
			change(form)
		}
		rec := radianceHTMX(s, "POST", "/api/radiance/instances/warnings", form)
		if rec.Code != http.StatusOK {
			t.Fatalf("%d %s", rec.Code, rec.Body)
		}
		return strings.Contains(rec.Body.String(), want)
	}

	if warned(nil) || eng.Called("pull ") != 0 {
		t.Error("an image that is not pulled was checked")
	}
	eng.Images["stilldeadcode/radiance:2.4.1"] = true
	if !warned(nil) || !warned(nil) {
		t.Error("no note about the model")
	}
	// Nothing runs for a form that cannot be saved, or while Radiance is
	// off, and the first answer is kept.
	if warned(func(f url.Values) { f["id"] = []string{"../x"} }) {
		t.Error("a form with a bad name was checked")
	}
	s.cfg.RadianceEnabled = false
	if warned(nil) {
		t.Error("checked while Radiance is off")
	}
	if n := len(eng.PluginsRuns); n != 1 {
		t.Errorf("%d runs of rad-info, want 1", n)
	}
	if _, err := os.Stat(radiance.ConfigDir(s.cfg.DataDir, "main")); !os.IsNotExist(err) {
		t.Errorf("a config folder was made (%v)", err)
	}
}

// Without a model on the disk, the dialog says where to get one. Each row
// asks for the settings of its model card, also one that an older version
// stored with the ID of a curated model.
func TestRadianceFormModelRows(t *testing.T) {
	s, _, _ := radianceUIServer(t)
	rec := radianceAPI(s, "POST", "/api/radiance/instances",
		`{"id":"old","gpus":[1],"image":"radiance:1","models":[{"name":"mini","file":"o--r/inkling.rad","tp":1,"starter":"minicpm5-2b"}]}`)
	if rec.Code != http.StatusCreated || strings.Contains(rec.Body.String(), "starter") {
		t.Fatalf("add: %d %s", rec.Code, rec.Body)
	}
	if raw, err := os.ReadFile(radiance.StorePath(s.cfg.DataDir)); err != nil || strings.Contains(string(raw), "starter") {
		t.Errorf("stored: %v\n%s", err, raw)
	}
	const card = `class="radiance-card" hx-get="/api/radiance/models/card"`
	const none = `No Radiance models on the disk. <a href="/models/browse#radiance"`
	form := func() string {
		return radianceHTMX(s, "GET", "/api/radiance/instances/form?id=old", nil).Body.String()
	}
	// The row, and the one that Add model copies.
	if body := form(); strings.Count(body, card) != 2 || strings.Contains(body, none) {
		t.Errorf("form:\n%s", body)
	}
	if err := os.RemoveAll(s.radModelsDir()); err != nil {
		t.Fatal(err)
	}
	if body := form(); strings.Count(body, card) != 2 || !strings.Contains(body, none) {
		t.Errorf("form without models on the disk:\n%s", body)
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

// Radiance refuses a reload that changes one of these, so toolchest asks
// for a restart. Everything else is reloaded.
func TestRadianceNeedsRestart(t *testing.T) {
	base := radiance.Instance{ID: "main", GPUs: []int{0}, Models: []radiance.ModelEntry{{Name: "a", File: "o--r/a.rad", TP: 1}},
		ExtraYAML: "server: {kernels: 'a,b'}\nscheduler: {keepalive: 10s}\nmemory: {host-mib: 1, host-floor-mib: 2, card-headroom-mib: 3, queue-reserve: 4, gpu-headroom-mib: 5}\n"}
	for change, want := range map[[2]string]bool{
		{"'a,b'", "'b,a'"}:                                        true,
		{"server: {kernels: 'a,b'}\n", ""}:                        true,
		{"'a,b'", "[a, b]"}:                                       false, // the same list
		{"keepalive: 10s", "keepalive: 20s"}:                      true,
		{"host-mib: 1", "host-mib: 9"}:                            true,
		{"host-floor-mib: 2", "host-floor-mib: 9"}:                true,
		{"card-headroom-mib: 3", "card-headroom-mib: 9"}:          true,
		{"queue-reserve: 4, ", ""}:                                true,
		{"gpu-headroom-mib: 5", "gpu-headroom-mib: 9"}:            false,
		{"keepalive: 10s", "keepalive: 10s, load-timeout: 9s"}:    false,
		{"memory:", "plugin-options: {ds41: {tail: 1}}\nmemory:"}: false,
	} {
		now := base
		now.ExtraYAML = strings.Replace(base.ExtraYAML, change[0], change[1], 1)
		if now.ExtraYAML == base.ExtraYAML {
			t.Fatalf("%q is not in the YAML", change[0])
		}
		if got := radianceNeedsRestart(base, now); got != want {
			t.Errorf("%q to %q: %v, want %v", change[0], change[1], got, want)
		}
	}
}

// The dialog's Use these: the answer has the merged text and what was done.
// Nothing is stored.
func TestRadianceMergeSettings(t *testing.T) {
	s, _, _ := radianceUIServer(t)
	merge := func(yours, env, card string) (int, string) {
		t.Helper()
		req := httptest.NewRequest("POST", "/api/radiance/instances/merge-settings",
			strings.NewReader(url.Values{"extra_yaml": {yours}, "env": {env}, "card_yaml": {card}}.Encode()))
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		rec := httptest.NewRecorder()
		s.buildRouter().ServeHTTP(rec, req)
		return rec.Code, strings.TrimSpace(rec.Body.String())
	}
	const card = "scheduler:\n  load-timeout: 1800s\nserver:\n  kernels: libr4d\n"
	for _, tc := range []struct {
		yours, env, card string
		code             int
		want             string
	}{
		{"scheduler:\n  load-timeout: 3600s", "", card, 200,
			`{"yaml":"scheduler:\n  load-timeout: 3600s\nserver:\n  kernels: libr4d\n","added":["server.kernels"],"kept":[{"key":"scheduler.load-timeout","yours":"3600s","card":"1800s"}]}`},
		{card, "", card, 200, `{"yaml":"scheduler:\n  load-timeout: 1800s\nserver:\n  kernels: libr4d\n","added":[],"kept":[]}`},
		{"", "# mine\nRADIANCE_KERNELS = glm\r\n", "server:\n  kernels: libr4d\n", 200,
			`{"yaml":"","added":[],"kept":[{"key":"RADIANCE_KERNELS","yours":" glm","card":"libr4d"}]}`},
		{"a: 1\na: 2", "", card, 400, `"error":"the Instance YAML cannot be read: `},
		{"", strings.Repeat("x", 64<<10+1), card, 400, `{"error":"the Environment may not be longer than 64 KiB"}`},
	} {
		if code, body := merge(tc.yours, tc.env, tc.card); code != tc.code || !strings.Contains(body, tc.want) {
			t.Errorf("%.40q: %d %s, want %d %s", tc.yours, code, body, tc.code, tc.want)
		}
	}
	if n := len(s.radiance.Instances()); n != 0 {
		t.Errorf("%d instances stored", n)
	}
}

// The dialog's notes have those about the kernel order, and a save does not
// refuse it.
func TestRadianceWarnsOfAKernelOrder(t *testing.T) {
	s, eng, _ := radianceUIServer(t)
	eng.PluginsLogs = append(radiancetest.PluginLines("mistrallarge5 @ ktq"),
		"  2 libr4d           0.5.0    kernels        668 kernel(s), 207 schema(s), built for gfx1201", "     /opt/radiance/share/radiance/kernels/libr4d.so")
	form := radianceForm("2.4.1", "0")
	form["extra_yaml"] = []string{"server: {kernels: 'libhalo,libr4d'}"}
	const want = "<li><small>The kernel order names libhalo. This image does not have it.</small></li>"
	notes := func() string {
		return radianceHTMX(s, "POST", "/api/radiance/instances/warnings", form).Body.String()
	}
	if body := notes(); strings.Contains(body, "kernel order") {
		t.Errorf("an image that is not pulled:\n%s", body)
	}
	eng.Images["stilldeadcode/radiance:2.4.1"] = true
	if body := notes(); !strings.Contains(body, want) {
		t.Errorf("notes lack %q:\n%s", want, body)
	}
	if rec := waitRadianceSave(t, s, radianceHTMX(s, "POST", "/api/radiance/instances/", form)); strings.Contains(rec.Body.String(), "radiance-edit-form") {
		t.Errorf("not saved:\n%s", rec.Body)
	}
	form["extra_yaml"] = []string{"server: {kernels: libr4d}"}
	if body := notes(); strings.Contains(body, "kernel order") {
		t.Errorf("a library that is there:\n%s", body)
	}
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

func TestRadianceFormPrefillFromConvertJob(t *testing.T) {
	s, _, _ := radianceUIServer(t)
	s.initRadConvert(s.cfg.DataDir)
	t.Cleanup(s.radConvertRunner.Stop)

	temp := 0.7
	_ = s.radConvert.AddJob(radconvert.Job{
		ID:                 "conv-handoff",
		Image:              "stilldeadcode/radiance:2.4.1",
		OutputSlug:         "gemma4-31b",
		OutputRelPath:      "local--gemma4-31b/gemma4-31b-iq4r.rad",
		PlannedHostPoolMiB: 16384,
		Target:             radconvert.TargetSpec{TP: 2, TargetContextTokens: 65536, KVCacheDType: "i8"},
		ServeHints:         &radconvert.ServeHints{Temperature: &temp},
		Status:             radconvert.JobStatusCompleted,
	})

	rec := httptest.NewRecorder()
	s.handleRadianceForm(rec, httptest.NewRequest("GET", "/api/radiance/instances/form?convert_job=conv-handoff", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("code=%d body=%s", rec.Code, rec.Body.String())
	}
	body := rec.Body.String()
	for _, want := range []string{"gemma4-31b", "local--gemma4-31b/gemma4-31b-iq4r.rad", "max-num-seqs: 8", "host-pool-mib: 16384", "kv-cache-dtype: i8", "temp: 0.7"} {
		if !strings.Contains(body, want) {
			t.Errorf("prefilled form missing %q", want)
		}
	}
}

func TestRadianceFormAppendToExistingFromConvertJob(t *testing.T) {
	s, _, _ := radianceUIServer(t)
	s.initRadConvert(s.cfg.DataDir)
	t.Cleanup(s.radConvertRunner.Stop)

	if _, err := s.radiance.Add(radiance.Instance{
		ID:    "radiance-llm",
		Image: "stilldeadcode/radiance:2.12.0",
		GPUs:  []int{0, 1},
		Models: []radiance.ModelEntry{{
			Name: "qwen4-35b-a3b",
			File: "qwen/qwen4.rad",
			TP:   2,
		}},
	}); err != nil {
		t.Fatalf("add existing instance: %v", err)
	}
	_ = s.radConvert.AddJob(radconvert.Job{
		ID:            "conv-append",
		Image:         "stilldeadcode/radiance:2.13.0",
		OutputSlug:    "liquidai-lfm3-1.7b",
		OutputRelPath: "local--liquidai-lfm3-1.7b/liquidai-lfm3-1.7b-iq8r.rad",
		Target:        radconvert.TargetSpec{TP: 1, TargetContextTokens: 262144, KVCacheDType: "i8"},
		Status:        radconvert.JobStatusCompleted,
	})

	rec := httptest.NewRecorder()
	s.handleRadianceForm(rec, httptest.NewRequest("GET", "/api/radiance/instances/form?id=radiance-llm&convert_job=conv-append", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("code=%d body=%s", rec.Code, rec.Body.String())
	}
	body := rec.Body.String()
	for _, want := range []string{"radiance-llm", "qwen4-35b-a3b", "liquidai-lfm3-1.7b", "local--liquidai-lfm3-1.7b/liquidai-lfm3-1.7b-iq8r.rad", "kv-cache-dtype: i8"} {
		if !strings.Contains(body, want) {
			t.Errorf("edit form missing %q", want)
		}
	}
}

func TestRadianceModelCardLocalConverted(t *testing.T) {
	s, _, _ := radianceUIServer(t)
	s.initRadConvert(s.cfg.DataDir)
	t.Cleanup(s.radConvertRunner.Stop)

	// Fail if Hugging Face is ever queried for a local--* model.
	s.radianceCardFake = func(_ context.Context, url string) ([]byte, error) {
		t.Fatalf("unexpected Hugging Face request for local converted model: %s", url)
		return nil, nil
	}

	rel := "local--liquidai-lfm3-1.7b/liquidai-lfm3-1.7b-iq8r.rad"
	_ = os.MkdirAll(filepath.Join(s.radModelsDir(), "local--liquidai-lfm3-1.7b"), 0o755)
	_ = s.radConvert.AddJob(radconvert.Job{
		ID:             "conv-local-card",
		OutputSlug:     "liquidai-lfm3-1.7b",
		OutputFilename: "liquidai-lfm3-1.7b-iq8r.rad",
		OutputRelPath:  rel,
		Target:         radconvert.TargetSpec{TP: 1, TargetContextTokens: 262144, KVCacheDType: "i8"},
		Status:         radconvert.JobStatusCompleted,
	})

	req := httptest.NewRequest("POST", "/api/radiance/models/card", strings.NewReader("model_file="+rel))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	rec := httptest.NewRecorder()
	s.handleRadianceModelCard(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("code=%d body=%s", rec.Code, rec.Body.String())
	}
	body := rec.Body.String()
	for _, want := range []string{"From local conversion.", "Publisher's settings: TP 1, 256K", "Extra YAML", "Use these", "kv-cache-dtype: i8"} {
		if !strings.Contains(body, want) {
			t.Errorf("local card settings missing %q in:\n%s", want, body)
		}
	}
	if strings.Contains(body, "could not be read") {
		t.Errorf("unexpected HF error in local card response:\n%s", body)
	}
}

func TestRadianceRenameInstanceStoppedAndRunning(t *testing.T) {
	s, eng, _ := radianceUIServer(t)
	eng.Images["stilldeadcode/radiance:2.4.1"] = true

	inst, err := s.radiance.Add(radiance.Instance{
		ID:     "old-name",
		GPUs:   []int{0},
		Image:  "stilldeadcode/radiance:2.4.1",
		APIKey: "remote-key",
		Models: []radiance.ModelEntry{{
			Name:        "inkling",
			File:        "o--r/inkling.rad",
			TP:          1,
			MaxModelLen: 65536,
		}},
	})
	if err != nil {
		t.Fatal(err)
	}
	// Seed a cached context fit and an old config dir to verify migration & cleanup.
	s.radianceKeepFit(inst, inst.Models[0], radiance.Fit{Model: "inkling", Tokens: 131072, Context: 65536, Loaded: true})
	if err := radiance.SaveConfig(s.cfg.DataDir, "old-name", []byte("cards: [0]\n")); err != nil {
		t.Fatal(err)
	}

	// 1. Rename stopped instance via HTMX form PUT.
	form := radianceForm("2.4.1", "0")
	form["id"] = []string{"new-name"}
	form["model_name"] = []string{"inkling"}
	form["model_file"] = []string{"other"}
	form["model_file_other"] = []string{"o--r/inkling.rad"}
	form["model_context_k"] = []string{"64"}
	rec := radianceHTMX(s, "PUT", "/api/radiance/instances/old-name", form)
	if rec.Code != http.StatusOK {
		t.Fatalf("rename PUT code=%d body=%s", rec.Code, rec.Body.String())
	}
	doneBody := waitRadianceSave(t, s, rec).Body.String()
	if !strings.Contains(doneBody, "Renamed old-name to new-name") {
		t.Errorf("expected rename message, got:\n%s", doneBody)
	}
	renamed, err := s.radiance.Instance("new-name")
	if err != nil {
		t.Fatalf("renamed instance missing: %v", err)
	}
	if renamed.APIKey != inst.APIKey {
		t.Errorf("API key changed across rename")
	}
	if _, err := s.radiance.Instance("old-name"); err == nil {
		t.Errorf("old instance ID still in store")
	}
	if _, err := os.Stat(radiance.ConfigDir(s.cfg.DataDir, "old-name")); !os.IsNotExist(err) {
		t.Errorf("old config dir still exists: %v", err)
	}
	if fit := s.radianceFits.get(renamed, renamed.Models[0]); fit.Tokens != 131072 {
		t.Errorf("cached fit did not migrate: got %+v", fit)
	}

	// 2. Refuses rename to an already existing instance name (409 on JSON PUT).
	if _, err := s.radiance.Add(radiance.Instance{
		ID:     "taken",
		GPUs:   []int{1},
		Image:  "stilldeadcode/radiance:2.4.1",
		Models: []radiance.ModelEntry{{Name: "other", File: "o--r/other.rad", TP: 1}},
	}); err != nil {
		t.Fatal(err)
	}
	clashBody := `{"id":"taken","gpus":[0],"image":"stilldeadcode/radiance:2.4.1","models":[{"name":"inkling","file":"o--r/inkling.rad","tp":1}]}`
	req := httptest.NewRequest("PUT", "/api/radiance/instances/new-name", strings.NewReader(clashBody))
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	s.buildRouter().ServeHTTP(w, req)
	if w.Code != http.StatusConflict {
		t.Errorf("duplicate rename status=%d, want 409; body=%s", w.Code, w.Body.String())
	}

	// 3. Rename via JSON PUT while the instance is running stops the old container and starts the new one.
	if err := s.startRadianceAsync(context.Background(), "new-name"); err != nil {
		t.Fatalf("startRadianceAsync: %v", err)
	}
	waitRadianceState(t, s, "new-name", process.StateRunning)

	renameBody := `{"id":"renamed-live","gpus":[0],"image":"stilldeadcode/radiance:2.4.1","models":[{"name":"inkling","file":"o--r/inkling.rad","tp":1,"max_model_len":65536}]}`
	req2 := httptest.NewRequest("PUT", "/api/radiance/instances/new-name", strings.NewReader(renameBody))
	req2.Header.Set("Content-Type", "application/json")
	w2 := httptest.NewRecorder()
	s.buildRouter().ServeHTTP(w2, req2)
	if w2.Code != http.StatusOK {
		t.Fatalf("live rename status=%d body=%s", w2.Code, w2.Body.String())
	}
	waitRadianceState(t, s, "renamed-live", process.StateRunning)
	if s.radianceActive("new-name") {
		t.Errorf("old container new-name still active after live rename")
	}
}

// An instance that the user stopped stays stopped under its new name: no
// request wakes it. A deleted one leaves no mark for the next instance
// with its name.
func TestRadianceStoppedByUserFollowsTheName(t *testing.T) {
	s, _, _ := radianceUIServer(t)
	body := strings.Replace(radianceMainJSON, `"gpus":[0],`, `"gpus":[0],"idle_stop_min":5,`, 1)
	call := func(method, path, body string, code int) {
		t.Helper()
		if rec := radianceAPI(s, method, "/api/radiance/instances"+path, body); rec.Code != code {
			t.Fatalf("%s %s: %d %s, want %d", method, path, rec.Code, rec.Body, code)
		}
	}
	call("POST", "", body, http.StatusCreated)
	call("POST", "/main/start", "", http.StatusAccepted)
	waitRadianceState(t, s, "main", process.StateRunning)
	call("POST", "/main/stop", "", http.StatusOK)

	call("PUT", "/main", strings.Replace(body, `"main"`, `"big"`, 1), http.StatusOK)
	if !s.wholeUse.stoppedByUser("radiance:big") || s.wholeUse.stoppedByUser("radiance:main") {
		t.Error("the user's stop did not go with the new name")
	}
	rec := proxyPost(s, "/v1/chat/completions", `{"model":"inkling","messages":[]}`)
	if rec.Code != http.StatusServiceUnavailable || s.radianceActive("big") {
		t.Errorf("a request woke the renamed instance: %d %s", rec.Code, rec.Body)
	}

	call("DELETE", "/big", "", http.StatusNoContent)
	if s.wholeUse.stoppedByUser("radiance:big") {
		t.Error("the user's stop outlives the instance")
	}
}

// A save that fails after its check answers with the status code of its
// reason: 409 for a name taken meanwhile and for a store that is not
// saved, 404 for an instance deleted meanwhile, 400 for a refused config.
func TestRadianceSaveStatusCodes(t *testing.T) {
	s, eng, _ := radianceUIServer(t)
	add := func(id, model string) {
		t.Helper()
		if _, err := s.radiance.Add(radiance.Instance{ID: id, GPUs: []int{0}, Image: "stilldeadcode/radiance:2.4.1", APIKey: "remote-key",
			Models: []radiance.ModelEntry{{Name: model, File: "o--r/inkling.rad", TP: 1}}}); err != nil {
			t.Fatal(err)
		}
	}
	add("main", "inkling")
	put := func(id, image string, code int, text string) {
		t.Helper()
		body := fmt.Sprintf(`{"id":%q,"gpus":[0],"image":%q,"models":[{"name":"inkling","file":"o--r/inkling.rad","tp":1}]}`, id, image)
		rec := radianceAPI(s, "PUT", "/api/radiance/instances/main", body)
		if rec.Code != code || !strings.Contains(rec.Body.String(), text) {
			t.Errorf("save as %s on %s: %d %s, want %d with %q", id, image, rec.Code, rec.Body, code, text)
		}
	}
	// during runs f while the image of a save is pulled.
	during := func(f func()) {
		eng.OnCall = func(_ context.Context, call string) error {
			if strings.HasPrefix(call, "pull ") {
				f()
			}
			return nil
		}
	}

	eng.CheckExit = 2
	put("main", "radiance:refused", http.StatusBadRequest, "Radiance refused the config")
	eng.CheckExit = 0
	during(func() { add("big", "other") })
	put("big", "radiance:2", http.StatusConflict, "name already in use")
	during(func() {
		if err := s.radiance.Delete("main"); err != nil {
			t.Error(err)
		}
	})
	put("main", "radiance:3", http.StatusNotFound, "not found")
	eng.OnCall = nil

	// A store file of a newer version is read, and not written.
	storeRadianceInstance(t, s, "main")
	path := radiance.StorePath(s.cfg.DataDir)
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(strings.Replace(string(data), `"schema_version": 1`, `"schema_version": 99`, 1)), 0o600); err != nil {
		t.Fatal(err)
	}
	s.radiance = radiance.Load(s.cfg.DataDir)
	put("main", "radiance:1", http.StatusConflict, "")

	// The Hub cannot be read: that is not the client's fault.
	s.radianceTagsFn = func(context.Context) ([]containerapi.Tag, error) { return nil, errors.New("no route to host") }
	storeRadianceInstance(t, s, "main")
	inst, _ := s.radiance.Instance("main")
	inst.Image = "stilldeadcode/radiance:2.4.1"
	if _, err := s.radiance.Update(inst); err != nil {
		t.Fatal(err)
	}
	rec := radianceAPI(s, "POST", "/api/radiance/instances/main/update", "")
	if rec.Code != http.StatusBadGateway || !strings.Contains(rec.Body.String(), "no route to host") {
		t.Errorf("update without tags: %d %s", rec.Code, rec.Body)
	}
}
