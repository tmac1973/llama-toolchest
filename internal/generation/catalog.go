package generation

import (
	"path/filepath"
	"slices"
	"strings"
)

// vupscaleNote ends every video upscaler set's notes.
const vupscaleNote = "Needs stable-diffusion.cpp master-1116 or newer. Takes AVI, WebM (VP8) or animated WebP; no MP4."

// CatalogEntry is a known-good model set that downloads in one click.
type CatalogEntry struct {
	ID   string      `json:"id"`
	Name string      `json:"name"`
	Kind BackendKind `json:"kind"`
	// Recipe is the sd-server recipe ID; empty for ace.
	Recipe       string      `json:"recipe,omitempty"`
	Components   []Component `json:"components"`
	LaunchArgs   []string    `json:"launch_args,omitempty"`
	Capabilities []string    `json:"capabilities,omitempty"`
	License      string      `json:"license"`
	// LicenseURL links the license text, when it is not a common one.
	LicenseURL string `json:"license_url,omitempty"`
	// Attribution is the credit the license asks the app to show next to
	// the model; nil when it asks for none.
	Attribution *Attribution `json:"attribution,omitempty"`
	// Notes is shown as a tooltip on the entry.
	Notes string `json:"notes,omitempty"`
	// FlagNotes are reasons for LaunchArgs that only hold for this set,
	// keyed like FlagReasons ("flag" or "flag value"). See FlagReason.
	FlagNotes map[string]string `json:"flag_notes,omitempty"`
	// DefaultWidth and DefaultHeight are the image or video size the
	// measured test run uses; zero for ace.
	DefaultWidth  int `json:"default_width,omitempty"`
	DefaultHeight int `json:"default_height,omitempty"`
	// DefaultFrames and DefaultFPS are a video set's test length and frame
	// rate; MaxFrames, MaxWidth and MaxHeight its ceiling for requests.
	DefaultFrames int `json:"default_frames,omitempty"`
	DefaultFPS    int `json:"default_fps,omitempty"`
	MaxFrames     int `json:"max_frames,omitempty"`
	MaxWidth      int `json:"max_width,omitempty"`
	MaxHeight     int `json:"max_height,omitempty"`
	// VideoSizes are the sizes Measure offers, the test size first and
	// none past the ceiling. FullMeasureTime is a sentence for the Measure
	// dialog on how long measuring the largest size takes, e.g.
	// "Measuring the largest size took about 21 minutes on a Radeon AI PRO
	// R9700."
	VideoSizes      []VideoSize `json:"video_sizes,omitempty"`
	FullMeasureTime string      `json:"full_measure_time,omitempty"`
	// SizeMultiple is what sd-server rounds a video's width and height up
	// to: the VAE's scale factor times the diffusion model's down factor
	// (sd.cpp master-1015, request.cpp). Zero when not known.
	SizeMultiple int `json:"size_multiple,omitempty"`
	// Scale is how many times larger an upscaler set makes an image, or a
	// video upscaler set a clip. Upscaler and video upscaler sets only.
	Scale int `json:"scale,omitempty"`
	// StemTasks is true for an ACE-Step set with a base DiT, which can
	// run lego, extract and complete. Music sets only.
	StemTasks bool `json:"stem_tasks,omitempty"`
	// AudioCpp is an audiocpp set's model: its audio.cpp family, task and
	// limits. audiocpp sets only.
	AudioCpp *AudioCppModel `json:"audiocpp,omitempty"`
}

// Attribution is a credit with a link, such as the "ACE Music" link to
// acemusic.ai that the ACE Music weights license asks for.
type Attribution struct {
	Text string `json:"text"`
	URL  string `json:"url"`
}

// SetAttribution is the credit for a set from the catalog, nil for a
// custom set or one whose entry asks for none.
func SetAttribution(set ModelSet) *Attribution {
	if set.CatalogID == "" {
		return nil
	}
	if e, ok := LookupCatalog(set.CatalogID); ok {
		return e.Attribution
	}
	return nil
}

// TotalBytes is the download size of the whole set.
func (e CatalogEntry) TotalBytes() int64 {
	var n int64
	for _, c := range e.Components {
		n += c.Bytes
	}
	return n
}

// aceRepo holds every ACE-Step catalog file.
const aceRepo = "Serveurperso/ACE-Step-1.5-GGUF"

// aceComponents returns an ACE-Step set's four files. The language model,
// text embedding and VAE are shared by every variant; only the DiT differs.
func aceComponents(ditFile string, ditBytes int64) []Component {
	return []Component{
		{Slot: "lm", Repo: aceRepo, File: "acestep-5Hz-lm-4B-Q8_0.gguf", Bytes: 4457323648},
		{Slot: "dit", Repo: aceRepo, File: ditFile, Bytes: ditBytes},
		{Slot: "embedding", Repo: aceRepo, File: "Qwen3-Embedding-0.6B-BF16.gguf", Bytes: 1196890592},
		{Slot: "vae", Repo: aceRepo, File: "vae-BF16.gguf", Bytes: 337420928},
	}
}

// Files shared by more than one set. A shared file downloads once.
var (
	// fluxAE is the FLUX.1 VAE that Z-Image and Chroma use. The copy in
	// black-forest-labs/FLUX.1-schnell is gated; this one is not.
	fluxAE = Component{Slot: "vae", Repo: "Comfy-Org/z_image_turbo", File: "split_files/vae/ae.safetensors", Bytes: 335304388}
	// chromaT5 is the text encoder both Chroma sets use.
	chromaT5 = Component{Slot: "t5xxl", Repo: "city96/t5-v1_1-xxl-encoder-gguf", File: "t5-v1_1-xxl-encoder-Q8_0.gguf", Bytes: 5061584064}
	// wan21VAE is the Wan2.1 VAE, used by the Wan2.2 A14B pairs.
	wan21VAE = Component{Slot: "vae", Repo: "Comfy-Org/Wan_2.1_ComfyUI_repackaged", File: "split_files/vae/wan_2.1_vae.safetensors", Bytes: 253815318}
	// a14bLow and a14bHigh are the Wan2.2 I2V A14B experts, used by the
	// 20-step set and the Lightning set.
	a14bLow  = Component{Slot: "diffusion_model", Repo: "QuantStack/Wan2.2-I2V-A14B-GGUF", File: "LowNoise/Wan2.2-I2V-A14B-LowNoise-Q4_K_M.gguf", Bytes: 9651728896}
	a14bHigh = Component{Slot: "high_noise_diffusion_model", Repo: "QuantStack/Wan2.2-I2V-A14B-GGUF", File: "HighNoise/Wan2.2-I2V-A14B-HighNoise-Q4_K_M.gguf", Bytes: 9651728896}
	// t2vLow and t2vHigh are the Wan2.2 T2V A14B experts, used by the
	// 20-step set and the Lightning set.
	t2vLow  = Component{Slot: "diffusion_model", Repo: "QuantStack/Wan2.2-T2V-A14B-GGUF", File: "LowNoise/Wan2.2-T2V-A14B-LowNoise-Q4_K_M.gguf", Bytes: 9650090496}
	t2vHigh = Component{Slot: "high_noise_diffusion_model", Repo: "QuantStack/Wan2.2-T2V-A14B-GGUF", File: "HighNoise/Wan2.2-T2V-A14B-HighNoise-Q4_K_M.gguf", Bytes: 9650090496}
	// wav2vec2Large is the audio encoder of Wan2.2 S2V (speech-to-video).
	wav2vec2Large = Component{Slot: "audio_encoder", Repo: "Comfy-Org/Wan_2.2_ComfyUI_Repackaged", File: "split_files/audio_encoders/wav2vec2_large_english_fp16.safetensors", Bytes: 630997322}
	// umt5Q8 is the text encoder of the Wan video sets.
	umt5Q8 = Component{Slot: "t5xxl", Repo: "city96/umt5-xxl-encoder-gguf", File: "umt5-xxl-encoder-Q8_0.gguf", Bytes: 6043068256}
	// flux2SmallDecoder is a FLUX.2 VAE, used by FLUX.2 klein and FLUX.3
	// Image Klein. The FLUX.2-dev VAE is gated; this one is ungated and
	// Apache-licensed.
	flux2SmallDecoder = Component{Slot: "vae", Repo: "black-forest-labs/FLUX.2-small-decoder", File: "full_encoder_small_decoder.safetensors", Bytes: 249519092}
	// qwen25VL is Qwen2.5-VL 7B's language part: Qwen-Image Edit 2511's
	// text model, and HunyuanVideo 1.5's main one.
	qwen25VL = Component{Slot: "llm", Repo: "mradermacher/Qwen2.5-VL-7B-Instruct-GGUF", File: "Qwen2.5-VL-7B-Instruct.Q4_K_M.gguf", Bytes: 4683072512}
	// hunyuanByT5 (the glyph text model, for writing in the video) and
	// hunyuanVAE are shared by every HunyuanVideo 1.5 set.
	hunyuanByT5 = Component{Slot: "t5xxl", Repo: hunyuanRepo, File: "split_files/text_encoders/byt5_small_glyphxl_fp16.safetensors", Bytes: 438643184}
	hunyuanVAE  = Component{Slot: "vae", Repo: hunyuanRepo, File: "split_files/vae/hunyuanvideo15_vae_fp16.safetensors", Bytes: 2521292758}
	// qwen21Turbo, qwen3VL8B and qwen21VAE are Qwen-Image 2.1 Turbo's
	// files, shared by its image set and its edit set.
	qwen21Turbo = Component{Slot: "diffusion_model", Repo: "unsloth/Qwen-Image-2.1-Turbo-GGUF", File: "qwen-image-2.1-turbo-Q4_K_M.gguf", Bytes: 4199565120}
	qwen3VL8B   = Component{Slot: "llm", Repo: "Qwen/Qwen3-VL-8B-Instruct-GGUF", File: "Qwen3VL-8B-Instruct-Q4_K_M.gguf", Bytes: 5027784800}
	qwen21VAE   = Component{Slot: "vae", Repo: "Comfy-Org/Qwen-Image-2.1", File: "vae/qwen_image_2.1_vae_bf16.safetensors", Bytes: 675509688}
)

// qwen21TurboArgs are the launch flags of both Qwen-Image 2.1 Turbo sets.
var qwen21TurboArgs = []string{"--sigmas", "qwen-image-2.1-turbo", "--cfg-scale", "1", "--sampling-method", "euler", "--diffusion-fa", "--vae-tiling", "--backend", "te=cpu"}

