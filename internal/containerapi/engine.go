package containerapi

import (
	"context"
	"net/http"
	"slices"
	"strings"
)

// Version is what the engine says about itself.
type Version struct {
	// Engine is "docker" or "podman".
	Engine string
	// Version is the engine's own version ("6.2.0", "27.3.1").
	Version string
	// APIVersion is the Docker API version it serves ("1.44").
	APIVersion string
	// SupportsSubpath reports whether volume mounts can name a folder
	// inside the volume: Docker 26 or newer, Podman 5 or newer.
	SupportsSubpath bool
	// SupportsCDI reports whether a container can get a GPU by its CDI
	// name (CreateSpec.CDIDevices): Docker 25 or newer, Podman 5.4 or
	// newer. An older Podman ignores the request without an error, and
	// the container runs without a GPU.
	SupportsCDI bool
	// SupportsIsolatedGateway reports whether an internal network can be
	// made without an address of the host on it: Docker 28 or newer.
	SupportsIsolatedGateway bool
}

// Version reads GET /version.
func (c *Client) Version(ctx context.Context) (Version, error) {
	var raw rawVersion
	if err := c.doJSON(ctx, http.MethodGet, "/version", nil, nil, &raw); err != nil {
		return Version{}, err
	}
	return raw.parse(), nil
}

// rawVersion is GET /version's answer.
type rawVersion struct {
	Version    string `json:"Version"`
	APIVersion string `json:"ApiVersion"`
	Components []struct {
		Name    string `json:"Name"`
		Version string `json:"Version"`
	} `json:"Components"`
}

// parse builds a Version. Podman names its component "Podman Engine";
// Docker's is "Engine".
func (raw rawVersion) parse() Version {
	v := Version{Engine: "docker", Version: raw.Version, APIVersion: raw.APIVersion}
	for _, comp := range raw.Components {
		if strings.Contains(strings.ToLower(comp.Name), "podman") {
			v.Engine = "podman"
			if comp.Version != "" {
				v.Version = comp.Version
			}
			break
		}
	}
	switch v.Engine {
	case "podman":
		v.SupportsSubpath = versionAtLeast(v.Version, "5.0")
		v.SupportsCDI = versionAtLeast(v.Version, "5.4")
	default:
		v.SupportsSubpath = versionAtLeast(v.Version, "26.0")
		v.SupportsCDI = versionAtLeast(v.Version, "25.0")
		v.SupportsIsolatedGateway = versionAtLeast(v.Version, "28.0")
	}
	return v
}

// EngineInfo is the part of GET /info toolchest reads.
type EngineInfo struct {
	// Rootless reports an engine that runs as a normal user: rootless
	// Podman or rootless Docker. Both list "name=rootless" in their
	// security options.
	Rootless bool
}

// Info reads GET /info.
func (c *Client) Info(ctx context.Context) (EngineInfo, error) {
	var raw struct {
		SecurityOptions []string `json:"SecurityOptions"`
	}
	if err := c.doJSON(ctx, http.MethodGet, "/info", nil, nil, &raw); err != nil {
		return EngineInfo{}, err
	}
	return EngineInfo{Rootless: slices.Contains(raw.SecurityOptions, "name=rootless")}, nil
}
