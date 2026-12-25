package forks

// Curated returns the curated forks, in the order the UI lists them.
func Curated() []Fork {
	return []Fork{avalon(), llamampere()}
}

// Find returns the curated fork with the given ID.
func Find(id string) (Fork, bool) {
	for _, f := range Curated() {
		if f.ID == id {
			return f, true
		}
	}
	return Fork{}, false
}

const avalonModelFile = "Qwen3.8-Flash-Next-Avalon-IQ3KS-00001-of-00033.gguf"
const avalonDraftFile = "MTP/mtp-Qwen3.8-Flash-Next-shared-IQ3K-IQ4NL-nohead.gguf"
const avalonMmproj = "mmproj-F16.gguf"

// avalon is freriadoc/Avalon, a fork tuned for Qwen3.8-Flash-Next (a
// 125B MoE) on one RDNA3 GPU: the dense weights, the KV cache and a cache
// of the hottest experts stay in VRAM, the other experts in system RAM.
// With two GPUs visible it runs the model as a two-stage pipeline, each
// GPU with its own layers, KV cache and expert cache.
// Its GGUF uses quant types upstream llama.cpp does not have, so the
// model only runs on this fork.
func avalon() Fork {
	return Fork{
		ID:       "avalon",
		Name:     "Avalon",
		Repo:     "https://github.com/freriadoc/Avalon",
		Backends: []string{"rocm", "cuda"},
		MaxGPUs:  2,
		HRX:      true,
		Sets:     []SetSpec{avalonSet(), avalonQwen4Set()},
		License:  "MIT (Avalon); Qwen Community License 1.0 (Qwen3.8-Flash-Next); Apache-2.0 (Qwen4-35B-A3B)",
		Notes:    "Runs Qwen3.8-Flash-Next or Qwen4-35B-A3B on RDNA3. Qwen3.8-Flash-Next keeps the experts in system RAM on one GPU, or runs on two GPUs as a two-stage pipeline. Tuned on an RX 7900 XT with ROCm 7.2.",
		Needs: Needs{
			AVX2:      true,
			ROCmArchs: []string{"gfx1100", "gfx1101", "gfx1102"},
			CUDA:      true,
		},
	}
}

