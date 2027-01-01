// Package radiancetest has an in-memory container engine for tests of
// Radiance instances.
package radiancetest

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"net/netip"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/tmac1973/llama-toolchest/internal/containerapi"
)

// JoinedAddress is the address that a container of ConnectNetwork gets. It is
// alone in the subnet of an isolated network, unless FakeEngine.Subnet is set.
const JoinedAddress = "127.0.0.2"

// FakeEngine is an in-memory container engine.
type FakeEngine struct {
	Mu          sync.Mutex
	VersionInfo containerapi.Version
	Rootless    bool
	SelfInfo    containerapi.SelfInfo
	// SelfOK false makes Self report no container (a host install).
	SelfOK bool
	// Subnet is that of an isolated network. A container on it that starts
	// gets the next address from 127.0.0.3 on.
	Subnet  netip.Prefix
	Images  map[string]bool
	PullErr error
	n       int
	// addresses counts the starts on an isolated network.
	addresses int
	Ctrs      map[string]*fakeCtr
	Calls     []string
	// joined are the addresses of the containers of ConnectNetwork, by
	// container and network.
	joined map[string]map[string]string
	// CheckExit and CheckLogs are a --check container's result.
	CheckExit int
	CheckLogs []string
	// PluginsExit and PluginsLogs are the result of a rad-info --plugins
	// container, and PluginsRuns are the specs of those that ran. Without
	// logs it is an image that does not list its plugins.
	PluginsExit int
	PluginsLogs []string
	PluginsRuns []containerapi.CreateSpec
	// CheckEnv is the environment of the last --check container.
	CheckEnv []string
	// ImageIDs maps image refs to inspect IDs; default is "sha256:" + ref.
	ImageIDs map[string]string
	// RepoDigests are the digests of an image, by its ref in Images. Without
	// an entry an image has one of its own; with an empty one it is a local
	// build. An image is also there by the names in it.
	RepoDigests map[string][]string
	// ImageLabels are the labels of each image, by ref.
	ImageLabels map[string]map[string]string
	// ImageSize is the size that ListImages gives each image.
	ImageSize int64
	// OnStart, when set, runs inside Start for custom throwaway containers
	// (such as radconvert probes or jobs) and may return exit code + logs.
	// One that is not handled prints the logs and goes on running.
	OnStart func(spec containerapi.CreateSpec) (handled bool, exitCode int, logs []string)
	// OnCall, when set, runs at the start of each call that Calls records,
	// with the call's context and its text there ("pull radiance:2"). It
	// may block to hold the call; an error fails the call. Set it while no
	// call runs.
	OnCall func(ctx context.Context, call string) error
}

type fakeCtr struct {
	id, name string
	spec     containerapi.CreateSpec
	running  bool
	started  time.Time
	exit     chan int
	logs     chan string
	history  []string
	// address is that on an isolated network.
	address string
}

// NewFakeEngine returns an engine whose own container (Podman 6.2) has
// one volume mounted at dataDir, and which has the image radiance:1.
func NewFakeEngine(dataDir string) *FakeEngine {
	return &FakeEngine{
		VersionInfo: containerapi.Version{Engine: "podman", Version: "6.2.0", APIVersion: "1.44", SupportsSubpath: true, SupportsCDI: true},
		SelfOK:      true,
		SelfInfo: containerapi.SelfInfo{ID: "self", Name: "llama-toolchest",
			Mounts: []containerapi.Mount{{Type: "volume", Source: "llama-toolchest-data", Target: dataDir,
				HostPath: "/host/volumes/llama-toolchest-data/_data"}}},
		Images: map[string]bool{"radiance:1": true},
		Ctrs:   map[string]*fakeCtr{},
	}
}

// call records a call and runs OnCall. Like the real client, it sends
// nothing when ctx has ended.
func (f *FakeEngine) call(ctx context.Context, s string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	f.Mu.Lock()
	f.Calls = append(f.Calls, s)
	f.Mu.Unlock()
	if f.OnCall != nil {
		return f.OnCall(ctx, s)
	}
	return nil
}

