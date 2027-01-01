package benchmark

import (
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/tmac1973/llama-toolchest/internal/atomicfile"
	"github.com/tmac1973/llama-toolchest/internal/evaluate"
	"github.com/tmac1973/llama-toolchest/internal/models"
	"github.com/tmac1973/llama-toolchest/internal/monitor"
	"github.com/tmac1973/llama-toolchest/internal/readonly"
)

const (
	StatusRunning   = "running"
	StatusCompleted = "completed"
	StatusFailed    = "failed"
)

// Starting points a run's settings can come from (BenchmarkRun.StartingPoint).
const (
	StartingPointCurrent = "current"
	StartingPointProfile = "profile"
)

// BenchmarkRun is one complete benchmark execution.
type BenchmarkRun struct {
	ID        string    `json:"id"`
	JobID     string    `json:"job_id,omitempty"` // owning job; "adhoc" for migrated/legacy and quick-bench runs
	CreatedAt time.Time `json:"created_at"`
	Status    string    `json:"status"`
	Error     string    `json:"error,omitempty"`
	// FailureLog is the error lines llama-server printed while this run
	// was failing, oldest first. The first is usually the cause and the
	// rest what followed from it. Kept on the run because the log they
	// came from is held in memory and emptied on every restart.
	FailureLog []string `json:"failure_log,omitempty"`

	// What was tested
	ModelID   string  `json:"model_id"`
	ModelName string  `json:"model_name"`
	Quant     string  `json:"quant"`
	SizeGiB   float64 `json:"size_gib"` // model file size, bytes/1024³

	// LegacySizeGB reads files written before the size_gib rename (the
	// value was always binary GiB despite the name); load() folds it
	// into SizeGiB and clears it so it never persists again.
	LegacySizeGB float64 `json:"size_gb,omitempty"`

	// Configuration snapshot
	Config ConfigSnapshot `json:"config"`

	// LaunchConfig is the whole config the cell ran under, recorded when
	// it ran: Config laid over the profile copy the cell measured, or
	// over the model's settings at that moment. Config holds only what
	// changes throughput; this also keeps sampling, the chat template
	// and the rest, so the run can be saved as a profile later exactly
	// as it was measured. Nil on runs recorded before it existed.
	LaunchConfig *models.ModelConfig `json:"launch_config,omitempty"`

	// Build info. The flat BuildID/BuildRef/BuildProfile fields predate
	// the Build snapshot and are preserved for already-persisted runs;
	// new runs populate Build with the full snapshot. Use EffectiveBuild()
	// to read; it falls back to the flat fields for legacy data.
	BuildID      string        `json:"build_id"`
	BuildRef     string        `json:"build_ref"`
	BuildProfile string        `json:"build_profile"`
	Build        BuildSnapshot `json:"build,omitempty"`

	// Engine names the fork, Radiance, Basalt or Strata instance a run measured,
	// through the /v1 API. Nil for llama.cpp router runs, which every run
	// before instance targets existed is. A fork run also fills Build with
	// the fork build it ran; the others leave Build empty and name their
	// image here.
	Engine *EngineSnapshot `json:"engine,omitempty"`

	// Hardware
	GPUs []GPUSnapshot `json:"gpus"`

	// Parameters
	Preset       string `json:"preset"`
	PromptTokens []int  `json:"prompt_tokens"`
	GenTokens    int    `json:"gen_tokens"`

	// Results
	Results     []BenchmarkResult   `json:"results,omitempty"`
	Summary     *BenchmarkSummary   `json:"summary,omitempty"`
	LlamaBench  *LlamaBenchResult   `json:"llama_bench,omitempty"`
	LlamaBenchy []LlamaBenchyResult `json:"llama_benchy,omitempty"`

	// Memory is what the load actually allocated, read from llama.cpp's
	// own buffer report while the model was loading. Nil when the report
	// was not available — llama.cpp prints it only at log verbosity 4 —
	// and on every run recorded before this was captured.
	//
	// Distinct from the VRAM estimate shown elsewhere in the UI: this is
	// measurement. A cell already pays for the load, so it costs nothing
	// to record what that load cost.
	Memory *MemorySnapshot `json:"memory,omitempty"`

	// Eval holds capability-evaluation scores (perplexity, KL
	// divergence, HellaSwag, Winogrande) for runs of capability
	// presets. Nil on performance runs.
	Eval *EvalScores `json:"eval,omitempty"`

	// Command line that was actually executed for benchy presets, captured
	// at run time so the detail view and "About" modal can disclose it.
	BenchyCommand string `json:"benchy_command,omitempty"`

	// Warnings (non-fatal issues during the run)
	Warnings []string `json:"warnings,omitempty"`

	// Progress (transient, not persisted — only meaningful while running)
	ProgressDetail string `json:"progress_detail,omitempty"`

	// Duration
	DurationMs int64 `json:"duration_ms,omitempty"`

	// SweepValues records which point of a parameter sweep this run
	// measured, copied from its cell. Stored on the run so results stay
	// self-describing when compared across jobs, or after a job is
	// deleted and its runs are orphaned to Ad-Hoc.
	SweepValues map[string]string `json:"sweep_values,omitempty"`

	// StartingPoint says what the run's settings started from:
	// StartingPointProfile for a copy of a saved profile taken by the
	// job, StartingPointCurrent for the model's settings at the time.
	// Config.ProfileName alone cannot tell these apart when the current
	// settings came from that profile unchanged. Empty on runs recorded
	// before it existed.
	StartingPoint string `json:"starting_point,omitempty"`

	// Cards is the memory of each GPU the model was loaded on, read when
	// the run finished and the model was still loaded. llama.cpp keeps
	// the working memory it grew during the run, so this is close to the
	// most the run used. Empty when the GPUs could not be read, and on
	// runs recorded before it existed.
	Cards []CardMemory `json:"cards,omitempty"`

	// ConfigUnverified marks a run whose recorded Config may not reflect
	// what llama-server actually ran. Set by the v2→v3 migration on runs
	// from jobs that declared overrides back when overrides were never
	// applied. Never set on runs produced after that fix.
	ConfigUnverified bool `json:"config_unverified,omitempty"`
}

// CardMemory is one GPU's memory as the monitor read it.
type CardMemory struct {
	Index    int `json:"index"`
	UsedMiB  int `json:"used_mib"`
	TotalMiB int `json:"total_mib"`
}

// FreeMiB is what was left on the card.
func (c CardMemory) FreeMiB() int { return c.TotalMiB - c.UsedMiB }

// MinCardFreeMiB is how much memory settings must leave free on every GPU
// they use: llama.cpp's working memory in real chats, which the planner
// leaves free too (models.WorkingMemoryMiB).
const MinCardFreeMiB = models.WorkingMemoryMiB

// TightestCard is the card with the least memory left, and false when
// the run recorded no cards.
func (r BenchmarkRun) TightestCard() (CardMemory, bool) {
	if len(r.Cards) == 0 {
		return CardMemory{}, false
	}
	low := r.Cards[0]
	for _, c := range r.Cards[1:] {
		if c.FreeMiB() < low.FreeMiB() {
			low = c
		}
	}
	return low, true
}

// LeastFreeCard is TightestCard for templates: nil when the run recorded
// no cards.
func (r BenchmarkRun) LeastFreeCard() *CardMemory {
	if c, ok := r.TightestCard(); ok {
		return &c
	}
	return nil
}

// TooFull reports whether the card has less than MinCardFreeMiB left.
func (c CardMemory) TooFull() bool { return c.FreeMiB() < MinCardFreeMiB }

// MemoryShortfall explains, in plain language, why the run's settings
// leave too little memory free for normal use, or returns "" when they
// leave enough (or the cards were not read).
func (r BenchmarkRun) MemoryShortfall() string {
	c, ok := r.TightestCard()
	if !ok || c.FreeMiB() >= MinCardFreeMiB {
		return ""
	}
	return fmt.Sprintf("it left only %d MiB free on GPU %d, and normal use needs at least %d MiB free on every GPU: real chats need more working memory than the test runs, so these settings can run out of memory and stop the model",
		max(c.FreeMiB(), 0), c.Index, MinCardFreeMiB)
}

// CardsInUse reads the memory of the GPUs a config puts the model on. A
// config that keeps every layer on the CPU uses none; an integrated GPU
// shares system memory and is left out, as is a card the monitor could
// not size.
func CardsInUse(m monitor.Metrics, cfg ConfigSnapshot) []CardMemory {
	if cfg.GPULayers == 0 {
		return nil
	}
	var discrete []monitor.GPUInfo
	for _, g := range m.GPU {
		if !g.IsIGPU && g.VRAMTotalMiB > 0 {
			discrete = append(discrete, g)
		}
	}
	mc := models.ModelConfig{GPUAssign: cfg.GPUAssign, TensorSplit: cfg.TensorSplit}
	want := map[int]bool{}
	for _, i := range models.DeviceIndicesForConfig(&mc, len(discrete)) {
		want[i] = true
	}
	var out []CardMemory
	for _, g := range discrete {
		if len(want) > 0 && !want[g.Index] {
			continue
		}
		out = append(out, CardMemory{Index: g.Index, UsedMiB: g.VRAMUsedMiB, TotalMiB: g.VRAMTotalMiB})
	}
	return out
}

