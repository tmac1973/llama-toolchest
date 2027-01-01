package generation

import (
	"path"
	"slices"
	"strings"
	"testing"

	"github.com/tmac1973/llama-toolchest/internal/builder"
)

// Every slot a video recipe can take must have an sd-server flag, or a
// set using it could not be launched. LoRA slots are the exception: they
// go to sd-server as one --lora-model-dir.
func TestVideoRecipeSlotsHaveFlags(t *testing.T) {
	for _, r := range append(availableRecipes(KindSD), availableRecipes(KindVideo)...) {
		for _, slot := range r.Slots.Slots() {
			if _, lora := LoraSlots[slot]; !lora && sdSlotFlags[slot] == "" {
				t.Errorf("%s: slot %q has no sd-server flag", r.ID, slot)
			}
		}
		if r.Kind == KindVideo && len(RecipeCapabilities(r.ID, nil)) == 0 {
			t.Errorf("%s: no capabilities", r.ID)
		}
	}
}

// Image and video recipes are kept apart: an image recipe makes no video
// set, nor a video recipe an image set.
func TestValidateComponentsKeepsKindsApart(t *testing.T) {
	ti2v := []Component{{Slot: "diffusion_model"}, {Slot: "t5xxl"}, {Slot: "vae"}}
	if err := ValidateComponents(KindVideo, "wan22-ti2v-5b", ti2v); err != nil {
		t.Errorf("valid TI2V set: %v", err)
	}
	if err := ValidateComponents(KindSD, "wan22-ti2v-5b", ti2v); err == nil || !strings.Contains(err.Error(), "video recipe") {
		t.Errorf("video recipe for an image set: %v", err)
	}
	ming := []Component{{Slot: "diffusion_model"}, {Slot: "llm"}, {Slot: "tokenizer"}, {Slot: "vae"}}
	if err := ValidateComponents(KindVideo, "ming-image", ming); err == nil || !strings.Contains(err.Error(), "image recipe") {
		t.Errorf("image recipe for a video set: %v", err)
	}
	pair := []Component{{Slot: "diffusion_model"}, {Slot: "t5xxl"}, {Slot: "vae"}}
	if err := ValidateComponents(KindVideo, "wan22-i2v", pair); err == nil || !strings.Contains(err.Error(), "high_noise_diffusion_model") {
		t.Errorf("A14B pair without its high-noise expert: %v", err)
	}
}

func TestVideoRecipeCapabilities(t *testing.T) {
	for recipe, want := range map[string][]string{
		"wan22-ti2v-5b":   {CapText, CapStartImage},
		"wan22-i2v":       {CapStartImage, CapEndImage},
		"wan22-t2v":       {CapText},
		"ltx23-distilled": {CapText, CapStartImage, CapEndImage},
		"ltx25-dev":       {CapText, CapStartImage, CapEndImage},
		"wan22-s2v":       {CapStartImage, CapAudio},
	} {
		if got := RecipeCapabilities(recipe, nil); !slices.Equal(got, want) {
			t.Errorf("%s = %v, want %v", recipe, got, want)
		}
	}
	got := RecipeCapabilities("wan22-ti2v-5b", nil)
	got[0] = "changed"
	if RecipeCapabilities("wan22-ti2v-5b", nil)[0] != CapText {
		t.Error("RecipeCapabilities hands out a shared slice")
	}
}

// Video recipe IDs list the catalog's video recipes first, then the rest,
// and never an image recipe.
func TestVideoRecipeIDs(t *testing.T) {
	got := VideoRecipeIDs()
	if len(got) != len(availableRecipes(KindVideo)) || got[0] != "wan22-ti2v-5b" {
		t.Errorf("VideoRecipeIDs = %v, want every available video recipe, the catalog's first", got)
	}
	for _, id := range Recipes() {
		if r, _ := ActiveRecipes().Get(id); r.Kind != KindSD {
			t.Errorf("Recipes lists video recipe %s", id)
		}
	}
}

