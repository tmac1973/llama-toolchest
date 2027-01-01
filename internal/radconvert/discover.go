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
	NeedsCalib      bool   `json:"needs_calib"`
	SuggestedRecipe string `json:"suggested_recipe,omitempty"`
	Supported       bool   `json:"supported"`
	Source          string `json:"source"` // image_recipe | huggingface
	Downloads       int    `json:"downloads,omitempty"`
	Likes           int    `json:"likes,omitempty"`
	Gated           bool   `json:"gated,omitempty"`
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

// RecipeModels returns the repositories that the LLM recipes of an image
// name, each with the recipe for it: the tested one when the image has it,
// else the one that names the repository. query narrows the list.
func RecipeModels(img ImageInfo, query string) []DiscoverModel {
	q := strings.ToLower(strings.TrimSpace(query))
	// The others are for images, video and so on, or read a checkpoint that
	// nobody publishes.
	var recipes []StockRecipe
	for _, r := range img.Recipes {
		if !isNonLLMRecipe(r.Name) && r.PrepTool == "" {
			recipes = append(recipes, r)
		}
	}

	seen := map[string]bool{}
	var out []DiscoverModel
	for _, naming := range recipes {
		for _, repo := range naming.MentionedRepos {
			key := repoKey(repo)
			if seen[key] || !strings.Contains(strings.ToLower(repo+" "+naming.Name+" "+naming.Description), q) {
				continue
			}
			seen[key] = true
			recipe := naming
			if tested := testedRecipe(repo); tested != "" {
				if i := slices.IndexFunc(recipes, func(r StockRecipe) bool { return strings.EqualFold(r.Name, tested) }); i >= 0 {
					recipe = recipes[i]
				}
			}
			m := DiscoverModel{
				Repo:            repo,
				Name:            repo,
				Summary:         recipe.Description,
				NeedsCalib:      recipe.NeedsCalib,
				SuggestedRecipe: recipe.Name,
				Supported:       true,
				Source:          "image_recipe",
			}
			if len(recipe.ArchHints) > 0 {
				m.ArchFamily = recipe.ArchHints[0]
			}
			if text := []rune(m.Summary); len(text) > 130 {
				m.Summary = string(text[:127]) + "..."
			}
			out = append(out, m)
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
