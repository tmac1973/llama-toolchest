package radconvert

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/tmac1973/llama-toolchest/internal/llmcall"
)

// RecipeAdvice is returned by AdviseRecipe, grounded in FitPlan's deterministic math.
type RecipeAdvice struct {
	Summary               string     `json:"summary"`
	RecommendedRecipe     string     `json:"recommended_recipe"`
	RecommendCalibration  bool       `json:"recommend_calibration"`
	RecommendKLD          bool       `json:"recommend_kld"`
	RecommendStripCalib   bool       `json:"recommend_strip_calib"`
	RecommendedContextK   *int       `json:"recommended_context_k,omitempty"`
	RecommendedKVDType    *string    `json:"recommended_kv_dtype,omitempty"`
	RecommendedCalibGPUs  *int       `json:"recommended_calib_gpus,omitempty"`
	Tradeoffs             []string   `json:"tradeoffs"`
	CustomRecipeText      *string    `json:"custom_recipe_text"`
	CustomRecipeRationale string     `json:"custom_recipe_rationale"`
	CustomRecipeError     string     `json:"custom_recipe_error,omitempty"`
	VerifiedFit           *RecipeFit `json:"verified_fit,omitempty"`
}

// SuggestedFix is one actionable recovery step produced by DiagnoseFailure.
type SuggestedFix struct {
	Kind        string    `json:"kind"` // split_calib_layers | strip_calib_rtn | switch_image | reduce_context_or_tp | edit_recipe
	Title       string    `json:"title"`
	Explanation string    `json:"explanation"`
	Patch       *JobPatch `json:"patch,omitempty"`
}

// FailureDiagnosis explains a failed conversion/calibration stage in plain
// English and lists concrete recovery fixes.
type FailureDiagnosis struct {
	Summary        string         `json:"summary"`
	RootCause      string         `json:"root_cause"`
	SuggestedFixes []SuggestedFix `json:"suggested_fixes"`
}

