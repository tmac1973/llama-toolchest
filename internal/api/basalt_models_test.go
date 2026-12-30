package api

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/tmac1973/llama-toolchest/internal/basalt"
	"github.com/tmac1973/llama-toolchest/internal/models"
	"github.com/tmac1973/llama-toolchest/internal/modelsource"
	"github.com/tmac1973/llama-toolchest/internal/monitor"
	"github.com/tmac1973/llama-toolchest/internal/testutil"
)

// basaltModelRig is a rig without model files, with a Hugging Face that has
// the repo acme/ds: a pack in one file, a pack in two parts in a folder,
// and other files. acme/none has no packs.
func basaltModelRig(t *testing.T) (*basaltRig, *radDownloadFake) {
	t.Helper()
	r := newBasaltRig(t)
	if err := os.RemoveAll(r.basaltModelsDir()); err != nil {
		t.Fatal(err)
	}
	return r, fakeHub(t, r.Server, map[string][]modelsource.RepoFile{
		"acme/ds": {
			{Path: "README.md", Size: 5}, {Path: "ds-IQ1.basalt", Size: 100}, {Path: "ds-IQ1.basalt.sha256", Size: 64},
			{Path: "full/ds-01.basalt", Size: 300}, {Path: "full/ds-02.basalt", Size: 200},
		},
		"acme/none": {{Path: "a.gguf", Size: 5}},
	})
}

const (
	basaltOnePath = "acme--ds/ds-IQ1.basalt"
	basaltTwoPath = "acme--ds/full/ds-01.basalt"
)

var (
	basaltOneForm = url.Values{"repo": {"acme/ds"}, "file": {"ds-IQ1.basalt"}}
	basaltTwoForm = url.Values{"repo": {"acme/ds"}, "file": {"full/ds-01.basalt"}}
)

// models sends a request to the models API and wants the status code and,
// when it is not empty, the text in the answer.
func (r *basaltRig) models(t *testing.T, method, path, body string, code int, text string) string {
	t.Helper()
	rec := radianceAPI(r.Server, method, "/api/basalt/models"+path, body)
	if rec.Code != code || !strings.Contains(rec.Body.String(), text) {
		t.Fatalf("%s %s: %d %s\nwant %d with %q", method, path, rec.Code, rec.Body, code, text)
	}
	return rec.Body.String()
}

// packState waits until a pack has a state.
func (r *basaltRig) packState(t *testing.T, form url.Values, state string) basaltPackJSON {
	t.Helper()
	var got basaltPackJSON
	testutil.EventuallyMsg(t, func() bool {
		got = basaltPackJSON{}
		if err := json.Unmarshal([]byte(r.models(t, "GET", "/status?"+form.Encode(), "", http.StatusOK, "")), &got); err != nil {
			t.Fatal(err)
		}
		return got.State == state
	}, func() string { return got.State + " " + got.Error + ", want " + state })
	return got
}

func (r *basaltRig) onDisk(rel string) int64 {
	info, err := os.Stat(filepath.Join(r.basaltModelsDir(), rel))
	if err != nil {
		return -1
	}
	return info.Size()
}

// A pack in two parts is one model: in the repo's list, in the download, on
// the Models page and when it is deleted.
func TestBasaltDownloadPackInParts(t *testing.T) {
	r, fake := basaltModelRig(t)
	list := r.models(t, "GET", "/repo?repo=acme/ds", "", http.StatusOK, `"path":"`+basaltTwoPath+`","state":"missing","percent":0,"size_bytes":500`)
	if strings.Contains(list, "ds-02") || strings.Contains(list, "sha256") {
		t.Errorf("the list has files that are no packs: %s", list)
	}
	r.htmx(t, "GET", "/api/basalt/models/repo?repo=acme/ds", nil, http.StatusOK, "ds-IQ1.basalt", "500 B in 2 files")
	r.htmx(t, "GET", "/api/basalt/models/repo?repo=acme/none", nil, http.StatusOK, "acme/none has no <code>.basalt</code> files")

	fake.hold["acme/ds/full/ds-02.basalt"] = true
	r.htmx(t, "POST", "/api/basalt/models/download", basaltTwoForm, http.StatusOK, "<progress", "/api/basalt/models/status?file=full%2Fds-01.basalt&repo=acme%2Fds")
	testutil.Eventually(t, func() bool { return r.onDisk(basaltTwoPath) == 300 && r.onDisk("acme--ds/full/ds-02.basalt.part") > 0 }, "part 1 did not arrive")
	r.htmx(t, "GET", "/api/basalt/models", nil, http.StatusOK, "full/ds-01.basalt", "2 files", "<progress", "every 3s")
	if form := r.page(t, "GET", "/form", nil, http.StatusOK).Body.String(); strings.Contains(form, "ds-01") {
		t.Error("the dialog offers a pack that is not there in full")
	}
	close(fake.release)
	r.packState(t, basaltTwoForm, downloadDone)
	r.htmx(t, "GET", "/api/basalt/models/status?"+basaltTwoForm.Encode(), nil, http.StatusOK, "Downloaded")

	r.models(t, "GET", "", "", http.StatusOK, `[{"path":"`+basaltTwoPath+`","repo":"acme/ds","size_bytes":500,"used_by":[],"state":"done"}]`)
	if fake.count("acme/ds/ds-IQ1.basalt") != 0 {
		t.Error("the other pack was downloaded too")
	}
	if n := r.registry.ScanModels(); n != 0 || len(r.registry.List()) != 0 {
		t.Errorf("the LLM scan found %d models", n)
	}
	r.htmx(t, "DELETE", "/api/basalt/models?path="+basaltTwoPath, nil, http.StatusOK, "No Basalt models yet")
	if entries, err := os.ReadDir(r.basaltModelsDir()); err != nil || len(entries) != 0 {
		t.Errorf("after the delete: %v %v", entries, err)
	}
}