// hunyuanRepo is Comfy-Org's repackaged HunyuanVideo 1.5 files (once
// named Comfy-Org/HunyuanVideo_1.5_repackaged, which now redirects here).
const hunyuanRepo = "Comfy-Org/Hunyuan-Video-1.5"

// hunyuanLicense is the HunyuanVideo 1.5 sets' licence.
const hunyuanLicense = "Tencent Hunyuan Community License (does not apply in the EU, the UK or South Korea)"

// hunyuanEntry is one HunyuanVideo 1.5 set (Tencent, November 2025, 8.3B):
// its own video model with the shared text models and VAE. hd says the
// model is a 720p one (1280×720); otherwise 480p (848×480). steps, cfg and
// shift are Tencent's settings for that version (the model card's table).
// All make up to 121 frames, 5 s at 24 fps; the 720p ones fewer on older
// stable-diffusion.cpp builds (SetForBuild). Frames go in steps of 4 plus 1
// (the recipe's video_constraints). measureTime is the Measure dialog's sentence on how
// long measuring Full takes.
func hunyuanEntry(id, name, recipe string, model Component, hd bool, steps, cfg, shift, notes, measureTime string) CatalogEntry {
	w, h := 848, 480
	if hd {
		w, h = 1280, 720
	}
	caps := []string{CapText}
	if recipe == "hunyuan-video-15-i2v" {
		caps = []string{CapStartImage}
	}
	launch := []string{"--steps", steps, "--cfg-scale", cfg, "--flow-shift", shift, "--sampling-method", "euler", "--diffusion-fa"}
	flagNotes := map[string]string{
		"--steps":      "Tencent's setting for this version of HunyuanVideo 1.5 (the model card's table).",
		"--cfg-scale":  "Tencent's setting for this version. CFG-distilled and step-distilled versions run at 1: one pass per step.",
		"--flow-shift": "Tencent's setting for this version of HunyuanVideo 1.5 (the model card's table).",
	}
	if hd {
		// The whole 720p decode does not fit in 32 GB. Without
		// --vae-tiling sd.cpp then decodes in pieces of 4 latent frames,
		// and each piece starts with a grid pattern that fades over a few
		// frames: seen every 12 frames on an R9700 (master-1352,
		// 2027-01-01). Tiles in space only have neither that nor visible
		// seams, and take about as long.
		launch = append(launch, "--vae-tiling")
		flagNotes["--vae-tiling"] = "Decodes each frame in tiles and keeps the video whole in time. A whole 720p decode needs more than 31 GB. Without this flag, stable-diffusion.cpp decodes a few frames at a time, which put a grid pattern on the video every 12 frames."
	}
	launch = append(launch, "--backend", "te=cpu")
	return CatalogEntry{
		ID:            id,
		Name:          name,
		Kind:          KindVideo,
		Recipe:        recipe,
		Components:    []Component{model, qwen25VL, hunyuanByT5, hunyuanVAE},
		LaunchArgs:    launch,
		FlagNotes:     flagNotes,
		Capabilities:  caps,
		License:       hunyuanLicense,
		Notes:         notes + " " + hunyuanNVIDIA + " Shares its text models and VAE with the other HunyuanVideo 1.5 sets, and Qwen2.5-VL with Qwen-Image-Edit 2511. Licence: Tencent Hunyuan Community License, not valid in the EU, the UK or South Korea; terms at https://huggingface.co/tencent/HunyuanVideo-1.5.",
		DefaultWidth:  w,
		DefaultHeight: h,
		DefaultFrames: 33,
		DefaultFPS:    24,
		MaxFrames:     121,
		MaxWidth:      w,
		MaxHeight:     h,
		VideoSizes: []VideoSize{
			{Label: "Short", Frames: 33, Width: w, Height: h},
			{Label: "Medium", Frames: 65, Width: w, Height: h},
			{Label: "Full", Frames: 121, Width: w, Height: h},
		},
		FullMeasureTime: measureTime,
		// The HunyuanVideo 1.5 VAE scales by 16 (the recipe's size_multiple).
		SizeMultiple: 16,
	}
}

// hunyuanNVIDIA warns that the HunyuanVideo 1.5 sets do not work on NVIDIA
// cards yet: on an RTX A4000 (CUDA, 2026-10-29) stable-diffusion.cpp
// master-1015 crashed 3 times in 3 with "ggml_cuda_compute_forward: CONCAT
// failed", 13 s into the step-distilled 480p set's test video, at 3.4 GiB.
// The other sets were not tried there; they share its model and decode
// code.
const hunyuanNVIDIA = "Does not work on NVIDIA cards yet: stable-diffusion.cpp crashed at the start of every video on an RTX A4000 (CUDA). Use an AMD card."

// hunyuan480Fit is what the 480p HunyuanVideo 1.5 sets need on a Radeon AI
// PRO R9700 (32 GB), measured 2026-10-29 with the text model on the CPU:
// every size peaked at 24-26 GiB, as sd.cpp keeps more of the model loaded
// when the card has room.
const hunyuan480Fit = "On a Radeon AI PRO R9700 (32 GB), all sizes up to 5 s fit, with a reservation of about 27.5 GiB."

// hunyuan720Fit and hunyuan720Measure say how the 720p HunyuanVideo 1.5
// sets fared on a Radeon AI PRO R9700 (32 GB) with the text model on the
// CPU and the decode in tiles, measured with the I2V CFG-distilled set on
// sd.cpp master-1352 (2027-01-01): peaks of 14.8, 15.8 and 19.3 GiB for
// Short, Medium and Full. The peak of Full comes from sampling; its decode
// stays below 10 GiB. Builds before the CONCAT fix make at most 69 frames
// (SetForBuild).
const (
	hunyuan720Fit     = "On a Radeon AI PRO R9700 (32 GB), all sizes up to 5 s fit, with a reservation of about 16.5 GiB for Short, 17.5 GiB for Medium and 21.5 GiB for Full. Videos longer than 69 frames (almost 3 s) need stable-diffusion.cpp master-1338 or newer."
	hunyuan720Measure = "On a Radeon AI PRO R9700, measuring Full took about 10 minutes, Medium about 5 and Short about 3."
)

// hunyuanGGUF is a HunyuanVideo 1.5 video model from jayn7's GGUF repos,
// at Q8_0 (9.0 GB each), as TI2V 5B uses.
func hunyuanGGUF(repo, file string) Component {
	return Component{Slot: "diffusion_model", Repo: "jayn7/HunyuanVideo-1.5_" + repo + "-GGUF", File: file, Bytes: 8995313888}
}

