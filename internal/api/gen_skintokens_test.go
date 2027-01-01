package api

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/tmac1973/llama-toolchest/internal/builder"
	"github.com/tmac1973/llama-toolchest/internal/config"
	"github.com/tmac1973/llama-toolchest/internal/enginenotes"
	"github.com/tmac1973/llama-toolchest/internal/generation"
	"github.com/tmac1973/llama-toolchest/internal/models"
)

const skinTokensBuildID = "skintokens-43aac7b-vulkan"

// skinTokensServer is vramServer with a complete SkinTokens set and a
// Vulkan build of each of stable-diffusion.cpp and skin-tokens.cpp.
func skinTokensServer(t *testing.T) *Server {
	t.Helper()
	s := vramServer(t)
	addSkinTokens(t, s)
	useSkinTokensBuild(t, s, "/nonexistent/skintokens-cli")
	return s
}

// addSkinTokens adds the complete SkinTokens set.
func addSkinTokens(t *testing.T, s *Server) {
	t.Helper()
	e, _ := generation.LookupCatalog("skintokens-f16")
	set := generation.ModelSet{ID: e.ID, Name: e.Name, Kind: e.Kind, CatalogID: e.ID, Complete: true}
	for _, c := range e.Components {
		c.Path = filepath.Join("/models/gen-models", filepath.FromSlash(c.File))
		set.Components = append(set.Components, c)
	}
	if err := s.gen.AddModelSet(set); err != nil {
		t.Fatal(err)
	}
}

// useSkinTokensBuild gives s a stable-diffusion.cpp build, and a
// skin-tokens.cpp one with the program bin.
func useSkinTokensBuild(t *testing.T, s *Server, bin string) {
	t.Helper()
	dir := filepath.Join(s.cfg.DataDir, "config")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	records := `[{"id":"sd-master-1-abc-vulkan","project":"stable-diffusion.cpp","profile":"vulkan","git_ref":"master-1-abc","git_sha":"0123456789abcdef0123456789abcdef01234567","status":"success","binary_path":"/nonexistent/sd-server","commit_count":1},` +
		`{"id":"` + skinTokensBuildID + `","project":"skin-tokens.cpp","profile":"vulkan","git_ref":"43aac7b0fe45f5cd802365e6964c13bfc5e5fb52","git_sha":"43aac7b0fe45f5cd802365e6964c13bfc5e5fb52","status":"success","binary_path":"` + bin + `","commit_count":1}]`
	if err := os.WriteFile(filepath.Join(dir, "builds.json"), []byte(records), 0o644); err != nil {
		t.Fatal(err)
	}
	s.builder = builder.NewBuilder(s.cfg.DataDir)
}

// saveInstance sends the instance form: a new instance, or a change of id.
func saveInstance(s *Server, id string, form url.Values) *httptest.ResponseRecorder {
	rec := httptest.NewRecorder()
	if id == "" {
		s.handleGenCreateInstance(rec, instanceReq("POST", "/", "", "", form))
	} else {
		s.handleGenEditInstance(rec, instanceReq("PUT", "/", id, "", form))
	}
	return rec
}

func mustInstance(t *testing.T, s *Server, id string) generation.Instance {
	t.Helper()
	inst, err := s.gen.Instance(id)
	if err != nil {
		t.Fatal(err)
	}
	return inst
}

// A rigging instance takes a skin-tokens.cpp build only. It has no port, so
// any number of them can exist, and it takes none from the other instances.
func TestSkinTokensCreateInstance(t *testing.T) {
	s := skinTokensServer(t)
	data := s.genFormChoicesFor(s.genFormChoices(s.gen), mustSet(t, s, "skintokens-f16"))
	if builds := data.Builds[generation.KindSkinTokens]; len(data.Builds) != 1 || len(builds) != 1 || builds[0].ID != skinTokensBuildID || len(data.Missing) != 0 {
		t.Errorf("form for the set: builds %+v, missing %v", data.Builds, data.Missing)
	}
	form := url.Values{"model_set": {"skintokens-f16"}, "gpu": {"0"}, "build": {"sd-master-1-abc-vulkan"}}
	if rec := saveInstance(s, "", form); rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), "not a successful skin-tokens.cpp build") {
		t.Errorf("sd build: %d %s", rec.Code, rec.Body)
	}

	form = url.Values{"model_set": {"skintokens-f16"}, "gpu": {"0"}, "auto_start": {"on"}, "port": {"8085"}}
	var body string
	for range 2 {
		rec := saveInstance(s, "", form)
		if rec.Code != http.StatusOK {
			t.Fatalf("create: %d %s", rec.Code, rec.Body)
		}
		body = rec.Body.String()
	}
	for _, id := range []string{"skintokens-f16", "skintokens-f16-2"} {
		if inst := mustInstance(t, s, id); inst.Port != 0 || inst.AutoStart || len(inst.ExtraArgs) != 0 || !inst.Enabled {
			t.Errorf("instance = %+v, want it enabled with no port and no auto-start", inst)
		}
	}
	if used := s.portHolders(""); len(used) != 0 {
		t.Errorf("rigging instances hold ports: %v", used)
	}
	for _, want := range []string{"(rigging)", `style="cursor:help;">–</span>`, "/api/gen/instances/skintokens-f16/measure"} {
		if !strings.Contains(body, want) {
			t.Errorf("the table lacks %q", want)
		}
	}
	for _, no := range []string{"Web UI", "web UI:", ">Start</button>", "openGenMeasureStart('skintokens"} {
		if strings.Contains(body, no) {
			t.Errorf("the table has %q:\n%s", no, body)
		}
	}
}

