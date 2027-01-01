package radconvert

import (
	"errors"
	"fmt"
	"path"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
)

// StockRecipe describes one .recipe file shipped inside a Radiance image
// (or a custom recipe supplied by the user or LLM assistant).
type StockRecipe struct {
	Name               string   `json:"name"`
	Path               string   `json:"path,omitempty"`
	Content            string   `json:"content"`
	ArchHints          []string `json:"arch_hints,omitempty"`
	QuantFamily        string   `json:"quant_family"`
	EstBPW             float64  `json:"est_bpw"`
	NeedsCalib         bool     `json:"needs_calib"`
	NeedsDraftModel    bool     `json:"needs_draft_model,omitempty"`
	SuggestedDraftRepo string   `json:"suggested_draft_repo,omitempty"`
	ExtraSetFlags      []string `json:"extra_set_flags,omitempty"`
	// PrepTool is the tool of the Radiance sources that has to change the
	// checkpoint before this recipe fits it, "" when none is needed. The
	// converter image does not have these tools.
	PrepTool       string   `json:"prep_tool,omitempty"`
	InputFormat    string   `json:"input_format,omitempty"` // "" (bf16/default) | "autoround" | "gguf" | "int4"
	MentionedRepos []string `json:"mentioned_repos,omitempty"`
	Description    string   `json:"description,omitempty"`
}

// RecipeRule is one parsed non-comment line of a Radiance .recipe file:
// PATTERN QUANTISER key=value ...
type RecipeRule struct {
	Line      int
	Pattern   string
	Quantizer string
	Options   map[string]string
}

var (
	codeBitsRe = regexp.MustCompile(`^(?:i|u)(\d+)$`)
	fpBitsRe   = regexp.MustCompile(`^fp(\d+)`)
	ggmlBits   = map[string]float64{
		"iq1_s": 1.56, "iq1_m": 1.75,
		"iq2_xxs": 2.06, "iq2_xs": 2.31, "iq2_s": 2.50, "q2_k": 3.00,
		"iq3_xxs": 3.06, "iq3_s": 3.44, "q3_k": 3.90,
		"q4_0": 4.50, "q4_1": 5.00, "q4_k": 4.85, "iq4_nl": 4.50, "iq4_xs": 4.25,
		"q5_0": 5.50, "q5_1": 6.00, "q5_k": 5.65,
		"q6_k": 6.56, "q8_0": 8.50,
	}
	calibTokenRe = regexp.MustCompile(`(?i)\bcalib=\S+`)
	validQuant   = map[string]bool{
		"rtn": true, "gptq": true, "gptqsim": true, "cast": true,
		"awq": true, "autoround": true, "paroquant": true,
		"ggml": true, "m2xfp4": true, "bf16x12": true,
		"import": true, "exl3i": true, "bf16": true, "fp8": true, "keep": true,
	}
)

// ParseStockRecipe parses a .recipe file's name, container path, and text
// into a StockRecipe with extracted metadata.
func ParseStockRecipe(name, containerPath, content string) StockRecipe {
	rules, _ := ParseRecipeRules(content)
	lowerName := strings.ToLower(name)
	needsDraft := draftRequiredRe.MatchString(content) ||
		strings.Contains(lowerName, "-df.") || strings.Contains(lowerName, "-df2.") ||
		strings.Contains(lowerName, "-df-") || strings.Contains(lowerName, "-df2-")
	if !needsDraft {
		for _, r := range rules {
			if strings.HasPrefix(strings.ToLower(r.Pattern), "dflash.") || strings.HasPrefix(strings.ToLower(r.Pattern), "draft.") {
				needsDraft = true
				break
			}
		}
	}
	inputFormat := ""
	if strings.Contains(lowerName, "autoround") || strings.Contains(strings.ToLower(content), "released as autoround") {
		inputFormat = "autoround"
	} else if strings.Contains(lowerName, "-gguf") || strings.Contains(lowerName, "gguf-") {
		inputFormat = "gguf"
	} else if int4InputRe.MatchString(content) {
		inputFormat = "int4"
	}
	return StockRecipe{
		Name:               name,
		Path:               containerPath,
		Content:            content,
		ArchHints:          extractArchHints(name, content),
		QuantFamily:        detectQuantFamily(name, rules),
		EstBPW:             estimateRecipeBPW(name, rules),
		NeedsCalib:         recipeReadsCalibration(content),
		NeedsDraftModel:    needsDraft,
		SuggestedDraftRepo: extractSuggestedDraftRepo(content),
		ExtraSetFlags:      extractExtraSetFlags(content),
		PrepTool:           recipePrepTool(content),
		InputFormat:        inputFormat,
		MentionedRepos:     extractMentionedRepos(content),
		Description:        extractDescription(content),
	}
}

