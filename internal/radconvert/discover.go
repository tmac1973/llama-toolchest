package radconvert

import (
	"slices"
	"strings"

	"github.com/tmac1973/llama-toolchest/internal/huggingface"
)

// DiscoverModel describes a Hugging Face checkpoint that can be converted by
// the selected Radiance image.
type DiscoverModel struct {
	Repo            string `json:"repo"`
	Name            string `json:"name"`
	Summary         string `json:"summary"`
	ArchFamily      string `json:"arch_family"`
	ParamsLabel     string `json:"params_label,omitempty"`
	MinTP           int    `json:"min_tp,omitempty"`
	NeedsCalib      bool   `json:"needs_calib"`
	SuggestedRecipe string `json:"suggested_recipe,omitempty"`
	Supported       bool   `json:"supported"`
	Source          string `json:"source"` // curated | image_recipe | huggingface
	Downloads       int    `json:"downloads,omitempty"`
	Likes           int    `json:"likes,omitempty"`
	Gated           bool   `json:"gated,omitempty"`
}

// curatedRecipe returns the recipe that toolchest names for a repository, ""
// for one it does not know.
func curatedRecipe(repo string) string {
	for _, s := range curatedSeeds {
		if strings.EqualFold(s.Repo, repoKey(repo)) {
			return s.RecipeHint
		}
	}
	return ""
}

type curatedSeed struct {
	Repo        string
	Name        string
	Summary     string
	ArchTokens  []string
	ArchFamily  string
	ParamsLabel string
	MinTP       int
	NeedsCalib  bool
	// RecipeHint is a recipe that rad-convert accepts for the published
	// checkpoint: check it with rad-convert --plan-only.
	RecipeHint string
}