// avalonSet is Avalon's Qwen3.8-Flash-Next set, in quant types only
// Avalon has. The MTP head has no LM head of its own: Avalon builds it at
// load from the main model's and --spec-draft-vocab. The vision projector
// is Unsloth's, as in Avalon's installer.
func avalonSet() SetSpec {
	return SetSpec{
		ID:   "iq3ks",
		Name: "Qwen3.8-Flash-Next Avalon IQ3_KS",
		// The launch command of Avalon's installer. --fit, on by default,
		// puts the dense weights on the GPU and the experts in RAM, and
		// the expert cache takes the rest of the VRAM; --parallel 1 keeps
		// other slots from holding part of the KV cache. -ub is a
		// ceiling: Avalon runs each prompt in the largest ubatch the
		// expert cache can lend VRAM for. --spec-draft-n-max is also a
		// ceiling, and 4 is Avalon's default. --no-mmproj-offload keeps
		// the image encoder in RAM, so its VRAM stays with the cache.
		Args: []string{
			"-c", "262144", "-b", "32768", "-ub", "32768",
			"-fa", "on", "-ctk", "q8_0", "-ctv", "q4_0",
			"--jinja", "--parallel", "1",
			"--spec-draft-n-max", "4",
			"-ubd", "256", "-ctkd", "q8_0", "-ctvd", "q8_0",
			"--no-mmproj-offload",
		},
		SpecTypes: "ngram-simple,draft-mtp",
		// With ngram-simple, two NVIDIA GPUs can stop in the middle of a
		// repetitive answer and never finish (Avalon issue 81).
		PairSpecTypes: "draft-mtp",
		ModelFileArg:  avalonModelFile,
		DraftFileArg:  avalonDraftFile,
		MmprojFileArg: avalonMmproj,
		DraftVocab:    true,
		Repo:          "freriadoc/Qwen3.8-Flash-Next-Avalon-GGUF",
		Revision:      "b0dce3e5f9a6c9f4289a679d63359348d68f5181",
		// Sizes from the Hugging Face tree API on 2026-12-25. The shards
		// are the same files as in the 2026-10-31 pin.
		Files: []ModelFile{
			{avalonModelFile, 693388160},
			{"Qwen3.8-Flash-Next-Avalon-IQ3KS-00002-of-00033.gguf", 38400184512},
			{"Qwen3.8-Flash-Next-Avalon-IQ3KS-00003-of-00033.gguf", 1959834208},
			{"Qwen3.8-Flash-Next-Avalon-IQ3KS-00004-of-00033.gguf", 1905877888},
			{"Qwen3.8-Flash-Next-Avalon-IQ3KS-00005-of-00033.gguf", 1111012160},
			{"Qwen3.8-Flash-Next-Avalon-IQ3KS-00006-of-00033.gguf", 2170465728},
			{"Qwen3.8-Flash-Next-Avalon-IQ3KS-00007-of-00033.gguf", 1188551424},
			{"Qwen3.8-Flash-Next-Avalon-IQ3KS-00008-of-00033.gguf", 2008170208},
			{"Qwen3.8-Flash-Next-Avalon-IQ3KS-00009-of-00033.gguf", 1948396000},
			{"Qwen3.8-Flash-Next-Avalon-IQ3KS-00010-of-00033.gguf", 1174691616},
			{"Qwen3.8-Flash-Next-Avalon-IQ3KS-00011-of-00033.gguf", 1786100480},
			{"Qwen3.8-Flash-Next-Avalon-IQ3KS-00012-of-00033.gguf", 2336862944},
			{"Qwen3.8-Flash-Next-Avalon-IQ3KS-00013-of-00033.gguf", 1310512704},
			{"Qwen3.8-Flash-Next-Avalon-IQ3KS-00014-of-00033.gguf", 2441460480},
			{"Qwen3.8-Flash-Next-Avalon-IQ3KS-00015-of-00033.gguf", 2087073504},
			{"Qwen3.8-Flash-Next-Avalon-IQ3KS-00016-of-00033.gguf", 1127764544},
			{"Qwen3.8-Flash-Next-Avalon-IQ3KS-00017-of-00033.gguf", 2266317792},
			{"Qwen3.8-Flash-Next-Avalon-IQ3KS-00018-of-00033.gguf", 2353966592},
			{"Qwen3.8-Flash-Next-Avalon-IQ3KS-00019-of-00033.gguf", 1188551488},
			{"Qwen3.8-Flash-Next-Avalon-IQ3KS-00020-of-00033.gguf", 2466922240},
			{"Qwen3.8-Flash-Next-Avalon-IQ3KS-00021-of-00033.gguf", 2276076032},
			{"Qwen3.8-Flash-Next-Avalon-IQ3KS-00022-of-00033.gguf", 1318870816},
			{"Qwen3.8-Flash-Next-Avalon-IQ3KS-00023-of-00033.gguf", 2257959680},
			{"Qwen3.8-Flash-Next-Avalon-IQ3KS-00024-of-00033.gguf", 2376184544},
			{"Qwen3.8-Flash-Next-Avalon-IQ3KS-00025-of-00033.gguf", 930403904},
			{"Qwen3.8-Flash-Next-Avalon-IQ3KS-00026-of-00033.gguf", 2402138880},
			{"Qwen3.8-Flash-Next-Avalon-IQ3KS-00027-of-00033.gguf", 2362324704},
			{"Qwen3.8-Flash-Next-Avalon-IQ3KS-00028-of-00033.gguf", 1246833280},
			{"Qwen3.8-Flash-Next-Avalon-IQ3KS-00029-of-00033.gguf", 1325736544},
			{"Qwen3.8-Flash-Next-Avalon-IQ3KS-00030-of-00033.gguf", 2420606496},
			{"Qwen3.8-Flash-Next-Avalon-IQ3KS-00031-of-00033.gguf", 1286154880},
			{"Qwen3.8-Flash-Next-Avalon-IQ3KS-00032-of-00033.gguf", 1325736544},
			{"Qwen3.8-Flash-Next-Avalon-IQ3KS-00033-of-00033.gguf", 1391129888},
			{avalonDraftFile, 1305454848},
			// The expert ranking the cache is filled from at load; Avalon
			// reads it from beside the model.
			{"moe-cache-ranking.bin", 177192},
		},
		SideFiles: []SideFile{{
			Path:     avalonMmproj,
			Bytes:    904004000,
			Repo:     "unsloth/Qwen3.8-Flash-Next-GGUF",
			Revision: "f5d175de2cf7f720d45d6064019a81fcf056e986",
		}},
		// A 32 GB host reports about 31 GiB, so warn below 28 GiB, as
		// Avalon's installer does.
		MinRAMGiB:  28,
		MinDiskGiB: 98,
		Notes:      "Avalon's IQ3_KS Qwen3.8-Flash-Next with its MTP head, and most experts in system RAM. Takes images.",
		// The thinking-mode values on the model card,
		// https://huggingface.co/Qwen/Qwen3.8-Flash-Next.
		SamplingDefaults: map[string]any{
			"temperature": 1.0,
			"top_p":       0.95,
			"top_k":       20,
			"min_p":       0.0,
		},
	}
}

const avalonQwen4ModelFile = "Qwen4-35B-A3B-Avalon-IQ4K-00001-of-00003.gguf"
const avalonQwen4DraftFile = "MTP/mtp-Qwen4-35B-A3B-shared-Q8_0.gguf"
const avalonQwen4Mmproj = "mmproj-Qwen4-35B-A3B-Q8_0.gguf"

