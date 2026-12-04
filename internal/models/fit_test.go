package models

import (
	"reflect"
	"strings"
	"testing"
)

const fitGiB = int64(1 << 30)

// Synthetic models sized like real ones, using the uniform KV estimate.
var (
	dense8B = &Model{NLayers: 36, NEmbd: 4096, NHead: 32, NKVHead: 8,
		ContextLength: 131072, SizeBytes: 49 * fitGiB / 10}
	moe30B = &Model{NLayers: 48, NEmbd: 2048, NHead: 32, NKVHead: 4,
		ContextLength: 262144, SizeBytes: 177 * fitGiB / 10,
		ExpertCount: 128, ExpertUsedCount: 8, ExpertBytes: 165 * fitGiB / 10, ExpertLayerFirst: 0, ExpertLayers: 48}
	dense70B = &Model{NLayers: 80, NEmbd: 8192, NHead: 64, NKVHead: 8,
		ContextLength: 131072, SizeBytes: 40 * fitGiB}
)

func oneGPU(mib int) Hardware {
	return Hardware{GPUs: []GPUSpec{{Index: 0, Name: "dGPU", VRAMTotalMiB: mib}}, LogicalCores: 16, RAMTotalMiB: 64 * 1024}
}

func defaultBase() ModelConfig {
	return ModelConfig{Enabled: true, GPULayers: 999, ContextSize: 8192, Threads: 8, FlashAttention: true, Jinja: true}
}

// fieldJSONNames maps the ModelConfig fields the planner may change to the
// JSON names its notes use.
var plannedFields = map[string]string{
	"ContextSize": "context_size", "KVCacheQuant": "kv_cache_quant", "CPUMoE": "cpu_moe",
	"GPULayers": "gpu_layers", "GPUAssign": "gpu_assign", "FlashAttention": "flash_attention",
	"UBatchSize": "ubatch_size", "Parallel": "parallel", "Threads": "threads",
	"DraftUBatchSize": "draft_ubatch_size", "MoECacheMiB": "moe_cache_mib",
}

// assertOneNotePerChange checks that every setting the plan changed has
// exactly one note, and that no note describes an unchanged one.
func assertOneNotePerChange(t *testing.T, base ModelConfig, r FitResult) {
	t.Helper()
	count := map[string]int{}
	for _, n := range r.Notes {
		count[n.Field]++
		if n.Origin != "hardware fit" {
			t.Errorf("note %q has origin %q", n.Field, n.Origin)
		}
	}
	bv, rv := reflect.ValueOf(base), reflect.ValueOf(r.Config)
	for field, key := range plannedFields {
		changed := !reflect.DeepEqual(bv.FieldByName(field).Interface(), rv.FieldByName(field).Interface())
		if field == "UBatchSize" {
			changed = base.BatchSize != r.Config.BatchSize || base.UBatchSize != r.Config.UBatchSize
		}
		switch {
		case changed && count[key] != 1:
			t.Errorf("%s changed but has %d notes", key, count[key])
		case !changed && count[key] != 0:
			t.Errorf("%s unchanged but has a note", key)
		}
	}
}

