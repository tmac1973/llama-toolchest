package radconvert

import (
	"slices"
	"strings"
	"testing"

	"github.com/tmac1973/llama-toolchest/internal/monitor"
	"github.com/tmac1973/llama-toolchest/internal/radiance"
)

func TestTargetPresets4xR9700(t *testing.T) {
	m := monitor.Metrics{
		GPU: []monitor.GPUInfo{
			{Index: 0, Name: "AMD Radeon AI PRO R9700", VRAMTotalMiB: 32768, Arch: "gfx1201"},
			{Index: 1, Name: "AMD Radeon AI PRO R9700", VRAMTotalMiB: 32768, Arch: "gfx1201"},
			{Index: 2, Name: "AMD Radeon AI PRO R9700", VRAMTotalMiB: 32768, Arch: "gfx1201"},
			{Index: 3, Name: "AMD Radeon AI PRO R9700", VRAMTotalMiB: 32768, Arch: "gfx1201"},
			{Index: 4, Name: "AMD Radeon Graphics", VRAMTotalMiB: 512, IsIGPU: true},
		},
		Memory: monitor.MemoryInfo{TotalMiB: 131072},
	}
	presets := TargetPresets(m)
	if len(presets) != 3 {
		t.Fatalf("len(presets) = %d, want 3 (tp=1,2,4); got %+v", len(presets), presets)
	}
	if presets[0].Target.TP != 1 || presets[1].Target.TP != 2 || presets[2].Target.TP != 4 {
		t.Errorf("TPs = %d,%d,%d; want 1,2,4", presets[0].Target.TP, presets[1].Target.TP, presets[2].Target.TP)
	}
	if presets[0].Target.HostRAMBudgetMiB != 131072-radiance.FreeHostMiB {
		t.Errorf("HostRAMBudgetMiB = %d", presets[0].Target.HostRAMBudgetMiB)
	}
}

