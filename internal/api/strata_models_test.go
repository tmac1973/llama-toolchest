package api

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"html"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/tmac1973/llama-toolchest/internal/models"
	"github.com/tmac1973/llama-toolchest/internal/modelsource"
	"github.com/tmac1973/llama-toolchest/internal/monitor"
	"github.com/tmac1973/llama-toolchest/internal/strata"
	"github.com/tmac1973/llama-toolchest/internal/syncmap"
	"github.com/tmac1973/llama-toolchest/internal/testutil"
)

// xSum is the SHA-256 of a file of the fake Hub, which has only "x" in it.
func xSum(size int64) string {
	sum := sha256.Sum256(bytes.Repeat([]byte("x"), int(size)))
	return hex.EncodeToString(sum[:])
}

func xFile(repo, name string, size int64, role string) strata.HubFile {
	return strata.HubFile{Repo: repo, Path: name, Revision: strings.Repeat("c", 40), Size: size, SHA256: xSum(size), Role: role,
		Optional: role == strata.RoleImage || role == strata.RoleDraft}
}

// strataModelRig is a rig with small tested builds, and a Hugging Face that
// has their files and the repo acme/more. "big" and "small" share all files
// but the model, and "mixed" is in shards and has files of two repos.
func strataModelRig(t *testing.T) (*strataRig, *radDownloadFake) {
	t.Helper()
	const own, gguf = "acme/own", "acme/gguf"
	shared := []strata.HubFile{
		xFile(own, "table.gguf", 50, strata.RoleTable), xFile(own, "vision.strata", 20, strata.RoleImage),
		xFile(own, "tokenizer/tokenizer.json", 7, strata.RoleTokenizer), xFile(own, "tokenizer/chat_template.jinja", 8, strata.RoleTokenizer),
	}
	t.Cleanup(strata.ReplaceCurated([]strata.Curated{
		{ID: "big", Title: "Big", Family: "own", Build: "Big", VRAMGB: 32, Context: 65536,
			Files: append([]strata.HubFile{xFile(own, "big.strata", 400, strata.RoleModel)}, shared...)},
		{ID: "mixed", Title: "Mixed", Family: "qwen3.6-35b-a3b", Build: "UD-Q4", VRAMGB: 24, Context: 131072, ReasoningEfforts: []string{"low", "high"},
			Files: []strata.HubFile{xFile(gguf, "Q4/m-00001-of-00002.gguf", 60, strata.RoleModel), xFile(gguf, "Q4/m-00002-of-00002.gguf", 70, strata.RoleModel),
				xFile(gguf, "mmproj.gguf", 30, strata.RoleImage), xFile(own, "draft.gguf", 40, strata.RoleDraft)}},
		{ID: "small", Title: "Small", Family: "own", Build: "Small", VRAMGB: 16, Context: 65536,
			Files: append([]strata.HubFile{xFile(own, "small.strata", 300, strata.RoleModel)}, shared...)},
	}))
	r := newStrataRig(t)
	files := map[string][]modelsource.RepoFile{"acme/more": {
		{Path: "README.md", Size: 5, SHA256: xSum(5)}, {Path: "x/mmproj-extra.gguf", Size: 25, SHA256: xSum(25)},
		{Path: "Q8/s-00001-of-00002.gguf", Size: 1100, SHA256: xSum(1100)}, {Path: "Q8/s-00002-of-00002.gguf", Size: 1200, SHA256: xSum(1200)},
	}}
	for _, c := range strata.CuratedBuilds() {
		for _, f := range c.Files {
			file := modelsource.RepoFile{Path: f.Path, Size: f.Size, SHA256: f.SHA256}
			if !slices.ContainsFunc(files[f.Repo], func(have modelsource.RepoFile) bool { return have.Path == file.Path }) {
				files[f.Repo] = append(files[f.Repo], file)
			}
		}
	}
	return r, fakeHub(t, r.Server, files)
}

