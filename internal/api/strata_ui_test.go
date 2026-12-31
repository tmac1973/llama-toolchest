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
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/tmac1973/llama-toolchest/internal/models"
	"github.com/tmac1973/llama-toolchest/internal/monitor"
	"github.com/tmac1973/llama-toolchest/internal/process"
	"github.com/tmac1973/llama-toolchest/internal/strata"
	"github.com/tmac1973/llama-toolchest/internal/testutil"
)

// page sends a request for the Strata tab, as the Server page does.
func (r *strataRig) page(method, path string, form url.Values, code int, texts ...string) *httptest.ResponseRecorder {
	r.t.Helper()
	return pageAnswer(r.t, r.Server, method, "/api/strata"+path, form, code, texts...)
}

func (r *strataRig) pageText(path string, texts ...string) string {
	r.t.Helper()
	return html.UnescapeString(r.page("GET", path, nil, http.StatusOK, texts...).Body.String())
}

func (r *strataRig) save(method, path string, form url.Values, texts ...string) *httptest.ResponseRecorder {
	r.t.Helper()
	return pageSave(r.t, r.Server, method, "/api/strata/instances"+path, form, texts...)
}

func (r *strataRig) without(t *testing.T, body string, texts ...string) {
	t.Helper()
	for _, text := range texts {
		if strings.Contains(body, text) {
			t.Errorf("the page has %q:\n%s", text, body)
		}
	}
}

// library puts models in the registry, by their file, and scans them.
func (r *strataRig) library(files ...string) {
	r.t.Helper()
	for _, f := range files {
		r.registry.Add(&models.Model{ID: f, ModelID: "o/" + f, Filename: filepath.Base(f), FilePath: filepath.Join(r.cfg.ModelsPath(), f), Arch: "qwen36"})
	}
	await(r.t, r.scanStrataLibrary())
}

// The keys of the rig's models in the form.
const (
	qwenKey    = "qwen3.6-35b-a3b/UD-Q4:q/qwen.gguf"
	glimmerKey = "glimmer/Q4:g/glimmer.gguf"
	noTableKey = "qwen3.6-35b-a3b/UD-Q4:t/no-table.gguf"
	noDraftKey = "qwen3.6-35b-a3b/UD-Q4:o/no-draft.gguf"
	nemoKey    = "nemochonk/Compact:strata/nemo.strata"
)

// nemoTokenizer are the files that nemo.strata needs beside it.
var nemoTokenizer = []string{"tekken.json", "tokenizer.json", "chat_template.jinja", "generation_config.json"}

// addForm is the Add dialog, filled in for a model.
func (r *strataRig) addForm(id, key, name string) url.Values {
	r.t.Helper()
	form := submitted(r.t, r.page("GET", "/instances/form", nil, http.StatusOK, "Add instance").Body.String())
	form.Set("id", id)
	form.Set("model", key)
	form.Set("model_name", name)
	return form
}

