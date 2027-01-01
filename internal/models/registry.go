package models

import (
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/tmac1973/llama-toolchest/internal/atomicfile"
	"github.com/tmac1973/llama-toolchest/internal/readonly"
)

// OrgAndBase returns the HuggingFace organization and base model name
// (the repo name with any "-GGUF" suffix stripped).
func (m *Model) OrgAndBase() (org, base string) {
	base = m.ModelID
	if i := strings.Index(m.ModelID, "/"); i >= 0 {
		org = m.ModelID[:i]
		base = m.ModelID[i+1:]
	}
	base = strings.TrimSuffix(base, "-GGUF")
	base = strings.TrimSuffix(base, "-gguf")
	return org, base
}

// PublicName returns a short, human-friendly model identifier for the
// /v1/models API and preset aliases. It strips the redundant "-GGUF" suffix,
// collapses any dash-segmented prefix shared between the HuggingFace org
// and repo name (e.g. "nomic-ai" + "nomic-embed-text-v1.5" → "nomic-ai-embed-text-v1.5"),
// and appends the quant. Multi-file shard suffixes are dropped because the
// name is derived from ModelID, not the on-disk filename.
func (m *Model) PublicName() string {
	org, base := m.OrgAndBase()

	var name string
	if org == "" {
		name = base
	} else {
		orgParts := strings.Split(org, "-")
		baseParts := strings.Split(base, "-")
		k := 0
		for k < len(orgParts) && k < len(baseParts) && strings.EqualFold(orgParts[k], baseParts[k]) {
			k++
		}
		combined := append([]string{}, orgParts...)
		combined = append(combined, baseParts[k:]...)
		name = strings.Join(combined, "-")
	}

	if m.Quant != "" {
		name += "." + m.Quant
	}
	return name
}

// Model represents a locally downloaded GGUF model.
type Model struct {
	ID           string    `json:"id"`
	ModelID      string    `json:"model_id"`
	Filename     string    `json:"filename"`
	Quant        string    `json:"quant"`
	SizeBytes    int64     `json:"size_bytes"`
	FilePath     string    `json:"file_path"`
	VRAMEstGB    float64   `json:"vram_est_gb"`
	DownloadedAt time.Time `json:"downloaded_at"`

	// Source is the repository host this model was downloaded from, one
	// of the modelsource ids. Empty on records written before a second
	// source existed, and on models found by a disk scan, both of which
	// are treated as HuggingFace.
	Source string `json:"source,omitempty"`

	// PLEBytes is the size of the per-layer / n-gram embedding table, when
	// the model has one (Gemma-3N, Gemma-4, Qwen4-Exp). Zero everywhere
	// else, which is what makes it double as the "does this model have a
	// PLE table" test. See GGUFMeta.PLEBytes.
	PLEBytes int64 `json:"ple_bytes,omitempty"`
	// PLEChecked records that the tensor table was inspected. Records
	// written before split models were scanned correctly have it false
	// and get re-parsed once, which is how an already-downloaded model
	// picks up its table size without being downloaded again.
	PLEChecked bool `json:"ple_checked,omitempty"`
	// GGUFMetaVersion is the parser generation this record's metadata came
	// from. Below the current one means re-read; see GGUFMetaVersion.
	GGUFMetaVersion int `json:"gguf_meta_version,omitempty"`
	// TokenEmbdBytes, IndexerKeyLength and AttnLayers feed the VRAM
	// estimate; see GGUFMeta for what each means. All three are filled by
	// the same re-read that raises GGUFMetaVersion.
	TokenEmbdBytes int64 `json:"token_embd_bytes,omitempty"`
	// OutputBytes is the size of output.weight; see GGUFMeta.OutputBytes.
	OutputBytes      int64 `json:"output_bytes,omitempty"`
	IndexerKeyLength int   `json:"indexer_key_length,omitempty"`
	AttnLayers       int   `json:"attn_layers,omitempty"`
	// KVLayers is which layers hold the KV cache on a hybrid; see
	// GGUFMeta.KVLayers.
	KVLayers []int `json:"kv_layers,omitempty"`
	// RecurrentStateBytes is a hybrid model's recurrent state for one
	// conversation; see GGUFMeta.RecurrentStateBytes.
	RecurrentStateBytes int64 `json:"recurrent_state_bytes,omitempty"`
	// RecurrentReplayTokenBytes is what the recurrent layers keep per
	// conversation and pending token on builds that replay drafts; see
	// GGUFMeta.RecurrentReplayTokenBytes.
	RecurrentReplayTokenBytes int64 `json:"recurrent_replay_token_bytes,omitempty"`
	// LoopStart, LoopEnd, LoopSlots and RelAttnHeads describe a looped
	// model with relative-position attention (inkling2_loop); see
	// GGUFMeta.
	LoopStart    int `json:"loop_start,omitempty"`
	LoopEnd      int `json:"loop_end,omitempty"`
	LoopSlots    int `json:"loop_slots,omitempty"`
	RelAttnHeads int `json:"rel_attn_heads,omitempty"`
	// MTPHead marks a standalone MTP drafter head that was registered as
	// an ordinary model by a parser that couldn't recognize it. Records
	// carrying it are dropped on the next backfill; nothing should serve
	// one or offer it as a draft candidate. See GGUFMeta.IsMTPHead.
	MTPHead bool `json:"mtp_head,omitempty"`
	// DraftHead is the kind of converted speculative-decoding head the file
	// is, from its metadata: "eagle3", "dflash", "dflash2", "dspark" or
	// "lilicorr";
	// empty for anything else. See GGUFMeta.DraftHeadKind.
	DraftHead string `json:"draft_head,omitempty"`
	// NextNLayers is the number of built-in MTP draft layers: non-zero
	// means the model can draft for itself (draft-mtp with no separate
	// head). Zero on a standalone head, which carries the key but is not
	// a model anyone runs.
	NextNLayers int `json:"nextn_layers,omitempty"`
	// HelperRole marks a model the app downloaded for its own use:
	// reading model cards for Autoconfigure, and later Autotune. It is
	// loaded only for those, and unloaded afterwards. Its settings are
	// fixed (see HelperConfig), it is not offered for chat or
	// benchmarks, and the only thing to do with it is remove it.
	HelperRole bool `json:"helper_role,omitempty"`
	// OutputTied records a model with no output.weight, whose output layer
	// reuses the input embedding. llama.cpp keeps a copy of that table on
	// the GPU for it, so it counts as VRAM (see EmbeddingsTied).
	OutputTied bool `json:"output_tied,omitempty"`
	// Seeded is set when the config was filled in from a recommendation
	// as the model finished downloading, and cleared by the first change
	// anyone makes to it. Nil otherwise.
	Seeded *SeedNote `json:"seeded,omitempty"`
	// Mixture-of-experts layout, for --n-cpu-moe (see GGUFMeta). All zero
	// on a dense model.
	ExpertCount      int   `json:"expert_count,omitempty"`
	ExpertUsedCount  int   `json:"expert_used_count,omitempty"`
	ExpertBytes      int64 `json:"expert_bytes,omitempty"`
	ExpertLayerFirst int   `json:"expert_layer_first,omitempty"`
	ExpertLayers     int   `json:"expert_layers,omitempty"`
	// ExpertLayerBytes is ExpertBytes by layer number; see GGUFMeta.
	ExpertLayerBytes []int64 `json:"expert_layer_bytes,omitempty"`
	// NoGPUKernelBytes is GGUFMeta.NoGPUKernelBytes: weights llama.cpp
	// keeps in system memory, as no GPU backend runs their type.
	NoGPUKernelBytes int64 `json:"no_gpu_kernel_bytes,omitempty"`

	// Architecture parameters parsed from GGUF header.
	Arch          string `json:"arch,omitempty"`
	NLayers       int    `json:"n_layers,omitempty"`
	NEmbd         int    `json:"n_embd,omitempty"`
	NHead         int    `json:"n_head,omitempty"`
	NKVHead       int    `json:"n_kv_head,omitempty"`
	ContextLength int    `json:"context_length,omitempty"` // max trained context
	VocabSize     int    `json:"vocab_size,omitempty"`     // tokenizer vocab size (tokenizer.ggml.tokens length)
	// VocabChecked records that the GGUF header was inspected for
	// tokenizer.ggml.tokens, which distinguishes "this file has no such
	// key" from "this record predates the field". Without it a model
	// whose GGUF genuinely lacks the key is re-parsed at every startup,
	// forever, to rediscover the same nothing.
	VocabChecked     bool `json:"vocab_checked,omitempty"`
	SupportsTools    bool `json:"supports_tools,omitempty"`     // chat template handles tools
	HasBuiltinVision bool `json:"has_builtin_vision,omitempty"` // vision encoder baked into model
	HasChatTemplate  bool `json:"has_chat_template,omitempty"`  // file has tokenizer.chat_template
	// Embedding records that the GGUF file describes an embedding model
	// (see GGUFMeta.IsEmbedding), and PoolingType is the file's
	// {arch}.pooling_type. Both are zero on records read before parser
	// version 8; Kind then falls back to the name.
	Embedding   bool `json:"embedding,omitempty"`
	PoolingType int  `json:"pooling_type,omitempty"`
	// DecisionType is GGUFMeta.DecisionType: set for a native decision
	// model, which answers choice, yes/no and scale questions on
	// /v1/systemone (llama.cpp's common_decision_type). Empty on records
	// read before parser version 18.
	DecisionType string `json:"decision_type,omitempty"`
	// NonCausal is GGUFMeta.NonCausal: no KV cache, and attention over
	// the whole input. False on records read before parser version 11.
	NonCausal bool `json:"non_causal,omitempty"`
	// HasClassifierHead records a classification head (cls.weight or
	// cls.output.weight) in the file's tensor table, and ClassifierChecked
	// that the whole table was read, so a record parsed before version 10,
	// or from the header alone, is not taken for a file without one.
	HasClassifierHead bool `json:"has_classifier_head,omitempty"`
	ClassifierChecked bool `json:"classifier_checked,omitempty"`

	// Reasoning / thinking mode detected from the chat template at parse time.
	// ReasoningChecked distinguishes a genuine "no reasoning" from a record
	// parsed before detection existed (BackfillGGUFMeta re-parses the latter).
	Reasoning        ReasoningCapability `json:"reasoning,omitempty"`
	ReasoningChecked bool                `json:"reasoning_checked,omitempty"`
	// ReasoningEffortLevels are the reasoning_effort values the chat
	// template accepts, lowest first, as llama-server reports them in
	// /props (chat_template_caps.reasoning_effort_levels) once the model
	// is loaded; llama.cpp works them out by rendering the template, which
	// toolchest cannot do. ReasoningLevelsBuild is the llama.cpp build
	// they were read on: "" means never read, and a build that does not
	// report them leaves the levels nil (not known) rather than empty
	// (none accepted). See SetReasoningLevels.
	ReasoningEffortLevels []string `json:"reasoning_effort_levels,omitempty"`
	ReasoningLevelsBuild  string   `json:"reasoning_levels_build,omitempty"`
	// ReasoningLevelsKnown is whether the build reported levels at all,
	// so an empty list (the template accepts none) is kept apart from
	// nil after a save.
	ReasoningLevelsKnown bool `json:"reasoning_levels_known,omitempty"`
	// TTSVoices are the predefined voices a speech model reports in
	// /props ("voices") once loaded, read once per build like the
	// reasoning levels; TTSVoicesBuild is that build, "" when never
	// read. Empty on a model without predefined voices and on builds
	// that do not list them. See SetTTSVoices.
	TTSVoices      []string `json:"tts_voices,omitempty"`
	TTSVoicesBuild string   `json:"tts_voices_build,omitempty"`

	// KV-cache scaling factors (see GGUFMeta). Persisted so VRAM estimates
	// don't re-parse the GGUF on every render. Zero on records parsed before
	// these existed — BackfillGGUFMeta repopulates them, and KVCacheGB falls
	// back to the uniform estimate until then.
	KVFullPerTok  int `json:"kv_full_per_tok,omitempty"`
	KVSWAPerTok   int `json:"kv_swa_per_tok,omitempty"`
	SlidingWindow int `json:"sliding_window,omitempty"`
	// KVFullLayerWidth: see GGUFMeta. Zero on records parsed before
	// version 21, where quantKVScratch takes the average layer.
	KVFullLayerWidth int `json:"kv_full_layer_width,omitempty"`
	// KVFullKeyLength: see GGUFMeta. Zero on records parsed before
	// version 22, where the f16 copy is always counted.
	KVFullKeyLength int `json:"kv_full_key_length,omitempty"`
	// FFNLength: see GGUFMeta. Zero on records parsed before version 22.
	FFNLength int `json:"ffn_length,omitempty"`

	// Sampling presets discovered at download/scan time: GGUF-embedded
	// defaults now, network sources (publisher docs, generation_config.json)
	// as they run. SamplingChecked records that the GGUF header was inspected
	// for general.sampling.* keys (distinguishes "file has none" from "parsed
	// before these existed" during backfill). PresetsCheckedAt records the
	// last network fetch attempt; zero = never attempted.
	SamplingPresets  []SamplingPreset `json:"sampling_presets,omitempty"`
	SamplingChecked  bool             `json:"sampling_checked,omitempty"`
	BaseModelRepo    string           `json:"base_model_repo,omitempty"`
	PresetsCheckedAt time.Time        `json:"presets_checked_at,omitzero"`
}

