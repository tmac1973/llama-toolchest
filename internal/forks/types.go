// Package forks holds the curated llama.cpp forks: what each one is, how
// it is built and launched, and the model files it is made for. A fork
// runs as a fork instance, a llama-server of its own on one whole GPU,
// next to the router; it is never the router's build, because the router
// writes launch options by upstream build number, which a fork's history
// does not follow.
//
// The builder imports this package for the fork projects, so it must not
// import the builder, nor internal/generation (which does).
package forks

import (
	"path/filepath"
	"strconv"
	"strings"
)

// Fork is one curated fork.
type Fork struct {
	// ID is a lowercase slug ("avalon"). It is also the builder project
	// ID and the build ID prefix ("avalon-").
	ID   string
	Name string
	// Repo is built from its default branch: the forks move too fast
	// to pin a commit.
	Repo string
	// Backends lists the build profile backends the fork supports.
	Backends []string
	// ReleaseTags makes "latest" build the fork's newest vX.Y.Z release
	// tag instead of its default branch, and lists those tags in the ref
	// picker. llamAmpere cuts releases on release branches that its
	// default branch does not have.
	ReleaseTags bool
	// MaxGPUs is how many GPUs one instance can use; 0 means 1. The fork
	// itself decides how to use them: it sees only the instance's GPUs.
	MaxGPUs int
	// Sets are the model sets the fork is made for, in the order the UI
	// lists them. Every fork has at least one.
	Sets []SetSpec
	// AnyModel reports whether the fork also runs a chat model downloaded
	// for the router, and AnyModelArgs are its fixed options for one.
	// Only the model's files come from the router; none of its settings.
	AnyModel     bool
	AnyModelArgs []string
	// Decensor reports whether the fork can remove refusals at run time
	// (llamAmpere's --decensor, v0.9.1 and newer). An instance turns it
	// on with its own Decensor switch.
	Decensor bool
	// HRX reports whether the fork can run on AMD's experimental HRX
	// runtime (Avalon's libamdhip64.so.7). An instance turns it on with
	// its own HRX switch. The library is downloaded with the fork's
	// model sets, and again at start when it is missing.
	HRX     bool
	License string
	// Notes is one or two sentences on what the fork is for, shown as a
	// tooltip.
	Notes string
	Needs Needs
}

// SetSpec is one curated model set of a fork: the files of one Hugging
// Face repo, pinned to a commit, and how the fork launches them.
type SetSpec struct {
	// ID is a lowercase slug, unique within the fork ("iq3ks").
	ID string
	// Name is the set's display name.
	Name string
	// Repo is the Hugging Face repo of the files and Revision the repo
	// commit they are downloaded from: the sizes in Files are that
	// commit's, so a later upload cannot change the set. Move Revision
	// with Files, never alone. No two sets share a repo, because a set's
	// folder is named after its repo.
	Repo     string
	Revision string
	// Files is every file an instance needs from Repo.
	Files []ModelFile
	// SideFiles are files the set needs from other repositories. Each is
	// saved into this set's folder, beside Files, unless it is shared.
	SideFiles []SideFile
	// ModelFileArg is the model file passed as -m, DraftFileArg the draft
	// model passed as -md, MmprojFileArg the vision projector passed as
	// --mmproj and PLEFileArg the extra weights file passed as --ple
	// ("" for none); each is a path in Files or SideFiles.
	ModelFileArg  string
	DraftFileArg  string
	MmprojFileArg string
	PLEFileArg    string
	// Args are the set's fixed llama-server options, and Env its
	// NAME=value lines.
	Args []string
	Env  []string
	// SpecTypes is the set's --spec-type value, and PairSpecTypes the
	// value on two GPUs ("" for the same one). They are not in Args:
	// llama-server adds a second --spec-type to the first instead of
	// replacing it, so launch passes only one.
	SpecTypes     string
	PairSpecTypes string
	// DraftVocab reports that the draft head has no vocabulary of its
	// own. Launch adds --spec-draft-vocab from the fork build's copy of
	// Avalon's data/draft-vocab lists. The list is AVALON_DRAFT_VOCAB.
	DraftVocab bool
	// SamplingDefaults are added to a chat request that does not set
	// them, as the router's sampling defaults are.
	SamplingDefaults map[string]any
	// Notes is one sentence on the set, shown as a tooltip.
	Notes string
	// Presets are the fork's card presets for this set, from the largest
	// card to the smallest; empty when the fork has none.
	Presets []Preset
	// MinRAMGiB and MinDiskGiB are the host RAM and the models folder
	// space the set needs; 0 means no need.
	MinRAMGiB  int
	MinDiskGiB int
}

