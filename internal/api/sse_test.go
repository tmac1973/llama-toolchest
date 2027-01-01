package api

import (
	"bufio"
	"context"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/tmac1973/llama-toolchest/internal/benchmark"
	"github.com/tmac1973/llama-toolchest/internal/radconvert"
)

// streamTestWait is the longest wait for something that should happen at
// once. It is well under the 10 s that Docker and Podman give a container.
const streamTestWait = 5 * time.Second

// A stop used to wait for every open event stream until its time limit,
// because a stream ends only when the browser leaves. Now the streams end
// when the stop begins. A chat answer, which is an event stream too, but
// one that llama-server sends, still gets its time to finish.
func TestShutdownEndsStreamsAndFinishesAnswers(t *testing.T) {
	s, f, m := startFakeRouter(t)
	setupRadiance(t, s)
	s.initRadConvert(s.cfg.DataDir)
	t.Cleanup(s.radConvertRunner.Stop)
	addConvertJob(t, s, "j", radconvert.JobStatusRunning, nil)
	s.bench.SaveJob(benchmark.BenchmarkJob{ID: "b", Status: benchmark.JobStatusRunning})

	finish := make(chan struct{})
	f.reset(map[string]string{m.ID: "loaded"}, nil)
	f.mu.Lock()
	f.v1 = func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		io.WriteString(w, "data: first\n\n")
		w.(http.Flusher).Flush()
		<-finish
		io.WriteString(w, "data: last\n\n")
	}
	f.mu.Unlock()

	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	httpSrv := &http.Server{Handler: s.buildRouter()}
	go httpSrv.Serve(ln)
	t.Cleanup(func() { httpSrv.Close() })
	base := "http://" + ln.Addr().String()
	client := &http.Client{Timeout: 30 * time.Second}

	streams := map[string]*http.Response{}
	for _, path := range []string{
		"/api/monitor/stream",
		"/api/service/logs",
		"/api/service/traffic",
		"/api/builds/start/shutdowntest/logs",
		"/api/benchmark-jobs/b/progress",
		"/api/radiance/convert/jobs/j/logs",
	} {
		resp, err := client.Get(base + path)
		if err != nil {
			t.Fatalf("%s: %v", path, err)
		}
		defer resp.Body.Close()
		if ct := resp.Header.Get("Content-Type"); resp.StatusCode != http.StatusOK || ct != "text/event-stream" {
			t.Fatalf("%s: HTTP %d, Content-Type %q, want an open event stream", path, resp.StatusCode, ct)
		}
		streams[path] = resp
	}
	chat, err := client.Post(base+"/v1/chat/completions", "application/json", strings.NewReader(`{"model":"`+m.PublicName()+`"}`))
	if err != nil {
		t.Fatal(err)
	}
	defer chat.Body.Close()
	answer := bufio.NewReader(chat.Body)
	if line, err := answer.ReadString('\n'); line != "data: first\n" {
		t.Fatalf("chat answer starts with %q (%v)", line, err)
	}

	// As main does it, with a limit that this test never comes near.
	stopped := make(chan error, 1)
	go s.Shutdown()
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		stopped <- httpSrv.Shutdown(ctx)
	}()

	for path, resp := range streams {
		ended := make(chan string, 1)
		go func() {
			body, _ := io.ReadAll(resp.Body)
			ended <- string(body)
		}()
		select {
		case body := <-ended:
			// Pages do not connect again after a done event.
			if strings.Contains(body, "event: done") {
				t.Errorf("%s: a stop must not send the done event: %q", path, body)
			}
		case <-time.After(streamTestWait):
			t.Errorf("%s: still open %v after the stop began", path, streamTestWait)
		}
	}
	select {
	case err := <-stopped:
		t.Errorf("the stop did not wait for the chat answer (%v)", err)
	default:
	}

	close(finish)
	if rest, err := io.ReadAll(answer); err != nil || string(rest) != "\ndata: last\n\n" {
		t.Errorf("rest of the chat answer = %q, %v", rest, err)
	}
	select {
	case err := <-stopped:
		if err != nil {
			t.Errorf("stop: %v", err)
		}
	case <-time.After(streamTestWait):
		t.Errorf("the server still runs %v after its last request", streamTestWait)
	}
}

// A page that connects again while the server stops gets a stream that
// ends at once.
func TestStreamOpenedDuringShutdownEnds(t *testing.T) {
	s := newTestServer(t)
	s.streams.end()
	done := make(chan *httptest.ResponseRecorder, 1)
	go func() { done <- serve(s, httptest.NewRequest("GET", "/api/service/logs", nil)) }()
	select {
	case rec := <-done:
		if body := rec.Body.String(); rec.Code != http.StatusOK || strings.Contains(body, "event: done") {
			t.Errorf("HTTP %d: %q", rec.Code, body)
		}
	case <-time.After(streamTestWait):
		t.Fatal("a stream opened after the stop began did not end")
	}
}

// A browser can go without closing the connection (a laptop put to sleep).
// Then the stream waits in a write, which must not hold up the stop.
func TestShutdownEndsAStreamThatNobodyReads(t *testing.T) {
	s := newTestServer(t)
	lines := make(chan string)
	returned := make(chan struct{})
	r := s.buildRouter()
	r.Get("/busy", func(w http.ResponseWriter, r *http.Request) {
		defer close(returned)
		StreamLines(w, r.Context(), lines, "finished")
	})
	srv := httptest.NewServer(r)
	// Close waits for the stream, so the connection goes first.
	t.Cleanup(srv.Close)
	conn, err := net.Dial("tcp", srv.Listener.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { conn.Close() })
	io.WriteString(conn, "GET /busy HTTP/1.1\r\nHost: toolchest\r\n\r\n")

	// Send lines until the stream takes no more: the connection is full.
	line := strings.Repeat("x", 1<<20)
	for full := false; !full; {
		select {
		case lines <- line:
		case <-time.After(500 * time.Millisecond):
			full = true
		}
	}
	s.streams.end()
	select {
	case <-returned:
	case <-time.After(streamTestWait):
		t.Errorf("the stream still writes %v after the stop began", streamTestWait)
	}
}
