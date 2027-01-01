package api

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"sync"
	"time"
)

// sseKeepAliveInterval is how often a quiet stream sends a comment line.
// The write fails once the browser has gone without closing the
// connection (a laptop put to sleep, a network that dropped), so the
// stream ends instead of waiting for a log line that may never come.
var sseKeepAliveInterval = 30 * time.Second

// streamEndWrite is how long a stream's last write can take once
// llama-toolchest shuts down.
const streamEndWrite = time.Second

// streamEnd ends the open event streams when llama-toolchest shuts down.
// An HTTP server that shuts down waits for its requests to finish, and an
// event stream finishes only when the browser leaves, so one open page
// used up the whole time limit. Every other request, such as a chat answer
// or a download, keeps that time to finish. The zero value is ready to use.
type streamEnd struct {
	once   sync.Once
	ctx    context.Context
	cancel context.CancelFunc
}

func (e *streamEnd) init() {
	e.once.Do(func() { e.ctx, e.cancel = context.WithCancel(context.Background()) })
}

// end ends the open streams, and each new one as soon as it opens.
func (e *streamEnd) end() {
	e.init()
	e.cancel()
}

// endWithStreamsKey is the request context's key for the function that
// makes the request end with the streams.
type endWithStreamsKey struct{}

// middleware gives every request a context that NewSSEWriter can end
// together with the streams.
func (e *streamEnd) middleware(next http.Handler) http.Handler {
	e.init()
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ctx, cancel := context.WithCancel(r.Context())
		defer cancel()
		endWithStreams := func() {
			forget := context.AfterFunc(e.ctx, func() {
				cancel()
				// A browser that has gone without closing the connection
				// leaves the handler in a write, where it cannot see that
				// ctx has ended.
				_ = http.NewResponseController(w).SetWriteDeadline(time.Now().Add(streamEndWrite))
			})
			context.AfterFunc(ctx, func() { forget() })
		}
		next.ServeHTTP(w, r.WithContext(context.WithValue(ctx, endWithStreamsKey{}, endWithStreams)))
	})
}

// SSEWriter wraps an http.ResponseWriter for Server-Sent Events.
type SSEWriter struct {
	w       http.ResponseWriter
	flusher http.Flusher
}

// NewSSEWriter starts an event stream as the answer to the request with
// context ctx. From then on ctx also ends when llama-toolchest shuts down,
// so a handler that returns when ctx ends does not hold up the stop.
func NewSSEWriter(w http.ResponseWriter, ctx context.Context) (*SSEWriter, error) {
	flusher, ok := w.(http.Flusher)
	if !ok {
		return nil, errors.New("streaming not supported")
	}
	if endWithStreams, ok := ctx.Value(endWithStreamsKey{}).(func()); ok {
		endWithStreams()
	}

	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("Connection", "keep-alive")
	// Send the headers now: the browser reports the stream as open (and
	// the page clears a log panel before the replay) without waiting for
	// the first line.
	w.WriteHeader(http.StatusOK)
	flusher.Flush()

	return &SSEWriter{w: w, flusher: flusher}, nil
}

func (s *SSEWriter) SendEvent(event, data string) error {
	if event != "" {
		fmt.Fprintf(s.w, "event: %s\n", event)
	}
	fmt.Fprintf(s.w, "data: %s\n\n", data)
	s.flusher.Flush()
	return nil
}

func (s *SSEWriter) SendData(data string) error {
	return s.SendEvent("", data)
}

// SendLine sends data with a trailing newline embedded using multi-line SSE format.
// SSE spec: each "data:" line appends value+LF to the buffer; trailing LF is stripped.
// So "data: X\ndata:\n\n" produces event data = "X\n".
func (s *SSEWriter) SendLine(data string) error {
	fmt.Fprintf(s.w, "data: %s\ndata:\n\n", data)
	s.flusher.Flush()
	return nil
}

// SendKeepAlive sends a comment line, which browsers ignore. It returns
// the write error, which means the client is gone.
func (s *SSEWriter) SendKeepAlive() error {
	if _, err := fmt.Fprint(s.w, ": keep-alive\n\n"); err != nil {
		return err
	}
	s.flusher.Flush()
	return nil
}

// StreamLines streams log lines from a channel, sending each as an SSE line
// event. When the channel closes, a "done" event is sent with the given message.
// Exits when the channel closes, the context is cancelled, or a keep-alive
// cannot be written. Pages close the stream when the done event arrives;
// see web/static/live-stream.js.
func StreamLines(w http.ResponseWriter, ctx context.Context, ch <-chan string, doneMsg string) {
	sse, err := NewSSEWriter(w, ctx)
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}

	keepAlive := time.NewTicker(sseKeepAliveInterval)
	defer keepAlive.Stop()
	for {
		select {
		case <-keepAlive.C:
			if sse.SendKeepAlive() != nil {
				return
			}
		case line, ok := <-ch:
			if !ok {
				sse.SendEvent("done", doneMsg)
				return
			}
			sse.SendLine(line)
		case <-ctx.Done():
			return
		}
	}
}
