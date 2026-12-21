package autotune

import (
	"fmt"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/tmac1973/llama-toolchest/internal/benchmark"
	"github.com/tmac1973/llama-toolchest/internal/models"
)

// PlanInput is what the planner needs to decide a stage's cells.
type PlanInput struct {
	Model *models.Model
	// Base is the starting profile's config: what every cell is measured
	// against, and what the values below are layered on.
	Base models.ModelConfig
	// Cards is how many GPUs the profile spreads the model over, and
	// Cores the machine's logical cores. Both decide whether a setting is
	// worth measuring at all.
	Cards int
	Cores int
	// PerfCores is the number of performance cores on a CPU that also
	// has efficiency cores (Apple Silicon), 0 when it has one kind.
	PerfCores int
	// DraftCandidates lists the installed files usable by a draft
	// method, as the registry reports them.
	DraftCandidates func(mode string) []models.DraftCandidate
	// Finalists are the candidates earlier stages carried forward, by
	// stage key.
	Finalists map[string][]Candidate
	// MoECacheMiB is the largest MoE cache that fits beside the starting
	// profile on this machine (models.MaxMoECacheMiB), or 0 when none can
	// be used: no experts in system memory, no room, or a build without
	// the option. The expert-cache stage measures sizes up to it.
	MoECacheMiB int
	// MoECacheCPUShare is whether the active build takes
	// --moe-cache-cpu-share. The expert-cache stage then measures its
	// smallest cache with a share of moeCacheCPUShare.
	MoECacheCPUShare bool
	// Quick is a run at DepthQuick.
	Quick bool
	// NoTensorSplit is the model's architecture when the active build
	// refuses to load it with a tensor split, and "" otherwise (also when
	// that is not known). The placement stage then measures no tensor
	// split: every such setting would fail to load.
	NoTensorSplit string
}

// carry is how many finalists a stage of this run builds on.
func (in PlanInput) carry() int {
	if in.Quick {
		return quickCarryLimit
	}
	return carryLimit
}

const (
	// maxCells bounds a single stage, so a machine with many drafts or
	// cores cannot turn one stage into an afternoon.
	maxCells = 40
	// carryLimit is how many finalists a stage builds on; quickCarryLimit
	// is the same for a quick run.
	carryLimit      = 3
	quickCarryLimit = 2
	// placementCarry is how many batch finalists the placement stage
	// measures on.
	placementCarry = 2
	// specParamsPerFinalist bounds the draft-settings stage.
	specParamsPerFinalist = 12
	// confirmCells is the size of the confirming stage: the finalists
	// against the starting profile.
	confirmCells = 7
)

// PlanStage returns the cells a stage measures: each one a set of sweep
// values layered on the starting profile. The first cell of the first
// stage is the profile itself, unchanged — the baseline every later
// comparison is against.
//
// skipped explains, in plain language, what could not be measured on this
// machine.
func PlanStage(key string, in PlanInput) (cells []map[string]string, axes []benchmark.SweepAxis, skipped []string) {
	switch key {
	case StageBatch:
		cells = planBatch(in)
	case StagePlacement:
		cells = planPlacement(in)
	case StageMoECache:
		cells = planMoECache(in)
	case StageSpec:
		cells, skipped = planSpec(in)
	case StageSpecParams:
		cells = planSpecParams(in)
	case StageConfirm:
		cells = planConfirm(in)
	}
	cells = dedupeCells(cells)
	if len(cells) > maxCells {
		cells = cells[:maxCells]
	}
	return cells, axesFor(cells), skipped
}

// planBatch measures how the prompt is fed to the model: the batch sizes
// and, where llama.cpp would load without it, flash attention off. Where
// the model is placed — the split over several GPUs, the CPU threads — is
// the next stage's, measured on this one's finalists: the two barely
// interact, and crossing them multiplied a five-setting stage into thirty.
func planBatch(in PlanInput) []map[string]string {
	ctx := in.Base.ContextSize
	if ctx == 0 && in.Model != nil {
		ctx = in.Model.ContextLength
	}
	type batchPair struct{ batch, ubatch int }
	pairs := []batchPair{{2048, 256}, {2048, 512}, {2048, 1024}, {2048, 2048}, {4096, 4096}}
	if in.Quick {
		// The middle of the range, where the winner almost always is.
		pairs = []batchPair{{2048, 512}, {2048, 1024}, {2048, 2048}}
	}

	var base []map[string]string
	for _, p := range pairs {
		if ctx > 0 && p.ubatch > ctx {
			// A micro-batch larger than the context is never used whole.
			continue
		}
		base = append(base, map[string]string{
			"batch_size":  strconv.Itoa(p.batch),
			"ubatch_size": strconv.Itoa(p.ubatch),
		})
	}

	// Flash attention off is only worth measuring where llama.cpp would
	// load it: it refuses a tensor split or a quantized KV cache without.
	//
	// It is measured at one prompt batch only, not across the whole
	// grid. Without flash attention the attention workspace grows with
	// the prompt batch multiplied by the context size, so at a long
	// context every prompt batch above the smallest runs out of memory
	// and fails to load — half the stage spent on cells that cannot run.
	// The smallest prompt batch is the one with a chance of loading, and
	// measuring it there answers the only question worth asking: is this
	// machine faster without flash attention at all? A quick run does not
	// ask: on the GPUs llama.cpp supports, the answer is nearly always no.
	cells := crossBool(base, "flash_attention", []bool{true})
	if !in.Quick && allowsFlashOff(in.Base) && len(base) > 0 {
		cells = append(cells, withValue(base[0], "flash_attention", "false"))
	}
	// The starting profile itself, first: every later stage compares
	// against it.
	return append([]map[string]string{{}}, cells...)
}

