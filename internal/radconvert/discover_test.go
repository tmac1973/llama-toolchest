package radconvert

import (
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/tmac1973/llama-toolchest/internal/huggingface"
)

func TestSupportedLLMArchFamilies(t *testing.T) {
	got := SupportedLLMArchFamilies(ImageInfo{Architectures: []string{"qwen4exp_fp8", "lfm3_bf16", "flux2", "gemma4"}})
	if want := []string{"gemma4", "lfm3_bf16", "qwen4exp_fp8"}; !slices.Equal(got, want) {
		t.Errorf("families = %q, want %q", got, want)
	}
}

// The list has the repositories that the recipes of the image name, and no
// other model.
func TestRecipeModels(t *testing.T) {
	const rtn, gptq = "blk.*.attn_q.weight rtn codes=i8\n", "blk.*.attn_q.weight gptq codes=u4 calib=$CALIB\n"
	long := strings.Repeat("é", 140)
	img := ImageInfo{
		Architectures: []string{"lfm3_bf16", "gemma4", "qwen4exp_fp8", "flux2"},
		Recipes: []StockRecipe{
			ParseStockRecipe("nanbeige4.3-3b-iq8r.recipe", "", "# "+long+"\n# rad-convert Nanbeige/Nanbeige4.3-3B\n"+rtn),
			ParseStockRecipe("nanbeige4.3-3b-iq4r.recipe", "", "# four bits\n# rad-convert nanbeige/Nanbeige4.3-3B\n"+gptq),
			// The tested recipe of this model is the next one.
			ParseStockRecipe("qwen4-35b-a3b-iq8r.recipe", "", "# rad-convert Qwen/Qwen4-35B-A3B\n"+rtn),
			ParseStockRecipe("qwen4-35b-a3b-iqr-v4.recipe", "", "# calibrated\n"+gptq),
			// The image does not have the tested recipe of this one.
			ParseStockRecipe("lfm3-1.7b-iq4r.recipe", "", "# rad-convert LiquidAI/LFM3-1.7B\n"+rtn),
			ParseStockRecipe("flux-2-iq8r.recipe", "", "# rad-convert black-forest-labs/FLUX.2-dev\n"+rtn),
			ParseStockRecipe("gpt-oss-20b-iq4r-v4.recipe", "", "#   python3 tools/gptoss_prep.py <openai/gpt-oss-20b> <x> --pad 3072\n"+rtn),
		},
	}
	show := func(query string) (out []string) {
		for _, m := range RecipeModels(img, query) {
			if !m.Supported || m.Source != "image_recipe" {
				t.Errorf("%+v", m)
			}
			out = append(out, fmt.Sprintf("%s %s %v", m.Repo, m.SuggestedRecipe, m.NeedsCalib))
		}
		return out
	}
	nanbeige := "Nanbeige/Nanbeige4.3-3B nanbeige4.3-3b-iq8r.recipe false"
	qwen := "Qwen/Qwen4-35B-A3B qwen4-35b-a3b-iqr-v4.recipe true"
	for query, want := range map[string][]string{
		"":             {nanbeige, qwen, "LiquidAI/LFM3-1.7B lfm3-1.7b-iq4r.recipe false"},
		" QWEN4 ":      {qwen},
		"four bits":    {"nanbeige/Nanbeige4.3-3B nanbeige4.3-3b-iq4r.recipe true"},
		"gemma":        nil,
		"flux":         nil,
		"gpt-oss":      nil,
		"nanbeige4.3-": {nanbeige},
	} {
		if got := show(query); !slices.Equal(got, want) {
			t.Errorf("search %q:\n got %q\nwant %q", query, got, want)
		}
	}
	if got := RecipeModels(img, "")[0].Summary; got != long[:127*len("é")]+"..." {
		t.Errorf("summary = %q", got)
	}
	if got := RecipeModels(ImageInfo{}, ""); len(got) != 0 {
		t.Errorf("models of an unknown image = %+v", got)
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