// recipeReadsCalibration reports whether a rule of a recipe has a calib=
// option.
func recipeReadsCalibration(content string) bool {
	for line := range strings.Lines(content) {
		if line = strings.TrimSpace(line); !strings.HasPrefix(line, "#") && calibTokenRe.MatchString(line) {
			return true
		}
	}
	return false
}

// ParseRecipeRules parses every active rule line of a .recipe file.
func ParseRecipeRules(content string) ([]RecipeRule, error) {
	var rules []RecipeRule
	lines := strings.Split(content, "\n")
	for i, raw := range lines {
		lineNo := i + 1
		line := strings.TrimSpace(raw)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		// Strip inline comments preceded by whitespace.
		if idx := strings.Index(line, " #"); idx >= 0 {
			line = strings.TrimSpace(line[:idx])
		}
		fields := strings.Fields(line)
		if len(fields) < 2 {
			return nil, fmt.Errorf("line %d: expected 'PATTERN QUANTISER [key=value ...]', got %q", lineNo, raw)
		}
		opts := map[string]string{}
		for _, tok := range fields[2:] {
			k, v, ok := strings.Cut(tok, "=")
			if !ok || k == "" || v == "" {
				return nil, fmt.Errorf("line %d: invalid option %q (expected key=value)", lineNo, tok)
			}
			opts[k] = v
		}
		rules = append(rules, RecipeRule{
			Line:      lineNo,
			Pattern:   fields[0],
			Quantizer: strings.ToLower(fields[1]),
			Options:   opts,
		})
	}
	return rules, nil
}

// ValidateRecipe checks that a recipe has syntactically valid rules,
// no unmatched quotes, and no unsafe path-traversal references.
func ValidateRecipe(content string) error {
	if strings.TrimSpace(content) == "" {
		return errors.New("recipe is empty")
	}
	for i, raw := range strings.Split(content, "\n") {
		line := strings.TrimSpace(raw)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		if strings.Count(line, `"`)%2 != 0 || strings.Count(line, `'`)%2 != 0 {
			return fmt.Errorf("line %d: unmatched quote", i+1)
		}
		if strings.Contains(line, "..") {
			return fmt.Errorf("line %d: path traversal ('..') is not allowed in recipes", i+1)
		}
	}
	rules, err := ParseRecipeRules(content)
	if err != nil {
		return err
	}
	if len(rules) == 0 {
		// Pure bf16 / identity recipes sometimes have only comments; allow
		// only if comments exist, otherwise reject empty input above.
		if !strings.Contains(strings.ToLower(content), "bf16") && !strings.Contains(strings.ToLower(content), "native") {
			return errors.New("recipe contains no quantization rules")
		}
		return nil
	}
	for _, r := range rules {
		if !validQuant[r.Quantizer] {
			return fmt.Errorf("line %d: unknown quantizer %q", r.Line, r.Quantizer)
		}
	}
	return nil
}