// Every sd-server set but SDXL runs its text encoder on the CPU
// (--backend te=cpu). On a Radeon AI PRO R9700 with a Ryzen 9 5950X
// (2026-10-28/29) Measure's reservations went down by 4-5.5 GiB on each
// image set at no real cost (the Qwen encoders were faster on the CPU, as
// nothing was copied to the GPU), 6 GiB on TI2V 5B, 3 GiB on LTX-2.3 at
// Full (which then fitted) and about 1 GiB on Wan2.2 A14B, for 13-16 s a
// video. Qwen-Image Edit's picture reader goes with its text model (sd.cpp
// places only diffusion, te and vae), adding about 17 s to an edit. SDXL's
// two CLIP encoders are small and were not tried.
//
// Catalog returns the built-in model sets. File sizes were read from the
// Hugging Face tree API on 2026-10-24 (2026-10-25 for Z-Image Turbo,
// FLUX.3 Image Klein, Chroma1-HD, Chroma1-Flash and Qwen-Image-Edit 2511;
// 2026-10-26 for Wan2.2 TI2V 5B; 2026-10-31 for Qwen3-VL's picture reader
// and Real-ESRGAN);
// launch settings for Qwen-Image 2.1 Turbo and ACE-Step XL SFT are the
// ones measured on asmodean on 2026-10-24.
func Catalog() []CatalogEntry {
	return append([]CatalogEntry{
		// Ming-Image 0.2 is a retrain of 0.1: new DiT, connector and mlp
		// weights; the same architecture, Ling text model, tokenizer and
		// VAE. Its text-model GGUF is 0.1's bf16 file with the 0.2
		// connector and mlp put in (the voltaire321 README says how).
		// File sizes read from the Hugging Face tree API on 2026-11-27.
		mingEntry("ming-image-0.2", "Ming-Image 0.2 Design",
			Component{Slot: "diffusion_model", Repo: "voltaire321/Ming-Image-0.2-Design-GGUF", File: "ming_image_0.2_design-Q8_0.gguf", Bytes: 6541979936},
			Component{Slot: "llm", Repo: "voltaire321/Ming-Image-0.2-Design-GGUF", File: "ming_image_0.2_ling_mini_2.0-Q4_K.gguf", Bytes: 10518620224},
			Component{Slot: "tokenizer", Repo: "inclusionAI/Ming-Image-0.2-Design", File: "mllm/tokenizer.json", Bytes: 12210709},
			"Better than 0.1 at text, composition and lighting, and its transparent images have clean edges. "),
		mingEntry("ming-image", "Ming-Image 0.1 Design",
			Component{Slot: "diffusion_model", Repo: "voltaire321/Ming-Image-0.1-Design-GGUF", File: "ming_image_0.1_design-Q8_0.gguf", Bytes: 6541979808},
			Component{Slot: "llm", Repo: "voltaire321/Ming-Image-0.1-Design-GGUF", File: "ming_ling_mini_2.0-Q4_K.gguf", Bytes: 10518620096},
			Component{Slot: "tokenizer", Repo: "inclusionAI/Ming-Image-0.1-Design", File: "mllm/tokenizer.json", Bytes: 12210709},
			"Used by Haruspex. "),
		{
			ID:         "qwen-image-2.1-turbo",
			Name:       "Qwen-Image 2.1 Turbo (Q4)",
			Kind:       KindSD,
			Recipe:     "qwen-image-21-turbo",
			Components: []Component{qwen21Turbo, qwen3VL8B, qwen21VAE},
			LaunchArgs: qwen21TurboArgs,
			// No "edit": Qwen-Image edits need the llm_vision weights,
			// which this set leaves out. qwen-image-2.1-turbo-edit has
			// them; an edit reserves about twice the VRAM.
			License:       "Qwen-Image 2.1 licence",
			Notes:         "8 steps. About 36 s per 1024×1024 image on a Radeon AI PRO R9700. Reserves about 6.5 GiB of VRAM with its text model on the CPU (11 GiB with it on the GPU). For edits, use Qwen-Image 2.1 Turbo Edit. Licence terms: https://huggingface.co/Qwen/Qwen-Image-2.1-Turbo",
			DefaultWidth:  1024,
			DefaultHeight: 1024,
		},
		{
			ID:     "qwen-image-2.1-turbo-edit",
			Name:   "Qwen-Image 2.1 Turbo Edit (Q4)",
			Kind:   KindSD,
			Recipe: "qwen-image-21-turbo",
			// The Turbo set plus Qwen3-VL's picture reader, which sd.cpp
			// runs on the CPU with the text model.
			Components: []Component{
				qwen21Turbo, qwen3VL8B,
				{Slot: "llm_vision", Repo: "Qwen/Qwen3-VL-8B-Instruct-GGUF", File: "mmproj-Qwen3VL-8B-Instruct-F16.gguf", Bytes: 1159029824},
				qwen21VAE,
			},
			LaunchArgs:    qwen21TurboArgs,
			Capabilities:  []string{"edit"},
			License:       "Qwen-Image 2.1 licence",
			Notes:         "Qwen-Image 2.1 Turbo that also edits images from one or more reference images, 8 steps. On a Radeon AI PRO R9700: about 34 s per 1024×1024 image and 88 s per edit. Reserves about 13.5 GiB of VRAM with its text model and picture reader on the CPU, as an edit needs about twice the memory of an image. Shares all its files but the 1.2 GB picture reader with Qwen-Image 2.1 Turbo. Licence terms: https://huggingface.co/Qwen/Qwen-Image-2.1-Turbo",
			DefaultWidth:  1024,
			DefaultHeight: 1024,
		},
		{
			ID:     "flux2-klein-4b",
			Name:   "FLUX.2 klein 4B",
			Kind:   KindSD,
			Recipe: "flux2-klein-4b",
			Components: []Component{
				{Slot: "diffusion_model", Repo: "leejet/FLUX.2-klein-4B-GGUF", File: "flux-2-klein-4b-Q8_0.gguf", Bytes: 4300629440},
				{Slot: "llm", Repo: "unsloth/Qwen3-4B-GGUF", File: "Qwen3-4B-Q8_0.gguf", Bytes: 4280405792},
				flux2SmallDecoder,
			},
			LaunchArgs:    []string{"--steps", "4", "--cfg-scale", "1", "--sampling-method", "euler", "--diffusion-fa", "--backend", "te=cpu"},
			Capabilities:  []string{"edit"},
			License:       "Apache-2.0",
			Notes:         "4 steps. Also edits images.",
			DefaultWidth:  1024,
			DefaultHeight: 1024,
		},
		{
			ID:     "z-image-turbo",
			Name:   "Z-Image Turbo",
			Kind:   KindSD,
			Recipe: "z-image-turbo",
			Components: []Component{
				{Slot: "diffusion_model", Repo: "leejet/Z-Image-Turbo-GGUF", File: "z_image_turbo-Q8_0.gguf", Bytes: 6577440704},
				{Slot: "llm", Repo: "unsloth/Qwen3-4B-Instruct-2507-GGUF", File: "Qwen3-4B-Instruct-2507-Q8_0.gguf", Bytes: 4280405600},
				fluxAE,
			},
			LaunchArgs:    []string{"--steps", "9", "--cfg-scale", "1", "--sampling-method", "euler", "--diffusion-fa", "--vae-tiling", "--backend", "te=cpu"},
			License:       "Apache-2.0",
			Notes:         "9 steps. About 19 s per 1024×1024 image on a Radeon AI PRO R9700. Reserves about 8.5 GiB of VRAM with its text model on the CPU. Shares its VAE with Chroma1-HD.",
			DefaultWidth:  1024,
			DefaultHeight: 1024,
		},
		{
			ID:     "flux3-image-klein",
			Name:   "FLUX.3 Image Klein",
			Kind:   KindSD,
			Recipe: "flux3-klein",
			Components: []Component{
				{Slot: "diffusion_model", Repo: "leejet/flux-3-image-klein-GGUF", File: "flux3-image-klein-Q8_0.gguf", Bytes: 6151716032},
				{Slot: "llm", Repo: "Qwen/Qwen3-VL-4B-Instruct-GGUF", File: "Qwen3VL-4B-Instruct-Q8_0.gguf", Bytes: 4280406144},
				flux2SmallDecoder,
			},
			LaunchArgs:    []string{"--steps", "16", "--cfg-scale", "1", "--sampling-method", "euler", "--diffusion-fa", "--backend", "te=cpu"},
			Capabilities:  []string{"edit"},
			License:       "FLUX Kommunity License (non-commercial)",
			Notes:         "16 steps. About 21 s per 1024×1024 image (56 s for an edit) on a Radeon AI PRO R9700. Reserves about 9.5 GiB of VRAM with its text model on the CPU. Edits images with up to 10 reference images. Shares its VAE with FLUX.2 klein 4B. Non-commercial licence: commercial use of the images only under US$5 million yearly revenue. Licence terms: https://huggingface.co/black-forest-labs/flux-3-image-klein",
			DefaultWidth:  1024,
			DefaultHeight: 1024,
		},
		{
			ID:     "chroma1-hd",
			Name:   "Chroma1-HD",
			Kind:   KindSD,
			Recipe: "chroma",
			Components: []Component{
				{Slot: "diffusion_model", Repo: "silveroxides/Chroma-GGUF", File: "Chroma1-HD/Chroma1-HD-Q8_0.gguf", Bytes: 9735409824},
				chromaT5,
				fluxAE,
			},
			// Without a negative prompt, Chroma's images came out covered
			// in grainy noise on 2026-10-25; 20 steps still left some, 40
			// did not. --negative-prompt sets the default for requests that
			// give none.
			LaunchArgs: []string{"--steps", "40", "--cfg-scale", "4", "--sampling-method", "euler", "--diffusion-fa", "--vae-tiling",
				"--negative-prompt", "low quality, ugly, unfinished, out of focus, deformed, disfigured, blurry, smudged, restricted palette, flat colors", "--backend", "te=cpu"},
			FlagNotes: map[string]string{
				"--steps":           "With 20 steps some grainy noise was left in the images; 40 removed it.",
				"--negative-prompt": "Without a negative prompt, Chroma's images were covered in grainy noise. A request can give its own.",
			},
			License:       "Apache-2.0",
			Notes:         "40 steps. About 3.5 minutes per 1024×1024 image on a Radeon AI PRO R9700. Reserves about 12 GiB of VRAM with its text model on the CPU. Based on FLUX.1-schnell. Has a default negative prompt (about 10 s more per image); a request can give its own. Shares its text model and VAE with Chroma1-Flash, and its VAE with Z-Image Turbo.",
			DefaultWidth:  1024,
			DefaultHeight: 1024,
		},
		{
			ID:     "chroma1-flash",
			Name:   "Chroma1-Flash",
			Kind:   KindSD,
			Recipe: "chroma",
			Components: []Component{
				{Slot: "diffusion_model", Repo: "silveroxides/Chroma1-Flash-GGUF", File: "Chroma1-HD-Flash-Q8_0.gguf", Bytes: 9735409824},
				chromaT5,
				fluxAE,
			},
			// Flash has guidance trained in, so it runs at CFG 1: one pass
			// per step, and negative prompts do nothing. On 2026-10-25, 8
			// Euler steps garbled text in the image; 16 did not.
			LaunchArgs: []string{"--steps", "16", "--cfg-scale", "1", "--sampling-method", "euler", "--diffusion-fa", "--vae-tiling", "--backend", "te=cpu"},
			FlagNotes: map[string]string{
				"--steps":       "8 steps garbled the text in images; 16 did not.",
				"--cfg-scale 1": "Flash has guidance trained in, so it runs at CFG 1: one pass per step. Negative prompts do nothing.",
			},
			License:       "Apache-2.0",
			Notes:         "Faster Chroma1-HD: 16 steps. About 46 s per 1024×1024 image on a Radeon AI PRO R9700 (Chroma1-HD: about 3.5 minutes). Reserves about 12 GiB of VRAM with its text model on the CPU. Ignores negative prompts. Shares its text model and VAE with Chroma1-HD.",
			DefaultWidth:  1024,
			DefaultHeight: 1024,
		},
		{
			ID:     "qwen-image-edit-2511",
			Name:   "Qwen-Image-Edit 2511 (Q4)",
			Kind:   KindSD,
			Recipe: "qwen-image-edit-2511",
			Components: []Component{
				{Slot: "diffusion_model", Repo: "unsloth/Qwen-Image-Edit-2511-GGUF", File: "qwen-image-edit-2511-Q4_K_M.gguf", Bytes: 12842830432},
				qwen25VL,
				{Slot: "llm_vision", Repo: "mradermacher/Qwen2.5-VL-7B-Instruct-GGUF", File: "Qwen2.5-VL-7B-Instruct.mmproj-f16.gguf", Bytes: 1354162912},
				{Slot: "vae", Repo: "Comfy-Org/Qwen-Image_ComfyUI", File: "split_files/vae/qwen_image_vae.safetensors", Bytes: 253806246},
			},
			// Without qwen_image_zero_cond_t=true, sd.cpp's docs say edit
			// quality drops a lot.
			LaunchArgs:    []string{"--steps", "20", "--cfg-scale", "4", "--flow-shift", "3", "--sampling-method", "euler", "--diffusion-fa", "--vae-tiling", "--model-args", "qwen_image_zero_cond_t=true", "--backend", "te=cpu"},
			Capabilities:  []string{"edit"},
			License:       "Apache-2.0",
			Notes:         "Edits images from one or more reference images, 20 steps. About 6 minutes per 1024×1024 edit on a Radeon AI PRO R9700. Reserves about 16.5 GiB of VRAM with its text model and picture reader on the CPU (about 17 s more per edit).",
			DefaultWidth:  1024,
			DefaultHeight: 1024,
		},
		{
			ID:     "sdxl-base",
			Name:   "Stable Diffusion XL base 1.0",
			Kind:   KindSD,
			Recipe: "sdxl-checkpoint",
			Components: []Component{
				{Slot: "model", Repo: "stabilityai/stable-diffusion-xl-base-1.0", File: "sd_xl_base_1.0.safetensors", Bytes: 6938078334},
			},
			LaunchArgs:    []string{"--steps", "20", "--cfg-scale", "5", "--vae-tiling"},
			License:       "openrail++",
			Notes:         "A single checkpoint file; 20 steps.",
			DefaultWidth:  1024,
			DefaultHeight: 1024,
		},
		{
			ID:     "wan22-ti2v-5b",
			Name:   "Wan2.2 TI2V 5B",
			Kind:   KindVideo,
			Recipe: "wan22-ti2v-5b",
			Components: []Component{
				{Slot: "diffusion_model", Repo: "QuantStack/Wan2.2-TI2V-5B-GGUF", File: "Wan2.2-TI2V-5B-Q8_0.gguf", Bytes: 5400179040},
				umt5Q8,
				{Slot: "vae", Repo: "Comfy-Org/Wan_2.2_ComfyUI_Repackaged", File: "split_files/vae/wan2.2_vae.safetensors", Bytes: 1409400960},
			},
			// No --vae-tiling: with it, sd.cpp (master-1000 and master-1006,
			// ROCm) crashed decoding the Wan2.2 VAE on a Radeon AI PRO R9700
			// on 2026-10-26. Without it the decode works but needs more
			// memory: the whole card peaked at about 25 GiB for the test
			// video.
			LaunchArgs: []string{"--steps", "20", "--cfg-scale", "5", "--flow-shift", "5", "--sampling-method", "euler", "--diffusion-fa", "--backend", "te=cpu"},
			FlagNotes: map[string]string{
				"--backend te=cpu": "Runs the text model on the CPU. This saved about 6 GiB on this set.",
			},
			Capabilities: []string{CapText, CapStartImage},
			License:      "Apache-2.0",
			Notes:        "Text-to-video and image-to-video in one small model, 20 steps. On a Radeon AI PRO R9700 (32 GB): about 70 s for Short (33 frames, 832×480), with a 20 GiB reservation and the text model on the CPU. Medium and Full fit only in a 14 GiB budget, decoded in parts: about 14 minutes for a 3.4 s Medium video. On a 16 GB RTX A4000: Short reserves 13.8 GiB, all the card can give (about 110 s per video). Medium crashed there in the CUDA code of stable-diffusion.cpp, with and without a 10 GiB budget.",
			// The test video is short and mid-sized so Measure finishes in
			// minutes; the ceiling is the model's native size, 121 frames
			// being 5 s at 24 fps.
			DefaultWidth:  832,
			DefaultHeight: 480,
			DefaultFrames: 33,
			DefaultFPS:    24,
			MaxFrames:     121,
			MaxWidth:      1280,
			MaxHeight:     704,
			VideoSizes: []VideoSize{
				{Label: "Short", Frames: 33, Width: 832, Height: 480},
				{Label: "Medium", Frames: 81, Width: 1280, Height: 704},
				{Label: "Full", Frames: 121, Width: 1280, Height: 704},
			},
			// Measured 2026-10-29 with the one-step Measure: Short in 43 s;
			// Medium stopped after 43 s, needing more than 29.4 GiB in the
			// decode against a 28.2 GiB room.
			// Inside a 14 GiB budget (2026-10-29), Medium measured in 349 s
			// (peak 10.6 GiB) and Full in 515 s (11.8 GiB); a real Medium
			// video took 829 s.
			FullMeasureTime: "On a Radeon AI PRO R9700, measuring Short took under a minute. Medium and Full need more memory than that 32 GB card can give, " +
				"but fit when measured inside a 14 GiB budget (about 9 minutes to measure Full).",
			// The Wan2.2 VAE scales by 16 and the model patches by 2.
			SizeMultiple: 32,
		},
		{
			ID:     "wan22-i2v-a14b",
			Name:   "Wan2.2 I2V A14B (Q4)",
			Kind:   KindVideo,
			Recipe: "wan22-i2v",
			Components: []Component{
				a14bLow,
				a14bHigh,
				umt5Q8,
				wan21VAE,
			},
			// The wan22-i2v recipe's defaults. --high-noise-cfg-scale and
			// --high-noise-sampling-method are for builds before
			// master-1116; LaunchSpec leaves them out on newer builds,
			// which use --cfg-scale and --sampling-method for both
			// experts (see highNoiseFlags). sd-server has no flag for the
			// recipe's high_noise_flow_shift; --flow-shift covers both
			// experts. --moe-boundary is the recipe's 0.9, not sd-server's
			// default 0.875.
			LaunchArgs: []string{"--steps", "20", "--cfg-scale", "3.5", "--flow-shift", "5", "--moe-boundary", "0.9",
				"--high-noise-cfg-scale", "3.5", "--high-noise-sampling-method", "euler",
				"--sampling-method", "euler", "--diffusion-fa", "--temporal-tiling", "--backend", "te=cpu"},
			FlagNotes: map[string]string{
				"--flow-shift":      "sd-server has no separate flow shift for the high-noise expert, so this value covers both experts.",
				"--temporal-tiling": "With --vae-tiling, the Wan2.1 VAE hung while it read the start image on ROCm. Without tiling, the decode needed 32.3 GB for a Short video; with this flag, 27.9 GB.",
				"--backend te=cpu":  "Runs the text model on the CPU. This saved only about 1 GiB here, because stable-diffusion.cpp already takes the text model off the GPU before it samples.",
			},
			// --temporal-tiling, not --vae-tiling: with --vae-tiling the
			// Wan2.1 VAE hung encoding the start picture on a Radeon AI PRO
			// R9700 (sd.cpp master-1015, 2026-10-26). Without any tiling the
			// decode took the whole card to 32.3 GB at 33 frames of 832×480,
			// over the 28.5 GiB the instance could have; --temporal-tiling
			// tiles only the decode and kept the card at 27.9 GB.
			Capabilities: []string{CapStartImage, CapEndImage},
			License:      "Apache-2.0",
			Notes:        "Image-to-video and start-and-end videos; needs a start image. Two 14B experts (high and low noise), 20 steps. Up to 5 seconds at 1280×720. Shares its text model with Wan2.2 TI2V 5B. Slow: a 2-second 832×480 video takes about 27 minutes on a Radeon AI PRO R9700 (TI2V 5B: about 70 s). For faster videos, use Wan2.2 I2V A14B Lightning.",
			// 81 frames is 5 s at 16 fps.
			DefaultWidth:  832,
			DefaultHeight: 480,
			DefaultFrames: 33,
			DefaultFPS:    16,
			MaxFrames:     81,
			MaxWidth:      1280,
			MaxHeight:     720,
			VideoSizes: []VideoSize{
				{Label: "Short", Frames: 33, Width: 832, Height: 480},
				{Label: "Medium", Frames: 49, Width: 1280, Height: 720},
				{Label: "Full", Frames: 81, Width: 1280, Height: 720},
			},
			// Short measured in 123 s on 2026-10-29 (one step on each
			// expert); a real Short video with start and end images took
			// 1,650 s. Medium and Full not measured yet.
			FullMeasureTime: "On a Radeon AI PRO R9700, measuring Short took about 2 minutes; larger sizes have more video to decode and take longer.",
			// The Wan2.1 VAE scales by 8 and the model patches by 2.
			SizeMultiple: 16,
		},
		{
			ID:     "wan22-i2v-a14b-lightning",
			Name:   "Wan2.2 I2V A14B Lightning (Q4, 4 steps)",
			Kind:   KindVideo,
			Recipe: "wan22-i2v",
			// The Lightning 4-step LoRAs, one for each expert. These are
			// Kijai's fp16 copies of lightx2v's Wan2.2-Lightning I2V
			// Seko-V1 weights (Apache-2.0): lightx2v's own files (F32, with
			// I64 alpha values) made sd-server abort as they loaded
			// (sd.cpp master-1015, 2026-10-26). Both are in one folder,
			// which becomes --lora-model-dir.
			Components: []Component{
				a14bLow,
				a14bHigh,
				umt5Q8,
				wan21VAE,
				{Slot: "high_noise_lora", Repo: "Kijai/WanVideo_comfy", File: "LoRAs/Wan22-Lightning/old/Wan2.2-Lightning_I2V-A14B-4steps-lora_HIGH_fp16.safetensors", Bytes: 613561776},
				{Slot: "lora", Repo: "Kijai/WanVideo_comfy", File: "LoRAs/Wan22-Lightning/old/Wan2.2-Lightning_I2V-A14B-4steps-lora_LOW_fp16.safetensors", Bytes: 613561776},
			},
			// 4 steps on each expert at CFG 1. The high-noise expert takes
			// the first 4 steps, so --moe-boundary is not used. Lightning's
			// own workflow uses 2 + 2, which was faster (110 s) but softer,
			// smearing the face in the last frames on a Radeon AI PRO R9700;
			// 4 + 4 (200 s) looked about as sharp as the 20-step set.
			// --temporal-tiling as for Wan2.2 I2V A14B.
			LaunchArgs: []string{"--steps", "4", "--high-noise-steps", "4", "--cfg-scale", "1", "--high-noise-cfg-scale", "1",
				"--flow-shift", "5", "--sampling-method", "euler", "--high-noise-sampling-method", "euler",
				"--diffusion-fa", "--temporal-tiling", "--backend", "te=cpu"},
			FlagNotes: map[string]string{
				"--steps":                "4 steps on each expert. Lightning's own workflow uses 2 + 2: faster (110 s) but softer, with smeared faces in the last frames. 4 + 4 (200 s) was about as sharp as the 20-step set.",
				"--high-noise-steps":     "4 steps on the high-noise expert, before the low-noise expert takes over. --moe-boundary is not needed.",
				"--cfg-scale 1":          "The Lightning LoRAs are made for CFG 1: one pass per step.",
				"--high-noise-cfg-scale": "The Lightning LoRAs are made for CFG 1: one pass per step. stable-diffusion.cpp master-1116 and later builds do not have this flag. On those builds, toolchest leaves it out, and the high-noise expert uses --cfg-scale 1.",
				"--temporal-tiling":      "With --vae-tiling, the Wan2.1 VAE hung while it read the start image on ROCm. This flag tiles only the decode.",
				"--backend te=cpu":       "Runs the text model on the CPU. This saved only about 1 GiB here, because stable-diffusion.cpp already takes the text model off the GPU before it samples.",
			},
			Capabilities:  []string{CapStartImage, CapEndImage},
			License:       "Apache-2.0",
			Notes:         "Wan2.2 I2V A14B with the Lightning 4-step LoRAs: image-to-video and start-and-end videos; needs a start image. 4 steps per expert: about 3 minutes 20 seconds for a 2-second 832×480 video on a Radeon AI PRO R9700 (about 27 minutes with 20 steps), with a little less detail. Up to 5 seconds at 1280×720. Shares its experts, text model and VAE with Wan2.2 I2V A14B.",
			DefaultWidth:  832,
			DefaultHeight: 480,
			DefaultFrames: 33,
			DefaultFPS:    16,
			MaxFrames:     81,
			MaxWidth:      1280,
			MaxHeight:     720,
			VideoSizes: []VideoSize{
				{Label: "Short", Frames: 33, Width: 832, Height: 480},
				{Label: "Medium", Frames: 49, Width: 1280, Height: 720},
				{Label: "Full", Frames: 81, Width: 1280, Height: 720},
			},
			// Medium was measured on the R9700 (2026-10-27): 25 minutes and
			// a 30.5 GiB peak, more than the card could give, so it was
			// refused. Full was not measured: it has more video still. With
			// the one-step Measure (2026-10-29), Short took 83 s; a real
			// Short video with start and end images took 200 s.
			FullMeasureTime: "On a Radeon AI PRO R9700, measuring Short took under 1.5 minutes; " +
				"Medium needed more memory than that 32 GB card could give.",
			// The Wan2.1 VAE scales by 8 and the model patches by 2.
			SizeMultiple: 16,
		},
		{
			ID:     "wan22-t2v-a14b",
			Name:   "Wan2.2 T2V A14B (Q4)",
			Kind:   KindVideo,
			Recipe: "wan22-t2v",
			Components: []Component{
				t2vLow,
				t2vHigh,
				umt5Q8,
				wan21VAE,
			},
			// The wan22-t2v recipe's defaults (shift 12, boundary 0.875),
			// except CFG: Wan uses 4 on the high-noise expert and 3 on the
			// low-noise one, but builds from master-1116 have no
			// --high-noise-cfg-scale, and sd-server refuses a separate
			// high-noise CFG in a request too ("requires an explicit DGL
			// workflow", master-1132, 2026-11-25). Both experts get 3.5,
			// between Wan's two values and the same as Wan2.2 I2V A14B, so
			// old and new builds make the same video. --temporal-tiling and
			// the text model on the CPU as for Wan2.2 I2V A14B.
			LaunchArgs: []string{"--steps", "20", "--cfg-scale", "3.5", "--flow-shift", "12", "--moe-boundary", "0.875",
				"--high-noise-cfg-scale", "3.5", "--high-noise-sampling-method", "euler",
				"--sampling-method", "euler", "--diffusion-fa", "--temporal-tiling", "--backend", "te=cpu"},
			FlagNotes: map[string]string{
				"--cfg-scale":            "Guidance for both experts. Wan uses 4 on the high-noise expert and 3 on the low-noise one, but newer stable-diffusion.cpp builds take only one value for both, so this set uses 3.5.",
				"--high-noise-cfg-scale": "The same 3.5 for the high-noise expert, for builds before master-1116. Newer builds do not have this flag; toolchest leaves it out there, and the high-noise expert uses --cfg-scale.",
				"--flow-shift":           "Wan's own shift for the T2V pair. sd-server has no separate flow shift for the high-noise expert, and the recipe gives both experts 12.",
				"--moe-boundary":         "Where the high-noise expert hands over to the low-noise expert: 0.875 is Wan's value for the T2V pair.",
				"--temporal-tiling":      "Decodes the video a few frames at a time, as the Wan2.2 I2V A14B sets do, to lower the decode's peak VRAM use.",
				"--backend te=cpu":       "Runs the text model on the CPU. stable-diffusion.cpp already takes it off the GPU before it samples, so this saves little VRAM here.",
			},
			Capabilities: []string{CapText},
			License:      "Apache-2.0",
			Notes:        "Text-to-video from the two 14B experts (high and low noise), 20 steps: the most cinematic of the silent text-to-video sets. Up to 5 seconds at 1280×720, 16 fps. Shares its text model and VAE with the other Wan2.2 sets. On a Radeon AI PRO R9700: about 6.5 minutes for a 2-second 832×480 video. Every size up to Full fits that 32 GB card: Full reserves 30.3 GiB, and its decode runs in smaller pieces. CFG 3.5 on both experts, as newer stable-diffusion.cpp builds cannot give them different values. For faster videos, use Wan2.2 T2V A14B Lightning (about 1 minute).",
			// 81 frames is 5 s at 16 fps.
			DefaultWidth:  832,
			DefaultHeight: 480,
			DefaultFrames: 33,
			DefaultFPS:    16,
			MaxFrames:     81,
			MaxWidth:      1280,
			MaxHeight:     720,
			VideoSizes: []VideoSize{
				{Label: "Short", Frames: 33, Width: 832, Height: 480},
				{Label: "Medium", Frames: 49, Width: 1280, Height: 720},
				{Label: "Full", Frames: 81, Width: 1280, Height: 720},
			},
			// Measured 2026-11-25 (R9700, sd.cpp master-1132, one step on
			// each expert): Short 27.5 GiB in 1.5 min; Medium 25.3 GiB
			// (reservation 28.0 GiB) in 5.5 min; Full 29.7 GiB (reservation
			// 30.3 GiB, capped to the card) in 9.5 min. Medium and Full
			// decode in pieces, so they peak lower than Short would scale.
			FullMeasureTime: "On a Radeon AI PRO R9700, measuring Full took about 9.5 minutes (Short about 1.5).",
			// The Wan2.1 VAE scales by 8 and the model patches by 2.
			SizeMultiple: 16,
		},
		{
			ID:     "wan22-t2v-a14b-lightning",
			Name:   "Wan2.2 T2V A14B Lightning (Q4, 4 steps)",
			Kind:   KindVideo,
			Recipe: "wan22-t2v",
			// lightx2v's Wan2.2-Lightning T2V 250928 LoRAs (Apache-2.0), the
			// newest T2V pair, as Kijai's fp16 copies: lightx2v's own F32
			// files made sd-server abort for the I2V pair (sd.cpp
			// master-1015, 2026-10-26). The high-noise LoRA is rank 128,
			// the low-noise one rank 64.
			Components: []Component{
				t2vLow,
				t2vHigh,
				umt5Q8,
				wan21VAE,
				{Slot: "high_noise_lora", Repo: "Kijai/WanVideo_comfy", File: "LoRAs/Wan22-Lightning/Wan22_A14B_T2V_HIGH_Lightning_4steps_lora_250928_rank128_fp16.safetensors", Bytes: 1226980192},
				{Slot: "lora", Repo: "Kijai/WanVideo_comfy", File: "LoRAs/Wan22-Lightning/Wan22_A14B_T2V_LOW_Lightning_4steps_lora_250928_rank64_fp16.safetensors", Bytes: 613561776},
			},
			// lightx2v's workflow: CFG 1, shift 5, euler, 2 + 2 steps. On a
			// Radeon AI PRO R9700 (2026-11-25, 33 frames at 832×480, seed
			// 42) 2 + 2 took 60 s and 4 + 4 took 125 s, and 2 + 2 kept the
			// face sharp to the last frame, unlike the I2V pair. The 250928
			// pair gave richer light and detail than v1.1, which moved a
			// little more and was a little faster (105 s at 4 + 4).
			LaunchArgs: []string{"--steps", "2", "--high-noise-steps", "2", "--cfg-scale", "1", "--high-noise-cfg-scale", "1",
				"--flow-shift", "5", "--sampling-method", "euler", "--high-noise-sampling-method", "euler",
				"--diffusion-fa", "--temporal-tiling", "--backend", "te=cpu"},
			FlagNotes: map[string]string{
				"--steps":                "2 steps on each expert, as in Lightning's own workflow. On a Radeon AI PRO R9700, 2 + 2 took 60 s for a 2-second 832×480 video and kept faces sharp; 4 + 4 took twice as long and looked about the same.",
				"--high-noise-steps":     "2 steps on the high-noise expert, before the low-noise expert takes over. --moe-boundary is not needed.",
				"--cfg-scale 1":          "The Lightning LoRAs are made for CFG 1: one pass per step.",
				"--high-noise-cfg-scale": "The Lightning LoRAs are made for CFG 1: one pass per step. stable-diffusion.cpp master-1116 and later builds do not have this flag. On those builds, toolchest leaves it out, and the high-noise expert uses --cfg-scale 1.",
				"--flow-shift":           "The shift of lightx2v's own Lightning workflow.",
				"--temporal-tiling":      "Decodes the video a few frames at a time, as the Wan2.2 I2V A14B sets do, to lower the decode's peak VRAM use.",
				"--backend te=cpu":       "Runs the text model on the CPU. stable-diffusion.cpp already takes it off the GPU before it samples, so this saves little VRAM here.",
			},
			Capabilities:  []string{CapText},
			License:       "Apache-2.0",
			Notes:         "Wan2.2 T2V A14B with lightx2v's Lightning LoRAs (250928): text-to-video with 2 steps per expert, much faster than the 20-step set. About 1 minute for a 2-second 832×480 video on a Radeon AI PRO R9700. Every size up to Full fits that 32 GB card, just: Medium and Full reserve 30.8 GiB, all it can give, and decode in smaller pieces. Up to 5 seconds at 1280×720, 16 fps. Shares its experts, text model and VAE with Wan2.2 T2V A14B.",
			DefaultWidth:  832,
			DefaultHeight: 480,
			DefaultFrames: 33,
			DefaultFPS:    16,
			MaxFrames:     81,
			MaxWidth:      1280,
			MaxHeight:     720,
			VideoSizes: []VideoSize{
				{Label: "Short", Frames: 33, Width: 832, Height: 480},
				{Label: "Medium", Frames: 49, Width: 1280, Height: 720},
				{Label: "Full", Frames: 81, Width: 1280, Height: 720},
			},
			// Measured 2026-11-25 (R9700, sd.cpp master-1132, one step on
			// each expert): Short 27.4 GiB in 1.5 min; Medium 31.2 GiB in 4
			// min; Full 31.1 GiB in 7 min. Medium and Full reserve 30.8 GiB,
			// all the card can give, with the peak within the 1 GiB the
			// backend's own limit does not count. The two LoRAs (1.8 GB)
			// make it need more than the 20-step set.
			FullMeasureTime: "On a Radeon AI PRO R9700, measuring Full took about 7 minutes (Short about 1.5).",
			// The Wan2.1 VAE scales by 8 and the model patches by 2.
			SizeMultiple: 16,
		},
		{
			ID:     "wan22-s2v-14b",
			Name:   "Wan2.2 S2V 14B (Q4)",
			Kind:   KindVideo,
			Recipe: "wan22-s2v",
			Components: []Component{
				{Slot: "diffusion_model", Repo: "QuantStack/Wan2.2-S2V-14B-GGUF", File: "Wan2.2-S2V-14B-Q4_K_M.gguf", Bytes: 13861697120},
				umt5Q8,
				wav2vec2Large,
				wan21VAE,
			},
			// The wan22-s2v recipe's defaults, plus the A14B sets' tiling and
			// text model placement: S2V uses the same Wan2.1 VAE.
			LaunchArgs: []string{"--steps", "20", "--cfg-scale", "4.5", "--flow-shift", "3", "--sampling-method", "euler",
				"--diffusion-fa", "--temporal-tiling", "--backend", "te=cpu"},
			FlagNotes: map[string]string{
				"--temporal-tiling": "With --vae-tiling, the Wan2.1 VAE hung while it read the start image on ROCm (Wan2.2 I2V A14B, the same VAE). This flag tiles only the decode.",
				"--backend te=cpu":  "Runs the text model on the CPU, as on the other Wan sets.",
			},
			Capabilities: []string{CapStartImage, CapAudio},
			License:      "Apache-2.0",
			Notes: "Speech-to-video: makes the person in a start image speak or sing along with an audio track (WAV, MP3 or FLAC). Needs both. " +
				"With no length given, the video is as long as the audio, up to 5 seconds at 1280×720 and 16 fps. " +
				"Newer sd-server builds put the audio in the WebM; older ones make a silent video. Shares its text model and VAE with Wan2.2 I2V A14B. " +
				"A 3-second 832×480 video takes about 11 minutes on a Radeon AI PRO R9700 and about 18 on an RTX A4000.",
			// 81 frames is 5 s at 16 fps, the model's only rate.
			DefaultWidth:  832,
			DefaultHeight: 480,
			DefaultFrames: 33,
			DefaultFPS:    16,
			MaxFrames:     81,
			MaxWidth:      1280,
			MaxHeight:     720,
			VideoSizes: []VideoSize{
				{Label: "Short", Frames: 33, Width: 832, Height: 480},
				{Label: "Medium", Frames: 49, Width: 1280, Height: 720},
				{Label: "Full", Frames: 81, Width: 1280, Height: 720},
			},
			// Field test, 2026-11-22, sd.cpp master-1116-bf31b9c (PR #686),
			// re-measured with the GPU buffer cache off (#688): R9700 Short
			// peaked at 24.1 GiB (whole decode; 27.6 GiB with the cache),
			// Medium 17.6 GiB and Full 22.0 GiB (both decoded in pieces, the
			// same with or without the cache). A4000 Short 11.7 GiB (14.1
			// with the cache) and 49 frames at 832x480 12.6 GiB. Real videos:
			// 49 frames 832x480 in 11 min (R9700) and 18 min (A4000), 81
			// frames 832x480 in 20 min (R9700).
			FullMeasureTime: "On a Radeon AI PRO R9700, measuring Short took about 2 minutes, and Full about 7.",
			// The Wan2.1 VAE scales by 8 and the model patches by 2.
			SizeMultiple: 16,
		},
		{
			ID:     "ltx23-distilled",
			Name:   "LTX-2.3 distilled 1.1 (Q4)",
			Kind:   KindVideo,
			Recipe: "ltx23-distilled",
			Components: []Component{
				{Slot: "diffusion_model", Repo: "unsloth/LTX-2.3-GGUF", File: "distilled-1.1/ltx-2.3-22b-distilled-1.1-Q4_K_M.gguf", Bytes: 14194441248},
				{Slot: "llm", Repo: "unsloth/gemma-3-12b-it-GGUF", File: "gemma-3-12b-it-Q4_K_M.gguf", Bytes: 7300778336},
				{Slot: "embeddings_connectors", Repo: "unsloth/LTX-2.3-GGUF", File: "text_encoders/ltx-2.3-22b-dev_embeddings_connectors.safetensors", Bytes: 2312144712},
				{Slot: "vae", Repo: "unsloth/LTX-2.3-GGUF", File: "vae/ltx-2.3-22b-dev_video_vae.safetensors", Bytes: 1452256522},
				{Slot: "audio_vae", Repo: "unsloth/LTX-2.3-GGUF", File: "vae/ltx-2.3-22b-dev_audio_vae.safetensors", Bytes: 364853140},
			},
			// The ltx23-distilled recipe's defaults. LTX sizes are multiples
			// of 32: sd-server rounds other sizes up (1280×720 becomes
			// 1280×736), which the user chose to allow. --temporal-tiling
			// and not --vae-tiling: sd.cpp master-1015's spatially tiled
			// LTX video decode stopped progressing on ROCm (the R9700 sat
			// idle in it for two hours). Tiling only in time, 121 frames of
			// 1280×736 peaked at 29.6 GiB under a 28.4 GiB limit, against
			// 30.9 GiB untiled, so Full fits a 32 GB card; the decode took
			// 38 s against 28 s, with no seams between the tiles.
			LaunchArgs: []string{"--steps", "8", "--cfg-scale", "1", "--sampling-method", "euler", "--diffusion-fa", "--temporal-tiling", "--backend", "te=cpu"},
			FlagNotes: map[string]string{
				"--temporal-tiling": "The tiled LTX video decode (--vae-tiling) stopped making progress on ROCm. Tiled only in time, a Full video (121 frames at 1280×736) peaked at 29.6 GiB against 30.9 GiB untiled, so it fits a 32 GB card.",
				"--backend te=cpu":  "Runs the 12B Gemma text model on the CPU. This saved about 3 GiB at Full, enough for Full to fit a 32 GB card.",
			},
			Capabilities: []string{CapText, CapStartImage, CapEndImage},
			License:      "LTX-2 Community Licence (free under US$10M yearly revenue); text model: Gemma Terms of Use",
			Notes:        "Text-to-video, image-to-video and start-and-end videos with sound, 8 steps. WebM has a sound track; animated WebP is silent. Up to 5 seconds at 1280×720 (sd-server makes it 1280×736). On a Radeon AI PRO R9700 (32 GB): about 35 s for Short (33 frames, 768×512); about 4.5 minutes for 5 s at 1280×720 (reservation 27.7 GiB, measured at Full, text model on the CPU); about 11 minutes with a start and an end image. On a 16 GB RTX A4000 with the text model on the CPU: Medium and Full fit in 13.8 GiB, all the card can give, with the rest in system RAM; stable-diffusion.cpp still crashed there now and then (\"CONCAT failed\"). Licence: free unless the organisation makes US$10 million a year or more; terms at https://huggingface.co/Lightricks/LTX-2.3. Its Gemma 3 text model is under the Gemma Terms of Use.",
			// 121 frames is 5 s at 24 fps.
			DefaultWidth:  768,
			DefaultHeight: 512,
			DefaultFrames: 33,
			DefaultFPS:    24,
			MaxFrames:     121,
			MaxWidth:      1280,
			MaxHeight:     720,
			VideoSizes: []VideoSize{
				{Label: "Short", Frames: 33, Width: 768, Height: 512},
				{Label: "Medium", Frames: 65, Width: 1280, Height: 720},
				{Label: "Full", Frames: 121, Width: 1280, Height: 720},
			},
			// Measured 2026-10-29 with the one-step Measure and the text
			// model on the CPU: Full granted in 123 s, peak 26.3 GiB.
			FullMeasureTime: "On a Radeon AI PRO R9700, measuring Full took about 2 minutes.",
			// The LTX VAE scales by 32.
			SizeMultiple: 32,
		},
		{
			// LTX-2.5 (Lightricks, August 2026): the distilled weights with
			// sd.cpp's ltx25-dev recipe, which is the only LTX-2.5 recipe
			// (sd.cpp master-833 and later). The recipe's defaults are the
			// dev model's (20 steps, CFG 3); the flags below are the
			// distilled pipeline's.
			ID:     "ltx25-distilled",
			Name:   "LTX-2.5 distilled (Q4)",
			Kind:   KindVideo,
			Recipe: "ltx25-dev",
			Components: []Component{
				// Unsloth's dynamic Q4: 0.4 GB more than Q4_K_M, with less
				// error against bf16 (19.4 against 18.1 dB PSNR, Unsloth's
				// table). The GGUF holds the embeddings connectors.
				{Slot: "diffusion_model", Repo: "unsloth/LTX-2.5-GGUF", File: "distilled/ltx-2.5-22b-distilled-UD-Q4_K_XL.gguf", Bytes: 14000234880},
				// LTX's own Gemma 4 12B with the text projection; stock Gemma
				// 4 does not work. There is no GGUF of it that sd.cpp is
				// known to read, so the bf16 file is converted to Q8_0 as
				// it loads (--tensor-type-rules).
				{Slot: "llm", Repo: "unsloth/LTX-2.5-GGUF", File: "text_encoders/gemma4-12b-with-proj-ltx-2.5-bf16.safetensors", Bytes: 26263858182},
				// The conv VAE: sd.cpp does not implement the default
				// ltx-2.5-video-vae-bf16 file, a diffusion decoder.
				{Slot: "vae", Repo: "unsloth/LTX-2.5-GGUF", File: "vae/ltx-2.5-video-vae-conv-bf16.safetensors", Bytes: 1452269922},
				{Slot: "audio_vae", Repo: "unsloth/LTX-2.5-GGUF", File: "vae/ltx-2.5-audio-vae-bf16.safetensors", Bytes: 364866540},
			},
			// Plain 8-step euler, as the LTX-2.3 set. Lightricks' distilled
			// schedule (--sigmas with DISTILLED_SIGMA_VALUES) was tried on an
			// RTX A4000 (2026-11-25, two prompts, seed 42): just as fast,
			// but softer, with less detail in skin, rock and cloth, so the
			// user chose plain euler. The LTX-2.3 set's --temporal-tiling
			// and text model on the CPU, for the same reasons.
			LaunchArgs: []string{"--steps", "8", "--cfg-scale", "1", "--sampling-method", "euler",
				"--diffusion-fa", "--temporal-tiling",
				"--backend", "te=cpu", "--tensor-type-rules", `^text_encoders\.llm\.=q8_0`},
			FlagNotes: map[string]string{
				"--temporal-tiling":   "The tiled LTX video decode (--vae-tiling) stopped making progress on ROCm with LTX-2.3. Tiled only in time, the decode needs less VRAM and has no seams.",
				"--backend te=cpu":    "Runs the 12B Gemma 4 text model on the CPU, which leaves the card's VRAM to the video model. It adds about 65 s to each video (on a Ryzen 9 3950X).",
				"--tensor-type-rules": "Converts the bf16 Gemma 4 text model to Q8_0 as it loads, so it uses about 13 GB of system RAM, not 26 GB. Lightricks publishes it only as bf16.",
			},
			Capabilities: []string{CapText, CapStartImage, CapEndImage},
			License:      "LTX-2.x Community Licence (free under US$10M yearly revenue); text model: Gemma Terms of Use",
			Notes:        "The newest LTX model: text-to-video, image-to-video and start-and-end videos with sound, 8 steps. Lightricks says its Gemma 4 text model follows long prompts (several people, camera moves, lighting) better than LTX-2.3's. WebM has a sound track; animated WebP is silent. Up to 5 seconds at 1280×720 (sd-server makes it 1280×736). The text model is a 26 GB download and uses about 13 GB of system RAM; on the CPU it takes about 60 s per video. On a Radeon AI PRO R9700 (32 GB, ROCm, stable-diffusion.cpp master-1132): about 3 minutes 45 seconds for 5 s at 1280×720 (sampling 110 s, decode 40 s), with about 22 GiB of VRAM and 20 GB of system RAM in use. On a 16 GB RTX A4000 (CUDA, stable-diffusion.cpp master-1132): about 110 s for Short and 4 minutes for Medium (65 frames at 1280×720), with 31 GB of system RAM in use. Full (121 frames at 1280×720) came out all white there, with and without flash attention: stable-diffusion.cpp produced no picture. 121 frames at 768×512 and 33 frames at 1280×720 worked. On the R9700, Full works. stable-diffusion.cpp has no multishot scenes and no automatic length for LTX-2.5. Licence: free unless the organisation makes US$10 million a year or more; terms at https://huggingface.co/Lightricks/LTX-2.5. Its Gemma 4 text model is under the Gemma Terms of Use.",
			// 121 frames is 5 s at 24 fps.
			DefaultWidth:  768,
			DefaultHeight: 512,
			DefaultFrames: 33,
			DefaultFPS:    24,
			MaxFrames:     121,
			MaxWidth:      1280,
			MaxHeight:     720,
			VideoSizes: []VideoSize{
				{Label: "Short", Frames: 33, Width: 768, Height: 512},
				{Label: "Medium", Frames: 65, Width: 1280, Height: 720},
				{Label: "Full", Frames: 121, Width: 1280, Height: 720},
			},
			// Not measured yet; LTX-2.3's figure until the field test.
			FullMeasureTime: "Not measured yet. On a Radeon AI PRO R9700, measuring Full for LTX-2.3 took about 2 minutes; the first load of LTX-2.5 takes longer, as the text model is converted.",
			// The LTX VAE scales by 32.
			SizeMultiple: 32,
		},
		hunyuanEntry("hunyuan15-i2v-480p-step-distilled", "HunyuanVideo 1.5 I2V 480p step-distilled", "hunyuan-video-15-i2v",
			// No GGUF of the step-distilled model exists. The scaled fp8 file
			// (8.3 GB) made the same video as the fp16 one (16.7 GB) and as
			// the fp16 one converted to Q8_0 as it loaded, with the least
			// VRAM (24.3 GiB against 29.2 and 24.8) and the quickest load
			// (5.6 s against 23.5 and 9.5); R9700, 2026-10-29.
			Component{Slot: "diffusion_model", Repo: hunyuanRepo, File: "split_files/diffusion_models/hunyuanvideo1.5_480p_i2v_step_distilled_fp8_scaled.safetensors", Bytes: 8335127098},
			false, "8", "1", "7",
			"Image-to-video at 848×480 in 8 steps, the fastest HunyuanVideo 1.5 set (Tencent suggests 8 or 12 steps). Needs a start image. "+
				hunyuan480Fit+" A 33-frame video took about 2 minutes.",
			"On a Radeon AI PRO R9700, measuring Full took about 4 minutes."),
		hunyuanEntry("hunyuan15-i2v-480p-cfg-distilled", "HunyuanVideo 1.5 I2V 480p CFG-distilled (Q8)", "hunyuan-video-15-i2v",
			hunyuanGGUF("I2V_480p", "480p_distilled/hunyuanvideo1.5_480p_i2v_cfg_distilled-Q8_0.gguf"), false, "50", "1", "5",
			"Image-to-video at 848×480, 50 steps. CFG-distilled: one pass per step, so about twice as fast as the base 480p I2V set. Needs a start image. "+
				hunyuan480Fit+" A 33-frame video took about 8 minutes.",
			"On a Radeon AI PRO R9700, measuring Full took about 4 minutes."),
		hunyuanEntry("hunyuan15-i2v-480p", "HunyuanVideo 1.5 I2V 480p (Q8)", "hunyuan-video-15-i2v",
			hunyuanGGUF("I2V_480p", "480p/hunyuanvideo1.5_480p_i2v-Q8_0.gguf"), false, "50", "6", "5",
			"Image-to-video at 848×480, 50 steps, the base 480p model of Tencent. Needs a start image. "+
				hunyuan480Fit+" A 33-frame video took about 16 minutes.",
			"On a Radeon AI PRO R9700, measuring Full took about 6 minutes."),
		hunyuanEntry("hunyuan15-i2v-720p-cfg-distilled", "HunyuanVideo 1.5 I2V 720p CFG-distilled (Q8)", "hunyuan-video-15-i2v",
			hunyuanGGUF("I2V_720p", "720p_distilled/hunyuanvideo1.5_720p_i2v_cfg_distilled-Q8_0.gguf"), true, "50", "1", "7",
			"Image-to-video at 1280×720, 50 steps. CFG-distilled: one pass per step, so about twice as fast as the base 720p I2V set. Needs a start image. "+
				hunyuan720Fit+" A 5-second video took about 67 minutes.",
			hunyuan720Measure),
		hunyuanEntry("hunyuan15-i2v-720p", "HunyuanVideo 1.5 I2V 720p (Q8)", "hunyuan-video-15-i2v",
			hunyuanGGUF("I2V_720p", "720p/hunyuanvideo1.5_720p_i2v-Q8_0.gguf"), true, "50", "6", "7",
			"Image-to-video at 1280×720, 50 steps, the base 720p model of Tencent with the most detail. Needs a start image. "+
				hunyuan720Fit+" Not timed; expect about twice the 67 minutes of the CFG-distilled 720p set for a 5-second video.",
			hunyuan720Measure),
		hunyuanEntry("hunyuan15-t2v-480p-cfg-distilled", "HunyuanVideo 1.5 T2V 480p CFG-distilled (Q8)", "hunyuan-video-15-t2v",
			hunyuanGGUF("T2V_480p", "480p_distilled/hunyuanvideo1.5_480p_t2v_cfg_distilled-Q8_0.gguf"), false, "50", "1", "5",
			"Text-to-video at 848×480, 50 steps. CFG-distilled: one pass per step, so about twice as fast as the base 480p T2V set. "+
				hunyuan480Fit+" A 33-frame video took about 8 minutes.",
			"On a Radeon AI PRO R9700, measuring Full took about 4 minutes."),
		hunyuanEntry("hunyuan15-t2v-480p", "HunyuanVideo 1.5 T2V 480p (Q8)", "hunyuan-video-15-t2v",
			hunyuanGGUF("T2V_480p", "480p/hunyuanvideo1.5_480p_t2v-Q8_0.gguf"), false, "50", "6", "5",
			"Text-to-video at 848×480, 50 steps, the base 480p model of Tencent. "+
				hunyuan480Fit+" A 33-frame video took about 16 minutes.",
			"On a Radeon AI PRO R9700, measuring Full took about 6 minutes."),
		hunyuanEntry("hunyuan15-t2v-720p", "HunyuanVideo 1.5 T2V 720p (Q8)", "hunyuan-video-15-t2v",
			hunyuanGGUF("T2V_720p", "720p/hunyuanvideo1.5_720p_t2v-Q8_0.gguf"), true, "50", "6", "9",
			"Text-to-video at 1280×720, 50 steps, the base 720p model of Tencent with the most detail. There is no CFG-distilled 720p T2V model yet. "+
				hunyuan720Fit+" A 33-frame video took about 70 minutes on an older build (master-1015).",
			hunyuan720Measure),
		{
			ID:         "ace-step-turbo",
			Name:       "ACE-Step 1.5 turbo",
			Kind:       KindAce,
			Components: aceComponents("acestep-v15-turbo-Q8_0.gguf", 2549528000),
			License:    "MIT",
			Notes:      "Songs with vocals and lyrics, 8 steps. Shares three files with ACE-Step 1.5 XL SFT.",
		},
		{
			ID:         "ace-step-xl-sft",
			Name:       "ACE-Step 1.5 XL SFT",
			Kind:       KindAce,
			Components: aceComponents("acestep-v15-xl-sft-Q8_0.gguf", 5305828704),
			License:    "MIT",
			Notes:      "Higher quality, 50 steps. A 60-second song in about 17–19 s on a Radeon AI PRO R9700, with a peak of about 7 GB of VRAM. Cannot add, pull out or complete instruments (use XL base). Shares three files with ACE-Step 1.5 turbo.",
		},
		{
			ID:         "ace-step-xl-base",
			Name:       "ACE-Step 1.5 XL base",
			Kind:       KindAce,
			Components: aceComponents("acestep-v15-xl-base-Q8_0.gguf", 5305828704),
			StemTasks:  true,
			License:    "MIT",
			Notes:      "The set that can add, pull out or complete instruments in a song, 50 steps. Shares three files with the other ACE-Step sets.",
		},
		{
			ID:         "acemusic-v1-flash",
			Name:       "ACE Music v1 Flash",
			Kind:       KindAceMusic,
			Components: aceMusicComponents(),
			License:    "ACE Music v1 Flash Community License",
			LicenseURL: AceMusicLicenseURL,
			// Section 3 of the license: shown, as a link, wherever the
			// model is offered.
			Attribution: &Attribution{Text: "ACE Music", URL: AceMusicAttributionURL},
			Notes: "Songs with vocals and lyrics, with better sound than ACE-Step. AMD and NVIDIA GPUs. " +
				"Runs in a container (acemusic-rocm or acemusic-cuda), so the app needs a container engine; " +
				"NVIDIA also needs driver 580 or later and the NVIDIA Container Toolkit. " +
				"A 3-minute song in about 100 s on an RX 9070 XT, with a peak of about 9.6 GiB of VRAM. " +
				"The license needs a separate license from TimeDomain to offer music generation to other people as a service.",
		},
		{
			ID:   "real-esrgan-x4plus",
			Name: "Real-ESRGAN x4plus",
			Kind: KindUpscale,
			Components: []Component{
				{Slot: UpscalerSlot, Repo: "Comfy-Org/Real-ESRGAN", File: "RealESRGAN_x4plus.safetensors", Bytes: 66857836},
			},
			Scale:   4,
			License: "BSD-3-Clause",
			Notes:   "Makes an image 4 times larger and sharper, for /v1/images/upscale; no prompt. 768×768 to 3072×3072 in about 13 s on a Radeon AI PRO R9700, with about 1 GiB of VRAM. The result has no transparency.",
		},
		{
			ID:     "relayvsr-x2",
			Name:   "RelayVSR ×2",
			Kind:   KindVUpscale,
			Recipe: "relayvsr",
			Components: []Component{
				{Slot: "dit", Repo: "Comfy-Org/RelayVSR", File: "diffusion_models/relayvsr_x2_lightx2v_int8_convrot.safetensors", Bytes: 5163295248},
				{Slot: "vae", Repo: "Comfy-Org/RelayVSR", File: "vae/relayvsr_flash_vae_x2_fp32.safetensors", Bytes: 127759464},
			},
			Scale:   2,
			License: "Apache-2.0",
			Notes:   "Makes a video 2 times larger and sharper, and keeps it steady from frame to frame. Works on windows of 16 frames by default. 81 frames at 832×480 took about 30 s and 10 GiB on an RTX A4000, and about 70 s and 11 GiB on a Radeon AI PRO R9700. " + vupscaleNote,
		},
		{
			ID:     "relayvsr-x4",
			Name:   "RelayVSR ×4",
			Kind:   KindVUpscale,
			Recipe: "relayvsr",
			Components: []Component{
				{Slot: "dit", Repo: "Comfy-Org/RelayVSR", File: "diffusion_models/relayvsr_x4_int8_convrot.safetensors", Bytes: 5164179952},
				{Slot: "vae", Repo: "Comfy-Org/RelayVSR", File: "vae/relayvsr_flash_vae_x4_fp32.safetensors", Bytes: 127759784},
			},
			Scale:   4,
			License: "Apache-2.0",
			Notes:   "Makes a video 4 times larger and sharper, and keeps it steady from frame to frame. Works on windows of 16 frames by default. 81 frames at 832×480 took about 5 min and 27 GiB on a Radeon AI PRO R9700; on a 16 GiB card only smaller clips fit (512×288: 12 GiB). " + vupscaleNote,
		},
		{
			ID:     "seedvr2-3b",
			Name:   "SeedVR2 3B",
			Kind:   KindVUpscale,
			Recipe: "seedvr2",
			Components: []Component{
				{Slot: "dit", Repo: "Comfy-Org/SeedVR2", File: "diffusion_models/seedvr2_3b_int8_convrot.safetensors", Bytes: 3458259704},
				{Slot: "vae", Repo: "Comfy-Org/SeedVR2", File: "vae/seedvr2_ema_vae_fp16.safetensors", Bytes: 501324814},
			},
			Scale:   2,
			License: "Apache-2.0",
			Notes:   "Makes a video 2 times larger and restores detail. Each frame is treated on its own by default (about 11 GiB; 81 frames at 832×480 in 4–5 min); a larger window gives smoother motion but needs much more VRAM (window 5: 24 GiB). " + vupscaleNote,
		},
	}, slices.Concat(audioCppEntries(), trellisEntries(), skinTokensEntries())...)
}

