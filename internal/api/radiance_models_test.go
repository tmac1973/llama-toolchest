package api

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/tmac1973/llama-toolchest/internal/huggingface"
	"github.com/tmac1973/llama-toolchest/internal/modelsource"
	"github.com/tmac1973/llama-toolchest/internal/process"
	"github.com/tmac1973/llama-toolchest/internal/radiance"
	"github.com/tmac1973/llama-toolchest/internal/testutil"
)

const (
	radMiniRepo = "StillDeadcode/minicpm5-2b-iq8r"
	radMiniFile = "StillDeadcode--minicpm5-2b-iq8r/minicpm5-2b-iq8r.rad"
	radCkptRepo = "nvidia/rerank-ckpt"
)

// radDownloadFake serves the files of a fake Hugging Face, counts the
// GETs per file, and holds the files in hold until release is closed. A file
// in drip goes on slowly after its first half, so its progress is reported.
// revs has the revision of the last GET.
type radDownloadFake struct {
	mu      sync.Mutex
	gets    map[string]int
	revs    map[string]string
	drip    map[string]bool
	hold    map[string]bool
	release chan struct{}
}

func (f *radDownloadFake) count(file string) int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.gets[file]
}

// radianceModelServer is radianceServer with a fake Hugging Face: the
// repo of minicpm5-2b with one .rad file, and a checkpoint repo with text files,
// recipes and two safetensors shards.
func radianceModelServer(t *testing.T) (*Server, *radDownloadFake) {
	t.Helper()
	s, _, _ := radianceServer(t)
	files := map[string][]modelsource.RepoFile{
		radMiniRepo: {{Path: "minicpm5-2b-iq8r.rad", Size: 100}, {Path: "README.md", Size: 5}},
		radCkptRepo: {
			{Path: ".gitattributes", Size: 3}, {Path: "README.md", Size: 5}, {Path: "LICENSE.txt", Size: 4},
			{Path: "recipes/serve.yaml", Size: 6}, {Path: "tools/convert.py", Size: 7}, {Path: "x.recipe", Size: 2},
			{Path: "config.json", Size: 20}, {Path: "tokenizer.json", Size: 30},
			{Path: "model-00001-of-00002.safetensors", Size: 40}, {Path: "model-00002-of-00002.safetensors", Size: 50},
		},
	}
	return s, fakeHub(t, s, files)
}

// fakeHub gives the server a Hugging Face with these files. Their content
// is all "x".
func fakeHub(t *testing.T, s *Server, files map[string][]modelsource.RepoFile) *radDownloadFake {
	t.Helper()
	s.hfRepoFake = &hfFake{files: files}
	sizes := map[string]int64{}
	for repo, fs := range files {
		for _, f := range fs {
			sizes[repo+"/"+f.Path] = f.Size
		}
	}
	fake := &radDownloadFake{gets: map[string]int{}, revs: map[string]string{}, drip: map[string]bool{}, hold: map[string]bool{}, release: make(chan struct{})}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// /<owner>/<repo>/<rev>/<file>
		parts := strings.SplitN(strings.TrimPrefix(r.URL.Path, "/"), "/", 4)
		key := parts[0] + "/" + parts[1] + "/" + parts[3]
		size, ok := sizes[key]
		if !ok {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Length", fmt.Sprint(size))
		if r.Method != http.MethodGet {
			return
		}
		fake.mu.Lock()
		fake.gets[key]++
		fake.revs[key] = parts[2]
		held, drip := fake.hold[key], fake.drip[key]
		fake.mu.Unlock()
		if drip {
			sent := size / 2
			w.Write(bytes.Repeat([]byte("x"), int(sent)))
			for ; sent < size; sent++ {
				w.(http.Flusher).Flush()
				select {
				case <-time.After(20 * time.Millisecond):
				case <-fake.release:
				}
				w.Write([]byte("x"))
			}
			return
		}
		if held {
			w.Write(bytes.Repeat([]byte("x"), int(size)/2))
			w.(http.Flusher).Flush()
			<-fake.release
			w.Write(bytes.Repeat([]byte("x"), int(size)-int(size)/2))
			return
		}
		w.Write(bytes.Repeat([]byte("x"), int(size)))
	}))
	t.Cleanup(srv.Close)
	t.Cleanup(func() {
		select {
		case <-fake.release:
		default:
			close(fake.release)
		}
		// A download that goes on would write into the test's folder while
		// that is deleted.
		testutil.Eventually(t, s.downloader.Idle, "the downloads did not end")
	})
	cfg := s.cfgCopy()
	s.downloader = huggingface.NewDownloader(s.cfg.DataDir, cfg.ModelsPath(), "")
	s.downloader.RegisterProvider(modelsource.SourceHuggingFace, huggingface.Provider{
		URL: func(repo, file string) string { return srv.URL + "/" + repo + "/main/" + file },
		RevisionURL: func(repo, rev, file string) string {
			return srv.URL + "/" + repo + "/" + rev + "/" + file
		},
	})
	return fake
}