var curatedSeeds = []curatedSeed{
	{
		Repo:        "LiquidAI/LFM3-1.7B",
		Name:        "LFM3 1.7B",
		Summary:     "Fast 1.7B dense model (256K ctx). Great quick RTN test — zero GPU swaps.",
		ArchTokens:  []string{"lfm3"},
		ArchFamily:  "lfm3",
		ParamsLabel: "1.7B Dense",
		MinTP:       1,
		NeedsCalib:  false,
		RecipeHint:  "lfm3-1.7b-iq8r.recipe",
	},
	{
		Repo:        "google/gemma-4-E2B-it",
		Name:        "Gemma 4 E2B Instruct",
		Summary:     "Compact 2.4B multimodal (text + vision + audio, 128K ctx). Fast RTN.",
		ArchTokens:  []string{"gemma4"},
		ArchFamily:  "gemma4",
		ParamsLabel: "2.4B Dense",
		MinTP:       1,
		NeedsCalib:  false,
		RecipeHint:  "gemma4-e4b-bf16-w4a8.recipe",
	},
	{
		Repo:        "google/gemma-4-E4B-it",
		Name:        "Gemma 4 E4B Instruct",
		Summary:     "5.3B multimodal (text + vision + audio, 128K ctx). Fits easily on 1 GPU.",
		ArchTokens:  []string{"gemma4"},
		ArchFamily:  "gemma4",
		ParamsLabel: "5.3B Dense",
		MinTP:       1,
		NeedsCalib:  false,
		RecipeHint:  "gemma4-e4b-bf16-w4a8.recipe",
	},
	{
		Repo:        "inclusionAI/Ling-3.0-tiny",
		Name:        "Ling 3.0 Tiny",
		Summary:     "7.7B MoE (128 experts, 128K ctx). Fast RTN or optional KLD verification.",
		ArchTokens:  []string{"bailing"},
		ArchFamily:  "bailing_hybrid",
		ParamsLabel: "7.7B MoE",
		MinTP:       1,
		NeedsCalib:  false,
		RecipeHint:  "ling-3.0-tiny-iq8r.recipe",
	},
	{
		Repo:        "Qwen/Qwen3.5-9B",
		Name:        "Qwen 3.5 9B",
		Summary:     "8.9B dense model (256K ctx). Fits comfortably on 1 GPU.",
		ArchTokens:  []string{"qwen35"},
		ArchFamily:  "qwen35",
		ParamsLabel: "8.9B Dense",
		MinTP:       1,
		NeedsCalib:  false,
		RecipeHint:  "matilda-quokka-1-40b-iq8r.recipe",
	},
	{
		Repo:        "google/gemma-4-26B-A4B-it",
		Name:        "Gemma 4 26B-A4B",
		Summary:     "25.4B MoE (4B active, 256K ctx). Int8 experts, for 2 GPUs of 32 GB.",
		ArchTokens:  []string{"gemma4"},
		ArchFamily:  "gemma4",
		ParamsLabel: "25.4B MoE",
		MinTP:       2,
		NeedsCalib:  false,
		RecipeHint:  "gemma4-26b-a4b-df-i8.recipe",
	},
	{
		Repo:        "google/gemma-4-31B-it",
		Name:        "Gemma 4 31B Dense",
		Summary:     "31B dense flagship (256K ctx). Great 1–2 GPU W4A8/GPTQ candidate.",
		ArchTokens:  []string{"gemma4"},
		ArchFamily:  "gemma4",
		ParamsLabel: "31B Dense",
		MinTP:       1,
		NeedsCalib:  false,
		RecipeHint:  "gemma4-31b-dense-bf16-w4a8.recipe",
	},
	{
		Repo:        "Qwen/Qwen4-35B-A3B",
		Name:        "Qwen 4 35B-A3B",
		Summary:     "34.5B MoE (256 experts, 3.3B active, 1M ctx). GPTQ calibrated IQR-V4 for tp=2 or offload.",
		ArchTokens:  []string{"qwen4"},
		ArchFamily:  "qwen4",
		ParamsLabel: "34.5B MoE",
		MinTP:       2,
		NeedsCalib:  true,
		RecipeHint:  "qwen4-35b-a3b-iqr-v4.recipe",
	},
	{
		Repo:        "ukisai/Swift-Qwen4-35B-A3B",
		Name:        "Swift Qwen 4 35B-A3B",
		Summary:     "Reasoning-efficient Qwen4-35B-A3B fine-tune with dedicated Radiance IQR-V4 recipe.",
		ArchTokens:  []string{"qwen4"},
		ArchFamily:  "qwen4",
		ParamsLabel: "34.5B MoE",
		MinTP:       2,
		NeedsCalib:  true,
		RecipeHint:  "qwen4-35b-a3b-swift-iqr-v4.recipe",
	},
	{
		Repo:        "zai-org/GLM-5.3-Flash",
		Name:        "GLM 5.3 Flash",
		Summary:     "Large MoE flagship for 4× 32 GB GPUs (tp=4) with host expert pool.",
		ArchTokens:  []string{"glm5"},
		ArchFamily:  "glm5",
		ParamsLabel: "Large MoE",
		MinTP:       4,
		NeedsCalib:  false,
		RecipeHint:  "glm53-iqr-v4.recipe",
	},
}

// SupportedLLMArchFamilies returns sorted human-readable LLM architecture plugin
// names present in img (omitting image/video/audio/upscaler/embedder plugins).
func SupportedLLMArchFamilies(img ImageInfo) []string {
	var out []string
	for _, a := range img.Architectures {
		if isNonLLMRecipe(a) || isNonLLMArch(a) {
			continue
		}
		out = append(out, a)
	}
	slices.Sort(out)
	return out
}

func isNonLLMArch(a string) bool {
	al := strings.ToLower(a)
	for _, kw := range []string{
		"image", "flux", "sdxl", "wan", "ltx", "esrgan", "u2net", "voxcpm",
		"tts", "asr", "embed", "ocr", "music", "vsr", "krea", "ideogram",
		"hunyuan3d", "anima", "realplksr", "seedvr", "dat", "breeze", "fishomni",
		"cohereasr", "embgemma", "nomicbert", "modernbert", "qwenimage", "zimage",
		"mossimage", "kandinsky",
	} {
		if strings.Contains(al, kw) {
			return true
		}
	}
	return false
}

