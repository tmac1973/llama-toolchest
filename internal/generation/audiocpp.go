package generation

import (
	"encoding/json"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"strings"
)

// audio.cpp (github.com/0xShug0/audio.cpp) runs many audio models behind
// one server, audiocpp_server. Each audiocpp set is one model: a single
// GGUF file in the AudioCppSlot slot. Which audio.cpp model family the
// file is, and what toolchest may ask of it, come from the set's catalog
// entry (AudioCppModel); there are no custom audiocpp sets.

// AudioCppSlot is the one slot of an audiocpp set: the model's GGUF.
const AudioCppSlot = "model"

// The audio.cpp project's GGUF packages, pinned to the revision tested on
// issue #955 (2026-12-16).
const (
	AudioCppRepo     = "audio-cpp/audio.cpp-gguf"
	AudioCppRevision = "6cfb9fb92f11caa4c99665eff95f9ed44daad818"
)

// AudioCppModel is what toolchest knows about an audiocpp set's model.
type AudioCppModel struct {
	// Family is the audio.cpp model family (its --family / config
	// "family"), e.g. "moss_soundeffect".
	Family string `json:"family"`
	// Task is the toolchest job type the set serves: "sfx" for sound
	// effects. audio.cpp itself runs them as its "gen" task.
	Task string `json:"task"`
	// SampleRate and Channels describe the WAV the model writes.
	SampleRate int `json:"sample_rate"`
	Channels   int `json:"channels"`
	// MinSeconds and MaxSeconds bound a request's length.
	MinSeconds float64 `json:"min_seconds"`
	MaxSeconds float64 `json:"max_seconds"`
	// WholeSeconds asks for a whole number of seconds and cuts the result
	// to the length asked for. Stable Audio 3 makes full-scale noise for
	// short fractional lengths (0xShug0/audio.cpp#1780): its seconds_total
	// conditioner was trained on whole seconds only.
	WholeSeconds bool `json:"whole_seconds,omitempty"`
	// FullWindow is true when every take works on the whole MaxSeconds
	// window, however short the sound asked for: MOSS-SoundEffect does,
	// so a 1-second take costs as much as a 30-second one.
	FullWindow bool `json:"full_window,omitempty"`
	// StepsOption is the model's request option for its step count, and
	// DefaultSteps and DefaultGuidance the model's own defaults for steps
	// and guidance_scale (audio.cpp v0.9.8).
	StepsOption     string  `json:"steps_option"`
	DefaultSteps    int     `json:"default_steps"`
	DefaultGuidance float64 `json:"default_guidance"`
}

// AudioCppConfigName is the file name of the audiocpp_server config that
// toolchest writes in each audiocpp instance's folder.
const AudioCppConfigName = "server.json"

// AudioCppTaskSFX is the Task of a sound-effect set.
const AudioCppTaskSFX = "sfx"

// RequestSeconds is the length to ask audio.cpp for, for a clip of
// seconds: the next whole second for a WholeSeconds model, otherwise the
// length itself.
func (m AudioCppModel) RequestSeconds(seconds float64) float64 {
	if m.WholeSeconds {
		return math.Ceil(seconds - 1e-9)
	}
	return seconds
}

// AudioCppModelFor returns the model of an audiocpp set, from its catalog
// entry. ok is false for a set that is not a catalog audiocpp set.
func AudioCppModelFor(set ModelSet) (AudioCppModel, bool) {
	if set.Kind != KindAudioCpp {
		return AudioCppModel{}, false
	}
	e, ok := set.catalogEntry()
	if !ok || e.AudioCpp == nil {
		return AudioCppModel{}, false
	}
	return *e.AudioCpp, true
}

// StabilityLicenseURL is the Stability AI Community License text that
// comes with the Stable Audio 3 Small-SFX weights. Commercial users
// register at https://stability.ai/community-license.
const StabilityLicenseURL = "https://huggingface.co/stabilityai/stable-audio-3-small-sfx/blob/main/LICENSE.md"

// audioCppEntries are the audiocpp catalog sets.
func audioCppEntries() []CatalogEntry {
	return []CatalogEntry{
		{
			ID:   "moss-soundeffect-v2",
			Name: "MOSS-SoundEffect v2",
			Kind: KindAudioCpp,
			Components: []Component{{
				Slot: AudioCppSlot, Repo: AudioCppRepo, Revision: AudioCppRevision,
				File: "MOSS-SoundEffect-v2-GGUF/moss-soundeffect-v2-q8_0.gguf", Bytes: 4001175520,
			}},
			AudioCpp: &AudioCppModel{Family: "moss_soundeffect", Task: AudioCppTaskSFX,
				SampleRate: 48000, Channels: 1, MinSeconds: 0.1, MaxSeconds: 30, FullWindow: true,
				StepsOption: "num_steps", DefaultSteps: 100, DefaultGuidance: 4},
			License:    "Apache-2.0",
			LicenseURL: "https://huggingface.co/OpenMOSS-Team/MOSS-SoundEffect-v2.0",
			Notes: "Sound effects from a prompt in English or Chinese: 48 kHz mono, up to 30 s. " +
				"Every take works on the full 30-second window, so each takes about 30 s on a Radeon AI PRO R9700 " +
				"and 37 s on an RTX A4000, however short it is, with a peak of about 5.5 GiB of VRAM. Needs an audio.cpp build.",
		},
		{
			ID:   "stable-audio-3-small-sfx",
			Name: "Stable Audio 3 Small-SFX",
			Kind: KindAudioCpp,
			Components: []Component{{
				Slot: AudioCppSlot, Repo: AudioCppRepo, Revision: AudioCppRevision,
				File: "Stable-Audio-3-Small-SFX-GGUF/stable-audio-3-small-sfx-q8_0.gguf", Bytes: 1683576512,
			}},
			AudioCpp: &AudioCppModel{Family: "stable_audio", Task: AudioCppTaskSFX,
				SampleRate: 44100, Channels: 2, MinSeconds: 0.1, MaxSeconds: 30, WholeSeconds: true,
				StepsOption: "num_inference_steps", DefaultSteps: 8, DefaultGuidance: 1},
			License:    "Stability AI Community License",
			LicenseURL: StabilityLicenseURL,
			// Section IV.a of the license: "Powered by Stability AI" shown
			// prominently wherever the model is offered.
			Attribution: &Attribution{Text: "Powered by Stability AI", URL: "https://stability.ai/"},
			Notes: "Sound effects from an English prompt: foley, hits and textures, 44.1 kHz stereo, up to 30 s. " +
				"Fast: about 0.2 s per take once loaded, with a peak of about 1.6 GiB of VRAM. Needs an audio.cpp build. " +
				"Free for commercial use below USD 1M yearly revenue; commercial users must register with Stability AI.",
		},
	}
}

