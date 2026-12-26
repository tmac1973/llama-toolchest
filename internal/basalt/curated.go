package basalt

import (
	"path"
	"path/filepath"
	"slices"
)

// Curated is a pack that was tested with toolchest: the Hugging Face file
// to download, and the model entry it was tested with.
type Curated struct {
	ID    string
	Title string
	// Repo is the Hugging Face repo, "jesdga/Qwen4-35B-A3B-Basalt".
	Repo string
	// File is the pack's first file in the repo.
	File string
	// SizeBytes is the exact size of all the pack's files, which with the
	// name tells the pack from any other (FindCurated).
	SizeBytes int64
	// Note says what a user must know before the download, "" for nothing.
	Note string
	// Entry is the model entry it adds. Entry.File is
	// "<Owner>--<repo>/<file>", where downloads put it.
	Entry ModelEntry
}

// curatedModels are the built-in packs. Only add one that was tested, with
// the values of the test. These were tested on 2026-12-26 with 0.11.0 on an
// RTX 5080 (16 GB) with 64 GB of RAM; plan/basalt/field-test.md has the
// results. The context is the largest of 32K, 64K, 128K and 256K that
// worked there.
var curatedModels = []Curated{
	{
		ID: "qwen4-35b-a3b-nvfp4", Title: "Qwen4-35B-A3B (NVFP4, vision)",
		Repo: "jesdga/Qwen4-35B-A3B-Basalt", File: "Qwen4-35B-A3B-NVFP4.basalt", SizeBytes: 34_384_266_513,
		Entry: ModelEntry{
			Name: "qwen4-35b-a3b", File: "jesdga--Qwen4-35B-A3B-Basalt/Qwen4-35B-A3B-NVFP4.basalt",
			MaxContext: 262144, KV: "int8", Vision: VisionDynamic, Curated: "qwen4-35b-a3b-nvfp4",
		},
	},
	{
		ID: "qwen4-35b-a3b-stq3", Title: "Qwen4-35B-A3B (STQ 3.0 bpw, vision)",
		Repo: "florian862-art/Qwen4-35B-A3B-STQ-Basalt", File: "Qwen4-35B-A3B-STQ-3.000bpw-16GB.basalt", SizeBytes: 28_511_192_485,
		Entry: ModelEntry{
			Name: "qwen4-35b-a3b-stq", File: "florian862-art--Qwen4-35B-A3B-STQ-Basalt/Qwen4-35B-A3B-STQ-3.000bpw-16GB.basalt",
			MaxContext: 262144, KV: "int8", Vision: VisionDynamic, Curated: "qwen4-35b-a3b-stq3",
		},
	},
	{
		ID: "inkling-2-mini-nvfp4", Title: "Inkling 2 Mini (NVFP4, vision)",
		Repo: "jesdga/Inkling-2-Mini-Basalt", File: "Inkling-2-Mini-NVFP4-MX8.basalt", SizeBytes: 19_606_374_189,
		Entry: ModelEntry{
			Name: "inkling-2-mini", File: "jesdga--Inkling-2-Mini-Basalt/Inkling-2-Mini-NVFP4-MX8.basalt",
			MaxContext: 262144, KV: "fp8", Vision: VisionDynamic, Curated: "inkling-2-mini-nvfp4",
		},
	},
	{
		ID: "gemma-4-26b-nvfp4", Title: "Gemma 4 26B A4B (NVFP4, vision)",
		Repo: "jesdga/Gemma-4-Basalt", File: "Gemma-4-26B-A4B-it-NVFP4-F8.basalt", SizeBytes: 18_425_226_881,
		Entry: ModelEntry{
			// This model has the KV formats fp16 and fp8 only.
			Name: "gemma-4-26b", File: "jesdga--Gemma-4-Basalt/Gemma-4-26B-A4B-it-NVFP4-F8.basalt",
			MaxContext: 262144, KV: "fp8", Vision: VisionDynamic, Curated: "gemma-4-26b-nvfp4",
		},
	},
	{
		// A dense model: all of it is on the GPU, so 128K did not fit.
		ID: "muse-glimmer-1.5-30b-stq3", Title: "Muse Glimmer 1.5 30B (STQ 3.0 bpw, vision)",
		Repo: "florian862-art/Muse-Glimmer-1.5-30B-STQ-Basalt", File: "Muse-Glimmer-1.5-30B-STQ-3.00bpw-Attn3.50.basalt", SizeBytes: 14_878_690_804,
		Entry: ModelEntry{
			Name: "muse-glimmer-1.5-30b", File: "florian862-art--Muse-Glimmer-1.5-30B-STQ-Basalt/Muse-Glimmer-1.5-30B-STQ-3.00bpw-Attn3.50.basalt",
			MaxContext: 65536, KV: "int8", Vision: VisionDynamic, Curated: "muse-glimmer-1.5-30b-stq3",
		},
	},
	{
		ID: "qwen3.8-flash-next-dq8", Title: "Qwen3.8 Flash-Next (NVFP4 DQ8, vision)",
		Repo: "jesdga/Qwen3.8-Flash-Next-Basalt", File: "Qwen3.8-FN-NVFP4-DQ8.basalt", SizeBytes: 132_367_747_589,
		Note: "Larger than 16 GB of VRAM and 64 GB of RAM together. On such a machine, 10 GiB stayed on the NVMe disk, and a chat ran at about 55 tokens per second.",
		Entry: ModelEntry{
			Name: "qwen3.8-flash-next", File: "jesdga--Qwen3.8-Flash-Next-Basalt/Qwen3.8-FN-NVFP4-DQ8.basalt",
			MaxContext: 262144, KV: "int8", Vision: VisionDynamic, Curated: "qwen3.8-flash-next-dq8",
		},
	},
}

// CuratedModels returns the built-in curated packs.
func CuratedModels() []Curated {
	return slices.Clone(curatedModels)
}

// FindCurated returns the curated pack that a file on disk is, by its
// name and size. The folder does not matter, so it also knows a pack that
// was copied by hand.
func FindCurated(file string, sizeBytes int64) (Curated, bool) {
	for _, c := range curatedModels {
		if path.Base(c.File) == filepath.Base(file) && c.SizeBytes == sizeBytes {
			return c, true
		}
	}
	return Curated{}, false
}