func TestPlanFit(t *testing.T) {
	cases := []struct {
		name  string
		m     *Model
		hw    Hardware
		class ContextClass
		check func(t *testing.T, r FitResult)
	}{
		{"8B dense, 24 GiB card, medium", dense8B, oneGPU(24 * 1024), ContextMedium, func(t *testing.T, r FitResult) {
			c := r.Config
			if !r.Fits || c.ContextSize != 32768 || c.KVCacheQuant != "" || c.GPULayers != 999 || c.CPUMoE != 0 {
				t.Errorf("want everything on the GPU at 32K with f16: %+v", c)
			}
			if c.Threads != 8 {
				t.Errorf("threads changed to %d with nothing on the CPU", c.Threads)
			}
		}},
		{"8B dense, 12 GiB card, max", dense8B, oneGPU(12 * 1024), ContextMax, func(t *testing.T, r FitResult) {
			c := r.Config
			if !r.Fits || c.ContextSize >= 131072 || c.KVCacheQuant != "q8_0" || c.GPULayers != 999 {
				t.Errorf("want a reduced context with q8_0, all layers on the GPU: %+v", c)
			}
			if !notesMention(r, "context_size", "did not fit") {
				t.Error("the reduced context is not explained")
			}
		}},
		{"30B-A3B MoE, 16 GiB card, medium", moe30B, oneGPU(16 * 1024), ContextMedium, func(t *testing.T, r FitResult) {
			c := r.Config
			if !r.Fits || c.CPUMoE == 0 || c.GPULayers != 999 || c.ContextSize != 32768 {
				t.Errorf("want experts in system memory, all layers on the GPU, 32K: %+v", c)
			}
			if c.Threads != 8 {
				t.Errorf("threads = %d, want 8 (half of 16 logical cores)", c.Threads)
			}
			// The smallest number that fits: one fewer must not.
			less := c
			less.CPUMoE--
			if VRAMEstimateForConfigOn(moe30B, &less, 1) <= r.BudgetGiB {
				t.Errorf("cpu_moe %d is not the smallest that fits", c.CPUMoE)
			}
			if r.CPURAMGiB <= 0 {
				t.Error("no system memory reported for the moved experts")
			}
		}},
		{"70B dense, 8 GiB card", dense70B, oneGPU(8 * 1024), ContextMedium, func(t *testing.T, r FitResult) {
			c := r.Config
			if !r.Fits || c.GPULayers <= 0 || c.GPULayers >= 80 || c.CPUMoE != 0 {
				t.Errorf("want a partial GPU offload: %+v", c)
			}
		}},
		{"too large for RAM and VRAM", &Model{NLayers: 80, NEmbd: 8192, NHead: 64, NKVHead: 8,
			ContextLength: 131072, SizeBytes: 200 * fitGiB}, oneGPU(8 * 1024), ContextShort, func(t *testing.T, r FitResult) {
			if r.Fits {
				t.Errorf("a 200 GiB model fits in 8 GiB of VRAM and 64 GiB of RAM: %+v", r.Config)
			}
			if !notesMention(r, "", "too large") {
				t.Error("no note says the model is too large")
			}
		}},
		{"two cards", dense8B, Hardware{GPUs: []GPUSpec{{Index: 0, VRAMTotalMiB: 24 * 1024, MarginMiB: WorkingMemoryMiB}, {Index: 1, VRAMTotalMiB: 24 * 1024, MarginMiB: WorkingMemoryMiB}},
			LogicalCores: 16}, ContextLong, func(t *testing.T, r FitResult) {
			if r.Config.GPUAssign != "all" || r.BudgetGiB != 46 {
				t.Errorf("GPUAssign = %q, budget %.1f; want all, 46: the default 1 GiB margin a card", r.Config.GPUAssign, r.BudgetGiB)
			}
		}},
		{"integrated GPU left out", dense8B, Hardware{GPUs: []GPUSpec{{Index: 0, VRAMTotalMiB: 16 * 1024}, {Index: 1, VRAMTotalMiB: 2 * 1024, IsIGPU: true}},
			LogicalCores: 16}, ContextShort, func(t *testing.T, r FitResult) {
			if r.Config.GPUAssign != "0" || r.BudgetGiB > 16 {
				t.Errorf("GPUAssign = %q, budget %.1f; want the dedicated GPU alone", r.Config.GPUAssign, r.BudgetGiB)
			}
		}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			base := defaultBase()
			r := PlanFit(c.m, base, c.hw, c.class)
			c.check(t, r)
			assertOneNotePerChange(t, base, r)
			if r.Fits && r.EstimateGiB > r.BudgetGiB {
				t.Errorf("reported as fitting at %.1f GiB over a %.1f GiB budget", r.EstimateGiB, r.BudgetGiB)
			}
		})
	}
}

// The planner keeps what it does not own: sampling, aliases, speculative
// decoding.
func TestPlanFitKeepsOtherSettings(t *testing.T) {
	base := defaultBase()
	temp := 0.6
	base.Temperature = &temp
	base.Aliases = []string{"x"}
	base.SpecType = "draft-mtp"
	r := PlanFit(dense8B, base, oneGPU(24*1024), ContextShort)
	if r.Config.Temperature == nil || *r.Config.Temperature != 0.6 || r.Config.SpecType != "draft-mtp" || len(r.Config.Aliases) != 1 {
		t.Errorf("planner changed settings it does not own: %+v", r.Config)
	}
}

func notesMention(r FitResult, field, text string) bool {
	for _, n := range r.Notes {
		if n.Field == field && strings.Contains(n.Reason, text) {
			return true
		}
	}
	return false
}

func TestGroupDigits(t *testing.T) {
	for in, want := range map[int]string{0: "0", 999: "999", 4096: "4,096", 131072: "131,072", 1048576: "1,048,576"} {
		if got := GroupDigits(in); got != want {
			t.Errorf("GroupDigits(%d) = %q, want %q", in, got, want)
		}
	}
}

