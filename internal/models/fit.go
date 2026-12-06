package models

import (
	"fmt"
	"math"
	"slices"
	"strings"
)

// ContextClass is the context size a user asks autoconfigure for, in
// plain terms rather than tokens.
type ContextClass string

const (
	ContextShort  ContextClass = "short"  // about 8,000 tokens
	ContextMedium ContextClass = "medium" // about 32,000 tokens
	ContextLong   ContextClass = "long"   // about 128,000 tokens
	ContextHuge   ContextClass = "huge"   // about 256,000 tokens
	ContextXL     ContextClass = "xl"     // about 512,000 tokens
	ContextMax    ContextClass = "max"    // the model's trained limit
)

// ContextClassTokens is the target context of each class except
// ContextMax, which uses the model's trained context length.
var ContextClassTokens = map[ContextClass]int{
	ContextShort:  8192,
	ContextMedium: 32768,
	ContextLong:   131072,
	ContextHuge:   262144,
	ContextXL:     524288,
}

// minFitContext is the smallest context the planner reduces to. Below it a
// model is hardly usable for chat, so the planner reports that it does not
// fit rather than offering it.
const minFitContext = 4096

// unknownContextFallback stands in for a trained context length that the
// GGUF did not state.
const unknownContextFallback = 32768

// GPUSpec is one GPU as the planner sees it.
type GPUSpec struct {
	Index        int
	Name         string
	VRAMTotalMiB int
	IsIGPU       bool
	// SharesRAM says the card's memory is the machine's RAM (Apple
	// Silicon unified memory). A plan on such a card has one pool: the
	// GPU part and the system-memory part together must fit the RAM.
	SharesRAM bool
	// OtherUsedMiB is memory other programs hold on the card (a desktop,
	// another server), which a plan has to leave to them.
	OtherUsedMiB int
	// ReservedMiB is memory reserved on the card for generation backend
	// instances (image and music servers), whether they are running or
	// not. A plan leaves it to them, as it does other programs' memory.
	ReservedMiB int
	// EvictableMiB is the part of ReservedMiB a loading model may take
	// back by stopping the backends that hold it: with auto-evict on,
	// every reservation but those of backends kept running. 0 when
	// auto-evict is off. A model that fits beside the reservations is
	// planned beside them; one that does not gets the whole cards
	// (WholeCards, RoomFor).
	EvictableMiB int
	// LeftOut says a plan must not put the model on this card: someone
	// chose other GPUs for it in Autoconfigure (OnlyGPUs), usually to
	// keep the card for image and music backends.
	LeftOut bool
	// MarginMiB is the memory kept free on the card (Settings → GPU memory
	// margin). 0 keeps nothing free; the default is WorkingMemoryMiB.
	MarginMiB int
}

// SetReservation sets the card's generation reservations from what the
// backends on it reserve in all (reserved) and the part a loading model
// may stop them for (evictable), limited to what the card holds beside
// other programs. Backends on one card take turns, and with auto-evict
// on, every enabled one counts, so the sum can be many times the card;
// more than the card cannot be kept from a model, and only makes
// messages show memory the card does not have. The part of backends kept
// running is limited first, because a load never takes it back; the
// evictable part gets what the card has left after it.
func (g *GPUSpec) SetReservation(reserved, evictable int) {
	card := max(0, g.VRAMTotalMiB-g.OtherUsedMiB)
	evictable = max(0, min(evictable, reserved))
	kept := min(reserved-evictable, card)
	g.EvictableMiB = min(evictable, card-kept)
	g.ReservedMiB = kept + g.EvictableMiB
}

// KeptFreeMiB is the memory a plan leaves free on the card: its margin.
func (g GPUSpec) KeptFreeMiB() int {
	return g.MarginMiB
}

// UsableMiB is what the card leaves for llama.cpp before the safety
// margin: its total less other programs' use and generation reservations.
func (g GPUSpec) UsableMiB() int {
	return max(0, g.VRAMTotalMiB-g.OtherUsedMiB-g.ReservedMiB)
}

// WorkingMemoryMiB is the memory a plan leaves free on every GPU for
// llama.cpp itself: real chats process a prompt in parts, and llama.cpp
// asks for more working memory on the first card as they do, more than
// the estimate and a test load show. Settings that passed every test run
// with about 500 MiB left on one card crashed with out of memory on the
// first real chat; with 1.3 GiB left they ran. It is the default GPU
// memory margin (config.DefaultVRAMMarginMiB). A smaller margin is
// allowed, at the risk of that crash.
const WorkingMemoryMiB = 1024

// cardBudgetGiB is what a plan may use of a card: what other programs
// leave of it, less the memory kept free (KeptFreeMiB) and generation
// reservations.
func cardBudgetGiB(g GPUSpec) float64 {
	return float64(max(0, g.VRAMTotalMiB-g.OtherUsedMiB-g.KeptFreeMiB()-g.ReservedMiB)) / 1024
}

// CardBudgetMiB is what the planner lets models use of a card, in MiB:
// cardBudgetGiB in the units the generation backend checks work in.
func CardBudgetMiB(g GPUSpec) int {
	return int(cardBudgetGiB(g) * 1024)
}

// Hardware is the machine a config has to fit. The caller builds it from
// the system monitor; this package does not read hardware itself, so the
// planner can be tested with any machine.
type Hardware struct {
	GPUs         []GPUSpec
	LogicalCores int
	// PerfCores is the number of performance cores on a CPU that also
	// has efficiency cores (Apple Silicon), 0 when the CPU has one kind.
	// Work split over both kinds waits for the slow cores, so threads
	// for the CPU's part of a model are one per performance core.
	PerfCores   int
	RAMTotalMiB int // 0 = unknown, and the system-memory check is skipped
	// Build is the llama.cpp build the plan is for. It decides which
	// options a plan may use; the zero value is current llama.cpp.
	Build Target
	// KeepOnGPU says the user wants no part of the model on the CPU
	// (Autoconfigure's "Keep the whole model on the GPU"). The plan then
	// reduces the context instead of keeping expert weights in system
	// memory (--n-cpu-moe) or running layers on the CPU. Experts on the
	// CPU cost a lot with a tensor split, which waits on them in every
	// layer.
	KeepOnGPU bool
}

