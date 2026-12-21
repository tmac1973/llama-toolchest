package models

import (
	"os"
	"strings"
	"sync"
	"time"
)

// ProjectorCaps is what a projector (mmproj) file adds to a model, as
// llama.cpp reads it from the file's clip.has_*_encoder keys.
type ProjectorCaps struct {
	Vision   bool // reads images (clip.has_vision_encoder)
	Audio    bool // reads audio (clip.has_audio_encoder)
	GenAudio bool // speaks: makes audio (clip.has_gen_audio_encoder)
	// GenAudioType is clip.gen.audio.projector_type: which audio
	// generator the projector holds (qwen3tts_gen, kokoro, lfm3a_gen...).
	GenAudioType string
	// VisionType is the vision projector type (clip.vision.projector_type,
	// or clip.projector_type in older files). VisionEmbd is the image
	// encoder's width (clip.vision.embedding_length). VisionMerge is how
	// many patches a side become one image token (spatial_merge_size, or
	// projector.scale_factor), 0 when the file does not say.
	VisionType  string
	VisionEmbd  int
	VisionMerge int
	// keys is whether the file had any of the keys. A projector without
	// them is from before audio projectors existed, so it is for images.
	keys bool
}

func (c *ProjectorCaps) set(key string, v bool) {
	c.keys = true
	switch key {
	case "clip.has_vision_encoder":
		c.Vision = v
	case "clip.has_audio_encoder":
		c.Audio = v
	case "clip.has_gen_audio_encoder":
		c.GenAudio = v
	}
}

// speechOnlyGenTypes are the audio generators of models that only speak.
// Some of them come with the chat template of the text model they are
// built on (VoxCPM2 has MiniCPM's, Fish S2 Pro has Qwen3's), so the
// template does not tell them from a model that also chats. llama.cpp's
// own rule (mtmd_helper_get_capabilities) goes by the template alone and
// reports those two as chat models; toolchest does not offer them for
// chat. Not listed, because the model also answers in text: lfm3a_gen
// (LFM3-Audio) and moshi_gen (Hibiki, realtime only).
var speechOnlyGenTypes = map[string]bool{
	"qwen3tts_gen":       true,
	"pockettts_gen":      true,
	"soprano":            true,
	"kokoro":             true,
	"tiny_voca":          true,
	"chatterbox":         true,
	"drama3_gen":         true,
	"zonos3_gen":         true,
	"fish_s2_gen":        true,
	"voxcpm2_gen":        true,
	"yue2_gen":           true,
	"minimax_music3_gen": true,
	"reverb_gen":         true,
}

// speechGenScratchGiB is the GPU memory a speech generator takes beyond
// its projector file: the work buffers of its code predictor and audio
// decoder, which grow during the first requests. The estimate counts the
// projector at its file size only (AuxFilesVRAMGB), which left a speech
// model up to 1.5 GiB short. Each figure is what was measured on a Radeon
// AI PRO R9700 (llama.cpp b12634, 8192 context, 4 slots, flash attention,
// after /tts requests) minus the estimate for the same settings, plus
// 0.2 GiB of room, rounded up to 0.1 GiB (2026-11-23):
//
//	Qwen3-TTS 1.7B Q8_0    5206 MiB measured, 3.6 GiB estimated
//	Fish S2 Pro Q8_0       9096 MiB measured, 7.6 GiB estimated
//	VoxCPM2 Q8_0           5020 MiB measured, 4.1 GiB estimated
//	ZONOS3 Mini Q8_0       2585 MiB measured, 2.4 GiB estimated
//
// Reverb-TTS Q8_0 was measured the same way on an RTX A4000 instead
// (v1.2.0, 2026-12-17): 2401 MiB, 1.6 GiB estimated with the CUDA
// coefficients. ROCm's estimate for it is 0.1 GiB lower; not measured.
//
// Chatterbox Turbo (2201 MiB, 2.2 GiB estimated) and Kokoro (695 MiB,
// 0.8 GiB) need nothing more. A generator not listed adds nothing.
var speechGenScratchGiB = map[string]float64{
	"qwen3tts_gen": 1.7,
	"fish_s2_gen":  1.5,
	"voxcpm2_gen":  1.0,
	"zonos3_gen":   0.4,
	"reverb_gen":   1.0,
}

