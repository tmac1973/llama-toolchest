package containerapi

import (
	"bufio"
	"context"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/tmac1973/llama-toolchest/internal/coredump"
)

// Mount is one mount of a container.
type Mount struct {
	// Type is "volume" or "bind".
	Type string
	// Source is the volume name, or the host path of a bind.
	Source string
	// Target is the path inside the container.
	Target   string
	ReadOnly bool
	// Subpath, for a volume, mounts only this folder inside it.
	Subpath string
	// HostPath is where the mount's files are on the engine's host: the
	// bind's source, or the volume's folder. Inspect fills it; it is not
	// sent when creating a container.
	HostPath string
}

// PortBinding publishes one TCP port of a container on the engine's host.
type PortBinding struct {
	// HostIP is the host address to listen on, e.g. "127.0.0.1"; empty
	// listens on every address.
	HostIP   string
	HostPort int
	// ContainerPort is the port inside the container.
	ContainerPort int
}

// CreateSpec is what toolchest sets on a container it creates.
type CreateSpec struct {
	Name  string
	Image string
	// Entrypoint replaces the image's entrypoint when set.
	Entrypoint []string
	Cmd        []string
	Env        []string
	Labels     map[string]string
	// User is "uid:gid", or "" for the image's own user.
	User string
	// WorkingDir is the folder the program starts in, or "" for the
	// image's own.
	WorkingDir string
	Init       bool
	// NetworkMode is a network name, "host", "none" or "container:<name>".
	NetworkMode string
	// Devices are host device paths, given the same path inside.
	Devices []string
	// CDIDevices are CDI device names, such as "nvidia.com/gpu=0", which
	// the engine resolves from the CDI files on its host (Docker 25 and
	// later, Podman). They are sent as a device request of the "cdi"
	// driver, which both engines read.
	CDIDevices []string
	GroupAdd   []string
	// SecurityOpt entries: "label=disable", or "seccomp=<profile>".
	// Docker takes the profile's JSON text; Podman takes the path of a
	// file on its host, which the Podman service opens.
	SecurityOpt []string
	// Annotations are OCI annotations (HostConfig.Annotations, API 1.43).
	// Podman reads run.oci.keep_original_groups=1 from them: its
	// --group-add keep-groups, which the API's GroupAdd cannot express.
	Annotations map[string]string
	// MemlockUnlimited sets the memlock ulimit to unlimited.
	MemlockUnlimited bool
	// ReadOnlyRootfs makes the image's own files read-only. Mounts and
	// Tmpfs stay writable.
	ReadOnlyRootfs bool
	// Tmpfs are folders kept in RAM: the path inside, and its mount
	// options ("" for the engine's own).
	Tmpfs map[string]string
	// CapDrop are Linux capabilities the container does not get; "ALL"
	// drops every one.
	CapDrop []string
	// PidsLimit is the most processes and threads the container may have;
	// 0 leaves the engine's default.
	PidsLimit int64
	// ShmSizeBytes is the size of /dev/shm; 0 leaves the engine's default,
	// which is 64 MB.
	ShmSizeBytes int64
	Mounts       []Mount
	// Ports publishes container ports on the engine's host.
	Ports []PortBinding
	// StopTimeout is the seconds the engine waits after SIGTERM before
	// SIGKILL; 0 leaves the engine's default.
	StopTimeout int
}

