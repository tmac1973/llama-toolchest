package api

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/tmac1973/llama-toolchest/internal/huggingface"
)

// A search lists the repos with packs, the first time from the Hub and
// then from the cache.
func TestBasaltModelSearch(t *testing.T) {
	r := newBasaltRig(t)
	list := []huggingface.TaggedModel{
		{ID: "jesdga/Qwen4-35B-A3B-Basalt", Downloads: 90, Likes: 7, Tags: []string{"basalt", "license:apache-2.0"},
			Files: []string{"README.md", "a.basalt", "b.basalt"}, LastModified: time.Date(2026, 12, 15, 0, 0, 0, 0, time.UTC)},
		{ID: "acme/ds", Tags: []string{"license:other"}, Files: []string{"x/ds-01.basalt", "x/ds-02.basalt"}, Gated: true},
		{ID: "acme/bare", Files: []string{"c.basalt"}},
		{ID: "acme/source", Files: []string{"model.gguf", "a.basalt.sha256"}},
	}
	var asked []huggingface.TagSearch
	var fail error
	r.tagSearchFake = func(_ context.Context, ts huggingface.TagSearch) ([]huggingface.TaggedModel, error) {
		asked = append(asked, ts)
		return list, fail
	}
	for range 2 {
		body := r.htmx(t, "GET", "/api/basalt/models/search?q=+ds&sort=likes", nil, http.StatusOK,
			"has a tested model", "2 models · apache-2.0 · 90 downloads · 7 likes · updated 2026-12-15",
			"own license", "license unknown", "Gated", "/api/basalt/models/repo?repo=acme/ds").Body.String()
		if strings.Contains(body, "acme/source") || strings.Contains(body, "more repos") {
			t.Errorf("results:\n%s", body)
		}
	}
	if len(asked) != 1 || asked[0] != (huggingface.TagSearch{Tag: "basalt", Query: "ds", Sort: "likes", Limit: 100}) {
		t.Errorf("asked the Hub %+v", asked)
	}
	r.models(t, "GET", "/search?q=ds&sort=likes", "", http.StatusOK, `{"repo":"acme/ds","license":"other","downloads":0,"likes":0,"gated":true,"last_modified":"0001-01-01T00:00:00Z","packs":1,"tested":false}`)

	for len(list) < basaltSearchLimit {
		list = append(list, list[2])
	}
	r.htmx(t, "GET", "/api/basalt/models/search?q=many", nil, http.StatusOK, "more repos than one search reads (100)")
	list = nil
	r.htmx(t, "GET", "/api/basalt/models/search?q=nothing", nil, http.StatusOK, "No repos tagged basalt match “nothing”")
	fail = errors.New("offline")
	r.htmx(t, "GET", "/api/basalt/models/search?q=x", nil, http.StatusBadGateway, "Offline")
	r.models(t, "GET", "/search?q=x", "", http.StatusBadGateway, `{"error":"offline"}`)
}