// The planner offered a 27B model its full 262,144-token context on
// three 16 GiB cards. It did not load: the estimate was 6 GiB short of
// what the machine actually used, because a layer split pays for several
// copies of the compute graph, a hybrid model keeps recurrent state, and
// speculative decoding runs a second context with a cache of its own.
// None of the three were modelled. Measured on that machine: 40.27 GiB
// at 131,072 tokens. The machine runs CUDA, whose coefficients the test
// uses: on CUDA an 8-bit cache needs scratch that ROCm builds from b12973
// do not.
func TestPlanFitDoesNotOfferAContextThatCannotLoad(t *testing.T) {
	SetVRAMBackend("cuda")
	defer SetVRAMBackend("")
	hw := Hardware{
		GPUs: []GPUSpec{
			{Index: 0, Name: "NVIDIA RTX A4000", VRAMTotalMiB: 16376},
			{Index: 1, Name: "NVIDIA RTX A4000", VRAMTotalMiB: 16376},
			{Index: 2, Name: "NVIDIA RTX A4000", VRAMTotalMiB: 16376},
		},
		LogicalCores: 16, RAMTotalMiB: 64225,
	}
	m := &Model{
		ID: "qwen3.8-27b", NLayers: 65, AttnLayers: 16, NEmbd: 5120, NHead: 24,
		NKVHead: 4, KVFullPerTok: 32768, ContextLength: 262144, NextNLayers: 1,
		SizeBytes: gibBytes(29.30), TokenEmbdBytes: gibBytes(1.258),
	}

	res := PlanFit(m, ModelConfig{Enabled: true, SpecType: "draft-mtp"}, hw, ContextMax)
	if !res.Fits {
		t.Fatalf("no context fitted at all; the planner proposed %d", res.Config.ContextSize)
	}
	if res.Config.ContextSize >= 262144 {
		t.Errorf("planned %d tokens, which ran out of memory on the machine this is from",
			res.Config.ContextSize)
	}
	if res.Config.ContextSize < 32768 {
		t.Errorf("planned only %d tokens; the machine runs this model at 131072",
			res.Config.ContextSize)
	}

	// The estimate has to cover what the machine really used, or the
	// planner is back to proposing a config that cannot load.
	cfg := ModelConfig{ContextSize: 131072, KVCacheQuant: "q8_0", GPULayers: 999,
		SpecType: "draft-mtp", SplitMode: "layer", UBatchSize: 512}
	if got := VRAMEstimateForConfigOn(m, &cfg, 3); got < 40.27 {
		t.Errorf("estimate at 131072 is %.2f GiB against 40.27 measured", got)
	}
}

// A tensor-parallel split shares one set of graph buffers, so it must not
// be charged for the copies a layer split pays for.
func TestLayerSplitCostsMoreGraphScratchThanTensorParallel(t *testing.T) {
	m := &Model{NLayers: 65, AttnLayers: 16, NEmbd: 5120, NHead: 24, NKVHead: 4,
		KVFullPerTok: 32768, ContextLength: 262144, SizeBytes: gibBytes(29.30)}
	base := ModelConfig{ContextSize: 131072, UBatchSize: 512, GPULayers: 999}

	tensor, layer, one := base, base, base
	tensor.SplitMode = "tensor"
	layer.SplitMode = "layer"
	one.SplitMode = "layer"

	if a, b := VRAMBreakdownForConfigOn(m, &tensor, 3).Compute, VRAMBreakdownForConfigOn(m, &layer, 3).Compute; a >= b {
		t.Errorf("tensor-parallel scratch %.2f GiB is not less than a layer split's %.2f", a, b)
	}
	// One card cannot pipeline against itself, whatever the mode says.
	if a, b := VRAMBreakdownForConfigOn(m, &one, 1).Compute, VRAMBreakdownForConfigOn(m, &tensor, 1).Compute; a != b {
		t.Errorf("a single card was charged for a split: %.2f vs %.2f", a, b)
	}
}

// Memory other programs hold comes off the card's budget, and the plan
// says so: on a 16 GiB card with the desktop holding 1.8 GiB, a plan made
// against the whole card left 0.17 GiB free.
func TestPlanLeavesOtherProgramsTheirMemory(t *testing.T) {
	m := &Model{SizeBytes: 5 << 30, NLayers: 36, AttnLayers: 36, NEmbd: 4096, NHead: 32, NKVHead: 8,
		KVFullPerTok: 36 * 8 * 256, ContextLength: 131072}
	card := func(other int) Hardware {
		return Hardware{LogicalCores: 16, RAMTotalMiB: 64 * 1024,
			GPUs: []GPUSpec{{Index: 0, Name: "GPU", VRAMTotalMiB: 16304, OtherUsedMiB: other, MarginMiB: WorkingMemoryMiB}}}
	}
	empty, busy := card(0), card(6*1024)

	vEmpty, _ := FitBudgets(empty)
	vBusy, _ := FitBudgets(busy)
	if d := vEmpty - vBusy; d < 5.5 || d > 6.5 {
		t.Errorf("6 GiB held by others took %.2f GiB off the budget", d)
	}

	rEmpty := PlanFit(m, DefaultConfig(), empty, ContextLong)
	rBusy := PlanFit(m, DefaultConfig(), busy, ContextLong)
	if rBusy.EstimateGiB > rBusy.BudgetGiB || rBusy.Config.ContextSize >= rEmpty.Config.ContextSize ||
		rBusy.Placement(m) != PlacementGPU {
		t.Errorf("busy card: %d tokens, %.1f of %.1f GiB; empty card: %d tokens",
			rBusy.Config.ContextSize, rBusy.EstimateGiB, rBusy.BudgetGiB, rEmpty.Config.ContextSize)
	}
	said := false
	for _, n := range rBusy.Notes {
		said = said || strings.Contains(n.Reason, "Other programs are using 6.0 GiB")
	}
	if !said {
		t.Errorf("no note about other programs' memory: %+v", rBusy.Notes)
	}
	for _, n := range rEmpty.Notes {
		if strings.Contains(n.Reason, "Other programs") {
			t.Error("an empty card got the note")
		}
	}

	if got := GPUMiB(busy); got[0] != CardBudgetMiB(busy.GPUs[0]) || got[0] != 16304-6*1024-WorkingMemoryMiB {
		t.Errorf("GPUMiB = %v, want the card's budget: less what others hold and the working memory", got)
	}
}