// SpeechGenScratchGiB is the GPU memory the config's speech generator
// takes beyond its projector file (see speechGenScratchGiB): 0 when the
// projector is not loaded, is kept in system memory, or does not speak.
func SpeechGenScratchGiB(cfg *ModelConfig) float64 {
	if cfg == nil || !ProjectorLoaded(cfg) || cfg.MmprojInRAM {
		return 0
	}
	p := ReadProjectorCaps(cfg.MmprojPath)
	if !p.GenAudio {
		return 0
	}
	return speechGenScratchGiB[p.GenAudioType]
}

// SpeechOnly reports whether the projector's audio generator belongs to a
// model that only speaks, whatever chat template the model has.
func (c ProjectorCaps) SpeechOnly() bool {
	return c.GenAudio && speechOnlyGenTypes[c.GenAudioType]
}

// projectorCache keeps each projector file's capabilities, so the model
// list does not read every projector on each request. An entry is used
// while the file's size and time are unchanged.
var projectorCache = struct {
	sync.Mutex
	m map[string]projectorEntry
}{m: map[string]projectorEntry{}}

type projectorEntry struct {
	size int64
	mod  time.Time
	caps ProjectorCaps
}

// ReadProjectorCaps reads what the projector file at path can do. A file
// that cannot be read, or that has none of the keys, is taken to be an
// image projector, which is what toolchest assumed for every projector
// before audio ones existed.
func ReadProjectorCaps(path string) ProjectorCaps {
	imageOnly := ProjectorCaps{Vision: true}
	st, err := os.Stat(path)
	if err != nil {
		return imageOnly
	}
	projectorCache.Lock()
	e, ok := projectorCache.m[path]
	projectorCache.Unlock()
	if ok && e.size == st.Size() && e.mod.Equal(st.ModTime()) {
		return e.caps
	}
	caps := imageOnly
	if meta, err := ParseGGUFMeta(path); err == nil && meta.Projector.keys {
		caps = meta.Projector
	}
	projectorCache.Lock()
	projectorCache.m[path] = projectorEntry{st.Size(), st.ModTime(), caps}
	projectorCache.Unlock()
	return caps
}

// Projector returns what the model's projector adds: nothing when it has
// none, or when it is set but not loaded (MmprojDisabled).
func (m *Model) Projector(cfg *ModelConfig) ProjectorCaps {
	if cfg == nil || cfg.MmprojPath == "" || cfg.MmprojDisabled {
		return ProjectorCaps{}
	}
	return ReadProjectorCaps(cfg.MmprojPath)
}

// HasVision reports whether the model can read images: built in, or
// through its projector.
func (m *Model) HasVision(cfg *ModelConfig) bool {
	return m.HasBuiltinVision || m.Projector(cfg).Vision
}

// Speaks reports whether the model can make speech, served by llama-server's
// /tts and /v1/realtime.
func (m *Model) Speaks(cfg *ModelConfig) bool {
	return m.Projector(cfg).GenAudio
}

// CanChat reports whether the model answers in text. A model that speaks
// can chat only when it also has a chat template; one without is
// text-to-speech only. llama.cpp uses the same rule
// (mtmd_helper_get_capabilities), except that toolchest also knows the
// speech-only generators that come with a chat template (SpeechOnly).
func (m *Model) CanChat(cfg *ModelConfig) bool {
	return m.Kind() == KindChat && m.answersInText(m.Projector(cfg))
}

// answersInText is whether a model with projector p makes text: always
// when it does not speak, else only with a chat template and a generator
// that is not speech-only.
func (m *Model) answersInText(p ProjectorCaps) bool {
	if m.Decides() && !decisionTypesWithText[m.DecisionType] {
		return false
	}
	return !p.GenAudio || (m.HasChatTemplate && !p.SpeechOnly())
}

// decisionTypesWithText are the decision models that also generate
// text, so llama-server serves them on /v1/systemone and in chat
// (server_model_output_modalities, llama.cpp v1.2.0). Every other
// decision model answers only on /v1/systemone.
var decisionTypesWithText = map[string]bool{"granite-switch": true}

