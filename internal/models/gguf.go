package models

import (
	"encoding/binary"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

// GGUFMeta holds architecture parameters extracted from a GGUF file header.
type GGUFMeta struct {
	Architecture  string `json:"architecture"`
	NLayers       int    `json:"n_layers"`
	NEmbd         int    `json:"n_embd"`
	NHead         int    `json:"n_head"`
	NKVHead       int    `json:"n_kv_head"`
	ContextLength int    `json:"context_length"` // max trained context size
	// VocabSize is the tokenizer's vocabulary count, read from the LENGTH
	// of the tokenizer.ggml.tokens array in the header (the array lengths
	// sit in the header; the contents are seek-past, not read). Zero on
	// files without the key and on records parsed before this field
	// existed; consumers that need a value anyway apply their own
	// documented fallback (the KL logits estimate in internal/evaluate).
	VocabSize     int  `json:"vocab_size,omitempty"`
	SupportsTools bool `json:"supports_tools"` // chat template references tools
	HasVision     bool `json:"has_vision"`     // model has a built-in vision encoder
	// HasChatTemplate is whether the file has a tokenizer.chat_template.
	// llama.cpp uses it to tell a text-to-speech model that can also chat
	// (LFM3-Audio) from one that only speaks (Qwen3-TTS).
	HasChatTemplate bool `json:"has_chat_template,omitempty"`
	// Projector is what a projector (mmproj) file says its encoders do,
	// from its clip.has_*_encoder keys. Zero for a model file.
	Projector ProjectorCaps `json:"-"`
	// PoolingType is {arch}.pooling_type: how llama.cpp turns the token
	// vectors into one vector for the input (see the Pooling* constants).
	// Converted embedding and reranking models carry it; chat models do
	// not.
	PoolingType int `json:"pooling_type,omitempty"`
	// DecisionType is {arch}.decision.type: the kind of native decision
	// model, which llama-server serves on /v1/systemone (see
	// Model.DecisionType). Empty for every other model.
	DecisionType string `json:"decision_type,omitempty"`
	// NonCausal is set when every token attends to every other: the file
	// says {arch}.attention.causal = false, or, without the key, it is an
	// encoder architecture. llama.cpp then keeps no KV cache for it.
	NonCausal bool `json:"non_causal,omitempty"`

	// Reasoning / thinking mode detected from the chat template (see
	// detectReasoning). Reasoning is the assembled capability; ReasoningChecked
	// records that detection ran, so a false Supported on an old registry record
	// can be told apart from "never inspected" during backfill.
	Reasoning        ReasoningCapability `json:"reasoning"`
	ReasoningChecked bool                `json:"reasoning_checked"`

	// KV-cache scaling factors, precomputed per-layer to capture grouped-query
	// attention (which can vary per layer) and sliding-window attention. The KV
	// cache at context C is: (C·KVFullPerTok + min(C,SlidingWindow)·KVSWAPerTok)
	// × bytes_per_element. "PerTok" values are KV elements per token, already
	// summed over the relevant layers and including both K and V.
	KVFullPerTok  int `json:"kv_full_per_tok,omitempty"` // Σ full-attention layers of kv_heads·(k_dim+v_dim)
	KVSWAPerTok   int `json:"kv_swa_per_tok,omitempty"`  // Σ sliding-window layers of kv_heads·(k_dim_swa+v_dim_swa)
	SlidingWindow int `json:"sliding_window,omitempty"`  // sliding-window size; 0 if no local-attention layers
	// KVFullLayerWidth is the widest full-attention layer's
	// kv_heads·(k_dim+v_dim): what llama.cpp converts to f16 at the full
	// context when the cache is quantized (quantKVScratch).
	KVFullLayerWidth int `json:"kv_full_layer_width,omitempty"`
	// KVFullKeyLength is the full-attention layers' head size (their
	// attention.key_length). Over 256, ROCm's flash attention reads a
	// quantized cache as it is, with no f16 copy (quantKVScratch).
	KVFullKeyLength int `json:"kv_full_key_length,omitempty"`
	// FFNLength is feed_forward_length, the largest layer's when it is
	// stored per layer. It sizes a dense model's activations per
	// micro-batch token (denseActivationsPerUB).
	FFNLength int `json:"ffn_length,omitempty"`

	// Author-recommended sampling defaults from general.sampling.* keys
	// (llama.cpp PR #17120; convert_hf_to_gguf.py fills them from the upstream
	// generation_config.json). Nil = key absent. SamplingChecked mirrors
	// ReasoningChecked: it lets backfill tell "no keys in the file" apart from
	// "parsed before these keys were read".
	SamplingTemp          *float64 `json:"sampling_temp,omitempty"`
	SamplingTopP          *float64 `json:"sampling_top_p,omitempty"`
	SamplingTopK          *int     `json:"sampling_top_k,omitempty"`
	SamplingMinP          *float64 `json:"sampling_min_p,omitempty"`
	SamplingRepeatPenalty *float64 `json:"sampling_repeat_penalty,omitempty"`
	SamplingChecked       bool     `json:"sampling_checked"`

	// PLEBytes is the on-disk size of per_layer_token_embd.weight, the
	// per-layer / n-gram embedding table carried by Gemma-3N, Gemma-4 and
	// Qwen4-Exp. Zero when the file has no such tensor, which is the case
	// for every other architecture. It is read from the tensor-info block
	// rather than inferred from the architecture name, so a new model that
	// adopts the same table is picked up without a code change.
	//
	// The table is the reason this parser looks past the metadata at all:
	// it can be tens of gigabytes (97.7 GiB unquantized on
	// Qwen3.8-Flash-Next), and llama.cpp reads its rows on demand from the
	// mmap rather than making it resident. Counting it as VRAM, as a plain
	// file-size estimate does, overstates the requirement by more than the
	// rest of the model put together.
	PLEBytes int64 `json:"ple_bytes,omitempty"`
	// PLEChecked mirrors ReasoningChecked and the rest: it records that
	// the tensor table was inspected, so a record written before split
	// models were scanned correctly can be told apart from one whose file
	// genuinely has no table.
	PLEChecked bool `json:"ple_checked,omitempty"`

	// partial is set when the keys or tensors could not all be read: a
	// damaged file, or one scanned while still being copied in. Backfill
	// then keeps what was read but reads the file again at the next start.
	partial bool
	// TokenEmbdBytes is the on-disk size of token_embd.weight, which
	// llama.cpp holds host-mapped rather than on a device. Measured from
	// the tensor block for the same reason as PLEBytes: publishers quantize
	// it independently of the body.
	TokenEmbdBytes int64 `json:"token_embd_bytes,omitempty"`
	// OutputBytes is the on-disk size of output.weight, zero when the file
	// has none (tied embeddings). llama.cpp puts the output layer on the
	// card that runs the last layers.
	OutputBytes int64 `json:"output_bytes,omitempty"`
	// IndexerKeyLength is attention.indexer.key_length, present only on
	// sparse-attention architectures. Non-zero means the model ranks the
	// whole cache before attending, which costs both a key cache of its
	// own and graph scratch proportional to context x micro-batch.
	IndexerKeyLength int `json:"indexer_key_length,omitempty"`
	// AttnLayers counts the layers that actually hold a KV cache in the
	// model's own context. Equal to NLayers on a plain model; smaller on a
	// hybrid, where the rest carry recurrent state, and on a model with
	// built-in MTP layers, whose cache is the draft context's.
	AttnLayers int `json:"attn_layers,omitempty"`
	// KVLayers lists, by block, the layers that hold the model's KV cache
	// when that is not every layer: on a hybrid, the attention layers
	// between the recurrent ones. nil on a plain model. The layer split
	// puts the cache on the cards that run these layers.
	KVLayers []int `json:"kv_layers,omitempty"`
	// RecurrentStateBytes is the recurrent state one conversation needs on
	// a hybrid model; llama.cpp keeps one for every conversation it serves.
	// See recurrentStateBytes.
	RecurrentStateBytes int64 `json:"recurrent_state_bytes,omitempty"`
	// RecurrentReplayTokenBytes is what a hybrid model's recurrent layers
	// keep for one conversation per token waiting to be replayed, on
	// llama.cpp builds that replay accepted draft tokens instead of keeping
	// a state copy per token. See recurrentReplayTokenBytes.
	RecurrentReplayTokenBytes int64 `json:"recurrent_replay_token_bytes,omitempty"`
	// LoopStart, LoopEnd and LoopSlots describe a looped model
	// (inkling2_loop): blocks LoopStart..LoopEnd-1 run {arch}.loop.count
	// times. llama.cpp gives every extra pass cache slots of its own, after
	// the file's blocks: LoopSlots of them, which share the weights of the
	// blocks they repeat but keep their own KV cache. Zero on every other
	// model.
	LoopStart int `json:"loop_start,omitempty"`
	LoopEnd   int `json:"loop_end,omitempty"`
	LoopSlots int `json:"loop_slots,omitempty"`
	// RelAttnHeads is the attention head count of a model with
	// relative-position attention ({arch}.attention.relative_length), and
	// zero on every other model. Its attention scores take scratch that
	// grows with context times micro-batch, flash attention or not.
	RelAttnHeads int `json:"rel_attn_heads,omitempty"`

	// NextNPredictLayers is {arch}.nextn_predict_layers: how many MTP /
	// NextN draft layers the file describes. Non-zero on both flavors of
	// MTP — a self-speculation model with the head baked into the main
	// GGUF, and a standalone drafter head — so on its own it does not
	// tell the two apart. IsMTPHead does.
	NextNPredictLayers int `json:"nextn_predict_layers,omitempty"`

	// ExpertCount and ExpertUsedCount are {arch}.expert_count and
	// {arch}.expert_used_count: non-zero only on a mixture-of-experts
	// model. ExpertBytes is the on-disk size of every expert tensor
	// (blk.N.ffn_*_exps.*), the part --n-cpu-moe can keep in system
	// memory. ExpertLayerFirst and ExpertLayers say which layers carry
	// experts: some MoE models begin with dense layers, and --n-cpu-moe N
	// counts layers from 0 whether they have experts or not.
	ExpertCount      int   `json:"expert_count,omitempty"`
	ExpertUsedCount  int   `json:"expert_used_count,omitempty"`
	ExpertBytes      int64 `json:"expert_bytes,omitempty"`
	ExpertLayerFirst int   `json:"expert_layer_first,omitempty"`
	ExpertLayers     int   `json:"expert_layers,omitempty"`
	// NoGPUKernelBytes is the on-disk size of the tensors whose type
	// llama.cpp runs only on the CPU (noGPUKernelTypes). llama.cpp keeps
	// them in system memory whatever gpu_layers says.
	NoGPUKernelBytes int64 `json:"no_gpu_kernel_bytes,omitempty"`
	// ExpertLayerBytes is ExpertBytes layer by layer, indexed by layer
	// number. A publisher may quantize some layers' experts more than
	// others: Inkling 2 Mini IQ4_NL has 547 MiB in each of its first
	// layers and 628 on average.
	ExpertLayerBytes []int64 `json:"expert_layer_bytes,omitempty"`
	// HasBlockTensors and HasTrunkBlock0 describe the shape of the tensor
	// table: whether the file carries any blk.N.* tensors at all, and
	// whether blk.0 is among them. A drafter head declares the full
	// block_count of the model it drafts for but ships only the trailing
	// NextN block, so it has blocks without having block 0. See IsMTPHead.
	HasBlockTensors bool `json:"has_block_tensors,omitempty"`
	HasTrunkBlock0  bool `json:"has_trunk_block0,omitempty"`
	// HasOutputTensor records an output.weight in the tensor table. A
	// model without one ties its output to the input embedding, and
	// llama.cpp then keeps a copy of that table on the GPU for the output
	// layer (see Model.OutputTied).
	HasOutputTensor bool `json:"has_output_tensor,omitempty"`
	// HasClassifierHead records a classification head (cls.weight or
	// cls.output.weight) in the tensor table. A reranker needs one: rank
	// pooling applies the head tensors the file has, and with neither
	// returns the raw hidden state as the score (see Model.RerankHeadMissing).
	HasClassifierHead bool `json:"has_classifier_head,omitempty"`
	// HasMarkovHead records the markov_w1.weight tensor, HasSelectorHead
	// the selector_hidden.weight tensor, and LiliCorr the
	// lilicorr.candidate_topk key. They only mean something on a "dflash"
	// file: they are how llama.cpp tells its four kinds of DFlash head
	// apart (see DraftHeadKind).
	HasMarkovHead   bool `json:"has_markov_head,omitempty"`
	HasSelectorHead bool `json:"has_selector_head,omitempty"`
	// HasNextNTensors records the MTP block's projection tensor
	// (blk.N.nextn.eh_proj.weight) in the tensor table, and NextNChecked
	// that the whole table — every shard of a split model — was read, so
	// its absence means something. A quantizer can keep the
	// nextn_predict_layers key and drop the tensors it describes, and
	// llama.cpp then aborts loading the model with MTP on: "MTP block
	// missing nextn.eh_proj".
	HasNextNTensors bool `json:"has_nextn_tensors,omitempty"`
	NextNChecked    bool `json:"nextn_checked,omitempty"`
	LiliCorr        bool `json:"lilicorr,omitempty"`

	// LeadingDenseBlocks, ExpertFFLength and PLEInputDim are
	// {arch}.leading_dense_block_count, {arch}.expert_feed_forward_length
	// and {arch}.embedding_length_per_layer_input. They describe the shape
	// of tensors the metadata-only parse never reaches, so DerivedFor can
	// work out their sizes from the metadata instead.
	LeadingDenseBlocks int `json:"leading_dense_blocks,omitempty"`
	ExpertFFLength     int `json:"expert_ff_length,omitempty"`
	PLEInputDim        int `json:"ple_input_dim,omitempty"`
	// MetaOnly records that the parse stopped at the tokenizer (see
	// ParseGGUFMetaOnly): the tensor-table sizes above are zero rather
	// than measured, and the chat template was not read.
	MetaOnly bool `json:"meta_only,omitempty"`

	// BaseModelRepo is the upstream "org/repo" this quant derives from, per
	// general.base_model.0.repo_url. Used to locate the base model's
	// generation_config.json when the file has no embedded sampling keys.
	BaseModelRepo string `json:"base_model_repo,omitempty"`
}

// ApplyTo copies parsed GGUF metadata onto a Model.
func (meta *GGUFMeta) ApplyTo(m *Model) {
	m.Arch = meta.Architecture
	m.NLayers = meta.NLayers
	m.NEmbd = meta.NEmbd
	m.NHead = meta.NHead
	m.NKVHead = meta.NKVHead
	m.ContextLength = meta.ContextLength
	// A parse always looks for tokenizer.ggml.tokens, so the question is
	// answered either way — record that, and only overwrite the value
	// when there was one, so a parse that found nothing cannot clear a
	// size an earlier one established.
	m.VocabChecked = true
	if meta.VocabSize > 0 {
		m.VocabSize = meta.VocabSize
	}
	m.SupportsTools = meta.SupportsTools
	m.HasBuiltinVision = meta.HasVision
	m.HasChatTemplate = meta.HasChatTemplate
	m.PoolingType = meta.PoolingType
	m.DecisionType = meta.DecisionType
	m.NonCausal = meta.NonCausal
	m.Embedding = meta.IsEmbedding()
	m.Reasoning = meta.Reasoning
	m.ReasoningChecked = meta.ReasoningChecked
	m.KVFullPerTok = meta.KVFullPerTok
	m.KVSWAPerTok = meta.KVSWAPerTok
	m.SlidingWindow = meta.SlidingWindow
	m.KVFullLayerWidth = meta.KVFullLayerWidth
	m.KVFullKeyLength = meta.KVFullKeyLength
	m.FFNLength = meta.FFNLength
	m.SamplingChecked = meta.SamplingChecked
	m.PLEBytes = meta.PLEBytes
	m.PLEChecked = meta.PLEChecked
	m.TokenEmbdBytes = meta.TokenEmbdBytes
	m.OutputBytes = meta.OutputBytes
	m.IndexerKeyLength = meta.IndexerKeyLength
	m.AttnLayers = meta.AttnLayers
	m.KVLayers = meta.KVLayers
	m.RecurrentStateBytes = meta.RecurrentStateBytes
	m.RecurrentReplayTokenBytes = meta.RecurrentReplayTokenBytes
	m.LoopStart, m.LoopEnd, m.LoopSlots = meta.LoopStart, meta.LoopEnd, meta.LoopSlots
	m.RelAttnHeads = meta.RelAttnHeads
	m.MTPHead = meta.IsMTPHead()
	m.DraftHead = meta.DraftHeadKind()
	// Built-in MTP layers make the model its own drafter (draft-mtp with
	// no separate head). A standalone head carries the same key but is not
	// a model anyone runs, so it does not count.
	// So do layers the key describes but the file does not carry.
	m.NextNLayers = 0
	if !m.MTPHead && (meta.HasNextNTensors || !meta.NextNChecked) {
		m.NextNLayers = meta.NextNPredictLayers
	}
	m.ExpertCount = meta.ExpertCount
	m.ExpertUsedCount = meta.ExpertUsedCount
	m.ExpertBytes = meta.ExpertBytes
	m.NoGPUKernelBytes = meta.NoGPUKernelBytes
	m.ExpertLayerFirst = meta.ExpertLayerFirst
	m.ExpertLayers = meta.ExpertLayers
	m.ExpertLayerBytes = meta.ExpertLayerBytes
	// Known from the tensor table only; a metadata-only read leaves it to
	// the architecture (see Model.EmbeddingsTied).
	m.OutputTied = !meta.MetaOnly && meta.TokenEmbdBytes > 0 && !meta.HasOutputTensor
	// NextNChecked is set only when the whole tensor table, every shard,
	// was read, so a missing head is known rather than unread.
	m.HasClassifierHead = meta.HasClassifierHead
	m.ClassifierChecked = meta.NextNChecked
	if meta.BaseModelRepo != "" {
		m.BaseModelRepo = meta.BaseModelRepo
	}
	// Merge rather than assign: re-parses must not drop presets gathered from
	// network sources after download.
	if p := meta.EmbeddedSamplingPreset(); p != nil {
		m.SamplingPresets = UpsertSamplingPreset(m.SamplingPresets, *p)
	}
}

// EmbeddedSamplingPreset assembles the general.sampling.* values into a
// preset, or nil when the file carries none. llama-server applies these same
// values on its own when launched without explicit sampling flags, so this
// preset surfaces what is already the effective default rather than changing
// behavior.
func (meta *GGUFMeta) EmbeddedSamplingPreset() *SamplingPreset {
	if meta.SamplingTemp == nil && meta.SamplingTopP == nil && meta.SamplingTopK == nil &&
		meta.SamplingMinP == nil && meta.SamplingRepeatPenalty == nil {
		return nil
	}
	return &SamplingPreset{
		Name:          "default",
		Label:         "Model-embedded default",
		Description:   "From GGUF metadata (general.sampling.*) — active whenever no override is set",
		Source:        "gguf",
		Temperature:   meta.SamplingTemp,
		TopP:          meta.SamplingTopP,
		TopK:          meta.SamplingTopK,
		MinP:          meta.SamplingMinP,
		RepeatPenalty: meta.SamplingRepeatPenalty,
	}
}

// HeadDim returns the dimension per attention head.
func (meta *GGUFMeta) HeadDim() int {
	if meta.NHead == 0 {
		return 0
	}
	return meta.NEmbd / meta.NHead
}

// ParseGGUFMeta reads architecture metadata from a GGUF file.
// Only reads the header — does not load tensors or weights.
func ParseGGUFMeta(path string) (*GGUFMeta, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	meta, err := ParseGGUFMetaFrom(f)
	if err != nil {
		return nil, err
	}
	// A split model keeps its tensor table in a later shard; see
	// scanShardsForPLE.
	if sh, ok := scanShardsForTensors(path); ok {
		if meta.PLEBytes == 0 {
			meta.PLEBytes = sh.PLEBytes
		}
		if meta.TokenEmbdBytes == 0 {
			meta.TokenEmbdBytes = sh.TokenEmbdBytes
		}
		if meta.OutputBytes == 0 {
			meta.OutputBytes = sh.OutputBytes
		}
		meta.HasOutputTensor = meta.HasOutputTensor || sh.HasOutput
		meta.HasClassifierHead = meta.HasClassifierHead || sh.HasClassifier
		meta.HasNextNTensors = meta.HasNextNTensors || sh.HasNextN
		meta.NextNChecked = meta.NextNChecked && sh.complete
		// Expert tensors are spread over every shard, so they are summed
		// across all of them, the first included.
		meta.ExpertBytes += sh.ExpertBytes
		meta.NoGPUKernelBytes += sh.NoGPUKernelBytes
		for l := range sh.expertLayerSet {
			meta.addExpertLayer(l)
		}
		for l, n := range sh.expertLayerBytes {
			meta.addExpertLayerBytes(l, n)
		}
	}
	return meta, nil
}

// ParseGGUFMetaFrom reads the same metadata from an arbitrary seekable
// source. Split out from ParseGGUFMeta so a GGUF that isn't on disk yet
// can be inspected over ranged HTTP reads — see modelsource.ProbePLE,
// which uses it to answer "how much of this download never reaches VRAM"
// before anyone commits to the download.
func ParseGGUFMetaFrom(f io.ReadSeeker) (*GGUFMeta, error) {
	return parseGGUFMeta(f, false)
}

// ParseGGUFMetaOnly reads the model description and stops at the
// tokenizer, without reading the tokenizer itself or the tensor table
// behind it. That is everything the VRAM estimate needs apart from a few
// tensor sizes, which DerivedFor fills in.
//
// The point is cost over a ranged HTTP read. Every GGUF checked puts its
// {arch}.* keys before tokenizer.*, within the first few kilobytes, while
// the tokenizer runs to 3–16 MB — reading on to the tensor table would
// cost that much for every file looked at. The format does not promise
// this order, so the parse only stops early once the core model keys are
// known, and never in a file that has shown a model key after a tokenizer
// key; such a file is read on to the end of its metadata.
//
// The stop is at the token list: its header gives the vocabulary size
// for free, and it is the first large value in the tokenizer.
func ParseGGUFMetaOnly(f io.ReadSeeker) (*GGUFMeta, error) {
	return parseGGUFMeta(f, true)
}

func parseGGUFMeta(f io.ReadSeeker, metaOnly bool) (*GGUFMeta, error) {
	// Magic: "GGUF"
	var magic [4]byte
	if err := binary.Read(f, binary.LittleEndian, &magic); err != nil {
		return nil, fmt.Errorf("read magic: %w", err)
	}
	if string(magic[:]) != "GGUF" {
		return nil, fmt.Errorf("not a GGUF file (magic: %q)", magic)
	}

	// Version
	var version uint32
	if err := binary.Read(f, binary.LittleEndian, &version); err != nil {
		return nil, fmt.Errorf("read version: %w", err)
	}
	if version < 2 || version > 3 {
		return nil, fmt.Errorf("unsupported GGUF version: %d", version)
	}

	// Tensor count and metadata KV count
	var tensorCount, kvCount uint64
	if err := binary.Read(f, binary.LittleEndian, &tensorCount); err != nil {
		return nil, fmt.Errorf("read tensor count: %w", err)
	}
	if err := binary.Read(f, binary.LittleEndian, &kvCount); err != nil {
		return nil, fmt.Errorf("read kv count: %w", err)
	}

	meta := &GGUFMeta{}

	// GGUF's documented default when general.alignment is absent.
	alignment := int64(32)

	// Locals gathered across the metadata scan, reduced into the KV-cache
	// scaling factors once architecture-prefixed keys are all read. The full
	// scan (no early exit) is cheap: values we don't capture are seek-skipped.
	var (
		headCountKV   int   // scalar head_count_kv (0 if absent or array form)
		kvHeadCounts  []int // per-layer head_count_kv (gemma stores this as an array)
		keyLen        int   // attention.key_length (explicit head dim for K)
		valLen        int   // attention.value_length
		keyLenSWA     int   // attention.key_length_swa (sliding-window layers)
		valLenSWA     int   // attention.value_length_swa
		slidingWindow int   // attention.sliding_window size
		swaPattern    []bool
		causal        *int // attention.causal, nil when the file does not say
		// Hybrid models interleave recurrent (linear-attention) layers,
		// which hold no KV cache at all. Either key identifies them; the
		// explicit array wins when both are present, matching llama.cpp.
		fullAttnInterval int    // full_attention_interval
		recurrentLayers  []bool // attention.recurrent_layers
		// The size of a recurrent layer's state: ssm.conv_kernel,
		// ssm.state_size, ssm.group_count and ssm.inner_size; and
		// ssm.time_step_rank, the number of gate heads, which sizes what
		// replay keeps per token.
		ssmConv, ssmState, ssmGroups, ssmInner, ssmTimeStepRank int
		// ffLens is the per-layer feed_forward_length, when the file
		// stores it as an array (Nemotron-H). See recurrentFromHeads.
		ffLens []int
		// headCountMax is the largest attention.head_count, scalar or
		// per layer; relativeLength is attention.relative_length; and
		// loopCount is loop.count (see GGUFMeta.LoopSlots).
		headCountMax, relativeLength, loopCount int
	)

	// For the metadata-only stop: a model key seen after a tokenizer key
	// means this writer does not group its keys, so no point in the file
	// is known to come after every model key.
	sawTokenizer, scattered := false, false

	// i survives the loop: it reaches kvCount only when every key was read.
	var i uint64
keys:
	for i = 0; i < kvCount; i++ {
		key, err := readGGUFString(f)
		if err != nil {
			break
		}
		valueType, err := readUint32(f)
		if err != nil {
			break
		}
		arch := meta.Architecture

		// Only string arrays cost anything to pass: a fixed-size array is
		// skipped with a seek, which reads nothing (gemma-4 puts a small
		// suppress_tokens list first).
		if strings.HasPrefix(key, "tokenizer.") {
			sawTokenizer = true
		} else if sawTokenizer && arch != "" && strings.HasPrefix(key, arch+".") {
			scattered = true
		}
		if metaOnly && valueType == ggufTypeArray && strings.HasPrefix(key, "tokenizer.") && !scattered &&
			arch != "" && meta.NLayers > 0 && meta.NEmbd > 0 && meta.NHead > 0 && meta.ContextLength > 0 {
			elemType, count, ok := readGGUFArrayHeader(f)
			if !ok {
				break keys
			}
			if key == "tokenizer.ggml.tokens" {
				meta.VocabSize = plausibleVocab(count)
				break keys
			}
			if elemType == ggufTypeString || elemType == ggufTypeArray {
				break keys
			}
			skipGGUFArrayBody(f, elemType, count)
			continue
		}

		// Detect built-in vision encoder from keys like "{arch}.vision.block_count"
		if strings.Contains(key, ".vision.") {
			meta.HasVision = true
		}

		switch {
		case key == "general.alignment":
			// Padding between the tensor-info block and the data region.
			// Defaults to 32 when absent; only the last tensor's computed
			// size depends on it (see scanPLETensorBytes).
			if v, ok := readGGUFScalarInt(f, valueType); ok && v > 0 {
				alignment = int64(v)
			}
			continue

		case key == "general.architecture" && valueType == ggufTypeString:
			if v, err := readGGUFString(f); err == nil {
				meta.Architecture = v
			}
			continue

		case key == "lilicorr.candidate_topk":
			if v, ok := readGGUFScalarInt(f, valueType); ok {
				meta.LiliCorr = v > 0
				continue
			}

		case key == "general.base_model.0.repo_url" && valueType == ggufTypeString:
			if v, err := readGGUFString(f); err == nil {
				meta.BaseModelRepo = repoFromURL(v)
			}
			continue

		// general.sampling.* — author-recommended defaults. Out-of-range values
		// (same bounds the old scraper enforced) are dropped, but the value has
		// been consumed either way, so continue.
		case key == "general.sampling.temp":
			if v, ok := readGGUFScalarFloat(f, valueType); ok {
				if v >= 0 && v <= 4 {
					meta.SamplingTemp = &v
				}
				continue
			}
		case key == "general.sampling.top_p":
			if v, ok := readGGUFScalarFloat(f, valueType); ok {
				if v >= 0 && v <= 1 {
					meta.SamplingTopP = &v
				}
				continue
			}
		case key == "general.sampling.top_k":
			if v, ok := readGGUFScalarInt(f, valueType); ok {
				if v >= 1 && v <= 1000 {
					meta.SamplingTopK = &v
				}
				continue
			}
		case key == "general.sampling.min_p":
			if v, ok := readGGUFScalarFloat(f, valueType); ok {
				if v >= 0 && v <= 1 {
					meta.SamplingMinP = &v
				}
				continue
			}
		case key == "general.sampling.penalty_repeat":
			if v, ok := readGGUFScalarFloat(f, valueType); ok {
				if v > 0 && v <= 3 {
					meta.SamplingRepeatPenalty = &v
				}
				continue
			}

		case key == "clip.has_vision_encoder" || key == "clip.has_audio_encoder" || key == "clip.has_gen_audio_encoder":
			if v, ok := readGGUFScalarInt(f, valueType); ok {
				meta.Projector.set(key, v != 0)
				continue
			}

		case (key == "clip.vision.projector_type" || key == "clip.projector_type") && valueType == ggufTypeString:
			if v, err := readGGUFString(f); err == nil && (key == "clip.vision.projector_type" || meta.Projector.VisionType == "") {
				meta.Projector.VisionType = v
			}
			continue
		case key == "clip.vision.embedding_length":
			if v, ok := readGGUFScalarInt(f, valueType); ok {
				meta.Projector.VisionEmbd = v
				continue
			}
		case key == "clip.vision.spatial_merge_size" || key == "clip.vision.projector.scale_factor":
			if v, ok := readGGUFScalarInt(f, valueType); ok {
				if key == "clip.vision.spatial_merge_size" || meta.Projector.VisionMerge == 0 {
					meta.Projector.VisionMerge = v
				}
				continue
			}

		case key == "clip.gen.audio.projector_type" && valueType == ggufTypeString:
			if v, err := readGGUFString(f); err == nil {
				meta.Projector.GenAudioType = v
			}
			continue

		case key == "tokenizer.chat_template" && valueType == ggufTypeString:
			if v, err := readGGUFString(f); err == nil {
				meta.HasChatTemplate = true
				meta.SupportsTools = strings.Contains(v, "tools")
				meta.Reasoning = detectReasoning(v)
				meta.ReasoningChecked = true
			}
			continue

		// tokenizer.ggml.tokens — the vocab size IS the array length. Read
		// only the header (element type + count) and seek past the
		// potentially huge string contents.
		case key == "tokenizer.ggml.tokens" && valueType == ggufTypeArray:
			if elemType, count, ok := readGGUFArrayHeader(f); ok {
				meta.VocabSize = plausibleVocab(count)
				skipGGUFArrayBody(f, elemType, count)
			}
			continue

		case arch != "" && key == arch+".block_count":
			if v, ok := readGGUFScalarInt(f, valueType); ok {
				meta.NLayers = v
				continue
			}

		case arch != "" && key == arch+".embedding_length":
			if v, ok := readGGUFScalarInt(f, valueType); ok {
				meta.NEmbd = v
				continue
			}

		case arch != "" && key == arch+".attention.head_count":
			// A per-layer array on some models (inkling2). NHead stays
			// unset for those, as before; the largest entry is kept for
			// the relative-attention scratch.
			if valueType == ggufTypeArray {
				for _, x := range readGGUFArrayInts(f) {
					headCountMax = max(headCountMax, x)
				}
				continue
			}
			if v, ok := readGGUFScalarInt(f, valueType); ok {
				meta.NHead = v
				headCountMax = v
				continue
			}
		case arch != "" && key == arch+".attention.relative_length":
			if v, ok := readGGUFScalarInt(f, valueType); ok {
				relativeLength = v
				continue
			}
		case arch != "" && key == arch+".loop.start":
			if v, ok := readGGUFScalarInt(f, valueType); ok {
				meta.LoopStart = v
				continue
			}
		case arch != "" && key == arch+".loop.end":
			if v, ok := readGGUFScalarInt(f, valueType); ok {
				meta.LoopEnd = v
				continue
			}
		case arch != "" && key == arch+".loop.count":
			if v, ok := readGGUFScalarInt(f, valueType); ok {
				loopCount = v
				continue
			}

		case arch != "" && key == arch+".attention.head_count_kv":
			// Scalar for most models; a per-layer array for gemma-style models
			// whose GQA grouping differs between local and global layers.
			if valueType == ggufTypeArray {
				kvHeadCounts = readGGUFArrayInts(f)
				continue
			}
			if v, ok := readGGUFScalarInt(f, valueType); ok {
				headCountKV = v
				meta.NKVHead = v
				continue
			}

		case arch != "" && key == arch+".vocab_size":
			// Only some architectures carry it; the token list, when read,
			// gives the same number and overrides it.
			if v, ok := readGGUFScalarInt(f, valueType); ok {
				if meta.VocabSize == 0 && v > 0 {
					meta.VocabSize = plausibleVocab(uint64(v))
				}
				continue
			}
		case arch != "" && key == arch+".leading_dense_block_count":
			if v, ok := readGGUFScalarInt(f, valueType); ok {
				meta.LeadingDenseBlocks = v
				continue
			}
		case arch != "" && key == arch+".expert_feed_forward_length":
			if v, ok := readGGUFScalarInt(f, valueType); ok {
				meta.ExpertFFLength = v
				continue
			}
		case arch != "" && key == arch+".embedding_length_per_layer_input":
			if v, ok := readGGUFScalarInt(f, valueType); ok {
				meta.PLEInputDim = v
				continue
			}

		case arch != "" && key == arch+".context_length":
			if v, ok := readGGUFScalarInt(f, valueType); ok {
				meta.ContextLength = v
				continue
			}
		case arch != "" && key == arch+".decision.type" && valueType == ggufTypeString:
			if v, err := readGGUFString(f); err == nil {
				meta.DecisionType = v
			}
			continue
		case arch != "" && key == arch+".pooling_type":
			if v, ok := readGGUFScalarInt(f, valueType); ok {
				meta.PoolingType = v
				continue
			}
		case arch != "" && key == arch+".attention.causal":
			if v, ok := readGGUFScalarInt(f, valueType); ok {
				causal = &v
				continue
			}

		case arch != "" && key == arch+".attention.key_length":
			if v, ok := readGGUFScalarInt(f, valueType); ok {
				keyLen = v
				continue
			}
		case arch != "" && key == arch+".attention.value_length":
			if v, ok := readGGUFScalarInt(f, valueType); ok {
				valLen = v
				continue
			}
		case arch != "" && key == arch+".attention.key_length_swa":
			if v, ok := readGGUFScalarInt(f, valueType); ok {
				keyLenSWA = v
				continue
			}
		case arch != "" && key == arch+".attention.value_length_swa":
			if v, ok := readGGUFScalarInt(f, valueType); ok {
				valLenSWA = v
				continue
			}
		case arch != "" && key == arch+".attention.sliding_window":
			if v, ok := readGGUFScalarInt(f, valueType); ok {
				slidingWindow = v
				continue
			}
		case arch != "" && key == arch+".attention.indexer.key_length":
			if v, ok := readGGUFScalarInt(f, valueType); ok {
				meta.IndexerKeyLength = v
				continue
			}
		case arch != "" && key == arch+".expert_count":
			if v, ok := readGGUFScalarInt(f, valueType); ok {
				meta.ExpertCount = v
				continue
			}
		case arch != "" && key == arch+".expert_used_count":
			if v, ok := readGGUFScalarInt(f, valueType); ok {
				meta.ExpertUsedCount = v
				continue
			}
		case arch != "" && key == arch+".nextn_predict_layers":
			if v, ok := readGGUFScalarInt(f, valueType); ok {
				meta.NextNPredictLayers = v
				continue
			}
		case arch != "" && key == arch+".full_attention_interval":
			if v, ok := readGGUFScalarInt(f, valueType); ok {
				fullAttnInterval = v
				continue
			}
		case arch != "" && key == arch+".ssm.conv_kernel":
			if v, ok := readGGUFScalarInt(f, valueType); ok {
				ssmConv = v
				continue
			}
		case arch != "" && key == arch+".ssm.state_size":
			if v, ok := readGGUFScalarInt(f, valueType); ok {
				ssmState = v
				continue
			}
		case arch != "" && key == arch+".ssm.group_count":
			if v, ok := readGGUFScalarInt(f, valueType); ok {
				ssmGroups = v
				continue
			}
		case arch != "" && key == arch+".ssm.inner_size":
			if v, ok := readGGUFScalarInt(f, valueType); ok {
				ssmInner = v
				continue
			}
		case arch != "" && key == arch+".feed_forward_length" && valueType == ggufTypeArray:
			ffLens = readGGUFArrayInts(f)
			for _, v := range ffLens {
				meta.FFNLength = max(meta.FFNLength, v)
			}
			continue
		case arch != "" && key == arch+".feed_forward_length":
			if v, ok := readGGUFScalarInt(f, valueType); ok {
				meta.FFNLength = v
				continue
			}
		case arch != "" && key == arch+".ssm.time_step_rank":
			if v, ok := readGGUFScalarInt(f, valueType); ok {
				ssmTimeStepRank = v
				continue
			}
		case arch != "" && key == arch+".attention.recurrent_layers":
			if valueType == ggufTypeArray {
				for _, x := range readGGUFArrayInts(f) {
					recurrentLayers = append(recurrentLayers, x != 0)
				}
				continue
			}
		case arch != "" && key == arch+".attention.sliding_window_pattern":
			// Per-layer bool array (gemma-3/4): true = local/sliding-window
			// layer. Other layouts (scalar interval) are left unmodeled, which
			// conservatively keeps those layers at full attention.
			if valueType == ggufTypeArray {
				for _, x := range readGGUFArrayInts(f) {
					swaPattern = append(swaPattern, x != 0)
				}
				continue
			}
		}

		// Skip values we don't capture (also handles type-mismatched reads above).
		skipGGUFValue(f, valueType)
	}

	keysComplete := i == kvCount

	// Encoder architectures are bidirectional; llama.cpp defaults them so
	// when the key is missing.
	meta.NonCausal = IsEncoderArch(meta.Architecture)
	if causal != nil {
		meta.NonCausal = *causal == 0
	}

	meta.LoopSlots = loopSlots(meta, loopCount)
	if relativeLength > 0 {
		meta.RelAttnHeads = headCountMax
	}

	if len(recurrentLayers) == 0 && fullAttnInterval == 0 && ssmState > 0 {
		recurrentLayers = recurrentFromHeads(meta.Architecture, kvHeadCounts, ffLens)
	}
	computeKVScaling(meta, headCountKV, kvHeadCounts, keyLen, valLen, keyLenSWA, valLenSWA, slidingWindow, swaPattern,
		fullAttnInterval, recurrentLayers)
	ssm := ssmShape{conv: ssmConv, state: ssmState, groups: ssmGroups, inner: ssmInner, gateHeads: ssmTimeStepRank,
		householder: builtinHouseholderSteps[meta.Architecture]}
	meta.RecurrentStateBytes = recurrentStateBytes(meta.NLayers-meta.NextNPredictLayers, fullAttnInterval, recurrentLayers, ssm)
	meta.RecurrentReplayTokenBytes = recurrentReplayTokenBytes(meta.NLayers-meta.NextNPredictLayers, fullAttnInterval, recurrentLayers, ssm)

	if metaOnly {
		meta.MetaOnly = true
		return meta, nil
	}

	// The KV loop consumed every key and either read or seek-skipped every
	// value, so the reader is now sitting on the tensor-info block. A file
	// truncated mid-header, or one whose tensor section we can't make sense
	// of, leaves PLEBytes at zero — the metadata gathered above is still
	// good, so a failure here must not fail the parse.
	scan := scanTensorBlock(f, tensorCount, alignment)
	meta.PLEBytes, meta.TokenEmbdBytes = scan.PLEBytes, scan.TokenEmbdBytes
	meta.OutputBytes = scan.OutputBytes
	meta.HasBlockTensors, meta.HasTrunkBlock0 = scan.HasBlockTensors, scan.HasTrunkBlock0
	meta.HasOutputTensor = scan.HasOutput
	meta.HasClassifierHead = scan.HasClassifier
	meta.HasMarkovHead = scan.HasMarkovHead
	meta.HasSelectorHead = scan.HasSelectorHead
	meta.HasNextNTensors, meta.NextNChecked = scan.HasNextN, scan.complete
	meta.ExpertBytes = scan.ExpertBytes
	meta.NoGPUKernelBytes = scan.NoGPUKernelBytes
	meta.ExpertLayerFirst, meta.ExpertLayers = scan.expertLayerSpan()
	for l, n := range scan.expertLayerBytes {
		meta.addExpertLayerBytes(l, n)
	}

	// A successful parse means reasoning was evaluated even if no chat template
	// was present — in which case Reasoning stays the unsupported zero value.
	// Normalize the empty toggle to the explicit "none" so the API contract
	// never emits a blank mechanism. Same for sampling: checked means the
	// general.sampling.* keys were looked for, present or not.
	//
	// A file whose keys or tensors could not all be read — damaged, or cut
	// off because it was scanned while still being copied in — is not
	// marked checked, so the next scan reads it again instead of keeping
	// the partial result for good. Reading a header again is cheap.
	if keysComplete && scan.complete {
		meta.ReasoningChecked = true
		meta.SamplingChecked = true
		meta.PLEChecked = true
	} else {
		meta.partial = true
	}
	if meta.Reasoning.Toggle == "" {
		meta.Reasoning.Toggle = ReasoningToggleNone
	}

	return meta, nil
}

// isRecurrentLayer reports whether layer il holds recurrent state rather
// than a KV cache, following llama.cpp's own rule: an explicit
// attention.recurrent_layers array when the GGUF carries one, otherwise
// every layer except each full_attention_interval-th.
//
// Both are absent on a non-hybrid model, where every layer attends and
// this returns false throughout — so nothing changes for those.
// loopSlots is how many cache slots llama.cpp adds for a looped model's
// extra passes: (passes-1) x (end-start), the same validity checks as
// llama_model_inkling2_loop aside from the block size. Zero when the
// keys are absent or describe no loop.
func loopSlots(meta *GGUFMeta, passes int) int {
	start, end := meta.LoopStart, meta.LoopEnd
	if passes < 2 || start <= 0 || end <= start || end > meta.NLayers {
		meta.LoopStart, meta.LoopEnd = 0, 0
		return 0
	}
	return (passes - 1) * (end - start)
}

func isRecurrentLayer(il, fullAttnInterval int, recurrentLayers []bool) bool {
	if il < len(recurrentLayers) {
		return recurrentLayers[il]
	}
	if fullAttnInterval > 0 {
		return (il+1)%fullAttnInterval != 0
	}
	return false
}

// ssmShape is the size of a recurrent layer's state, from the ssm.* keys:
// conv_kernel, state_size, group_count, inner_size and time_step_rank
// (the number of gate heads). householder is how many Householder steps
// each token takes (NemoChonk's 3), which llama.cpp sets in code rather
// than in the file; 0 means a plain Mamba-2 or delta-net layer.
type ssmShape struct {
	conv, state, groups, inner, gateHeads, householder int
}

// builtinHouseholderSteps is llama.cpp's ssm_householder_count for the
// architectures that set it in code (src/models/nemochonk.cpp).
var builtinHouseholderSteps = map[string]int{
	"nemochonk": 3,
}

// convChannels is the width of one column of the convolution history
// (llama.cpp's n_embd_r over d_conv-1): inner + 2 x groups x state, or
// with Householder steps q + steps x (q + inner), q = groups x state.
func (s ssmShape) convChannels() int64 {
	q := int64(s.groups) * int64(s.state)
	if s.householder > 0 {
		return q + int64(s.householder)*(q+int64(s.inner))
	}
	return int64(s.inner) + 2*q
}

// recurrentStateBytes is the state llama.cpp keeps for one conversation
// on a hybrid model's recurrent layers: per layer, an f32 convolution
// history of (conv-1) columns of convChannels, and an f32 recurrent state
// of state x inner, or state x state x groups with Householder steps. The
// MTP layers are left out, as llama.cpp does. Zero when the file has no
// ssm.* keys or no recurrent layers.
//
// Measured on compute2 with llama.cpp's own buffer report: 50.25 MiB a
// conversation on Qwen3.8-9B and 149.62 MiB on Qwen3.8-27B, both exact,
// and four and eight conversations held four and eight times as much.
// On asmodean: 190 MiB for four conversations on Nemotron Cascade 3
// (23 Mamba-2 layers), and 216.75 MiB of NemoChonk-Nano's 286.03 (32
// layers; the rest is replay, see recurrentReplayTokenBytes).
func recurrentStateBytes(layers, fullAttnInterval int, recurrentLayers []bool, s ssmShape) int64 {
	if s.state <= 0 || s.inner <= 0 {
		return 0
	}
	state := int64(s.state) * int64(s.inner)
	if s.householder > 0 {
		state = int64(s.state) * int64(s.state) * int64(s.groups)
	}
	perLayer := state + int64(max(s.conv-1, 0))*s.convChannels()
	return int64(countRecurrentLayers(layers, fullAttnInterval, recurrentLayers)) * perLayer * 4
}

// recurrentReplayTokenBytes is what llama.cpp keeps for one conversation
// per pending token when it replays accepted draft tokens (b12676,
// ggml-org/llama.cpp#31669) instead of keeping a state copy per token.
// Per recurrent layer and token, all f32: one more column of the
// convolution history, and for each Householder step (one without them)
// the token's delta-net key (groups x state), value (inner, or groups x
// state with Householder steps), gate and beta (one each per gate head).
//
// Upstream's report for Qwen3.8-27B (48 recurrent layers, inner 6144,
// 16 groups, state 128, 48 gate heads) is 163.2 MiB a conversation with
// three draft tokens, four pending: 149.62 MiB of state and 4 x 3.39.
// NemoChonk-Nano with three MTP tokens held 286.03 MiB for four
// conversations: 216.75 of state and 4 x 4 x 4.33.
// Zero where recurrentStateBytes is zero.
func recurrentReplayTokenBytes(layers, fullAttnInterval int, recurrentLayers []bool, s ssmShape) int64 {
	if s.state <= 0 || s.inner <= 0 {
		return 0
	}
	q := int64(s.groups) * int64(s.state)
	v, steps := int64(s.inner), int64(1)
	if s.householder > 0 {
		v, steps = q, int64(s.householder)
	}
	perLayer := s.convChannels() + steps*(q+v+2*int64(max(s.gateHeads, 0)))
	return int64(countRecurrentLayers(layers, fullAttnInterval, recurrentLayers)) * perLayer * 4
}

// recurrentFromHeads finds a hybrid's recurrent layers the way llama.cpp
// does for the architectures that leave both attention.recurrent_layers
// and full_attention_interval out of the file: a layer with no KV heads
// in the per-layer head_count_kv. Nemotron-H also stores its MLP and MoE
// blocks as layers of their own, with no heads either; there a layer is
// recurrent only when its feed_forward_length is 0 as well
// (src/models/nemotron-h.cpp). nil when head_count_kv is not per layer.
//
// Without this every layer counted as an attention layer: NemoChonk-Nano
// has 8 of 40, Nemotron Cascade 3 6 of 52, so the sparse-attention cache
// was planned five times over and the recurrent state not at all.
func recurrentFromHeads(arch string, kvHeads, ffLens []int) []bool {
	if len(kvHeads) == 0 || !slices.Contains(kvHeads, 0) {
		return nil
	}
	needNoFF := arch == "nemotron_h" || arch == "nemotron_h_moe"
	out := make([]bool, len(kvHeads))
	for i, kv := range kvHeads {
		out[i] = kv == 0 && (!needNoFF || i >= len(ffLens) || ffLens[i] == 0)
	}
	return out
}

// countRecurrentLayers counts the recurrent layers among the first layers.
func countRecurrentLayers(layers, fullAttnInterval int, recurrentLayers []bool) int {
	n := 0
	for il := 0; il < layers; il++ {
		if isRecurrentLayer(il, fullAttnInterval, recurrentLayers) {
			n++
		}
	}
	return n
}

// builtinSWAPeriod is llama.cpp's set_swa_pattern(n) for architectures
// whose sliding-window layout is not in the file: layer il uses the window
// when il % n < n-1.
var builtinSWAPeriod = map[string]int{
	"gpt-oss": 2,
	"gemma2":  2,
	"gemma3":  6,
	"cohere2": 4,
}

// computeKVScaling reduces the raw per-layer attention parameters into the
// compact KV-cache scaling factors stored on GGUFMeta. Falls back to uniform
// full attention with head_dim = n_embd/n_head when the richer keys are absent,
// which reproduces the legacy estimate exactly for non-gemma architectures.
func computeKVScaling(meta *GGUFMeta, headCountKV int, kvHeadCounts []int, keyLen, valLen, keyLenSWA, valLenSWA, slidingWindow int, swaPattern []bool,
	fullAttnInterval int, recurrentLayers []bool) {
	if meta.NLayers == 0 {
		return
	}

	embHeadDim := 0
	if meta.NHead > 0 {
		embHeadDim = meta.NEmbd / meta.NHead
	}
	kDim, vDim := keyLen, valLen
	if kDim == 0 {
		kDim = embHeadDim
	}
	if vDim == 0 {
		vDim = embHeadDim
	}
	kDimSWA, vDimSWA := keyLenSWA, valLenSWA
	if kDimSWA == 0 {
		kDimSWA = kDim
	}
	if vDimSWA == 0 {
		vDimSWA = vDim
	}
	if kDim+vDim == 0 {
		return // no head-dim info — leave KV factors zero, caller falls back
	}

	// Some architectures leave their sliding-window layout out of the file
	// and llama.cpp sets it in code: one layer in n attends fully and the
	// rest use the window. Without it every layer counted as full, which
	// put gpt-oss-20b's cache at 6 GiB at 128K against 3 measured.
	if len(swaPattern) == 0 && slidingWindow > 0 {
		if n := builtinSWAPeriod[meta.Architecture]; n > 1 {
			swaPattern = make([]bool, meta.NLayers)
			for i := range swaPattern {
				swaPattern[i] = i%n < n-1
			}
		}
	}

	// Default per-layer KV head count: explicit scalar, else full attention.
	defaultKV := headCountKV
	if defaultKV == 0 {
		defaultKV = meta.NHead
	}

	// The MTP layers at the end of the block count are left out, as in
	// recurrentStateBytes: llama.cpp gives their cache to the draft
	// context, not the model's own (Qwen3.8-27B: 16 layers in the model's
	// cache and 1 in the draft's, where counting it here made 17).
	layers := meta.NLayers
	if n := meta.NextNPredictLayers; n > 0 && n < layers {
		layers -= n
	}
	full, swa, maxKV := 0, 0, meta.NKVHead
	var kvLayers []int
	hybrid := false
	for i := 0; i < layers; i++ {
		// A recurrent layer carries linear-attention state instead of a KV
		// cache, so it contributes nothing here. Counting them made the
		// estimate for a hybrid too large by the full-attention interval —
		// four times over on both Qwen hybrids measured.
		if isRecurrentLayer(i, fullAttnInterval, recurrentLayers) {
			hybrid = true
			continue
		}
		kv := defaultKV
		if i < len(kvHeadCounts) {
			kv = kvHeadCounts[i]
		}
		// On a hybrid, a layer with no heads at all holds no cache either:
		// Nemotron-H's MLP and MoE blocks, which are neither attention nor
		// recurrent. Only there: LFM-style short-convolution layers also
		// have no heads, and counting them out would turn on the generic
		// recurrent fallback, sized for delta-net layers a thousand times
		// larger than their state.
		if kv == 0 && len(kvHeadCounts) > 0 && len(recurrentLayers) > 0 {
			hybrid = true
			continue
		}
		meta.AttnLayers++
		kvLayers = append(kvLayers, i)
		if kv > maxKV {
			maxKV = kv
		}
		local := i < len(swaPattern) && swaPattern[i]
		// A looped model's extra passes repeat the core blocks with a
		// cache of their own (llama_model_inkling2_loop): each such block
		// holds its cache once per pass. Inkling 2 Mini: 8 full-attention
		// layers in llama.cpp's cache where the 24 blocks have 4.
		times := 1
		if meta.LoopSlots > 0 && i >= meta.LoopStart && i < meta.LoopEnd {
			times += meta.LoopSlots / (meta.LoopEnd - meta.LoopStart)
		}
		meta.AttnLayers += times - 1
		if local && slidingWindow > 0 {
			swa += times * kv * (kDimSWA + vDimSWA)
		} else {
			full += times * kv * (kDim + vDim)
			meta.KVFullLayerWidth = max(meta.KVFullLayerWidth, kv*(kDim+vDim))
			meta.KVFullKeyLength = max(meta.KVFullKeyLength, kDim)
		}
	}
	meta.KVFullPerTok = full
	meta.KVSWAPerTok = swa
	meta.KVLayers = nil
	if hybrid {
		meta.KVLayers = kvLayers
	}
	if swa > 0 {
		meta.SlidingWindow = slidingWindow
	}
	// Representative scalar for display when head_count_kv was an array.
	if meta.NKVHead == 0 {
		meta.NKVHead = maxKV
	}
}

// GGUF value type constants
const (
	ggufTypeUint8   uint32 = 0
	ggufTypeInt8    uint32 = 1
	ggufTypeUint16  uint32 = 2
	ggufTypeInt16   uint32 = 3
	ggufTypeUint32  uint32 = 4
	ggufTypeInt32   uint32 = 5
	ggufTypeFloat32 uint32 = 6
	ggufTypeBool    uint32 = 7
	ggufTypeString  uint32 = 8
	ggufTypeArray   uint32 = 9
	ggufTypeUint64  uint32 = 10
	ggufTypeInt64   uint32 = 11
	ggufTypeFloat64 uint32 = 12
)

func readGGUFString(r io.ReadSeeker) (string, error) {
	var length uint64
	if err := binary.Read(r, binary.LittleEndian, &length); err != nil {
		return "", err
	}
	if length > 1<<20 { // 1MB sanity limit
		return "", fmt.Errorf("string too long: %d", length)
	}
	buf := make([]byte, length)
	if _, err := io.ReadFull(r, buf); err != nil {
		return "", err
	}
	return string(buf), nil
}

func readUint32(r io.Reader) (uint32, error) {
	var v uint32
	err := binary.Read(r, binary.LittleEndian, &v)
	return v, err
}

// readGGUFScalarInt reads an integer-typed scalar value. It consumes bytes only
// when valueType is a recognized integer type; on a type mismatch it reads
// nothing and returns ok=false so the caller can fall back to skipGGUFValue
// (keeping the parser aligned).
func readGGUFScalarInt(r io.Reader, valueType uint32) (int, bool) {
	switch valueType {
	case ggufTypeUint8, ggufTypeInt8, ggufTypeBool:
		var v uint8
		if binary.Read(r, binary.LittleEndian, &v) == nil {
			return int(int8(v)), true
		}
	case ggufTypeUint16, ggufTypeInt16:
		var v uint16
		if binary.Read(r, binary.LittleEndian, &v) == nil {
			return int(int16(v)), true
		}
	case ggufTypeUint32, ggufTypeInt32:
		var v uint32
		if binary.Read(r, binary.LittleEndian, &v) == nil {
			return int(int32(v)), true
		}
	case ggufTypeUint64, ggufTypeInt64:
		var v uint64
		if binary.Read(r, binary.LittleEndian, &v) == nil {
			return int(int64(v)), true
		}
	}
	return 0, false
}

// readGGUFScalarFloat reads a float-typed scalar value, accepting integer
// types too (metadata authors sometimes write whole numbers as ints). Same
// consume-only-on-match contract as readGGUFScalarInt.
func readGGUFScalarFloat(r io.Reader, valueType uint32) (float64, bool) {
	switch valueType {
	case ggufTypeFloat32:
		var v float32
		if binary.Read(r, binary.LittleEndian, &v) == nil {
			return Float32Decimal(float64(v)), true
		}
	case ggufTypeFloat64:
		var v float64
		if binary.Read(r, binary.LittleEndian, &v) == nil {
			return v, true
		}
	default:
		if v, ok := readGGUFScalarInt(r, valueType); ok {
			return float64(v), true
		}
	}
	return 0, false
}

// Float32Decimal returns the shortest decimal that reads back as the
// same 32-bit float as v, so a float32 0.95 becomes 0.95 rather than
// 0.949999988079071. GGUF files store sampling values as float32, and the
// long form breaks the Configure form: the browser rejects 0.949999988079071
// for a field that steps by 0.05, and a form with a rejected field is not
// saved at all. A value that is not exactly a float32 (one a user typed)
// is returned unchanged.
func Float32Decimal(v float64) float64 {
	f := float32(v)
	if float64(f) != v {
		return v
	}
	d, err := strconv.ParseFloat(strconv.FormatFloat(v, 'g', -1, 32), 64)
	if err != nil {
		return v
	}
	return d
}

// repoFromURL extracts "org/repo" from a huggingface.co URL, returning ""
// for anything that doesn't look like a HF repo URL.
func repoFromURL(u string) string {
	for _, prefix := range []string{"https://huggingface.co/", "http://huggingface.co/", "huggingface.co/"} {
		if rest, ok := strings.CutPrefix(u, prefix); ok {
			rest = strings.TrimSuffix(rest, "/")
			if parts := strings.Split(rest, "/"); len(parts) == 2 && parts[0] != "" && parts[1] != "" {
				return rest
			}
			return ""
		}
	}
	return ""
}

// readGGUFArrayInts reads an array value (its element type, count, and elements;
// the outer array type has already been consumed) and returns fixed-size
// numeric/bool elements as ints. It always consumes the full value so the parser
// stays aligned. Returns nil for unsupported element types.
func readGGUFArrayInts(r io.ReadSeeker) []int {
	elemType, err := readUint32(r)
	if err != nil {
		return nil
	}
	var count uint64
	if binary.Read(r, binary.LittleEndian, &count) != nil {
		return nil
	}
	if count > 1<<20 { // sanity bound
		return nil
	}
	out := make([]int, 0, count)
	for i := uint64(0); i < count; i++ {
		v, ok := readGGUFScalarInt(r, elemType)
		if !ok {
			// Unsupported element type — consume the remainder generically so
			// the stream stays aligned, then bail.
			remaining := int64(count - i)
			if sz := ggufFixedSize(elemType); sz > 0 {
				r.Seek(remaining*sz, io.SeekCurrent)
			}
			return out
		}
		out = append(out, v)
	}
	return out
}

// ggufFixedSize returns the byte size of a fixed-size GGUF value type, or 0 for variable types.
func ggufFixedSize(t uint32) int64 {
	switch t {
	case ggufTypeUint8, ggufTypeInt8, ggufTypeBool:
		return 1
	case ggufTypeUint16, ggufTypeInt16:
		return 2
	case ggufTypeUint32, ggufTypeInt32, ggufTypeFloat32:
		return 4
	case ggufTypeUint64, ggufTypeInt64, ggufTypeFloat64:
		return 8
	default:
		return 0
	}
}

// maxVocabSize bounds a vocabulary size read from a file. Real
// vocabularies are at most a few hundred thousand tokens; the count comes
// straight from the file, and a damaged or hostile one could claim 2^40
// (or, cast to int, a negative number). VocabSize feeds tensor-size and
// KL-logits estimates, so an implausible count is treated as unknown.
const maxVocabSize = 1 << 24

// plausibleVocab returns count as a vocabulary size, or 0 (unknown) when
// it is beyond maxVocabSize.
func plausibleVocab(count uint64) int {
	if count > maxVocabSize {
		return 0
	}
	return int(count)
}

// readGGUFArrayHeader reads an array value's element type and element
// count, leaving the reader positioned at the first element.
func readGGUFArrayHeader(r io.ReadSeeker) (elemType uint32, count uint64, ok bool) {
	if err := binary.Read(r, binary.LittleEndian, &elemType); err != nil {
		return 0, 0, false
	}
	if err := binary.Read(r, binary.LittleEndian, &count); err != nil {
		return 0, 0, false
	}
	return elemType, count, true
}

// skipGGUFArrayBody seeks past an array body whose element type and count
// have already been read. String arrays are stepped one length at a time;
// fixed-size element arrays are a single seek.
func skipGGUFArrayBody(r io.ReadSeeker, elemType uint32, count uint64) {
	if sz := ggufFixedSize(elemType); sz > 0 {
		r.Seek(int64(count)*sz, io.SeekCurrent)
		return
	}
	for i := uint64(0); i < count; i++ {
		var length uint64
		if binary.Read(r, binary.LittleEndian, &length) != nil {
			return
		}
		r.Seek(int64(length), io.SeekCurrent)
	}
}

func skipGGUFValue(r io.ReadSeeker, valueType uint32) {
	// Fixed-size types: seek past
	if sz := ggufFixedSize(valueType); sz > 0 {
		r.Seek(sz, io.SeekCurrent)
		return
	}

	switch valueType {
	case ggufTypeString:
		var length uint64
		if binary.Read(r, binary.LittleEndian, &length) != nil {
			return
		}
		r.Seek(int64(length), io.SeekCurrent)

	case ggufTypeArray:
		elemType, count, ok := readGGUFArrayHeader(r)
		if !ok {
			return
		}
		skipGGUFArrayBody(r, elemType, count)
	}
}

// pleTensorName is the tensor llama.cpp marks TENSOR_READ_LAZY: the
// per-layer / n-gram embedding table. The name is shared across every
// architecture that carries one (Gemma-3N, Gemma-4, Qwen4-Exp), because
// they all reuse the same LLM_TENSOR_PER_LAYER_TOKEN_EMBD entry in
// llama.cpp's tensor-name table.
//
// Matching on the tensor name rather than the architecture is deliberate:
// eligibility for on-demand reading is a property llama.cpp assigns in
// create_tensor(), and the set of architectures using it grows. A name
// match picks up the next one for free; an architecture allowlist would
// need editing every time.
const pleTensorName = "per_layer_token_embd.weight"

// tokenEmbdTensorName is the input embedding table. llama.cpp leaves it
// host-mapped rather than copying it to a device — measured on every
// model in the corpus, including ones with no per-layer table at all — so
// a VRAM estimate must not count it either. Its size is read from the
// tensor block rather than computed from vocab x n_embd, because
// publishers routinely quantize it differently from the body: both UD
// quants measured keep it at Q8_0 inside a Q4 model.
const tokenEmbdTensorName = "token_embd.weight"

// outputTensorName is the output projection. A model without one reuses
// the input embedding for it (tied embeddings).
const outputTensorName = "output.weight"

// classifierTensorNames are the classification head tensors llama.cpp's
// rank pooling applies: cls is the hidden projection, cls.output the
// projection to the score. A bge reranker has both, a Qwen3 reranker only
// cls.output.
var classifierTensorNames = map[string]bool{"cls.weight": true, "cls.output.weight": true}

// markovHeadTensorName is the Markov head that makes a DFlash file a
// DSpark head; llama.cpp checks for the same tensor.
const markovHeadTensorName = "markov_w1.weight"

// selectorHeadTensorName is the selector that makes a DFlash file a
// DFlash2 head (llama.cpp v1.1.0, src/models/dflash.cpp).
const selectorHeadTensorName = "selector_hidden.weight"

// nextnTensorSuffix ends the MTP block's projection tensor,
// blk.N.nextn.eh_proj.weight — the one llama.cpp looks for to decide a
// file has MTP layers, and aborts without.
const nextnTensorSuffix = ".nextn.eh_proj.weight"

// blockTensorPrefix and trunkBlock0Prefix bound the per-layer tensors.
// Every architecture names them blk.N.*, so seeing which N are present
// says whether a file holds a whole model or only some of its layers —
// without a table of per-architecture tensor names to keep current.
const (
	blockTensorPrefix = "blk."
	trunkBlock0Prefix = "blk.0."
)

// tensorScan is one pass over the tensor-info block: the two tensor sizes
// the VRAM estimate needs, plus the block layout IsMTPHead reads. A scan
// that can't be completed returns the zero value, so an unreadable table
// classifies nothing.
type tensorScan struct {
	PLEBytes        int64
	TokenEmbdBytes  int64
	OutputBytes     int64
	HasBlockTensors bool
	HasTrunkBlock0  bool
	HasOutput       bool // an output.weight tensor; see GGUFMeta.HasOutputTensor
	HasClassifier   bool // a classification head tensor; see GGUFMeta.HasClassifierHead
	HasMarkovHead   bool // a markov_w1.weight tensor; see GGUFMeta.HasMarkovHead
	HasSelectorHead bool // a selector_hidden.weight tensor; see GGUFMeta.HasSelectorHead
	HasNextN        bool // an MTP projection tensor; see GGUFMeta.HasNextNTensors
	// NoGPUKernelBytes sums the tensors of a type no GPU backend runs; see
	// GGUFMeta.NoGPUKernelBytes.
	NoGPUKernelBytes int64
	// ExpertBytes sums the expert tensors; expertLayerSet holds the layer
	// numbers they belong to.
	ExpertBytes    int64
	expertLayerSet map[int]bool
	// expertLayerBytes is ExpertBytes by layer number.
	expertLayerBytes map[int]int64
	// complete is false when the tensor table could not be read to its end
	// or the file ends before the last tensor's data: a damaged file, or one
	// still being copied in. The parse then leaves the checked flags unset,
	// so a later scan reads the file again.
	complete bool
}

// ggmlTypePTQ1_0 is GGML_TYPE_PTQ1_0, the ternary type of ggml v1.3.0
// (llama.cpp v1.2.0, #29672).
const ggmlTypePTQ1_0 = 143

// noGPUKernelTypes are the ggml tensor types that upstream llama.cpp runs
// only on the CPU. PTQ1_0 has CPU kernels only: CUDA, ROCm and Vulkan have
// no code for it, and Metal and SYCL refuse it. With all layers on the
// GPU, Ternary-Bonsai-2-9B-PTQ1_0 put 577 MiB on an RTX A4000 and decoded
// at 3.6 tok/s, where its Q2_0 file put 2707 MiB there and ran at 109
// (compute2, v1.2.0, 2026-12-17).
var noGPUKernelTypes = map[uint32]bool{ggmlTypePTQ1_0: true}

// expertTensorPattern matches the MoE expert weights --n-cpu-moe moves:
// blk.N.ffn_{gate,up,down,gate_up}_exps.weight (and its scales). Shared
// experts are named _shexp and stay on the GPU, so they do not match.
var expertTensorPattern = regexp.MustCompile(`^blk\.(\d+)\.ffn_[a-z_]*_exps\.`)

// expertLayerSpan returns the first layer with experts and how many layers
// have them.
func (s tensorScan) expertLayerSpan() (first, count int) {
	return layerSpan(s.expertLayerSet)
}

func layerSpan(set map[int]bool) (first, count int) {
	first = -1
	for l := range set {
		if first < 0 || l < first {
			first = l
		}
	}
	if first < 0 {
		return 0, 0
	}
	return first, len(set)
}

// addExpertLayer records one more expert layer found in another shard.
// The per-shard sets are merged through the stored span, which assumes
// expert layers are contiguous — true of every MoE layout llama.cpp
// supports, where only a leading run of layers is dense.
// addExpertLayerBytes adds n bytes of expert tensors to layer l in
// ExpertLayerBytes, growing it as needed.
func (meta *GGUFMeta) addExpertLayerBytes(l int, n int64) {
	if l < 0 || n <= 0 {
		return
	}
	if l >= len(meta.ExpertLayerBytes) {
		meta.ExpertLayerBytes = append(meta.ExpertLayerBytes, make([]int64, l+1-len(meta.ExpertLayerBytes))...)
	}
	meta.ExpertLayerBytes[l] += n
}

func (meta *GGUFMeta) addExpertLayer(l int) {
	if meta.ExpertLayers == 0 {
		meta.ExpertLayerFirst, meta.ExpertLayers = l, 1
		return
	}
	last := meta.ExpertLayerFirst + meta.ExpertLayers - 1
	switch {
	case l < meta.ExpertLayerFirst:
		meta.ExpertLayers += meta.ExpertLayerFirst - l
		meta.ExpertLayerFirst = l
	case l > last:
		meta.ExpertLayers += l - last
	}
}

// scanTensorBlock reads the tensor-info block in a single pass, returning
// the PLE and token-embedding sizes (0 for a file that has no such tensor,
// or whose block can't be read) along with which per-layer blocks the file
// carries. The reader must be positioned at the start of the block, which
// is where the metadata scan leaves it.
//
// Sizes come from the gaps between tensor data offsets rather than from
// each tensor's dimensions and quantization type. Both are correct, but
// the offsets need no table of ggml block sizes, so a GGUF quantized with
// a type this build has never heard of still measures correctly — and
// there is a steady supply of new ones. The cost is that a computed size
// includes any alignment padding that follows the tensor, at most
// alignment-1 bytes against a table measured in gigabytes.
func scanTensorBlock(f io.ReadSeeker, tensorCount uint64, alignment int64) tensorScan {
	// A malformed count would otherwise have us loop for a very long time
	// on a file that isn't going to yield anything.
	const maxTensors = 1 << 20
	if tensorCount == 0 {
		return tensorScan{complete: true} // nothing to read (a split model's first shard)
	}
	if tensorCount > maxTensors || alignment <= 0 {
		return tensorScan{}
	}

	var scan tensorScan
	var pleOffset int64 = -1
	var embOffset int64 = -1
	expertLayerOf := map[int64]int{}
	var outOffset int64 = -1
	var expertOffsets, noGPUOffsets []int64
	offsets := make([]int64, 0, tensorCount)

	for i := uint64(0); i < tensorCount; i++ {
		name, err := readGGUFString(f)
		if err != nil {
			return tensorScan{}
		}
		nDims, err := readUint32(f)
		if err != nil || nDims > 4 {
			return tensorScan{}
		}
		// Dimensions are read past; the offsets alone give us the size.
		if _, err := f.Seek(int64(nDims)*8, io.SeekCurrent); err != nil {
			return tensorScan{}
		}
		ggmlType, err := readUint32(f)
		if err != nil {
			return tensorScan{}
		}
		var offset uint64
		if err := binary.Read(f, binary.LittleEndian, &offset); err != nil {
			return tensorScan{}
		}
		offsets = append(offsets, int64(offset))
		if noGPUKernelTypes[ggmlType] {
			noGPUOffsets = append(noGPUOffsets, int64(offset))
		}
		if name == pleTensorName {
			pleOffset = int64(offset)
		}
		if name == tokenEmbdTensorName {
			embOffset = int64(offset)
		}
		if name == outputTensorName {
			scan.HasOutput = true
			outOffset = int64(offset)
		}
		if classifierTensorNames[name] {
			scan.HasClassifier = true
		}
		if name == markovHeadTensorName {
			scan.HasMarkovHead = true
		}
		if name == selectorHeadTensorName {
			scan.HasSelectorHead = true
		}
		if strings.HasPrefix(name, blockTensorPrefix) && strings.HasSuffix(name, nextnTensorSuffix) {
			scan.HasNextN = true
		}
		if m := expertTensorPattern.FindStringSubmatch(name); m != nil {
			expertOffsets = append(expertOffsets, int64(offset))
			if l, err := strconv.Atoi(m[1]); err == nil {
				if scan.expertLayerSet == nil {
					scan.expertLayerSet = map[int]bool{}
				}
				scan.expertLayerSet[l] = true
				expertLayerOf[int64(offset)] = l
			}
		}
		if strings.HasPrefix(name, blockTensorPrefix) {
			scan.HasBlockTensors = true
			if strings.HasPrefix(name, trunkBlock0Prefix) {
				scan.HasTrunkBlock0 = true
			}
		}
	}
	// The data region starts after the tensor-info block, padded up to the
	// alignment; every offset above is relative to that point. The table
	// is whole; the file is complete when it reaches past the last
	// tensor's offset.
	infoEnd, err := f.Seek(0, io.SeekCurrent)
	if err != nil {
		return scan
	}
	dataStart := ((infoEnd + alignment - 1) / alignment) * alignment
	fileSize, err := f.Seek(0, io.SeekEnd)
	if err != nil || fileSize <= dataStart {
		return scan
	}
	scan.complete = fileSize-dataStart > slices.Max(offsets)

	// The block layout stands on its own: a file can carry layers while
	// having neither of the two tensors measured below.
	if pleOffset < 0 && embOffset < 0 && outOffset < 0 && len(expertOffsets) == 0 && len(noGPUOffsets) == 0 {
		return scan
	}

	// The next offset after a tensor bounds it. Scanning for the smallest
	// offset greater than ours avoids assuming the tensors were written in
	// offset order. When nothing follows, the tensor runs to the end of
	// the file.
	sizeAt := func(off int64) int64 {
		if off < 0 {
			return 0
		}
		next := fileSize - dataStart
		for _, o := range offsets {
			if o > off && o < next {
				next = o
			}
		}
		if next <= off {
			return 0
		}
		return next - off
	}
	scan.PLEBytes = sizeAt(pleOffset)
	scan.TokenEmbdBytes = sizeAt(embOffset)
	scan.OutputBytes = sizeAt(outOffset)
	for _, off := range noGPUOffsets {
		scan.NoGPUKernelBytes += sizeAt(off)
	}
	for _, off := range expertOffsets {
		n := sizeAt(off)
		scan.ExpertBytes += n
		if l, ok := expertLayerOf[off]; ok {
			if scan.expertLayerBytes == nil {
				scan.expertLayerBytes = map[int]int64{}
			}
			scan.expertLayerBytes[l] += n
		}
	}
	return scan
}

// ggufShardPattern matches a split GGUF filename like
// "model-00001-of-00005.gguf". The naming is llama.cpp's, shared by every
// publisher that splits with its tooling.
var ggufShardPattern = regexp.MustCompile(`^(.+)-(\d{5})-of-(\d{5})(\.gguf(?:_file)?)$`)

// MainlineGGUFSuffix marks a GGUF that a publisher renamed on purpose so
// that tools do not list it next to the repository's other GGUFs. Unsloth
// does this when a repository holds two layouts of one model: the root
// files need Unsloth's own llama.cpp build, and the copies in a
// "Mainline_Support" folder, named "*.gguf_file", are for mainline
// llama.cpp. The file is a normal GGUF and is saved as "*.gguf".
const MainlineGGUFSuffix = ".gguf_file"

// IsMainlineGGUF reports whether a repository file is a renamed GGUF (see
// MainlineGGUFSuffix).
func IsMainlineGGUF(name string) bool {
	return strings.HasSuffix(strings.ToLower(name), MainlineGGUFSuffix)
}

// IsGGUFName reports whether a repository file is a GGUF the downloader
// can list: a plain ".gguf" or a renamed one (see MainlineGGUFSuffix).
func IsGGUFName(name string) bool {
	return strings.HasSuffix(strings.ToLower(name), ".gguf") || IsMainlineGGUF(name)
}

// LocalGGUFName is the name a repository file is saved under: a renamed
// GGUF (see MainlineGGUFSuffix) gets its ".gguf" back, so llama.cpp and
// the model scan see it. Other names are unchanged.
func LocalGGUFName(name string) string {
	if IsMainlineGGUF(name) {
		return name[:len(name)-len("_file")]
	}
	return name
}

// SplitShardName reads a split GGUF filename: the name before the shard
// suffix and the shard count. ok is false for an unsplit file.
func SplitShardName(filename string) (base string, total int, ok bool) {
	m := ggufShardPattern.FindStringSubmatch(filename)
	if m == nil {
		return "", 0, false
	}
	total, _ = strconv.Atoi(m[3])
	return m[1], total, true
}

// ExpandShards returns every shard filename of a split GGUF, or a
// single-element slice for an unsplit one.
func ExpandShards(filename string) []string {
	base, total, ok := SplitShardName(filename)
	if !ok {
		return []string{filename}
	}
	ext := ggufShardPattern.FindStringSubmatch(filename)[4]
	shards := make([]string, total)
	for i := range total {
		shards[i] = fmt.Sprintf("%s-%05d-of-%05d%s", base, i+1, total, ext)
	}
	return shards
}

// scanShardsForPLE looks for the per-layer embedding table in the sibling
// shards of a split GGUF.
//
// A split model's first shard — the one the registry records and the one
// callers hand to ParseGGUFMeta — holds all the metadata and, in the
// splits publishers actually ship, no tensors at all. So the architecture
// parses correctly from it while the tensor table, and with it the
// embedding table's size, sits in a later shard. Without this the
// per-layer embedding control never appears for exactly the models that
// have one, since a table big enough to matter belongs to a model big
// enough to be split.
//
// It returns ok=false for an unsplit file. For a split one it reports
// the first shard that carries each table (0 when none does, or when
// siblings are not on disk yet) and the expert tensors summed over every
// other shard.
func scanShardsForTensors(path string) (tensorScan, bool) {
	dir, name := filepath.Split(path)
	shards := ExpandShards(name)
	if len(shards) < 2 {
		return tensorScan{}, false
	}
	out := tensorScan{complete: true}
	for _, sh := range shards {
		if sh == name {
			continue // already parsed by the caller
		}
		f, err := os.Open(filepath.Join(dir, sh))
		if err != nil {
			out.complete = false // a shard not on disk yet
			continue
		}
		meta, err := ParseGGUFMetaFrom(f)
		f.Close()
		if err != nil {
			out.complete = false
			continue
		}
		out.HasNextN = out.HasNextN || meta.HasNextNTensors
		out.complete = out.complete && meta.NextNChecked
		if out.PLEBytes == 0 {
			out.PLEBytes = meta.PLEBytes
		}
		if out.TokenEmbdBytes == 0 {
			out.TokenEmbdBytes = meta.TokenEmbdBytes
		}
		if out.OutputBytes == 0 {
			out.OutputBytes = meta.OutputBytes
		}
		out.HasOutput = out.HasOutput || meta.HasOutputTensor
		out.HasClassifier = out.HasClassifier || meta.HasClassifierHead
		out.ExpertBytes += meta.ExpertBytes
		out.NoGPUKernelBytes += meta.NoGPUKernelBytes
		for l, n := range meta.ExpertLayerBytes {
			if n > 0 {
				if out.expertLayerBytes == nil {
					out.expertLayerBytes = map[int]int64{}
				}
				out.expertLayerBytes[l] += n
			}
		}
		for l := meta.ExpertLayerFirst; l < meta.ExpertLayerFirst+meta.ExpertLayers; l++ {
			if out.expertLayerSet == nil {
				out.expertLayerSet = map[int]bool{}
			}
			out.expertLayerSet[l] = true
		}
	}
	return out, true
}