func imageHasArchToken(img ImageInfo, tokens []string) bool {
	if len(img.Architectures) == 0 {
		return true
	}
	for _, a := range img.Architectures {
		al := strings.NewReplacer("_", "", "-", "").Replace(strings.ToLower(a))
		for _, t := range tokens {
			tl := strings.NewReplacer("_", "", "-", "").Replace(strings.ToLower(t))
			if tl != "" && (strings.Contains(al, tl) || strings.Contains(tl, al)) {
				return true
			}
		}
	}
	return false
}

// CuratedCompatibleModels returns known convertible Hugging Face repositories
// filtered against the selected Radiance image's plugins, enriched with any
// additional repos referenced in the image's own stock recipe headers.
func CuratedCompatibleModels(img ImageInfo, query string) []DiscoverModel {
	q := strings.ToLower(strings.TrimSpace(query))
	recipeByName := map[string]StockRecipe{}
	for _, r := range img.Recipes {
		recipeByName[strings.ToLower(r.Name)] = r
	}

	seen := map[string]bool{}
	var out []DiscoverModel
	for _, s := range curatedSeeds {
		if !imageHasArchToken(img, s.ArchTokens) {
			continue
		}
		if q != "" && !strings.Contains(strings.ToLower(s.Repo+" "+s.Name+" "+s.Summary+" "+s.ArchFamily), q) {
			continue
		}
		suggested := ""
		needsCalib := s.NeedsCalib
		if r, ok := recipeByName[strings.ToLower(s.RecipeHint)]; ok {
			suggested = r.Name
			needsCalib = r.NeedsCalib
		}
		seen[strings.ToLower(s.Repo)] = true
		out = append(out, DiscoverModel{
			Repo:            s.Repo,
			Name:            s.Name,
			Summary:         s.Summary,
			ArchFamily:      s.ArchFamily,
			ParamsLabel:     s.ParamsLabel,
			MinTP:           s.MinTP,
			NeedsCalib:      needsCalib,
			SuggestedRecipe: suggested,
			Supported:       true,
			Source:          "curated",
		})
	}

	// Also surface any extra Hugging Face repos named directly in the image's
	// stock LLM recipes (automatically picking up new models in newer images).
	for _, r := range img.Recipes {
		if isNonLLMRecipe(r.Name) || r.PrepTool != "" {
			continue
		}
		for _, repo := range r.MentionedRepos {
			key := strings.ToLower(repo)
			if seen[key] {
				continue
			}
			if q != "" && !strings.Contains(strings.ToLower(repo+" "+r.Name+" "+r.Description), q) {
				continue
			}
			seen[key] = true
			archFam := ""
			if len(r.ArchHints) > 0 {
				archFam = r.ArchHints[0]
			}
			desc := r.Description
			if len(desc) > 130 {
				desc = desc[:127] + "..."
			}
			out = append(out, DiscoverModel{
				Repo:            repo,
				Name:            repo,
				Summary:         desc,
				ArchFamily:      archFam,
				NeedsCalib:      r.NeedsCalib,
				SuggestedRecipe: r.Name,
				Supported:       true,
				Source:          "image_recipe",
			})
		}
	}
	return out
}

