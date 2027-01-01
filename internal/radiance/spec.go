package radiance

import (
	"bufio"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"slices"
	"strconv"
	"strings"

	"github.com/tmac1973/llama-toolchest/internal/config"
	"github.com/tmac1973/llama-toolchest/internal/containerapi"
	"github.com/tmac1973/llama-toolchest/internal/monitor"
)

// Placement modes.
const (
	// PlaceContainer: toolchest runs in a container and starts Radiance
	// containers beside it on NetworkName.
	PlaceContainer = "container"
	// PlaceHost: toolchest runs on the host, and Radiance containers run
	// on the host network, each on its own port of 127.0.0.1.
	PlaceHost = "host"
)

// NetworkName is the bridge network toolchest and its Radiance
// containers share. Each container's name is its DNS name there.
const NetworkName = "llama-toolchest-radiance"

// Container labels.
const (
	LabelInstance = "llama-toolchest.instance"
	LabelConfig   = "llama-toolchest.config"
	// LabelEnv is a hash of the instance's extra environment, its plugin
	// set included, so a changed one is found on adopt. It is absent when
	// there is none.
	LabelEnv   = "llama-toolchest.env"
	LabelImage = "llama-toolchest.image"
	LabelGPUs  = "llama-toolchest.gpus"
	// LabelCheck marks a throwaway --check container.
	LabelCheck = "llama-toolchest.check"
)

// keepGroupsAnnotation is what Podman's --group-add keep-groups sets:
// crun keeps the user's supplementary groups (render, video), which a
// rootless container cannot add by GID. The API's GroupAdd takes the
// word keep-groups as a group name and fails.
const keepGroupsAnnotation = "run.oci.keep_original_groups"

// Placement is where and how Radiance containers run.
type Placement struct {
	Mode string
	// SelfName is toolchest's own container (container mode).
	SelfName string
	// Network is the network the containers join (container mode).
	Network string
	// Self is toolchest's own container, for the mount plan.
	Self containerapi.SelfInfo
	// Engine is the engine's version: its name and subpath support.
	Engine containerapi.Version
	// Rootless is an engine that runs as a normal user. A container's root
	// is then that user on the host, and its other users are IDs that own
	// none of that user's files.
	Rootless bool
	// KeepGroups passes the user's own groups to the container (rootless
	// Podman, through the keepGroupsAnnotation); otherwise GroupAdd lists
	// the render and video GIDs.
	KeepGroups bool
	GroupAdd   []string
	// Bind is the address Radiance listens on in its config.
	Bind      string
	DataDir   string
	ModelsDir string
	// LabelDisable turns SELinux labels off for every container: a host
	// install on a host where SELinux enforces, since the containers read
	// host folders (usually in the user's home) that are not labelled for
	// containers.
	LabelDisable bool
}

// BaseURL is where toolchest reaches the instance's server.
func (p Placement) BaseURL(inst Instance) string {
	if p.Mode == PlaceHost {
		return fmt.Sprintf("http://127.0.0.1:%d", inst.Port)
	}
	return fmt.Sprintf("http://%s:%d", ContainerName(inst.ID), ContainerPort)
}

// listen returns the host and port Radiance's config listens on.
func (p Placement) listen(inst Instance) (string, int) {
	if p.Mode == PlaceHost {
		return p.Bind, inst.Port
	}
	return "0.0.0.0", ContainerPort
}

// Config returns the instance's config file as this placement writes it.
func (p Placement) Config(inst Instance) ([]byte, error) {
	host, port := p.listen(inst)
	return WriteConfig(inst, host, port, p.ModelsDir)
}

// NewContainerPlacement reads toolchest's own container and the engine
// to place Radiance containers beside it.
func NewContainerPlacement(ctx context.Context, eng Engine, dataDir, modelsDir string) (Placement, error) {
	self, ok, err := eng.Self(ctx)
	if err != nil {
		return Placement{}, fmt.Errorf("find the llama-toolchest container: %w", err)
	}
	if !ok {
		return Placement{}, errors.New("llama-toolchest does not run in a container")
	}
	ver, err := eng.Version(ctx)
	if err != nil {
		return Placement{}, err
	}
	info, err := eng.Info(ctx)
	if err != nil {
		return Placement{}, err
	}
	p := Placement{
		Mode: PlaceContainer, SelfName: self.Name, Network: NetworkName, Self: self,
		Engine: ver, Rootless: info.Rootless, Bind: "0.0.0.0", DataDir: dataDir, ModelsDir: modelsDir,
	}
	p.setGroups(ver, info)
	return p, nil
}

// NewHostPlacement places Radiance containers for a toolchest that runs
// on the host: on the host network, listening on 127.0.0.1, with the
// config and models folders bind-mounted at their own paths.
func NewHostPlacement(ctx context.Context, eng Engine, dataDir, modelsDir string) (Placement, error) {
	ver, err := eng.Version(ctx)
	if err != nil {
		return Placement{}, err
	}
	info, err := eng.Info(ctx)
	if err != nil {
		return Placement{}, err
	}
	p := Placement{
		Mode: PlaceHost, Network: "host", Engine: ver, Rootless: info.Rootless, Bind: "127.0.0.1",
		DataDir: dataDir, ModelsDir: modelsDir, LabelDisable: selinuxEnforcing(selinuxEnforceFile),
	}
	p.setGroups(ver, info)
	return p, nil
}

