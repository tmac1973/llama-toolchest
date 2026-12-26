package radconvert

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// ModelSpec captures the architecture and parameter dimensions extracted from
// a Hugging Face checkpoint's config.json (and optional safetensors index).
type ModelSpec struct {
	ModelType                string   `json:"model_type"`
	SourceRepo               string   `json:"source_repo,omitempty"`
	QuantMethod              string   `json:"quant_method,omitempty"`
	Architectures            []string `json:"architectures,omitempty"`
	NumLayers                int      `json:"num_layers"`
	FullAttentionLayers      int      `json:"full_attention_layers,omitempty"`
	HiddenSize               int      `json:"hidden_size"`
	IntermediateSize         int      `json:"intermediate_size"`
	NumAttentionHeads        int      `json:"num_attention_heads"`
	NumKVHeads               int      `json:"num_kv_heads"`
	HeadDim                  int      `json:"head_dim"`
	KVLoRARank               int      `json:"kv_lora_rank,omitempty"`
	VocabSize                int      `json:"vocab_size"`
	MaxPositionEmbeddings    int      `json:"max_position_embeddings"`
	TieWordEmbeddings        bool     `json:"tie_word_embeddings"`
	IsMoE                    bool     `json:"is_moe"`
	NumExperts               int      `json:"num_experts,omitempty"`
	NumExpertsPerTok         int      `json:"num_experts_per_tok,omitempty"`
	MoEIntermediateSize      int      `json:"moe_intermediate_size,omitempty"`
	NumSharedExperts         int      `json:"num_shared_experts,omitempty"`
	MoELayers                int      `json:"moe_layers,omitempty"`
	HasVisionTower           bool     `json:"has_vision_tower,omitempty"`
	HasAudioTower            bool     `json:"has_audio_tower,omitempty"`
	HasMTPDraft              bool     `json:"has_mtp_draft,omitempty"`
	HasNGramTable            bool     `json:"has_ngram_table,omitempty"`
	IndexTotalBytes          int64    `json:"index_total_bytes,omitempty"`
	EstimatedTotalParams     int64    `json:"estimated_total_params"`
	EstimatedActiveParams    int64    `json:"estimated_active_params"`
	EstimatedDenseBytesBF16  int64    `json:"estimated_dense_bytes_bf16"`
	EstimatedExpertBytesBF16 int64    `json:"estimated_expert_bytes_bf16"`
}

