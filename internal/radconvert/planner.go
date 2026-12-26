package radconvert

import (
	"cmp"
	"errors"
	"fmt"
	"math"
	"slices"
	"strconv"
	"strings"

	"github.com/tmac1973/llama-toolchest/internal/monitor"
	"github.com/tmac1973/llama-toolchest/internal/radiance"
)

const activationOverheadFrac = 0.06

// FitVerdict classifies whether a recipe fits the user's target hardware.
const (
	VerdictFitsVRAM    = "fits_vram"
	VerdictFitsOffload = "fits_offload"
	VerdictNotPossible = "not_possible"
)

// Priority constants control recipe ranking in Plan.
const (
	PriorityBalanced = "balanced"
	PriorityQuality  = "quality"
	PriorityFast     = "fast"
)

// TargetSpec is the user's target deployment envelope for the converted .rad.
type TargetSpec struct {
	TP                  int    `json:"tp"`
	VRAMPerGPUMiB       int64  `json:"vram_per_gpu_mib"`
	HostRAMBudgetMiB    int64  `json:"host_ram_budget_mib"`
	TargetContextTokens int64  `json:"target_context_tokens"`
	KVCacheDType        string `json:"kv_cache_dtype"` // "i8" (default) | "bf16"
	AllowMoEOffload     bool   `json:"allow_moe_offload"`
	Priority            string `json:"priority"` // "balanced" | "quality" | "fast"
}

// LayerRange is a half-open [Start, End) layer range for --calib-layers LO:HI.
type LayerRange struct {
	Start int `json:"start"`
	End   int `json:"end"`
}

// Format returns "LO:HI" as accepted by Radiance's calib-layers key.
func (r LayerRange) Format() string {
	return fmt.Sprintf("%d:%d", r.Start, r.End)
}

// TargetPreset is a one-click hardware target derived from detected GPUs.
type TargetPreset struct {
	Label      string     `json:"label"`
	GPUIndices []int      `json:"gpu_indices"`
	Target     TargetSpec `json:"target"`
}

// RecipeFit is the deterministic feasibility evaluation of one recipe.
type RecipeFit struct {
	Recipe                    StockRecipe `json:"recipe"`
	ArchMatched               bool        `json:"arch_matched"`
	ExactRepoMatch            bool        `json:"exact_repo_match,omitempty"`
	Verdict                   string      `json:"verdict"` // fits_vram | fits_offload | not_possible
	EstimatedRADBytes         int64       `json:"estimated_rad_bytes"`
	PerGPUWeightsMiB          int64       `json:"per_gpu_weights_mib"`
	PerGPUKVCacheMiB          int64       `json:"per_gpu_kv_cache_mib"`
	PerGPUOverheadMiB         int64       `json:"per_gpu_overhead_mib"`
	PerGPUFreeHeadroomMiB     int64       `json:"per_gpu_free_headroom_mib"`
	HostPoolMiB               int64       `json:"host_pool_mib,omitempty"`
	EstimatedMaxContextTokens int64       `json:"estimated_max_context_tokens"`
	Reason                    string      `json:"reason"`
	Recommended               bool        `json:"recommended,omitempty"`

	// nearness is one of the near constants. known is set for the recipe that
	// this version of toolchest names for the model, and layered for one that
	// names each layer of its own model.
	nearness       int
	known, layered bool
}

// FitPlan is the complete deterministic feasibility report for a model + target.
type FitPlan struct {
	Target               TargetSpec   `json:"target"`
	ArchSupported        bool         `json:"arch_supported"`
	ArchWarning          string       `json:"arch_warning,omitempty"`
	HasStockRecipe       bool         `json:"has_stock_recipe"`
	RecipeWarning        string       `json:"recipe_warning,omitempty"`
	Feasible             bool         `json:"feasible"`
	Summary              string       `json:"summary"`
	Candidates           []RecipeFit  `json:"candidates"`
	MinViableTarget      *TargetSpec  `json:"min_viable_target,omitempty"`
	MinViableReason      string       `json:"min_viable_reason,omitempty"`
	CalibLayerChunks     []LayerRange `json:"calib_layer_chunks,omitempty"`
	EstimatedCalibRAMMiB int64        `json:"estimated_calib_ram_mib,omitempty"`
}