// Called counts the calls that start with prefix ("create ", "remove <name>").
func (f *FakeEngine) Called(prefix string) int {
	f.Mu.Lock()
	defer f.Mu.Unlock()
	n := 0
	for _, c := range f.Calls {
		if strings.HasPrefix(c, prefix) {
			n++
		}
	}
	return n
}

func (f *FakeEngine) find(ref string) *fakeCtr {
	if c, ok := f.Ctrs[ref]; ok {
		return c
	}
	for _, c := range f.Ctrs {
		if c.name == ref {
			return c
		}
	}
	return nil
}

func notFound() error {
	return &containerapi.APIError{Status: http.StatusNotFound, Message: "no such container"}
}

func (f *FakeEngine) Version(context.Context) (containerapi.Version, error) {
	return f.VersionInfo, nil
}
func (f *FakeEngine) Info(context.Context) (containerapi.EngineInfo, error) {
	return containerapi.EngineInfo{Rootless: f.Rootless}, nil
}
func (f *FakeEngine) Self(context.Context) (containerapi.SelfInfo, bool, error) {
	return f.SelfInfo, f.SelfOK, nil
}

func (f *FakeEngine) ImageExists(_ context.Context, ref string) (bool, error) {
	f.Mu.Lock()
	defer f.Mu.Unlock()
	return f.stored(ref) != "", nil
}

// stored is the name in Images of the image that ref names, "" for none.
func (f *FakeEngine) stored(ref string) string {
	if f.Images[ref] {
		return ref
	}
	for name, digests := range f.RepoDigests {
		if f.Images[name] && slices.Contains(digests, ref) {
			return name
		}
	}
	return ""
}

// ListImages gives an image for each of Images in the repository.
func (f *FakeEngine) ListImages(_ context.Context, repo string) ([]containerapi.LocalImage, error) {
	f.Mu.Lock()
	defer f.Mu.Unlock()
	var out []containerapi.LocalImage
	for ref, there := range f.Images {
		if tag, ok := strings.CutPrefix(ref, repo+":"); ok && there {
			out = append(out, containerapi.LocalImage{ID: f.imageID(ref), Tags: []string{tag}, Size: f.ImageSize})
		}
	}
	return out, nil
}

func (f *FakeEngine) imageID(ref string) string {
	if id := f.ImageIDs[ref]; id != "" {
		return id
	}
	return "sha256:" + strings.NewReplacer(":", "_", "/", "_").Replace(ref)
}

// RemoveImage records "rmi <ref>". Like the engines, it refuses an image that
// a container uses.
func (f *FakeEngine) RemoveImage(ctx context.Context, ref string) error {
	if err := f.call(ctx, "rmi "+ref); err != nil {
		return err
	}
	f.Mu.Lock()
	defer f.Mu.Unlock()
	for _, c := range f.Ctrs {
		if c.spec.Image == ref {
			return &containerapi.APIError{Status: http.StatusConflict, Message: "image is in use by the container " + c.name}
		}
	}
	delete(f.Images, ref)
	return nil
}

func (f *FakeEngine) InspectImage(_ context.Context, ref string) (containerapi.ImageInspect, error) {
	f.Mu.Lock()
	defer f.Mu.Unlock()
	if ref = f.stored(ref); ref == "" {
		return containerapi.ImageInspect{}, &containerapi.APIError{Status: http.StatusNotFound, Message: "no such image"}
	}
	id := f.imageID(ref)
	out := containerapi.ImageInspect{ID: id, RepoDigests: []string{ref + "@" + id}}
	if digests, ok := f.RepoDigests[ref]; ok {
		out.RepoDigests = digests
	}
	out.Config.Labels = f.ImageLabels[ref]
	return out, nil
}

func (f *FakeEngine) PullImage(ctx context.Context, ref string, progress func(containerapi.PullProgress)) error {
	if err := f.call(ctx, "pull "+ref); err != nil {
		return err
	}
	f.Mu.Lock()
	err := f.PullErr
	f.Mu.Unlock()
	if err != nil {
		return err
	}
	for _, cur := range []int64{0, 5, 12, 50, 51, 100} {
		progress(containerapi.PullProgress{ID: "abc", Status: "Downloading", Current: cur, Total: 100})
	}
	f.Mu.Lock()
	f.Images[ref] = true
	f.Mu.Unlock()
	return nil
}

