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
	// Entry is the model entry it adds. Entry.File is
	// "<Owner>--<repo>/<file>", where downloads put it.
	Entry ModelEntry
}

// curatedModels are the built-in packs. Only add one that was tested, with
// the values of the test.
var curatedModels = []Curated{
	{
		// Tested 2026-12-25 with 0.11.0 on an RTX 5080 (16 GB) with 62 GB
		// of RAM.
		ID: "qwen4-35b-a3b-nvfp4", Title: "Qwen4-35B-A3B (NVFP4, vision)",
		Repo: "jesdga/Qwen4-35B-A3B-Basalt", File: "Qwen4-35B-A3B-NVFP4.basalt", SizeBytes: 34_384_266_513,
		Entry: ModelEntry{
			Name: "qwen4-35b-a3b", File: "jesdga--Qwen4-35B-A3B-Basalt/Qwen4-35B-A3B-NVFP4.basalt",
			MaxContext: 131072, KV: "int8", Vision: VisionDynamic, Curated: "qwen4-35b-a3b-nvfp4",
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