// TargetPresets builds one-click target presets from the host's detected AMD
// GPUs (ignoring iGPUs when discrete cards exist) and host RAM.
func TargetPresets(m monitor.Metrics) []TargetPreset {
	var discrete, all []monitor.GPUInfo
	for _, g := range m.GPU {
		if g.VRAMTotalMiB <= 0 {
			continue
		}
		all = append(all, g)
		if !g.IsIGPU {
			discrete = append(discrete, g)
		}
	}
	gpus := discrete
	if len(gpus) == 0 {
		gpus = all
	}
	hostBudget := int64(m.Memory.TotalMiB) - radiance.FreeHostMiB
	if hostBudget < 0 {
		hostBudget = 0
	}
	if len(gpus) == 0 {
		return []TargetPreset{{
			Label: "Custom 1× GPU (32 GB, tp=1)",
			Target: TargetSpec{
				TP: 1, VRAMPerGPUMiB: 32768, HostRAMBudgetMiB: hostBudget,
				TargetContextTokens: 32768, KVCacheDType: "i8", Priority: PriorityBalanced,
			},
		}}
	}

	// Find smallest card VRAM across the set so tp splits stay balanced.
	minVRAM := int64(gpus[0].VRAMTotalMiB)
	for _, g := range gpus[1:] {
		if int64(g.VRAMTotalMiB) < minVRAM {
			minVRAM = int64(g.VRAMTotalMiB)
		}
	}
	shortName := shortGPUName(gpus[0].Name)
	vramGB := int(math.Round(float64(minVRAM) / 1024.0))

	var presets []TargetPreset
	for tp := 1; tp <= len(gpus); tp *= 2 {
		idxs := make([]int, tp)
		for i := 0; i < tp; i++ {
			idxs[i] = gpus[i].Index
		}
		presets = append(presets, TargetPreset{
			Label:      fmt.Sprintf("%d× %s (%d GB, tp=%d)", tp, shortName, tp*vramGB, tp),
			GPUIndices: idxs,
			Target: TargetSpec{
				TP:                  tp,
				VRAMPerGPUMiB:       minVRAM,
				HostRAMBudgetMiB:    hostBudget,
				TargetContextTokens: 32768,
				KVCacheDType:        "i8",
				Priority:            PriorityBalanced,
			},
		})
	}
	return presets
}

func shortGPUName(name string) string {
	name = strings.TrimSpace(name)
	for _, p := range []string{"AMD Radeon AI PRO ", "AMD Radeon RX ", "AMD Radeon ", "Radeon "} {
		if strings.HasPrefix(name, p) {
			return strings.TrimPrefix(name, p)
		}
	}
	if name == "" {
		return "GPU"
	}
	return name
}

func (t TargetSpec) normalized() TargetSpec {
	if t.TP <= 0 {
		t.TP = 1
	}
	if t.VRAMPerGPUMiB <= 0 {
		t.VRAMPerGPUMiB = 32768
	}
	if t.TargetContextTokens <= 0 {
		t.TargetContextTokens = 32768
	}
	if t.KVCacheDType != "bf16" {
		t.KVCacheDType = "i8"
	}
	switch t.Priority {
	case PriorityBalanced, PriorityQuality, PriorityFast:
	default:
		t.Priority = PriorityBalanced
	}
	return t
}