// CardsOnGPUs reads the memory of the given GPUs (toolchest indices),
// the cards a fork, Radiance, Basalt or Strata instance holds whole. Integrated GPUs and
// cards the monitor could not size are left out, as in CardsInUse.
func CardsOnGPUs(m monitor.Metrics, gpus []int) []CardMemory {
	var out []CardMemory
	for _, g := range m.GPU {
		if g.IsIGPU || g.VRAMTotalMiB <= 0 || !slices.Contains(gpus, g.Index) {
			continue
		}
		out = append(out, CardMemory{Index: g.Index, UsedMiB: g.VRAMUsedMiB, TotalMiB: g.VRAMTotalMiB})
	}
	return out
}

// MemorySnapshot is one load's memory footprint, in GiB, as llama.cpp
// itemised it while allocating.
//
// The GPU terms add up to GPUGiB: they are every kind llama.cpp
// reports, and keeping them apart is what lets a sweep answer "what did
// that setting cost, and to which part of the footprint".
type MemorySnapshot struct {
	GPUGiB       float64 `json:"gpu_gib"`
	WeightsGiB   float64 `json:"weights_gib"`
	KVGiB        float64 `json:"kv_gib"`                  // attention cache and recurrent state
	ComputeGiB   float64 `json:"compute_gib"`             // compute and output buffers
	MoECacheGiB  float64 `json:"moe_cache_gib,omitempty"` // the MoE cache (--moe-cache-mib)
	HostGiB      float64 `json:"host_gib"`                // weights left mapped, pinned staging, spilled layers
	CardDeltaGiB float64 `json:"card_gib"`                // what the GPU counters rose by, 0 when not captured
	Cards        int     `json:"cards"`

	// Contended marks a load that overlapped another. Its own buffer
	// figures are still sound — those are attributed per instance — but
	// CardDeltaGiB covers both models and is left at zero.
	Contended bool `json:"contended,omitempty"`
}

// Unreported is what the card counters saw that llama.cpp never
// itemised: context and allocator overhead. Zero when the counters were
// not captured.
func (m MemorySnapshot) Unreported() float64 {
	if m.CardDeltaGiB == 0 {
		return 0
	}
	return m.CardDeltaGiB - m.GPUGiB
}

// ConfigSnapshot freezes model config at benchmark time.
type ConfigSnapshot struct {
	GPULayers      int    `json:"gpu_layers"`
	ContextSize    int    `json:"context_size"`
	GPUAssign      string `json:"gpu_assign,omitempty"`
	TensorSplit    string `json:"tensor_split,omitempty"`
	FlashAttention bool   `json:"flash_attention"`
	KVCacheQuant   string `json:"kv_cache_quant,omitempty"`
	DirectIO       bool   `json:"direct_io,omitempty"`
	Threads        int    `json:"threads"`
	BatchSize      int    `json:"batch_size,omitempty"`
	UBatchSize     int    `json:"ubatch_size,omitempty"`
	// Speculative decoding runs in two slots: a draft method and a
	// draftless n-gram assist, either of which may be empty. Runs
	// recorded before the split carry a draftless mode in SpecType and
	// its settings in NgramSizeN/M; models.NormalizeSpec reads those.
	SpecType       string `json:"spec_type,omitempty"`
	DraftModelPath string `json:"draft_model_path,omitempty"`
	// MtpPath is the separate MTP head draft-mtp loads, when the model
	// has one rather than its own layers.
	MtpPath   string `json:"mtp_path,omitempty"`
	DraftMax  int    `json:"draft_max,omitempty"`
	DraftMin  int    `json:"draft_min,omitempty"`
	DraftPMin string `json:"draft_p_min,omitempty"`
	// DraftSampling and DraftUBatchSize are --spec-draft-sampling and
	// --spec-draft-n-ubatch.
	DraftSampling   string `json:"draft_sampling,omitempty"`
	DraftUBatchSize int    `json:"draft_ubatch_size,omitempty"`
	SpecAssist      string `json:"spec_assist,omitempty"`
	AssistNMax      int    `json:"assist_n_max,omitempty"`
	AssistNMin      int    `json:"assist_n_min,omitempty"`
	AssistNMatch    int    `json:"assist_n_match,omitempty"`
	AssistSizeN     int    `json:"assist_size_n,omitempty"`
	AssistSizeM     int    `json:"assist_size_m,omitempty"`
	AssistMinHits   int    `json:"assist_min_hits,omitempty"`
	NgramSizeN      int    `json:"ngram_size_n,omitempty"` // legacy; migrated by models.NormalizeSpec
	NgramSizeM      int    `json:"ngram_size_m,omitempty"` // legacy; migrated by models.NormalizeSpec

	// PLEMode and ExtraFlags reach llama-server through the preset INI
	// (tensor-read-lazy, and the raw flag text appended verbatim). Both
	// are load-time settings that never reach the capability evaluation
	// — see the excluded list on evaluate.MapConfigFlags.
	PLEMode    string `json:"ple_mode,omitempty"`
	ExtraFlags string `json:"extra_flags,omitempty"`

	// GPU placement as launched. SplitMode and MainGPU are derived from
	// GPUAssign when the config is saved, but they are what llama-server
	// actually receives, and a sweep can set split mode on its own.
	SplitMode string `json:"split_mode,omitempty"`
	MainGPU   int    `json:"main_gpu,omitempty"`
	Parallel  int    `json:"parallel,omitempty"`
	// SharedContext and ContextPerSlot: whether the Parallel slots share
	// one context pool, and the most one conversation may use of it.
	SharedContext  bool `json:"shared_context,omitempty"`
	ContextPerSlot int  `json:"context_per_slot,omitempty"`
	// CPUMoE is --n-cpu-moe: expert layers kept in system memory.
	CPUMoE int `json:"cpu_moe,omitempty"`
	// MoECacheMiB is --moe-cache-mib: the GPU cache for those experts.
	MoECacheMiB int `json:"moe_cache_mib,omitempty"`
	// MoECacheCPUShare is --moe-cache-cpu-share: the share of cache
	// misses the CPU computes once the cache is full.
	MoECacheCPUShare float64 `json:"moe_cache_cpu_share,omitempty"`

	// Draft model resources, for the draft methods that load a second
	// model.
	DraftCtxSize      int    `json:"draft_ctx_size,omitempty"`
	DraftGPULayers    int    `json:"draft_gpu_layers,omitempty"`
	DraftKVCacheQuant string `json:"draft_kv_cache_quant,omitempty"`

	// ProfileName is the saved profile the model's config came from when
	// the run started, and ProfileEdited is true when what ran differed
	// from it: the live config had been changed since, or the job
	// overrode or swept a setting. Only a run with ProfileEdited false ran
	// the profile exactly.
	ProfileName   string `json:"profile_name,omitempty"`
	ProfileEdited bool   `json:"profile_edited,omitempty"`
}

// GPUSnapshot captures GPU hardware at benchmark time.
type GPUSnapshot struct {
	Index        int    `json:"index"`
	Name         string `json:"name"`
	VRAMTotalMiB int    `json:"vram_total_mib"` // as reported by nvidia-smi / sysfs, binary MiB
	// PCIe is the card's link to the CPU when the run started, such as
	// "PCIe 4.0 x4, shared"; empty when it was not known.
	PCIe string `json:"pcie,omitempty"`

	// LegacyVRAMTotalMB reads files written before the vram_total_mib
	// rename; load() folds it into VRAMTotalMiB and clears it.
	LegacyVRAMTotalMB int `json:"vram_total_mb,omitempty"`
}

// BuildSnapshot freezes the llama.cpp build that produced a benchmark
// run. Captured at run start so deleting/rebuilding the build later
// doesn't strand the result without context.
type BuildSnapshot struct {
	ID         string            `json:"id"`
	Tag        string            `json:"tag,omitempty"`
	Profile    string            `json:"profile"` // rocm | cuda | vulkan | metal | cpu
	Vendor     string            `json:"vendor"`  // currently == Profile; reserved for future split
	GitSHA     string            `json:"git_sha,omitempty"`
	GitRef     string            `json:"git_ref,omitempty"`
	CMakeFlags map[string]string `json:"cmake_flags,omitempty"`
	BinaryPath string            `json:"binary_path,omitempty"`
}

// EngineSnapshot records the fork, Radiance, Basalt or Strata instance
// behind a run.
type EngineSnapshot struct {
	Kind     string `json:"kind"`     // "fork" | "radiance" | "basalt" | "strata"
	Instance string `json:"instance"` // instance ID
	// Name is the engine's display name: the curated fork's name,
	// "Radiance", "Basalt" or "Strata". Stored so every view labels the run
	// without a lookup.
	Name string `json:"name"`
	// Model is the name requests sent.
	Model  string `json:"model,omitempty"`
	ForkID string `json:"fork_id,omitempty"` // fork runs: the curated fork
	Image  string `json:"image,omitempty"`   // runs of the other engines: the container image
	GPUs   []int  `json:"gpus,omitempty"`    // the instance's GPUs
	// ContextSize and KVCache are the context and the KV cache format of
	// a Basalt or Strata model. 0 and "" are the engine's own default, or
	// an engine that does not say.
	ContextSize int    `json:"context_size,omitempty"`
	KVCache     string `json:"kv_cache,omitempty"`
	// DraftModel is "on" or "off" for a Strata model, "" when it is not
	// known.
	DraftModel string `json:"draft_model,omitempty"`
}

// SettingsText lists the settings that are known, for the run's page.
func (e *EngineSnapshot) SettingsText() string {
	var parts []string
	if e.ContextSize > 0 {
		parts = append(parts, "Context: "+strconv.Itoa(e.ContextSize))
	}
	if e.KVCache != "" {
		parts = append(parts, "KV cache: "+e.KVCache)
	}
	if e.DraftModel != "" {
		parts = append(parts, "Draft model: "+e.DraftModel)
	}
	return strings.Join(parts, " | ")
}

