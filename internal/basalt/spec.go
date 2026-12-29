package basalt

import (
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/tmac1973/llama-toolchest/internal/containerapi"
	"github.com/tmac1973/llama-toolchest/internal/managed"
	"github.com/tmac1973/llama-toolchest/internal/radiance"
)

// The container's fixed values.
const (
	// LabelInstance marks an instance's container with the instance's ID,
	// so leftovers can be found and removed.
	LabelInstance = "llama-toolchest.basalt-instance"
	// LabelImage is the image the container was made from.
	LabelImage = "llama-toolchest.image"
	// StopTimeout is how long Basalt gets to end after SIGTERM. An idle
	// server ended within 1 s.
	StopTimeout = 30 * time.Second
	// libraryPath is where the container finds the host's libcuda: the
	// NVIDIA Container Toolkit mounts the driver's libraries at the paths
	// they have on the host, which are these on Debian and Ubuntu, on
	// Fedora and openSUSE, and on Arch. Without it, the image's CUDA base
	// gives its own libcuda, which may not fit the host's driver.
	libraryPath = "/lib/x86_64-linux-gnu:/usr/lib64:/usr/lib"
)

// ContainerName is an instance's container name, and its DNS name on the
// container network.
func ContainerName(id string) string {
	return "llama-toolchest-basalt-" + id
}

// Place is where the instances' containers run, and the user of a Basalt
// container.
type Place = managed.Place

// NewPlace returns the place of Basalt's containers in a placement.
func NewPlace(p radiance.Placement) Place { return managed.NewPlace(p) }

// containerUser is the user of a container and the owner of its folder.
func containerUser(rootless, hostInstall bool, uid, gid int) (user string, ownerUID, ownerGID int) {
	return managed.ContainerUser(rootless, hostInstall, uid, gid)
}

// Spec returns the container of an instance on the GPU with the CDI name
// device (monitor.GPUInfo.CDIDevice). Prepare must have written the
// instance's folder.
func Spec(inst Instance, p Place, device string) (containerapi.CreateSpec, error) {
	hostInstall := p.Mode == radiance.PlaceHost
	if hostInstall && inst.Port == 0 {
		return containerapi.CreateSpec{}, fmt.Errorf("Basalt instance %s has no port", inst.ID)
	}
	models, err := p.MountAt(ModelsDir(p.ModelsDir), containerModels, true)
	if err != nil {
		return containerapi.CreateSpec{}, err
	}
	data, err := p.MountAt(Dir(p.DataDir, inst.ID), containerData, false)
	if err != nil {
		return containerapi.CreateSpec{}, err
	}
	spec := p.LimitedSpec(ContainerName(inst.ID), inst.Image)
	if p.Engine.Engine == "podman" {
		// The NVIDIA Container Toolkit's hooks write links to the driver's
		// libraries into the container. Podman's usual runtime, crun, makes
		// the root read-only before it runs them, and the start fails.
		spec.ReadOnlyRootfs = false
	}
	// The image's entrypoint has the config's path and the address to
	// listen on.
	spec.Cmd = []string{"--api-key-file", containerData + "/" + KeyFile}
	spec.Env = []string{"LD_LIBRARY_PATH=" + libraryPath}
	spec.Labels = map[string]string{LabelInstance: inst.ID, LabelImage: inst.Image}
	spec.Mounts = []containerapi.Mount{models, data}
	spec.MemlockUnlimited = true
	spec.StopTimeout = int(StopTimeout.Seconds())
	if hostInstall {
		// On the engine's default network, not the host's: Basalt listens
		// on every address it has.
		spec.Ports = []containerapi.PortBinding{{HostIP: "127.0.0.1", HostPort: inst.Port, ContainerPort: ContainerPort}}
	} else {
		spec.NetworkMode = p.Network
	}
	p.NVIDIAAccess(device)(&spec)
	return spec, nil
}

// BaseURL is where toolchest reaches the instance's server: its container
// on the network in a container install, else its published port.
func BaseURL(inst Instance, inContainer bool) string {
	if inContainer {
		return fmt.Sprintf("http://%s:%d", ContainerName(inst.ID), ContainerPort)
	}
	return fmt.Sprintf("http://127.0.0.1:%d", inst.Port)
}

// Ready reads Basalt's /health, which answers without a key. The server
// is ready as soon as it answers: it starts with no model loaded, and
// loads the one a request names.
func Ready(body []byte) (bool, error) {
	var health struct {
		Status string `json:"status"`
	}
	if err := json.Unmarshal(body, &health); err != nil {
		return false, fmt.Errorf("the /health answer is not JSON, so it is not Basalt's: %w", err)
	}
	return strings.EqualFold(health.Status, "ok"), nil
}
