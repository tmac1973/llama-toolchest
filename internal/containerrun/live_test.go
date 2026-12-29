//go:build live

package containerrun

// A live check against a real engine, run by hand on a test machine:
//
//	LIVE_IMAGE=ghcr.io/tmac1973/acemusic-rocm:v0.1.2 \
//	  go test -tags live -run Live -v ./internal/containerrun
//
// The image must have python3 on its PATH. The test publishes a port,
// waits for the health check, stops the container and checks it is gone.
// TestLiveRunToEndLines needs only LIVE_BUSYBOX_IMAGE, a local BusyBox.

import (
	"context"
	"os"
	"slices"
	"testing"
	"time"

	"github.com/tmac1973/llama-toolchest/internal/containerapi"
	"github.com/tmac1973/llama-toolchest/internal/process"
)

func TestLiveRunner(t *testing.T) {
	image := os.Getenv("LIVE_IMAGE")
	if image == "" {
		t.Skip("LIVE_IMAGE not set")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()
	eng, err := containerapi.Discover(ctx)
	if err != nil {
		t.Fatal(err)
	}
	const name = "llama-toolchest-containerrun-live"
	exited := make(chan process.ExitInfo, 1)
	r := New("Live test", eng, 100)
	err = r.Start(Config{
		Spec: containerapi.CreateSpec{
			Name: name, Image: image,
			Entrypoint: []string{"python3", "-m", "http.server", "8080"},
			Ports:      []containerapi.PortBinding{{HostIP: "127.0.0.1", HostPort: 18766, ContainerPort: 8080}},
		},
		HealthURL:   "http://127.0.0.1:18766/",
		StopTimeout: 5 * time.Second,
		OnExit:      func(info process.ExitInfo) { exited <- info },
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := r.WaitRunning(ctx); err != nil {
		t.Fatalf("WaitRunning: %v\n%v", err, r.RecentLogs())
	}
	t.Logf("running; log: %v", r.RecentLogs())
	start := time.Now()
	if err := r.Stop(); err != nil {
		t.Fatal(err)
	}
	t.Logf("stop took %s", time.Since(start).Round(time.Millisecond))
	info := <-exited
	if !info.Stopped || info.Err != nil {
		t.Errorf("ExitInfo = %+v", info)
	}
	if _, err := eng.Inspect(ctx, name); !containerapi.IsNotFound(err) {
		t.Errorf("container still there after Stop: %v", err)
	}
}

// The lines arrive while the program runs, each one once.
func TestLiveRunToEndLines(t *testing.T) {
	image := os.Getenv("LIVE_BUSYBOX_IMAGE")
	if image == "" {
		t.Skip("LIVE_BUSYBOX_IMAGE not set")
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	eng, err := containerapi.Discover(ctx)
	if err != nil {
		t.Fatal(err)
	}
	spec := containerapi.CreateSpec{Name: "llama-toolchest-live-lines", Image: image, NetworkMode: "none", Init: true,
		Entrypoint: []string{"sh", "-c", "for i in 1 2 3; do echo line $i; sleep 1; done; echo end >&2; exit 3"}}
	start := time.Now()
	var got []string
	var first time.Duration
	code, lines, err := RunToEndLines(ctx, eng, spec, func(l string) {
		if len(got) == 0 {
			first = time.Since(start)
		}
		got = append(got, l)
	})
	total := time.Since(start)
	t.Logf("first line after %s, end after %s: %q", first.Round(time.Millisecond), total.Round(time.Millisecond), got)
	want := []string{"line 1", "line 2", "line 3", "end"}
	if code != 3 || err != nil || !slices.Equal(lines, want) || !slices.Equal(got, want) {
		t.Errorf("code %d, err %v, lines %q, onLine got %q", code, err, lines, got)
	}
	if total-first < 2*time.Second {
		t.Error("the lines came only at the end")
	}

	spec.Entrypoint = []string{"sh", "-c", "echo working; sleep 60"}
	runCtx, stop := context.WithCancel(ctx)
	if code, _, err := RunToEndLines(runCtx, eng, spec, func(string) { stop() }); code != -1 || err == nil {
		t.Errorf("cancelled: code %d, err %v", code, err)
	}
	if _, err := eng.Inspect(ctx, spec.Name); !containerapi.IsNotFound(err) {
		t.Errorf("the cancelled container is still there: %v", err)
	}
}