// planPlacement measures where the model runs, on the batch stage's
// finalists: by layer or by tensor over several GPUs, and how many CPU
// threads work on what runs on the CPU. Nothing here applies to a model
// on one GPU with nothing on the CPU, and the stage is then skipped.
func planPlacement(in PlanInput) []map[string]string {
	splits := []string{""}
	if in.Cards > 1 && in.NoTensorSplit == "" {
		splits = []string{"layer", "tensor"}
	}
	threads := []string{""}
	if onCPU(in) && in.Cores >= 4 {
		threads = threadOptions(in.Cores, in.PerfCores)
	}
	if len(splits) == 1 && len(threads) == 1 {
		return nil
	}
	// The two best batch settings, in either depth: placement refines the
	// batch stage's result rather than reopening it, and every finalist
	// carried costs a split-by-threads grid of its own.
	carried := carryForward(in, StageBatch)
	if len(carried) > placementCarry {
		carried = carried[:placementCarry]
	}
	var cells []map[string]string
	for _, carried := range carried {
		// llama.cpp refuses a tensor split without flash attention, so
		// that pair would load nothing and only fill the "could not be
		// measured" list.
		flashOff := carried["flash_attention"] == "false" || (carried["flash_attention"] == "" && !in.Base.FlashAttention)
		for _, sp := range splits {
			if sp == "tensor" && flashOff {
				continue
			}
			for _, th := range threads {
				c := copyValues(carried)
				if sp != "" {
					c["split_mode"] = sp
				}
				if th != "" {
					c["threads"] = th
				}
				cells = append(cells, c)
			}
		}
	}
	return cells
}

// allowsFlashOff reports whether the profile would load at all with
// flash attention turned off. llama.cpp refuses it alongside a tensor
// split or a quantized KV cache.
func allowsFlashOff(base models.ModelConfig) bool {
	off := base
	off.FlashAttention = false
	return off.ValidateFlashAttention() == nil
}

// onCPU reports whether part of the model runs on the CPU, which is the
// only case where the thread count changes anything worth measuring.
func onCPU(in PlanInput) bool {
	if in.Base.CPUMoE > 0 {
		return true
	}
	return in.Model != nil && in.Model.NLayers > 0 && in.Base.GPULayers > 0 && in.Base.GPULayers < in.Model.NLayers
}

// threadOptions offers a quarter, a half and three quarters of the
// machine's logical cores, deduplicated and at least one.
//
// On a CPU with performance and efficiency cores (perf > 0) work split
// over both kinds waits for the slow cores, so the counts measured are
// half the performance cores, all of them, and every core.
func threadOptions(cores, perf int) []string {
	seen := map[int]bool{}
	var out []string
	counts := []int{cores / 4, cores / 2, cores * 3 / 4}
	if perf > 0 {
		counts = []int{perf / 2, perf, cores}
	}
	for _, n := range counts {
		if n < 1 {
			n = 1
		}
		if seen[n] {
			continue
		}
		seen[n] = true
		out = append(out, strconv.Itoa(n))
	}
	return out
}

// planMoECache measures the GPU cache for experts kept in system memory,
// on each batch finalist: off, and a quarter, half and all of the room
// left beside the profile. A larger cache misses less but takes memory
// from nothing else here — the profile was planned without one — so the
// question is only whether the copying it does pays for itself on this
// machine, and at which size.
//
// With a build that takes --moe-cache-cpu-share, the smallest size is
// measured with the CPU computing most misses instead of copying them:
// upstream measured that doubling generation with a small cache, where
// copying is what limits it, and gaining little with a large one. A small
// cache without the share rarely beats a larger one, so the cell is
// swapped rather than added and the run takes no longer. With only one
// size there is nothing to swap: it stays a plain cache.
func planMoECache(in PlanInput) []map[string]string {
	sizes := moeCacheSizesFor(in)
	if len(sizes) == 0 {
		return nil
	}
	share := in.MoECacheCPUShare && len(sizes) > 1
	var cells []map[string]string
	for _, carried := range carryForward(in, placementFinalists(in)) {
		cells = append(cells, withValue(carried, "moe_cache_mib", "0"))
		for i, s := range sizes {
			cell := withValue(carried, "moe_cache_mib", strconv.Itoa(s))
			switch {
			case share && i == 0:
				cell["moe_cache_cpu_share"] = moeCacheCPUShare
			case share && in.Base.MoECacheCPUShare > 0:
				// The other sizes are measured without a share, even
				// when the starting profile has one.
				cell["moe_cache_cpu_share"] = "0"
			}
			cells = append(cells, cell)
		}
	}
	return cells
}