// OnlyGPUs is hw with every card but those in keep marked LeftOut, so a
// plan uses only the chosen cards. An empty keep leaves hw as it is.
func (hw Hardware) OnlyGPUs(keep []int) Hardware {
	if len(keep) == 0 {
		return hw
	}
	out := hw
	out.GPUs = slices.Clone(hw.GPUs)
	for i := range out.GPUs {
		out.GPUs[i].LeftOut = !slices.Contains(keep, i)
	}
	return out
}

// leftOutGPUs returns the cards OnlyGPUs left out of a plan that would
// otherwise use them, in index order.
func leftOutGPUs(gpus []GPUSpec) []int {
	all := spanAllOption(gpus, false)
	if all == nil {
		return nil
	}
	var out []int
	for _, i := range all.GPUs {
		if gpus[i].LeftOut {
			out = append(out, i)
		}
	}
	return out
}

// gpusAre is "GPU 1 is" or "GPUs 1,2 are", to start a sentence about
// the cards gpus.
func gpusAre(gpus []int) string {
	if len(gpus) > 1 {
		return "GPUs " + joinInts(gpus) + " are"
	}
	return "GPU " + joinInts(gpus) + " is"
}

// FitResult is what PlanFit proposes.
type FitResult struct {
	// Config is the base config with the fit settings applied.
	Config ModelConfig
	// Notes explain each setting the planner changed, in plain language,
	// with Origin "hardware fit".
	Notes []ProfileNote
	// EstimateGiB is the GPU memory the proposed config is estimated to
	// use; BudgetGiB is what the planner allowed, after the GPU memory margin.
	EstimateGiB float64
	BudgetGiB   float64
	// CPURAMGiB is what the config keeps in system memory: weights, and
	// the KV cache of layers left on the CPU.
	CPURAMGiB float64
	// Fits is false only when nothing the planner can change makes the
	// model fit; Config is then the most reduced attempt.
	Fits bool
}

// ThreadsFor is the default CPU thread count for a machine with cores
// logical cores: half of them, which is the physical core count on a
// machine with two threads per core. llama.cpp gains little from the
// second thread of a core and loses to contention with it.
func ThreadsFor(cores int) int {
	return max(1, cores/2)
}

// threadsOn is the default CPU thread count for hw: one per performance
// core when the CPU names them, ThreadsFor otherwise.
func threadsOn(hw Hardware) int {
	if hw.PerfCores > 0 {
		return hw.PerfCores
	}
	return ThreadsFor(hw.LogicalCores)
}

// RouterMemoryMarginMiB is the margin the router keeps free on each GPU
// when it manages memory (--models-memory-margin): the largest of the
// GPUs' margins (KeptFreeMiB), since the router takes one number for all
// of them. At least 1 MiB, also when every margin is 0: 0 turns the
// router's memory accounting off. 0 without GPUs.
func RouterMemoryMarginMiB(gpus []GPUSpec) int {
	if len(gpus) == 0 {
		return 0
	}
	largest := 1
	for _, g := range gpus {
		largest = max(largest, g.KeptFreeMiB())
	}
	return largest
}

// ramMarginGiB is the system memory left free for the operating system
// and other programs: at least 4 GiB, or 10%.
func ramMarginGiB(totalGiB float64) float64 {
	return math.Max(4, totalGiB*0.10)
}

// PlanFit proposes the settings that make model m fit this machine at the
// context the user asked for: context size, KV cache type, expert offload
// for mixture-of-experts models, GPU layers for dense ones, GPU placement,
// and threads when part of the model runs on the CPU. Everything else in
// base is kept. The order of preference, first that fits wins:
//
//  1. at the requested context, then half of it and so on down to 4096:
//     a. everything on the GPU with a full-precision (f16) KV cache
//     b. an 8-bit (q8_0) KV cache
//     c. MoE only: the fewest expert layers in system memory that fits
//  2. dense only, when nothing above fits: the most GPU layers that fit,
//     at the requested context first
//
// With hw.KeepOnGPU, steps 1c and 2 are skipped: the context is reduced
// instead, and a model that does not fit at 4096 does not fit.
//
// With auto-evict on (GPUSpec.EvictableMiB), the plan beside the
// generation reservations is kept when it is as good as one on the whole
// cards; when the reservations cost the model context or put part of it
// in system memory, the whole-card plan is taken instead, and loading the
// model stops the backends in its way.
func PlanFit(m *Model, base ModelConfig, hw Hardware, class ContextClass) FitResult {
	shared := planFitLoop(m, base, hw, class)
	whole, ok := WholeCards(hw)
	if !ok {
		return shared
	}
	w := planFitLoop(m, base, whole, class)
	if !wholeCardsBetter(shared, w) {
		return shared
	}
	w.Notes = append(w.Notes, ProfileNote{Origin: "hardware fit", Reason: fmt.Sprintf(
		"Beside the memory reserved for image and music backends (%s), this model would get less context or run partly from system memory, so these settings use the whole GPUs. Auto-evict is on: loading the model stops those backends, and each starts again for its next job.",
		reservationText(hw, true))})
	return w
}

// wholeCardsBetter reports whether the plan on the whole cards beats the
// one beside the reservations: it fits where the other does not, keeps
// less of the model in system memory, or, with as much there, keeps more
// context. System memory counts first, as in PlanFit itself: a shared
// plan that keeps the longest context only by running layers on the CPU
// loses to a whole-card plan with everything on the GPUs. A better KV
// cache precision alone is not worth stopping the backends for.
func wholeCardsBetter(shared, whole FitResult) bool {
	if !whole.Fits {
		return false
	}
	if !shared.Fits {
		return true
	}
	if math.Abs(whole.CPURAMGiB-shared.CPURAMGiB) > 0.05 {
		return whole.CPURAMGiB < shared.CPURAMGiB
	}
	return whole.Config.ContextSize > shared.Config.ContextSize
}