// Plan deterministically evaluates stock recipes from img plus any customRecipes
// against spec and target, ranking feasible schemes and explaining why a target
// is impossible when nothing fits.
func Plan(spec ModelSpec, img ImageInfo, target TargetSpec, customRecipes []StockRecipe) FitPlan {
	target = target.normalized()
	archOK, archWarn := checkArchSupport(spec, img.Architectures)

	allRecipes := make([]StockRecipe, 0, len(img.Recipes)+len(customRecipes))
	allRecipes = append(allRecipes, customRecipes...)
	allRecipes = append(allRecipes, img.Recipes...)
	if len(allRecipes) == 0 {
		allRecipes = fallbackReferenceRecipes()
	}

	// Some recipes do not name the repository of the drafter, but another recipe
	// for the same model does.
	modelName := func(name string) string {
		m := recipeModelOf(name)
		return strings.Join(m.words, " ") + " " + m.size
	}
	drafters := map[string]string{}
	for _, r := range allRecipes {
		if key := modelName(r.Name); r.SuggestedDraftRepo != "" && drafters[key] == "" {
			drafters[key] = r.SuggestedDraftRepo
		}
	}
	for i := range allRecipes {
		if r := &allRecipes[i]; r.NeedsDraftModel && r.SuggestedDraftRepo == "" {
			r.SuggestedDraftRepo = drafters[modelName(r.Name)]
		}
	}

	var matched []RecipeFit
	customNames := map[string]bool{}
	for _, cr := range customRecipes {
		customNames[cr.Name] = true
	}
	hasStockMatch := false
	known := curatedRecipe(spec.SourceRepo)
	for _, r := range allRecipes {
		if !recipeInputFormatCompatible(r, spec) {
			continue
		}
		isMatch := recipeMatchesSpec(r, spec)
		exact := recipeMatchesExactRepo(r, spec)
		custom := customNames[r.Name]
		// A custom recipe is always in the plan: the user wrote it for this
		// model, also when its text does not name the architecture.
		if !isMatch && !exact && !custom {
			continue
		}
		if !custom && len(img.Recipes) > 0 {
			hasStockMatch = true
		}
		nearness := recipeNearness(recipeModelOf(r.Name), spec.SourceRepo)
		isKnown := known != "" && strings.EqualFold(r.Name, known)
		if nearness == nearOtherModel && !exact && !custom || isKnown && r.SuggestedDraftRepo == "" {
			// A drafter for another model is of no use, and toolchest checks
			// the recipes that it names without one. The rules for a drafter
			// match nothing when there is none.
			r.NeedsDraftModel, r.SuggestedDraftRepo = false, ""
		}
		fit := evaluateRecipe(spec, r, target, isMatch)
		fit.ExactRepoMatch, fit.nearness, fit.known = exact, nearness, isKnown
		if rules, err := ParseRecipeRules(r.Content); err == nil {
			fit.layered = namesLayers(rules)
		}
		matched = append(matched, fit)
	}

	candidates := matched
	if len(candidates) == 0 {
		// No stock recipe in this Radiance image matches this model family.
		// Never dump unrelated other-architecture stock recipes; instead offer
		// generic reference tiers.
		for _, g := range fallbackReferenceRecipes() {
			candidates = append(candidates, evaluateRecipe(spec, g, target, false))
		}
	}

	var recipeWarn string
	if archOK && len(img.Recipes) > 0 && !hasStockMatch {
		imgLabel := img.ImageRef
		if imgLabel == "" {
			imgLabel = "the selected Radiance image"
		}
		recipeWarn = fmt.Sprintf("%s has an architecture plugin matching %q, but ships no verified stock conversion recipe for it yet. Converting requires a custom recipe (or waiting for a newer Radiance image) and may fail rad-convert declare checks on new model revisions.", imgLabel, spec.ModelType)
	}

	if w := storedFormatWarning(spec, img.ArchPlugins, candidates); w != "" {
		recipeWarn = w
	}

	sortCandidates(candidates, target.Priority)

	feasible := false
	prepOnly := true
	for i := range candidates {
		if candidates[i].Verdict == VerdictNotPossible {
			continue
		}
		feasible = true
		if candidates[i].Recipe.PrepTool == "" {
			candidates[i].Recommended = true
			prepOnly = false
			break
		}
	}
	if feasible && prepOnly && recipeWarn == "" {
		recipeWarn = fmt.Sprintf("Each recipe that fits reads a changed checkpoint, not the published one. %s of the Radiance sources makes it. This wizard cannot do that step.", candidates[0].Recipe.PrepTool)
	}

	chunks, calibRAM := PlanCalibLayerChunks(spec, target.HostRAMBudgetMiB)
	plan := FitPlan{
		Target:               target,
		ArchSupported:        archOK,
		ArchWarning:          archWarn,
		HasStockRecipe:       hasStockMatch,
		RecipeWarning:        recipeWarn,
		Feasible:             feasible,
		Candidates:           candidates,
		CalibLayerChunks:     chunks,
		EstimatedCalibRAMMiB: calibRAM,
	}

	if feasible {
		best := candidates[0]
		switch best.Verdict {
		case VerdictFitsVRAM:
			plan.Summary = fmt.Sprintf("Fits on tp=%d (%d GiB/card). Best match: %s (~%.1f GiB, ~%dK max context).",
				target.TP, target.VRAMPerGPUMiB/1024, best.Recipe.Name, float64(best.EstimatedRADBytes)/(1<<30), best.EstimatedMaxContextTokens/1024)
		case VerdictFitsOffload:
			plan.Summary = fmt.Sprintf("Fits on tp=%d with MoE host-RAM offload (~%.1f GiB host pool). Best match: %s.",
				target.TP, float64(best.HostPoolMiB)/1024.0, best.Recipe.Name)
		}
	} else {
		minTarget, minReason := findMinViableTarget(spec, candidates, target)
		plan.MinViableTarget = minTarget
		plan.MinViableReason = minReason
		if len(candidates) > 0 {
			plan.Summary = fmt.Sprintf("Not possible on tp=%d (%d GiB/card): %s", target.TP, target.VRAMPerGPUMiB/1024, candidates[0].Reason)
		} else {
			plan.Summary = fmt.Sprintf("Not possible on tp=%d (%d GiB/card).", target.TP, target.VRAMPerGPUMiB/1024)
		}
	}

	return plan
}

// radSize is the estimated size in bytes of the parts of a .rad file.
type radSize struct {
	dense, experts int64
	// ngram is a table that Radiance reads from host RAM or from the file when
	// the GPUs have no room for it.
	ngram int64
}

// estimateRADBytes estimates the size of the .rad file that a recipe makes
// from a model.
func estimateRADBytes(spec ModelSpec, r StockRecipe) radSize {
	size := func(dense, experts, unknown float64) radSize {
		if spec.HasNGramTable {
			return radSize{dense: int64(dense), experts: int64(experts), ngram: int64(unknown)}
		}
		return radSize{dense: int64(dense + unknown), experts: int64(experts)}
	}
	unknown := float64(spec.unknownBytesBF16())
	rules, err := ParseRecipeRules(r.Content)
	if r.Content == "" || err != nil {
		// Only the average is known. The embeddings, the norms and so on stay
		// larger.
		ratio := r.EstBPW / 16
		return size(float64(spec.EstimatedDenseBytesBF16)*max(ratio, 0.25),
			float64(spec.EstimatedExpertBytesBF16)*ratio, unknown*max(ratio, 0.25))
	}
	var dense, experts float64
	for _, c := range spec.weightClasses() {
		bytes := float64(c.bytesBF16) / 16 * weightBPW(rules, 16, c.names...)
		if c.expert {
			experts += bytes
		} else {
			dense += bytes
		}
	}
	return size(dense, experts, unknown/16*weightBPW(rules, 16, "blk.0.ple_ngram.weight"))
}