// moeCacheCPUShare is the share of cache misses the expert-cache stage
// has the CPU compute on its smallest cache.
const moeCacheCPUShare = "0.9"

// moeCacheSizes is the cache sizes worth measuring when up to room MiB
// fits (room): a quarter, a half and all of it, on 256 MiB steps, without
// repeats.
func moeCacheSizes(room int) []int {
	var out []int
	for _, frac := range []int{4, 2, 1} {
		s := room / frac / 256 * 256
		if s <= 0 || (len(out) > 0 && out[len(out)-1] == s) {
			continue
		}
		out = append(out, s)
	}
	return out
}

// moeCacheSizesFor is the cache sizes this run measures: a quick run
// leaves out the smallest.
func moeCacheSizesFor(in PlanInput) []int {
	sizes := moeCacheSizes(in.MoECacheMiB)
	if in.Quick && len(sizes) > 2 {
		sizes = sizes[len(sizes)-2:]
	}
	return sizes
}

// placementFinalists are the finalists the expert-cache stage builds on:
// the placement stage's, or the batch stage's when placement had nothing
// to measure or has not run — a run started before it existed.
func placementFinalists(in PlanInput) string {
	if len(in.Finalists[StagePlacement]) > 0 {
		return StagePlacement
	}
	return StageBatch
}

// batchFinalists are the finalists of the stages that tune how the model
// runs, before speculative decoding: the latest of batch, placement and
// expert cache that has any.
func batchFinalists(in PlanInput) string {
	if len(in.Finalists[StageMoECache]) > 0 {
		return StageMoECache
	}
	return placementFinalists(in)
}

// planSpec measures speculative decoding: each draft method this machine
// can serve, each n-gram assist, and every pair of the two. The pairs are
// the point — a draft method and an assist draft from different things,
// and together they often beat either alone.
func planSpec(in PlanInput) ([]map[string]string, []string) {
	_, skipped := draftOptions(in)
	values := specValues(in)

	var cells []map[string]string
	for _, carried := range carryForward(in, batchFinalists(in)) {
		split := carried["split_mode"]
		if split == "" {
			split = in.Base.SplitMode
		}
		for _, v := range values {
			if split == "tensor" && refusesTensorSplit(v) {
				continue
			}
			cells = append(cells, withValue(carried, "spec_type", v))
		}
	}
	return cells, skipped
}

// noTensorSplitModes are the draft methods llama.cpp cannot run with a
// tensor split. DFlash stops llama-server while it loads, on an assertion
// in the tensor-split backend (ggml-backend-meta.cpp), every time: on the
// machine this is from, each such cell cost five loads to learn that.
var noTensorSplitModes = []string{models.SpecDraftDFlash}

// refusesTensorSplit reports whether a speculative-decoding value uses a
// draft method from noTensorSplitModes, alone or paired with an assist.
func refusesTensorSplit(v string) bool {
	for _, m := range noTensorSplitModes {
		if v == m || strings.HasPrefix(v, m+":") || strings.HasPrefix(v, m+"+") {
			return true
		}
	}
	return false
}

// specValues are the speculative decoding settings the speculative stage
// measures on each finalist: none, each draft method, each assist, and
// each pair of the two.
func specValues(in PlanInput) []string {
	drafts, _ := draftOptions(in)
	assists := []string{}
	for _, m := range models.AssistModes() {
		assists = append(assists, m.Name)
	}

	values := []string{benchmark.EncodeSpecValue("", "", nil)} // "none"
	for _, d := range drafts {
		values = append(values, benchmark.EncodeSpecValue(d.mode, "", d.params))
	}
	for _, a := range assists {
		values = append(values, benchmark.EncodeSpecValue("", a, defaultParams(nil, models.SpecAssistParams(a))))
	}
	for _, d := range drafts {
		for _, a := range assists {
			params := map[string]string{}
			for k, v := range d.params {
				params[k] = v
			}
			for k, v := range defaultParams(nil, models.SpecAssistParams(a)) {
				params[k] = v
			}
			values = append(values, benchmark.EncodeSpecValue(d.mode, a, params))
		}
	}
	return values
}

// headsForModel keeps the heads made for m (models.HeadsMadeFor), and
// the one at chosen, the profile's draft file, which the user picked.
func headsForModel(m *models.Model, chosen string, heads []models.DraftCandidate) []models.DraftCandidate {
	out := models.HeadsMadeFor(m, heads)
	for _, c := range heads {
		if chosen == "" || c.FilePath != chosen {
			continue
		}
		have := false
		for _, o := range out {
			have = have || o.ID == c.ID
		}
		if !have {
			out = append(out, c)
		}
	}
	return out
}

// draftOption is one draft method this machine can run, with the settings
// that name its file.
type draftOption struct {
	mode   string
	params map[string]string
}

