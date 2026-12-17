package api

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/go-chi/chi/v5"
	"github.com/tmac1973/llama-toolchest/internal/models"
)

// The image token limit is shown for a projector that reads images, with
// a note on a build that does not use it.
func TestImageTokenLimitRender(t *testing.T) {
	cfg := &models.ModelConfig{Enabled: true, ImageMaxTokens: 8464}
	if out := renderModelConfigWith(t, cfg, modelConfigPanelData{}); strings.Contains(out, `name="image_max_tokens"`) {
		t.Error("image limit rendered for a model that does not read images")
	}
	out := renderModelConfigWith(t, cfg, modelConfigPanelData{ReadsImages: true})
	if !strings.Contains(out, `name="image_max_tokens" min="1" step="1"
                   value="8464"`) {
		t.Errorf("saved limit not shown:\n%s", out)
	}
	old := renderModelConfigWith(t, cfg, modelConfigPanelData{ReadsImages: true,
		ImageMaxTokensNote: "The active llama.cpp build is older than b13013 and does not use this setting."})
	if !strings.Contains(old, "older than b13013") {
		t.Error("old-build note not shown")
	}
}

// The form saves the limit, and an empty field returns to the default.
func TestImageTokenLimitSaves(t *testing.T) {
	s := newTestServer(t)
	m := &models.Model{ID: "a--M-GGUF--m", ModelID: "a/M-GGUF", Filename: "m.gguf", FilePath: "/models/a--M-GGUF/m.gguf"}
	if err := s.registry.Add(m); err != nil {
		t.Fatal(err)
	}
	save := func(v string) int {
		form := url.Values{"image_max_tokens": {v}}
		req := httptest.NewRequest(http.MethodPut, "/api/models/"+m.ID+"/config", strings.NewReader(form.Encode()))
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		rctx := chi.NewRouteContext()
		rctx.URLParams.Add("id", m.ID)
		req = req.WithContext(context.WithValue(req.Context(), chi.RouteCtxKey, rctx))
		s.handleUpdateModelConfig(httptest.NewRecorder(), req)
		cfg, _ := s.registry.GetConfig(m.ID)
		return cfg.ImageMaxTokens
	}
	if got := save("8464"); got != 8464 {
		t.Errorf("saved %d, want 8464", got)
	}
	if got := save(""); got != 0 {
		t.Errorf("empty field saved %d, want 0", got)
	}
}
