package api

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/go-chi/chi/v5"

	"github.com/tmac1973/llama-toolchest/internal/builder"
	"github.com/tmac1973/llama-toolchest/internal/patchsets"
)

// patchBuildsServer has an upstream build, a patched build of the tested
// rdna-boosts release, and one of a newer, untested release.
func patchBuildsServer(t *testing.T) *Server {
	t.Helper()
	set, _ := patchsets.Find("rdna-boosts")
	s := newTestServer(t)
	dir := s.cfg.DataDir
	if err := os.MkdirAll(filepath.Join(dir, "config"), 0o755); err != nil {
		t.Fatal(err)
	}
	records := `[
	  {"id":"b11880-rocm","profile":"rocm","git_ref":"b11880","git_sha":"0123456789abcdef0123456789abcdef01234567","status":"success","commit_count":11880},
	  {"id":"rdna-b13383-r578-rocm","profile":"rocm","git_ref":"` + set.Pinned.Tag + `","git_sha":"efaa60db0553f0a8f25c89cf62c573bddc22b911","status":"success","commit_count":13383,
	   "patch_set":"rdna-boosts","patch_release":"` + set.Pinned.Tag + `","patch_base":"` + set.Pinned.Base + `"},
	  {"id":"rdna-b13383-r999-rocm","profile":"rocm","git_ref":"v20-c4b6890f8-r999","git_sha":"1111111111111111111111111111111111111111","status":"success","commit_count":13383,
	   "patch_set":"rdna-boosts","patch_release":"v20-c4b6890f8-r999","patch_base":"` + set.Pinned.Base + `"}
	]`
	if err := os.WriteFile(filepath.Join(dir, "config", "builds.json"), []byte(records), 0o644); err != nil {
		t.Fatal(err)
	}
	s.builder = builder.NewBuilder(dir)
	return s
}

func TestPatchSetChoicesNeedTheirBackend(t *testing.T) {
	if got := patchSetChoices([]builder.Backend{{Name: "cpu", Available: true}, {Name: "rocm"}}); len(got) != 0 {
		t.Errorf("offered without ROCm: %+v", got)
	}
	got := patchSetChoices([]builder.Backend{{Name: "rocm", Available: true}})
	if len(got) != 1 || got[0].ID != "patchset:rdna-boosts" || got[0].Label != "llama.cpp + RDNA boosts" || got[0].Backends != "rocm" {
		t.Fatalf("choices = %+v", got)
	}
	if !strings.Contains(got[0].PatchNote, "c4b6890f8") || !strings.Contains(got[0].PatchNote, "20 patches") {
		t.Errorf("note = %q", got[0].PatchNote)
	}
	// The newest release can have another base and patch count.
	if n := got[0].PatchOtherNote; n == "" || strings.Contains(n, "c4b6890f8") || strings.Contains(n, "20 patches") {
		t.Errorf("latest note = %q", n)
	}
}

func TestBuildsPageOffersPatchSetWithROCm(t *testing.T) {
	withBackends(t, builder.Backend{Name: "rocm", Available: true}, builder.Backend{Name: "cpu", Available: true})
	s := newTestServer(t)
	rec := httptest.NewRecorder()
	s.handleBuildsPage(rec, httptest.NewRequest("GET", "/builds", nil))
	page := rec.Body.String()
	for _, want := range []string{`id="build-project"`, `value="patchset:rdna-boosts"`, "llama.cpp &#43; RDNA boosts", `data-patch-note="Upstream llama.cpp at c4b6890f8`} {
		if !strings.Contains(page, want) {
			t.Errorf("page lacks %s", want)
		}
	}
	// llama.cpp first, the patch set right after it.
	if strings.Index(page, `value="llama.cpp"`) > strings.Index(page, `value="patchset:rdna-boosts"`) {
		t.Error("patch set listed before llama.cpp")
	}
}

func TestPatchSetRefPicker(t *testing.T) {
	s := newTestServer(t)
	set, _ := patchsets.Find("rdna-boosts")
	req := httptest.NewRequest("GET", "/api/builds/refs?project=patchset:rdna-boosts&refresh=1", nil)
	req.Header.Set("HX-Request", "true")
	rec := httptest.NewRecorder()
	s.handleListRefs(rec, req)
	body := rec.Body.String()
	pinned := strings.Index(body, `value="`+set.Pinned.Tag+`" selected`)
	latest := strings.Index(body, `value="latest"`)
	if pinned < 0 || latest < pinned || !strings.Contains(body, "r578 (tested)") || !strings.Contains(body, "Newest (untested)") {
		t.Errorf("patch set ref picker:\n%s", body)
	}
	// No patch set clone yet: only the two choices and a note.
	if strings.Count(body, "<option") != 3 || !strings.Contains(body, "build it once") {
		t.Errorf("patch set ref picker before the first build:\n%s", body)
	}
}

