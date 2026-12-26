package api

import (
	"context"
	"errors"
	"fmt"
	"html"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/tmac1973/llama-toolchest/internal/basalt"
	"github.com/tmac1973/llama-toolchest/internal/models"
	"github.com/tmac1973/llama-toolchest/internal/monitor"
	"github.com/tmac1973/llama-toolchest/internal/process"
	"github.com/tmac1973/llama-toolchest/internal/testutil"
)

// page sends a request as the Server page does, and wants the status code
// and each text in the answer.
func (r *basaltRig) page(t *testing.T, method, path string, form url.Values, code int, texts ...string) *httptest.ResponseRecorder {
	t.Helper()
	return r.htmx(t, method, "/api/basalt/instances"+path, form, code, texts...)
}

// htmx is page for any address.
func (r *basaltRig) htmx(t *testing.T, method, path string, form url.Values, code int, texts ...string) *httptest.ResponseRecorder {
	t.Helper()
	rec := httptest.NewRecorder()
	r.buildRouter().ServeHTTP(rec, htmxReq(method, path, form))
	if rec.Code != code {
		t.Fatalf("%s %s: %d %s\nwant %d", method, path, rec.Code, rec.Body, code)
	}
	body := html.UnescapeString(rec.Body.String())
	for _, text := range texts {
		if !strings.Contains(body, text) {
			t.Fatalf("%s %s has no %q:\n%s", method, path, text, body)
		}
	}
	if strings.Contains(body, "remote-key") {
		t.Errorf("%s %s shows the API key:\n%s", method, path, body)
	}
	return rec
}

var (
	basaltTemplate   = regexp.MustCompile(`(?s)<template.*?</template>`)
	basaltFormField  = regexp.MustCompile(`(?s)<input ([^>]*)>|<select ([^>]*)>(.*?)</select>|<textarea ([^>]*)>(.*?)</textarea>`)
	basaltFieldAttr  = regexp.MustCompile(`([\w-]+)="([^"]*)"`)
	basaltPickedText = regexp.MustCompile(`<option value="([^"]*)"[^>]* selected`)
	basaltFirstText  = regexp.MustCompile(`<option value="([^"]*)"`)
	basaltSavePoll   = regexp.MustCompile(`hx-get="/api/basalt/instances(/save/[0-9a-f]+)"`)
)

// submitted is what a browser sends for the dialog in page: the fields as
// they are shown, without the template of a new row.
func submitted(t *testing.T, page string) url.Values {
	t.Helper()
	form := url.Values{}
	for _, m := range basaltFormField.FindAllStringSubmatch(basaltTemplate.ReplaceAllString(page, ""), -1) {
		attrs := map[string]string{}
		for _, a := range basaltFieldAttr.FindAllStringSubmatch(m[1]+m[2]+m[4], -1) {
			attrs[a[1]] = html.UnescapeString(a[2])
		}
		switch {
		case m[2] != "":
			picked := basaltPickedText.FindStringSubmatch(m[3])
			if picked == nil {
				picked = basaltFirstText.FindStringSubmatch(m[3])
			}
			if picked != nil {
				form.Add(attrs["name"], html.UnescapeString(picked[1]))
			}
		case m[4] != "":
			// A browser sends line ends as CR LF.
			form.Add(attrs["name"], strings.ReplaceAll(html.UnescapeString(m[5]), "\n", "\r\n"))
		case attrs["type"] == "checkbox":
			if strings.HasSuffix(m[1], " checked") {
				form.Add(attrs["name"], "on")
			}
		default:
			form.Add(attrs["name"], attrs["value"])
		}
	}
	return form
}

// save sends the dialog, follows the progress to its end, and gives the
// last answer.
func (r *basaltRig) save(t *testing.T, method, path string, form url.Values, texts ...string) *httptest.ResponseRecorder {
	t.Helper()
	rec := r.page(t, method, path, form, http.StatusOK)
	testutil.Eventually(t, func() bool {
		poll := basaltSavePoll.FindStringSubmatch(rec.Body.String())
		if poll == nil {
			return true
		}
		rec = r.page(t, "GET", poll[1], nil, http.StatusOK)
		return false
	}, "the save never ended")
	for _, text := range texts {
		if body := html.UnescapeString(rec.Body.String()); !strings.Contains(body, text) {
			t.Fatalf("the save ended without %q:\n%s", text, body)
		}
	}
	return rec
}