// createBody is the JSON of POST /containers/create. The core dump limit
// is not in the spec: it is the same for every container (coredump.Allow).
func (s CreateSpec) createBody() map[string]any {
	host := map[string]any{
		"RestartPolicy": map[string]any{"Name": "no"},
		"Init":          s.Init,
	}
	if s.NetworkMode != "" {
		host["NetworkMode"] = s.NetworkMode
	}
	if len(s.Devices) > 0 {
		var devs []map[string]string
		for _, d := range s.Devices {
			devs = append(devs, map[string]string{"PathOnHost": d, "PathInContainer": d, "CgroupPermissions": "rwm"})
		}
		host["Devices"] = devs
	}
	if len(s.CDIDevices) > 0 {
		host["DeviceRequests"] = []map[string]any{{"Driver": "cdi", "DeviceIDs": s.CDIDevices}}
	}
	if len(s.GroupAdd) > 0 {
		host["GroupAdd"] = s.GroupAdd
	}
	if len(s.SecurityOpt) > 0 {
		host["SecurityOpt"] = s.SecurityOpt
	}
	if len(s.Annotations) > 0 {
		host["Annotations"] = s.Annotations
	}
	var ulimits []map[string]any
	if s.MemlockUnlimited {
		ulimits = append(ulimits, map[string]any{"Name": "memlock", "Soft": -1, "Hard": -1})
	}
	if !coredump.Allowed() {
		ulimits = append(ulimits, map[string]any{"Name": "core", "Soft": 0, "Hard": 0})
	}
	if len(ulimits) > 0 {
		host["Ulimits"] = ulimits
	}
	if s.ReadOnlyRootfs {
		host["ReadonlyRootfs"] = true
	}
	if len(s.Tmpfs) > 0 {
		host["Tmpfs"] = s.Tmpfs
	}
	if len(s.CapDrop) > 0 {
		host["CapDrop"] = s.CapDrop
	}
	if s.PidsLimit > 0 {
		host["PidsLimit"] = s.PidsLimit
	}
	if s.ShmSizeBytes > 0 {
		host["ShmSize"] = s.ShmSizeBytes
	}
	if len(s.Mounts) > 0 {
		var mounts []map[string]any
		for _, m := range s.Mounts {
			mm := map[string]any{"Type": m.Type, "Source": m.Source, "Target": m.Target, "ReadOnly": m.ReadOnly}
			if m.Type == "volume" && m.Subpath != "" {
				mm["VolumeOptions"] = map[string]any{"Subpath": m.Subpath}
			}
			mounts = append(mounts, mm)
		}
		host["Mounts"] = mounts
	}
	body := map[string]any{
		"Image":      s.Image,
		"HostConfig": host,
	}
	if len(s.Ports) > 0 {
		exposed := map[string]any{}
		bindings := map[string][]map[string]string{}
		for _, p := range s.Ports {
			key := strconv.Itoa(p.ContainerPort) + "/tcp"
			exposed[key] = map[string]any{}
			bindings[key] = append(bindings[key], map[string]string{
				"HostIp": p.HostIP, "HostPort": strconv.Itoa(p.HostPort),
			})
		}
		body["ExposedPorts"] = exposed
		host["PortBindings"] = bindings
	}
	if len(s.Entrypoint) > 0 {
		body["Entrypoint"] = s.Entrypoint
	}
	if len(s.Cmd) > 0 {
		body["Cmd"] = s.Cmd
	}
	if len(s.Env) > 0 {
		body["Env"] = s.Env
	}
	if len(s.Labels) > 0 {
		body["Labels"] = s.Labels
	}
	if s.User != "" {
		body["User"] = s.User
	}
	if s.WorkingDir != "" {
		body["WorkingDir"] = s.WorkingDir
	}
	if s.StopTimeout > 0 {
		body["StopTimeout"] = s.StopTimeout
	}
	return body
}

// Create creates a container and returns its ID.
func (c *Client) Create(ctx context.Context, spec CreateSpec) (string, error) {
	var out struct {
		ID string `json:"Id"`
	}
	q := url.Values{}
	if spec.Name != "" {
		q.Set("name", spec.Name)
	}
	if err := c.doJSON(ctx, http.MethodPost, "/containers/create", q, spec.createBody(), &out); err != nil {
		return "", err
	}
	return out.ID, nil
}

// Start starts a created container. An already running one is not an
// error (HTTP 304).
func (c *Client) Start(ctx context.Context, id string) error {
	return c.doJSON(ctx, http.MethodPost, "/containers/"+url.PathEscape(id)+"/start", nil, nil, nil)
}

