package generation

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/tmac1973/llama-toolchest/internal/builder"
	"github.com/tmac1973/llama-toolchest/internal/containerapi"
	"github.com/tmac1973/llama-toolchest/internal/monitor"
)

// The catalog set is the pinned repo files, each its own slot, and
// passes the kind's component check.
func TestAceMusicCatalogEntry(t *testing.T) {
	e, ok := LookupCatalog("acemusic-v1-flash")
	if !ok {
		t.Fatal("no acemusic-v1-flash catalog entry")
	}
	if e.Kind != KindAceMusic || e.Attribution == nil || e.Attribution.URL != AceMusicAttributionURL || e.LicenseURL == "" {
		t.Errorf("entry = %+v", e)
	}
	if err := ValidateComponents(e.Kind, e.Recipe, e.Components); err != nil {
		t.Errorf("ValidateComponents: %v", err)
	}
	if len(e.Components) != 18 || e.TotalBytes() != 10554618150 {
		t.Errorf("%d files, %d bytes", len(e.Components), e.TotalBytes())
	}
	for _, c := range e.Components {
		if c.Revision != AceMusicRevision || c.Repo != AceMusicRepo || c.Slot != c.File {
			t.Errorf("component %+v", c)
		}
	}
	if KindAceMusic.UsesBuild() || !KindAce.UsesBuild() {
		t.Error("UsesBuild is wrong")
	}
}

// The model folder is the one every file sits in, at its repo path.
func TestAceMusicModelDir(t *testing.T) {
	root := filepath.Join("/data", "models", "gen-models", "ACE-Music--ACE-Music-V1-Flash")
	set := ModelSet{Kind: KindAceMusic}
	for _, c := range aceMusicComponents() {
		c.Path = filepath.Join(root, filepath.FromSlash(c.File))
		set.Components = append(set.Components, c)
	}
	if got := AceMusicModelDir(set); got != root {
		t.Errorf("AceMusicModelDir = %q, want %q", got, root)
	}
	moved := set
	moved.Components = append([]Component(nil), set.Components...)
	moved.Components[3].Path = "/elsewhere/dit/config.json"
	if got := AceMusicModelDir(moved); got != "" {
		t.Errorf("files in two folders gave %q", got)
	}
	missing := set
	missing.Components = append([]Component(nil), set.Components...)
	missing.Components[0].Path = ""
	if got := AceMusicModelDir(missing); got != "" {
		t.Errorf("a missing file gave %q", got)
	}
}

// Only the weights of an ACE Music set are checked as model files.
func TestCheckSetFile(t *testing.T) {
	dir := t.TempDir()
	cfg := filepath.Join(dir, "config.json")
	os.WriteFile(cfg, []byte(`{"a":1}`), 0o644)
	if err := CheckSetFile(KindAceMusic, "lm/config.json", cfg); err != nil {
		t.Errorf("a config file was refused: %v", err)
	}
	if err := CheckSetFile(KindAceMusic, "lm/model.safetensors", cfg); err == nil {
		t.Error("a JSON file passed as safetensors weights")
	}
	if err := CheckSetFile(KindAce, "lm", cfg); err == nil {
		t.Error("another kind's check was skipped")
	}
}

// LaunchSpec is for the exec backends; ACE Music has its own spec.
func TestAceMusicLaunchSpecRefused(t *testing.T) {
	set := ModelSet{ID: "acemusic-v1-flash", Kind: KindAceMusic, Complete: true}
	if _, err := LaunchSpec(Instance{ID: "m", Port: 8090}, set, builder.BuildResult{}, "", t.TempDir(), LaunchOptions{}); err == nil {
		t.Error("LaunchSpec accepted an ACE Music set")
	}
	d, err := DetailsForSet(set, t.TempDir())
	if err != nil || d.Program != "acemusic serve" || d.Command == "" {
		t.Errorf("details = %+v, %v", d, err)
	}
}

// vLLM gets 5 GiB of the card, as a share with three decimals.
func TestAceMusicLMShare(t *testing.T) {
	for card, want := range map[int]string{16304: "0.314", 32624: "0.157", 24560: "0.208"} {
		if got, err := AceMusicLMShare(card); err != nil || got != want {
			t.Errorf("AceMusicLMShare(%d) = %q, %v; want %q", card, got, err, want)
		}
	}
	for _, card := range []int{0, 4096} {
		if _, err := AceMusicLMShare(card); err == nil {
			t.Errorf("AceMusicLMShare(%d) accepted", card)
		}
	}
}

