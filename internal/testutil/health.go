package testutil

import (
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
)

// WaitFor is Eventually with the message "waiting for <what>".
func WaitFor(t testing.TB, what string, cond func() bool) {
	t.Helper()
	Eventually(t, cond, "waiting for %s", what)
}

// HealthServer starts an HTTP server that answers every path with 200
// while ready is set and 503 otherwise. A nil ready answers 200 always.
// It returns the server's base URL; the server closes when the test ends.
func HealthServer(t testing.TB, ready *atomic.Bool) string {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		if ready == nil || ready.Load() {
			w.WriteHeader(http.StatusOK)
			return
		}
		w.WriteHeader(http.StatusServiceUnavailable)
	}))
	t.Cleanup(srv.Close)
	return srv.URL
}