// WholeCards is hw with the reservations a loading model may take back
// (EvictableMiB) given to the model: the cards as a model that does not
// fit beside the backends gets them. ok is false when nothing is
// evictable.
func WholeCards(hw Hardware) (Hardware, bool) {
	out := hw
	out.GPUs = slices.Clone(hw.GPUs)
	ok := false
	for i := range out.GPUs {
		if e := min(out.GPUs[i].EvictableMiB, out.GPUs[i].ReservedMiB); e > 0 {
			out.GPUs[i].ReservedMiB -= e
			ok = true
		}
		out.GPUs[i].EvictableMiB = 0
	}
	return out, ok
}

// EvictableGiB is what a loading model may take back from the image and
// music backends on the cards a plan spreads it over: nothing with
// auto-evict off (GPUSpec.EvictableMiB is then unset).
func EvictableGiB(hw Hardware) float64 {
	var n int
	for _, g := range PlanCards(hw) {
		n += min(g.EvictableMiB, g.ReservedMiB)
	}
	return float64(n) / 1024
}

// planFitLoop is planFit with the loop-core layout (LoopLayoutApplies)
// when base asks for it: that plan if it fits at some context, and
// otherwise the plain split, with a note saying why.
func planFitLoop(m *Model, base ModelConfig, hw Hardware, class ContextClass) FitResult {
	r := planFit(m, base, hw, class)
	if !base.LoopCoreOneGPU || !m.IsLooped() {
		return r
	}
	if r.Fits {
		if note := loopLayoutNote(m, &r.Config, GPUMiB(hw)); note != "" {
			r.Notes = append(r.Notes, ProfileNote{Field: "loop_core_one_gpu", Origin: "hardware fit", Reason: note})
		}
		return r
	}
	off := base
	off.LoopCoreOneGPU = false
	plain := planFit(m, off, hw, class)
	if plain.Fits {
		plain.Notes = append(plain.Notes, ProfileNote{Field: "loop_core_one_gpu", Origin: "hardware fit",
			Reason: "The loop core does not fit on one GPU at any context, so the layers are split over the GPUs the usual way. This is slower: each token moves between the GPUs many times."})
	}
	return plain
}

// loopLayoutNote explains the loop-core layout cfg runs with, or "" when
// it does not apply.
func loopLayoutNote(m *Model, cfg *ModelConfig, gpuMiB []int) string {
	out, lay := loopLayoutConfig(cfg, m, gpuMiB)
	if out == nil {
		return ""
	}
	// The loop card has the most positions: every cache slot.
	loop := activeGPUs(out, len(gpuMiB))[slices.Index(lay.shares, slices.Max(lay.shares))]
	return fmt.Sprintf("Keeps the loop core (blocks %d-%d) and the cache of all its passes on GPU %d (split %s); the other blocks run on the other GPUs. Each token then stays on one GPU for most of its work, which is much faster than the usual split. GPU %d holds the most, so less context fits.",
		m.LoopStart, m.LoopEnd-1, loop, out.TensorSplit, loop)
}

