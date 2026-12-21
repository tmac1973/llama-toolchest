package models

import (
	"fmt"
	"math"
	"os"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

const vramOverheadGB = 0.2 // fixed overhead for compute buffers, scratch space, etc.

// BytesToGiB converts bytes to gibibytes (binary, 1024³).
func BytesToGiB(b int64) float64 {
	return float64(b) / (1024 * 1024 * 1024)
}

// EstimateVRAM returns a rough VRAM estimate in GB based on file size alone.
// Used as a fallback when GGUF metadata isn't available.
func EstimateVRAM(sizeBytes int64) float64 {
	return float64(sizeBytes)*1.1/(1024*1024*1024) + vramOverheadGB
}

// KVCacheF8 is llama.cpp's 8-bit floating-point KV cache type (b12274).
// It is offered only as a user choice: the fitter, Autoconfig and the
// recommender pick q8_0 until f8_e4m3 has been benchmarked against it.
const KVCacheF8 = "f8_e4m3"

// kvBytesPerElem returns the bytes consumed per KV-cache element for a given
// cache quantization (quantized caches carry a small per-block scale).
func kvBytesPerElem(kvCacheQuant string) float64 {
	switch kvCacheQuant {
	case KVCacheF8:
		return 1.0 // 8 bits; any scale is one per tensor, not per block
	case "q4_0":
		return 0.5625 // 4.5 bits = 0.5625 bytes (4 bits + 0.5 bit block scale)
	case "q8_0":
		return 1.0625 // 8.5 bits (8 bits + 0.5 bit block scale)
	default:
		return 2.0 // f16
	}
}

// KVCacheGB returns the estimated KV cache size in GB at the given context size.
//
// When the model carries precomputed per-token KV factors (KVFullPerTok /
// KVSWAPerTok), it uses them — these capture per-layer grouped-query attention
// and sliding-window attention, which matter enormously for architectures like
// gemma-4 (most layers cache only the sliding window, and global layers use far
// fewer KV heads). Otherwise it falls back to the uniform full-attention
// estimate.
func (m *Model) KVCacheGB(ctx int, kvCacheQuant string) float64 {
	if ctx == 0 {
		ctx = m.ContextLength
	}
	if ctx == 0 {
		ctx = 2048
	}
	swa := ctx
	if m.SlidingWindow > 0 && m.SlidingWindow < ctx {
		swa = m.SlidingWindow
	}
	return m.kvCacheGiBFor(ctx, kvCacheQuant, swa)
}

// defaultServerSlots is llama-server's own --parallel when the config sets
// none: four sequences sharing the cache.
const defaultServerSlots = 4

// serverSlots is how many conversations llama-server serves for cfg.
func serverSlots(cfg *ModelConfig) int {
	if cfg.Parallel <= 0 {
		return defaultServerSlots
	}
	return cfg.Parallel
}

// swaCells is how many positions llama.cpp's sliding-window cache holds:
// the window for every sequence, plus a micro-batch, padded to 256 — not
// the window alone. gemma-4-12B at 32K held 1.91 GiB against 0.81
// estimated from the window, and 1024 x 4 + 512 cells predicts it exactly.
//
// Separate slots each keep a cache of their own, so each holds its window
// and a micro-batch: gpt-oss-20b at 64K and 4096 held 0.29 GiB more with
// four separate slots than with the pool, three micro-batches more.
func swaCells(m *Model, cfg *ModelConfig, ctx, ub int) int {
	if m.SlidingWindow <= 0 {
		return ctx
	}
	if cfg.Parallel >= 2 && !cfg.SharedContext {
		per := (m.SlidingWindow + ub + 255) / 256 * 256
		if share := ctx / cfg.Parallel; ctx > 0 && per > share {
			per = share
		}
		return per * cfg.Parallel
	}
	n := m.SlidingWindow*serverSlots(cfg) + ub
	n = (n + 255) / 256 * 256
	if ctx > 0 && n > ctx {
		n = ctx
	}
	return n
}

// EmbeddingsTied reports whether the model's output layer reuses its input
// embedding: recorded from the tensor table where it was read, and assumed
// for the gemma family otherwise, which ties throughout.
func (m *Model) EmbeddingsTied() bool {
	return m.OutputTied || strings.HasPrefix(m.Arch, "gemma")
}

// kvCacheGiBFor is the attention cache with swaTokens positions cached on
// sliding-window layers.
func (m *Model) kvCacheGiBFor(ctx int, kvCacheQuant string, swaTokens int) float64 {
	if ctx == 0 {
		ctx = m.ContextLength
	}
	if ctx == 0 {
		ctx = 2048
	}
	bpe := kvBytesPerElem(kvCacheQuant)

	if m.KVFullPerTok > 0 || m.KVSWAPerTok > 0 {
		if swaTokens <= 0 || swaTokens > ctx {
			swaTokens = ctx
		}
		// PerTok sums already include both K and V across their layers.
		elems := float64(ctx)*float64(m.KVFullPerTok) + float64(swaTokens)*float64(m.KVSWAPerTok)
		return elems * bpe / (1024 * 1024 * 1024)
	}

	// Legacy fallback for records parsed before per-token factors existed.
	return EstimateKVCacheGB(m.NLayers, m.NKVHead, m.NHead, m.NEmbd, ctx, kvCacheQuant)
}

// EstimateKVCacheGB returns the estimated KV cache size in GB assuming uniform
// full attention. Used as a fallback by Model.KVCacheGB when richer per-layer
// metadata isn't available.
//
// Formula: 2 (K+V) × n_layers × n_kv_head × head_dim × ctx × bytes_per_element
func EstimateKVCacheGB(nLayers, nKVHead, nHead, nEmbd, contextSize int, kvCacheQuant string) float64 {
	if nLayers == 0 || nEmbd == 0 {
		return 0
	}

	// If KV heads not specified, fall back to full attention (n_kv_head = n_head)
	kvHeads := nKVHead
	if kvHeads == 0 {
		kvHeads = nHead
	}
	if kvHeads == 0 {
		return 0
	}

	// Head dimension
	headDim := nEmbd
	if nHead > 0 {
		headDim = nEmbd / nHead
	}

	// Default context if not set
	ctx := contextSize
	if ctx == 0 {
		ctx = 2048
	}

	// 2 (K + V) × layers × kv_heads × head_dim × context × bytes
	totalBytes := 2.0 * float64(nLayers) * float64(kvHeads) * float64(headDim) * float64(ctx) * kvBytesPerElem(kvCacheQuant)

	return totalBytes / (1024 * 1024 * 1024)
}

// VRAMEstimateForConfig returns the total estimated VRAM for a model with
// the given configuration. This is the primary function used by the UI.
func VRAMEstimateForConfig(m *Model, cfg *ModelConfig) float64 {
	if m.NLayers == 0 || m.NEmbd == 0 {
		// No GGUF metadata — fall back to rough estimate
		return EstimateVRAM(m.SizeBytes)
	}
	// ContextSize 0 means "Model Default" in the UI; llama-server resolves
	// that to the model's trained context length at load time, so estimate
	// against that, not the bare 2048 fallback in KVCacheGB.
	ctx := cfg.ContextSize
	if ctx == 0 {
		ctx = m.ContextLength
	}
	return VRAMEstimateForConfigOn(m, cfg, DeviceCountForConfig(cfg, 0))
}

// The estimate's coefficients: what a llama.cpp backend allocates beyond
// the weights and caches, which the file cannot say. They are empirical,
// fitted to llama.cpp's own buffer report and the card counters on
// measured loads (vram_corpus_test.go holds the points; see
// plan/ple-vram-findings.md for the method), and each set is held to the
// same rule: on every point of its backend the estimate lands at or above
// what the hardware used. Telling someone a model fits when it does not
// is the failure worth avoiding.
//
// The backends differ enough to need separate sets. On the same model,
// context and micro-batch, ROCm's graph scratch and per-card overhead ran
// several times CUDA's, and Qwen3.8-Flash-Next's sparse-attention scratch,
// 24 GiB on ROCm, did not appear on CUDA at all.

// computeCoeffs is graph scratch on one device, in GiB:
// base + perUB·ubatch + perCtx·context + perUBCtx·ubatch·context.
type computeCoeffs struct {
	base, perUB, perCtx, perUBCtx float64
}

func (c computeCoeffs) at(ub, ctx int) float64 {
	return c.atMask(ub, ctx, ctx)
}

// atMask is at with the context term taken at maskCtx: the positions one
// attention mask spans (maskContext).
func (c computeCoeffs) atMask(ub, ctx, maskCtx int) float64 {
	u, x := float64(ub), float64(ctx)
	return c.base + c.perUB*u + c.perCtx*x + c.perUBCtx*u*float64(maskCtx)
}

// denseActivationsPerUB is what a dense attention-only model's graph
// holds per micro-batch token, in GiB: the feed-forward's gate, up and
// product (3 × feed_forward_length) and four rows of the model's width,
// in f32. The single-card coefficient (51K values a token) came from
// models with narrow experts; wide dense ones need more. On one R9700
// (b13560) Muse Glimmer 1.5 (19,968 and 6,656 wide: 86.5K) reserved
// 85K values a token, 0.25 GiB over that coefficient at a 2,048
// micro-batch, and Gemma 4 12B (15,360 and 3,840: 61K) 60.6K. Zero for
// mixture-of-experts, recurrent and looped models, and records parsed
// before version 22, which keep the coefficient.
func denseActivationsPerUB(m *Model) float64 {
	if m.FFNLength <= 0 || m.NEmbd <= 0 || m.ExpertLayers > 0 || m.ExpertBytes > 0 ||
		m.RecurrentStateBytes > 0 || m.LoopSlots > 0 {
		return 0
	}
	return float64(3*m.FFNLength+4*m.NEmbd) * 4 / (1 << 30)
}

// maskContext is how many positions one attention mask spans. With the
// conversations in one pool (llama-server's default, or Shared Context)
// it is the whole context. With separate slots each one is a stream of
// its own, and the mask spans one slot's share: Qwen3.6-35B-A3B at 131K
// and a 2048 micro-batch, split by layer over two A4000s, used 24.5 GiB
// with the default pool and 21.5 with four separate slots, which is four
// pipeline copies of the difference.
func maskContext(cfg *ModelConfig, ctx int) int {
	if cfg.Parallel >= 2 && !cfg.SharedContext {
		return ctx / cfg.Parallel
	}
	return ctx
}

// pipelineOff reports whether llama.cpp runs a layer split without
// pipeline parallelism, so with one copy whatever the room. It needs
// every layer and the output on the GPUs, and no tensor overrides,
// which --n-cpu-moe is made of, and no MoE cache (llama_context, the
// pipeline_parallel condition). On compute2 every such load logged
// "sched copies = 1".
//
// The loop-core layout moves blocks with --override-tensor, so it too
// runs with one copy.
func pipelineOff(m *Model, cfg *ModelConfig) bool {
	return cfg.CPUMoE > 0 || cfg.MoECacheMiB > 0 || (cfg.GPULayers > 0 && cfg.GPULayers <= m.NLayers) ||
		extraFlagsTurnPipelineOff(m, cfg.ExtraFlags) || LoopLayoutApplies(m, cfg, 2)
}

// extraFlagsTurnPipelineOff reports whether Extra Flags do what
// pipelineOff looks for in the config's own fields: a tensor override
// written by hand (-ot), experts in system memory, a MoE cache, or fewer
// GPU layers than the model has. llama-server reads Extra Flags after the
// config's fields, so they count the same.
func extraFlagsTurnPipelineOff(m *Model, raw string) bool {
	if raw == "" {
		return false
	}
	for _, f := range parseExtraFlags(raw) {
		switch f.key {
		case "ot", "override-tensor", "cmoe", "cpu-moe":
			if f.value != "false" {
				return true
			}
		case "ncmoe", "n-cpu-moe", "moe-cache-mib":
			if n, err := strconv.Atoi(f.value); err == nil && n > 0 {
				return true
			}
		case "ngl", "gpu-layers", "n-gpu-layers":
			if n, err := strconv.Atoi(f.value); err == nil && n >= 0 && n <= m.NLayers {
				return true
			}
		}
	}
	return false
}

type vramCoefficients struct {
	// single is the graph scratch of a model on one device; tensor is per
	// device of a tensor-parallel split, where the cards act as one; layer
	// is per device of a layer split, where llama.cpp runs the cards as a
	// pipeline with several copies of the graph in flight.
	single, tensor, layer computeCoeffs
	// indexerScratchCopies scales a sparse-attention model's ranking
	// scratch (context x micro-batch, f32) on every device.
	indexerScratchCopies float64
	// fusedIndexerScratchCopies, when set, replaces indexerScratchCopies
	// on builds from versionFusedIndexer, where llama.cpp always runs its
	// fused indexer; fusedIndexerTensorCopies on a tensor-parallel split.
	fusedIndexerScratchCopies, fusedIndexerTensorCopies float64
	// fusedIndexerCacheValues, when set, is how many values of the KV
	// cache's K type the indexer's key cache holds per key element on
	// such builds (the MTP layer's at f16, as its KV cache is).
	fusedIndexerCacheValues float64
	// indexerCopied: a pipelined layer split keeps the indexer's scratch
	// once for every graph in flight, as it does the attention masks.
	indexerCopied bool
	// indexerCacheAtKType stores the sparse-attention key cache at the KV
	// cache's K type, when that is quantized, rather than f32.
	indexerCacheAtKType bool
	// Overhead llama.cpp does not itemise: on the first device and on
	// each further one.
	overheadFirst, overheadExtra float64
	// More memory llama.cpp does not itemise, which a load does not show
	// yet: the backend takes it during the first requests and keeps it.
	// indexerRuntime is per device of a model with sparse attention;
	// draftRuntime is once, for a speculative draft context.
	indexerRuntime, draftRuntime float64
	// A hybrid model's linear-attention state, per recurrent layer and
	// conversation, for a record without the state size from its file;
	// and how many copies a layer split keeps (from versionOneRecurrentCopy
	// on a set with layerPipeline: one).
	recurrentPerLayerSeq, recurrentLayerSplitCopies float64
	// recurrentPerDraftToken: with speculative decoding the recurrent
	// layers keep what undoing a rejected draft needs: a state copy per
	// draft token, or on newer builds the pending tokens' inputs
	// (draftRecurrentGiB).
	recurrentPerDraftToken bool
	// quantKVScratch: with a quantized KV cache, each device holds one
	// attention layer's K and V converted to f16 at the full context.
	quantKVScratch bool
	// quantKVDirectWide: flash attention reads a quantized cache as it is
	// on layers whose head size is over 256, with no f16 copy. ROCm
	// (b13560) picks its tile kernel there, which takes q8_0, and the
	// WMMA kernel, which needs f16, only up to 256: Gemma 4 12B (one 512
	// head on its full layers) reserved 245.0 MiB at 131,072 with f16 and
	// 245.5 with q8_0, where a copy is 256 MiB.
	quantKVDirectWide bool
	// expertOffloadScratch: with experts in system memory, the first
	// device holds one layer's experts while it works on them.
	expertOffloadScratch bool
	// specCompute is the draft context's graph scratch, on top of the
	// model's own, when speculative decoding is on.
	specCompute computeCoeffs
	// pipelineFallback: the set follows how llama.cpp sizes its masks and
	// pipeline copies. The context terms of layer and specCompute are
	// pipelineCopies attention masks, each spanning maskContext; a layer
	// split runs one copy where llama.cpp turns the pipeline off
	// (pipelineOff) or the copies do not fit the card (pipelineCopiesFit).
	pipelineFallback bool
	// layerCopyPerUB is the part of layer.perUB that is per pipeline
	// copy: the graph's other inputs, which the scheduler copies with the
	// mask.
	layerCopyPerUB float64
	// layerPipeline: a layer split follows the pipeline copies as
	// pipelineFallback has it, while one card and a tensor split keep
	// the set's own terms. layerSpecCompute is the draft context's
	// scratch on such a split, in specCompute's pipelined form.
	layerPipeline    bool
	layerSpecCompute computeCoeffs
	// noLayerQuantKVScratch: a layer split pays no quantKVScratch.
	noLayerQuantKVScratch bool
}

// versionFusedIndexer is b12606 (#32650), from which llama.cpp always
// runs the fused lightning indexer: it dropped the switch and the
// unfused fallbacks.
const versionFusedIndexer = 12606

// versionIndexedBias is b12801 (#33063), from which the CUDA and HIP
// flash attention kernels take Inkling 2's relative-position bias as an
// index into a compact table instead of a full score matrix
// (relAttnScratchGiB).
const versionIndexedBias = 12801

// versionSharedDraftCompute is b13338 (#34202), from which a draft
// context (MTP, DFlash, Eagle3 or a draft model) allocates its graphs in
// its target's compute buffers. The buffers grow to the larger of the two
// graphs on each device; they are no longer added (sharedDraftCompute).
const versionSharedDraftCompute = 13338

// versionOneRecurrentCopy is b12973, the first build a layer split was
// seen to keep one copy of the recurrent state on ROCm. When that began
// is not known; earlier builds keep the copies measured before.
const versionOneRecurrentCopy = 12973

// pipelineCopies is how many graphs llama.cpp keeps in flight on a layer
// split with pipeline parallelism (GGML_SCHED_MAX_COPIES). The scheduler
// gives each one its own copy of the graph's inputs, so the next
// micro-batch can be copied in while the last is computed; the other
// buffers are shared. The largest input by far is the attention mask, a
// micro-batch by the context in f16, on every card.
const pipelineCopies = 4

// rocmCoefficients come from two ROCm machines: a 4x Radeon AI PRO R9700
// box split tensor-parallel (eleven loads, four architectures), and one
// RX 9070 XT (eighteen loads, seven models, 2026-10-03). They are also
// the set used when the backend is not known, being the more cautious one.
var rocmCoefficients = vramCoefficients{
	// One card, the RX 9070 XT: the same as CUDA's to within noise — 0.10
	// GiB at 8K and 0.19-0.25 at 128K with a 512 micro-batch, 0.38-0.51 at
	// 32K with 2048.
	single: computeCoeffs{base: 0.04, perUB: 1.9e-4, perUBCtx: 1.75e-9},
	// Tensor-parallel, per card: linear in micro-batch, weakly in context,
	// 0.2911 MiB per micro-batch token and 0.0009 MiB per context token.
	tensor: computeCoeffs{perUB: 0.2911 / 1024, perCtx: 0.00090 / 1024},
	// Split by layer, per card, as on CUDA: four pipeline copies of the
	// attention mask and the graph's other inputs (layerPipeline). Two
	// R9700s on b12973 (asmodean, 2026-12-04), Qwen3.6-35B-A3B with a
	// q8_0 cache, 131K and 262K, micro-batches 512 to 2048: 1.42-4.91
	// GiB a card, up to 0.28 GiB above CUDA's terms, more at longer
	// context, hence the context term. No 8-bit cache scratch here
	// (noLayerQuantKVScratch): Qwen4-35B-A3B's cards held the same with
	// f16 and q8_0. The terms this replaced were a guess (6.5 times the
	// tensor split's) and came within 0.9 GiB of too little at 262K and
	// 2048.
	layer:          computeCoeffs{base: 0.10, perUB: 2.95e-4, perCtx: 1.1e-6, perUBCtx: 7.95e-9},
	layerCopyPerUB: pipelineCopies * 2.4e-5,
	layerPipeline:  true,
	// See layer.
	noLayerQuantKVScratch: true,
	// The draft context on a layer split, CUDA's form with a smaller
	// base: Qwen3.6-35B-A3B's MTP context held 2.25 GiB at 262K and 1024
	// with four copies, 2.52 estimated.
	layerSpecCompute: computeCoeffs{base: 0.25, perUB: pipelineCopies * 6.5e-5, perUBCtx: pipelineCopies * 2.0 / (1 << 30)},
	// About six tensors of context x micro-batch at once while ranking,
	// on b10679 (Flash-Next, four cards tensor-parallel).
	indexerScratchCopies: 5.69,
	// With the fused indexer, much less, and not copied by the pipeline.
	// Qwen4-35B-A3B on two R9700s, b12973: split by layer, 5.3-5.7 bytes
	// a card per micro-batch token and context position above
	// Qwen3.6-35B-A3B's cards, with four copies and with one (the
	// pipeline turned itself off at 512K and 2048), so 1.4 f32 copies;
	// tensor-parallel, 6.3-7.0 above the tensor terms, so 1.75.
	fusedIndexerScratchCopies: 1.4,
	fusedIndexerTensorCopies:  1.75,
	// Its key cache: 1360 MiB for ten layers at 512K with a q8_0 cache,
	// 1280 for ten at 262K with f16, 256 for the MTP layer at 512K (f16
	// whatever the cache): two values per key element at the K type.
	fusedIndexerCacheValues: 2,
	// 0.21-0.37 GiB on the RX 9070 XT alone; about 0.6 a card more across
	// the R9700s, which the further cards' figure still covers.
	overheadFirst: 0.40,
	overheadExtra: 0.85,
	// The figures above are from loads. Requests add more, then it stays
	// flat from a 4K prompt to a 100K one (v1.1.1, one R9700, 128K f16):
	// a dense 14B and Qwen3.6-35B-A3B stayed within 0.08 GiB of the
	// estimate after them, but Qwen4-35B-A3B, with sparse attention, held
	// 0.20-0.22 GiB more at micro-batches of 512 and 1024, and 0.13 more
	// again with an MTP draft context. With an f16 cache at 160K that was
	// enough to fail the first chat on a card the estimate said it fit.
	indexerRuntime: 0.22,
	draftRuntime:   0.14,
	// Flat with context: the 27B held 0.60 GiB from 8,192 to 262,144
	// tokens, at llama.cpp's four conversations (0.0125 a layer, shared by
	// four). 1.75 GiB split by layer, hence the copies. b12973 kept one
	// copy over two R9700s, with MTP and without (0.25-0.29 GiB on the
	// 35B-A3Bs); the builds between were not measured.
	recurrentPerLayerSeq:      0.0125 / defaultServerSlots,
	recurrentLayerSplitCopies: 2.9,
	// The costs found on CUDA, seen on the RX 9070 XT: an 8-bit cache
	// added 0.48 GiB on Qwen3.5-4B at 128K (0.50 predicted), expert
	// offload 0.26 GiB on the 35B-A3B, and MTP the recurrent state seven
	// times over. MTP's draft scratch is smaller than CUDA's and nearly
	// flat with context: +0.15 to +0.22 GiB at 32K, +0.31 at 128K, and on
	// llama.cpp v1.0.0 0.36 at 262,144 (Qwen3.8-27B on the R9700, the
	// draft context's 0.32 and its h_nextn buffer). The context term was
	// six times that, 0.70 GiB at 262,144, and with the draft cache
	// counted twice it planned the 27B at half its context.
	recurrentPerDraftToken: true,
	quantKVScratch:         true,
	quantKVDirectWide:      true,
	expertOffloadScratch:   true,
	specCompute:            computeCoeffs{base: 0.30, perUBCtx: 4.5e-10},
}

// cudaCoefficients come from compute2 (3x RTX A4000, build v0.5.0-cuda):
// 29 loads of nine models (dense, hybrid, mixture-of-experts, sliding
// window, sparse attention), on one card and split by layer over three,
// at 8K to 128K context and micro-batches of 512 and 2048, with and
// without an 8-bit KV cache, experts in system memory and MTP.
var cudaCoefficients = vramCoefficients{
	// One card: 0.10 GiB at 8K and 0.21 at 128K with a 512 micro-batch,
	// 0.51 at 32K with 2048 — the context term grows with the
	// micro-batch, so it is a product.
	single: computeCoeffs{base: 0.03, perUB: 1.9e-4, perUBCtx: 1.75e-9},
	// Tensor-parallel, per card, from compute2's benchmark runs (two
	// A4000s, 131K, v0.8.0 and v0.9.0): 0.27 GiB (Spark-X2.6-4B) to 0.62
	// (Qwen3.6-35B-A3B) with a 512 micro-batch, 0.92 for the 4B with 2048.
	// No pipeline copies here, so the context term is one attention mask,
	// a quarter of the layer split's. The base is high for the 4B points
	// because the same config read up to 0.4 GiB apart from one run to
	// the next, and it covers the highest.
	tensor: computeCoeffs{base: 0.62, perUB: 1.0e-4, perUBCtx: 7.95e-9 / pipelineCopies},
	// Split by layer, per card: 0.19 GiB at 8K to 0.66 at 128K with a 512
	// micro-batch, 1.13 at 32K and 2.47 at 128K with 2048.
	// The base covers granite-30B, whose cards held 0.37 GiB at 32K where
	// the 8B's held 0.25: wider feed-forward layers take more.
	//
	// The context term is the attention masks of four graphs in flight
	// (pipelineCopies), one f16 value per micro-batch token and context
	// position in each: 4 x 2 bytes is 7.45e-9 GiB, and the fit came out
	// at 7.95e-9. When the copies do not fit, llama.cpp retries with one
	// and the term is a quarter of this. On compute2 (v0.8.0 and v0.9.0,
	// two A4000s, 131K) Qwen3.6-35B-A3B at a 4096 micro-batch used 23.5
	// GiB less its projector, where four masks a card would need 30.8,
	// and llama.cpp reported 3.82 GiB of compute buffers in all. The 4B
	// models at 2048 kept their four, at 2.3-2.5 GiB a card.
	layer: computeCoeffs{base: 0.10, perUB: 2.95e-4, perUBCtx: 7.95e-9},
	// Flash-Next's cards with no other scratch held 0.30 GiB at 32K and
	// 0.92 at 128K. Half a copy is one f16 mask for the indexer, the type
	// llama.cpp v0.9.0 gives it with its fused indexer; like the attention
	// mask it is a graph input, so a pipelined split copies it. v0.9.0
	// with the experts of 34 layers in system memory (one copy) on two
	// A4000s stays 0.7-0.9 GiB under the estimate at 32K and 128K; 0.7 is
	// for the three-card load on v0.5.0, which needed 0.65. With every
	// expert on three A4000s llama.cpp kept four copies, and at 2048 the
	// cards held 1.6 GiB more than one copy of this would explain.
	//
	// The key cache: 0.75 GiB for twelve layers at 128K with an f16 cache
	// (f32), 0.20 with q8_0 (the K type).
	indexerScratchCopies: 0.7,
	indexerCopied:        true,
	indexerCacheAtKType:  true,
	// 0.50-0.51 GiB on one card; 0.55-0.59 in all on three.
	overheadFirst: 0.53,
	overheadExtra: 0.04,
	// 0.0118 GiB per layer on the 27B, 0.008 on the 35B-A3B, the same on
	// one card as split by layer; seven times that with MTP drafting six
	// tokens.
	recurrentPerLayerSeq:      0.0125 / defaultServerSlots,
	recurrentLayerSplitCopies: 1,
	recurrentPerDraftToken:    true,
	// +0.16 to +0.24 GiB per card at 128K with an 8-bit cache, about one
	// attention layer's K and V at f16.
	quantKVScratch: true,
	// +1.5 GiB on Flash-Next's first card (one layer's experts are 1.49)
	// and +0.47 on the 35B-A3B's (0.68).
	expertOffloadScratch: true,
	// MTP's draft context: +0.4 to +0.64 GiB at 32K, and +0.38 (27B) to
	// +1.25 (35B-A3B) at 128K. With the recurrent copies below, every MTP
	// point stays at least 0.8 GiB above what it used.
	//
	// The draft context is a llama.cpp context of its own, with its own
	// pipeline copies, on the card that holds the MTP layer. It reserves
	// after the model's context, so it is the first to lose its copies:
	// Qwen3.6-35B-A3B at 2048 and 131K on two A4000s kept the model's four
	// and logged one for the drafter.
	//
	// Measured on its own (llama.cpp's report for the second context, the
	// same model and cards, v0.9.0): each copy holds one mask and about 65
	// KiB a micro-batch token besides. 2.01 GiB with four copies at 4096
	// and four slots of 32K, 1.31 GiB with one copy at 4096 and the 131K
	// pool. Everything but the base is per copy; the base is from the
	// corpus points above, and covers what llama.cpp does not itemise.
	specCompute:      computeCoeffs{base: 0.45, perUB: pipelineCopies * 6.5e-5, perUBCtx: pipelineCopies * 2.0 / (1 << 30)},
	pipelineFallback: true,
	// The same model's cards held 1197 MiB besides the masks with four
	// copies at 4096, 834 with one: 30 KiB a token per copy, a third of
	// layer.perUB for the four.
	layerCopyPerUB: pipelineCopies * 2.4e-5,
}

var activeVRAMBackend atomic.Value // string

// SetVRAMBackend chooses the coefficients the estimate uses: the llama.cpp
// backend of the build that will run ("cuda", "rocm", ...). Anything
// without a fitted set of its own uses ROCm's, the more cautious.
func SetVRAMBackend(backend string) {
	activeVRAMBackend.Store(backend)
}

var vramVersion atomic.Int64

// SetVRAMBuild chooses the coefficients for the build's backend, as
// SetVRAMBackend does, and records its llama.cpp version, which decides
// how some buffers are sized (draftRecurrentGiB).
func SetVRAMBuild(t Target) {
	SetVRAMBackend(t.Backend)
	vramVersion.Store(int64(max(0, t.Version)))
}

var vramDraftSharing atomic.Bool

// SetVRAMDraftSharing tells the estimate whether the router lets draft
// contexts share their target's compute buffers. Toolchest starts it with
// LLAMA_SHARE_COMPUTE_BUFFERS=0, so this is on only when the user turned
// sharing back on (process.DraftSharingOn).
func SetVRAMDraftSharing(on bool) {
	vramDraftSharing.Store(on)
}

var vramCardMiB atomic.Int64

// SetVRAMCardMiB tells the estimate how large one GPU is, in MiB, which
// decides whether llama.cpp's pipeline copies fit (pipelineCopiesFit).
// With cards of different sizes it is the largest, so a split is never
// planned at one copy where it would get four. Zero, the start, means
// not known: the copies are taken to fit.
func SetVRAMCardMiB(mib int) {
	vramCardMiB.Store(int64(max(0, mib)))
}

func coefficientsFor(backend string) *vramCoefficients {
	if backend == "cuda" {
		return &cudaCoefficients
	}
	return &rocmCoefficients
}

func activeCoefficients() *vramCoefficients {
	b, _ := activeVRAMBackend.Load().(string)
	return coefficientsFor(b)
}

// specDraftTokens is how many tokens a draft holds when the config does
// not say: llama.cpp's default --spec-draft-n-max.
const specDraftTokens = 16

// replayArchs are the architectures whose recurrent layers llama.cpp
// replays instead of keeping a state copy per draft token
// (llama_context's rs_replay, src/llama-context.cpp at b12676).
var replayArchs = map[string]bool{
	"qwen35": true, "qwen35moe": true, "qwen4exp": true, "clover_moe": true,
	"kimi_k3": true, "kimi_k31": true, "glm5_next": true, "bailingmoe3": true, "raon1": true,
	"nemochonk": true,
}

// replayTokenShare is what replay keeps per pending token, as a share of
// one conversation's state, for a record without
// RecurrentReplayTokenBytes: 2.3 % on Qwen3.8-27B and 2.6 % on 9B,
// rounded up.
const replayTokenShare = 0.03

// draftRecurrentGiB is the recurrent memory one conversation needs for
// speculative decoding on top of its state of perSeq GiB, so a draft that
// is partly rejected can be undone.
//
// Only the draft methods llama.cpp keeps rollback rows for need it (its
// need_n_rs_seq: every one but a separate draft model, which falls back
// to a checkpoint). They get --spec-draft-n-max of them. Before b12676
// each row is a full copy of the state. From b12676, the architectures in
// replayArchs keep one state and the inputs of the pending tokens, one
// more than the rows, and replay the accepted ones
// (ggml-org/llama.cpp#31669): 163 MiB instead of 599 MiB a conversation
// on Qwen3.8-27B with three draft tokens.
func draftRecurrentGiB(m *Model, cfg *ModelConfig, perSeq float64, version int) float64 {
	if !IsDraftMode(cfg.SpecType) || cfg.SpecType == "draft" {
		return 0
	}
	n := cfg.DraftMax
	if n <= 0 {
		n = specDraftTokens
	}
	if !replayArchs[m.Arch] || (version > 0 && version < versionGDNReplay) {
		return perSeq * float64(n)
	}
	perToken := BytesToGiB(m.RecurrentReplayTokenBytes)
	if perToken == 0 {
		perToken = perSeq * replayTokenShare
	}
	return perToken * float64(n+1)
}

// VRAMBreakdown is the estimate term by term, in GiB. The terms are named
// for what llama.cpp reports, so an estimate can be checked against a
// measured load piece by piece rather than only in total — which is what
// a total alone cannot do: the estimate this replaced was accurate on one
// model purely because a 27 GiB over-count of weights cancelled a 20 GiB
// under-count of everything else.
//
// Which measured figure each term answers to:
//
//	Weights, Aux    model buffers on a device
//	KVCache, SpecKV  the attention caches: the model's, and the draft
//	                 context's when speculative decoding is on
//	Recurrent       the linear-attention state buffers of a hybrid model
//	IndexerCache    the sparse-attention key cache
//	Compute         compute and output buffers
//	IndexerScratch  the compute buffers that grow with context times
//	                micro-batch on a sparse model or one with
//	                relative-position attention
//	Overhead        nothing — it is the remainder llama.cpp never itemises,
//	                the gap between its own accounting and the card counters
type VRAMBreakdown struct {
	Weights float64
	Aux     float64
	KVCache float64
	// SpecKV is the KV cache of the speculative draft context, which is
	// separate from the model's own and is not quantized.
	SpecKV float64
	// Recurrent is the state buffer of a hybrid model's linear-attention
	// layers. Unlike a KV cache it does not grow with the context.
	Recurrent      float64
	IndexerCache   float64
	Compute        float64
	IndexerScratch float64
	// MoECache is the GPU cache of experts kept in system memory
	// (--moe-cache-mib). llama.cpp reports it on a line of its own rather
	// than as a buffer; the memory report reads that line too.
	MoECache float64
	Overhead float64

	// Draft is not a term of its own: it is the part of Compute and
	// IndexerScratch that the draft context holds, which with MTP is on
	// the card that runs the MTP layer, the last. DraftCache is likewise
	// the part of IndexerCache that is the MTP layer's.
	Draft, DraftCache float64

	// CPURAM is not part of the GPU total: it is what the config keeps in
	// system memory instead — the weights and KV cache of layers left off
	// the GPU (gpu_layers below the layer count), expert layers kept on
	// the CPU (cpu_moe), and a projector kept in RAM (MmprojInRAM).
	CPURAM float64
}

// Total is the figure the UI shows.
func (b VRAMBreakdown) Total() float64 {
	return b.Weights + b.Aux + b.KVCache + b.SpecKV + b.Recurrent + b.IndexerCache + b.Compute + b.IndexerScratch + b.MoECache + b.Overhead
}

// Reported is the part of the estimate llama.cpp itemises while loading,
// which is what a measured buffer report can be compared against.
func (b VRAMBreakdown) Reported() float64 { return b.Total() - b.Overhead }

// VRAMEstimateForConfigOn estimates VRAM for a model spread over devices
// cards. The count matters because graph scratch and driver overhead are
// per device, not per model: the same config across four cards costs four
// times the scratch of one.
func VRAMEstimateForConfigOn(m *Model, cfg *ModelConfig, cards int) float64 {
	return VRAMBreakdownForConfigOn(m, cfg, cards).Total()
}

// VRAMBreakdownForConfigOn is VRAMEstimateForConfigOn with its terms kept
// apart. Same arithmetic; the split exists so each term can be measured.
func VRAMBreakdownForConfigOn(m *Model, cfg *ModelConfig, cards int) VRAMBreakdown {
	return vramBreakdownWith(activeCoefficients(), m, cfg, cards)
}

func vramBreakdownWith(co *vramCoefficients, m *Model, cfg *ModelConfig, cards int) VRAMBreakdown {
	return vramBreakdownOn(co, m, cfg, cards, float64(vramCardMiB.Load())/1024, int(vramVersion.Load()))
}

// vramBreakdownOn is the estimate on cards of cardGiB each, 0 when not
// known, for the llama.cpp build at vramBuildVersion (0 when not known,
// taken as current llama.cpp, as Target.Version is).
func vramBreakdownOn(co *vramCoefficients, m *Model, cfg *ModelConfig, cards int, cardGiB float64, vramBuildVersion int) VRAMBreakdown {
	if cards < 1 {
		cards = 1
	}
	// Estimate what llama-server is given, not what the form saved.
	if m.Kind() != KindChat {
		cfg = EmbeddingLaunchConfig(cfg, m)
	}
	ctx := cfg.ContextSize
	if ctx == 0 {
		ctx = m.ContextLength
	}

	var b VRAMBreakdown

	// Weights, less the parts llama.cpp holds host-mapped rather than on a
	// device. Two tensors do that on every model measured: the per-layer
	// embedding table where one exists, and the input embedding table,
	// which is mapped even on models with no per-layer table at all.
	//
	// A model with tied embeddings is the exception for the second: its
	// output layer reuses the input table, and llama.cpp keeps a copy of
	// it on the GPU for that (gemma-4: 0.4-0.7 GiB more than estimated).
	//
	// An encoder architecture has no output layer at all, so its table
	// stays mapped whatever its family (EmbeddingGemma 2: 136 MiB mapped,
	// 144 MiB on the GPU).
	resident := m.SizeBytes - m.PLEBytes
	if !m.EmbeddingsTied() || IsEncoderArch(m.Arch) {
		resident -= m.TokenEmbdBytes
	}
	if resident < 0 {
		resident = m.SizeBytes
	}
	// A built-in MTP layer is loaded only when MTP drafting is on; without
	// it llama.cpp leaves that layer off the GPU (Qwen3.6-35B-A3B: 0.72
	// GiB, one layer in 41). A tensor-parallel split loads it all the
	// same: Qwen4-35B-A3B held 0.6 GiB more without MTP than split by
	// layer (two R9700s, b12973).
	if m.NextNLayers > 0 && m.NLayers > m.NextNLayers && cfg.SpecType != "draft-mtp" && !(cards >= 2 && cfg.SplitMode == "tensor") {
		resident -= resident * int64(m.NextNLayers) / int64(m.NLayers)
	}
	onCPU := CPUWeightBytes(m, cfg)
	if onCPU > resident {
		onCPU = resident
	}
	b.Weights = BytesToGiB(resident - onCPU)
	b.CPURAM = BytesToGiB(onCPU)

	ub := cfg.EffectiveUBatchSize()
	// A non-causal model keeps no KV cache: llama.cpp reports none for
	// EmbeddingGemma 2 at any context. Decision models follow llama.cpp's
	// own rule instead (keepsKVCache).
	if m.keepsKVCache() {
		b.KVCache = m.kvCacheGiBFor(ctx, cfg.KVCacheQuant, swaCells(m, cfg, ctx, ub))
	}
	// llama.cpp keeps each layer's KV cache on the device that runs the
	// layer, so layers left on the CPU take their share of it to system
	// memory. Same "zero is not set" rule as the weights.
	if cfg.GPULayers > 0 && cfg.GPULayers < m.NLayers && m.NLayers > 0 {
		onGPU := b.KVCache * float64(cfg.GPULayers) / float64(m.NLayers)
		b.CPURAM += b.KVCache - onGPU
		b.KVCache = onGPU
	}

	// Graph scratch, per device.
	layerSplit := isLayerSplit(cfg, cards)
	// pipelined: a layer split whose terms count llama.cpp's pipeline
	// copies.
	pipelined := layerSplit && (co.pipelineFallback || co.layerPipeline)
	maskCtx := ctx
	if co.pipelineFallback || pipelined {
		maskCtx = maskContext(cfg, ctx)
	}
	perCard := co.single.atMask(ub, ctx, maskCtx)
	switch {
	case m.Kind() != KindChat:
		perCard = encoderComputeGiB(co, m, ub, ctx)
	case layerSplit:
		perCard = co.layer.atMask(ub, ctx, maskCtx)
	case cards >= 2:
		perCard = co.tensor.atMask(ub, ctx, maskCtx)
	default:
		if a := denseActivationsPerUB(m); a > co.single.perUB {
			perCard += (a - co.single.perUB) * float64(ub)
		}
	}
	// Not on a tensor-parallel split: the only such quantized-cache point
	// (ROCm, Flash-Next) is inside the fit of the tensor coefficients.
	tensorSplit := cards >= 2 && !layerSplit
	if co.quantKVScratch && !tensorSplit && !(layerSplit && co.noLayerQuantKVScratch) && cfg.KVCacheQuant != "" && cfg.KVCacheQuant != "f16" && m.KVFullPerTok > 0 && m.AttnLayers > 0 {
		// One full-attention layer, not the average of every attention
		// layer: on a sliding-window model the local layers hold only the
		// window. Muse Glimmer 1.5 (13 full layers of 52, 512 wide) on one
		// R9700 (b13560, q8_0) reserved 1 KiB more a context position
		// than its micro-batch terms, 1.0 GiB at 1M, where the average
		// layer (128 wide) gave a quarter of it.
		width := float64(m.KVFullPerTok) / float64(m.AttnLayers)
		if m.KVFullLayerWidth > 0 {
			width = float64(m.KVFullLayerWidth)
		}
		if co.quantKVDirectWide && m.KVFullKeyLength > 256 {
			width = 0
		}
		perCard += width * float64(ctx) * 2 / (1024 * 1024 * 1024)
	}
	b.Compute = float64(cards) * perCard
	// What the pipeline copies hold, which one copy would hold a
	// quarter of: the masks, and the graph's other inputs.
	var masks float64
	if layerSplit && m.Kind() == KindChat {
		masks = float64(cards) * (co.layer.perUBCtx*float64(maskCtx) + co.layerCopyPerUB) * float64(ub)
	}
	if co.expertOffloadScratch && cfg.CPUMoE > 0 && m.ExpertLayers > 0 {
		b.Compute += BytesToGiB(m.ExpertBytes / int64(m.ExpertLayers))
	}
	b.Compute += BytesToGiB(loopCPUExpertBytes(m, cfg))
	var spec, specCopies float64
	if IsDraftMode(cfg.SpecType) {
		// The drafter's context has a micro-batch of its own when one is
		// set (--spec-draft-n-ubatch), and its compute buffer follows it.
		dub := ub
		if cfg.DraftUBatchSize > 0 {
			dub = min(ub, cfg.DraftUBatchSize)
		}
		sc := co.specCompute
		if pipelined && co.layerPipeline {
			sc = co.layerSpecCompute
		}
		spec = sc.atMask(dub, ctx, maskCtx)
		specCopies = spec - sc.base
		if (cfg.SpecType == "draft-dflash" || cfg.SpecType == "draft-dspark") && spec < dflashDraftComputeGiB {
			spec = dflashDraftComputeGiB
		}
		if co.pipelineFallback && !layerSplit {
			// No pipeline on one card or tensor-parallel: one mask. On a
			// tensor split the draft context spans the cards as the
			// model's does, with its scratch on every one: Qwen3.6-35B-A3B
			// with MTP held 0.56 GiB a card more than without at 512, 1.4
			// more at 4096.
			spec -= specCopies * (pipelineCopies - 1) / pipelineCopies
			if cards >= 2 {
				spec *= float64(cards)
			}
		}
		b.Compute += spec
		b.Draft = spec
	}

	// copiedScratch is the part of IndexerScratch that a pipelined split
	// keeps once for every graph in flight.
	var copiedScratch float64
	// draftIdx is the part of IndexerScratch that is the draft context's.
	var draftIdx float64

	// Sparse attention: a key cache of its own, plus scratch that scales
	// with context times micro-batch on every device.
	if m.IndexerKeyLength > 0 {
		layers := m.AttnLayers
		if layers == 0 {
			layers = m.NLayers
		}
		bpe := 4.0
		if co.indexerCacheAtKType && cfg.KVCacheQuant != "" && cfg.KVCacheQuant != "f16" {
			bpe = kvBytesPerElem(cfg.KVCacheQuant)
		}
		mtpBPE := bpe
		fused := vramBuildVersion == 0 || vramBuildVersion >= versionFusedIndexer
		if fused && co.fusedIndexerCacheValues > 0 {
			values := co.fusedIndexerCacheValues
			if a, ok := archIndexerScratch[m.Arch]; ok && a.cacheValues > 0 {
				values = a.cacheValues
			}
			bpe = values * kvBytesPerElem(cfg.KVCacheQuant)
			mtpBPE = values * kvBytesPerElem("")
		}
		copies := co.indexerScratchCopies
		if fused && co.fusedIndexerScratchCopies > 0 {
			copies = co.fusedIndexerScratchCopies
			if tensorSplit && co.fusedIndexerTensorCopies > 0 {
				copies = co.fusedIndexerTensorCopies
			}
		}
		draftCopies := copies
		if a, ok := archIndexerScratch[m.Arch]; ok && fused && co.fusedIndexerScratchCopies > 0 && !tensorSplit {
			copies, draftCopies = a.main, a.draft
		}
		// The indexer ranks the whole context whatever the slots: four
		// separate slots took Flash-Next's attention masks down by their
		// share and left the rest as it was.
		perCard := copies * float64(ctx) * float64(ub) * 4 / (1024 * 1024 * 1024)
		// An MTP layer is an attention layer with an indexer of its own,
		// in the draft context, on the card that holds it: Qwen4-35B-A3B's
		// draft context held a key cache of 256 MiB at 512K and 1.7 GiB
		// more scratch than Qwen3.6-35B-A3B's at 262K and 1024.
		mtpLayers := 0
		if cfg.SpecType == "draft-mtp" {
			mtpLayers = m.NextNLayers
			if mtpLayers == 0 && cfg.MtpPath != "" && !cfg.MtpDisabled {
				// A separate MTP head is one block, with an indexer of
				// its own: NemoChonk-Nano's held 32 MiB of keys at
				// 131,072 (f16) and its context the scores.
				mtpLayers = 1
			}
		}
		mainLayers := float64(layers)
		if fused && co.fusedIndexerCacheValues > 0 && tensorSplit {
			// Tensor-parallel, every card keeps the whole key cache:
			// Qwen4-35B-A3B's two held 680 MiB each at 262K, the layer
			// split 680 in all.
			mainLayers *= float64(cards)
		}
		b.DraftCache = float64(mtpLayers) * mtpBPE * float64(ctx) * float64(m.IndexerKeyLength) / (1024 * 1024 * 1024)
		b.IndexerCache = mainLayers*bpe*float64(ctx)*float64(m.IndexerKeyLength)/(1024*1024*1024) + b.DraftCache
		b.IndexerScratch = float64(cards) * perCard
		if mtpLayers > 0 {
			dub := ub
			if cfg.DraftUBatchSize > 0 {
				dub = min(ub, cfg.DraftUBatchSize)
			}
			draftIdx = draftCopies * float64(ctx) * float64(dub) * 4 / (1024 * 1024 * 1024)
			b.IndexerScratch += draftIdx
			if co.indexerCopied && pipelined {
				draftIdx *= pipelineCopies
			}
			b.Draft += draftIdx
		}
		if co.indexerCopied && pipelined {
			b.IndexerScratch *= pipelineCopies
			copiedScratch = b.IndexerScratch
		}
	}

	// Relative-position attention: the attention scores of a micro-batch
	// against the whole context, kept apart from flash attention, on every
	// card that runs attention layers. Like the indexer's scratch it is
	// copied for every graph a pipelined layer split keeps in flight.
	if m.RelAttnHeads > 0 && m.Kind() == KindChat {
		base, rel := relAttnScratchGiB(m, ctx, ub, vramBuildVersion)
		base, rel = base*float64(cards), rel*float64(cards)
		if pipelined {
			rel *= pipelineCopies
			copiedScratch += rel
		}
		b.IndexerScratch += base + rel
	}

	b.SpecKV = SpecKVCacheGB(m, cfg, ctx)

	// Hybrid models: the layers that are not attention layers keep a
	// recurrent state buffer instead of a KV cache, one for every
	// conversation. Unlike the KV cache it is not shared: a shared context
	// pools only the attention layers.
	perSeq := BytesToGiB(m.RecurrentStateBytes)
	if perSeq == 0 && m.AttnLayers > 0 && m.AttnLayers+m.NextNLayers < m.NLayers {
		// The MTP layers are neither: their cache is the draft context's.
		perSeq = float64(m.NLayers-m.AttnLayers-m.NextNLayers) * co.recurrentPerLayerSeq
	}
	if perSeq > 0 {
		if co.recurrentPerDraftToken {
			perSeq += draftRecurrentGiB(m, cfg, perSeq, vramBuildVersion)
		}
		b.Recurrent = perSeq * float64(serverSlots(cfg))
		oneCopy := co.layerPipeline && (vramBuildVersion == 0 || vramBuildVersion >= versionOneRecurrentCopy)
		if layerSplit && !oneCopy {
			b.Recurrent *= co.recurrentLayerSplitCopies
		}
	}

	b.MoECache = BytesToGiB(MoECacheBytes(m, cfg))
	b.Aux = AuxFilesVRAMGB(cfg) - mtpHostGiB(m, cfg) + SpeechGenScratchGiB(cfg)
	if vramBuildVersion == 0 || vramBuildVersion >= versionImageCap {
		b.Aux += ImageCapExtraGiB(cfg)
	}
	b.CPURAM += ProjectorRAMGB(cfg)
	b.Overhead = co.overheadFirst + float64(cards-1)*co.overheadExtra
	if m.IndexerKeyLength > 0 {
		b.Overhead += float64(cards) * co.indexerRuntime
	}
	if IsDraftMode(cfg.SpecType) {
		b.Overhead += co.draftRuntime
	}
	if pipelined {
		if pipelineOff(m, cfg) {
			b.Compute -= masks * (pipelineCopies - 1) / pipelineCopies
			b.IndexerScratch -= copiedScratch * (pipelineCopies - 1) / pipelineCopies
			if drafterKeepsPipeline(cfg) {
				// The drafter's own context still pipelines, where its
				// copies fit.
				pipelineCopiesFit(&b, cards, 0, 0, spec, specCopies, cardGiB, drafterCardShare(cfg, cards))
			} else {
				b.Compute -= specCopies * (pipelineCopies - 1) / pipelineCopies
				b.Draft -= specCopies * (pipelineCopies - 1) / pipelineCopies
			}
		} else {
			pipelineCopiesFit(&b, cards, masks, copiedScratch, spec, specCopies, cardGiB, drafterCardShare(cfg, cards))
		}
	}
	if IsDraftMode(cfg.SpecType) && sharedDraftCompute(m, cfg, layerSplit, vramBuildVersion) {
		shareDraftCompute(&b, cards, draftIdx, tensorSplit)
	}
	return b
}

// drafterKeepsPipeline reports whether the draft context runs with
// pipeline copies when the model's own context does not: an MTP head in a
// file of its own is a model of its own, which the model's experts in
// system memory (--n-cpu-moe) do not touch. NemoChonk-Nano on two R9700s
// (b13560, experts of 16 layers in system memory, 2026-12-21): its MTP
// context reserved 843 MiB at 131,072 tokens and a 512 micro-batch, four
// masks; at 524,288 the four (3147 MiB) did not fit the second card and
// llama.cpp retried with one (1563 MiB). An MTP head inside the model
// file is the model's own context and follows it.
func drafterKeepsPipeline(cfg *ModelConfig) bool {
	return cfg.SpecType == "draft-mtp" && cfg.MtpPath != "" && !cfg.MtpDisabled
}

// archIndexerScratch replaces the fused indexer's scratch copies of a set
// (fusedIndexerScratchCopies) for an architecture measured apart, on one
// card or a layer split: main for the model's context, draft for an MTP
// layer's. The copies are f32 values per context position and
// micro-batch token, on top of the set's graph terms. cacheValues, when
// set, replaces fusedIndexerCacheValues: the key cache's values per key
// element at the K type.
var archIndexerScratch = map[string]struct{ main, draft, cacheValues float64 }{
	// NemoChonk-Nano-95B-A7B on two R9700s (b13560, layer split, q8_0
	// cache, experts of 16 layers in system memory, 2026-12-21), the
	// compute buffers at 131,072 to 1,048,576 tokens and micro-batches of
	// 256 to 1024. Its indexer has four heads and scores the context
	// once per token: the second card grew by 1 KiB a context position
	// and 4-5 bytes a position and token, all of which the set's graph
	// terms already hold but 1 byte at 524,288 and 1024. On the first
	// card the scores reuse the room of the experts' scratch. Qwen4's
	// 1.4 copies planned 5.6 GiB more than the cards held at 1M and 512.
	// The MTP context held one f32 copy (4 bytes), with four masks and
	// with one. The key cache is one value per key element: 68 MiB a card
	// for four layers at 131,072 with q8_0, and 32 MiB for the MTP layer
	// (f16).
	"nemochonk": {main: 0.35, draft: 1.0, cacheValues: 1},
}

// dflashDraftComputeGiB is the least a DFlash-family draft context takes
// in compute buffers. It drafts a block of tokens over a window, so the
// context does not enter: Muse Glimmer 1.5's DFlash2 head on one R9700
// (b13560, 16-token blocks) reserved 468 MiB at 131,072 and at 1,048,576
// tokens, and the target's buffer grew 52 MiB with it. The draft terms
// of the set, fitted on MTP, gave 0.33 GiB at 131,072.
const dflashDraftComputeGiB = 0.52

// sharedDraftCompute reports whether llama.cpp lets the draft context
// use its target's compute buffers (llama_context::sched_shared_parent,
// src/llama-context.cpp at b13338). It does from versionSharedDraftCompute
// on, unless either context runs with pipeline parallelism (a layer split
// over several cards that pipelineOff does not turn off) or the MoE cache
// may lend the target's buffers to its experts (b13353, #33473). The cache
// is counted as lending whenever it is on, which errs high. Toolchest
// turns sharing off for the whole router (LLAMA_SHARE_COMPUTE_BUFFERS=0),
// so all of this applies only when the user turned it back on
// (SetVRAMDraftSharing).
func sharedDraftCompute(m *Model, cfg *ModelConfig, layerSplit bool, version int) bool {
	if !vramDraftSharing.Load() {
		return false
	}
	if version > 0 && version < versionSharedDraftCompute {
		return false
	}
	if layerSplit && !pipelineOff(m, cfg) {
		return false
	}
	return cfg.MoECacheMiB <= 0 && !extraFlagsSetMoECache(cfg.ExtraFlags)
}

// extraFlagsSetMoECache reports whether Extra Flags turn on the MoE cache.
func extraFlagsSetMoECache(raw string) bool {
	if raw == "" {
		return false
	}
	for _, f := range parseExtraFlags(raw) {
		if f.key == "moe-cache-mib" {
			if n, err := strconv.Atoi(f.value); err == nil && n > 0 {
				return true
			}
		}
	}
	return false
}

// shareDraftCompute takes the draft context's compute out of b where it
// fits in the target's: the shared buffers on a device hold the larger of
// the two graphs, so only the draft's excess over the target's stays.
// The draft runs on one card (MTP on the last of a layer split, another
// drafter on the first), or on every card of a tensor split. The target's
// share of a card is taken as even.
func shareDraftCompute(b *VRAMBreakdown, cards int, draftIdx float64, tensorSplit bool) {
	if b.Draft <= 0 {
		return
	}
	draftCards := 1
	if tensorSplit {
		draftCards = cards
	}
	target := (b.Compute + b.IndexerScratch - b.Draft) / float64(cards)
	draft := b.Draft / float64(draftCards)
	saved := float64(draftCards) * min(target, draft)
	if saved <= 0 {
		return
	}
	idx := min(draftIdx, b.Draft)
	f := saved / b.Draft
	b.Compute -= f * (b.Draft - idx)
	b.IndexerScratch -= f * idx
	b.Draft -= saved
}

// relAttnBytesPerHead is the relative-attention scratch per head, micro-
// batch token and context position. Inkling 2 Mini (24 heads, build
// b12600, one A4000) held 197 bytes for the three (188 MiB at a 128
// micro-batch and 8K, 199 GiB at 2048 and 512K) besides the usual
// scratch: two f32 values per head and a little more. 8.5 a head keeps
// every point measured on one card and on two (with experts in system
// memory, so one graph in flight: 1.79 GiB a card at 32K and 256) below
// the estimate. With four graphs in flight the two cards held 2.4-3.9
// times one card's scratch, under the four copies counted.
const relAttnBytesPerHead = 8.5

// From b12801 (versionIndexedBias) CUDA and ROCm builds keep no score
// matrix: on v1.1.1 Inkling 2 Mini's compute buffer grew 0.85 GiB from a
// 256 to a 2048 micro-batch at 32K on an A4000, where the score matrix
// would have added 11 GiB, and 1.5 GiB at 98K on an R9700, where it
// would have added 37. What it still adds, beside the model's other
// scratch, is about 5.4 bytes per micro-batch token and context position
// and 0.27 GiB more on the R9700, whatever the head count; CUDA's other
// terms already covered it. On compute2 the 98K profile with a 2048
// micro-batch held 25.6 GiB on three A4000s, where the old term planned
// 136.
const (
	relAttnIndexedBaseGiB  = 0.3
	relAttnIndexedBytesPer = 5.5
)

// relAttnScratchGiB is the scratch relative-position attention takes on
// one card that runs attention layers: a part that does not depend on
// the micro-batch, and one that a pipelined split keeps once for every
// graph in flight. Builds before versionIndexedBias, and backends whose
// kernels have not been seen to take the indexed bias, keep a score
// matrix per head.
func relAttnScratchGiB(m *Model, ctx, ub, vramBuildVersion int) (base, copied float64) {
	const gib = 1024 * 1024 * 1024
	backend, _ := activeVRAMBackend.Load().(string)
	indexed := (backend == "" || backend == "cuda" || backend == "rocm") &&
		(vramBuildVersion == 0 || vramBuildVersion >= versionIndexedBias)
	if indexed {
		return relAttnIndexedBaseGiB, relAttnIndexedBytesPer * float64(ctx) * float64(ub) / gib
	}
	return 0, relAttnBytesPerHead * float64(m.RelAttnHeads) * float64(ctx) * float64(ub) / gib
}

// pipelineCopiesFit plans a layer split's pipeline copies the way
// llama.cpp allocates them. Each context reserves its compute buffers
// for pipelineCopies graphs, and when that allocation fails it retries
// with one (llama_context::sched_reserve, "retrying without pipeline
// parallelism"). The model's context reserves first, with its weights
// and caches already on the cards; the draft context follows, on the
// card that holds the drafter, with the model's buffers there too.
//
// masks is what the model context's copies hold, in Compute, and
// copiedScratch what they hold in IndexerScratch; spec is
// the draft context's whole scratch there, and specMasks its masks. A
// card is judged by the average share of the load, which is below what
// the busiest card holds, so the estimate drops a context to one copy
// only where llama.cpp surely does. The drafter's card is judged by its
// share of the split (drafterShare). Unknown card size (0) keeps every
// copy.
func pipelineCopiesFit(b *VRAMBreakdown, cards int, masks, copiedScratch, spec, specCopies, cardGiB, drafterShare float64) {
	if cardGiB <= 0 || cards < 2 {
		return
	}
	// What is on the cards when the model's context reserves: not the
	// drafter's cache and scratch, which come after, nor the projector,
	// which is loaded last.
	model := b.Total() - b.Aux - b.SpecKV - spec
	if model/float64(cards) > cardGiB {
		cut := masks * (pipelineCopies - 1) / pipelineCopies
		b.Compute -= cut
		idx := copiedScratch * (pipelineCopies - 1) / pipelineCopies
		b.IndexerScratch -= idx
		model -= cut + idx
	}
	// The drafter's copies against what it allocates, without the base,
	// which is what llama.cpp does not itemise. They are dropped only past
	// the overhead allowance: within it the average card cannot tell, and
	// keeping them errs high, which costs some context where a guess too
	// low costs a load. Qwen3.6-35B-A3B with MTP and four slots came out
	// 0.11 GiB over the card this way, and llama.cpp kept all four copies.
	if specCopies > 0 && model*drafterShare+b.SpecKV+specCopies > cardGiB+b.Overhead/float64(cards) {
		b.Compute -= specCopies * (pipelineCopies - 1) / pipelineCopies
		b.Draft -= specCopies * (pipelineCopies - 1) / pipelineCopies
	}
}

// drafterCardShare is the share of a layer split's load on the card that
// runs the draft context. For MTP that is the card with the last layers,
// whose share a written split states: Qwen4-35B-A3B split 18,23 over two
// R9700s at 512K and 1024 had room for the drafter's four copies on the
// average card but not on the second, and llama.cpp kept one.
// Otherwise, and without a split, the average card.
func drafterCardShare(cfg *ModelConfig, cards int) float64 {
	avg := 1 / float64(max(cards, 1))
	if cfg.SpecType != "draft-mtp" {
		return avg
	}
	var sum, last float64
	for _, x := range splitWeights(cfg.TensorSplit, cards) {
		if x > 0 {
			sum, last = sum+x, x
		}
	}
	if sum == 0 {
		return avg
	}
	return last / sum
}

// encoderTokenScratch is the graph scratch per micro-batch token of an
// embedding or reranking model, in bytes per unit of n_embd, by
// architecture. Measured with llama.cpp's own buffer report on ROCm
// (asmodean, 2026-11-03, b11887 and a fork at r206; the two agree):
// Qwen3-Reranker-0.6B 52 KiB per token at n_embd 1024, EmbeddingGemma 2
// 104 KiB at n_embd 512. It scales with the width, so Qwen3-Embedding-8B
// (n_embd 4096) is planned at four times the 0.6B. Other architectures
// get encoderTokenScratchDefault, the larger of the two.
var encoderTokenScratch = map[string]float64{
	"qwen3":            52,
	"gemma-embedding":  208,
	"gemma-embedding2": 208,
}

const (
	encoderTokenScratchDefault = 208
	// encoderTokenScratchNoWidthKiB stands in, per token, for a record
	// without n_embd.
	encoderTokenScratchNoWidthKiB = 128
)

// encoderComputeGiB is the graph scratch of an embedding or reranking
// model on one device. The chat fit does not carry over: most of a chat
// model's per-token scratch is its output logits, which an encoder does
// not have, and at the micro-batch an encoder runs with (the whole
// context) the chat fit is five times too high (Qwen3-Reranker-0.6B at
// 32768: 8.1 GiB planned, 1.7 or 3.6 GiB used).
//
// What it has instead is the attention mask: one f16 value per micro-batch
// token and context position, for each kind of attention layer (two on a
// model with sliding-window layers). Measured on upstream llama.cpp:
// Qwen3-Reranker 52 KiB per token plus 2 bytes per pair at 2K to 32K,
// EmbeddingGemma 2 104 KiB plus 4 bytes per pair at 1K to 16K, on ROCm
// and on CUDA (7.3 GiB at 32768 on an A4000). A build that derives the
// mask inside the attention kernel needs less (the r206 fork: no mask
// for the reranker), so the estimate is high there.
func encoderComputeGiB(co *vramCoefficients, m *Model, ub, ctx int) float64 {
	perTok := encoderTokenScratchNoWidthKiB * 1024.0
	if m.NEmbd > 0 {
		c, ok := encoderTokenScratch[m.Arch]
		if !ok {
			c = encoderTokenScratchDefault
		}
		perTok = c * float64(m.NEmbd)
	}
	masks := 1.0
	if m.SlidingWindow > 0 {
		masks = 2
	}
	u, x := float64(ub), float64(ctx)
	return co.single.base + perTok*u/(1<<30) + masks*2*u*x/(1<<30)
}

// specDraftLayers is how many layers of KV cache the draft context holds
// when the count is not known from the file: a separate draft model or
// converted head, which the model's own record does not describe.
const specDraftLayers = 2

// SpecKVCacheGB estimates the KV cache of the speculative draft context,
// which llama.cpp allocates separately from the model's own.
//
// It is the term that was missing when a 27B model with built-in MTP was
// planned at its full 262,144-token context: everything else fitted, and
// the load failed at "failed to allocate buffer for kv cache" while
// creating the draft context. The cache is worth nothing at a short
// context and gigabytes at a long one, which is exactly where a planner
// has to get it right.
//
// It is larger than its share of layers suggests because it is not
// quantized: the model's cache-type setting does not reach it, so it is
// f16 whatever the main cache is.
//
// With built-in MTP it holds the MTP layers and nothing else: llama.cpp
// reports one layer for Qwen3.8-27B, 1024 MiB at 262,144 tokens, beside
// 16 in the model's own cache. Counting the layer the drafter predicts
// from as well doubled the term, and a 27B on a 32 GiB card was planned
// at half its context with room to spare.
func SpecKVCacheGB(m *Model, cfg *ModelConfig, ctx int) float64 {
	if m == nil || cfg == nil || !IsDraftMode(cfg.SpecType) || m.NLayers <= 0 {
		return 0
	}
	if ctx <= 0 {
		ctx = m.ContextLength
	}
	if ctx <= 0 {
		return 0
	}
	if gb, ok := dflashDraftKVGB(cfg, ctx); ok {
		return gb
	}
	layers := specDraftLayers
	if n := m.NextNLayers; n > 0 && cfg.SpecType == "draft-mtp" {
		layers = n
	} else if cfg.SpecType == "draft-mtp" && cfg.MtpPath != "" && !cfg.MtpDisabled {
		// A separate MTP head is one block: NemoChonk-Nano's head held
		// a cache of 1 layer (1 GiB at 1M), where 2 counted twice that.
		layers = 1
	}
	if layers > m.NLayers {
		layers = m.NLayers
	}
	// Full attention at f16, deliberately. The draft context caches
	// every position it drafts over, so a share of the model's own
	// cache would understate it badly on a model whose layers mostly
	// cache a sliding window — which is where the context is longest
	// and the term matters most.
	//
	// The model's own per-token rate is the best measure of a layer
	// available: it counts elements per token across the attention
	// layers, so dividing by them gives one layer's rate directly,
	// without having to guess a head size from the embedding width.
	if m.KVFullPerTok > 0 && m.AttnLayers > 0 {
		perLayer := float64(m.KVFullPerTok) / float64(m.AttnLayers)
		return perLayer * float64(layers) * float64(ctx) * kvBytesPerElem("") / (1024 * 1024 * 1024)
	}
	return EstimateKVCacheGB(layers, m.NKVHead, m.NHead, m.NEmbd, ctx, "")
}

// dflashDraftKVGB is a DFlash or DSpark drafter's cache, from its own
// file: its layers at f16, which on Muse Glimmer 1.5's drafter cache a
// 2,048-token window. At 131,072 tokens it held 170 MiB (5 layers,
// 8,704 cells: four slots' windows and a micro-batch), where two of the
// model's own layers over the context gave 64. False when the drafter's
// file cannot be read, which leaves the model's layers.
func dflashDraftKVGB(cfg *ModelConfig, ctx int) (float64, bool) {
	if cfg.SpecType != "draft-dflash" && cfg.SpecType != "draft-dspark" || cfg.DraftModelPath == "" {
		return 0, false
	}
	meta := draftMeta(cfg.DraftModelPath)
	if meta == nil || meta.KVFullPerTok+meta.KVSWAPerTok <= 0 {
		return 0, false
	}
	ub := cfg.UBatchSize
	if ub <= 0 {
		ub = 512
	}
	if cfg.DraftUBatchSize > 0 {
		ub = min(ub, cfg.DraftUBatchSize)
	}
	d := Model{SlidingWindow: meta.SlidingWindow}
	cells := float64(meta.KVFullPerTok)*float64(ctx) + float64(meta.KVSWAPerTok)*float64(swaCells(&d, cfg, ctx, ub))
	return cells * kvBytesPerElem("") / (1 << 30), true
}

type draftMetaEntry struct {
	size int64
	mod  time.Time
	meta *GGUFMeta
}

var draftMetas sync.Map // path -> draftMetaEntry

// draftMeta is a drafter file's GGUF header, read once for each version
// of the file: the estimate runs for every plan Autoconfigure tries.
func draftMeta(path string) *GGUFMeta {
	fi, err := os.Stat(path)
	if err != nil {
		return nil
	}
	if e, ok := draftMetas.Load(path); ok {
		if e := e.(draftMetaEntry); e.size == fi.Size() && e.mod.Equal(fi.ModTime()) {
			return e.meta
		}
	}
	meta, err := ParseGGUFMeta(path)
	if err != nil {
		meta = nil
	}
	draftMetas.Store(path, draftMetaEntry{fi.Size(), fi.ModTime(), meta})
	return meta
}

// isLayerSplit reports whether a placement splits the model by layer:
// more than one card, and not tensor-parallel. An empty mode is
// llama.cpp's default, which is a layer split.
func isLayerSplit(cfg *ModelConfig, cards int) bool {
	return cards >= 2 && cfg.SplitMode != "tensor"
}

// CPUWeightBytes estimates the model weights a config keeps in system
// memory rather than on a GPU: the expert tensors of the first CPUMoE
// layers, and the layers gpu_layers leaves off the GPU. Both are
// approximations spread evenly over layers, which matches how uniform
// transformer layers are; the estimate stays conservative because what is
// not moved is still counted on the GPU.
func CPUWeightBytes(m *Model, cfg *ModelConfig) int64 {
	if m.NLayers <= 0 {
		return 0
	}
	var moved int64
	expertMoved := cpuExpertBytes(m, cfg)
	moved += expertMoved

	// gpu_layers counts from the top: llama.cpp offloads the last N
	// layers, so the rest stay on the CPU. 999 (or anything at or above
	// the layer count) offloads all of them. Zero is left out: many
	// callers build a config with only the fields they care about, where
	// a zero means "not set" rather than "CPU only", and counting it as a
	// full move would report a model as fitting that does not.
	if cfg.GPULayers > 0 && cfg.GPULayers < m.NLayers {
		body := m.SizeBytes - m.PLEBytes - m.TokenEmbdBytes - expertMoved
		if body > 0 {
			moved += body / int64(m.NLayers) * int64(m.NLayers-cfg.GPULayers)
		}
	}
	// Weights of a type no GPU backend runs (PTQ1_0) stay in system
	// memory too. Only their share of what was left for the GPU moves:
	// the part above already went with its layers.
	if m.NoGPUKernelBytes > 0 && m.SizeBytes > 0 {
		onGPU := max(0, m.SizeBytes-moved)
		moved += int64(float64(m.NoGPUKernelBytes) * float64(onGPU) / float64(m.SizeBytes))
	}
	return min(moved, m.SizeBytes)
}

// RunsOnCPUOnly reports whether some of the model's weights are of a type
// that llama.cpp runs only on the CPU (PTQ1_0, upstream llama.cpp
// v1.2.0), so those weights stay in system memory with every setting and
// the model runs at CPU speed.
func (m *Model) RunsOnCPUOnly() bool {
	return m.NoGPUKernelBytes > 0
}

// cpuExpertLayers is how many layers --n-cpu-moe leaves with their
// experts in system memory. It counts layers from 0, dense leading layers
// included, so only the part of that range that carries experts counts.
func cpuExpertLayers(m *Model, cfg *ModelConfig) int {
	if cfg.CPUMoE <= 0 || m.ExpertBytes <= 0 || m.ExpertLayers <= 0 {
		return 0
	}
	return max(0, min(cfg.CPUMoE-m.ExpertLayerFirst, m.ExpertLayers))
}

// cpuExpertBytes is the size of the expert weights --n-cpu-moe keeps in
// system memory.
func cpuExpertBytes(m *Model, cfg *ModelConfig) int64 {
	n := cpuExpertLayers(m, cfg)
	if n == 0 {
		return 0
	}
	var moved int64
	for il := m.ExpertLayerFirst; il < m.ExpertLayerFirst+n; il++ {
		moved += m.expertBytesAt(il)
	}
	return moved
}

// loopCPUExpertBytes is what --n-cpu-moe keeps in system memory from a
// looped model's loop core, which the GPU holds again anyway. llama.cpp
// copies those experts into the compute buffer of the first card, one
// copy each, so they save nothing there: Inkling 2 Mini on two A4000s
// (64K, micro-batch 256) held 11,156 MiB on its first card with 6 to 12
// CPU expert layers, the compute buffer 547 MiB larger for each layer
// past 6. At 128K with 22 the first card held all twelve loop layers'
// copies (6.4 GiB), four of them for layers the second card runs. With
// the first card holding only block 0 (split 1,47) no copies showed on
// either card, so where they go depends on the split; the first card is
// the cautious place to count them. They stay in system memory too.
func loopCPUExpertBytes(m *Model, cfg *ModelConfig) int64 {
	if m.LoopSlots <= 0 {
		return 0
	}
	var n int64
	last := m.ExpertLayerFirst + cpuExpertLayers(m, cfg)
	for il := max(m.LoopStart, m.ExpertLayerFirst); il < min(last, m.LoopEnd); il++ {
		n += m.expertBytesAt(il)
	}
	return n
}

// expertBytesAt is the size of layer il's experts: measured where the
// file was read layer by layer (ExpertLayerBytes), else an even share.
func (m *Model) expertBytesAt(il int) int64 {
	if il < m.ExpertLayerFirst || il >= m.ExpertLayerFirst+m.ExpertLayers || m.ExpertLayers <= 0 {
		return 0
	}
	if len(m.ExpertLayerBytes) >= m.ExpertLayerFirst+m.ExpertLayers {
		return m.ExpertLayerBytes[il]
	}
	return m.ExpertBytes / int64(m.ExpertLayers)
}

// MoECacheBytes is the GPU memory the MoE cache takes: the size asked for,
// but no more than the experts it caches, since llama.cpp stops adding
// slots once every one of them has one.
func MoECacheBytes(m *Model, cfg *ModelConfig) int64 {
	if cfg.MoECacheMiB <= 0 {
		return 0
	}
	return min(int64(cfg.MoECacheMiB)<<20, cpuExpertBytes(m, cfg))
}

// PLEAutoMinBytes mirrors auto_lazy_min_size in llama.cpp's model loader:
// under the default auto mode, only tables above this size are read on
// demand. Smaller ones stay resident, because the per-row read latency
// costs more than the memory is worth on a small model.
const PLEAutoMinBytes = 4 * 1024 * 1024 * 1024

// AuxFilesVRAMGB sums the on-disk sizes of auxiliary GGUFs that load into VRAM
// alongside the main model: the vision projector (mmproj), a separate MTP
// drafter head, and a speculative draft model. Each is counted only when it is
// both downloaded (file present) and activated (its enable toggle on, or, for a
// draft model, draft mode selected). File size approximates the loaded weights;
// a draft model's own small KV cache is not separately modeled. A
// projector kept in system memory (MmprojInRAM) is in ProjectorRAMGB
// instead.
func AuxFilesVRAMGB(cfg *ModelConfig) float64 {
	var gb float64
	if ProjectorLoaded(cfg) && !cfg.MmprojInRAM {
		gb += fileSizeGB(cfg.MmprojPath)
	}
	if cfg.MtpPath != "" && !cfg.MtpDisabled {
		gb += fileSizeGB(cfg.MtpPath)
	}
	// Every draft method except draft-mtp loads its drafter — a smaller
	// model of the same family, or a converted EAGLE-3 / DFlash / DSpark
	// head — from DraftModelPath. draft-mtp is excluded because its head
	// comes from MtpPath and is already counted just above, so each
	// method contributes exactly once.
	//
	// The n-gram assist is deliberately absent: it matches text already in
	// the context and loads no file, so it adds nothing here.
	if IsDraftMode(cfg.SpecType) && cfg.SpecType != "draft-mtp" && cfg.DraftModelPath != "" {
		gb += fileSizeGB(cfg.DraftModelPath)
	}
	return gb
}

// mtpHostGiB is the part of a separate MTP file that stays in system
// memory: its token table, which llama.cpp keeps on the CPU as it does
// the model's own, and which is the model's size. NemoChonk-Nano's 3.29
// GiB MTP file put 2.47 on the GPU and 0.80 in CPU-mapped memory, the
// size of the model's token table.
func mtpHostGiB(m *Model, cfg *ModelConfig) float64 {
	if !drafterKeepsPipeline(cfg) || m == nil || m.TokenEmbdBytes <= 0 {
		return 0
	}
	return min(BytesToGiB(m.TokenEmbdBytes), fileSizeGB(cfg.MtpPath))
}

// mtpGPUGiB is what a separate MTP file puts on the GPU.
func mtpGPUGiB(m *Model, cfg *ModelConfig) float64 {
	if !drafterKeepsPipeline(cfg) {
		return 0
	}
	return fileSizeGB(cfg.MtpPath) - mtpHostGiB(m, cfg)
}

// ProjectorLoaded reports whether the config loads a vision projector.
func ProjectorLoaded(cfg *ModelConfig) bool {
	return cfg.MmprojPath != "" && !cfg.MmprojDisabled
}

// ProjectorRAMGB is the projector's size when it is loaded and kept in
// system memory (MmprojInRAM), and 0 otherwise.
func ProjectorRAMGB(cfg *ModelConfig) float64 {
	if !ProjectorLoaded(cfg) || !cfg.MmprojInRAM {
		return 0
	}
	return fileSizeGB(cfg.MmprojPath)
}

// fileSizeGB returns a file's size in GB, or 0 if it can't be stat'd (e.g. not
// downloaded yet).
func fileSizeGB(path string) float64 {
	if fi, err := os.Stat(path); err == nil {
		return BytesToGiB(fi.Size())
	}
	return 0
}

// VRAMFitLabel returns a human-readable label for how a model fits
// relative to the available VRAM. perGPU is the size of one GPU in GB,
// numGPUs is how many are available. For tensor parallelism, estimatedGB
// is automatically divided by numberProcessors.
// Returns: "fits" (single GPU), "2 GPU", "3 GPU", etc., or "too_large".
func VRAMFitLabel(estimatedGB float64, perGPU float64, numGPUs int, numberProcessors int) string {
	if perGPU <= 0 || numGPUs <= 0 {
		return ""
	}

	// For tensor parallelism, divide estimated VRAM by number of processors
	// since tensors are split across all GPUs
	if numberProcessors > 0 && numberProcessors < numGPUs {
		numGPUs = numberProcessors
	}
	totalVRAM := perGPU * float64(numGPUs)
	needed := int(math.Ceil(estimatedGB / perGPU))
	if needed <= 0 {
		needed = 1
	}

	if estimatedGB > totalVRAM {
		return "too_large"
	}
	if needed == 1 {
		return "fits"
	}
	return fmt.Sprintf("%d GPU", needed)
}

// FormatVRAM formats a VRAM estimate (in GiB) as a human-readable string.
func FormatVRAM(gb float64) string {
	if gb < 1 {
		return formatFloat(gb*1024, 0) + " MiB"
	}
	return formatFloat(gb, 1) + " GiB"
}

func formatFloat(f float64, decimals int) string {
	p := math.Pow(10, float64(decimals))
	return trimTrailingZeros(math.Round(f*p) / p)
}

func trimTrailingZeros(f float64) string {
	s := math.Floor(f)
	if f == s {
		return fmt.Sprintf("%.0f", f)
	}
	return fmt.Sprintf("%.1f", f)
}

// decisionArchsWithoutKV are the decision architectures llama.cpp builds
// without a KV cache (llama_model::create_memory, v1.2.0): the clef
// family reads the whole prompt in one micro-batch.
var decisionArchsWithoutKV = map[string]bool{"clef": true, "clef-omni": true, "clef2": true}

// keepsKVCache reports whether llama.cpp gives the model a KV cache. For
// a decision model llama.cpp goes by the architecture, not by the
// attention.causal key: NVIDIA Nemotron 3.5 Decision is a non-causal
// mistral3 and keeps a full f16 cache (compute2, A4000, v1.2.0: +3270 MiB
// from context 8192 to 32768), while a clef2 file has no causal key and
// keeps none. The non-causal LFM2 and LFM3 decision models keep none
// either.
func (m *Model) keepsKVCache() bool {
	if m.Decides() {
		switch {
		case decisionArchsWithoutKV[m.Arch]:
			return false
		case (m.Arch == "lfm2" || m.Arch == "lfm3") && m.NonCausal:
			return false
		}
		return true
	}
	return !m.NonCausal
}
