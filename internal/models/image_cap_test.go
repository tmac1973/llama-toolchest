package models

import (
	"math"
	"strings"
	"testing"
)

// writeVisionProjector writes an image projector with the keys the image
// cap estimate reads.
func writeVisionProjector(t *testing.T, projType string, embd, merge uint32) string {
	t.Helper()
	kvs := []testKV{
		{"general.architecture", ggufTypeString, "clip"},
		{"clip.has_vision_encoder", ggufTypeBool, uint8(1)},
		{"clip.projector_type", ggufTypeString, projType},
		{"clip.vision.embedding_length", ggufTypeUint32, embd},
	}
	if merge > 0 {
		kvs = append(kvs, testKV{"clip.vision.spatial_merge_size", ggufTypeUint32, merge})
	}
	kvs = append(kvs, testKV{"clip.vision.block_count", ggufTypeUint32, uint32(24)})
	return writeTestGGUF(t, kvs)
}

func TestReadVisionProjectorKeys(t *testing.T) {
	p := ReadProjectorCaps(writeVisionProjector(t, "qwen3vl_merger", 1024, 2))
	if !p.Vision || p.VisionType != "qwen3vl_merger" || p.VisionEmbd != 1024 || p.VisionMerge != 2 {
		t.Errorf("caps = %+v", p)
	}
}

// The extra projector memory of a raised image limit follows the
// measurement on Qwen3.5-4B's projector (A4000, v1.2.0): +236 MiB at
// 4232 tokens, +670 at 8464 and +1506 at 16384. The estimate covers it,
// at most 10% above. A limit at or below the default adds nothing.
func TestImageCapExtraGiB(t *testing.T) {
	path := writeVisionProjector(t, "qwen3vl_merger", 1024, 2)
	for _, c := range []struct {
		tokens   int
		measured float64 // MiB
	}{{4232, 236}, {8464, 670}, {16384, 1506}} {
		got := ImageCapExtraGiB(&ModelConfig{MmprojPath: path, ImageMaxTokens: c.tokens}) * 1024
		if got < c.measured || got > c.measured*1.10 {
			t.Errorf("%d tokens: %.0f MiB, measured %.0f", c.tokens, got, c.measured)
		}
	}
	for _, cfg := range []*ModelConfig{
		{MmprojPath: path},                                          // default limit
		{MmprojPath: path, ImageMaxTokens: 1024},                    // below the default
		{MmprojPath: path, ImageMaxTokens: 8464, MmprojInRAM: true}, // projector on the CPU
		{MmprojPath: path, ImageMaxTokens: 8464, MmprojDisabled: true},
	} {
		if got := ImageCapExtraGiB(cfg); got != 0 {
			t.Errorf("%+v: %.2f GiB, want 0", cfg, got)
		}
	}
	// Gemma 4 merges 3×3 patches and its file does not say so.
	g := ImageCapExtraGiB(&ModelConfig{MmprojPath: writeVisionProjector(t, "gemma4v", 768, 0), ImageMaxTokens: 1120})
	want := float64((1120*9-imageCapDefaultPatches)*768*imageCapBytesPerPatch) / (1 << 30)
	if math.Abs(g-want) > 1e-9 {
		t.Errorf("gemma4v: %.4f GiB, want %.4f", g, want)
	}
}

// The limit reaches llama-server from b13013, for a projector that reads
// images; an older build gets nothing.
func TestImageMaxTokensPreset(t *testing.T) {
	path := writeVisionProjector(t, "qwen3vl_merger", 1024, 2)
	m := &Model{ID: "m", Filename: "m.gguf", FilePath: "/models/m.gguf"}
	cfg := &ModelConfig{Enabled: true, MmprojPath: path, ImageMaxTokens: 8464}
	for _, c := range []struct {
		version int
		want    bool
	}{{13013, true}, {13012, false}} {
		ini := GeneratePresetINI("/models", []*Model{m}, map[string]*ModelConfig{"m": cfg}, Target{Version: c.version})
		if got := strings.Contains(ini, "image-max-tokens = 8464\n"); got != c.want {
			t.Errorf("b%d: image-max-tokens in preset = %v, want %v\n%s", c.version, got, c.want, ini)
		}
	}
}
