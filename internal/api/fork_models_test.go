package api

import (
	"bytes"
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/go-chi/chi/v5"
	"github.com/tmac1973/llama-toolchest/internal/forks"
	"github.com/tmac1973/llama-toolchest/internal/huggingface"
	"github.com/tmac1973/llama-toolchest/internal/modelsource"
	"github.com/tmac1973/llama-toolchest/internal/testutil"
)

// testFork is a small stand-in for Avalon: one set with three shards, a
// draft model in a subfolder and a ranking file. It keeps the IDs
// "avalon" and "iq3ks" so the fork store, which checks IDs against the
// real list, accepts its instances.
func testFork() forks.Fork {
	f, _ := forks.Find("avalon")
	set := f.Sets[0]
	set.Repo = "test/fork-model"
	set.Revision = "1111111111111111111111111111111111111111"
	set.Files = []forks.ModelFile{
		{Path: "m-00001-of-00003.gguf", Bytes: 10},
		{Path: "m-00002-of-00003.gguf", Bytes: 20},
		{Path: "m-00003-of-00003.gguf", Bytes: 30},
		{Path: "MTP/draft.gguf", Bytes: 5},
		{Path: "rank.bin", Bytes: 3},
	}
	set.ModelFileArg, set.DraftFileArg = "m-00001-of-00003.gguf", "MTP/draft.gguf"
	set.SideFiles, set.MmprojFileArg = nil, ""
	f.Sets = []forks.SetSpec{set}
	return f
}

// testSet is the test fork's one set.
func testSet() forks.SetSpec { return testFork().Sets[0] }

// forkServer is a test server with forks on, an empty fork store, the
// test fork as the only curated one, and a downloader whose files come
// from a fake server. The fake answers each file with as many bytes as
// the fork lists for it, counts the requests per file, and records the
// revision each request named.
type forkFake struct {
	mu        sync.Mutex
	gets      map[string]int
	revisions map[string]bool
	urls      []string
}

func forkServer(t *testing.T) (*Server, *forkFake) {
	t.Helper()
	return forkServerFor(t, testFork())
}

func forkServerFor(t *testing.T, f forks.Fork) (*Server, *forkFake) {
	t.Helper()
	old := curatedForks
	curatedForks = func() []forks.Fork { return []forks.Fork{f} }
	t.Cleanup(func() { curatedForks = old })
	// The test fork is Avalon, which downloads HRX with the set. Leave
	// that offline; a test that wants the call replaces installForkHRX
	// after this returns.
	prevHRX := installForkHRX
	installForkHRX = func(string, forks.HRXSpec) error { return nil }
	t.Cleanup(func() { installForkHRX = prevHRX })

	s := newTestServer(t)
	enableForks(t, s)
	fake := &forkFake{gets: map[string]int{}, revisions: map[string]bool{}}
	sizes := map[string]int64{}
	for _, set := range f.Sets {
		for _, m := range set.Files {
			sizes[m.Path] = m.Bytes
		}
		for _, side := range set.SideFiles {
			sizes[side.Path] = side.Bytes
		}
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// /<repo>/<revision>/<file>
		parts := strings.SplitN(strings.TrimPrefix(r.URL.Path, "/"), "/", 4)
		rev, file := parts[2], parts[3]
		size, ok := sizes[file]
		if !ok {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Length", fmt.Sprint(size))
		if r.Method == http.MethodGet {
			fake.mu.Lock()
			fake.gets[file]++
			fake.revisions[rev] = true
			fake.urls = append(fake.urls, r.URL.Path)
			fake.mu.Unlock()
			w.Write(bytes.Repeat([]byte("x"), int(size)))
		}
	}))
	t.Cleanup(srv.Close)
	s.downloader = huggingface.NewDownloader(s.cfg.DataDir, filepath.Join(s.cfg.DataDir, "models"), "")
	s.downloader.RegisterProvider(modelsource.SourceHuggingFace, huggingface.Provider{
		URL: func(repo, file string) string { return srv.URL + "/" + repo + "/main/" + file },
		RevisionURL: func(repo, rev, file string) string {
			return srv.URL + "/" + repo + "/" + rev + "/" + file
		},
	})
	// A set is complete as soon as one callback sees all its files, while
	// the callbacks of its other files can still read curatedForks. This
	// cleanup runs before the ones above.
	t.Cleanup(func() { testutil.Eventually(t, s.downloader.Idle, "the downloads did not end") })
	return s, fake
}

