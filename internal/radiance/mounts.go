package radiance

import (
	"fmt"
	"path/filepath"
	"strings"

	"github.com/tmac1973/llama-toolchest/internal/containerapi"
)

// MountPlan is the mounts a Radiance container gets on a container
// install: the models folder and the instance's config folder, both
// read-only and at the same paths as in toolchest's own container, so
// the paths in the config file work in both.
type MountPlan []containerapi.Mount

// PlanMounts works out an instance's mounts from toolchest's own mounts
// (self). It mounts only what Radiance reads, never all of the data
// folder: a volume that holds more than that is mounted with a subpath,
// which needs Docker 26 or Podman 5 (supportsSubpath, from the engine's
// version).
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
		return containerapi.Mount{}, fmt.Errorf("%s is not on a mount of the llama-toolchest container, so a Radiance container cannot see it", dir)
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
		if !eng.SupportsSubpath {
			return containerapi.Mount{}, fmt.Errorf("Radiance instances need Docker 26 or Podman 5 or newer (this engine is %s %s)", eng.Engine, eng.Version)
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