// A video set launches sd-server like an image set, with a flag for each
// of its files, including the second expert of a Wan2.2 A14B pair.
func TestLaunchSpecVideo(t *testing.T) {
	set := ModelSet{ID: "pair", Kind: KindVideo, Recipe: "wan22-i2v", Complete: true, Components: []Component{
		{Slot: "diffusion_model", Path: "/m/low.gguf"},
		{Slot: "high_noise_diffusion_model", Path: "/m/high.gguf"},
		{Slot: "t5xxl", Path: "/m/umt5.gguf"},
		{Slot: "vae", Path: "/m/vae.safetensors"},
	}}
	inst := Instance{ID: "pair", Port: 8090, ReservedMiB: 20480}
	build := builder.BuildResult{ID: "sd-x-rocm", Profile: "rocm", BinaryPath: "/b/sd-x-rocm/sd-server"}
	cfg, err := LaunchSpec(inst, set, build, "0.0.0.0", t.TempDir(), LaunchOptions{})
	if err != nil {
		t.Fatal(err)
	}
	args := strings.Join(cfg.Args, " ")
	for _, want := range []string{"--diffusion-model /m/low.gguf", "--high-noise-diffusion-model /m/high.gguf", "--t5xxl /m/umt5.gguf", "--max-vram 18.0"} {
		if !strings.Contains(args, want) {
			t.Errorf("args %q lack %q", args, want)
		}
	}
	if cfg.HealthURL != "http://127.0.0.1:8090/v1/models" {
		t.Errorf("health URL %q", cfg.HealthURL)
	}
}

// A video catalog set needs a test video and a ceiling at least as big.
func TestCatalogVideoSets(t *testing.T) {
	found := false
	for _, e := range Catalog() {
		if e.Kind != KindVideo {
			if e.DefaultFrames != 0 || e.MaxFrames != 0 {
				t.Errorf("%s: video fields on a %s set", e.ID, e.Kind)
			}
			continue
		}
		found = true
		if e.DefaultFrames <= 0 || e.DefaultFPS <= 0 || e.DefaultWidth <= 0 || e.DefaultHeight <= 0 {
			t.Errorf("%s: needs a test video size, length and frame rate", e.ID)
		}
		if e.MaxFrames < e.DefaultFrames || e.MaxWidth < e.DefaultWidth || e.MaxHeight < e.DefaultHeight {
			t.Errorf("%s: ceiling %dx%d %d frames is smaller than the test video", e.ID, e.MaxWidth, e.MaxHeight, e.MaxFrames)
		}
		if r, ok := ActiveRecipes().Get(e.Recipe); !ok || r.Kind != KindVideo {
			t.Errorf("%s: recipe %s is not a video recipe", e.ID, e.Recipe)
		}
		if e.SizeMultiple <= 0 {
			t.Errorf("%s: needs the size multiple sd-server rounds to", e.ID)
		}
		if caps := RecipeCapabilities(e.Recipe, nil); !slices.Equal(e.Capabilities, caps) {
			t.Errorf("%s: capabilities %v differ from its recipe's %v", e.ID, e.Capabilities, caps)
		}
	}
	if !found {
		t.Error("no video set in the catalog")
	}
}