// AdviseRecipe explains deterministic FitPlan trade-offs in plain English and,
// when mode == "draft_recipe", optionally drafts a custom .recipe that is
// deterministically re-validated via ValidateRecipe and Plan.
func AdviseRecipe(ctx context.Context, llm *llmcall.Client, modelRef, mode string, spec ModelSpec, plan FitPlan, img ImageInfo, goal string, availableGPUs int) (RecipeAdvice, error) {
	if mode != "draft_recipe" {
		mode = "explain"
	}
	bf16GiB := float64(spec.EstimatedDenseBytesBF16+spec.EstimatedExpertBytesBF16) / (1 << 30)
	planSummary, _ := json.Marshal(map[string]any{
		"source_repo":       spec.SourceRepo,
		"quant_method":      spec.QuantMethod,
		"model_type":        spec.ModelType,
		"architectures":     spec.Architectures,
		"total_params_b":    float64(spec.EstimatedTotalParams) / 1e9,
		"active_params_b":   float64(spec.EstimatedActiveParams) / 1e9,
		"is_moe":            spec.IsMoE,
		"num_layers":        spec.NumLayers,
		"max_context_k":     spec.MaxPositionEmbeddings / 1024,
		"has_vision":        spec.HasVisionTower,
		"has_mtp_draft":     spec.HasMTPDraft,
		"serving_target_tp": plan.Target.TP,
		"target":            plan.Target,
		"calibration_host": map[string]any{
			"host_gpu_count":      availableGPUs,
			"bf16_checkpoint_gib": bf16GiB,
		},
		"image_ref":               img.ImageRef,
		"supported_architectures": img.Architectures,
		"quantizers":              img.Quantizers,
		"arch_supported":          plan.ArchSupported,
		"arch_warning":            plan.ArchWarning,
		"has_stock_recipe":        plan.HasStockRecipe,
		"recipe_warning":          plan.RecipeWarning,
		"feasible":                plan.Feasible,
		"min_viable":              plan.MinViableTarget,
		"min_viable_note":         plan.MinViableReason,
		"candidates":              compactCandidates(plan.Candidates, 8),
	})

	sysPrompt := `You are a Radiance model conversion advisor inside llama-toolchest.
Rules:
- Ground every claim in the deterministic FitPlan numbers provided. Never claim an infeasible target fits.
- CRITICAL: Check arch_supported, arch_warning, has_stock_recipe, and recipe_warning first! If arch_supported is false, tell the user clearly that this Radiance image does not support the model's architecture and recommend switching to or waiting for a newer Radiance image before downloading weights. If arch_supported is true but has_stock_recipe is false, warn the user clearly BEFORE they download large weights that this Radiance image ships no verified stock conversion recipe for this model family yet (candidates are only generic fallback estimates), so conversion may require a custom recipe or fail rad-convert declare checks on brand-new releases — never pretend a generic fallback or unrelated model recipe is verified.
- IMPORTANT: Always describe serving fit using serving_target_tp (target.tp — the number of GPUs the user wants to serve the converted .rad on). Do NOT confuse serving_target_tp with calibration_host.host_gpu_count (which is only the total number of GPUs on the machine available for temporary calibration/KLD/conversion passes).
- Keep "summary" to 2-3 concise plain-text sentences (NO Markdown headings, NO tables, NO ** bold markers). Put 3-5 short plain-text bullet points in "tradeoffs".
- Explain quantization, calibration (Hessians/GPTQ vs fast RTN), MoE host-RAM offload, and KLD verification in plain English for self-hosters.
- Read each candidate's "description", "input_format", "exact_repo_match", "needs_draft_model", and "suggested_draft_repo" carefully. Prefer recipes with exact_repo_match=true. Never recommend an autoround or gguf input_format recipe for a BF16 safetensors checkpoint. The wizard natively supports --draft-model (and auto-downloads DFlash/DFlash2 HF repos), so -df/-df2 recipes are fully supported when paired with a draft model repo (mention suggested_draft_repo if present!).
- Populate recommended_recipe with the exact stock recipe filename from candidates (or "assistant-custom.recipe" when drafting a custom recipe), plus recommend_calibration, recommend_kld, recommend_strip_calib, recommended_context_k (optional integer in K tokens <= max_context_k, or null to keep user's value), recommended_kv_dtype ("i8", "bf16", or null to keep user's value), and recommended_calib_gpus (integer count of local GPUs to use for temporary BF16 calibration/KLD passes, or null if neither calibration nor KLD is recommended).
- For recommended_calib_gpus: calibration and KLD reference recording load the unquantized BF16 checkpoint (calibration_host.bf16_checkpoint_gib), which is larger than the final quantized .rad. Recommend enough local GPUs (e.g., all calibration_host.host_gpu_count for large models so BF16 fits cleanly in VRAM without slow streaming, or fewer GPUs like 1-2 for small models that easily fit on 1 card; must be between 1 and calibration_host.host_gpu_count, preferring powers of 2 like 1, 2, 4).
- When mode is "explain", set custom_recipe_text to null and custom_recipe_rationale to "".
- When mode is "draft_recipe", you may provide a complete valid Radiance .recipe in custom_recipe_text using syntax: PATTERN QUANTISER key=value ... (quantisers: rtn, gptq, ggml, m2xfp4, bf16x12, import).`

	userPrompt := fmt.Sprintf("Mode: %s\nUser goal: %s\nDeterministic FitPlan:\n%s", mode, strings.TrimSpace(goal), string(planSummary))
	var out RecipeAdvice
	err := llm.JSON(ctx, modelRef, "radiance_recipe_advice", recipeAdviceSchema(), []llmcall.Message{
		{Role: "system", Content: sysPrompt},
		{Role: "user", Content: userPrompt},
	}, &out)
	if err != nil {
		return RecipeAdvice{}, err
	}

	// Deterministically validate and re-score any LLM-proposed custom recipe.
	if out.CustomRecipeText != nil && strings.TrimSpace(*out.CustomRecipeText) != "" {
		text := strings.TrimSpace(*out.CustomRecipeText) + "\n"
		out.CustomRecipeText = &text
		if verr := ValidateRecipe(text); verr != nil {
			out.CustomRecipeError = "Custom recipe failed syntax validation: " + verr.Error()
		} else {
			custom := ParseStockRecipe("assistant-custom.recipe", "", text)
			recheck := Plan(spec, img, plan.Target, []StockRecipe{custom})
			for i := range recheck.Candidates {
				if recheck.Candidates[i].Recipe.Name == "assistant-custom.recipe" {
					fit := recheck.Candidates[i]
					out.VerifiedFit = &fit
					if fit.Verdict == VerdictNotPossible {
						out.CustomRecipeError = "Deterministic fit check: custom recipe does not fit target (" + fit.Reason + ")"
					}
					break
				}
			}
		}
	}
	if out.RecommendCalibration {
		out.RecommendStripCalib = false
	}
	if out.RecommendedContextK != nil {
		ctxK := *out.RecommendedContextK
		maxK := int(spec.MaxPositionEmbeddings / 1024)
		if ctxK < 4 {
			out.RecommendedContextK = nil
		} else if maxK > 0 && ctxK > maxK {
			ctxK = maxK
			out.RecommendedContextK = &ctxK
		}
	}
	if out.RecommendedKVDType != nil {
		kv := strings.ToLower(strings.TrimSpace(*out.RecommendedKVDType))
		if kv != "i8" && kv != "bf16" {
			out.RecommendedKVDType = nil
		} else {
			out.RecommendedKVDType = &kv
		}
	}
	if !out.RecommendCalibration && !out.RecommendKLD {
		out.RecommendedCalibGPUs = nil
	} else if out.RecommendedCalibGPUs != nil {
		n := *out.RecommendedCalibGPUs
		if n < 1 {
			out.RecommendedCalibGPUs = nil
		} else if availableGPUs > 0 && n > availableGPUs {
			n = availableGPUs
			out.RecommendedCalibGPUs = &n
		}
	}
	return out, nil
}

