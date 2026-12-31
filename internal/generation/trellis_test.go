package generation

import (
	"errors"
	"path"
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
		"trellis2-4b-q8":  {9997159776, "5.9 GiB"},
		"trellis2-4b-f16": {16467590304, "6.4 GiB"},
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

// A trellis instance cannot run yet, and other kinds can.
func TestTrellisCannotRun(t *testing.T) {
	build := builder.BuildResult{ID: "trellis-main-6b9d57f-rocm", Profile: "rocm", BinaryPath: "/b/trellis-server"}
	_, err := LaunchSpec(Instance{ID: "goblin", Port: 8090}, trellisSet(t, "trellis2-4b-q8"), build, "127.0.0.1", t.TempDir(), LaunchOptions{})
	if !errors.Is(err, ErrTrellisCannotRun) {
		t.Errorf("launch = %v", err)
	}
	for _, e := range Catalog() {
		if err := e.Kind.CanRun(); (err != nil) != (e.Kind == KindTrellis) {
			t.Errorf("%s (%s): CanRun = %v", e.ID, e.Kind, err)
		}
	}
}
