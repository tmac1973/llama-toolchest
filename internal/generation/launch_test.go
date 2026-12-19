package generation

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/tmac1973/llama-toolchest/internal/builder"
	"github.com/tmac1973/llama-toolchest/internal/monitor"
	"github.com/tmac1973/llama-toolchest/internal/process"
)

func mingSet() ModelSet {
	return ModelSet{
		ID: "ming-image", Kind: KindSD, Recipe: "ming-image", Complete: true,
		Components: []Component{
			{Slot: "diffusion_model", Path: "/m/dit.gguf"},
			{Slot: "llm", Path: "/m/ling.gguf"},
			{Slot: "tokenizer", Path: "/m/tokenizer.json"},
			{Slot: "vae", Path: "/m/vae.safetensors"},
		},
		LaunchArgs: []string{"--steps", "12"},
	}
}

func envValue(env []string, key string) (string, int) {
	var v string
	n := 0
	for _, kv := range env {
		if val, ok := strings.CutPrefix(kv, key+"="); ok {
			v, n = val, n+1
		}
	}
	return v, n
}

func TestLaunchSpecSD(t *testing.T) {
	t.Setenv("HIP_VISIBLE_DEVICES", "0,1") // inherited; must be replaced
	data := t.TempDir()
	inst := Instance{ID: "ming", Port: 8081, GPU: 1, ReservedMiB: 10240, ExtraArgs: []string{"--offload-to-cpu"}}
	build := builder.BuildResult{ID: "sd-x-rocm", Profile: "rocm", BinaryPath: "/b/sd-x-rocm/sd-server"}

	cfg, err := LaunchSpec(inst, mingSet(), build, "0.0.0.0", data, LaunchOptions{})
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"--listen-ip", "0.0.0.0", "--listen-port", "8081",
		"--diffusion-model", "/m/dit.gguf", "--llm", "/m/ling.gguf", "--tokenizer", "/m/tokenizer.json", "--vae", "/m/vae.safetensors",
		"--steps", "12", "--offload-to-cpu", "--max-vram", "10.0"}
	if !slices.Equal(cfg.Args, want) {
		t.Errorf("args =\n%q\nwant\n%q", cfg.Args, want)
	}
	if v, n := envValue(cfg.Env, "HIP_VISIBLE_DEVICES"); v != "1" || n != 1 {
		t.Errorf("HIP_VISIBLE_DEVICES = %q (%d entries), want exactly 1", v, n)
	}
	// A known unique id selects the card for ROCr. HIP then sees that one card as 0.
	cfg, err = LaunchSpec(inst, mingSet(), build, "0.0.0.0", data, LaunchOptions{GPUs: []monitor.GPUInfo{
		{Index: 0, UniqueID: "944c357c72884a05"},
		{Index: 1, UniqueID: "8f420d8c3158e729"},
	}})
	if err != nil {
		t.Fatal(err)
	}
	if v, n := envValue(cfg.Env, "HIP_VISIBLE_DEVICES"); v != "0" || n != 1 {
		t.Errorf("HIP_VISIBLE_DEVICES = %q (%d entries), want 0 for the one card ROCr kept", v, n)
	}
	if v, n := envValue(cfg.Env, "ROCR_VISIBLE_DEVICES"); v != "GPU-8f420d8c3158e729" || n != 1 {
		t.Errorf("ROCR_VISIBLE_DEVICES = %q (%d entries), want the GPU 1 id", v, n)
	}
	if cfg.HealthURL != "http://127.0.0.1:8081/v1/models" || cfg.BinaryPath != build.BinaryPath {
		t.Errorf("health %q binary %q", cfg.HealthURL, cfg.BinaryPath)
	}
	if !strings.Contains(strings.Join(cfg.Env, " "), "/b/sd-x-rocm") {
		t.Error("the build directory is not on the library path")
	}

	// A measured test run uses the room the card can give, not the
	// reservation.
	cfg, _ = LaunchSpec(inst, mingSet(), build, "0.0.0.0", data, LaunchOptions{MaxVRAMMiB: 14848})
	if got := strings.Join(cfg.Args, " "); !strings.Contains(got, "--max-vram 14.5") || strings.Contains(got, "--max-vram 10.0") {
		t.Errorf("args %q, want --max-vram 14.5 instead of the reservation", got)
	}

	// An instance measured inside a budget runs inside it, not its
	// (larger) reservation.
	inst.BudgetMiB = 8192
	cfg, _ = LaunchSpec(inst, mingSet(), build, "0.0.0.0", data, LaunchOptions{})
	if got := strings.Join(cfg.Args, " "); !strings.Contains(got, "--max-vram 8.0") || strings.Contains(got, "--max-vram 10.0") {
		t.Errorf("args %q, want --max-vram 8.0, the budget", got)
	}
}