// state waits until a target has a state.
func (r *strataRig) state(target strataTarget, state string) strataDownloadJSON {
	r.t.Helper()
	var got strataDownloadJSON
	testutil.EventuallyMsg(r.t, func() bool {
		got = strataDownloadJSON{}
		if err := json.Unmarshal([]byte(r.call("GET", "/models/status?"+target.values().Encode(), "", http.StatusOK, "")), &got); err != nil {
			r.t.Fatal(err)
		}
		return got.State == state
	}, func() string { return got.State + " " + got.Error + ", want " + state })
	return got
}

// onDisk is the size of a file below the models folder, -1 for none.
func (r *strataRig) onDisk(name string) int64 {
	info, err := os.Stat(filepath.Join(r.cfg.ModelsPath(), filepath.FromSlash(name)))
	if err != nil {
		return -1
	}
	return info.Size()
}

// files are the paths of the Models page's list, with their state and users.
func (r *strataRig) files() (out []string) {
	r.t.Helper()
	var got struct {
		Files []struct {
			Path, State string
			UsedBy      []string `json:"used_by"`
		}
	}
	if err := json.Unmarshal([]byte(r.call("GET", "/models", "", http.StatusOK, "")), &got); err != nil {
		r.t.Fatal(err)
	}
	for _, f := range got.Files {
		out = append(out, strings.TrimSpace(strings.TrimPrefix(f.Path, "strata/")+" "+f.State+" "+strings.Join(f.UsedBy, ",")))
	}
	return out
}