// Preset is a fork's card preset: one --preset value, made for GPUs with
// at least MinVRAMMiB of total memory.
type Preset struct {
	Name string
	// Label names the card size ("16 GB card").
	Label      string
	MinVRAMMiB int
	// Headless reports whether the fork has a "<Name>-headless" variant,
	// for a GPU with no display connected.
	Headless bool
}

// Preset returns the set's preset with the given name.
func (set SetSpec) Preset(name string) (Preset, bool) {
	for _, p := range set.Presets {
		if p.Name == name {
			return p, true
		}
	}
	return Preset{}, false
}

// Set returns the fork's set with the given ID.
func (f Fork) Set(id string) (SetSpec, bool) {
	for _, set := range f.Sets {
		if set.ID == id {
			return set, true
		}
	}
	return SetSpec{}, false
}

// GPULimit is how many GPUs one instance of f can use.
func (f Fork) GPULimit() int {
	return max(1, f.MaxGPUs)
}

// Model is what an instance launches: absolute paths of its files, and
// the options and environment lines that go with them.
type Model struct {
	Path       string
	DraftPath  string
	MmprojPath string
	PLEPath    string
	// DecensorDir is where the fork keeps its --decensor maps, for an
	// instance with Decensor on; "" leaves it to the fork.
	DecensorDir string
	// HRXLib is the HRX library to preload, for an instance with HRX
	// on; "" leaves the ROCm runtime in place.
	HRXLib string
	Args   []string
	Env    []string
	// SpecTypes and PairSpecTypes are the set's.
	SpecTypes     string
	PairSpecTypes string
}

// SetModel is the launch input of a curated set downloaded to dir. A
// shared side file is in its own folder in modelsDir, the fork models
// folder.
func SetModel(set SetSpec, dir, modelsDir string) Model {
	join := func(p string) string {
		if p == "" {
			return ""
		}
		return filepath.Join(set.FileDir(p, dir, modelsDir), filepath.FromSlash(p))
	}
	return Model{
		Path:          join(set.ModelFileArg),
		DraftPath:     join(set.DraftFileArg),
		MmprojPath:    join(set.MmprojFileArg),
		PLEPath:       join(set.PLEFileArg),
		Args:          set.Args,
		Env:           set.Env,
		SpecTypes:     set.SpecTypes,
		PairSpecTypes: set.PairSpecTypes,
	}
}

// FileDir returns the folder that holds the set's file at path: the
// set's folder dir, or for a shared side file its shared folder in
// modelsDir.
func (set SetSpec) FileDir(path, dir, modelsDir string) string {
	for _, side := range set.SideFiles {
		if side.Path == path && side.Shared {
			return SharedDir(modelsDir, side.Repo)
		}
	}
	return dir
}

// SharedDir is the folder of the shared side files from repo: a folder
// of the fork models folder modelsDir, named after the repo as a set's
// folder is. No set uses that repo for its own files.
func SharedDir(modelsDir, repo string) string {
	return filepath.Join(modelsDir, strings.ReplaceAll(repo, "/", "--"))
}

