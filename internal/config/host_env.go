package config

import "os"

// Environment variables that setup.sh sets for a container. They
// describe the container and the host, not a setting, so they are read
// when needed and not kept in Config.

// EnvContainerName names toolchest's own container. setup.sh's compose
// override sets it; without it the hostname is tried, which Docker and
// Podman set to the container's short ID.
const EnvContainerName = "LLAMA_TOOLCHEST_CONTAINER_NAME"

// ContainerName is the name of toolchest's own container from
// EnvContainerName; "" when it is not set.
func ContainerName() string {
	return os.Getenv(EnvContainerName)
}

// HostGPUGIDs are the host's render and video group IDs from
// HOST_RENDER_GID and HOST_VIDEO_GID (setup.sh's .env), as written
// there; "" for a variable that is not set.
func HostGPUGIDs() (render, video string) {
	return os.Getenv("HOST_RENDER_GID"), os.Getenv("HOST_VIDEO_GID")
}
