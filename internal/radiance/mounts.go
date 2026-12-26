package radiance

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/tmac1973/llama-toolchest/internal/containerapi"
)

// MountPlan is the mounts a Radiance container gets: the models folder
// and the instance's config folder, both read-only and at the same paths
// as toolchest sees them, so the paths in the config file work in both.
type MountPlan []containerapi.Mount

// PlanMounts works out an instance's mounts from toolchest's own mounts
// (self). It mounts only what Radiance reads, never all of the data
// folder: a volume that holds more than that is mounted with a subpath,
// which needs Docker 26 (supportsSubpath, from the engine's version). On
// Podman, whose API ignores the subpath, the folder is bind-mounted from
// the volume's folder on the host.
func PlanMounts(self containerapi.SelfInfo, eng containerapi.Version, dataDir, modelsDir, id string) (MountPlan, error) {
	var plan MountPlan
	for _, dir := range []string{filepath.Clean(modelsDir), ConfigDir(dataDir, id)} {
		m, err := mountFor(self.Mounts, dir, eng)
		if err != nil {
			return nil, err
		}
		plan = append(plan, m)
	}
	return plan, nil
}

// mountFor returns a read-only mount that shows dir at the same path,
// made from the toolchest mount that holds dir.
func mountFor(mounts []containerapi.Mount, dir string, eng containerapi.Version) (containerapi.Mount, error) {
	var best *containerapi.Mount
	for i, m := range mounts {
		if m.Type != "bind" && m.Type != "volume" {
			continue
		}
		if !within(dir, m.Target) {
			continue
		}
		if best == nil || len(m.Target) > len(best.Target) {
			best = &mounts[i]
		}
	}
	if best == nil {
		return containerapi.Mount{}, fmt.Errorf("%s is not on a mount of the llama-toolchest container, so a container that toolchest starts cannot see it", dir)
	}
	rel, _ := filepath.Rel(best.Target, dir)
	out := containerapi.Mount{Type: best.Type, Source: best.Source, Target: dir, ReadOnly: true}
	if rel == "." {
		out.Subpath = best.Subpath
		return out, nil
	}
	switch best.Type {
	case "bind":
		out.Source = filepath.Join(best.Source, rel)
	case "volume":
		// Podman's Docker-compatible API ignores VolumeOptions.Subpath
		// and mounts the whole volume, so Podman gets a bind mount of
		// the folder on its host instead.
		if eng.Engine == "podman" {
			if best.HostPath == "" {
				return containerapi.Mount{}, fmt.Errorf("the host folder of volume %s is not known, so a container that toolchest starts cannot mount %s", best.Source, dir)
			}
			return containerapi.Mount{Type: "bind", Source: filepath.Join(best.HostPath, rel), Target: dir, ReadOnly: true}, nil
		}
		if !eng.SupportsSubpath {
			return containerapi.Mount{}, fmt.Errorf("Containers that llama-toolchest starts need Docker 26 or newer, or Podman (this engine is %s %s)", eng.Engine, eng.Version)
		}
		out.Subpath = filepath.ToSlash(filepath.Join(best.Subpath, rel))
	}
	return out, nil
}

// within reports whether path is dir or below it.
func within(path, dir string) bool {
	dir = filepath.Clean(dir)
	return path == dir || strings.HasPrefix(path, strings.TrimSuffix(dir, "/")+"/")
}

// PlanHostMounts is the mount plan of a host install: the models folder
// and the instance's config folder, bind-mounted read-only at their own
// paths. A models folder that is a symlink is mounted from its target,
// at the link's path, so the paths in the config file stay the same. The
// config folder is made when it is missing: a bind mount needs it.
func PlanHostMounts(dataDir, modelsDir, id string) (MountPlan, error) {
	var plan MountPlan
	for i, dir := range []string{filepath.Clean(modelsDir), ConfigDir(dataDir, id)} {
		if !filepath.IsAbs(dir) {
			return nil, fmt.Errorf("%s is not an absolute path", dir)
		}
		if i == 1 {
			if err := os.MkdirAll(dir, 0o755); err != nil {
				return nil, err
			}
		}
		src, err := filepath.EvalSymlinks(dir)
		if err != nil {
			return nil, fmt.Errorf("Radiance cannot mount %s: %w", dir, err)
		}
		plan = append(plan, containerapi.Mount{Type: "bind", Source: src, Target: dir, ReadOnly: true})
	}
	return plan, nil
}

// MountAt returns a mount that shows dir, a folder toolchest sees, at
// target in another container this placement starts. A host install
// bind-mounts dir (a symlink from its target); a container install makes
// the mount from the toolchest mount that holds dir, as PlanMounts does.
func (p Placement) MountAt(dir, target string, readOnly bool) (containerapi.Mount, error) {
	dir = filepath.Clean(dir)
	if !filepath.IsAbs(dir) {
		return containerapi.Mount{}, fmt.Errorf("%s is not an absolute path", dir)
	}
	if p.Mode == PlaceHost {
		src, err := filepath.EvalSymlinks(dir)
		if err != nil {
			return containerapi.Mount{}, fmt.Errorf("cannot mount %s: %w", dir, err)
		}
		return containerapi.Mount{Type: "bind", Source: src, Target: target, ReadOnly: readOnly}, nil
	}
	m, err := mountFor(p.Self.Mounts, dir, p.Engine)
	if err != nil {
		return containerapi.Mount{}, err
	}
	m.Target, m.ReadOnly = target, readOnly
	return m, nil
}

// CheckNVIDIA reports an engine that cannot give a container an NVIDIA
// GPU, with what to do. The start of such a container would not say so
// itself: an old Podman leaves the GPU out without an error.
func (p Placement) CheckNVIDIA() error {
	if p.Engine.SupportsCDI {
		return nil
	}
	name := "Docker"
	if p.Engine.Engine == "podman" {
		name = "Podman"
	}
	return fmt.Errorf("%s %s cannot give an NVIDIA GPU to the containers that llama-toolchest starts. "+
		"Use Docker 25 or newer, or Podman 5.4 or newer. When both engines are installed, "+
		"LLAMA_TOOLCHEST_ENGINE_SOCKET names the socket of the one to use", name, p.Engine.Version)
}

// NVIDIAAccess returns what a container needs to use one NVIDIA GPU:
// its CDI device (as CDIDevice names it), and SELinux labels off where
// the placement needs it. The NVIDIA Container Toolkit's CDI file adds
// the device nodes and the driver's libraries, so no groups are needed.
func (p Placement) NVIDIAAccess(device string) func(*containerapi.CreateSpec) {
	return func(spec *containerapi.CreateSpec) {
		spec.CDIDevices = []string{device}
		if p.LabelDisable {
			spec.SecurityOpt = append(spec.SecurityOpt, "label=disable")
		}
	}
}

// GPUAccess sets what a GPU container needs on spec: the AMD devices,
// the GPU groups, and SELinux labels off where the placement needs it.
// Radiance's own seccomp profile is not part of it.
func (p Placement) GPUAccess(spec *containerapi.CreateSpec) {
	spec.Devices = []string{"/dev/kfd", "/dev/dri"}
	if p.KeepGroups {
		if spec.Annotations == nil {
			spec.Annotations = map[string]string{}
		}
		spec.Annotations[keepGroupsAnnotation] = "1"
	} else {
		spec.GroupAdd = append([]string(nil), p.GroupAdd...)
	}
	if p.LabelDisable {
		spec.SecurityOpt = append(spec.SecurityOpt, "label=disable")
	}
}
