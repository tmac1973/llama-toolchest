package models

import "fmt"

// DecisionModelPreset defines a curated decision model available for
// one-click download. A decision model answers choice, yes/no and score
// questions on llama-server's /v1/systemone (see Model.Decides). Some
// read images or audio too, through a projector in the same repo; the
// download then gets both files, and the model finds its projector in
// the repo's folder.
type DecisionModelPreset struct {
	Name     string `json:"name"`
	Repo     string `json:"repo"`     // HuggingFace repo ID
	Filename string `json:"filename"` // model GGUF in the repo
	// MmprojFilename is the projector GGUF in the repo, empty for a model
	// that reads only text.
	MmprojFilename string `json:"mmproj_filename,omitempty"`
	// DecisionType is the {arch}.decision.type in the file's header.
	DecisionType string `json:"decision_type"`
	SizeMB       int    `json:"size_mb"` // all files together
	// MinBuild is the oldest llama.cpp build (the N of bN) that serves the
	// model's decision type on /v1/systemone.
	MinBuild int    `json:"min_build"`
	Reads    string `json:"reads"` // what the model reads: text, images, audio
	// VRAMMiB is the GPU memory measured with the model loaded at the
	// settings it starts with and the card's requests answered.
	VRAMMiB int    `json:"vram_mib"`
	License string `json:"license"`
	Desc    string `json:"desc"` // Short description
	// Note is a known problem, shown under the description; empty for most.
	Note string `json:"note,omitempty"`
}

// SizeLabel is the download size for the card: MB below 1 GB, GB above.
func (p DecisionModelPreset) SizeLabel() string { return sizeLabelMB(p.SizeMB) }

// VRAMLabel is the measured GPU memory for the card.
func (p DecisionModelPreset) VRAMLabel() string {
	return fmt.Sprintf("%.1f GiB", float64(p.VRAMMiB)/1024)
}

// Files are the files the card downloads: the model, then its projector
// if it has one.
func (p DecisionModelPreset) Files() []string {
	if p.MmprojFilename == "" {
		return []string{p.Filename}
	}
	return []string{p.Filename, p.MmprojFilename}
}

