package autoconfig

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/tmac1973/llama-toolchest/internal/models"
)

// threeCards is the machine the test load was written for: three 16 GiB
// cards, where a plan can fit in total and still overflow one of them.
func threeCards() models.Hardware {
	return models.Hardware{GPUs: []models.GPUSpec{
		{Index: 0, VRAMTotalMiB: 16376}, {Index: 1, VRAMTotalMiB: 16376}, {Index: 2, VRAMTotalMiB: 16376},
	}, LogicalCores: 16, RAMTotalMiB: 64 * 1024}
}

// verifier is a machine for the test load to run on: runs decides whether
// a config loads, and every config it is asked about is recorded.
type verifier struct {
	runs  func(models.ModelConfig) Check
	err   error
	tried []models.ModelConfig
}

func (v *verifier) verify(_ context.Context, _ string, cfg models.ModelConfig) (Check, error) {
	v.tried = append(v.tried, cfg)
	if v.err != nil {
		return Check{}, v.err
	}
	return v.runs(cfg), nil
}

func outOfMemoryOn(device int) Check {
	return Check{OutOfMemory: true, Device: device, Reason: "CUDA error: out of memory"}
}

func runWith(t *testing.T, hw models.Hardware, v *verifier) *Result {
	t.Helper()
	res, err := Run(context.Background(), Deps{Registry: runRegistry(t), Hardware: hw, Verify: v.verify},
		runModelID, models.ContextShort)
	if err != nil {
		t.Fatal(err)
	}
	return res
}

func noteFor(res *Result, field string) string {
	var out []string
	for _, n := range res.Notes {
		if n.Field == field {
			out = append(out, n.Origin+": "+n.Reason)
		}
	}
	return strings.Join(out, " | ")
}

// Settings that load and answer are proposed as they are, and the review
// can say they were checked.
func TestVerifyPassesAProposalThatRuns(t *testing.T) {
	v := &verifier{runs: func(models.ModelConfig) Check { return Check{OK: true} }}
	res := runWith(t, threeCards(), v)

	if res.Check.Status != VerifyPassed || res.Check.Attempts != 1 || res.Check.Adjusted != 0 {
		t.Errorf("check = %+v, want passed on the first load with nothing adjusted", res.Check)
	}
	if len(v.tried) != 1 {
		t.Fatalf("loaded %d times, want once", len(v.tried))
	}
	if res.Proposed.GPUAssign == "custom" || res.Proposed.UBatchSize != 0 {
		t.Errorf("a proposal that ran was changed: %+v", res.Proposed)
	}
	// What was loaded is what is proposed, draft layers included.
	if v.tried[0].SpecType != "draft-mtp" {
		t.Errorf("the test load ran with spec_type %q; it must load the finished proposal", v.tried[0].SpecType)
	}
}

// The case this exists for: the plan fits in total, and one card runs
// out while the others have room. Moving layers off that card costs
// nothing, so it is what is tried first.
func TestVerifyMovesLayersOffTheCardThatRanOut(t *testing.T) {
	v := &verifier{runs: func(cfg models.ModelConfig) Check {
		if cfg.TensorSplit == "" {
			return outOfMemoryOn(2)
		}
		return Check{OK: true}
	}}
	res := runWith(t, threeCards(), v)

	if res.Check.Status != VerifyPassed || res.Check.Attempts != 2 || res.Check.Adjusted != 1 {
		t.Fatalf("check = %+v, want passed on the second load with one setting adjusted", res.Check)
	}
	p := res.Proposed
	if p.GPUAssign != "custom" || p.TensorSplit != "20,20,17" || p.SplitMode != "layer" {
		t.Errorf("placement = %q / %q / %q, want a custom layer split of 20,20,17", p.GPUAssign, p.TensorSplit, p.SplitMode)
	}
	if p.UBatchSize != 0 || p.ContextSize != 8192 {
		t.Errorf("the prompt batch or the context was reduced (%d / %d) when moving layers was enough", p.UBatchSize, p.ContextSize)
	}
	note := noteFor(res, "gpu_assign")
	for _, want := range []string{"test load", "GPU 2", "20,20,17"} {
		if !strings.Contains(note, want) {
			t.Errorf("gpu_assign note %q does not mention %q", note, want)
		}
	}
	if res.Fit.Config.TensorSplit != p.TensorSplit {
		t.Error("the fit result still describes the plan that did not run")
	}
}

