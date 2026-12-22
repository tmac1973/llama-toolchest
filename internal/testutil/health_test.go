package testutil

import (
	"net/http"
	"sync/atomic"
	"testing"
)

func TestHealthServerFollowsReady(t *testing.T) {
	get := func(url string) int {
		t.Helper()
		resp, err := http.Get(url + "/health")
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		return resp.StatusCode
	}
	if got := get(HealthServer(t, nil)); got != http.StatusOK {
		t.Errorf("nil ready: status %d, want 200", got)
	}
	var ready atomic.Bool
	url := HealthServer(t, &ready)
	if got := get(url); got != http.StatusServiceUnavailable {
		t.Errorf("not ready: status %d, want 503", got)
	}
	ready.Store(true)
	if got := get(url); got != http.StatusOK {
		t.Errorf("ready: status %d, want 200", got)
	}
}