func radianceDownloadState(t *testing.T, s *Server, query string) radianceDownloadJSON {
	t.Helper()
	rec := radianceAPI(s, "GET", "/api/radiance/models/status?"+query, "")
	if rec.Code != http.StatusOK {
		t.Fatalf("status: %d %s", rec.Code, rec.Body)
	}
	var v radianceDownloadJSON
	if err := json.Unmarshal(rec.Body.Bytes(), &v); err != nil {
		t.Fatal(err)
	}
	return v
}

// radMiniJSON asks for the download of radMiniFile, and radMiniQuery for its
// state.
const (
	radMiniJSON  = `{"repo":"` + radMiniRepo + `","file":"minicpm5-2b-iq8r.rad"}`
	radMiniQuery = "repo=" + radMiniRepo + "&file=minicpm5-2b-iq8r.rad"
)

// A .rad file lands in <models>/rad/<Owner>--<repo>/, and the LLM scan does
// not take it as a model.
func TestRadianceDownloadLandsInRadFolder(t *testing.T) {
	s, fake := radianceModelServer(t)
	rec := radianceAPI(s, "POST", "/api/radiance/models/download", radMiniJSON)
	if rec.Code != http.StatusOK {
		t.Fatalf("download: %d %s", rec.Code, rec.Body)
	}
	testutil.EventuallyMsg(t, func() bool {
		return radianceDownloadState(t, s, radMiniQuery).State == "done"
	}, func() string { return fmt.Sprintf("%+v", radianceDownloadState(t, s, radMiniQuery)) })

	cfg := s.cfgCopy()
	p := filepath.Join(cfg.ModelsPath(), "rad", filepath.FromSlash(radMiniFile))
	if info, err := os.Stat(p); err != nil || info.Size() != 100 {
		t.Fatalf("model file: %v %v", info, err)
	}
	if fake.count(radMiniRepo+"/README.md") != 0 {
		t.Error("a one-file download fetched the README")
	}
	if n := s.registry.ScanModels(); n != 0 {
		t.Errorf("the LLM scan found %d models under rad/", n)
	}
	if len(s.registry.List()) != 0 {
		t.Errorf("registry lists %d models", len(s.registry.List()))
	}
	// Asking again finds it in place and fetches nothing.
	if rec := radianceAPI(s, "POST", "/api/radiance/models/download", radMiniJSON); rec.Code != http.StatusOK {
		t.Fatalf("again: %d %s", rec.Code, rec.Body)
	}
	if n := fake.count(radMiniRepo + "/minicpm5-2b-iq8r.rad"); n != 1 {
		t.Errorf("the file was fetched %d times", n)
	}
}

// The keys that named a model of toolchest's old list say what to send now.
func TestRadianceDownloadOldKeys(t *testing.T) {
	s, _ := radianceModelServer(t)
	for _, rec := range []*httptest.ResponseRecorder{
		radianceAPI(s, "POST", "/api/radiance/models/download", `{"curated":"minicpm5-2b"}`),
		radianceAPI(s, "POST", "/api/radiance/models/download", `{"starter":"minicpm5-2b"}`),
		radianceAPI(s, "GET", "/api/radiance/models/status?curated=minicpm5-2b", ""),
		radianceHTMX(s, "POST", "/api/radiance/models/download", url.Values{"curated": {"minicpm5-2b"}}),
	} {
		if rec.Code != http.StatusNotFound || !strings.Contains(rec.Body.String(), "The list of curated models is gone. Ask with repo and file.") {
			t.Errorf("%d %s", rec.Code, rec.Body)
		}
	}
	if n := len(s.radianceDLs.all()); n != 0 {
		t.Errorf("%d downloads started", n)
	}
}

