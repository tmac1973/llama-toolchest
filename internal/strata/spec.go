package strata

import (
	"encoding/json"
	"fmt"
	"net"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/tmac1973/llama-toolchest/internal/containerapi"
	"github.com/tmac1973/llama-toolchest/internal/managed"
	"github.com/tmac1973/llama-toolchest/internal/monitor"
	"github.com/tmac1973/llama-toolchest/internal/radiance"
)

// The container's fixed values.
const (
	// LabelInstance marks an instance's container with the instance's ID,
	// so leftovers can be found and removed.
	LabelInstance = "llama-toolchest.strata-instance"
	// LabelImage is the image the container was made from.
	LabelImage = "llama-toolchest.image"
	// Network is the network of the servers. It has no internet access.
	Network = "llama-toolchest-isolated"
	// HostNetwork is Network where the host has an address too (Direct).
	HostNetwork = "llama-toolchest-isolated-host"
	// ContainerPort is the port that Strata listens on in its container.
	ContainerPort = 8080
	// StopTimeout is how long Strata gets to end after SIGTERM. It finishes
	// its answer first, which took up to 20 s.
	StopTimeout = 60 * time.Second
	// StartTimeout is how long a server gets to be ready. It answers only
	// when the model is loaded.
	StartTimeout = 15 * time.Minute
)

// Where the containers see their folders, and the programs of the image. The
// image sets variables for the folders in containerData.
const (
	containerData  = "/data"
	containerModel = "/model"
	containerFiles = containerData + "/" + strataDir
	strataRoot     = "/opt/strata/terminal"
	strataProgram  = strataRoot + "/bin/strata"
)

// ContainerName is an instance's container name, and its DNS name on the
// container network.
func ContainerName(id string) string { return "llama-toolchest-strata-" + id }

// isNVIDIA reports whether a GPU is one of NVIDIA's.
func isNVIDIA(gpu monitor.GPUInfo) bool { return strings.HasPrefix(gpu.Arch, "sm_") }

// limitedSpec is a container of an instance's image, with the limits that the
// server and the prepare have. gpu is one of its GPUs, which are all of the
// same make.
func limitedSpec(place managed.Place, name, image string, gpu monitor.GPUInfo) containerapi.CreateSpec {
	spec := place.LimitedSpec(name, image)
	spec.Init = false // the image has tini
	spec.Entrypoint = []string{"/usr/bin/tini", "--"}
	spec.Tmpfs["/run"] = "size=16m,mode=1777"
	spec.ShmSizeBytes = 2 << 30
	spec.MemlockUnlimited = true
	spec.StopTimeout = int(StopTimeout.Seconds())
	if place.Engine.Engine == "podman" && isNVIDIA(gpu) {
		// The NVIDIA Container Toolkit's hooks write links to the driver's
		// libraries into the container. Podman's usual runtime, crun, makes
		// the root read-only before it runs them, and the start fails.
		spec.ReadOnlyRootfs = false
	}
	return spec
}

// folderMounts are the instance's folder dir and the models folder.
func folderMounts(place managed.Place, dir string) ([]containerapi.Mount, error) {
	data, err := place.MountAt(dir, containerData, false)
	if err != nil {
		return nil, err
	}
	library, err := place.MountAt(place.ModelsDir, containerModels, true)
	if err != nil {
		return nil, err
	}
	return []containerapi.Mount{data, library}, nil
}

// profileName is the name of the run config in an instance's folder.
func profileName(dir string) (string, error) {
	text, err := os.ReadFile(filepath.Join(dir, profileFile))
	name := string(text)
	if err == nil && (name != path.Base(name) || !strings.HasSuffix(name, ".json")) {
		err = fmt.Errorf("%q is not the name of a run config", name)
	}
	if err != nil {
		return "", fmt.Errorf("the instance is not prepared: %w", err)
	}
	return name, nil
}

// faultEnv are variables that avoid a known fault of the instance's version
// of Strata. A variable that the instance sets itself is left alone.
//
// Before 0.2.45, reading a prompt with Qwen4 on an RX 9000 card can stop the
// engine with a memory fault (Strata issue 11524). It happened from 18K
// tokens on, and more often with longer prompts. The variable takes the
// older way of reading, which is a little slower.
func faultEnv(inst Instance) []string {
	const name = "STRATA_R9700_Q4_PF_SEL_H16"
	fixed := []string{"0.2.45-" + FlavorRDNA4}
	if inst.Model.Family != qwen4Family || Releases(FlavorRDNA4).NewerVersion(inst.Image, fixed) == "" ||
		slices.ContainsFunc(inst.Env, func(v string) bool { return strings.HasPrefix(v, name+"=") }) {
		return nil
	}
	return []string{name + "=0"}
}

