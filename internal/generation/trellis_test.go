package generation

import (
	"bytes"
	"image/png"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/tmac1973/llama-toolchest/internal/builder"
)

// trellisSet is a complete set of a trellis catalog entry, with its files
// where the downloader saves them.
func trellisSet(t *testing.T, id string) ModelSet {
	t.Helper()
	e, ok := LookupCatalog(id)
	if !ok {
		t.Fatalf("%s is not in the catalog", id)
	}
	set := ModelSet{ID: e.ID, Name: e.Name, Kind: e.Kind, CatalogID: e.ID, Complete: true}
	d, err := DetailsForCatalog(e, "/models")
	if err != nil {
		t.Fatal(err)
	}
	for i, c := range e.Components {
		c.Path = d.Slots[i].Path
		set.Components = append(set.Components, c)
	}
	return set
}

// Both sets are the ten files trellis-server looks for, by their fixed
// names, pinned to the tested revision.
func TestTrellisCatalog(t *testing.T) {
	want := map[string]struct {
		bytes int64
		vram  string
	}{
		"trellis2-4b-q8":  {9997159776, "4.8 to 5.6 GiB"},
		"trellis2-4b-f16": {16467590304, "6.2 GiB"},
	}
	var ids []string
	for _, e := range Catalog() {
		if e.Kind != KindTrellis {
			continue
		}
		ids = append(ids, e.ID)
		var total int64
		var slots []string
		for _, c := range e.Components {
			slots = append(slots, c.Slot)
			total += c.Bytes
			if c.Repo != TrellisRepo || c.Revision != TrellisRevision || path.Base(c.File) != c.Slot+".gguf" || c.Bytes == 0 {
				t.Errorf("%s file = %+v", e.ID, c)
			}
		}
		if !slices.Equal(slots, TrellisSlots) || len(slots) != 10 {
			t.Errorf("%s slots = %v", e.ID, slots)
		}
		w := want[e.ID]
		if total != w.bytes {
			t.Errorf("%s has %d bytes, want %d", e.ID, total, w.bytes)
		}
		if e.LicenseURL != DINOv3LicenseURL || !strings.Contains(e.License, "DINOv3") {
			t.Errorf("%s license = %q %q", e.ID, e.License, e.LicenseURL)
		}
		for _, text := range []string{w.vram, "Needs a trellis.cpp build", "weapons"} {
			if !strings.Contains(e.Notes, text) {
				t.Errorf("%s notes lack %q: %s", e.ID, text, e.Notes)
			}
		}
	}
	if !slices.Equal(ids, []string{"trellis2-4b-q8", "trellis2-4b-f16"}) {
		t.Errorf("trellis sets = %v, want the smaller one first", ids)
	}
}

// The two files that are the same in both sets are saved once; the others
// do not overwrite each other.
func TestTrellisSetsShareTwoFiles(t *testing.T) {
	q8, f16 := trellisSet(t, "trellis2-4b-q8"), trellisSet(t, "trellis2-4b-f16")
	var shared []string
	for i, c := range q8.Components {
		o := f16.Components[i]
		if c.Path != o.Path {
			continue
		}
		shared = append(shared, c.Slot)
		if c.Bytes != o.Bytes {
			t.Errorf("%s: one file, but %d and %d bytes", c.Slot, c.Bytes, o.Bytes)
		}
	}
	if !slices.Equal(shared, []string{"birefnet", "ss_dec"}) {
		t.Errorf("shared files = %v", shared)
	}
}

func TestTrellisKindSwitches(t *testing.T) {
	var comps []Component
	for _, slot := range TrellisSlots {
		comps = append(comps, Component{Slot: slot})
		if SlotLabels[slot] == "" {
			t.Errorf("slot %s has no label", slot)
		}
	}
	if err := ValidateComponents(KindTrellis, "", comps); err != nil {
		t.Errorf("valid set refused: %v", err)
	}
	if err := ValidateComponents(KindTrellis, "", comps[1:]); err == nil || err.Error() != `a TRELLIS.2 set needs a "birefnet" file` {
		t.Errorf("set without birefnet: %v", err)
	}
	if got := KindSlots(KindTrellis, "").Required; !slices.Equal(got, TrellisSlots) {
		t.Errorf("slots = %v", got)
	}
	if !KindTrellis.UsesBuild() {
		t.Error("trellis sets run a build")
	}
	if p, ok := builder.ProjectForKind(string(KindTrellis)); !ok || p.ID != builder.ProjectTrellis {
		t.Errorf("project = %+v %v", p, ok)
	}
	for _, backend := range []string{"rocm", "cuda"} {
		if env := sdServerEnv(KindTrellis, backend); env != nil {
			t.Errorf("%s env = %v", backend, env)
		}
	}
}