// A whole-repo download fetches the config and the shards, and leaves
// out the text files, recipes and tools.
func TestRadianceWholeRepoDownloadSkipsTextFiles(t *testing.T) {
	s, fake := radianceModelServer(t)
	rec := radianceAPI(s, "POST", "/api/radiance/models/download", `{"repo":"`+radCkptRepo+`","whole":true}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("download: %d %s", rec.Code, rec.Body)
	}
	q := "repo=" + url.QueryEscape(radCkptRepo)
	testutil.EventuallyMsg(t, func() bool { return radianceDownloadState(t, s, q).State == "done" },
		func() string { return fmt.Sprintf("%+v", radianceDownloadState(t, s, q)) })
	for _, f := range []string{"config.json", "tokenizer.json", "model-00001-of-00002.safetensors", "model-00002-of-00002.safetensors"} {
		if fake.count(radCkptRepo+"/"+f) != 1 {
			t.Errorf("%s fetched %d times", f, fake.count(radCkptRepo+"/"+f))
		}
	}
	for _, f := range []string{".gitattributes", "README.md", "LICENSE.txt", "recipes/serve.yaml", "tools/convert.py", "x.recipe"} {
		if fake.count(radCkptRepo+"/"+f) != 0 {
			t.Errorf("%s was fetched", f)
		}
	}
	cfg := s.cfgCopy()
	files := radiance.ListModelFiles(cfg.ModelsPath())
	if len(files) != 1 || files[0].Path != "nvidia--rerank-ckpt" || !files[0].IsDir || files[0].SizeBytes != 140 {
		t.Errorf("model files = %+v", files)
	}
}

// The Download Models page offers Radiance models only with the switch
// on, and the repo list shows .rad files and a checkpoint's whole repo.
func TestRadianceDownloadPageRender(t *testing.T) {
	s, _ := radianceModelServer(t)
	page := func() string {
		rec := httptest.NewRecorder()
		s.handleModelsBrowsePage(rec, httptest.NewRequest("GET", "/models/browse", nil))
		return rec.Body.String()
	}
	if !strings.Contains(page(), `role="tab" id="radiance"`) {
		t.Error("no Radiance Models tab with Radiance on")
	}
	rec := radianceAPI(s, "GET", "/api/radiance/models/catalog", "")
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "Models on Hugging Face") || strings.Contains(strings.ToLower(rec.Body.String()), "curated") {
		t.Errorf("catalog: %d %s", rec.Code, rec.Body)
	}

	get := func(repo string) string {
		rec := httptest.NewRecorder()
		s.handleRadianceRepoFiles(rec, htmxReq("GET", "/api/radiance/models/repo?repo="+url.QueryEscape(repo), nil))
		if rec.Code != http.StatusOK {
			t.Fatalf("repo %s: %d %s", repo, rec.Code, rec.Body)
		}
		return rec.Body.String()
	}
	if body := get("https://huggingface.co/" + radMiniRepo); !strings.Contains(body, "minicpm5-2b-iq8r.rad") || strings.Contains(body, "whole repo") {
		t.Errorf("one-file repo: %s", body)
	}
	if body := get(radCkptRepo); !strings.Contains(body, "The whole repo") || !strings.Contains(body, `&#34;whole&#34;:&#34;1&#34;`) {
		t.Errorf("checkpoint repo: %s", body)
	}

	s.cfg.RadianceEnabled = false
	if strings.Contains(page(), `role="tab" id="radiance"`) {
		t.Error("Radiance Models tab shown with Radiance off")
	}
	if rec := radianceAPI(s, "GET", "/api/radiance/models/catalog", ""); rec.Code != http.StatusNotFound {
		t.Errorf("catalog with Radiance off: %d", rec.Code)
	}
}