func evaluateRecipe(spec ModelSpec, r StockRecipe, target TargetSpec, archMatched bool) RecipeFit {
	if r.EstBPW <= 0 {
		r.EstBPW = 4.5
	}
	est := estimateRADBytes(spec, r)
	denseBytes, expertBytes := est.dense, est.experts
	totalRADBytes := denseBytes + expertBytes + est.ngram
	if bf16 := spec.EstimatedDenseBytesBF16 + spec.EstimatedExpertBytesBF16 + spec.unknownBytesBF16(); r.Content != "" && bf16 > 0 {
		// What this recipe gives this model.
		r.EstBPW = 16 * float64(totalRADBytes) / float64(bf16)
	}

	tp := int64(target.TP)
	perGPUUsable := target.VRAMPerGPUMiB - radiance.GPUHeadroomMiB
	if perGPUUsable < 0 {
		perGPUUsable = 0
	}

	kvBytesPerTok := kvCacheBytesPerToken(spec, target.KVCacheDType)
	kvTotalMiB := int64(math.Ceil(float64(kvBytesPerTok*target.TargetContextTokens) / (1 << 20)))
	perGPUKVMiB := int64(math.Ceil(float64(kvTotalMiB) / float64(tp)))

	totalWeightsMiB := int64(math.Ceil(float64(denseBytes+expertBytes) / (1 << 20)))
	perGPUWeightsMiB := int64(math.Ceil(float64(totalWeightsMiB) / float64(tp)))
	perGPUOverhead := int64(math.Ceil(float64(perGPUWeightsMiB)*activationOverheadFrac)) + 256

	neededPerGPU := perGPUWeightsMiB + perGPUKVMiB + perGPUOverhead
	headroom := perGPUUsable - neededPerGPU

	fit := RecipeFit{
		Recipe:            r,
		ArchMatched:       archMatched,
		EstimatedRADBytes: totalRADBytes,
		PerGPUWeightsMiB:  perGPUWeightsMiB,
		PerGPUKVCacheMiB:  perGPUKVMiB,
		PerGPUOverheadMiB: perGPUOverhead,
	}

	if headroom >= 0 {
		fit.Verdict = VerdictFitsVRAM
		fit.PerGPUFreeHeadroomMiB = headroom
		availForKV := perGPUUsable - perGPUWeightsMiB - perGPUOverhead
		fit.EstimatedMaxContextTokens = maxContextTokens(availForKV, tp, kvBytesPerTok, int64(spec.MaxPositionEmbeddings))
		fit.Reason = fmt.Sprintf("Fits in VRAM with %.1f GiB/card headroom at %dK context.",
			float64(headroom)/1024.0, target.TargetContextTokens/1024)
		if est.ngram > 0 {
			fit.Reason += fmt.Sprintf(" The n-gram table (%.1f GiB) goes to host RAM or stays on disk when the GPUs have no room for it.", float64(est.ngram)/(1<<30))
		}
		return fit
	}

	// Check MoE host-RAM offload if enabled.
	if spec.IsMoE && target.AllowMoEOffload && expertBytes > 0 {
		densePerGPUMiB := int64(math.Ceil(float64(denseBytes)/(1<<20))) / tp
		// Keep at least active experts + dense weights + KV cache in VRAM.
		minVRAMWeightsMiB := densePerGPUMiB + int64(math.Ceil(float64(expertBytes)/(1<<20)*float64(spec.NumExpertsPerTok)/float64(max(1, spec.NumExperts))))/tp
		vramFreeForExperts := perGPUUsable - minVRAMWeightsMiB - perGPUKVMiB - perGPUOverhead
		if vramFreeForExperts >= 0 {
			residentExpertsTotalMiB := (minVRAMWeightsMiB - densePerGPUMiB + vramFreeForExperts) * tp
			expertTotalMiB := int64(math.Ceil(float64(expertBytes) / (1 << 20)))
			offloadMiB := expertTotalMiB - residentExpertsTotalMiB
			if offloadMiB < 0 {
				offloadMiB = 0
			}
			// Round host-pool-mib up to 256 MiB boundary.
			hostPoolMiB := ((offloadMiB + 255) / 256) * 256
			if hostPoolMiB <= target.HostRAMBudgetMiB {
				fit.Verdict = VerdictFitsOffload
				fit.HostPoolMiB = hostPoolMiB
				fit.PerGPUFreeHeadroomMiB = 0
				fit.EstimatedMaxContextTokens = target.TargetContextTokens
				fit.Reason = fmt.Sprintf("Fits with %.1f GiB MoE expert pool in host RAM (slower decode over PCIe).", float64(hostPoolMiB)/1024.0)
				return fit
			}
			fit.Verdict = VerdictNotPossible
			fit.PerGPUFreeHeadroomMiB = headroom
			fit.Reason = fmt.Sprintf("Needs %.1f GiB host-RAM expert pool, exceeding %.1f GiB host budget (short by %.1f GiB).",
				float64(hostPoolMiB)/1024.0, float64(target.HostRAMBudgetMiB)/1024.0, float64(hostPoolMiB-target.HostRAMBudgetMiB)/1024.0)
			return fit
		}
	}

	fit.Verdict = VerdictNotPossible
	fit.PerGPUFreeHeadroomMiB = headroom
	shortGiB := float64(-headroom) / 1024.0
	fit.Reason = fmt.Sprintf("Needs %.1f GiB/card (weights %.1f + KV %.1f + overhead %.1f) vs %.1f GiB usable — short by %.1f GiB/card.",
		float64(neededPerGPU)/1024.0, float64(perGPUWeightsMiB)/1024.0, float64(perGPUKVMiB)/1024.0,
		float64(perGPUOverhead)/1024.0, float64(perGPUUsable)/1024.0, shortGiB)
	return fit
}