func TestStrataFormKeepsEveryField(t *testing.T) {
	r := newStrataRig(t)
	r.library("q/qwen.gguf", "g/glimmer.gguf")
	// The projector goes with the model, as the registry has it.
	if err := r.registry.SetConfig("q/qwen.gguf", &models.ModelConfig{MmprojPath: filepath.Join(r.cfg.ModelsPath(), "q/mmproj-F16.gguf")}); err != nil {
		t.Fatal(err)
	}
	r.library()

	form := submitted(t, r.page("GET", "/instances/form", nil, http.StatusOK).Body.String())
	for name, want := range map[string]string{
		"gpu": "0", "image": strataImage, "model": "", "context": "65536", "parallel": "1", "vision": "no", "draft": "on", "auto_start": "",
		"kv": "", "setup_args": "", "env": "", "idle_stop_min": "",
	} {
		if got := form.Get(name); got != want {
			t.Errorf("a new form has %s = %q, want %q", name, got, want)
		}
	}
	form = url.Values{
		"id": {"main"}, "gpu": {"1"}, "image": {"other"}, "image_other": {" localhost/strata:mine "}, "model": {qwenKey}, "model_name": {"qwen"},
		"context": {"131072"}, "parallel": {"3"}, "vision": {"cpu"}, "auto_start": {"on"}, "idle_stop_min": {"15"}, "kv": {"int8"},
		"setup_args": {"--vram-reserve-mib 1024"}, "env": {"STRATA_ONE=1\r\n\r\n STRATA_TWO=a b \r\n"},
	}
	r.eng.Mu.Lock()
	r.eng.Images["localhost/strata:mine"] = true
	r.eng.Mu.Unlock()
	want := strata.Instance{
		ID: "main", GPUs: []int{1}, Image: "localhost/strata:mine", AutoStart: true, IdleStopMin: 15,
		SetupArgs: "--vram-reserve-mib 1024", Env: []string{"STRATA_ONE=1", "STRATA_TWO=a b"},
		Model: strata.Model{Name: "qwen", Family: "qwen3.6-35b-a3b", Build: "UD-Q4", Context: 131072, Parallel: 3, Vision: strata.VisionCPU,
			KV: "int8", NoDraft: true, Files: []strata.File{
				{Path: "q/qwen.gguf", Size: 1000, Role: strata.RoleModel}, {Path: "q/mmproj-F16.gguf", Size: 1000, Role: strata.RoleImage}}},
	}
	check := func(when string) {
		t.Helper()
		got := r.instance("main")
		if got.APIKey == "" || got.Model.Prepared == "" {
			t.Errorf("%s: no key or no prepared files: %+v", when, got)
		}
		got.APIKey, got.Model.Prepared = "", ""
		if fmt.Sprintf("%+v", got) != fmt.Sprintf("%+v", want) {
			t.Errorf("%s:\n%+v\nwant\n%+v", when, got, want)
		}
	}
	rec := r.save("POST", "", form, "Saved.")
	if trigger := rec.Header().Get("HX-Trigger"); trigger != "strataInstancesChanged, strataFormDone" {
		t.Errorf("HX-Trigger = %q", trigger)
	}
	check("after the add")

	before, setups := r.instance("main"), 0
	setups, _ = r.counts()
	edit := r.page("GET", "/instances/form?id=main", nil, http.StatusOK, "Save changes", "This instance has the prepared files of this model.", "<details open>").Body.String()
	r.without(t, edit, "hx-confirm=\"Save")
	r.save("PUT", "/main", submitted(t, edit), "Saved.")
	check("after an edit that changes nothing")
	if after := r.instance("main"); after.APIKey != before.APIKey {
		t.Error("the edit changed the API key")
	}
	if now, _ := r.counts(); now != setups {
		t.Error("an edit that changes nothing prepares the model again")
	}

	// A context that is not in the list, as the API can set it.
	r.call("PUT", "/instances/main", strataJSON("main", 1, "qwen", "q/qwen.gguf", "", `,"context":100000`), http.StatusOK, "")
	form = submitted(t, r.page("GET", "/instances/form?id=main", nil, http.StatusOK, "100000 tokens").Body.String())
	if form.Get("context") != "100000" || form.Get("draft") != "on" || form.Get("vision") != "no" {
		t.Errorf("the form has %v", form)
	}
	// The API leaves out the number of requests, and the form has 1. That is
	// no change of the model.
	r.add(strataJSON("api", 1, "api", "g/glimmer.gguf", "", ""))
	setups, _ = r.counts()
	r.save("PUT", "/api", submitted(t, r.page("GET", "/instances/form?id=api", nil, http.StatusOK).Body.String()), "Saved.")
	if now, _ := r.counts(); now != setups || r.instance("api").Model.Parallel != 1 {
		t.Errorf("%d setups for the same settings: %+v", now-setups, r.instance("api"))
	}

	// Image input without an image file is off.
	form = r.addForm("two", glimmerKey, "two")
	form.Set("vision", "gpu")
	r.save("POST", "", form, "Saved.")
	if got := r.instance("two").Model.Vision; got != strata.VisionOff {
		t.Errorf("image input %q without an image file", got)
	}
}