// A download that stopped shows on the Models page with what is there, and
// goes on from it. After a restart it does so by itself while Basalt is on.
func TestBasaltDownloadResumes(t *testing.T) {
	r, fake := basaltModelRig(t)
	fake.hold["acme/ds/ds-IQ1.basalt"] = true
	r.models(t, "POST", "/download", `{"repo":"acme/ds","file":"ds-IQ1.basalt"}`, http.StatusOK, `"state":"downloading"`)
	testutil.Eventually(t, func() bool { return r.onDisk(basaltOnePath+".part") == 50 }, "half of the file did not arrive")
	d, _ := r.basaltDLs.Get(basaltOnePath)
	recs := r.downloader.Interrupted()
	if len(recs) != 1 {
		t.Fatalf("interrupted downloads: %+v", recs)
	}
	r.cancelRunning(d.IDs)
	r.packState(t, basaltOneForm, downloadUnfinished)
	r.htmx(t, "GET", "/api/basalt/models", nil, http.StatusOK, "50% downloaded", "Resume")

	// As after a restart: nothing is known but the file.
	r.basaltDLs.Delete(basaltOnePath)
	r.cfg.BasaltEnabled = false
	r.resumeInterruptedDownloads(recs)
	r.cfg.BasaltEnabled = true
	if got := r.packState(t, basaltOneForm, downloadUnfinished); got.SizeBytes != 0 {
		t.Errorf("pack = %+v", got)
	}
	r.htmx(t, "GET", "/api/basalt/models", nil, http.StatusOK, "50 B downloaded", "Resume")
	r.models(t, "GET", "", "", http.StatusOK, `"state":"unfinished"`)

	close(fake.release)
	r.resumeInterruptedDownloads(append(recs, recs...))
	r.packState(t, basaltOneForm, downloadDone)
	if got := r.onDisk(basaltOnePath); got != 100 {
		t.Errorf("%d bytes on disk", got)
	}
}

// A refused download says why, and nothing stays that looks like a model.
func TestBasaltDownloadRefusals(t *testing.T) {
	r, _ := basaltModelRig(t)
	hub := r.hfRepoFake.(*hfFake)
	for _, bad := range []string{
		`{"repo":"../x","file":"a.basalt"}`, `{"repo":"acme/..","file":"a.basalt"}`, `{"repo":"acme/ds","file":"../a.basalt"}`,
		`{"repo":"acme/ds","file":"/a.basalt"}`, `{"repo":"acme/ds","file":"x/../ds-IQ1.basalt"}`, `{"repo":"acme/ds","file":"README.md"}`, `{"repo":"acme/ds"}`,
	} {
		r.models(t, "POST", "/download", bad, http.StatusBadRequest, "is not a ")
	}
	r.models(t, "GET", "/repo?repo=../x", "", http.StatusBadRequest, "is not a Hugging Face repo")
	r.models(t, "GET", "/status?repo=acme/ds&file=../a.basalt", "", http.StatusBadRequest, "")
	r.models(t, "DELETE", "?path=../../config/basalt.json", "", http.StatusNotFound, "no Basalt model")
	r.models(t, "POST", "/download", `{"repo":"acme/ds","file":"full/ds-02.basalt"}`, http.StatusBadGateway, "has no pack full/ds-02.basalt")
	r.models(t, "POST", "/download", `{"repo":"acme/none","file":"a.basalt"}`, http.StatusBadGateway, "has no pack a.basalt")

	// The Hub says 1 PB, then a size that the file does not have.
	size := &hub.files["acme/ds"][1].Size
	*size = 1e15
	r.models(t, "POST", "/download", `{"repo":"acme/ds","file":"ds-IQ1.basalt"}`, http.StatusInsufficientStorage, "Not enough disk space")
	*size = 90
	r.models(t, "POST", "/download", `{"repo":"acme/ds","file":"ds-IQ1.basalt"}`, http.StatusOK, "")
	if got := r.packState(t, basaltOneForm, downloadFailed); got.Error == "" {
		t.Error("no reason for the failure")
	}
	r.htmx(t, "GET", "/api/basalt/models", nil, http.StatusOK, "ds-IQ1.basalt", "Failed: ", "Retry")
	if r.onDisk(basaltOnePath) >= 0 {
		t.Error("a file of the wrong size is there")
	}
	r.models(t, "DELETE", "?path="+basaltOnePath, "", http.StatusNoContent, "")
	if n := len(r.downloader.ListFailed()); n != 0 {
		t.Errorf("%d failed downloads are listed after the delete", n)
	}
}