func kvCacheBytesPerToken(spec ModelSpec, dtype string) int64 {
	bytesPerElem := int64(1)
	if dtype == "bf16" {
		bytesPerElem = 2
	}
	kvLayers := int64(spec.NumLayers)
	if spec.FullAttentionLayers > 0 && spec.FullAttentionLayers < spec.NumLayers {
		kvLayers = int64(spec.FullAttentionLayers)
	}
	if spec.KVLoRARank > 0 {
		// MLA stores compressed latent KV + rope key per layer.
		return kvLayers * int64(spec.KVLoRARank+64) * bytesPerElem
	}
	// Standard GQA/MHA: K and V, each NumKVHeads * HeadDim, per full-attention layer.
	return 2 * kvLayers * int64(spec.NumKVHeads) * int64(spec.HeadDim) * bytesPerElem
}

func maxContextTokens(availPerGPUMiB, tp, kvBytesPerTok, maxTrained int64) int64 {
	if availPerGPUMiB <= 0 || kvBytesPerTok <= 0 {
		return 0
	}
	totalAvailBytes := availPerGPUMiB * tp * (1 << 20)
	toks := totalAvailBytes / kvBytesPerTok
	if maxTrained > 0 && toks > maxTrained {
		toks = maxTrained
	}
	return toks
}

func findMinViableTarget(spec ModelSpec, candidates []RecipeFit, orig TargetSpec) (*TargetSpec, string) {
	if len(candidates) == 0 {
		return nil, ""
	}
	// Pick the smallest-bpw candidate recipe to determine minimum viable hardware.
	smallest := candidates[0].Recipe
	for _, c := range candidates[1:] {
		if c.Recipe.EstBPW > 0 && c.Recipe.EstBPW < smallest.EstBPW {
			smallest = c.Recipe
		}
	}
	// First check if enabling MoE offload at the same tp works.
	if spec.IsMoE && !orig.AllowMoEOffload {
		try := orig
		try.AllowMoEOffload = true
		if f := evaluateRecipe(spec, smallest, try, true); f.Verdict != VerdictNotPossible {
			return &try, fmt.Sprintf("Enable MoE host-RAM offload (~%.1f GiB host pool) on tp=%d with %s.",
				float64(f.HostPoolMiB)/1024.0, try.TP, smallest.Name)
		}
	}
	for _, tp := range []int{1, 2, 4, 8} {
		if tp <= orig.TP {
			continue
		}
		try := orig
		try.TP = tp
		if f := evaluateRecipe(spec, smallest, try, true); f.Verdict != VerdictNotPossible {
			return &try, fmt.Sprintf("Smallest fitting target: tp=%d (%d GiB total VRAM) with %s.",
				tp, int64(tp)*try.VRAMPerGPUMiB/1024, smallest.Name)
		}
		if spec.IsMoE && !try.AllowMoEOffload {
			tryOff := try
			tryOff.AllowMoEOffload = true
			if f := evaluateRecipe(spec, smallest, tryOff, true); f.Verdict != VerdictNotPossible {
				return &tryOff, fmt.Sprintf("Smallest fitting target: tp=%d with MoE host-RAM offload (~%.1f GiB) using %s.",
					tp, float64(f.HostPoolMiB)/1024.0, smallest.Name)
			}
		}
	}
	return nil, fmt.Sprintf("Even at tp=8 (%d GiB VRAM), %s exceeds the target envelope.", 8*orig.VRAMPerGPUMiB/1024, smallest.Name)
}

