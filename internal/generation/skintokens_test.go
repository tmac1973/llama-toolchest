package generation

import (
	"errors"
	"path"
	"slices"
	"strings"
	"testing"

	"github.com/tmac1973/llama-toolchest/internal/builder"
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
	for _, text := range []string{"15 to 33 seconds", "3.9 to 4.3 GiB", "Needs a skin-tokens.cpp build"} {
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

// The Details dialog shows the three files. It has no command yet.
func TestSkinTokensDetails(t *testing.T) {
	e, _ := LookupCatalog("skintokens-f16")
	d, err := DetailsForCatalog(e, "/models")
	if err != nil {
		t.Fatal(err)
	}
	if d.Program != "skintokens-cli" || len(d.Slots) != 3 || len(d.Flags) != 0 || len(d.FixedFlags) != 0 || d.Command != "" {
		t.Errorf("details = %+v", d)
	}
	for _, s := range d.Slots {
		if !s.Required || s.Label == s.Slot || !strings.HasSuffix(s.Path, "/F16/"+s.Slot+".gguf") {
			t.Errorf("slot = %+v", s)
		}
	}
}

// A rigging instance cannot run yet. The error says so, and not that the
// instance has no port.
func TestSkinTokensCannotRun(t *testing.T) {
	set := ModelSet{ID: "skintokens-f16", Kind: KindSkinTokens, Complete: true}
	build := builder.BuildResult{ID: "skintokens-43aac7b-rocm", Profile: "rocm", BinaryPath: "/b/skintokens-cli"}
	_, err := LaunchSpec(Instance{ID: "rig"}, set, build, "127.0.0.1", t.TempDir(), LaunchOptions{})
	if !errors.Is(err, ErrRigCannotRun) {
		t.Errorf("launch = %v", err)
	}
}
