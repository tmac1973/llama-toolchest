package generation

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"slices"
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

// The Details dialog shows the command and the config file.
func TestAudioCppDetails(t *testing.T) {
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
	for _, want := range []string{`"port": <port>`, `"host": "<listen address>"`, `"backend": "<hip, cuda, vulkan or metal, from the build>"`,
		`"family": "stable_audio"`, `"task": "gen"`, `"id": "stable-audio-3-small-sfx"`, `"lazy_load": false`, `"ui": false`, "/models/"} {
		if !strings.Contains(d.ConfigFile, want) {
			t.Errorf("config preview lacks %s:\n%s", want, d.ConfigFile)
		}
	}
}

// An audiocpp instance runs audiocpp_server with a config file toolchest
// writes: the instance's host and port, the build's backend, one model.
func TestAudioCppLaunchSpec(t *testing.T) {
	e, _ := LookupCatalog("moss-soundeffect-v2")
	set := ModelSet{ID: e.ID, Kind: KindAudioCpp, CatalogID: e.ID, Complete: true,
		Components: []Component{{Slot: AudioCppSlot, Path: "/models/moss.gguf"}}}
	for backend, want := range map[string]struct{ name, env string }{
		"rocm":   {"hip", "HIP_VISIBLE_DEVICES=1"},
		"cuda":   {"cuda", "CUDA_VISIBLE_DEVICES=1"},
		"vulkan": {"vulkan", "GGML_VK_VISIBLE_DEVICES="},
	} {
		dir := t.TempDir()
		inst := Instance{ID: "sfx", Port: 8090, GPU: 1, ExtraArgs: []string{"--threads", "4"}}
		build := builder.BuildResult{ID: "audiocpp-v0.9.8-" + backend, Profile: backend, BinaryPath: "/b/audiocpp_server"}
		cfg, err := LaunchSpec(inst, set, build, "127.0.0.1", dir, LaunchOptions{})
		if err != nil {
			t.Fatalf("%s: %v", backend, err)
		}
		path := filepath.Join(InstanceDir(dir, "sfx"), AudioCppConfigName)
		if got := strings.Join(cfg.Args, " "); got != "--config "+path+" --no-ui --threads 4" {
			t.Errorf("%s args = %q", backend, got)
		}
		if cfg.BinaryPath != "/b/audiocpp_server" || cfg.HealthURL != "http://127.0.0.1:8090/health" || cfg.Name != "audiocpp_server:sfx" {
			t.Errorf("%s: %+v", backend, cfg)
		}
		if !slices.ContainsFunc(cfg.Env, func(v string) bool { return strings.HasPrefix(v, want.env) }) {
			t.Errorf("%s env lacks %s: %v", backend, want.env, cfg.Env)
		}
		if slices.ContainsFunc(cfg.Env, func(v string) bool { return strings.HasPrefix(v, "GGML_CUDA_REUSE_BUFFERS") }) {
			t.Errorf("%s env has the sd-server buffer variable", backend)
		}
		raw, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		var got AudioCppServerConfig
		if err := json.Unmarshal(raw, &got); err != nil {
			t.Fatal(err)
		}
		wantCfg := AudioCppServerConfig{Host: "127.0.0.1", Port: 8090, Backend: want.name, MaxLoadedModels: 1,
			Models: []AudioCppServerModel{{ID: e.ID, Family: "moss_soundeffect", Path: "/models/moss.gguf", Task: "gen", Mode: "offline"}}}
		if !reflect.DeepEqual(got, wantCfg) {
			t.Errorf("%s config = %+v", backend, got)
		}
	}
	// A CPU build or a set that is not from the catalog cannot run.
	if _, err := LaunchSpec(Instance{ID: "sfx", Port: 8090}, set, builder.BuildResult{ID: "b", Profile: "cpu"}, "", t.TempDir(), LaunchOptions{}); err == nil {
		t.Error("cpu build accepted")
	}
	custom := set
	custom.CatalogID = ""
	if _, err := AudioCppConfig(custom, "rocm", "h", 1); err == nil {
		t.Error("custom set accepted")
	}
}