// draftOptions lists the draft methods that can actually run here, and
// says why the others cannot.
func draftOptions(in PlanInput) ([]draftOption, []string) {
	var out []draftOption
	var skipped []string
	m := in.Model

	// Built-in MTP layers, or a head already attached to the profile.
	switch {
	case m != nil && m.NextNLayers > 0:
		out = append(out, draftOption{models.SpecDraftMTP, defaultParams(nil, models.SpecDraftParams(models.SpecDraftMTP))})
	case in.Base.MtpPath != "":
		out = append(out, draftOption{models.SpecDraftMTP, defaultParams(
			map[string]string{benchmark.SpecDraftModelKey: in.Base.MtpPath},
			models.SpecDraftParams(models.SpecDraftMTP))})
	default:
		skipped = append(skipped, "MTP: this model has no draft layers of its own and no MTP head is installed")
	}

	for _, m := range models.DraftModes() {
		mode := m.Name
		if !models.UsesDraftFile(mode) {
			continue // MTP is planned above: its draft layers are in the main file
		}
		var cands []models.DraftCandidate
		if in.DraftCandidates != nil {
			cands = in.DraftCandidates(mode)
		}
		if models.IsHeadBasedDraftMode(mode) {
			// The registry lists every installed model for these modes on
			// purpose: their drafter is a converted head rather than a
			// smaller model of the same family, so it matches no filter,
			// and the config form needs the whole list for the user to
			// pick from. Autotune picks on its own, and an ordinary chat
			// model is never a head — offering one only costs minutes and
			// a "failed to load" per method. Keep the files that say
			// which method they are for.
			cands = models.HeadsForMode(mode, cands)
			// And of those, the ones made for this model: a head drafts
			// only for the model it was trained on.
			forMethod := len(cands)
			cands = headsForModel(in.Model, in.Base.DraftModelPath, cands)
			if len(cands) == 0 && forMethod > 0 {
				skipped = append(skipped, fmt.Sprintf("%s: the installed heads are made for other models", models.SpecModeLabel(mode)))
				continue
			}
		}
		if len(cands) == 0 {
			skipped = append(skipped, fmt.Sprintf("%s: no file for it is installed", models.SpecModeLabel(mode)))
			continue
		}
		if mode == models.SpecDraft {
			// The registry matches a draft model on architecture and
			// size; keep the ones related to this model, so a finetune
			// made for something else is not measured.
			cands = models.RelatedDrafts(in.Model, cands)
		}
		// The smallest candidates first: a drafter is worth having only
		// while it is much cheaper than the model it drafts for.
		sort.SliceStable(cands, func(i, j int) bool { return cands[i].SizeGB < cands[j].SizeGB })
		limit := 2
		if mode != models.SpecDraft {
			limit = 1 // a converted head is specific to the model; there is one
		}
		for i, c := range cands {
			if i >= limit {
				break
			}
			params := map[string]string{benchmark.SpecDraftModelKey: c.ID}
			if q := draftCacheFor(in.Base); q != "" {
				params[benchmark.SpecDraftCacheKey] = q
			}
			out = append(out, draftOption{mode, defaultParams(params, models.SpecDraftParams(mode))})
		}
	}
	return out, skipped
}

// draftCacheFor is the cache type a drafter loaded from its own file is
// measured with: the model's own, when the profile makes that smaller
// than full precision, and llama.cpp's default otherwise.
//
// llama.cpp gives the drafter's context the model's whole context size
// and keeps its cache at full precision whatever the model's own cache
// is. On the machine this is from, a 4B drafter for a 27B model at
// 262,144 tokens needed 8 GiB for that cache alone and could not load;
// at 8 bits, like the model's own, it loaded and could be measured.
// A profile that stores its cache at 8 bits to fit has already accepted
// that trade, and the measurement decides whether the drafter is worth
// having. A profile that keeps its cache at full precision has room to,
// so the drafter's is left alone.
//
// MTP drafting from the model's own layers is left alone either way: on
// the same machine an 8-bit cache for its draft context cost about a
// tenth of the generation speed.
func draftCacheFor(base models.ModelConfig) string {
	if base.DraftKVCacheQuant != "" {
		return "" // the profile chose one; the cells inherit it
	}
	switch base.KVCacheQuant {
	case "", "f16":
		return ""
	}
	return base.KVCacheQuant
}

// defaultParams fills a spec value's settings with the recommended
// defaults for its mode, keeping anything already set.
func defaultParams(into map[string]string, params []models.SpecModeParam) map[string]string {
	out := map[string]string{}
	for k, v := range into {
		out[k] = v
	}
	for _, p := range params {
		if p.Default == "" {
			continue
		}
		if _, ok := out[p.Key]; !ok {
			out[p.Key] = p.Default
		}
	}
	return out
}

