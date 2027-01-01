package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/tmac1973/llama-toolchest/internal/huggingface"
	"github.com/tmac1973/llama-toolchest/internal/models"
	"github.com/tmac1973/llama-toolchest/internal/modelsource"
	"github.com/tmac1973/llama-toolchest/internal/strata"
	"github.com/tmac1973/llama-toolchest/internal/testutil"
)

func TestStrataModelSearch(t *testing.T) {
	r, _ := strataModelRig(t)
	list := []huggingface.TaggedModel{
		{ID: "acme/own", Downloads: 90, Likes: 7, Tags: []string{"strata", "license:apache-2.0"}, LastModified: time.Date(2026, 12, 15, 0, 0, 0, 0, time.UTC)},
		{ID: "fan/tune", Tags: []string{"license:other"}, Gated: true},
		{ID: "fan/bare"},
	}
	var asked []huggingface.TagSearch
	var fail error
	r.tagSearchFake = func(_ context.Context, ts huggingface.TagSearch) ([]huggingface.TaggedModel, error) {
		asked = append(asked, ts)
		return list, fail
	}
	for range 2 {
		body := r.pageText("/models/search?q=+tune&sort=likes",
			"has a tested model", "apache-2.0 · 90 downloads · 7 likes · updated 2026-12-15",
			"own license", "license not given", "Gated: accept its terms", "/api/strata/models/repo?repo=fan/tune")
		r.without(t, body, "more repos", "did not find this repo")
	}
	if len(asked) != 1 || asked[0] != (huggingface.TagSearch{Tag: "strata", Query: "tune", Sort: "likes", Limit: 200}) {
		t.Errorf("asked the Hub %+v", asked)
	}
	r.call("GET", "/models/search?q=tune&sort=likes", "", http.StatusOK,
		`{"repo":"fan/tune","license":"other","downloads":0,"likes":0,"gated":true,"last_modified":"0001-01-01T00:00:00Z","tested":false}`)

	// The full name of a repo lists it, also when the search does not find
	// it. The address of its page does the same.
	r.without(t, r.pageText("/models/search?q=FAN/Tune", "fan/tune"), "did not find this repo", "FAN/Tune")
	r.pageText("/models/search?q=https://huggingface.co/fan/other/", "The search did not find this repo", "/api/strata/models/repo?repo=fan/other")
	if last := asked[len(asked)-1]; last != (huggingface.TagSearch{Tag: "strata", Query: "fan/other", Limit: 200}) {
		t.Errorf("asked the Hub %+v", last)
	}

	for len(list) < strataSearchLimit {
		list = append(list, list[2])
	}
	r.pageText("/models/search?q=many", "more repos than one search reads (200)")
	list = nil
	r.pageText("/models/search?q=nothing", "No repos tagged strata match “nothing”. To list a repo without the tag, type its full name")
	fail = errors.New("offline")
	r.page("GET", "/models/search?q=x", nil, http.StatusBadGateway, "Offline")
	r.call("GET", "/models/search?q=x", "", http.StatusBadGateway, `{"error":"offline"}`)
}

// strataRepoRig is a rig with the community repo fan/tune, whose small files
// count as models. The fake scan takes each folder for one model.
func strataRepoRig(t *testing.T) (*strataRig, *radDownloadFake) {
	t.Helper()
	r := newStrataRig(t)
	t.Cleanup(strata.ReplaceMinModel(100))
	return r, fakeHub(t, r.Server, fanRepos())
}

