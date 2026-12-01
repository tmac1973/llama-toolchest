// Package llamatest is a fake llama-server router for tests. It answers
// the model routes as a router with no model loaded, and records each
// chat completion request body; the test gives the reply.
//
// It imports nothing from this module, so the tests of any package can
// use it without an import cycle.
package llamatest

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
)

// Timings is a chat completion reply with llama-server timings only: 256
// prompt tokens at 2560 t/s and 128 generated at 128 t/s. It is what a
// benchmark cell needs to finish.
const Timings = `{"timings":{"prompt_n":256,"prompt_ms":100,"prompt_per_second":2560,` +
	`"predicted_n":128,"predicted_ms":1000,"predicted_per_second":128}}`

// Answer gives the reply to a chat completion request: a value to encode
// as JSON, a string or json.RawMessage to send as it is, or nil to send
// no body (for a request the test gave up on).
type Answer func(r *http.Request, body []byte) any

// Router is the fake router. URL is its base URL.
type Router struct {
	*httptest.Server
	answer Answer
	mu     sync.Mutex
	bodies []map[string]any
}

// NewRouter starts a router that answers chat completions with answer,
// or with Timings when answer is nil. It is closed when the test ends.
//
// /models lists no models, /models/load and /models/unload succeed, and
// any other path answers 200 with no body.
func NewRouter(t testing.TB, answer Answer) *Router {
	t.Helper()
	if answer == nil {
		answer = func(*http.Request, []byte) any { return Timings }
	}
	r := &Router{answer: answer}
	r.Server = httptest.NewServer(http.HandlerFunc(r.serve))
	t.Cleanup(r.Close)
	return r
}

func (r *Router) serve(w http.ResponseWriter, req *http.Request) {
	switch p := req.URL.Path; {
	case strings.HasSuffix(p, "/models/load"), strings.HasSuffix(p, "/models/unload"):
	case strings.HasSuffix(p, "/models"):
		w.Header().Set("Content-Type", "application/json")
		io.WriteString(w, `{"data":[],"object":"list"}`)
	case strings.HasSuffix(p, "/chat/completions"):
		raw, _ := io.ReadAll(req.Body)
		var body map[string]any
		json.Unmarshal(raw, &body)
		r.mu.Lock()
		r.bodies = append(r.bodies, body)
		r.mu.Unlock()
		reply := r.answer(req, raw)
		if reply == nil {
			return
		}
		w.Header().Set("Content-Type", "application/json")
		switch v := reply.(type) {
		case string:
			io.WriteString(w, v)
		case json.RawMessage:
			w.Write(v)
		default:
			json.NewEncoder(w).Encode(v)
		}
	}
}

// Bodies returns the chat completion request bodies so far, oldest first.
func (r *Router) Bodies() []map[string]any {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]map[string]any(nil), r.bodies...)
}

// Content is a chat completion reply whose message is content.
func Content(content string) map[string]any {
	return map[string]any{
		"choices": []map[string]any{{"message": map[string]any{"content": content}, "finish_reason": "stop"}},
	}
}