// Decides reports whether the model is a native decision model: it
// answers choice, yes/no and score questions about a state with
// probabilities, on llama-server's /v1/systemone (llama.cpp b13305,
// v1.2.0, or newer). The file says so in {arch}.decision.type.
func (m *Model) Decides() bool {
	return m.DecisionType != ""
}

// UnderstandsAudio reports whether the model understands audio: it reads
// audio and answers it (transcription, voice chat, or a decision about
// it on /v1/systemone). A text-to-speech model also reads audio, but
// only as a voice sample to copy, so it does not count.
func (m *Model) UnderstandsAudio(cfg *ModelConfig) bool {
	return m.Projector(cfg).Audio && (m.CanChat(cfg) || (m.Kind() == KindChat && m.Decides()))
}

// Modalities returns what the model reads and makes, in the shape of
// llama-server's architecture.input_modalities and output_modalities, and
// by the same rules llama-server uses before a model is loaded (and
// SpeechOnly, see CanChat).
func (m *Model) Modalities(cfg *ModelConfig) (input, output []string) {
	p := m.Projector(cfg)
	input = []string{"text"}
	if m.HasBuiltinVision || p.Vision {
		input = append(input, "image")
	}
	if p.Audio {
		input = append(input, "audio")
	}
	if m.answersInText(p) {
		output = []string{"text"}
	}
	if m.Decides() {
		output = append(output, "decisions")
	}
	if p.GenAudio {
		output = append(output, "audio")
	}
	return input, output
}

// imageCapDefaultPatches is the encoder patches of llama.cpp's default
// image cap from b13013: 46×46 image tokens of a Qwen-VL projector,
// which merges 2×2 patches into one token (default_max_patches in
// tools/mtmd/mtmd-model.h). Several projector types use other caps, so
// this is the reference, not every model's default.
const imageCapDefaultPatches = 46 * 46 * 4

// imageCapBytesPerPatch is the encoder buffer one more patch takes, per
// unit of encoder width. Measured with Qwen3.5-4B's projector (encoder
// width 1024, 2×2 merge) on an RTX A4000, llama.cpp v1.2.0, 2026-12-17:
// the default 2116 tokens used 4053 MiB, 4232 used 4289, 8464 used 4723
// and 16384 used 5559, about 0.105 MiB per token, linear. That is 26.9
// bytes per patch per unit of width on average; 29 keeps the smallest
// step (+236 MiB at 4232) covered and the largest within 8% above.
const imageCapBytesPerPatch = 29

// ImageCapExtraGiB is the GPU memory a raised image token limit adds to
// the projector: llama.cpp reserves the encoder graph for the largest
// image at load. It counts the patches above the default cap, at the
// measured cost per patch scaled by the encoder's width. A limit at or
// below the default adds nothing. Zero when the projector is not loaded
// on the GPU or does not read images.
func ImageCapExtraGiB(cfg *ModelConfig) float64 {
	if cfg == nil || cfg.ImageMaxTokens <= 0 || !ProjectorLoaded(cfg) || cfg.MmprojInRAM {
		return 0
	}
	p := ReadProjectorCaps(cfg.MmprojPath)
	if !p.Vision || p.VisionEmbd <= 0 {
		return 0
	}
	merge := p.VisionMerge
	if merge <= 0 {
		merge = defaultImageMerge(p.VisionType)
	}
	patches := cfg.ImageMaxTokens*merge*merge - imageCapDefaultPatches
	if patches <= 0 {
		return 0
	}
	return BytesToGiB(int64(patches) * int64(p.VisionEmbd) * imageCapBytesPerPatch)
}

// defaultImageMerge is the patch merge of a vision projector type whose
// file does not give one: 3 for Gemma 4 (its pooling kernel), 4 for
// Gemma 3 and MiniCPM-V, and 2 otherwise, the most common.
func defaultImageMerge(projType string) int {
	switch {
	case projType == "gemma4v":
		return 3
	case projType == "gemma3", strings.HasPrefix(projType, "minicpmv"):
		return 4
	}
	return 2
}
