package generation

import (
	"errors"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/tmac1973/llama-toolchest/internal/builder"
	"github.com/tmac1973/llama-toolchest/internal/glb"
	"github.com/tmac1973/llama-toolchest/internal/monitor"
)

// The set is the three files skintokens-cli looks for, by their fixed
// names, pinned to the tested revision.
func TestSkinTokensCatalog(t *testing.T) {
	e, ok := LookupCatalog("skintokens-f16")
	if !ok {
		t.Fatal("skintokens-f16 is not in the catalog")
	}
	if e.Kind != KindSkinTokens || e.TotalBytes() != 1250390624 || e.License != "MIT" || e.LicenseURL != "https://huggingface.co/"+SkinTokensRepo {
		t.Errorf("entry = %+v, %d bytes", e, e.TotalBytes())
	}
	var slots []string
	for _, c := range e.Components {
		slots = append(slots, c.Slot)
		if c.Repo != SkinTokensRepo || c.Revision != "2c55d38ffe01871c6956103926cc4a40bd7acc8a" ||
			path.Dir(c.File) != "F16" || path.Base(c.File) != c.Slot+".gguf" || c.Bytes == 0 {
			t.Errorf("file = %+v", c)
		}
	}
	if !slices.Equal(slots, []string{"mesh-encoder", "skin-vae", "tokenrig"}) || !slices.Equal(slots, SkinTokensSlots) {
		t.Errorf("slots = %v", slots)
	}
	for _, text := range []string{"12 to 42 seconds", "6 to 21 seconds", "needs 5.5 GiB of VRAM", "Needs a skin-tokens.cpp build"} {
		if !strings.Contains(e.Notes, text) {
			t.Errorf("notes lack %q: %s", text, e.Notes)
		}
	}
	all := Catalog()
	at := slices.IndexFunc(all, func(e CatalogEntry) bool { return e.Kind == KindSkinTokens })
	if at < 1 || all[at-1].Kind != KindTrellis {
		t.Errorf("the set is entry %d of the catalog, want it after the TRELLIS.2 sets", at)
	}
}

func TestSkinTokensKindSwitches(t *testing.T) {
	var comps []Component
	for _, slot := range SkinTokensSlots {
		comps = append(comps, Component{Slot: slot})
	}
	if err := ValidateComponents(KindSkinTokens, "", comps); err != nil {
		t.Errorf("valid set refused: %v", err)
	}
	if err := ValidateComponents(KindSkinTokens, "", comps[1:]); err == nil || err.Error() != `a SkinTokens set needs a "mesh-encoder" file` {
		t.Errorf("set without mesh-encoder: %v", err)
	}
	if got := KindSlots(KindSkinTokens, "").Required; !slices.Equal(got, SkinTokensSlots) {
		t.Errorf("slots = %v", got)
	}
	if !KindSkinTokens.UsesBuild() {
		t.Error("skintokens sets run a build")
	}
	if p, ok := builder.ProjectForKind(string(KindSkinTokens)); !ok || p.ID != builder.ProjectSkinTokens {
		t.Errorf("project = %+v %v", p, ok)
	}
	for _, backend := range []string{"rocm", "cuda"} {
		if env := sdServerEnv(KindSkinTokens, backend); env != nil {
			t.Errorf("%s env = %v", backend, env)
		}
	}
	for _, e := range Catalog() {
		if e.Kind.PerJob() != (e.Kind == KindSkinTokens) {
			t.Errorf("%s (%s): PerJob = %v", e.ID, e.Kind, e.Kind.PerJob())
		}
	}
}

// The Details dialog shows the three files and the command of a run, and
// says why it has each flag.
func TestSkinTokensDetails(t *testing.T) {
	e, _ := LookupCatalog("skintokens-f16")
	d, err := DetailsForCatalog(e, "/models")
	if err != nil {
		t.Fatal(err)
	}
	if d.Program != "skintokens-cli" || len(d.Slots) != 3 || len(d.Flags) != 0 {
		t.Errorf("details = %+v", d)
	}
	for _, s := range d.Slots {
		if !s.Required || s.Label == s.Slot || !strings.HasSuffix(s.Path, "/F16/"+s.Slot+".gguf") {
			t.Errorf("slot = %+v", s)
		}
	}
	if want := "skintokens-cli rig <instance folder>/models <input> <output> --device auto --beams 4 --seed <seed>"; d.Command != want {
		t.Errorf("command = %q, want %q", d.Command, want)
	}
	var flags []string
	for _, f := range d.FixedFlags {
		flags = append(flags, f.Flag+" "+f.Value)
		if f.Reason == "" {
			t.Errorf("%s has no reason", f.Flag)
		}
	}
	if !slices.Equal(flags, []string{"--device auto", "--beams 4", "--seed <seed>"}) {
		t.Errorf("flags = %q", flags)
	}
}