func TestAceMusicSpec(t *testing.T) {
	models := containerapi.Mount{Type: "bind", Source: "/m", Target: "/models", ReadOnly: true}
	data := containerapi.Mount{Type: "bind", Source: "/d", Target: "/data"}
	gpu := monitor.GPUInfo{Index: 1, UniqueID: "abc", VRAMTotalMiB: 16304}
	inst := Instance{ID: "music", Port: 8085, Image: "img:1", ExtraArgs: []string{"--max-duration", "240"}}
	access := func(s *containerapi.CreateSpec) { s.Devices = []string{"/dev/kfd"} }

	// Host install: the default network and a published port.
	spec, err := AceMusicSpec(inst, AceMusicPlace{Models: models, Data: data, Access: access}, gpu)
	if err != nil {
		t.Fatal(err)
	}
	if spec.Name != "llama-toolchest-acemusic-music" || spec.Image != "img:1" || spec.NetworkMode != "" || len(spec.Devices) != 1 {
		t.Errorf("spec = %+v", spec)
	}
	wantCmd := []string{"--gpu-memory-utilization", "0.314", "--kv-cache-memory-bytes", "536870912", "--max-duration", "240"}
	if !slices.Equal(spec.Cmd, wantCmd) {
		t.Errorf("Cmd = %v", spec.Cmd)
	}
	if !slices.Contains(spec.Env, "ROCR_VISIBLE_DEVICES=GPU-abc") || !slices.Contains(spec.Env, "ACEMUSIC_AUDIO_VRAM_GIB=4") {
		t.Errorf("Env = %v", spec.Env)
	}
	if len(spec.Ports) != 1 || spec.Ports[0] != (containerapi.PortBinding{HostIP: "127.0.0.1", HostPort: 8085, ContainerPort: 8080}) {
		t.Errorf("Ports = %v", spec.Ports)
	}
	if spec.Labels[LabelGenInstance] != "music" || len(spec.Mounts) != 2 || spec.Mounts[1].ReadOnly || spec.StopTimeout != 15 {
		t.Errorf("labels %v, mounts %v, stop %d", spec.Labels, spec.Mounts, spec.StopTimeout)
	}
	if got := AceMusicBaseURL(inst, false); got != "http://127.0.0.1:8085" {
		t.Errorf("host base URL %q", got)
	}

	// Container install: the shared network, no published port.
	spec, err = AceMusicSpec(inst, AceMusicPlace{Network: "net", Models: models, Data: data}, gpu)
	if err != nil || spec.NetworkMode != "net" || len(spec.Ports) != 0 {
		t.Errorf("container install: %+v, %v", spec, err)
	}
	if got := AceMusicBaseURL(inst, true); got != "http://llama-toolchest-acemusic-music:8080" {
		t.Errorf("container base URL %q", got)
	}

	// No image recorded: the default one.
	inst.Image = ""
	if spec, _ := AceMusicSpec(inst, AceMusicPlace{}, gpu); spec.Image != AceMusicImageROCm {
		t.Errorf("default image %q", spec.Image)
	}

	// NVIDIA: the CUDA image, also for an instance saved with the ROCm
	// one, and no ROCr variable (the container sees only its GPU).
	nv := AceMusicPlace{Vendor: "nvidia", Access: func(s *containerapi.CreateSpec) { s.CDIDevices = []string{"nvidia.com/gpu=1"} }}
	for _, stored := range []string{"", AceMusicImageROCm} {
		inst.Image = stored
		spec, err := AceMusicSpec(inst, nv, gpu)
		if err != nil || spec.Image != AceMusicImageCUDA || len(spec.CDIDevices) != 1 {
			t.Errorf("NVIDIA, stored %q: %+v, %v", stored, spec, err)
		}
		if slices.ContainsFunc(spec.Env, func(e string) bool { return strings.HasPrefix(e, "ROCR_") }) || !slices.Contains(spec.Env, "ACEMUSIC_AUDIO_VRAM_GIB=4") {
			t.Errorf("NVIDIA Env = %v", spec.Env)
		}
	}
	inst.Port = 0
	if _, err := AceMusicSpec(inst, AceMusicPlace{}, gpu); err == nil {
		t.Error("no port accepted")
	}
}

func TestAceMusicInstanceImage(t *testing.T) {
	if AceMusicImageFor("nvidia") != AceMusicImageCUDA || AceMusicImageFor("rocm") != AceMusicImageROCm {
		t.Error("AceMusicImageFor")
	}
	for _, c := range []struct{ stored, vendor, want string }{
		{"", "rocm", AceMusicImageROCm},
		{"", "nvidia", AceMusicImageCUDA},
		{AceMusicImageROCm, "rocm", AceMusicImageROCm},
		{AceMusicImageROCm, "nvidia", AceMusicImageCUDA},
		{AceMusicImageCUDA, "rocm", AceMusicImageROCm},
		// Another tag of ours for the right platform is kept; one for
		// the other platform is replaced.
		{"ghcr.io/tmac1973/acemusic-cuda:v0.2.0", "nvidia", "ghcr.io/tmac1973/acemusic-cuda:v0.2.0"},
		{"ghcr.io/tmac1973/acemusic-rocm:v0.2.0", "nvidia", AceMusicImageCUDA},
		// An image that is not ours is kept as it is.
		{"example.com/my-acemusic:1", "nvidia", "example.com/my-acemusic:1"},
	} {
		if got := AceMusicInstanceImage(c.stored, c.vendor); got != c.want {
			t.Errorf("AceMusicInstanceImage(%q, %q) = %q, want %q", c.stored, c.vendor, got, c.want)
		}
	}
}

func TestAceMusicCDIHint(t *testing.T) {
	if h := AceMusicCDIHint(errors.New("start container: unresolvable CDI devices nvidia.com/gpu=2")); !strings.Contains(h, "nvidia-ctk cdi generate") {
		t.Errorf("CDI hint = %q", h)
	}
	if h := AceMusicCDIHint(errors.New(`could not select device driver "cdi" with capabilities: []`)); h == "" {
		t.Error("no hint for Docker without CDI")
	}
	if h := AceMusicCDIHint(errors.New("port is already allocated")); h != "" || AceMusicCDIHint(nil) != "" {
		t.Errorf("hint for another error: %q", h)
	}
}

func TestAceMusicReady(t *testing.T) {
	for body, want := range map[string]bool{`{"readiness":"ready"}`: true, `{"readiness":"warming"}`: false, `{"readiness":"cold"}`: false} {
		if got, err := AceMusicReady([]byte(body)); got != want || err != nil {
			t.Errorf("%s: %v, %v", body, got, err)
		}
	}
	if _, err := AceMusicReady([]byte(`{"readiness":"failed"}`)); err == nil {
		t.Error("failed gave no error")
	}
	if _, err := AceMusicReady([]byte(`not json`)); err == nil || !strings.Contains(err.Error(), "not JSON") {
		t.Errorf("a body that is not JSON: %v, want an error", err)
	}
}