// avalonQwen4Set is Avalon's Qwen4-35B-A3B set. The weights and the
// shared Q8_0 MTP head are in Avalon's repository. The head has no
// embeddings and no LM head: Avalon borrows the main model's embeddings
// and builds the draft LM head at load from --spec-draft-vocab. The
// vision projector is ggml-org's. The launch options and
// GGML_CUDA_MOE_CACHE_MIN_EXPERT_KB are Avalon's qwen4 installer.
func avalonQwen4Set() SetSpec {
	return SetSpec{
		ID:   "qwen4",
		Name: "Qwen4-35B-A3B Avalon IQ4_K",
		Args: []string{
			"-c", "262144", "-b", "32768", "-ub", "32768",
			"-fa", "on", "-ctk", "q8_0", "-ctv", "q4_0",
			"--jinja", "--parallel", "1",
			"--spec-draft-n-max", "4",
			"-ubd", "1024", "-ctkd", "q8_0", "-ctvd", "q8_0",
			"--no-mmproj-offload",
		},
		SpecTypes:     "draft-mtp",
		Env:           []string{"GGML_CUDA_MOE_CACHE_MIN_EXPERT_KB=256"},
		ModelFileArg:  avalonQwen4ModelFile,
		DraftFileArg:  avalonQwen4DraftFile,
		MmprojFileArg: avalonQwen4Mmproj,
		DraftVocab:    true,
		Repo:          "freriadoc/Qwen4-35B-A3B-Avalon-GGUF",
		Revision:      "dadca510e9868e50db75c1da291661bdf6455313",
		// Sizes from the Hugging Face tree API on 2026-12-25. Shards 1
		// and 2 have the hyper-connection FFN weights in Q8_0 since
		// 2026-12-13 (Avalon issue 148); the BF16 ones are in hc-bf16/.
		Files: []ModelFile{
			{avalonQwen4ModelFile, 12261311328},
			{"Qwen4-35B-A3B-Avalon-IQ4K-00002-of-00003.gguf", 11348515488},
			{"Qwen4-35B-A3B-Avalon-IQ4K-00003-of-00003.gguf", 15360344256},
			{avalonQwen4DraftFile, 926117632},
		},
		SideFiles: []SideFile{{
			Path:     avalonQwen4Mmproj,
			Bytes:    614194208,
			Repo:     "ggml-org/Qwen4-35B-A3B-GGUF",
			Revision: "3491e7cd686ae33d406931faf76db98fc6cb9c06",
		}},
		// Measured with 64 GB of RAM; the experts and the embedding
		// table stay in RAM. A 64 GB host reports about 62 GiB, so warn
		// below 56 GiB, as Avalon's installer does. The files are about
		// 38 GiB; the installer still asks for 44 GiB free.
		MinRAMGiB:  56,
		MinDiskGiB: 44,
		Notes:      "Avalon's IQ4_K Qwen4-35B-A3B with its shared Q8_0 MTP head, and the expert cache open to experts of 256 KiB and up. Takes images.",
		SamplingDefaults: map[string]any{
			"temperature": 1.0,
			"top_p":       0.95,
			"top_k":       20,
			"min_p":       0.0,
		},
	}
}

// llamampere is JakeATX/llamAmpere, a fork tuned for RTX 30-series
// (Ampere, sm_86) cards. It runs its own Qwen3.8 27B and Inkling 2 Mini
// files ("ATX" quants that only it reads) with one --preset per card
// size, which sets the context, the KV cache, the drafter, the memory
// margin and the sampling. It also runs ordinary GGUF files.
//
// On compute2 (one RTX A4000) on 2026-12-04, v0.8.0.4 decoded Qwen3.8
// 27B at 46 tok/s and Inkling 2 Mini at 49 tok/s after a 100K-token
// prompt, against 13.6 and 8.3 tok/s for stock llama.cpp on two cards.
// qwenLSAMap is the LSA map of llamAmpere's Qwen3.8 27B files, from the
// AI3 repo, for a set whose own repo does not ship it.
var qwenLSAMap = SideFile{
	Path:     "lsa-qwen38-27b-d2048.gguf",
	Bytes:    8390624,
	Repo:     "jakeatx/qwen3.8-27b-Swift1.5-Uncensored-ATX-AI3",
	Revision: "000dd3cab1af67feb4a39d3f2e1d88f974fb2370",
}

// qwen4Companions is llamAmpere's Qwen4-35B-A3B companion repo. Its
// N-gram embedding table (--ple) and vision projector are the same for
// every Qwen4 set, so they are shared side files: downloaded once and
// kept while any Qwen4 set is stored. Of the three tables this is the
// 8-bit one, llamAmpere's default. Sizes from the Hugging Face tree API
// on 2026-12-17.
const qwen4CompanionsRepo = "jakeatx/Qwen4-35B-A3B-ATX-Companions-GGUF"
const qwen4CompanionsRevision = "e6c8d609705259e6bf08d5279403207172a1158f"

var qwen4PLE = SideFile{
	Path:     "qwen4_ple_q8_0.gguf",
	Bytes:    21760490304,
	Repo:     qwen4CompanionsRepo,
	Revision: qwen4CompanionsRevision,
	Shared:   true,
}

var qwen4Mmproj = SideFile{
	Path:     "mmproj-Qwen4-35B-A3B-BF16.gguf",
	Bytes:    902822368,
	Repo:     qwen4CompanionsRepo,
	Revision: qwen4CompanionsRevision,
	Shared:   true,
}