// A drafter's micro-batch of its own is set only where it is what makes
// a setting fit: never when the plan fits without it, never for a build
// without the option, and on some machine it buys a longer context than
// the plan could otherwise keep.
func TestPlanFitGivesTheDrafterASmallMicroBatchOnlyWhenNeeded(t *testing.T) {
	// On CUDA, where the drafter's scratch grows with its micro-batch
	// and the small one was measured to make plans fit. ROCm's is nearly
	// flat, so there the micro-batch rarely decides a plan.
	SetVRAMBackend("cuda")
	defer SetVRAMBackend("")
	base := defaultBase()
	base.SpecType = "draft-mtp"
	old := Target{Version: versionDraftUBatch - 1}

	helped := false
	for mib := 8 * 1024; mib <= 24*1024; mib += 128 {
		hw := oneGPU(mib)
		r := PlanFit(dense8B, base, hw, ContextMax)
		assertOneNotePerChange(t, base, r)

		hwOld := hw
		hwOld.Build = old
		without := PlanFit(dense8B, base, hwOld, ContextMax)
		if without.Config.DraftUBatchSize != 0 {
			t.Fatalf("%d MiB: a build without --spec-draft-n-ubatch was planned with one", mib)
		}
		if r.Config.DraftUBatchSize == 0 {
			if !reflect.DeepEqual(r.Config, without.Config) {
				t.Errorf("%d MiB: the plans differ though neither uses a draft micro-batch", mib)
			}
			continue
		}
		if r.Config.DraftUBatchSize != planDraftUBatch {
			t.Errorf("%d MiB: draft micro-batch %d, want %d", mib, r.Config.DraftUBatchSize, planDraftUBatch)
		}
		// It was needed: the same settings without it do not fit.
		c := r.Config
		c.DraftUBatchSize = 0
		if b := VRAMBreakdownForConfigOn(dense8B, &c, 1); b.Total() <= r.BudgetGiB {
			t.Errorf("%d MiB: a draft micro-batch was set where the plan fits without one", mib)
		}
		if r.Config.ContextSize > without.Config.ContextSize ||
			(r.Config.KVCacheQuant == "" && without.Config.KVCacheQuant != "") {
			helped = true
		}
	}
	if !helped {
		t.Error("no machine where the small draft micro-batch kept more context or a full-precision cache")
	}

	// No drafter, no draft micro-batch.
	r := PlanFit(dense8B, defaultBase(), oneGPU(9*1024), ContextMax)
	if r.Config.DraftUBatchSize != 0 {
		t.Errorf("a plan without speculative decoding set a draft micro-batch of %d", r.Config.DraftUBatchSize)
	}
}

// The budget is the card less other programs' memory, llama.cpp's
// working memory, the user's margin and the generation reservations. The R9700 case from the plan: 32,624
// MiB card, 1,300 MiB desktop, Qwen-Image and ACE-Step reserving 11,776
// + 8,192 MiB.
func TestCardBudgetWithReservations(t *testing.T) {
	card := GPUSpec{VRAMTotalMiB: 32624, OtherUsedMiB: 1300}
	if got := CardBudgetMiB(card); got != 32624-1300 {
		t.Errorf("budget with no margin = %d MiB, want all the card but the desktop", got)
	}
	card.MarginMiB = 2048
	plain := CardBudgetMiB(card)
	if plain != 32624-1300-2048 {
		t.Errorf("budget with a 2 GiB margin = %d MiB", plain)
	}
	card.ReservedMiB = 11776 + 8192
	got := CardBudgetMiB(card)
	if plain-got != 19968 {
		t.Errorf("reservations took %d MiB off the budget, want 19968", plain-got)
	}
	if card.UsableMiB() != 32624-1300-19968 {
		t.Errorf("UsableMiB = %d", card.UsableMiB())
	}
	if g := GPUMiB(Hardware{GPUs: []GPUSpec{card}}); g[0] != got {
		t.Errorf("GPUMiB = %v, want the card's budget with the reservations taken off (%d)", g, got)
	}
}