// Direct reports whether toolchest calls the containers at their own
// addresses: on a host install with Docker, which publishes no port of a
// container without internet access. Podman does.
func Direct(place managed.Place) bool {
	return place.Mode == radiance.PlaceHost && place.Engine.Engine != "podman"
}

// NetworkOf is the network of the servers in a place.
func NetworkOf(place managed.Place) string {
	if Direct(place) {
		return HostNetwork
	}
	return Network
}

// Spec returns the container that serves an instance. gpus are the readings
// of its GPUs. Prepare and Commit must have made the instance's folder. The
// caller makes the network NetworkOf(place), without internet access.
func Spec(inst Instance, place managed.Place, gpus []monitor.GPUInfo) (containerapi.CreateSpec, error) {
	var none containerapi.CreateSpec
	publish := place.Mode == radiance.PlaceHost && !Direct(place)
	if publish && inst.Port == 0 {
		return none, fmt.Errorf("Strata instance %s has no port", inst.ID)
	}
	dir := Folders.Dir(place.DataDir, inst.ID)
	profile, err := profileName(dir)
	if err != nil {
		return none, err
	}
	prepared, err := PreparedDir(place.ModelsDir, inst.Model.Prepared)
	if err != nil {
		return none, err
	}
	mounts, err := folderMounts(place, dir)
	if err != nil {
		return none, err
	}
	for _, m := range []struct{ dir, target string }{{prepared, containerFiles}, {filepath.Join(dir, linksDir), containerModel}} {
		mount, err := place.MountAt(m.dir, m.target, true)
		if err != nil {
			return none, err
		}
		mounts = append(mounts, mount)
	}
	spec := limitedSpec(place, ContainerName(inst.ID), inst.Image, gpus[0])
	spec.Cmd = []string{strataProgram, "serve", "--profile", containerData + "/install/" + profile,
		"--host", "0.0.0.0", "--port", strconv.Itoa(ContainerPort), "--offline", "--parallel", strconv.Itoa(inst.Parallel())}
	// The instance's own variables come first, so the ones toolchest sets win
	// even in a store edited by hand. Strata reads STRATA_API_KEY; the health
	// check of its image reads API_KEY, and without it the engine calls a
	// container unhealthy that works.
	spec.Env = append(append(slices.Clone(inst.Env), faultEnv(inst)...),
		"STRATA_NO_ACQUIRE=1", "STRATA_NO_AUTO_UPDATE=1", "STRATA_UPDATE_CHECK=0", "STRATA_API_KEY="+inst.APIKey, "API_KEY="+inst.APIKey)
	spec.Labels = map[string]string{LabelInstance: inst.ID, LabelImage: inst.Image}
	spec.Mounts = mounts
	spec.NetworkMode = NetworkOf(place)
	if publish {
		spec.Ports = []containerapi.PortBinding{{HostIP: "127.0.0.1", HostPort: inst.Port, ContainerPort: ContainerPort}}
	}
	giveGPUs(&spec, place, gpus)
	if !isNVIDIA(gpus[0]) {
		spec.Env = append(spec.Env, "ROCR_VISIBLE_DEVICES="+visibleRadeons(gpus))
	}
	return spec, nil
}

// DirectURL is where toolchest reaches the server of a container that has
// this address (Direct).
func DirectURL(address string) string {
	return "http://" + net.JoinHostPort(address, strconv.Itoa(ContainerPort))
}

// BaseURL is where toolchest reaches the instance's server: its container on
// the network in a container install, else its published port.
func BaseURL(inst Instance, inContainer bool) string {
	if inContainer {
		return fmt.Sprintf("http://%s:%d", ContainerName(inst.ID), ContainerPort)
	}
	return fmt.Sprintf("http://127.0.0.1:%d", inst.Port)
}

// Ready reads Strata's /health, which answers without a key. The server is
// ready when its model is loaded.
func Ready(body []byte) (bool, error) {
	var health struct {
		Status string `json:"status"`
		Loaded *bool  `json:"loaded"`
	}
	if err := json.Unmarshal(body, &health); err != nil {
		return false, fmt.Errorf("the /health answer is not JSON, so it is not Strata's: %w", err)
	}
	return strings.EqualFold(health.Status, "ok") && (health.Loaded == nil || *health.Loaded), nil
}