// ParseConfigJSON parses a Hugging Face config.json into ModelSpec, handling
// both flat LLM configs and nested text_config / vision_config VLM configs.
func ParseConfigJSON(data []byte) (ModelSpec, error) {
	var root map[string]any
	if err := json.Unmarshal(data, &root); err != nil {
		return ModelSpec{}, fmt.Errorf("parse config.json: %w", err)
	}
	if len(root) == 0 {
		return ModelSpec{}, errors.New("config.json is empty")
	}

	text := root
	if tc, ok := root["text_config"].(map[string]any); ok && len(tc) > 0 {
		text = tc
	}

	spec := ModelSpec{
		ModelType:             firstString(root, text, "model_type"),
		Architectures:         stringSlice(root["architectures"]),
		NumLayers:             firstInt(text, root, "num_hidden_layers", "n_layer", "num_layers"),
		HiddenSize:            firstInt(text, root, "hidden_size", "n_embd", "d_model"),
		IntermediateSize:      firstInt(text, root, "intermediate_size", "n_inner", "ffn_hidden_size"),
		NumAttentionHeads:     firstInt(text, root, "num_attention_heads", "n_head"),
		NumKVHeads:            firstInt(text, root, "num_key_value_heads", "num_kv_heads"),
		HeadDim:               firstInt(text, root, "head_dim"),
		KVLoRARank:            firstInt(text, root, "kv_lora_rank"),
		VocabSize:             firstInt(text, root, "vocab_size"),
		MaxPositionEmbeddings: firstInt(text, root, "max_position_embeddings", "n_positions", "seq_length"),
		TieWordEmbeddings:     firstBool(text, root, "tie_word_embeddings"),
		NumExperts:            firstInt(text, root, "num_local_experts", "n_routed_experts", "num_experts"),
		NumExpertsPerTok:      firstInt(text, root, "num_experts_per_tok", "num_selected_experts"),
		MoEIntermediateSize:   firstInt(text, root, "moe_intermediate_size", "expert_intermediate_size"),
		NumSharedExperts:      firstInt(text, root, "n_shared_experts", "num_shared_experts"),
	}
	if len(spec.Architectures) == 0 {
		spec.Architectures = stringSlice(text["architectures"])
	}
	if spec.NumLayers <= 0 || spec.HiddenSize <= 0 {
		return ModelSpec{}, fmt.Errorf("config.json is missing num_hidden_layers (%d) or hidden_size (%d)", spec.NumLayers, spec.HiddenSize)
	}
	// Hybrid-attention models (e.g. Qwen3.5, Qwen4, LFM3, Bailing) only keep
	// growing KV cache on full-attention layers; linear/conv/DeltaNet layers
	// hold fixed-size recurrent state.
	lt := stringSlice(text["layer_types"])
	if len(lt) == 0 {
		lt = stringSlice(root["layer_types"])
	}
	if len(lt) > 0 {
		full := 0
		for _, t := range lt {
			tl := strings.ToLower(t)
			if strings.Contains(tl, "full") || tl == "attention" || tl == "self_attention" {
				full++
			}
		}
		if full > 0 && full < spec.NumLayers {
			spec.FullAttentionLayers = full
		}
	}
	if spec.FullAttentionLayers == 0 {
		if interval := firstInt(text, root, "full_attention_interval", "layer_group_size"); interval > 1 && interval <= spec.NumLayers {
			spec.FullAttentionLayers = max(1, spec.NumLayers/interval)
		}
	}
	if spec.NumAttentionHeads <= 0 {
		spec.NumAttentionHeads = max(1, spec.HiddenSize/128)
	}
	if spec.NumKVHeads <= 0 {
		spec.NumKVHeads = spec.NumAttentionHeads
	}
	if spec.HeadDim <= 0 {
		spec.HeadDim = max(64, spec.HiddenSize/spec.NumAttentionHeads)
	}
	if spec.IntermediateSize <= 0 {
		spec.IntermediateSize = spec.HiddenSize * 4
	}
	if spec.VocabSize <= 0 {
		spec.VocabSize = 128000
	}
	if spec.MaxPositionEmbeddings <= 0 {
		spec.MaxPositionEmbeddings = 32768
	}

	if _, ok := root["vision_config"]; ok {
		spec.HasVisionTower = true
	}
	if _, ok := root["audio_config"]; ok {
		spec.HasAudioTower = true
	}
	if firstInt(text, root, "num_nextn_predict_layers", "mtp_num_hidden_layers") > 0 {
		spec.HasMTPDraft = true
	}
	if qc, ok := root["quantization_config"].(map[string]any); ok {
		if qm, ok := qc["quant_method"].(string); ok {
			spec.QuantMethod = strings.ToLower(strings.TrimSpace(qm))
		}
	}
	if firstInt(text, root, "ngram_vocab_size", "ngram_vocab_size_base", "per_layer_embedding_size", "ple_embed_dim", "ngram_size") > 0 ||
		strings.Contains(strings.ToLower(spec.ModelType), "ngram") {
		spec.HasNGramTable = true
	}

	if spec.NumExperts > 1 {
		spec.IsMoE = true
		if spec.NumExpertsPerTok <= 0 {
			spec.NumExpertsPerTok = 2
		}
		if spec.MoEIntermediateSize <= 0 {
			spec.MoEIntermediateSize = spec.IntermediateSize
		}
		firstDense := firstInt(text, root, "first_k_dense_replace")
		step := firstInt(text, root, "decoder_sparse_step")
		if step <= 0 {
			step = 1
		}
		moeLayers := 0
		for l := 0; l < spec.NumLayers; l++ {
			if l >= firstDense && (l+1)%step == 0 {
				moeLayers++
			}
		}
		if moeLayers == 0 {
			moeLayers = spec.NumLayers
		}
		spec.MoELayers = moeLayers
	}

	spec.computeParamEstimates(root)
	return spec, nil
}