// planFit is PlanFit on hw as given.
func planFit(m *Model, base ModelConfig, hw Hardware, class ContextClass) FitResult {
	cfg := cloneConfig(base)

	// Placement: the same "all (discrete) GPUs" choice the config form
	// offers by default, so an integrated GPU is left out when a real one
	// exists, less the cards with no room left (see planPlacement).
	opt, _ := planPlacement(hw.GPUs)
	if opt != nil {
		cfg.GPUAssign = opt.Value
		cfg.TensorSplit, cfg.SplitMode, cfg.MainGPU = ResolveGPUAssign(opt.Value, len(hw.GPUs))
	}
	budget, ramBudget := FitBudgets(hw)
	shared := SharedMemory(hw)
	nCards := max(1, len(PlanCards(hw)))
	if opt != nil {
		budget, nCards = 0, max(1, len(opt.GPUs))
		for _, i := range opt.GPUs {
			budget += cardBudgetGiB(hw.GPUs[i])
		}
	}
	gpuMiB := GPUMiB(hw)

	requested := ContextClassTokens[class]
	trained := m.ContextLength
	if trained <= 0 {
		trained = unknownContextFallback
	}
	if class == ContextMax || requested == 0 {
		requested = trained
	}
	ctx := min(requested, trained)

	// Settings the planner owns start from known values: a plan does not
	// depend on what a previous hand edit left behind.
	cfg.BatchSize, cfg.UBatchSize = 0, 0
	cfg.FlashAttention = true
	// The MoE cache spends whatever GPU memory is left over, which is
	// exactly what the plan is deciding. Autotune measures it afterwards.
	cfg.MoECacheMiB = 0
	// The drafter's micro-batch is memory too: the plan sets one only
	// where it is what makes a setting fit.
	cfg.DraftUBatchSize = 0
	smallDraftUBatch := IsDraftMode(cfg.SpecType) && hw.Build.DraftUBatchOption()
	if cfg.Parallel > 1 {
		cfg.Parallel = 0
		cfg.SharedContext, cfg.ContextPerSlot = false, 0
	}

	fits := func(c *ModelConfig) (VRAMBreakdown, bool) {
		return fitsOn(m, c, nCards, budget, ramBudget, shared, gpuMiB)
	}

	var last ModelConfig
	var lastB VRAMBreakdown
	// Before giving up anything the model itself uses — context, cache
	// precision, layers on the GPU — the plan tries the drafter's own
	// settings: a small micro-batch of its own (it drafts a few tokens a
	// step, so only reading a prompt through it gets slower, and
	// slightly), then fewer tokens per draft. On a hybrid model each
	// drafted token keeps its own copy of the recurrent state, so
	// llama.cpp's default of 16 can cost more than the context does.
	draftUBatches := []int{0}
	if smallDraftUBatch {
		draftUBatches = append(draftUBatches, planDraftUBatch)
	}
	draftCounts := []int{cfg.DraftMax}
	if IsDraftMode(cfg.SpecType) {
		for _, n := range planDraftCounts {
			if n < effectiveDraftMax(&cfg) {
				draftCounts = append(draftCounts, n)
			}
		}
	}
	// A model with relative-position attention spends most of its working
	// memory on context x micro-batch (relAttnBytesPerHead): Inkling 2
	// Mini at 64K needs 6.4 GiB a card at llama.cpp's 512 and half that
	// at 256. A smaller micro-batch costs some prompt speed; moving
	// experts to system memory costs generation speed, and in its loop
	// core saves nothing (loopCPUExpertBytes). So the plan tries the
	// smaller one first.
	ub := 0
	ubatches := []int{0}
	if m.RelAttnHeads > 0 {
		ubatches = append(ubatches, planSmallUBatch)
	}
	try := func(ctx int, kv string, gpuLayers, cpuMoE int) bool {
		c := cfg
		c.ContextSize, c.KVCacheQuant, c.GPULayers, c.CPUMoE = ctx, kv, gpuLayers, cpuMoE
		if ub > 0 {
			c.BatchSize, c.UBatchSize = DefaultBatchSize, ub
		}
		for _, n := range draftCounts {
			for _, ub := range draftUBatches {
				c.DraftMax, c.DraftUBatchSize = n, ub
				b, ok := fits(&c)
				last, lastB = c, b
				if ok {
					return true
				}
			}
		}
		return false
	}
	done := func(ok bool) FitResult {
		return finishFit(m, base, last, lastB, budget, requested, hw, ok)
	}
	var contexts []int
	for c := ctx; c >= minFitContext; c /= 2 {
		contexts = append(contexts, c)
	}
	if len(contexts) == 0 {
		contexts = []int{ctx}
	}
	// grow takes the plan that fitted at contexts[i] up into the room left
	// below the step before it, in eighths (FitContexts), keeping every
	// other setting. The halving steps choose what the plan gives up (an
	// 8-bit cache, experts in system memory); growing in eighths before
	// that choice would trade a lot of speed for a little context.
	grow := func(i int) bool {
		if i == 0 {
			return true
		}
		fitted := last
		for _, c := range FitContexts(contexts[i-1])[1:] {
			if c <= fitted.ContextSize {
				break
			}
			// An 8-bit cache costs less than context, as at the halving
			// steps: a plan that fitted at full precision may grow
			// further with it. The drafter's small micro-batch only
			// where the plan needs it.
			kvs := []string{fitted.KVCacheQuant}
			if fitted.KVCacheQuant == "" {
				kvs = append(kvs, "q8_0")
			}
			dubs := []int{fitted.DraftUBatchSize}
			if fitted.DraftUBatchSize > 0 {
				dubs = []int{0, fitted.DraftUBatchSize}
			}
			for _, kv := range kvs {
				for _, dub := range dubs {
					cand := fitted
					cand.ContextSize, cand.KVCacheQuant, cand.DraftUBatchSize = c, kv, dub
					if b, ok := fits(&cand); ok {
						last, lastB = cand, b
						return true
					}
				}
			}
		}
		return true
	}

	// Every layer on the GPU, at the largest context that allows it.
	// Expert offload belongs here: each token reads only a few experts,
	// so keeping some in system memory costs far less speed than halving
	// the context costs usefulness.
	for i, c := range contexts {
		ub = 0
		for _, ub = range ubatches {
			if try(c, "", 999, 0) || try(c, "q8_0", 999, 0) {
				return done(grow(i))
			}
		}
		// Experts in system memory end the loop-core layout, which is
		// faster than anything they gain, and in the loop core they
		// save nothing (loopCPUExpertBytes). PlanFit tries the plain
		// split when the layout fits at no context.
		if !hw.KeepOnGPU && m.ExpertCount > 0 && m.ExpertLayers > 0 && !LoopLayoutApplies(m, &cfg, len(hw.GPUs)) {
			// The smallest number that fits: each layer moved costs speed.
			for n := m.ExpertLayerFirst + 1; n <= m.ExpertLayerFirst+m.ExpertLayers; n++ {
				if try(c, "q8_0", 999, n) {
					return done(grow(i))
				}
			}
		}
	}

	// A dense model that does not fit at any context: run part of it on
	// the CPU, which is slow, so only as a last resort — at the requested
	// context, since reducing it no longer avoids the slowdown. The
	// largest number of layers that fits. Zero is left out: the estimate
	// reads it as "not set" (see CPUWeightBytes). Not with KeepOnGPU.
	if !hw.KeepOnGPU && m.ExpertCount == 0 && m.NLayers > 1 {
		for i, c := range contexts {
			for n := m.NLayers - 1; n >= 1; n-- {
				if try(c, "q8_0", n, 0) {
					return done(grow(i))
				}
			}
		}
	}
	return done(false)
}

// spanAllOption returns the placement option that spans every discrete
// GPU (or the only GPU on an APU-only machine), or nil without GPUs.
// With chosen set, the cards OnlyGPUs left out are not in it, and it is
// nil when no card is left.
func spanAllOption(gpus []GPUSpec, chosen bool) *GPUOption {
	igpu := make([]bool, len(gpus))
	for i, g := range gpus {
		igpu[i] = g.IsIGPU
	}
	for _, o := range GPUAssignOptions(len(gpus), igpu) {
		if !o.IsSpanAll {
			continue
		}
		if !chosen {
			return &o
		}
		keep := slices.DeleteFunc(slices.Clone(o.GPUs), func(i int) bool { return gpus[i].LeftOut })
		switch len(keep) {
		case 0:
			return nil
		case len(o.GPUs):
			return &o
		}
		return optionFor(gpus, keep)
	}
	return nil
}