// knownHFArchTags maps Hugging Face repo tags / name substrings to Radiance
// architecture plugin token prefixes.
var knownHFArchTags = []struct {
	needle string
	family string
	tokens []string
}{
	{"gemma4", "gemma4", []string{"gemma4"}},
	{"gemma-4", "gemma4", []string{"gemma4"}},
	{"gemma3", "gemma3", []string{"gemma3"}},
	{"gemma-3", "gemma3", []string{"gemma3"}},
	{"qwen4", "qwen4", []string{"qwen4"}},
	{"qwen-4", "qwen4", []string{"qwen4"}},
	{"qwen3_5", "qwen35", []string{"qwen35"}},
	{"qwen3.5", "qwen35", []string{"qwen35"}},
	{"qwen3-5", "qwen35", []string{"qwen35"}},
	{"qwen3_vl", "qwen3vl", []string{"qwen3vl"}},
	{"qwen3-vl", "qwen3vl", []string{"qwen3vl"}},
	{"lfm3", "lfm3", []string{"lfm3"}},
	{"lfm2", "lfm2", []string{"lfm2"}},
	{"bailing", "bailing_hybrid", []string{"bailing"}},
	{"ling-3", "bailing_hybrid", []string{"bailing"}},
	{"glm-5", "glm5", []string{"glm5"}},
	{"glm5", "glm5", []string{"glm5"}},
	{"gpt-oss", "gptoss", []string{"gptoss"}},
	{"gpt_oss", "gptoss", []string{"gptoss"}},
	{"minicpm5", "minicpm5", []string{"minicpm5"}},
	{"nemotron", "nemotron", []string{"nemotron"}},
	{"ernie-5", "ernie55", []string{"ernie55"}},
	{"deepseek", "deepseek41", []string{"deepseek"}},
	{"mistral-large", "mistrallarge", []string{"mistrallarge"}},
	{"minimax", "minimax", []string{"minimax"}},
	{"llama", "llama", []string{"llama"}},
}

// AnnotateHFSearchForRadiance filters and labels live Hugging Face safetensors
// search results against the selected Radiance image's architecture plugins.
func AnnotateHFSearchForRadiance(results []huggingface.TaggedModel, img ImageInfo) []DiscoverModel {
	var supported, other []DiscoverModel
	for _, m := range results {
		lowerID := strings.ToLower(m.ID)
		// Skip already-converted GGUF / Radiance / MLX / EXL2 / AWQ / BnB repos.
		if strings.Contains(lowerID, "gguf") || strings.Contains(lowerID, "-rad") ||
			strings.Contains(lowerID, "-mlx") || strings.Contains(lowerID, "mlx-") ||
			strings.Contains(lowerID, "-exl2") || strings.Contains(lowerID, "-exl3") ||
			strings.Contains(lowerID, "-awq") || strings.Contains(lowerID, "-bnb-") ||
			slices.Contains(m.Tags, "radiance") || slices.Contains(m.Tags, "gguf") || slices.Contains(m.Tags, "mlx") {
			continue
		}
		if m.PipelineTag != "" && m.PipelineTag != "text-generation" && m.PipelineTag != "image-text-to-text" && m.PipelineTag != "any-to-any" {
			continue
		}
		haystack := lowerID + " " + strings.ToLower(strings.Join(m.Tags, " "))
		archFam := ""
		ok := false
		for _, k := range knownHFArchTags {
			if strings.Contains(haystack, k.needle) {
				archFam = k.family
				ok = imageHasArchToken(img, k.tokens)
				break
			}
		}
		// Direct match against any non-LLM plugin name in the image.
		if !ok {
			for _, a := range SupportedLLMArchFamilies(img) {
				al := strings.ToLower(a)
				if base, _, has := strings.Cut(al, "_"); has && len(base) >= 4 {
					al = base
				}
				if len(al) >= 4 && strings.Contains(haystack, al) {
					archFam = a
					ok = true
					break
				}
			}
		}
		item := DiscoverModel{
			Repo:       m.ID,
			Name:       m.ID,
			Summary:    m.PipelineTag,
			ArchFamily: archFam,
			Supported:  ok,
			Source:     "huggingface",
			Downloads:  m.Downloads,
			Likes:      m.Likes,
			Gated:      m.Gated,
		}
		if ok {
			supported = append(supported, item)
		} else {
			other = append(other, item)
		}
	}
	// Supported results first, then up to 5 unchecked/other results so the user
	// still gets feedback when searching an unsupported family.
	if len(other) > 5 {
		other = other[:5]
	}
	return append(supported, other...)
}