// Needs is what the host should have for the fork to run well. Falling
// short gives a warning, not a refusal. The RAM and disk needs are the
// set's (SetSpec).
type Needs struct {
	AVX2 bool
	// ROCmArchs are the AMD GPU architectures the fork is tuned for; CUDA
	// reports whether NVIDIA GPUs are supported.
	ROCmArchs []string
	CUDA      bool
	// CUDAArchs are the NVIDIA architectures (sm_XY) the fork is tuned
	// for; empty means any.
	CUDAArchs []string
}

// ModelFile is one file of a set. Path may name a subfolder
// ("MTP/draft.gguf").
type ModelFile struct {
	Path  string
	Bytes int64
}

// SideFile is one file of a set that is published in another repository.
// It is saved into the set's folder. Path is the name it is saved as,
// and Repo and Revision are that file's own pin.
//
// A Shared file is saved once, in a folder of its own (SharedDir), and
// every set that lists it uses that copy: one large file for many sets
// is downloaded and stored once. It stays on disk while any stored set
// lists it.
type SideFile struct {
	Path     string
	Bytes    int64
	Repo     string
	Revision string
	Shared   bool
}

// SameFile reports whether two side files are the same file on disk.
func (side SideFile) SameFile(other SideFile) bool {
	return side.Shared && other.Shared && side.Repo == other.Repo && side.Path == other.Path
}

// ModelSet is a downloaded curated set, one per fork and set.
type ModelSet struct {
	ForkID string `json:"fork_id"`
	SetID  string `json:"set_id"`
	// Dir holds the set's files, laid out as in the set's Files.
	Dir      string `json:"dir"`
	Complete bool   `json:"complete"`
}

// Instance is one fork instance: a fork's llama-server on one whole GPU,
// or on more when the fork allows it.
type Instance struct {
	// ID is the instance's name and the model name clients send.
	ID     string `json:"id"`
	ForkID string `json:"fork_id"`
	// SetID is the curated set the instance runs, or ModelID the router
	// model (its registry ID); exactly one of the two is set.
	SetID   string `json:"set_id,omitempty"`
	ModelID string `json:"model_id,omitempty"`
	// Preset is the set's card preset the instance runs with ("" for
	// none), and Headless picks its variant for a GPU with no display.
	Preset   string `json:"preset,omitempty"`
	Headless bool   `json:"headless,omitempty"`
	// BuildID is the fork build to run; "" means the newest successful
	// build of the fork.
	BuildID string `json:"build_id,omitempty"`
	// GPU is the instance's first GPU, and ExtraGPUs the others, up to
	// the fork's GPULimit. The instance holds each one whole.
	GPU       int      `json:"gpu"`
	ExtraGPUs []int    `json:"extra_gpus,omitempty"`
	Port      int      `json:"port"`
	ExtraArgs []string `json:"extra_args,omitempty"`
	// ExtraEnv is NAME=value lines for this instance only.
	ExtraEnv  []string `json:"extra_env,omitempty"`
	AutoStart bool     `json:"auto_start,omitempty"`
	// Decensor removes refusals at run time, for a fork with Decensor.
	Decensor bool `json:"decensor,omitempty"`
	// HRX preloads AMD's HRX runtime, for a fork with HRX. It applies
	// on the next start.
	HRX bool `json:"hrx,omitempty"`
	// IdleStopMin stops the instance after this many minutes with no
	// requests; 0 never does. A request wakes an instance stopped so.
	IdleStopMin int `json:"idle_stop_min,omitempty"`
	// Locked keeps the instance from idle stop, and reserves its GPUs
	// even while it is stopped. Only the lock and unlock actions change
	// it.
	Locked bool `json:"locked,omitempty"`
}

// GPUs returns every GPU of the instance, the first one first.
func (inst Instance) GPUs() []int {
	return append([]int{inst.GPU}, inst.ExtraGPUs...)
}

// BaseURL is the address the toolchest reaches the instance at, on
// loopback whatever host it listens on.
func (inst Instance) BaseURL() string {
	return "http://127.0.0.1:" + strconv.Itoa(inst.Port)
}
