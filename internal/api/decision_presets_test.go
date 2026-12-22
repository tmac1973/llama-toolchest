package api

import (
	"bytes"
	"fmt"
	"html/template"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/tmac1973/llama-toolchest/internal/builder"
	"github.com/tmac1973/llama-toolchest/internal/huggingface"
	"github.com/tmac1973/llama-toolchest/internal/models"
	"github.com/tmac1973/llama-toolchest/internal/modelsource"
	"github.com/tmac1973/llama-toolchest/internal/testutil"
)

// The "Decision models" card lists every curated decision model, and
// says so when the active llama.cpp build is older than one needs.
func TestDecisionPresetsCard(t *testing.T) {
	newest := 0
	for _, q := range models.CuratedDecisionModels() {
		newest = max(newest, q.MinBuild)
	}
	render := func(t *testing.T, s *Server) string {
		req := httptest.NewRequest(http.MethodGet, "/api/models/decision-presets", nil)
		req.Header.Set("HX-Request", "true")
		rec := httptest.NewRecorder()
		s.handleDecisionPresets(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("status %d: %s", rec.Code, rec.Body)
		}
		return rec.Body.String()
	}

	t.Run("no build", func(t *testing.T) {
		body := render(t, newTestServer(t))
		for _, p := range models.CuratedDecisionModels() {
			for _, want := range []string{p.Name, p.DecisionType, p.SizeLabel(), p.VRAMLabel(), template.HTMLEscapeString(p.Note)} {
				if !strings.Contains(body, want) {
					t.Errorf("card does not show %q", want)
				}
			}
		}
		if !strings.Contains(body, "/api/models/decision-presets/download") {
			t.Error("card has no download route")
		}
		if strings.Contains(body, "Needs llama.cpp") {
			t.Error("warns about a build when none is known")
		}
	})

	for _, c := range []struct {
		name  string
		build int
		warn  bool
	}{
		{"older build", newest - 1, true},
		{"same build", newest, false},
	} {
		t.Run(c.name, func(t *testing.T) {
			s := stampServer(t, "", []builder.BuildResult{{ID: "b", Profile: "cpu", GitRef: fmt.Sprintf("b%d", c.build),
				GitSHA: "aaaaaaaaaa", Status: builder.BuildStatusSuccess, CommitCount: c.build}})
			body := render(t, s)
			if got := strings.Contains(body, "Needs llama.cpp"); got != c.warn {
				t.Errorf("build b%d: warning shown %v, want %v", c.build, got, c.warn)
			}
		})
	}

	t.Run("downloaded", func(t *testing.T) {
		s := newTestServer(t)
		p := models.CuratedDecisionModels()[0]
		if err := s.registry.Add(&models.Model{ID: "d", ModelID: p.Repo, Filename: p.Filename}); err != nil {
			t.Fatal(err)
		}
		if body := render(t, s); !strings.Contains(body, "Downloaded") {
			t.Error("a downloaded model is not marked")
		}
	})
}

// The card's route downloads a curated decision model, with its projector
// when it has one, and nothing else.
func TestDownloadDecisionPreset(t *testing.T) {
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
	s.downloader = huggingface.NewDownloader(s.cfg.DataDir, filepath.Join(s.cfg.DataDir, "models"), "")
	s.downloader.RegisterProvider(modelsource.SourceHuggingFace, huggingface.Provider{
		URL: func(repo, file string) string { return fake.URL + "/" + repo + "/" + file },
	})
	post := func(repo string) *httptest.ResponseRecorder {
		form := url.Values{"repo": {repo}}
		r := httptest.NewRequest(http.MethodPost, "/api/models/decision-presets/download", strings.NewReader(form.Encode()))
		r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		rec := httptest.NewRecorder()
		s.handleDownloadDecisionPreset(rec, r)
		return rec
	}

	for _, bad := range []string{"", "perplexity-ai/pplx-decider-flash-gguf-v1.2", "org/Some-Chat-GGUF"} {
		if rec := post(bad); rec.Code != http.StatusBadRequest {
			t.Errorf("%q: status %d, want 400", bad, rec.Code)
		}
	}

	var with, without *models.DecisionModelPreset
	for _, p := range models.CuratedDecisionModels() {
		if p.MmprojFilename != "" && with == nil {
			with = &p
		}
		if p.MmprojFilename == "" && without == nil {
			without = &p
		}
	}
	var want []string
	for _, p := range []*models.DecisionModelPreset{with, without} {
		rec := post(p.Repo)
		if rec.Code != http.StatusOK {
			t.Fatalf("curated %s: status %d: %s", p.Name, rec.Code, rec.Body)
		}
		if got := strings.Contains(rec.Body.String(), "mmproj_download_id"); got != (p.MmprojFilename != "") {
			t.Errorf("curated %s: projector download in the answer %v: %s", p.Name, got, rec.Body)
		}
		for _, f := range p.Files() {
			want = append(want, "/"+p.Repo+"/"+f)
		}
	}
	testutil.Eventually(t, func() bool {
		mu.Lock()
		defer mu.Unlock()
		for _, w := range want {
			if !slices.Contains(fetched, w) {
				return false
			}
		}
		return true
	}, "not every file was fetched")
	// The downloads still write into the test's folder after the fetch;
	// wait for them to end, or the folder's cleanup races with them.
	testutil.Eventually(t, s.downloader.Idle, "the downloads did not end")
	mu.Lock()
	defer mu.Unlock()
	for _, f := range fetched {
		if !slices.Contains(want, f) {
			t.Errorf("fetched %s, want only %v", f, want)
		}
	}
}

// Configure says why a one-batch decision model has a large micro-batch,
// and says nothing for other models.
func TestModelConfigOneBatchNote(t *testing.T) {
	base := testTemplates(t)
	render := func(oneBatch bool) string {
		data := modelConfigPanelData{
			ModelID:     "test-id",
			Config:      &models.ModelConfig{Enabled: true, ContextSize: 8192},
			DraftModes:  models.DraftModes(),
			AssistModes: models.AssistModes(),
			OneBatch:    oneBatch,
		}
		var buf bytes.Buffer
		if err := base.ExecuteTemplate(&buf, "model_config", data); err != nil {
			t.Fatalf("execute model_config: %v", err)
		}
		return buf.String()
	}
	const note = "reads the whole request in one micro-batch"
	if !strings.Contains(render(true), note) {
		t.Error("a one-batch decision model has no note")
	}
	if strings.Contains(render(false), note) {
		t.Error("another model has the note")
	}
}