// sd-server runs without ggml's device buffer cache on ROCm and CUDA,
// unless the variable is already set around toolchest.
func TestLaunchSpecBufferCacheOff(t *testing.T) {
	launch := func(profile string) process.SupervisorConfig {
		t.Helper()
		cfg, err := LaunchSpec(Instance{ID: "x", Port: 8082}, mingSet(),
			builder.BuildResult{ID: "b", Profile: profile, BinaryPath: "/b/sd-server"}, "", t.TempDir(), LaunchOptions{})
		if err != nil {
			t.Fatal(err)
		}
		return cfg
	}
	for _, profile := range []string{"rocm", "cuda"} {
		if v, n := envValue(launch(profile).Env, "GGML_CUDA_REUSE_BUFFERS"); v != "0" || n != 1 {
			t.Errorf("%s: GGML_CUDA_REUSE_BUFFERS = %q (%d entries), want 0", profile, v, n)
		}
	}
	for _, profile := range []string{"vulkan", "metal"} {
		if _, n := envValue(launch(profile).Env, "GGML_CUDA_REUSE_BUFFERS"); n != 0 {
			t.Errorf("%s: GGML_CUDA_REUSE_BUFFERS set", profile)
		}
	}
	t.Setenv("GGML_CUDA_REUSE_BUFFERS", "1")
	if v, n := envValue(launch("rocm").Env, "GGML_CUDA_REUSE_BUFFERS"); v != "1" || n != 1 {
		t.Errorf("inherited GGML_CUDA_REUSE_BUFFERS = %q (%d entries), want the inherited 1", v, n)
	}
}

func TestLaunchSpecDeviceVariablePerProfile(t *testing.T) {
	for profile, want := range map[string]string{"cuda": "CUDA_VISIBLE_DEVICES", "vulkan": "GGML_VK_VISIBLE_DEVICES"} {
		cfg, err := LaunchSpec(Instance{ID: "x", Port: 8082, GPU: 2}, mingSet(),
			builder.BuildResult{ID: "b", Profile: profile, BinaryPath: "/b/sd-server"}, "", t.TempDir(), LaunchOptions{})
		if err != nil {
			t.Fatal(err)
		}
		if v, _ := envValue(cfg.Env, want); v != "2" {
			t.Errorf("%s: %s = %q, want 2", profile, want, v)
		}
	}
	// Metal has one GPU: the build is accepted and no selector is set.
	cfg, err := LaunchSpec(Instance{ID: "x", Port: 8082}, mingSet(),
		builder.BuildResult{ID: "b", Profile: "metal", BinaryPath: "/b/sd-server"}, "", t.TempDir(), LaunchOptions{})
	if err != nil {
		t.Fatalf("metal build refused: %v", err)
	}
	for _, v := range []string{"HIP_VISIBLE_DEVICES", "CUDA_VISIBLE_DEVICES", "GGML_VK_VISIBLE_DEVICES"} {
		if _, n := envValue(cfg.Env, v); n != 0 {
			t.Errorf("metal: %s set", v)
		}
	}
	if _, err := LaunchSpec(Instance{ID: "x", Port: 8082}, mingSet(),
		builder.BuildResult{ID: "b", Profile: "cpu"}, "", t.TempDir(), LaunchOptions{}); err == nil {
		t.Error("a cpu build was accepted")
	}
}

func TestLaunchSpecAceLinksItsFiles(t *testing.T) {
	files := t.TempDir()
	set := ModelSet{ID: "ace", Kind: KindAce, Complete: true}
	for _, slot := range AceSlots {
		p := filepath.Join(files, slot+".gguf")
		if err := os.WriteFile(p, []byte(slot), 0o644); err != nil {
			t.Fatal(err)
		}
		set.Components = append(set.Components, Component{Slot: slot, Path: p})
	}
	// Another GGUF beside them must not reach ace-server.
	os.WriteFile(filepath.Join(files, "other.gguf"), []byte("x"), 0o644)
	data := t.TempDir()

	cfg, err := LaunchSpec(Instance{ID: "music", Port: 8083, ExtraArgs: []string{"--no-fa"}}, set,
		builder.BuildResult{ID: "ace-b", Profile: "rocm", BinaryPath: "/b/ace-server"}, "0.0.0.0", data, LaunchOptions{})
	if err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(InstanceDir(data, "music"), "models")
	want := []string{"--host", "0.0.0.0", "--port", "8083", "--models", dir, "--max-batch", "1", "--no-fa"}
	if !slices.Equal(cfg.Args, want) {
		t.Errorf("args = %q, want %q", cfg.Args, want)
	}
	entries, _ := os.ReadDir(dir)
	if len(entries) != 4 {
		t.Errorf("models dir has %d entries, want the set's 4", len(entries))
	}
	if got, _ := os.ReadFile(filepath.Join(dir, "dit.gguf")); string(got) != "dit" {
		t.Errorf("dit link reads %q", got)
	}
	if cfg.HealthURL != "http://127.0.0.1:8083/health" {
		t.Errorf("health = %q", cfg.HealthURL)
	}
}