// ReadLocalConfigJSON reads config.json (and optional model.safetensors.index.json)
// from a local checkpoint directory.
func ReadLocalConfigJSON(checkpointDir string) (ModelSpec, error) {
	raw, err := os.ReadFile(filepath.Join(checkpointDir, "config.json"))
	if err != nil {
		return ModelSpec{}, fmt.Errorf("read local config.json: %w", err)
	}
	spec, err := ParseConfigJSON(raw)
	if err != nil {
		return ModelSpec{}, err
	}
	if idxRaw, err := os.ReadFile(filepath.Join(checkpointDir, "model.safetensors.index.json")); err == nil {
		spec.ApplySafetensorsIndex(idxRaw)
	}
	return spec, nil
}

// ApplySafetensorsIndex records total checkpoint bytes from
// model.safetensors.index.json metadata.total_size when present.
func (s *ModelSpec) ApplySafetensorsIndex(data []byte) {
	var idx struct {
		Metadata struct {
			// Some tools write "113646523896.0".
			TotalSize float64 `json:"total_size"`
		} `json:"metadata"`
	}
	if json.Unmarshal(data, &idx) == nil && idx.Metadata.TotalSize > 0 {
		s.IndexTotalBytes = int64(idx.Metadata.TotalSize)
	}
}

// unknownBytesBF16 returns the size of the weights that the index of the
// checkpoint counts and the config does not explain, such as an n-gram table.
func (s ModelSpec) unknownBytesBF16() int64 {
	known := s.EstimatedDenseBytesBF16 + s.EstimatedExpertBytesBF16
	// A total far above the model's size is an error of the checkpoint. The
	// total of a quantized checkpoint says nothing about its size in BF16.
	if s.QuantMethod != "" || s.IndexTotalBytes > 3*known {
		return 0
	}
	return max(0, s.IndexTotalBytes-known)
}

// weightClass is a part of a model's weights that the rules of a recipe treat
// alike.
type weightClass struct {
	bytesBF16 int64
	expert    bool
	// names are Radiance's names for the weights, one per kind of
	// architecture.
	names []string
}

// weightClasses splits the estimated size of a model into parts. The parts
// add up to the estimate.
func (s ModelSpec) weightClasses() []weightClass {
	var out []weightClass
	left := s.EstimatedDenseBytesBF16
	add := func(bytes int64, names ...string) {
		if bytes = min(bytes, left); bytes > 0 {
			left -= bytes
			out = append(out, weightClass{bytesBF16: bytes, names: names})
		}
	}
	h := int64(s.HiddenSize)
	if embed := 2 * int64(s.VocabSize) * h; !s.TieWordEmbeddings {
		add(embed, "token_embd.weight")
		add(embed, "output.weight")
	} else {
		add(embed, "token_embd.weight")
	}
	qDim, kvDim := int64(s.NumAttentionHeads)*int64(s.HeadDim), int64(s.NumKVHeads)*int64(s.HeadDim)
	attnIn, attnOut := 2*h*(qDim+2*kvDim), 2*qDim*h
	if s.KVLoRARank > 0 {
		attnIn = 2 * (h*qDim + int64(s.KVLoRARank)*(h+qDim))
	}
	layerExperts := int64(0)
	if s.MoELayers > 0 {
		layerExperts = s.EstimatedExpertBytesBF16 / int64(s.MoELayers)
	}
	shared := 2 * int64(s.NumSharedExperts) * 3 * h * int64(s.MoEIntermediateSize)
	for l := range s.NumLayers {
		blk := func(names ...string) []string {
			for i := range names {
				names[i] = fmt.Sprintf("blk.%d.%s.weight", l, names[i])
			}
			return names
		}
		add(attnIn, blk("attn_q", "attn_qg", "attn_qkv", "ssm_inz", "attn_q_b")...)
		add(attnOut, blk("attn_output", "ssm_out")...)
		if l < s.NumLayers-s.MoELayers {
			add(2*2*h*int64(s.IntermediateSize), blk("ffn_gate_up", "ffn_up")...)
			add(2*h*int64(s.IntermediateSize), blk("ffn_down")...)
			continue
		}
		add(shared/3*2, blk("ffn_gate_up_shexp")...)
		add(shared/3, blk("ffn_down_shexp")...)
		out = append(out,
			weightClass{bytesBF16: layerExperts / 3 * 2, expert: true, names: blk("ffn_gate_up_exps.0")},
			weightClass{bytesBF16: layerExperts / 3, expert: true, names: blk("ffn_down_exps.0")})
	}
	// Vision and audio towers, MTP layers and embeddings per layer.
	add(left, "v.blk.0.attn_q.weight")
	return out
}

