package managed

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/tmac1973/llama-toolchest/internal/radiance"
)

func TestNewPlace(t *testing.T) {
	p := NewPlace(radiance.Placement{Mode: radiance.PlaceContainer, Network: "net"})
	if p.User != "1000:1000" || p.OwnerUID != 1000 || p.OwnerGID != 1000 || p.Network != "net" {
		t.Errorf("container install: %+v", p)
	}
	spec := p.LimitedSpec("one", "image:1")
	if spec.Name != "one" || spec.Image != "image:1" || spec.User != p.User {
		t.Errorf("container %+v", spec)
	}
	if !spec.ReadOnlyRootfs || !slices.Equal(spec.CapDrop, []string{"ALL"}) || spec.PidsLimit != 2048 ||
		!slices.Equal(spec.SecurityOpt, []string{"no-new-privileges"}) {
		t.Errorf("the container has more rights than it needs: %+v", spec)
	}
}

// Two engines may have an instance with the same name.
func TestFoldersOfTwoEngines(t *testing.T) {
	data := t.TempDir()
	one, two := Folders("one"), Folders("two")
	for _, f := range []Folders{one, two} {
		if err := WriteFolder(f.Dir(data, "main"), map[string][]byte{"engine": []byte(f)}, -1, -1); err != nil {
			t.Fatal(err)
		}
	}
	if err := one.MoveDir(data, "main", "big"); err != nil {
		t.Fatal(err)
	}
	if err := one.MoveDir(data, "never-ran", "other"); err != nil {
		t.Errorf("an instance without a folder: %v", err)
	}
	for _, want := range []string{"one/big/engine", "two/main/engine"} {
		if fi, err := os.Stat(filepath.Join(data, want)); err != nil || fi.Mode().Perm() != 0o600 {
			t.Errorf("%s: %v, %v", want, fi, err)
		}
	}
	if err := WriteFolder(one.Dir(data, "main"), nil, -1, -1); err != nil {
		t.Fatal(err)
	}
	if err := one.MoveDir(data, "big", "main"); err == nil || !strings.Contains(err.Error(), "exists already") {
		t.Errorf("a move onto another folder: %v", err)
	}
	if err := one.RemoveDir(data, "main"); err != nil {
		t.Error(err)
	}
	if _, err := os.Stat(two.Dir(data, "main")); err != nil {
		t.Errorf("the other engine's folder: %v", err)
	}
	for _, id := range []string{"", ".", "..", "../two/main", "a/b"} {
		if err := one.RemoveDir(data, id); err == nil {
			t.Errorf("removed the folder of %q", id)
		}
		if err := one.MoveDir(data, "big", id); err == nil {
			t.Errorf("moved a folder to %q", id)
		}
	}
}

// Strata's tags have the build after the version, and other tags beside
// them.
func TestReleasesWithSuffix(t *testing.T) {
	cuda := Releases{Repo: "ghcr.io/x/strata", Suffix: "-cuda13"}
	tags := []string{"0.2.9-cuda13", "latest-cuda13", "0.2.44-cuda13", "0.2.45-rocm-gfx120x", "0.2.46",
		"0.2.23-inkling0.1.71-cuda13", "0.2.44-cuda13", "0.2.44-rc1-cuda13", "-cuda13"}
	if got := cuda.Versions(tags); !slices.Equal(got, []string{"0.2.44-cuda13", "0.2.9-cuda13"}) {
		t.Errorf("versions = %v", got)
	}
	for image, want := range map[string]string{
		"ghcr.io/x/strata:0.2.9-cuda13":       "0.2.44-cuda13",
		"ghcr.io/x/strata:0.2.44-cuda13":      "",
		"ghcr.io/x/strata:0.2.9-rocm-gfx120x": "",
		"ghcr.io/x/strata:0.2.9":              "",
		"ghcr.io/y/strata:0.2.9-cuda13":       "",
	} {
		if got := cuda.NewerVersion(image, tags); got != want {
			t.Errorf("newer than %s: %q, want %q", image, got, want)
		}
	}
	if got := cuda.Number("0.2.44-cuda13"); got != "0.2.44" {
		t.Errorf("number = %s", got)
	}
	plain := Releases{Repo: "ghcr.io/x/strata"}
	if got := plain.Versions(tags); !slices.Equal(got, []string{"0.2.46"}) {
		t.Errorf("versions without a suffix = %v", got)
	}
	if got := plain.Image("0.2.46"); plain.ImageVersion(got) != "0.2.46" {
		t.Errorf("image of 0.2.46 = %s", got)
	}
}