// Create makes the container even when ctx ends during the call, and then
// gives ctx's error: an engine finishes a create whose client went away.
func (f *FakeEngine) Create(ctx context.Context, spec containerapi.CreateSpec) (string, error) {
	if err := f.call(ctx, "create "+spec.Name); err != nil {
		return "", err
	}
	f.Mu.Lock()
	defer f.Mu.Unlock()
	if f.find(spec.Name) != nil {
		return "", errors.New("name in use")
	}
	f.n++
	c := &fakeCtr{id: fmt.Sprintf("c%d", f.n), name: spec.Name, spec: spec, exit: make(chan int, 1), logs: make(chan string, 64)}
	f.Ctrs[c.id] = c
	if err := ctx.Err(); err != nil {
		return "", err
	}
	return c.id, nil
}

func (f *FakeEngine) Start(ctx context.Context, id string) error {
	if err := f.call(ctx, "start "+id); err != nil {
		return err
	}
	f.Mu.Lock()
	defer f.Mu.Unlock()
	c := f.find(id)
	if c == nil {
		return notFound()
	}
	c.running, c.started = true, time.Now()
	if strings.Contains(c.spec.NetworkMode, "isolated") {
		f.addresses++
		c.address = fmt.Sprintf("127.0.0.%d", 2+f.addresses)
	}
	if slices.Equal(c.spec.Entrypoint, []string{"rad-info"}) {
		f.PluginsRuns = append(f.PluginsRuns, c.spec)
		c.history = f.PluginsLogs
		c.running = false
		c.exit <- f.PluginsExit
	} else if c.spec.Labels["llama-toolchest.check"] != "" {
		f.CheckEnv = c.spec.Env
		c.history = f.CheckLogs
		c.running = false
		c.exit <- f.CheckExit
	} else if f.OnStart != nil {
		handled, code, logs := f.OnStart(c.spec)
		c.history = logs
		for _, l := range logs {
			select {
			case c.logs <- l:
			default:
			}
		}
		if handled {
			close(c.logs)
			c.running = false
			c.exit <- code
		}
	}
	return nil
}

// exitCtr ends a container as if its process exited.
func (f *FakeEngine) ExitCtr(id string, code int) {
	f.Mu.Lock()
	defer f.Mu.Unlock()
	if c := f.find(id); c != nil && c.running {
		c.running = false
		c.exit <- code
		close(c.logs)
	}
}

// Emit sends a log line from a container.
func (f *FakeEngine) Emit(id, line string) {
	f.Mu.Lock()
	c := f.find(id)
	c.history = append(c.history, line)
	f.Mu.Unlock()
	c.logs <- line
}

func (f *FakeEngine) Stop(ctx context.Context, id string, _ time.Duration) error {
	if err := f.call(ctx, "stop "+id); err != nil {
		return err
	}
	f.Mu.Lock()
	c := f.find(id)
	f.Mu.Unlock()
	if c == nil {
		return notFound()
	}
	f.ExitCtr(id, 143)
	return nil
}

func (f *FakeEngine) Wait(ctx context.Context, id string) (int, error) {
	f.Mu.Lock()
	c := f.find(id)
	f.Mu.Unlock()
	if c == nil {
		return -1, notFound()
	}
	select {
	case code := <-c.exit:
		c.exit <- code
		return code, nil
	case <-ctx.Done():
		return -1, ctx.Err()
	}
}

func (f *FakeEngine) Remove(ctx context.Context, id string, _ bool) error {
	f.Mu.Lock()
	c := f.find(id)
	f.Mu.Unlock()
	if c == nil {
		return ctx.Err()
	}
	if err := f.call(ctx, "remove "+c.name); err != nil {
		return err
	}
	f.ExitCtr(id, 137)
	f.Mu.Lock()
	delete(f.Ctrs, c.id)
	f.Mu.Unlock()
	return nil
}