func TestMissingBytes(t *testing.T) {
	root := t.TempDir()
	os.MkdirAll(filepath.Join(root, "a--b"), 0o755)
	for name, size := range map[string]int{"done": 10, "half.part": 4, "long.part": 30} {
		os.WriteFile(filepath.Join(root, "a--b", name), make([]byte, size), 0o644)
	}
	files := []modelsource.RepoFile{{Path: "done", Size: 10}, {Path: "half", Size: 10}, {Path: "long", Size: 10}, {Path: "new", Size: 10}}
	if got := missingBytes(root, wantedFiles("a/b", files)); got != 6+10+10 {
		t.Errorf("missing = %d", got)
	}
}

// A model in use cannot be deleted. One that no instance uses can be added
// to a new or an existing one, through the dialog.
func TestBasaltModelsPage(t *testing.T) {
	r, _ := basaltModelRig(t)
	for _, f := range []string{"q4.basalt", "gemma.basalt", "spare & co.basalt"} {
		writeBasaltFile(t, r.Server, f)
	}
	r.call(t, "POST", "", basaltMainJSON, http.StatusCreated, "")
	page := r.htmx(t, "GET", "/api/basalt/models", nil, http.StatusOK, "Remove the model from the instance", "New instance",
		`href="/server?basalt_file=spare+%26+co.basalt&basalt_instance=main#basalt"`).Body.String()
	if n := strings.Count(page, "Add to an instance"); n != 1 {
		t.Errorf("%d menus, want one for the unused file:\n%s", n, page)
	}
	if got := findTab(t, r.modelsTabBar().Tabs, tabBasalt); got.Count != "3 models" {
		t.Errorf("tab = %+v", got)
	}

	form := submitted(t, r.page(t, "GET", "/form?id=main&file="+url.QueryEscape("spare & co.basalt"), nil, http.StatusOK).Body.String())
	if got := strings.Join(form["model_file"], " | "); got != "q4.basalt | gemma.basalt | spare & co.basalt" {
		t.Errorf("files in the dialog: %s", got)
	}
	if got := form["model_context_k"][2] + " " + form["model_vision"][2]; got != "32 off" {
		t.Errorf("settings of the added model: %s", got)
	}
	form = submitted(t, r.page(t, "GET", "/form?file=q4.basalt", nil, http.StatusOK).Body.String())
	if got := form["model_file"]; len(got) != 1 || got[0] != "q4.basalt" || form.Get("id") != "" {
		t.Errorf("new instance: %v", form)
	}

	r.models(t, "DELETE", "?path=gemma.basalt", "", http.StatusConflict, "is used by the Basalt instance main")
	r.call(t, "PUT", "/main", `{"id":"main","gpu":0,"image":"basalt:1","models":[{"name":"qwen4","file":"q4.basalt"}]}`, http.StatusOK, "")
	r.models(t, "DELETE", "?path=gemma.basalt", "", http.StatusNoContent, "")
	if r.onDisk("gemma.basalt") >= 0 || r.onDisk("q4.basalt") < 0 {
		t.Error("the wrong file was deleted")
	}
}