// StripCalibration removes calib=... options from active recipe rules so
// GPTQ rules fall back cleanly to data-free round-to-nearest (RTN).
func StripCalibration(content string) string {
	lines := strings.Split(content, "\n")
	for i, raw := range lines {
		trimmed := strings.TrimSpace(raw)
		if trimmed == "" || strings.HasPrefix(trimmed, "#") {
			continue
		}
		if !strings.Contains(raw, "calib=") {
			continue
		}
		cleaned := calibTokenRe.ReplaceAllString(raw, "")
		// Collapse double spaces left behind without touching indentation.
		cleaned = strings.TrimRight(cleaned, " \t")
		for strings.Contains(cleaned, "  ") {
			// Preserve column alignment between pattern and quantizer only when
			// it existed before calib=; collapsing trailing multi-spaces around
			// removed token keeps rule readable.
			break
		}
		// Clean up any double space where calib= was removed in the middle.
		cleaned = regexp.MustCompile(`\s{2,}`).ReplaceAllStringFunc(cleaned, func(m string) string {
			return m
		})
		// Specifically normalize "  " immediately following removal of calib=.
		fields := strings.Fields(cleaned)
		if len(fields) >= 2 {
			lines[i] = fields[0] + "  " + strings.Join(fields[1:], " ")
		} else {
			lines[i] = cleaned
		}
	}
	return strings.Join(lines, "\n")
}

func extractDescription(content string) string {
	for _, raw := range strings.Split(content, "\n") {
		line := strings.TrimSpace(raw)
		if line == "" {
			continue
		}
		if !strings.HasPrefix(line, "#") {
			break
		}
		desc := strings.TrimSpace(strings.TrimPrefix(line, "#"))
		if desc == "" {
			continue
		}
		// Strip leading "<filename> -- " prefix common in upstream recipes.
		if _, after, ok := strings.Cut(desc, " -- "); ok && strings.TrimSpace(after) != "" {
			return strings.TrimSpace(after)
		}
		return desc
	}
	return ""
}

func extractArchHints(name, content string) []string {
	seen := map[string]bool{}
	var hints []string
	add := func(h string) {
		h = strings.ToLower(strings.TrimSpace(h))
		if h != "" && !seen[h] {
			seen[h] = true
			hints = append(hints, h)
		}
	}
	base := strings.TrimSuffix(filepath.Base(name), ".recipe")
	base = strings.ToLower(base)
	family, _, _ := strings.Cut(base, "-")
	for _, n := range recipeModelNames {
		if strings.HasPrefix(base, n.prefix) {
			family = n.arch
			add(n.arch)
			break
		}
	}
	if parts := strings.Split(base, "-"); len(parts) > 0 {
		if len(parts[0]) >= 3 || len(parts) == 1 {
			add(parts[0])
		}
		if len(parts) > 1 && !isQuantToken(parts[1]) {
			add(parts[0] + "-" + parts[1])
		}
	}
	// Check upstream comment convention: "arch/<id>"
	archRe := regexp.MustCompile(`arch/([a-z0-9_]+)`)
	var mentioned, own []string
	for _, m := range archRe.FindAllStringSubmatch(strings.ToLower(content), 4) {
		// arch/common is code that all architectures share.
		if m[1] == "common" {
			continue
		}
		mentioned = append(mentioned, m[1])
		if strings.HasPrefix(archKey(m[1]), archKey(family)) {
			own = append(own, m[1])
		}
	}
	// A comment can compare the recipe with those of other architectures.
	if len(own) > 0 {
		mentioned = own
	}
	for _, m := range mentioned {
		add(m)
	}
	return hints
}

