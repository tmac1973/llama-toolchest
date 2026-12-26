package radconvert

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/tmac1973/llama-toolchest/internal/llmcall"
	"github.com/tmac1973/llama-toolchest/internal/testutil/llamatest"
)

type testLLMBackend struct {
	url string
}

func (b testLLMBackend) Busy() string      { return "" }
func (b testLLMBackend) RouterURL() string { return b.url }
func (b testLLMBackend) Prepare(_ context.Context, id string) (llmcall.Target, error) {
	return llmcall.Target{RouterName: id, BaseURL: b.url}, nil
}

func newTestLLM(t *testing.T, answer string) *llmcall.Client {
	t.Helper()
	srv := llamatest.NewRouter(t, func(*http.Request, []byte) any {
		return llamatest.Content(answer)
	})
	return &llmcall.Client{Backend: testLLMBackend{url: srv.URL}}
}

func TestAdviseRecipeDeterministicRecheck(t *testing.T) {
	// Propose a custom recipe with invalid syntax -> must be flagged in CustomRecipeError.
	badAns, _ := json.Marshal(map[string]any{
		"summary":                 "Try custom recipe",
		"recommended_recipe":      "gemma4-iq4r.recipe",
		"recommend_calibration":   true,
		"recommend_kld":           true,
		"recommended_calib_gpus":  8,
		"tradeoffs":               []string{"Calibration improves tool-calling accuracy"},
		"custom_recipe_text":      "blk.*.attn_q.weight badquant codes=i4",
		"custom_recipe_rationale": "Custom test",
	})
	llm := newTestLLM(t, string(badAns))
	spec := ModelSpec{
		ModelType: "gemma4", NumLayers: 48, HiddenSize: 4096, IntermediateSize: 36864,
		NumAttentionHeads: 32, NumKVHeads: 8, HeadDim: 128, EstimatedDenseBytesBF16: 54 << 30,
	}
	img := ImageInfo{Architectures: []string{"gemma4"}}
	plan := Plan(spec, img, TargetSpec{TP: 1, VRAMPerGPUMiB: 32768}, nil)

	adv, err := AdviseRecipe(context.Background(), llm, "radiance:main:m", "draft_recipe", spec, plan, img, "fit on 1x R9700", 4)
	if err != nil {
		t.Fatalf("AdviseRecipe: %v", err)
	}
	if !strings.Contains(adv.CustomRecipeError, "syntax validation") {
		t.Errorf("expected syntax error on bad custom recipe, got %+v", adv)
	}
	if adv.RecommendedCalibGPUs == nil || *adv.RecommendedCalibGPUs != 4 {
		t.Errorf("expected RecommendedCalibGPUs clamped to 4, got %+v", adv.RecommendedCalibGPUs)
	}

	// Propose a valid custom recipe that fits -> VerifiedFit populated with no error.
	goodAns, _ := json.Marshal(map[string]any{
		"summary":                 "4-bit fits cleanly",
		"recommended_recipe":      "assistant-custom.recipe",
		"recommend_calibration":   false,
		"recommend_kld":           true,
		"recommended_calib_gpus":  2,
		"tradeoffs":               []string{"Fast RTN"},
		"custom_recipe_text":      "blk.*.attn_q.weight rtn codes=i4 group=128 scale=f16\nblk.*.ffn_*.weight rtn codes=i4 group=128 scale=f16\n",
		"custom_recipe_rationale": "Fits 32GB",
	})
	llmGood := newTestLLM(t, string(goodAns))
	adv2, err := AdviseRecipe(context.Background(), llmGood, "radiance:main:m", "draft_recipe", spec, plan, img, "fit 1x32GB", 4)
	if err != nil {
		t.Fatalf("AdviseRecipe good: %v", err)
	}
	if adv2.CustomRecipeError != "" || adv2.VerifiedFit == nil || adv2.VerifiedFit.Verdict != VerdictFitsVRAM {
		t.Errorf("unexpected VerifiedFit: %+v", adv2)
	}
}

func TestDiagnoseFailureAndGenerateCorpusAndExtractCard(t *testing.T) {
	diagAns, _ := json.Marshal(map[string]any{
		"summary":    "Calibration ran out of host memory",
		"root_cause": "All 48 layers accumulated Hessians at once.",
		"fixes": []map[string]any{{
			"kind":                  "split_calib_layers",
			"title":                 "Split calibration into 12-layer chunks",
			"explanation":           "Fits comfortably under host RAM.",
			"calib_layers_override": "chunk=12",
			"strip_calib":           nil,
			"suggested_image":       nil,
			"suggested_recipe_text": nil,
		}},
	})
	diag, err := DiagnoseFailure(context.Background(), newTestLLM(t, string(diagAns)), "default",
		Job{CurrentStage: StageCalibrate, Error: "exit code 137"}, "OOM killed", nil)
	if err != nil {
		t.Fatalf("DiagnoseFailure: %v", err)
	}
	if len(diag.SuggestedFixes) != 1 || diag.SuggestedFixes[0].Patch == nil || *diag.SuggestedFixes[0].Patch.CalibLayersOverride != "chunk=12" {
		t.Errorf("unexpected diagnosis: %+v", diag)
	}

	corpusAns := `{"prompts":["Explain Go generics with a concise example.","Compare Rust Pin and Unpin in async traits."]}`
	lines, err := GenerateCorpus(context.Background(), newTestLLM(t, corpusAns), "default", "Go and Rust", 2)
	if err != nil || len(lines) != 2 {
		t.Fatalf("GenerateCorpus = %v, %v", lines, err)
	}

	cardAns, _ := json.Marshal(map[string]any{
		"draft_method":        "dflash2",
		"draft_repo":          "org/model-dflash2",
		"chat_template_note":  nil,
		"recommended_context": 131072,
		"temperature":         0.7,
		"top_p":               0.9,
		"top_k":               nil,
		"min_p":               nil,
		"extra_yaml":          "kv-cache-dtype: i8",
		"notes":               []string{"Supports DFlash2 speculative head"},
		"sampling_quote":      "Use temperature 0.7 and top_p 0.9.",
		"draft_quote":         "Pair with org/model-dflash2.",
		"context_quote":       "Supports 128K context.",
	})
	hints, err := ExtractModelCard(context.Background(), newTestLLM(t, string(cardAns)), "default", "Use temperature 0.7...", ModelSpec{ModelType: "gemma4"})
	if err != nil || hints.DraftMethod != "dflash2" || hints.RecommendedContext != 131072 {
		t.Errorf("ExtractModelCard = %+v, %v", hints, err)
	}
}
