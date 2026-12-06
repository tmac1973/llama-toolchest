package radiance

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/tmac1973/llama-toolchest/internal/containerapi"
)

func TestSeccompOpt(t *testing.T) {
	podman := containerapi.Version{Engine: "podman", Version: "6.2.0"}

	// A host install names the file by its own path.
	data := t.TempDir()
	p := Placement{Mode: PlaceHost, Engine: podman, DataDir: data}
	got, err := p.seccompOpt()
	want, _ := filepath.EvalSymlinks(SeccompPath(data))
	if err != nil || got != "seccomp="+want {
		t.Errorf("host podman = %q, %v", got, err)
	}

	// The innermost mount that holds the file gives the host folder.
	p = Placement{Mode: PlaceContainer, Engine: podman, DataDir: data, Self: containerapi.SelfInfo{Mounts: []containerapi.Mount{
		{Type: "bind", Source: "/srv", Target: filepath.Dir(data), HostPath: "/srv"},
		{Type: "volume", Source: "v", Target: data, HostPath: "/vol/v/_data"},
	}}}
	if got, err := p.seccompOpt(); err != nil || got != "seccomp=/vol/v/_data/radiance/seccomp-radiance.json" {
		t.Errorf("container podman = %q, %v", got, err)
	}

	// A mount whose host folder is unknown is an error.
	p.Self.Mounts = []containerapi.Mount{{Type: "volume", Source: "v", Target: data}}
	if _, err := p.seccompOpt(); err == nil || !strings.Contains(err.Error(), "host folder") {
		t.Errorf("no host path: %v", err)
	}

	// Docker gets the JSON text and no file.
	p.Engine = containerapi.Version{Engine: "docker", Version: "27.3.1"}
	if got, err := p.seccompOpt(); err != nil || !strings.HasPrefix(got, "seccomp={") {
		t.Errorf("docker = %.40q, %v", got, err)
	}
}
