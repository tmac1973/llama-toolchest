package api

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/tmac1973/llama-toolchest/internal/builder"
	"github.com/tmac1973/llama-toolchest/internal/enginenotes"
	"github.com/tmac1973/llama-toolchest/internal/generation"
)

const trellisBuildID = "trellis-main-6b9d57f-vulkan"

// trellisServer is instanceServer with a complete TRELLIS.2 Q8 set and a
// Vulkan build of each of stable-diffusion.cpp and trellis.cpp.
func trellisServer(t *testing.T) *Server {
	t.Helper()
	s := instanceServer(t)
	e, _ := generation.LookupCatalog("trellis2-4b-q8")
	set := generation.ModelSet{ID: e.ID, Name: e.Name, Kind: e.Kind, CatalogID: e.ID, Complete: true}
	for _, c := range e.Components {
		c.Path = filepath.Join("/models/gen-models", filepath.FromSlash(c.File))
		set.Components = append(set.Components, c)
	}
	if err := s.gen.AddModelSet(set); err != nil {
		t.Fatal(err)
	}
	dir := s.cfg.DataDir
	records := `[{"id":"sd-master-1-abc-vulkan","project":"stable-diffusion.cpp","profile":"vulkan","git_ref":"master-1-abc","git_sha":"0123456789abcdef0123456789abcdef01234567","status":"success","binary_path":"/nonexistent/sd-server","commit_count":1},` +
		`{"id":"` + trellisBuildID + `","project":"trellis.cpp","profile":"vulkan","git_ref":"main","git_sha":"6b9d57f000000000000000000000000000000000","status":"success","binary_path":"/nonexistent/trellis-server","commit_count":1}]`
	if err := os.WriteFile(filepath.Join(dir, "config", "builds.json"), []byte(records), 0o644); err != nil {
		t.Fatal(err)
	}
	s.builder = builder.NewBuilder(dir)
	return s
}

// trellisInstance adds an instance through the form, and gives it a
// reservation when mib is above 0.
func trellisInstance(t *testing.T, s *Server, mib int) (generation.Instance, string) {
	t.Helper()
	rec := httptest.NewRecorder()
	s.handleGenCreateInstance(rec, instanceReq("POST", "/", "", "", url.Values{
		"model_set": {"trellis2-4b-q8"}, "gpu": {"0"}, "build": {trellisBuildID}}))
	if rec.Code != http.StatusOK {
		t.Fatalf("create: %d %s", rec.Code, rec.Body.String())
	}
	inst, err := s.gen.Instance("trellis2-4b-q8")
	if err != nil {
		t.Fatal(err)
	}
	if mib > 0 {
		inst.ReservedMiB = mib
		if err := s.gen.UpdateInstance(inst); err != nil {
			t.Fatal(err)
		}
	}
	return inst, rec.Body.String()
}

// A trellis instance takes a trellis.cpp build only, and its row has no
// link to the server's own page.
func TestTrellisCreateInstance(t *testing.T) {
	s := trellisServer(t)
	if got := s.genBuildsFor(generation.KindTrellis); len(got) != 1 || got[0].ID != trellisBuildID {
		t.Fatalf("trellis.cpp builds = %+v", got)
	}
	data := s.genFormChoicesFor(s.genFormChoices(s.gen), mustSet(t, s, "trellis2-4b-q8"))
	if len(data.Builds) != 1 || len(data.Builds[generation.KindTrellis]) != 1 || len(data.Missing) != 0 {
		t.Errorf("form for the set: builds %+v, missing %v", data.Builds, data.Missing)
	}

	rec := httptest.NewRecorder()
	s.handleGenCreateInstance(rec, instanceReq("POST", "/", "", "", url.Values{
		"model_set": {"trellis2-4b-q8"}, "gpu": {"0"}, "build": {"sd-master-1-abc-vulkan"}}))
	if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), "not a successful trellis.cpp build") {
		t.Errorf("sd build: %d %s", rec.Code, rec.Body.String())
	}

	inst, body := trellisInstance(t, s, 0)
	if inst.BuildID != trellisBuildID || inst.ReservedMiB != 0 {
		t.Errorf("instance = %+v", inst)
	}
	if !strings.Contains(body, "(3D)") {
		t.Errorf("the row does not name the kind:\n%s", body)
	}
	if strings.Contains(body, "No web UI") || strings.Contains(body, "Web UI") {
		t.Errorf("the row offers a web UI:\n%s", body)
	}
}

// With only a trellis.cpp build on the machine, the form is not short of a
// build; with none, it names trellis.cpp.
func TestTrellisFormMissingBuild(t *testing.T) {
	s := trellisServer(t)
	for records, want := range map[string]bool{
		`[{"id":"` + trellisBuildID + `","project":"trellis.cpp","profile":"vulkan","git_ref":"main","git_sha":"6b9d57f000000000000000000000000000000000","status":"success","binary_path":"/nonexistent/trellis-server","commit_count":1}]`: false,
		`[]`: true,
	} {
		if err := os.WriteFile(filepath.Join(s.cfg.DataDir, "config", "builds.json"), []byte(records), 0o644); err != nil {
			t.Fatal(err)
		}
		s.builder = builder.NewBuilder(s.cfg.DataDir)
		missing := strings.Join(s.genFormChoices(s.gen).Missing, "; ")
		if strings.Contains(missing, "trellis.cpp build") != want {
			t.Errorf("builds %s: missing = %q", records, missing)
		}
	}
}