func TestSkinTokensFormMissingBuild(t *testing.T) {
	s := skinTokensServer(t)
	if err := os.WriteFile(filepath.Join(s.cfg.DataDir, "config", "builds.json"), []byte(`[]`), 0o644); err != nil {
		t.Fatal(err)
	}
	s.builder = builder.NewBuilder(s.cfg.DataDir)
	data := s.genFormChoices(s.gen)
	if missing := strings.Join(data.Missing, "; "); !strings.Contains(missing, "skin-tokens.cpp build") {
		t.Errorf("missing = %q", missing)
	}
	if missing := strings.Join(s.genFormChoicesFor(data, mustSet(t, s, "skintokens-f16")).Missing, "; "); !strings.Contains(missing, "skin-tokens.cpp build") {
		t.Errorf("for the set, missing = %q", missing)
	}
}

// A request cannot give a rigging instance launch arguments: the engine
// ignores flags that it does not know.
func TestSkinTokensRefusesLaunchArguments(t *testing.T) {
	s := skinTokensServer(t)
	form := url.Values{"model_set": {"skintokens-f16"}, "gpu": {"0"}, "extra_args": {"--beams 10"}}
	rec := saveInstance(s, "", form)
	if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), "a rigging instance takes no launch arguments") {
		t.Errorf("create: %d %s", rec.Code, rec.Body)
	}
	if got := s.gen.Instances(); len(got) != 0 {
		t.Errorf("instances = %+v", got)
	}
}

// Another set can make a server instance a rigging one, which loses its
// port, launch arguments and auto-start, and back, which gets a port.
func TestSkinTokensChangeOfSet(t *testing.T) {
	s := skinTokensServer(t)
	rec := saveInstance(s, "", url.Values{"name": {"m"}, "model_set": {"ming-image"}, "gpu": {"0"}, "extra_args": {"--offload-to-cpu"}, "auto_start": {"on"}})
	if rec.Code != http.StatusOK {
		t.Fatalf("create: %d %s", rec.Code, rec.Body)
	}
	if inst := mustInstance(t, s, "m"); inst.Port != 8081 || len(inst.ExtraArgs) != 1 || !inst.AutoStart {
		t.Fatalf("image instance = %+v", inst)
	}

	// The form does not send the fields that it hides.
	if rec = saveInstance(s, "m", url.Values{"model_set": {"skintokens-f16"}, "gpu": {"0"}}); rec.Code != http.StatusOK {
		t.Fatalf("to the rigging set: %d %s", rec.Code, rec.Body)
	}
	if inst := mustInstance(t, s, "m"); inst.Port != 0 || len(inst.ExtraArgs) != 0 || inst.AutoStart {
		t.Errorf("rigging instance = %+v", inst)
	}
	// Its port is free again.
	if rec = saveInstance(s, "", url.Values{"name": {"other"}, "model_set": {"ming-image"}, "gpu": {"0"}}); rec.Code != http.StatusOK {
		t.Fatalf("other instance: %d %s", rec.Code, rec.Body)
	}
	if inst := mustInstance(t, s, "other"); inst.Port != 8081 {
		t.Errorf("the other instance has port %d, want the 8081 that became free", inst.Port)
	}

	// "0" is what a script that read the instance sends back.
	for _, port := range []string{"", "0"} {
		if rec = saveInstance(s, "m", url.Values{"model_set": {"ming-image"}, "gpu": {"0"}, "port": {port}}); rec.Code != http.StatusOK {
			t.Fatalf("back, port %q: %d %s", port, rec.Code, rec.Body)
		}
		if inst := mustInstance(t, s, "m"); inst.Port != 8082 {
			t.Errorf("back, port %q: port = %d, want the lowest free one, 8082", port, inst.Port)
		}
		if rec = saveInstance(s, "m", url.Values{"model_set": {"skintokens-f16"}, "gpu": {"0"}}); rec.Code != http.StatusOK {
			t.Fatalf("to the rigging set again: %d %s", rec.Code, rec.Body)
		}
	}
}

