package api

import (
	"context"
	"crypto/sha1"
	"encoding/hex"
	"encoding/json"
	"errors"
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

// A downloaded model's row links to its model card. A model with no repo,
// such as one converted here, has no link and no Update button.
func TestRadianceModelCardLink(t *testing.T) {
	f := newRadUpdateFixture(t, nil, nil)
	for _, tc := range []struct{ file, row, repo string }{
		{"acme--rads/a.rad", "acme--rads/a.rad", "acme/rads"},
		{"acme--ckpt/config.json", "acme--ckpt", "acme/ckpt"},
		{"local--demo/demo-iq4r.rad", "local--demo/demo-iq4r.rad", ""},
		{"by-hand/b.rad", "by-hand/b.rad", ""},
		{"loose.rad", "loose.rad", ""},
	} {
		t.Run(tc.row, func(t *testing.T) {
			f.put(t, tc.file, "x")
			defer os.Remove(filepath.Join(f.s.radModelsDir(), filepath.FromSlash(tc.file)))
			body := radianceHTMX(f.s, "GET", "/api/radiance/models", nil).Body.String()
			if !strings.Contains(body, "<code>"+tc.row+"</code>") {
				t.Fatalf("no row:\n%s", body)
			}
			if tc.repo == "" {
				if strings.Contains(body, "huggingface.co") || strings.Contains(body, "update/check") {
					t.Errorf("a model with no repo has a link or an Update button:\n%s", body)
				}
				return
			}
			if !strings.Contains(body, `href="https://huggingface.co/`+tc.repo+`"`) {
				t.Errorf("no link to %s:\n%s", tc.repo, body)
			}
		})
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

// companionRepo is a .rad repo whose config file names a chat template
// and an expert profile of the repo, and a third file by a key that
// toolchest does not know (a fork's).
const companionRepo = "acme/ds"

func companionFixture(t *testing.T) *radUpdateFixture {
	t.Helper()
	cfgText := "models:\n  ds:\n    model: /models/ds.rad\n    tp: 2\n" +
		"    override-chat-template: /models/ds-chat.jinja\n    expert-profile: /models/ds-profile.json\n" +
		"    fork-only-head: /models/ds-head.bin\n"
	f := newRadUpdateFixture(t, map[string]map[string]string{companionRepo: {
		"ds.rad":                  "weights",
		"ds-chat.jinja":           "{{ messages }}",
		"ds-profile.json":         `{"decode":[]}`,
		"ds-head.bin":             "head",
		"configs/tp2-2x32gb.yaml": cfgText,
		"README.md":               "# DS\n",
		"patches/fix.patch":       "diff",
	}}, map[string]bool{"ds.rad": true})
	pages := map[string]string{companionRepo + "/README.md": "# DS\n", companionRepo + "/configs/tp2-2x32gb.yaml": cfgText}
	f.s.radianceCardFake = func(ctx context.Context, u string) ([]byte, error) {
		p, _ := url.Parse(u)
		parts := strings.SplitN(strings.TrimPrefix(p.Path, "/"), "/", 5) // owner/repo/raw/main/file
		if len(parts) == 5 {
			if text, ok := pages[parts[0]+"/"+parts[1]+"/"+parts[4]]; ok {
				return []byte(text), nil
			}
		}
		return nil, errors.New("404 Not Found")
	}
	return f
}

// A .rad download also fetches the files its config names, and nothing
// else of the repo.
func TestRadianceDownloadFetchesCompanionFiles(t *testing.T) {
	f := companionFixture(t)
	if rec := radianceAPI(f.s, "POST", "/api/radiance/models/download", `{"repo":"`+companionRepo+`","file":"ds.rad"}`); rec.Code != http.StatusOK {
		t.Fatalf("download: %d %s", rec.Code, rec.Body)
	}
	testutil.Eventually(t, func() bool {
		// The job still writes (the next file, its hash) after a file
		// lands, so wait for it to end, or the temp dir cleanup races it.
		return f.read(t, "acme--ds/ds.rad") == "weights" && f.read(t, "acme--ds/ds-chat.jinja") == "{{ messages }}" &&
			f.read(t, "acme--ds/ds-profile.json") == `{"decode":[]}` && f.read(t, "acme--ds/ds-head.bin") == "head" &&
			f.s.radianceDownloadView(radianceTarget{Repo: companionRepo, File: "ds.rad"}).State != "downloading"
	}, "the model and its companion files are not all downloaded")
	for _, p := range []string{"configs/tp2-2x32gb.yaml", "README.md", "patches/fix.patch"} {
		if n := f.count(companionRepo + "/" + p); n != 0 {
			t.Errorf("%s fetched %d times", p, n)
		}
	}
	// The dialog points the path keys to the copies.
	page := getRadianceCard(t, f.s, "acme--ds/ds.rad")
	local := filepath.Join(f.root, "acme--ds")
	for _, want := range []string{"override-chat-template: " + local + "/ds-chat.jinja", "expert-profile: " + local + "/ds-profile.json",
		"Files from the repo: <code>ds-chat.jinja</code>, <code>ds-head.bin</code>, <code>ds-profile.json</code>",
		"<li><small>fork-only-head: " + local + "/ds-head.bin — not a key in Radiance"} {
		if !strings.Contains(page, want) {
			t.Errorf("dialog lacks %q:\n%s", want, page)
		}
	}
	if strings.Contains(page, "not downloaded yet") {
		t.Errorf("dialog says files are missing:\n%s", page)
	}
}

// A .rad downloaded before companion files were fetched: the dialog says
// they are missing, and Update lists and downloads them.
func TestRadianceUpdateAddsCompanionFiles(t *testing.T) {
	f := companionFixture(t)
	f.put(t, "acme--ds/ds.rad", "weights")
	if page := getRadianceCard(t, f.s, "acme--ds/ds.rad"); !strings.Contains(page, `need: ds-chat.jinja, ds-head.bin, ds-profile.json. Click Update on the model's row on the Models page to download what is missing.">3 files for these settings are not downloaded yet.`) {
		t.Errorf("dialog does not name the missing files:\n%s", page)
	}
	v := f.check(t, "acme--ds/ds.rad")
	if got := changedPaths(v); got != "ds-chat.jinja (new), ds-head.bin (new), ds-profile.json (new)" {
		t.Fatalf("changed = %q", got)
	}
	if rec := radianceAPI(f.s, "POST", "/api/radiance/models/update?path=acme--ds/ds.rad", ""); rec.Code != http.StatusOK {
		t.Fatalf("apply: %d %s", rec.Code, rec.Body)
	}
	testutil.Eventually(t, func() bool {
		// The files land before the job is marked done, and a check
		// while it still says "downloading" is refused with 409.
		return f.read(t, "acme--ds/ds-chat.jinja") == "{{ messages }}" && f.read(t, "acme--ds/ds-profile.json") == `{"decode":[]}` &&
			f.read(t, "acme--ds/ds-head.bin") == "head" &&
			f.s.radianceDownloadView(radianceTarget{Repo: companionRepo, File: "ds.rad"}).State != "downloading"
	}, "companion files not downloaded")
	if n := f.count(companionRepo + "/ds.rad"); n != 0 {
		t.Errorf("the unchanged model was fetched %d times", n)
	}
	// A template the publisher changes later is found at the same size.
	f.put(t, "acme--ds/ds-chat.jinja", "{{ massages }}")
	if got := changedPaths(f.check(t, "acme--ds/ds.rad")); got != "ds-chat.jinja" {
		t.Errorf("changed after an edit = %q", got)
	}
}