// optionFor is the placement on exactly the cards keep: the config
// form's own option when it has one for these cards, so the form shows
// the choice by name; otherwise the explicit set, which ResolveGPUAssign
// reads the same way.
func optionFor(gpus []GPUSpec, keep []int) *GPUOption {
	igpu := make([]bool, len(gpus))
	for i, g := range gpus {
		igpu[i] = g.IsIGPU
	}
	for _, o := range GPUAssignOptions(len(gpus), igpu) {
		if !o.IsTensor && !o.IsSpanAll && slices.Equal(o.GPUs, keep) {
			return &o
		}
	}
	return &GPUOption{Value: joinInts(keep), GPUs: keep}
}

// minCardRoomGiB is the least room a card must have left, after other
// programs, generation reservations and the GPU memory margin, for a plan to
// put part of a model on it. Each card a model spans also holds a compute
// buffer of its own, so a card with less than this could take at most a
// few layers, and in practice refuses the load.
const minCardRoomGiB = 1.0

// planPlacement returns the placement a plan uses: every discrete GPU,
// as spanAllOption gives, less the cards with less than minCardRoomGiB
// left, which it also returns. A card that generation backends have
// reserved nearly all of would otherwise be given a share of the model
// and refuse every load. When no card, or every card, has the room, the
// span over all of them is kept: leaving cards out then changes nothing.
func planPlacement(gpus []GPUSpec) (opt *GPUOption, leftOut []int) {
	span := spanAllOption(gpus, true)
	if span == nil {
		return nil, nil
	}
	var keep []int
	for _, i := range span.GPUs {
		if cardBudgetGiB(gpus[i]) >= minCardRoomGiB {
			keep = append(keep, i)
		} else {
			leftOut = append(leftOut, i)
		}
	}
	if len(keep) == 0 || len(leftOut) == 0 {
		return span, nil
	}
	return optionFor(gpus, keep), leftOut
}

// planDraftCounts are the draft sizes (--spec-draft-n-max) PlanFit tries,
// largest first, when the drafter's tokens are what keeps a setting from
// fitting. 6 is what autotune has found fastest on the models measured
// here; 3 still drafts.
var planDraftCounts = []int{6, 3}

// effectiveDraftMax is the most tokens c drafts a step: its own setting,
// or llama.cpp's default when it has none.
func effectiveDraftMax(c *ModelConfig) int {
	if c.DraftMax > 0 {
		return c.DraftMax
	}
	return specDraftTokens
}

// planSmallUBatch is the micro-batch PlanFit tries for a model with
// relative-position attention before it gives up anything else: the
// smallest one Autotune measures.
const planSmallUBatch = 256

// planDraftUBatch is the drafter micro-batch PlanFit sets when it needs
// the memory. A drafter is fed the tokens it drafts, a handful per step,
// but also every prompt, which it reads in chunks of this size: 128 keeps
// a quarter of the default 512's compute buffer without making a long
// prompt a thousand small steps.
const planDraftUBatch = 128

// fitsOn reports whether c fits the budgets PlanFit plans against. With
// shared set the GPU's memory is the system memory, so the GPU part
// counts against ramBudget too.
func fitsOn(m *Model, c *ModelConfig, nCards int, budget, ramBudget float64, shared bool, gpuMiB []int) (VRAMBreakdown, bool) {
	b := VRAMBreakdownForConfigOn(m, c, nCards)
	if budget <= 0 || b.Total() > budget {
		return b, false
	}
	ram := b.CPURAM
	if shared {
		ram += b.Total()
	}
	if ramBudget > 0 && ram > ramBudget {
		return b, false
	}
	// With experts in system memory the layers differ in size, so the
	// pooled total can fit while one card cannot. Each card is checked
	// under the split the preset will write.
	if loads, budgets, ok := PlanCardLoads(m, c, gpuMiB); ok {
		for i := range loads {
			if loads[i] > budgets[i] {
				return b, false
			}
		}
	}
	return b, true
}

// moeCacheStepMiB is the granularity MaxMoECacheMiB works in.
const moeCacheStepMiB = 256

// MaxMoECacheMiB is the largest MoE cache, in MiB, that fits beside cfg on
// this machine by the same rules PlanFit plans with, or 0 when none does:
// cfg keeps no experts in system memory, there is no room, or the room
// left would not hold the experts of a single token, which llama.cpp
// refuses to load. It is never more than the experts there are to cache.
//
// The budget is the whole machine's, as PlanFit's is; a profile placed
// on fewer cards than that is not narrowed to them. A profile that fits
// only on the whole cards (WholeCards: auto-evict on) is sized there, as
// PlanFit planned it: loading it stops the backends in its way, so their
// room is the cache's too. Beside the reservations nothing fitted, and
// on compute2 Autotune's expert-cache stage was skipped for every model
// with experts in system memory.
func MaxMoECacheMiB(m *Model, cfg ModelConfig, hw Hardware) int {
	mib, fits := maxMoECacheOn(m, cfg, hw)
	if !fits {
		if whole, ok := WholeCards(hw); ok {
			mib, _ = maxMoECacheOn(m, cfg, whole)
		}
	}
	return mib
}