// ModelConfig holds per-model launch configuration for llama-server.
type ModelConfig struct {
	Enabled     bool   `json:"enabled"`
	GPULayers   int    `json:"gpu_layers"`
	TensorSplit string `json:"tensor_split"`
	SplitMode   string `json:"split_mode,omitempty"` // "layer", "tensor", or ""
	MainGPU     int    `json:"main_gpu,omitempty"`
	GPUAssign   string `json:"gpu_assign,omitempty"` // "all", "0", "0-1", "custom", etc.
	// LoopCoreOneGPU keeps a looped model's loop core and its cache slots
	// on one card when it runs on several (see LoopLayoutApplies):
	// faster, but the loop card holds the most, so less context fits.
	LoopCoreOneGPU bool `json:"loop_core_one_gpu,omitempty"`
	// LoopBlocks is what the launch moves for that layout, block:GPU
	// ("18:2,19:2"). Worked out each time the flags are written
	// (MoESplitConfig); never saved, and not part of a profile.
	LoopBlocks  string `json:"-"`
	ContextSize int    `json:"context_size"`
	Parallel    int    `json:"parallel,omitempty"` // conversations served at once; 0 = llama-server's default (4 sharing the context), see ContextLayoutFor
	// SharedContext puts the Parallel slots (2 or more) in one context
	// pool (--kv-unified) instead of giving each an equal share.
	// ContextPerSlot (--kv-unified-per-slot) is then the most one
	// conversation may use; 0 is no limit besides the pool.
	SharedContext  bool `json:"shared_context,omitempty"`
	ContextPerSlot int  `json:"context_per_slot,omitempty"`
	// CPUMoE maps to --n-cpu-moe: the expert weights of the first N layers
	// stay in system memory. The fastest way to run a mixture-of-experts
	// model larger than VRAM, because only the few experts each token uses
	// are read from there. 0 keeps everything on the GPU. Meaningful only
	// when Model.ExpertCount > 0.
	CPUMoE int `json:"cpu_moe,omitempty"`
	// MoECacheMiB maps to --moe-cache-mib: a GPU cache, in MiB, of the
	// most recently used experts among those CPUMoE keeps in system
	// memory, so a token whose experts are cached does not read them from
	// there. Split over the GPUs that hold those layers. 0 is off, which is
	// llama.cpp's default; it means nothing without CPUMoE.
	MoECacheMiB int `json:"moe_cache_mib,omitempty"`
	// MoECacheCPUShare maps to --moe-cache-cpu-share: once the MoE cache
	// is full, the share (0 to 1) of cache misses the CPU computes from
	// the experts in system memory instead of copying them to the GPU.
	// 0 is llama.cpp's default; it means nothing without the cache.
	MoECacheCPUShare float64 `json:"moe_cache_cpu_share,omitempty"`
	// BatchSize/UBatchSize map to --batch-size / --ubatch-size. Zero means
	// "don't emit", leaving llama.cpp on its own defaults (2048 / 512), so
	// existing models are unaffected. UBatchSize is the physical compute
	// batch and is the main prompt-processing tuning knob; BatchSize is
	// the logical batch and must be >= UBatchSize.
	BatchSize      int    `json:"batch_size,omitempty"`
	UBatchSize     int    `json:"ubatch_size,omitempty"`
	Threads        int    `json:"threads"`
	FlashAttention bool   `json:"flash_attention"`
	Jinja          bool   `json:"jinja"`
	KVCacheQuant   string `json:"kv_cache_quant"` // "", "q8_0", "q4_0", "f8_e4m3"
	DirectIO       bool   `json:"direct_io"`      // bypass page cache, load straight to VRAM
	// PLEMode controls llama.cpp's --tensor-read-lazy for the per-layer /
	// n-gram embedding table. "" is auto (llama.cpp's default: on-demand
	// for tensors over 4 GiB), "on" streams the rows from the model file
	// on every model, "off" keeps the table resident. Only meaningful for
	// models with Model.PLEBytes > 0; ignored otherwise.
	PLEMode        string `json:"ple_mode,omitempty"`        // "", "on", "off"
	MmprojPath     string `json:"mmproj_path,omitempty"`     // path to mmproj GGUF for vision models
	MmprojDisabled bool   `json:"mmproj_disabled,omitempty"` // skip --mmproj at launch even when MmprojPath is set; preserves the path so it can be re-enabled without retyping
	// MmprojInRAM keeps the projector in system memory (--no-mmproj-offload)
	// rather than on the GPU, leaving its VRAM to the model. Images and
	// audio are then encoded on the CPU, which is slower.
	MmprojInRAM bool `json:"mmproj_in_ram,omitempty"`
	// ImageMaxTokens is --image-max-tokens: the most tokens one image may
	// take. Zero leaves llama.cpp's default, which from b13013 is a cap
	// below what many vision models can take (see ImageCapExtraGiB).
	ImageMaxTokens int    `json:"image_max_tokens,omitempty"`
	MtpPath        string `json:"mtp_path,omitempty"`     // path to a separate MTP drafter-head GGUF (gemma-4 style); loaded via --model-draft under spec_type=draft-mtp. Empty for self-speculation MTP (Qwen3.6/DeepSeek-V3) where the head is baked into the main GGUF.
	MtpDisabled    bool   `json:"mtp_disabled,omitempty"` // skip the separate --model-draft MTP head at launch even when MtpPath is set; preserves the path so it can be re-enabled

	// ReasoningPreserve controls --reasoning-preserve: whether the chat
	// template keeps the model's reasoning from earlier turns in the
	// conversation ("on") or only shows the final answers ("off"). ""
	// leaves llama.cpp's default, which is on from b10763. Only some chat
	// templates support it; for the others llama.cpp ignores it.
	ReasoningPreserve string `json:"reasoning_preserve,omitempty"` // "", "on", "off"

	// ReasoningEffort is the reasoning_effort added to chat requests that
	// do not set one, like the sampling defaults. "" leaves it to the
	// template. Offered only from the levels the template accepts
	// (Model.ReasoningEffortLevels).
	ReasoningEffort string `json:"reasoning_effort,omitempty"`

	// Speculative decoding, draft-method slot. See specmodes.go for why
	// there are two slots and specDecodingParams for what each emits.
	SpecType       string `json:"spec_type,omitempty"`        // "", "draft", "draft-mtp", "draft-eagle3", "draft-dflash", "draft-dspark" — draft methods only; the draftless mode lives in SpecAssist
	DraftModelPath string `json:"draft_model_path,omitempty"` // path to the draft model or converted head (every draft method except self-speculation draft-mtp, which uses MtpPath)
	DraftMax       int    `json:"draft_max,omitempty"`        // max draft tokens per step
	DraftMin       int    `json:"draft_min,omitempty"`        // min draft tokens per step
	DraftPMin      string `json:"draft_p_min,omitempty"`      // min probability threshold (string to allow empty=default)
	// DraftSampling is --spec-draft-sampling: "greedy" takes the drafter's
	// top token, "probabilistic" samples the draft and has the model
	// verify it by rejection sampling, which accepts more of it when the
	// model samples at a temperature above 0. Empty leaves llama.cpp's
	// default, greedy. Only "draft" and "draft-mtp" have it.
	DraftSampling string `json:"draft_sampling,omitempty"`
	// DraftUBatchSize is --spec-draft-n-ubatch: the micro-batch of the
	// drafter's own context. The drafter never needs more than the tokens
	// it drafts per step, so a small one shrinks its compute buffer and
	// leaves more GPU memory for the model. 0 follows --ubatch-size, as
	// llama.cpp does by default.
	DraftUBatchSize int `json:"draft_ubatch_size,omitempty"`

	// Speculative decoding, draftless n-gram assist slot. Runs alongside
	// the draft method above: llama.cpp accepts a comma-separated
	// --spec-type list mixing one draft method with one draftless one,
	// and the two do not share a draft length.
	SpecAssist    string `json:"spec_assist,omitempty"`     // "", "ngram-mod", "ngram-simple", "ngram-cache", "ngram-map-k", "ngram-map-k4v"
	AssistNMax    int    `json:"assist_n_max,omitempty"`    // --spec-ngram-mod-n-max
	AssistNMin    int    `json:"assist_n_min,omitempty"`    // --spec-ngram-mod-n-min
	AssistNMatch  int    `json:"assist_n_match,omitempty"`  // --spec-ngram-mod-n-match
	AssistSizeN   int    `json:"assist_size_n,omitempty"`   // --spec-<mode>-size-n
	AssistSizeM   int    `json:"assist_size_m,omitempty"`   // --spec-<mode>-size-m
	AssistMinHits int    `json:"assist_min_hits,omitempty"` // --spec-<mode>-min-hits

	// Legacy: the config form still posts these until the two-picker
	// rework lands, and NormalizeSpec migrates them into the Assist*
	// fields above. Nothing else reads them.
	NgramSizeN int `json:"ngram_size_n,omitempty"`
	NgramSizeM int `json:"ngram_size_m,omitempty"`

	// Draft model resource overrides. Apply to spec_type="draft" and to
	// gemma-4-style draft-mtp (separate head loaded via --model-draft). Not
	// used by self-speculation MTP, where the draft *is* the main model.
	DraftCtxSize      int    `json:"draft_ctx_size,omitempty"`       // --ctx-size-draft
	DraftGPULayers    int    `json:"draft_gpu_layers,omitempty"`     // --gpu-layers-draft
	DraftDevice       string `json:"draft_device,omitempty"`         // --device-draft
	DraftCPUMoE       int    `json:"draft_cpu_moe,omitempty"`        // --n-cpu-moe-draft
	DraftKVCacheQuant string `json:"draft_kv_cache_quant,omitempty"` // --cache-type-{k,v}-draft

	Aliases    []string `json:"aliases,omitempty"` // user-defined friendly names
	ExtraFlags string   `json:"extra_flags"`

	// ReasoningOverride lets a user correct or supply reasoning capability when
	// chat-template auto-detection is wrong or absent. nil = use detection.
	ReasoningOverride *ReasoningCapability `json:"reasoning,omitempty"`

	// ActiveProfile names the saved profile this config was last saved as
	// or restored from. It is a label, not a link: whether the config
	// still matches that profile is worked out by comparing the two (see
	// Registry.ActiveProfileState).
	ActiveProfile string `json:"active_profile,omitempty"`

	// SamplingPreset names the publisher preset whose values currently fill
	// the sampling fields below, so the UI can show which preset is running.
	// Cleared when the user hand-edits a sampling field: at that point the
	// values are no longer the preset's. Purely descriptive — launch and
	// request behavior read only the individual fields.
	SamplingPreset string `json:"sampling_preset,omitempty"`

	// Sampling parameters — nil means use llama.cpp server default.
	Temperature     *float64 `json:"temperature,omitempty"`
	TopP            *float64 `json:"top_p,omitempty"`
	TopK            *int     `json:"top_k,omitempty"`
	MinP            *float64 `json:"min_p,omitempty"`
	PresencePenalty *float64 `json:"presence_penalty,omitempty"`
	RepeatPenalty   *float64 `json:"repeat_penalty,omitempty"`

	// SystemPrompt is the system message the proxy adds to a chat request
	// that does not send one of its own. Some fine-tunes are trained with
	// a fixed system prompt and work badly without it. llama-server has
	// no option for this: its -sys flag is for llama-cli only. "" adds
	// nothing.
	SystemPrompt string `json:"system_prompt,omitempty"`

	// TTSVoice and TTSLang are a speech model's default voice and
	// language, written as --tts-voice and --tts-lang. A request's own
	// "voice" or "lang" wins. "" leaves the model's default. Voice names
	// and languages depend on the model (llama.cpp docs/multimodal/tts.md).
	TTSVoice string `json:"tts_voice,omitempty"`
	TTSLang  string `json:"tts_lang,omitempty"`
}