// ExtractModelCard reads a source Hugging Face README and extracts grounded
// conversion quirks and Radiance serving hints into ServeHints.
func ExtractModelCard(ctx context.Context, llm *llmcall.Client, modelRef, cardText string, spec ModelSpec) (ServeHints, error) {
	trimmed := strings.TrimSpace(cardText)
	if trimmed == "" {
		return ServeHints{}, nil
	}
	if len(trimmed) > 24000 {
		trimmed = trimmed[:24000]
	}

	var raw struct {
		DraftMethod        *string  `json:"draft_method"`
		DraftRepo          *string  `json:"draft_repo"`
		ChatTemplateNote   *string  `json:"chat_template_note"`
		RecommendedContext *int64   `json:"recommended_context"`
		Temperature        *float64 `json:"temperature"`
		TopP               *float64 `json:"top_p"`
		TopK               *int     `json:"top_k"`
		MinP               *float64 `json:"min_p"`
		ExtraYAML          string   `json:"extra_yaml"`
		Notes              []string `json:"notes"`
		SamplingQuote      string   `json:"sampling_quote"`
		DraftQuote         string   `json:"draft_quote"`
		ContextQuote       string   `json:"context_quote"`
	}
	sysPrompt := `You read a Hugging Face model card and extract facts relevant to converting and serving the model in Radiance.
Rules:
- Use only what the model card states. Never guess; use null when absent.
- Copy exact supporting sentences into the quote fields.
- Keep notes to at most 5 concise bullets about vision/audio towers, chat templates, draft heads, or Radiance quirks.`

	err := llm.JSON(ctx, modelRef, "radiance_card_hints", cardHintsSchema(), []llmcall.Message{
		{Role: "system", Content: sysPrompt},
		{Role: "user", Content: fmt.Sprintf("Model type: %s (vision=%v, audio=%v, mtp=%v)\n\nModel card:\n%s",
			spec.ModelType, spec.HasVisionTower, spec.HasAudioTower, spec.HasMTPDraft, trimmed)},
	}, &raw)
	if err != nil {
		return ServeHints{}, err
	}

	hints := ServeHints{
		HasVisionTower: spec.HasVisionTower,
		HasAudioTower:  spec.HasAudioTower,
		Temperature:    raw.Temperature,
		TopP:           raw.TopP,
		TopK:           raw.TopK,
		MinP:           raw.MinP,
		ExtraYAML:      strings.TrimSpace(raw.ExtraYAML),
		Notes:          raw.Notes,
		Quotes:         map[string]string{},
	}
	if raw.DraftMethod != nil {
		hints.DraftMethod = *raw.DraftMethod
	}
	if raw.DraftRepo != nil {
		hints.DraftRepo = *raw.DraftRepo
	}
	if raw.ChatTemplateNote != nil {
		hints.ChatTemplatePath = *raw.ChatTemplateNote
	}
	if raw.RecommendedContext != nil && *raw.RecommendedContext > 0 {
		hints.RecommendedContext = *raw.RecommendedContext
	}
	if raw.SamplingQuote != "" {
		hints.Quotes["sampling"] = raw.SamplingQuote
	}
	if raw.DraftQuote != "" {
		hints.Quotes["draft"] = raw.DraftQuote
	}
	if raw.ContextQuote != "" {
		hints.Quotes["context"] = raw.ContextQuote
	}
	return hints, nil
}