// maxMoECacheOn is MaxMoECacheMiB on hw as given; fits is false when the
// profile itself does not fit there.
func maxMoECacheOn(m *Model, cfg ModelConfig, hw Hardware) (mib int, fits bool) {
	experts := cpuExpertBytes(m, &cfg)
	if experts == 0 {
		return 0, true
	}
	budget, ramBudget := FitBudgets(hw)
	shared := SharedMemory(hw)
	nCards := max(1, len(PlanCards(hw)))
	gpuMiB := GPUMiB(hw)
	ok := func(steps int) bool {
		c := cfg
		c.MoECacheMiB = steps * moeCacheStepMiB
		_, fits := fitsOn(m, &c, nCards, budget, ramBudget, shared, gpuMiB)
		return fits
	}
	hi := int((experts>>20)/moeCacheStepMiB) + 1 // enough to cache every expert
	if !ok(0) {
		return 0, false // the profile itself does not fit by the estimate
	}
	lo := 0
	for lo < hi { // largest steps in [0, hi] that fits
		mid := (lo + hi + 1) / 2
		if ok(mid) {
			lo = mid
		} else {
			hi = mid - 1
		}
	}
	mib = lo * moeCacheStepMiB
	if int64(mib)<<20 < moeCacheMinBytes(m) {
		return 0, true
	}
	return mib, true
}

// moeCacheMinBytes is about the smallest cache llama.cpp accepts: room
// for the experts one token uses in a layer, with some to spare, since
// below that it caches nothing and refuses to load.
func moeCacheMinBytes(m *Model) int64 {
	if m.ExpertLayers <= 0 || m.ExpertCount <= 0 {
		return 0
	}
	perExpert := m.ExpertBytes / int64(m.ExpertLayers) / int64(m.ExpertCount)
	return perExpert * int64(max(1, m.ExpertUsedCount)) * 4
}

// finishFit sets threads for CPU offload and writes one note per setting
// the plan changed from base.
func finishFit(m *Model, base, cfg ModelConfig, b VRAMBreakdown, budget float64, requested int, hw Hardware, fits bool) FitResult {
	onCPU := cfg.CPUMoE > 0 || (cfg.GPULayers > 0 && cfg.GPULayers < m.NLayers)
	if onCPU && (hw.LogicalCores > 0 || hw.PerfCores > 0) {
		cfg.Threads = threadsOn(hw)
	}
	// On unified memory (Apple Silicon) nothing moves to other memory:
	// the parts the GPU has no room for stay in the same RAM and the CPU
	// runs them.
	shared := SharedMemory(hw)

	var notes []ProfileNote
	note := func(field, reason string) {
		notes = append(notes, ProfileNote{Field: field, Reason: reason, Origin: "hardware fit"})
	}

	if cfg.ContextSize != base.ContextSize {
		if cfg.ContextSize < requested && hw.KeepOnGPU {
			note("context_size", fmt.Sprintf("The requested %s tokens did not fit with the whole model on the GPU, as you chose; reduced to %s tokens, the largest that fits there.",
				GroupDigits(requested), GroupDigits(cfg.ContextSize)))
		} else if cfg.ContextSize < requested {
			note("context_size", fmt.Sprintf("The requested %s tokens did not fit on this machine; reduced to %s tokens, the largest that fits.",
				GroupDigits(requested), GroupDigits(cfg.ContextSize)))
		} else {
			note("context_size", fmt.Sprintf("%s tokens, as requested. Longer conversations and documents need more context, and more GPU memory.",
				GroupDigits(cfg.ContextSize)))
		}
	}
	if cfg.KVCacheQuant != base.KVCacheQuant {
		if cfg.KVCacheQuant == "q8_0" {
			note("kv_cache_quant", "Stores the conversation memory (KV cache) at 8 bits so the requested context fits. The effect on answer quality is very small.")
		} else {
			note("kv_cache_quant", "Stores the conversation memory (KV cache) at full precision, because it fits.")
		}
	}
	if cfg.CPUMoE != base.CPUMoE {
		if cfg.CPUMoE > 0 {
			if shared {
				note("cpu_moe", fmt.Sprintf("The CPU runs the expert weights of the first %d layers, because the GPU's share of the memory is full. Each token uses only a few experts, so this costs less speed than running whole layers on the CPU.", cfg.CPUMoE))
			} else {
				note("cpu_moe", fmt.Sprintf("Keeps the expert weights of the first %d layers in system memory so the model fits. Each token uses only a few experts, so this costs less speed than moving whole layers.", cfg.CPUMoE))
			}
		} else if shared {
			note("cpu_moe", "All expert weights fit in the GPU's share of the memory, so the GPU runs all of them.")
		} else {
			note("cpu_moe", "All expert weights fit on the GPU, so none are kept in system memory.")
		}
	}
	if cfg.DraftUBatchSize != base.DraftUBatchSize {
		if cfg.DraftUBatchSize > 0 {
			note("draft_ubatch_size", fmt.Sprintf("Gives the speculative drafter a micro-batch of %d tokens of its own, instead of the model's, so these settings fit. The drafter only drafts a few tokens per step, so generation is as fast as before; reading a long prompt takes slightly longer.", cfg.DraftUBatchSize))
		} else {
			note("draft_ubatch_size", "The speculative drafter uses the model's micro-batch again: these settings fit without a smaller one.")
		}
	}
	if cfg.DraftMax != base.DraftMax && IsDraftMode(cfg.SpecType) {
		note("draft_max", fmt.Sprintf("Drafts at most %d tokens at a time instead of %d, so these settings fit. On this model each drafted token keeps its own copy of the model's state, which uses GPU memory. Generation speed changes little; autotune can measure the best count.",
			effectiveDraftMax(&cfg), effectiveDraftMax(&base)))
	}
	if cfg.MoECacheMiB != base.MoECacheMiB {
		note("moe_cache_mib", "The MoE cache is left off: it uses GPU memory the plan gives to the model first. Autotune measures whether a cache helps with the memory left over.")
	}
	if cfg.GPULayers != base.GPULayers {
		if cfg.GPULayers > 0 && cfg.GPULayers < m.NLayers {
			note("gpu_layers", fmt.Sprintf("Only %d of the model's %d layers fit on the GPU; the rest run on the CPU, which is slower.", cfg.GPULayers, m.NLayers))
		} else {
			note("gpu_layers", "Every layer runs on the GPU.")
		}
	}
	opt, leftOut := planPlacement(hw.GPUs)
	chosenOut := leftOutGPUs(hw.GPUs)
	if opt != nil && (len(leftOut) > 0 || len(chosenOut) > 0) {
		where := "Puts the model on GPU " + joinInts(opt.GPUs)
		if len(opt.GPUs) > 1 {
			where = "Spreads the model over GPUs " + joinInts(opt.GPUs)
		}
		text := where + "."
		if len(chosenOut) > 0 {
			text += fmt.Sprintf(" %s left out, as chosen in Autoconfigure.", gpusAre(chosenOut))
		}
		if len(leftOut) > 0 {
			text += fmt.Sprintf(" %s left out: after the memory reserved for image and music backends and what other programs use, less than %.0f GiB is free there.",
				gpusAre(leftOut), minCardRoomGiB)
		}
		note("gpu_assign", text)
	} else if cfg.GPUAssign != base.GPUAssign && shared {
		note("gpu_assign", "Puts the model on the Mac's GPU.")
	} else if cfg.GPUAssign != base.GPUAssign {
		note("gpu_assign", "Spreads the model over every dedicated GPU in this machine. An integrated GPU is left out when a dedicated one is present, because it shares system memory and is slower.")
	}
	if cfg.FlashAttention != base.FlashAttention {
		note("flash_attention", "Flash attention uses less memory and is faster on most GPUs.")
	}
	if cfg.UBatchSize == planSmallUBatch && m.RelAttnHeads > 0 {
		note("ubatch_size", fmt.Sprintf("A prompt batch of %d: this model's working memory grows with the prompt batch times the context, and the smaller batch costs less speed than the alternatives. Autotune can measure whether a larger one fits and is faster.", planSmallUBatch))
	} else if cfg.BatchSize != base.BatchSize || cfg.UBatchSize != base.UBatchSize {
		note("ubatch_size", "Batch sizes are left at llama.cpp's defaults. Autotune can measure better values for this machine.")
	}
	if cfg.Parallel != base.Parallel {
		note("parallel", "llama.cpp's default: conversations share the whole context, so one conversation can use all of it.")
	}
	if cfg.Threads != base.Threads {
		per := "physical core"
		if hw.PerfCores > 0 {
			per = "performance core"
		}
		note("threads", fmt.Sprintf("Part of the model runs on the CPU, so it uses %d threads: one per %s.", cfg.Threads, per))
	}
	if other := otherUsedGiB(hw); other >= 0.5 {
		// Offer what the freed memory could buy this plan: less work on
		// the CPU only when part of the model runs there.
		more := "more context"
		switch {
		case onCPU && shared:
			more = "more context or less work on the CPU"
		case onCPU:
			more = "more context or fewer layers in system memory"
		}
		note("", fmt.Sprintf("Other programs are using %.1f GiB of GPU memory right now (the desktop, another AI tool). These settings leave it to them. With that memory free, %s may fit.", other, more))
	}
	if shared && onCPU {
		note("", fmt.Sprintf("macOS lets the GPU use only %.1f GiB of this Mac's memory, so the CPU runs part of the model. Raising that limit (the iogpu.wired_limit_mb setting, see macOS → Memory in the docs) lets the GPU run more of it.", wiredLimitGiB(hw)))
	}
	if reserved := reservedGiB(hw); reserved > 0 {
		note("", fmt.Sprintf("GPU memory is reserved for image and music backends: %s. These settings leave it to them.", reservationText(hw, false)))
	}
	if !fits && hw.KeepOnGPU {
		note("", "This model does not fit on the GPU even at the smallest context. Choose a smaller quantization of it, or run Autoconfigure again without \"Keep the whole model on the GPU\" to put part of it in system memory.")
	} else if !fits {
		note("", "This model is too large for this machine even with the settings above. Choose a smaller quantization of it.")
	}

	return FitResult{
		Config:      cfg,
		Notes:       notes,
		EstimateGiB: b.Total(),
		BudgetGiB:   budget,
		CPURAMGiB:   b.CPURAM,
		Fits:        fits,
	}
}