// DefaultBatchSize and DefaultUBatchSize mirror llama.cpp's own defaults,
// used when the field is left blank so validation can reason about the
// value that will actually be in effect.
const (
	DefaultBatchSize  = 2048
	DefaultUBatchSize = 512
)

// EffectiveBatchSize returns the batch size that will be in effect.
func (c *ModelConfig) EffectiveBatchSize() int {
	if c.BatchSize > 0 {
		return c.BatchSize
	}
	return DefaultBatchSize
}

// EffectiveUBatchSize returns the micro-batch size that will be in effect.
func (c *ModelConfig) EffectiveUBatchSize() int {
	if c.UBatchSize > 0 {
		return c.UBatchSize
	}
	return DefaultUBatchSize
}

// ValidateBatchSizes rejects a micro-batch larger than the batch it has
// to fit inside. Checked against the effective values, so raising -ub
// past 2048 without also raising -b is caught rather than silently
// clamped by llama.cpp at load time.
func (c *ModelConfig) ValidateBatchSizes() error {
	if c.BatchSize < 0 || c.UBatchSize < 0 {
		return errors.New("batch sizes cannot be negative")
	}
	b, ub := c.EffectiveBatchSize(), c.EffectiveUBatchSize()
	if ub > b {
		if c.BatchSize == 0 {
			return fmt.Errorf("micro-batch %d exceeds the default batch size of %d — raise Batch (-b) to at least %d", ub, DefaultBatchSize, ub)
		}
		return fmt.Errorf("micro-batch %d exceeds batch size %d — micro-batch must be less than or equal to batch", ub, b)
	}
	return nil
}

// ValidateFlashAttention rejects the one combination llama.cpp refuses to
// load: tensor-split placement without flash attention. It fails there
// with "SPLIT_MODE_TENSOR requires flash_attn to be enabled", after the
// weights have been read and with nothing in the UI to connect it back to
// the toggle that caused it.
//
// This became reachable only once the flag was emitted for "off" at all;
// before that the setting was silently discarded, so the pair could be
// saved and the model would load with flash attention on regardless.
func (c *ModelConfig) ValidateFlashAttention() error {
	if !c.FlashAttention && c.SplitMode == "tensor" {
		return errors.New("flash attention cannot be turned off while the GPU assignment splits by tensor — llama.cpp refuses to load that combination; choose a layer split, or leave flash attention on")
	}
	// The second of llama.cpp's two requirements, and the one a user is
	// more likely to meet by accident: a quantized cache is a common
	// memory-saving choice, and turning flash attention off then fails
	// with "quantized V cache requires flash_attn to be enabled".
	if !c.FlashAttention && c.KVCacheQuant != "" {
		return fmt.Errorf("flash attention cannot be turned off while the KV cache is quantized to %s — llama.cpp refuses to load that combination; set KV Cache Quantization to off, or leave flash attention on", c.KVCacheQuant)
	}
	return nil
}

// SamplingOverrides returns a map of non-nil sampling parameters suitable
// for merging into an OpenAI-compatible request body.
func (c *ModelConfig) SamplingOverrides() map[string]any {
	m := make(map[string]any)
	if c.Temperature != nil {
		m["temperature"] = *c.Temperature
	}
	if c.TopP != nil {
		m["top_p"] = *c.TopP
	}
	if c.TopK != nil {
		m["top_k"] = *c.TopK
	}
	if c.MinP != nil {
		m["min_p"] = *c.MinP
	}
	if c.PresencePenalty != nil {
		m["presence_penalty"] = *c.PresencePenalty
	}
	if c.RepeatPenalty != nil {
		m["repeat_penalty"] = *c.RepeatPenalty
	}
	if c.ReasoningEffort != "" {
		m["reasoning_effort"] = c.ReasoningEffort
	}
	return m
}

// EffectiveFlags returns the full set of llama-server flags (excluding
// binary, model path, host, and port) that will be used at launch.
// EffectiveFlagsFor returns the flags that will be used at launch for a
// model of kind, leaving chat-specific flags out for any other kind. t is
// the active build: its
// backend ("rocm", "cuda", ...) renders GPU restrictions as a --device
// list ("" falls back to the padded tensor-split), and its version picks
// the spelling of options llama.cpp has renamed or removed.
func (c *ModelConfig) EffectiveFlagsFor(kind ModelKind, t Target) string {
	var parts []string
	parts = append(parts, "--n-gpu-layers", strconv.Itoa(c.GPULayers))
	switch kind {
	case KindEmbedding:
		parts = append(parts, "--embeddings")
	case KindRerank:
		// Turns embeddings on as well, with rank pooling.
		parts = append(parts, "--reranking")
	}
	if c.ContextSize > 0 {
		parts = append(parts, "--ctx-size", strconv.Itoa(c.ContextSize))
	}
	parts = append(parts, "--threads", strconv.Itoa(c.Threads))
	if c.BatchSize > 0 {
		parts = append(parts, "--batch-size", strconv.Itoa(c.BatchSize))
	}
	if c.UBatchSize > 0 {
		parts = append(parts, "--ubatch-size", strconv.Itoa(c.UBatchSize))
	}
	for _, p := range sharedContextParams(c, t) {
		if p.Value == "true" {
			parts = append(parts, "--"+p.Name)
		} else {
			parts = append(parts, "--"+p.Name, p.Value)
		}
	}
	if c.CPUMoE > 0 {
		parts = append(parts, "--n-cpu-moe", strconv.Itoa(c.CPUMoE))
		if t.moeCacheOption() && c.MoECacheMiB > 0 {
			parts = append(parts, "--moe-cache-mib", strconv.Itoa(c.MoECacheMiB))
			if t.moeCacheCPUShareOption() && c.MoECacheCPUShare > 0 {
				parts = append(parts, "--moe-cache-cpu-share", strconv.FormatFloat(c.MoECacheCPUShare, 'g', -1, 64))
			}
		}
	}
	for _, p := range gpuPlacementParams(c, t.Backend) {
		parts = append(parts, "--"+p.Name, p.Value)
	}
	// Upstream auto-fit (common_fit_params) is not implemented for
	// SPLIT_MODE_TENSOR and aborts model load with "llama_params_fit
	// is not implemented for SPLIT_MODE_TENSOR". Disable it so the
	// user's explicit --n-gpu-layers / --tensor-split values are
	// honored verbatim. Drop this when llama.cpp adds the fitter for
	// tensor mode.
	if c.SplitMode == "tensor" {
		parts = append(parts, "--fit", "off")
	}
	if kind == KindChat {
		if c.FlashAttention {
			parts = append(parts, "--flash-attn", "on")
		}
		if c.Jinja {
			parts = append(parts, "--jinja")
		}
		if kv := t.kvCacheType(c.KVCacheQuant); kv != "" {
			parts = append(parts, "--cache-type-k", kv, "--cache-type-v", kv)
		}
		if c.DirectIO {
			parts = append(parts, t.DirectIOFlags()...)
		}
		if name := t.lazyReadOption(); name != "" && (c.PLEMode == "on" || c.PLEMode == "off") {
			parts = append(parts, "--"+name, c.PLEMode)
		}
		switch t.reasoningPreserveValue(c) {
		case "true":
			parts = append(parts, "--reasoning-preserve")
		case "false":
			parts = append(parts, "--no-reasoning-preserve")
		}
		for _, p := range ttsParams(c, t) {
			parts = append(parts, "--"+p.Name, p.Value)
		}
		if c.MmprojPath != "" && !c.MmprojDisabled {
			parts = append(parts, "--mmproj", c.MmprojPath)
			if c.MmprojInRAM {
				parts = append(parts, "--no-mmproj-offload")
			}
			if n := t.imageMaxTokens(c); n > 0 {
				parts = append(parts, "--image-max-tokens", strconv.Itoa(n))
			}
		}
		// Speculative decoding (see specDecodingParams for the SpecType rules).
		for _, p := range specDecodingParams(c, t) {
			parts = append(parts, "--"+p.Name, p.Value)
		}
	}
	if c.ExtraFlags != "" {
		parts = append(parts, strings.Fields(c.ExtraFlags)...)
	}
	return strings.Join(parts, " ")
}

// EffectiveFlags returns the flags for a chat model (backward compat).
func (c *ModelConfig) EffectiveFlags() string {
	return c.EffectiveFlagsFor(KindChat, Target{})
}

// RegistrySchemaVersion is the models.json layout this build writes.
// load() reads it back: a file written by a newer build may carry fields
// this one does not know, and saving over it would silently drop them, so
// such a file makes the registry read-only instead. A file with no version
// (every file written before the field existed) is read as current.
//
//	1 — the version field itself
//	2 — config_profiles
const RegistrySchemaVersion = 2

// ErrRegistryReadOnly is matched by errors.Is on every refusal from a
// read-only registry. The error text itself is the plain-language reason.
var ErrRegistryReadOnly = errors.New("model registry is read-only")

