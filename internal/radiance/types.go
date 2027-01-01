// Package radiance keeps Radiance instances (#746): Radiance inference
// servers that toolchest runs in their own containers on whole AMD GPUs.
// This file and store.go hold the data; config.go turns an instance into
// Radiance's configuration file.
package radiance

import (
	"slices"

	"github.com/tmac1973/llama-toolchest/internal/containerapi"
)

// Instance is one Radiance server: a container on whole GPUs that serves
// its model entries.
type Instance struct {
	// ID names the instance in the UI and its container,
	// "llama-toolchest-radiance-<id>".
	ID string `json:"id"`
	// GPUs are toolchest GPU indices, whole GPUs.
	GPUs []int `json:"gpus"`
	// Port is a host install's port, from the generation port range; 0
	// on a container install, where Radiance listens on 8000 in its own
	// container.
	Port int `json:"port,omitempty"`
	// Image is the pinned image, "stilldeadcode/radiance:2.4.1", or a
	// local one such as "radiance:2.4.1".
	Image string `json:"image"`
	// ImageDigest is the build of Image that the instance runs,
	// "sha256:...", set by an update to a new build of the same tag; "" for
	// the one that the tag has on this machine.
	ImageDigest string `json:"image_digest,omitempty"`
	// Plugins is the plugin set that the instance uses, a folder in
	// <models>/rad-plugins/; "" for none.
	Plugins string `json:"plugins,omitempty"`
	// PrevImage, PrevImageDigest and PrevPlugins are the image, its build
	// and the plugin set before the last change of one of them, for Roll
	// back. PrevImage is "" when there was no change.
	PrevImage       string `json:"prev_image,omitempty"`
	PrevImageDigest string `json:"prev_image_digest,omitempty"`
	PrevPlugins     string `json:"prev_plugins,omitempty"`
	// AllowIOURing turns SELinux labels off for the container, so
	// Radiance can use io_uring.
	AllowIOURing bool `json:"allow_io_uring,omitempty"`
	AutoStart    bool `json:"auto_start,omitempty"`
	// IdleStopMin stops the instance after this many minutes with no
	// requests; 0 never does. A request wakes an instance stopped so.
	IdleStopMin int `json:"idle_stop_min,omitempty"`
	// Locked keeps the instance from idle stop, and reserves its GPUs
	// even while it is stopped. Only the lock and unlock actions change
	// it.
	Locked bool `json:"locked,omitempty"`
	// APIKey is the key Radiance requires, made when the instance is
	// added; it reaches the container through its environment and is
	// never shown.
	APIKey string `json:"api_key"`
	// ExtraYAML is top-level YAML merged into the configuration
	// (memory, scheduler, ...). It may not set cards, and of server only
	// kernels.
	ExtraYAML string `json:"extra_yaml,omitempty"`
	// Env holds extra environment variables for the container, each
	// "KEY=value", such as "RADIANCE_DS41_CHAIN=1" from a model card.
	// It may not set the variables toolchest sets (reservedEnv).
	Env []string `json:"env,omitempty"`
	// Models are the model entries the instance serves.
	Models []ModelEntry `json:"models"`
}

// ModelEntry is one model of an instance.
type ModelEntry struct {
	// Name is the model name clients send.
	Name string `json:"name"`
	// File is a path relative to <models>/rad/: a .rad file or a
	// checkpoint folder, such as
	// "StillDeadcode--inkling-2-mini-iq4r-v4/inkling-2-mini-iq4r-v4.rad"
	// (the folder is "<Owner>--<repo>", as downloads name it).
	File string `json:"file"`
	// TP is how many of the instance's GPUs the model is split over.
	TP int `json:"tp"`
	// MaxModelLen is the context in tokens; 0 is Radiance's default.
	MaxModelLen int `json:"max_model_len,omitempty"`
	// ExtraYAML is YAML merged into the model's entry.
	ExtraYAML string `json:"extra_yaml,omitempty"`
	// LegacyStarter is read from a store file of version 1, for
	// upgradeInstances, which empties it.
	LegacyStarter string `json:"starter,omitempty"`
}

// ImageRef is the name that the container engine gets the image by: Image,
// or with an ImageDigest, exactly that build. Texts for the user have Image.
func (inst Instance) ImageRef() string {
	if inst.ImageDigest == "" {
		return inst.Image
	}
	// With its registry, because Podman finds a build that has no tag only
	// by its full name.
	name, _ := containerapi.SplitRef(containerapi.QualifyRef(inst.Image))
	return name + "@" + inst.ImageDigest
}

// ContainerName is the name of an instance's container.
func ContainerName(id string) string { return "llama-toolchest-radiance-" + id }

// clone returns a deep copy, so callers never share slices with the
// store.
func (inst Instance) clone() Instance {
	inst.GPUs = slices.Clone(inst.GPUs)
	inst.Models = slices.Clone(inst.Models)
	inst.Env = slices.Clone(inst.Env)
	return inst
}