// recipeModelNames are the names in Radiance's recipe files that do not say
// which architecture they are for. model is the name that the model's
// repository uses, when that is another one.
var recipeModelNames = []struct{ prefix, model, arch string }{
	{"q38-", "qwen3.8-", "qwen35"},
	{"q36-", "qwen3.6-", "qwen35moe"},
	{"ornith-", "", "qwen35"},
	{"matilda-", "", "qwen35"},
	{"sage-", "", "qwen35moe"},
	{"spark-", "", "spark25"},
	{"ling", "", "bailing"},
	{"glm53", "", "glm5next"},
	{"hy-memory-", "", "hyv3"},
	{"nanbeige", "", "nanbeige"},
	{"nemochonk-", "", "mistrallarge5"},
	{"nemotron74", "", "nemotronh"},
	{"translategemma-", "", "gemma3"},
}

var (
	sizeNameRe   = regexp.MustCompile(`^e?\d+(?:\.\d+)?b$`)
	activeNameRe = regexp.MustCompile(`^a\d+(?:\.\d+)?b$`)
	layerRuleRe  = regexp.MustCompile(`^blk\.(\d+)\.`)
	// draftRequiredRe matches a command with a drafter that is not optional:
	// upstream puts the optional one in brackets.
	draftRequiredRe = regexp.MustCompile(`(?m)^#.*[^\[\s]\s+--draft-model\s+<`)
	prepCommandRe   = regexp.MustCompile(`(?m)^#.*\bpython3?\s+(tools/[a-z0-9_]+\.py)`)
	int4InputRe     = regexp.MustCompile(`(?mi)^#.*\brad-convert\s+<[^>]*(?:int4|w4a16)[^>]*>`)
	tableBitsRe     = regexp.MustCompile(`^[a-z]+(\d)`)
	paddedInputRe   = regexp.MustCompile(`(?m)^#.*\brad-convert\s+<[^>]*pad[^>]*>`)
)

// recipePrepTool returns the tool that makes the checkpoint which a recipe
// reads, "" for a recipe that reads the published one.
func recipePrepTool(content string) string {
	if m := prepCommandRe.FindStringSubmatch(content); m != nil {
		return m[1]
	}
	if paddedInputRe.MatchString(content) {
		return "tools/pad_tp.py"
	}
	return ""
}

// recipeModel is what the name of a recipe file says about its model.
type recipeModel struct {
	// words are the parts of the model's name, without its size.
	words []string
	// size is the number of parameters, such as "26b" or "e4b".
	size string
	// moe and dense are set when the name says it.
	moe, dense bool
}

func recipeModelOf(name string) (m recipeModel) {
	base := strings.ToLower(strings.TrimSuffix(filepath.Base(name), ".recipe"))
	for _, n := range recipeModelNames {
		if rest, ok := strings.CutPrefix(base, n.prefix); ok && n.model != "" {
			base = n.model + rest
		}
	}
	for part := range strings.SplitSeq(base, "-") {
		switch {
		case isQuantToken(part) || part == "df" || part == "df2":
			return m
		case part == "dense":
			m.dense = true
		case activeNameRe.MatchString(part):
			m.moe = true
		case sizeNameRe.MatchString(part):
			m.size = part
		default:
			m.words = append(m.words, archKey(part))
		}
	}
	return m
}

// repoKey is the form in which the names of repositories are compared. The
// folder of a downloaded checkpoint has "--" for the "/".
func repoKey(repo string) string {
	return strings.ToLower(strings.Replace(strings.TrimSpace(repo), "--", "/", 1))
}

// How near a recipe is to a model, the best first.
const (
	nearSameModel  = iota // the recipe is for this model
	nearSameSize          // for one of the same size
	nearUnknown           // the names do not say
	nearOtherModel        // for one of another size
)

// recipeNearness compares the model that a recipe names with the repository
// of a checkpoint.
func recipeNearness(m recipeModel, repo string) int {
	_, name, ok := strings.Cut(repoKey(repo), "/")
	if !ok {
		name = repoKey(repo)
	}
	size := ""
	for part := range strings.FieldsFuncSeq(name, func(r rune) bool { return r == '-' || r == '_' }) {
		if sizeNameRe.MatchString(part) {
			size = part
			break
		}
	}
	key := archKey(name)
	sameName := len(m.words) > 0
	for _, w := range m.words {
		sameName = sameName && strings.Contains(key, w)
	}
	switch {
	case sameName && m.size == size:
		return nearSameModel
	case m.size == "" || size == "":
		return nearUnknown
	case m.size == size:
		return nearSameSize
	}
	return nearOtherModel
}

