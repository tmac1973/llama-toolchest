// Package basalt keeps Basalt instances (#1010): Basalt inference servers
// that toolchest runs in their own containers, each on one NVIDIA
// Blackwell GPU. This file and store.go hold the data; config.go turns an
// instance into Basalt's configuration file; files.go finds the model
// files; curated.go lists the packs that were tested.
package basalt

import (
	"crypto/rand"
	"encoding/base64"
	"slices"
)

// DefaultImage is the image of a new instance, built and published by
// .github/workflows/basalt-image.yml.
const DefaultImage = "ghcr.io/tmac1973/basalt:0.11.0"

// Instance is one Basalt server: a container on one GPU that serves its
// model entries, one at a time.
type Instance struct {
	// ID names the instance in the UI, its container and its folder.
	ID string `json:"id"`
	// GPU is a toolchest GPU index.
	GPU int `json:"gpu"`
	// Port is a host install's port, from the generation port range; 0
	// on a container install.
	Port int `json:"port,omitempty"`
	// Image is the pinned image, such as DefaultImage.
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
	// APIKey is the key Basalt requires, made when the instance is added
	// and never shown. Basalt reads it from a file in the instance folder.
	APIKey string `json:"api_key"`
	// ExtraJSON is a JSON object with the config's "server" and "engine"
	// settings, apart from those toolchest sets (reservedServer,
	// reservedEngine).
	ExtraJSON string `json:"extra_json,omitempty"`
	// Models are the model entries the instance serves.
	Models []ModelEntry `json:"models"`
}

// ModelEntry is one model of an instance.
type ModelEntry struct {
	// Name is the model name clients send.
	Name string `json:"name"`
	// File is a .basalt file, relative to <models>/basalt/.
	File string `json:"file"`
	// MaxContext is the context in tokens; 0 is Basalt's default.
	MaxContext int `json:"max_context,omitempty"`
	// KV is the KV cache format, such as "int8"; "" is Basalt's default.
	// Each model has its own list, which Basalt checks when it loads the
	// model.
	KV string `json:"kv,omitempty"`
	// Vision is where the model reads images: one of the Vision
	// constants, or "" for Basalt's default (off).
	Vision string `json:"vision,omitempty"`
	// ExtraJSON is a JSON object merged into the model's entry. It may
	// not set what the fields above set (reservedEntry).
	ExtraJSON string `json:"extra_json,omitempty"`
	// Curated is the ID of the curated pack it came from, "" when it is
	// not one.
	Curated string `json:"curated,omitempty"`
}

// The values of ModelEntry.Vision.
const (
	VisionOff = "off"
	// VisionDynamic reads images on the GPU, which is cleared for it.
	VisionDynamic = "dynamic"
	VisionCPU     = "cpu"
)

func (inst Instance) clone() Instance {
	inst.Models = slices.Clone(inst.Models)
	return inst
}

// newAPIKey returns 32 random bytes as base64url.
func newAPIKey() string {
	b := make([]byte, 32)
	rand.Read(b)
	return base64.RawURLEncoding.EncodeToString(b)
}
