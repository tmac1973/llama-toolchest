// Package strata keeps Strata instances (#1046): Strata inference servers
// that toolchest runs in their own containers, without internet. This file
// and store.go hold the data; settings.go checks the user's extra settings;
// image.go chooses the image for a GPU; links.go, scan.go and library.go ask
// Strata what the model files are. Toolchest has no copy of Strata's rules
// about files, apart from the names in tokenizerFiles.
package strata

import (
	"path/filepath"
	"slices"

	"github.com/tmac1973/llama-toolchest/internal/managed"
	"github.com/tmac1973/llama-toolchest/internal/models"
)

// Instance is one Strata server: a container that serves one model.
type Instance struct {
	// ID names the instance in the UI, its container and its folder.
	ID string `json:"id"`
	// GPUs are toolchest GPU indexes. Of several, the last one is the Main
	// card (OrderGPUs).
	GPUs []int `json:"gpus"`
	// Port is a host install's port, from the generation port range; 0
	// on a container install.
	Port int `json:"port,omitempty"`
	// Image is the pinned image, such as Image(TestedVersion, FlavorCUDA).
	Image string `json:"image"`
	// PrevImage is the image before the last change, for Roll back; ""
	// when there is none.
	PrevImage string `json:"prev_image,omitempty"`
	AutoStart bool   `json:"auto_start,omitempty"`
	// IdleStopMin stops the instance after this many minutes with no
	// requests; 0 never does. A request wakes an instance stopped so.
	IdleStopMin int `json:"idle_stop_min,omitempty"`
	// Locked keeps the instance from idle stop, and reserves its GPU even
	// while it is stopped.
	Locked bool `json:"locked,omitempty"`
	// APIKey is the key Strata requires, made when the instance is added
	// and never shown.
	APIKey string `json:"api_key"`
	Model  Model  `json:"model"`
	// SetupArgs are more options for Strata's setup, as one line
	// (SplitSetupArgs).
	SetupArgs string `json:"setup_args,omitempty"`
	// Env are more variables for Strata, "STRATA_NAME=value" each.
	Env []string `json:"env,omitempty"`
}

// Model is the model of an instance, and how Strata runs it.
type Model struct {
	// Name is the model name clients send.
	Name string `json:"name"`
	// Files are the model's files: first the model or its first shard,
	// then the other shards and the companion files.
	Files []File `json:"files"`
	// Prepared is the name of the folder with the files that Strata made
	// from Files; "" before the first prepare.
	Prepared string `json:"prepared,omitempty"`
	// Family and Build are Strata's names for the model, such as
	// "qwen4-35b-a3b" and "UD-Q4_K_XL". Custom is a build that Strata does
	// not publish; Build is then the published one that it is closest to.
	Family string `json:"family"`
	Build  string `json:"build"`
	Custom bool   `json:"custom,omitempty"`
	// Context is the context in tokens; 0 lets Strata choose.
	Context int `json:"context,omitempty"`
	// Parallel is how many requests it answers at once, up to MaxParallel;
	// 0 is 1. On several GPUs it is always 1.
	Parallel int `json:"parallel,omitempty"`
	// Vision is where the model reads images: one of the Vision constants.
	Vision string `json:"vision"`
	// KV is the KV cache format, such as "int8"; "" is Strata's default.
	KV string `json:"kv,omitempty"`
	// NoDraft turns off the draft model, which Strata else uses when there
	// is one.
	NoDraft bool `json:"no_draft,omitempty"`
}

// MaxParallel is the most requests a model answers at once.
const MaxParallel = 16

// The values of Model.Vision.
const (
	VisionGPU = "gpu"
	VisionCPU = "cpu"
	VisionOff = "no"
)

// File is one file of a model.
type File struct {
	// Path is relative to the models folder, with "/" between folders.
	Path string `json:"path"`
	// Size is what the file had when Strata looked at it, in bytes.
	Size int64 `json:"size"`
	// Role is one of the Role constants.
	Role string `json:"role"`
	// Name is what Strata's setup calls the file, "" when that is known from
	// its own name (setupName). Community builds have files with other names.
	Name string `json:"name,omitempty"`
}

// The values of File.Role.
const (
	RoleModel = "model"
	RoleDraft = "draft"
	// RoleImage is the file that reads images.
	RoleImage = "image"
	// RoleTable is a table of per-layer embeddings.
	RoleTable = "table"
	// RoleTokenizer is a file that Strata looks for in the folder
	// "tokenizer" beside the model.
	RoleTokenizer = "tokenizer"
)

var roles = []string{RoleModel, RoleDraft, RoleImage, RoleTable, RoleTokenizer}

// Folders are the instances' folders, <data>/strata/<id>.
const Folders = managed.Folders("strata")

// ModelsDir is the folder of Strata's downloads and prepared files under
// modelsDir.
func ModelsDir(modelsDir string) string {
	return filepath.Join(modelsDir, models.StrataModelsDirName)
}

// PreparedDirName is the folder in ModelsDir with the files that Strata made
// from models.
const PreparedDirName = "prepared"

func (inst Instance) clone() Instance {
	inst.GPUs = slices.Clone(inst.GPUs)
	inst.Env = slices.Clone(inst.Env)
	inst.Model.Files = slices.Clone(inst.Model.Files)
	return inst
}