// CuratedDecisionModels returns the decision models offered on the
// Download Models tab, smallest first (issue #983). Every entry was
// checked against its files on 2026-12-20: the size from the Hub API, and
// the decision type, architecture and context read from the header with
// ParseGGUFMetaFrom. MinBuild is the first llama.cpp tag with the commit
// that added the type, or, for d1-2B and d1-Omni-2B, with their typed
// answers (#33987, b13376).
//
// Left out:
//   - vllm-sr's Decision-2.0 GGUFs (October 2026) say "decision2" on a
//     qwen3 or qwen35 architecture. llama.cpp wants the vllm-decision2
//     architecture and type, so it loads them as plain models. No other
//     public conversion has them.
//   - perplexity-ai's own pplx-decider-flash-gguf-v1.2 has no
//     decision.type key, so llama.cpp does not serve it on /v1/systemone.
//     fxoz's v1.3 conversion has the key. vblanco's says
//     "pplx-decider-v4", which llama.cpp does not know.
//   - h2oai's "stock" files have no decision.type key.
//   - LiquidAI's d1-3B and d1-omni-600M are the older lfm2-d1 models that
//     the 2B ones replace.
//   - Clef (19.5 GB) sits between Clef-Flash and Clef-2 and adds little.
//
// Every entry was field-tested on 2026-12-21 on asmodean (two Radeon AI
// PRO R9700s, llama.cpp b13560): loaded at the settings it starts with
// (8192 context, 4 slots, split over both GPUs; the one-batch types at a
// 2048 micro-batch, see DefaultConfigFor), it answered a text request
// with a choice, a yes/no and a score question, and an image or audio
// request where it reads them. VRAMMiB is the memory used on both GPUs
// after those requests, less the 160 MiB they hold idle. Toolchest's own
// estimates were above it on every model: 0.6 to 0.9 GiB, and 1.3 GiB for
// the two d1 models at their 2048 micro-batch.
//
// pplx-decider-flash answers an image request with one question, but an
// image with two or more questions makes llama-server fail an assert
// (server-context.cpp: slot.task->n_tokens_shared == 0) and the model
// stops. Its Note says so.
func CuratedDecisionModels() []DecisionModelPreset {
	return []DecisionModelPreset{
		{
			Name:           "d1-2B",
			Repo:           "LiquidAI/d1-2B-GGUF",
			Filename:       "d1-2B-Q4_K_M.gguf",
			MmprojFilename: "mmproj-d1-2B-Q8_0.gguf",
			DecisionType:   "lfm3-d1",
			SizeMB:         1303,
			MinBuild:       13376,
			Reads:          "text, images",
			VRAMMiB:        2889,
			License:        "LFM 1.0",
			Desc:           "Liquid AI. Small and fast, runs beside a chat model, 2B params",
		},
		{
			Name:           "d1-Omni-2B",
			Repo:           "LiquidAI/d1-Omni-2B-GGUF",
			Filename:       "d1-Omni-2B-Q4_K_M.gguf",
			MmprojFilename: "mmproj-d1-Omni-2B-Q8_0.gguf",
			DecisionType:   "lfm3-d1-omni",
			SizeMB:         1426,
			MinBuild:       13376,
			Reads:          "text, images, audio",
			VRAMMiB:        3093,
			License:        "LFM 1.0",
			Desc:           "Liquid AI. d1-2B that also hears audio, 2B params",
		},
		{
			Name:           "H2O Lightning 4B",
			Repo:           "h2oai/h2o-lightning-4b-gguf",
			Filename:       "h2o-lightning-4b-Q4_K_M.gguf",
			MmprojFilename: "mmproj-lightning-f16.gguf",
			DecisionType:   "h2o-lightning",
			SizeMB:         3381,
			MinBuild:       11773,
			Reads:          "text, images",
			VRAMMiB:        4964,
			License:        "Apache-2.0",
			Desc:           "H2O.ai. Long inputs (256K), 4B params",
		},
		{
			Name:           "pplx-decider-flash v1.3",
			Repo:           "fxoz/pplx-decider-flash-v1.3-GGUF",
			Filename:       "pplx-decider-flash-v1.3-Q4_K_M.gguf",
			MmprojFilename: "mmproj-pplx-decider-flash-v1.3-F16.gguf",
			DecisionType:   "pplx-decider",
			SizeMB:         4489,
			MinBuild:       11447,
			Reads:          "text, images",
			VRAMMiB:        5449,
			License:        "Apache-2.0",
			Desc:           "Perplexity, community conversion. Long inputs (256K), 4B params",
			Note:           "Ask one question per request with an image. With two or more, llama-server stops the model (llama.cpp b13560).",
		},
		{
			Name:         "Nemotron 3.5 Decision 8B",
			Repo:         "ggml-org/NVIDIA-Nemotron-3.5-Decision-8B-GGUF",
			Filename:     "NVIDIA-Nemotron-3.5-Decision-8B-Q4_K_M.gguf",
			DecisionType: "nvidia-nemotron-decision",
			SizeMB:       5766,
			MinBuild:     13209,
			Reads:        "text",
			VRAMMiB:      7299,
			License:      "Apache-2.0",
			Desc:         "NVIDIA. Keeps a full KV cache, so a long context needs room, 8B params",
		},
		{
			Name:         "Granite Switch 4.1 8B",
			Repo:         "ibm-granite/granite-switch-4.1-8b-GGUF",
			Filename:     "granite-switch-4.1-8b-Q4_K_M.gguf",
			DecisionType: "granite-switch",
			SizeMB:       6412,
			MinBuild:     11700,
			Reads:        "text",
			VRAMMiB:      8384,
			License:      "Apache-2.0",
			Desc:         "IBM. Also chats, so one model answers both, 8B params",
		},
		{
			Name:           "Clef-Flash",
			Repo:           "ggml-org/Clef-Flash-GGUF",
			Filename:       "Clef-Flash-Q4_K_M.gguf",
			MmprojFilename: "mmproj-Clef-Flash-Q8_0.gguf",
			DecisionType:   "clef",
			SizeMB:         7357,
			MinBuild:       11371,
			Reads:          "text, images",
			VRAMMiB:        8930,
			License:        "Apache-2.0",
			Desc:           "Cloudflare. Keeps no KV cache, but reads the whole request in one micro-batch",
		},
		{
			Name:           "Clef-2",
			Repo:           "ggml-org/Clef-2-GGUF",
			Filename:       "Clef-2-Q4_K_M.gguf",
			MmprojFilename: "mmproj-Clef-2-Q8_0.gguf",
			DecisionType:   "clef",
			SizeMB:         33628,
			MinBuild:       13298,
			Reads:          "text, images",
			VRAMMiB:        23519,
			License:        "Apache-2.0",
			Desc:           "Cloudflare. The largest, 1M context. Its 11.5 GB per-layer table stays in system memory",
		},
	}
}

// oneBatchDecisionTypes are the decision types whose whole /v1/systemone
// prompt, with the state, the files and every question, must fit in one
// micro-batch (llama-server's README, b13560). At llama.cpp's default
// --ubatch-size of 512 one image is already too much: Clef-Flash refused
// a 552-token request with "increase the physical batch size" (asmodean,
// b13560), and answered it at 2048.
var oneBatchDecisionTypes = map[string]bool{
	"clef":                 true,
	"cloudflare-clef-omni": true,
	"laya":                 true,
	"vllm-d3":              true,
	"lfm2-d1-omni":         true,
	"lfm3-d1":              true,
	"lfm3-d1-omni":         true,
}

// OneBatchDecisionUBatch is the batch and micro-batch a one-batch decision
// model starts with: llama.cpp's default batch, the largest micro-batch
// that fits in it. It cost Clef-Flash 1.2 GiB more than 512 did, and
// Clef-2 took 23.0 GiB with it on two R9700s.
const OneBatchDecisionUBatch = DefaultBatchSize

// ReadsInOneBatch reports whether the model is a decision model that reads
// its whole prompt in one micro-batch (see oneBatchDecisionTypes).
func (m *Model) ReadsInOneBatch() bool {
	return oneBatchDecisionTypes[m.DecisionType]
}

// DefaultConfigFor is the config model m starts with when it is
// registered: DefaultConfig, with a larger batch and micro-batch for a
// decision model that reads its prompt in one micro-batch.
func DefaultConfigFor(m *Model) ModelConfig {
	cfg := DefaultConfig()
	if m != nil && m.ReadsInOneBatch() {
		cfg.BatchSize = OneBatchDecisionUBatch
		cfg.UBatchSize = OneBatchDecisionUBatch
	}
	return cfg
}
