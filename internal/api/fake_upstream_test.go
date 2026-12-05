package api

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"sync"
)

// upstreamRequest is one request a fake OpenAI-compatible upstream
// (fakeEndpoint, fakeFork) recorded.
type upstreamRequest struct {
	Path, Auth, XAPIKey string
	Body                map[string]any
}

// upstreamLog records the requests a fake upstream answers. It is safe
// for the server goroutines and the test to use together.
type upstreamLog struct {
	mu  sync.Mutex
	got []upstreamRequest
}

// record reads the request's JSON body, keeps the request and returns
// the body.
func (l *upstreamLog) record(r *http.Request) map[string]any {
	var body map[string]any
	raw, _ := io.ReadAll(r.Body)
	json.Unmarshal(raw, &body)
	l.mu.Lock()
	l.got = append(l.got, upstreamRequest{Path: r.URL.Path, Auth: r.Header.Get("Authorization"), XAPIKey: r.Header.Get("X-Api-Key"), Body: body})
	l.mu.Unlock()
	return body
}

func (l *upstreamLog) requests() []upstreamRequest {
	l.mu.Lock()
	defer l.mu.Unlock()
	return append([]upstreamRequest(nil), l.got...)
}

// writeChatAnswer answers a chat request as llama-server does: one JSON
// answer with timings when the request did not ask for a stream, else a
// stream whose last chunk carries the timings.
func writeChatAnswer(w http.ResponseWriter, body map[string]any, timings string) {
	if body["stream"] != true {
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprint(w, `{"choices":[{"message":{"content":"hi"}}],"timings":`+timings+`}`)
		return
	}
	writeStream(w, timings)
}

// writeStream answers with a short event stream. With timings, a finish
// chunk carries them; without, the stream ends after the content.
func writeStream(w http.ResponseWriter, timings string) {
	w.Header().Set("Content-Type", "text/event-stream")
	fmt.Fprint(w, "data: {\"choices\":[{\"delta\":{\"content\":\"hi\"}}]}\n\n")
	w.(http.Flusher).Flush()
	if timings != "" {
		fmt.Fprint(w, "data: {\"choices\":[{\"delta\":{},\"finish_reason\":\"stop\"}],\"timings\":"+timings+"}\n\n")
	}
	fmt.Fprint(w, "data: [DONE]\n\n")
}