// setting is the engine's value for a named config column or dimension,
// "" when it has none to show.
func (e *EngineSnapshot) setting(name string) string {
	switch name {
	case "context":
		return itoaOrEmpty(e.ContextSize)
	case "KV cache":
		return e.KVCache
	case "speculative decoding":
		switch e.DraftModel {
		case "on":
			return "draft model"
		case "off":
			return "no draft model"
		}
	}
	return ""
}

// BenchmarkResult is one test point.
type BenchmarkResult struct {
	// PromptTokens is the number of prompt tokens that the engine read for
	// this request. PromptTokPerSec is their speed.
	PromptTokens int `json:"prompt_tokens"`
	// CachedTokens is the start of the prompt that the engine took from its
	// cache. It is short: the prompts of a run have only the start of the
	// chat template in common.
	CachedTokens    int     `json:"cached_tokens,omitempty"`
	GenTokens       int     `json:"gen_tokens"`
	Repetition      int     `json:"repetition"`
	PromptTokPerSec float64 `json:"prompt_tok_per_sec"`
	GenTokPerSec    float64 `json:"gen_tok_per_sec"`
	TTFTMs          float64 `json:"ttft_ms"`
	TotalMs         float64 `json:"total_ms"`
	// FromStream is set when the engine sent no timings, and the toolchest
	// measured the answer itself (streamClock).
	FromStream bool `json:"from_stream,omitempty"`
}

// promptLength is the length of the whole prompt. The same prompt has the
// same length on each engine, however much of it was in the cache.
func (r BenchmarkResult) promptLength() int { return r.PromptTokens + r.CachedTokens }

// MeasuredFromStream reports whether the toolchest measured some of the
// results itself (BenchmarkResult.FromStream).
func (r BenchmarkRun) MeasuredFromStream() bool {
	return slices.ContainsFunc(r.Results, func(res BenchmarkResult) bool { return res.FromStream })
}

// BenchmarkSummary holds aggregated stats.
type BenchmarkSummary struct {
	// AvgPromptTokPerSec and AvgGenTokPerSec average across every result
	// in the run, including different prompt sizes. Retained for stored
	// data and backward compatibility, but they are not comparable to
	// llama-bench or to runs using a different preset — use PerSize.
	AvgPromptTokPerSec float64 `json:"avg_prompt_tok_per_sec"`
	AvgGenTokPerSec    float64 `json:"avg_gen_tok_per_sec"`
	AvgTTFTMs          float64 `json:"avg_ttft_ms"`
	MinGenTokPerSec    float64 `json:"min_gen_tok_per_sec"`
	MaxGenTokPerSec    float64 `json:"max_gen_tok_per_sec"`

	// PerSize reports one figure per fixed prompt length, with standard
	// deviation across repetitions — the shape llama-bench uses and the
	// only form comparable to externally published numbers.
	PerSize []SizeSummary `json:"per_size,omitempty"`

	// PeakGenTokPerSec is the highest total generation speed of a
	// llama-benchy run that measured several numbers of requests at once
	// (benchy-concurrency), summed over the requests, and PeakConcurrency
	// the number of requests it was reached at. Both 0 for a run with one
	// level: the Avg fields already say everything about it.
	PeakGenTokPerSec float64 `json:"peak_gen_tok_per_sec,omitempty"`
	PeakConcurrency  int     `json:"peak_concurrency,omitempty"`
}

// PeakText is the peak as the tables print it, "344 · c8"; "" without one.
func (s *BenchmarkSummary) PeakText() string {
	if s == nil || s.PeakConcurrency == 0 {
		return ""
	}
	return fmt.Sprintf("%.0f · c%d", s.PeakGenTokPerSec, s.PeakConcurrency)
}

// SizeSummary is one prompt length's results, equivalent to a single
// llama-bench row (pp512, pp2048, …).
type SizeSummary struct {
	PromptTokens int     `json:"prompt_tokens"`
	GenTokens    int     `json:"gen_tokens"`
	Count        int     `json:"count"`
	PPMean       float64 `json:"pp_mean"`
	PPStd        float64 `json:"pp_std"`
	TGMean       float64 `json:"tg_mean"`
	TGStd        float64 `json:"tg_std"`
	AvgTTFTMs    float64 `json:"avg_ttft_ms"`
}

// Label renders the llama-bench-style name for this row, e.g. "pp6310".
func (s SizeSummary) Label() string { return fmt.Sprintf("pp%d", s.PromptTokens) }

// SizeRows returns the per-prompt-size rows for display, one per fixed
// prompt length as llama-bench reports them.
//
// Falls back to a single row carrying the run's mixed average when there
// is no per-size data — a legacy run, or one that failed before
// producing results. That row has PromptTokens 0, which the templates
// render as "mixed" rather than as a comparable figure.
func (r BenchmarkRun) SizeRows() []SizeSummary {
	if r.Summary == nil {
		return nil
	}
	if len(r.Summary.PerSize) > 0 {
		return r.Summary.PerSize
	}
	return []SizeSummary{{
		PromptTokens: 0,
		Count:        len(r.Results),
		PPMean:       r.Summary.AvgPromptTokPerSec,
		TGMean:       r.Summary.AvgGenTokPerSec,
		AvgTTFTMs:    r.Summary.AvgTTFTMs,
	}}
}

// LlamaBenchResult holds raw inference benchmark data.
type LlamaBenchResult struct {
	PromptTokPerSec float64 `json:"pp_avg_ts"`
	GenTokPerSec    float64 `json:"tg_avg_ts"`
	PromptTokens    int     `json:"pp_tokens"`
	GenTokens       int     `json:"tg_tokens"`
	Repetitions     int     `json:"repetitions"`
}

// EvalScores holds the capability-evaluation result of one benchmark
// run: nil on performance-only runs, and each field group omits itself
// when its mode did not produce it.
//
// It is an ALIAS for evaluate.Result, not a copy of it. The engine
// cannot import this package (it must stay free of the job/router
// world), so the two were previously the same seventeen fields declared
// twice and kept in step by hand — a schema addition made in one and
// forgotten in the other loses data silently, with nothing to fail. An
// alias makes them one type: the runner assigns the engine's result
// directly, and there is no copy to drift.
type EvalScores = evaluate.Result

// TimingSample is one observed timing from real usage.
type TimingSample struct {
	Timestamp time.Time `json:"ts"`
	// Engine is the target that served the request, as the live traffic
	// viewer names it: "router", "fork:<id>", "radiance:<id>",
	// "basalt:<id>" or "endpoint:<id>". RecordTiming fills in "router" when it is empty.
	Engine          string  `json:"engine,omitempty"`
	ModelID         string  `json:"model"`
	PromptTokens    int     `json:"prompt_n"`
	GenTokens       int     `json:"gen_n"`
	PromptTokPerSec float64 `json:"prompt_tps"`
	GenTokPerSec    float64 `json:"gen_tps"`
	// CacheTokens is llama-server's cache_n: the prompt tokens taken from
	// the prompt cache, which PromptTokens leaves out. Nil when the
	// response did not say (an engine without it).
	CacheTokens *int `json:"cache_n,omitempty"`
	// A generation job (image, video, song, upscale, rig) is a job sample:
	// OutputUnit names what it made ("image", "video", "song",
	// "upscale", "rig"), Outputs how many, and JobSeconds how long making them
	// took. Its token fields stay zero.
	JobSeconds float64 `json:"job_s,omitempty"`
	Outputs    int     `json:"outputs,omitempty"`
	OutputUnit string  `json:"unit,omitempty"`
}

// PresetSourceInternal drives the in-process API benchmark loop in
// runner.go (real chat completions through the router, or a short speech
// request when the model only speaks). PresetSourceBenchy shells out to
// `uvx llama-benchy` against the same router. Empty defaults to internal
// so older preset definitions stay valid.
const (
	PresetSourceInternal   = "internal"
	PresetSourceBenchy     = "benchy"
	PresetSourceCapability = "capability"
)

// Preset defines benchmark parameters.
type Preset struct {
	Name         string
	Label        string
	Description  string
	Source       string // "" | "internal" | "benchy" | "capability"
	PromptTokens []int
	GenTokens    int
	Repetitions  int
	Concurrency  []int // benchy only; defaults to [1] if empty

	// PromptStyle selects the instruction wrapped around the passage.
	// Zero value is PromptStyleAnalyze, so an existing preset keeps the
	// workload it has always had and no stored result is invalidated.
	PromptStyle PromptStyle

	// Hidden keeps a preset out of the pickers. Autotune's presets are
	// hidden: they exist to be comparable across its own stages, not to
	// be chosen from a list, and they would only add noise to one.
	Hidden bool

	// Capability presets only (Source == PresetSourceCapability).
	// EvalMode names the evaluation the cell runs; EvalTasks and
	// EvalChunks are the run limits (0 = full run). Performance presets
	// leave all three zero.
	EvalMode   evaluate.Mode
	EvalTasks  int
	EvalChunks int
}

// EffectiveSource returns the dispatch key, defaulting empty → internal.
func (p Preset) EffectiveSource() string {
	if p.Source == "" {
		return PresetSourceInternal
	}
	return p.Source
}

