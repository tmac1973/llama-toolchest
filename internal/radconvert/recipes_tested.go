package radconvert

import "strings"

// testedRecipes has the recipe that toolchest recommends for a repository.
// "rad-convert --plan-only" accepts each of them for the published
// checkpoint. Add a pair only when a conversion was tested and the planner
// would pick another recipe: it picks one for every other model by itself.
var testedRecipes = map[string]string{
	"LiquidAI/LFM3-1.7B":         "lfm3-1.7b-iq8r.recipe",
	"google/gemma-4-E2B-it":      "gemma4-e4b-bf16-w4a8.recipe",
	"google/gemma-4-E4B-it":      "gemma4-e4b-bf16-w4a8.recipe",
	"google/gemma-4-26B-A4B-it":  "gemma4-26b-a4b-df-i8.recipe",
	"google/gemma-4-31B-it":      "gemma4-31b-dense-bf16-w4a8.recipe",
	"inclusionAI/Ling-3.0-tiny":  "ling-3.0-tiny-iq8r.recipe",
	"Qwen/Qwen3.5-9B":            "matilda-quokka-1-40b-iq8r.recipe",
	"Qwen/Qwen4-35B-A3B":         "qwen4-35b-a3b-iqr-v4.recipe",
	"ukisai/Swift-Qwen4-35B-A3B": "qwen4-35b-a3b-swift-iqr-v4.recipe",
	"zai-org/GLM-5.3-Flash":      "glm53-iqr-v4.recipe",
}

// testedRecipe returns the tested recipe for a repository, "" for one
// without.
func testedRecipe(repo string) string {
	key := repoKey(repo)
	for r, recipe := range testedRecipes {
		if strings.EqualFold(r, key) {
			return recipe
		}
	}
	return ""
}
