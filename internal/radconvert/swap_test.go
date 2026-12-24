package radconvert

import (
	"context"
	"slices"
	"strings"
	"testing"
)

func TestSwapWindowSinglePauseRestoreAndKeepGPUsOnFailure(t *testing.T) {
	store := LoadStore(t.TempDir())
	job := Job{
		ID:                       "conv-swap",
		GPUs:                     []int{0, 1, 2, 3},
		PauseConflictingRadiance: true,
		KeepGPUsOnFailure:        false,
	}
	_ = store.AddJob(job)

	coord := &fakeGPUCoord{
		report: GPUConflictReport{
			RadianceInstances: []RadianceConflictInfo{
				{ID: "main-tp4", GPUs: []int{0, 1, 2, 3}, Locked: false, InFlight: 0},
			},
			CanAcquireWithStop: true,
		},
	}

	// Normal open + close restores main-tp4 once.
	w := &SwapWindow{store: store, coord: coord}
	if err := w.Open(context.Background(), job); err != nil {
		t.Fatalf("Open: %v", err)
	}
	persisted, _ := store.Job("conv-swap")
	if !slices.Equal(persisted.SuspendedRadianceIDs, []string{"main-tp4"}) {
		t.Errorf("SuspendedRadianceIDs not persisted before run: %v", persisted.SuspendedRadianceIDs)
	}
	if err := w.Close(context.Background(), false, false); err != nil {
		t.Fatalf("Close: %v", err)
	}
	if coord.acquireCalls != 1 || coord.releaseCalls != 1 || !slices.Equal(coord.restored, []string{"main-tp4"}) {
		t.Errorf("swap counts: acquire=%d release=%d restored=%v", coord.acquireCalls, coord.releaseCalls, coord.restored)
	}

	// Locked Radiance instance is refused cleanly.
	coordLocked := &fakeGPUCoord{
		report: GPUConflictReport{
			RadianceInstances: []RadianceConflictInfo{{ID: "main-tp4", Locked: true}},
			HasLockedRadiance: true,
		},
	}
	wLocked := &SwapWindow{store: store, coord: coordLocked}
	if err := wLocked.Open(context.Background(), job); err == nil || !strings.Contains(err.Error(), "locked") {
		t.Errorf("locked err = %v, want locked refusal", err)
	}

	// In-flight requests refuse cleanly.
	coordBusy := &fakeGPUCoord{
		report: GPUConflictReport{
			RadianceInstances: []RadianceConflictInfo{{ID: "main-tp4", InFlight: 2}},
			HasActiveInFlight: true,
		},
	}
	if err := (&SwapWindow{store: store, coord: coordBusy}).Open(context.Background(), job); err == nil || !strings.Contains(err.Error(), "in flight") {
		t.Errorf("in-flight err = %v, want in-flight refusal", err)
	}

	// KeepGPUsOnFailure leaves main-tp4 paused until RestoreInstance is called.
	coordHold := &fakeGPUCoord{
		report: GPUConflictReport{
			RadianceInstances:  []RadianceConflictInfo{{ID: "main-tp4"}},
			CanAcquireWithStop: true,
		},
	}
	wHold := &SwapWindow{store: store, coord: coordHold}
	if err := wHold.Open(context.Background(), job); err != nil {
		t.Fatalf("Open hold: %v", err)
	}
	if err := wHold.Close(context.Background(), true, true); err != nil {
		t.Fatalf("Close hold: %v", err)
	}
	if len(coordHold.restored) != 0 {
		t.Errorf("KeepGPUsOnFailure should not restore immediately; restored=%v", coordHold.restored)
	}
	runner := NewRunner(store, nil, nil, coordHold, nil, t.TempDir(), t.TempDir())
	if err := runner.RestoreInstance(context.Background(), "main-tp4"); err != nil {
		t.Fatalf("RestoreInstance: %v", err)
	}
	if !slices.Equal(coordHold.restored, []string{"main-tp4"}) {
		t.Errorf("RestoreInstance restored=%v, want [main-tp4]", coordHold.restored)
	}
}