// The form hides the fields that only a server has, and disables them, for
// a browser also sends hidden fields.
func TestSkinTokensInstanceForm(t *testing.T) {
	s := skinTokensServer(t)
	addInstance(t, s, generation.Instance{ID: "rig", ModelSetID: "skintokens-f16", Enabled: true})
	addInstance(t, s, generation.Instance{ID: "ming", ModelSetID: "ming-image", Port: 8083, Enabled: true})
	get := func(h http.HandlerFunc, target, id string) string {
		t.Helper()
		rec := httptest.NewRecorder()
		h(rec, instanceReq("GET", target, id, "", nil))
		if rec.Code != http.StatusOK {
			t.Fatalf("%s %s: %d %s", target, id, rec.Code, rec.Body)
		}
		return rec.Body.String()
	}
	for name, c := range map[string]struct {
		body   string
		hidden int
	}{
		"new rigging instance":  {get(s.handleGenInstanceForm, "/?set=skintokens-f16", ""), 3},
		"new image instance":    {get(s.handleGenInstanceForm, "/?set=ming-image", ""), 0},
		"edit rigging instance": {get(s.handleGenInstanceEditForm, "/", "rig"), 3},
		"edit image instance":   {get(s.handleGenInstanceEditForm, "/", "ming"), 0},
	} {
		fields := strings.Split(c.body, "<label data-server-only")[1:]
		hidden, disabled := 0, 0
		for _, f := range fields {
			label, rest, _ := strings.Cut(f, ">")
			if strings.HasSuffix(label, " hidden") {
				hidden++
			}
			if input, _, _ := strings.Cut(rest, "</label>"); strings.Contains(input, " disabled>") {
				disabled++
			}
		}
		if len(fields) != 3 || hidden != c.hidden || disabled != c.hidden {
			t.Errorf("%s: %d fields, %d hidden, %d disabled; want 3, %d, %d", name, len(fields), hidden, disabled, c.hidden, c.hidden)
		}
	}
	edit := get(s.handleGenInstanceEditForm, "/", "rig")
	if strings.Contains(edit, `placeholder="automatic" value=`) {
		t.Error("the edit form shows port 0")
	}
	if !strings.Contains(edit, `<option value="skintokens-f16" data-per-job selected>`) {
		t.Error("the set list does not mark the rigging set")
	}
}

// Start and Restart are refused before anything is stopped or unloaded for
// them.
func TestSkinTokensStartRefused(t *testing.T) {
	s := skinTokensServer(t)
	s.cfg.GenEvict, s.cfg.Eviction = true, config.EvictionToolchest
	runFakeInstance(t, s, "other", "ming-image", 0, newFakeBackend(t, 0))
	if err := s.gen.EditInstance("other", func(i *generation.Instance) { i.ReservedMiB = 24000 }); err != nil {
		t.Fatal(err)
	}
	addInstance(t, s, generation.Instance{ID: "rig", ModelSetID: "skintokens-f16", Enabled: true, ReservedMiB: 12000})
	if s.genFitCheck(mustInstance(t, s, "rig"), 12000) == nil {
		t.Fatal("the test needs an instance that does not fit beside the other one")
	}
	for _, action := range []string{"start", "restart"} {
		rec := httptest.NewRecorder()
		s.handleGenInstanceAction(rec, instanceReq("POST", "/", "rig", action, nil))
		if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), generation.ErrRigNoStart.Error()) {
			t.Errorf("%s: %d %s", action, rec.Code, rec.Body)
		}
	}
	if err := s.startGenFromUI(context.Background(), mustInstance(t, s, "rig")); err != generation.ErrRigNoStart {
		t.Errorf("startGenFromUI = %v", err)
	}
	if err := s.startGenInstance("rig"); err != generation.ErrRigNoStart {
		t.Errorf("startGenInstance = %v", err)
	}
	if !s.genMgr.IsActive("other") {
		t.Error("the other instance was stopped")
	}
	if snap := s.genQueue.Snapshot(0); snap.Running != nil || len(snap.Waiting) != 0 {
		t.Errorf("the GPU's queue = %+v", snap)
	}
}