// qwen4DFlash2 is the DFlash 2 drafter of the 24 GB Qwen4 files.
// llamAmpere finds it by name beside the model and uses it on a 24 GB
// card with one slot, above 163,840 tokens of context; below that the
// file's built-in MTP head drafts.
const qwen4DFlash2 = "Qwen4-35B-A3B-Dflash2-Q5_K_M.gguf"

// qwen4Set is one llamAmpere Qwen4-35B-A3B set: the model file of repo
// (and its drafter, when the repo has one), with the shared --ple table
// and vision projector.
func qwen4Set(id, name, repo, revision string, model ModelFile, drafter bool) SetSpec {
	files := []ModelFile{model}
	if drafter {
		files = append(files, ModelFile{qwen4DFlash2, 346120864})
	}
	return SetSpec{
		ID:            id,
		Name:          name,
		Repo:          repo,
		Revision:      revision,
		Files:         files,
		SideFiles:     []SideFile{qwen4PLE, qwen4Mmproj},
		ModelFileArg:  model.Path,
		MmprojFileArg: qwen4Mmproj.Path,
		PLEFileArg:    qwen4PLE.Path,
	}
}

// qwen4Notes is the part of every Qwen4 set's notes about the shared
// files.
const qwen4Notes = " Takes images. The N-gram table (--ple, 21.8 GB, read from the disk as needed) and the vision file are shared by all Qwen4 sets and download once. Needs llamAmpere v0.8.2.2 or newer."

// loopedNotes describes llamAmpere's looped Qwen3.8 27B files.
const loopedNotes = "Qwen3.8 27B (Swift 1.5 fine-tune) with a loop adapter: layers 24 to 39 run three times per token, about 40% slower. No quality gain is measured yet. LLAMA_LOOP_PASSES=1 or 2 in Extra environment makes it faster."