// LookupCatalog returns the catalog entry with the given ID.
func LookupCatalog(id string) (CatalogEntry, bool) {
	for _, e := range Catalog() {
		if e.ID == id {
			return e, true
		}
	}
	return CatalogEntry{}, false
}

// MadeSize is the size sd-server makes for a requested width and height:
// each rounded up to the set's SizeMultiple. A set whose multiple is not
// known keeps the size asked for.
func (m ModelSet) MadeSize(width, height int) (int, int) {
	k := m.SizeMultiple()
	if k <= 1 {
		return width, height
	}
	up := func(n int) int { return (n + k - 1) / k * k }
	return up(width), up(height)
}

// SizeMultiple is what sd-server rounds a video set's width and height up
// to: the catalog entry's current value, else the recipe's (so custom sets
// have it too), else 0 when it is not known.
func (m ModelSet) SizeMultiple() int {
	if e, ok := m.catalogEntry(); ok && e.SizeMultiple > 0 {
		return e.SizeMultiple
	}
	return RecipeSizeMultiple(m.Recipe)
}

// catalogEntry returns the catalog entry of a catalog set.
func (m ModelSet) catalogEntry() (CatalogEntry, bool) {
	if m.CatalogID == "" {
		return CatalogEntry{}, false
	}
	return LookupCatalog(m.CatalogID)
}

