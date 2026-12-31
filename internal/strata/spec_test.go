package strata

import (
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/tmac1973/llama-toolchest/internal/containerapi"
	"github.com/tmac1973/llama-toolchest/internal/managed"
	"github.com/tmac1973/llama-toolchest/internal/monitor"
	"github.com/tmac1973/llama-toolchest/internal/radiance"
)

// served is what the container of every server has.
func served(inst Instance, env ...string) containerapi.CreateSpec {
	return containerapi.CreateSpec{
		Name: "llama-toolchest-strata-main", Image: inst.Image, NetworkMode: "llama-toolchest-isolated",
		Entrypoint: []string{"/usr/bin/tini", "--"},
		Cmd: []string{"/opt/strata/terminal/bin/strata", "serve", "--profile", "/data/install/strata-qwen4.json",
			"--host", "0.0.0.0", "--port", "8080", "--offline", "--parallel", "2"},
		Env:            append([]string{"STRATA_GDN_TC=1", "STRATA_NO_ACQUIRE=1", "STRATA_NO_AUTO_UPDATE=1", "STRATA_UPDATE_CHECK=0", "STRATA_API_KEY=secret", "API_KEY=secret"}, env...),
		Labels:         map[string]string{"llama-toolchest.strata-instance": "main", "llama-toolchest.image": inst.Image},
		ReadOnlyRootfs: true, Tmpfs: map[string]string{"/tmp": "", "/run": "size=16m,mode=1777"},
		CapDrop: []string{"ALL"}, PidsLimit: 2048, SecurityOpt: []string{"no-new-privileges"},
		MemlockUnlimited: true, ShmSizeBytes: 2 << 30, StopTimeout: 60,
	}
}

func TestSpecHostInstall(t *testing.T) {
	r := newPrepareRig(t)
	r.inst.APIKey, r.inst.Port = "secret", 8095
	if _, err := Spec(r.inst, r.place, []monitor.GPUInfo{radeon1}); err == nil || !strings.Contains(err.Error(), "not prepared") {
		t.Errorf("without a prepare: %v", err)
	}
	r.inst.Model.Prepared = r.mustPrepare()
	if err := Commit(r.place.DataDir, "main"); err != nil {
		t.Fatal(err)
	}
	dir := Folders.Dir(r.place.DataDir, "main")
	want := served(r.inst, "ROCR_VISIBLE_DEVICES=GPU-076bfd618766e98c")
	want.User = r.place.User
	want.Ports = []containerapi.PortBinding{{HostIP: "127.0.0.1", HostPort: 8095, ContainerPort: 8080}}
	want.SecurityOpt = append(want.SecurityOpt, "label=disable")
	want.Mounts = []containerapi.Mount{
		{Type: "bind", Source: dir, Target: "/data"},
		{Type: "bind", Source: r.place.ModelsDir, Target: "/models", ReadOnly: true},
		{Type: "bind", Source: filepath.Join(preparedRoot(r.place.ModelsDir), r.inst.Model.Prepared), Target: "/data/Strata-data", ReadOnly: true},
		{Type: "bind", Source: filepath.Join(dir, "model"), Target: "/model", ReadOnly: true},
	}
	amd := want
	amd.Devices = []string{"/dev/kfd", "/dev/dri"}
	amd.Annotations = map[string]string{"run.oci.keep_original_groups": "1"}
	if got, err := Spec(r.inst, r.place, []monitor.GPUInfo{radeon1}); err != nil || !reflect.DeepEqual(got, amd) {
		t.Errorf("AMD on Podman: %v\n%+v\nwant\n%+v", err, got, amd)
	}
	nvidia := want
	nvidia.Env = slices.DeleteFunc(slices.Clone(want.Env), func(e string) bool { return strings.HasPrefix(e, "ROCR") })
	nvidia.CDIDevices = []string{"nvidia.com/gpu=1"}
	nvidia.ReadOnlyRootfs = false // crun and the NVIDIA hooks
	if got, err := Spec(r.inst, r.place, []monitor.GPUInfo{rtx1}); err != nil || !reflect.DeepEqual(got, nvidia) {
		t.Errorf("NVIDIA on Podman: %v\n%+v\nwant\n%+v", err, got, nvidia)
	}
	docker := r.place
	docker.Engine.Engine = "docker"
	nvidia.ReadOnlyRootfs = true
	nvidia.NetworkMode, nvidia.Ports = "llama-toolchest-isolated-host", nil
	r.inst.Port = 0 // toolchest calls the container's own address
	if got, err := Spec(r.inst, docker, []monitor.GPUInfo{rtx1}); err != nil || !reflect.DeepEqual(got, nvidia) {
		t.Errorf("NVIDIA on Docker: %v\n%+v\nwant\n%+v", err, got, nvidia)
	}
	if u := DirectURL("172.19.0.2"); u != "http://172.19.0.2:8080" {
		t.Errorf("DirectURL = %s", u)
	}
	r.inst.Port = 8095
	if u := BaseURL(r.inst, false); u != "http://127.0.0.1:8095" {
		t.Errorf("BaseURL = %s", u)
	}

	noPort := r.inst
	noPort.Port = 0
	if _, err := Spec(noPort, r.place, []monitor.GPUInfo{radeon1}); err == nil || !strings.Contains(err.Error(), "no port") {
		t.Errorf("without a port: %v", err)
	}
	for _, name := range []string{"", ".."} {
		other := r.inst
		other.Model.Prepared = name
		if _, err := Spec(other, r.place, []monitor.GPUInfo{radeon1}); err == nil || !strings.Contains(err.Error(), "prepared files") {
			t.Errorf("prepared folder %q: %v", name, err)
		}
	}
	putFile(t, dir, "install/profile", 6, []byte("../x.json")[:6]...)
	if _, err := Spec(r.inst, r.place, []monitor.GPUInfo{radeon1}); err == nil {
		t.Error("a run config outside the folder is accepted")
	}
}

