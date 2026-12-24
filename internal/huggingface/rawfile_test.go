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