// A card that generation backends have reserved nearly all of is left
// out of the plan, so the model goes on the cards with room rather than
// being given a share of the full one, which every load would refuse.
func TestPlanFitLeavesOutACardWithNoRoom(t *testing.T) {
	hw := Hardware{LogicalCores: 16, RAMTotalMiB: 64 * 1024, GPUs: []GPUSpec{
		{Index: 0, Name: "GPU", VRAMTotalMiB: 16384, ReservedMiB: 15500},
		{Index: 1, Name: "GPU", VRAMTotalMiB: 16384},
		{Index: 2, Name: "GPU", VRAMTotalMiB: 16384, ReservedMiB: 7700},
	}}
	base := DefaultConfig()
	r := PlanFit(dense8B, base, hw, ContextLong)
	if !r.Fits || r.Config.GPUAssign != "1-2" || r.Config.TensorSplit != "0,1,1" || r.Config.MainGPU != 1 {
		t.Fatalf("placement = %q split %q main %d (fits %v), want GPUs 1-2",
			r.Config.GPUAssign, r.Config.TensorSplit, r.Config.MainGPU, r.Fits)
	}
	if loads := CardLoadsMiB(dense8B, &r.Config, GPUMiB(hw)); loads[0] != 0 {
		t.Errorf("GPU 0 still gets %d MiB of the model", loads[0])
	}
	want := cardBudgetGiB(hw.GPUs[1]) + cardBudgetGiB(hw.GPUs[2])
	if r.BudgetGiB != want {
		t.Errorf("budget = %.2f GiB, want the two cards' %.2f", r.BudgetGiB, want)
	}
	said := false
	for _, n := range r.Notes {
		if n.Field == "gpu_assign" {
			said = strings.Contains(n.Reason, "GPUs 1,2") && strings.Contains(n.Reason, "GPU 0 is left out")
		}
	}
	if !said {
		t.Errorf("the placement note does not say which card was left out: %+v", r.Notes)
	}
	assertOneNotePerChange(t, base, r)

	// Only GPU 1 has room: the model goes on it alone.
	hw.GPUs[2].ReservedMiB = 15500
	if r := PlanFit(dense8B, base, hw, ContextShort); r.Config.GPUAssign != "1" || r.Config.TensorSplit != "0,1,0" {
		t.Errorf("one card with room: placement = %q split %q, want GPU 1", r.Config.GPUAssign, r.Config.TensorSplit)
	}

	// No card has room: leaving them all out would place the model
	// nowhere, so the plan keeps every card and reports it does not fit.
	hw.GPUs[1].ReservedMiB = 15500
	if r := PlanFit(dense8B, base, hw, ContextShort); r.Config.GPUAssign != "all" {
		t.Errorf("no card with room: placement = %q, want all", r.Config.GPUAssign)
	}
}

// A card is left out only for lack of room: with room on every card the
// plan spans them all, as before.
func TestPlanFitKeepsEveryCardWithRoom(t *testing.T) {
	hw := Hardware{LogicalCores: 16, RAMTotalMiB: 64 * 1024, GPUs: []GPUSpec{
		{Index: 0, Name: "GPU", VRAMTotalMiB: 16384, ReservedMiB: 8000},
		{Index: 1, Name: "GPU", VRAMTotalMiB: 16384},
	}}
	if r := PlanFit(dense8B, DefaultConfig(), hw, ContextLong); r.Config.GPUAssign != "all" {
		t.Errorf("placement = %q, want all", r.Config.GPUAssign)
	}
}

func TestRouterMemoryMarginMiB(t *testing.T) {
	cases := []struct {
		margins []int
		want    int
	}{
		{nil, 0},
		{[]int{0, 0}, 1},         // never 0: that turns the accounting off
		{[]int{512, 2048}, 2048}, // the largest margin decides
		{[]int{512, 768}, 768},   // below 1 GiB is allowed
	}
	for _, c := range cases {
		var gpus []GPUSpec
		for _, m := range c.margins {
			gpus = append(gpus, GPUSpec{VRAMTotalMiB: 16376, MarginMiB: m})
		}
		if got := RouterMemoryMarginMiB(gpus); got != c.want {
			t.Errorf("%v: %d, want %d", c.margins, got, c.want)
		}
	}
}