// CurrentCapabilities returns what a set can do. A catalog set takes its
// catalog entry's current list, as RunArgs takes its flags, so a fix to
// the catalog also reaches sets downloaded before it. The set keeps the
// list it was saved with when the entry has a slot the set lacks: its
// files were copied at download, and an ability that needs the new file
// would not work. A custom set keeps its own list.
func (m ModelSet) CurrentCapabilities() []string {
	e, ok := m.catalogEntry()
	if !ok {
		return m.Capabilities
	}
	for _, c := range e.Components {
		if !slices.ContainsFunc(m.Components, func(own Component) bool { return own.Slot == c.Slot }) {
			return m.Capabilities
		}
	}
	return e.Capabilities
}

// FixedFPS is the only frame rate the set's model makes, from its recipe
// (the active build's recipe book), or 0 when it makes any. Worked out at
// run time, so it holds for catalog and custom sets alike.
func (m ModelSet) FixedFPS() int {
	if r, ok := ActiveRecipes().Get(m.Recipe); ok {
		return r.FixedFPS
	}
	return 0
}

// MaxEditImages is how many reference images one edit can take: the
// limit of the set's model (RecipeMaxEditImages), or 0 when the set
// cannot edit or the limit is not known.
func (m ModelSet) MaxEditImages() int {
	if !slices.Contains(m.CurrentCapabilities(), CapEdit) {
		return 0
	}
	return RecipeMaxEditImages[m.Recipe]
}