// Presets returns the available benchmark presets.
func Presets() []Preset {
	return []Preset{
		{
			Name:         "internal-quick",
			Label:        "internal-quick — 1 rep, 256-token prompt (~10s)",
			Description:  "Single end-to-end request with a 256-token prompt and 128 generated tokens. Sanity check that the model loads and runs.",
			Source:       PresetSourceInternal,
			PromptTokens: []int{256}, GenTokens: 128, Repetitions: 1,
		},
		{
			Name:         "internal-standard",
			Label:        "internal-standard — 3 reps × 3 prompt sizes (~1 min)",
			Description:  "Three repetitions of end-to-end requests at 128, 512, and 2048-token prompts (128 gen tokens each).",
			Source:       PresetSourceInternal,
			PromptTokens: []int{128, 512, 2048}, GenTokens: 128, Repetitions: 3,
		},
		{
			Name:         "internal-echo",
			Label:        "internal-echo — 3 reps × 2048-token prompt, 512 gen, recall workload (~2 min)",
			Description:  "Three runs of a 2048-token prompt that the model must repeat word for word, 512 generated tokens. N-gram speculative decoding helps here. Compare with internal-standard.",
			Source:       PresetSourceInternal,
			PromptTokens: []int{2048}, GenTokens: 512, Repetitions: 3,
			PromptStyle: PromptStyleEcho,
		},
		{
			Name:         "autoconfig-check",
			Label:        "autoconfig-check — 1 rep, 2048-token prompt (~15s)",
			Description:  "Autoconfigure test load: one request with a prompt longer than the default prompt batch, 64 generated tokens. Checks that the settings load and run. Hidden from the pickers.",
			Source:       PresetSourceInternal,
			PromptTokens: []int{2048}, GenTokens: 64, Repetitions: 1,
			Hidden: true,
		},
		{
			Name:         "autotune-chat",
			Label:        "autotune-chat — 3 reps, 512 and 4096-token prompts (~1 min)",
			Description:  "Autotune chat workload: a short prompt for response time, a long one for prompt speed, 256 generated tokens of new text. Hidden from the pickers.",
			Source:       PresetSourceInternal,
			PromptTokens: []int{512, 4096}, GenTokens: 256, Repetitions: 3,
			Hidden: true,
		},
		{
			Name:         "autotune-code",
			Label:        "autotune-code — 3 reps × 1536-token prompt, code edit (~2 min)",
			Description:  "Autotune coding workload: a source file returned with small edits, 512 generated tokens. Most of the answer repeats the prompt. Hidden from the pickers.",
			Source:       PresetSourceInternal,
			PromptTokens: []int{1536}, GenTokens: 512, Repetitions: 3,
			PromptStyle: PromptStyleCode,
			Hidden:      true,
		},
		{
			Name:         "internal-thorough",
			Label:        "internal-thorough — 5 reps × 4 prompt sizes up to 8K (~5 min)",
			Description:  "Five repetitions at 128 / 512 / 2048 / 8192-token prompts with 256 generated tokens each. Stresses long-context performance.",
			Source:       PresetSourceInternal,
			PromptTokens: []int{128, 512, 2048, 8192}, GenTokens: 256, Repetitions: 5,
		},
		{
			Name:         "internal-long-ctx",
			Label:        "internal-long-ctx — 1 rep, 32K prompt / 512 gen",
			Description:  "Single 32768-token prompt with 512 generated tokens. Stresses KV cache, flash-attention, and KV quantization on a long context.",
			Source:       PresetSourceInternal,
			PromptTokens: []int{32768}, GenTokens: 512, Repetitions: 1,
		},
		{
			Name:         "internal-long-ctx-thorough",
			Label:        "internal-long-ctx-thorough — 3 reps × 4 prompt sizes 8K–64K (~20 min)",
			Description:  "Three runs at 8192 / 16384 / 32768 / 65536-token prompts, 512 generated tokens each. Shows how prefill scales with context. Real prompts are 10-25% shorter. Needs 64K context.",
			Source:       PresetSourceInternal,
			PromptTokens: []int{8192, 16384, 32768, 65536}, GenTokens: 512, Repetitions: 3,
		},
		{
			Name:         "benchy-quick",
			Label:        "benchy-quick — 1 rep, 512 prompt / 32 gen via llama-benchy (~10s)",
			Description:  "Single-shot llama-benchy run against the model's server. Smoke test for the API path; works with sharded GGUFs.",
			Source:       PresetSourceBenchy,
			PromptTokens: []int{512}, GenTokens: 32, Repetitions: 1, Concurrency: []int{1},
		},
		{
			Name:         "benchy-standard",
			Label:        "benchy-standard — 3 reps, 2048 prompt / 128 gen via llama-benchy (~1 min)",
			Description:  "Three-run llama-benchy benchmark at 2048-token prompts. Replaces the legacy llama-bench raw inference test for sharded models.",
			Source:       PresetSourceBenchy,
			PromptTokens: []int{2048}, GenTokens: 128, Repetitions: 3, Concurrency: []int{1},
		},
		{
			Name:         "benchy-concurrency",
			Label:        "benchy-concurrency — 2048 prompt / 128 gen at 1, 4 and 8 requests at once via llama-benchy (~3 min)",
			Description:  "Total generation speed when several requests run at the same time. Engines built for many users (Radiance) gain the most; a llama.cpp model with one slot answers them one after another.",
			Source:       PresetSourceBenchy,
			PromptTokens: []int{2048}, GenTokens: 128, Repetitions: 3, Concurrency: []int{1, 4, 8},
		},
		// Capability presets run llama-perplexity directly against the
		// model (no router), all at the fixed evaluation context of
		// 512 tokens — the perplexity chunk size, and the context
		// llama.cpp's published wikitext figures use. That fixed context
		// is what makes "all chunks" / "all tasks" a defined quantity
		// for the full variants.
		{
			Name:        "perplexity-quick",
			Label:       "perplexity-quick — 100 chunks of wikitext-2 (~2-5 min/model)",
			Description: "Perplexity on the first 100 chunks of wikitext-2 at a 512-token context. Lower is better. The inference server is offline while it runs.",
			Source:      PresetSourceCapability,
			EvalMode:    evaluate.ModePerplexity,
			EvalChunks:  100,
		},
		{
			Name:        "perplexity-full",
			Label:       "perplexity-full — all ~650 chunks of wikitext-2 (~15-40 min/model)",
			Description: "Perplexity on the whole wikitext-2 test set (about 650 chunks). Comparable to the llama.cpp figures. The inference server is offline while it runs.",
			Source:      PresetSourceCapability,
			EvalMode:    evaluate.ModePerplexity,
			EvalChunks:  0,
		},
		{
			Name:        "kl-divergence-quick",
			Label:       "kl-divergence-quick — 100 chunks vs the reference quant (~2-5 min/model)",
			Description: "KL divergence from the reference model on the first 100 chunks of wikitext-2. 0: identical. Reference: the largest installed quant of the repo; its logits are cached. Server offline while it runs.",
			Source:      PresetSourceCapability,
			EvalMode:    evaluate.ModeKLDiv,
			EvalChunks:  100,
		},
		{
			Name:        "kl-divergence-full",
			Label:       "kl-divergence-full — all ~650 chunks vs the reference quant (~15-40 min/model; base is tens of GiB for large-vocab models)",
			Description: "KL divergence from the reference model on the whole wikitext-2 test set. The reference base is tens of GiB, so a disk check runs first. Server offline while it runs.",
			Source:      PresetSourceCapability,
			EvalMode:    evaluate.ModeKLDiv,
			EvalChunks:  0,
		},
		{
			Name:        "hellaswag-quick",
			Label:       "hellaswag-quick — 400 HellaSwag tasks (~1-5 min/model)",
			Description: "HellaSwag accuracy on 400 tasks, prepared as llama.cpp does, so scores match published ones. The inference server is offline while it runs.",
			Source:      PresetSourceCapability,
			EvalMode:    evaluate.ModeHellaSwag,
			EvalTasks:   400,
		},
		{
			Name:        "hellaswag-full",
			Label:       "hellaswag-full — all ~10K HellaSwag tasks (~1-3 h/model)",
			Description: "HellaSwag accuracy on the full validation set (about 10K tasks). The publishable number. The inference server is offline while it runs.",
			Source:      PresetSourceCapability,
			EvalMode:    evaluate.ModeHellaSwag,
			EvalTasks:   0,
		},
		{
			Name:        "winogrande-quick",
			Label:       "winogrande-quick — 400 Winogrande tasks (~1-3 min/model)",
			Description: "Winogrande accuracy on 400 tasks of the debiased set: the share of sentences with the right referent. The inference server is offline while it runs.",
			Source:      PresetSourceCapability,
			EvalMode:    evaluate.ModeWinogrande,
			EvalTasks:   400,
		},
		{
			Name:        "winogrande-full",
			Label:       "winogrande-full — all ~1.2K Winogrande tasks (~5-15 min/model)",
			Description: "Winogrande accuracy on the whole debiased set (about 1.2K tasks). The publishable number. The inference server is offline while it runs.",
			Source:      PresetSourceCapability,
			EvalMode:    evaluate.ModeWinogrande,
			EvalTasks:   0,
		},
	}
}

// presetAliases maps the pre-rename preset names (used by data persisted
// before the internal-* / benchy-* split) onto their current equivalents,
// so old runs render and re-runs find the right preset.
var presetAliases = map[string]string{
	"quick":    "internal-quick",
	"standard": "internal-standard",
	"thorough": "internal-thorough",
}

// VisiblePresets returns the presets a user may choose from: everything
// except autotune's own, which are comparable within an autotune run and
// would only clutter a picker. GetPreset still resolves them, so a stored
// result or a running job finds its preset either way.
func VisiblePresets() []Preset {
	all := Presets()
	out := make([]Preset, 0, len(all))
	for _, p := range all {
		if !p.Hidden {
			out = append(out, p)
		}
	}
	return out
}