func TestPlanDense27BAndInfeasible400BAndMoEOffload(t *testing.T) {
	img := ImageInfo{
		Architectures: []string{"gemma4", "qwen35_bf16", "glm5next"},
		Recipes: []StockRecipe{
			{Name: "gemma4-iq4r.recipe", ArchHints: []string{"gemma4"}, QuantFamily: "IQ4R", EstBPW: 4.4, NeedsCalib: true},
			{Name: "gemma4-bf16.recipe", ArchHints: []string{"gemma4"}, QuantFamily: "BF16", EstBPW: 16.0, NeedsCalib: false},
		},
	}

	// ~27B dense model on 1x 32GB R9700: iq4r fits, bf16 does not.
	dense27B := ModelSpec{
		ModelType: "gemma4", NumLayers: 48, HiddenSize: 4608, IntermediateSize: 18432,
		NumAttentionHeads: 32, NumKVHeads: 8, HeadDim: 144, VocabSize: 256000, MaxPositionEmbeddings: 131072,
		EstimatedDenseBytesBF16: 54 << 30, EstimatedTotalParams: 27_000_000_000,
	}
	plan1 := Plan(dense27B, img, TargetSpec{TP: 1, VRAMPerGPUMiB: 32768, TargetContextTokens: 32768, KVCacheDType: "i8"}, nil)
	if !plan1.Feasible || !plan1.ArchSupported {
		t.Fatalf("27B plan1 not feasible/supported: %+v", plan1)
	}
	if plan1.Candidates[0].Verdict != VerdictFitsVRAM || plan1.Candidates[0].Recipe.QuantFamily != "IQ4R" {
		t.Errorf("best candidate = %+v, want IQ4R fits_vram", plan1.Candidates[0])
	}
	if plan1.Candidates[1].Verdict != VerdictNotPossible {
		t.Errorf("bf16 candidate verdict = %q, want not_possible on 1x32GB", plan1.Candidates[1].Verdict)
	}

	// Huge 400B dense model on 1x 32GB: impossible, MinViableTarget suggests higher tp.
	huge400B := ModelSpec{
		ModelType: "gemma4", NumLayers: 96, HiddenSize: 16384, IntermediateSize: 53248,
		NumAttentionHeads: 128, NumKVHeads: 8, HeadDim: 128, VocabSize: 128000, MaxPositionEmbeddings: 131072,
		EstimatedDenseBytesBF16: 800 << 30, EstimatedTotalParams: 400_000_000_000,
	}
	planHuge := Plan(huge400B, img, TargetSpec{TP: 1, VRAMPerGPUMiB: 32768, TargetContextTokens: 32768, KVCacheDType: "i8"}, nil)
	if planHuge.Feasible {
		t.Fatalf("400B on 1x32GB should not be feasible")
	}
	if planHuge.MinViableTarget == nil || planHuge.MinViableTarget.TP < 8 {
		t.Errorf("MinViableTarget = %+v, want tp>=8", planHuge.MinViableTarget)
	}

	// Large MoE model: doesn't fit VRAM on 1x32GB, but fits with MoE host offload.
	largeMoE := ModelSpec{
		ModelType: "glm5next", NumLayers: 46, HiddenSize: 4096, IntermediateSize: 12288, MoEIntermediateSize: 1536,
		NumAttentionHeads: 32, NumKVHeads: 8, HeadDim: 128, VocabSize: 151936, MaxPositionEmbeddings: 131072,
		IsMoE: true, NumExperts: 128, NumExpertsPerTok: 8, MoELayers: 43,
		EstimatedDenseBytesBF16: 12 << 30, EstimatedExpertBytesBF16: 180 << 30,
	}
	customIQ4 := StockRecipe{Name: "custom-iq4.recipe", ArchHints: []string{"glm5next"}, QuantFamily: "IQ4R", EstBPW: 4.2, NeedsCalib: false}
	noOffload := Plan(largeMoE, img, TargetSpec{TP: 1, VRAMPerGPUMiB: 32768, HostRAMBudgetMiB: 96 * 1024, AllowMoEOffload: false}, []StockRecipe{customIQ4})
	if noOffload.Feasible {
		t.Fatalf("largeMoE should not fit without offload on 1x32GB")
	}
	withOffload := Plan(largeMoE, img, TargetSpec{TP: 1, VRAMPerGPUMiB: 32768, HostRAMBudgetMiB: 96 * 1024, AllowMoEOffload: true}, []StockRecipe{customIQ4})
	if !withOffload.Feasible || withOffload.Candidates[0].Verdict != VerdictFitsOffload || withOffload.Candidates[0].HostPoolMiB <= 0 {
		t.Errorf("largeMoE with offload = %+v, want fits_offload with HostPoolMiB > 0", withOffload.Candidates[0])
	}
}

func TestPlanCalibLayerChunks(t *testing.T) {
	spec := ModelSpec{NumLayers: 48, HiddenSize: 5120, IntermediateSize: 20480}
	// Plenty of RAM (512 GiB; 50% budget = 256 GiB > ~178 GiB Hessians) -> single pass.
	chunks, est := PlanCalibLayerChunks(spec, 512*1024)
	if len(chunks) != 1 || chunks[0] != (LayerRange{0, 48}) || est <= 0 {
		t.Errorf("abundant RAM chunks = %+v, est=%d", chunks, est)
	}
	// Tight RAM (64 GiB) -> multiple chunks covering 0..48 contiguously.
	tight, _ := PlanCalibLayerChunks(spec, 64*1024)
	if len(tight) < 2 || tight[0].Start != 0 || tight[len(tight)-1].End != 48 {
		t.Errorf("tight RAM chunks = %+v, want >=2 contiguous chunks", tight)
	}
	// Manual override.
	manual, err := ParseCalibLayersOverride("0:16,16:32,32:48", 48)
	if err != nil || len(manual) != 3 {
		t.Errorf("manual override = %+v, %v", manual, err)
	}
	if _, err := ParseCalibLayersOverride("0:99", 48); err == nil {
		t.Errorf("out of bounds override should fail")
	}
}