// Every catalog file comes from a repo checked to be ungated, so a
// one-click download never needs a Hugging Face token. A new repo is
// checked by hand and added here.
func TestCatalogReposAllowed(t *testing.T) {
	allowed := []string{
		"black-forest-labs/FLUX.2-small-decoder",
		"city96/t5-v1_1-xxl-encoder-gguf",
		"Comfy-Org/Ming-Image",
		"Comfy-Org/Qwen-Image-2.1",
		"Comfy-Org/Qwen-Image_ComfyUI",
		"Comfy-Org/z_image_turbo",
		"inclusionAI/Ming-Image-0.1-Design",
		// MIT, not gated; checked 2026-11-27.
		"inclusionAI/Ming-Image-0.2-Design",
		"leejet/FLUX.2-klein-4B-GGUF",
		"leejet/flux-3-image-klein-GGUF",
		"leejet/Z-Image-Turbo-GGUF",
		"mradermacher/Qwen2.5-VL-7B-Instruct-GGUF",
		"Qwen/Qwen3-VL-4B-Instruct-GGUF",
		"Qwen/Qwen3-VL-8B-Instruct-GGUF",
		"Serveurperso/ACE-Step-1.5-GGUF",
		"silveroxides/Chroma1-Flash-GGUF",
		"silveroxides/Chroma-GGUF",
		"stabilityai/stable-diffusion-xl-base-1.0",
		"unsloth/Qwen3-4B-GGUF",
		"unsloth/Qwen3-4B-Instruct-2507-GGUF",
		"unsloth/Qwen-Image-2.1-Turbo-GGUF",
		"unsloth/Qwen-Image-Edit-2511-GGUF",
		"voltaire321/Ming-Image-0.1-Design-GGUF",
		// MIT, not gated; checked 2026-11-27.
		"voltaire321/Ming-Image-0.2-Design-GGUF",
		// Video sets.
		"QuantStack/Wan2.2-TI2V-5B-GGUF",
		"city96/umt5-xxl-encoder-gguf",
		"Comfy-Org/Wan_2.2_ComfyUI_Repackaged",
		"QuantStack/Wan2.2-I2V-A14B-GGUF",
		// Apache-2.0, not gated; checked 2026-11-25.
		"QuantStack/Wan2.2-T2V-A14B-GGUF",
		"QuantStack/Wan2.2-S2V-14B-GGUF",
		"Comfy-Org/Wan_2.1_ComfyUI_repackaged",
		"Kijai/WanVideo_comfy",
		"unsloth/LTX-2.3-GGUF",
		"unsloth/gemma-3-12b-it-GGUF",
		// Not gated; checked 2026-11-25 (Lightricks/LTX-2.5 is).
		"unsloth/LTX-2.5-GGUF",
		"Comfy-Org/Hunyuan-Video-1.5",
		"jayn7/HunyuanVideo-1.5_I2V_480p-GGUF",
		"jayn7/HunyuanVideo-1.5_I2V_720p-GGUF",
		"jayn7/HunyuanVideo-1.5_T2V_480p-GGUF",
		"jayn7/HunyuanVideo-1.5_T2V_720p-GGUF",
		// Upscaler sets.
		"Comfy-Org/Real-ESRGAN",
		// Video upscaler sets (Apache-2.0, not gated; checked 2026-11-24).
		"Comfy-Org/RelayVSR",
		"Comfy-Org/SeedVR2",
		// ACE Music (own community license, not gated; checked 2026-12-17).
		"ACE-Music/ACE-Music-V1-Flash",
		// audio.cpp sound-effect sets (not gated; checked 2026-12-18).
		"audio-cpp/audio.cpp-gguf",
		// TRELLIS.2 (MIT, its DINOv3 encoder under the DINOv3 License; not
		// gated; checked 2026-12-31).
		"ilintar/trellis2-gguf",
		// SkinTokens (MIT, not gated; checked 2027-01-01).
		"LocalAI-io/SkinTokens-GGUF",
	}
	for _, e := range Catalog() {
		for _, c := range e.Components {
			if !slices.Contains(allowed, c.Repo) {
				t.Errorf("%s/%s: repo %s is not on the checked list", e.ID, c.Slot, c.Repo)
			}
		}
	}
}

// The Wan2.2 A14B pair shares its text model with TI2V 5B, so the second
// set downloads it once, and it has both experts.
func TestCatalogWanSetsShareText(t *testing.T) {
	ti2v, _ := LookupCatalog("wan22-ti2v-5b")
	pair, ok := LookupCatalog("wan22-i2v-a14b")
	if !ok {
		t.Fatal("no wan22-i2v-a14b in the catalog")
	}
	t5 := func(e CatalogEntry) Component {
		for _, c := range e.Components {
			if c.Slot == "t5xxl" {
				return c
			}
		}
		return Component{}
	}
	if t5(ti2v) != t5(pair) || t5(pair).Repo == "" {
		t.Errorf("text models differ: %+v vs %+v", t5(ti2v), t5(pair))
	}
	slots := map[string]bool{}
	for _, c := range pair.Components {
		slots[c.Slot] = true
	}
	if !slots["diffusion_model"] || !slots["high_noise_diffusion_model"] {
		t.Errorf("slots %v, want both experts", slots)
	}
}

// The Lightning set shares every file but its LoRAs with the 20-step A14B
// set, and has one LoRA for each expert.
func TestCatalogA14BLightningSharesFiles(t *testing.T) {
	pair, _ := LookupCatalog("wan22-i2v-a14b")
	fast, ok := LookupCatalog("wan22-i2v-a14b-lightning")
	if !ok {
		t.Fatal("no wan22-i2v-a14b-lightning in the catalog")
	}
	for _, c := range pair.Components {
		if !slices.Contains(fast.Components, c) {
			t.Errorf("the Lightning set does not share %s (%s)", c.Slot, c.File)
		}
	}
	set := ModelSet{Components: fast.Components}
	loras := set.Loras()
	if len(loras) != 2 || LoraSlots[loras[0].Slot] == LoraSlots[loras[1].Slot] {
		t.Errorf("LoRAs %+v, want one for each expert", loras)
	}
	if path.Dir(loras[0].File) != path.Dir(loras[1].File) {
		t.Errorf("the LoRA files are in different folders: %s, %s", loras[0].File, loras[1].File)
	}
}