// withFork adds the {fork} and {set} URL parameters (the test fork's set).
func withFork(r *http.Request, id string) *http.Request {
	rc := chi.NewRouteContext()
	rc.URLParams.Add("fork", id)
	rc.URLParams.Add("set", "iq3ks")
	return r.WithContext(context.WithValue(r.Context(), chi.RouteCtxKey, rc))
}

func TestForkModelRoutesHiddenWhileOff(t *testing.T) {
	s, _ := forkServer(t)
	s.cfg.ForksEnabled = false
	for name, h := range map[string]http.HandlerFunc{
		"list": s.handleForkModels, "download": s.handleForkModelDownload, "delete": s.handleForkModelDelete,
	} {
		rec := httptest.NewRecorder()
		h(rec, withFork(htmxReq("POST", "/", nil), "avalon"))
		if rec.Code != http.StatusNotFound {
			t.Errorf("%s with forks off = %d, want 404", name, rec.Code)
		}
	}
}

// A download fetches every file from the pinned revision into
// fork-models, with one download for all the shards, then marks the set
// complete.
func TestForkModelDownloadCompletes(t *testing.T) {
	s, fake := forkServer(t)
	f := testSet()
	rec := httptest.NewRecorder()
	s.handleForkModelDownload(rec, withFork(htmxReq("POST", "/", nil), "avalon"))
	if rec.Code != http.StatusOK {
		t.Fatalf("download: %d %s", rec.Code, rec.Body)
	}
	testutil.EventuallyMsg(t, func() bool {
		set, _ := s.forks.ModelSet("avalon", "iq3ks")
		return set.Complete
	}, func() string { return "set never completed" })

	dir := s.forkSetDir(f)
	if !strings.HasPrefix(dir, filepath.Join(s.cfg.DataDir, "models", "fork-models")) {
		t.Errorf("set folder %s is not under fork-models", dir)
	}
	for _, m := range f.Files {
		if !forkFileOnDisk(dir, m) {
			t.Errorf("%s not in place", m.Path)
		}
	}
	fake.mu.Lock()
	defer fake.mu.Unlock()
	for file, n := range fake.gets {
		if n != 1 {
			t.Errorf("%s fetched %d times, want once", file, n)
		}
	}
	if len(fake.revisions) != 1 || !fake.revisions[f.Revision] {
		t.Errorf("revisions fetched = %v, want only the pinned one", fake.revisions)
	}

	again := httptest.NewRecorder()
	s.handleForkModelDownload(again, withFork(htmxReq("POST", "/", nil), "avalon"))
	if again.Code != http.StatusConflict {
		t.Errorf("second download = %d, want 409", again.Code)
	}
	list := httptest.NewRecorder()
	s.handleForkModels(list, htmxReq("GET", "/", nil))
	if !strings.Contains(list.Body.String(), "Ready") {
		t.Errorf("section does not show the set as ready:\n%s", list.Body)
	}
}

