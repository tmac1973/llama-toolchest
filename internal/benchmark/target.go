package benchmark

import (
	"strings"

	"github.com/tmac1973/llama-toolchest/internal/enginekey"
)

// TargetKind names the engine a job's model runs on.
type TargetKind string

const (
	// TargetRouter is a registry model served by the llama.cpp router.
	TargetRouter TargetKind = "router"
	// TargetFork is a fork instance (Avalon, llamAmpere).
	TargetFork TargetKind = "fork"
	// TargetRadiance is one model of a Radiance instance.
	TargetRadiance TargetKind = "radiance"
)

// Prefixes of instance targets in a job's model IDs: the same keys the
// rest of the app uses for these instances.
const (
	forkTargetPrefix     = enginekey.Fork
	radianceTargetPrefix = enginekey.Radiance
)

// Target is what one model ID of a job names.
type Target struct {
	Kind TargetKind
	// Instance is the fork or Radiance instance ID; "" for the router.
	Instance string
	// Model is the registry ID for the router, the model name a Radiance
	// instance serves, and "" for a fork (the instance is the model).
	Model string
}

// ParseTarget reads a job model ID. An ID without an instance prefix is
// a registry model, so every job saved before instance targets existed
// keeps its meaning. A prefixed ID with a part missing is read as a
// registry ID too, and then fails as an unknown model, which says what
// is wrong.
func ParseTarget(modelID string) Target {
	if inst, ok := strings.CutPrefix(modelID, forkTargetPrefix); ok && inst != "" && !strings.Contains(inst, "/") {
		return Target{Kind: TargetFork, Instance: inst}
	}
	if rest, ok := strings.CutPrefix(modelID, radianceTargetPrefix); ok {
		// Instance IDs cannot hold "/"; model names may.
		inst, model, found := strings.Cut(rest, "/")
		if found && inst != "" && model != "" {
			return Target{Kind: TargetRadiance, Instance: inst, Model: model}
		}
	}
	return Target{Kind: TargetRouter, Model: modelID}
}

// ForkTargetID is the job model ID of a fork instance.
func ForkTargetID(instance string) string { return forkTargetPrefix + instance }

// RadianceTargetID is the job model ID of a Radiance instance's model.
func RadianceTargetID(instance, model string) string {
	return radianceTargetPrefix + instance + "/" + model
}

// IsInstance reports whether the target is a fork or Radiance model,
// which a job measures through the /v1 API rather than the router.
func (t Target) IsInstance() bool { return t.Kind == TargetFork || t.Kind == TargetRadiance }

// ID is the job model ID that names t.
func (t Target) ID() string {
	switch t.Kind {
	case TargetFork:
		return ForkTargetID(t.Instance)
	case TargetRadiance:
		return RadianceTargetID(t.Instance, t.Model)
	}
	return t.Model
}

// IsInstanceID reports whether a job model ID names a fork or Radiance
// model.
func IsInstanceID(modelID string) bool { return ParseTarget(modelID).IsInstance() }
