package monitor

import (
	"testing"
	"time"
)

// A new subscriber starts with the latest snapshot instead of waiting a
// whole poll interval, and Current reads the same snapshot.
func TestSubscriberGetsTheLatestSnapshot(t *testing.T) {
	m := New(time.Hour)
	if !m.Current().Timestamp.IsZero() {
		t.Fatal("Current before the first poll should be empty")
	}
	snap := Metrics{Timestamp: time.Unix(100, 0), Memory: MemoryInfo{UsedMiB: 1, TotalMiB: 2}}
	m.metrics.Broadcast(snap)

	if got := m.Current(); !got.Timestamp.Equal(snap.Timestamp) {
		t.Errorf("Current = %v, want the broadcast snapshot", got.Timestamp)
	}
	ch := m.Subscribe()
	defer m.Unsubscribe(ch)
	select {
	case got := <-ch:
		if !got.Timestamp.Equal(snap.Timestamp) {
			t.Errorf("first value = %v, want the latest snapshot", got.Timestamp)
		}
	default:
		t.Error("a new subscriber got nothing until the next poll")
	}
}

func TestCDIDevice(t *testing.T) {
	if got := (GPUInfo{Index: 2}).CDIDevice(); got != "nvidia.com/gpu=2" {
		t.Errorf("CDIDevice = %q", got)
	}
}

func TestROCrDevice(t *testing.T) {
	if got := (GPUInfo{Index: 0, UniqueID: "076bfd618766e98c"}).ROCrDevice(); got != "GPU-076bfd618766e98c" {
		t.Errorf("with an ID: %q", got)
	}
	if got := (GPUInfo{Index: 1}).ROCrDevice(); got != "1" {
		t.Errorf("without an ID: %q", got)
	}
}