// Shards go in one group, so the downloader (which fetches every shard
// when given one) is started once for them.
func TestForkFileGroups(t *testing.T) {
	groups := forkFileGroups(testSet())
	if len(groups) != 3 {
		t.Fatalf("groups = %+v, want shards, draft, ranking", groups)
	}
	if g := groups[0]; g.First != "m-00001-of-00003.gguf" || len(g.Files) != 3 || g.Bytes != 60 {
		t.Errorf("shard group = %+v", g)
	}
	real, _ := forks.Find("avalon")
	if g := forkFileGroups(real.Sets[0]); len(g) != 3 || len(g[0].Files) != 33 {
		t.Errorf("Avalon groups: %d, first has %d files", len(g), len(g[0].Files))
	}
	q, ok := real.Set("qwen4")
	if !ok {
		t.Fatal("avalon has no set qwen4")
	}
	got := forkDownloadGroups(q)
	if len(got) != 3 || len(got[0].Files) != 3 || got[0].Repo != "" ||
		got[1].First != q.DraftFileArg || len(got[1].Files) != 1 || got[1].Repo != "" || got[1].Revision != "" ||
		got[2].First != q.MmprojFileArg || got[2].Repo != q.SideFiles[0].Repo || got[2].Shared {
		t.Errorf("qwen4 groups = %+v", got)
	}
}

// A set recorded complete before a file was added to the catalog is
// marked incomplete so Resume fetches only that file. An empty folder
// and a set that already has every file stay as they are.
func TestReconcileForkSetMissingCatalogFile(t *testing.T) {
	s, _ := forkInstanceServer(t)
	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, "MTP"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "a.gguf"), []byte("aaaa"), 0o644); err != nil {
		t.Fatal(err)
	}
	spec := forks.SetSpec{Files: []forks.ModelFile{
		{Path: "a.gguf", Bytes: 4},
		{Path: "MTP/draft.gguf", Bytes: 4},
	}}
	ms := forks.ModelSet{ForkID: "avalon", SetID: "qwen4", Dir: dir, Complete: true}
	if err := s.forks.PutModelSet(ms); err != nil {
		t.Fatal(err)
	}
	if got := s.reconcileForkSet(ms, spec); got.Complete {
		t.Fatal("set stayed complete with a catalog file missing")
	}
	if stored, err := s.forks.ModelSet("avalon", "qwen4"); err != nil || stored.Complete {
		t.Fatalf("stored = %+v %v", stored, err)
	}

	if err := os.WriteFile(filepath.Join(dir, "MTP", "draft.gguf"), []byte("dddd"), 0o644); err != nil {
		t.Fatal(err)
	}
	ms.Complete = true
	if err := s.forks.PutModelSet(ms); err != nil {
		t.Fatal(err)
	}
	if got := s.reconcileForkSet(ms, spec); !got.Complete {
		t.Fatal("complete set with every file was cleared")
	}

	empty := t.TempDir()
	ms = forks.ModelSet{ForkID: "avalon", SetID: "iq3ks", Dir: empty, Complete: true}
	if err := s.forks.PutModelSet(ms); err != nil {
		t.Fatal(err)
	}
	if got := s.reconcileForkSet(ms, spec); !got.Complete {
		t.Fatal("empty folder was marked incomplete")
	}
}

