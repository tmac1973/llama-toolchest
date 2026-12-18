package generation

import (
	"errors"
	"math"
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
}

// ErrAudioCppNotYet refuses to start or measure an audiocpp instance
// until Phase 03 of plan/audiocpp-sfx teaches toolchest to run them.
var ErrAudioCppNotYet = errors.New("audio.cpp instances are not supported yet: this version can download the sets and save an instance, but not start or measure it")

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
				SampleRate: 48000, Channels: 1, MinSeconds: 0.1, MaxSeconds: 30, FullWindow: true},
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
				SampleRate: 44100, Channels: 2, MinSeconds: 0.1, MaxSeconds: 30, WholeSeconds: true},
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