// namesLayers reports whether the recipe has rules for single layers of its
// model, and none for all layers.
func namesLayers(rules []RecipeRule) bool {
	named := false
	for _, r := range rules {
		if isHeavyTensorPattern(r.Pattern) && !strings.HasPrefix(r.Pattern, "dflash.") {
			if !layerRuleRe.MatchString(r.Pattern) {
				return false
			}
			named = true
		}
	}
	return named
}

// weightBPW returns the bits per value that a recipe gives a weight: the first
// rule that matches one of the names decides. The names are those that
// different architectures have for the same thing. Without a rule, the weight
// stays as the checkpoint has it.
func weightBPW(rules []RecipeRule, stored float64, names ...string) float64 {
	for _, name := range names {
		for _, r := range rules {
			if ok, err := path.Match(r.Pattern, name); err == nil && ok {
				return ruleBPW(r)
			}
		}
	}
	return stored
}

var (
	mentionedRepoRe = regexp.MustCompile(`\b([A-Za-z0-9][A-Za-z0-9._-]{1,40}/[A-Za-z0-9][A-Za-z0-9._-]{2,80})\b`)
	draftFlagRepoRe = regexp.MustCompile(`--draft-model\s+<?([A-Za-z0-9][A-Za-z0-9._-]{1,40}/[A-Za-z0-9][A-Za-z0-9._-]{2,80})>?`)
	extraSetFlagRe  = regexp.MustCompile(`--set\s+([A-Za-z0-9_.-]+=[A-Za-z0-9_.,:+-]+)`)
)

func extractSuggestedDraftRepo(content string) string {
	var fallback string
	for _, raw := range strings.Split(content, "\n") {
		line := strings.TrimSpace(raw)
		if !strings.HasPrefix(line, "#") {
			if line != "" {
				break
			}
			continue
		}
		if m := draftFlagRepoRe.FindStringSubmatch(line); len(m) == 2 {
			return m[1]
		}
		if fallback == "" {
			for _, m := range mentionedRepoRe.FindAllStringSubmatch(line, -1) {
				repo := m[1]
				owner, name, ok := strings.Cut(repo, "/")
				if !ok {
					continue
				}
				ol := strings.ToLower(owner)
				if ol == "arch" || ol == "data" || ol == "docs" || ol == "tools" || ol == "http" || ol == "https" {
					continue
				}
				nl := strings.ToLower(name)
				if strings.Contains(nl, "dflash") || strings.Contains(nl, "speculator") {
					fallback = repo
					break
				}
			}
		}
	}
	return fallback
}

func extractExtraSetFlags(content string) []string {
	seen := map[string]bool{}
	var out []string
	for _, raw := range strings.Split(content, "\n") {
		line := strings.TrimSpace(raw)
		if !strings.HasPrefix(line, "#") {
			if line != "" {
				break
			}
			continue
		}
		for _, m := range extraSetFlagRe.FindAllStringSubmatch(line, -1) {
			kv := m[1]
			if !seen[kv] {
				seen[kv] = true
				out = append(out, kv)
			}
		}
	}
	return out
}

