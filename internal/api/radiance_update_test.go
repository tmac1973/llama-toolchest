package api

import (
	"crypto/sha1"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/tmac1973/llama-toolchest/internal/huggingface"
	"github.com/tmac1973/llama-toolchest/internal/modelsource"
	"github.com/tmac1973/llama-toolchest/internal/testutil"
)

func gitBlobHex(body string) string {
	h := sha1.New()
	fmt.Fprintf(h, "blob %d\x00%s", len(body), body)
	return hex.EncodeToString(h.Sum(nil))
}

// radUpdateFixture is a Radiance server with a fake Hugging Face whose
// repos list and serve the given files. lfs names the files kept in Git
// LFS (listed with a SHA-256); the others are listed with their Git blob
// SHA-1, as Hugging Face lists plain Git files.
type radUpdateFixture struct {
	s    *Server
	root string // the rad folder
	mu   sync.Mutex
	gets map[string]int
}

func newRadUpdateFixture(t *testing.T, upstream map[string]map[string]string, lfs map[string]bool) *radUpdateFixture {
	t.Helper()
	s, _, _ := radianceServer(t)
	f := &radUpdateFixture{s: s, gets: map[string]int{}}
	files := map[string][]modelsource.RepoFile{}
	for repo, fs := range upstream {
		for p, body := range fs {
			rf := modelsource.RepoFile{Path: p, Size: int64(len(body))}
			if lfs[p] {
				rf.SHA256 = sha256Hex(body)
			} else {
				rf.GitOID = gitBlobHex(body)
			}
			files[repo] = append(files[repo], rf)
		}
	}
	s.hfRepoFake = &hfFake{files: files}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// /<owner>/<repo>/<file>
		parts := strings.SplitN(strings.TrimPrefix(r.URL.Path, "/"), "/", 3)
		body, ok := upstream[parts[0]+"/"+parts[1]][parts[2]]
		if !ok {
			http.NotFound(w, r)
			return
		}
		f.mu.Lock()
		f.gets[parts[0]+"/"+parts[1]+"/"+parts[2]]++
		f.mu.Unlock()
		w.Header().Set("Content-Length", fmt.Sprint(len(body)))
		io.WriteString(w, body)
	}))
	t.Cleanup(srv.Close)
	cfg := s.cfgCopy()
	s.downloader = huggingface.NewDownloader(s.cfg.DataDir, cfg.ModelsPath(), "")
	s.downloader.SetHashStore(s.hashes)
	s.downloader.RegisterProvider(modelsource.SourceHuggingFace, huggingface.Provider{
		URL: func(repo, file string) string { return srv.URL + "/" + repo + "/" + file },
	})
	f.root = s.radModelsDir()
	return f
}

func (f *radUpdateFixture) count(key string) int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.gets[key]
}

// put writes a file of the rad folder.
func (f *radUpdateFixture) put(t *testing.T, rel, body string) {
	t.Helper()
	p := filepath.Join(f.root, filepath.FromSlash(rel))
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
}

func (f *radUpdateFixture) read(t *testing.T, rel string) string {
	t.Helper()
	b, _ := os.ReadFile(filepath.Join(f.root, filepath.FromSlash(rel)))
	return string(b)
}

// check runs a check of rel through the JSON API and waits for it.
func (f *radUpdateFixture) check(t *testing.T, rel string) radianceUpdateJSON {
	t.Helper()
	q := "/api/radiance/models/update?path=" + url.QueryEscape(rel)
	if rec := radianceAPI(f.s, "POST", "/api/radiance/models/update/check?path="+url.QueryEscape(rel), ""); rec.Code != http.StatusOK {
		t.Fatalf("check: %d %s", rec.Code, rec.Body)
	}
	var v radianceUpdateJSON
	testutil.EventuallyMsg(t, func() bool {
		rec := radianceAPI(f.s, "GET", q, "")
		if rec.Code != http.StatusOK {
			t.Fatalf("status: %d %s", rec.Code, rec.Body)
		}
		v = radianceUpdateJSON{}
		json.Unmarshal(rec.Body.Bytes(), &v)
		return v.State != "checking"
	}, func() string { return fmt.Sprintf("check did not finish: %+v", v) })
	return v
}

func changedPaths(v radianceUpdateJSON) string {
	var out []string
	for _, c := range v.Changed {
		s := c.Path
		if c.New {
			s += " (new)"
		}
		out = append(out, s)
	}
	return strings.Join(out, ", ")
}