// A load that answered but left a card nearly full is adjusted like one
// that ran out, and the note says what actually happened.
func TestVerifyAdjustsALoadThatLeftACardNearlyFull(t *testing.T) {
	v := &verifier{runs: func(cfg models.ModelConfig) Check {
		if cfg.TensorSplit == "" {
			return Check{OutOfMemory: true, LowMemory: true, Device: 0, Reason: "it left only 497 MiB free on GPU 0"}
		}
		return Check{OK: true}
	}}
	res := runWith(t, threeCards(), v)
	if res.Check.Status != VerifyPassed || res.Check.Adjusted != 1 {
		t.Fatalf("check = %+v, want passed after one adjustment", res.Check)
	}
	note := noteFor(res, "gpu_assign")
	if !strings.Contains(note, "left too little GPU memory free") || strings.Contains(note, "ran out of memory") {
		t.Errorf("note = %q, want it to say the load left too little memory free", note)
	}
}

// When nothing fits, the steps are taken in order of what they cost:
// layers moved (nothing), a smaller prompt batch (some speed), an 8-bit
// KV cache (very little quality), then the context (what the model can
// hold). And the run ends, with the proposal
// left as estimated and marked as not working.
func TestVerifyStepsDownInOrderOfCostAndGivesUp(t *testing.T) {
	v := &verifier{runs: func(models.ModelConfig) Check { return outOfMemoryOn(2) }}
	res := runWith(t, threeCards(), v)

	// Six loads, the most one run makes.
	if res.Check.Status != VerifyFailed || res.Check.Attempts != 6 {
		t.Fatalf("check = %+v, want failed after 6 loads", res.Check)
	}
	if !strings.Contains(res.Check.Reason, "out of memory") {
		t.Errorf("reason = %q, want what the server reported", res.Check.Reason)
	}
	if !res.Check.OutOfMemory {
		t.Errorf("check = %+v, want marked as running out of memory, so it is not offered for saving", res.Check)
	}
	if len(v.tried) != 6 {
		t.Fatalf("loaded %d times, want 6", len(v.tried))
	}
	type step struct {
		split  string
		ubatch int
		kv     string
		ctx    int
	}
	var got []step
	for _, c := range v.tried {
		got = append(got, step{c.TensorSplit, c.UBatchSize, c.KVCacheQuant, c.ContextSize})
	}
	want := []step{
		{"", 0, "", 8192},               // the plan
		{"20,20,17", 0, "", 8192},       // layers off the card that ran out
		{"20,20,14", 0, "", 8192},       // and again
		{"20,20,14", 256, "", 8192},     // then a smaller prompt batch
		{"20,20,14", 256, "q8_0", 8192}, // then an 8-bit KV cache
		{"20,20,14", 256, "q8_0", 7680}, // then the next smaller context
	}
	for i, w := range want {
		if got[i] != w {
			t.Errorf("load %d = %+v, want %+v", i+1, got[i], w)
		}
	}
	// Nothing ran, so nothing the check tried is proposed.
	if res.Proposed.GPUAssign == "custom" || res.Proposed.UBatchSize != 0 || res.Proposed.ContextSize != 8192 {
		t.Errorf("a plan that never ran was proposed: %+v", res.Proposed)
	}
	if noteFor(res, "gpu_assign") != "" && strings.Contains(noteFor(res, "gpu_assign"), "test load") {
		t.Error("a note explains an adjustment that was not kept")
	}
}

// A failed load takes minutes, so the number of them is bounded however
// much context there is left to halve.
func TestVerifyStopsAtTheLimitOnLoads(t *testing.T) {
	v := &verifier{runs: func(models.ModelConfig) Check { return outOfMemoryOn(2) }}
	res, err := Run(context.Background(), Deps{Registry: runRegistry(t), Hardware: threeCards(), Verify: v.verify},
		runModelID, models.ContextMax)
	if err != nil {
		t.Fatal(err)
	}
	if res.Check.Status != VerifyFailed || len(v.tried) != maxChecks {
		t.Errorf("check = %+v after %d loads, want failed after %d", res.Check, len(v.tried), maxChecks)
	}
}