// DiagnoseFailure analyzes a failed stage's log tail, recipe, and ModelSpec,
// returning a plain-English root cause and structured fixes carrying concrete JobPatch values.
func DiagnoseFailure(ctx context.Context, llm *llmcall.Client, modelRef string, job Job, logTail string, spec *ModelSpec) (FailureDiagnosis, error) {
	lines := strings.Split(strings.TrimSpace(logTail), "\n")
	if len(lines) > 120 {
		lines = lines[len(lines)-120:]
	}
	var raw struct {
		Summary   string `json:"summary"`
		RootCause string `json:"root_cause"`
		Fixes     []struct {
			Kind                string  `json:"kind"`
			Title               string  `json:"title"`
			Explanation         string  `json:"explanation"`
			CalibLayersOverride *string `json:"calib_layers_override"`
			StripCalib          *bool   `json:"strip_calib"`
			SuggestedImage      *string `json:"suggested_image"`
			SuggestedRecipeText *string `json:"suggested_recipe_text"`
		} `json:"fixes"`
	}
	specText := "(unavailable)"
	if spec != nil {
		b, _ := json.Marshal(spec)
		specText = string(b)
	}
	sysPrompt := `You diagnose failed Radiance model conversion and calibration runs.
Rules:
- Identify the real cause from the container log tail (OOM during Hessian calibration, unsupported architecture, bad recipe syntax, missing $CALIB, image mismatch).
- Propose 1 to 3 concrete fixes using kind in ["split_calib_layers", "strip_calib_rtn", "switch_image", "reduce_context_or_tp", "edit_recipe"].
- For split_calib_layers, fill calib_layers_override (e.g. "chunk=12" or "0:24,24:48").
- For strip_calib_rtn, set strip_calib to true.`

	userPrompt := fmt.Sprintf("Failed stage: %s\nJob error: %s\nImage: %s\nTarget TP: %d, VRAM/GPU MiB: %d\nRecipe:\n%s\n\nModelSpec: %s\n\nLog tail:\n%s",
		job.CurrentStage, job.Error, job.Image, job.Target.TP, job.Target.VRAMPerGPUMiB,
		job.RecipeText, specText, strings.Join(lines, "\n"))

	err := llm.JSON(ctx, modelRef, "radiance_failure_diagnosis", failureDiagnosisSchema(), []llmcall.Message{
		{Role: "system", Content: sysPrompt},
		{Role: "user", Content: userPrompt},
	}, &raw)
	if err != nil {
		return FailureDiagnosis{}, err
	}

	diag := FailureDiagnosis{
		Summary:   raw.Summary,
		RootCause: raw.RootCause,
	}
	for _, f := range raw.Fixes {
		sf := SuggestedFix{
			Kind:        f.Kind,
			Title:       f.Title,
			Explanation: f.Explanation,
		}
		patch := &JobPatch{}
		hasPatch := false
		if f.CalibLayersOverride != nil && strings.TrimSpace(*f.CalibLayersOverride) != "" {
			v := strings.TrimSpace(*f.CalibLayersOverride)
			patch.CalibLayersOverride = &v
			hasPatch = true
		}
		if f.StripCalib != nil && *f.StripCalib {
			v := true
			patch.StripCalib = &v
			hasPatch = true
		}
		if f.SuggestedImage != nil && strings.TrimSpace(*f.SuggestedImage) != "" {
			v := strings.TrimSpace(*f.SuggestedImage)
			patch.Image = &v
			hasPatch = true
		}
		if f.SuggestedRecipeText != nil && strings.TrimSpace(*f.SuggestedRecipeText) != "" {
			v := strings.TrimSpace(*f.SuggestedRecipeText) + "\n"
			if ValidateRecipe(v) == nil {
				patch.RecipeText = &v
				hasPatch = true
			}
		}
		if hasPatch {
			sf.Patch = patch
		}
		diag.SuggestedFixes = append(diag.SuggestedFixes, sf)
	}
	return diag, nil
}