// planSpecParams tunes the settings of whatever speculative decoding the
// previous stage chose: how many tokens are drafted, and how far the
// n-gram assist looks back.
func planSpecParams(in PlanInput) []map[string]string {
	if in.Quick {
		return nil // a quick run keeps the recommended draft settings
	}
	var cells []map[string]string
	for _, c := range carryForward(in, StageSpec) {
		spec := c["spec_type"]
		if spec == "" {
			// The finalist keeps the profile's own setting, so it carries
			// no value of its own: tune the profile's. Skipping it left a
			// profile that already drafts, as Autoconfigure sets up, with
			// its draft length never measured.
			spec = profileSpecValue(in.Base)
		}
		if spec == "none" {
			continue // nothing to tune
		}
		mode, assist, params := splitSpec(spec)
		// Only a draft method has a draft length; an n-gram assist on its
		// own would be handed a setting it does not have, and the cell
		// would fail rather than measure anything.
		draftValues := []string{""}
		if mode != "" {
			draftValues = paramValues(params, "draft_max", models.SpecDraftParams(mode), 3)
			if mode == models.SpecDraftMTP {
				draftValues = withShortDrafts(draftValues)
			}
		}
		assistKey := assistParamKey(assist)
		assistValues := paramValues(params, assistKey, models.SpecAssistParams(assist), 0)

		added := 0
		// Probabilistic drafting, at the finalist's own settings: it
		// samples the draft and verifies it by rejection, which accepts
		// more of it when replies are sampled above temperature 0 — the
		// benchmark sends the model's own temperature. At 0 the two
		// modes draft the same tokens, so there is nothing to measure.
		if models.HasDraftSampling(mode) && params["draft_sampling"] != "probabilistic" && samplesAboveZero(in.Base) {
			next := copyValues(params)
			next["draft_sampling"] = "probabilistic"
			cells = append(cells, withValue(c, "spec_type", benchmark.EncodeSpecValue(mode, assist, next)))
			added++
		}
		// Every draft length first, at the finalist's own assist setting,
		// then the rest of the grid while the budget lasts. In grid order
		// alone, the cap cut off the later draft lengths whenever the
		// assist had several values to try.
		planned := map[string]bool{spec: true} // the finalist itself is already measured
		add := func(d, a string) {
			if added >= specParamsPerFinalist {
				return
			}
			next := map[string]string{}
			for k, v := range params {
				next[k] = v
			}
			if d != "" {
				next["draft_max"] = d
			}
			if a != "" && assistKey != "" {
				next[assistKey] = a
			}
			value := benchmark.EncodeSpecValue(mode, assist, next)
			if planned[value] {
				return
			}
			planned[value] = true
			cells = append(cells, withValue(c, "spec_type", value))
			added++
		}
		for _, d := range draftValues {
			add(d, assistValues[0])
		}
		for _, d := range draftValues {
			for _, a := range assistValues {
				add(d, a)
			}
		}
	}
	return cells
}

// samplesAboveZero reports whether the profile samples at a temperature
// above 0, or leaves it to llama.cpp, whose default is above 0.
func samplesAboveZero(base models.ModelConfig) bool {
	return base.Temperature == nil || *base.Temperature > 0
}

// profileSpecValue is base's speculative decoding as a spec value, with
// the settings the draft-settings stage tunes: the draft length, the
// assist's own setting, and the draft sampling. The rest are left out,
// so a cell inherits them from the profile as every other setting does.
func profileSpecValue(base models.ModelConfig) string {
	params := map[string]string{}
	if base.SpecType != "" {
		if base.DraftMax > 0 {
			params["draft_max"] = strconv.Itoa(base.DraftMax)
		}
		if base.DraftSampling != "" {
			params["draft_sampling"] = base.DraftSampling
		}
	}
	switch assistParamKey(base.SpecAssist) {
	case "assist_n_max":
		if base.AssistNMax > 0 {
			params["assist_n_max"] = strconv.Itoa(base.AssistNMax)
		}
	case "assist_size_n":
		if base.AssistSizeN > 0 {
			params["assist_size_n"] = strconv.Itoa(base.AssistSizeN)
		}
	}
	return benchmark.EncodeSpecValue(base.SpecType, base.SpecAssist, params)
}

// assistParamKey is the setting worth tuning for an n-gram assist: how
// many tokens it drafts (ngram-mod) or how far back it looks (the rest).
// ngram-cache has no settings.
func assistParamKey(assist string) string {
	switch assist {
	case "":
		return ""
	case models.SpecNgramMod:
		return "assist_n_max"
	case models.SpecNgramCache:
		return ""
	}
	return "assist_size_n"
}

// paramValues returns the values to try for one setting: half, the
// current value, half again and double. An empty list means "leave it",
// which keeps the finalist's own value.
func paramValues(params map[string]string, key string, table []models.SpecModeParam, fallback int) []string {
	if key == "" {
		return []string{""}
	}
	cur := 0
	if v, ok := params[key]; ok {
		cur, _ = strconv.Atoi(v)
	}
	if cur == 0 {
		for _, p := range table {
			if p.Key == key && p.Default != "" {
				cur, _ = strconv.Atoi(p.Default)
			}
		}
	}
	if cur == 0 {
		cur = fallback
	}
	if cur == 0 {
		return []string{""}
	}
	seen := map[int]bool{cur: true}
	out := []string{strconv.Itoa(cur)}
	for _, n := range []int{cur / 2, cur * 3 / 2, cur * 2} {
		if n < 1 || seen[n] {
			continue
		}
		seen[n] = true
		out = append(out, strconv.Itoa(n))
	}
	return out
}