// A checkpoint folder's check finds a config changed at the same size
// (by its Git blob hash), a weights file changed (by SHA-256) and a file
// the repo added; the update downloads only those and keeps the rest.
func TestRadianceUpdateCheckpointFolder(t *testing.T) {
	const repo = "acme/ckpt"
	f := newRadUpdateFixture(t, map[string]map[string]string{repo: {
		"config.json":             `{"a":2}`,
		"configs/tp4.yaml":        "tp: 4\n",
		"model.safetensors":       "weights v2",
		"model-2.safetensors":     "same weights",
		"tokenizer.json":          "tok",
		"README.md":               "readme",
		"recipes/convert.recipe":  "r",
		"configs/tp2-new-one.yml": "tp: 2\n",
	}}, map[string]bool{"model.safetensors": true, "model-2.safetensors": true})
	dir := "acme--ckpt"
	f.put(t, dir+"/config.json", `{"a":1}`)
	f.put(t, dir+"/configs/tp4.yaml", "tp: 4\n")
	f.put(t, dir+"/model.safetensors", "weights v1")
	f.put(t, dir+"/model-2.safetensors", "same weights")
	f.put(t, dir+"/old.bin", "gone upstream")

	v := f.check(t, dir)
	if v.State != "ready" || v.Repo != repo {
		t.Fatalf("check = %+v", v)
	}
	want := "config.json, configs/tp2-new-one.yml (new), model.safetensors, tokenizer.json (new)"
	if got := changedPaths(v); got != want {
		t.Errorf("changed = %s, want %s", got, want)
	}
	if len(v.Missing) != 1 || v.Missing[0] != "old.bin" {
		t.Errorf("missing = %v", v.Missing)
	}

	if rec := radianceAPI(f.s, "POST", "/api/radiance/models/update?path="+dir, ""); rec.Code != http.StatusOK {
		t.Fatalf("apply: %d %s", rec.Code, rec.Body)
	}
	testutil.EventuallyMsg(t, func() bool {
		return f.read(t, dir+"/config.json") == `{"a":2}` && f.read(t, dir+"/model.safetensors") == "weights v2" &&
			f.read(t, dir+"/tokenizer.json") == "tok" && f.read(t, dir+"/configs/tp2-new-one.yml") == "tp: 2\n"
	}, func() string { return "the new files are not in place" })
	for _, p := range []string{"configs/tp4.yaml", "model-2.safetensors", "README.md", "recipes/convert.recipe"} {
		if n := f.count(repo + "/" + p); n != 0 {
			t.Errorf("%s fetched %d times", p, n)
		}
	}
	if f.read(t, dir+"/old.bin") != "gone upstream" {
		t.Error("a file gone from the repo was removed")
	}

	// The row shows the update as done, and a new check finds nothing.
	testutil.Eventually(t, func() bool {
		rec := radianceHTMX(f.s, "GET", "/api/radiance/models", nil)
		return strings.Contains(rec.Body.String(), "The update is downloaded")
	}, "the row does not say the update is downloaded")
	if v := f.check(t, dir); v.State != "ready" || len(v.Changed) != 0 {
		t.Errorf("second check = %+v", v)
	}
}

// A .rad file's check covers that file only.
func TestRadianceUpdateOneFile(t *testing.T) {
	const repo = "acme/rads"
	f := newRadUpdateFixture(t, map[string]map[string]string{repo: {
		"a.rad": "a v2", "b.rad": "b v2",
	}}, map[string]bool{"a.rad": true, "b.rad": true})
	f.put(t, "acme--rads/a.rad", "a v1")
	f.put(t, "acme--rads/b.rad", "b v1")

	v := f.check(t, "acme--rads/a.rad")
	if got := changedPaths(v); got != "a.rad" {
		t.Fatalf("changed = %q", got)
	}
	if rec := radianceAPI(f.s, "POST", "/api/radiance/models/update?path=acme--rads/a.rad", ""); rec.Code != http.StatusOK {
		t.Fatalf("apply: %d %s", rec.Code, rec.Body)
	}
	testutil.Eventually(t, func() bool { return f.read(t, "acme--rads/a.rad") == "a v2" }, "a.rad not updated")
	if f.read(t, "acme--rads/b.rad") != "b v1" {
		t.Error("b.rad changed")
	}
}

// The row offers Update for a model from a repo, and the panel lists
// what the check found, in the Models page section.
func TestRadianceUpdateRow(t *testing.T) {
	f := newRadUpdateFixture(t, map[string]map[string]string{"acme/rads": {"a.rad": "a v2"}}, map[string]bool{"a.rad": true})
	f.put(t, "acme--rads/a.rad", "a v1")
	body := radianceHTMX(f.s, "GET", "/api/radiance/models", nil).Body.String()
	if !strings.Contains(body, `hx-post="/api/radiance/models/update/check?path=acme--rads/a.rad"`) {
		t.Fatalf("no Update button:\n%s", body)
	}
	f.check(t, "acme--rads/a.rad")
	body = radianceHTMX(f.s, "GET", "/api/radiance/models", nil).Body.String()
	for _, want := range []string{"<code>a.rad</code>", "changed, ", ">Download update</button>"} {
		if !strings.Contains(body, want) {
			t.Errorf("panel lacks %q:\n%s", want, body)
		}
	}
	// Close drops the check.
	if rec := radianceHTMX(f.s, "DELETE", "/api/radiance/models/update?path=acme--rads/a.rad", nil); rec.Code != http.StatusOK ||
		strings.Contains(rec.Body.String(), "Download update") {
		t.Errorf("close: %d %s", rec.Code, rec.Body)
	}
}

// Paths outside a repo's folder are refused.
func TestRadianceUpdateRefusesBadPaths(t *testing.T) {
	f := newRadUpdateFixture(t, nil, nil)
	for _, p := range []string{"", "../x", "loose.rad", "a/../b", "/abs"} {
		if rec := radianceAPI(f.s, "POST", "/api/radiance/models/update/check?path="+url.QueryEscape(p), ""); rec.Code != http.StatusBadRequest {
			t.Errorf("%q: %d %s", p, rec.Code, rec.Body)
		}
	}
}

func TestGitBlobSHA1(t *testing.T) {
	p := filepath.Join(t.TempDir(), "f")
	os.WriteFile(p, []byte("hello\n"), 0o644)
	// git hash-object of "hello\n"
	if got, _ := modelsource.GitBlobSHA1(p); got != "ce013625030ba8dba906f756967f9e9ca394464a" {
		t.Errorf("GitBlobSHA1 = %s", got)
	}
}
