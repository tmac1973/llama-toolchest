package generation

import (
	"errors"
	"strings"
	"testing"

	"github.com/tmac1973/llama-toolchest/internal/builder"
)

// The two sound-effect sets: one GGUF each, pinned to the tested revision
// of the audio.cpp GGUF repo, with the model facts later phases read.
func TestAudioCppCatalog(t *testing.T) {
	want := map[string]struct {
		family             string
		rate, channels     int
		whole, fullWindow  bool
		bytes              int64
		attribution, notes string
	}{
		"moss-soundeffect-v2":      {"moss_soundeffect", 48000, 1, false, true, 4001175520, "", "30 s"},
		"stable-audio-3-small-sfx": {"stable_audio", 44100, 2, true, false, 1683576512, "Powered by Stability AI", "USD 1M"},
	}
	for id, w := range want {
		e, ok := LookupCatalog(id)
		if !ok {
			t.Fatalf("%s is not in the catalog", id)
		}
		if e.Kind != KindAudioCpp || len(e.Components) != 1 || e.AudioCpp == nil {
			t.Fatalf("%s = %+v", id, e)
		}
		c := e.Components[0]
		if c.Slot != AudioCppSlot || c.Repo != AudioCppRepo || c.Revision != AudioCppRevision || c.Bytes != w.bytes ||
			!strings.HasSuffix(c.File, ".gguf") {
			t.Errorf("%s file = %+v", id, c)
		}
		m := *e.AudioCpp
		if m.Family != w.family || m.Task != AudioCppTaskSFX || m.SampleRate != w.rate || m.Channels != w.channels ||
			m.WholeSeconds != w.whole || m.FullWindow != w.fullWindow || m.MaxSeconds != 30 {
			t.Errorf("%s model = %+v", id, m)
		}
		if e.LicenseURL == "" || !strings.Contains(e.Notes, w.notes) {
			t.Errorf("%s license or notes: %q %q", id, e.LicenseURL, e.Notes)
		}
		if got := ""; e.Attribution != nil {
			got = e.Attribution.Text
			if got != w.attribution {
				t.Errorf("%s attribution = %q", id, got)
			}
		} else if w.attribution != "" {
			t.Errorf("%s has no attribution", id)
		}
	}
}

func TestAudioCppModelFor(t *testing.T) {
	set := ModelSet{ID: "sa3", Kind: KindAudioCpp, CatalogID: "stable-audio-3-small-sfx"}
	if m, ok := AudioCppModelFor(set); !ok || m.Family != "stable_audio" {
		t.Errorf("catalog set: %+v %v", m, ok)
	}
	for _, s := range []ModelSet{
		{ID: "custom", Kind: KindAudioCpp},
		{ID: "image", Kind: KindSD, CatalogID: "stable-audio-3-small-sfx"},
	} {
		if _, ok := AudioCppModelFor(s); ok {
			t.Errorf("%s has a model", s.ID)
		}
	}
}

// Stable Audio 3 asks for whole seconds (0xShug0/audio.cpp#1780); the
// clip is cut back to the length asked for later.
func TestAudioCppRequestSeconds(t *testing.T) {
	sa3 := AudioCppModel{WholeSeconds: true}
	for in, want := range map[float64]float64{0.1: 1, 1: 1, 1.0000000001: 1, 1.5: 2, 2: 2, 29.2: 30} {
		if got := sa3.RequestSeconds(in); got != want {
			t.Errorf("SA3 %g s → %g, want %g", in, got, want)
		}
	}
	if got := (AudioCppModel{}).RequestSeconds(1.5); got != 1.5 {
		t.Errorf("MOSS 1.5 s → %g", got)
	}
}

func TestAudioCppKindSwitches(t *testing.T) {
	comps := []Component{{Slot: AudioCppSlot}}
	if err := ValidateComponents(KindAudioCpp, "", comps); err != nil {
		t.Errorf("valid set refused: %v", err)
	}
	if err := ValidateComponents(KindAudioCpp, "", nil); err == nil || !strings.Contains(err.Error(), "an audio.cpp set needs") {
		t.Errorf("empty set: %v", err)
	}
	if got := KindSlots(KindAudioCpp, "").Required; len(got) != 1 || got[0] != AudioCppSlot {
		t.Errorf("slots = %v", got)
	}
	if !KindAudioCpp.UsesBuild() {
		t.Error("audio.cpp sets run a build")
	}
	if p, ok := builder.ProjectForKind(string(KindAudioCpp)); !ok || p.ID != builder.ProjectAudioCpp {
		t.Errorf("project = %+v %v", p, ok)
	}
	if env := sdServerEnv(KindAudioCpp, "rocm"); env != nil {
		t.Errorf("env = %v", env)
	}
}

// The Details dialog shows the command Phase 03 will run; starting one
// is refused until then.
func TestAudioCppDetailsAndLaunch(t *testing.T) {
	e, _ := LookupCatalog("stable-audio-3-small-sfx")
	d, err := DetailsForCatalog(e, "/models")
	if err != nil {
		t.Fatal(err)
	}
	if d.Program != "audiocpp_server" || d.Command != "audiocpp_server --config <instance folder>/server.json --no-ui" {
		t.Errorf("program %q, command %q", d.Program, d.Command)
	}
	for _, f := range d.FixedFlags {
		if f.Reason == "" {
			t.Errorf("%s has no reason", f.Flag)
		}
	}
	set := ModelSet{ID: e.ID, Kind: KindAudioCpp, CatalogID: e.ID, Complete: true}
	_, err = LaunchSpec(Instance{ID: "sfx", Port: 8090}, set, builder.BuildResult{ID: "audiocpp-v0.9.8-rocm", Profile: "rocm"}, "", t.TempDir(), LaunchOptions{})
	if !errors.Is(err, ErrAudioCppNotYet) {
		t.Errorf("launch = %v", err)
	}
}