// skinTokensLaunch returns a complete set whose files are on disk, and a
// build of a profile.
func skinTokensLaunch(t *testing.T, profile string) (ModelSet, builder.BuildResult) {
	t.Helper()
	dir := t.TempDir()
	set := ModelSet{ID: "skintokens-f16", Kind: KindSkinTokens, CatalogID: "skintokens-f16", Complete: true}
	for _, slot := range SkinTokensSlots {
		file := filepath.Join(dir, slot+".gguf")
		if err := os.WriteFile(file, []byte(slot), 0o644); err != nil {
			t.Fatal(err)
		}
		set.Components = append(set.Components, Component{Slot: slot, Path: file})
	}
	return set, builder.BuildResult{ID: "skintokens-43aac7b-" + profile, Profile: profile, BinaryPath: "/b/skintokens-cli"}
}

// A run gets the links to the three files, the input, the output and the
// seed, and sees only its own GPU. It has no port and no health check.
func TestSkinTokensLaunchSpec(t *testing.T) {
	gpus := []monitor.GPUInfo{{Index: 0, PCIAddress: "0000:03:00.0"}, {Index: 1, PCIAddress: "0000:07:00.0"}}
	opts := LaunchOptions{
		GPUs: gpus,
		VulkanDevices: func([]string) ([]monitor.VulkanDevice, error) {
			return []monitor.VulkanDevice{{Index: 0, PCIAddress: "0000:07:00.0"}, {Index: 1, PCIAddress: "0000:03:00.0"}}, nil
		},
		Rig: &RigRun{Input: "/run/in.glb", Output: "/run/out.glb", Seed: 7},
	}
	for profile, device := range map[string]string{
		"rocm": "HIP_VISIBLE_DEVICES=1", "cuda": "CUDA_VISIBLE_DEVICES=1", "vulkan": monitor.VulkanDevicesEnv + "=0",
	} {
		t.Run(profile, func(t *testing.T) {
			t.Setenv("HIP_VISIBLE_DEVICES", "5")
			t.Setenv("CUDA_VISIBLE_DEVICES", "5")
			set, build := skinTokensLaunch(t, profile)
			data := t.TempDir()
			cfg, err := LaunchSpec(Instance{ID: "rig", GPU: 1}, set, build, "", data, opts)
			if err != nil {
				t.Fatal(err)
			}
			models := filepath.Join(data, "gen-instances", "rig", "models")
			want := []string{"rig", models, "/run/in.glb", "/run/out.glb", "--device", "auto", "--beams", "4", "--seed", "7"}
			if cfg.BinaryPath != build.BinaryPath || !slices.Equal(cfg.Args, want) {
				t.Errorf("command = %s %q, want %q", cfg.BinaryPath, cfg.Args, want)
			}
			if !slices.Contains(cfg.Env, device) {
				t.Errorf("environment lacks %s", device)
			}
			if !cfg.OneShot || cfg.HealthURL != "" || cfg.StopTimeout != 3*time.Second || cfg.Name != "skintokens-cli:rig" {
				t.Errorf("config = %+v", cfg)
			}
			for _, c := range set.Components {
				if got, err := os.Readlink(filepath.Join(models, c.Slot+".gguf")); err != nil || got != c.Path {
					t.Errorf("%s: link to %q, %v", c.Slot, got, err)
				}
			}
			if left, _ := os.ReadDir(models); len(left) != 3 {
				t.Errorf("%d files in the models folder", len(left))
			}
		})
	}
}

// Without a model to rig there is nothing to start, and the error does not
// say that the instance has no port.
func TestSkinTokensNeedsARun(t *testing.T) {
	set, build := skinTokensLaunch(t, "rocm")
	if _, err := LaunchSpec(Instance{ID: "rig"}, set, build, "", t.TempDir(), LaunchOptions{}); !errors.Is(err, ErrRigNoStart) {
		t.Errorf("launch = %v", err)
	}
}

func TestSuggestSkinTokensReservation(t *testing.T) {
	// The peaks that Measure and the hand test saw, 3.7 to 4.3 GiB, are all
	// below what the engine needs for a moment at its start.
	for peak, want := range map[int]int{3765: 5632, 4403: 5632, 4608: 5632, 4609: 6144} {
		if got := SuggestSkinTokensReservation(peak); got != want {
			t.Errorf("peak %d: %d MiB, want %d", peak, got, want)
		}
	}
}

// Measure's model is the reduced golem: positions and triangles only, and a
// file that the jobs' own checks accept.
func TestSkinTokensMeasureMesh(t *testing.T) {
	mesh, err := glb.ParseMesh(SkinTokensMeasureMesh)
	if err != nil {
		t.Fatal(err)
	}
	if n := len(SkinTokensMeasureMesh); n > 600_000 {
		t.Errorf("%d bytes", n)
	}
	info, err := glb.Read(SkinTokensMeasureMesh)
	if err != nil {
		t.Fatal(err)
	}
	if info.Triangles != 25_000 || info.Vertices != 32_928 {
		t.Errorf("the mesh has %+v", info)
	}
	if len(mesh.EngineFile()) == 0 {
		t.Error("no file for the engine")
	}
}