// fanRepos are the repos of strataRepoRig.
func fanRepos() map[string][]modelsource.RepoFile {
	var files []modelsource.RepoFile
	for name, size := range map[string]int64{
		"README.md": 5, "unknown/unknown.gguf": 900, "glimmer/glimmer.gguf": 800, "mmproj-A-Q8.gguf": 30, "mmproj-A-BF16.gguf": 60, "extra/draft-mtp-Q4.gguf": 40,
		"pack/nemo.strata": 700, "table/no-table.gguf": 650, "q/qwen.gguf": 1000, "small.gguf": 99, "x/model.safetensors": 5000,
		"split/m-00001-of-00002.gguf": 300, "split/m-00002-of-00002.gguf": 310,
	} {
		files = append(files, modelsource.RepoFile{Path: name, Size: size, SHA256: xSum(size)})
	}
	for i, name := range nemoTokenizer {
		files = append(files, modelsource.RepoFile{Path: "pack/tokenizer/" + name, Size: int64(i + 1), SHA256: xSum(int64(i + 1))})
	}
	slices.SortFunc(files, func(a, b modelsource.RepoFile) int { return strings.Compare(a.Path, b.Path) })
	return map[string][]modelsource.RepoFile{"fan/tune": files, "fan/weights": {{Path: "model.safetensors", Size: 5}, {Path: "small.gguf", Size: 5}}}
}

// choice is the address of a model of fan/tune with some companion files.
func choice(model string, with ...string) string {
	return "/models/choice?" + url.Values{"repo": {"fan/tune"}, "model": {model}, "with": with}.Encode()
}

func (r *strataRig) repo(name string) (out strataRepoJSON) {
	r.t.Helper()
	if err := json.Unmarshal([]byte(r.call("GET", "/models/repo?repo="+name, "", http.StatusOK, "")), &out); err != nil {
		r.t.Fatal(err)
	}
	return out
}

func TestStrataRepo(t *testing.T) {
	r, _ := strataRepoRig(t)
	got := r.repo("fan/tune")
	var lines []string
	for _, m := range got.Models {
		known := "-"
		if m.Known != nil {
			known = m.Known.Family + "/" + m.Known.Build
		}
		lines = append(lines, fmt.Sprint(strings.Join(m.Files, " "), " ", m.SizeBytes, " ", m.State, " ", known, " ", len(m.Companions), " ", m.Missing))
	}
	const tokens = " pack/tokenizer/chat_template.jinja pack/tokenizer/generation_config.json pack/tokenizer/tekken.json pack/tokenizer/tokenizer.json"
	const with = " extra/draft-mtp-Q4.gguf mmproj-A-Q8.gguf"
	want := []string{
		"split/m-00001-of-00002.gguf" + with + " 610 missing qwen3.6-35b-a3b/UD-Q4 3 []",
		"table/no-table.gguf" + with + " 650 missing qwen3.6-35b-a3b/UD-Q4 3 [table.gguf]",
		"pack/nemo.strata" + tokens + " 700 missing nemochonk/Compact 0 []",
		"glimmer/glimmer.gguf" + with + " 800 missing glimmer/Q4 3 []",
		"q/qwen.gguf" + with + " 1000 missing qwen3.6-35b-a3b/UD-Q4 3 []",
		"unknown/unknown.gguf" + with + " 900 missing - 3 []",
	}
	if !got.Checked || got.Note != "" || !slices.Equal(lines, want) {
		t.Errorf("checked %v %q, models\n%s\nwant\n%s", got.Checked, got.Note, strings.Join(lines, "\n"), strings.Join(want, "\n"))
	}

	body := r.pageText("/models/repo?repo=fan/tune", "Strata knows it: Glimmer Q4", "Strata does not know it", "Strata probably cannot start this model.",
		"It also needs <code>table.gguf</code> (3.0 GiB). That file is not in this download.", "in 2 files",
		`name="with" value="mmproj-A-Q8.gguf" checked`, `name="with" value="mmproj-A-BF16.gguf">`, "Draft model", "Image input", "Download (870 B)")
	r.without(t, body, "small.gguf", "safetensors")
	if _, scans := r.counts(); scans != 1 {
		t.Errorf("%d scans, want 1 for the same files", scans)
	}

	r.pageText("/models/repo?repo=fan/weights", "This repo has no <code>.strata</code> or <code>.gguf</code> file with a model.")
	r.call("GET", "/models/repo?repo=fan/weights", "", http.StatusOK, `"models":[]`)
	r.page("GET", "/models/repo?repo=fan", nil, http.StatusBadRequest, "is not a Hugging Face repo")
	r.hfRepoFake.(*hfFake).err = errors.New("the terms of this repo are not accepted")
	r.page("GET", choice("unknown/x.gguf"), nil, http.StatusNotFound, "has no model")
	r.page("GET", choice("glimmer/glimmer.gguf", "README.md"), nil, http.StatusBadRequest, "does not go with")
}

