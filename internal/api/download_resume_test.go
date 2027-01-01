package api

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/tmac1973/llama-toolchest/internal/huggingface"
	"github.com/tmac1973/llama-toolchest/internal/models"
	"github.com/tmac1973/llama-toolchest/internal/modelsource"
	"github.com/tmac1973/llama-toolchest/internal/testutil"
)

// Owner notes encode and decode back to the same owner.
func TestDownloadOwnerRoundTrip(t *testing.T) {
	for _, o := range []downloadOwner{
		{Kind: ownerGenSet, Set: "s1"},
		{Kind: ownerForkSet, Fork: "avalon", Set: "q4"},
		{Kind: ownerProjector, Model: "org--m--m"},
		{Kind: ownerRadiance, Target: &radianceTarget{Repo: "a/b", File: "m.gguf", Size: 7}},
		{Kind: ownerRadiancePlugins, Tag: "ktq-2.14.0-r0.7.19"},
		{Kind: ownerBasalt, Basalt: &basaltTarget{Repo: "a/b", File: "x/m-01.basalt"}},
	} {
		got, err := decodeDownloadOwner(encodeDownloadOwner(o))
		if err != nil || got.Kind != o.Kind || got.Set != o.Set || got.Fork != o.Fork || got.Model != o.Model || got.Tag != o.Tag ||
			(o.Target != nil && (got.Target == nil || *got.Target != *o.Target)) ||
			(o.Basalt != nil && (got.Basalt == nil || *got.Basalt != *o.Basalt)) {
			t.Errorf("round trip of %+v = %+v, %v", o, got, err)
		}
	}
	// A note of a version that still had a list of curated Radiance models.
	old := strings.Replace(encodeDownloadOwner(downloadOwner{Kind: ownerRadiance, Target: &radianceTarget{Repo: "a/b", File: "m.rad"}}), `"File"`, `"Curated":"glm-5.3-flash","File"`, 1)
	if got, err := decodeDownloadOwner(old); err != nil || !strings.Contains(old, "Curated") || *got.Target != (radianceTarget{Repo: "a/b", File: "m.rad"}) {
		t.Errorf("old note %s = %+v, %v", old, got, err)
	}
	for _, bad := range []string{"", "x", `{"set":"s1"}`} {
		if _, err := decodeDownloadOwner(bad); err == nil {
			t.Errorf("decodeDownloadOwner(%q) gave no error", bad)
		}
	}
}

// After a restart a model download and a projector start again; the
// projector is paired with its model when done. A download whose owner
// is off (generation backends) or cannot be read is not started.
func TestResumeInterruptedDownloads(t *testing.T) {
	s := newTestServer(t)
	var mu sync.Mutex
	var fetched []string
	fake := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		fetched = append(fetched, r.URL.Path)
		mu.Unlock()
		w.Write([]byte("gguf"))
	}))
	t.Cleanup(fake.Close)
	modelsDir := filepath.Join(s.cfg.DataDir, "models")
	s.downloader = huggingface.NewDownloader(s.cfg.DataDir, modelsDir, "")
	s.downloader.RegisterProvider(modelsource.SourceHuggingFace, huggingface.Provider{
		URL: func(repo, file string) string { return fake.URL + "/" + repo + "/" + file },
	})

	dir := filepath.Join(modelsDir, "org--m")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := s.registry.Add(&models.Model{ID: "m", ModelID: "org/m", Filename: "m.gguf", FilePath: filepath.Join(dir, "m.gguf")}); err != nil {
		t.Fatal(err)
	}

	s.resumeInterruptedDownloads([]huggingface.Interrupted{
		{ID: "org--plain--p.gguf", ModelID: "org/plain", Filename: "p.gguf", ExpectedBytes: 4},
		{ID: "mmproj--other--mmproj.gguf", ModelID: "other/proj", Filename: "mmproj.gguf", ExpectedBytes: 4,
			IDPrefix: "mmproj--", DestDir: dir, Owners: []string{encodeDownloadOwner(downloadOwner{Kind: ownerProjector, Model: "m"})}},
		{ID: "gen--org--g--g.safetensors", ModelID: "org/g", Filename: "g.safetensors", IDPrefix: "gen--",
			DestRoot: t.TempDir(), Owners: []string{encodeDownloadOwner(downloadOwner{Kind: ownerGenSet, Set: "s1"})}},
		{ID: "gen--org--x--x.gguf", ModelID: "org/x", Filename: "x.gguf", IDPrefix: "gen--", Owners: []string{"not a note"}},
	})

	testutil.Eventually(t, func() bool {
		cfg, err := s.registry.GetConfig("m")
		return err == nil && cfg.MmprojPath == filepath.Join(dir, "mmproj.gguf")
	}, "the resumed projector is not paired with its model")
	testutil.Eventually(t, func() bool {
		_, err := os.Stat(filepath.Join(modelsDir, "org--plain", "p.gguf"))
		return err == nil
	}, "the resumed model download did not finish")

	mu.Lock()
	defer mu.Unlock()
	for _, p := range fetched {
		if strings.Contains(p, "g.safetensors") || strings.Contains(p, "x.gguf") {
			t.Errorf("fetched %s, whose owner is off or unreadable", p)
		}
	}
	if !slices.Contains(fetched, "/org/plain/p.gguf") || !slices.Contains(fetched, "/other/proj/mmproj.gguf") {
		t.Errorf("fetched %q, want the model and the projector", fetched)
	}
}

// A generation set's interrupted download starts the set's missing files
// again through the set's own start, and the set completes.
func TestResumeInterruptedGenSet(t *testing.T) {
	s := genServer(t)
	addFakeSizedSet(t, s, "flux2-klein-4b")
	owner := encodeDownloadOwner(downloadOwner{Kind: ownerGenSet, Set: "flux2-klein-4b"})
	s.resumeInterruptedDownloads([]huggingface.Interrupted{
		{ID: "gen--x", ModelID: "org/x", Filename: "x.gguf", IDPrefix: "gen--", Owners: []string{owner}},
	})
	testutil.Eventually(t, func() bool {
		set, err := s.gen.ModelSet("flux2-klein-4b")
		return err == nil && set.Complete
	}, "the generation set did not complete after the resume")
	if len(s.genDownloads.get("flux2-klein-4b")) == 0 {
		t.Error("the set's downloads are not tracked, so its progress does not show")
	}
}
