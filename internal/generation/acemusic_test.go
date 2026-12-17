package generation

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/tmac1973/llama-toolchest/internal/builder"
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

// An ACE Music instance cannot be launched yet.
func TestAceMusicLaunchRefused(t *testing.T) {
	set := ModelSet{ID: "acemusic-v1-flash", Kind: KindAceMusic, Complete: true}
	_, err := LaunchSpec(Instance{ID: "m", Port: 8090}, set, builder.BuildResult{}, "", t.TempDir(), LaunchOptions{})
	if !errors.Is(err, ErrAceMusicNotYet) {
		t.Errorf("LaunchSpec = %v, want ErrAceMusicNotYet", err)
	}
	d, err := DetailsForSet(set, t.TempDir())
	if err != nil || d.Program != "acemusic serve" || d.Command == "" {
		t.Errorf("details = %+v, %v", d, err)
	}
}
