package radconvert

import (
	"strings"
	"testing"
)

// The plan for each model with a tested recipe puts that recipe first, also
// when another recipe of the image names the model's repository.
func TestPlanPutsTheTestedRecipeFirst(t *testing.T) {
	const i8 = "blk.*.attn_*.weight rtn codes=i8 group=128 scale=bf16\nblk.*.ffn_*.weight rtn codes=i8 group=128 scale=bf16\n"
	for _, tt := range []struct {
		spec ModelSpec
		want string
	}{
		{denseSpec("LiquidAI/LFM3-1.7B", "lfm3"), "lfm3-1.7b-iq8r.recipe"},
		{denseSpec("google/gemma-4-E2B-it", "gemma4"), "gemma4-e4b-bf16-w4a8.recipe"},
		{denseSpec("google/gemma-4-E4B-it", "gemma4"), "gemma4-e4b-bf16-w4a8.recipe"},
		{moeSpec("inclusionAI/Ling-3.0-tiny", "bailing_hybrid"), "ling-3.0-tiny-iq8r.recipe"},
		{denseSpec("Qwen/Qwen3.5-9B", "qwen3_5"), "matilda-quokka-1-40b-iq8r.recipe"},
		{moeSpec("google/gemma-4-26B-A4B-it", "gemma4"), "gemma4-26b-a4b-df-i8.recipe"},
		{denseSpec("google/gemma-4-31B-it", "gemma4"), "gemma4-31b-dense-bf16-w4a8.recipe"},
		{moeSpec("Qwen/Qwen4-35B-A3B", "qwen4_moe"), "qwen4-35b-a3b-iqr-v4.recipe"},
		{moeSpec("ukisai/Swift-Qwen4-35B-A3B", "qwen4_moe"), "qwen4-35b-a3b-swift-iqr-v4.recipe"},
		{moeSpec("zai-org/GLM-5.3-Flash", "glm5_next"), "glm53-iqr-v4.recipe"},
	} {
		repo := tt.spec.SourceRepo
		img := ImageInfo{Recipes: []StockRecipe{
			ParseStockRecipe("rival.recipe", "", "# rad-convert "+repo+"\n"+i8),
			ParseStockRecipe(tt.want, "", "# x\n"+i8),
		}}
		// The folder of a downloaded checkpoint is the same model.
		for _, source := range []string{repo, strings.ToLower(strings.Replace(repo, "/", "--", 1))} {
			tt.spec.SourceRepo = source
			plan := Plan(tt.spec, img, TargetSpec{TP: 4, VRAMPerGPUMiB: 32768, TargetContextTokens: 32768}, nil)
			if len(plan.Candidates) != 2 || plan.Candidates[0].Recipe.Name != tt.want || !plan.Candidates[0].Recommended {
				t.Errorf("%s: candidates = %+v", source, plan.Candidates)
			}
		}
	}
	// A model without a tested recipe gets the one that names it.
	spec := denseSpec("google/gemma-4-E4B-other", "gemma4")
	img := ImageInfo{Recipes: []StockRecipe{
		ParseStockRecipe("gemma4-e4b-bf16-w4a8.recipe", "", "# x\n"+i8),
		ParseStockRecipe("rival.recipe", "", "# rad-convert "+spec.SourceRepo+"\n"+i8),
	}}
	if c := Plan(spec, img, TargetSpec{TP: 1, VRAMPerGPUMiB: 32768}, nil).Candidates; len(c) != 2 || c[0].Recipe.Name != "rival.recipe" {
		t.Errorf("candidates = %+v", c)
	}
}
