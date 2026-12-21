package api

import (
	"sync/atomic"
	"testing"
	"time"

	"github.com/tmac1973/llama-toolchest/internal/monitor"
	"github.com/tmac1973/llama-toolchest/internal/testutil"
)

// fakeGPUs reports one GPU, index 1, whose used VRAM the test sets.
type fakeGPUs struct{ used atomic.Int64 }

func (f *fakeGPUs) Name() string { return "fake" }
func (f *fakeGPUs) Collect() ([]monitor.GPUInfo, error) {
	return []monitor.GPUInfo{{Index: 1, VRAMUsedMiB: int(f.used.Load())}}, nil
}

// Measure's last reading must come from after the test run: the
// snapshot the monitor already had (taken before the run) is skipped,
// and the next poll's figure is returned.
func TestGPUUsedAfterWaitsForAFreshReading(t *testing.T) {
	gpus := &fakeGPUs{}
	gpus.used.Store(100)
	mon := monitor.NewWithBackend(200*time.Millisecond, gpus)
	mon.Start()
	t.Cleanup(mon.Stop)
	s := &Server{monitor: mon}
	testutil.Eventually(t, func() bool { return !mon.Current().Timestamp.IsZero() },
		"the monitor took no first reading")

	// The backend loads its model after the last reading.
	gpus.used.Store(1700)
	got, ok := s.gpuUsedAfter(1, time.Now(), 5*time.Second)
	if !ok || got != 1700 {
		t.Fatalf("gpuUsedAfter = %d, %v; want 1700 from the next poll", got, ok)
	}
	if _, ok := s.gpuUsedAfter(0, time.Now(), 5*time.Second); ok {
		t.Error("a GPU the reading does not have must give ok = false")
	}
	if _, ok := s.gpuUsedAfter(1, time.Now().Add(time.Hour), 300*time.Millisecond); ok {
		t.Error("no reading after t within the timeout must give ok = false")
	}
}