// DefaultMeasureEditImages is how many reference images Measure offers a
// set's test edit: its limit, but no more than 4, since each one makes the
// edit slower and larger (FLUX.3 Image Klein with 10 at 1024x1024 still
// ran after 10 minutes, at 18.5 GiB; R9700, 2026-10-31). 4 when the limit
// is not known; 0 for a set that cannot edit.
func (m ModelSet) DefaultMeasureEditImages() int {
	if !slices.Contains(m.CurrentCapabilities(), CapEdit) {
		return 0
	}
	if n := m.MaxEditImages(); n > 0 {
		return min(n, 4)
	}
	return 4
}

// EditImageLimit is how many reference images one edit to inst may have:
// the count it was measured with, as its reservation holds that edit,
// and never more than the model takes (ModelSet.MaxEditImages). An
// instance measured before the count was recorded takes the model's
// limit. 0 means no limit is known, or the set cannot edit.
func EditImageLimit(inst Instance, set ModelSet) int {
	if !slices.Contains(set.CurrentCapabilities(), CapEdit) {
		return 0
	}
	model, measured := set.MaxEditImages(), inst.MeasuredEditImages
	switch {
	case measured == 0:
		return model
	case model == 0:
		return measured
	}
	return min(model, measured)
}

// UpscaleScale is how many times larger an upscaler set makes an image,
// or a video upscaler set a clip:
// the catalog's value, or a custom set's own Scale; 0 when not known.
func (m ModelSet) UpscaleScale() int {
	if e, ok := m.catalogEntry(); ok {
		return e.Scale
	}
	return m.Scale
}