// Clients see a 3D instance once it has a reservation, with what a job may
// ask of it.
func TestTrellisServed(t *testing.T) {
	s := trellisServer(t)
	inst, _ := trellisInstance(t, s, 0)
	if got := s.genV1Models(); len(got) != 0 {
		t.Errorf("without a reservation, /v1/models lists %+v", got)
	}
	measured3D(t, s, inst.ID, 1536)
	got := s.genV1Models()
	if len(got) != 1 || got[0]["id"] != inst.ID {
		t.Fatalf("/v1/models lists %+v", got)
	}
	meta := got[0]["meta"].(map[string]any)
	for k, v := range map[string]any{
		"kind": "3d", "api": []string{"3d.jobs"}, "resolutions": []int{512, 1024, 1536}, "max_resolution": 1536,
		"faces": map[string]int{"min": 1000, "max": 500000}, "input_formats": []string{"png", "jpeg", "webp"},
	} {
		if fmt.Sprint(meta[k]) != fmt.Sprint(v) {
			t.Errorf("meta[%s] = %v, want %v", k, meta[k], v)
		}
	}
	if got := s.genModelGroup(); len(got.Rows) != 1 || got.Rows[0].Kind != "3d" {
		t.Errorf("Available models lists %+v", got.Rows)
	}
	for kind, want := range map[string]int{"3d": 1, "sound": 0, "4d": -1} {
		rec := httptest.NewRecorder()
		s.handleV1Models(rec, httptest.NewRequest("GET", "/v1/models?kind="+kind, nil))
		if want < 0 {
			if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), "vupscale, sound, 3d") {
				t.Errorf("?kind=%s: %d %s", kind, rec.Code, rec.Body)
			}
		} else if n := strings.Count(rec.Body.String(), `"model_set"`); rec.Code != http.StatusOK || n != want {
			t.Errorf("?kind=%s: %d with %d models, want %d", kind, rec.Code, n, want)
		}
	}
}

// The custom set form cannot make a trellis set, and does not offer one.
func TestTrellisCustomSetRefused(t *testing.T) {
	s := trellisServer(t)
	rec := httptest.NewRecorder()
	s.handleGenCreateSet(rec, htmxReq("POST", "/", url.Values{"name": {"My 3D"}, "kind": {"trellis"}}))
	if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), "TRELLIS.2 sets come only from the catalog") {
		t.Errorf("custom trellis set: %d %s", rec.Code, rec.Body.String())
	}
	if body := setFormFields(t, s, "kind=trellis"); strings.Contains(body, `name="slot_birefnet"`) {
		t.Errorf("the form offers a trellis set:\n%s", body)
	}
}

func TestTrellisKindLabels(t *testing.T) {
	if genKindLabel(generation.KindTrellis) != "3d" || genKindText(generation.KindTrellis) != "3D" {
		t.Error("kind label")
	}
	if genNotesSource(generation.KindTrellis) != enginenotes.SourceTrellis || !enginenotes.IsGeneration(enginenotes.SourceTrellis) {
		t.Error("engine notes source")
	}
	var labels []string
	for _, tag := range catalogTags(generation.KindTrellis, nil) {
		labels = append(labels, tag.Label)
	}
	if strings.Join(labels, ",") != "image,GLB" {
		t.Errorf("catalog tags = %v", labels)
	}
}

// Deleting a 3D instance removes its folder, which can hold the last
// picture and model. The model files that the folder links to stay, and so
// does the folder when the instance is not deleted.
func TestTrellisDeleteRemovesFolder(t *testing.T) {
	s := trellisServer(t)
	inst, _ := trellisInstance(t, s, 6656)
	dir := generation.InstanceDir(s.cfg.DataDir, inst.ID)
	model := filepath.Join(t.TempDir(), "ss_dec.gguf")
	for _, f := range []string{model, filepath.Join(dir, "tmp", "trellis-req-0.png")} {
		if err := os.MkdirAll(filepath.Dir(f), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(f, []byte("x"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.MkdirAll(filepath.Join(dir, "models"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(model, filepath.Join(dir, "models", "ss_dec.gguf")); err != nil {
		t.Fatal(err)
	}

	rec := httptest.NewRecorder()
	s.handleGenDeleteInstance(rec, instanceReq("DELETE", "/", "no-such-instance", "", nil))
	if _, err := os.Stat(dir); rec.Code != http.StatusNotFound || err != nil {
		t.Fatalf("delete of another instance: HTTP %d, folder: %v", rec.Code, err)
	}
	rec = httptest.NewRecorder()
	s.handleGenDeleteInstance(rec, instanceReq("DELETE", "/", inst.ID, "", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("delete: HTTP %d %s", rec.Code, rec.Body)
	}
	if _, err := os.Stat(dir); !os.IsNotExist(err) {
		t.Errorf("the instance's folder is still there: %v", err)
	}
	if _, err := os.Stat(model); err != nil {
		t.Errorf("the model file is gone: %v", err)
	}
}