func extractMentionedRepos(content string) []string {
	seen := map[string]bool{}
	var out []string
	for _, raw := range strings.Split(content, "\n") {
		line := strings.TrimSpace(raw)
		if !strings.HasPrefix(line, "#") {
			if line != "" {
				break // only scan header comments
			}
			continue
		}
		line = strings.ReplaceAll(line, "https://huggingface.co/", "")
		for _, at := range mentionedRepoRe.FindAllStringIndex(line, -1) {
			repo := line[at[0]:at[1]]
			owner, name, ok := strings.Cut(repo, "/")
			if !ok || !looksLikeModelName(name) {
				continue
			}
			// A drafter is no model to convert.
			if strings.HasSuffix(strings.TrimRight(line[:at[0]], " =<"), "--draft-model") {
				continue
			}
			// Part of a longer path is no repository.
			if at[0] > 0 && line[at[0]-1] == '/' || at[1] < len(line) && line[at[1]] == '/' {
				continue
			}
			ol := strings.ToLower(owner)
			// Skip container/file path fragments like data/recipes, arch/gemma4, docs/IQR.md, tools/vhead.py, https://...
			switch ol {
			case "arch", "data", "docs", "tools", "scripts", "opt", "models", "http", "https", "vhead", "stilldeadcode":
				continue
			}
			if strings.HasSuffix(strings.ToLower(name), ".recipe") || strings.HasSuffix(strings.ToLower(name), ".py") ||
				strings.HasSuffix(strings.ToLower(name), ".md") || strings.HasSuffix(strings.ToLower(name), ".rad") ||
				strings.HasSuffix(strings.ToLower(name), ".json") || strings.HasSuffix(strings.ToLower(name), ".h") ||
				strings.Contains(strings.ToLower(name), "dflash") || strings.Contains(strings.ToLower(name), "speculator") {
				continue
			}
			if !seen[repo] {
				seen[repo] = true
				out = append(out, repo)
			}
		}
	}
	return out
}