type registryData struct {
	SchemaVersion int                     `json:"schema_version"`
	Models        map[string]*Model       `json:"models"`
	Configs       map[string]*ModelConfig `json:"configs"`
	// PendingConfigs holds backup-imported configs awaiting their model
	// (see pending.go). Additive: older binaries ignore the field.
	PendingConfigs []PendingConfig `json:"pending_configs,omitempty"`
	// Profiles are named config snapshots, keyed by model identity rather
	// than registry ID (see profiles.go). They stay when their model is
	// deleted.
	Profiles []ConfigProfile `json:"config_profiles,omitempty"`
}

// Registry manages local model storage and metadata.
type Registry struct {
	mu        sync.RWMutex
	dataDir   string
	modelsDir string
	data      registryData

	// readOnly, when set, is why models.json must not be written: it could
	// not be read, did not parse, or came from a newer build. Whatever did
	// parse is still served, so the operator sees their models and the
	// reason rather than an empty page. Every mutator checks it before
	// changing anything in memory; save() checks it again as a backstop.
	readOnly string
}

// NewRegistry creates a registry and loads persisted state. modelsDir is
// where GGUF files live; this can be inside dataDir (default) or somewhere
// else entirely (config.ModelsDir override).
func NewRegistry(dataDir, modelsDir string) *Registry {
	r := &Registry{
		dataDir:   dataDir,
		modelsDir: modelsDir,
		data: registryData{
			Models:  make(map[string]*Model),
			Configs: make(map[string]*ModelConfig),
		},
	}
	r.load()
	return r
}

// Add registers a new model.
func (r *Registry) Add(m *Model) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if err := r.writableLocked(); err != nil {
		return err
	}
	r.data.Models[m.ID] = m
	// A backup-imported config waiting for this identity wins over the
	// default config. Covers downloads and scans alike — ScanModels
	// routes its registrations through Add.
	r.claimPendingLocked(m)
	// Set default config
	if _, exists := r.data.Configs[m.ID]; !exists {
		cfg := DefaultConfigFor(m)
		// A head is not a model to serve; see IsDraftHead.
		cfg.Enabled = !m.IsDraftHead()
		r.data.Configs[m.ID] = &cfg
	}
	return r.save()
}

// DefaultConfig is the config a newly registered model starts with. The
// browse tab's fit plans start from it too, so a file is judged by the
// settings it would actually get.
func DefaultConfig() ModelConfig {
	return ModelConfig{
		Enabled:        true,
		GPULayers:      999,
		ContextSize:    8192,
		Threads:        ThreadsFor(runtime.NumCPU()),
		FlashAttention: true,
		Jinja:          true,
	}
}

// List returns all models, sorted alphabetically by ModelID.
func (r *Registry) List() []*Model {
	r.mu.RLock()
	defer r.mu.RUnlock()
	out := make([]*Model, 0, len(r.data.Models))
	for _, m := range r.data.Models {
		out = append(out, m.clone())
	}
	sort.Slice(out, func(i, j int) bool {
		return out[i].ModelID < out[j].ModelID
	})
	return out
}

// clone returns a copy of m that shares no memory with the registry's
// record, so a caller can change it freely; changes reach the registry
// only through its setters. The getters all return clones: before, a
// handler that wrote into a returned record changed the shared one under
// the lock's nose, even when it then refused the change.
func (m *Model) clone() *Model {
	if m == nil {
		return nil
	}
	c := *m
	if m.Seeded != nil {
		seeded := *m.Seeded
		c.Seeded = &seeded
	}
	c.SamplingPresets = slices.Clone(m.SamplingPresets)
	c.ReasoningEffortLevels = slices.Clone(m.ReasoningEffortLevels)
	return &c
}

// clone returns a copy of c that shares no memory with the registry's
// record; see Model.clone.
func (c *ModelConfig) clone() *ModelConfig {
	if c == nil {
		return nil
	}
	out := *c
	out.Aliases = slices.Clone(c.Aliases)
	if c.ReasoningOverride != nil {
		ro := *c.ReasoningOverride
		out.ReasoningOverride = &ro
	}
	for _, p := range []**float64{&out.Temperature, &out.TopP, &out.MinP, &out.PresencePenalty, &out.RepeatPenalty} {
		if *p != nil {
			v := **p
			*p = &v
		}
	}
	if c.TopK != nil {
		v := *c.TopK
		out.TopK = &v
	}
	return &out
}

// HasFile reports whether the registry already contains a model matching the
// given HuggingFace repo + filename. Used to mark "already downloaded" in the
// HF browse UI so we don't show a Download button for files we already have.
func (r *Registry) HasFile(modelID, filename string) (*Model, bool) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	for _, m := range r.data.Models {
		if m.ModelID == modelID && m.Filename == filename {
			return m.clone(), true
		}
	}
	return nil, false
}

// Get returns a model by ID.
func (r *Registry) Get(id string) (*Model, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	m, ok := r.data.Models[id]
	if !ok {
		return nil, fmt.Errorf("model not found: %s", id)
	}
	return m.clone(), nil
}

// FindByAny resolves any name a client might use — registry ID, OpenAI
// public name, or user alias — to the underlying model and its config.
// Returns nil, nil when nothing matches. The OpenAI v1 endpoints, the
// chat-completion auto-loader, and the /api/models/{id}/* handlers all
// route through here so a single canonical lookup applies everywhere.
func (r *Registry) FindByAny(name string) (*Model, *ModelConfig) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	if m, ok := r.data.Models[name]; ok {
		return m.clone(), r.data.Configs[m.ID].clone()
	}
	for _, m := range r.data.Models {
		if m.PublicName() == name {
			return m.clone(), r.data.Configs[m.ID].clone()
		}
		if cfg := r.data.Configs[m.ID]; cfg != nil {
			for _, alias := range cfg.Aliases {
				if alias == name {
					return m.clone(), cfg.clone()
				}
			}
		}
	}
	return nil, nil
}

// ResolveID returns the canonical registry ID for a name supplied as a
// registry ID, public name, or alias. Returns the input unchanged when no
// model matches, so callers can still pass it on to error paths.
func (r *Registry) ResolveID(name string) string {
	if m, _ := r.FindByAny(name); m != nil {
		return m.ID
	}
	return name
}

// Remove removes a model entry from the registry without deleting files.
func (r *Registry) Remove(id string) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if err := r.writableLocked(); err != nil {
		return err
	}

	if _, ok := r.data.Models[id]; !ok {
		return fmt.Errorf("model not found: %s", id)
	}

	delete(r.data.Models, id)
	delete(r.data.Configs, id)
	return r.save()
}

// Delete removes a model entry and deletes its files from disk.
func (r *Registry) Delete(id string) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	// Checked before the files go: a delete that removed the GGUF and then
	// could not record it would leave a registry entry for a missing file.
	if err := r.writableLocked(); err != nil {
		return err
	}

	m, ok := r.data.Models[id]
	if !ok {
		return fmt.Errorf("model not found: %s", id)
	}

	// Delete the GGUF file(s) — for sharded models, delete all parts. A
	// file that could not be removed keeps the entry, so the model stays
	// on the page and the delete can be tried again; without the entry the
	// file would sit on disk with no record of it.
	// An entry with no file path has no files: filepath.Dir("") is ".",
	// and this must not remove the working directory.
	var shards []string
	if m.FilePath != "" {
		shards = findShards(filepath.Dir(m.FilePath), filepath.Base(m.FilePath))
	}
	var errs []error
	for _, shard := range shards {
		for _, f := range []string{shard, shard + atomicfile.PartSuffix} { // .part: a partial download
			if err := os.Remove(f); err != nil && !errors.Is(err, os.ErrNotExist) {
				errs = append(errs, err)
			}
		}
	}
	if err := errors.Join(errs...); err != nil {
		return fmt.Errorf("failed to delete the files of %s: %w", id, err)
	}

	// Remove empty directories left behind
	if m.FilePath != "" {
		RemoveEmptyDirs(filepath.Dir(m.FilePath), r.modelsDir)
	}

	delete(r.data.Models, id)
	delete(r.data.Configs, id)
	return r.save()
}

// RemoveEmptyDirs removes dir and then each parent that is left empty,
// stopping below root (the models folder), which is never removed. A dir
// that is not inside root is left alone: a model file kept elsewhere must
// not lead to folders being removed there.
func RemoveEmptyDirs(dir, root string) {
	dir, root = filepath.Clean(dir), filepath.Clean(root)
	for {
		rel, err := filepath.Rel(root, dir)
		if err != nil || rel == "." || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
			return
		}
		entries, err := os.ReadDir(dir)
		if err != nil || len(entries) > 0 {
			return
		}
		os.Remove(dir) // only succeeds if empty
		dir = filepath.Dir(dir)
	}
}

// GetConfig returns the launch config for a model.
func (r *Registry) GetConfig(id string) (*ModelConfig, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	cfg, ok := r.data.Configs[id]
	if !ok {
		return nil, fmt.Errorf("config not found: %s", id)
	}
	return cfg.clone(), nil
}

// SetConfig updates the launch config for a model.
func (r *Registry) SetConfig(id string, cfg *ModelConfig) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if err := r.writableLocked(); err != nil {
		return err
	}
	if _, ok := r.data.Models[id]; !ok {
		return fmt.Errorf("model not found: %s", id)
	}
	// The config form never posts the profile label, so an autosave would
	// otherwise erase it on every change. Profile methods set it directly.
	if cfg.ActiveProfile == "" {
		if prev, ok := r.data.Configs[id]; ok && prev != nil {
			cfg.ActiveProfile = prev.ActiveProfile
		}
	}
	r.data.Configs[id] = cfg
	return r.save()
}

// SetHelperRole marks or unmarks a model as the app's helper model.
func (r *Registry) SetHelperRole(id string, on bool) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if err := r.writableLocked(); err != nil {
		return err
	}
	m, ok := r.data.Models[id]
	if !ok {
		return fmt.Errorf("model not found: %s", id)
	}
	if m.HelperRole == on {
		return nil
	}
	m.HelperRole = on
	return r.save()
}

// ListServing returns the models available for chat, embeddings and
// benchmarks: everything except the app's own helper models.
func (r *Registry) ListServing() []*Model {
	var out []*Model
	for _, m := range r.List() {
		if !m.HelperRole {
			out = append(out, m)
		}
	}
	return out
}

// ListHelpers returns the app's helper models.
func (r *Registry) ListHelpers() []*Model {
	var out []*Model
	for _, m := range r.List() {
		if m.HelperRole {
			out = append(out, m)
		}
	}
	return out
}

// SetSamplingPresets replaces the sampling presets on a model record and
// stamps the network-fetch attempt time. Called from the async download-time
// enrichment goroutine, so all mutation happens under the registry lock.
func (r *Registry) SetSamplingPresets(id string, presets []SamplingPreset, checkedAt time.Time) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if err := r.writableLocked(); err != nil {
		return err
	}
	m, ok := r.data.Models[id]
	if !ok {
		return fmt.Errorf("model not found: %s", id)
	}
	m.SamplingPresets = presets
	m.PresetsCheckedAt = checkedAt
	return r.save()
}

// SetReasoningLevels records the reasoning effort levels llama-server
// reported for a model on build, or that it reported none (known false:
// the build is too old to say). Called from a background goroutine after
// the model is loaded.
func (r *Registry) SetReasoningLevels(id string, levels []string, known bool, build string) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if err := r.writableLocked(); err != nil {
		return err
	}
	m, ok := r.data.Models[id]
	if !ok {
		return fmt.Errorf("model not found: %s", id)
	}
	m.ReasoningEffortLevels = slices.Clone(levels)
	m.ReasoningLevelsKnown = known
	m.ReasoningLevelsBuild = build
	return r.save()
}