// The Models page lists a model with the instance that uses it; Delete
// is refused while that instance runs and removes the file and its repo
// folder once it is stopped.
func TestRadianceModelsListAndDelete(t *testing.T) {
	s, _ := radianceModelServer(t)
	cfg := s.cfgCopy()
	dir := filepath.Join(cfg.ModelsPath(), "rad", "o--r")
	os.MkdirAll(dir, 0o755)
	os.WriteFile(filepath.Join(dir, "inkling.rad"), []byte("rad"), 0o644)
	addAndStartRadiance(t, s)

	rec := httptest.NewRecorder()
	s.handleRadianceModels(rec, htmxReq("GET", "/api/radiance/models", nil))
	body := rec.Body.String()
	if !strings.Contains(body, "o--r/inkling.rad") || !strings.Contains(body, `<td data-label="Used by">main</td>`) || !strings.Contains(body, "Stop it on the Server page first") {
		t.Errorf("models section: %s", body)
	}

	rec = radianceAPI(s, "DELETE", "/api/radiance/models?path=o--r/inkling.rad", "")
	if rec.Code != http.StatusConflict || !strings.Contains(rec.Body.String(), "Stop it first") {
		t.Errorf("delete while running: %d %s", rec.Code, rec.Body)
	}
	if rec := radianceAPI(s, "DELETE", "/api/radiance/models?path=../x", ""); rec.Code != http.StatusBadRequest {
		t.Errorf("delete outside the rad folder: %d", rec.Code)
	}

	if rec := radianceAPI(s, "POST", "/api/radiance/instances/main/stop", ""); rec.Code >= 300 {
		t.Fatalf("stop: %d %s", rec.Code, rec.Body)
	}
	waitRadianceState(t, s, "main", process.StateStopped)
	if rec := radianceAPI(s, "DELETE", "/api/radiance/models?path=o--r/inkling.rad", ""); rec.Code != http.StatusNoContent {
		t.Fatalf("delete: %d %s", rec.Code, rec.Body)
	}
	if _, err := os.Stat(dir); !os.IsNotExist(err) {
		t.Errorf("repo folder still there: %v", err)
	}
}

// The download button names the repo and the file, and an instance that uses
// the file is not saved while it downloads.
func TestRadianceSaveWaitsForDownload(t *testing.T) {
	s, fake := radianceModelServer(t)
	status := func() string {
		return radianceHTMX(s, "GET", "/api/radiance/models/status?"+radMiniQuery, nil).Body.String()
	}
	if body := status(); !strings.Contains(body, `&#34;file&#34;:&#34;minicpm5-2b-iq8r.rad&#34;`) || !strings.Contains(body, ">Download") {
		t.Errorf("missing model: %s", body)
	}

	fake.mu.Lock()
	fake.hold[radMiniRepo+"/minicpm5-2b-iq8r.rad"] = true
	fake.mu.Unlock()
	rec := radianceHTMX(s, "POST", "/api/radiance/models/download", url.Values{"repo": {radMiniRepo}, "file": {"minicpm5-2b-iq8r.rad"}})
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "<progress") {
		t.Fatalf("download: %d %s", rec.Code, rec.Body)
	}

	inst := `{"id":"main","gpus":[1],"image":"radiance:1","models":[{"name":"minicpm","file":"` + radMiniFile + `","tp":1}]}`
	rec = radianceAPI(s, "POST", "/api/radiance/instances", inst)
	if rec.Code != http.StatusConflict || !strings.Contains(rec.Body.String(), "is still downloading") {
		t.Errorf("save while downloading: %d %s", rec.Code, rec.Body)
	}

	close(fake.release)
	testutil.EventuallyMsg(t, func() bool { return strings.Contains(status(), "Downloaded") }, status)
	if rec := radianceAPI(s, "POST", "/api/radiance/instances", inst); rec.Code != http.StatusCreated {
		t.Errorf("save after the download: %d %s", rec.Code, rec.Body)
	}
}