// GetPreset returns a preset by name, falling back to "internal-standard".
func GetPreset(name string) Preset {
	if alias, ok := presetAliases[name]; ok {
		name = alias
	}
	for _, p := range Presets() {
		if p.Name == name {
			return p
		}
	}
	return Presets()[1] // internal-standard
}

// EffectiveBuild returns the run's Build snapshot, falling back to a
// minimal snapshot synthesized from the legacy flat fields when the run
// was persisted before BuildSnapshot existed.
func (r *BenchmarkRun) EffectiveBuild() BuildSnapshot {
	if r.Build.ID != "" || r.Build.GitRef != "" {
		return r.Build
	}
	return BuildSnapshot{
		ID:      r.BuildID,
		GitRef:  r.BuildRef,
		Profile: r.BuildProfile,
		Vendor:  r.BuildProfile,
	}
}

// GPUSnapshotsFromMetrics converts monitor metrics to GPU snapshots.
func GPUSnapshotsFromMetrics(m monitor.Metrics) []GPUSnapshot {
	snaps := make([]GPUSnapshot, len(m.GPU))
	for i, g := range m.GPU {
		snaps[i] = GPUSnapshot{
			Index:        g.Index,
			Name:         g.Name,
			VRAMTotalMiB: g.VRAMTotalMiB,
			PCIe:         g.PCIe.Label(),
		}
	}
	return snaps
}

// BuildResolver resolves a build ID to its full snapshot. Implemented by
// the api layer over *builder.Builder; passed in so the benchmark
// package doesn't import builder directly.
//
// A nil resolver, or one that returns the zero value, signals "not
// known" — the migration falls back to the legacy flat fields.
type BuildResolver func(buildID string) BuildSnapshot

// Store manages benchmark persistence and timing samples.
type Store struct {
	mu       sync.RWMutex
	dataDir  string
	runs     []BenchmarkRun
	jobs     []BenchmarkJob
	resolver BuildResolver

	// readOnly, when set, is why benchmarks.json must not be written: it
	// could not be read, matched neither known layout, or came from a newer
	// build. Benchmark history cannot be rebuilt by rescanning, so the file
	// is left exactly as found. Actions a user starts (a new job, an edit,
	// a delete) are refused up front; persist() refuses as the backstop.
	readOnly string

	timingsMu sync.RWMutex
	timings   map[timingKey][]TimingSample // engine and model → ring buffer
}

const maxTimingSamples = 1000

// schemaVersion is the on-disk envelope version this build writes. v1
// was a bare JSON array of runs; v2 wraps them with a jobs list; v3
// flags runs whose recorded config was never actually applied; v4
// renames size_gb → size_gib and vram_total_mb → vram_total_mib (the
// values were always binary units — the old names were wrong); v5 adds
// the config profile and GPU placement to the config snapshot (new
// fields only, no migration); v6 lets a job's cells measure copies of
// saved profiles (new fields only — but a v5 build would ignore them and
// measure the current settings under the profile's name, so it must open
// a v6 file read-only).
const schemaVersion = 6

// benchmarkFile is the v2 envelope. v1 files are detected by an
// unmarshal failure into this shape and a successful retry as []BenchmarkRun.
type benchmarkFile struct {
	Version int            `json:"version"`
	Jobs    []BenchmarkJob `json:"jobs"`
	Runs    []BenchmarkRun `json:"runs"`
}

// markUnverifiedConfigs is the v2→v3 migration. Before v3, a job's
// ConfigOverrides were merged into each run's recorded ConfigSnapshot
// but never applied to llama-server — the cell benchmarked the model's
// saved config while reporting the overridden one. The throughput
// numbers are real; the config they are attributed to is not.
//
// We cannot recover what actually ran, so flag every run belonging to a
// job that declared overrides and let the UI say so.
//
// Known gap: runs whose job was deleted before this upgrade were
// re-parented to the synthetic Ad-Hoc job, which has no Overrides, so
// they cannot be identified here and stay unflagged. They are also
// indistinguishable from genuine ad-hoc runs, whose recorded config was
// always accurate — flagging the whole Ad-Hoc job would mislabel those
// instead. Affected runs are limited to pre-v3 override jobs the user
// deleted while keeping results.
func markUnverifiedConfigs(jobs []BenchmarkJob, runs []BenchmarkRun) bool {
	overridden := make(map[string]bool, len(jobs))
	for _, j := range jobs {
		if j.Overrides != nil {
			overridden[j.ID] = true
		}
	}
	if len(overridden) == 0 {
		return false
	}
	changed := false
	for i := range runs {
		if overridden[runs[i].JobID] && !runs[i].ConfigUnverified {
			runs[i].ConfigUnverified = true
			changed = true
		}
	}
	return changed
}

// NewStore creates a store and loads persisted benchmarks. resolver may
// be nil; if provided, the v1→v2 migration uses it to backfill Build
// snapshots for runs whose build still exists in the builder.
func NewStore(dataDir string, resolver BuildResolver) *Store {
	s := &Store{
		dataDir:  dataDir,
		resolver: resolver,
		timings:  make(map[timingKey][]TimingSample),
	}
	s.load()
	return s
}

// List returns all benchmark runs, newest first.
func (s *Store) List() []BenchmarkRun {
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := make([]BenchmarkRun, len(s.runs))
	copy(out, s.runs)
	sort.Slice(out, func(i, j int) bool {
		return out[i].CreatedAt.After(out[j].CreatedAt)
	})
	return out
}

// Get returns a benchmark run by ID.
func (s *Store) Get(id string) (*BenchmarkRun, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	for i := range s.runs {
		if s.runs[i].ID == id {
			run := s.runs[i]
			return &run, nil
		}
	}
	return nil, fmt.Errorf("benchmark not found: %s", id)
}

// ErrStoreReadOnly is matched by errors.Is on every refusal from a
// read-only store. The error text itself is the plain-language reason.
var ErrStoreReadOnly = errors.New("benchmark history is read-only")

// ErrSaveFailed is matched by errors.Is when writing benchmarks.json
// failed. The change it belonged to has been undone in memory.
var ErrSaveFailed = errors.New("benchmark history could not be saved")

// ReadOnlyReason returns why the store refuses to save, or "" when it is
// writable.
func (s *Store) ReadOnlyReason() string {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.readOnly
}

// Writable returns an error when the store must not be changed. The job
// queue checks it before starting a job, because a job's runs would be
// recorded in memory only and lost at the next restart.
func (s *Store) Writable() error {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.writableLocked()
}

func (s *Store) writableLocked() error {
	return readonly.Check(s.readOnly, ErrStoreReadOnly)
}

// Save adds or updates a benchmark run. Runs with no JobID are assigned
// to the synthetic Ad-Hoc Runs job so the "every run belongs to a job"
// invariant holds across the existing single-run code path.
func (s *Store) Save(run BenchmarkRun) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if run.JobID == "" {
		run.JobID = AdhocJobID
		if !s.hasJobLocked(AdhocJobID) {
			s.jobs = append(s.jobs, newAdhocJob(run.CreatedAt))
		}
	}
	for i := range s.runs {
		if s.runs[i].ID == run.ID {
			s.runs[i] = run
			s.persist()
			return
		}
	}
	s.runs = append(s.runs, run)
	s.persist()
}

// Delete removes a benchmark run.
func (s *Store) Delete(id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.writableLocked(); err != nil {
		return err
	}
	for i := range s.runs {
		if s.runs[i].ID == id {
			prevJobs, prevRuns := s.snapshotLocked()
			s.runs = append(s.runs[:i], s.runs[i+1:]...)
			return s.commitLocked(prevJobs, prevRuns)
		}
	}
	return fmt.Errorf("benchmark not found: %s", id)
}

// ListJobs returns all jobs, newest CreatedAt first. The synthetic
// AdhocJobID always sorts last, regardless of timestamp, so the user's
// real batch jobs surface above their history.
func (s *Store) ListJobs() []BenchmarkJob {
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := make([]BenchmarkJob, len(s.jobs))
	for i := range s.jobs {
		out[i] = s.jobs[i].clone()
	}
	sort.SliceStable(out, func(i, j int) bool {
		if (out[i].ID == AdhocJobID) != (out[j].ID == AdhocJobID) {
			return out[j].ID == AdhocJobID
		}
		return out[i].CreatedAt.After(out[j].CreatedAt)
	})
	return out
}

// GetJob returns a job by ID.
func (s *Store) GetJob(id string) (*BenchmarkJob, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	for i := range s.jobs {
		if s.jobs[i].ID == id {
			job := s.jobs[i].clone()
			return &job, nil
		}
	}
	return nil, fmt.Errorf("job not found: %s", id)
}

// clone returns a copy of the job that shares no cells with it. A running
// job keeps writing its cells' status, so the store keeps its own copy,
// and callers get theirs.
func (j BenchmarkJob) clone() BenchmarkJob {
	j.Cells = slices.Clone(j.Cells)
	return j
}

// SaveJob adds or updates a job.
func (s *Store) SaveJob(job BenchmarkJob) {
	job = job.clone()
	s.mu.Lock()
	defer s.mu.Unlock()
	for i := range s.jobs {
		if s.jobs[i].ID == job.ID {
			s.jobs[i] = job
			s.persist()
			return
		}
	}
	s.jobs = append(s.jobs, job)
	s.persist()
}