// Without an image the list has the models, and says why Strata did not look
// at them.
func TestStrataRepoWithoutImage(t *testing.T) {
	r, _ := strataRepoRig(t)
	r.eng.Mu.Lock()
	r.eng.Images = map[string]bool{}
	r.eng.Mu.Unlock()
	body := r.pageText("/models/repo?repo=fan/tune", "Strata is not on this machine yet", "glimmer/glimmer.gguf")
	r.without(t, body, "Strata knows it", "Strata does not know it", "probably cannot")
	if got := r.repo("fan/tune"); got.Checked || got.Note == "" || len(got.Models) != 6 || got.Models[0].Known != nil {
		t.Errorf("%+v", got)
	}

	// After the download, the button gets the image, and then Strata looks.
	const glimmer = "glimmer/glimmer.gguf"
	r.download(glimmer)
	r.checked(choice(glimmer), "Get Strata to check this build.", `hx-post="/api/strata/image"`)
	r.page("POST", "/image", nil, http.StatusOK)
	r.checked(choice(glimmer), "Ready: Strata can start it as Glimmer Q4.")
}

// download gets files of fan/tune, and waits for them.
func (r *strataRig) download(files ...string) {
	r.t.Helper()
	target := strataTarget{Repo: "fan/tune", Files: files}
	r.page("POST", "/models/download", target.values(), http.StatusOK)
	r.state(target, downloadDone)
}

// checked waits until Strata has looked at a choice, and wants the texts.
func (r *strataRig) checked(path string, texts ...string) string {
	r.t.Helper()
	var body string
	testutil.EventuallyMsg(r.t, func() bool {
		body = r.pageText(path)
		return strings.Contains(body, texts[0])
	}, func() string { return body })
	return r.pageText(path, texts...)
}

func TestStrataAfterDownload(t *testing.T) {
	r, fake := strataRepoRig(t)
	const glimmer, image = "glimmer/glimmer.gguf", "mmproj-A-BF16.gguf"

	// The choice of files is what downloads.
	r.without(t, r.pageText(choice(glimmer, image), "Download (860 B)", `"file":["glimmer/glimmer.gguf","mmproj-A-BF16.gguf"]`), "Strata looks", "Ready")
	r.download(glimmer, image)
	body := r.checked(choice(glimmer, image), "Ready: Strata can start it as Glimmer Q4.", "/server?strata_file=strata%2Ffan--tune%2Fglimmer%2Fglimmer.gguf#strata")
	r.without(t, body, "every 2s", "load delay", "Delete")
	// Other files of the same model are a download of their own.
	r.pageText(choice(glimmer, image, "extra/draft-mtp-Q4.gguf"), "Download (40 B)")

	// The link opens the dialog with the model and its settings.
	form := submitted(t, r.page("GET", "/instances/form?file=strata/fan--tune/"+glimmer, nil, http.StatusOK, "Add instance").Body.String())
	if form.Get("model") != "glimmer/Q4:strata/fan--tune/"+glimmer || form.Get("model_name") != "glimmer" || form.Get("vision") != "gpu" || form.Get("context") != "65536" {
		t.Errorf("form %v", form)
	}
	form = submitted(t, r.page("GET", "/instances/form?file=strata/gone.gguf", nil, http.StatusOK).Body.String())
	if form.Get("model") != "" {
		t.Errorf("form for a file that is not there: %v", form)
	}

	// The tokenizer comes with a model in Strata's own format.
	r.pageText(choice("pack/nemo.strata"), "Download (710 B)", "pack/tokenizer/tekken.json")

	r.download("table/no-table.gguf")
	body = r.checked(choice("table/no-table.gguf"), "Files missing. Strata cannot start it yet.", "Missing: table.gguf (3.0 GiB)")
	r.without(t, body, "Add an instance", "Ready")

	r.download("unknown/unknown.gguf")
	body = r.checked(choice("unknown/unknown.gguf"), "Strata cannot run this build. Strata does not support the architecture mystery.", "hx-delete=\"/api/strata/models?path=strata/fan--tune/unknown/unknown.gguf\"")
	r.without(t, body, "Add an instance")
	rec := r.page("DELETE", "/models?path=strata/fan--tune/unknown/unknown.gguf", nil, http.StatusOK)
	if got := rec.Header().Get("HX-Trigger"); !strings.Contains(got, "strataFilesChanged") {
		t.Errorf("HX-Trigger = %q", got)
	}
	r.pageText(choice("unknown/unknown.gguf"), "Download (900 B)")

	// A file that came while no scan ran is looked at.
	r.writeModel("strata/fan--tune/pack/nemo.strata", 700)
	for i, name := range nemoTokenizer {
		r.writeModel("strata/fan--tune/pack/tokenizer/"+name, i+1)
	}
	r.checked(choice("pack/nemo.strata"), "Ready: Strata can start it as NemoChonk Compact.")
	if n := fake.count("fan/tune/pack/nemo.strata"); n != 0 {
		t.Errorf("%d downloads of a file that is there", n)
	}
}