// setGroups gives the containers the GPU groups: the user's own groups
// on rootless Podman, else the host's render and video GIDs.
func (p *Placement) setGroups(ver containerapi.Version, info containerapi.EngineInfo) {
	if ver.Engine == "podman" && info.Rootless {
		p.KeepGroups = true
		return
	}
	render, video := config.HostGPUGIDs()
	p.GroupAdd = hostGPUGroups(render, video, "/etc/group")
	if len(p.GroupAdd) == 0 {
		slog.Warn("render/video group not found; Radiance may not see the GPU")
	}
}

// selinuxEnforceFile says whether SELinux enforces: "1" when it does.
var selinuxEnforceFile = "/sys/fs/selinux/enforce"

func selinuxEnforcing(file string) bool {
	b, err := os.ReadFile(file)
	return err == nil && strings.TrimSpace(string(b)) == "1"
}

// mounts returns an instance's mounts for this placement.
func (p Placement) mounts(id string) (MountPlan, error) {
	if p.Mode == PlaceHost {
		return PlanHostMounts(p.DataDir, p.ModelsDir, id)
	}
	return PlanMounts(p.Self, p.Engine, p.DataDir, p.ModelsDir, id)
}

// securityOpts are the containers' security options: the seccomp
// profile, and labels off when the placement or the instance needs it.
func (p Placement) securityOpts(inst Instance) ([]string, error) {
	seccomp, err := p.seccompOpt()
	if err != nil {
		return nil, err
	}
	opts := []string{seccomp}
	if inst.AllowIOURing || p.LabelDisable {
		opts = append(opts, "label=disable")
	}
	return opts, nil
}

// hostGPUGroups returns the host's render and video GIDs: renderGID and
// videoGID (config.HostGPUGIDs) first, else from the group file.
func hostGPUGroups(renderGID, videoGID, groupFile string) []string {
	var out []string
	for _, g := range []struct{ gid, name string }{{renderGID, "render"}, {videoGID, "video"}} {
		gid := strings.TrimSpace(g.gid)
		if _, err := strconv.Atoi(gid); err != nil || gid == "" {
			gid = groupGID(groupFile, g.name)
		}
		if gid != "" {
			out = append(out, gid)
		}
	}
	return out
}

// groupGID reads a group's GID from a group file; "" when absent.
func groupGID(file, name string) string {
	f, err := os.Open(file)
	if err != nil {
		return ""
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		parts := strings.Split(sc.Text(), ":")
		if len(parts) >= 3 && parts[0] == name {
			if _, err := strconv.Atoi(parts[2]); err == nil {
				return parts[2]
			}
		}
	}
	return ""
}

// ROCrDevices returns ROCR_VISIBLE_DEVICES for the instance's GPUs: each
// GPU's unique ID, so the list stays right when the device order changes.
func ROCrDevices(inst Instance, gpus []monitor.GPUInfo) (string, error) {
	ids := make([]string, 0, len(inst.GPUs))
	for _, idx := range inst.GPUs {
		found := false
		for _, g := range gpus {
			if g.Index == idx {
				ids = append(ids, g.ROCrDevice())
				found = true
				break
			}
		}
		if !found {
			return "", fmt.Errorf("GPU %d not found", idx)
		}
	}
	return strings.Join(ids, ","), nil
}

// ConfigHash is the hash a container's config label carries.
func ConfigHash(config []byte) string {
	sum := sha256.Sum256(config)
	return hex.EncodeToString(sum[:])
}

// EnvHash is the hash a container's environment label carries; "" for
// no extra environment.
func EnvHash(env []string) string {
	if len(env) == 0 {
		return ""
	}
	sum := sha256.Sum256([]byte(strings.Join(env, "\x00")))
	return hex.EncodeToString(sum[:])
}

// BuildSpec returns the container spec of an instance, and the config
// file it reads (which the caller writes before creating the container).
func BuildSpec(inst Instance, p Placement, gpus []monitor.GPUInfo) (containerapi.CreateSpec, []byte, error) {
	config, err := p.Config(inst)
	if err != nil {
		return containerapi.CreateSpec{}, nil, err
	}
	devs, err := ROCrDevices(inst, gpus)
	if err != nil {
		return containerapi.CreateSpec{}, nil, err
	}
	mounts, err := p.mounts(inst.ID)
	if err != nil {
		return containerapi.CreateSpec{}, nil, err
	}
	secOpts, err := p.securityOpts(inst)
	if err != nil {
		return containerapi.CreateSpec{}, nil, err
	}
	env := inst.environment(p.ModelsDir)
	spec := containerapi.CreateSpec{
		Name:  ContainerName(inst.ID),
		Image: inst.ImageRef(),
		Cmd:   []string{"--config", ConfigPath(p.DataDir, inst.ID)},
		// The instance's own variables come first, so the ones toolchest
		// sets win even in a store edited by hand.
		Env: append(slices.Clone(env),
			APIKeyEnv+"="+inst.APIKey,
			"ROCR_VISIBLE_DEVICES="+devs,
		),
		Labels: map[string]string{
			LabelInstance: inst.ID,
			LabelConfig:   ConfigHash(config),
			LabelImage:    inst.ImageRef(),
			LabelGPUs:     devs,
		},
		Init:             true,
		NetworkMode:      p.Network,
		Devices:          []string{"/dev/kfd", "/dev/dri"},
		SecurityOpt:      secOpts,
		MemlockUnlimited: true,
		Mounts:           mounts,
		StopTimeout:      int(stopTimeout.Seconds()),
	}
	if h := EnvHash(env); h != "" {
		spec.Labels[LabelEnv] = h
	}
	if p.KeepGroups {
		spec.Annotations = map[string]string{keepGroupsAnnotation: "1"}
	} else {
		spec.GroupAdd = append([]string(nil), p.GroupAdd...)
	}
	return spec, config, nil
}
