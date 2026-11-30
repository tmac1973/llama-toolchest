package containerapi

import (
	"context"
	"os"
)

// EnvContainerName names toolchest's own container. setup.sh's compose
// override sets it; without it the hostname is tried, which Docker and
// Podman set to the container's short ID.
const EnvContainerName = "LLAMA_TOOLCHEST_CONTAINER_NAME"

// containerMarkers are files Docker (/.dockerenv) and Podman
// (/run/.containerenv) put in every container. Tests replace them.
var containerMarkers = []string{"/.dockerenv", "/run/.containerenv"}

// InContainer reports whether this process runs inside a container.
func InContainer() bool {
	for _, p := range containerMarkers {
		if _, err := os.Stat(p); err == nil {
			return true
		}
	}
	return false
}

// SelfInfo is toolchest's own container.
type SelfInfo struct {
	ID, Name string
	// Mounts map the container's paths to their sources: a volume name
	// or a host path.
	Mounts      []Mount
	NetworkMode string
	Networks    []string
}

// Self finds toolchest's own container through the engine. ok is false,
// with no error, when toolchest does not run in a container.
func (c *Client) Self(ctx context.Context) (info SelfInfo, ok bool, err error) {
	if !InContainer() {
		return SelfInfo{}, false, nil
	}
	name := os.Getenv(EnvContainerName)
	if name == "" {
		if name, err = os.Hostname(); err != nil {
			return SelfInfo{}, false, err
		}
	}
	ci, err := c.Inspect(ctx, name)
	if err != nil {
		return SelfInfo{}, false, err
	}
	return SelfInfo{ID: ci.ID, Name: ci.Name, Mounts: ci.Mounts, NetworkMode: ci.NetworkMode, Networks: ci.Networks}, true, nil
}
