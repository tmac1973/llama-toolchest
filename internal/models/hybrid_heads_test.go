package models

import (
	"math"
	"path/filepath"
	"testing"

	"github.com/tmac1973/llama-toolchest/internal/testutil/gguftest"
)

// The head-count arrays of the two models measured on asmodean (2x R9700,
// b13560-rocm, 2026-12-21): NemoChonk-Nano-95B-A7B has attention on 8 of
// its 40 layers, Nemotron Cascade 3 30B-A3B on 6 of its 52. Neither file
// has attention.recurrent_layers or full_attention_interval.
var (
	nemoChonkKV = []int32{0, 0, 0, 1, 0, 0, 0, 1, 0, 0, 0, 0, 1, 0, 0, 0, 0, 1, 0, 0, 0, 0, 1, 0, 0, 0, 0, 1, 0, 0, 0, 0, 1, 0, 0, 0, 1, 0, 0, 0}
	nemoChonkFF = []int32{12288, 12288, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 12288, 12288}
	cascadeKV   = []int32{0, 0, 0, 0, 0, 2, 0, 0, 0, 0, 0, 0, 2, 0, 0, 0, 0, 0, 0, 2, 0, 0, 0, 0, 0, 0, 2, 0, 0, 0, 0, 0, 0, 2, 0, 0, 0, 0, 0, 0, 0, 0, 2, 0, 0, 0, 0, 0, 0, 0, 0, 0}
	cascadeFF   = []int32{0, 1856, 0, 1856, 0, 0, 1856, 0, 1856, 0, 1856, 0, 0, 1856, 0, 1856, 0, 1856, 0, 0, 1856, 0, 1856, 0, 1856, 0, 0, 1856, 0, 1856, 0, 1856, 0, 0, 1856, 0, 1856, 0, 1856, 0, 1856, 0, 0, 1856, 0, 1856, 0, 1856, 0, 1856, 0, 1856}
)

// writeHeadsGGUF writes the keys of a hybrid that marks its layers only by
// a per-layer head_count_kv, as NemoChonk and Nemotron-H do.
func writeHeadsGGUF(t *testing.T, arch string, kv, ff []int32, keyLen, conv, state, groups, inner, gate int) string {
	t.Helper()
	var b gguftest.Builder
	b.String("general.architecture", arch)
	b.Uint32(arch+".block_count", uint32(len(kv)))
	b.Uint32(arch+".embedding_length", 3072)
	b.Uint32(arch+".attention.head_count", 16)
	b.Int32Array(arch+".attention.head_count_kv", kv)
	b.Int32Array(arch+".feed_forward_length", ff)
	b.Uint32(arch+".attention.key_length", uint32(keyLen))
	b.Uint32(arch+".attention.value_length", uint32(keyLen))
	b.Uint32(arch+".ssm.conv_kernel", uint32(conv))
	b.Uint32(arch+".ssm.state_size", uint32(state))
	b.Uint32(arch+".ssm.group_count", uint32(groups))
	b.Uint32(arch+".ssm.inner_size", uint32(inner))
	b.Uint32(arch+".ssm.time_step_rank", uint32(gate))
	return b.WriteFile(t, filepath.Join(t.TempDir(), arch+".gguf"))
}

func mib(b int64) float64 { return float64(b) / (1 << 20) }

// NemoChonk: every layer without KV heads is recurrent, its state uses
// three Householder steps, and with three MTP tokens llama.cpp printed
// "RS buffer size = 286.03 MiB (4 cells, 40 layers, 4 seqs 3 rs_seq
// replay)": 216.75 MiB of state and 4 x 4 pending tokens.
func TestNemoChonkLayersFromHeadCounts(t *testing.T) {
	meta, err := ParseGGUFMeta(writeHeadsGGUF(t, "nemochonk", nemoChonkKV, nemoChonkFF, 256, 4, 128, 24, 1536, 24))
	if err != nil {
		t.Fatal(err)
	}
	if meta.AttnLayers != 8 {
		t.Errorf("AttnLayers = %d, want 8", meta.AttnLayers)
	}
	if want := []int{3, 7, 12, 17, 22, 27, 32, 36}; len(meta.KVLayers) != len(want) {
		t.Errorf("KVLayers = %v, want %v", meta.KVLayers, want)
	}
	if meta.KVFullPerTok != 8*512 {
		t.Errorf("KVFullPerTok = %d, want %d", meta.KVFullPerTok, 8*512)
	}
	state, perTok := mib(meta.RecurrentStateBytes), mib(meta.RecurrentReplayTokenBytes)
	if math.Abs(state-54.19) > 0.01 {
		t.Errorf("state = %.2f MiB a conversation, want 54.19", state)
	}
	if got := 4 * (state + 4*perTok); math.Abs(got-286.03) > 0.05 {
		t.Errorf("four conversations with replay = %.2f MiB, want 286.03", got)
	}
}

