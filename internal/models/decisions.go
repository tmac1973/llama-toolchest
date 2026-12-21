package models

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
	License  string `json:"license"`
	Desc     string `json:"desc"` // Short description
}

// SizeLabel is the download size for the card: MB below 1 GB, GB above.
func (p DecisionModelPreset) SizeLabel() string { return sizeLabelMB(p.SizeMB) }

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
			License:        "Apache-2.0",
			Desc:           "Perplexity, community conversion. Long inputs (256K), 4B params",
		},
		{
			Name:         "Nemotron 3.5 Decision 8B",
			Repo:         "ggml-org/NVIDIA-Nemotron-3.5-Decision-8B-GGUF",
			Filename:     "NVIDIA-Nemotron-3.5-Decision-8B-Q4_K_M.gguf",
			DecisionType: "nvidia-nemotron-decision",
			SizeMB:       5766,
			MinBuild:     13209,
			Reads:        "text",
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
			License:        "Apache-2.0",
			Desc:           "Cloudflare. Keeps no KV cache; a prompt must fit in one micro-batch",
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
			License:        "Apache-2.0",
			Desc:           "Cloudflare. The largest, 1M context; needs more than 32 GB of GPU memory. A prompt must fit in one micro-batch",
		},
	}
}
