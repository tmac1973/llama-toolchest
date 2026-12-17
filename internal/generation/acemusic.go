package generation

import (
	"errors"
	"path"
	"path/filepath"
	"slices"
	"strings"
)

// ACE Music v1 Flash (KindAceMusic) runs as its own service, `acemusic
// serve`, from a container image: a Rust service that drives a vLLM
// language model and PyTorch audio models. Its set is the part of the
// Hugging Face repo the service loads, one component per file, with the
// file's path in the repo as the slot. The service is given the folder
// that holds them.
const (
	// AceMusicRepo holds the model.
	AceMusicRepo = "ACE-Music/ACE-Music-V1-Flash"
	// AceMusicRevision is the commit the app downloads, the one the image
	// was tested with.
	AceMusicRevision = "24af681c6be59f85cca8213a898de2e0b854ea04"
	// AceMusicImage is the image new instances run. Built from
	// containers/acemusic and published to GHCR by the acemusic-image
	// workflow.
	AceMusicImage = "ghcr.io/tmac1973/acemusic-rocm:v0.1.2"
	// AceMusicAttributionURL is where the "ACE Music" link that the
	// weights license asks for points.
	AceMusicAttributionURL = "https://acemusic.ai"
	// AceMusicLicenseURL is the weights license.
	AceMusicLicenseURL = "https://huggingface.co/ACE-Music/ACE-Music-V1-Flash/blob/main/LICENSE"
	// AceMusicReservationMiB is an instance's reservation until Measure:
	// a 9.6 GiB peak on an RX 9070 XT, rounded up.
	AceMusicReservationMiB = 10240
)

// aceMusicFiles are the files of the repo the service loads (lm/, dit/,
// decoder/ and config.json), at AceMusicRevision, with their sizes.
var aceMusicFiles = []struct {
	path  string
	bytes int64
}{
	{"config.json", 1304},
	{"decoder/config.json", 144},
	{"decoder/weights.safetensors", 724341928},
	{"dit/config.json", 2580},
	{"dit/tokenizer/merges.txt", 3353259},
	{"dit/tokenizer/tokenizer.json", 12807982},
	{"dit/tokenizer/tokenizer_config.json", 16709},
	{"dit/tokenizer/vocab.json", 6722759},
	{"dit/weights.safetensors", 5875962576},
	{"lm/chat_template.jinja", 7755},
	{"lm/config.json", 2671},
	{"lm/loop/config.json", 105},
	{"lm/loop/weights.safetensors", 8397032},
	{"lm/model.safetensors", 3896914424},
	{"lm/preprocessor_config.json", 390},
	{"lm/processor_config.json", 1192},
	{"lm/tokenizer.json", 26084173},
	{"lm/tokenizer_config.json", 1167},
}

// AceMusicSlots are an ACE Music set's slots: the repo paths of its files.
func AceMusicSlots() []string {
	out := make([]string, len(aceMusicFiles))
	for i, f := range aceMusicFiles {
		out[i] = f.path
	}
	return out
}

func aceMusicComponents() []Component {
	out := make([]Component, len(aceMusicFiles))
	for i, f := range aceMusicFiles {
		out[i] = Component{Slot: f.path, Repo: AceMusicRepo, File: f.path, Revision: AceMusicRevision, Bytes: f.bytes}
	}
	return out
}

// AceMusicModelDir is the folder an ACE Music set's files are in, which
// the service is given as its model folder: each file's path with its
// repo path cut off the end. "" when the set has no file on disk, or
// when its files are not all in one folder.
func AceMusicModelDir(set ModelSet) string {
	dir := ""
	for _, c := range set.Components {
		if c.Path == "" {
			return ""
		}
		rel := filepath.FromSlash(c.Slot)
		base, ok := strings.CutSuffix(c.Path, string(filepath.Separator)+rel)
		if !ok || (dir != "" && base != dir) {
			return ""
		}
		dir = base
	}
	return dir
}

// AceMusicFileIsModel reports whether an ACE Music slot is a weights file,
// the only kind CheckFileFormat can check; the others are configs,
// tokenizers and a template, which the pinned sizes vouch for.
func AceMusicFileIsModel(slot string) bool {
	return path.Ext(slot) == ".safetensors"
}

// IsAceMusicSlot reports whether slot is one of an ACE Music set's files.
func IsAceMusicSlot(slot string) bool {
	return slices.ContainsFunc(aceMusicFiles, func(f struct {
		path  string
		bytes int64
	}) bool {
		return f.path == slot
	})
}

// UsesBuild reports whether a kind's instances run a build of a backend
// project. ACE Music runs from an image instead.
func (k BackendKind) UsesBuild() bool {
	return k != KindAceMusic
}

// ErrAceMusicNotYet is the start error of an ACE Music instance until the
// app can run its container.
var ErrAceMusicNotYet = errors.New("ACE Music instances are not supported yet: this version can download the set and save instances, but cannot start them")

// CheckSetFile is CheckFileFormat for a file of a set of the given kind.
// An ACE Music set's configs, tokenizers and template are not model
// files; only its weights are checked.
func CheckSetFile(kind BackendKind, slot, path string) error {
	if kind == KindAceMusic && !AceMusicFileIsModel(slot) {
		return nil
	}
	return CheckFileFormat(slot, path)
}