// A refusal, by toolchest at once or by Strata later, shows the dialog again
// with all that was typed.
func TestStrataFormShowsRefusals(t *testing.T) {
	r := newStrataRig(t)
	r.library("q/qwen.gguf", "g/glimmer.gguf")
	form := url.Values{
		"id": {"main"}, "gpu": {"1"}, "image": {strataNewImage}, "image_other": {""}, "model": {glimmerKey}, "model_name": {"mine"},
		"context": {"32768"}, "parallel": {"2"}, "vision": {"no"}, "draft": {"on"}, "idle_stop_min": {"15"}, "kv": {"int8"},
		"setup_args": {"--vram-reserve-mib 1024"}, "env": {"STRATA_ONE=1"},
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
	refused := func(name, value, text string) {
		t.Helper()
		old := form[name]
		form.Set(name, value)
		same(r.page("POST", "/instances", form, http.StatusOK, text, `id="strata-edit-form"`))
		form[name] = old
	}
	refused("idle_stop_min", "soon", `soon`)
	refused("parallel", "many", `Requests at the same time "many" is not a number`)
	refused("parallel", "17", "requests at once must be 1 to 16")
	refused("setup_args", "--host 0.0.0.0", "--host may not be set: llama-toolchest sets it")
	refused("env", "HOME=/", "only variables that start with STRATA_ are allowed")
	refused("model", "", "Choose a model")
	// The list for this GPU does not have this image, so the field for
	// another one has it.
	form.Set("image", "other")
	refused("image_other", strataAMDImage, "is for the Radeon RX 9000 series")
	form.Set("image", strataNewImage)
	form.Set("model", "gone/x:y.gguf")
	r.page("POST", "/instances", form, http.StatusOK, "Choose a model")
	form.Set("model", glimmerKey)
	if setups, _ := r.counts(); setups != 0 {
		t.Errorf("Strata prepared %d models that toolchest refuses", setups)
	}

	r.eng.Mu.Lock()
	r.setupFails = "unknown KV format int8"
	r.eng.Mu.Unlock()
	rec := r.save("POST", "", form, "unknown KV format int8", "Add instance", "Show output", "[OK] model files")
	same(rec)
	if trigger := rec.Header().Get("HX-Trigger"); trigger != "strataSaveFailed" {
		t.Errorf("HX-Trigger = %q", trigger)
	}
	if len(r.strata.Instances()) != 0 {
		t.Error("a refused instance was stored")
	}
	r.page("GET", "/instances/save/0123", nil, http.StatusNotFound, "no longer known")
}

// A draft model with another quantization than the one Strata names is
// enough, so the dialog does not call it missing.
func TestStrataMissingRows(t *testing.T) {
	b := strata.Build{
		Files:   []strata.File{{Path: "g/glimmer.gguf", Role: strata.RoleModel}, {Path: "g/dflash-Q4_K_M.gguf", Role: strata.RoleDraft}},
		Missing: []strata.MissingFile{{Name: "dflash-Q4_K.gguf", Role: strata.RoleDraft, Optional: true}, {Name: "mmproj.gguf", Role: strata.RoleImage, Optional: true}},
	}
	texts := func() (out []string) {
		for _, row := range strataMissingRows(b) {
			out = append(out, row.Text)
		}
		return out
	}
	if got, want := texts(), []string{"No image input: mmproj.gguf is not there."}; !slices.Equal(got, want) {
		t.Errorf("with another draft model: %q, want %q", got, want)
	}
	b.Files = b.Files[:1]
	if got := texts(); len(got) != 2 || !strings.HasPrefix(got[0], "No draft model: dflash-Q4_K.gguf") {
		t.Errorf("without a draft model: %q", got)
	}
	// A file that Strata needs is always named.
	b.Missing = []strata.MissingFile{{Name: "part2.gguf", Role: strata.RoleModel}}
	if got := texts(); len(got) != 1 || !strings.HasPrefix(got[0], "Missing: part2.gguf") {
		t.Errorf("a second model file: %q", got)
	}

	// Where each file can come from: a tested build, the repo that Strata
	// names, or nowhere. The tokenizer files of a tested build are one row.
	ultra := strata.CuratedBuilds()[0]
	b.Missing = nil
	for _, f := range ultra.Files[1:] {
		b.Missing = append(b.Missing, strata.MissingFile{Name: path.Base(f.Path), Size: f.Size, SHA256: f.SHA256, Source: strata.HubSource + "another/repo", Role: f.Role, Optional: f.Optional})
	}
	b.Missing = append(b.Missing,
		strata.MissingFile{Name: "x.gguf", SHA256: "ab", Source: strata.HubSource + "o/r", Role: "other", Optional: true},
		strata.MissingFile{Name: "y.gguf", Source: strata.HubSource + "o/r", Role: "other", Optional: true},
		strata.MissingFile{Name: "z.gguf", SHA256: "cd", Source: "https://x.test/o/r", Role: "other", Optional: true},
		strata.MissingFile{Name: "tekken.json", Role: strata.RoleTokenizer})
	var got []string
	for _, row := range strataMissingRows(b) {
		line, _, _ := strings.Cut(row.Text, " from ")
		if row.Get != nil {
			line += " | " + row.Get.Target.Repo + " " + strings.Join(row.Get.Target.Files, " ")
		}
		if row.Find != "" {
			line += " | " + row.Find
		}
		got = append(got, line)
	}
	const own = "Qwen4-35B-A3B-"
	want := []string{
		"Missing: " + own + "PLE-Q4.gguf (10.7 GiB) | " + ultra.Files[0].Repo + " " + own + "PLE-Q4.gguf",
		"No image input: " + own + "Vision.strata (851.8 MiB) | " + ultra.Files[0].Repo + " " + own + "Vision.strata",
		"No draft model: " + own + "MTP-ptq-e45bb9529f2e.strata (357.8 MiB) | " + ultra.Files[0].Repo + " " + own + "MTP-ptq-e45bb9529f2e.strata",
		"Not there: x.gguf | /api/strata/models/find?repo=o%2Fr&sha256=ab",
		"Not there: y.gguf",
		"Not there: z.gguf",
		"Missing: tekken.json. Strata cannot start the model without it.",
		"Missing: the tokenizer (12.7 MiB) | " + ultra.Files[0].Repo + " tokenizer/tokenizer.json tokenizer/tokenizer_config.json tokenizer/chat_template.jinja tokenizer/generation_config.json",
	}
	if !slices.Equal(got, want) {
		t.Errorf("rows\n%s\nwant\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
}

// The dialog says what Strata says of each model.
func TestStrataFormModels(t *testing.T) {
	r := newStrataRig(t)
	r.writeModel("strata/nemo.strata", 1000)
	for _, f := range nemoTokenizer {
		r.writeModel("strata/tokenizer/"+f, 10)
	}
	r.library("q/qwen.gguf", "g/glimmer.gguf", "t/no-table.gguf", "o/no-draft.gguf", "u/unknown.gguf")
	about := func(body, key string, texts ...string) {
		t.Helper()
		_, rest, ok := strings.Cut(body, `class="strata-model-about" data-model="`+key+`"`)
		text, _, _ := strings.Cut(rest, "</div>")
		for _, want := range texts {
			if !ok || !strings.Contains(text, want) {
				t.Errorf("%s: no %q in %s", key, want, text)
			}
		}
	}
	body := r.pageText("/instances/form")
	about(body, qwenKey, " hidden", "q/qwen.gguf", "Strata writes about 100 B of prepared files, once for this model.")
	about(body, noTableKey, "Missing: table.gguf (3.0 GiB) from Hugging Face o/r. Strata cannot start the model without it.")
	about(body, noDraftKey, "No draft model: draft.gguf (100 B) is not there. Strata writes more slowly without it.")
	about(body, nemoKey, "Strata writes about 400 B of prepared files")
	ready, missing, _ := strings.Cut(body, `<optgroup label="Files missing">`)
	for _, key := range []string{qwenKey, glimmerKey, noDraftKey, nemoKey} {
		if !strings.Contains(ready, `<option value="`+key+`"`) {
			t.Errorf("%s is not ready:\n%s", key, body)
		}
	}
	if !strings.Contains(missing, `<option value="`+noTableKey+`"`) || strings.Contains(ready, `<option value="`+noTableKey+`"`) {
		t.Errorf("the model with a missing file is not below Files missing:\n%s", body)
	}
	// Three have the same title, so the list names their folders.
	for _, want := range []string{"Qwen3.6 UD-Q4 (q)", "Qwen3.6 UD-Q4 (o)", "Glimmer Q4 (1000 B)", "Strata cannot use 1 other model on this machine.",
		"u/unknown.gguf</code>: Strata does not support the architecture mystery.", `data-name="glimmer" data-images="false"`} {
		if !strings.Contains(body, want) {
			t.Errorf("no %q in\n%s", want, body)
		}
	}

	// Another instance has the files, and its name for clients is taken.
	r.save("POST", "", r.addForm("one", qwenKey, "qwen3.6-35b-a3b"), "Saved.")
	body = r.pageText("/instances/form", `data-name="qwen3.6-35b-a3b-ud-q4"`)
	about(body, qwenKey, "The instance one has the prepared files of this model already.")
	// Its own form offers its own name.
	body = r.pageText("/instances/form?id=one", `<option value="`+qwenKey+`" data-name="qwen3.6-35b-a3b" data-images="false" data-context="65536" selected>`)
	if about(body, qwenKey, "This instance has the prepared files"); strings.Contains(body, `data-model="`+qwenKey+`" hidden`) {
		t.Error("what Strata says of the chosen model is hidden")
	}

	// A model without a required file, and one without its draft model.
	r.save("POST", "", r.addForm("two", noTableKey, "two"), "table.gguf (3.0 GiB)", "Add instance")
	rec := r.save("POST", "", r.addForm("three", noDraftKey, "three"), "Saved. Strata found no draft model for this file, so it writes more slowly.")
	if trigger := rec.Header().Get("HX-Trigger"); trigger != "strataInstancesChanged" {
		t.Errorf("the message closes with the dialog: HX-Trigger = %q", trigger)
	}
	form := r.addForm("four", noDraftKey, "four")
	form.Del("draft")
	r.save("POST", "", form, "<p style=\"overflow-wrap:anywhere;\">Saved.</p>")

	// Strata has the files, but does not use them.
	r.writeModel("o/draft.gguf", 100)
	r.noImages = true
	for file, cfg := range map[string]*models.ModelConfig{
		"o/no-draft.gguf": {MtpPath: filepath.Join(r.cfg.ModelsPath(), "o/draft.gguf")},
		"q/qwen.gguf":     {MmprojPath: filepath.Join(r.cfg.ModelsPath(), "q/mmproj-F16.gguf")},
	} {
		if err := r.registry.SetConfig(file, cfg); err != nil {
			t.Fatal(err)
		}
	}
	r.library()
	r.save("POST", "", r.addForm("five", noDraftKey, "five"), "Saved. Strata leaves the draft model off on this GPU")
	form = r.addForm("six", qwenKey, "six")
	form.Set("vision", strata.VisionGPU)
	r.save("POST", "", form, "Saved. Strata cannot use the image file of this model, so the model does not read images.")

	// A custom build: it runs as another one.
	r.strataLibrary.mu.Lock()
	for i := range r.strataLibrary.lib.Builds {
		r.strataLibrary.lib.Builds[i].Custom = true
	}
	r.strataLibrary.mu.Unlock()
	about(r.pageText("/instances/form"), glimmerKey, "Custom: runs as Q4.")
}

// The model field alone comes again after a scan, with the same choice.
func TestStrataFormScan(t *testing.T) {
	r := newStrataRig(t)
	r.library("g/glimmer.gguf")
	r.registry.Add(&models.Model{ID: "q", ModelID: "o/q", Filename: "qwen.gguf", FilePath: r.cfg.ModelsPath() + "/q/qwen.gguf", Arch: "qwen36"})
	r.without(t, r.pageText("/library"), qwenKey, "<form")
	form := url.Values{"model": {glimmerKey}, "original_id": {""}, "env": {"x"}}
	body := html.UnescapeString(r.page("POST", "/library/scan", form, http.StatusOK, qwenKey).Body.String())
	if !regexp.MustCompile(`value="`+regexp.QuoteMeta(glimmerKey)+`"[^>]* selected>`).MatchString(body) || strings.Contains(body, "Choose a model…") {
		t.Errorf("the choice is gone:\n%s", body)
	}

	// The instance's model stays in the list when the scan does not find it.
	r.save("POST", "", r.addForm("main", qwenKey, "qwen"), "Saved.")
	if err := os.Remove(filepath.Join(r.cfg.ModelsPath(), "q/qwen.gguf")); err != nil {
		t.Fatal(err)
	}
	if err := r.registry.Remove("q"); err != nil {
		t.Fatal(err)
	}
	form = url.Values{"model": {qwenKey}, "original_id": {"main"}}
	r.page("POST", "/library/scan", form, http.StatusOK, "qwen3.6-35b-a3b UD-Q4 (not found)")
	r.pageText("/instances/form?id=main", "qwen3.6-35b-a3b UD-Q4 (not found)")
	r.save("PUT", "/main", func() url.Values {
		f := submitted(t, r.pageText("/instances/form?id=main"))
		f.Set("context", "32768")
		return f
	}(), "qwen.gguf", "Save changes")

	// While the first scan runs, the field asks again by itself.
	r.strataLibrary.mu.Lock()
	r.strataLibrary.lib, r.strataLibrary.running = strata.Library{}, make(chan struct{})
	r.strataLibrary.mu.Unlock()
	r.pageText("/library", "Strata looks at the model files", `hx-trigger="load delay:1s"`)
	r.pageText("/instances", "Strata looks at the model files")
	r.strataLibrary.mu.Lock()
	r.strataLibrary.running = nil
	r.strataLibrary.err = errors.New("the scan broke")
	r.strataLibrary.mu.Unlock()
	r.pageText("/library", "Strata could not look at the model files: the scan broke")
	r.pageText("/instances", "Strata could not look at the model files: the scan broke")
}

// The first image comes with a button, and then the models show.
func TestStrataGetImage(t *testing.T) {
	r := newStrataRig(t)
	r.eng.Mu.Lock()
	r.eng.Images = map[string]bool{}
	r.eng.Mu.Unlock()
	r.registry.Add(&models.Model{ID: "g", ModelID: "o/g", Filename: "glimmer.gguf", FilePath: r.cfg.ModelsPath() + "/g/glimmer.gguf", Arch: "x"})
	r.without(t, r.pageText("/instances", "Get Strata "+strata.TestedVersion+"</button>"), "No Strata instances yet", " download)")
	r.pageText("/instances/form", "Strata is not on this machine yet", "press Get Strata first")

	r.strataImage.size = imageTags[int64]{}
	r.testStrata.imageSize = func(_ context.Context, repo, tag string) (int64, error) {
		if repo != "niko1221/strata" || tag != strata.TestedVersion+"-cuda13" {
			return 0, fmt.Errorf("asked for %s:%s", repo, tag)
		}
		return 4 << 30, nil
	}
	r.pageText("/instances", "Get Strata "+strata.TestedVersion+" (4.0 GiB download)</button>")

	begun, release := make(chan struct{}), make(chan struct{})
	fail := true
	r.eng.OnCall = func(_ context.Context, call string) error {
		if !strings.HasPrefix(call, "pull ") {
			return nil
		}
		if fail {
			fail = false
			return errors.New("no space left on device")
		}
		close(begun)
		<-release
		return nil
	}
	r.page("POST", "/image", nil, http.StatusOK)
	testutil.Eventually(t, func() bool {
		return strings.Contains(r.pageText("/instances"), "no space left on device")
	}, "the reason of a pull that failed")
	r.pageText("/instances", "Get Strata "+strata.TestedVersion)

	r.page("POST", "/image", nil, http.StatusOK, "Getting Strata "+strata.TestedVersion, `hx-trigger="every 1s`)
	await(t, begun)
	r.call("POST", "/image", "", http.StatusAccepted, `"pulling":true`) // the same pull
	r.without(t, r.pageText("/instances", "Getting Strata"), "Get Strata", "no space left")
	close(release)
	testutil.Eventually(t, func() bool {
		return strings.Contains(r.pageText("/instances"), "No Strata instances yet")
	}, "the tab after the pull")
	r.pageText("/instances/form", glimmerKey)
	r.call("GET", "/image", "", http.StatusOK, `"installed":"`+strataImage+`","pulling":false`)
	if got := r.eng.Called("pull " + strataImage); got != 2 {
		t.Errorf("%d pulls", got)
	}
}

// The models show after the pull also for a script, which loads no page.
func TestStrataGetImageScans(t *testing.T) {
	r := newStrataRig(t)
	r.eng.Mu.Lock()
	r.eng.Images = map[string]bool{}
	r.eng.Mu.Unlock()
	r.registry.Add(&models.Model{ID: "g", ModelID: "o/g", Filename: "glimmer.gguf", FilePath: r.cfg.ModelsPath() + "/g/glimmer.gguf", Arch: "x"})
	r.call("POST", "/image", "", http.StatusAccepted, `"image":"`+strataImage+`"`)
	testutil.Eventually(t, func() bool {
		lib, err := r.strataLibrary.json()
		return err == nil && len(lib.Builds) == 1
	}, "the scan after the pull")
}

// An image that came without the button, and models that Strata cannot
// start.
func TestStrataSectionWithoutModels(t *testing.T) {
	r := newStrataRig(t)
	r.eng.Mu.Lock()
	r.eng.Images = map[string]bool{}
	r.eng.Mu.Unlock()
	await(t, r.scanStrataLibrary())
	r.eng.Mu.Lock()
	r.eng.Images[strataImage] = true
	r.eng.Mu.Unlock()
	testutil.Eventually(t, func() bool {
		return strings.Contains(r.pageText("/instances"), "Strata can start none of the models on this machine.")
	}, "the tab without a model")
	r.pageText("/instances/form", "Strata can start none of the models on this machine.")

	engine := r.engine
	r.engine = nil
	r.pageText("/instances", strataEngineNeeded)
	r.engine = engine
	r.eng.SelfInfo.NetworkMode = "host"
	r.without(t, r.pageText("/instances", "bridge network"), "none of the models")
}

func TestStrataFormGPUsAndVersions(t *testing.T) {
	r := newStrataRig(t)
	r.library("q/qwen.gguf")
	r.add(strataMain)
	r.start("main")
	// GPU 0 is in use, so a new instance gets the next one.
	// Another GPU loads the versions again, and nothing may change them until
	// then.
	body := r.pageText("/instances/form", "in use by main (Strata)", `name="gpu" value="1" checked>`,
		`hx-disabled-elt="#strata-image-field select, #strata-edit-form button[type=submit]"`, `<form id="strata-edit-form"`, `<div id="strata-image-field">`)
	r.without(t, body, `name="gpu" value="0" checked`, `value="3"`)
	versions := func(body string) string {
		_, rest, _ := strings.Cut(body, `<select name="image"`)
		list, _, _ := strings.Cut(rest, "</select>")
		var out []string
		for _, m := range regexp.MustCompile(`<option value="([^"]*)"( selected)?>([^<]*)<`).FindAllStringSubmatch(list, -1) {
			out = append(out, m[3]+m[2])
		}
		return strings.Join(out, ", ")
	}
	const cuda = "0.3.0, 0.2.44 (tested) selected, Another image…"
	if got := versions(body); got != cuda {
		t.Errorf("versions for GPU 1: %s", got)
	}
	field := func(query string) string {
		t.Helper()
		body := r.pageText("/instances/form/image?" + query)
		r.without(t, body, "<form")
		return versions(body)
	}
	if got := field("gpu=1&image=" + url.QueryEscape(strataNewImage)); got != "0.3.0 selected, 0.2.44 (tested), Another image…" {
		t.Errorf("another NVIDIA GPU: %s", got)
	}
	if got := field("gpu=2&image=" + url.QueryEscape(strataNewImage)); got != "0.4.0, 0.2.44 (tested) selected, Another image…" {
		t.Errorf("a Radeon GPU: %s", got)
	}
	if got := field("gpu=2&image=other&image_other=mine"); got != "0.4.0, 0.2.44 (tested), Another image… selected" {
		t.Errorf("a Radeon GPU and another image: %s", got)
	}

	// A running instance: its own use is no use by something else, and
	// saving asks first.
	body = r.pageText("/instances/form?id=main", `hx-confirm="Save the changes? main runs now.`, `hx-disinherit="hx-confirm"`)
	r.without(t, body, "in use by")

	// The registry does not answer: the versions that are known, and a text
	// field.
	r.testStrata.tags = func(context.Context, string) ([]string, error) { return nil, errors.New("no route to host") }
	r.strataEngine.tags = imageTags[string]{}
	r.call("PUT", "/instances/main", strings.Replace(strataMain, `"gpus"`, `"image":"`+strataNewImage+`","gpus"`, 1), http.StatusOK, "")
	body = r.pageText("/instances/form?id=main", "the published versions could not be read (no route to host)", `name="image_other"`)
	if got := versions(body); got != "0.3.0 selected, 0.2.44 (tested), Another image…" {
		t.Errorf("without the registry: %s", got)
	}
	r.page("GET", "/instances/form?id=nope", nil, http.StatusNotFound)

	// The port is only on a host install.
	r.without(t, body, `name="port"`)
	r.inContainerFn = func() bool { return false }
	r.cfg.GenPortStart, r.cfg.GenPortCount = 42100, 10
	r.pageText("/instances/form", `name="port"`, "42100–42109")
}

func TestStrataSectionRow(t *testing.T) {
	r := newStrataRig(t)
	r.library("q/qwen.gguf")
	r.pageText("/instances", "No Strata instances yet")
	r.add(strings.Replace(strataMain, `"gpus"`, `"idle_stop_min":5,"gpus"`, 1))
	r.pageText("/instances", "stopped", "wakes on request", "The request waits up to 5 minutes", "idle stop 5 min", ">64K<", ">0.2.44<", "Draft model on", ">Start<", ">Delete<",
		"Delete Strata instance main? This also deletes its prepared files, which frees 500 B. Its model files are kept.")

	r.notReady.Store(true)
	if rec := r.page("POST", "/instances/main/start", nil, http.StatusOK, "Loading the model 0s"); rec.Header().Get("HX-Trigger") != "strataInstancesChanged" {
		t.Errorf("start: HX-Trigger = %q", rec.Header().Get("HX-Trigger"))
	}
	r.without(t, r.pageText("/instances"), "GiB VRAM", ">Delete<")
	r.notReady.Store(false)
	r.wait("main", process.StateRunning)
	body := r.pageText("/instances", `data-instance-running="true"`, "running", ">96K<", "19.5 GiB VRAM", ">Stop<", ">Restart<", ">Logs<", ">Edit<")
	r.without(t, body, ">Delete<", ">Start<", "no answer")

	r.page("POST", "/instances/main/lock", nil, http.StatusOK, ">locked<", ">Unlock<")
	r.page("DELETE", "/instances/main", nil, http.StatusConflict)
	r.page("POST", "/instances/main/stop", nil, http.StatusOK, "stopped")

	// Another instance has the same model, without its draft model.
	r.add(strataJSON("two", 1, "two", "q/qwen.gguf", "", `,"no_draft":true`))
	r.pageText("/instances", "Its prepared files stay, because two uses them too.", "Draft model off", "You turned it off")
	r.add(strataJSON("three", 1, "three", "q/qwen.gguf", "", ""))
	r.pageText("/instances", "Its prepared files stay, because two and three use them too.")
	for _, id := range []string{"two", "three"} {
		r.page("DELETE", "/instances/"+id, nil, http.StatusOK)
	}
	r.page("DELETE", "/instances/main", nil, http.StatusOK, "No Strata instances yet")
	r.call("GET", "/instances", "", http.StatusOK, "[]")
}

// A save shows what it does, with all lines.
func TestStrataFormShowsProgress(t *testing.T) {
	r := newStrataRig(t)
	r.library("q/qwen.gguf")
	begun, release := r.holdSetup("main")
	// The first answer can show any step, since the save goes on meanwhile.
	rec := r.page("POST", "/instances", r.addForm("main", qwenKey, "qwen"), http.StatusOK, `aria-busy="true"`)
	poll := savePoll.FindStringSubmatch(rec.Body.String())
	if poll == nil {
		t.Fatalf("no poll in %s", rec.Body)
	}
	await(t, begun)
	pageAnswer(t, r.Server, "GET", poll[1], nil, http.StatusOK, "Strata prepares the model.")
	close(release)
	testutil.Eventually(t, func() bool { return len(r.strata.Instances()) == 1 }, "the instance is not stored")
	testutil.Eventually(t, func() bool {
		return strings.Contains(pageAnswer(t, r.Server, "GET", poll[1], nil, http.StatusOK).Body.String(), "Saved.")
	}, "the save never ended")
}

func TestStrataTab(t *testing.T) {
	r := newStrataRig(t)
	tab := func() engineTab { return findTab(t, r.engineTabs(), tabStrata) }
	if got := tab(); got.Label != "Strata" || got.State != engineStopped || got.Count != "0 / 0" {
		t.Errorf("tab with no instance = %+v", got)
	}
	parts := []string{`id="panel-strata"`, `id="strata-form-dialog"`, `/static/strata-form.js`, `/static/managed-form.js`}
	page := serverPage(t, r.Server)
	for _, part := range parts {
		if strings.Count(page, part) != 1 {
			t.Errorf("the Server page has %d of %s", strings.Count(page, part), part)
		}
	}

	// Its model is in Available Models. One that idle stop stopped has a
	// button that starts it.
	r.add(strings.Replace(strataMain, `"gpus"`, `"idle_stop_min":5,"gpus"`, 1))
	row := func() availableModelRow {
		t.Helper()
		groups := r.otherModelGroups(t.Context())
		if len(groups) != 1 || groups[0].TabID != tabStrata || len(groups[0].Rows) != 1 {
			t.Fatalf("groups = %+v", groups)
		}
		return groups[0].Rows[0]
	}
	got := row()
	if got.LoadURL != "/api/strata/instances/main/start" || got.NoLoad || got.State != "" {
		t.Errorf("stopped: %+v", got)
	}
	r.notReady.Store(true)
	pageAnswer(t, r.Server, "POST", got.LoadURL, nil, http.StatusOK)
	if got := row(); got.LoadURL != "" || !got.NoLoad || got.State != "loading" {
		t.Errorf("starting: %+v", got)
	}
	r.notReady.Store(false)
	r.wait("main", process.StateRunning)
	if got := row(); got.LoadURL != "" || !got.NoLoad || got.State != "loaded" {
		t.Errorf("running: %+v", got)
	}
	if got := tab(); got.State != engineRunning || got.Count != "1 / 1" || got.Summary != "1 of 1 running" || got.Models != 1 {
		t.Errorf("tab with a running instance = %+v", got)
	}

	hidden := func(why string) {
		t.Helper()
		r.without(t, serverPage(t, r.Server), parts...)
		if body := r.pageText("/instances"); strings.TrimSpace(body) != "" {
			t.Errorf("%s: the list is %s", why, body)
		}
	}
	gpus := r.testGPUReadings
	r.testGPUReadings = func() []monitor.GPUInfo { return []monitor.GPUInfo{{Arch: "gfx1030"}} }
	hidden("no GPU that can run Strata")
	r.testGPUReadings = gpus
	r.cfg.StrataEnabled = false
	r.without(t, serverPage(t, r.Server), parts...)
	r.page("GET", "/instances/form", nil, http.StatusConflict)
}

// TestStrataFormJS runs web/jstest/strata_form_test.js against
// web/static/strata-form.js.
//
// Skipped when node isn't installed. `make js-test` runs it.
func TestStrataFormJS(t *testing.T) {
	runNodeTest(t, map[string]string{
		"managed-form.js": mustRead(t, filepath.Join("..", "..", "web", "static", "managed-form.js")),
		"strata-form.js":  mustRead(t, filepath.Join("..", "..", "web", "static", "strata-form.js")),
		"dom.js":          jsTestFile(t, "dom.js"),
		"run.js":          jsTestFile(t, "strata_form_test.js"),
	})
}
