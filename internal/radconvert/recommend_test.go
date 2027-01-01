package radconvert

import (
	"slices"
	"strings"
	"testing"
)

// stockImage is an image with the header lines and rules of real recipes, as
// far as the choice of a recipe depends on them.
func stockImage() ImageInfo {
	const i8 = "blk.*.attn_*.weight rtn codes=i8 group=128 scale=bf16\nblk.*.ffn_*.weight rtn codes=i8 group=128 scale=bf16\n"
	const i4 = "blk.*.attn_*.weight rtn codes=u4 group=128 scale=f16\nblk.*.ffn_*.weight rtn codes=u4 group=128 scale=f16\n"
	const wide = "#   rad-convert <Qwen3.8-27B bf16 checkpoint> --draft-model <z-lab/Qwen3.8-27B-DFlash2> \\\n#       --set quantization_config.quant_method=w8a8 -o x.rad\n"
	img := ImageInfo{
		Architectures: []string{"gemma4_bf16", "gptoss", "qwen35_bf16", "qwen3vl", "readout_w8a8", "spark25_bf16"},
		ArchPlugins: []ArchPluginInfo{
			{Plugin: "gptoss", ModelTypes: []string{"gptoss"}, InputFormats: []string{"(unquantised)"}},
			{Plugin: "qwen35_fp8", ModelTypes: []string{"qwen35", "qwen35moe"}, InputFormats: []string{"fp8_e4m3", "w8a8_fwht128"}},
			{Plugin: "qwen35_bf16", ModelTypes: []string{"qwen35"}, InputFormats: []string{"(unquantised)"}},
		},
	}
	for _, r := range []struct{ name, content string }{
		{"gemma4-26b-a4b-df-i8", "#   rad-convert <gemma-4-26B-A4B-it> --draft-model <gemma-4-26B-A4B-it-DFlash> \\\nblk.*.ffn_*_exps.*.weight rtn codes=i8 group=128 scale=bf16\ndflash.fc.weight rtn codes=i8\n"},
		{"gemma4-26b-a4b-iq8r-v4-i8e", "#   rad-convert <gemma-4-26B-A4B-it-pad2176> --draft-model <gemma-4-26B-A4B-it-DFlash> \\\n" + i8},
		{"gemma4-31b-dense-bf16-w4a8", "# (arch/common)\n#   rad-convert <gemma-4-31B-it> [--draft-model <x>] -o x.rad\n" + i4},
		{"gemma4-31b-dense-bf16-w4a8-df", "#   rad-convert <gemma-4-31B-it> --draft-model <z-lab/gemma-4-31B-it-DFlash> -o x.rad\ndflash.fc.weight rtn codes=i8\n" + i4},
		{"gemma4-31b-dense-w4a8", "#   rad-convert <gemma-4-31B-it-qat-w4a16-ct checkpoint> \\\n" + i4},
		{"gemma4-e4b-bf16-w4a8", "# x\n" + i4},
		{"gpt-oss-20b-iq4r-v4", "#   python3 tools/gptoss_prep.py <gpt-oss-20b-hf> <gpt-oss-20b-bf16> --pad 3072\n" + i4},
		{"matilda-quokka-1-40b-iq8r", "#   rad-convert <Matilda-Quokka-1-40B> \\\n" + i8},
		{"ornith-1.5-9b-iq4r-l-v4", "#   python3 tools/vhead.py --keep-lm-head BF16 VHEAD x.cls\n" + i4},
		{"q36-35b-a3b-iq8r", "# x\n" + i8},
		{"q38-27b-iq6r-l-v4", "# x\nblk.0.ffn_down.weight gptq codes=u6 calib=$CALIB\nblk.63.ffn_down.weight gptq codes=u6 calib=$CALIB\n"},
		{"q38-27b-iq8r", wide + "dflash.fc.weight rtn codes=i8\n" + strings.ReplaceAll(i8, "rtn", "gptq calib=$CALIB")},
		{"q38-27b-w4a16", "#   rad-convert <int4 release> --recipe x\n" + i4},
		{"qwen3vl-32b-w4a8", "# x\n" + i4},
		{"qwen35-readout-iq8r", "# x\n" + i8},
		{"sage-a1.5-fp8", "# rad-convert InternScience/Sage-A1.5-FP8\n" + i8},
		{"spark-x26-4b-iq8r-keep12", "# x\nblk.2.ffn_*.weight rtn codes=i8\nblk.3.ffn_*.weight rtn codes=i8\n"},
	} {
		img.Recipes = append(img.Recipes, ParseStockRecipe(r.name+".recipe", "", r.content))
	}
	return img
}