// An upscaler set runs sd-server with no model flags and no --max-vram, as
// sd-server loads the upscaler for each request. A build without DGL scans
// a folder with a link to the file (/sdcpp/v1/upscale). A build with DGL
// gets the file's own folder as --model-dir and the input and output
// folders of the DGL script (UpscaleUsesDGL).
func TestLaunchSpecUpscaler(t *testing.T) {
	file := filepath.Join(t.TempDir(), "RealESRGAN_x4plus.safetensors")
	if err := os.WriteFile(file, []byte("esrgan"), 0o644); err != nil {
		t.Fatal(err)
	}
	set := ModelSet{ID: "esrgan", Kind: KindUpscale, Complete: true, Components: []Component{{Slot: UpscalerSlot, Path: file}}}

	for _, tc := range []struct {
		name, help string
		dgl        bool
	}{
		{"old build", "--steps N\n  --hires-upscalers-dir DIR\n", false},
		{"DGL build", "--steps N\n  --dgl-dir DIR  Web UI script directory\n", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			data := t.TempDir()
			build := builder.BuildResult{ID: "sd-b", Profile: "rocm", BinaryPath: fakeSDServer(t, tc.help)}
			cfg, err := LaunchSpec(Instance{ID: "up", Port: 8085, ReservedMiB: 1024}, set, build, "0.0.0.0", data, LaunchOptions{})
			if err != nil {
				t.Fatal(err)
			}
			dir := filepath.Join(InstanceDir(data, "up"), "upscalers")
			want := []string{"--listen-ip", "0.0.0.0", "--listen-port", "8085", "--hires-upscalers-dir", dir}
			if tc.dgl {
				want = []string{"--listen-ip", "0.0.0.0", "--listen-port", "8085", "--model-dir", filepath.Dir(file)}
			}
			if !slices.Equal(cfg.Args, want) {
				t.Errorf("args = %q, want %q", cfg.Args, want)
			}
			if got, _ := os.ReadFile(filepath.Join(dir, "RealESRGAN_x4plus.safetensors")); string(got) != "esrgan" {
				t.Errorf("upscaler link reads %q", got)
			}
			_, err = os.Stat(filepath.Join(InstanceDir(data, "up"), "output"))
			if tc.dgl != (err == nil) {
				t.Errorf("output folder made = %v, want %v", err == nil, tc.dgl)
			}
			if cfg.HealthURL != "http://127.0.0.1:8085/v1/models" {
				t.Errorf("health = %q", cfg.HealthURL)
			}
		})
	}
}

func TestLaunchSpecRefusals(t *testing.T) {
	incomplete := mingSet()
	incomplete.Complete = false
	build := builder.BuildResult{ID: "b", Profile: "rocm", BinaryPath: "/b/sd-server"}
	if _, err := LaunchSpec(Instance{ID: "x", Port: 8081}, incomplete, build, "", t.TempDir(), LaunchOptions{}); err == nil {
		t.Error("an incomplete set was accepted")
	}
	if _, err := LaunchSpec(Instance{ID: "x"}, mingSet(), build, "", t.TempDir(), LaunchOptions{}); err == nil {
		t.Error("an instance without a port was accepted")
	}
}

func TestMaxVRAMGiB(t *testing.T) {
	for mib, want := range map[int]string{10240: "10.0", 11776: "11.5", 8191: "7.9", 512: "0.5"} {
		if got := maxVRAMGiB(mib); got != want {
			t.Errorf("maxVRAMGiB(%d) = %s, want %s", mib, got, want)
		}
	}
}