// A reduced context is explained once, by the note that says why, and
// the fit's note for the size it no longer has is dropped.
func TestVerifyReplacesTheFitsNoteForASizeItReduced(t *testing.T) {
	v := &verifier{runs: func(cfg models.ModelConfig) Check {
		if cfg.ContextSize > 7168 {
			return outOfMemoryOn(0)
		}
		return Check{OK: true}
	}}
	// One card: there is nowhere to move layers to.
	res := runWith(t, gpu24(), v)

	if res.Check.Status != VerifyPassed {
		t.Fatalf("check = %+v", res.Check)
	}
	if res.Proposed.ContextSize != 7168 || res.Proposed.UBatchSize != 256 {
		t.Errorf("context / prompt batch = %d / %d, want 7168 / 256", res.Proposed.ContextSize, res.Proposed.UBatchSize)
	}
	if res.Proposed.GPUAssign == "custom" {
		t.Error("layers were moved on a machine with one card")
	}
	note := noteFor(res, "context_size")
	if !strings.Contains(note, "test load") || !strings.Contains(note, "7,168") {
		t.Errorf("context note = %q, want the test load's explanation", note)
	}
	if strings.Contains(note, "hardware fit") {
		t.Errorf("context note = %q: the fit's note for the larger size is still there", note)
	}
	if res.Check.Adjusted != 3 {
		t.Errorf("adjusted = %d, want 3 (prompt batch, KV cache and context)", res.Check.Adjusted)
	}
}

// When an 8-bit KV cache is enough, the context is kept: on asmodean the
// 35B-A3B at 262,144 tokens was halved without this step.
func TestVerifyTriesAn8BitCacheBeforeTheContext(t *testing.T) {
	v := &verifier{runs: func(cfg models.ModelConfig) Check {
		if cfg.KVCacheQuant == "" {
			return Check{OutOfMemory: true, LowMemory: true, Device: 0, Reason: "it left only 99 MiB free on GPU 0"}
		}
		return Check{OK: true}
	}}
	res := runWith(t, gpu24(), v)
	if res.Check.Status != VerifyPassed {
		t.Fatalf("check = %+v", res.Check)
	}
	if res.Proposed.KVCacheQuant != "q8_0" || res.Proposed.ContextSize != 8192 {
		t.Errorf("KV cache / context = %q / %d, want q8_0 at the planned 8192", res.Proposed.KVCacheQuant, res.Proposed.ContextSize)
	}
	if note := noteFor(res, "kv_cache_quant"); !strings.Contains(note, "test load") || !strings.Contains(note, "left too little GPU memory free") {
		t.Errorf("KV cache note = %q, want the test load's explanation", note)
	}
}

// A failure that is not about memory is not one a smaller plan fixes.
// One load, and the review says what went wrong.
func TestVerifyDoesNotStepDownForOtherFailures(t *testing.T) {
	v := &verifier{runs: func(models.ModelConfig) Check {
		return Check{Reason: "error loading model: unknown architecture", Device: -1}
	}}
	res := runWith(t, threeCards(), v)

	if res.Check.Status != VerifyFailed || res.Check.Attempts != 1 {
		t.Errorf("check = %+v, want failed after one load", res.Check)
	}
	if !strings.Contains(res.Check.Reason, "unknown architecture") {
		t.Errorf("reason = %q", res.Check.Reason)
	}
	if res.Check.OutOfMemory {
		t.Errorf("check = %+v: a failure that is not about memory must stay saveable", res.Check)
	}
	if len(v.tried) != 1 {
		t.Errorf("loaded %d times for a failure a smaller plan cannot fix", len(v.tried))
	}
}

// When the check cannot be run at all, the proposal is still returned,
// marked as not checked, with the reason.
func TestVerifyThatCannotRunLeavesTheProposalUnchecked(t *testing.T) {
	v := &verifier{err: errors.New("a benchmark started and is using the GPU")}
	res := runWith(t, threeCards(), v)

	if res.Check.Status != VerifySkipped || !strings.Contains(res.Check.Reason, "benchmark") {
		t.Errorf("check = %+v, want skipped with the reason", res.Check)
	}
	if res.Proposed.ContextSize != 8192 {
		t.Errorf("proposal lost: %+v", res.Proposed)
	}
}

// Without a verifier nothing is loaded and nothing is claimed.
func TestRunWithoutAVerifierChecksNothing(t *testing.T) {
	res, err := Run(context.Background(), Deps{Registry: runRegistry(t), Hardware: threeCards()}, runModelID, models.ContextShort)
	if err != nil {
		t.Fatal(err)
	}
	if res.Check.Status != "" {
		t.Errorf("check status = %q with no verifier", res.Check.Status)
	}
}

