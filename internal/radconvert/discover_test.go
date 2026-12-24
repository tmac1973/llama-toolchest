package radconvert

import (
	"testing"

	"github.com/tmac1973/llama-toolchest/internal/huggingface"
)

func TestCuratedCompatibleModelsAndRecipeExtraction(t *testing.T) {
	img := ImageInfo{
		Architectures: []string{"lfm3_bf16", "gemma4", "qwen4exp_fp8", "flux2"},
		Recipes: []StockRecipe{
			ParseStockRecipe("lfm3-1.7b-iq8r.recipe", "", "# LiquidAI/LFM3-1.7B\nblk.*.attn_q.weight rtn codes=i8\n"),
			ParseStockRecipe("nanbeige4.3-3b-iq8r.recipe", "", "# rad-convert Nanbeige/Nanbeige4.3-3B --recipe data/recipes/nanbeige4.3-3b-iq8r.recipe\nblk.*.attn_q.weight rtn codes=i8\n"),
		},
	}

	archs := SupportedLLMArchFamilies(img)
	for _, a := range archs {
		if a == "flux2" {
			t.Errorf("non-LLM arch flux2 should be excluded from SupportedLLMArchFamilies")
		}
	}

	list := CuratedCompatibleModels(img, "")
	hasLFM3, hasQwen4, hasNanbeige, hasGLM5 := false, false, false, false
	for _, m := range list {
		switch m.Repo {
		case "LiquidAI/LFM3-1.7B":
			hasLFM3 = true
			if m.SuggestedRecipe != "lfm3-1.7b-iq8r.recipe" {
				t.Errorf("LFM3 suggested recipe = %q", m.SuggestedRecipe)
			}
		case "Qwen/Qwen4-35B-A3B":
			hasQwen4 = true
		case "Nanbeige/Nanbeige4.3-3B":
			hasNanbeige = true
		case "zai-org/GLM-5.3-Flash":
			hasGLM5 = true
		}
	}
	if !hasLFM3 || !hasQwen4 || !hasNanbeige {
		t.Fatalf("expected LFM3=%v Qwen4=%v Nanbeige=%v", hasLFM3, hasQwen4, hasNanbeige)
	}
	if hasGLM5 {
		t.Errorf("GLM-5.3-Flash should be filtered out when glm5 plugin is absent")
	}
}

func TestAnnotateHFSearchForRadiance(t *testing.T) {
	img := ImageInfo{Architectures: []string{"gemma4", "qwen4exp_fp8"}}
	results := []huggingface.TaggedModel{
		{ID: "someone/gemma-4-GGUF", Tags: []string{"gguf"}, PipelineTag: "text-generation"},
		{ID: "google/gemma-4-E4B-it", Tags: []string{"gemma4", "safetensors"}, PipelineTag: "image-text-to-text", Downloads: 50000},
		{ID: "unknown/phi-99-small", Tags: []string{"phi", "safetensors"}, PipelineTag: "text-generation", Downloads: 10000},
	}
	got := AnnotateHFSearchForRadiance(results, img)
	if len(got) != 2 {
		t.Fatalf("len=%d want 2 (gguf skipped): %+v", len(got), got)
	}
	if got[0].Repo != "google/gemma-4-E4B-it" || !got[0].Supported {
		t.Errorf("first result should be supported gemma-4: %+v", got[0])
	}
	if got[1].Repo != "unknown/phi-99-small" || got[1].Supported {
		t.Errorf("second result should be unsupported phi: %+v", got[1])
	}
}