func TestCheckGPUVendor(t *testing.T) {
	if err := CheckGPUVendor("rocm", "nvidia"); err == nil || !strings.Contains(err.Error(), "needs AMD GPUs") {
		t.Errorf("rocm on nvidia: %v", err)
	}
	if err := CheckGPUVendor("cuda", "rocm"); err == nil {
		t.Error("cuda on AMD accepted")
	}
	for _, ok := range [][2]string{{"rocm", "rocm"}, {"cuda", "nvidia"}, {"vulkan", "nvidia"}, {"vulkan", "rocm"}, {"rocm", ""}} {
		if err := CheckGPUVendor(ok[0], ok[1]); err != nil {
			t.Errorf("%s on %q: %v", ok[0], ok[1], err)
		}
	}
}

// The manager runs, logs and stops instances; StopAll stops them all.
func TestManagerLifecycle(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("shell-script fake")
	}
	health := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
	defer health.Close()
	bin := filepath.Join(t.TempDir(), "fake-sd-server")
	os.WriteFile(bin, []byte("#!/bin/sh\necho fake backend up\nexec sleep 30\n"), 0o755)
	cfg := func() process.SupervisorConfig {
		return process.SupervisorConfig{Name: "fake", BinaryPath: bin, Env: os.Environ(), HealthURL: health.URL,
			HealthInterval: 20 * time.Millisecond, StopTimeout: 5 * time.Second}
	}

	m := NewManager()
	logs := m.Subscribe("a")
	if logs != nil {
		t.Error("Subscribe before the first run should return nil")
	}
	for _, id := range []string{"a", "b"} {
		if err := m.Start(id, KindSD, cfg()); err != nil {
			t.Fatal(err)
		}
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := m.WaitRunning(ctx, "a"); err != nil {
		t.Fatal(err)
	}
	if !m.IsActive("a") || m.PID("a") == 0 {
		t.Error("instance a not active after start")
	}
	if logs = m.Subscribe("a"); logs == nil {
		t.Fatal("no log stream for a running instance")
	}
	select {
	case line := <-logs:
		if line != "fake backend up" {
			t.Errorf("first log line %q", line)
		}
	case <-time.After(5 * time.Second):
		t.Error("no log line")
	}
	m.Unsubscribe("a", logs)

	m.StopAll()
	for _, id := range []string{"a", "b"} {
		if m.IsActive(id) {
			t.Errorf("%s still active after StopAll", id)
		}
	}
	if err := m.Stop("a"); err != nil {
		t.Errorf("stopping a stopped instance: %v", err)
	}
	if st := m.Status("never"); st.State != process.StateStopped {
		t.Errorf("unknown instance state %q", st.State)
	}
}

func lightningSet(lowLora string) ModelSet {
	return ModelSet{
		ID: "fast", Name: "Fast", Kind: KindVideo, Recipe: "wan22-i2v", Complete: true,
		Components: []Component{
			{Slot: "diffusion_model", Path: "/m/low.gguf"},
			{Slot: "high_noise_diffusion_model", Path: "/m/high.gguf"},
			{Slot: "t5xxl", Path: "/m/t5.gguf"},
			{Slot: "vae", Path: "/m/vae.safetensors"},
			{Slot: "high_noise_lora", Path: "/m/loras/HIGH.safetensors"},
			{Slot: "lora", Path: lowLora},
		},
		LaunchArgs: []string{"--steps", "4"},
	}
}

// A set with LoRAs gets one --lora-model-dir, the folder its LoRA files
// are in, and no flag per LoRA file.
func TestLaunchSpecLoras(t *testing.T) {
	build := builder.BuildResult{ID: "sd-x-rocm", Profile: "rocm", BinaryPath: "/b/sd-server"}
	inst := Instance{ID: "fast", Port: 8090}
	cfg, err := LaunchSpec(inst, lightningSet("/m/loras/LOW.safetensors"), build, "", t.TempDir(), LaunchOptions{})
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"--listen-ip", "0.0.0.0", "--listen-port", "8090",
		"--diffusion-model", "/m/low.gguf", "--high-noise-diffusion-model", "/m/high.gguf", "--t5xxl", "/m/t5.gguf", "--vae", "/m/vae.safetensors",
		"--lora-model-dir", "/m/loras", "--steps", "4"}
	if !slices.Equal(cfg.Args, want) {
		t.Errorf("args =\n%q\nwant\n%q", cfg.Args, want)
	}

	if _, err := LaunchSpec(inst, lightningSet("/other/LOW.safetensors"), build, "", t.TempDir(), LaunchOptions{}); err == nil ||
		!strings.Contains(err.Error(), "must be in one folder") {
		t.Errorf("LoRA files in two folders: err = %v", err)
	}

	inst.ExtraArgs = []string{"--lora-model-dir=/x"}
	if _, err := LaunchSpec(inst, lightningSet("/m/loras/LOW.safetensors"), build, "", t.TempDir(), LaunchOptions{}); err == nil {
		t.Error("an instance's own --lora-model-dir was taken for a set with LoRAs")
	}
}

