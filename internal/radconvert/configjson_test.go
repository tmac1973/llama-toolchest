package radconvert

import (
	"os"
	"path/filepath"
	"testing"
)

func TestParseConfigJSONDenseAndMoEAndVLM(t *testing.T) {
	denseJSON := `{
		"model_type": "gemma4",
		"architectures": ["Gemma4ForCausalLM"],
		"num_hidden_layers": 60,
		"hidden_size": 5376,
		"intermediate_size": 21504,
		"num_attention_heads": 32,
		"num_key_value_heads": 16,
		"head_dim": 168,
		"vocab_size": 262144,
		"max_position_embeddings": 131072,
		"tie_word_embeddings": true
	}`
	spec, err := ParseConfigJSON([]byte(denseJSON))
	if err != nil {
		t.Fatalf("ParseConfigJSON dense: %v", err)
	}
	if spec.IsMoE || spec.NumLayers != 60 || spec.EstimatedTotalParams < 20_000_000_000 {
		t.Errorf("unexpected dense spec: %+v", spec)
	}

	moeJSON := `{
		"model_type": "qwen3_moe",
		"architectures": ["Qwen3MoeForCausalLM"],
		"num_hidden_layers": 48,
		"hidden_size": 2048,
		"intermediate_size": 6144,
		"moe_intermediate_size": 768,
		"num_attention_heads": 32,
		"num_key_value_heads": 4,
		"num_local_experts": 128,
		"num_experts_per_tok": 8,
		"vocab_size": 151936,
		"max_position_embeddings": 262144
	}`
	moe, err := ParseConfigJSON([]byte(moeJSON))
	if err != nil {
		t.Fatalf("ParseConfigJSON moe: %v", err)
	}
	if !moe.IsMoE || moe.NumExperts != 128 || moe.EstimatedExpertBytesBF16 <= moe.EstimatedDenseBytesBF16 {
		t.Errorf("unexpected moe spec: %+v", moe)
	}

	vlmJSON := `{
		"model_type": "qwen3_vl",
		"architectures": ["Qwen3VLForConditionalGeneration"],
		"vision_config": {"hidden_size": 1152},
		"text_config": {
			"model_type": "qwen3_vl_text",
			"num_hidden_layers": 32,
			"hidden_size": 4096,
			"intermediate_size": 12288,
			"num_attention_heads": 32,
			"num_key_value_heads": 8,
			"vocab_size": 151936
		}
	}`
	vlm, err := ParseConfigJSON([]byte(vlmJSON))
	if err != nil {
		t.Fatalf("ParseConfigJSON vlm: %v", err)
	}
	if !vlm.HasVisionTower || vlm.NumLayers != 32 || vlm.HiddenSize != 4096 {
		t.Errorf("unexpected vlm spec: %+v", vlm)
	}

	// Local directory with safetensors index.
	dir := t.TempDir()
	os.WriteFile(filepath.Join(dir, "config.json"), []byte(denseJSON), 0o644)
	os.WriteFile(filepath.Join(dir, "model.safetensors.index.json"), []byte(`{"metadata":{"total_size":62000000000}}`), 0o644)
	local, err := ReadLocalConfigJSON(dir)
	if err != nil || local.IndexTotalBytes != 62000000000 {
		t.Errorf("ReadLocalConfigJSON = %+v, %v", local, err)
	}
	local.ApplySafetensorsIndex([]byte(`{"metadata":{"total_size":113646523896.0}}`))
	if local.IndexTotalBytes != 113646523896 {
		t.Errorf("a total size with a decimal point = %d", local.IndexTotalBytes)
	}
}
