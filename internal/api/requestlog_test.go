package api

import (
	"bufio"
	"bytes"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"

	"github.com/tmac1973/llama-toolchest/internal/testutil"
)

// logBuffer is a buffer that handlers on other goroutines can log to.
type logBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *logBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *logBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

func (b *logBuffer) Reset() {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.buf.Reset()
}

// captureSlog sends the default slog logger to a buffer at Debug for the
// test.
func captureSlog(t *testing.T) *logBuffer {
	t.Helper()
	buf := &logBuffer{}
	prev := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(buf, &slog.HandlerOptions{Level: slog.LevelDebug})))
	t.Cleanup(func() { slog.SetDefault(prev) })
	return buf
}

func TestRequestLoggerLevels(t *testing.T) {
	buf := captureSlog(t)
	h := requestLogger(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/ok":
			io.WriteString(w, "hello")
		case "/empty":
		case "/missing":
			http.NotFound(w, r)
		default:
			http.Error(w, "broken", http.StatusInternalServerError)
		}
	}))
	for _, c := range []struct{ path, want string }{
		{"/ok?key=secret", `level=DEBUG msg="http request" method=GET path=/ok status=200`},
		{"/empty", `level=DEBUG msg="http request" method=GET path=/empty status=200`},
		{"/missing?key=secret", `level=INFO msg="http request" method=GET path=/missing status=404`},
		{"/fail", `level=WARN msg="http request" method=GET path=/fail status=500`},
	} {
		buf.Reset()
		h.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest("GET", c.path, nil))
		line := buf.String()
		if !strings.Contains(line, c.want) || !strings.Contains(line, "duration=") {
			t.Errorf("%s: log %q, want %q", c.path, line, c.want)
		}
		if strings.Contains(line, "secret") {
			t.Errorf("%s: the query string is in the log: %q", c.path, line)
		}
	}
	buf.Reset()
	h.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest("GET", "/ok", nil))
	if !strings.Contains(buf.String(), "bytes=5") {
		t.Errorf("bytes not counted: %q", buf.String())
	}
}

// A stream flushes through the logger as it goes, and a handler can
// still take over the connection, as SSE and WebSocket proxying need.
func TestRequestLoggerFlushAndHijack(t *testing.T) {
	buf := captureSlog(t)
	release := make(chan struct{})
	srv := httptest.NewServer(requestLogger(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/upgrade" {
			conn, brw, err := http.NewResponseController(w).Hijack()
			if err != nil {
				t.Errorf("hijack: %v", err)
				return
			}
			defer conn.Close()
			brw.WriteString("HTTP/1.1 101 Switching Protocols\r\nUpgrade: test\r\nConnection: Upgrade\r\n\r\n")
			brw.Flush()
			return
		}
		f, ok := w.(http.Flusher)
		if !ok {
			t.Error("the logger's writer is not an http.Flusher")
			return
		}
		io.WriteString(w, "data: one\n\n")
		f.Flush()
		<-release
		io.WriteString(w, "data: two\n\n")
	})))
	defer srv.Close()

	resp, err := http.Get(srv.URL + "/stream")
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	r := bufio.NewReader(resp.Body)
	// The first event arrives while the handler still waits.
	if line, err := r.ReadString('\n'); err != nil || line != "data: one\n" {
		t.Fatalf("first event %q, %v", line, err)
	}
	close(release)
	if rest, _ := io.ReadAll(r); !strings.Contains(string(rest), "data: two") {
		t.Errorf("rest of the stream %q", rest)
	}

	u, _ := url.Parse(srv.URL)
	conn, err := net.Dial("tcp", u.Host)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	io.WriteString(conn, "GET /upgrade HTTP/1.1\r\nHost: "+u.Host+"\r\nUpgrade: test\r\nConnection: Upgrade\r\n\r\n")
	status, err := bufio.NewReader(conn).ReadString('\n')
	if err != nil || !strings.HasPrefix(status, "HTTP/1.1 101") {
		t.Fatalf("upgrade answer %q, %v", status, err)
	}
	testutil.EventuallyMsg(t, func() bool {
		log := buf.String()
		return strings.Contains(log, "path=/stream status=200") && strings.Contains(log, "path=/upgrade status=101")
	}, func() string { return "log:\n" + buf.String() })
}