func (s *ModelSpec) computeParamEstimates(root map[string]any) {
	h := int64(s.HiddenSize)
	v := int64(s.VocabSize)
	qDim := int64(s.NumAttentionHeads) * int64(s.HeadDim)
	kvDim := int64(s.NumKVHeads) * int64(s.HeadDim)

	// Embeddings + output head.
	embedParams := v * h
	headParams := embedParams
	if s.TieWordEmbeddings {
		headParams = 0
	}

	// Attention projections per layer: Q, K, V, O.
	attnPerLayer := h*qDim + 2*h*kvDim + qDim*h
	if s.KVLoRARank > 0 {
		// MLA uses compressed KV projections plus expanded head projections.
		attnPerLayer = h*qDim + h*int64(s.KVLoRARank) + int64(s.KVLoRARank)*qDim + qDim*h
	}

	denseLayers := int64(s.NumLayers - s.MoELayers)
	moeLayers := int64(s.MoELayers)

	// SwiGLU / GeGLU MLP has 3 matrices: gate, up, down.
	denseMLPPerLayer := 3 * h * int64(s.IntermediateSize)
	expertMLP := 3 * h * int64(s.MoEIntermediateSize)
	sharedMLP := int64(s.NumSharedExperts) * expertMLP
	if sharedInter := firstInt(root, root, "shared_expert_intermediate_size"); sharedInter > 0 {
		sharedMLP = 3 * h * int64(sharedInter)
	}

	text := root
	if tc, ok := root["text_config"].(map[string]any); ok {
		text = tc
	}
	// Gemma has one more embedding for each layer.
	embedPerLayer := int64(firstInt(text, root, "vocab_size_per_layer_input")) * int64(firstInt(text, root, "hidden_size_per_layer_input"))

	denseParams := embedParams + headParams + int64(s.NumLayers)*embedPerLayer +
		int64(s.NumLayers)*attnPerLayer +
		denseLayers*denseMLPPerLayer +
		moeLayers*sharedMLP
	expertParams := moeLayers * int64(s.NumExperts) * expertMLP
	activeExpertParams := moeLayers * int64(s.NumExpertsPerTok) * expertMLP

	if s.HasVisionTower {
		denseParams += 450_000_000 // typical 0.4–0.6B vision encoder
	}
	if s.HasAudioTower {
		denseParams += 350_000_000
	}
	if s.HasMTPDraft {
		denseParams += attnPerLayer + denseMLPPerLayer
	}

	s.EstimatedTotalParams = denseParams + expertParams
	s.EstimatedActiveParams = denseParams + activeExpertParams
	s.EstimatedDenseBytesBF16 = denseParams * 2
	s.EstimatedExpertBytesBF16 = expertParams * 2
}

func firstString(a, b map[string]any, keys ...string) string {
	for _, m := range []map[string]any{a, b} {
		for _, k := range keys {
			if s, ok := m[k].(string); ok && s != "" {
				return s
			}
		}
	}
	return ""
}

func firstInt(a, b map[string]any, keys ...string) int {
	for _, m := range []map[string]any{a, b} {
		for _, k := range keys {
			if v, ok := m[k]; ok {
				switch n := v.(type) {
				case float64:
					if n > 0 {
						return int(n)
					}
				case int:
					if n > 0 {
						return n
					}
				}
			}
		}
	}
	return 0
}

func firstBool(a, b map[string]any, keys ...string) bool {
	for _, m := range []map[string]any{a, b} {
		for _, k := range keys {
			if v, ok := m[k].(bool); ok {
				return v
			}
		}
	}
	return false
}

func stringSlice(v any) []string {
	raw, ok := v.([]any)
	if !ok {
		return nil
	}
	var out []string
	for _, item := range raw {
		if s, ok := item.(string); ok && s != "" {
			out = append(out, s)
		}
	}
	return out
}