// DeleteJob removes a job. The disposition controls what happens to its
// runs: DeleteCascade removes them with the job; DeleteOrphan reassigns
// them to the AdhocJobID. Deleting AdhocJobID itself is rejected — it's
// the migration target and the home of the existing single-run path.
func (s *Store) DeleteJob(id string, disposition DeleteDisposition) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.writableLocked(); err != nil {
		return err
	}
	prevJobs, prevRuns := s.snapshotLocked()
	if err := s.deleteJobLocked(id, disposition); err != nil {
		return err
	}
	return s.commitLocked(prevJobs, prevRuns)
}

// DeleteJobs removes several jobs with one write of benchmarks.json,
// rather than one write per job. It returns the IDs it deleted; an ID
// that cannot be deleted (the Ad-Hoc job, or one that no longer exists)
// is reported in skipped with the reason, and does not stop the rest.
func (s *Store) DeleteJobs(ids []string, disposition DeleteDisposition) (deleted []string, skipped map[string]string, err error) {
	if disposition != DeleteCascade && disposition != DeleteOrphan {
		return nil, nil, fmt.Errorf("unknown disposition: %q (want %q or %q)", disposition, DeleteCascade, DeleteOrphan)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.writableLocked(); err != nil {
		return nil, nil, err
	}
	prevJobs, prevRuns := s.snapshotLocked()
	skipped = map[string]string{}
	for _, id := range ids {
		if err := s.deleteJobLocked(id, disposition); err != nil {
			skipped[id] = err.Error()
			continue
		}
		deleted = append(deleted, id)
	}
	if len(deleted) > 0 {
		if err := s.commitLocked(prevJobs, prevRuns); err != nil {
			return nil, nil, err
		}
	}
	return deleted, skipped, nil
}

// deleteJobLocked removes one job and handles its runs, without
// writing the file. Callers hold s.mu and persist afterwards.
func (s *Store) deleteJobLocked(id string, disposition DeleteDisposition) error {
	if id == AdhocJobID {
		return fmt.Errorf("cannot delete the synthetic %q job", AdhocJobID)
	}
	idx := -1
	for i := range s.jobs {
		if s.jobs[i].ID == id {
			idx = i
			break
		}
	}
	if idx == -1 {
		return fmt.Errorf("job not found: %s", id)
	}
	switch disposition {
	case DeleteCascade:
		filtered := s.runs[:0]
		for _, r := range s.runs {
			if r.JobID != id {
				filtered = append(filtered, r)
			}
		}
		s.runs = filtered
	case DeleteOrphan:
		if !s.hasJobLocked(AdhocJobID) {
			s.jobs = append(s.jobs, newAdhocJob(time.Now()))
		}
		for i := range s.runs {
			if s.runs[i].JobID == id {
				s.runs[i].JobID = AdhocJobID
			}
		}
	default:
		return fmt.Errorf("unknown disposition: %q (want %q or %q)", disposition, DeleteCascade, DeleteOrphan)
	}
	s.jobs = append(s.jobs[:idx], s.jobs[idx+1:]...)
	return nil
}

// UpdateJobDefinition replaces a job's editable fields (name/description/
// matrix/overrides) and rebuilds its cell list. Cells whose (model, build,
// preset) coordinate still exists in the new matrix AND were already
// completed are carried over with their run intact; everything else
// starts fresh as pending. Runs no longer reachable from any cell are
// orphaned to the Ad-Hoc job so the user keeps the history. The caller
// must Submit the returned job to actually re-run it.
//
// Refuses to edit the synthetic adhoc job. Does not check whether the
// queue is busy — that's the JobQueue's responsibility on Submit.
// JobDefinition is the editable part of a job. Grouped into a struct
// because the positional form had grown to seven parameters and adding
// sweeps would have made eight.
type JobDefinition struct {
	Name        string
	Description string
	ModelIDs    []string
	BuildIDs    []string
	Presets     []string
	Overrides   *ConfigOverrides
	Sweeps      []SweepAxis
	KLReference string
	// Starts and Profiles are the job's starting points and its copies
	// of the profiles they name (see BenchmarkJob).
	Starts   map[string][]string
	Profiles []JobProfile
}

// cellIdentity keys a cell for match-up across an edit. Sweep values are
// part of the identity: without them, editing a swept job would match a
// completed cell to a different sweep point and report its result under
// the wrong configuration.
type cellIdentity struct {
	Model, Build, Preset string
	Sweep                string
	Overrides            string
	// Profile is the saved profile the cell measures ("" = current
	// settings), and ProfileConfig the settings of the job's copy of it.
	// With the settings in the identity, an edit after the profile
	// changed runs that profile's cells again, while the cells of an
	// unchanged profile keep their results.
	Profile       string
	ProfileConfig string
}

// overrideKey renders a job's fixed overrides into the cell identity.
// Without it, editing a single-value parameter (which lands in Overrides
// rather than Sweeps) leaves every completed cell matching, so results
// measured at the old value are carried forward and re-attributed to the
// new one. Harmless while overrides did nothing; not anymore.
func overrideKey(o *ConfigOverrides) string {
	if o == nil {
		return ""
	}
	b, err := json.Marshal(o)
	if err != nil {
		return ""
	}
	// Every field is omitempty, so an all-nil struct marshals to "{}".
	// That must key the same as nil: they mean the same thing, and
	// differing would drop every completed cell to pending and re-parent
	// its runs to Ad-Hoc on an unrelated edit.
	if string(b) == "{}" {
		return ""
	}
	return string(b)
}

func identify(c JobCell) cellIdentity {
	names := make([]string, 0, len(c.SweepValues))
	for k := range c.SweepValues {
		names = append(names, k)
	}
	sort.Strings(names)
	var b strings.Builder
	for _, n := range names {
		fmt.Fprintf(&b, "%s=%s;", n, c.SweepValues[n])
	}
	return cellIdentity{Model: c.ModelID, Build: c.BuildID, Preset: c.Preset, Sweep: b.String(), Profile: c.Profile}
}

// identifyIn keys a cell within a job, folding in that job's fixed
// overrides so a changed override invalidates prior results.
func identifyIn(c JobCell, o *ConfigOverrides) cellIdentity {
	id := identify(c)
	id.Overrides = overrideKey(o)
	return id
}

// keepUnchangedCopies returns the new profile copies, except that a copy
// whose settings match the job's previous copy keeps the previous one,
// so the time it was copied still says when those settings were taken.
func keepUnchangedCopies(prev, next []JobProfile) []JobProfile {
	old := BenchmarkJob{Profiles: prev}
	out := make([]JobProfile, len(next))
	for i, p := range next {
		out[i] = p
		if o := old.findProfile(p.ModelID, p.Name); o != nil && profileConfigKey(o) == profileConfigKey(&p) {
			out[i] = *o
		}
	}
	return out
}

// profileConfigKey renders a profile copy's settings for comparison.
func profileConfigKey(p *JobProfile) string {
	b, err := json.Marshal(p.Config)
	if err != nil {
		return ""
	}
	return string(b)
}

// identifyWithProfiles is identifyIn plus the settings of the job's copy
// of the cell's profile.
func identifyWithProfiles(c JobCell, o *ConfigOverrides, profiles []JobProfile) cellIdentity {
	id := identifyIn(c, o)
	if c.Profile == "" {
		return id
	}
	job := BenchmarkJob{Profiles: profiles}
	if p := job.findProfile(c.ModelID, c.Profile); p != nil {
		id.ProfileConfig = profileConfigKey(p)
	}
	return id
}

func (s *Store) UpdateJobDefinition(id string, def JobDefinition) (*BenchmarkJob, error) {
	name, description := def.Name, def.Description
	modelIDs, buildIDs, presets := def.ModelIDs, def.BuildIDs, def.Presets
	overrides := def.Overrides
	klReference := def.KLReference
	if id == AdhocJobID {
		return nil, fmt.Errorf("cannot edit the synthetic %q job", AdhocJobID)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.writableLocked(); err != nil {
		return nil, err
	}

	idx := -1
	for i := range s.jobs {
		if s.jobs[i].ID == id {
			idx = i
			break
		}
	}
	if idx == -1 {
		return nil, fmt.Errorf("job not found: %s", id)
	}
	job := s.jobs[idx]
	prevJobs, prevRuns := s.snapshotLocked()

	prev := make(map[cellIdentity]JobCell, len(job.Cells))
	for _, c := range job.Cells {
		prev[identifyWithProfiles(c, job.Overrides, job.Profiles)] = c
	}

	newCells := ExpandCellsWithStarts(modelIDs, def.Starts, buildIDs, presets, def.Sweeps)
	keptRuns := make(map[string]bool)
	for i := range newCells {
		k := identifyWithProfiles(newCells[i], overrides, def.Profiles)
		if old, ok := prev[k]; ok && old.Status == CellStatusCompleted {
			newCells[i] = old
			if old.BenchmarkRunID != "" {
				keptRuns[old.BenchmarkRunID] = true
			}
		}
	}

	// Anything previously linked to this job that didn't survive into a
	// kept cell becomes adhoc, preserving the run history.
	orphaned := false
	for i := range s.runs {
		if s.runs[i].JobID != id || keptRuns[s.runs[i].ID] {
			continue
		}
		s.runs[i].JobID = AdhocJobID
		orphaned = true
	}
	if orphaned && !s.hasJobLocked(AdhocJobID) {
		s.jobs = append(s.jobs, newAdhocJob(time.Now()))
		// hasJobLocked failed because the slice didn't contain an adhoc
		// entry; appending it can move the backing array, so re-find the
		// index of the job we're editing.
		for i := range s.jobs {
			if s.jobs[i].ID == id {
				idx = i
				break
			}
		}
	}

	job.Name = name
	job.Description = description
	job.ModelIDs = modelIDs
	job.BuildIDs = buildIDs
	job.Presets = presets
	job.Overrides = overrides
	job.Sweeps = def.Sweeps
	job.KLReference = klReference
	job.Starts = def.Starts
	job.Profiles = keepUnchangedCopies(job.Profiles, def.Profiles)
	job.Cells = newCells
	job.Status = JobStatusPending
	job.StartedAt = time.Time{}
	job.FinishedAt = time.Time{}
	s.jobs[idx] = job

	if err := s.commitLocked(prevJobs, prevRuns); err != nil {
		return nil, err
	}
	out := job
	return &out, nil
}

// RunsForJob returns all runs belonging to the given job, newest first.
func (s *Store) RunsForJob(jobID string) []BenchmarkRun {
	s.mu.RLock()
	defer s.mu.RUnlock()
	var out []BenchmarkRun
	for _, r := range s.runs {
		if r.JobID == jobID {
			out = append(out, r)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].CreatedAt.After(out[j].CreatedAt) })
	return out
}

// RunCountsByJob returns how many runs each job holds, keyed by job ID,
// in one pass rather than one RunsForJob copy per job.
func (s *Store) RunCountsByJob() map[string]int {
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := make(map[string]int)
	for _, r := range s.runs {
		out[r.JobID]++
	}
	return out
}

// EngineRouter is the Engine of a sample that llama-server's router
// served.
const EngineRouter = "router"

// timingKey names one Live Performance row: the same model name served
// by two engines is two rows.
type timingKey struct {
	Engine  string
	ModelID string
}

// RecordTiming adds a passive timing sample.
func (s *Store) RecordTiming(sample TimingSample) {
	if sample.Engine == "" {
		sample.Engine = EngineRouter
	}
	k := timingKey{sample.Engine, sample.ModelID}
	s.timingsMu.Lock()
	defer s.timingsMu.Unlock()
	samples := s.timings[k]
	samples = append(samples, sample)
	if len(samples) > maxTimingSamples {
		samples = samples[len(samples)-maxTimingSamples:]
	}
	s.timings[k] = samples
}

// ClearTimings drops one row's timing samples (one model on one engine;
// an empty engine is the router), so its Live Performance row starts
// again from the next request. It reports whether the row had any.
func (s *Store) ClearTimings(engine, modelID string) bool {
	if engine == "" {
		engine = EngineRouter
	}
	k := timingKey{engine, modelID}
	s.timingsMu.Lock()
	defer s.timingsMu.Unlock()
	_, ok := s.timings[k]
	delete(s.timings, k)
	return ok
}

// Timings returns recent timing samples for a model on every engine,
// oldest first, or for all models newest first when modelID is empty.
func (s *Store) Timings(modelID string) []TimingSample {
	s.timingsMu.RLock()
	defer s.timingsMu.RUnlock()
	var all []TimingSample
	for k, samples := range s.timings {
		if modelID == "" || k.ModelID == modelID {
			all = append(all, samples...)
		}
	}
	if modelID != "" {
		slices.SortStableFunc(all, func(a, b TimingSample) int { return a.Timestamp.Compare(b.Timestamp) })
		return all
	}
	slices.SortFunc(all, func(a, b TimingSample) int { return b.Timestamp.Compare(a.Timestamp) })
	return all
}

// TimingSummary returns aggregated timing stats per model.
// promptBuckets groups observed requests by prompt length. Prompt
// processing throughput rises steeply with prompt size — a 72-token
// prefill cannot reach the rate of a 6000-token one on any hardware,
// because fixed per-request overhead dominates — so a single headline
// number moves whenever the traffic mix moves, independently of how
// fast the server actually is.
var promptBuckets = []struct {
	Label string
	Min   int // inclusive
	Max   int // exclusive; 0 = no upper bound
}{
	{"<512", 0, 512},
	{"512–2k", 512, 2048},
	{"2k–8k", 2048, 8192},
	{"8k+", 8192, 0},
}

// TimingSummary aggregates passive timing samples per model.
//
// Rates are token-weighted (total tokens / total time), not a mean of
// per-request rates. Averaging rates gave a 72-token request the same
// weight as a 6000-token one, so the figure tracked how many short
// requests happened to be in the window rather than how fast the server
// was: an observed window of 14 requests, 11 of them sub-200-token
// cache-hit continuations, averaged 351 t/s while the same server
// measured 2400+ t/s on 6k prompts.
func (s *Store) TimingSummary() []TimingModelSummary {
	s.timingsMu.RLock()
	defer s.timingsMu.RUnlock()

	var out []TimingModelSummary
	for k, samples := range s.timings {
		if len(samples) == 0 {
			continue
		}
		sum := newTimingAgg()
		buckets := make([]*timingAgg, len(promptBuckets))
		for i := range buckets {
			buckets[i] = newTimingAgg()
		}

		minTok, maxTok := 0, 0
		var cache cacheAgg
		for i, t := range samples {
			sum.add(t)
			cache.add(t)
			if b := bucketFor(t.PromptTokens); b >= 0 {
				buckets[b].add(t)
			}
			if i == 0 || t.PromptTokens < minTok {
				minTok = t.PromptTokens
			}
			if t.PromptTokens > maxTok {
				maxTok = t.PromptTokens
			}
		}

		if jobs := jobSummary(samples); jobs.JobCount > 0 {
			jobs.Engine, jobs.ModelID = k.Engine, k.ModelID
			out = append(out, jobs)
			continue
		}
		m := TimingModelSummary{
			Engine:             k.Engine,
			ModelID:            k.ModelID,
			Count:              len(samples),
			AvgGenTokPerSec:    sum.genRate(),
			AvgPromptTokPerSec: sum.promptRate(),
			MinPromptTokens:    minTok,
			MaxPromptTokens:    maxTok,
			CacheShare:         cache.share(),
			CacheHits:          cache.hits,
			CacheCounted:       cache.counted,
		}
		for i, b := range promptBuckets {
			if buckets[i].count == 0 {
				continue
			}
			m.Buckets = append(m.Buckets, TimingBucket{
				Label:              b.Label,
				Count:              buckets[i].count,
				AvgPromptTokPerSec: buckets[i].promptRate(),
				AvgGenTokPerSec:    buckets[i].genRate(),
			})
		}
		out = append(out, m)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].ModelID != out[j].ModelID {
			return out[i].ModelID < out[j].ModelID
		}
		return out[i].Engine < out[j].Engine
	})
	return out
}