func TestSpecContainerInstall(t *testing.T) {
	inst := testInstance()
	inst.APIKey, inst.Model.Prepared = "secret", "q-b-0123456789ab"
	data := t.TempDir()
	putFile(t, data, "strata/main/install/profile", 17, []byte("strata-qwen4.json")...)
	place := managed.Place{User: "1000:1000", OwnerUID: 1000, OwnerGID: 1000, Placement: radiance.Placement{
		Mode: radiance.PlaceContainer, Network: "llama-toolchest-radiance", DataDir: data, ModelsDir: filepath.Join(data, "models"), GroupAdd: []string{"989"},
		Engine: containerapi.Version{Engine: "docker", SupportsSubpath: true},
		Self:   containerapi.SelfInfo{Mounts: []containerapi.Mount{{Type: "volume", Source: "tcdata", Target: data}}},
	}}
	want := served(inst, "ROCR_VISIBLE_DEVICES=GPU-076bfd618766e98c")
	want.User = "1000:1000"
	want.Devices, want.GroupAdd = []string{"/dev/kfd", "/dev/dri"}, []string{"989"}
	want.Mounts = []containerapi.Mount{
		{Type: "volume", Source: "tcdata", Target: "/data", Subpath: "strata/main"},
		{Type: "volume", Source: "tcdata", Target: "/models", Subpath: "models", ReadOnly: true},
		{Type: "volume", Source: "tcdata", Target: "/data/Strata-data", Subpath: "models/strata/prepared/q-b-0123456789ab", ReadOnly: true},
		{Type: "volume", Source: "tcdata", Target: "/model", Subpath: "strata/main/model", ReadOnly: true},
	}
	if got, err := Spec(inst, place, []monitor.GPUInfo{radeon1}); err != nil || !reflect.DeepEqual(got, want) {
		t.Errorf("AMD on Docker: %v\n%+v\nwant\n%+v", err, got, want)
	}
	inst.Image = Image(TestedVersion, FlavorRDNA4)
	if got, err := Spec(inst, place, []monitor.GPUInfo{radeon1}); err != nil || !slices.Contains(got.Env, "STRATA_R9700_Q4_PF_SEL_H16=0") {
		t.Errorf("without the workaround: %v, %v", got.Env, err)
	}
	if u := BaseURL(inst, true); u != "http://llama-toolchest-strata-main:8080" {
		t.Errorf("BaseURL = %s", u)
	}
}

func TestReady(t *testing.T) {
	for _, c := range []struct {
		body         string
		ready, fails bool
	}{
		{`{"status": "ok", "model": "qwen4", "loaded": true, "service": "strata"}`, true, false},
		{`{"status": "ok", "loaded": false}`, false, false},
		{`{"status": "ok"}`, true, false},
		{`{"status": "loading", "loaded": true}`, false, false},
		{`{}`, false, false},
		{`<html>`, false, true},
	} {
		if ready, err := Ready([]byte(c.body)); ready != c.ready || (err != nil) != c.fails {
			t.Errorf("%s: %v, %v", c.body, ready, err)
		}
	}
}

func TestFaultEnv(t *testing.T) {
	off := []string{"STRATA_R9700_Q4_PF_SEL_H16=0"}
	for _, c := range []struct {
		name, family, image string
		env, want           []string
	}{
		{"the tested version", qwen4Family, Image(TestedVersion, FlavorRDNA4), nil, off},
		{"with other variables", qwen4Family, Image("0.2.43", FlavorRDNA4), []string{"STRATA_GDN_TC=1"}, off},
		{"the fixed version", qwen4Family, Image("0.2.45", FlavorRDNA4), nil, nil},
		{"a later version", qwen4Family, Image("0.3.0", FlavorRDNA4), nil, nil},
		{"RX 7000", qwen4Family, Image("0.2.44", FlavorRDNA3), nil, nil},
		{"NVIDIA", qwen4Family, Image("0.2.44", FlavorCUDA), nil, nil},
		{"another image", qwen4Family, "localhost/strata:0.2.44-" + FlavorRDNA4, nil, nil},
		{"another model", "glimmer", Image("0.2.44", FlavorRDNA4), nil, nil},
		{"set by the user", qwen4Family, Image("0.2.44", FlavorRDNA4), []string{"STRATA_R9700_Q4_PF_SEL_H16=1"}, nil},
	} {
		inst := testInstance()
		inst.Model.Family, inst.Image, inst.Env = c.family, c.image, c.env
		if got := faultEnv(inst); !slices.Equal(got, c.want) {
			t.Errorf("%s: %v, want %v", c.name, got, c.want)
		}
	}
}
