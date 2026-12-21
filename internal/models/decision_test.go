package models

import (
	"slices"
	"testing"
)

// A decision model says so in {arch}.decision.type. The parse reads it
// and the keys after it stay aligned.
func TestParseGGUFDecisionType(t *testing.T) {
	path := writeTestGGUF(t, []testKV{
		{"general.architecture", ggufTypeString, "clef2"},
		{"clef2.decision.type", ggufTypeString, "clef"},
		{"clef2.block_count", ggufTypeUint32, uint32(40)},
	})
	meta, err := ParseGGUFMeta(path)
	if err != nil {
		t.Fatal(err)
	}
	if meta.DecisionType != "clef" {
		t.Errorf("DecisionType = %q, want clef", meta.DecisionType)
	}
	if meta.NLayers != 40 {
		t.Errorf("NLayers = %d, want 40 (parser misaligned after decision.type?)", meta.NLayers)
	}
	m := &Model{ID: "ggml-org--Clef-2-GGUF", ModelID: "ggml-org/Clef-2-GGUF"}
	meta.ApplyTo(m)
	if !m.Decides() || m.Kind() != KindChat {
		t.Errorf("after ApplyTo: Decides %v, Kind %v; want a decision model of the chat kind", m.Decides(), m.Kind())
	}
}

// A decision model makes no text, unless it is one of the types that also
// generate it (granite-switch). The capabilities and modalities follow
// llama-server's server_model_output_modalities.
func TestDecisionModelCapabilities(t *testing.T) {
	for _, tt := range []struct {
		decision string
		chat     bool
		output   []string
	}{
		{"", true, []string{"text"}},
		{"clef", false, []string{"decisions"}},
		{"nvidia-nemotron-decision", false, []string{"decisions"}},
		{"granite-switch", true, []string{"text", "decisions"}},
	} {
		// Every decision model keeps its backbone's chat template.
		m := &Model{DecisionType: tt.decision, HasChatTemplate: true, SupportsTools: true}
		if got := m.CanChat(nil); got != tt.chat {
			t.Errorf("%q: CanChat = %v, want %v", tt.decision, got, tt.chat)
		}
		if _, out := m.Modalities(nil); !slices.Equal(out, tt.output) {
			t.Errorf("%q: output modalities %v, want %v", tt.decision, out, tt.output)
		}
		caps := m.Capabilities(nil)
		if slices.Contains(caps, "chat") != tt.chat || slices.Contains(caps, "tools") != tt.chat {
			t.Errorf("%q: capabilities %v: chat and tools should be %v", tt.decision, caps, tt.chat)
		}
		if slices.Contains(caps, "decisions") != (tt.decision != "") {
			t.Errorf("%q: capabilities %v", tt.decision, caps)
		}
	}
}

// llama.cpp keeps a KV cache for a decision model by its architecture:
// a non-causal mistral3 (Nemotron 3.5 Decision) has one, a clef2 has
// none, and neither key decides it.
func TestDecisionModelKVCache(t *testing.T) {
	for _, c := range []struct {
		arch, decision string
		nonCausal      bool
		want           bool
	}{
		{"mistral3", "nvidia-nemotron-decision", true, true},
		{"clef2", "clef", false, false},
		{"lfm2", "lfm2-d1", true, false},
		{"lfm2", "lfm2-d1", false, true},
		{"gemma-embedding2", "", true, false},
		{"qwen3", "", false, true},
	} {
		m := &Model{Arch: c.arch, DecisionType: c.decision, NonCausal: c.nonCausal}
		if got := m.keepsKVCache(); got != c.want {
			t.Errorf("%s %q non-causal %v: keepsKVCache = %v, want %v", c.arch, c.decision, c.nonCausal, got, c.want)
		}
	}
}

// A decision model with an audio projector (d1-Omni) reads audio in its
// /v1/systemone requests, so it has the audio capability like it has
// vision, although it cannot chat.
func TestDecisionModelAudioCapability(t *testing.T) {
	cfg := &ModelConfig{MmprojPath: writeProjector(t, yes(), yes(), nil)}
	for _, decision := range []string{"lfm3-d1-omni", "granite-switch"} {
		m := &Model{DecisionType: decision, HasChatTemplate: true}
		if !m.UnderstandsAudio(cfg) {
			t.Errorf("%q: UnderstandsAudio = false, want true", decision)
		}
		caps := m.Capabilities(cfg)
		if !slices.Contains(caps, "audio") || !slices.Contains(caps, "vision") {
			t.Errorf("%q: capabilities %v, want audio and vision", decision, caps)
		}
	}
	// Without a projector there is no audio.
	if m := (&Model{DecisionType: "lfm3-d1-omni"}); m.UnderstandsAudio(nil) {
		t.Error("no projector: UnderstandsAudio = true")
	}
	// A reranker only scores pairs, whatever its file says.
	if m := (&Model{DecisionType: "lfm3-d1-omni", PoolingType: PoolingRank}); m.UnderstandsAudio(cfg) {
		t.Error("reranker: UnderstandsAudio = true")
	}
}