func TestMoveLayersOff(t *testing.T) {
	layer := models.ModelConfig{GPUAssign: "all", SplitMode: "layer"}
	tests := []struct {
		name    string
		cfg     models.ModelConfig
		device  int
		gpus    int
		want    string // the new split; "" when nothing is moved
		wantDev int
	}{
		{"the named card", layer, 1, 3, "20,17,20", 1},
		{"a second move from the same card", models.ModelConfig{GPUAssign: "custom", SplitMode: "layer", TensorSplit: "20,20,17"}, 2, 3, "20,20,14", 2},
		{"a second move from another card", models.ModelConfig{GPUAssign: "custom", SplitMode: "layer", TensorSplit: "20,20,17"}, 1, 3, "20,17,17", 1},
		{"no card named, model drafts: the last card", models.ModelConfig{GPUAssign: "all", SplitMode: "layer", SpecType: "draft-mtp"}, -1, 3, "20,20,17", 2},
		{"no card named, no draft context", layer, -1, 3, "", 0},
		{"one card", layer, 0, 1, "", 0},
		{"tensor parallelism", models.ModelConfig{GPUAssign: "tensor-3", SplitMode: "tensor"}, 2, 3, "", 0},
		{"a card left out of the assignment", models.ModelConfig{GPUAssign: "0-1", SplitMode: "layer", TensorSplit: "1,1,0"}, 1, 3, "20,17,0", 1},
		{"a card left out, the other named", models.ModelConfig{GPUAssign: "1-2", SplitMode: "layer", TensorSplit: "0,1,1"}, 0, 3, "", 0},
		{"one card left", models.ModelConfig{GPUAssign: "1", SplitMode: "layer", TensorSplit: "0,1,0"}, 1, 3, "", 0},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			next, dev, ok := moveLayersOff(tt.cfg, tt.device, tt.gpus, "")
			if tt.want == "" {
				if ok {
					t.Errorf("moved layers (split %q) where there was nothing to move", next.TensorSplit)
				}
				return
			}
			if !ok || next.TensorSplit != tt.want || dev != tt.wantDev {
				t.Errorf("split = %q from GPU %d (ok=%v), want %q from GPU %d", next.TensorSplit, dev, ok, tt.want, tt.wantDev)
			}
			if next.GPUAssign != "custom" {
				t.Errorf("gpu_assign = %q; only \"custom\" keeps a written split when the config is saved", next.GPUAssign)
			}
		})
	}
}

// A split the launch balanced (experts in system memory, or a looped
// model) is the one the load ran with, so the move starts from it rather
// than from an even split.
func TestMoveLayersOffStartsFromTheLaunchSplit(t *testing.T) {
	cfg := models.ModelConfig{GPUAssign: "1-2", SplitMode: "layer", TensorSplit: "0,1,1"}
	next, dev, ok := moveLayersOff(cfg, 2, 3, "0,16,32")
	if !ok || dev != 2 || next.TensorSplit != "0,16,27" || next.GPUAssign != "custom" {
		t.Errorf("split = %q from GPU %d (ok=%v, assign %q), want \"0,16,27\" from GPU 2 as custom", next.TensorSplit, dev, ok, next.GPUAssign)
	}
}

// Draft layers are turned on after the fit is planned, and the draft
// context they need is memory too. A fit planned without it chooses a
// context that only fits while drafting is off.
func TestFitIsPlannedWithTheDraftContext(t *testing.T) {
	estimate := func(mtpLayers int) (float64, int) {
		// With no margin the plan without draft layers fills the card,
		// and the one with them moves layers off it; the old 8% margin
		// leaves room for the draft context, so the two compare.
		hw := gpu24()
		hw.GPUs[0].MarginMiB = 1966
		res, err := Run(context.Background(), Deps{Registry: runRegistryWithMTP(t, mtpLayers), Hardware: hw},
			runModelID, models.ContextMax)
		if err != nil {
			t.Fatal(err)
		}
		return res.Fit.EstimateGiB, res.Proposed.ContextSize
	}
	with, ctxWith := estimate(1)
	without, ctxWithout := estimate(0)
	if ctxWith != ctxWithout {
		t.Skipf("the two plans chose different contexts (%d and %d), so their estimates are not comparable", ctxWith, ctxWithout)
	}
	if with <= without {
		t.Errorf("estimate with draft layers = %.2f GiB, without = %.2f GiB; the draft context was not counted", with, without)
	}
}

func refusedForReservationsOn(device int) Check {
	return Check{OutOfMemory: true, Reserved: true, Device: device,
		Reason: "Not enough VRAM: 9.5 GiB reserved for generation backends on GPU 1 (flux-gpu1 9.5 GiB); the LLM needs about 7.2 GiB there and 5.2 GiB is left"}
}