// audioCppBackends maps a build profile's backend to audiocpp_server's
// "backend" value.
var audioCppBackends = map[string]string{"rocm": "hip", "cuda": "cuda", "vulkan": "vulkan", "metal": "metal"}

// AudioCppServerConfig is the audiocpp_server config file toolchest
// writes for an instance (app/server/config.cpp in audio.cpp v0.9.8).
type AudioCppServerConfig struct {
	Host    string `json:"host"`
	Port    int    `json:"port"`
	Backend string `json:"backend"`
	// Device is the GPU index the server sees. The device variable
	// (deviceEnvVar) leaves it only the instance's GPU, so it is 0.
	Device int `json:"device"`
	// LazyLoad false loads the model before the server listens, so the
	// health check passes only once the model is ready, and the first take
	// is not slow.
	LazyLoad        bool `json:"lazy_load"`
	MaxLoadedModels int  `json:"max_loaded_models"`
	// UI is false: the server's own page would skip toolchest's fixes.
	UI     bool                  `json:"ui"`
	Models []AudioCppServerModel `json:"models"`
}

// AudioCppServerModel is one model of an audiocpp_server config.
type AudioCppServerModel struct {
	ID     string `json:"id"`
	Family string `json:"family"`
	Path   string `json:"path"`
	// Task is audio.cpp's task: "gen" for sound effects.
	Task string `json:"task"`
	Mode string `json:"mode"`
}

// audioCppTasks maps a toolchest task to audio.cpp's.
var audioCppTasks = map[string]string{AudioCppTaskSFX: "gen"}

// AudioCppConfig returns the audiocpp_server config of an instance of an
// audiocpp set, on a build with the given profile backend. The model's id
// is the set's ID, which requests name.
func AudioCppConfig(set ModelSet, backend, host string, port int) (AudioCppServerConfig, error) {
	m, ok := AudioCppModelFor(set)
	if !ok {
		return AudioCppServerConfig{}, fmt.Errorf("model set %s is not an audio.cpp set from the catalog", set.ID)
	}
	b, ok := audioCppBackends[backend]
	if !ok {
		return AudioCppServerConfig{}, fmt.Errorf("audio.cpp instances need a rocm, cuda, vulkan or metal build, not %s", backend)
	}
	var path string
	for _, c := range set.Components {
		if c.Slot == AudioCppSlot {
			path = c.Path
		}
	}
	if path == "" {
		return AudioCppServerConfig{}, fmt.Errorf("model set %s has no %q file", set.ID, AudioCppSlot)
	}
	return AudioCppServerConfig{
		Host: host, Port: port, Backend: b, MaxLoadedModels: 1,
		Models: []AudioCppServerModel{{ID: set.ID, Family: m.Family, Path: path, Task: audioCppTasks[m.Task], Mode: "offline"}},
	}, nil
}

// writeAudioCppConfig writes cfg as the instance's config file and
// returns its path.
func writeAudioCppConfig(dir string, cfg AudioCppServerConfig) (string, error) {
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", err
	}
	data, err := json.MarshalIndent(cfg, "", "  ")
	if err != nil {
		return "", err
	}
	path := filepath.Join(dir, AudioCppConfigName)
	if err := os.WriteFile(path, append(data, '\n'), 0o644); err != nil {
		return "", err
	}
	return path, nil
}

// audioCppConfigPreview is the config file of an instance of set as the
// Details dialog shows it, with markers for the values each instance sets.
func audioCppConfigPreview(set ModelSet) (string, error) {
	cfg, err := AudioCppConfig(set, "rocm", markerHost, 0)
	if err != nil {
		return "", err
	}
	// No HTML escaping: the markers keep their angle brackets.
	var buf strings.Builder
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", "  ")
	if err := enc.Encode(cfg); err != nil {
		return "", err
	}
	s := strings.Replace(strings.TrimSpace(buf.String()), `"port": 0`, `"port": `+markerPort, 1)
	s = strings.Replace(s, `"backend": "hip"`, `"backend": "<hip, cuda, vulkan or metal, from the build>"`, 1)
	return s, nil
}
