package radiance

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/tmac1973/llama-toolchest/internal/containerapi"
	"github.com/tmac1973/llama-toolchest/internal/radiance/radiancetest"
)

// MountAt gives a folder at another target, read-only or not, in both
// install types.
func TestMountAt(t *testing.T) {
	dir := t.TempDir()
	real := filepath.Join(dir, "real")
	os.MkdirAll(real, 0o755)
	link := filepath.Join(dir, "link")
	os.Symlink(real, link)

	host := Placement{Mode: PlaceHost}
	m, err := host.MountAt(link, "/models", true)
	if err != nil || m != (containerapi.Mount{Type: "bind", Source: real, Target: "/models", ReadOnly: true}) {
		t.Errorf("host: %+v, %v", m, err)
	}
	if _, err := host.MountAt(filepath.Join(dir, "missing"), "/data", false); err == nil {
		t.Error("host: a missing folder was mounted")
	}

	cont := Placement{Mode: PlaceContainer, Engine: containerapi.Version{Engine: "docker", SupportsSubpath: true},
		Self: containerapi.SelfInfo{Mounts: []containerapi.Mount{
			{Type: "bind", Source: "/srv/models", Target: "/data/models"},
			{Type: "volume", Source: "tcdata", Target: "/data"},
		}}}
	m, err = cont.MountAt("/data/models/gen-models/ACE", "/models", true)
	if err != nil || m != (containerapi.Mount{Type: "bind", Source: "/srv/models/gen-models/ACE", Target: "/models", ReadOnly: true}) {
		t.Errorf("container bind: %+v, %v", m, err)
	}
	m, err = cont.MountAt("/data/gen-instances/x/acemusic", "/data", false)
	if err != nil || m != (containerapi.Mount{Type: "volume", Source: "tcdata", Target: "/data", Subpath: "gen-instances/x/acemusic"}) {
		t.Errorf("container volume: %+v, %v", m, err)
	}
	if _, err := cont.MountAt("/elsewhere", "/data", false); err == nil || !strings.Contains(err.Error(), "not on a mount") {
		t.Errorf("container: outside every mount: %v", err)
	}

	// Radiance is not the only engine that gets this error.
	cont.Engine = containerapi.Version{Engine: "docker", Version: "24.0.7"}
	_, err = cont.MountAt("/data/gen-instances/x/acemusic", "/data", false)
	if err == nil || !strings.HasPrefix(err.Error(), "Containers that llama-toolchest starts need Docker 26 or newer") ||
		!strings.Contains(err.Error(), "docker 24.0.7") {
		t.Errorf("container: old Docker: %v", err)
	}
}

// Both placements say whether the engine is rootless.
func TestPlacementRootless(t *testing.T) {
	data := t.TempDir()
	for _, rootless := range []bool{true, false} {
		eng := radiancetest.NewFakeEngine(data)
		eng.Rootless = rootless
		cont, err := NewContainerPlacement(context.Background(), eng, data, data)
		if err != nil || cont.Rootless != rootless {
			t.Errorf("container, rootless %v: %v, %v", rootless, cont.Rootless, err)
		}
		host, err := NewHostPlacement(context.Background(), eng, data, data)
		if err != nil || host.Rootless != rootless {
			t.Errorf("host, rootless %v: %v, %v", rootless, host.Rootless, err)
		}
	}
}

func TestGPUAccess(t *testing.T) {
	var spec containerapi.CreateSpec
	Placement{KeepGroups: true, LabelDisable: true}.GPUAccess(&spec)
	if len(spec.Devices) != 2 || spec.Annotations[keepGroupsAnnotation] != "1" || len(spec.GroupAdd) != 0 || spec.SecurityOpt[0] != "label=disable" {
		t.Errorf("rootless Podman: %+v", spec)
	}
	spec = containerapi.CreateSpec{}
	Placement{GroupAdd: []string{"989", "985"}}.GPUAccess(&spec)
	if len(spec.GroupAdd) != 2 || spec.Annotations != nil || len(spec.SecurityOpt) != 0 {
		t.Errorf("Docker: %+v", spec)
	}
}

// NVIDIA: the CDI device only, no device paths or groups, and labels off
// where the placement turns them off.
func TestNVIDIAAccess(t *testing.T) {
	var spec containerapi.CreateSpec
	Placement{GroupAdd: []string{"989"}, KeepGroups: true}.NVIDIAAccess("nvidia.com/gpu=2")(&spec)
	if len(spec.CDIDevices) != 1 || spec.CDIDevices[0] != "nvidia.com/gpu=2" || len(spec.Devices) != 0 ||
		len(spec.GroupAdd) != 0 || spec.Annotations != nil || len(spec.SecurityOpt) != 0 {
		t.Errorf("NVIDIA: %+v", spec)
	}
	spec = containerapi.CreateSpec{}
	Placement{LabelDisable: true}.NVIDIAAccess("nvidia.com/gpu=0")(&spec)
	if len(spec.SecurityOpt) != 1 || spec.SecurityOpt[0] != "label=disable" {
		t.Errorf("NVIDIA with SELinux: %+v", spec)
	}
}

// An engine too old for CDI names is refused with what to use.
func TestCheckNVIDIA(t *testing.T) {
	ok := Placement{Engine: containerapi.Version{Engine: "podman", Version: "5.4.2", SupportsCDI: true}}
	if err := ok.CheckNVIDIA(); err != nil {
		t.Errorf("Podman 5.4.2: %v", err)
	}
	old := Placement{Engine: containerapi.Version{Engine: "podman", Version: "4.9.3"}}
	if err := old.CheckNVIDIA(); err == nil || !strings.HasPrefix(err.Error(), "Podman 4.9.3 cannot give an NVIDIA GPU") {
		t.Errorf("Podman 4.9.3: %v", err)
	}
}