// jobSummary sums a row of generation job samples: the job count, the
// unit of the newest, and the seconds per output over all of them. A row
// without job samples gives a zero JobCount.
func jobSummary(samples []TimingSample) TimingModelSummary {
	var m TimingModelSummary
	var secs float64
	outputs := 0
	for _, t := range samples {
		if t.OutputUnit == "" {
			continue
		}
		m.JobCount++
		m.OutputUnit = t.OutputUnit
		secs += t.JobSeconds
		outputs += t.Outputs
	}
	m.Count = m.JobCount
	if outputs > 0 {
		m.SecondsPerOutput = secs / float64(outputs)
	}
	return m
}

func bucketFor(promptTokens int) int {
	for i, b := range promptBuckets {
		if promptTokens >= b.Min && (b.Max == 0 || promptTokens < b.Max) {
			return i
		}
	}
	return -1
}

// timingAgg accumulates tokens and the time they took, reconstructing
// each sample's duration from its recorded rate. Summing durations and
// tokens separately is what makes the result token-weighted.
type timingAgg struct {
	count                   int
	promptTokens, genTokens float64
	promptSecs, genSecs     float64
}

func newTimingAgg() *timingAgg { return &timingAgg{} }

func (a *timingAgg) add(t TimingSample) {
	a.count++
	if t.PromptTokPerSec > 0 && t.PromptTokens > 0 {
		a.promptTokens += float64(t.PromptTokens)
		a.promptSecs += float64(t.PromptTokens) / t.PromptTokPerSec
	}
	if t.GenTokPerSec > 0 && t.GenTokens > 0 {
		a.genTokens += float64(t.GenTokens)
		a.genSecs += float64(t.GenTokens) / t.GenTokPerSec
	}
}

func (a *timingAgg) promptRate() float64 {
	if a.promptSecs == 0 {
		return 0
	}
	return a.promptTokens / a.promptSecs
}

func (a *timingAgg) genRate() float64 {
	if a.genSecs == 0 {
		return 0
	}
	return a.genTokens / a.genSecs
}

// cacheAgg sums the prompt cache use of the samples that report it.
type cacheAgg struct {
	counted, hits     int
	cached, processed int
}

func (a *cacheAgg) add(t TimingSample) {
	if t.CacheTokens == nil {
		return
	}
	a.counted++
	if *t.CacheTokens > 0 {
		a.hits++
	}
	a.cached += *t.CacheTokens
	a.processed += t.PromptTokens
}

// share is the part of all prompt tokens that came from the cache.
func (a *cacheAgg) share() float64 {
	if a.cached+a.processed == 0 {
		return 0
	}
	return float64(a.cached) / float64(a.cached+a.processed)
}