func (r *strataRig) wantFiles(want ...string) {
	r.t.Helper()
	if got := r.files(); !slices.Equal(got, want) {
		r.t.Errorf("files\n%s\nwant\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
}

var (
	bigForm   = url.Values{"build": {"big"}}
	smallForm = url.Values{"build": {"small"}}
)

// A build brings all its files, at their commit. A second one of the same
// repo needs only its model.
func TestStrataDownloadBuilds(t *testing.T) {
	r, fake := strataModelRig(t)
	const own = "strata/acme--own/"
	r.page("GET", "/models/catalog", nil, http.StatusOK, "Big", "Download (485 B)", "Download (385 B)", "Download (200 B)", "for a GPU with 32 GB", "context 128K", "reads images",
		`hx-vals='{"build":["big"]}'`)
	fake.hold["acme/own/table.gguf"] = true
	rec := r.page("POST", "/models/download", bigForm, http.StatusOK, "<progress", "/api/strata/models/status?build=big")
	if got := rec.Header().Get("HX-Trigger"); got != "dlPanelRefresh" {
		t.Errorf("HX-Trigger = %q", got)
	}
	testutil.Eventually(t, func() bool {
		return r.onDisk(own+"table.gguf.part") == 25 && r.onDisk(own+"tokenizer/tokenizer.json") == 7
	}, "the files did not arrive")
	// The other build is not in progress, but the shared file is.
	small := r.state(strataTarget{Build: "small"}, downloadMissing)
	if small.SizeBytes < 350 {
		t.Errorf("the second build during the first download: %+v", small)
	}
	r.page("GET", "/models", nil, http.StatusOK, "every 3s", "<progress", "table.gguf")
	// A second request changes nothing.
	r.page("POST", "/models/download", bigForm, http.StatusOK, "<progress")
	close(fake.release)
	r.state(strataTarget{Build: "big"}, downloadDone)
	rec = r.page("GET", "/models/status?build=big", nil, http.StatusOK, "Downloaded", "/server#strata")
	if got := rec.Header().Get("HX-Trigger"); got != "strataFilesChanged" {
		t.Errorf("HX-Trigger = %q at the end", got)
	}
	r.wantFiles("acme--own/big.strata done", "acme--own/table.gguf done", "acme--own/tokenizer done", "acme--own/vision.strata done")

	r.page("GET", "/models/catalog", nil, http.StatusOK, "Download (300 B)")
	r.call("POST", "/models/download", `{"build":"small"}`, http.StatusOK, `"build":"small"`)
	r.state(strataTarget{Build: "small"}, downloadDone)
	for file, want := range map[string]int{"big.strata": 1, "small.strata": 1, "table.gguf": 1, "vision.strata": 1, "tokenizer/tokenizer.json": 1, "tokenizer/chat_template.jinja": 1} {
		if n := fake.count("acme/own/" + file); n != want || r.onDisk(own+file) <= 0 {
			t.Errorf("%s: %d downloads, %d bytes on the disk", file, n, r.onDisk(own+file))
		}
		if fake.revs["acme/own/"+file] != strings.Repeat("c", 40) {
			t.Errorf("%s came from revision %q", file, fake.revs["acme/own/"+file])
		}
	}
	r.registry.ScanModels()
	for _, m := range r.registry.List() {
		if strings.Contains(m.FilePath, "/strata/") {
			t.Errorf("the LLM scan found %s", m.FilePath)
		}
	}
	r.call("GET", "/models/catalog", "", http.StatusOK, `{"build":"small","state":"done","percent":100,"title":"Small","vram_gb":16,"context":65536,"total_bytes":385,"best":false}`)
}

// Files of the library are not downloaded again, wherever they are. The
// shards count only together.
func TestStrataDownloadUsesTheLibrary(t *testing.T) {
	r, fake := strataModelRig(t)
	r.writeModel("u/Q4/m-00001-of-00002.gguf", 60)
	r.library("u/Q4/m-00001-of-00002.gguf")
	if got := r.state(strataTarget{Build: "mixed"}, downloadMissing); got.SizeBytes != 200 {
		t.Errorf("with one of two shards: %+v", got)
	}
	r.writeModel("u/Q4/m-00002-of-00002.gguf", 70)
	if got := r.state(strataTarget{Build: "mixed"}, downloadMissing); got.SizeBytes != 70 {
		t.Errorf("with both shards: %+v", got)
	}
	r.call("POST", "/models/download", `{"build":"mixed"}`, http.StatusOK, "")
	r.state(strataTarget{Build: "mixed"}, downloadDone)
	if n := fake.count("acme/gguf/Q4/m-00001-of-00002.gguf"); n != 0 {
		t.Error("the model of the library was downloaded")
	}
	r.wantFiles("acme--gguf/mmproj.gguf done", "acme--own/draft.gguf done")
}

// The shards of a model are one download, and their bytes count once.
func TestStrataDownloadShards(t *testing.T) {
	r, fake := strataModelRig(t)
	target := strataTarget{Repo: "acme/more", Files: []string{"Q8/s-00001-of-00002.gguf"}}
	fake.drip["acme/more/Q8/s-00002-of-00002.gguf"] = true
	r.call("POST", "/models/download", `{"repo":"acme/more","files":["Q8/s-00001-of-00002.gguf"]}`, http.StatusOK, "")
	var got strataDownloadJSON
	testutil.Eventually(t, func() bool { got = r.state(target, downloadRunning); return got.Percent > 0 }, "no progress")
	if got.Percent < 100*(1100+600)/2300 || got.Percent > 99 || got.SizeBytes != 2300 {
		t.Errorf("one and a half of two shards: %+v", got)
	}
	r.wantFiles("acme--more/Q8/s-00001-of-00002.gguf downloading")
	close(fake.release)
	r.state(target, downloadDone)
	r.wantFiles("acme--more/Q8/s-00001-of-00002.gguf done")
	if fake.revs["acme/more/Q8/s-00001-of-00002.gguf"] != "main" {
		t.Errorf("revision %q", fake.revs["acme/more/Q8/s-00001-of-00002.gguf"])
	}
	// Without the second one, the set is not complete.
	os.Remove(filepath.Join(r.cfg.ModelsPath(), "strata/acme--more/Q8/s-00002-of-00002.gguf"))
	r.wantFiles("acme--more/Q8/s-00001-of-00002.gguf missing")
	r.call("POST", "/models/download", `{"repo":"acme/more","files":["Q8/s-00001-of-00002.gguf"]}`, http.StatusOK, "")
	r.state(target, downloadDone)
	if n := fake.count("acme/more/Q8/s-00001-of-00002.gguf"); n != 1 {
		t.Errorf("%d downloads of the first shard", n)
	}
}

// A file that is not what the list says is deleted, and the page says why.
func TestStrataDownloadChecks(t *testing.T) {
	r, _ := strataModelRig(t)
	builds := strata.CuratedBuilds()
	builds[0].Files[0].SHA256 = strings.Repeat("0", 64)
	const file = "strata/acme--own/big.strata"
	r.call("POST", "/models/download", `{"build":"big"}`, http.StatusOK, "")
	if got := r.state(strataTarget{Build: "big"}, downloadFailed); !strings.Contains(got.Error, "does not match the repository's checksum; the download was deleted") {
		t.Errorf("error %q", got.Error)
	}
	if r.onDisk(file) >= 0 || r.onDisk(file+".part") >= 0 {
		t.Error("the wrong file is there")
	}
	r.page("GET", "/models/catalog", nil, http.StatusOK, "Failed: big.strata does not match", "Retry")
	r.page("GET", "/models", nil, http.StatusOK, "big.strata", "Failed: ", "Retry")
	r.call("DELETE", "/models?path="+file, "", http.StatusNoContent, "")
	r.wantFiles("acme--own/table.gguf done", "acme--own/tokenizer done", "acme--own/vision.strata done")
	r.state(strataTarget{Build: "big"}, downloadMissing)

	builds[2].Files[0].Size = 1e15
	r.call("POST", "/models/download", `{"build":"small"}`, http.StatusInsufficientStorage, "Not enough disk space")
	for _, bad := range []string{
		`{}`, `{"build":"none"}`, `{"build":"big","repo":"acme/own","files":["x.gguf"]}`, `{"repo":"acme/own"}`, `{"repo":"../x","files":["a.gguf"]}`,
		`{"repo":"acme/own","files":["../a.gguf"]}`, `{"repo":"acme/own","files":["/a.gguf"]}`, `{"repo":"acme/own","files":["x/../table.gguf"]}`,
		`{"repo":"acme/own","files":["..\\a.gguf"]}`, `{"repo":"acme/own","files":["README.md"]}`, `{"repo":"acme/own","files":["config.json"]}`,
	} {
		r.call("POST", "/models/download", bad, http.StatusBadRequest, "")
	}
	r.call("GET", "/models/status?repo=acme/own&file=../a.gguf", "", http.StatusBadRequest, "is not a model file")
	r.call("POST", "/models/download", `{"repo":"acme/more","files":["none.gguf"]}`, http.StatusBadGateway, "acme/more has no file none.gguf")
	for _, name := range []string{"", "..", "strata", "q/qwen.gguf", "strata/../q/qwen.gguf", "../config/strata.json"} {
		r.call("DELETE", "/models?path="+url.QueryEscape(name), "", http.StatusNotFound, "no Strata file")
		r.call("DELETE", "/models/prepared?name="+url.QueryEscape(name), "", http.StatusNotFound, "no prepared files")
	}
}

// A download goes on after a restart, while Strata is on.
func TestStrataDownloadResumes(t *testing.T) {
	r, fake := strataModelRig(t)
	const part = "strata/acme--own/big.strata.part"
	fake.hold["acme/own/big.strata"], fake.hold["acme/own/table.gguf"] = true, true
	r.call("POST", "/models/download", `{"build":"big"}`, http.StatusOK, "")
	testutil.Eventually(t, func() bool {
		return r.onDisk(part) == 200 && r.onDisk("strata/acme--own/table.gguf.part") == 25 && len(r.downloader.Interrupted()) == 2
	}, "half of the files did not arrive")
	recs := r.downloader.Interrupted()
	d, _ := r.strataDLs.Get("big")
	r.cancelRunning(d.IDs)
	got := r.state(strataTarget{Build: "big"}, downloadUnfinished)
	if got.SizeBytes != 450 || got.Percent != 50 {
		t.Errorf("a stopped download: %+v", got)
	}
	r.page("GET", "/models", nil, http.StatusOK, "50% downloaded", "Resume")

	// As after a restart: nothing is known but the files.
	r.strataDLs.Delete("big")
	r.cfg.StrataEnabled = false
	r.resumeInterruptedDownloads(recs)
	if _, ok := r.strataDLs.Get("big"); ok {
		t.Error("the download started while Strata is off")
	}
	r.cfg.StrataEnabled = true
	r.wantFiles("acme--own/big.strata unfinished", "acme--own/table.gguf unfinished", "acme--own/tokenizer done", "acme--own/vision.strata done")
	close(fake.release)
	r.resumeInterruptedDownloads(recs)
	r.state(strataTarget{Build: "big"}, downloadDone)
	if r.onDisk("strata/acme--own/big.strata") != 400 {
		t.Error("the model is not complete")
	}
}

func TestStrataBestBuild(t *testing.T) {
	r, _ := strataModelRig(t)
	for mib, want := range map[int]string{12 * 1024: "", 16 * 1024: "small", 24472: "mixed", 24 * 1024: "mixed", 32 * 1024: "big"} {
		r.testGPUReadings = func() []monitor.GPUInfo {
			return []monitor.GPUInfo{{Index: 0, Arch: "sm_89", VRAMTotalMiB: mib}, {Index: 1, Arch: "gfx1030", VRAMTotalMiB: 32 * 1024}}
		}
		var best, others []string
		rows := r.strataCatalog().Rows
		for _, row := range rows {
			if row.Best {
				best = append(best, row.ID)
			} else {
				others = append(others, row.ID)
			}
		}
		// The best one is at the top, and the others keep their order.
		if want != "" && !rows[0].Best {
			t.Errorf("a GPU with %d MiB: %s is the first row", mib, rows[0].ID)
		}
		inOrder := slices.DeleteFunc(strata.CuratedBuilds(), func(c strata.Curated) bool { return c.ID == want })
		if !slices.EqualFunc(others, inOrder, func(id string, c strata.Curated) bool { return id == c.ID }) {
			t.Errorf("a GPU with %d MiB: the other rows are %v", mib, others)
		}
		if got := strings.Join(best, " "); got != want {
			t.Errorf("a GPU with %d MiB: best %q, want %q", mib, got, want)
		}
		if marks := strings.Count(r.pageText("/models/catalog"), "Best for this machine</mark>"); marks != len(best) {
			t.Errorf("a GPU with %d MiB: %d marks on the page", mib, marks)
		}
	}
}

// The dialog offers the files that a model needs: from a tested build, from
// the repo that Strata names, or not at all.
func TestStrataMissingDownloads(t *testing.T) {
	r, fake := strataModelRig(t)
	file := func(name string, size int64, sum, role string) map[string]any {
		return map[string]any{"name": name, "bytes": size, "sha256": sum, "role": role, "optional": true, "source": strata.HubSource + "acme/more"}
	}
	r.missing = map[string][]map[string]any{
		"glimmer.gguf": {file("draft.gguf", 40, xSum(40), "mtp"), file("mmproj-extra.gguf", 25, xSum(25), "vision")},
		"qwen.gguf":    {file("gone.gguf", 9, xSum(9), "vision")},
	}
	r.library("q/qwen.gguf", "g/glimmer.gguf")
	about := func(key string) string {
		t.Helper()
		_, rest, ok := strings.Cut(r.pageText("/instances/form"), `class="strata-model-about" data-model="`+key+`"`)
		text, _, _ := strings.Cut(rest, "</div>")
		if !ok {
			t.Fatalf("the dialog does not have %s", key)
		}
		return text
	}
	has := func(text string, parts ...string) {
		t.Helper()
		for _, part := range parts {
			if !strings.Contains(text, part) {
				t.Errorf("no %q in\n%s", part, text)
			}
		}
	}
	find := func(sum string) string {
		return "/models/find?" + url.Values{"repo": {"acme/more"}, "sha256": {sum}}.Encode()
	}
	has(about(glimmerKey), "No draft model: draft.gguf (40 B) from Hugging Face acme/more is not there.", `hx-vals='{"file":["draft.gguf"],"repo":["acme/own"]}'`, "Download (40 B)",
		"No image input: mmproj-extra.gguf (25 B)", `hx-get="/api/strata`+find(xSum(25))+`"`)

	// A look at the repo gives the button. No file, no button.
	r.page("GET", find(xSum(25)), nil, http.StatusOK, `hx-vals='{"file":["x/mmproj-extra.gguf"],"repo":["acme/more"]}'`, "Download (25 B)")
	if body := r.pageText(find(xSum(9))); strings.TrimSpace(body) != "" {
		t.Errorf("a file that the repo does not have: %q", body)
	}
	r.call("GET", find(xSum(9)), "", http.StatusNotFound, "acme/more has no file with this SHA-256")
	r.call("GET", find(xSum(5)), "", http.StatusNotFound, "no file") // README.md
	r.call("GET", "/models/find?repo=../x&sha256=ab", "", http.StatusBadRequest, "")
	r.call("GET", "/models/find?repo=acme/more", "", http.StatusBadRequest, "")

	// The files complete the model.
	fake.hold["acme/own/draft.gguf"] = true
	r.page("POST", "/models/download", url.Values{"repo": {"acme/own"}, "file": {"draft.gguf"}}, http.StatusOK, "<progress")
	has(about(glimmerKey), "<progress")
	close(fake.release)
	r.state(strataTarget{Repo: "acme/own", Files: []string{"draft.gguf"}}, downloadDone)
	r.call("POST", "/models/download", `{"repo":"acme/more","files":["x/mmproj-extra.gguf"]}`, http.StatusOK, "")
	r.state(strataTarget{Repo: "acme/more", Files: []string{"x/mmproj-extra.gguf"}}, downloadDone)
	r.page("POST", "/library/scan", url.Values{"model": {glimmerKey}}, http.StatusOK, `data-name="glimmer" data-images="true"`)
	if text := about(glimmerKey); strings.Contains(text, "is not there") {
		t.Errorf("a file is still missing:\n%s", text)
	}
	r.save("POST", "", r.addForm("main", glimmerKey, "glimmer"), "Saved.")
	r.wantFiles("acme--more/x/mmproj-extra.gguf done main", "acme--own/draft.gguf done main")

	// Without an answer of the Hub, the dialog says so in the file's row.
	r.hfRepoCache = syncmap.TTL[string, []modelsource.RepoFile]{}
	r.hfRepoFake = &hubDown{}
	r.page("GET", find(xSum(25)), nil, http.StatusOK, "No download: No connection")
	r.call("GET", find(xSum(25)), "", http.StatusBadGateway, "no connection")
}

// hubDown is a Hugging Face that does not answer.
type hubDown struct{ hfFake }

func (*hubDown) RepoFilesAt(context.Context, string, string) ([]modelsource.RepoFile, error) {
	return nil, errors.New("no connection")
}

// A tested build brings its context to the dialog and its thinking levels to
// the model list.
func TestStrataTestedBuildSettings(t *testing.T) {
	r, _ := strataModelRig(t)
	builds := strata.CuratedBuilds()
	builds[1].Files[0].Size = 1000 // q/qwen.gguf is this build now
	r.library("q/qwen.gguf", "g/glimmer.gguf")
	r.pageText("/instances/form", `<select name="context" data-usual="65536">`, `<option value="`+html.EscapeString(glimmerKey)+`" data-name="glimmer" data-images="false" data-context="65536">`,
		`data-name="qwen3.6-35b-a3b" data-images="false" data-context="131072">`)
	r.add(strataMain)
	r.add(strataJSON("plain", 1, "glimmer", "g/glimmer.gguf", "", ""))
	r.pageText("/instances/form?id=main", `<select name="context" data-usual="131072">`)

	r.start("main")
	levels := func(name string) any {
		t.Helper()
		for _, m := range r.upstreamModels(t.Context()) {
			if m.Name == name {
				return endpointV1Model(m)["meta"].(map[string]any)["reasoning_effort_levels"]
			}
		}
		t.Fatalf("no model %s", name)
		return nil
	}
	if got, _ := levels("qwen").([]string); !slices.Equal(got, []string{"low", "high"}) {
		t.Errorf("levels %v", got)
	}
	r.start("plain")
	if got := levels("glimmer"); got != nil {
		t.Errorf("levels %v of a build that is not tested", got)
	}
}

// Files that an instance uses stay: downloads, models of the library and
// prepared files.
func TestStrataDeleteFiles(t *testing.T) {
	r, _ := strataModelRig(t)
	const dir = "strata/acme--own/"
	r.writeModel(dir+"nemo.strata", 1000)
	for _, f := range nemoTokenizer {
		r.writeModel(dir+"tokenizer/"+f, 10)
	}
	r.writeModel(dir+"alone.gguf", 30)
	r.writeModel("strata/mine.strata", 5)
	r.registry.Add(&models.Model{ID: "qwen", ModelID: "o/qwen", Filename: "qwen.gguf", FilePath: filepath.Join(r.cfg.ModelsPath(), "q/qwen.gguf"), Arch: "qwen36"})
	r.library()
	const nemo = "nemochonk/Compact:" + dir + "nemo.strata"
	r.save("POST", "", r.addForm("one", nemo, "one"), "Saved.")
	two := r.addForm("two", nemo, "two")
	r.save("POST", "", two, "Saved.")
	r.wantFiles("acme--own/alone.gguf done", "acme--own/nemo.strata done one,two", "acme--own/tokenizer done one,two", "mine.strata done")
	body := r.pageText("/models", "In use by the Strata instance one and two. Delete the instance", "4 files", "https://huggingface.co/acme/own")
	if n := strings.Count(body, "hx-delete="); n != 2 {
		t.Errorf("%d Delete buttons, want one for alone.gguf and one for mine.strata:\n%s", n, body)
	}
	for _, name := range []string{"nemo.strata", "tokenizer"} {
		r.call("DELETE", "/models?path="+dir+name, "", http.StatusConflict, "In use by the Strata instance one and two.")
	}
	r.page("DELETE", "/models?path="+dir+"alone.gguf", nil, http.StatusOK, "nemo.strata")
	if r.onDisk(dir+"alone.gguf") >= 0 {
		t.Error("the file is there after its delete")
	}

	// A shared file stays until the last instance is gone.
	r.call("DELETE", "/instances/one", "", http.StatusOK, "")
	r.call("DELETE", "/models?path="+dir+"nemo.strata", "", http.StatusConflict, "In use by the Strata instance two.")
	r.call("DELETE", "/instances/two", "", http.StatusOK, "")
	r.call("DELETE", "/models?path="+dir+"nemo.strata", "", http.StatusNoContent, "")
	r.call("DELETE", "/models?path="+dir+"tokenizer", "", http.StatusNoContent, "")
	r.call("DELETE", "/models?path=strata/mine.strata", "", http.StatusNoContent, "")
	if _, err := os.Stat(filepath.Join(r.cfg.ModelsPath(), "strata/acme--own")); !os.IsNotExist(err) {
		t.Errorf("the folder of the repo is left: %v", err)
	}
	r.page("GET", "/models", nil, http.StatusOK, "No Strata downloads yet")

	// The files of a save in progress are in use too.
	waits, release := r.holdSetup("new")
	answer := r.inBackground("POST", "/instances", strataJSON("new", 0, "new", "q/qwen.gguf", "", ""))
	await(t, waits)
	model := func(query string, code int, text string) {
		t.Helper()
		rec := httptest.NewRecorder()
		r.buildRouter().ServeHTTP(rec, httptest.NewRequest("DELETE", "/api/models/qwen"+query, nil))
		if rec.Code != code || !strings.Contains(rec.Body.String(), text) {
			t.Errorf("delete of the library's model: %d %s, want %d with %q", rec.Code, rec.Body, code, text)
		}
	}
	model("", http.StatusConflict, "The Strata instance new uses the files of this model.")
	r.page("GET", "/models", nil, http.StatusOK)
	close(release)
	r.wantAnswer(answer, http.StatusCreated, "Saved.")
	model("", http.StatusConflict, "The Strata instance new uses the files of this model.")

	prepared := r.instance("new").Model.Prepared
	r.call("DELETE", "/models/prepared?name="+url.QueryEscape(prepared), "", http.StatusConflict, "In use by the Strata instance new.")
	loose := strings.Replace(prepared, "qwen", "other", 1)
	r.writeModel(path.Join("strata/prepared", loose, "models/x.gguf"), 40)
	body = r.pageText("/models", prepared, loose, "No Strata instance of this llama-toolchest uses these files. Another install with the same models folder can still use them.")
	if strings.Count(body, "/api/strata/models/prepared?name=") != 1 {
		t.Errorf("want one Delete for prepared files:\n%s", body)
	}
	r.page("DELETE", "/models/prepared?name="+url.QueryEscape(loose), nil, http.StatusOK, prepared)
	if r.onDisk(path.Join("strata/prepared", loose)) >= 0 || r.onDisk(path.Join("strata/prepared", prepared)) < 0 {
		t.Error("the wrong prepared files are gone")
	}

	// A model can leave the library with its files on the disk.
	model("?keep_files=true", http.StatusNoContent, "")
	if r.onDisk("q/qwen.gguf") != 1000 {
		t.Error("the file of the instance is gone")
	}
}

// Every shard of a library model counts.
func TestStrataModelUsersShards(t *testing.T) {
	r, _ := strataModelRig(t)
	at := r.cfg.ModelsPath()
	r.registry.Add(&models.Model{ID: "s", ModelID: "o/s", FilePath: filepath.Join(at, "s/m-00001-of-00002.gguf"), Arch: "x"})
	r.registry.Add(&models.Model{ID: "elsewhere", ModelID: "o/e", FilePath: "/elsewhere/m.gguf", Arch: "x"})
	work := &strataWork{s: r.Server, id: "main"}
	r.strataFiles.mu.Lock()
	r.strataFiles.models = map[*strataWork][]strata.File{work: {{Path: "s/m-00002-of-00002.gguf"}}}
	r.strataFiles.mu.Unlock()
	if got := r.strataModelUsers("s"); !slices.Equal(got, []string{"main"}) {
		t.Errorf("users %q", got)
	}
	if got := r.strataModelUsers("elsewhere"); got != nil {
		t.Errorf("users of a model outside the models folder: %q", got)
	}
}

func TestStrataModelPages(t *testing.T) {
	r, _ := strataModelRig(t)
	r.writeModel("strata/acme--own/big.strata", 400)
	get := func(path string) string {
		t.Helper()
		rec := httptest.NewRecorder()
		r.buildRouter().ServeHTTP(rec, httptest.NewRequest("GET", path, nil))
		if rec.Code != http.StatusOK {
			t.Fatalf("%s: %d %s", path, rec.Code, rec.Body)
		}
		return rec.Body.String()
	}
	parts := map[string][]string{
		"/models":        {`id="panel-strata"`, `id="strata-models"`},
		"/models/browse": {`aria-controls="strata-catalog"`, `id="strata-catalog"`, "engine-badge-strata\">Strata"},
	}
	for page, want := range parts {
		body := get(page)
		for _, part := range want {
			if strings.Count(body, part) != 1 {
				t.Errorf("%s has %d of %s", page, strings.Count(body, part), part)
			}
		}
	}
	if tab := findTab(t, r.modelsTabBar().Tabs, tabStrata); tab.Count != "1 file" {
		t.Errorf("tab %+v", tab)
	}

	r.cfg.StrataEnabled = false
	for page, want := range parts {
		body := get(page)
		for _, part := range want {
			if strings.Contains(body, part) {
				t.Errorf("%s has %s while Strata is off", page, part)
			}
		}
	}
	for _, req := range [][2]string{{"GET", ""}, {"GET", "/catalog"}, {"GET", "/status?build=big"}, {"GET", "/find?repo=a/b&sha256=c"},
		{"GET", "/search"}, {"GET", "/repo?repo=a/b"}, {"GET", "/choice?repo=a/b&model=c"}, {"POST", "/download"}, {"DELETE", "?path=strata/acme--own/big.strata"}, {"DELETE", "/prepared?name=x"}} {
		r.call(req[0], "/models"+req[1], `{"build":"big"}`, http.StatusConflict, "Strata is switched off")
	}
	// A page that polls is not told about an error.
	for _, path := range []string{"/models", "/models/status?build=big", "/models/choice?repo=a/b&model=c"} {
		if body := r.pageText(path); strings.TrimSpace(body) != "" {
			t.Errorf("%s while Strata is off: %s", path, body)
		}
	}
}