// Stop sends SIGTERM, and SIGKILL after timeout. An already stopped
// container is not an error (HTTP 304).
func (c *Client) Stop(ctx context.Context, id string, timeout time.Duration) error {
	q := url.Values{"t": {strconv.Itoa(int(timeout.Seconds()))}}
	return c.doJSON(ctx, http.MethodPost, "/containers/"+url.PathEscape(id)+"/stop", q, nil, nil)
}

// Wait blocks until the container is not running and returns its exit
// code.
func (c *Client) Wait(ctx context.Context, id string) (int, error) {
	var out struct {
		StatusCode int `json:"StatusCode"`
		Error      *struct {
			Message string `json:"Message"`
		} `json:"Error"`
	}
	q := url.Values{"condition": {"not-running"}}
	if err := c.doJSON(ctx, http.MethodPost, "/containers/"+url.PathEscape(id)+"/wait", q, nil, &out); err != nil {
		return -1, err
	}
	if out.Error != nil && out.Error.Message != "" {
		return out.StatusCode, fmt.Errorf("container engine: %s", out.Error.Message)
	}
	return out.StatusCode, nil
}

// Remove deletes a container; force stops a running one first. A
// container that is already gone is not an error. Its unnamed volumes go
// with it: an image that declares a volume, as Strata's does, gets one for
// each container, and nothing uses it afterwards. Named volumes stay.
func (c *Client) Remove(ctx context.Context, id string, force bool) error {
	q := url.Values{"force": {strconv.FormatBool(force)}, "v": {"true"}}
	err := c.doJSON(ctx, http.MethodDelete, "/containers/"+url.PathEscape(id), q, nil, nil)
	if IsNotFound(err) {
		return nil
	}
	return err
}

// ContainerInfo is the part of a container's inspect data toolchest
// reads.
type ContainerInfo struct {
	ID, Name, Image string
	Labels          map[string]string
	// Running is the container's state; ExitCode is set once it stopped.
	Running   bool
	Status    string
	ExitCode  int
	StartedAt time.Time
	// NetworkMode and Networks are the container's network setup.
	NetworkMode string
	Networks    []string
	// Addresses are the container's IPv4 addresses, by network.
	Addresses map[string]string
	Mounts    []Mount
}

// Inspect reads one container by ID or name.
func (c *Client) Inspect(ctx context.Context, id string) (ContainerInfo, error) {
	var raw struct {
		ID     string `json:"Id"`
		Name   string `json:"Name"`
		Config struct {
			Image  string            `json:"Image"`
			Labels map[string]string `json:"Labels"`
		} `json:"Config"`
		State struct {
			Status    string `json:"Status"`
			Running   bool   `json:"Running"`
			ExitCode  int    `json:"ExitCode"`
			StartedAt string `json:"StartedAt"`
		} `json:"State"`
		HostConfig struct {
			NetworkMode string `json:"NetworkMode"`
		} `json:"HostConfig"`
		NetworkSettings struct {
			Networks map[string]struct {
				IPAddress string `json:"IPAddress"`
			} `json:"Networks"`
		} `json:"NetworkSettings"`
		Mounts []struct {
			Type        string `json:"Type"`
			Name        string `json:"Name"`
			Source      string `json:"Source"`
			Destination string `json:"Destination"`
			RW          bool   `json:"RW"`
		} `json:"Mounts"`
	}
	if err := c.doJSON(ctx, http.MethodGet, "/containers/"+url.PathEscape(id)+"/json", nil, nil, &raw); err != nil {
		return ContainerInfo{}, err
	}
	info := ContainerInfo{
		ID: raw.ID, Name: strings.TrimPrefix(raw.Name, "/"), Image: raw.Config.Image,
		Labels: raw.Config.Labels, Running: raw.State.Running, Status: raw.State.Status,
		ExitCode: raw.State.ExitCode, NetworkMode: raw.HostConfig.NetworkMode,
		Addresses: map[string]string{},
	}
	info.StartedAt, _ = time.Parse(time.RFC3339Nano, raw.State.StartedAt)
	for name, n := range raw.NetworkSettings.Networks {
		info.Networks = append(info.Networks, name)
		if n.IPAddress != "" {
			info.Addresses[name] = n.IPAddress
		}
	}
	for _, m := range raw.Mounts {
		src := m.Source
		if m.Type == "volume" && m.Name != "" {
			src = m.Name
		}
		info.Mounts = append(info.Mounts, Mount{Type: m.Type, Source: src, Target: m.Destination, ReadOnly: !m.RW, HostPath: m.Source})
	}
	return info, nil
}