func llamampere() Fork {
	qwenSampling := map[string]any{"temperature": 1.0, "top_p": 0.95, "top_k": 20, "min_p": 0.0}
	// generation_config.json of thinkingmachines/Inkling-2-Mini.
	inklingSampling := map[string]any{"temperature": 1.0}
	const inklingMmproj = "mmproj-Inkling-2-Mini-F16.gguf"
	return Fork{
		ID:       "llamampere",
		Name:     "llamAmpere",
		Repo:     "https://github.com/JakeATX/llamAmpere",
		Backends: []string{"cuda"},
		// Its tensor split runs Qwen3.8 27B on two cards.
		ReleaseTags: true,
		MaxGPUs:     2,
		// Revisions and sizes from the Hugging Face API on 2026-12-04.
		// The LSA map of the Qwen sets has no flag: llamAmpere reads it
		// from the model's folder.
		Sets: []SetSpec{
			{
				ID:       "qwen27b-ai3",
				Name:     "Qwen3.8 27B Swift 1.5 ATX-AI3 (12 and 16 GB cards)",
				Repo:     "jakeatx/qwen3.8-27b-Swift1.5-Uncensored-ATX-AI3",
				Revision: "000dd3cab1af67feb4a39d3f2e1d88f974fb2370",
				Files: []ModelFile{
					{"qwen3.8-27b-Swift1.5-Uncensored-ATX-AI3.gguf", 11242149920},
					{"lsa-qwen38-27b-d2048.gguf", 8390624},
				},
				ModelFileArg:     "qwen3.8-27b-Swift1.5-Uncensored-ATX-AI3.gguf",
				SamplingDefaults: qwenSampling,
				Notes:            "Qwen3.8 27B (Swift 1.5 fine-tune) at 3 bits per weight, with MTP drafting built in.",
				Presets: []Preset{
					{Name: "16dense", Label: "16 GB card", MinVRAMMiB: 15000, Headless: true},
					{Name: "12dense", Label: "12 GB card", MinVRAMMiB: 11000, Headless: true},
				},
				MinRAMGiB:  16,
				MinDiskGiB: 12,
			},
			{
				ID:       "qwen27b-ai4",
				Name:     "Qwen3.8 27B Swift 1.5 ATX-AI4 (24 GB cards)",
				Repo:     "jakeatx/qwen3.8-27b-Swift1.5-Uncensored-ATX-AI4",
				Revision: "30cc4e6a3785e81f9f53861a7b69de2300cdf54b",
				Files: []ModelFile{
					{"qwen3.8-27b-Swift1.5-Uncensored-ATX-AI4.gguf", 14416419520},
				},
				ModelFileArg:     "qwen3.8-27b-Swift1.5-Uncensored-ATX-AI4.gguf",
				SamplingDefaults: qwenSampling,
				Notes:            "Qwen3.8 27B (Swift 1.5 fine-tune) at 4.2 bits per weight, with MTP drafting built in.",
				Presets: []Preset{
					{Name: "24dense", Label: "24 GB card", MinVRAMMiB: 23000, Headless: true},
				},
				MinRAMGiB:  16,
				MinDiskGiB: 15,
			},
			{
				ID:       "qwen27b-ai5",
				Name:     "Qwen3.8 27B Swift 1.5 ATX-AI5 (two 24 GB cards)",
				Repo:     "jakeatx/qwen3.8-27b-Swift1.5-Uncensored-ATX-AI5",
				Revision: "484ac8c6c399a793e1e6b9b5538b7bb046e22eb5",
				Files: []ModelFile{
					{"qwen3.8-27b-Swift1.5-Uncensored-ATX-AI5.gguf", 19993690944},
				},
				// No card preset: the launch line of the model card, with
				// the context it gives for one 24 GB card. On two cards,
				// --split-mode tensor and a larger -c in Extra arguments.
				Args:             []string{"-c", "32768", "-fa", "on", "-ctk", "sjkvarn4", "-ctv", "sjkvarn4"},
				ModelFileArg:     "qwen3.8-27b-Swift1.5-Uncensored-ATX-AI5.gguf",
				SamplingDefaults: qwenSampling,
				Notes:            "Qwen3.8 27B (Swift 1.5 fine-tune) at 5.8 bits per weight, closer to the full model than AI4, with MTP drafting built in. Made for two 24 GB cards with --split-mode tensor; one 24 GB card runs it with 32K tokens of context. Needs llamAmpere v0.9.0.2 or newer.",
				MinRAMGiB:        16,
				MinDiskGiB:       21,
			},
			{
				ID:       "qwen27b-ai2",
				Name:     "Qwen3.8 27B Swift 1.5 ATX-AI2 (10 GB cards)",
				Repo:     "jakeatx/qwen3.8-27b-Swift1.5-Uncensored-ATX-AI2",
				Revision: "0ea1f9fe964e325a8ef6db0f7a3d9022a891ea80",
				Files: []ModelFile{
					{"qwen3.8-27b-Swift1.5-Uncensored-ATX-AI2.gguf", 9138303264},
				},
				// The repo has no LSA map; 10dense reads the AI3 repo's
				// map from the model's folder.
				SideFiles:        []SideFile{qwenLSAMap},
				ModelFileArg:     "qwen3.8-27b-Swift1.5-Uncensored-ATX-AI2.gguf",
				SamplingDefaults: qwenSampling,
				Notes:            "Qwen3.8 27B (Swift 1.5 fine-tune) at 2.3 bits per weight, with MTP drafting built in. Part of the work runs from system RAM.",
				Presets: []Preset{
					{Name: "10dense", Label: "10 GB card", MinVRAMMiB: 9500, Headless: true},
				},
				MinRAMGiB:  16,
				MinDiskGiB: 10,
			},
			{
				ID:       "qwen27b-ai2-8gb",
				Name:     "Qwen3.8 27B Swift 1.5 ATX-AI2-8GB (8 GB cards)",
				Repo:     "jakeatx/qwen3.8-27b-Swift1.5-Uncensored-ATX-AI2-8GB",
				Revision: "c24833e64ff8e45ebf2a4711a2d27412597fc7f6",
				// 8dense reads the MTP drafter (mtp-dm.gguf) and the LSA
				// map from the model's folder; it does not start without
				// the drafter.
				Files: []ModelFile{
					{"qwen3.8-27b-Swift1.5-Uncensored-ATX-AI2-8GB.gguf", 8393828704},
					{"mtp-dm.gguf", 127489024},
					{"lsa-qwen38-27b-d2048.gguf", 8390624},
				},
				ModelFileArg:     "qwen3.8-27b-Swift1.5-Uncensored-ATX-AI2-8GB.gguf",
				SamplingDefaults: qwenSampling,
				Notes:            "Qwen3.8 27B (Swift 1.5 fine-tune) for 8 GB cards, with a separate MTP drafter. Part of the work runs from system RAM. Best with no display on the card.",
				Presets: []Preset{
					// 8dense always uses its no-display margin, so it has
					// no -headless choice.
					{Name: "8dense", Label: "8 GB card", MinVRAMMiB: 7500},
				},
				MinRAMGiB:  16,
				MinDiskGiB: 9,
			},
			{
				ID:       "qwen27b-ai4-looped",
				Name:     "Qwen3.8 27B Swift 1.5 ATX-AI4 Looped (24 GB cards)",
				Repo:     "jakeatx/qwen3.8-27b-Swift1.5-Uncensored-ATX-AI4-Looped-GGUF",
				Revision: "4f204675afa3f1a98950274a6e40b2d1add58475",
				Files: []ModelFile{
					{"qwen3.8-27b-Swift1.5-Uncensored-ATX-AI4-Looped.gguf", 14556747712},
				},
				// The context llamAmpere's setup guide runs this file with.
				Args:             []string{"-c", "131072"},
				ModelFileArg:     "qwen3.8-27b-Swift1.5-Uncensored-ATX-AI4-Looped.gguf",
				SamplingDefaults: qwenSampling,
				Notes:            loopedNotes,
				Presets: []Preset{
					{Name: "24dense", Label: "24 GB card", MinVRAMMiB: 23000, Headless: true},
				},
				MinRAMGiB:  16,
				MinDiskGiB: 15,
			},
			{
				ID:       "qwen27b-12gb-looped",
				Name:     "Qwen3.8 27B Swift 1.5 ATX 3.0 bpw Looped (12 and 16 GB cards)",
				Repo:     "jakeatx/qwen3.8-27b-Swift1.5-Uncensored-ATX-12GB-3.0bpw-Looped-GGUF",
				Revision: "9ff5e97af6bedadd1cebe6a31ae700faa2501e92",
				Files: []ModelFile{
					{"qwen3.8-27b-Swift1.5-Uncensored-ATX-12GB-3.0bpw-Looped.gguf", 11382478112},
					{"lsa-qwen38-27b-d2048.gguf", 8390624},
				},
				// The context llamAmpere's setup guide runs this file with,
				// on a 12 GB card with no display. 16dense does not start
				// with this file, so a 16 GB card uses 12dense too.
				Args:             []string{"-c", "180224"},
				ModelFileArg:     "qwen3.8-27b-Swift1.5-Uncensored-ATX-12GB-3.0bpw-Looped.gguf",
				SamplingDefaults: qwenSampling,
				Notes:            loopedNotes + " On a 12 GB card, choose No display: the context is sized for it.",
				Presets: []Preset{
					{Name: "12dense", Label: "12 and 16 GB cards", MinVRAMMiB: 11000, Headless: true},
				},
				MinRAMGiB:  16,
				MinDiskGiB: 12,
			},
			{
				ID:       "inkling-12gb",
				Name:     "Inkling 2 Mini ATX 4.1 bpw (12 and 16 GB cards)",
				Repo:     "jakeatx/Inkling-2-Mini-ATX-12GB-4.1bpw-GGUF",
				Revision: "d367be9f02c62f758421aa1db50fa076550ca8dd",
				Files: []ModelFile{
					{"Inkling-2-Mini-ATX-12GB-4.1bpw.gguf", 13467311072},
					{inklingMmproj, 639348192},
				},
				ModelFileArg:     "Inkling-2-Mini-ATX-12GB-4.1bpw.gguf",
				MmprojFileArg:    inklingMmproj,
				SamplingDefaults: inklingSampling,
				Notes:            "Inkling 2 Mini with most experts in system RAM and the busiest in a GPU cache. Takes images.",
				Presets: []Preset{
					{Name: "12ink", Label: "12 GB card", MinVRAMMiB: 11000, Headless: true},
				},
				// The preset locks about 11 GiB of experts in RAM and wants
				// headroom on top (compute2 log: "need 17.3 GiB").
				MinRAMGiB:  32,
				MinDiskGiB: 15,
			},
			{
				ID:       "inkling-24gb",
				Name:     "Inkling 2 Mini ATX 5.4 bpw + drafter (24 GB cards)",
				Repo:     "jakeatx/Inkling-2-Mini-ATX-GGUF",
				Revision: "de1fb7d0f1365660dfc4b2e90846be8c91893b98",
				Files: []ModelFile{
					{"Inkling-2-Mini-ATX-NVFP4Q8-5.4bpw.gguf", 17557184320},
					{"Inkling-2-Mini-ATX-Drafter-Q8_0.gguf", 453522464},
					{inklingMmproj, 639348192},
				},
				ModelFileArg:     "Inkling-2-Mini-ATX-NVFP4Q8-5.4bpw.gguf",
				DraftFileArg:     "Inkling-2-Mini-ATX-Drafter-Q8_0.gguf",
				MmprojFileArg:    inklingMmproj,
				SamplingDefaults: inklingSampling,
				Notes:            "Inkling 2 Mini on the GPU, with its drafter. Takes images.",
				Presets: []Preset{
					{Name: "24ink", Label: "24 GB card", MinVRAMMiB: 23000, Headless: true},
				},
				MinRAMGiB:  32,
				MinDiskGiB: 20,
			},
			{
				ID:       "inkling-24gb-44",
				Name:     "Inkling 2 Mini ATX 4.4 bpw + drafter (24 GB cards)",
				Repo:     "jakeatx/Inkling-2-Mini-ATX-24GB-4.4bpw-GGUF",
				Revision: "30101dc1776a2e29c87aae14e47d56e4a8ee2246",
				Files: []ModelFile{
					{"Inkling-2-Mini-ATX-24GB-4.4bpw.gguf", 14327273920},
					{"Inkling-2-Mini-ATX-Drafter-Q8_0.gguf", 453522464},
					{inklingMmproj, 639348192},
				},
				ModelFileArg:     "Inkling-2-Mini-ATX-24GB-4.4bpw.gguf",
				DraftFileArg:     "Inkling-2-Mini-ATX-Drafter-Q8_0.gguf",
				MmprojFileArg:    inklingMmproj,
				SamplingDefaults: inklingSampling,
				Notes:            "Inkling 2 Mini on the GPU, with its drafter. Smaller than the 5.4 bpw file, which leaves room for more context or another program on the card. Takes images. Needs llamAmpere v0.8 or newer.",
				Presets: []Preset{
					{Name: "24ink", Label: "24 GB card", MinVRAMMiB: 23000, Headless: true},
				},
				MinRAMGiB:  32,
				MinDiskGiB: 16,
			},
			{
				ID:       "swift-inkling-24gb",
				Name:     "Swift Inkling 2 Mini ATX 5.4 bpw + drafter (24 GB cards)",
				Repo:     "jakeatx/Swift-Inkling-2-Mini-ATX-24GB-5.4bpw-GGUF",
				Revision: "88b6695c7b9945177e5d25977a5796c0dfcd079e",
				Files: []ModelFile{
					{"Swift-Inkling-2-Mini-ATX-NVFP4Q8-5.4bpw.gguf", 17557184320},
					{"Swift-Inkling-2-Mini-ATX-Drafter-Q8_0.gguf", 453522464},
					{inklingMmproj, 639348192},
				},
				ModelFileArg:  "Swift-Inkling-2-Mini-ATX-NVFP4Q8-5.4bpw.gguf",
				DraftFileArg:  "Swift-Inkling-2-Mini-ATX-Drafter-Q8_0.gguf",
				MmprojFileArg: inklingMmproj,
				// UkisAI's recommended sampling for Swift Inkling 2 Mini.
				SamplingDefaults: map[string]any{"temperature": 1.0, "top_p": 0.95, "top_k": 20},
				Notes:            "Swift Inkling 2 Mini (UkisAI's fine-tune that thinks in fewer tokens) on the GPU, with a drafter matched to it. Takes images. Needs llamAmpere v0.8 or newer.",
				Presets: []Preset{
					{Name: "24ink", Label: "24 GB card", MinVRAMMiB: 23000, Headless: true},
				},
				MinRAMGiB:  32,
				MinDiskGiB: 20,
			},
			{
				ID:       "inkling-small",
				Name:     "Inkling 2 Mini ATX 3.7 bpw (8 and 10 GB cards)",
				Repo:     "jakeatx/Inkling-2-Mini-ATX-SmallCard-GGUF",
				Revision: "a639e9a6250b5331f07e19c08b62029f633fd330",
				Files: []ModelFile{
					{"Inkling-2-Mini-ATX-8GB-10GB-3.7bpw.gguf", 12206278464},
					{inklingMmproj, 639348192},
				},
				ModelFileArg:     "Inkling-2-Mini-ATX-8GB-10GB-3.7bpw.gguf",
				MmprojFileArg:    inklingMmproj,
				SamplingDefaults: inklingSampling,
				Notes:            "Inkling 2 Mini with most experts in system RAM and the busiest in a GPU cache. Takes images. Speed depends on the PCIe slot and the RAM.",
				Presets: []Preset{
					{Name: "10ink", Label: "10 GB card", MinVRAMMiB: 9500, Headless: true},
					{Name: "8ink", Label: "8 GB card", MinVRAMMiB: 7500, Headless: true},
				},
				// The experts stay in RAM: llamAmpere asks for at least the
				// model file size free, as for the 12 GB set.
				MinRAMGiB:  32,
				MinDiskGiB: 14,
			},
			qwen4Large("qwen4-24gb", "Qwen4-35B-A3B ATX 4.6 bpw (24 GB cards)",
				"jakeatx/Qwen4-35B-A3B-ATX-24GB-4.6bpw-GGUF", "2d760a80bc47e4dbbd47936dc268722a4a4fc822",
				ModelFile{"Qwen4-35B-A3B-ATX-24GB-4.6bpw.gguf", 20468150688}, true, "500224",
				"Qwen4-35B-A3B on the GPU with about 500K tokens of context, and its DFlash 2 drafter for long chats.", 42),
			qwen4Large("qwen4-24gb-1m", "Qwen4-35B-A3B ATX 3.7 bpw 1M context (24 GB cards)",
				"jakeatx/Qwen4-35B-A3B-ATX-24GB-1M-3.7bpw-GGUF", "73a26a49064e98a283a6f2d1835cb5eb24511a2d",
				ModelFile{"Qwen4-35B-A3B-ATX-24GB-1M-3.7bpw.gguf", 16628003232}, true, "1048576",
				"Qwen4-35B-A3B on the GPU with 1M tokens of context, at a lower quality than the 4.6 bpw file.", 38),
			qwen4Large("qwen4-24gb-swift", "Swift Qwen4-35B-A3B Uncensored ATX 4.6 bpw (24 GB cards)",
				"jakeatx/Swift-Qwen4-35B-A3B-Uncensored-ATX-AI4.6-24GB-GGUF", "f500829b7f666b8db3d103e6f7431176d52deec9",
				ModelFile{"Swift-Qwen4-35B-A3B-Uncensored-Heretic-ATX-AI4.6-24GB.gguf", 20443275872}, false, "500224",
				"Swift Qwen4-35B-A3B Uncensored (Heretic) on the GPU with about 500K tokens of context.", 42),
			// The standard (not uncensored) Swift fine-tune, from the
			// Hugging Face API on 2026-12-17. Its repo also has a runtime
			// decensor file, left out: it needs llamAmpere v0.9.1.
			qwen4Large("qwen4-24gb-swift-std", "Swift Qwen4-35B-A3B ATX 4.6 bpw (24 GB cards)",
				"jakeatx/Swift-Qwen4-35B-A3B-ATX-24GB-4.6bpw-GGUF", "b1682b96f7394c88ada7da4272651be2b1e6a60f",
				ModelFile{"Swift-Qwen4-35B-A3B-ATX-24GB-4.6bpw.gguf", 20443275872}, false, "500224",
				"Swift Qwen4-35B-A3B (UkisAI's fine-tune that thinks in fewer tokens) on the GPU with about 500K tokens of context.", 42),
			qwen4Small("qwen4-12gb", "Qwen4-35B-A3B ATX 3.5 bpw (12 and 16 GB cards)",
				"jakeatx/Qwen4-35B-A3B-ATX-12GB-3.5bpw-GGUF", "8960b5f36aa6a343f532f024b5d5b75c76b3332e",
				ModelFile{"Qwen4-35B-A3B-ATX-12GB-3.5bpw.gguf", 15506420096},
				[]Preset{
					{Name: "16qwen4", Label: "16 GB card", MinVRAMMiB: 15000, Headless: true},
					{Name: "12qwen4", Label: "12 GB card", MinVRAMMiB: 11000, Headless: true},
				}, 37),
			qwen4Small("qwen4-10gb", "Qwen4-35B-A3B ATX 3.1 bpw (10 GB cards)",
				"jakeatx/Qwen4-35B-A3B-ATX-10GB-3.1bpw-GGUF", "9dda0e180642a64cfb2a031b6b45457553376de9",
				ModelFile{"Qwen4-35B-A3B-ATX-10GB-3.1bpw.gguf", 13949677952},
				[]Preset{{Name: "10qwen4", Label: "10 GB card", MinVRAMMiB: 9500, Headless: true}}, 36),
			qwen4Small("qwen4-8gb", "Qwen4-35B-A3B ATX 2.9 bpw (8 GB cards)",
				"jakeatx/Qwen4-35B-A3B-ATX-8GB-2.9bpw-GGUF", "a10ca27a85278a4b9becd448bbaffc7120e76a70",
				ModelFile{"Qwen4-35B-A3B-ATX-8GB-2.9bpw.gguf", 12926726496},
				[]Preset{{Name: "8qwen4", Label: "8 GB card", MinVRAMMiB: 7500, Headless: true}}, 35),
		},
		AnyModel:     true,
		AnyModelArgs: []string{"--fit", "on", "-fa", "on", "--jinja"},
		Decensor:     true,
		License:      "MIT (llamAmpere and the loop adapter of the looped files); Swift Open License 1.0 and Apache 2.0 (Qwen3.8 27B Swift 1.5 files); Apache 2.0 (Inkling 2 Mini, Swift Inkling 2 Mini and Qwen4-35B-A3B files)",
		Notes:        "Tuned for RTX 30-series (Ampere) cards, 8 to 24 GB. Runs its own Qwen3.8 27B, Inkling 2 Mini and Qwen4-35B-A3B files with card presets, or a downloaded chat model.",
		Needs: Needs{
			AVX2:      true,
			CUDA:      true,
			CUDAArchs: []string{"sm_86"},
		},
	}
}