func TestPatchRefOptionsListRecentReleases(t *testing.T) {
	set, _ := patchsets.Find("rdna-boosts")
	rels := []builder.PatchSetRelease{
		{Tag: "v20-6b9c0cfcb-r1", N: 1, BaseCount: 13500},
		{Tag: "v20-c4b6890f8-r600", N: 600, BaseCount: 13383},
		{Tag: set.Pinned.Tag, N: 578, BaseCount: 13383},
		{Tag: "v16-0123456789-r5", N: 5, BaseCount: -1},
	}
	for n := 599; n > 578; n-- {
		rels = append(rels, builder.PatchSetRelease{Tag: fmt.Sprintf("v20-c4b6890f8-r%d", n), N: n, BaseCount: 13383})
	}
	data := patchRefOptionsFor(set, rels, nil)
	if data.PatchRelease != set.Pinned.Tag || len(data.PatchRecent) != patchRecentMax {
		t.Fatalf("data = %+v", data)
	}
	if got := data.PatchRecent[0]; got.Ref != "v20-6b9c0cfcb-r1" || got.Label != "r1 · b13500" {
		t.Errorf("first recent = %+v", got)
	}
	if got := data.PatchRecent[2]; got.Label != "r5 · base 0123456789" {
		t.Errorf("unknown base = %+v", got)
	}
	for _, o := range data.PatchRecent {
		if o.Ref == set.Pinned.Tag {
			t.Error("the tested release is listed again as recent")
		}
	}
	if data := patchRefOptionsFor(set, nil, errors.New("build it once")); data.Error == "" || len(data.PatchRecent) != 0 {
		t.Errorf("error data = %+v", data)
	}
}

func TestPatchSetBuildOptionsAreLlamaCpps(t *testing.T) {
	s := newTestServer(t)
	rec := httptest.NewRecorder()
	s.handleProfileOptions(rec, httptest.NewRequest("GET", "/api/builds/options?project=patchset:rdna-boosts&profile=rocm", nil))
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "GGML_HIP_RCCL") {
		t.Errorf("options: %d\n%s", rec.Code, rec.Body)
	}
}

func TestTriggerPatchSetBuildGuards(t *testing.T) {
	s := newTestServer(t)
	post := func(project, profile, ref string) *httptest.ResponseRecorder {
		form := url.Values{"project": {project}, "profile": {profile}, "git_ref": {ref}}
		req := httptest.NewRequest("POST", "/api/builds", strings.NewReader(form.Encode()))
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		rec := httptest.NewRecorder()
		s.handleTriggerBuild(rec, req)
		return rec
	}
	for _, ref := range []string{"b13383", "v0.8.0", "c4b6890f8ae6051f1e6be32637de1319fc58fb61"} {
		if rec := post("patchset:rdna-boosts", "rocm", ref); rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), "only its releases") {
			t.Errorf("ref %s: %d %s", ref, rec.Code, rec.Body)
		}
	}
	if rec := post("patchset:nope", "rocm", ""); rec.Code != http.StatusNotFound {
		t.Errorf("unknown patch set: %d %s", rec.Code, rec.Body)
	}
	// A valid choice reaches the builder, which refuses the CPU profile
	// before it fetches anything.
	for _, ref := range []string{"", "latest", "v20-c4b6890f8-r220"} {
		if rec := post("patchset:rdna-boosts", "cpu", ref); rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), "rocm profiles") {
			t.Errorf("cpu profile, ref %q: %d %s", ref, rec.Code, rec.Body)
		}
	}
}

func TestBuildsListShowsPatchedBuilds(t *testing.T) {
	s := patchBuildsServer(t)
	req := httptest.NewRequest("GET", "/api/builds", nil)
	req.Header.Set("HX-Request", "true")
	rec := httptest.NewRecorder()
	s.handleListBuilds(rec, req)
	body := rec.Body.String()
	row := func(id string) string {
		i := strings.Index(body, id)
		if i < 0 {
			t.Fatalf("builds table lacks %s", id)
		}
		end := strings.Index(body[i:], "</tr>")
		return body[i : i+end]
	}
	if r := row("rdna-b13383-r578-rocm"); !strings.Contains(r, "RDNA boosts r578") || strings.Contains(r, "untested") || !strings.Contains(r, "Base: c4b6890 (b13383)") {
		t.Errorf("tested patched row: %s", r)
	}
	if r := row("rdna-b13383-r999-rocm"); !strings.Contains(r, "RDNA boosts r999") || !strings.Contains(r, "untested") || !strings.Contains(r, "not the tested release") {
		t.Errorf("untested patched row: %s", r)
	}
	if r := row("b11880-rocm"); strings.Contains(r, "RDNA") || strings.Contains(r, "untested") {
		t.Errorf("upstream row: %s", r)
	}
}