// shortDrafts are the MTP draft lengths Autotune always measures. An MTP
// head predicts the next token or two well and gets worse fast after
// that: on Qwen4-35B-A3B one draft token was about 25% faster than three
// at 128K, and three were no faster than none. Halving and doubling from
// 6, the default before #864, never reached 1 or 2, and a config saved
// with a long draft still starts there.
var shortDrafts = []string{"1", "2", "3"}

// withShortDrafts puts shortDrafts right after the current value, ahead
// of the longer lengths, so the cell budget reaches them first.
func withShortDrafts(values []string) []string {
	out := values[:1:1]
	for _, d := range shortDrafts {
		if !slices.Contains(out, d) {
			out = append(out, d)
		}
	}
	for _, d := range values[1:] {
		if !slices.Contains(out, d) {
			out = append(out, d)
		}
	}
	return out
}

// splitSpec takes a spec value apart into its modes and settings.
func splitSpec(value string) (mode, assist string, params map[string]string) {
	params = map[string]string{}
	modes, rest, _ := strings.Cut(value, ":")
	for _, m := range strings.Split(modes, "+") {
		switch {
		case m == "" || m == "none":
		case strings.HasPrefix(m, "ngram"):
			assist = m
		default:
			mode = m
		}
	}
	for _, pair := range strings.Split(rest, ",") {
		if k, v, ok := strings.Cut(pair, "="); ok {
			params[k] = v
		}
	}
	return mode, assist, params
}

// planConfirm measures the finalists side by side, at the end, so the
// numbers that decide the winner were all taken in the same conditions:
// the best batch settings against the best speculative settings, plus the
// starting profile.
func planConfirm(in PlanInput) []map[string]string {
	batch := topByResponse(in.Finalists[batchFinalists(in)], 2)
	spec := confirmSpecs(in)

	cells := []map[string]string{{}} // the starting profile
	for _, b := range batch {
		for _, s := range spec {
			merged := map[string]string{}
			for k, v := range b.Values {
				merged[k] = v
			}
			for k, v := range s.Values {
				merged[k] = v
			}
			cells = append(cells, merged)
		}
		if len(spec) == 0 {
			cells = append(cells, copyValues(b.Values))
		}
	}
	return cells
}

// confirmSpecs are the speculative settings the confirming stage measures:
// every finalist that is the last word on its goal, then the others, up
// to carry, to fill spare places.
//
// The draft-settings stage tunes the speculative finalists, so its
// finalists replace theirs. But it only measures settings with something
// to tune: speculation turned off, or an assist with no settings of its
// own, never reaches it, and its winner for a goal is then only the best
// of the others. Taking the first few of both stages' finalists dropped
// exactly that one. On compute2 the prompt finalist was "no speculative
// decoding" at 1010 tokens per second; the draft-settings stage had two
// finalists, it came fourth, and the saved prompt profile read 895.
func confirmSpecs(in PlanInput) []Candidate {
	tuned := in.Finalists[StageSpecParams]
	var untuned, spare []Candidate
	for _, c := range in.Finalists[StageSpec] {
		if tunedLater(in, c) {
			spare = append(spare, c)
		} else {
			untuned = append(untuned, c)
		}
	}
	must := distinct(append(append([]Candidate{}, tuned...), untuned...), len(tuned)+len(untuned))
	return distinct(append(must, spare...), max(in.carry(), len(must)))
}

// tunedLater reports whether the draft-settings stage measures variants
// of a speculative finalist, so that its own finalists stand for it.
func tunedLater(in PlanInput, c Candidate) bool {
	probe := in
	probe.Finalists = map[string][]Candidate{StageSpec: {c}}
	return len(planSpecParams(probe)) > 0
}

// topByResponse returns the n candidates with the best response time.
// Candidates that have no response measurement are left out: a missing
// score reads as zero, and response times are negative seconds, so an
// unmeasured candidate would otherwise outrank every measured one.
func topByResponse(cands []Candidate, n int) []Candidate {
	var ranked []Candidate
	for _, c := range cands {
		if _, ok := c.Scores[GoalResponse]; ok {
			ranked = append(ranked, c)
		}
	}
	if len(ranked) == 0 {
		ranked = append(ranked, cands...) // nothing measured: keep the order planned
	}
	sort.SliceStable(ranked, func(i, j int) bool {
		return ranked[i].Scores[GoalResponse].Value > ranked[j].Scores[GoalResponse].Value
	})
	if len(ranked) > n {
		ranked = ranked[:n]
	}
	return ranked
}