func TestBasaltFormKeepsEveryField(t *testing.T) {
	r := newBasaltRig(t)
	r.inContainerFn = func() bool { return false }
	r.eng.SelfOK = false
	r.cfg.GenPortStart, r.cfg.GenPortCount = 42100, 10

	form := submitted(t, r.page(t, "GET", "/form", nil, http.StatusOK, "Add instance", basalt.DefaultImage).Body.String())
	for name, want := range map[string]string{"image": basalt.DefaultImage, "model_context_k": "32", "model_vision": "off", "model_file": "", "gpu": "0", "port": ""} {
		if got := form.Get(name); got != want {
			t.Errorf("a new form has %s = %q, want %q", name, got, want)
		}
	}
	want := basalt.Instance{
		ID: "main", GPU: 1, Port: 42105, Image: "basalt:1", AutoStart: true, IdleStopMin: 15,
		ExtraJSON: "{\n  \"engine\": {\"resident-budget-gib\": 24}\n}",
		Models: []basalt.ModelEntry{
			{Name: "qwen4", File: "q4.basalt", MaxContext: 100001, KV: "int8", Vision: basalt.VisionCPU, ExtraJSON: "{\n  \"max-running\": 4}"},
			{Name: "gemma", File: "gemma.basalt", Vision: basalt.VisionOff},
			// Only the JSON API leaves the image input out.
			{Name: "other", File: "other.basalt"},
		},
	}
	form = url.Values{
		"id": {"main"}, "gpu": {"1"}, "port": {"42105"}, "image": {"other"}, "image_other": {" basalt:1 "}, "auto_start": {"on"}, "idle_stop_min": {"15"},
		"extra_json": {want.ExtraJSON},
		"model_name": {"qwen4", "gemma", "other"}, "model_file": {"q4.basalt", "gemma.basalt", "other.basalt"},
		"model_context_k": {"97.6572265625", "", ""}, "model_kv": {"int8", "", ""}, "model_vision": {"cpu", "off", ""},
		"model_json": {want.Models[0].ExtraJSON, "", ""}, "model_curated": {"", "", ""},
	}
	check := func(when string) {
		t.Helper()
		got, err := r.basalt.Instance("main")
		if err != nil {
			t.Fatal(err)
		}
		if got.APIKey == "" {
			t.Errorf("%s: no API key", when)
		}
		got.APIKey = ""
		if fmt.Sprintf("%+v", got) != fmt.Sprintf("%+v", want) {
			t.Errorf("%s:\n%+v\nwant\n%+v", when, got, want)
		}
	}
	rec := r.save(t, "POST", "", form, "Saved.")
	if trigger := rec.Header().Get("HX-Trigger"); !strings.Contains(trigger, "basaltFormDone") || !strings.Contains(trigger, "basaltInstancesChanged") {
		t.Errorf("HX-Trigger = %q", trigger)
	}
	check("after the add")

	before, _ := r.basalt.Instance("main")
	edit := r.page(t, "GET", "/form?id=main", nil, http.StatusOK, "Save changes")
	if strings.Contains(edit.Body.String(), "hx-confirm") {
		t.Error("the form of a stopped instance asks before it saves")
	}
	r.save(t, "PUT", "/main", submitted(t, edit.Body.String()), "Saved.")
	check("after an edit that changes nothing")
	if after, _ := r.basalt.Instance("main"); after.APIKey != before.APIKey {
		t.Error("the edit changed the API key")
	}
}