// --lora-model-dir is refused only for a set with LoRAs of its own.
func TestCheckLoraArgs(t *testing.T) {
	args := []string{"--lora-model-dir", "/x"}
	if err := CheckLoraArgs(lightningSet("/m/loras/LOW.safetensors"), args); err == nil {
		t.Error("refused nothing for a set with LoRAs")
	}
	if err := CheckLoraArgs(mingSet(), args); err != nil {
		t.Errorf("a set without LoRAs: %v", err)
	}
}

// A video instance's --max-vram leaves videoScratchMiB free for ggml's
// scratch memory, which --max-vram does not count; a small limit keeps at
// least half. Image instances keep the whole limit.
func TestSDMaxVRAMVideoScratch(t *testing.T) {
	room := 31539 // 30.8 GiB, the R9700 room of 2026-11-26
	cases := []struct {
		kind BackendKind
		inst Instance
		opts LaunchOptions
		want string
	}{
		{KindVideo, Instance{}, LaunchOptions{MaxVRAMMiB: room}, "28.7"},
		{KindVideo, Instance{BudgetMiB: 24 << 10}, LaunchOptions{}, "22.0"},
		{KindVideo, Instance{ReservedMiB: 3 << 10}, LaunchOptions{}, "1.5"},
		{KindVideo, Instance{}, LaunchOptions{}, ""},
		{KindSD, Instance{}, LaunchOptions{MaxVRAMMiB: room}, "30.7"},
		{KindSD, Instance{ReservedMiB: 3 << 10}, LaunchOptions{}, "3.0"},
	}
	for _, c := range cases {
		if got := sdMaxVRAM(c.kind, c.inst, c.opts); got != c.want {
			t.Errorf("%s %+v %+v: --max-vram %q, want %q", c.kind, c.inst, c.opts, got, c.want)
		}
	}
}

// A video set that can keep and continue videos (SetCanContinue) gets the
// folders of its four files as --model-dir and its work folders, but only
// on a build with DGL; other video sets start as before.
func TestLaunchSpecContinuableVideo(t *testing.T) {
	models := t.TempDir()
	set := continueTestSet()
	set.Complete = true
	for i, c := range set.Components {
		set.Components[i].Path = filepath.Join(models, strings.TrimPrefix(c.Path, "/models/gen-models/"))
	}
	ltx23 := set
	ltx23.Recipe = "ltx23-distilled"
	dgl := "--steps N\n  --dgl-dir DIR  Web UI script directory\n"
	old := "--steps N\n  --hires-upscalers-dir DIR\n"
	dirs := []string{
		filepath.Dir(set.Components[0].Path), // distilled/
		filepath.Dir(set.Components[1].Path), // text_encoders/
		filepath.Dir(set.Components[2].Path), // vae/ (both VAEs)
	}
	for _, tc := range []struct {
		name string
		set  ModelSet
		help string
		want []string
	}{
		{"LTX-2.5 on a DGL build", set, dgl, dirs},
		{"LTX-2.5 on an old build", set, old, nil},
		{"LTX-2.3 (not tested for continuing) on a DGL build", ltx23, dgl, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			data := t.TempDir()
			build := builder.BuildResult{ID: "sd-b", Profile: "rocm", BinaryPath: fakeSDServer(t, tc.help)}
			cfg, err := LaunchSpec(Instance{ID: "v", Port: 8090, ReservedMiB: 20480}, tc.set, build, "", data, LaunchOptions{})
			if err != nil {
				t.Fatal(err)
			}
			var got []string
			for i, a := range cfg.Args {
				if a == "--model-dir" && i+1 < len(cfg.Args) {
					got = append(got, cfg.Args[i+1])
				}
			}
			if !slices.Equal(got, tc.want) {
				t.Errorf("--model-dir = %q, want %q", got, tc.want)
			}
			_, err = os.Stat(filepath.Join(InstanceDir(data, "v"), "output"))
			if (tc.want != nil) != (err == nil) {
				t.Errorf("output folder made = %v, want %v", err == nil, tc.want != nil)
			}
		})
	}
}