// GenerateCorpus asks the assistant for diverse domain-specific prompts and
// returns validated JSONL lines ready to blend with the starter corpus.
func GenerateCorpus(ctx context.Context, llm *llmcall.Client, modelRef, domainDescription string, count int) ([]string, error) {
	if count <= 0 {
		count = 12
	}
	if count > 48 {
		count = 48
	}
	var raw struct {
		Prompts []string `json:"prompts"`
	}
	sysPrompt := `Generate diverse, realistic, self-contained calibration prompts for LLM weight quantization.
Return JSON {"prompts": [...]} with rich multi-sentence prompts covering varied vocabulary, formatting, and reasoning in the requested domain.`
	err := llm.JSON(ctx, modelRef, "radiance_corpus_prompts", promptsSchema(), []llmcall.Message{
		{Role: "system", Content: sysPrompt},
		{Role: "user", Content: fmt.Sprintf("Generate %d diverse prompts for domain: %s", count, strings.TrimSpace(domainDescription))},
	}, &raw)
	if err != nil {
		return nil, err
	}
	return encodeAndValidatePrompts(raw.Prompts, "assistant")
}

// FormatCorpusText cleans user-pasted raw text into validated {"prompt": ...} JSONL lines.
func FormatCorpusText(ctx context.Context, llm *llmcall.Client, modelRef, rawText string) ([]string, error) {
	trimmed := strings.TrimSpace(rawText)
	if trimmed == "" {
		return nil, errors.New("input text is empty")
	}
	if len(trimmed) > 32000 {
		trimmed = trimmed[:32000]
	}
	var raw struct {
		Prompts []string `json:"prompts"`
	}
	sysPrompt := `Split and clean the user's raw text into standalone, coherent calibration prompts. Preserve technical content and formatting. Return JSON {"prompts": [...]}.`
	err := llm.JSON(ctx, modelRef, "radiance_corpus_format", promptsSchema(), []llmcall.Message{
		{Role: "system", Content: sysPrompt},
		{Role: "user", Content: trimmed},
	}, &raw)
	if err != nil {
		return nil, err
	}
	return encodeAndValidatePrompts(raw.Prompts, "custom")
}

func encodeAndValidatePrompts(prompts []string, source string) ([]string, error) {
	var lines []string
	var buf bytes.Buffer
	for _, p := range prompts {
		p = strings.TrimSpace(p)
		if p == "" {
			continue
		}
		b, err := json.Marshal(map[string]string{"prompt": p, "source": source})
		if err != nil {
			continue
		}
		lines = append(lines, string(b))
		buf.Write(b)
		buf.WriteByte('\n')
	}
	if _, err := ValidateCorpusJSONL(&buf); err != nil {
		return nil, err
	}
	return lines, nil
}

func compactCandidates(c []RecipeFit, limit int) []map[string]any {
	if len(c) > limit {
		c = c[:limit]
	}
	out := make([]map[string]any, 0, len(c))
	for _, f := range c {
		out = append(out, map[string]any{
			"name":                 f.Recipe.Name,
			"description":          f.Recipe.Description,
			"quant_family":         f.Recipe.QuantFamily,
			"est_bpw":              f.Recipe.EstBPW,
			"needs_calib":          f.Recipe.NeedsCalib,
			"needs_draft_model":    f.Recipe.NeedsDraftModel,
			"suggested_draft_repo": f.Recipe.SuggestedDraftRepo,
			"input_format":         f.Recipe.InputFormat,
			"checkpoint_needs":     f.Recipe.PrepTool,
			"exact_repo_match":     f.ExactRepoMatch,
			"verdict":              f.Verdict,
			"est_rad_gib":          float64(f.EstimatedRADBytes) / (1 << 30),
			"headroom_gib":         float64(f.PerGPUFreeHeadroomMiB) / 1024.0,
			"host_pool_mib":        f.HostPoolMiB,
			"max_context_k":        f.EstimatedMaxContextTokens / 1024,
			"reason":               f.Reason,
			"arch_matched":         f.ArchMatched,
			"recommended":          f.Recommended,
		})
	}
	return out
}