// ContainerSummary is one row of a container listing.
type ContainerSummary struct {
	ID     string
	Name   string
	Image  string
	State  string
	Labels map[string]string
}

// List returns every container, running or not, that has the label key.
func (c *Client) List(ctx context.Context, labelKey string) ([]ContainerSummary, error) {
	filters, _ := json.Marshal(map[string][]string{"label": {labelKey}})
	q := url.Values{"all": {"1"}, "filters": {string(filters)}}
	var raw []struct {
		ID     string            `json:"Id"`
		Names  []string          `json:"Names"`
		Image  string            `json:"Image"`
		State  string            `json:"State"`
		Labels map[string]string `json:"Labels"`
	}
	if err := c.doJSON(ctx, http.MethodGet, "/containers/json", q, nil, &raw); err != nil {
		return nil, err
	}
	out := make([]ContainerSummary, 0, len(raw))
	for _, r := range raw {
		name := ""
		if len(r.Names) > 0 {
			name = strings.TrimPrefix(r.Names[0], "/")
		}
		out = append(out, ContainerSummary{ID: r.ID, Name: name, Image: r.Image, State: r.State, Labels: r.Labels})
	}
	return out, nil
}

// Logs streams the output of a container created without a TTY, stdout
// and stderr together, one line at a time. With follow it keeps streaming until the container
// ends or ctx is cancelled; since, when not zero, skips older lines. The
// channel closes when the stream ends.
func (c *Client) Logs(ctx context.Context, id string, follow bool, since time.Time) (<-chan string, error) {
	q := url.Values{"stdout": {"1"}, "stderr": {"1"}, "follow": {strconv.FormatBool(follow)}}
	if !since.IsZero() {
		q.Set("since", strconv.FormatInt(since.Unix(), 10))
	}
	resp, err := c.do(ctx, http.MethodGet, "/containers/"+url.PathEscape(id)+"/logs", q, nil)
	if err != nil {
		return nil, err
	}
	out := make(chan string, 64)
	go func() {
		defer close(out)
		defer resp.Body.Close()
		// Toolchest never gives its containers a TTY, so the stream is
		// always multiplexed. (Older APIs label it raw-stream anyway, so
		// the content type cannot be trusted to say.)
		sc := bufio.NewScanner(&demux{r: bufio.NewReader(resp.Body)})
		sc.Buffer(make([]byte, 64*1024), 1024*1024)
		for sc.Scan() {
			select {
			case out <- strings.TrimRight(sc.Text(), "\r"):
			case <-ctx.Done():
				return
			}
		}
	}()
	return out, nil
}

// demux reads the multiplexed log stream of a container without a TTY:
// frames of an 8-byte header (stream, 3 zero bytes, big-endian length)
// and that many bytes of output. It returns the output bytes only.
type demux struct {
	r    *bufio.Reader
	left uint32
}

func (d *demux) Read(p []byte) (int, error) {
	for d.left == 0 {
		var hdr [8]byte
		if _, err := io.ReadFull(d.r, hdr[:]); err != nil {
			return 0, err
		}
		d.left = binary.BigEndian.Uint32(hdr[4:])
	}
	if uint32(len(p)) > d.left {
		p = p[:d.left]
	}
	n, err := d.r.Read(p)
	d.left -= uint32(n)
	return n, err
}