// SetTTSVoices records the predefined voices llama-server reported for a
// speech model on build. Called from a background goroutine after the
// model is loaded.
func (r *Registry) SetTTSVoices(id string, voices []string, build string) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if err := r.writableLocked(); err != nil {
		return err
	}
	m, ok := r.data.Models[id]
	if !ok {
		return fmt.Errorf("model not found: %s", id)
	}
	m.TTSVoices = slices.Clone(voices)
	m.TTSVoicesBuild = build
	return r.save()
}

// ListNeedingPresetFetch returns IDs of models that have never had a network
// preset-fetch attempt (zero PresetsCheckedAt). Embedding models are skipped
// by the enrichment itself, not here, so the marker still gets stamped.
func (r *Registry) ListNeedingPresetFetch() []string {
	r.mu.RLock()
	defer r.mu.RUnlock()
	var ids []string
	for id, m := range r.data.Models {
		if m.PresetsCheckedAt.IsZero() {
			ids = append(ids, id)
		}
	}
	sort.Strings(ids)
	return ids
}

// GGUFMetaVersion is the parser generation a record's metadata came from.
// Bump it whenever the parser learns something existing records need a
// re-read to gain — a new field, or a correction to one already stored.
//
// This replaced a set of per-field triggers that each asked whether some
// value looked unset. That worked only when a missing value was
// distinguishable from a wrong one, and twice it was not: the per-layer
// embedding size was written by a path that silently dropped it, and a
// hybrid's KV factors were non-zero, plausible and four times too large.
// Both shipped, deployed, and changed nothing for models already on disk.
// A version is not fooled by a value that looks reasonable.
//
// Version history, so a bump is a deliberate act:
//
//	1 — recurrent layers excluded from KV scaling; token-embedding size,
//	    indexer key length and attention-layer count added for the VRAM
//	    estimate.
//	2 — NextN layer count and block-tensor layout added, so a standalone
//	    MTP drafter head that reports a runnable architecture is
//	    recognized as a head. Records for one are dropped by the backfill.
//	3 — built-in MTP layer count copied to the model record, and the
//	    mixture-of-experts layout (expert counts, expert tensor bytes and
//	    which layers carry them) added for --n-cpu-moe.
//	4 — sliding-window layouts llama.cpp sets in code (gpt-oss, gemma2,
//	    gemma3, cohere2) applied to the KV factors, and tied output
//	    embeddings recorded (OutputTied).
//	5 — the kind of converted draft head (EAGLE-3, DFlash, DSpark,
//	    LiliCorr) recorded (DraftHead), so a head is matched to its method
//	    by what it is rather than by its file name.
//	6 — built-in MTP layers counted only when the file carries their
//	    tensors, not just the key that describes them.
//	7 — a hybrid model's recurrent state size for one conversation
//	    (RecurrentStateBytes), read from the ssm.* keys.
//	8 — embedding models recognized from the file ({arch}.pooling_type
//	    and the encoder architectures) rather than only by name.
//	9 — whether the file has a chat template (HasChatTemplate), so a
//	    text-to-speech model that cannot chat is told apart.
//	10 — whether the file has a classification head (HasClassifierHead),
//	    so a reranker that would return meaningless scores is flagged.
//	11 — whether attention is non-causal (NonCausal), so the VRAM
//	    estimate of an embedding model leaves out the KV cache llama.cpp
//	    does not allocate for it.
//	12 — the MTP layers left out of the KV factors and the attention-layer
//	    count, since their cache belongs to the draft context.
//	14 — a looped model's extra cache slots (LoopSlots) counted in the KV
//	    factors, relative-position attention recorded (RelAttnHeads), and
//	    the output layer's size (OutputBytes), which the layer split
//	    places on the last card, and the expert sizes layer by layer
//	    (ExpertLayerBytes).
//	15 — what a hybrid model's recurrent layers keep per pending token
//	    when llama.cpp replays drafts (RecurrentReplayTokenBytes), read
//	    from the ssm.* keys with ssm.time_step_rank.
//	16 — DFlash2 heads told apart from DFlash heads (HasSelectorHead).
//	17 — which layers of a hybrid hold the KV cache (KVLayers), so the
//	    layer split puts the cache on the cards that run them.
//	18 — native decision models recognized ({arch}.decision.type,
//	    DecisionType), which answer on /v1/systemone and not in chat.
//	19 — the size of the weights whose type has no GPU kernel
//	    (NoGPUKernelBytes, PTQ1_0), which llama.cpp keeps on the CPU.
//	20 — the recurrent layers of hybrids that mark them only by a
//	    per-layer head_count_kv of 0 (NemoChonk, Nemotron-H), and
//	    NemoChonk's Householder state size.
//	21 — the widest full-attention layer's KV width (KVFullLayerWidth),
//	    for the f16 copy of a quantized cache on sliding-window models.
//	22 — the full-attention layers' head size (KVFullKeyLength): over
//	    256 ROCm needs no f16 copy of a quantized cache (Gemma 4); and
//	    feed_forward_length (FFNLength), for a dense model's activations.
const GGUFMetaVersion = 22

// BackfillGGUFMeta re-reads GGUF metadata for records written by an older
// parser, in one pass at startup.
//
// Every field is applied through ApplyTo rather than field by field. The
// old shape had a block per field, and a field whose block was forgotten
// was parsed, discarded, and never noticed — which is exactly how the
// per-layer embedding table went missing for every downloaded model. There
// is now no per-field step to forget.
func (r *Registry) BackfillGGUFMeta() {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.skipReadOnlyLocked("BackfillGGUFMeta") {
		return
	}

	changed := false
	for _, m := range r.data.Models {
		if m.GGUFMetaVersion >= GGUFMetaVersion {
			continue
		}
		meta, err := ParseGGUFMeta(m.FilePath)
		if err != nil {
			// Left un-versioned deliberately: a file that is temporarily
			// unreadable — an unmounted volume, a download still moving
			// into place — should be re-read next start rather than
			// frozen at whatever an older parser wrote.
			slog.Warn("failed to parse GGUF metadata", "model", m.ID, "error", err)
			continue
		}
		before := m.KVFullPerTok
		meta.ApplyTo(m)
		changed = true
		if meta.partial {
			// Keep what was read, but leave the version as it is so the
			// next start reads the file again: a copy still in progress
			// finishes, and the full header and tensor table come through.
			slog.Warn("failed to read the whole GGUF file; it will be read again on the next start",
				"model", m.ID, "file", m.FilePath)
		} else {
			m.GGUFMetaVersion = GGUFMetaVersion
		}

		// A head registered by a parser that couldn't tell it from a model.
		// Drop the record — ScanModels declines to create it now, and
		// AutoDetectMTP attaches the file to its main model instead. The
		// file itself is untouched; only the mistaken registration goes.
		if m.MTPHead {
			slog.Info("dropping registry entry for MTP drafter head", "model", m.ID,
				"file", m.FilePath, "arch", meta.Architecture)
			delete(r.data.Models, m.ID)
			delete(r.data.Configs, m.ID)
			continue
		}
		slog.Info("re-read GGUF metadata", "model", m.ID, "version", GGUFMetaVersion,
			"arch", meta.Architecture, "layers", meta.NLayers, "attn_layers", meta.AttnLayers,
			"kv_full_per_tok", meta.KVFullPerTok, "was", before,
			"ple_bytes", meta.PLEBytes, "token_embd_bytes", meta.TokenEmbdBytes)
	}
	if changed {
		r.save()
	}
}

// DeduplicateModels removes duplicate registry entries that point to the same file.
// Keeps the first entry found (by ID sort order) and removes the rest.
func (r *Registry) DeduplicateModels() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.skipReadOnlyLocked("DeduplicateModels") {
		return 0
	}

	seen := make(map[string]string) // file path → first model ID
	var dupes []string

	// Sort IDs for deterministic behavior
	ids := make([]string, 0, len(r.data.Models))
	for id := range r.data.Models {
		ids = append(ids, id)
	}
	sort.Strings(ids)

	for _, id := range ids {
		m := r.data.Models[id]
		if existing, ok := seen[m.FilePath]; ok {
			slog.Info("removing duplicate model entry", "model", id, "kept", existing, "path", m.FilePath)
			dupes = append(dupes, id)
		} else {
			seen[m.FilePath] = id
		}
	}

	for _, id := range dupes {
		delete(r.data.Models, id)
		delete(r.data.Configs, id)
	}

	if len(dupes) > 0 {
		r.save()
	}
	return len(dupes)
}

// FindOrphans returns registry entries whose model files no longer exist on disk.
func (r *Registry) FindOrphans() []*Model {
	r.mu.RLock()
	defer r.mu.RUnlock()

	var orphans []*Model
	for _, m := range r.data.Models {
		if _, err := os.Stat(m.FilePath); errors.Is(err, os.ErrNotExist) {
			orphans = append(orphans, m.clone())
		}
	}
	return orphans
}

// IncompleteRegistered returns registered multi-shard models whose primary file
// exists but whose shard set is incomplete (one or more shard files missing).
// These are the silently-broken downloads: ScanModels registers a model off its
// first shard, and FindOrphans only stats that first shard, so a model missing
// later shards looks healthy until it fails to load. Single-file models, and
// models whose primary file is entirely missing (those are orphans — see
// FindOrphans), are not reported here.
func (r *Registry) IncompleteRegistered() []*Model {
	r.mu.RLock()
	defer r.mu.RUnlock()

	var incomplete []*Model
	for _, m := range r.data.Models {
		// Primary file missing → orphan, not incomplete.
		if _, err := os.Stat(m.FilePath); err != nil {
			continue
		}
		shards := findShards(filepath.Dir(m.FilePath), filepath.Base(m.FilePath))
		if len(shards) < 2 {
			continue // single-file model with its file present → complete
		}
		for _, shard := range shards {
			if _, err := os.Stat(shard); errors.Is(err, os.ErrNotExist) {
				incomplete = append(incomplete, m.clone())
				break
			}
		}
	}
	return incomplete
}

// OrphanPart describes a partially-downloaded model that has on-disk `.part`
// files but no registry entry — a download that failed before completing and so
// never appears in the model list. Filename is a shard member (the first shard
// for multi-part sets, or the bare filename) suitable for passing back to the
// downloader, which resumes from the existing `.part` data.
type OrphanPart struct {
	ModelID     string `json:"model_id"`
	Filename    string `json:"filename"`
	BytesOnDisk int64  `json:"bytes_on_disk"`
	PartCount   int    `json:"part_count"`
}

