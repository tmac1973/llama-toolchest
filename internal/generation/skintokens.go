package generation

import "errors"

// skin-tokens.cpp (github.com/localai-org/skin-tokens.cpp) gives a 3D model
// a skeleton and skin weights with the SkinTokens model. It has no server:
// its program, skintokens-cli, rigs one model and ends. It gets a folder of
// model files with fixed names. There is one set, with the three files it
// needs, one per slot, and there are no custom ones.

// The GGUF files of the port's authors, pinned to the revision of the hand
// test (2027-01-01).
const (
	SkinTokensRepo     = "LocalAI-io/SkinTokens-GGUF"
	SkinTokensRevision = "2c55d38ffe01871c6956103926cc4a40bd7acc8a"
)

// SkinTokensSlots are the files of a skintokens set, all required. A slot
// is the file name skintokens-cli looks for in its models folder, without
// ".gguf". The program checks that the three belong together when it loads
// them, so they must come from one revision.
var SkinTokensSlots = []string{"mesh-encoder", "skin-vae", "tokenrig"}

// PerJob reports whether the backend is a program that runs once per job,
// not a server. An instance of such a kind has no port and is never started
// by itself.
func (k BackendKind) PerJob() bool {
	return k == KindSkinTokens
}

// ErrRigCannotRun is why a rigging instance does not start or measure.
// Callers ask for it before they stop anything to make room.
var ErrRigCannotRun = errors.New("rigging instances cannot run yet in this version")

// skinTokensEntries is the skintokens catalog set. The repo calls F16 its
// normal distribution; its F32 files are for number checks.
func skinTokensEntries() []CatalogEntry {
	file := func(slot string, bytes int64) Component {
		return Component{Slot: slot, Repo: SkinTokensRepo, Revision: SkinTokensRevision, File: "F16/" + slot + ".gguf", Bytes: bytes}
	}
	return []CatalogEntry{{
		ID:   "skintokens-f16",
		Name: "SkinTokens F16",
		Kind: KindSkinTokens,
		Components: []Component{
			file("mesh-encoder", 57813184),
			file("skin-vae", 244014784),
			file("tokenrig", 948562656),
		},
		License:    "MIT",
		LicenseURL: "https://huggingface.co/" + SkinTokensRepo,
		Notes: "Adds a skeleton and skin weights to a 3D model, so that it can be animated. It takes a GLB file, or a model that TRELLIS.2 made. " +
			"A character took 15 to 33 seconds on a Radeon AI PRO R9700, with a peak of 3.9 to 4.3 GiB of VRAM. A skeleton with many joints takes longer. " +
			"Needs a skin-tokens.cpp build.",
	}}
}