func TestBuildInfoShowsPatchSet(t *testing.T) {
	s := patchBuildsServer(t)
	info := func(id string) string {
		req := httptest.NewRequest("GET", "/api/builds/"+id+"/info", nil)
		req.Header.Set("HX-Request", "true")
		rctx := chi.NewRouteContext()
		rctx.URLParams.Add("id", id)
		req = req.WithContext(context.WithValue(req.Context(), chi.RouteCtxKey, rctx))
		rec := httptest.NewRecorder()
		s.handleBuildInfo(rec, req)
		return rec.Body.String()
	}
	body := info("rdna-b13383-r578-rocm")
	for _, want := range []string{"Patch set", "RDNA boosts r578", "(tested)", "releases/tag/v20-c4b6890f8-r578", "<code>c4b6890</code> · b13383"} {
		if !strings.Contains(body, want) {
			t.Errorf("info lacks %q:\n%s", want, body)
		}
	}
	if body := info("b11880-rocm"); strings.Contains(body, "Patch set") {
		t.Errorf("upstream info shows a patch set:\n%s", body)
	}
}

// "Auto" passes over patched builds while an upstream build can run, even
// one that ranks lower; with only patched builds it takes one. A saved
// choice is honoured.
func TestResolveBuildAutoSkipsPatchedBuilds(t *testing.T) {
	s := patchBuildsServer(t)
	if got := s.resolveBuild(""); got == nil || got.ID != "b11880-rocm" {
		t.Errorf("Auto = %v, want b11880-rocm", got)
	}
	if got := s.resolveBuild("rdna-b13383-r578-rocm"); got == nil || got.ID != "rdna-b13383-r578-rocm" {
		t.Errorf("saved patched build = %v", got)
	}
	if err := s.builder.Delete("b11880-rocm"); err != nil {
		t.Fatal(err)
	}
	if got := s.resolveBuild(""); got == nil || got.PatchSet != "rdna-boosts" {
		t.Errorf("Auto with only patched builds = %v", got)
	}
}

// A patched build gets the launch options of upstream at its base. b13383
// is new enough for the router memory option.
func TestPatchedBuildTargetIsItsBase(t *testing.T) {
	s := patchBuildsServer(t)
	b, _ := s.builder.Find("rdna-b13383-r578-rocm")
	got := buildTarget(b)
	want := buildTarget(&builder.BuildResult{Profile: "rocm", CommitCount: 13383})
	if !reflect.DeepEqual(got, want) {
		t.Errorf("target = %+v, want %+v", got, want)
	}
	if got.Version != 13383 || !got.RouterMemoryOption() || !got.DraftUBatchOption() {
		t.Errorf("target %+v: router memory %v, draft ubatch %v", got, got.RouterMemoryOption(), got.DraftUBatchOption())
	}
}

func TestJobsAcceptPatchedBuilds(t *testing.T) {
	s := patchBuildsServer(t)
	if err := refuseForkJobBuild(s.builder, "rdna-b13383-r578-rocm"); err != nil {
		t.Errorf("patched build refused as a job build: %v", err)
	}
	// List feeds the job form and the router; patched builds are in it.
	found := false
	for _, b := range s.builder.List() {
		found = found || b.ID == "rdna-b13383-r578-rocm"
	}
	if !found {
		t.Error("patched build not in the llama.cpp builds")
	}
}

func TestBuildPickersLabelPatchedBuilds(t *testing.T) {
	data := jobFormData(t)
	data.Builds = []buildOpt{{ID: "b1", Profile: "rocm"}, {ID: "rdna-b13383-r578-rocm", Profile: "rocm", PatchLabel: "RDNA boosts r578"}}
	out := renderJobFormPartial(t, data)
	if !strings.Contains(out, ", RDNA boosts r578)") || strings.Count(out, "RDNA boosts") != 1 {
		t.Errorf("job form build labels:\n%s", out)
	}

	s := patchBuildsServer(t)
	choices, _ := s.serverBuildChoices("")
	labels := map[string]string{}
	for _, c := range choices {
		labels[c.ID] = c.PatchLabel
	}
	if labels["rdna-b13383-r578-rocm"] != "RDNA boosts r578" || labels["rdna-b13383-r999-rocm"] != "RDNA boosts r999" || labels["b11880-rocm"] != "" {
		t.Errorf("server picker labels = %v", labels)
	}
}