func TestPlanFiltersImageRecipesAndBogusIndexSize(t *testing.T) {
	spec := ModelSpec{
		ModelType:                "qwen4_moe",
		Architectures:            []string{"Qwen4MoeForCausalLM"},
		NumLayers:                40,
		HiddenSize:               2048,
		NumAttentionHeads:        16,
		NumKVHeads:               4,
		HeadDim:                  128,
		IsMoE:                    true,
		NumExperts:               256,
		NumExpertsPerTok:         8,
		EstimatedDenseBytesBF16:  4 << 30,
		EstimatedExpertBytesBF16: 65 << 30,
		IndexTotalBytes:          3869925683584, // bogus 3.87 TB upstream metadata
	}
	img := ImageInfo{
		Architectures: []string{"qwen4exp_fp8"},
		Recipes: []StockRecipe{
			ParseStockRecipe("qwen-image-edit-2511-iq4r-v4.recipe", "", "blk.*.ffn_down.weight gptq codes=u4 calib=$CALIB\n"),
			ParseStockRecipe("qwen4-35b-a3b-iqr-v4.recipe", "", "blk.*.ffn_down_exps.weight gptq codes=u4 tcq=16 calib=$CALIB\n"),
		},
	}
	plan := Plan(spec, img, TargetSpec{TP: 1, VRAMPerGPUMiB: 32768, TargetContextTokens: 32768}, nil)
	if len(plan.Candidates) != 1 || plan.Candidates[0].Recipe.Name != "qwen4-35b-a3b-iqr-v4.recipe" {
		t.Fatalf("expected only qwen4 LLM recipe, got %+v", plan.Candidates)
	}
	if plan.Candidates[0].EstimatedRADBytes > 40<<30 {
		t.Errorf("bogus IndexTotalBytes inflated EstimatedRADBytes to %d", plan.Candidates[0].EstimatedRADBytes)
	}

	// 2-letter recipe prefix ("hy" from hy-memory-30b-a3b) must not match hyv4flash.
	hy4 := ModelSpec{
		ModelType:     "hy_v4_flash",
		Architectures: []string{"HYV4FlashForConditionalGeneration"},
		NumLayers:     42,
		HiddenSize:    3072,
	}
	hyImg := ImageInfo{
		ImageRef:      "stilldeadcode/radiance:2.13.0",
		Architectures: []string{"hyv3", "hyv4flash"},
		Recipes: []StockRecipe{
			ParseStockRecipe("hy-memory-30b-a3b-bf16-w4.recipe", "", "blk.*.attn_output.weight rtn codes=u4 zero=u8 group=128 scale=f16\n"),
		},
	}
	hyPlan := Plan(hy4, hyImg, TargetSpec{TP: 4, VRAMPerGPUMiB: 32768, TargetContextTokens: 32768}, nil)
	if !hyPlan.ArchSupported || hyPlan.HasStockRecipe {
		t.Errorf("hyv4flash without stock recipe: ArchSupported=%v HasStockRecipe=%v", hyPlan.ArchSupported, hyPlan.HasStockRecipe)
	}
	if !strings.Contains(hyPlan.RecipeWarning, "no verified stock conversion recipe") {
		t.Errorf("expected RecipeWarning, got %q", hyPlan.RecipeWarning)
	}
	for _, c := range hyPlan.Candidates {
		if c.Recipe.Name == "hy-memory-30b-a3b-bf16-w4.recipe" {
			t.Errorf("unrelated hy-memory (HYV3) recipe should not be offered as a candidate for hy_v4_flash")
		}
	}
}