// Autoconfigure's GPU choice: a card left out (OnlyGPUs) gets none of
// the model and none of the budget, and the whole-cards fallback never
// takes back its reservation, so the image and music backends keep it.
func TestPlanFitOnChosenGPUs(t *testing.T) {
	hw := Hardware{LogicalCores: 16, RAMTotalMiB: 64 * 1024, GPUs: []GPUSpec{
		{Index: 0, Name: "GPU", VRAMTotalMiB: 16384, ReservedMiB: 12288, EvictableMiB: 12288},
		{Index: 1, Name: "GPU", VRAMTotalMiB: 16384},
		{Index: 2, Name: "GPU", VRAMTotalMiB: 16384},
	}}
	base := DefaultConfig()
	r := PlanFit(dense8B, base, hw.OnlyGPUs([]int{1, 2}), ContextLong)
	if !r.Fits || r.Config.GPUAssign != "1-2" || r.Config.TensorSplit != "0,1,1" || r.Config.MainGPU != 1 {
		t.Fatalf("placement = %q split %q main %d (fits %v), want GPUs 1-2",
			r.Config.GPUAssign, r.Config.TensorSplit, r.Config.MainGPU, r.Fits)
	}
	if want := cardBudgetGiB(hw.GPUs[1]) + cardBudgetGiB(hw.GPUs[2]); r.BudgetGiB != want {
		t.Errorf("budget = %.2f GiB, want the two chosen cards' %.2f", r.BudgetGiB, want)
	}
	said := false
	for _, n := range r.Notes {
		if n.Field == "gpu_assign" {
			said = strings.Contains(n.Reason, "GPUs 1,2") && strings.Contains(n.Reason, "GPU 0 is left out, as chosen")
		}
		if n.Origin == "hardware fit" && strings.Contains(n.Reason, "use the whole GPUs") {
			t.Errorf("the plan took back a reservation on a card that was left out: %s", n.Reason)
		}
	}
	if !said {
		t.Errorf("the placement note does not say which card was left out: %+v", r.Notes)
	}
	assertOneNotePerChange(t, base, r)

	// A model too large for the chosen cards does not move onto GPU 0.
	r = PlanFit(dense8B, base, hw.OnlyGPUs([]int{2}), ContextMax)
	if r.Config.GPUAssign != "2" || r.Config.TensorSplit != "0,0,1" {
		t.Errorf("one chosen card: placement = %q split %q, want GPU 2 only", r.Config.GPUAssign, r.Config.TensorSplit)
	}

	// Every card chosen is the same as no choice.
	all := PlanFit(dense8B, base, hw.OnlyGPUs([]int{0, 1, 2}), ContextLong)
	none := PlanFit(dense8B, base, hw, ContextLong)
	if all.Config.GPUAssign != none.Config.GPUAssign || all.BudgetGiB != none.BudgetGiB {
		t.Errorf("all cards chosen: %q %.2f GiB, no choice: %q %.2f GiB",
			all.Config.GPUAssign, all.BudgetGiB, none.Config.GPUAssign, none.BudgetGiB)
	}
}

// appleMac is a 24 GB Apple Silicon Mac: the GPU's memory is the RAM, of
// which Metal lets the GPU wire about three quarters.
func appleMac() Hardware {
	return Hardware{GPUs: []GPUSpec{{Index: 0, Name: "Apple M4", VRAMTotalMiB: 18186, SharesRAM: true, MarginMiB: WorkingMemoryMiB}},
		LogicalCores: 10, RAMTotalMiB: 24 * 1024}
}

// On unified memory the GPU part of a plan comes out of the RAM, so a
// model larger than the RAM budget must not fit by putting layers on the
// CPU, as it would beside a discrete card of the same size.
func TestPlanFitOnUnifiedMemory(t *testing.T) {
	dense24 := &Model{NLayers: 80, NEmbd: 8192, NHead: 64, NKVHead: 8, ContextLength: 131072, SizeBytes: 24 * fitGiB}
	mac := appleMac()
	discrete := appleMac()
	discrete.GPUs[0].SharesRAM = false

	if r := PlanFit(dense24, defaultBase(), discrete, ContextShort); !r.Fits || r.Config.GPULayers >= 80 {
		t.Fatalf("beside a discrete card the 24 GiB model should fit with layers on the CPU: %+v", r.Config)
	}
	if r := PlanFit(dense24, defaultBase(), mac, ContextShort); r.Fits {
		t.Errorf("a 24 GiB model fits a 24 GB Mac: GPU %.1f GiB + system %.1f GiB", r.EstimateGiB, r.CPURAMGiB)
	}

	// What fits the RAM still fits, and the GPU part plus the system part
	// stays inside it.
	for _, m := range []*Model{dense8B, moe30B} {
		r := PlanFit(m, defaultBase(), mac, ContextShort)
		if !r.Fits {
			t.Errorf("%.1f GiB model does not fit a 24 GB Mac", float64(m.SizeBytes)/float64(fitGiB))
			continue
		}
		if _, ram := FitBudgets(mac); r.EstimateGiB+r.CPURAMGiB > ram {
			t.Errorf("plan uses %.1f + %.1f GiB of a %.1f GiB RAM budget", r.EstimateGiB, r.CPURAMGiB, ram)
		}
	}
	if !SharedMemory(mac) || SharedMemory(discrete) {
		t.Error("SharedMemory does not follow SharesRAM")
	}
}

