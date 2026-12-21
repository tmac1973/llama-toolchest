package api

import (
	"bufio"
	"log/slog"
	"net"
	"net/http"
	"time"
)

// requestLogger logs each request through slog when it ends: method,
// path (without the query string, which can carry a key), status,
// duration and response bytes. Answers below 400 log at Debug, so the
// static files, htmx polls and streams do not fill the log at the
// default level; 4xx logs at Info and 5xx at Warn.
func requestLogger(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		lw := &logWriter{ResponseWriter: w}
		defer func() {
			status := lw.status()
			level := slog.LevelDebug
			switch {
			case status >= 500:
				level = slog.LevelWarn
			case status >= 400:
				level = slog.LevelInfo
			}
			slog.Log(r.Context(), level, "http request",
				"method", r.Method, "path", r.URL.Path, "status", status,
				"duration", time.Since(start).Round(time.Millisecond), "bytes", lw.bytes)
		}()
		next.ServeHTTP(lw, r)
	})
}

// logWriter records the status and the bytes of an answer. It passes
// Flush and Hijack on, and Unwrap lets http.ResponseController reach the
// writer underneath, so streams and upgraded connections still work.
type logWriter struct {
	http.ResponseWriter
	code     int
	bytes    int64
	hijacked bool
}

func (w *logWriter) WriteHeader(code int) {
	// 1xx answers are informational; the final status comes after them.
	if w.code == 0 && code >= 200 {
		w.code = code
	}
	w.ResponseWriter.WriteHeader(code)
}

func (w *logWriter) Write(p []byte) (int, error) {
	if w.code == 0 {
		w.code = http.StatusOK
	}
	n, err := w.ResponseWriter.Write(p)
	w.bytes += int64(n)
	return n, err
}

func (w *logWriter) Flush() {
	if w.code == 0 {
		w.code = http.StatusOK
	}
	_ = http.NewResponseController(w.ResponseWriter).Flush()
}

func (w *logWriter) Hijack() (net.Conn, *bufio.ReadWriter, error) {
	conn, brw, err := http.NewResponseController(w.ResponseWriter).Hijack()
	if err == nil {
		w.hijacked = true
	}
	return conn, brw, err
}

func (w *logWriter) Unwrap() http.ResponseWriter { return w.ResponseWriter }

// status is the status sent: 101 for a hijacked connection that sent
// none, and 200 for a handler that wrote nothing, as net/http answers.
func (w *logWriter) status() int {
	switch {
	case w.code != 0:
		return w.code
	case w.hijacked:
		return http.StatusSwitchingProtocols
	default:
		return http.StatusOK
	}
}