// There is no API for rigging yet, so clients do not see the instance, also
// with a reservation. The reservation still counts as held memory.
func TestSkinTokensNotListed(t *testing.T) {
	s := skinTokensServer(t)
	addInstance(t, s, generation.Instance{ID: "rig", ModelSetID: "skintokens-f16", Enabled: true, ReservedMiB: 5632})
	addInstance(t, s, generation.Instance{ID: "ming", ModelSetID: "ming-image", Port: 8081, Enabled: true, ReservedMiB: 12000})
	if !genServed(mustInstance(t, s, "rig")) {
		t.Error("the instance does not count as one that holds memory")
	}
	if got := s.genV1Models(); len(got) != 1 || got[0]["id"] != "ming" {
		t.Errorf("/v1/models lists %+v", got)
	}
	if got := s.genModelGroup().Rows; len(got) != 1 || got[0].ID != "ming" {
		t.Errorf("Available Models lists %+v", got)
	}
	rec := httptest.NewRecorder()
	s.handleV1Model(rec, withChiParam(httptest.NewRequest("GET", "/v1/models/rig", nil), "model", "rig"))
	if rec.Code != http.StatusNotFound {
		t.Errorf("/v1/models/rig: %d %s", rec.Code, rec.Body)
	}
	held := s.genReservationAllocations(0)
	if !slices.ContainsFunc(held, func(a models.GPUAllocation) bool { return a.ModelID == genTarget("rig") }) {
		t.Errorf("held memory = %+v", held)
	}
}

// The custom set form cannot make a skintokens set, and does not offer one.
func TestSkinTokensCustomSetRefused(t *testing.T) {
	s := skinTokensServer(t)
	rec := httptest.NewRecorder()
	s.handleGenCreateSet(rec, htmxReq("POST", "/", url.Values{"name": {"My rig"}, "kind": {"skintokens"}}))
	if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), "SkinTokens sets come only from the catalog") {
		t.Errorf("custom skintokens set: %d %s", rec.Code, rec.Body)
	}
	if body := setFormFields(t, s, "kind=skintokens"); strings.Contains(body, `name="slot_tokenrig"`) || strings.Contains(body, "skintokens") {
		t.Errorf("the form offers a skintokens set:\n%s", body)
	}
}

// The Details dialog of the catalog set shows its files and the command of a
// run, and does not offer a copy.
func TestSkinTokensDetailsDialog(t *testing.T) {
	s := skinTokensServer(t)
	rec := httptest.NewRecorder()
	s.handleGenCatalogDetails(rec, instanceReq("GET", "/?tab=catalog", "skintokens-f16", "", nil))
	body := rec.Body.String()
	if rec.Code != http.StatusOK {
		t.Fatalf("details: %d %s", rec.Code, body)
	}
	for _, want := range []string{"skintokens-cli", "F16/mesh-encoder.gguf", "F16/skin-vae.gguf", "F16/tokenrig.gguf", "comes only from the catalog", "14 to 40 seconds",
		"Copy command", "&lt;input&gt; &lt;output&gt; --device auto --beams 4 --seed &lt;seed&gt;", "were not better in our tests", "set for each model"} {
		if !strings.Contains(body, want) {
			t.Errorf("the dialog lacks %q", want)
		}
	}
	for _, no := range []string{"extra arguments", "Copy as custom set", "when the instance starts"} {
		if strings.Contains(body, no) {
			t.Errorf("the dialog has %q", no)
		}
	}
}

func TestSkinTokensKindLabels(t *testing.T) {
	if genKindLabel(generation.KindSkinTokens) != "rig" || genKindText(generation.KindSkinTokens) != "rigging" {
		t.Error("kind label")
	}
	if genNotesSource(generation.KindSkinTokens) != enginenotes.SourceSkinTokens || !enginenotes.IsGeneration(enginenotes.SourceSkinTokens) ||
		!slices.Contains(notesEngines[tabGeneration], enginenotes.SourceSkinTokens) {
		t.Error("engine notes source")
	}
	var labels []string
	for _, tag := range catalogTags(generation.KindSkinTokens, nil) {
		labels = append(labels, tag.Label)
	}
	if strings.Join(labels, ",") != "GLB in,GLB out" {
		t.Errorf("catalog tags = %v", labels)
	}
}
