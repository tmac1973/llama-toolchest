package containerapi

import (
	"context"
	"errors"
	"io"
	"net/http"
	"slices"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// TestCached keeps the slow answers of the engine, and reads the images
// again after a change.
func TestCached(t *testing.T) {
	ctx := context.Background()
	f := newFakeEngine(t)
	var down atomic.Bool
	f.mux.HandleFunc("GET /v1.44/images/json", func(w http.ResponseWriter, _ *http.Request) {
		if down.Load() {
			w.WriteHeader(http.StatusInternalServerError)
			return
		}
		io.WriteString(w, `[{"Id":"sha256:a","RepoTags":["ghcr.io/x/y:1","ghcr.io/x/y:2"],"Size":5},{"Id":"sha256:b","RepoTags":["ghcr.io/x/z:1"],"Size":6}]`)
	})
	f.mux.HandleFunc("GET /v1.44/version", func(w http.ResponseWriter, _ *http.Request) { io.WriteString(w, f.version) })
	f.mux.HandleFunc("GET /v1.44/info", func(w http.ResponseWriter, _ *http.Request) {
		io.WriteString(w, `{"SecurityOptions":["name=rootless"]}`)
	})
	f.mux.HandleFunc("POST /v1.44/images/create", func(w http.ResponseWriter, _ *http.Request) {})
	f.mux.HandleFunc("DELETE /v1.44/images/{ref}", func(w http.ResponseWriter, _ *http.Request) { io.WriteString(w, `[]`) })
	c := NewCached(New(f.socket))
	asked := func(path string) (n int) {
		for _, r := range f.requests() {
			if r.Path == path {
				n++
			}
		}
		return n
	}
	images := func(want int) {
		t.Helper()
		// Several pages at the same time ask the engine once.
		var wg sync.WaitGroup
		for range 4 {
			wg.Go(func() {
				got, err := c.ListImages(ctx, "ghcr.io/x/y")
				if err != nil || len(got) != 1 || got[0].ID != "sha256:a" || !slices.Equal(got[0].Tags, []string{"1", "2"}) {
					t.Errorf("images: %+v, %v", got, err)
					return
				}
				// A caller may change its list.
				got[0].Tags[0], got[0].ID = "changed", ""
			})
		}
		wg.Wait()
		if n := asked("/v1.44/images/json"); n != want {
			t.Errorf("asked for the images %d times, want %d", n, want)
		}
	}

	down.Store(true)
	if _, err := c.ListImages(ctx, "ghcr.io/x/y"); err == nil {
		t.Error("no error from an engine that fails")
	}
	down.Store(false)
	images(2)
	if other, err := c.ListImages(ctx, "ghcr.io/x/z"); err != nil || len(other) != 1 || other[0].Size != 6 {
		t.Errorf("another repository: %+v, %v", other, err)
	}
	if err := c.PullImage(ctx, "ghcr.io/x/y:3", nil); err != nil {
		t.Fatal(err)
	}
	images(3)
	if err := c.RemoveImage(ctx, "ghcr.io/x/y:3"); err != nil {
		t.Fatal(err)
	}
	images(4)
	c.images.at = c.images.at.Add(-keepFor)
	images(5)

	for range 3 {
		if v, err := c.Version(ctx); err != nil || v.Engine != "podman" {
			t.Errorf("version %+v, %v", v, err)
		}
		if info, err := c.Info(ctx); err != nil || !info.Rootless {
			t.Errorf("info %+v, %v", info, err)
		}
	}
	if v, i := asked("/v1.44/version"), asked("/v1.44/info"); v != 1 || i != 1 {
		t.Errorf("asked for the version %d times and the info %d times, want once", v, i)
	}
}

// TestCachedWait lets a caller give up while another one waits for the
// engine.
func TestCachedWait(t *testing.T) {
	asked, answer := make(chan bool), make(chan int)
	k := newKept(func(context.Context) (int, error) { asked <- true; return <-answer, nil })
	first := make(chan int)
	go func() { n, _ := k.get(context.Background()); first <- n }()
	<-asked
	ctx, cancel := context.WithTimeout(context.Background(), time.Millisecond)
	defer cancel()
	if _, err := k.get(ctx); !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("a caller that gave up: %v", err)
	}
	answer <- 7
	if n := <-first; n != 7 {
		t.Errorf("the first caller got %d", n)
	}
	if n, err := k.get(context.Background()); n != 7 || err != nil {
		t.Errorf("after the answer: %d, %v", n, err)
	}
}