// fitStepsPerDoubling is how finely the planner tries contexts between
// two powers of two: in eighths, so between 65,536 and 131,072 it tries
// 73,728, 81,920 and so on. Halving alone left a lot unused: Inkling 2
// Mini fits 98,304 tokens on three A4000s with its loop core on one card,
// and halving from 131,072 gave it 65,536.
const fitStepsPerDoubling = 8

// FitContexts are ctx and the contexts below it in eighths, largest
// first: each power of two below ctx and the eighths between them, down
// to the smallest the planner offers (minFitContext). Each is a multiple
// of 512. Just ctx when it is below that smallest. The planner grows a
// plan into these after a halving step has fitted.
func FitContexts(ctx int) []int {
	out := []int{ctx}
	for c := NextFitContext(ctx); c >= minFitContext; c = NextFitContext(c) {
		out = append(out, c)
	}
	return out
}

// NextFitContext is the next context FitContexts tries after ctx: the
// largest eighth step between two powers of two below ctx. 0 below the
// smallest power of two the steps start from.
func NextFitContext(ctx int) int {
	p := minFitContext
	for p*2 < ctx {
		p *= 2
	}
	// p < ctx <= 2p, or ctx <= minFitContext.
	if ctx <= p {
		return 0
	}
	step := p / fitStepsPerDoubling
	next := (ctx - 1) / step * step
	return max(next, p)
}

// GroupDigits writes n with thousands separators: 131072 → "131,072".
// Used wherever a token count or context size is shown.
func GroupDigits(n int) string {
	s := fmt.Sprint(n)
	for i := len(s) - 3; i > 0; i -= 3 {
		s = s[:i] + "," + s[i:]
	}
	return s
}

// Placement is how a fit plan runs a model.
type Placement string

