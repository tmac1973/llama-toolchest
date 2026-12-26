package huggingface

import (
	"bytes"
	"io"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
)

// hubToken is the token the clients of a fakeHub send.
const hubToken = "hf_test_write_token"

// hubRequest is one request a fakeHub got.
type hubRequest struct {
	auth string
	body string
}

// fakeHub is a Hugging Face server for upload tests. It answers the routes
// it was given ("POST /api/repos/create") and 404 for the rest, and keeps
// the last request to each.
type fakeHub struct {
	*httptest.Server
	mu   sync.Mutex
	seen map[string]hubRequest
}

func newFakeHub(t *testing.T, routes map[string]http.HandlerFunc) (*fakeHub, *Client) {
	t.Helper()
	h := &fakeHub{seen: map[string]hubRequest{}}
	h.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		r.Body = io.NopCloser(bytes.NewReader(body))
		key := r.Method + " " + r.URL.Path
		h.mu.Lock()
		h.seen[key] = hubRequest{auth: r.Header.Get("Authorization"), body: string(body)}
		h.mu.Unlock()
		if fn := routes[key]; fn != nil {
			fn(w, r)
			return
		}
		http.NotFound(w, r)
	}))
	t.Cleanup(h.Close)
	c := NewClient(hubToken)
	c.apiBase = h.URL + "/api"
	c.siteBase = h.URL
	return h, c
}

// request returns the last request to a route, and whether there was one.
func (h *fakeHub) request(route string) (hubRequest, bool) {
	h.mu.Lock()
	defer h.mu.Unlock()
	r, ok := h.seen[route]
	return r, ok
}

// reply answers with a status and a body.
func reply(status int, body string) http.HandlerFunc {
	return func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(status)
		io.WriteString(w, body)
	}
}