// HasStemTasks reports whether a music set can run lego, extract and
// complete, which need a base DiT. A custom set says so itself
// (StemTasks); a catalog set takes its catalog entry's current value.
// A custom set saved before the field existed is guessed from its DiT's
// file name: every ACE-Step base GGUF we know of says "base" in it, and
// acestep.cpp itself can't tell SFT from base.
func (m ModelSet) HasStemTasks() bool {
	if m.StemTasks != nil {
		return *m.StemTasks
	}
	if e, ok := m.catalogEntry(); ok {
		return e.StemTasks
	}
	for _, c := range m.Components {
		name := c.File
		if c.Path != "" {
			name = c.Path
		}
		if c.Slot == "dit" && strings.Contains(strings.ToLower(filepath.Base(name)), "base") {
			return true
		}
	}
	return false
}

// RunArgs returns the backend flags a set runs with. A catalog set takes
// its catalog entry's current flags, so a change to the catalog also
// reaches sets downloaded before it; a custom set keeps its own.
func (m ModelSet) RunArgs() []string {
	if m.CatalogID != "" {
		for _, e := range Catalog() {
			if e.ID == m.CatalogID {
				return e.LaunchArgs
			}
		}
	}
	return m.LaunchArgs
}

// SlotSuggestion is a file a catalog set uses for one slot, offered when
// a custom set's slot is filled from Hugging Face.
type SlotSuggestion struct {
	SetName, Repo, File string
	Bytes               int64
}

// SlotSuggestions are the files that catalog sets of the kind use for
// the slot, in catalog order, each file once. For sd and video the set
// must also follow the recipe; ACE-Step and upscale sets match by kind
// alone.
func SlotSuggestions(kind BackendKind, recipe, slot string) []SlotSuggestion {
	var out []SlotSuggestion
	seen := map[string]bool{}
	for _, e := range Catalog() {
		if e.Kind != kind || ((kind == KindSD || kind == KindVideo || kind == KindVUpscale) && e.Recipe != recipe) {
			continue
		}
		for _, c := range e.Components {
			if c.Slot != slot || c.Repo == "" || seen[c.Repo+"/"+c.File] {
				continue
			}
			seen[c.Repo+"/"+c.File] = true
			out = append(out, SlotSuggestion{SetName: e.Name, Repo: c.Repo, File: c.File, Bytes: c.Bytes})
		}
	}
	return out
}