// A refusal, by toolchest at once or by Basalt later, shows the dialog
// again with all that was typed.
func TestBasaltFormShowsRefusals(t *testing.T) {
	r := newBasaltRig(t)
	form := url.Values{
		"id": {"main"}, "gpu": {"1"}, "image": {"other"}, "image_other": {"basalt:1"}, "idle_stop_min": {"15"}, "extra_json": {`{"engine": {"nope": 1}}`},
		"model_name": {"qwen4", "gemma"}, "model_file": {"q4.basalt", "gemma.basalt"}, "model_context_k": {"128", "x64"},
		"model_kv": {"int8", ""}, "model_vision": {"dynamic", "off"}, "model_json": {`{"max-running": 4}`, ""}, "model_curated": {"", ""},
	}
	same := func(rec *httptest.ResponseRecorder) {
		t.Helper()
		got := submitted(t, rec.Body.String())
		for name, vals := range form {
			if !slices.Equal(got[name], vals) {
				t.Errorf("the form shown again has %s = %q, want %q", name, got[name], vals)
			}
		}
	}
	refused := func(name string, vals []string, text string) {
		t.Helper()
		old := form[name]
		form[name] = vals
		same(r.page(t, "POST", "", form, http.StatusOK, text, `id="basalt-edit-form"`))
		form[name] = old
	}
	refused("model_context_k", []string{"128", "x64"}, `Model gemma: context "x64" is not a number of K tokens`)
	form.Set("model_context_k", "128")
	form.Add("model_context_k", "")
	refused("idle_stop_min", []string{"soon"}, `soon`)
	refused("model_name", []string{"qwen4", "qwen4"}, `Model name "qwen4" is used twice`)
	refused("model_json", []string{`{"max-running": 4`, ""}, "Model qwen4: ")
	refused("model_json", []string{`{"kv": "int8"}`, ""}, "use the KV cache field")
	if r.checks != 0 {
		t.Errorf("Basalt checked %d configs that toolchest refuses", r.checks)
	}

	r.eng.Mu.Lock()
	r.refuse = "nope is not a setting"
	r.eng.Mu.Unlock()
	rec := r.save(t, "POST", "", form, "nope is not a setting", "Add instance")
	same(rec)
	if trigger := rec.Header().Get("HX-Trigger"); trigger != "basaltSaveFailed" {
		t.Errorf("HX-Trigger = %q", trigger)
	}
	if len(r.basalt.Instances()) != 0 {
		t.Error("a refused instance was stored")
	}
	r.page(t, "GET", "/save/0123", nil, http.StatusNotFound, "no longer known")
}