// distinct keeps at most n candidates with different settings.
func distinct(cands []Candidate, n int) []Candidate {
	seen := map[string]bool{}
	var out []Candidate
	for _, c := range cands {
		k := c.Key()
		if seen[k] {
			continue
		}
		seen[k] = true
		out = append(out, c)
		if len(out) >= n {
			break
		}
	}
	return out
}

// carryForward returns the settings a stage builds on: the finalists of
// an earlier stage, or the starting profile alone before it has run.
func carryForward(in PlanInput, stage string) []map[string]string {
	var out []map[string]string
	for _, c := range distinct(in.Finalists[stage], in.carry()) {
		out = append(out, copyValues(c.Values))
	}
	if len(out) == 0 {
		out = []map[string]string{{}}
	}
	return out
}

func copyValues(v map[string]string) map[string]string {
	out := make(map[string]string, len(v))
	for k, val := range v {
		out[k] = val
	}
	return out
}

func withValue(base map[string]string, key, value string) map[string]string {
	out := copyValues(base)
	out[key] = value
	return out
}

// keep filters planned cells, for the combinations that cannot run.
func keep(cells []map[string]string, ok func(map[string]string) bool) []map[string]string {
	var out []map[string]string
	for _, c := range cells {
		if ok(c) {
			out = append(out, c)
		}
	}
	return out
}

func crossValues(cells []map[string]string, key string, values []string) []map[string]string {
	var out []map[string]string
	for _, c := range cells {
		for _, v := range values {
			out = append(out, withValue(c, key, v))
		}
	}
	return out
}

func crossBool(cells []map[string]string, key string, values []bool) []map[string]string {
	strs := make([]string, len(values))
	for i, v := range values {
		strs[i] = strconv.FormatBool(v)
	}
	return crossValues(cells, key, strs)
}

// dedupeCells drops repeated settings, which the crosses above can
// produce when a finalist already carries one of them.
func dedupeCells(cells []map[string]string) []map[string]string {
	seen := map[string]bool{}
	var out []map[string]string
	for _, c := range cells {
		k := Candidate{Values: c}.Key()
		if seen[k] {
			continue
		}
		seen[k] = true
		out = append(out, c)
	}
	return out
}

// axesFor lists the fields a stage varies, for the job detail view. The
// values are every value that appears, so the view can label the cells.
func axesFor(cells []map[string]string) []benchmark.SweepAxis {
	values := map[string][]string{}
	seen := map[string]bool{}
	var order []string
	for _, c := range cells {
		for k, v := range c {
			if !seen[k+"\x00"+v] {
				seen[k+"\x00"+v] = true
				if _, ok := values[k]; !ok {
					order = append(order, k)
				}
				values[k] = append(values[k], v)
			}
		}
	}
	sort.Strings(order)
	out := make([]benchmark.SweepAxis, 0, len(order))
	for _, k := range order {
		out = append(out, benchmark.SweepAxis{Field: k, Values: values[k]})
	}
	return out
}

// StageJobInput is what BuildStageJob needs beyond the record.
type StageJobInput struct {
	// Profile is the starting profile, as the job will measure it.
	Profile benchmark.BaseProfile
	// Cells and Axes come from PlanStage.
	Cells []map[string]string
	Axes  []benchmark.SweepAxis
	// ModelName is for the job's name; JobID is the ID to give it.
	ModelName string
	JobID     string
}

// BuildStageJob turns a stage's plan into an ordinary benchmark job: one
// cell per (settings × preset), measured against the starting profile.
// Nothing about it is special to autotune except the two fields that link
// it back, so it appears in the benchmark history like any other job.
func BuildStageJob(rec *Autotune, stageKey string, in StageJobInput) benchmark.BenchmarkJob {
	presets := rec.UseCase.Presets()
	stageNo := 1
	for i, s := range StageOrder {
		if s.Key == stageKey {
			stageNo = i + 1
		}
	}
	name := in.ModelName
	if name == "" {
		name = rec.ModelID
	}
	profile := in.Profile
	job := benchmark.BenchmarkJob{
		ID:            in.JobID,
		Name:          fmt.Sprintf("Autotune: %s — stage %d of %d, %s", name, stageNo, len(StageOrder), StageTitle(stageKey)),
		Description:   fmt.Sprintf("Measuring from the %q profile for %s.", rec.BaseProfile, UseCaseLabel(rec.UseCase)),
		Kind:          benchmark.JobKindBatch,
		Status:        benchmark.JobStatusPending,
		CreatedAt:     time.Now(),
		ModelIDs:      []string{rec.ModelID},
		BuildIDs:      []string{rec.BuildID},
		Presets:       presets,
		BaseProfile:   &profile,
		Sweeps:        in.Axes,
		AutotuneID:    rec.ID,
		AutotuneStage: stageKey,
	}
	for _, values := range in.Cells {
		for _, preset := range presets {
			cell := benchmark.JobCell{
				ModelID: rec.ModelID,
				BuildID: rec.BuildID,
				Preset:  preset,
				Status:  benchmark.CellStatusPending,
			}
			if len(values) > 0 {
				cell.SweepValues = copyValues(values)
			}
			job.Cells = append(job.Cells, cell)
		}
	}
	return job
}

