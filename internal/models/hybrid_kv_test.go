package models

import (
	"fmt"
	"math"
	"os"
	"path/filepath"
	"testing"

	"github.com/tmac1973/llama-toolchest/internal/testutil/gguftest"
)

// writeHybridGGUF builds a minimal GGUF carrying the hparams the KV
// scaling needs plus full_attention_interval and a small recurrent state
// (ssm.*), so the backfill has a real file to re-parse.
func writeHybridGGUF(t *testing.T, dir, name string, layers, interval, kvHeads, headDim int) string {
	t.Helper()
	var b gguftest.Builder
	b.String("general.architecture", "hyb")
	b.Uint32("hyb.block_count", uint32(layers))
	b.Uint32("hyb.embedding_length", uint32(kvHeads*headDim))
	b.Uint32("hyb.attention.head_count", uint32(kvHeads))
	b.Uint32("hyb.attention.head_count_kv", uint32(kvHeads))
	b.Uint32("hyb.attention.key_length", uint32(headDim))
	b.Uint32("hyb.attention.value_length", uint32(headDim))
	b.Uint32("hyb.full_attention_interval", uint32(interval))
	b.Uint32("hyb.ssm.conv_kernel", 4)
	b.Uint32("hyb.ssm.state_size", 16)
	b.Uint32("hyb.ssm.group_count", 2)
	b.Uint32("hyb.ssm.inner_size", 64)
	b.Uint32("hyb.ssm.time_step_rank", 4)
	return b.WriteFile(t, filepath.Join(dir, name))
}

// A hybrid model interleaves recurrent (linear-attention) layers, which
// hold no KV cache. Counting them made the estimate too large by the
// full-attention interval — four times over on both Qwen hybrids measured.
//
// Both cases below are pinned to hardware. The predicted cache is compared
// against what llama.cpp actually allocated, read from its own buffer
// report at verbosity 4 (see plan/ple-vram-findings.md).
func TestHybridKVExcludesRecurrentLayers(t *testing.T) {
	tests := []struct {
		name        string
		layers      int
		kvHeads     int
		headDim     int
		interval    int
		ctx         int
		quant       string
		measuredGiB float64 // summed across the cards llama.cpp reported
	}{
		// Qwen3.8-27B: 65 layers, interval 4, key/value_length 256, f16 cache.
		// llama.cpp allocated 4.00 GiB per card across 4 cards.
		{"qwen35 27B", 65, 4, 256, 4, 262144, "", 16.00},
		// Qwen3.8-Flash-Next: 48 layers, interval 4, q8_0 cache.
		// 816 MiB per card across 4 cards = 3.19 GiB.
		{"qwen4exp Flash-Next", 48, 2, 256, 4, 262144, "q8_0", 3.19},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			meta := &GGUFMeta{NLayers: tt.layers, NEmbd: tt.kvHeads * tt.headDim, NHead: tt.kvHeads}
			computeKVScaling(meta, tt.kvHeads, nil, tt.headDim, tt.headDim, 0, 0, 0, nil, tt.interval, nil)

			m := &Model{NLayers: tt.layers, NEmbd: meta.NEmbd, NKVHead: meta.NKVHead,
				KVFullPerTok: meta.KVFullPerTok, KVSWAPerTok: meta.KVSWAPerTok}
			got := m.KVCacheGB(tt.ctx, tt.quant)
			if math.Abs(got-tt.measuredGiB) > 0.35 {
				t.Errorf("KV cache = %.2f GiB, llama.cpp allocated %.2f", got, tt.measuredGiB)
			}

			// And confirm the old behaviour would have been badly wrong,
			// so this test fails if the exclusion is ever dropped.
			all := &GGUFMeta{NLayers: tt.layers, NEmbd: meta.NEmbd, NHead: tt.kvHeads}
			computeKVScaling(all, tt.kvHeads, nil, tt.headDim, tt.headDim, 0, 0, 0, nil, 0, nil)
			if all.KVFullPerTok <= meta.KVFullPerTok {
				t.Fatal("counting every layer did not produce a larger cache; the fixture is wrong")
			}
			if ratio := float64(all.KVFullPerTok) / float64(meta.KVFullPerTok); math.Abs(ratio-float64(tt.interval)) > 0.3 {
				t.Errorf("over-count ratio %.2f, want about the interval %d", ratio, tt.interval)
			}
		})
	}
}

