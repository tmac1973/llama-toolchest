package basalt

import (
	"encoding/json"
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/tmac1973/llama-toolchest/internal/containerapi"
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
	// imageID is the image's own user and group.
	imageID = 1000
	// pidsLimit counts threads too: Basalt starts one per CPU core. It is
	// the limit upstream documents.
	pidsLimit = 2048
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

// Place is where the instances' containers run: the placement that
// Radiance uses too, and the user of a Basalt container.
type Place struct {
	radiance.Placement
	// User is the container's user, "uid:gid".
	User string
	// OwnerUID and OwnerGID own the instance folder, as Prepare takes
	// them; -1 leaves the owner as it is.
	OwnerUID, OwnerGID int
}

// NewPlace returns the place of Basalt's containers in a placement.
func NewPlace(p radiance.Placement) Place {
	out := Place{Placement: p}
	out.User, out.OwnerUID, out.OwnerGID = containerUser(p.Rootless, p.Mode == radiance.PlaceHost, os.Getuid(), os.Getgid())
	return out
}

// containerUser returns the user a container runs as, and the owner that
// makes the instance folder writable for it. uid and gid are toolchest's
// own.
//
// A toolchest that is root, as in its own container, gives the folder to
// the image's user. One that is not root cannot do that, so the container
// runs as toolchest's user instead: on a rootless engine, that is the
// container's root.
func containerUser(rootless, hostInstall bool, uid, gid int) (user string, ownerUID, ownerGID int) {
	switch {
	case !hostInstall || uid == 0:
		return fmt.Sprintf("%d:%d", imageID, imageID), imageID, imageID
	case rootless:
		return "0:0", -1, -1
	}
	return fmt.Sprintf("%d:%d", uid, gid), -1, -1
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
	spec := p.limitedSpec(ContainerName(inst.ID), inst.Image)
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

// limitedSpec is a container of image as Basalt's user, with no rights
// that Basalt does not need. Basalt writes only to its mounts and /tmp.
func (p Place) limitedSpec(name, image string) containerapi.CreateSpec {
	return containerapi.CreateSpec{
		Name: name, Image: image, User: p.User, Init: true,
		ReadOnlyRootfs: true,
		Tmpfs:          map[string]string{"/tmp": ""},
		CapDrop:        []string{"ALL"},
		PidsLimit:      pidsLimit,
		SecurityOpt:    []string{"no-new-privileges"},
	}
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