// Estimating how long a cell takes when nothing has been measured on
// this machine yet. A cell reloads the model and measures one preset; after
// the first, the load reads the file from the page cache, not the disk.
// On compute2 (3x RTX A4000) a 20 GiB mixture-of-experts model took 23
// seconds a cell, 35 for the first. These give it 40: on the slow side,
// for slower disks and dense models that generate more slowly, but not so
// far that the number stops meaning anything — the old 4 s/GiB + 45 s said
// 125 and a run quoted at six hours took half of one.
const (
	// loadSecondsPerGiB is the model load a cell pays when the router
	// restarts for it.
	loadSecondsPerGiB = 1.0
	minLoadSeconds    = 5.0
	// presetSeconds is one preset's measurements: a few repetitions at
	// each prompt size.
	presetSeconds = 20.0
)

// defaultCellSeconds is the time a cell is guessed to take for a model of
// sizeGiB on a machine with no history.
func defaultCellSeconds(sizeGiB float64) float64 {
	return max(minLoadSeconds, sizeGiB*loadSecondsPerGiB) + presetSeconds
}

// CellSecondsFromHistory is the time a cell takes for modelID, from the
// runs this machine has already done: the model's own most recent
// measurement when there is one; otherwise the default for its size,
// scaled by how far the default was off for the models measured here —
// which carries this machine's disk and GPUs over to a model it has not
// run. sizeOf gives a model's size in GiB, or 0 for one no longer
// installed. 0 means nothing has been measured, and the default stands.
func CellSecondsFromHistory(recs []*Autotune, modelID string, sizeGiB float64, sizeOf func(id string) float64) float64 {
	var latest *Autotune
	var ratios []float64
	for _, r := range recs {
		if r.SecondsPerCell <= 0 {
			continue
		}
		if r.ModelID == modelID {
			if latest == nil || r.CreatedAt.After(latest.CreatedAt) {
				latest = r
			}
			continue
		}
		if size := sizeOf(r.ModelID); size > 0 {
			ratios = append(ratios, r.SecondsPerCell/defaultCellSeconds(size))
		}
	}
	if latest != nil {
		return latest.SecondsPerCell
	}
	if len(ratios) == 0 {
		return 0
	}
	sort.Float64s(ratios)
	return ratios[len(ratios)/2] * defaultCellSeconds(sizeGiB)
}

// EstimateMinutes is how long a number of job cells takes for a model of
// sizeGiB: each cell loads the model and measures one preset.
// secondsPerCell, when one has been measured, replaces the guess.
func EstimateMinutes(cells int, sizeGiB, secondsPerCell float64) int {
	per := secondsPerCell
	if per <= 0 {
		per = defaultCellSeconds(sizeGiB)
	}
	minutes := int((float64(cells)*per)/60 + 0.5)
	if minutes < 1 && cells > 0 {
		minutes = 1
	}
	return minutes
}

// EstimateRun is how many cells a whole run measures and roughly how long
// it takes. The first stage is planned exactly; the later ones are
// estimated at the size they could reach, so the number quoted before a
// run is not smaller than the run turns out to be.
func EstimateRun(in PlanInput, uc UseCase, sizeGiB, secondsPerCell float64) (cells, minutes int) {
	presets := len(Workloads[uc])
	if presets == 0 {
		presets = 1
	}
	carry := in.carry()
	batch, _, _ := PlanStage(StageBatch, in)
	cells = len(batch)

	// The stages after the first build on the finalists of the one
	// before, up to carry of them, so the estimate has to allow for that
	// fan-out or it would promise less than the run does.
	one := in
	one.Finalists = map[string][]Candidate{StageBatch: {{Values: map[string]string{}}}}
	cells += len(planPlacement(one)) * min(carry, placementCarry)
	if n := len(moeCacheSizesFor(in)); n > 0 {
		cells += (n + 1) * carry
	}

	values := specValues(in)
	spec := len(values) * carry
	if spec > maxCells {
		spec = maxCells
	}
	cells += spec

	// The draft-settings stage tunes each speculative finalist, and how
	// many settings that is depends on the method — an assist alone has
	// a handful, a draft method crossed with an assist up to the cap. The
	// most any single option produces, for each finalist carried, is a
	// bound that does not assume every finalist reaches the cap.
	most := 0
	for _, v := range values {
		probe := in
		probe.Finalists = map[string][]Candidate{StageSpec: {{Values: map[string]string{"spec_type": v}}}}
		most = max(most, len(planSpecParams(probe)))
	}
	cells += min(most*carry, maxCells)
	// The profile, then two batch finalists by each speculative one: up
	// to carry of them, or one per goal when each goal has its own.
	cells += min(confirmCells, 1+2*max(carry, len(Goals)))

	// One cell runs one preset, so a workload with two presets has twice
	// the cells rather than cells that each take twice as long.
	return cells, EstimateMinutes(cells*presets, sizeGiB, secondsPerCell)
}