// The MTP layers at the end of the block count hold their cache in the
// draft context, so the model's own KV factors leave them out. A file
// that marks its MTP block as attending in attention.recurrent_layers
// (ThinkingCap-Qwen3.8-27B does) counted 17 layers where llama.cpp
// allocates 16.
func TestKVScalingLeavesOutTheMTPLayers(t *testing.T) {
	recurrent := make([]bool, 65)
	for il := range recurrent {
		recurrent[il] = (il+1)%4 != 0
	}
	recurrent[64] = false // the MTP block

	meta := &GGUFMeta{NLayers: 65, NEmbd: 5120, NHead: 24, NextNPredictLayers: 1}
	computeKVScaling(meta, 4, nil, 256, 256, 0, 0, 0, nil, 4, recurrent)
	if meta.AttnLayers != 16 || meta.KVFullPerTok != 16*4*512 {
		t.Errorf("attention layers %d, KV per token %d; want 16 and %d", meta.AttnLayers, meta.KVFullPerTok, 16*4*512)
	}
	// The layers that hold the cache, every fourth, without the MTP block.
	if len(meta.KVLayers) != 16 || meta.KVLayers[0] != 3 || meta.KVLayers[15] != 63 {
		t.Errorf("KV layers %v, want 3, 7, ... 63", meta.KVLayers)
	}

	// Without MTP layers the last block is part of the trunk.
	plain := &GGUFMeta{NLayers: 65, NEmbd: 5120, NHead: 24}
	computeKVScaling(plain, 4, nil, 256, 256, 0, 0, 0, nil, 4, recurrent)
	if plain.AttnLayers != 17 {
		t.Errorf("attention layers %d without MTP, want 17", plain.AttnLayers)
	}
}

// An explicit array wins over the interval, matching llama.cpp's own
// precedence.
func TestRecurrentLayerArrayTakesPrecedence(t *testing.T) {
	// Interval 4 would make layers 0,1,2 recurrent; the array says otherwise.
	arr := []bool{false, false, false, true}
	for il, wantRecr := range arr {
		if got := isRecurrentLayer(il, 4, arr); got != wantRecr {
			t.Errorf("layer %d: recurrent = %v, want %v", il, got, wantRecr)
		}
	}
}

// A model with neither key is not hybrid: every layer attends, and the
// estimate must be exactly what it was before.
func TestNonHybridUnaffected(t *testing.T) {
	meta := &GGUFMeta{NLayers: 32, NEmbd: 4096, NHead: 32}
	computeKVScaling(meta, 8, nil, 128, 128, 0, 0, 0, nil, 0, nil)
	want := 32 * 8 * (128 + 128)
	if meta.KVFullPerTok != want {
		t.Errorf("KVFullPerTok = %d, want %d — a non-hybrid model must be untouched", meta.KVFullPerTok, want)
	}
	for il := 0; il < 32; il++ {
		if isRecurrentLayer(il, 0, nil) {
			t.Fatalf("layer %d treated as recurrent without either key", il)
		}
	}
}

// The correction is worthless if it cannot reach a model already in the
// registry, and those records cannot be spotted by their values: the old
// factors are non-zero and plausible, just too large. Keyed on a flag
// instead — the same mistake as the per-layer embedding backfill, which
// went unnoticed because the value it wrote was also merely absent.
func TestBackfillCorrectsStaleHybridKV(t *testing.T) {
	dir := t.TempDir()
	cfgDir := filepath.Join(dir, "config")
	modelsDir := filepath.Join(dir, "models")
	for _, d := range []string{cfgDir, modelsDir} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	path := writeHybridGGUF(t, modelsDir, "hybrid.gguf", 8, 4, 2, 256)

	// A record as an older build wrote it: every layer counted.
	const stale = 8 * 2 * (256 + 256)
	raw := fmt.Sprintf(`{"models":{"h":{"id":"h","filename":"hybrid.gguf","file_path":%q,`+
		`"n_layers":8,"n_embd":512,"n_head":2,"kv_full_per_tok":%d}}}`, path, stale)
	if err := os.WriteFile(filepath.Join(cfgDir, "models.json"), []byte(raw), 0o644); err != nil {
		t.Fatal(err)
	}

	r := NewRegistry(dir, modelsDir)
	r.BackfillGGUFMeta()

	m, err := r.Get("h")
	if err != nil {
		t.Fatal(err)
	}
	if m.GGUFMetaVersion != GGUFMetaVersion {
		t.Error("version not recorded — the model would be re-parsed at every startup")
	}
	// Interval 4 over 8 layers leaves 2 attending.
	if want := 2 * 2 * (256 + 256); m.KVFullPerTok != want {
		t.Errorf("KVFullPerTok = %d, want %d (stale value was %d)", m.KVFullPerTok, want, stale)
	}
}