func sortCandidates(c []RecipeFit, priority string) {
	verdictRank := func(v string) int {
		switch v {
		case VerdictFitsVRAM:
			return 0
		case VerdictFitsOffload:
			return 1
		default:
			return 2
		}
	}
	trueFirst := func(a, b bool) int {
		switch {
		case a == b:
			return 0
		case a:
			return -1
		}
		return 1
	}
	otherLayers := func(f RecipeFit) bool { return f.layered && f.nearness == nearOtherModel }
	slices.SortStableFunc(c, func(a, b RecipeFit) int {
		if d := cmp.Or(
			cmp.Compare(verdictRank(a.Verdict), verdictRank(b.Verdict)),
			trueFirst(a.Recipe.PrepTool == "", b.Recipe.PrepTool == ""),
			trueFirst(a.known, b.known),
			trueFirst(a.ExactRepoMatch, b.ExactRepoMatch),
			trueFirst(a.ArchMatched, b.ArchMatched),
			cmp.Compare(a.nearness, b.nearness),
			trueFirst(!otherLayers(a), !otherLayers(b)),
			// Prefer standalone recipes over recipes that require an extra --draft-model checkpoint.
			trueFirst(!a.Recipe.NeedsDraftModel, !b.Recipe.NeedsDraftModel),
		); d != 0 {
			return d
		}
		switch priority {
		case PriorityQuality:
			return cmp.Or(
				cmp.Compare(b.Recipe.EstBPW, a.Recipe.EstBPW),
				trueFirst(a.Recipe.NeedsCalib, b.Recipe.NeedsCalib),
			)
		case PriorityFast:
			return cmp.Or(
				trueFirst(!a.Recipe.NeedsCalib, !b.Recipe.NeedsCalib),
				cmp.Compare(a.EstimatedRADBytes, b.EstimatedRADBytes),
			)
		default: // balanced: prefer ~4-6 bpw sweet spot with positive headroom
			da := math.Abs(a.Recipe.EstBPW - 4.8)
			db := math.Abs(b.Recipe.EstBPW - 4.8)
			if math.Abs(da-db) > 0.25 {
				return cmp.Compare(da, db)
			}
			return cmp.Compare(b.PerGPUFreeHeadroomMiB, a.PerGPUFreeHeadroomMiB)
		}
	})
}

func checkArchSupport(spec ModelSpec, imageArchs []string) (bool, string) {
	if len(imageArchs) == 0 {
		return true, ""
	}
	for _, a := range imageArchs {
		if archMatchesSpec(a, spec) {
			return true, ""
		}
	}
	return false, fmt.Sprintf("Model architecture %q (%v) did not match any plugin in this Radiance image (%d plugins found). Conversion may fail unless a newer Radiance image supports it.",
		spec.ModelType, spec.Architectures, len(imageArchs))
}

func recipeInputFormatCompatible(r StockRecipe, spec ModelSpec) bool {
	if r.InputFormat == "" {
		return true
	}
	repoLower := strings.ToLower(spec.SourceRepo)
	qm := strings.ToLower(spec.QuantMethod)
	switch r.InputFormat {
	case "autoround":
		return strings.Contains(qm, "auto_round") || strings.Contains(qm, "auto-round") ||
			strings.Contains(qm, "autoround") || strings.Contains(repoLower, "autoround")
	case "gguf":
		return strings.Contains(repoLower, "gguf")
	case "int4":
		return qm != "" && !strings.HasPrefix(qm, "fp8")
	default:
		return true
	}
}

func recipeMatchesExactRepo(r StockRecipe, spec ModelSpec) bool {
	if strings.TrimSpace(spec.SourceRepo) == "" {
		return false
	}
	src := repoKey(spec.SourceRepo)
	for _, m := range r.MentionedRepos {
		if repoKey(m) == src {
			return true
		}
	}
	return false
}

func isNonLLMRecipe(name string) bool {
	lower := strings.ToLower(name)
	for _, kw := range []string{
		"-image", "image-", "imagesr", "flux", "sdxl", "wan-", "ltx-", "esrgan",
		"u2net", "voxcpm", "-tts", "transcribe", "-asr", "embed", "retrieval",
		"ocr", "music", "vsr", "krea", "ideogram", "hunyuan3d", "anima", "realplksr", "seedvr",
		"readout",
	} {
		if strings.Contains(lower, kw) {
			return true
		}
	}
	return false
}

// recipeMatchesSpec reports whether a recipe is for the architecture of a
// model.
func recipeMatchesSpec(r StockRecipe, spec ModelSpec) bool {
	if isNonLLMRecipe(r.Name) {
		return false
	}
	// The rules of a model with experts name other weights than those of one
	// without.
	m := recipeModelOf(r.Name)
	if m.moe && !spec.IsMoE || m.dense && spec.IsMoE {
		return false
	}
	if spec.IsMoE && !m.moe && m.size != "" && recipeNearness(m, spec.SourceRepo) == nearOtherModel {
		return false
	}
	return slices.ContainsFunc(r.ArchHints, func(h string) bool { return archMatchesSpec(h, spec) })
}

// otherModelKinds follow the name of a family in the names of architectures
// that share nothing with it but the name.
var otherModelKinds = []string{"vl", "embed", "asr", "tts", "omni", "image", "audio", "readout", "retrieval", "large"}

func isOtherModelKind(rest string) bool {
	return slices.ContainsFunc(otherModelKinds, func(k string) bool { return strings.HasPrefix(rest, k) })
}

