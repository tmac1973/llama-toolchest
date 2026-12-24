package api

import (
	"context"
	"slices"
	"testing"

	"github.com/tmac1973/llama-toolchest/internal/radiance"
)

func TestRadConvertGPUHoldAndConflicts(t *testing.T) {
	s, _, _ := radianceServer(t)
	s.initRadConvert(s.cfg.DataDir)
	t.Cleanup(s.radConvertRunner.Stop)

	// Add a locked Radiance instance on GPU 0.
	_, err := s.radiance.Add(radiance.Instance{
		ID: "main", GPUs: []int{0}, Image: "radiance:1", Locked: true,
		Models: []radiance.ModelEntry{{Name: "m", File: "a.rad", TP: 1}},
	})
	if err != nil {
		t.Fatalf("Add instance: %v", err)
	}

	report, err := s.radConvertCoord.CheckConflicts([]int{0})
	if err != nil {
		t.Fatalf("CheckConflicts: %v", err)
	}
	if !report.HasLockedRadiance || report.CanAcquireWithStop {
		t.Errorf("expected locked conflict on GPU 0: %+v", report)
	}

	// Acquire GPU 1 (free) and confirm GPU map & occupants reflect the hold.
	if _, err := s.radConvertCoord.AcquireGPUs(context.Background(), "conv-1", []int{1}, nil); err != nil {
		t.Fatalf("AcquireGPUs: %v", err)
	}
	occ := s.radianceGPUOccupants(1, "")
	if len(occ) == 0 {
		t.Errorf("GPU 1 occupants empty while converter holds GPU 1")
	}
	allocs := s.radianceReservationAllocations(0)
	found := false
	for _, a := range allocs {
		if a.ModelID == "radconvert:conv-1" && slices.Equal(a.GPUs, []int{1}) {
			found = true
		}
	}
	if !found {
		t.Errorf("converter hold missing from radianceReservationAllocations: %+v", allocs)
	}

	if err := s.radConvertCoord.ReleaseGPUs(context.Background(), "conv-1", nil); err != nil {
		t.Fatalf("ReleaseGPUs: %v", err)
	}
	if id, gpus := s.radConvertActiveGPUs(); id != "" || len(gpus) != 0 {
		t.Errorf("active GPUs not cleared: %q %v", id, gpus)
	}
}