// A file published in another repository is fetched from that repo's pin
// into the set's folder, and the set is not complete without it.
func TestForkModelDownloadFetchesSideFile(t *testing.T) {
	f := testFork()
	const sideRev = "2222222222222222222222222222222222222222"
	f.Sets[0].SideFiles = []forks.SideFile{{
		Path: "mtp.gguf", Bytes: 4, Repo: "other/mtp-gguf", Revision: sideRev,
	}}
	s, fake := forkServerFor(t, f)
	dir := s.forkSetDir(f.Sets[0])
	if err := os.MkdirAll(filepath.Join(dir, "MTP"), 0o755); err != nil {
		t.Fatal(err)
	}
	for _, m := range f.Sets[0].Files {
		path := filepath.Join(dir, filepath.FromSlash(m.Path))
		if err := os.WriteFile(path, bytes.Repeat([]byte("x"), int(m.Bytes)), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	rec := httptest.NewRecorder()
	s.handleForkModelDownload(rec, withFork(htmxReq("POST", "/", nil), "avalon"))
	if rec.Code != http.StatusOK {
		t.Fatalf("download: %d %s", rec.Code, rec.Body)
	}
	testutil.EventuallyMsg(t, func() bool {
		set, _ := s.forks.ModelSet("avalon", "iq3ks")
		return set.Complete
	}, func() string { return "set never completed" })
	if !forkFileOnDisk(dir, forks.ModelFile{Path: "mtp.gguf", Bytes: 4}) {
		t.Fatal("side file is not in the set folder")
	}
	if _, err := os.Stat(filepath.Join(s.forkModelsDir(), "other--mtp-gguf")); !os.IsNotExist(err) {
		t.Error("the side file was saved in its own repository folder")
	}
	fake.mu.Lock()
	defer fake.mu.Unlock()
	if fake.gets["mtp.gguf"] != 1 {
		t.Errorf("side file fetched %d times, want once", fake.gets["mtp.gguf"])
	}
	for _, m := range f.Sets[0].Files {
		if fake.gets[m.Path] != 0 {
			t.Errorf("%s was fetched again", m.Path)
		}
	}
	want := "/other/mtp-gguf/" + sideRev + "/mtp.gguf"
	found := false
	for _, u := range fake.urls {
		if u == want {
			found = true
		}
	}
	if !found {
		t.Errorf("urls = %v, want %s", fake.urls, want)
	}
}

// Files already in place at their size are kept; a wrong-sized file is
// fetched again, and the set is not complete until it is.
func TestForkModelResumeKeepsGoodFiles(t *testing.T) {
	s, fake := forkServer(t)
	dir := s.forkSetDir(testSet())
	os.MkdirAll(dir, 0o755)
	os.WriteFile(filepath.Join(dir, "rank.bin"), []byte("xxx"), 0o644)
	os.MkdirAll(filepath.Join(dir, "MTP"), 0o755)
	os.WriteFile(filepath.Join(dir, "MTP", "draft.gguf"), []byte("xx"), 0o644)
	os.WriteFile(filepath.Join(dir, "m-00001-of-00003.gguf"), bytes.Repeat([]byte("x"), 10), 0o644)
	os.WriteFile(filepath.Join(dir, "m-00002-of-00003.gguf"), []byte("x"), 0o644)

	rec := httptest.NewRecorder()
	s.handleForkModelDownload(rec, withFork(htmxReq("POST", "/", nil), "avalon"))
	if rec.Code != http.StatusOK {
		t.Fatalf("download: %d %s", rec.Code, rec.Body)
	}
	testutil.EventuallyMsg(t, func() bool {
		set, _ := s.forks.ModelSet("avalon", "iq3ks")
		return set.Complete
	}, func() string { return "set never completed" })
	fake.mu.Lock()
	defer fake.mu.Unlock()
	if fake.gets["rank.bin"] != 0 {
		t.Error("a file already in place was fetched again")
	}
	if fake.gets["MTP/draft.gguf"] != 1 {
		t.Errorf("the wrong-sized file was fetched %d times, want once", fake.gets["MTP/draft.gguf"])
	}
	if fake.gets["m-00001-of-00003.gguf"] != 0 {
		t.Error("a shard already in place was fetched again")
	}
	if fake.gets["m-00002-of-00003.gguf"] != 1 {
		t.Errorf("the wrong-sized shard was fetched %d times, want once", fake.gets["m-00002-of-00003.gguf"])
	}
}

func TestForkModelDelete(t *testing.T) {
	s, _ := forkServer(t)
	dir := s.forkSetDir(testSet())
	os.MkdirAll(dir, 0o755)
	os.WriteFile(filepath.Join(dir, "rank.bin"), []byte("xxx"), 0o644)
	if err := s.forks.PutModelSet(forks.ModelSet{ForkID: "avalon", SetID: "iq3ks", Dir: dir}); err != nil {
		t.Fatal(err)
	}
	if err := s.forks.AddInstance(forks.Instance{ID: "q", ForkID: "avalon", SetID: "iq3ks"}); err != nil {
		t.Fatal(err)
	}
	rec := httptest.NewRecorder()
	s.handleForkModelDelete(rec, withFork(htmxReq("DELETE", "/", nil), "avalon"))
	if rec.Code != http.StatusConflict {
		t.Errorf("delete with an instance = %d, want 409", rec.Code)
	}

	s.forks.DeleteInstance("q")
	rec = httptest.NewRecorder()
	s.handleForkModelDelete(rec, withFork(htmxReq("DELETE", "/", nil), "avalon"))
	if rec.Code != http.StatusOK {
		t.Fatalf("delete: %d %s", rec.Code, rec.Body)
	}
	if _, err := os.Stat(dir); !os.IsNotExist(err) {
		t.Error("set folder still there")
	}
	if _, err := s.forks.ModelSet("avalon", "iq3ks"); err == nil {
		t.Error("store entry still there")
	}
}

// A stored folder outside fork-models is never deleted.
func TestForkModelDeleteStaysInsideForkModels(t *testing.T) {
	s, _ := forkServer(t)
	outside := t.TempDir()
	keep := filepath.Join(outside, "keep")
	os.WriteFile(keep, []byte("x"), 0o644)
	for _, dir := range []string{outside, s.forkModelsDir(), filepath.Join(s.forkModelsDir(), "..")} {
		if err := s.forks.PutModelSet(forks.ModelSet{ForkID: "avalon", SetID: "iq3ks", Dir: dir}); err != nil {
			t.Fatal(err)
		}
		rec := httptest.NewRecorder()
		s.handleForkModelDelete(rec, withFork(htmxReq("DELETE", "/", nil), "avalon"))
		if rec.Code != http.StatusInternalServerError {
			t.Errorf("delete of %s = %d, want refused", dir, rec.Code)
		}
	}
	if _, err := os.Stat(keep); err != nil {
		t.Error("a file outside fork-models was deleted")
	}
}

func TestForkModelDownloadNeedsSpace(t *testing.T) {
	s, _ := forkServer(t)
	big := testFork()
	big.Sets[0].Files = []forks.ModelFile{{Path: "huge.gguf", Bytes: 1 << 60}}
	big.Sets[0].ModelFileArg, big.Sets[0].DraftFileArg = "huge.gguf", ""
	curatedForks = func() []forks.Fork { return []forks.Fork{big} }
	// Free space is read from the models folder, so it must exist.
	os.MkdirAll(filepath.Join(s.cfg.DataDir, "models"), 0o755)
	rec := httptest.NewRecorder()
	s.handleForkModelDownload(rec, withFork(htmxReq("POST", "/", nil), "avalon"))
	if rec.Code != http.StatusInsufficientStorage || !strings.Contains(rec.Body.String(), "Not enough disk space") {
		t.Errorf("download of a huge set = %d %s", rec.Code, rec.Body)
	}
}

func TestModelsPageForkSection(t *testing.T) {
	s := newTestServer(t)
	render := func() string {
		rec := httptest.NewRecorder()
		s.handleModelsPage(rec, httptest.NewRequest("GET", "/models", nil))
		return rec.Body.String()
	}
	if strings.Contains(render(), "fork-model-sets") {
		t.Error("fork section shown with forks off")
	}
	// Forks on, none in use: no fork tab, and no More forks tab, since
	// fork sets are downloaded on Download Models.
	enableForks(t, s)
	page := render()
	if strings.Contains(page, `id="more-forks"`) || strings.Contains(page, "fork-model-sets") {
		t.Errorf("a fork list is on the Models page with no fork in use:\n%s", page)
	}
	// A fork with an instance has its own tab, list and Get button.
	s.forks.AddInstance(forks.Instance{ID: "q", ForkID: "avalon", SetID: "iq3ks", GPU: 0, Port: 1})
	page = render()
	if !strings.Contains(page, `role="tab" id="fork-avalon"`) || !strings.Contains(page, `class="fork-model-sets" hx-get="/api/forks/models?fork=avalon"`) {
		t.Error("the Avalon tab is missing")
	}
	if !strings.Contains(page, `href="/models/browse#forks"`) {
		t.Error("the Avalon tab has no link to Download Models")
	}
}

// A fork with only a part-downloaded set has a Models page tab, so the
// set can be deleted. On the Server page it has none.
func TestModelsPageForkTabForPartialSet(t *testing.T) {
	s, _ := forkServer(t)
	if err := s.forks.PutModelSet(forks.ModelSet{ForkID: "avalon", SetID: "iq3ks", Dir: s.forkSetDir(testSet())}); err != nil {
		t.Fatal(err)
	}
	has := func(tabs []engineTab) bool {
		for _, t := range tabs {
			if t.ID == forkTabID("avalon") {
				return true
			}
		}
		return false
	}
	if !has(s.modelsTabBar().Tabs) {
		t.Error("no Models page tab for a fork with a part-downloaded set")
	}
	if has(s.engineTabs()) {
		t.Error("a Server page tab for a fork with no instance and no complete set")
	}
}

// The Download Models list has every set with Download and no Delete;
// the Models page list has only the sets on disk, with Delete and no
// Download.
func TestForkModelViews(t *testing.T) {
	s, _ := forkServer(t)
	list := func(q string) string {
		rec := httptest.NewRecorder()
		s.handleForkModels(rec, htmxReq("GET", "/api/forks/models?"+q, nil))
		if rec.Code != http.StatusOK {
			t.Fatalf("list %q: %d %s", q, rec.Code, rec.Body)
		}
		return rec.Body.String()
	}
	name := testSet().Name

	dl := list("view=download")
	if !strings.Contains(dl, name) || !strings.Contains(dl, ">Download</button>") || !strings.Contains(dl, "/download?view=download") {
		t.Errorf("download view lacks the set or its Download button:\n%s", dl)
	}
	if strings.Contains(dl, "hx-delete") {
		t.Error("download view has a Delete button")
	}
	models := list("fork=avalon")
	if strings.Contains(models, name) {
		t.Errorf("Models page list shows a set that is not downloaded:\n%s", models)
	}

	dir := s.forkSetDir(testSet())
	if err := s.forks.PutModelSet(forks.ModelSet{ForkID: "avalon", SetID: "iq3ks", Dir: dir, Complete: true}); err != nil {
		t.Fatal(err)
	}
	models = list("fork=avalon")
	if !strings.Contains(models, name) || !strings.Contains(models, `hx-delete="/api/forks/models/avalon/iq3ks?fork=avalon"`) {
		t.Errorf("Models page list lacks the downloaded set or its Delete button:\n%s", models)
	}
	if strings.Contains(models, ">Download</button>") || strings.Contains(models, ">Resume</button>") {
		t.Error("Models page list has a Download button")
	}
	dl = list("view=download")
	if !strings.Contains(dl, "Downloaded") || strings.Contains(dl, ">Download</button>") {
		t.Errorf("download view does not show the set as downloaded:\n%s", dl)
	}
}

func TestDownloadModelsForkTab(t *testing.T) {
	s := newTestServer(t)
	render := func() string {
		rec := httptest.NewRecorder()
		s.handleModelsBrowsePage(rec, httptest.NewRequest("GET", "/models/browse", nil))
		return rec.Body.String()
	}
	if strings.Contains(render(), `id="fork-catalog"`) {
		t.Error("fork tab shown with forks off")
	}
	enableForks(t, s)
	page := render()
	if !strings.Contains(page, `role="tab" id="forks"`) || !strings.Contains(page, `id="fork-catalog"`) || !strings.Contains(page, "/api/forks/models?view=download") {
		t.Error("fork tab missing on Download Models with forks on")
	}
}

// withForkSet adds the {fork} and {set} URL parameters.
func withForkSet(r *http.Request, forkID, setID string) *http.Request {
	rc := chi.NewRouteContext()
	rc.URLParams.Add("fork", forkID)
	rc.URLParams.Add("set", setID)
	return r.WithContext(context.WithValue(r.Context(), chi.RouteCtxKey, rc))
}

// A shared side file is downloaded once into its own folder and used by
// every set that lists it. Deleting one set keeps it; deleting the last
// set that lists it removes it.
func TestForkSharedSideFile(t *testing.T) {
	f := testFork()
	shared := forks.SideFile{
		Path: "ple.gguf", Bytes: 7, Repo: "other/companions",
		Revision: "3333333333333333333333333333333333333333", Shared: true,
	}
	a := f.Sets[0]
	a.SideFiles = []forks.SideFile{shared}
	a.PLEFileArg = shared.Path
	// The store checks set IDs against the real Avalon, which has a
	// second set "qwen4".
	b := a
	b.ID, b.Repo = "qwen4", "test/fork-model-b"
	b.Files = []forks.ModelFile{{Path: "b.gguf", Bytes: 4}}
	b.ModelFileArg, b.DraftFileArg = "b.gguf", ""
	f.Sets = []forks.SetSpec{a, b}
	s, fake := forkServerFor(t, f)

	download := func(setID string) {
		t.Helper()
		rec := httptest.NewRecorder()
		s.handleForkModelDownload(rec, withForkSet(htmxReq("POST", "/", nil), "avalon", setID))
		if rec.Code != http.StatusOK {
			t.Fatalf("download %s: %d %s", setID, rec.Code, rec.Body)
		}
		testutil.EventuallyMsg(t, func() bool {
			set, _ := s.forks.ModelSet("avalon", setID)
			return set.Complete
		}, func() string { return setID + " never completed" })
	}
	download("iq3ks")
	download("qwen4")

	sharedDir := forks.SharedDir(s.forkModelsDir(), shared.Repo)
	sharedFile := forks.ModelFile{Path: shared.Path, Bytes: shared.Bytes}
	if !forkFileOnDisk(sharedDir, sharedFile) {
		t.Fatal("the shared file is not in its shared folder")
	}
	for _, set := range f.Sets {
		if forkFileOnDisk(s.forkSetDir(set), sharedFile) {
			t.Errorf("%s: the shared file was saved in the set folder", set.ID)
		}
	}
	fake.mu.Lock()
	gets := fake.gets[shared.Path]
	fake.mu.Unlock()
	if gets != 1 {
		t.Errorf("shared file fetched %d times, want once", gets)
	}

	// Launch passes the shared copy as --ple.
	ms, _ := s.forks.ModelSet("avalon", "qwen4")
	if m := forks.SetModel(b, ms.Dir, s.forkModelsDir()); m.PLEPath != filepath.Join(sharedDir, "ple.gguf") {
		t.Errorf("PLE path = %q", m.PLEPath)
	}

	del := func(setID string) {
		t.Helper()
		rec := httptest.NewRecorder()
		s.handleForkModelDelete(rec, withForkSet(htmxReq("DELETE", "/", nil), "avalon", setID))
		if rec.Code != http.StatusOK {
			t.Fatalf("delete %s: %d %s", setID, rec.Code, rec.Body)
		}
	}
	del("iq3ks")
	if !forkFileOnDisk(sharedDir, sharedFile) {
		t.Fatal("deleting one set removed a shared file another set lists")
	}
	if set, err := s.forks.ModelSet("avalon", "qwen4"); err != nil || !set.Complete {
		t.Fatalf("the other set = %+v, %v", set, err)
	}
	del("qwen4")
	if _, err := os.Stat(sharedDir); !os.IsNotExist(err) {
		t.Errorf("the shared folder is still there after the last set was deleted: %v", err)
	}
}