// OrphanParts scans the models directory for `.part` files that don't belong to
// any registered model, grouping multi-shard partials into a single entry. The
// returned entries can be resumed via the normal download path. Partials that
// belong to a registered-but-incomplete model are excluded — those surface as a
// per-card indicator via IncompleteRegistered instead.
func (r *Registry) OrphanParts() []OrphanPart {
	modelsDir := r.modelsDir
	if _, err := os.Stat(modelsDir); err != nil {
		return nil
	}

	// filepath.Walk won't descend a symlinked dir; resolve then remap returned
	// paths back under modelsDir (same approach as ScanModels).
	walkRoot := modelsDir
	if resolved, err := filepath.EvalSymlinks(modelsDir); err == nil && resolved != modelsDir {
		walkRoot = resolved
	}

	// All shard paths of every registered model, so a `.part` that's really a
	// missing shard of a registered model isn't double-reported here.
	r.mu.RLock()
	registered := make(map[string]bool)
	for _, m := range r.data.Models {
		for _, sh := range findShards(filepath.Dir(m.FilePath), filepath.Base(m.FilePath)) {
			registered[sh] = true
		}
	}
	r.mu.RUnlock()

	type group struct {
		modelID  string
		filename string   // first shard / bare filename to resume with
		set      []string // full shard paths under modelsDir
		parts    int
	}
	groups := make(map[string]*group)

	filepath.Walk(walkRoot, func(path string, info os.FileInfo, err error) error {
		if isAppModelsDir(walkRoot, path, info) {
			return filepath.SkipDir
		}
		if err != nil || info.IsDir() || !strings.HasSuffix(path, atomicfile.PartSuffix) {
			return nil
		}
		// Remap back under modelsDir so derived IDs match registry conventions.
		if walkRoot != modelsDir {
			if rel, relErr := filepath.Rel(walkRoot, path); relErr == nil {
				path = filepath.Join(modelsDir, rel)
			}
		}
		finalPath := strings.TrimSuffix(path, atomicfile.PartSuffix)
		if registered[finalPath] {
			return nil // belongs to a registered (incomplete) model
		}
		rel, relErr := filepath.Rel(modelsDir, finalPath)
		if relErr != nil {
			return nil
		}
		parts := strings.SplitN(rel, string(filepath.Separator), 2)
		if len(parts) < 2 {
			return nil // .part directly under modelsDir — no owning model dir
		}
		modelID := ModelIDFromSafe(parts[0])
		dir := filepath.Dir(finalPath)
		shards := findShards(dir, filepath.Base(finalPath))
		firstName := filepath.Base(shards[0])
		// The name to resume with is the file's path in the repository,
		// subfolder included ("UD-Q4_K_XL/…-00001-of-00004.gguf"): it is
		// what the download was started with, so the Downloads panel can
		// match it to a download still running, and what the host serves
		// it under. The bare file name matched neither.
		resumeName := firstName
		if sub := filepath.Dir(parts[1]); sub != "." {
			resumeName = filepath.ToSlash(filepath.Join(sub, firstName))
		}
		key := dir + "::" + firstName
		g := groups[key]
		if g == nil {
			g = &group{modelID: modelID, filename: resumeName, set: shards}
			groups[key] = g
		}
		g.parts++
		return nil
	})

	var out []OrphanPart
	for _, g := range groups {
		var bytes int64
		for _, sh := range g.set {
			if info, err := os.Stat(sh); err == nil {
				bytes += info.Size()
			} else if pinfo, perr := os.Stat(sh + atomicfile.PartSuffix); perr == nil {
				bytes += pinfo.Size()
			}
		}
		out = append(out, OrphanPart{
			ModelID:     g.modelID,
			Filename:    g.filename,
			BytesOnDisk: bytes,
			PartCount:   g.parts,
		})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ModelID < out[j].ModelID })
	return out
}

// GenModelsDirName is the folder under the models directory that holds the
// generation backends' model files. Their GGUFs are not language models,
// so ScanModels and OrphanParts skip it.
const GenModelsDirName = "gen-models"

// ForkModelsDirName is the folder under the models directory that holds
// the curated llama.cpp forks' model sets. Their GGUFs only run on their
// fork, so they are not models for the router, and ScanModels and
// OrphanParts skip it too.
const ForkModelsDirName = "fork-models"

// RadModelsDirName is the folder under the models directory that holds
// Radiance's models (#746): .rad files and checkpoint folders, which only
// Radiance loads.
const RadModelsDirName = "rad"

// RadPluginsDirName is the folder under the models directory that holds
// plugin sets for Radiance (#1076), one folder each. It is here because
// each Radiance container has the models directory already.
const RadPluginsDirName = "rad-plugins"

// BasaltModelsDirName is the folder under the models directory that holds
// Basalt's models (#1010): .basalt files, which only Basalt loads.
const BasaltModelsDirName = "basalt"

// StrataModelsDirName is the folder under the models directory that holds
// what toolchest downloads for Strata (#1046), and the files that Strata
// makes from models.
const StrataModelsDirName = "strata"

// isAppModelsDir reports whether path is one of the folders directly
// under the walk root that hold models the router does not run (the
// generation, fork, Radiance, Basalt and Strata model folders), or
// Radiance's plugin sets.
func isAppModelsDir(walkRoot, path string, info os.FileInfo) bool {
	if info == nil || !info.IsDir() {
		return false
	}
	switch path {
	case filepath.Join(walkRoot, GenModelsDirName), filepath.Join(walkRoot, ForkModelsDirName),
		filepath.Join(walkRoot, RadModelsDirName), filepath.Join(walkRoot, BasaltModelsDirName),
		filepath.Join(walkRoot, StrataModelsDirName), filepath.Join(walkRoot, RadPluginsDirName):
		return true
	}
	return false
}

// ScanModels walks the models directory for GGUF files not already in the
// registry and adds them. Returns the number of new models found.
func (r *Registry) ScanModels() int {
	modelsDir := r.modelsDir
	if _, err := os.Stat(modelsDir); err != nil {
		return 0
	}

	// filepath.Walk treats a symlink as a single non-directory entry and
	// does not descend into it, so a symlinked models dir would scan as
	// empty. Resolve the symlink before walking; remap returned paths back
	// under modelsDir so registry entries are stable across symlink-target
	// changes.
	walkRoot := modelsDir
	if resolved, err := filepath.EvalSymlinks(modelsDir); err == nil && resolved != modelsDir {
		walkRoot = resolved
		slog.Debug("scanning via resolved symlink", "models_dir", modelsDir, "resolved", resolved)
	}

	// Build set of known file paths for fast lookup
	r.mu.RLock()
	knownPaths := make(map[string]bool, len(r.data.Models))
	for _, m := range r.data.Models {
		knownPaths[m.FilePath] = true
	}
	readOnly := r.readOnly
	r.mu.RUnlock()
	if readOnly != "" {
		slog.Warn("model registry is read-only; not scanning for new models", "reason", readOnly)
		return 0
	}

	// Walk looking for .gguf files
	var found []*Model
	filepath.Walk(walkRoot, func(path string, info os.FileInfo, err error) error {
		if isAppModelsDir(walkRoot, path, info) {
			return filepath.SkipDir
		}
		if err != nil || info.IsDir() {
			return nil
		}
		// Remap path back under modelsDir so registry entries reference
		// the user's data dir, not the resolved-symlink target.
		if walkRoot != modelsDir {
			if rel, relErr := filepath.Rel(walkRoot, path); relErr == nil {
				path = filepath.Join(modelsDir, rel)
			}
		}
		if !strings.HasSuffix(strings.ToLower(info.Name()), ".gguf") {
			return nil
		}
		// Skip .part files (incomplete downloads)
		if strings.HasSuffix(path, atomicfile.PartSuffix) {
			return nil
		}
		// Skip if already registered
		if knownPaths[path] {
			return nil
		}
		// Skip shard parts beyond the first (we'll register the first shard as the model)
		if isNonFirstShard(info.Name()) {
			return nil
		}
		// Skip mmproj files — they're vision projectors, not models
		if IsMMProjFile(info.Name()) {
			return nil
		}

		// Derive model info from directory structure and filename
		// Expected: /data/models/{org--repo}/{filename}.gguf
		// or:       /data/models/{org--repo}/{subdir}/{filename}.gguf
		rel, _ := filepath.Rel(modelsDir, path)
		parts := strings.SplitN(rel, string(filepath.Separator), 2)

		dirName := parts[0]                 // e.g., "unsloth--Qwen3.5-27B-GGUF"
		filename := info.Name()             // e.g., "Qwen3.5-27B-Q4_K_M.gguf"
		modelID := ModelIDFromSafe(dirName) // e.g., "unsloth/Qwen3.5-27B-GGUF"

		safeName := dirName
		safeFilename := strings.ReplaceAll(strings.TrimSuffix(rel, ".gguf"), string(filepath.Separator), "--")
		id := fmt.Sprintf("%s--%s", safeName, strings.TrimSuffix(filename, ".gguf"))
		if len(parts) > 1 {
			// Has subdirectory — use the full relative path for the ID
			id = safeFilename
			// Prefix with org--repo if not already
			if !strings.HasPrefix(id, safeName) {
				id = safeName + "--" + id
			}
		}

		// Calculate total size (sum shards if multi-part)
		totalSize := info.Size()
		shardFiles := findShards(filepath.Dir(path), filename)
		if len(shardFiles) > 1 {
			totalSize = 0
			for _, sf := range shardFiles {
				if si, err := os.Stat(sf); err == nil {
					totalSize += si.Size()
				}
			}
		}

		m := &Model{
			ID:           id,
			ModelID:      modelID,
			Filename:     filename,
			Quant:        ParseQuant(filename),
			SizeBytes:    totalSize,
			FilePath:     path,
			VRAMEstGB:    EstimateVRAM(totalSize),
			DownloadedAt: info.ModTime(),
		}

		// Parse GGUF metadata
		if meta, err := ParseGGUFMeta(path); err == nil {
			meta.ApplyTo(m)
		}

		// Skip standalone MTP / drafter heads (gemma-4's gemma4-assistant,
		// unsloth's Qwen3.8-Flash-Next heads). They're loaded via --model-draft
		// alongside a main model, not served on their own — auto-associated by
		// AutoDetectMTP below. Set by ApplyTo from the parsed metadata.
		if m.MTPHead {
			return nil
		}

		found = append(found, m)
		return nil
	})

	for _, m := range found {
		r.Add(m)
		slog.Info("scanned model", "model", m.ID, "file", m.FilePath,
			"size_gib", fmt.Sprintf("%.1f", float64(m.SizeBytes)/BytesPerGiB),
			"arch", m.Arch)
	}

	// Auto-associate mmproj files and separate MTP drafter heads with models
	if len(found) > 0 {
		r.AutoDetectMMProj()
		r.AutoDetectMTP()
	}

	return len(found)
}

// IsMMProjFile returns true if the filename looks like a multimodal projector.
func IsMMProjFile(filename string) bool {
	return strings.Contains(strings.ToLower(filename), "mmproj")
}

// embeddingPattern matches common embedding model name patterns.
// "embedding" covers Qwen3-Embedding, EmbeddingGemma and granite-embedding,
// whose names have no "embed-".
var embeddingPattern = regexp.MustCompile(`(?i)(embedding|[-/]embed[-/]|[-/]embed$|nomic-embed|^bge-|[-/]bge[-/]|[-/]e5[-/]|[-/]gte[-/]|snowflake-arctic-embed|mxbai-embed|jina-embed)`)

// IsEmbeddingModel returns true if the model name/ID suggests it's an
// embedding model. It is the only test for a download that has no file
// yet; a downloaded model is also recognized from its file (see
// Model.Kind).
func IsEmbeddingModel(name string) bool {
	return embeddingPattern.MatchString(name)
}

var rerankPattern = regexp.MustCompile(`(?i)(rerank|cross-encoder)`)

// IsRerankModel reports whether the model name/ID suggests a reranking
// model. Like IsEmbeddingModel, it is the only test for a download that
// has no file yet, and the fallback for records read before the pooling
// type was recorded; a downloaded model is also recognized from its file
// (see Model.Kind).
func IsRerankModel(name string) bool {
	return rerankPattern.MatchString(name)
}

// IsDraftHead reports whether the file is a converted speculative-decoding
// head (EAGLE-3, DFlash, DSpark, LiliCorr). A head drafts for another
// model through --model-draft and cannot be loaded or chatted with on its
// own, so it is never served: not written to the router's preset, not
// listed to clients, not a benchmark target. It stays in the registry,
// where the draft pickers find it.
func (m *Model) IsDraftHead() bool { return m.DraftHead != "" }

