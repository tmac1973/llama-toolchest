package huggingface

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestFetchRawFile(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/org/model/resolve/main/config.json":
			if r.Header.Get("Authorization") != "Bearer hf_test" {
				w.WriteHeader(http.StatusUnauthorized)
				return
			}
			w.Write([]byte(`{"model_type":"qwen3","num_hidden_layers":32}`))
		case "/org/gated/resolve/main/config.json":
			w.WriteHeader(http.StatusForbidden)
		case "/org/big/resolve/main/README.md":
			w.Write([]byte(strings.Repeat("a", 50)))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	c := NewClient("hf_test")
	c.siteBase = srv.URL

	got, err := c.FetchRawFile(context.Background(), "org/model", "main", "config.json", 1024)
	if err != nil {
		t.Fatalf("FetchRawFile: %v", err)
	}
	if !strings.Contains(string(got), `"qwen3"`) {
		t.Errorf("got = %q", string(got))
	}

	if _, err := c.FetchRawFile(context.Background(), "org/gated", "main", "config.json", 1024); err == nil || !strings.Contains(err.Error(), "refused the saved token") {
		t.Errorf("gated err = %v, want token-refused message", err)
	}
	if _, err := c.FetchRawFile(context.Background(), "org/missing", "main", "config.json", 1024); err == nil || !strings.Contains(err.Error(), "not in org/missing") {
		t.Errorf("missing err = %v, want not-found message", err)
	}

	truncated, err := c.FetchRawFile(context.Background(), "org/big", "main", "README.md", 16)
	if err != nil {
		t.Fatalf("truncated fetch: %v", err)
	}
	if len(truncated) != 16 {
		t.Errorf("len = %d, want 16", len(truncated))
	}
}

// Each part of the file name is escaped, and a path that leaves the
// repository is refused before a request.
func TestFetchRawFilePath(t *testing.T) {
	var gotURI string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotURI = r.RequestURI
	}))
	defer srv.Close()
	c := NewClient("")
	c.siteBase = srv.URL

	if _, err := c.FetchRawFile(context.Background(), "org/model", "refs/pr/1", "/sub dir/a?b#c.json", 0); err != nil {
		t.Fatal(err)
	}
	if want := "/org/model/resolve/refs%2Fpr%2F1/sub%20dir/a%3Fb%23c.json"; gotURI != want {
		t.Errorf("request URI = %q, want %q", gotURI, want)
	}

	gotURI = ""
	for _, name := range []string{"../../other/model/resolve/main/config.json", "a/../b", "a//b", ".", "/"} {
		if _, err := c.FetchRawFile(context.Background(), "org/model", "", name, 0); err == nil {
			t.Errorf("FetchRawFile(%q) gave no error", name)
		}
	}
	if gotURI != "" {
		t.Errorf("a refused path reached the server: %q", gotURI)
	}
}

// A download can be redirected to a signed CDN URL, which must not be in
// the error.
func TestFetchRawFileHidesSignedURL(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/cdn" {
			panic(http.ErrAbortHandler)
		}
		http.Redirect(w, r, "/cdn?X-Amz-Signature=sekret", http.StatusFound)
	}))
	defer srv.Close()
	c := NewClient("")
	c.siteBase = srv.URL
	_, err := c.FetchRawFile(context.Background(), "org/model", "", "config.json", 0)
	if err == nil || !strings.Contains(err.Error(), "/cdn") || strings.Contains(err.Error(), "sekret") {
		t.Errorf("err = %v, want the CDN address without its signature", err)
	}
}