// The Details dialog shows the ten files and the command, with reasons
// that are about trellis-server, not ace-server.
func TestTrellisDetails(t *testing.T) {
	e, _ := LookupCatalog("trellis2-4b-q8")
	d, err := DetailsForCatalog(e, "/models")
	if err != nil {
		t.Fatal(err)
	}
	if d.Program != "trellis-server" || len(d.Slots) != 10 || len(d.Flags) != 0 || d.ConfigFile != "" {
		t.Errorf("details = %+v", d)
	}
	if want := "trellis-server --host <listen address> --port <port> --models <instance folder>/models --gpu 0 --require-gpu"; d.Command != want {
		t.Errorf("command = %s, want %s", d.Command, want)
	}
	for _, f := range d.FixedFlags {
		if f.Reason == "" || strings.Contains(f.Reason, "ace-server") {
			t.Errorf("%s reason = %q", f.Flag, f.Reason)
		}
	}
	for _, s := range d.Slots {
		if !s.Required || s.Label == s.Slot {
			t.Errorf("slot = %+v", s)
		}
	}
}

// The command, the links to the set's files, the GPU, and a temporary
// folder that is the instance's own and empty at each start.
func TestTrellisLaunchSpec(t *testing.T) {
	outer, dir := t.TempDir(), t.TempDir()
	t.Setenv("TMPDIR", outer)
	set := trellisSet(t, "trellis2-4b-q8")
	inst := Instance{ID: "goblin", Port: 8090, GPU: 1, ExtraArgs: []string{"--threads", "8"}}
	home := InstanceDir(dir, inst.ID)
	old := filepath.Join(home, "tmp", "trellis-req-0.png")
	if err := os.MkdirAll(filepath.Dir(old), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(old, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}

	for profile, gpuVar := range map[string]string{"rocm": "HIP_VISIBLE_DEVICES", "cuda": "CUDA_VISIBLE_DEVICES", "vulkan": "GGML_VK_VISIBLE_DEVICES"} {
		build := builder.BuildResult{ID: "trellis-main-6b9d57f-" + profile, Profile: profile, BinaryPath: "/b/trellis-server"}
		cfg, err := LaunchSpec(inst, set, build, "127.0.0.1", dir, LaunchOptions{MaxVRAMMiB: 9000})
		if err != nil {
			t.Fatalf("%s: %v", profile, err)
		}
		want := []string{"--host", "127.0.0.1", "--port", "8090", "--models", filepath.Join(home, "models"), "--gpu", "0", "--require-gpu", "--threads", "8"}
		if !slices.Equal(cfg.Args, want) {
			t.Errorf("%s args = %v, want %v", profile, cfg.Args, want)
		}
		if cfg.Name != "trellis-server:goblin" || cfg.HealthURL != inst.BaseURL()+"/health" || cfg.WorkDir != home {
			t.Errorf("%s: name %q, health %q, folder %q", profile, cfg.Name, cfg.HealthURL, cfg.WorkDir)
		}
		if got, _ := envValue(cfg.Env, gpuVar); got != "1" {
			t.Errorf("%s: %s = %q, want the instance's GPU", profile, gpuVar, got)
		}
		if got, n := envValue(cfg.Env, "TMPDIR"); got != filepath.Join(home, "tmp") || n != 1 {
			t.Errorf("%s: TMPDIR = %q, want the instance's own folder, not %s", profile, got, outer)
		}
		if got, n := envValue(cfg.Env, "GGML_CUDA_REUSE_BUFFERS"); n != 0 {
			t.Errorf("%s: sd-server's variable is set to %q", profile, got)
		}
	}
	if left, err := os.ReadDir(filepath.Join(home, "tmp")); err != nil || len(left) != 0 {
		t.Errorf("the temporary folder holds %v, %v; want it empty", left, err)
	}
	links, err := os.ReadDir(filepath.Join(home, "models"))
	if err != nil || len(links) != len(TrellisSlots) {
		t.Fatalf("model folder = %v, %v", links, err)
	}
	for i, slot := range TrellisSlots {
		if to, err := os.Readlink(filepath.Join(home, "models", slot+".gguf")); err != nil || to != set.Components[i].Path {
			t.Errorf("%s links to %q, %v; want %q", slot, to, err, set.Components[i].Path)
		}
	}
}

// Two servers with one temporary folder return each other's models.
func TestTrellisInstancesHaveTheirOwnTempFolder(t *testing.T) {
	dir := t.TempDir()
	build := builder.BuildResult{ID: "trellis-main-6b9d57f-rocm", Profile: "rocm", BinaryPath: "/b/trellis-server"}
	seen := map[string]bool{}
	for _, id := range []string{"one", "two"} {
		cfg, err := LaunchSpec(Instance{ID: id, Port: 8090}, trellisSet(t, "trellis2-4b-q8"), build, "127.0.0.1", dir, LaunchOptions{})
		if err != nil {
			t.Fatal(err)
		}
		tmp, _ := envValue(cfg.Env, "TMPDIR")
		seen[tmp] = true
	}
	if len(seen) != 2 || seen[""] {
		t.Errorf("temporary folders = %v, want two", seen)
	}
}

// The peaks of the field test (2026-12-31), and the most that a job of a
// solid object needed on the same card.
func TestSuggestTrellisReservation(t *testing.T) {
	for _, c := range []struct{ peak, resolution, solid, want int }{
		{2504, 512, 5017, 5120},   // R9700
		{2470, 512, 4584, 5120},   // RTX 5080
		{4898, 1024, 9580, 10240}, // RTX 5080
		{5762, 1024, 0, 11776},    // R9700
		{8086, 1536, 0, 11776},    // R9700
		{7906, 1536, 0, 11264},    // RTX 5080
	} {
		got := SuggestTrellisReservation(c.peak, c.resolution)
		if got != c.want || got < c.solid {
			t.Errorf("%d MiB at %d: %d, want %d and at least %d", c.peak, c.resolution, got, c.want, c.solid)
		}
	}
}

func TestTrellisLimit(t *testing.T) {
	for name, c := range map[string]struct {
		inst     Instance
		want     int
		measured bool
	}{
		"new":                       {Instance{}, 512, false},
		"reservation set by hand":   {Instance{ReservedMiB: 20000}, 512, false},
		"measured":                  {Instance{ReservedMiB: 6656, MeasuredSuggestedMiB: 6656, MeasuredResolution: 1024}, 1024, true},
		"raised after measuring":    {Instance{ReservedMiB: 9000, MeasuredSuggestedMiB: 6656, MeasuredResolution: 1024}, 1024, true},
		"rounded to 13.2 GiB":       {Instance{ReservedMiB: 13517, MeasuredSuggestedMiB: 13550, MeasuredResolution: 1536}, 1536, true},
		"a step of 0.1 GiB lower":   {Instance{ReservedMiB: 13414, MeasuredSuggestedMiB: 13517, MeasuredResolution: 1536}, 512, false},
		"lowered below the measure": {Instance{ReservedMiB: 6144, MeasuredSuggestedMiB: 6656, MeasuredResolution: 1024}, 512, false},
	} {
		if got, measured := TrellisLimit(c.inst); got != c.want || measured != c.measured {
			t.Errorf("%s: %d, %v; want %d, %v", name, got, measured, c.want, c.measured)
		}
	}
}

func TestTrellisDetail(t *testing.T) {
	for res, want := range map[int][2]int{512: {150_000, 1024}, 1024: {300_000, 2048}, 1536: {300_000, 2048}} {
		if faces, atlas := TrellisDetail(res); faces != want[0] || atlas != want[1] {
			t.Errorf("%d: %d faces, texture %d", res, faces, atlas)
		}
	}
	cfg, err := png.DecodeConfig(bytes.NewReader(TrellisMeasureImage))
	if err != nil || cfg.Width != 512 || cfg.Height != 512 {
		t.Errorf("test picture = %+v, %v", cfg, err)
	}
}