// ModelKind is what a model is served for: chat (and the other generative
// uses, such as speech), embeddings, or reranking.
type ModelKind int

const (
	KindChat ModelKind = iota
	KindEmbedding
	KindRerank
)

// Kind reports what the model is served for. A model is a reranker or an
// embedding model when its file says so, or when its name looks like one.
// The name is checked as well because records read before parser version
// 8 have no Embedding flag or pooling type, and because legacy records
// may have only one of the HF repo ID and the registry ID.
//
// Rerankers are checked first: bge rerankers also match the embedding
// name pattern, and a reranker built on a chat architecture (Qwen3) has
// nothing else to tell it apart.
func (m *Model) Kind() ModelKind {
	switch {
	case m.PoolingType == PoolingRank || IsRerankModel(m.ModelID) || IsRerankModel(m.ID):
		return KindRerank
	case m.Embedding || IsEmbeddingModel(m.ModelID) || IsEmbeddingModel(m.ID):
		return KindEmbedding
	}
	return KindChat
}

// KindFromName is Kind for a download that has no file yet: the name is
// all there is to go by.
func KindFromName(name string) ModelKind {
	switch {
	case IsRerankModel(name):
		return KindRerank
	case IsEmbeddingModel(name):
		return KindEmbedding
	}
	return KindChat
}

// RerankHeadMissing reports whether m is a reranker whose file has no
// classification head. llama-server still serves it with --reranking, but
// scores it with the raw hidden state, so its scores mean nothing.
func (m *Model) RerankHeadMissing() bool {
	return m.Kind() == KindRerank && m.ClassifierChecked && !m.HasClassifierHead
}

// CallsTools reports whether the model is offered for tool calls: its chat
// template handles them, and it is not a reranker, which keeps the
// template of the chat model it was trained from but only scores pairs.
// Nor is it a model that only speaks: Fish S2 Pro keeps Qwen3's template,
// tools and all (see SpeechOnly).
func (m *Model) CallsTools(cfg *ModelConfig) bool {
	return m.SupportsTools && m.Kind() != KindRerank && (m.Kind() != KindChat || m.CanChat(cfg))
}

// Capabilities returns the capability list for a model: "chat",
// "embedding" or "rerank" (none for a model that only speaks), plus "tools",
// "vision", "audio" and "speech" when supported (see projector.go).
func (m *Model) Capabilities(cfg *ModelConfig) []string {
	var caps []string
	switch m.Kind() {
	case KindEmbedding:
		caps = append(caps, "embedding")
	case KindRerank:
		// Nothing else: a reranker on a chat architecture (Qwen3) carries
		// its chat template, tools and all, but only scores pairs.
		return []string{"rerank"}
	case KindChat:
		if m.CanChat(cfg) {
			caps = append(caps, "chat")
		}
	}
	if m.CallsTools(cfg) {
		caps = append(caps, "tools")
	}
	if m.HasVision(cfg) {
		caps = append(caps, "vision")
	}
	if m.UnderstandsAudio(cfg) {
		caps = append(caps, "audio")
	}
	if m.Speaks(cfg) {
		caps = append(caps, "speech")
	}
	if m.Kind() == KindChat && m.Decides() {
		caps = append(caps, "decisions")
	}
	return caps
}

// FindMMProj looks for mmproj GGUF files in the same directory as the model,
// then checks the parent directory (for repos where mmproj is at the root
// and model GGUFs are in subdirectories, e.g. Mistral-Small-4-119B).
// Returns the path to the first one found, or empty string.
func FindMMProj(modelFilePath string) string {
	dir := filepath.Dir(modelFilePath)
	if found := findMMProjInDir(dir); found != "" {
		return found
	}
	// Check parent directory — handles repos where mmproj lives at the
	// repo root while model files are in quant subdirectories.
	parent := filepath.Dir(dir)
	if parent != dir {
		return findMMProjInDir(parent)
	}
	return ""
}

// findMMProjInDir scans a single directory for mmproj GGUF files.
func findMMProjInDir(dir string) string {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return ""
	}
	for _, e := range entries {
		if e.IsDir() {
			continue
		}
		name := e.Name()
		if strings.HasSuffix(strings.ToLower(name), ".gguf") && IsMMProjFile(name) {
			return filepath.Join(dir, name)
		}
	}
	return ""
}

// AutoDetectMMProj scans all registered models and sets MmprojPath on
// configs where an mmproj file exists in the model directory but isn't
// configured yet.
func (r *Registry) AutoDetectMMProj() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.skipReadOnlyLocked("AutoDetectMMProj") {
		return 0
	}

	found := 0
	for id, m := range r.data.Models {
		cfg := r.data.Configs[id]
		if cfg == nil || cfg.MmprojPath != "" {
			continue
		}
		if mmproj := FindMMProj(m.FilePath); mmproj != "" {
			cfg.MmprojPath = mmproj
			found++
		}
	}
	if found > 0 {
		r.save()
	}
	return found
}

// IsMTPHeadArch reports whether a GGUF architecture identifies a standalone
// MTP / speculative "assistant" drafter head (e.g. gemma-4's "gemma4-assistant")
// rather than a runnable model. Such files load via --model-draft under
// spec_type=draft-mtp, not served on their own.
//
// Detection is by architecture, not filename: Qwen's self-speculation MTP
// models also carry "MTP" in their name but ARE runnable (the head is baked
// into a normal qwen3 arch), so they must keep registering as ordinary models.
//
// This catches only the heads that declare an architecture of their own.
// Prefer GGUFMeta.IsMTPHead, which also catches the ones that don't.
func IsMTPHeadArch(arch string) bool {
	return strings.Contains(strings.ToLower(arch), "assistant")
}

// DraftHeadKind says which kind of converted speculative-decoding head
// the file is, the way llama.cpp decides it: an "eagle3" file is an
// EAGLE-3 head; a "dflash" file is a DSpark head when it carries the
// Markov head, else a DFlash2 head when it carries the selector, else a
// LiliCorr head when it carries the lilicorr.* keys, and a plain DFlash
// head otherwise, in llama.cpp's order. Anything else is not a head.
func (meta *GGUFMeta) DraftHeadKind() string {
	switch meta.Architecture {
	case "eagle3":
		return "eagle3"
	case "dflash":
		switch {
		case meta.HasMarkovHead:
			return "dspark"
		case meta.HasSelectorHead:
			return "dflash2"
		case meta.LiliCorr:
			return "lilicorr"
		}
		return "dflash"
	}
	return ""
}

// IsMTPHead reports whether a GGUF is a standalone MTP / NextN drafter head
// rather than a runnable model.
//
// An architecture name alone is not enough. gemma-4's head announces itself
// as "gemma4-assistant", but unsloth's Qwen3.8-Flash-Next heads report
// "qwen4exp" — the same architecture as the 111 GB model they draft for, at
// the same embedding width. Nothing in the metadata distinguishes them, and
// treating one as a model makes it a plausible-looking draft candidate for
// the other, which is a configuration that cannot load.
//
// What does distinguish them is the tensor table. A head declares the full
// block_count of its target but ships only the trailing NextN block: it has
// blk.N tensors without a blk.0. Requiring that it carry blocks at all keeps
// the first shard of a split model — which holds the metadata and, as
// publishers ship them, no tensors — from being mistaken for one.
//
// Both flavors of head are covered, whether or not they carry their own
// copies of token_embd/output: the shared variant borrows those from the
// target at runtime, and the difference is invisible here.
func (meta *GGUFMeta) IsMTPHead() bool {
	if IsMTPHeadArch(meta.Architecture) {
		return true
	}
	return meta.NextNPredictLayers > 0 && meta.HasBlockTensors && !meta.HasTrunkBlock0
}

// FindMTP looks for a separate MTP drafter-head GGUF associated with the given
// model: the same directory, an "MTP/" subdirectory (unsloth's gemma-4 layout),
// or the parent directory and its "MTP/" subdir (for quant-in-subdir repos).
// Returns the path to the first one found, or empty string.
func FindMTP(modelFilePath string) string {
	dir := filepath.Dir(modelFilePath)
	for _, d := range []string{dir, filepath.Join(dir, "MTP")} {
		if p := findMTPInDir(d); p != "" {
			return p
		}
	}
	parent := filepath.Dir(dir)
	if parent != dir {
		for _, d := range []string{parent, filepath.Join(parent, "MTP")} {
			if p := findMTPInDir(d); p != "" {
				return p
			}
		}
	}
	return ""
}

// findMTPInDir scans a single directory for a GGUF whose architecture marks it
// as an MTP drafter head.
func findMTPInDir(dir string) string {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return ""
	}
	// unsloth ships heads in an "MTP/" subdirectory; arch is authoritative but
	// reading every GGUF header is the expensive part, so use location/name as
	// a cheap pre-filter.
	inMTPDir := strings.EqualFold(filepath.Base(dir), "MTP")
	for _, e := range entries {
		if e.IsDir() {
			continue
		}
		name := e.Name()
		lname := strings.ToLower(name)
		if !strings.HasSuffix(lname, ".gguf") {
			continue
		}
		// Only crack open headers for files that plausibly *are* a drafter head.
		// Skips parsing every multi-GB main quant on each config open / scan.
		// The IsMTPHeadArch check below stays authoritative — e.g. a Qwen
		// self-speculation model named "...-MTP-..." passes this pre-filter but
		// is correctly rejected by its runnable (non-assistant) architecture.
		if !inMTPDir && !strings.Contains(lname, "mtp") && !strings.Contains(lname, "assistant") {
			continue
		}
		path := filepath.Join(dir, name)
		if meta, err := ParseGGUFMeta(path); err == nil && meta.IsMTPHead() {
			return path
		}
	}
	return ""
}

// AutoDetectMTP scans all registered models and sets MtpPath on configs where a
// separate MTP drafter head exists in or near the model directory but isn't
// configured yet.
// BackfillSpecAssist migrates configs written before speculative decoding
// had two slots, where a draftless mode sat in SpecType and its settings
// in the draft-length fields. Runs once at startup; NormalizeSpec is
// idempotent, so a second run finds nothing and saves nothing.
//
// Read paths tolerate the old shape anyway (specDecodingParams and the
// benchmark override merge both normalise), which is what keeps stored
// benchmark history working without being rewritten. This exists so the
// registry on disk converges on one shape rather than staying mixed
// indefinitely.
func (r *Registry) BackfillSpecAssist() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.skipReadOnlyLocked("BackfillSpecAssist") {
		return 0
	}

	migrated := 0
	for _, cfg := range r.data.Configs {
		if cfg == nil || !IsAssistMode(cfg.SpecType) {
			continue
		}
		NormalizeSpec(cfg)
		migrated++
	}
	if migrated > 0 {
		r.save()
	}
	return migrated
}

func (r *Registry) AutoDetectMTP() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.skipReadOnlyLocked("AutoDetectMTP") {
		return 0
	}

	found := 0
	for id, m := range r.data.Models {
		cfg := r.data.Configs[id]
		if cfg == nil || cfg.MtpPath != "" {
			continue
		}
		if mtp := FindMTP(m.FilePath); mtp != "" {
			cfg.MtpPath = mtp
			found++
		}
	}
	if found > 0 {
		r.save()
	}
	return found
}

