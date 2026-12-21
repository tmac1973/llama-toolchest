package models

import (
	"path/filepath"
	"testing"

	"github.com/tmac1973/llama-toolchest/internal/testutil/gguftest"
)

// museGlimmer is Muse Glimmer 1.5 30B UD-Q4_K_XL as parser version 21
// records it: 52 attention layers, 13 of them full-attention and 512
// values wide, the rest a 2048-token window.
var museGlimmer = Model{Arch: "muse-glimmer", SizeBytes: 15686273120, TokenEmbdBytes: 756467712, OutputBytes: 756467712,
	NLayers: 52, AttnLayers: 52, NEmbd: 6656, NHead: 32, NKVHead: 2, KVFullPerTok: 6656, KVSWAPerTok: 19968,
	KVFullLayerWidth: 512, SlidingWindow: 2048, VocabSize: 202048, ContextLength: 1048576}

// Muse Glimmer 1.5 on one R9700 (asmodean, b13560-rocm, 2026-12-21),
// every layer on GPU 0: the compute buffers llama.cpp reserved
// (sched_reserve), with its DFlash2 head's context added where it drafts.
// The estimate holds them, and within 0.4 GiB; before
// KVFullLayerWidth it was 0.7 GiB short at 1M.
func TestMuseGlimmerAgainstTheBufferReport(t *testing.T) {
	const k131, k524, k1m = 131072, 524288, 1048576
	points := []struct {
		ctx, ub int
		kv      string
		dflash  bool
		mib     float64
	}{
		{k131, 256, "q8_0", false, 223.63},
		{k131, 512, "q8_0", false, 319.52},
		{k131, 1024, "q8_0", false, 586.09},
		{k524, 512, "q8_0", false, 1087.52},
		{k524, 1024, "q8_0", false, 1664.04},
		{k1m, 256, "q8_0", false, 1567.63},
		{k1m, 512, "q8_0", false, 2111.52},
		{k1m, 1024, "q8_0", false, 3200.04},
		{k131, 512, "f16", false, 292.57},
		{k131, 512, "q8_0", true, 371.52 + 468.24},
		{k1m, 512, "q8_0", true, 2163.52 + 468.24},
	}
	for _, p := range points {
		cfg := ModelConfig{ContextSize: p.ctx, UBatchSize: p.ub, BatchSize: 2048, KVCacheQuant: p.kv,
			GPUAssign: "custom", TensorSplit: "1,0", GPULayers: 999}
		if p.dflash {
			cfg.SpecType, cfg.DraftModelPath, cfg.DraftMax = "draft-dflash", "/m/dflash.gguf", 16
		}
		b := vramBreakdownOn(&rocmCoefficients, &museGlimmer, &cfg, 1, 32624.0/1024, 13560)
		got, want := b.Compute+b.IndexerScratch, p.mib/1024
		// 0.05 below at most: what the overhead allowance covers in the
		// total, as the corpus's term check allows its noise.
		if got < want-0.05 || got > want+0.4 {
			t.Errorf("ctx %d ub %d %s dflash %v: compute estimated %.2f GiB, llama.cpp reserved %.2f", p.ctx, p.ub, p.kv, p.dflash, got, want)
		}
	}
}

// The f16 copy of a quantized cache is one full-attention layer's, which
// the parser records apart: a sliding-window layer is narrower, and the
// average over every layer was a quarter of Muse Glimmer's.
func TestParseRecordsTheWidestFullLayer(t *testing.T) {
	var b gguftest.Builder
	b.String("general.architecture", "gemma4")
	b.Uint32("gemma4.block_count", 4)
	b.Uint32("gemma4.embedding_length", 512)
	b.Uint32("gemma4.attention.head_count", 8)
	b.Uint32("gemma4.attention.head_count_kv", 2)
	b.Uint32("gemma4.attention.key_length", 512)
	b.Uint32("gemma4.attention.value_length", 512)
	b.Uint32("gemma4.attention.key_length_swa", 256)
	b.Uint32("gemma4.attention.value_length_swa", 256)
	b.Uint32("gemma4.attention.sliding_window", 1024)
	b.Int32Array("gemma4.attention.sliding_window_pattern", []int32{1, 1, 1, 0})
	meta, err := ParseGGUFMeta(b.WriteFile(t, filepath.Join(t.TempDir(), "swa.gguf")))
	if err != nil {
		t.Fatal(err)
	}
	if meta.KVFullLayerWidth != 2*(512+512) {
		t.Errorf("KVFullLayerWidth = %d, want %d (the one full layer)", meta.KVFullLayerWidth, 2*(512+512))
	}
	if meta.KVFullPerTok != 2048 || meta.KVSWAPerTok != 3*2*(256+256) {
		t.Errorf("KVFullPerTok = %d, KVSWAPerTok = %d; want 2048 and 3072", meta.KVFullPerTok, meta.KVSWAPerTok)
	}
}

// A record from before version 21 has no width and keeps the average.
func TestQuantKVScratchWithoutWidthKeepsTheAverage(t *testing.T) {
	old := museGlimmer
	old.KVFullLayerWidth = 0
	cfg := ModelConfig{ContextSize: 1048576, UBatchSize: 512, KVCacheQuant: "q8_0", GPUAssign: "custom", TensorSplit: "1,0"}
	withW := vramBreakdownOn(&rocmCoefficients, &museGlimmer, &cfg, 1, 0, 13560).Compute
	without := vramBreakdownOn(&rocmCoefficients, &old, &cfg, 1, 0, 13560).Compute
	// (512 - 6656/52) values a position at f16 over 1M positions: 0.75 GiB.
	if d := withW - without; d < 0.74 || d > 0.76 {
		t.Errorf("the width adds %.3f GiB at 1M, want 0.75", d)
	}
}