// looksLikeModelName tells "Qwen4-35B-A3B" from the second half of the many
// other things with a slash in a recipe's comments, such as "154/164",
// "FP8/BF16" and "shared/dense".
func looksLikeModelName(name string) bool {
	return strings.Contains(name, "-") && strings.ContainsAny(name, "0123456789") &&
		strings.ContainsFunc(name, func(r rune) bool { return r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' })
}

func isQuantToken(s string) bool {
	for _, p := range []string{"bf16", "fp8", "fp4", "iq", "i8", "i4", "w4", "w8", "q4", "q8", "mxfp", "native", "ud", "gguf", "autoround"} {
		if strings.HasPrefix(s, p) {
			return true
		}
	}
	return false
}

func detectQuantFamily(name string, rules []RecipeRule) string {
	lower := strings.ToLower(name)
	for _, fam := range []struct{ needle, label string }{
		{"iq4r", "IQ4R"}, {"iqr-v4", "IQ4R"}, {"iq8r", "IQ8R"},
		{"iq6r", "IQ6R"}, {"iq3r", "IQ3R"}, {"iq2r", "IQ2R"},
		{"iq1s", "IQ1S"}, {"mxfp4", "MXFP4"}, {"m2xfp4", "M2XFP4"},
		{"w4a8", "W4A8"}, {"w8a8", "W8A8"}, {"fp8", "FP8"}, {"bf16", "BF16"},
	} {
		if strings.Contains(lower, fam.needle) {
			return fam.label
		}
	}
	if len(rules) == 0 {
		return "BF16"
	}
	// Infer from dominant FFN/expert rules.
	for _, r := range rules {
		if isHeavyTensorPattern(r.Pattern) {
			if r.Quantizer == "m2xfp4" {
				return "M2XFP4"
			}
			if r.Quantizer == "bf16x12" {
				return "BF16x12"
			}
			if r.Quantizer == "ggml" && r.Options["type"] != "" {
				return strings.ToUpper(r.Options["type"])
			}
			if _, hasTCQ := r.Options["tcq"]; hasTCQ {
				if bits := codeBits(r.Options["codes"]); bits > 0 {
					return fmt.Sprintf("IQ%.0fR", bits)
				}
				return "IQR"
			}
			if codes := r.Options["codes"]; codes != "" {
				return strings.ToUpper(codes)
			}
		}
	}
	return strings.ToUpper(rules[0].Quantizer)
}

func isHeavyTensorPattern(pat string) bool {
	p := strings.ToLower(pat)
	return strings.Contains(p, "ffn") || strings.Contains(p, "exps") ||
		strings.Contains(p, ".e*") || strings.Contains(p, ".gu") ||
		strings.Contains(p, ".dn") || strings.Contains(p, "mlp") || pat == "*"
}

func ruleBPW(r RecipeRule) float64 {
	switch r.Quantizer {
	case "m2xfp4":
		return 4.5
	case "bf16x12":
		return 12.25
	case "bf16":
		return 16.0
	case "fp8":
		return 8.25
	case "ggml":
		if b, ok := ggmlBits[strings.ToLower(r.Options["type"])]; ok {
			return b
		}
		return 4.5
	case "exl3i":
		if rate, err := strconv.ParseFloat(r.Options["rate"], 64); err == nil && rate > 0 {
			return rate + 0.1
		}
		return 4.1
	}
	bits := codeBits(r.Options["codes"])
	if m := tableBitsRe.FindStringSubmatch(strings.ToLower(r.Options["table"])); bits <= 0 && m != nil {
		// A table such as "w4nl" holds the values that codes of 4 bits mean.
		bits, _ = strconv.ParseFloat(m[1], 64)
	}
	if bits <= 0 {
		return 16.0
	}
	// Add scale overhead per group.
	scaleOverhead := 0.25
	if g, err := strconv.Atoi(r.Options["group"]); err == nil && g > 0 {
		scaleBits := 16.0
		switch strings.ToLower(r.Options["scale"]) {
		case "f32":
			scaleBits = 32.0
		case "u8", "i8", "fp8_e4m3", "e8m0":
			scaleBits = 8.0
		}
		scaleOverhead = scaleBits / float64(g)
	} else if _, hasTCQ := r.Options["tcq"]; hasTCQ {
		// Trellis carries one f32 scale per row (tiny overhead per weight).
		scaleOverhead = 0.08
	}
	return bits + scaleOverhead
}

func codeBits(codes string) float64 {
	c := strings.ToLower(strings.TrimSpace(codes))
	if m := codeBitsRe.FindStringSubmatch(c); len(m) == 2 {
		if n, err := strconv.Atoi(m[1]); err == nil {
			return float64(n)
		}
	}
	if m := fpBitsRe.FindStringSubmatch(c); len(m) == 2 {
		if n, err := strconv.Atoi(m[1]); err == nil {
			return float64(n)
		}
	}
	return 0
}

func estimateRecipeBPW(name string, rules []RecipeRule) float64 {
	if len(rules) == 0 {
		lower := strings.ToLower(name)
		switch {
		case strings.Contains(lower, "fp8"):
			return 8.5
		case strings.Contains(lower, "mxfp4"):
			return 4.5
		default:
			return 16.0
		}
	}
	var heavySum, heavyCnt float64
	var lightSum, lightCnt float64
	for _, r := range rules {
		if strings.HasPrefix(strings.ToLower(r.Pattern), "dflash.") || strings.HasPrefix(strings.ToLower(r.Pattern), "draft.") {
			continue
		}
		bpw := ruleBPW(r)
		if isHeavyTensorPattern(r.Pattern) {
			heavySum += bpw
			heavyCnt++
		} else {
			lightSum += bpw
			lightCnt++
		}
	}
	if heavyCnt > 0 && lightCnt > 0 {
		// FFN/expert weights typically account for ~80% of total parameters,
		// attention/head/embeddings ~20%.
		return 0.80*(heavySum/heavyCnt) + 0.20*(lightSum/lightCnt)
	}
	if heavyCnt > 0 {
		return heavySum / heavyCnt
	}
	if lightCnt > 0 {
		return lightSum / lightCnt
	}
	return 16.0
}