// Nemotron-H keeps its MLP and MoE blocks as layers with no heads, which
// are not recurrent: only a layer with neither heads nor a feed-forward
// part is. Cascade 3 has 23 Mamba-2 layers, and four conversations held
// 0.19 GiB of state on asmodean.
func TestNemotronHLayersFromHeadCounts(t *testing.T) {
	meta, err := ParseGGUFMeta(writeHeadsGGUF(t, "nemotron_h_moe", cascadeKV, cascadeFF, 128, 4, 128, 8, 4096, 64))
	if err != nil {
		t.Fatal(err)
	}
	if meta.AttnLayers != 6 {
		t.Errorf("AttnLayers = %d, want 6", meta.AttnLayers)
	}
	if meta.KVFullPerTok != 6*2*256 {
		t.Errorf("KVFullPerTok = %d, want %d", meta.KVFullPerTok, 6*2*256)
	}
	// 23 layers of 128x4096 + 3x(4096 + 2x8x128) f32 values.
	if want := int64(23 * (128*4096 + 3*(4096+2*8*128)) * 4); meta.RecurrentStateBytes != want {
		t.Errorf("RecurrentStateBytes = %d, want %d", meta.RecurrentStateBytes, want)
	}
	if got := 4 * mib(meta.RecurrentStateBytes) / 1024; math.Abs(got-0.19) > 0.01 {
		t.Errorf("four conversations = %.3f GiB, want 0.19", got)
	}
}

func TestRecurrentFromHeads(t *testing.T) {
	if got := recurrentFromHeads("gemma4", []int{8, 8, 4, 8}, nil); got != nil {
		t.Errorf("no zero heads: got %v, want nil", got)
	}
	if got := recurrentFromHeads("x", nil, nil); got != nil {
		t.Errorf("no array: got %v, want nil", got)
	}
	got := recurrentFromHeads("nemotron_h", []int{0, 0, 2, 0}, []int{0, 1856, 0, 0})
	if want := []bool{true, false, false, true}; len(got) != 4 || got[0] != want[0] || got[1] != want[1] || got[2] != want[2] || got[3] != want[3] {
		t.Errorf("nemotron_h: got %v, want %v", got, want)
	}
	got = recurrentFromHeads("nemochonk", []int{0, 0, 1}, []int{12288, 0, 0})
	if len(got) != 3 || !got[0] || !got[1] || got[2] {
		t.Errorf("nemochonk: got %v, want [true true false]", got)
	}
}

// A separate MTP head is one block of draft cache: NemoChonk's held
// 1024 MiB at 1M tokens, f16.
func TestSeparateMTPHeadIsOneLayer(t *testing.T) {
	m := &Model{NLayers: 40, AttnLayers: 8, KVFullPerTok: 8 * 512}
	cfg := &ModelConfig{SpecType: "draft-mtp", MtpPath: "/x/mtp.gguf"}
	if got := SpecKVCacheGB(m, cfg, 1048576); math.Abs(got-1.0) > 0.001 {
		t.Errorf("SpecKVCacheGB = %.3f GiB, want 1.000", got)
	}
}

// A model whose head-less layers are not recurrent by the ssm.* keys (an
// LFM-style short-convolution model) keeps counting them as before.
func TestHeadlessLayersWithoutSSMUnchanged(t *testing.T) {
	var b gguftest.Builder
	b.String("general.architecture", "lfm3")
	b.Uint32("lfm3.block_count", 4)
	b.Uint32("lfm3.embedding_length", 512)
	b.Uint32("lfm3.attention.head_count", 8)
	b.Int32Array("lfm3.attention.head_count_kv", []int32{0, 2, 0, 2})
	meta, err := ParseGGUFMeta(b.WriteFile(t, filepath.Join(t.TempDir(), "lfm.gguf")))
	if err != nil {
		t.Fatal(err)
	}
	if meta.AttnLayers != 4 || meta.RecurrentStateBytes != 0 {
		t.Errorf("AttnLayers = %d, RecurrentStateBytes = %d; want 4 and 0", meta.AttnLayers, meta.RecurrentStateBytes)
	}
}
