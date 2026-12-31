package generation

import (
	"errors"
	"slices"
)

// trellis.cpp (github.com/pwilkin/trellis.cpp) makes a textured 3D model
// from one picture with Microsoft's TRELLIS.2-4B. Its server,
// trellis-server, gets a folder of model files with fixed names. Each
// trellis set is the ten files it needs, one per slot, and there are no
// custom trellis sets.

// The GGUF files the trellis.cpp author publishes, pinned to the revision
// tested on issue #1077 (2026-12-31).
const (
	TrellisRepo     = "ilintar/trellis2-gguf"
	TrellisRevision = "b351a711f70feb136c98297c501a69b28586e594"
)

// TrellisSlots are the files of a trellis set, all required. A slot is the
// file name trellis-server looks for in its --models folder, without
// ".gguf". The repo also has shape_enc.gguf, which only refining an
// existing mesh needs.
var TrellisSlots = []string{
	"birefnet", "dinov3",
	"ss_flow", "ss_dec",
	"shape_flow_512", "shape_flow_1024", "shape_dec",
	"tex_flow_512", "tex_flow_1024", "tex_dec",
}

// ErrTrellisCannotRun is why a trellis instance does not start or measure.
var ErrTrellisCannotRun = errors.New("3D instances cannot run yet in this version")

// CanRun returns why instances of a kind cannot start or be measured, or
// nil when they can. Callers ask before they stop anything to make room.
func (k BackendKind) CanRun() error {
	if k == KindTrellis {
		return ErrTrellisCannotRun
	}
	return nil
}

// DINOv3LicenseURL is the license of the DINOv3 image encoder, which every
// trellis set has a copy of. The other files are under MIT.
const DINOv3LicenseURL = "https://ai.meta.com/resources/models-and-libraries/dinov3-license"

// trellisFlagReasons say why trellis-server gets each flag toolchest adds.
// They come before FlagReasons, where ace-server's reasons have some of the
// same flags.
var trellisFlagReasons = map[string]string{
	"--host":        "The address trellis-server listens on: the same one toolchest's router uses.",
	"--models":      "The folder of links to the set's files. The server expects fixed file names.",
	"--gpu":         "The server sees only the instance's GPU, so it is always 0.",
	"--require-gpu": "Stops the server from using the CPU when the GPU does not work.",
}

// trellisEntries are the trellis catalog sets, the smaller one first.
func trellisEntries() []CatalogEntry {
	const (
		license = "MIT, and the DINOv3 License for its image encoder"
		about   = "Makes a textured 3D model, a GLB file, from one picture of an object. It takes no prompt. "
		needs   = " Needs a trellis.cpp build. The DINOv3 License does not allow some uses, such as weapons."
	)
	return []CatalogEntry{
		{
			ID:   "trellis2-4b-q8",
			Name: "TRELLIS.2 4B Q8",
			Kind: KindTrellis,
			// The two files that are not in q8/ here are the same in
			// both sets, so they are downloaded once.
			Components: trellisComponents("q8/", map[string]int64{
				"birefnet":        882749024,
				"dinov3":          323657920,
				"ss_flow":         1376059040,
				"ss_dec":          147379392,
				"shape_flow_512":  1376125952,
				"shape_flow_1024": 1376125952,
				"shape_dec":       881361568,
				"tex_flow_512":    1376178176,
				"tex_flow_1024":   1376178176,
				"tex_dec":         881344576,
			}),
			License:    license,
			LicenseURL: DINOv3LicenseURL,
			Notes: about + "At resolution 1024, a complex object took about 6 minutes on a Radeon AI PRO R9700, " +
				"with a peak of about 5.9 GiB of VRAM. A simple object takes less of both." + needs,
		},
		{
			ID:   "trellis2-4b-f16",
			Name: "TRELLIS.2 4B F16",
			Kind: KindTrellis,
			Components: trellisComponents("", map[string]int64{
				"birefnet":        882749024,
				"dinov3":          606773440,
				"ss_flow":         2586488480,
				"ss_dec":          147379392,
				"shape_flow_512":  2586636032,
				"shape_flow_1024": 2586636032,
				"shape_dec":       948745344,
				"tex_flow_512":    2586734336,
				"tex_flow_1024":   2586734336,
				"tex_dec":         948713888,
			}),
			License:    license,
			LicenseURL: DINOv3LicenseURL,
			Notes: about + "The same model as the Q8 set, with less compressed weights. At resolution 1024, a complex object took " +
				"about 6 minutes on a Radeon AI PRO R9700, as with Q8, with a peak of about 6.4 GiB of VRAM." + needs,
		},
	}
}

// trellisShared are the slots whose file is the same in every folder of
// the repo. Every set takes them from the root folder.
var trellisShared = []string{"birefnet", "ss_dec"}

// trellisComponents are a set's files, in slot order: those in folder of
// the repo ("" for the root), and the shared ones.
func trellisComponents(folder string, bytes map[string]int64) []Component {
	var out []Component
	for _, slot := range TrellisSlots {
		file := slot + ".gguf"
		if !slices.Contains(trellisShared, slot) {
			file = folder + file
		}
		out = append(out, Component{Slot: slot, Repo: TrellisRepo, Revision: TrellisRevision, File: file, Bytes: bytes[slot]})
	}
	return out
}