// Only the two-expert Wan2.2 recipes take LoRA slots.
func TestLoraSlotsOnlyForWanPairs(t *testing.T) {
	base := []Component{{Slot: "diffusion_model"}, {Slot: "t5xxl"}, {Slot: "vae"}}
	pair := append(slices.Clone(base), Component{Slot: "high_noise_diffusion_model"}, Component{Slot: "lora"}, Component{Slot: "high_noise_lora"})
	if err := ValidateComponents(KindVideo, "wan22-i2v", pair); err != nil {
		t.Errorf("wan22-i2v with LoRAs: %v", err)
	}
	if err := ValidateComponents(KindVideo, "wan22-ti2v-5b", append(base, Component{Slot: "lora"})); err == nil {
		t.Error("wan22-ti2v-5b took a LoRA slot")
	}
}

// LTX-2.3 is under two licences, the model's and its Gemma text model's;
// the catalog names both.
func TestCatalogLTXLicence(t *testing.T) {
	e, ok := LookupCatalog("ltx23-distilled")
	if !ok {
		t.Fatal("no ltx23-distilled in the catalog")
	}
	if !strings.Contains(e.License, "LTX-2 Community") || !strings.Contains(e.License, "Gemma") {
		t.Errorf("licence %q, want both the LTX-2 Community Licence and the Gemma terms", e.License)
	}
	slots := map[string]bool{}
	for _, c := range e.Components {
		slots[c.Slot] = true
	}
	if !slots["audio_vae"] || !slots["embeddings_connectors"] {
		t.Errorf("slots %v, want the audio VAE and the embeddings connectors", slots)
	}
}

// MadeSize rounds up to the catalog entry's multiple, and leaves a custom
// set's size alone.
func TestMadeSize(t *testing.T) {
	ltx := ModelSet{CatalogID: "ltx23-distilled"}
	if w, h := ltx.MadeSize(1280, 720); w != 1280 || h != 736 {
		t.Errorf("LTX 1280x720 made as %dx%d, want 1280x736", w, h)
	}
	if w, h := ltx.MadeSize(768, 512); w != 768 || h != 512 {
		t.Errorf("LTX 768x512 made as %dx%d", w, h)
	}
	if w, h := (ModelSet{CatalogID: "wan22-i2v-a14b"}).MadeSize(1000, 600); w != 1008 || h != 608 {
		t.Errorf("A14B 1000x600 made as %dx%d, want 1008x608", w, h)
	}
	if w, h := (ModelSet{}).MadeSize(1000, 600); w != 1000 || h != 600 {
		t.Errorf("custom set 1000x600 made as %dx%d", w, h)
	}
}

func TestHasHighNoiseModel(t *testing.T) {
	for _, e := range Catalog() {
		set := ModelSet{Components: e.Components}
		want := strings.HasPrefix(e.ID, "wan22-i2v-a14b") || strings.HasPrefix(e.ID, "wan22-t2v-a14b")
		if set.HasHighNoiseModel() != want {
			t.Errorf("%s: HasHighNoiseModel = %v, want %v", e.ID, !want, want)
		}
	}
}

// The HunyuanVideo 1.5 sets differ only in their video model: the text
// models and VAE download once, and Qwen2.5-VL is the same file as
// Qwen-Image Edit 2511's.
func TestCatalogHunyuanSetsShareFiles(t *testing.T) {
	edit, _ := LookupCatalog("qwen-image-edit-2511")
	var sets []CatalogEntry
	for _, e := range Catalog() {
		if strings.HasPrefix(e.ID, "hunyuan15-") {
			sets = append(sets, e)
		}
	}
	if len(sets) != 8 {
		t.Fatalf("%d HunyuanVideo 1.5 sets, want 8", len(sets))
	}
	models := map[string]bool{}
	for _, e := range sets {
		if !slices.Equal(e.Components[1:], sets[0].Components[1:]) {
			t.Errorf("%s: shared files %+v differ from %s's", e.ID, e.Components[1:], sets[0].ID)
		}
		if !slices.Contains(e.Components, edit.Components[1]) || edit.Components[1].Slot != "llm" {
			t.Errorf("%s does not share Qwen2.5-VL with Qwen-Image Edit 2511", e.ID)
		}
		if m := e.Components[0]; m.Slot != "diffusion_model" || models[m.File] {
			t.Errorf("%s: video model %+v is not its own", e.ID, m)
		} else {
			models[m.File] = true
		}
	}
}