func denseSpec(repo, modelType string) ModelSpec {
	return ModelSpec{
		SourceRepo: repo, ModelType: modelType, NumLayers: 32, HiddenSize: 4096, IntermediateSize: 12288,
		NumAttentionHeads: 16, NumKVHeads: 4, HeadDim: 256, VocabSize: 250000, MaxPositionEmbeddings: 262144,
		EstimatedDenseBytesBF16: 18 << 30,
	}
}

func moeSpec(repo, modelType string) ModelSpec {
	s := denseSpec(repo, modelType)
	s.IsMoE, s.NumExperts, s.NumExpertsPerTok, s.MoELayers, s.MoEIntermediateSize = true, 128, 8, 32, 1024
	s.EstimatedDenseBytesBF16, s.EstimatedExpertBytesBF16 = 6<<30, 40<<30
	return s
}

// Each recommended recipe here is one that rad-convert 2.13.0 accepts for the
// checkpoint with --plan-only, and each that is missing is one it refuses.
func TestPlanRecommendsARecipeThatFitsTheCheckpoint(t *testing.T) {
	img := stockImage()
	for _, tt := range []struct {
		spec ModelSpec
		want string
		// others are the next recipes, in their order.
		others []string
	}{
		// The version is part of the architecture, and no 9B recipe reads the
		// published checkpoint.
		{denseSpec("Qwen/Qwen3.5-9B", "qwen3_5"), "matilda-quokka-1-40b-iq8r",
			[]string{"q38-27b-iq8r", "q38-27b-iq6r-l-v4", "ornith-1.5-9b-iq4r-l-v4"}},
		{denseSpec("Qwen/Qwen3.8-27B", "qwen3_5"), "q38-27b-iq6r-l-v4",
			[]string{"q38-27b-iq8r", "matilda-quokka-1-40b-iq8r", "ornith-1.5-9b-iq4r-l-v4"}},
		{moeSpec("google/gemma-4-26B-A4B-it", "gemma4"), "gemma4-26b-a4b-df-i8", []string{"gemma4-26b-a4b-iq8r-v4-i8e"}},
		// The folder of a downloaded checkpoint.
		{denseSpec("google--gemma-4-31B-it", "gemma4"), "gemma4-31b-dense-bf16-w4a8",
			[]string{"gemma4-31b-dense-bf16-w4a8-df", "gemma4-e4b-bf16-w4a8"}},
		{denseSpec("someone/gemma-4-E4B-tuned", "gemma4"), "gemma4-e4b-bf16-w4a8",
			[]string{"gemma4-31b-dense-bf16-w4a8", "gemma4-31b-dense-bf16-w4a8-df"}},
		{denseSpec("Qwen/Qwen3-VL-32B", "qwen3_vl"), "qwen3vl-32b-w4a8", nil},
	} {
		plan := Plan(tt.spec, img, TargetSpec{TP: 2, VRAMPerGPUMiB: 32768, TargetContextTokens: 32768}, nil)
		var names []string
		for i, c := range plan.Candidates {
			names = append(names, strings.TrimSuffix(c.Recipe.Name, ".recipe"))
			if c.Recommended != (i == 0) {
				t.Errorf("%s: recipe %d is recommended = %v", tt.spec.SourceRepo, i, c.Recommended)
			}
		}
		if want := append([]string{tt.want}, tt.others...); !slices.Equal(names, want) {
			t.Errorf("%s:\n got %q\nwant %q", tt.spec.SourceRepo, names, want)
		}
	}
}