// The recurrent state for one conversation, against llama.cpp's own
// buffer report on compute2 (llama_memory_recurrent: size = ..., at
// -lv 4, one conversation). Both files carry one MTP layer, which
// llama.cpp leaves out of the state.
func TestRecurrentStateBytesMatchesLlamaCpp(t *testing.T) {
	tests := []struct {
		name          string
		layers, inner int
		measuredMiB   float64
	}{
		{"Qwen3.8-9B", 33 - 1, 4096, 50.25},
		{"Qwen3.8-27B", 65 - 1, 6144, 149.62},
	}
	for _, tt := range tests {
		got := float64(recurrentStateBytes(tt.layers, 4, nil, ssmShape{conv: 4, state: 128, groups: 16, inner: tt.inner})) / (1 << 20)
		if math.Abs(got-tt.measuredMiB) > 0.01 {
			t.Errorf("%s: %.2f MiB, llama.cpp allocated %.2f", tt.name, got, tt.measuredMiB)
		}
	}
	if got := recurrentStateBytes(32, 0, nil, ssmShape{conv: 4, state: 128, groups: 16, inner: 4096}); got != 0 {
		t.Errorf("no recurrent layers: %d bytes, want 0", got)
	}
	if got := recurrentStateBytes(32, 4, nil, ssmShape{conv: 0, state: 0, groups: 0, inner: 0}); got != 0 {
		t.Errorf("no ssm keys: %d bytes, want 0", got)
	}
}

// The parser reads the ssm.* keys into the per-conversation state size.
func TestParseReadsRecurrentState(t *testing.T) {
	path := writeHybridGGUF(t, t.TempDir(), "h.gguf", 8, 4, 2, 256)
	meta, err := ParseGGUFMeta(path)
	if err != nil {
		t.Fatal(err)
	}
	// Six recurrent layers of 16x64 + 3x(64 + 2x2x16) f32 values.
	if want := int64(6 * (16*64 + 3*(64+2*2*16)) * 4); meta.RecurrentStateBytes != want {
		t.Errorf("RecurrentStateBytes = %d, want %d", meta.RecurrentStateBytes, want)
	}
	// And per pending token: 2x64 + 3x2x16 + 2x4 f32 values a layer.
	if want := int64(6 * (2*64 + 3*2*16 + 2*4) * 4); meta.RecurrentReplayTokenBytes != want {
		t.Errorf("RecurrentReplayTokenBytes = %d, want %d", meta.RecurrentReplayTokenBytes, want)
	}
}

// What replay keeps, against upstream's report in
// ggml-org/llama.cpp#31669: Qwen3.8-27B Q8_0 at n_rs_seq 3, 7 and 15
// holds 163.2, 176.8 and 203.9 MiB a conversation.
func TestReplayBytesMatchUpstream(t *testing.T) {
	state := float64(recurrentStateBytes(64, 4, nil, ssmShape{conv: 4, state: 128, groups: 16, inner: 6144})) / (1 << 20)
	perToken := float64(recurrentReplayTokenBytes(64, 4, nil, ssmShape{state: 128, groups: 16, inner: 6144, gateHeads: 48})) / (1 << 20)
	for _, tt := range []struct {
		rows int
		mib  float64
	}{{3, 163.2}, {7, 176.8}, {15, 203.9}} {
		if got := state + perToken*float64(tt.rows+1); math.Abs(got-tt.mib) > 0.1 {
			t.Errorf("n_rs_seq %d: %.1f MiB, upstream %.1f", tt.rows, got, tt.mib)
		}
	}
	// And against llama.cpp's own buffer report on compute2 (v1.1.0,
	// Qwen3.5-9B with built-in MTP, one conversation): 55.52 MiB at
	// --spec-draft-n-max 3 and 60.80 MiB at 7. v1.0.0 allocated 201.00
	// and 402.00 MiB, four and eight times the 50.25 MiB state.
	state9 := float64(recurrentStateBytes(32, 4, nil, ssmShape{conv: 4, state: 128, groups: 16, inner: 4096})) / (1 << 20)
	perToken9 := float64(recurrentReplayTokenBytes(32, 4, nil, ssmShape{state: 128, groups: 16, inner: 4096, gateHeads: 32})) / (1 << 20)
	for _, tt := range []struct {
		rows int
		mib  float64
	}{{3, 55.52}, {7, 60.80}} {
		if got := state9 + perToken9*float64(tt.rows+1); math.Abs(got-tt.mib) > 0.01 {
			t.Errorf("9B, n_rs_seq %d: %.2f MiB, llama.cpp allocated %.2f", tt.rows, got, tt.mib)
		}
	}
	if got := recurrentReplayTokenBytes(32, 4, nil, ssmShape{state: 0, groups: 0, inner: 0, gateHeads: 0}); got != 0 {
		t.Errorf("no ssm keys: %d bytes, want 0", got)
	}
}