// The dialog for a tested pack has its settings.
func TestBasaltFormForTestedModel(t *testing.T) {
	r, _ := basaltModelRig(t)
	c := basalt.CuratedModels()[0]
	p := filepath.Join(r.basaltModelsDir(), c.Entry.File)
	os.MkdirAll(filepath.Dir(p), 0o755)
	os.WriteFile(p, nil, 0o644)
	if err := os.Truncate(p, c.SizeBytes); err != nil { // sparse
		t.Fatal(err)
	}
	form := submitted(t, r.page(t, "GET", "/form?file="+url.QueryEscape(c.Entry.File), nil, http.StatusOK).Body.String())
	got := form.Get("model_name") + " " + form.Get("model_context_k") + " " + form.Get("model_kv") + " " + form.Get("model_curated")
	if want := fmt.Sprintf("%s %d %s %s", c.Entry.Name, c.Entry.MaxContext/1024, c.Entry.KV, c.ID); got != want {
		t.Errorf("settings = %s, want %s", got, want)
	}
	// The catalog knows it as downloaded, also when it was copied by hand.
	r.htmx(t, "GET", "/api/basalt/models/catalog", nil, http.StatusOK, c.Title, "32.0 GiB", fmt.Sprintf("tested with a context of %dK and KV cache %s", c.Entry.MaxContext/1024, c.Entry.KV), "Downloaded")
	if err := os.Rename(p, filepath.Join(r.basaltModelsDir(), filepath.Base(p))); err != nil {
		t.Fatal(err)
	}
	if body := r.htmx(t, "GET", "/api/basalt/models/catalog", nil, http.StatusOK, "Downloaded").Body.String(); strings.Count(body, "/api/basalt/models/download") != len(basalt.CuratedModels())-1 {
		t.Error("the catalog does not offer just the packs that are not on the disk")
	}
}

// The note about the size compares with the largest Blackwell GPU and the
// RAM, and needs both.
func TestBasaltLargerThanMemory(t *testing.T) {
	r, _ := basaltModelRig(t)
	const vram, ram = 16303, 64000
	limit := int64(vram+ram) << 20
	pack := func(size int64) basaltPack {
		return basaltPack{basaltTarget: basaltTarget{Repo: "acme/ds", File: "ds-IQ1.basalt"}, SizeBytes: size}
	}
	if r.basaltPackView(pack(1 << 60)).Larger {
		t.Error("a note without a known RAM size")
	}
	r.testHardware = &models.Hardware{RAMTotalMiB: ram}
	if r.basaltPackView(pack(limit)).Larger || !r.basaltPackView(pack(limit+1)).Larger {
		t.Errorf("the note is not at %d bytes", limit)
	}
	r.hfRepoFake.(*hfFake).files["acme/ds"][1].Size = limit + 1
	body := r.htmx(t, "GET", "/api/basalt/models/repo?repo=acme/ds", nil, http.StatusOK, "15.9 GiB of VRAM and 62.5 GiB of RAM", "guides/basalt/#larger-than-memory").Body.String()
	if n := strings.Count(body, "Basalt may read a part from the disk"); n != 1 {
		t.Errorf("%d notes for one large pack:\n%s", n, body)
	}
	r.testGPUReadings = func() []monitor.GPUInfo { return []monitor.GPUInfo{{Arch: "sm_89", VRAMTotalMiB: vram}} }
	if r.basaltPackView(pack(limit + 1)).Larger {
		t.Error("a note without a Blackwell GPU")
	}
}

// The tabs are there while Basalt is on, and the routes refuse otherwise.
func TestBasaltModelTabs(t *testing.T) {
	r, _ := basaltModelRig(t)
	pages := func() string {
		var out strings.Builder
		for _, h := range []http.HandlerFunc{r.handleModelsPage, r.handleModelsBrowsePage} {
			rec := httptest.NewRecorder()
			h(rec, httptest.NewRequest("GET", "/", nil))
			out.WriteString(rec.Body.String())
		}
		return out.String()
	}
	parts := []string{`id="panel-basalt"`, `id="basalt-models"`, `id="basalt" aria-controls="basalt-catalog"`, `id="basalt-catalog"`}
	on := pages()
	r.cfg.BasaltEnabled = false
	off := pages()
	for _, part := range parts {
		if !strings.Contains(on, part) || strings.Contains(off, part) {
			t.Errorf("%s: with Basalt on %v, off %v", part, strings.Contains(on, part), strings.Contains(off, part))
		}
	}
	for _, path := range []string{"", "/catalog", "/repo?repo=acme/ds", "/search", "/status?repo=acme/ds&file=a.basalt"} {
		r.models(t, "GET", path, "", http.StatusConflict, "Basalt is switched off")
	}
	r.models(t, "POST", "/download", `{"repo":"acme/ds","file":"ds-IQ1.basalt"}`, http.StatusConflict, "Basalt is switched off")
	r.models(t, "DELETE", "?path=a.basalt", "", http.StatusConflict, "Basalt is switched off")
	// What the pages poll goes away without an error.
	for _, path := range []string{"", "/status?" + basaltOneForm.Encode()} {
		if body := r.htmx(t, "GET", "/api/basalt/models"+path, nil, http.StatusOK).Body.String(); strings.TrimSpace(body) != "" {
			t.Errorf("%s: %s", path, body)
		}
	}
}
