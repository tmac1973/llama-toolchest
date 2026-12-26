package basalt

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/tmac1973/llama-toolchest/internal/containerapi"
	"github.com/tmac1973/llama-toolchest/internal/radiance"
)

func TestContainerUser(t *testing.T) {
	for _, c := range []struct {
		name              string
		rootless, host    bool
		uid, gid          int
		user              string
		ownerUID, ownerGI int
	}{
		{"container, rootful", false, false, 0, 0, "1000:1000", 1000, 1000},
		{"container, rootless", true, false, 0, 0, "1000:1000", 1000, 1000},
		{"host, rootful", false, true, 1234, 100, "1234:100", -1, -1},
		{"host, rootless", true, true, 1234, 100, "0:0", -1, -1},
		{"host, toolchest is root", false, true, 0, 0, "1000:1000", 1000, 1000},
	} {
		user, uid, gid := containerUser(c.rootless, c.host, c.uid, c.gid)
		if user != c.user || uid != c.ownerUID || gid != c.ownerGI {
			t.Errorf("%s: %s, owner %d:%d; want %s, owner %d:%d", c.name, user, uid, gid, c.user, c.ownerUID, c.ownerGI)
		}
	}
	p := NewPlace(radiance.Placement{Mode: radiance.PlaceHost, Rootless: true})
	if os.Getuid() != 0 && (p.User != "0:0" || p.OwnerUID != -1) {
		t.Errorf("NewPlace on a rootless host install: %+v", p)
	}
}

// limited is what every Basalt container has.
func limited(spec containerapi.CreateSpec) containerapi.CreateSpec {
	spec.Init, spec.ReadOnlyRootfs, spec.PidsLimit = true, true, 2048
	spec.Tmpfs, spec.CapDrop = map[string]string{"/tmp": ""}, []string{"ALL"}
	spec.SecurityOpt = append([]string{"no-new-privileges"}, spec.SecurityOpt...)
	return spec
}

func TestSpecContainerInstall(t *testing.T) {
	p := Place{User: "1000:1000", Placement: radiance.Placement{
		Mode: radiance.PlaceContainer, Network: "net", DataDir: "/data", ModelsDir: "/data/models",
		Engine: containerapi.Version{Engine: "docker", SupportsSubpath: true},
		Self:   containerapi.SelfInfo{Mounts: []containerapi.Mount{{Type: "volume", Source: "tcdata", Target: "/data"}}},
	}}
	got, err := Spec(qwen4(), p, "nvidia.com/gpu=1")
	if err != nil {
		t.Fatal(err)
	}
	want := limited(containerapi.CreateSpec{
		Name: "llama-toolchest-basalt-bas0", Image: DefaultImage, User: "1000:1000", NetworkMode: "net",
		Cmd:    []string{"--api-key-file", "/data/api_key"},
		Env:    []string{"LD_LIBRARY_PATH=/lib/x86_64-linux-gnu:/usr/lib64:/usr/lib"},
		Labels: map[string]string{"llama-toolchest.basalt-instance": "bas0", "llama-toolchest.image": DefaultImage},
		Mounts: []containerapi.Mount{
			{Type: "volume", Source: "tcdata", Target: "/models", Subpath: "models/basalt", ReadOnly: true},
			{Type: "volume", Source: "tcdata", Target: "/data", Subpath: "basalt/bas0"},
		},
		CDIDevices: []string{"nvidia.com/gpu=1"}, MemlockUnlimited: true, StopTimeout: 30,
	})
	if !reflect.DeepEqual(got, want) {
		t.Errorf("got  %+v\nwant %+v", got, want)
	}
	if u := BaseURL(qwen4(), true); u != "http://llama-toolchest-basalt-bas0:8080" {
		t.Errorf("BaseURL = %s", u)
	}
}

func TestSpecHostInstall(t *testing.T) {
	root := t.TempDir()
	data, models := filepath.Join(root, "data"), filepath.Join(root, "models")
	inst := qwen4()
	os.MkdirAll(Dir(data, inst.ID), 0o700)
	os.MkdirAll(ModelsDir(models), 0o755)
	// Radiance's placement has the host's network; Basalt must not get it.
	p := Place{User: "1234:100", Placement: radiance.Placement{
		Mode: radiance.PlaceHost, Network: "host", DataDir: data, ModelsDir: models, LabelDisable: true,
	}}
	if _, err := Spec(inst, p, "nvidia.com/gpu=0"); err == nil || !strings.Contains(err.Error(), "no port") {
		t.Errorf("without a port: %v", err)
	}
	inst.Port = 8095
	got, err := Spec(inst, p, "nvidia.com/gpu=0")
	if err != nil {
		t.Fatal(err)
	}
	if got.NetworkMode != "" || !reflect.DeepEqual(got.Ports, []containerapi.PortBinding{{HostIP: "127.0.0.1", HostPort: 8095, ContainerPort: 8080}}) {
		t.Errorf("network %q, ports %+v", got.NetworkMode, got.Ports)
	}
	if want := []containerapi.Mount{
		{Type: "bind", Source: ModelsDir(models), Target: "/models", ReadOnly: true},
		{Type: "bind", Source: Dir(data, "bas0"), Target: "/data"},
	}; !reflect.DeepEqual(got.Mounts, want) {
		t.Errorf("mounts %+v", got.Mounts)
	}
	if want := []string{"no-new-privileges", "label=disable"}; got.User != "1234:100" || !reflect.DeepEqual(got.SecurityOpt, want) {
		t.Errorf("user %s, security options %v", got.User, got.SecurityOpt)
	}
	if !got.ReadOnlyRootfs {
		t.Error("the root is writable")
	}
	// crun cannot run the NVIDIA hooks in a container with a read-only root.
	p.Engine.Engine = "podman"
	if got, err = Spec(inst, p, "nvidia.com/gpu=0"); err != nil || got.ReadOnlyRootfs || len(got.CapDrop) == 0 {
		t.Errorf("on Podman: %+v, %v", got, err)
	}
	if u := BaseURL(inst, false); u != "http://127.0.0.1:8095" {
		t.Errorf("BaseURL = %s", u)
	}
}

func TestReady(t *testing.T) {
	for _, c := range []struct {
		body  string
		ready bool
		fails bool
	}{
		// As 0.11.0 answers with no model loaded.
		{`{"status": "ok", "max_context": 131072, "model": "qwen4", "loaded": false, "loading": false, "service": "basalt"}`, true, false},
		{`{"status": "starting"}`, false, false},
		{`{}`, false, false},
		{`<html>`, false, true},
	} {
		if ready, err := Ready([]byte(c.body)); ready != c.ready || (err != nil) != c.fails {
			t.Errorf("%s: %v, %v", c.body, ready, err)
		}
	}
}