// qwen4Large is a llamAmpere Qwen4 set for 24 GB cards. These files have
// no card preset: the options are the launch line of the file's model
// card, with the context ctx it is sized for on one 24 GB card.
func qwen4Large(id, name, repo, revision string, model ModelFile, drafter bool, ctx, notes string, minDiskGiB int) SetSpec {
	set := qwen4Set(id, name, repo, revision, model, drafter)
	set.Args = []string{"-c", ctx, "-np", "1", "-fa", "on", "-ctk", "sjkvarn4", "-ctv", "sjkvarn4"}
	set.SamplingDefaults = qwen4Sampling()
	set.Notes = notes + qwen4Notes
	set.MinRAMGiB = 16
	set.MinDiskGiB = minDiskGiB
	return set
}

// qwen4Small is a llamAmpere Qwen4 set for 8 to 16 GB cards: the routed
// experts stay in system RAM, with the busiest in a GPU cache.
func qwen4Small(id, name, repo, revision string, model ModelFile, presets []Preset, minDiskGiB int) SetSpec {
	set := qwen4Set(id, name, repo, revision, model, false)
	set.Presets = presets
	set.SamplingDefaults = qwen4Sampling()
	set.Notes = "Qwen4-35B-A3B with the experts in system RAM and the busiest in a GPU cache. Speed depends on the PCIe slot and the RAM." + qwen4Notes
	// The experts are locked in RAM, as for the small Inkling sets.
	set.MinRAMGiB = 32
	set.MinDiskGiB = minDiskGiB
	return set
}

// qwen4Sampling is Qwen4-35B-A3B's sampling, as for Avalon's Qwen4 set.
func qwen4Sampling() map[string]any {
	return map[string]any{"temperature": 1.0, "top_p": 0.95, "top_k": 20, "min_p": 0.0}
}
