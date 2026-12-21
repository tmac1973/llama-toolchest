package models

import (
	"path/filepath"
	"testing"

	"github.com/tmac1973/llama-toolchest/internal/testutil/gguftest"
)

// museGlimmer is Muse Glimmer 1.5 30B UD-Q4_K_XL as parser version 22
// records it: 52 attention layers, 13 of them full-attention, 512 values
// wide with 128-value heads, the rest a 2048-token window.
var museGlimmer = Model{Arch: "muse-glimmer", SizeBytes: 15686273120, TokenEmbdBytes: 756467712, OutputBytes: 756467712,
	NLayers: 52, AttnLayers: 52, NEmbd: 6656, NHead: 32, NKVHead: 2, KVFullPerTok: 6656, KVSWAPerTok: 19968,
	KVFullLayerWidth: 512, KVFullKeyLength: 128, FFNLength: 19968, SlidingWindow: 2048, VocabSize: 202048, ContextLength: 1048576}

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
	b.Uint32("gemma4.feed_forward_length", 2048)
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
	if meta.KVFullKeyLength != 512 || meta.FFNLength != 2048 {
		t.Errorf("KVFullKeyLength = %d, FFNLength = %d; want 512 and 2048", meta.KVFullKeyLength, meta.FFNLength)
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

// gemma4_12b is Gemma 4 12B UD-Q6_K_XL: 48 layers, every sixth one
// full-attention with one 512-value head, the rest a 1024-token window.
var gemma4_12b = Model{Arch: "gemma4", NLayers: 48, AttnLayers: 48, NEmbd: 3840, NHead: 16, NKVHead: 8,
	KVFullPerTok: 8192, KVSWAPerTok: 163840, KVFullLayerWidth: 1024, KVFullKeyLength: 512, FFNLength: 15360,
	SlidingWindow: 1024, ContextLength: 262144}

// One R9700 (asmodean, b13560-rocm, 2026-12-21), every layer on GPU 0:
// the compute buffers llama.cpp reserved. Gemma 4's 512-value heads read
// a q8_0 cache as it is (245.0 MiB at 131,072 with f16, 245.5 with
// q8_0), and both models' activations follow their feed-forward width at
// a 2,048 micro-batch, where the coefficient alone was 0.25 GiB short on
// Muse Glimmer.
func TestSlidingWindowComputeOnOneR9700(t *testing.T) {
	for _, c := range []struct {
		name    string
		m       *Model
		ctx, ub int
		kv      string
		mib     float64
	}{
		{"Gemma 4 131K f16", &gemma4_12b, 131072, 512, "", 245.02},
		{"Gemma 4 131K q8_0", &gemma4_12b, 131072, 512, "q8_0", 245.52},
		{"Gemma 4 262K q8_0", &gemma4_12b, 262144, 512, "q8_0", 373.52},
		{"Gemma 4 131K ub2048 q8_0", &gemma4_12b, 131072, 2048, "q8_0", 988.08},
		{"Muse 32K ub2048", &museGlimmer, 32768, 2048, "", 792.13},
		{"Muse 131K ub2048", &museGlimmer, 131072, 2048, "", 1176.13},
		{"Muse 131K ub2048 q8_0", &museGlimmer, 131072, 2048, "q8_0", 1176.13},
		{"Muse 262K ub2048", &museGlimmer, 262144, 2048, "", 1688.13},
		{"Muse 131K ub1024", &museGlimmer, 131072, 1024, "", 586.09},
		{"Muse 1M", &museGlimmer, 1048576, 512, "", 1188.57},
	} {
		cfg := ModelConfig{ContextSize: c.ctx, UBatchSize: c.ub, KVCacheQuant: c.kv, GPUAssign: "custom", TensorSplit: "1,0"}
		got := vramBreakdownOn(&rocmCoefficients, c.m, &cfg, 1, 0, 13560).Compute
		real := c.mib / 1024
		// Never short by more than 0.05 GiB, and with q8_0 at a large
		// micro-batch over by the f16 copy, which the activations hide.
		if got < real-0.05 || got > real+0.2 {
			t.Errorf("%s: compute %.3f GiB, reserved %.3f", c.name, got, real)
		}
	}
}

// CUDA's kernels need the f16 copy at every head size, so there the
// copy is still counted.
func TestWideHeadsKeepTheCopyOnCUDA(t *testing.T) {
	cfg := ModelConfig{ContextSize: 131072, UBatchSize: 512, KVCacheQuant: "q8_0", GPUAssign: "custom", TensorSplit: "1,0"}
	f16 := cfg
	f16.KVCacheQuant = ""
	d := vramBreakdownOn(&cudaCoefficients, &gemma4_12b, &cfg, 1, 0, 0).Compute -
		vramBreakdownOn(&cudaCoefficients, &gemma4_12b, &f16, 1, 0, 0).Compute
	if d < 0.24 || d > 0.26 {
		t.Errorf("q8_0 adds %.3f GiB on CUDA, want 0.25 (1024 values at f16 over 131,072)", d)
	}
}

// Mixture-of-experts and older records keep the coefficient.
func TestDenseActivationsOnlyForDenseRecords(t *testing.T) {
	moe := museGlimmer
	moe.ExpertLayers = 40
	old := museGlimmer
	old.FFNLength = 0
	if denseActivationsPerUB(&moe) != 0 || denseActivationsPerUB(&old) != 0 {
		t.Error("a mixture-of-experts or pre-22 record got the dense floor")
	}
}

// Muse Glimmer 1.5's DFlash drafter caches its own five layers over a
// 2,048-token window, read from its file: 170 MiB at 131,072 tokens on
// one R9700 (b13560), where the model's layers gave 64.
func TestDFlashDraftCacheFromItsFile(t *testing.T) {
	var b gguftest.Builder
	b.String("general.architecture", "dflash")
	b.Uint32("dflash.block_count", 5)
	b.Uint32("dflash.embedding_length", 6656)
	b.Uint32("dflash.attention.head_count", 32)
	b.Uint32("dflash.attention.head_count_kv", 8)
	b.Uint32("dflash.attention.key_length", 128)
	b.Uint32("dflash.attention.value_length", 128)
	b.Uint32("dflash.attention.sliding_window", 2048)
	b.Int32Array("dflash.attention.sliding_window_pattern", []int32{1, 1, 1, 1, 1})
	cfg := ModelConfig{ContextSize: 131072, SpecType: "draft-dflash", KVCacheQuant: "q8_0",
		DraftModelPath: b.WriteFile(t, filepath.Join(t.TempDir(), "dflash.gguf"))}
	got := SpecKVCacheGB(&museGlimmer, &cfg, 131072) * 1024
	if got < 169 || got > 171 {
		t.Errorf("drafter cache %.1f MiB, want 170", got)
	}
	cfg.DraftModelPath = filepath.Join(t.TempDir(), "missing.gguf")
	if got := SpecKVCacheGB(&museGlimmer, &cfg, 131072) * 1024; got < 63 || got > 65 {
		t.Errorf("without the file: %.1f MiB, want the model's 64", got)
	}
}
