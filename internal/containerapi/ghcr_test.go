package containerapi

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"
)

// fakeGHCR answers as ghcr.io did on 2026-12-26: a token for anyone, 403
// for the token of a package that does not exist, and pages with a Link
// header.
func fakeGHCR(t *testing.T, tags func(w http.ResponseWriter, r *http.Request)) {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/token" {
			if got := r.URL.Query().Get("scope"); got != "repository:tmac1973/basalt:pull" {
				w.WriteHeader(http.StatusForbidden)
				fmt.Fprint(w, `{"errors":[{"code":"DENIED","message":"requested access to the resource is denied"}]}`)
				return
			}
			fmt.Fprint(w, `{"token":"anonymous"}`)
			return
		}
		if r.Header.Get("Authorization") != "Bearer anonymous" || r.URL.Path != "/v2/tmac1973/basalt/tags/list" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		tags(w, r)
	}))
	t.Cleanup(srv.Close)
	ghcrBase = srv.URL
	t.Cleanup(func() { ghcrBase = "https://ghcr.io" })
}

func TestGHCRTags(t *testing.T) {
	fakeGHCR(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("n") != "100" {
			t.Errorf("asked for %s", r.URL)
		}
		if r.URL.Query().Get("last") == "" {
			w.Header().Set("Link", `</v2/tmac1973/basalt/tags/list?last=0.9.0&n=100>; rel="next"`)
			fmt.Fprint(w, `{"name":"tmac1973/basalt","tags":["0.8.0","0.9.0"]}`)
			return
		}
		fmt.Fprint(w, `{"name":"tmac1973/basalt","tags":["0.11.0"]}`)
	})
	tags, err := GHCRTags(context.Background(), "tmac1973/basalt")
	if err != nil || !slices.Equal(tags, []string{"0.8.0", "0.9.0", "0.11.0"}) {
		t.Errorf("tags = %v, %v", tags, err)
	}
	if _, err := GHCRTags(context.Background(), "tmac1973/none"); err == nil || !strings.Contains(err.Error(), "tmac1973/none: HTTP 403") {
		t.Errorf("a package that does not exist: %v", err)
	}
}

// A list that never ends stops at 10 pages, and the token does not go to
// another host.
func TestGHCRTagsPages(t *testing.T) {
	pages, link := 0, `</v2/tmac1973/basalt/tags/list?last=x&n=100>; rel="next"`
	fakeGHCR(t, func(w http.ResponseWriter, r *http.Request) {
		pages++
		w.Header().Set("Link", link)
		fmt.Fprint(w, `{"tags":["1.0.0"]}`)
	})
	if tags, err := GHCRTags(context.Background(), "tmac1973/basalt"); err != nil || len(tags) != ghcrMaxPages || pages != ghcrMaxPages {
		t.Errorf("%d tags from %d pages, %v", len(tags), pages, err)
	}
	pages, link = 0, `<https://example.com/v2/tmac1973/basalt/tags/list>; rel="next"`
	if tags, err := GHCRTags(context.Background(), "tmac1973/basalt"); err != nil || len(tags) != 1 || pages != 1 {
		t.Errorf("another host: %v from %d pages, %v", tags, pages, err)
	}
}

func TestGHCRTagsTimeout(t *testing.T) {
	fakeGHCR(t, func(w http.ResponseWriter, r *http.Request) { <-r.Context().Done() })
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	if _, err := GHCRTags(ctx, "tmac1973/basalt"); err == nil || !strings.Contains(err.Error(), "deadline exceeded") {
		t.Errorf("a registry that does not answer: %v", err)
	}
}