// archMatchesSpec reports whether the name of an architecture, a plugin or a
// recipe's model is the one of a model. One of the two names may go on, as in
// "gemma4" and "gemma4_bf16", but not with another version: "qwen3" is not
// "qwen35".
func archMatchesSpec(name string, spec ModelSpec) bool {
	name = archKey(name)
	for _, tok := range specArchTokens(spec) {
		short, long := name, tok
		if len(short) > len(long) {
			short, long = long, short
		}
		rest, ok := strings.CutPrefix(long, short)
		if !ok || len(short) < 3 {
			continue
		}
		if long == name && strings.HasPrefix(rest, "moe") && !spec.IsMoE {
			continue
		}
		if rest == "" || (rest[0] < '0' || rest[0] > '9') && !isOtherModelKind(rest) {
			return true
		}
	}
	return false
}

// specArchTokens returns the names that a model's architecture can have in
// Radiance, in the form of archKey.
func specArchTokens(spec ModelSpec) []string {
	var out []string
	add := func(s string) {
		if s = archKey(s); len(s) >= 3 && !slices.Contains(out, s) {
			out = append(out, s)
		}
	}
	mt := strings.ToLower(strings.TrimSpace(spec.ModelType))
	add(mt)
	// Also the family before "_moe", "_hybrid" and so on: Radiance's plugin
	// for "qwen4_moe" is "qwen4exp_fp8". What follows can also be the rest of
	// the version, as in "qwen3_5".
	if base, rest, ok := strings.Cut(mt, "_"); ok && len(base) >= 4 && rest != "" &&
		(rest[0] < '0' || rest[0] > '9') && !isOtherModelKind(rest) {
		add(base)
	}
	for _, family := range []string{"qwen4", "qwen35"} {
		if strings.HasPrefix(archKey(mt), family) {
			add(family)
		}
	}
	for _, a := range spec.Architectures {
		base := strings.TrimSuffix(a, "ForCausalLM")
		base = strings.TrimSuffix(base, "ForConditionalGeneration")
		base = strings.TrimSuffix(base, "Model")
		add(base)
	}
	return out
}

// storedFormatWarning returns a text for a checkpoint whose weights are
// quantized in a way that no plugin for its architecture reads, "" for any
// other.
func storedFormatWarning(spec ModelSpec, plugins []ArchPluginInfo, candidates []RecipeFit) string {
	method := archKey(spec.QuantMethod)
	// Radiance reads the FP8 of the large releases without a word about it in
	// its list of formats.
	if method == "" || strings.HasPrefix(method, "fp8") {
		return ""
	}
	// A recipe for this format is the better source.
	if slices.ContainsFunc(candidates, func(f RecipeFit) bool { return f.Recipe.InputFormat != "" }) {
		return ""
	}
	var formats []string
	for _, p := range plugins {
		if !slices.ContainsFunc(p.ModelTypes, func(t string) bool { return archMatchesSpec(t, spec) }) {
			continue
		}
		for _, f := range p.InputFormats {
			if strings.HasPrefix(archKey(f), method) {
				return ""
			}
			if !slices.Contains(formats, f) {
				formats = append(formats, f)
			}
		}
	}
	if len(formats) == 0 {
		return ""
	}
	return fmt.Sprintf("The weights of this checkpoint are stored as %s. This Radiance image reads %s models only as %s, so rad-convert will probably refuse it. Look for the same model in BF16.",
		spec.QuantMethod, spec.ModelType, strings.Join(formats, ", "))
}

func fallbackReferenceRecipes() []StockRecipe {
	return []StockRecipe{
		{
			Name:        "generic-iq4r-calibrated.recipe",
			QuantFamily: "IQ4R",
			EstBPW:      4.5,
			NeedsCalib:  true,
			Description: "4-bit rotated trellis quantization with Hessian calibration (balanced quality & VRAM).",
			Content:     "blk.*.attn_*.weight rtn codes=i8 group=128 scale=bf16 transform=fwht128 clamp=sym rule=search\nblk.*.ffn_*.weight gptq codes=u4 tcq=16 tcq_code=mad tcq_rows=256 block=1x* scale=f32 transform=fwht128 calib=$CALIB\noutput.weight rtn codes=i8 group=128 scale=bf16 clamp=sym rule=search\n",
		},
		{
			Name:        "generic-w4a8-rtn.recipe",
			QuantFamily: "W4A8",
			EstBPW:      4.3,
			NeedsCalib:  false,
			Description: "4-bit round-to-nearest quantization (fast, no calibration required).",
			Content:     "blk.*.attn_*.weight rtn codes=i4 group=128 scale=f16 rule=search\nblk.*.ffn_*.weight rtn codes=i4 group=128 scale=f16 rule=search\noutput.weight rtn codes=i8 group=128 scale=bf16 clamp=sym\n",
		},
		{
			Name:        "generic-iq8r-rtn.recipe",
			QuantFamily: "IQ8R",
			EstBPW:      8.25,
			NeedsCalib:  false,
			Description: "8-bit rotated quantization (near-lossless quality when VRAM allows).",
			Content:     "blk.*.attn_*.weight rtn codes=i8 group=128 scale=bf16 transform=fwht128 clamp=sym rule=search\nblk.*.ffn_*.weight rtn codes=i8 group=128 scale=bf16 transform=fwht128 clamp=sym rule=search\noutput.weight rtn codes=i8 group=128 scale=bf16 clamp=sym rule=search\n",
		},
	}
}