// DraftCandidate represents a model that could serve as a speculative draft.
type DraftCandidate struct {
	ID       string
	Filename string
	FilePath string
	SizeGB   float64
	Arch     string
	// DraftHead is Model.DraftHead: the kind of converted head, if the
	// file is one.
	DraftHead string
	// ModelID and BaseModelRepo are the model's, for RelatedDrafts.
	ModelID       string
	BaseModelRepo string
}

// FindDraftCandidates returns models that could serve as the drafter for
// the given model under the given speculative mode: same architecture
// family and significantly smaller, which is what makes a draft model
// usable at all.
//
// The head-based methods (draft-eagle3, draft-dflash, draft-dspark) skip
// both of those checks. Their drafter is not a smaller model of the same
// family, it is a trained extra layer converted to its own GGUF, so it
// matches neither filter — applying them would leave the picker empty for
// exactly the modes that need it.
func (r *Registry) FindDraftCandidates(id, mode string) []DraftCandidate {
	r.mu.RLock()
	defer r.mu.RUnlock()

	headBased := IsHeadBasedDraftMode(mode)

	target, ok := r.data.Models[id]
	if !ok {
		return nil
	}
	// A target with no recorded architecture can still take a converted
	// head; it just cannot be matched against a draft model.
	if target.Arch == "" && !headBased {
		return nil
	}

	var candidates []DraftCandidate
	for _, m := range r.data.Models {
		if m.ID == id {
			continue
		}
		if !headBased {
			// Same architecture family
			if m.Arch != target.Arch {
				continue
			}
			// Must be significantly smaller (< 40% of target size)
			if m.SizeBytes >= target.SizeBytes*4/10 {
				continue
			}
		}
		// Skip models that are not chat models
		if m.Kind() != KindChat {
			continue
		}
		// Skip MTP drafter heads. They match on architecture and are far
		// under the size bar, so they look like ideal draft candidates —
		// but they carry no trunk and cannot load as a draft model. They
		// belong on the config's MtpPath under spec_type=draft-mtp, which
		// AutoDetectMTP sets. Only reaches here for a head registered by
		// an older parser; the backfill drops those.
		if m.MTPHead {
			continue
		}
		// A converted head is no draft model: it carries no trunk of its
		// own. Head-based modes keep it for the picker; HeadsForMode
		// narrows the list to the right kind.
		if !headBased && m.DraftHead != "" {
			continue
		}
		candidates = append(candidates, DraftCandidate{
			ID:        m.ID,
			Filename:  m.Filename,
			FilePath:  m.FilePath,
			SizeGB:    BytesToGiB(m.SizeBytes),
			Arch:      m.Arch,
			DraftHead: m.DraftHead,

			ModelID:       m.ModelID,
			BaseModelRepo: m.BaseModelRepo,
		})
	}
	return candidates
}

// shardRe matches shard filenames like "model-00002-of-00005.gguf"
var shardRe = regexp.MustCompile(`-(\d{5})-of-(\d{5})\.gguf$`)

// ShardPart splits a shard file name such as "model-00002-of-00005.gguf"
// into its base ("model"), its part number (2) and the number of parts
// (5). ok is false for a file that is not one part of a split model.
func ShardPart(filename string) (base string, part, total int, ok bool) {
	m := shardRe.FindStringSubmatch(filename)
	if m == nil {
		return "", 0, 0, false
	}
	part, _ = strconv.Atoi(m[1])
	total, _ = strconv.Atoi(m[2])
	if part < 1 || total < 2 || part > total {
		return "", 0, 0, false
	}
	loc := shardRe.FindStringIndex(filename)
	return filename[:loc[0]], part, total, true
}

// IsAppModelsDirName reports whether name is one of the folders directly
// under the models directory that belong to other parts of toolchest
// (generation, fork, Radiance, Basalt and Strata models, and Radiance's
// plugin sets), compared without case.
func IsAppModelsDirName(name string) bool {
	for _, d := range []string{GenModelsDirName, ForkModelsDirName, RadModelsDirName, RadPluginsDirName, BasaltModelsDirName, StrataModelsDirName} {
		if strings.EqualFold(name, d) {
			return true
		}
	}
	return false
}

// isNonFirstShard returns true if filename is a shard part other than 00001.
func isNonFirstShard(filename string) bool {
	m := shardRe.FindStringSubmatch(filename)
	if m == nil {
		return false
	}
	return m[1] != "00001"
}

// ShardFiles returns the paths of all the files of a model: its shards in
// order when path is one part of a split model, else path alone. It does
// not look whether they exist.
func ShardFiles(path string) []string {
	return findShards(filepath.Dir(path), filepath.Base(path))
}

// findShards returns all shard file paths if filename is part of a multi-part set.
// Returns a single-element slice for non-sharded files.
func findShards(dir, filename string) []string {
	m := shardRe.FindStringSubmatch(filename)
	if m == nil {
		return []string{filepath.Join(dir, filename)}
	}

	total, err := strconv.Atoi(m[2])
	if err != nil || total < 2 {
		return []string{filepath.Join(dir, filename)}
	}

	// Extract the base name (everything before -NNNNN-of-NNNNN.gguf)
	loc := shardRe.FindStringIndex(filename)
	base := filename[:loc[0]]

	var shards []string
	for i := 1; i <= total; i++ {
		shard := filepath.Join(dir, fmt.Sprintf("%s-%05d-of-%05d.gguf", base, i, total))
		shards = append(shards, shard)
	}
	return shards
}

// quantRe matches a quantization token in a normalized (uppercased,
// dashes->underscores) GGUF filename, with an optional "UD_" ultra-dynamic
// prefix captured separately. The body alternatives are written so the greedy
// optional suffix groups absorb variants generically (e.g. Q2_K_XL, Q3_K_L),
// which the previous hand-maintained list dropped. Ordering keeps longer
// tokens ahead of their prefixes where alternation could otherwise short-cut
// (e.g. BF16 before F16, MXFP4 before the bare FP4 that also matches vendor
// names like ROCmFP4 / NVFP4). PTQ1_0 (ternary, ggml v1.3.0) and PrismML's
// PQ2_0 come before TQ and Q2_0, which they end with; Q1_0 is the 1-bit
// type of the Bonsai models.
var quantRe = regexp.MustCompile(`(UD_)?(MXFP4|FP4|BF16|F16|F32|PTQ1_0|PQ2_0|TQ[1-4]_[01]|IQ[1-4]_(?:XXS|XS|NL|S|M|L)|Q[2-8]_K(?:_(?:XL|XS|S|M|L))?|Q[1-8]_[01])`)

// ParseQuant extracts the quantization type from a GGUF filename. It preserves
// the "UD_" (Unsloth ultra-dynamic) prefix when present so UD quants are
// labelled consistently. Exported so it can be shared across packages.
func ParseQuant(filename string) string {
	name := strings.TrimSuffix(filepath.Base(filename), ".gguf")
	name = strings.TrimSuffix(name, ".GGUF")

	// Remove shard suffix if present
	if idx := strings.LastIndex(name, "-00001-of-"); idx > 0 {
		name = name[:idx]
	}

	// Normalize dashes to underscores so "UD-Q8_K_XL" matches "UD_Q8_K_XL"
	upper := strings.ToUpper(strings.ReplaceAll(name, "-", "_"))

	m := quantRe.FindStringSubmatch(upper)
	if m == nil {
		return "unknown"
	}
	return m[1] + m[2] // m[1] is "UD_" or "", m[2] is the quant body
}

func (r *Registry) registryPath() string {
	return filepath.Join(r.dataDir, "config", "models.json")
}

func (r *Registry) load() {
	data, err := os.ReadFile(r.registryPath())
	if err != nil {
		if !errors.Is(err, os.ErrNotExist) {
			r.readOnly = readonly.ReadReason("models.json", "Model settings", err)
			slog.Error("failed to read model registry; registry is read-only", "error", err)
		}
		return
	}
	if err := json.Unmarshal(data, &r.data); err != nil {
		r.readOnly = readonly.ParseReason("models.json", "Model settings", err)
		slog.Error("failed to parse model registry; registry is read-only", "error", err)
	} else if r.data.SchemaVersion > RegistrySchemaVersion {
		r.readOnly = readonly.NewerReason("models.json", "Model settings",
			r.data.SchemaVersion, RegistrySchemaVersion)
		slog.Error("model registry is from a newer build; registry is read-only",
			"schema_version", r.data.SchemaVersion, "supported", RegistrySchemaVersion)
	}
	if r.data.Models == nil {
		r.data.Models = make(map[string]*Model)
	}
	if r.data.Configs == nil {
		r.data.Configs = make(map[string]*ModelConfig)
	}

	// Earlier builds stored sampling values read from GGUF files in their
	// long float32 form (top_p 0.949999988079071), which the Configure
	// form rejects and so never saves. Shorten them; the next save writes
	// the short form back.
	for _, c := range r.data.Configs {
		c.tidySamplingFloats()
	}
	for i := range r.data.Profiles {
		r.data.Profiles[i].Config.tidySamplingFloats()
	}

	// Re-derive Quant from the filename for every registered model. The field
	// is persisted, but ScanModels skips already-known paths, so entries added
	// before a ParseQuant improvement keep their stale value (e.g. MXFP4 frozen
	// as "unknown", or UD-Q2_K_XL truncated to Q2_K). The Search HF tab parses
	// live and stays correct; the Models tab reads this field, so backfill it
	// on load to keep both tabs consistent and self-healing.
	for _, m := range r.data.Models {
		if m.Filename == "" {
			continue
		}
		if q := ParseQuant(m.Filename); q != m.Quant {
			m.Quant = q
		}
	}
}

// tidySamplingFloats replaces each sampling value that is exactly a
// float32 with its short decimal form (see Float32Decimal).
func (c *ModelConfig) tidySamplingFloats() {
	if c == nil {
		return
	}
	for _, p := range []*float64{c.Temperature, c.TopP, c.MinP, c.PresencePenalty, c.RepeatPenalty} {
		if p != nil {
			*p = Float32Decimal(*p)
		}
	}
}

// ReadOnlyReason returns why the registry refuses to save, or "" when it
// is writable.
func (r *Registry) ReadOnlyReason() string {
	r.mu.RLock()
	defer r.mu.RUnlock()
	return r.readOnly
}

// writableLocked returns an error when the registry must not be changed.
// Mutators call it before touching memory: a change made in memory that
// then failed to save would launch a config the panel reported as not
// saved.
func (r *Registry) writableLocked() error {
	return readonly.Check(r.readOnly, ErrRegistryReadOnly)
}

// skipReadOnlyLocked is writableLocked for the startup backfills, which
// have no caller to return an error to.
func (r *Registry) skipReadOnlyLocked(what string) bool {
	if r.readOnly == "" {
		return false
	}
	slog.Warn("model registry is read-only; skipping", "step", what, "reason", r.readOnly)
	return true
}

// save writes models.json with write-then-rename, so a crash mid-write
// leaves the previous file rather than a truncated one.
func (r *Registry) save() error {
	if err := r.writableLocked(); err != nil {
		return err
	}
	r.data.SchemaVersion = RegistrySchemaVersion
	data, err := json.MarshalIndent(r.data, "", "  ")
	if err != nil {
		slog.Error("failed to marshal model registry", "error", err)
		return fmt.Errorf("saving models.json: %w", err)
	}
	if err := atomicfile.Write(r.registryPath(), data); err != nil {
		slog.Error("failed to write model registry", "error", err)
		return fmt.Errorf("saving models.json: %w", err)
	}
	return nil
}
