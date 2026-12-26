package api

import (
	"bufio"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/tmac1973/llama-toolchest/internal/huggingface"
)

// The client in internal/huggingface has no public way to change its
// address, so the tests of this package reach their fake through the
// default transport: it sends every request for huggingface.co to the
// current hubSite, and refuses it when there is none. It is set once,
// before the first test, because goroutines of earlier tests can still
// read it.
var currentHub atomic.Pointer[hubSite]

func init() {
	http.DefaultTransport = hubTransport{next: http.DefaultTransport}
}

type hubTransport struct{ next http.RoundTripper }

// CloseIdleConnections is what httptest.Server.Close calls on the default
// transport.
func (t hubTransport) CloseIdleConnections() {
	t.next.(interface{ CloseIdleConnections() }).CloseIdleConnections()
}

func (t hubTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	if r.URL.Host != "huggingface.co" {
		return t.next.RoundTrip(r)
	}
	hub := currentHub.Load()
	if hub == nil || hub.down.Load() {
		return nil, errors.New("Hugging Face does not answer in this test")
	}
	to, err := url.Parse(hub.srv.URL)
	if err != nil {
		return nil, err
	}
	out := r.Clone(r.Context())
	out.URL.Scheme, out.URL.Host, out.Host = to.Scheme, to.Host, to.Host
	return t.next.RoundTrip(out)
}

// hubSite is a fake huggingface.co that takes uploads and serves files.
type hubSite struct {
	srv *httptest.Server
	// down makes every request fail without an answer.
	down atomic.Bool

	mu sync.Mutex
	// role is the role of the token; "" refuses the token.
	role string
	// files maps "owner/name/file" to its content.
	files map[string]string
	// hold blocks the requests whose path has this suffix, until the client
	// gives up or the test ends. holding gets one value for each of them.
	hold    string
	holding chan string
	// fail answers 500 for the paths with this suffix.
	fail string
	// creates lists the repos asked for, with "private" or "public".
	creates []string
	// commits lists the files of each commit, in order. The content is ""
	// for a file in LFS.
	commits [][]hubFile
}

type hubFile struct{ Path, Content string }

// startHub gives s a client for a fake Hugging Face with a token that can
// write.
func startHub(t *testing.T, s *Server) *hubSite {
	t.Helper()
	hub := &hubSite{role: "write", files: map[string]string{}, holding: make(chan string, 8)}
	ended := make(chan struct{})
	hub.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hub.mu.Lock()
		hold := hub.hold != "" && strings.HasSuffix(r.URL.Path, hub.hold)
		fail := hub.fail != "" && strings.HasSuffix(r.URL.Path, hub.fail)
		hub.mu.Unlock()
		body, _ := io.ReadAll(r.Body)
		switch {
		case hold:
			hub.holding <- r.URL.Path
			select {
			case <-r.Context().Done():
			case <-ended:
			}
		case fail:
			http.Error(w, "the fake Hugging Face is broken", http.StatusInternalServerError)
		default:
			hub.serve(w, r, body)
		}
	}))
	currentHub.Store(hub)
	t.Cleanup(func() {
		currentHub.CompareAndSwap(hub, nil)
		close(ended)
		hub.srv.Close()
	})
	s.hfClient = huggingface.NewClient("test-token")
	return hub
}

func (h *hubSite) serve(w http.ResponseWriter, r *http.Request, body []byte) {
	h.mu.Lock()
	defer h.mu.Unlock()
	p := r.URL.Path
	switch {
	case p == "/api/whoami-v2":
		if h.role == "" {
			http.Error(w, "bad token", http.StatusUnauthorized)
			return
		}
		fmt.Fprintf(w, `{"name":"alice","auth":{"accessToken":{"role":%q}}}`, h.role)
	case p == "/api/repos/create":
		var req struct {
			Organization, Name string
			Private            bool
		}
		json.Unmarshal(body, &req)
		kind := "public"
		if req.Private {
			kind = "private"
		}
		h.creates = append(h.creates, req.Organization+"/"+req.Name+" "+kind)
		fmt.Fprint(w, `{}`)
	case strings.HasSuffix(p, "/preupload/main"):
		fmt.Fprint(w, `{"files":[]}`)
	case strings.HasSuffix(p, "/info/lfs/objects/batch"):
		var req struct{ Objects []map[string]any }
		json.Unmarshal(body, &req)
		// No upload action: the storage has the content already.
		json.NewEncoder(w).Encode(map[string]any{"objects": req.Objects})
	case strings.HasSuffix(p, "/commit/main"):
		h.commits = append(h.commits, commitFiles(string(body)))
		fmt.Fprint(w, `{"commitOid":"abc123"}`)
	case strings.Contains(p, "/resolve/main/"):
		content, ok := h.files[strings.Replace(strings.TrimPrefix(p, "/"), "/resolve/main/", "/", 1)]
		if !ok {
			http.NotFound(w, r)
			return
		}
		fmt.Fprint(w, content)
	default:
		http.NotFound(w, r)
	}
}

func commitFiles(ndjson string) []hubFile {
	var out []hubFile
	lines := bufio.NewScanner(strings.NewReader(ndjson))
	for lines.Scan() {
		var l struct {
			Key   string
			Value struct{ Path, Content string }
		}
		json.Unmarshal(lines.Bytes(), &l)
		if l.Key == "header" {
			continue
		}
		raw, _ := base64.StdEncoding.DecodeString(l.Value.Content)
		out = append(out, hubFile{l.Value.Path, string(raw)})
	}
	return out
}

func (h *hubSite) set(fn func(*hubSite)) {
	h.mu.Lock()
	defer h.mu.Unlock()
	fn(h)
}

func (h *hubSite) uploads() (creates []string, commits [][]hubFile) {
	h.mu.Lock()
	defer h.mu.Unlock()
	return append([]string(nil), h.creates...), append([][]hubFile(nil), h.commits...)
}