func (f *FakeEngine) Inspect(_ context.Context, id string) (containerapi.ContainerInfo, error) {
	f.Mu.Lock()
	defer f.Mu.Unlock()
	c := f.find(id)
	if at := f.joined[id]; c == nil && at != nil {
		return containerapi.ContainerInfo{ID: id, Name: id, Running: true, Addresses: maps.Clone(at)}, nil
	}
	if c == nil {
		return containerapi.ContainerInfo{}, notFound()
	}
	info := containerapi.ContainerInfo{ID: c.id, Name: c.name, Image: c.spec.Image, Labels: c.spec.Labels, Running: c.running, StartedAt: c.started}
	if c.running && c.address != "" {
		info.Addresses = map[string]string{c.spec.NetworkMode: c.address}
	}
	return info, nil
}

func (f *FakeEngine) List(_ context.Context, key string) ([]containerapi.ContainerSummary, error) {
	f.Mu.Lock()
	defer f.Mu.Unlock()
	var out []containerapi.ContainerSummary
	for _, c := range f.Ctrs {
		if _, ok := c.spec.Labels[key]; ok {
			st := "exited"
			if c.running {
				st = "running"
			}
			out = append(out, containerapi.ContainerSummary{ID: c.id, Name: c.name, Image: c.spec.Image, State: st, Labels: c.spec.Labels})
		}
	}
	return out, nil
}

func (f *FakeEngine) Logs(ctx context.Context, id string, follow bool, _ time.Time) (<-chan string, error) {
	f.Mu.Lock()
	c := f.find(id)
	var history []string
	if c != nil {
		history = slices.Clone(c.history)
	}
	f.Mu.Unlock()
	if c == nil {
		return nil, notFound()
	}
	if !follow {
		out := make(chan string, len(history))
		for _, l := range history {
			out <- l
		}
		close(out)
		return out, nil
	}
	if c.started.IsZero() {
		// The engines end the stream of a container that has not started.
		out := make(chan string)
		close(out)
		return out, nil
	}
	return c.logs, nil
}

func (f *FakeEngine) EnsureNetwork(ctx context.Context, name string) error {
	return f.call(ctx, "network "+name)
}

// EnsureInternalNetwork records "isolated network <name>", with " (host)" when
// the host can reach its containers.
func (f *FakeEngine) EnsureInternalNetwork(ctx context.Context, name string, hostAccess bool) ([]netip.Prefix, error) {
	call := "isolated network " + name
	if hostAccess {
		call += " (host)"
	}
	if err := f.call(ctx, call); err != nil {
		return nil, err
	}
	f.Mu.Lock()
	defer f.Mu.Unlock()
	if f.Subnet.IsValid() {
		return []netip.Prefix{f.Subnet}, nil
	}
	return []netip.Prefix{netip.MustParsePrefix(JoinedAddress + "/32")}, nil
}

func (f *FakeEngine) ConnectNetwork(ctx context.Context, network, container string) error {
	if err := f.call(ctx, "connect "+network+" "+container); err != nil {
		return err
	}
	f.Mu.Lock()
	defer f.Mu.Unlock()
	if f.joined == nil {
		f.joined = map[string]map[string]string{}
	}
	if f.joined[container] == nil {
		f.joined[container] = map[string]string{}
	}
	f.joined[container][network] = JoinedAddress
	return nil
}

// Containers returns how many containers exist.
func (f *FakeEngine) Containers() int {
	f.Mu.Lock()
	defer f.Mu.Unlock()
	return len(f.Ctrs)
}

// Image returns a container's image, "" when it does not exist.
func (f *FakeEngine) Image(ref string) string {
	f.Mu.Lock()
	defer f.Mu.Unlock()
	if c := f.find(ref); c != nil {
		return c.spec.Image
	}
	return ""
}

// Spec returns a container's create spec.
func (f *FakeEngine) Spec(ref string) (containerapi.CreateSpec, bool) {
	f.Mu.Lock()
	defer f.Mu.Unlock()
	if c := f.find(ref); c != nil {
		return c.spec, true
	}
	return containerapi.CreateSpec{}, false
}