// A test load refused because it did not fit beside a generation
// reservation is adjusted like one that ran out of memory on that GPU,
// and the note says what happened.
func TestVerifyMovesLayersOffACardWithAReservation(t *testing.T) {
	v := &verifier{runs: func(cfg models.ModelConfig) Check {
		if cfg.TensorSplit == "" {
			return refusedForReservationsOn(1)
		}
		return Check{OK: true}
	}}
	res := runWith(t, threeCards(), v)
	if res.Check.Status != VerifyPassed || res.Check.Attempts != 2 || res.Check.Reserved {
		t.Fatalf("check = %+v, want passed on the second load", res.Check)
	}
	if note := noteFor(res, "gpu_assign"); !strings.Contains(note, "reserved for image and music backends") || !strings.Contains(note, "GPU 1") {
		t.Errorf("gpu_assign note %q does not say the reservation on GPU 1 was the problem", note)
	}
}

// When no adjustment fits beside the reservations, the review is told the
// settings cannot be loaded, so it does not offer them for saving.
func TestVerifyReportsSettingsThatNeverFitBesideReservations(t *testing.T) {
	v := &verifier{runs: func(models.ModelConfig) Check { return refusedForReservationsOn(1) }}
	res := runWith(t, threeCards(), v)
	if res.Check.Status != VerifyFailed || !res.Check.Reserved {
		t.Errorf("check = %+v, want failed and marked as not fitting beside reservations", res.Check)
	}
}

// When a plan with an 8-bit cache and a small batch still runs out of
// memory, the experts of two more layers go to system memory before the
// context is cut, as in the hardware fit. A model kept on the GPU, or one
// with no experts, goes straight to a smaller context.
func TestStepDownMovesExpertsBeforeContext(t *testing.T) {
	cfg := models.ModelConfig{ContextSize: 131072, UBatchSize: checkedUBatch, KVCacheQuant: "q8_0", CPUMoE: 0}
	moves := maxSplitMoves
	all := expertSpan{first: 0, layers: 40}
	next, note, ok := stepDown(cfg, outOfMemoryOn(0), 2, "", &moves, all)
	if !ok || next.CPUMoE != cpuMoEStep || next.ContextSize != 131072 || note.Field != "cpu_moe" {
		t.Errorf("got cpu_moe %d, context %d, note %q; want %d experts moved and the context kept", next.CPUMoE, next.ContextSize, note.Field, cpuMoEStep)
	}
	cfg.CPUMoE = 39
	if next, _, _ = stepDown(cfg, outOfMemoryOn(0), 2, "", &moves, all); next.CPUMoE != 40 {
		t.Errorf("cpu_moe = %d, want the model's 40 expert layers at most", next.CPUMoE)
	}
	cfg.CPUMoE = 0
	next, note, ok = stepDown(cfg, outOfMemoryOn(0), 2, "", &moves, expertSpan{})
	if !ok || next.CPUMoE != 0 || next.ContextSize >= 131072 || note.Field != "context_size" {
		t.Errorf("with no expert step: got cpu_moe %d, context %d, note %q; want a smaller context", next.CPUMoE, next.ContextSize, note.Field)
	}
}

// --n-cpu-moe counts from layer 0. NemoChonk-Nano's experts begin at
// layer 3, so the first step goes to 5, which moves two layers' experts,
// and the note counts those two.
func TestStepDownCountsFromTheFirstExpertLayer(t *testing.T) {
	cfg := models.ModelConfig{ContextSize: 131072, UBatchSize: checkedUBatch, KVCacheQuant: "q8_0"}
	moves := maxSplitMoves
	span := expertSpan{first: 3, layers: 35}
	next, note, _ := stepDown(cfg, outOfMemoryOn(0), 2, "", &moves, span)
	if next.CPUMoE != 5 {
		t.Errorf("cpu_moe = %d, want 5 (the experts of layers 3 and 4)", next.CPUMoE)
	}
	if !strings.Contains(note.Reason, "experts of 2 layers") {
		t.Errorf("note %q does not count the two expert layers", note.Reason)
	}
	cfg.CPUMoE = 37
	if next, _, _ = stepDown(cfg, outOfMemoryOn(0), 2, "", &moves, span); next.CPUMoE != 38 {
		t.Errorf("cpu_moe = %d, want 38, the last expert layer", next.CPUMoE)
	}
}

func TestExpertSteps(t *testing.T) {
	moe := &models.Model{ExpertLayerFirst: 3, ExpertLayers: 35}
	if got := expertSteps(moe, models.Hardware{}); got != (expertSpan{3, 35}) {
		t.Errorf("MoE model: %+v, want layers 3 to 37", got)
	}
	if got := expertSteps(moe, models.Hardware{KeepOnGPU: true}); got.layers != 0 {
		t.Errorf("kept on the GPU: %+v, want none", got)
	}
	if got := expertSteps(&models.Model{}, models.Hardware{}); got.layers != 0 {
		t.Errorf("dense model: %+v, want none", got)
	}
}