// Two models of a repo share their draft model. While the first one gets it,
// the second one can start too, and gets its own file.
func TestStrataSharedCompanion(t *testing.T) {
	r, fake := strataRepoRig(t)
	const draft = "extra/draft-mtp-Q4.gguf"
	fake.hold["fan/tune/"+draft] = true
	glimmer, qwen := strataTarget{Repo: "fan/tune", Files: []string{"glimmer/glimmer.gguf", draft}}, strataTarget{Repo: "fan/tune", Files: []string{"q/qwen.gguf", draft}}
	r.page("POST", "/models/download", glimmer.values(), http.StatusOK, "every 2s")
	testutil.Eventually(t, func() bool { return fake.count("fan/tune/"+draft) == 1 }, "the shared file is not asked for")
	r.without(t, r.pageText(choice("q/qwen.gguf", draft), "Download (1.0 KiB)"), "every 2s")
	r.page("POST", "/models/download", qwen.values(), http.StatusOK, "every 2s")
	close(fake.release)
	r.state(glimmer, downloadDone)
	r.state(qwen, downloadDone)
	if n := fake.count("fan/tune/" + draft); n != 1 {
		t.Errorf("%d downloads of the shared file, want 1", n)
	}
}

// A fine-tune often has the name and the size of the model it was made from.
// That model does not stand in for it, but an ordinary download of the same
// repo does.
func TestStrataFineTuneIsNotTheOriginal(t *testing.T) {
	r, _ := strataRepoRig(t)
	r.library("q/qwen.gguf") // 1000 bytes, like the one of the repo
	r.pageText(choice("q/qwen.gguf"), "Download (1000 B)")
	r.pageText(choice("q/qwen.gguf", "mmproj-A-Q8.gguf"), "Download (1.0 KiB)")

	const same = "fan--tune/q/qwen.gguf"
	r.writeModel(same, 1000)
	r.registry.Add(&models.Model{ID: "same", ModelID: "fan/tune", Filename: "qwen.gguf", FilePath: r.cfg.ModelsPath() + "/" + same, Arch: "qwen36"})
	later := time.Now().Add(time.Hour) // from a machine with another clock
	if err := os.Chtimes(r.cfg.ModelsPath()+"/"+same, later, later); err != nil {
		t.Fatal(err)
	}
	r.scanStrataLibrary()
	body := r.checked(choice("q/qwen.gguf"), "Ready: Strata can start it as Qwen3.6 UD-Q4.", "strata_file=fan--tune%2Fq%2Fqwen.gguf")
	r.without(t, body, "Delete", "Download (")
}

// The tested part of the page loads again alone, so that a download keeps
// the search and its lists.
func TestStrataCatalogParts(t *testing.T) {
	r, _ := strataModelRig(t)
	r.pageText("/models/catalog", "strata-search-results", "They are not tested with llama-toolchest", `hx-get="/api/strata/models/catalog?part=tested"`, "Tested models")
	r.without(t, r.pageText("/models/catalog?part=tested", "Tested models", "Big"), "Community", "<article")
}