// A download of which a part is on disk shows how much is there, and
// Resume goes on with it: also after a restart, when nothing is known but
// the files.
func TestRadianceDownloadResumes(t *testing.T) {
	s, fake := radianceModelServer(t)
	fake.mu.Lock()
	fake.hold[radMiniRepo+"/minicpm5-2b-iq8r.rad"] = true
	fake.mu.Unlock()
	if rec := radianceAPI(s, "POST", "/api/radiance/models/download", radMiniJSON); rec.Code != http.StatusOK {
		t.Fatalf("download: %d %s", rec.Code, rec.Body)
	}
	part := filepath.Join(s.radModelsDir(), filepath.FromSlash(radMiniFile)+".part")
	testutil.Eventually(t, func() bool {
		info, err := os.Stat(part)
		return err == nil && info.Size() == 50
	}, "half of the file did not arrive")
	dl, ok := s.radianceDLs.get(radMiniFile)
	if !ok {
		t.Fatal("the download is not known")
	}
	s.cancelRunning(dl.IDs)
	testutil.Eventually(t, func() bool {
		v := radianceDownloadState(t, s, radMiniQuery)
		return v.State == downloadFailed && v.Error == "The download was stopped."
	}, "a download just stopped does not say so")

	page := func(h http.HandlerFunc, target string) string {
		rec := httptest.NewRecorder()
		h(rec, htmxReq("GET", target, nil))
		return rec.Body.String()
	}
	// The downloader forgets a stopped download after a while.
	for i := range dl.IDs {
		dl.IDs[i] = "forgotten"
	}
	s.radianceDLs.set(dl)
	if v := radianceDownloadState(t, s, radMiniQuery); v.State != downloadUnfinished || v.Percent != 50 || v.SizeBytes != 100 {
		t.Errorf("forgotten: %+v", v)
	}
	if body := page(s.handleRadianceModels, "/api/radiance/models"); !strings.Contains(body, "50% downloaded") || !strings.Contains(body, ">Resume</button>") || strings.Contains(body, "every 3s") {
		t.Errorf("Models page: %s", body)
	}

	// As after a restart.
	s.radianceDLs.drop(radMiniFile)
	if body := page(s.handleRadianceModelStatus, "/api/radiance/models/status?"+radMiniQuery); !strings.Contains(body, "50 B downloaded") || !strings.Contains(body, ">Resume</button>") {
		t.Errorf("after a restart: %s", body)
	}
	close(fake.release)
	if rec := radianceAPI(s, "POST", "/api/radiance/models/download", radMiniJSON); rec.Code != http.StatusOK {
		t.Fatalf("resume: %d %s", rec.Code, rec.Body)
	}
	testutil.Eventually(t, func() bool { return radianceDownloadState(t, s, radMiniQuery).State == downloadDone }, "the resumed download is not done")
}

// The model list in the API uses the same snake_case keys as the rest
// of the API.
func TestRadianceModelsJSON(t *testing.T) {
	s, _ := radianceModelServer(t)
	cfg := s.cfgCopy()
	dir := filepath.Join(cfg.ModelsPath(), "rad", "o--r")
	os.MkdirAll(dir, 0o755)
	os.WriteFile(filepath.Join(dir, "inkling.rad"), []byte("rad"), 0o644)
	if rec := radianceAPI(s, "POST", "/api/radiance/instances", radianceMainJSON); rec.Code != http.StatusCreated {
		t.Fatal(rec.Body)
	}
	rec := radianceAPI(s, "GET", "/api/radiance/models", "")
	var got []map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil || len(got) != 1 {
		t.Fatalf("list: %v %s", err, rec.Body)
	}
	if got[0]["path"] != "o--r/inkling.rad" || got[0]["size_bytes"] != float64(3) || fmt.Sprint(got[0]["used_by"]) != "[main]" {
		t.Errorf("model = %v", got[0])
	}
	rec = radianceAPI(s, "GET", "/api/radiance/models/repo?repo="+url.QueryEscape(radCkptRepo), "")
	if body := rec.Body.String(); !strings.Contains(body, `"whole":{`) || !strings.Contains(body, `"files":[]`) {
		t.Errorf("repo: %s", body)
	}
}