func TestBasaltFormFillsTestedPack(t *testing.T) {
	r := newBasaltRig(t)
	c := basalt.CuratedModels()[0]
	// A file of the pack's size that takes no disk space.
	path := filepath.Join(basalt.ModelsDir(r.cfg.ModelsPath()), c.File)
	if err := os.WriteFile(path, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Truncate(path, c.SizeBytes); err != nil {
		t.Skip("no sparse files here:", err)
	}
	r.page(t, "GET", "/form", nil, http.StatusOK, fmt.Sprintf(
		`<option value="%s" data-curated="%s" data-name="%s" data-context="%d" data-kv="%s" data-vision="%s">`,
		c.File, c.ID, c.Entry.Name, c.Entry.MaxContext/1024, c.Entry.KV, c.Entry.Vision))
}

func TestBasaltFormGPUs(t *testing.T) {
	r := newBasaltRig(t)
	r.run(t, "main", basaltMainJSON)
	r.call(t, "POST", "", strings.Replace(basaltOtherJSON, `"gpu":0`, `"gpu":1`, 1), http.StatusCreated, "")

	body := r.page(t, "GET", "/form", nil, http.StatusOK, "in use by main (Basalt)").Body.String()
	if strings.Contains(body, `<option value="2"`) {
		t.Error("the form offers a GPU that is not Blackwell")
	}
	// Its own use is no use by something else, and saving asks first.
	body = r.page(t, "GET", "/form?id=main", nil, http.StatusOK, `hx-confirm="Save the changes? main runs now.`).Body.String()
	if strings.Contains(body, "in use by") {
		t.Errorf("main's form says that its own GPU is in use:\n%s", body)
	}
	r.page(t, "GET", "/form?id=nope", nil, http.StatusNotFound)

	// The GPU of an instance is not there any more.
	r.testGPUReadings = func() []monitor.GPUInfo { return []monitor.GPUInfo{{Index: 0, Arch: basaltArch}} }
	r.page(t, "GET", "/form?id=two", nil, http.StatusOK, `<option value="1" selected>1 (not found)`)
}

// When the instance does not start again after a save, the dialog stays
// open with the reason.
func TestBasaltSaveThatDoesNotStartAgain(t *testing.T) {
	r := newBasaltRig(t)
	r.run(t, "main", basaltMainJSON)
	form := submitted(t, r.page(t, "GET", "/form?id=main", nil, http.StatusOK).Body.String())
	form["model_kv"][0] = "nvfp4"
	r.eng.OnCall = func(_ context.Context, call string) error {
		if strings.HasPrefix(call, "network ") {
			return errors.New("the engine is busy")
		}
		return nil
	}
	rec := r.save(t, "PUT", "/main", form, "Saved, but the instance did not start again: ", "the engine is busy")
	if trigger := rec.Header().Get("HX-Trigger"); trigger != "basaltInstancesChanged" {
		t.Errorf("HX-Trigger = %q", trigger)
	}
	if inst, _ := r.basalt.Instance("main"); inst.Models[0].KV != "nvfp4" {
		t.Errorf("stored: %+v", inst.Models[0])
	}
}

func TestBasaltSettingsURL(t *testing.T) {
	const page = "/docs/configuration/index.md"
	for image, want := range map[string]string{
		"ghcr.io/tmac1973/basalt:0.11.0": "v0.11.0", "localhost:5000/basalt": "main", "localhost:5000/basalt:1.2.3": "v1.2.3",
		"basalt:mine": "main", "basalt": "main",
	} {
		if got := basaltSettingsURL(image); got != "https://github.com/jesdga95/basalt/blob/"+want+page {
			t.Errorf("%s: %s, want the page of %s", image, got, want)
		}
	}
}

func TestBasaltSectionRow(t *testing.T) {
	r := newBasaltRig(t)
	r.page(t, "GET", "", nil, http.StatusOK, "No Basalt instances yet")
	r.call(t, "POST", "", strings.Replace(basaltMainJSON, `"gpu":0,`, `"gpu":0,"idle_stop_min":5,`, 1), http.StatusCreated, "")
	r.page(t, "GET", "", nil, http.StatusOK, "stopped", "wakes on request", "idle stop 5 min", "128K", "default context", ">Start<", ">Delete<")

	if rec := r.page(t, "POST", "/main/start", nil, http.StatusOK, "main"); rec.Header().Get("HX-Trigger") != "basaltInstancesChanged" {
		t.Errorf("start: HX-Trigger = %q", rec.Header().Get("HX-Trigger"))
	}
	r.wait(t, "main", process.StateRunning)
	const inRAM, onDisk = "GiB in RAM", "GiB on disk"
	row := func(metrics string, want, wantNot []string) {
		t.Helper()
		r.fake.mu.Lock()
		r.fake.metrics = metrics
		r.fake.mu.Unlock()
		body := r.page(t, "GET", "", nil, http.StatusOK, append(want, `data-instance-running="true"`, "14.6 GiB VRAM", "96K", "loaded", "unloaded", ">Stop<", ">Restart<")...).Body.String()
		for _, text := range append(wantNot, ">Delete<", ">Start<") {
			if strings.Contains(body, text) {
				t.Errorf("metrics %s: the row has %q", metrics, text)
			}
		}
	}
	row(`{"engine":{"ram_experts_mib":16054,"spill":null}}`, []string{"15.7 GiB in RAM"}, []string{onDisk})
	row(`{"engine":{"ram_experts_mib":11344,"spill":{"experts":1200,"total":10240,"bytes":4939212390}}}`,
		[]string{"11.1 GiB in RAM", "4.6 GiB on disk", "Basalt reads it from the disk"}, nil)
	row(`{"engine":{}}`, nil, []string{inRAM, onDisk})
	row(``, nil, []string{inRAM, onDisk})
	row(`not JSON`, nil, []string{inRAM, onDisk})

	// Nothing loaded: no memory.
	r.fake.setList(strings.Replace(basaltListed, `"loaded"`, `"failed"`, 1))
	r.endpointProber.Forget("basalt:main")
	if body := r.page(t, "GET", "", nil, http.StatusOK, ">failed<").Body.String(); strings.Contains(body, "GiB VRAM") {
		t.Error("the row shows memory with no model loaded")
	}

	r.page(t, "POST", "/main/lock", nil, http.StatusOK, ">locked<", ">Unlock<")
	r.page(t, "DELETE", "/main", nil, http.StatusConflict)
	r.page(t, "POST", "/main/stop", nil, http.StatusOK, "stopped")
	r.page(t, "DELETE", "/main", nil, http.StatusOK, "No Basalt instances yet")
}

func TestBasaltSectionWithoutEngine(t *testing.T) {
	r := newBasaltRig(t)
	r.engine = nil
	r.page(t, "GET", "", nil, http.StatusOK, basaltEngineNeeded)
}

func TestBasaltTab(t *testing.T) {
	r := newBasaltRig(t)
	tab := func() engineTab { return findTab(t, r.engineTabs(), tabBasalt) }
	if got := tab(); got.Label != "Basalt" || got.State != engineStopped || got.Count != "0 / 0" {
		t.Errorf("tab with no instance = %+v", got)
	}
	r.run(t, "main", basaltMainJSON)
	if got := tab(); got.State != engineRunning || got.Count != "1 / 1" || got.Summary != "1 of 1 running" || got.Models != 2 {
		t.Errorf("tab with a running instance = %+v", got)
	}
	parts := []string{`id="panel-basalt"`, `id="basalt-form-dialog"`, `/static/basalt-form.js`}
	page := serverPage(t, r.Server)
	for _, part := range parts {
		if !strings.Contains(page, part) {
			t.Errorf("the Server page has no %s", part)
		}
	}

	// Its models are in Available Models, with a load icon for the one
	// that is not loaded.
	r.endpointProber.Forget("basalt:main")
	groups := r.otherModelGroups(context.Background())
	if len(groups) != 1 || groups[0].TabID != tabBasalt || len(groups[0].Rows) != 2 {
		t.Fatalf("groups = %+v", groups)
	}
	for _, row := range groups[0].Rows {
		want := ""
		if row.PublicName == "gemma" {
			want = "/api/basalt/instances/main/load?model=gemma"
		}
		if row.LoadURL != want {
			t.Errorf("%s: LoadURL = %q, want %q", row.PublicName, row.LoadURL, want)
		}
	}

	hidden := func(why string) {
		t.Helper()
		page := serverPage(t, r.Server)
		for _, part := range parts {
			if strings.Contains(page, part) {
				t.Errorf("%s: the Server page has %s", why, part)
			}
		}
		if body := r.page(t, "GET", "", nil, http.StatusOK).Body.String(); strings.TrimSpace(body) != "" {
			t.Errorf("%s: the list is %s", why, body)
		}
	}
	blackwell := r.testGPUReadings
	r.testGPUReadings = func() []monitor.GPUInfo { return []monitor.GPUInfo{{Arch: "sm_89"}} }
	r.testHardware = &models.Hardware{}
	hidden("no Blackwell GPU")
	r.testGPUReadings = blackwell
	r.cfg.BasaltEnabled = false
	hidden("switched off")
}

// TestBasaltFormJS runs web/jstest/basalt_form_test.js against
// web/static/basalt-form.js.
//
// Skipped when node isn't installed. `make js-test` runs it.
func TestBasaltFormJS(t *testing.T) {
	runNodeTest(t, map[string]string{
		"basalt-form.js": mustRead(t, filepath.Join("..", "..", "web", "static", "basalt-form.js")),
		"dom.js":         jsTestFile(t, "dom.js"),
		"run.js":         jsTestFile(t, "basalt_form_test.js"),
	})
}