// PlanCalibLayerChunks estimates host RAM required to accumulate per-layer
// calibration Gram/Hessian matrices and splits layers into contiguous LO:HI
// chunks when RAM is tight.
func PlanCalibLayerChunks(spec ModelSpec, availHostRAMMiB int64) ([]LayerRange, int64) {
	if spec.NumLayers <= 0 {
		return nil, 0
	}
	// Radiance adds up in float64.
	perLayerMiB := calibLayerMiB(spec, 8)
	totalRAMMiB := int64(math.Ceil(perLayerMiB * float64(spec.NumLayers)))

	budgetMiB := float64(availHostRAMMiB) * 0.50
	return splitLayers(spec.NumLayers, perLayerMiB, budgetMiB), totalRAMMiB
}

// calibLayerMiB estimates the calibration matrices of one layer, for a number
// of bytes per value.
func calibLayerMiB(spec ModelSpec, valueBytes float64) float64 {
	h := float64(spec.HiddenSize)
	inter := float64(spec.IntermediateSize)
	if spec.IsMoE && spec.MoEIntermediateSize > 0 {
		inter = float64(spec.MoEIntermediateSize)
	}
	// The matrices for QKV and O (h^2 * 2), and gate_up and down (h^2 + inter^2).
	perLayerBytes := (3*h*h + inter*inter) * valueBytes
	if spec.IsMoE {
		// Pooled + per-expert down matrices, capped reasonably.
		perLayerBytes += float64(min(spec.NumExperts, 32)) * inter * inter * 4.0
	}
	return math.Max(16, perLayerBytes/(1<<20))
}

// calibratesOnGPU reports whether Radiance keeps the calibration matrices of a
// model in GPU memory. For all others it keeps them in the host's RAM.
func calibratesOnGPU(spec ModelSpec) bool {
	mt := archKey(spec.ModelType)
	return strings.HasPrefix(mt, "spark25") || strings.HasPrefix(mt, "gemma3") || strings.HasPrefix(mt, "gemma4")
}

// splitLayers returns as few ranges of layers as a memory budget allows. No
// budget (0 or less) means no limit.
func splitLayers(layers int, perLayerMiB, budgetMiB float64) []LayerRange {
	perRange := layers
	if budgetMiB > 0 {
		perRange = min(layers, max(1, int(budgetMiB/perLayerMiB)))
	}
	var out []LayerRange
	for s := 0; s < layers; s += perRange {
		out = append(out, LayerRange{Start: s, End: min(s+perRange, layers)})
	}
	return out
}

// archKey is the form in which the names of architectures are compared: the
// name in lower case, without the signs that some names have and others not.
func archKey(name string) string {
	return strings.NewReplacer("_", "", "-", "", ".", "").Replace(strings.ToLower(strings.TrimSpace(name)))
}

// ParseCalibLayersOverride parses an explicit Advanced-mode override of the
// chunks, either "chunk=N" or comma-separated "LO:HI" layer ranges, and
// validates it against numLayers.
func ParseCalibLayersOverride(override string, numLayers int) ([]LayerRange, error) {
	override = strings.TrimSpace(override)
	if override == "" {
		return []LayerRange{{Start: 0, End: numLayers}}, nil
	}
	if strings.HasPrefix(strings.ToLower(override), "chunk=") {
		n, err := strconv.Atoi(strings.TrimSpace(override[6:]))
		if err != nil || n <= 0 {
			return nil, fmt.Errorf("invalid calib-layers chunk size %q", override)
		}
		var out []LayerRange
		for s := 0; s < numLayers; s += n {
			out = append(out, LayerRange{Start: s, End: min(s+n, numLayers)})
		}
		return out, nil
	}
	var out []LayerRange
	for _, part := range strings.Split(override, ",") {
		part = strings.TrimSpace(part)
		loS, hiS, ok := strings.Cut(part, ":")
		if !ok {
			return nil, fmt.Errorf("invalid layer range %q (expected LO:HI)", part)
		}
		lo, err1 := strconv.Atoi(strings.TrimSpace(loS))
		hi, err2 := strconv.Atoi(strings.TrimSpace(hiS))
		if err1 != nil || err2 != nil || lo < 0 || hi <= lo || hi > numLayers {
			return nil, fmt.Errorf("layer range %q out of bounds (0..%d)", part, numLayers)
		}
		out = append(out, LayerRange{Start: lo, End: hi})
	}
	if len(out) == 0 {
		return nil, errors.New("empty calib-layers override")
	}
	return out, nil
}
