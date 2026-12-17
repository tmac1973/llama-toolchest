//go:build live

package containerrun

// A live check against a real engine, run by hand on a test machine:
//
//	LIVE_IMAGE=ghcr.io/tmac1973/acemusic-rocm:v0.1.2 \
//	  go test -tags live -run Live -v ./internal/containerrun
//
// The image must have python3 on its PATH. The test publishes a port,
// waits for the health check, stops the container and checks it is gone.

import (
	"context"
	"os"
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