func TestPlanRanksExactRepoFirstAndSkipsAutoRoundForBF16(t *testing.T) {
	spec := ModelSpec{
		SourceRepo:               "ukisai/Swift-Qwen4-35B-A3B",
		ModelType:                "qwen4_moe",
		Architectures:            []string{"Qwen4MoeForConditionalGeneration"},
		NumLayers:                40,
		FullAttentionLayers:      10,
		HiddenSize:               2048,
		NumAttentionHeads:        16,
		NumKVHeads:               4,
		HeadDim:                  128,
		IsMoE:                    true,
		NumExperts:               256,
		NumExpertsPerTok:         8,
		EstimatedDenseBytesBF16:  4 << 30,
		EstimatedExpertBytesBF16: 65 << 30,
	}
	img := ImageInfo{
		Architectures: []string{"qwen4exp_fp8"},
		Recipes: []StockRecipe{
			ParseStockRecipe("qwen4exp-autoround-i8-hc8m.recipe", "", "# released as AutoRound int4\nblk.*.attn_q.weight rtn codes=i8\n"),
			ParseStockRecipe("qwen4-35b-a3b-iq5r-df2.recipe", "", "# Qwen/Qwen4-35B-A3B with --draft-model\nblk.*.ffn_down_exps.weight gptq codes=u4 calib=$CALIB\n"),
			ParseStockRecipe("qwen4-35b-a3b-swift-iqr-v4.recipe", "", "# ukisai/Swift-Qwen4-35B-A3B from BF16\nblk.*.ffn_down_exps.weight gptq codes=u4 tcq=16 calib=$CALIB\n"),
		},
	}
	plan := Plan(spec, img, TargetSpec{TP: 2, VRAMPerGPUMiB: 32768, TargetContextTokens: 1048576, KVCacheDType: "i8"}, nil)
	if len(plan.Candidates) != 2 {
		t.Fatalf("expected AutoRound recipe excluded for BF16 repo, got %d candidates: %+v", len(plan.Candidates), plan.Candidates)
	}
	if plan.Candidates[0].Recipe.Name != "qwen4-35b-a3b-swift-iqr-v4.recipe" || !plan.Candidates[0].ExactRepoMatch {
		t.Errorf("expected exact-repo Swift recipe #1, got %+v", plan.Candidates[0].Recipe.Name)
	}
}

// A custom recipe is in the plan next to matching stock recipes, also when
// its text names no architecture. It does not count as a stock match.
func TestPlanKeepsCustomRecipe(t *testing.T) {
	spec := ModelSpec{ModelType: "gemma4", HiddenSize: 1024, NumLayers: 8, EstimatedTotalParams: 1e9}
	img := ImageInfo{Architectures: []string{"gemma4"}, Recipes: []StockRecipe{
		{Name: "gemma4-iq4r.recipe", ArchHints: []string{"gemma4"}, QuantFamily: "IQ4R", EstBPW: 4.2},
	}}
	target := TargetSpec{TP: 1, VRAMPerGPUMiB: 32768, HostRAMBudgetMiB: 64 * 1024}
	custom := ParseStockRecipe("custom.recipe", "", "blk.*.w rtn codes=i8\n")
	names := func(p FitPlan) (out []string) {
		for _, c := range p.Candidates {
			out = append(out, c.Recipe.Name)
		}
		return out
	}

	plan := Plan(spec, img, target, []StockRecipe{custom})
	if got := names(plan); !slices.Equal(got, []string{"gemma4-iq4r.recipe", "custom.recipe"}) {
		t.Errorf("candidates %v", got)
	}
	img.Recipes = []StockRecipe{{Name: "qwen4-iq4r.recipe", ArchHints: []string{"qwen4"}, QuantFamily: "IQ4R", EstBPW: 4.2}}
	plan = Plan(spec, img, target, []StockRecipe{custom})
	if got := names(plan); !slices.Equal(got, []string{"custom.recipe"}) || plan.HasStockRecipe {
		t.Errorf("candidates %v, stock recipe %v; want only the custom one", got, plan.HasStockRecipe)
	}
}