// On a Mac nothing moves to other memory: the plan's notes say the CPU
// runs the experts, point at the GPU's limit, and set one thread per
// performance core.
func TestPlanFitNotesOnUnifiedMemory(t *testing.T) {
	moe := &Model{NLayers: 48, NEmbd: 2048, NHead: 32, NKVHead: 4,
		ContextLength: 262144, SizeBytes: 18 * fitGiB,
		ExpertCount: 128, ExpertUsedCount: 8, ExpertBytes: 18*fitGiB - fitGiB, ExpertLayerFirst: 0, ExpertLayers: 48}
	mac := appleMac()
	mac.PerfCores = 4
	r := PlanFit(moe, defaultBase(), mac, ContextShort)
	if !r.Fits || r.Config.CPUMoE == 0 {
		t.Fatalf("a 19 GiB MoE on a 24 GB Mac should fit with experts on the CPU: fits %v, cpu_moe %d", r.Fits, r.Config.CPUMoE)
	}
	if r.Config.Threads != 4 {
		t.Errorf("threads %d, want one per performance core (4)", r.Config.Threads)
	}
	var all string
	for _, n := range r.Notes {
		all += n.Field + ": " + n.Reason + "\n"
	}
	for _, want := range []string{"cpu_moe: The CPU runs the expert weights", "one per performance core", "iogpu.wired_limit_mb"} {
		if !strings.Contains(all, want) {
			t.Errorf("notes miss %q:\n%s", want, all)
		}
	}
	if strings.Contains(all, "system memory") {
		t.Errorf("notes on a Mac speak of system memory:\n%s", all)
	}

	// Beside a discrete card the words stay as they were.
	pc := oneGPU(12 * 1024)
	r = PlanFit(moe, defaultBase(), pc, ContextShort)
	all = ""
	for _, n := range r.Notes {
		all += n.Reason + "\n"
	}
	if !strings.Contains(all, "in system memory") || strings.Contains(all, "iogpu") {
		t.Errorf("notes on a PC:\n%s", all)
	}
}

// The planner's steps between two powers of two are eighths.
func TestFitContexts(t *testing.T) {
	got := FitContexts(131072)
	want := []int{131072, 122880, 114688, 106496, 98304, 90112, 81920, 73728, 65536, 61440}
	if !reflect.DeepEqual(got[:len(want)], want) {
		t.Errorf("FitContexts(131072) starts %v, want %v", got[:len(want)], want)
	}
	if last := got[len(got)-1]; last != minFitContext {
		t.Errorf("FitContexts ends at %d, want %d", last, minFitContext)
	}
	for _, c := range got {
		if c%512 != 0 {
			t.Errorf("%d is not a multiple of 512", c)
		}
	}
	// A trained limit that is not a power of two steps to the eighth
	// below it.
	if n := NextFitContext(40960); n != 36864 {
		t.Errorf("NextFitContext(40960) = %d, want 36864", n)
	}
	if n := NextFitContext(1048576); n != 983040 {
		t.Errorf("NextFitContext(1048576) = %d, want 983040", n)
	}
	if got := FitContexts(minFitContext); !reflect.DeepEqual(got, []int{minFitContext}) {
		t.Errorf("FitContexts(%d) = %v, want just itself", minFitContext, got)
	}
}

// A model that fits between two halving steps gets the room up to the
// step it missed, with the settings of the step that fitted: the 8B
// model asked for its full 131,072 tokens on a 12 GiB card used to get
// 65,536 tokens; it fits more than that.
func TestPlanFitGrowsIntoTheRoomBetweenSteps(t *testing.T) {
	r := PlanFit(dense8B, defaultBase(), oneGPU(12*1024), ContextMax)
	if !r.Fits {
		t.Fatalf("does not fit: %+v", r)
	}
	if c := r.Config.ContextSize; c <= 65536 || c >= 131072 || c%8192 != 0 {
		t.Errorf("context %d, want an eighth step between 65,536 and 131,072", c)
	}
	// One step more does not fit.
	more := r.Config
	more.ContextSize += 8192
	budget, ram := FitBudgets(oneGPU(12 * 1024))
	if _, ok := fitsOn(dense8B, &more, 1, budget, ram, false, GPUMiB(oneGPU(12*1024))); ok && more.ContextSize < 131072 {
		t.Errorf("%d tokens fit too, but the plan stopped at %d", more.ContextSize, r.Config.ContextSize)
	}
	assertOneNotePerChange(t, defaultBase(), r)
}