func recipeAdviceSchema() map[string]any {
	str := map[string]any{"type": "string"}
	strNull := map[string]any{"type": []string{"string", "null"}}
	intNull := map[string]any{"type": []string{"integer", "null"}}
	return map[string]any{
		"type": "object",
		"properties": map[string]any{
			"summary":                 str,
			"recommended_recipe":      str,
			"recommend_calibration":   map[string]any{"type": "boolean"},
			"recommend_kld":           map[string]any{"type": "boolean"},
			"recommend_strip_calib":   map[string]any{"type": "boolean"},
			"recommended_context_k":   intNull,
			"recommended_kv_dtype":    strNull,
			"recommended_calib_gpus":  intNull,
			"tradeoffs":               map[string]any{"type": "array", "items": str, "maxItems": 6},
			"custom_recipe_text":      strNull,
			"custom_recipe_rationale": str,
		},
		"required": []string{
			"custom_recipe_rationale", "custom_recipe_text",
			"recommend_calibration", "recommend_kld", "recommend_strip_calib",
			"recommended_calib_gpus", "recommended_context_k", "recommended_kv_dtype",
			"recommended_recipe", "summary", "tradeoffs",
		},
		"additionalProperties": false,
	}
}

func cardHintsSchema() map[string]any {
	str := map[string]any{"type": "string"}
	strNull := map[string]any{"type": []string{"string", "null"}}
	numNull := map[string]any{"type": []string{"number", "null"}}
	intNull := map[string]any{"type": []string{"integer", "null"}}
	return map[string]any{
		"type": "object",
		"properties": map[string]any{
			"draft_method":        strNull,
			"draft_repo":          strNull,
			"chat_template_note":  strNull,
			"recommended_context": intNull,
			"temperature":         numNull,
			"top_p":               numNull,
			"top_k":               intNull,
			"min_p":               numNull,
			"extra_yaml":          str,
			"notes":               map[string]any{"type": "array", "items": str, "maxItems": 5},
			"sampling_quote":      str,
			"draft_quote":         str,
			"context_quote":       str,
		},
		"required": []string{
			"chat_template_note", "context_quote", "draft_method", "draft_quote",
			"draft_repo", "extra_yaml", "min_p", "notes", "recommended_context",
			"sampling_quote", "temperature", "top_k", "top_p",
		},
		"additionalProperties": false,
	}
}

func failureDiagnosisSchema() map[string]any {
	str := map[string]any{"type": "string"}
	strNull := map[string]any{"type": []string{"string", "null"}}
	boolNull := map[string]any{"type": []string{"boolean", "null"}}
	fixObj := map[string]any{
		"type": "object",
		"properties": map[string]any{
			"kind": map[string]any{"enum": []string{
				"split_calib_layers", "strip_calib_rtn", "switch_image", "reduce_context_or_tp", "edit_recipe",
			}},
			"title":                 str,
			"explanation":           str,
			"calib_layers_override": strNull,
			"strip_calib":           boolNull,
			"suggested_image":       strNull,
			"suggested_recipe_text": strNull,
		},
		"required": []string{
			"calib_layers_override", "explanation", "kind", "strip_calib",
			"suggested_image", "suggested_recipe_text", "title",
		},
		"additionalProperties": false,
	}
	return map[string]any{
		"type": "object",
		"properties": map[string]any{
			"summary":    str,
			"root_cause": str,
			"fixes":      map[string]any{"type": "array", "items": fixObj, "maxItems": 3},
		},
		"required":             []string{"fixes", "root_cause", "summary"},
		"additionalProperties": false,
	}
}

func promptsSchema() map[string]any {
	return map[string]any{
		"type": "object",
		"properties": map[string]any{
			"prompts": map[string]any{"type": "array", "items": map[string]any{"type": "string"}, "minItems": 1, "maxItems": 48},
		},
		"required":             []string{"prompts"},
		"additionalProperties": false,
	}
}
