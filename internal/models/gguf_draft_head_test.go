package models

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/tmac1973/llama-toolchest/internal/testutil/gguftest"
)

// writeHeadGGUF builds a minimal GGUF v3 with an architecture, optional
// uint32 keys and a tensor-info block with the given tensor names: enough
// for DraftHeadKind, which reads the architecture, the lilicorr.* keys
// and whether the Markov head tensor is present.
func writeHeadGGUF(t *testing.T, arch string, keys map[string]uint32, tensorNames []string) string {
	t.Helper()
	var b gguftest.Builder
	b.String("general.architecture", arch)
	for k, v := range keys {
		b.Uint32(k, v)
	}
	for i, name := range tensorNames {
		b.Tensor(name, []uint64{8, 16}, gguftest.F32, uint64(i*512))
	}
	b.Data(512*len(tensorNames) + 512)
	return b.WriteFile(t, filepath.Join(t.TempDir(), "head.gguf"))
}

// The kinds are told apart the way llama.cpp tells them apart: by the
// architecture, then by the Markov head (DSpark), the selector (DFlash2)
// or the lilicorr.* keys (LiliCorr) on a "dflash" file, in that order.
func TestDraftHeadKind(t *testing.T) {
	tests := []struct {
		name    string
		arch    string
		keys    map[string]uint32
		tensors []string
		want    string
	}{
		{"eagle3", "eagle3", nil, []string{"fc.weight"}, "eagle3"},
		{"plain dflash", "dflash", nil, []string{"fc.weight"}, "dflash"},
		{"dspark", "dflash", nil, []string{"fc.weight", "markov_w1.weight"}, "dspark"},
		{"lilicorr", "dflash", map[string]uint32{"lilicorr.candidate_topk": 8}, []string{"fc.weight", "lilicorr.token_proj.weight"}, "lilicorr"},
		{"dflash2", "dflash", nil, []string{"fc.weight", "selector_hidden.weight", "selector_predecessor.weight"}, "dflash2"},
		{"markov wins over selector", "dflash", nil, []string{"markov_w1.weight", "selector_hidden.weight"}, "dspark"},
		{"selector wins over lilicorr", "dflash", map[string]uint32{"lilicorr.candidate_topk": 8}, []string{"selector_hidden.weight"}, "dflash2"},
		{"chat model", "qwen3", nil, []string{"blk.0.attn_q.weight"}, ""},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			meta, err := ParseGGUFMeta(writeHeadGGUF(t, tc.arch, tc.keys, tc.tensors))
			if err != nil {
				t.Fatalf("ParseGGUFMeta: %v", err)
			}
			if got := meta.DraftHeadKind(); got != tc.want {
				t.Errorf("DraftHeadKind() = %q, want %q", got, tc.want)
			}
		})
	}
}

// A head whose kind is known is matched on it, whatever its name says; a
// head without one falls back to its name. DFlash2 and LiliCorr run as
// draft-dflash.
func TestHeadsForMode(t *testing.T) {
	cands := []DraftCandidate{
		{ID: "lili", Filename: "Nemotron-LiliCorr-Q8_0.gguf", DraftHead: "lilicorr"},
		{ID: "ripple", Filename: "Ripple-65B-Preview-DFlash2-Q8_0.gguf", DraftHead: "dflash2"},
		{ID: "spark", Filename: "Model-DFlash-Q8_0.gguf", DraftHead: "dspark"}, // misnamed: metadata wins
		{ID: "unread", Filename: "Model-LiliCorr-F16.gguf"},                    // no kind recorded: name decides
		{ID: "chat", Filename: "granite-4.2-3b-IQ4_NL.gguf"},
	}
	ids := func(mode string) []string {
		var out []string
		for _, c := range HeadsForMode(mode, cands) {
			out = append(out, c.ID)
		}
		return out
	}
	if got := ids("draft-dflash"); len(got) != 3 || got[0] != "lili" || got[1] != "ripple" || got[2] != "unread" {
		t.Errorf("draft-dflash heads = %v, want [lili ripple unread]", got)
	}
	if got := ids("draft-dspark"); len(got) != 1 || got[0] != "spark" {
		t.Errorf("draft-dspark heads = %v, want [spark]", got)
	}
	if got := ids("draft-eagle3"); len(got) != 0 {
		t.Errorf("draft-eagle3 heads = %v, want none", got)
	}
}

// A converted head carries no trunk, so it is never offered as a plain
// draft model, even when its recorded architecture happens to match.
func TestFindDraftCandidatesSkipsHeadsForDraft(t *testing.T) {
	r := &Registry{
		dataDir:   t.TempDir(),
		modelsDir: t.TempDir(),
		data: registryData{
			Models: map[string]*Model{
				"target": {ID: "target", Arch: "qwen3", SizeBytes: 30 << 30},
				"head":   {ID: "head", Arch: "qwen3", SizeBytes: 1 << 30, DraftHead: "dflash"},
				"small":  {ID: "small", Arch: "qwen3", SizeBytes: 1 << 30},
			},
			Configs: map[string]*ModelConfig{},
		},
	}
	got := r.FindDraftCandidates("target", "draft")
	if len(got) != 1 || got[0].ID != "small" {
		t.Errorf("draft candidates = %+v, want [small]", got)
	}
	if got := r.FindDraftCandidates("target", "draft-dflash"); len(got) != 2 {
		t.Errorf("draft-dflash candidates = %+v, want both for the picker", got)
	}
}

// A converted head is registered turned off and is never written to the
// router's preset, even when a config has it on — a head loaded as a
// model of its own fails, and the router would list it to every client.
func TestDraftHeadsAreNotServed(t *testing.T) {
	dir := t.TempDir()
	r := NewRegistry(dir, filepath.Join(dir, "models"))
	chat := &Model{ID: "chat", Filename: "chat.gguf", FilePath: "/models/chat.gguf", Arch: "qwen35", SizeBytes: 20 << 30}
	head := &Model{ID: "head", Filename: "dspark-chat.gguf", FilePath: "/models/dspark-chat.gguf", Arch: "dflash", DraftHead: "dspark", SizeBytes: 1 << 30}
	for _, m := range []*Model{chat, head} {
		if err := r.Add(m); err != nil {
			t.Fatal(err)
		}
	}
	if cfg, _ := r.GetConfig("head"); cfg.Enabled {
		t.Error("a downloaded head was registered turned on")
	}
	if cfg, _ := r.GetConfig("chat"); !cfg.Enabled {
		t.Error("a chat model was registered turned off")
	}

	on := map[string]*ModelConfig{"chat": {Enabled: true, GPULayers: 999}, "head": {Enabled: true, GPULayers: 999}}
	ini := GeneratePresetINI("/models", []*Model{chat, head}, on, Target{})
	if strings.Contains(ini, "[head]") || !strings.Contains(ini, "[chat]") {
		t.Errorf("preset:\n%s\nwant the chat model and not the head", ini)
	}
	for _, a := range ComputeAllocations([]*Model{chat, head}, on, 1) {
		if a.ModelID == "head" {
			t.Error("a head was counted on the GPU map")
		}
	}
}