// TimingModelSummary is aggregated timing stats for one model.
type TimingModelSummary struct {
	Engine             string  `json:"engine"`
	ModelID            string  `json:"model_id"`
	Count              int     `json:"count"`
	AvgGenTokPerSec    float64 `json:"avg_gen_tok_per_sec"`
	AvgPromptTokPerSec float64 `json:"avg_prompt_tok_per_sec"`
	// Prompt-length range the rates were observed over, so a headline
	// figure can't be mistaken for a hardware measurement.
	MinPromptTokens int            `json:"min_prompt_tokens"`
	MaxPromptTokens int            `json:"max_prompt_tokens"`
	Buckets         []TimingBucket `json:"buckets,omitempty"`
	// Prompt cache use, over the CacheCounted requests that reported it
	// (0 when none did): CacheShare is the part of all prompt tokens that
	// came from the cache (0–1), CacheHits the requests that reused some.
	// A conversation's first request always misses, so CacheHits says why
	// a share is lower than the later turns alone would give.
	CacheShare   float64 `json:"cache_share"`
	CacheHits    int     `json:"cache_hits"`
	CacheCounted int     `json:"cache_counted"`
	// A row of generation jobs has these instead of token rates: the
	// number of successful jobs, what they made, and the seconds each
	// output took on average (total job time / total outputs).
	JobCount         int     `json:"job_count,omitempty"`
	OutputUnit       string  `json:"output_unit,omitempty"`
	SecondsPerOutput float64 `json:"seconds_per_output,omitempty"`
}

// CachePercent is CacheShare as a percentage, for display.
func (m TimingModelSummary) CachePercent() float64 { return m.CacheShare * 100 }

// TimingBucket is the same stats restricted to one prompt-length range,
// which is what makes two periods comparable when the traffic mix moved.
type TimingBucket struct {
	Label              string  `json:"label"`
	Count              int     `json:"count"`
	AvgPromptTokPerSec float64 `json:"avg_prompt_tok_per_sec"`
	AvgGenTokPerSec    float64 `json:"avg_gen_tok_per_sec"`
}

func (s *Store) benchmarkPath() string {
	return filepath.Join(s.dataDir, "config", "benchmarks.json")
}

func (s *Store) load() {
	data, err := os.ReadFile(s.benchmarkPath())
	if err != nil {
		if !errors.Is(err, os.ErrNotExist) {
			s.readOnly = readonly.ReadReason("benchmarks.json", "Benchmark history", err)
			slog.Error("failed to read benchmarks; store is read-only", "error", err)
		}
		return
	}

	dirty := false

	// Try v2 envelope first; on failure, fall back to v1 bare array.
	var file benchmarkFile
	if jsonErr := json.Unmarshal(data, &file); jsonErr == nil && file.Version >= 2 {
		s.jobs = file.Jobs
		s.runs = file.Runs
		if file.Version > schemaVersion {
			// Shown as-is, but never rewritten: the migrations below would
			// write this build's layout over the newer one.
			s.readOnly = readonly.NewerReason("benchmarks.json", "Benchmark history", file.Version, schemaVersion)
			slog.Error("benchmarks are from a newer build; store is read-only",
				"version", file.Version, "supported", schemaVersion)
			return
		}
	} else {
		var runs []BenchmarkRun
		if v1Err := json.Unmarshal(data, &runs); v1Err != nil {
			s.readOnly = readonly.ParseReason("benchmarks.json", "Benchmark history", jsonErr)
			slog.Error("failed to load benchmarks (neither v2 envelope nor v1 array); store is read-only",
				"v2_error", jsonErr, "v1_error", v1Err)
			return
		}
		s.runs = runs
		dirty = true // forces a v2 rewrite at end of load
	}

	// Backfill per-size summaries for runs stored before they existed.
	// The raw per-result data already carries prompt_tokens, so this is a
	// pure re-aggregation — no measurement is lost or invented.
	for i := range s.runs {
		r := &s.runs[i]
		if r.Summary != nil && len(r.Summary.PerSize) == 0 && len(r.Results) > 0 {
			r.Summary.PerSize = computePerSize(r.Results)
			dirty = true
		}
	}

	// v3→v4: fold the misnamed legacy unit fields into their renamed
	// successors. Unconditional rather than version-gated — it's
	// idempotent, and pre-v2 files carry no version at all.
	for i := range s.runs {
		r := &s.runs[i]
		if r.SizeGiB == 0 && r.LegacySizeGB != 0 {
			r.SizeGiB = r.LegacySizeGB
			r.LegacySizeGB = 0
			dirty = true
		}
		for gi := range r.GPUs {
			g := &r.GPUs[gi]
			if g.VRAMTotalMiB == 0 && g.LegacyVRAMTotalMB != 0 {
				g.VRAMTotalMiB = g.LegacyVRAMTotalMB
				g.LegacyVRAMTotalMB = 0
				dirty = true
			}
		}
	}

	// v2→v3: flag runs whose config snapshot was never applied. Runs
	// written by v3+ are already correct, so scope this to older files.
	if file.Version < 3 {
		if markUnverifiedConfigs(s.jobs, s.runs) {
			dirty = true
		}
	}

	// Any benchmark still marked running at startup belongs to a previous
	// process that died mid-run — surface it as failed so it's deletable.
	for i := range s.runs {
		if s.runs[i].Status == StatusRunning {
			s.runs[i].Status = StatusFailed
			if s.runs[i].Error == "" {
				s.runs[i].Error = "interrupted: server restarted before benchmark finished"
			}
			dirty = true
		}
	}

	// Same fixup for jobs and any cells caught mid-flight.
	for i := range s.jobs {
		if s.jobs[i].Status != JobStatusRunning {
			continue
		}
		s.jobs[i].Status = JobStatusFailed
		s.jobs[i].FinishedAt = time.Now()
		for ci := range s.jobs[i].Cells {
			c := &s.jobs[i].Cells[ci]
			if c.Status == CellStatusRunning {
				c.Status = CellStatusFailed
				if c.Error == "" {
					c.Error = "interrupted: server restarted before job finished"
				}
			}
		}
		dirty = true
	}

	// Backfill JobID="adhoc" on every run that lacks one and ensure the
	// adhoc pseudo-job exists. Track the earliest run's CreatedAt so the
	// synthesized adhoc job sorts naturally with history.
	var earliest time.Time
	needsAdhoc := false
	for i := range s.runs {
		if s.runs[i].JobID == "" {
			s.runs[i].JobID = AdhocJobID
			needsAdhoc = true
			dirty = true
		}
		if s.runs[i].JobID == AdhocJobID {
			if earliest.IsZero() || s.runs[i].CreatedAt.Before(earliest) {
				earliest = s.runs[i].CreatedAt
			}
		}
	}
	if needsAdhoc && !s.hasJobLocked(AdhocJobID) {
		s.jobs = append(s.jobs, newAdhocJob(earliest))
	}

	// Backfill Build snapshot for runs that pre-date step 3. Try the
	// resolver first (gives full CMake flags / tag / SHA when the build
	// still exists), then fall back to the legacy flat fields.
	for i := range s.runs {
		if s.runs[i].Build.ID != "" || s.runs[i].Build.GitRef != "" {
			continue
		}
		if s.resolver != nil && s.runs[i].BuildID != "" {
			if snap := s.resolver(s.runs[i].BuildID); snap.ID != "" {
				s.runs[i].Build = snap
				dirty = true
				continue
			}
		}
		if s.runs[i].BuildID != "" || s.runs[i].BuildRef != "" {
			s.runs[i].Build = BuildSnapshot{
				ID:      s.runs[i].BuildID,
				GitRef:  s.runs[i].BuildRef,
				Profile: s.runs[i].BuildProfile,
				Vendor:  s.runs[i].BuildProfile,
			}
			dirty = true
		}
	}

	if dirty {
		s.persist()
	}
}

func (s *Store) hasJobLocked(id string) bool {
	for i := range s.jobs {
		if s.jobs[i].ID == id {
			return true
		}
	}
	return false
}

// persist writes benchmarks.json with write-then-rename, so a crash
// mid-write leaves the previous file rather than a truncated one. Callers
// hold s.mu. Failures are logged here too, for the callers (the runner and
// job queue saving results) that have nobody to report them to.
func (s *Store) persist() error {
	if s.readOnly != "" {
		slog.Warn("benchmark history is read-only; not saving", "reason", s.readOnly)
		return readonly.Check(s.readOnly, ErrStoreReadOnly)
	}
	file := benchmarkFile{
		Version: schemaVersion,
		Jobs:    s.jobs,
		Runs:    s.runs,
	}
	data, err := json.MarshalIndent(file, "", "  ")
	if err != nil {
		slog.Error("failed to marshal benchmarks", "error", err)
		return fmt.Errorf("%w: saving benchmarks.json: %w", ErrSaveFailed, err)
	}
	if err := atomicfile.Write(s.benchmarkPath(), data); err != nil {
		slog.Error("failed to write benchmarks", "error", err)
		return fmt.Errorf("%w: saving benchmarks.json: %w", ErrSaveFailed, err)
	}
	return nil
}

// commitLocked persists a change and, if the write fails, puts back the
// jobs and runs as they were before it, so what the UI shows matches what
// is on disk. Callers hold s.mu and took prevJobs/prevRuns with
// snapshotLocked before changing anything.
func (s *Store) commitLocked(prevJobs []BenchmarkJob, prevRuns []BenchmarkRun) error {
	if err := s.persist(); err != nil {
		s.jobs, s.runs = prevJobs, prevRuns
		return err
	}
	return nil
}

// snapshotLocked copies the job and run lists for commitLocked.
func (s *Store) snapshotLocked() ([]BenchmarkJob, []BenchmarkRun) {
	return slices.Clone(s.jobs), slices.Clone(s.runs)
}