// keepOnGPU is hw with Autoconfigure's "Keep the whole model on the GPU".
func keepOnGPU(hw Hardware) Hardware {
	hw.KeepOnGPU = true
	return hw
}

// With KeepOnGPU the planner reduces the context rather than keep any of
// the model in system memory: a MoE model that would get cpu_moe at its full context
// gets a smaller context with every expert on the GPU, and a dense model
// that only fits partly offloaded does not fit at all.
func TestPlanFitKeepOnGPU(t *testing.T) {
	t.Run("MoE reduces context instead of moving experts", func(t *testing.T) {
		hw := oneGPU(22 * 1024)
		if r := PlanFit(moe30B, defaultBase(), hw, ContextMax); r.Config.CPUMoE == 0 {
			t.Fatalf("test setup: without KeepOnGPU the plan should move experts: %+v", r.Config)
		}
		base := defaultBase()
		r := PlanFit(moe30B, base, keepOnGPU(hw), ContextMax)
		c := r.Config
		if !r.Fits || c.CPUMoE != 0 || c.GPULayers != 999 || c.ContextSize >= moe30B.ContextLength {
			t.Errorf("want everything on the GPU at a reduced context: fits %v, %+v", r.Fits, c)
		}
		if r.CPURAMGiB > 0.05 {
			t.Errorf("%.1f GiB in system memory", r.CPURAMGiB)
		}
		if c.Threads != base.Threads {
			t.Errorf("threads changed to %d with nothing on the CPU", c.Threads)
		}
		if !notesMention(r, "context_size", "whole model on the GPU") {
			t.Error("the context note does not say it was reduced for the user's choice")
		}
		assertOneNotePerChange(t, base, r)
	})
	t.Run("expert offload in the base is removed", func(t *testing.T) {
		base := defaultBase()
		base.CPUMoE = 4
		r := PlanFit(moe30B, base, keepOnGPU(oneGPU(24*1024)), ContextShort)
		if !r.Fits || r.Config.CPUMoE != 0 {
			t.Errorf("want cpu_moe 0: %+v", r.Config)
		}
	})
	t.Run("dense model that needs CPU layers does not fit", func(t *testing.T) {
		r := PlanFit(dense70B, defaultBase(), keepOnGPU(oneGPU(8*1024)), ContextMedium)
		if r.Fits {
			t.Errorf("a 40 GiB model fits on 8 GiB with everything on the GPU: %+v", r.Config)
		}
		if r.Config.GPULayers > 0 && r.Config.GPULayers < dense70B.NLayers {
			t.Errorf("partial offload planned: %d layers", r.Config.GPULayers)
		}
		if !notesMention(r, "", "Keep the whole model on the GPU") {
			t.Error("the note does not say how to allow system memory")
		}
	})
	t.Run("a model that fits is unchanged", func(t *testing.T) {
		hw := oneGPU(24 * 1024)
		a := PlanFit(dense8B, defaultBase(), hw, ContextMedium)
		b := PlanFit(dense8B, defaultBase(), keepOnGPU(hw), ContextMedium)
		if !reflect.DeepEqual(a.Config, b.Config) {
			t.Errorf("plans differ:\n%+v\n%+v", a.Config, b.Config)
		}
	})
}

// Extra long asks for 512K on a 1M model, and the planner keeps it where
// it fits instead of planning toward the model's own limit.
func TestPlanFitExtraLong(t *testing.T) {
	m := *moe30B
	m.ContextLength = 1048576
	base := defaultBase()
	r := PlanFit(&m, base, oneGPU(64*1024), ContextXL)
	if !r.Fits || r.Config.ContextSize != 524288 || r.Config.CPUMoE != 0 {
		t.Errorf("want 524288 with everything on the GPU: fits %v, %+v", r.Fits, r.Config)
	}
	assertOneNotePerChange(t, base, r)
}

// The other-programs note offers what freed memory could buy this plan:
// fewer layers in system memory only when part of the model is there.
func TestOtherProgramsNoteMatchesThePlan(t *testing.T) {
	busy := func(mib int) Hardware {
		hw := oneGPU(mib)
		hw.GPUs[0].OtherUsedMiB = 2048
		return hw
	}
	cases := []struct {
		name string
		m    *Model
		hw   Hardware
		want string
	}{
		{"all on the GPU", dense8B, busy(24 * 1024), "more context may fit"},
		{"experts in system memory", moe30B, busy(18 * 1024), "more context or fewer layers in system memory may fit"},
		{"kept on the GPU by choice", moe30B, keepOnGPU(busy(22 * 1024)), "more context may fit"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			r := PlanFit(c.m, defaultBase(), c.hw, ContextMedium)
			if !notesMention(r, "", c.want) {
				t.Errorf("want %q; cpu_moe %d, notes %+v", c.want, r.Config.CPUMoE, r.Notes)
			}
		})
	}
}
