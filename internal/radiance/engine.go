package radiance

import (
	"context"
	"net/netip"
	"time"

	"github.com/tmac1973/llama-toolchest/internal/containerapi"
)

// Engine is the part of the container engine API the manager uses.
// *containerapi.Client and *containerapi.Cached implement it; tests use a
// fake.
type Engine interface {
	Version(ctx context.Context) (containerapi.Version, error)
	Info(ctx context.Context) (containerapi.EngineInfo, error)
	Self(ctx context.Context) (containerapi.SelfInfo, bool, error)

	ImageExists(ctx context.Context, ref string) (bool, error)
	ListImages(ctx context.Context, repo string) ([]containerapi.LocalImage, error)
	InspectImage(ctx context.Context, ref string) (containerapi.ImageInspect, error)
	PullImage(ctx context.Context, ref string, progress func(containerapi.PullProgress)) error
	RemoveImage(ctx context.Context, ref string) error

	Create(ctx context.Context, spec containerapi.CreateSpec) (string, error)
	Start(ctx context.Context, id string) error
	Stop(ctx context.Context, id string, timeout time.Duration) error
	Wait(ctx context.Context, id string) (int, error)
	Remove(ctx context.Context, id string, force bool) error
	Inspect(ctx context.Context, id string) (containerapi.ContainerInfo, error)
	List(ctx context.Context, labelKey string) ([]containerapi.ContainerSummary, error)
	Logs(ctx context.Context, id string, follow bool, since time.Time) (<-chan string, error)

	EnsureNetwork(ctx context.Context, name string) error
	EnsureInternalNetwork(ctx context.Context, name string, hostAccess bool) ([]netip.Prefix, error)
	ConnectNetwork(ctx context.Context, network, container string) error
}

var (
	_ Engine = (*containerapi.Client)(nil)
	_ Engine = (*containerapi.Cached)(nil)
)