func TestPlanNamesADrafterOnlyForItsModel(t *testing.T) {
	img := stockImage()
	needs := func(spec ModelSpec, recipe string) string {
		for _, c := range Plan(spec, img, TargetSpec{TP: 2, VRAMPerGPUMiB: 32768}, nil).Candidates {
			if c.Recipe.Name == recipe+".recipe" {
				if !c.Recipe.NeedsDraftModel {
					return "none"
				}
				return c.Recipe.SuggestedDraftRepo
			}
		}
		return "no such recipe"
	}
	small, large := denseSpec("Qwen/Qwen3.5-9B", "qwen3_5"), denseSpec("Qwen/Qwen3.8-27B", "qwen3_5")
	for _, tt := range []struct {
		spec         ModelSpec
		recipe, want string
	}{
		{large, "q38-27b-iq8r", "z-lab/Qwen3.8-27B-DFlash2"},
		{small, "q38-27b-iq8r", "none"},
		{denseSpec("google/gemma-4-31B-it", "gemma4"), "gemma4-31b-dense-bf16-w4a8", "none"},
		{denseSpec("google/gemma-4-31B-it", "gemma4"), "gemma4-31b-dense-bf16-w4a8-df", "z-lab/gemma-4-31B-it-DFlash"},
		// Its drafter has no repository, and it works without one.
		{moeSpec("google/gemma-4-26B-A4B-it", "gemma4"), "gemma4-26b-a4b-df-i8", "none"},
	} {
		if got := needs(tt.spec, tt.recipe); got != tt.want {
			t.Errorf("%s with %s: drafter %q, want %q", tt.spec.SourceRepo, tt.recipe, got, tt.want)
		}
	}
}

// Radiance reads gpt-oss only after a tool of its sources has changed the
// checkpoint, and does not read the published format at all.
func TestPlanWarnsAboutACheckpointThatNeedsPreparation(t *testing.T) {
	img := stockImage()
	spec := moeSpec("openai/gpt-oss-20b", "gpt_oss")
	target := TargetSpec{TP: 1, VRAMPerGPUMiB: 32768}
	plan := Plan(spec, img, target, nil)
	if len(plan.Candidates) != 1 || plan.Candidates[0].Recommended || plan.Candidates[0].Recipe.PrepTool != "tools/gptoss_prep.py" {
		t.Errorf("candidates = %+v", plan.Candidates)
	}
	if !strings.Contains(plan.RecipeWarning, "changed checkpoint") {
		t.Errorf("warning = %q", plan.RecipeWarning)
	}
	spec.QuantMethod = "mxfp4"
	if plan = Plan(spec, img, target, nil); !strings.Contains(plan.RecipeWarning, "stored as mxfp4") {
		t.Errorf("warning = %q", plan.RecipeWarning)
	}
	for _, m := range RecipeModels(img, "") {
		if strings.Contains(m.Repo, "gpt-oss") {
			t.Errorf("the list of models has %s", m.Repo)
		}
	}
}

