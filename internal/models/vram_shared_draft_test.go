package models

import "testing"

// sharedDraftModel is a 27B hybrid with one built-in MTP layer, as in
// TestSpecKVCacheIsCountedWhenDraftingIsOn.
func sharedDraftModel() *Model {
	return &Model{Arch: "qwen35", NLayers: 65, NEmbd: 5120, NHead: 24, NKVHead: 4,
		AttnLayers: 16, KVFullPerTok: 16 * 4 * 512,
		ContextLength: 262144, SizeBytes: 31457991680, NextNLayers: 1}
}

// withDraftSharing turns on draft buffer sharing for one test, as a user
// who sets LLAMA_SHARE_COMPUTE_BUFFERS=1 does.
func withDraftSharing(t *testing.T) {
	t.Helper()
	SetVRAMDraftSharing(true)
	t.Cleanup(func() { SetVRAMDraftSharing(false) })
}

// Toolchest starts the router with sharing off, so by default the
// estimate keeps counting the draft's buffers on their own.
func TestSharedDraftComputeOffByDefault(t *testing.T) {
	m := sharedDraftModel()
	cfg := ModelConfig{ContextSize: 65536, GPULayers: 999, SpecType: "draft-mtp"}
	approx(t, "sharing off", vramBreakdownOn(&cudaCoefficients, m, &cfg, 1, 0, versionSharedDraftCompute).Total(),
		vramBreakdownOn(&cudaCoefficients, m, &cfg, 1, 0, versionSharedDraftCompute-1).Total(), 1e-9)
}

// From b13338 the draft context allocates its graphs in the target's
// compute buffers, which hold the larger of the two graphs. On one card
// the estimate keeps only the draft's excess over the model's own.
func TestSharedDraftComputeOneCard(t *testing.T) {
	withDraftSharing(t)
	m := sharedDraftModel()
	cfg := ModelConfig{ContextSize: 65536, GPULayers: 999, SpecType: "draft-mtp"}

	before := vramBreakdownOn(&cudaCoefficients, m, &cfg, 1, 0, versionSharedDraftCompute-1)
	after := vramBreakdownOn(&cudaCoefficients, m, &cfg, 1, 0, versionSharedDraftCompute)
	current := vramBreakdownOn(&cudaCoefficients, m, &cfg, 1, 0, 0)

	if before.Draft <= 0 {
		t.Fatalf("no draft compute before b%d: %+v", versionSharedDraftCompute, before)
	}
	target := before.Compute + before.IndexerScratch - before.Draft
	want := max(0, before.Draft-target)
	approx(t, "draft excess", after.Draft, want, 1e-9)
	approx(t, "total", after.Total(), before.Total()-min(before.Draft, target), 1e-9)
	approx(t, "unknown build is current", current.Total(), after.Total(), 1e-9)

	// Without drafting nothing changes.
	off := cfg
	off.SpecType = ""
	approx(t, "no draft", vramBreakdownOn(&cudaCoefficients, m, &off, 1, 0, versionSharedDraftCompute).Total(),
		vramBreakdownOn(&cudaCoefficients, m, &off, 1, 0, versionSharedDraftCompute-1).Total(), 1e-9)
}

// A tensor split runs the draft on every card, and every card shares.
func TestSharedDraftComputeTensorSplit(t *testing.T) {
	withDraftSharing(t)
	m := sharedDraftModel()
	cfg := ModelConfig{ContextSize: 65536, GPULayers: 999, SpecType: "draft-mtp", SplitMode: "tensor"}
	before := vramBreakdownOn(&cudaCoefficients, m, &cfg, 2, 0, versionSharedDraftCompute-1)
	after := vramBreakdownOn(&cudaCoefficients, m, &cfg, 2, 0, versionSharedDraftCompute)
	if after.Total() >= before.Total() {
		t.Errorf("tensor split: %.3f GiB from b%d, %.3f before; want less", after.Total(), versionSharedDraftCompute, before.Total())
	}
}

// A pipelined layer split does not share, and neither does a target
// whose MoE cache may borrow its compute buffers.
func TestSharedDraftComputeNotShared(t *testing.T) {
	withDraftSharing(t)
	m := sharedDraftModel()
	cases := []struct {
		name  string
		cfg   ModelConfig
		cards int
	}{
		{"pipelined layer split", ModelConfig{ContextSize: 65536, GPULayers: 999, SpecType: "draft-mtp", SplitMode: "layer"}, 2},
		{"MoE cache", ModelConfig{ContextSize: 65536, GPULayers: 999, SpecType: "draft-mtp", MoECacheMiB: 2048}, 1},
		{"MoE cache in Extra Flags", ModelConfig{ContextSize: 65536, GPULayers: 999, SpecType: "draft-mtp", ExtraFlags: "--moe-cache-mib 2048"}, 1},
	}
	for _, c := range cases {
		before := vramBreakdownOn(&cudaCoefficients, m, &c.cfg, c.cards, 0, versionSharedDraftCompute-1)
		after := vramBreakdownOn(&cudaCoefficients, m, &c.cfg, c.cards, 0, versionSharedDraftCompute)
		approx(t, c.name, after.Total(), before.Total(), 1e-9)
	}
}

// A layer split that llama.cpp runs without the pipeline (here: experts
// kept on the CPU) shares again.
func TestSharedDraftComputeLayerSplitWithoutPipeline(t *testing.T) {
	withDraftSharing(t)
	m := sharedDraftModel()
	m.ExpertLayers, m.ExpertBytes = 64, 20<<30
	cfg := ModelConfig{ContextSize: 65536, GPULayers: 999, SpecType: "draft-mtp", SplitMode: "layer", CPUMoE: 8}
	before := vramBreakdownOn(&cudaCoefficients, m, &cfg, 2, 0, versionSharedDraftCompute-1)
	after := vramBreakdownOn(&cudaCoefficients, m, &cfg, 2, 0, versionSharedDraftCompute)
	if after.Total() >= before.Total() {
		t.Errorf("layer split without pipeline: %.3f GiB from b%d, %.3f before; want less", after.Total(), versionSharedDraftCompute, before.Total())
	}
}