const (
	PlacementGPU     Placement = "gpu"     // every layer on the GPUs
	PlacementExperts Placement = "experts" // some MoE expert weights in system memory
	PlacementPartial Placement = "partial" // a dense model with layers on the CPU
	PlacementNone    Placement = "none"    // too large even with offloading
)

// Placement says how the plan runs m.
func (r FitResult) Placement(m *Model) Placement {
	c := r.Config
	switch {
	case !r.Fits:
		return PlacementNone
	case c.GPULayers > 0 && c.GPULayers < m.NLayers:
		return PlacementPartial
	case c.CPUMoE > 0:
		return PlacementExperts
	}
	return PlacementGPU
}

// PlanCards returns the GPUs of the machine a plan is made for: the
// dedicated ones, or the integrated GPU when it is the only one, less
// the cards OnlyGPUs left out. PlanFit spreads a model over these, less
// any card with no room left on it (planPlacement).
func PlanCards(hw Hardware) []GPUSpec {
	opt := spanAllOption(hw.GPUs, true)
	if opt == nil {
		return nil
	}
	cards := make([]GPUSpec, 0, len(opt.GPUs))
	for _, i := range opt.GPUs {
		cards = append(cards, hw.GPUs[i])
	}
	return cards
}

// FitBudgets returns the GPU memory and system memory PlanFit allows a
// model on this machine, after its safety margins. ramGiB is 0 when the
// system memory is not known.
func FitBudgets(hw Hardware) (vramGiB, ramGiB float64) {
	for _, g := range PlanCards(hw) {
		vramGiB += cardBudgetGiB(g)
	}
	if hw.RAMTotalMiB > 0 {
		total := float64(hw.RAMTotalMiB) / 1024
		ramGiB = total - ramMarginGiB(total)
	}
	return vramGiB, ramGiB
}

// wiredLimitGiB is the memory macOS lets the GPU use on a machine with
// unified memory: the GPU's memory as the monitor reports it.
func wiredLimitGiB(hw Hardware) float64 {
	var n int
	for _, g := range PlanCards(hw) {
		if g.SharesRAM {
			n += g.VRAMTotalMiB
		}
	}
	return float64(n) / 1024
}

// SharedMemory reports whether a card a plan uses keeps its memory in the
// machine's RAM (GPUSpec.SharesRAM). On such a machine the GPU budget is
// part of the RAM budget, not memory beside it.
func SharedMemory(hw Hardware) bool {
	for _, g := range PlanCards(hw) {
		if g.SharesRAM {
			return true
		}
	}
	return false
}

// otherUsedGiB is what other programs hold on the cards a plan uses.
func otherUsedGiB(hw Hardware) float64 {
	var n int
	for _, g := range PlanCards(hw) {
		n += g.OtherUsedMiB
	}
	return float64(n) / 1024
}

// reservationText lists the generation reservations on the cards a plan
// uses, per GPU: "31.4 GiB on GPU 1 and 10.0 GiB on GPU 0". With
// evictableOnly, only the part a loading model may take back.
func reservationText(hw Hardware, evictableOnly bool) string {
	var parts []string
	for _, g := range PlanCards(hw) {
		n := g.ReservedMiB
		if evictableOnly {
			n = min(g.EvictableMiB, g.ReservedMiB)
		}
		if n > 0 {
			parts = append(parts, fmt.Sprintf("%.1f GiB on GPU %d", float64(n)/1024, g.Index))
		}
	}
	switch len(parts) {
	case 0:
		return "none"
	case 1:
		return parts[0]
	}
	return strings.Join(parts[:len(parts)-1], ", ") + " and " + parts[len(parts)-1]
}

// reservedGiB is what generation backends reserve on the cards a plan
// uses.
func reservedGiB(hw Hardware) float64 {
	var n int
	for _, g := range PlanCards(hw) {
		n += g.ReservedMiB
	}
	return float64(n) / 1024
}

// CardRoom is each GPU's room for a model, by index, two ways: Shared
// beside every generation reservation (GPUMiB), and Whole with the
// reservations auto-evict may take back given to the model (nil when it
// may take none). RoomFor picks between them for one model.
type CardRoom struct {
	Shared []int
	Whole  []int
}

// RoomOf is hw's CardRoom.
func RoomOf(hw Hardware) CardRoom {
	r := CardRoom{Shared: GPUMiB(hw)}
	if whole, ok := WholeCards(hw); ok {
		r.Whole = GPUMiB(whole)
	}
	return r
}

// For is the room m under cfg is split over and counted against: Shared
// when every card it uses holds its share there, otherwise Whole, where
// loading it stops the backends in its way. This is the rule PlanFit
// plans by, applied to the config as saved, so the split a launch writes
// and the memory the load checks count agree with the plan.
func (r CardRoom) For(m *Model, cfg *ModelConfig) []int {
	if len(r.Whole) != len(r.Shared) || m == nil || cfg == nil {
		return r.Shared
	}
	for g, mib := range CardLoadsMiB(m, cfg, r.Shared) {
		if g < len(r.Shared) && mib > r.Shared[g] {
			return r.Whole
		}
	}
	return r.Shared
}

// LargestCardMiB is the size of the largest discrete GPU, in MiB: the
// card size the estimate is given (SetVRAMCardMiB). 0 with none.
func LargestCardMiB(gpus []GPUSpec) int {
	n := 0
	for _, g := range gpus {
		if !g.IsIGPU {
			n = max(n, g.VRAMTotalMiB)
		}
	}
	return n
}

// GPUMiB is what each GPU lets a model use, by position: CardBudgetMiB,
// its total less what other programs hold, the GPU memory margin and
// generation reservations. MoESplitConfig, PlanCardLoads and CardLoadsMiB
// take it, so the split a launch writes, the planner's check of each card
// and the reservation check on loads all work from the same figure.
func GPUMiB(hw Hardware) []int {
	out := make([]int, len(hw.GPUs))
	for i, g := range hw.GPUs {
		out[i] = CardBudgetMiB(g)
	}
	return out
}