func TestSizeEstimateFollowsTheRules(t *testing.T) {
	spec := denseSpec("x/y", "spark2_5")
	spec.NumLayers = 4
	spec.TieWordEmbeddings = true
	gib := func(content string) float64 {
		fit := evaluateRecipe(spec, ParseStockRecipe("x.recipe", "", content), TargetSpec{TP: 1, VRAMPerGPUMiB: 32768}, true)
		return float64(fit.EstimatedRADBytes) / (1 << 30)
	}
	const mlp = 4 * 3 * 4096 * 12288 * 2.0 / (1 << 30)
	near := func(what string, got, want float64) {
		t.Helper()
		if got < want*0.99 || got > want*1.01 {
			t.Errorf("%s: %.2f GiB, want %.2f", what, got, want)
		}
	}
	near("no rule", gib("# bf16\n"), 18)
	near("all layers", gib("blk.*.ffn_*.weight rtn codes=i8 group=128 scale=bf16\n"), 18-mlp/2*0.99)
	near("two of four layers", gib("blk.2.ffn_*.weight rtn codes=i8 group=128 scale=bf16\nblk.3.ffn_*.weight rtn codes=i8 group=128 scale=bf16\n"), 18-mlp/4*0.99)
	near("the first rule counts", gib("blk.*.ffn_*.weight cast dtype=bf16\nblk.*.ffn_*.weight rtn codes=i8\n"), 18)
	near("a table of 4 bits", gib("blk.*.ffn_*.weight gptq table=w4nl group=64 scale=fp8_e4m3\n"), 18-mlp*0.74)
	// What the config does not explain is there too.
	spec.IndexTotalBytes = 22 << 30
	near("with more in the index", gib("# bf16\n"), 22)

	// An n-gram table is part of the file, but it needs no VRAM.
	fit := func() RecipeFit {
		return evaluateRecipe(spec, ParseStockRecipe("x.recipe", "", "blk.*.ple_ngram.weight rtn codes=fp8_e4m3\n"), TargetSpec{TP: 1, VRAMPerGPUMiB: 32768}, true)
	}
	plain := fit()
	spec.HasNGramTable = true
	table := fit()
	if table.EstimatedRADBytes != plain.EstimatedRADBytes || table.EstimatedRADBytes>>30 != 20 {
		t.Errorf("file sizes = %d and %d", plain.EstimatedRADBytes, table.EstimatedRADBytes)
	}
	near("the VRAM that the table does not need", float64(plain.PerGPUWeightsMiB-table.PerGPUWeightsMiB)/1024, 2.06)
	if !strings.Contains(table.Reason, "n-gram table (2.1 GiB)") {
		t.Errorf("reason = %q", table.Reason)
	}
}

func TestMentionedReposAreRepositories(t *testing.T) {
	got := extractMentionedRepos(`# 0.49/0.50 at 154/164 with FP8/BF16 and shared/dense, tools/x-1.py, core/format-2/x
# /path/to/clef-2 and /srv/models/x-1, https://huggingface.co/StillDeadcode/x-1/blob/main
#   rad-convert <Qwen/Qwen4-35B-A3B> and baidu/ERNIE-5.5-Flash-Preview.
# https://huggingface.co/openbmb/MiniCPM5-2B
#   rad-convert x --draft-model openbmb/MiniCPM5-2B-DSpark --draft-model <openbmb/MiniCPM5-2B-Small> \
blk.*.x rtn codes=i8
`)
	if want := []string{"Qwen/Qwen4-35B-A3B", "baidu/ERNIE-5.5-Flash-Preview", "openbmb/MiniCPM5-2B"}; !slices.Equal(got, want) {
		t.Errorf("repositories = %q, want %q", got, want)
	}
}

func TestRecipeArchitectureIsNotOneItIsComparedWith(t *testing.T) {
	for _, tt := range []struct {
		name, content string
		want          []string
	}{
		{"museglimmer-30b-iq8r", "# served by arch/museglimmer_ct, with the rules of arch/qwen35_w8a8 (arch/common)\n", []string{"museglimmer", "museglimmer-30b", "museglimmer_ct"}},
		{"q38-27b-iq8r", "# arch/qwen35_w8a8, not arch/museglimmer_ct\n", []string{"qwen35", "q38", "q38-27b", "qwen35_w8a8"}},
		// The file name does not say the architecture.
		{"glm53-iqr-v4", "# arch/glm5next\n", []string{"glm53", "glm5next"}},
	} {
		got := ParseStockRecipe(tt.name+".recipe", "", tt.content+"blk.*.attn_q.weight rtn codes=i8\n").ArchHints
		for _, h := range got {
			if !slices.Contains(tt.want, h) {
				t.Errorf("%s has the architecture %q, want only %q", tt.name, h, tt.want)
			}
		}
		if !slices.Contains(got, tt.want[len(tt.want)-1]) {
			t.Errorf("%s: %q has no %q", tt.name, got, tt.want[len(tt.want)-1])
		}
	}
}