// The extra recurrent memory for speculative decoding follows the build:
// a state copy per draft token before b12676, the pending tokens' inputs
// from it on the architectures llama.cpp replays.
func TestDraftRecurrentFollowsTheBuild(t *testing.T) {
	const perSeq = 1.0
	replay := &Model{Arch: "qwen35", RecurrentReplayTokenBytes: 1 << 24} // 1/64 GiB
	other := &Model{Arch: "nemotron_h", RecurrentReplayTokenBytes: 1 << 24}
	mtp := &ModelConfig{SpecType: "draft-mtp", DraftMax: 3}
	tests := []struct {
		name    string
		m       *Model
		cfg     *ModelConfig
		version int
		want    float64
	}{
		{"snapshots before b12676", replay, mtp, versionGDNReplay - 1, 3},
		{"replay from b12676", replay, mtp, versionGDNReplay, 4.0 / 64},
		{"unknown build is current", replay, mtp, 0, 4.0 / 64},
		{"other architectures keep snapshots", other, mtp, versionGDNReplay, 3},
		{"default draft length", replay, &ModelConfig{SpecType: "draft-mtp"}, versionGDNReplay - 1, specDraftTokens},
		{"a draft model keeps no rows", replay, &ModelConfig{SpecType: "draft", DraftMax: 3}, versionGDNReplay - 1, 0},
		{"no speculative decoding", replay, &ModelConfig{}, versionGDNReplay, 0},
		{"record without replay bytes", &Model{Arch: "qwen35"}, mtp, versionGDNReplay, 4 * replayTokenShare},
	}
	for _, tt := range tests {
		if got := draftRecurrentGiB(tt.m, tt.cfg, perSeq, tt.version); math.Abs(got-tt.want) > 1e-9 {
			t.Errorf("%s: %.4f GiB, want %.4f", tt.name, got, tt.want)
		}
	}
}

// SetVRAMBuild's version reaches the estimate.
func TestEstimateUsesTheBuildVersion(t *testing.T) {
	defer SetVRAMBuild(Target{})
	m := &Model{Arch: "qwen35", NLayers: 65, AttnLayers: 16, RecurrentStateBytes: 156893184,
		RecurrentReplayTokenBytes: recurrentReplayTokenBytes(64, 4, nil, ssmShape{state: 128, groups: 16, inner: 6144, gateHeads: 48})}
	cfg := &ModelConfig{ContextSize: 8192, Parallel: 1, SpecType: "draft-mtp", DraftMax: 3}
	at := func(version int) float64 {
		SetVRAMBuild(Target{Backend: "cuda", Version: version})
		return VRAMBreakdownForConfigOn(m, cfg, 1).Recurrent * 1024
	}
	if old, replay := at(versionGDNReplay-1), at(versionGDNReplay); math.Abs(old-598.5) > 0.1 || math.Abs(replay-163.2) > 0.1 {
		t.Errorf("recurrent %.1f MiB before b12676 and %.1f from it, want 598.5 and 163.2", old, replay)
	}
}

// llama.cpp keeps a recurrent state for every conversation, so the
// estimate grows with Parallel. It used to be one fixed figure, right only
// at llama.cpp's default of four.
func TestRecurrentEstimateScalesWithConversations(t *testing.T) {
	m := &Model{NLayers: 65, AttnLayers: 16, RecurrentStateBytes: 156893184} // Qwen3.8-27B
	at := func(parallel int) float64 {
		return vramBreakdownWith(&cudaCoefficients, m, &ModelConfig{ContextSize: 8192, Parallel: parallel}, 1).Recurrent
	}
	perSeq := BytesToGiB(m.RecurrentStateBytes)
	for _, tt := range []struct{ parallel, seqs int }{{0, 4}, {1, 1}, {4, 4}, {8, 8}} {
		if got, want := at(tt.parallel), perSeq*float64(tt.seqs); math.Abs(got-want) > 1e-9 {
			t.Errorf("Parallel %d: %.3f GiB, want %.3f", tt.parallel, got, want)
		}
	}
	// A record without the state size falls back to the per-layer figure,
	// which was measured at four conversations and so is unchanged there.
	old := &Model{NLayers: 65, AttnLayers: 17}
	got := vramBreakdownWith(&cudaCoefficients, old, &ModelConfig{ContextSize: 8192}, 1).Recurrent
	if want := 48 * 0.0125; math.Abs(got-want) > 1e-9 {
		t.Errorf("fallback at four conversations: %.3f GiB, want %.3f", got, want)
	}
}

// A plain model, every layer attending, records no KV layer list: nil
// means all of them.
func TestKVLayersOnlyOnHybrids(t *testing.T) {
	meta := &GGUFMeta{NLayers: 32, NEmbd: 4096, NHead: 32}
	computeKVScaling(meta, 8, nil, 128, 128, 0, 0, 0, nil, 0, nil)
	if meta.KVLayers != nil {
		t.Errorf("KV layers %v on a plain model, want nil", meta.KVLayers)
	}
}
