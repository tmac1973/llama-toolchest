package radconvert

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/tmac1973/llama-toolchest/internal/llmcall"
)

// radianceRepoURL is a read-only copy of Radiance's source code. The original
// on codeberg.org needs a login since December 2026. Change this, and the links
// in README.md and docs/guides, when Radiance has a new public address.
const radianceRepoURL = "https://git.radiance.stilldeadco.de/radiance/radiance-ro"

// GenerateModelCard produces a deterministic Hugging Face README.md for a
// completed Radiance conversion job. Its YAML frontmatter tags the repo with
// "radiance" and "tp<N>", and its Radiance serve YAML block is formatted so
// internal/radiance.FromCard parses it cleanly.
func GenerateModelCard(job Job, repoID string) string {
	tp := job.Target.TP
	if tp <= 0 {
		tp = 1
	}
	var b strings.Builder
	b.WriteString("---\n")
	if job.Source.Repo != "" {
		fmt.Fprintf(&b, "base_model: %s\n", job.Source.Repo)
	}
	b.WriteString("library_name: radiance\n")
	b.WriteString("tags:\n")
	b.WriteString("  - radiance\n")
	fmt.Fprintf(&b, "  - tp%d\n", tp)
	b.WriteString("---\n\n")

	title := repoID
	if title == "" {
		title = job.OutputFilename
	}
	fmt.Fprintf(&b, "# %s\n\n", title)
	if job.Source.Repo != "" {
		fmt.Fprintf(&b, "Converted to the [Radiance](%s) `.rad` format from `%s` using `llama-toolchest`.\n\n", radianceRepoURL, job.Source.Repo)
	} else {
		fmt.Fprintf(&b, "Converted to the [Radiance](%s) `.rad` format using `llama-toolchest`.\n\n", radianceRepoURL)
	}

	b.WriteString("## Conversion details\n\n")
	fmt.Fprintf(&b, "- **File:** `%s` (%.2f GiB)\n", job.OutputFilename, float64(job.OutputSizeBytes)/(1<<30))
	if job.Image != "" {
		fmt.Fprintf(&b, "- **Radiance image:** `%s`\n", job.Image)
	}
	if job.RecipeName != "" {
		fmt.Fprintf(&b, "- **Recipe:** `%s`%s\n", job.RecipeName, ternaryStr(job.StripCalib, " (RTN / uncalibrated)", ""))
	}
	if job.DraftSource != nil {
		draftRef := job.DraftSource.Repo
		if draftRef == "" {
			draftRef = job.DraftSource.LocalPath
		}
		if draftRef != "" {
			fmt.Fprintf(&b, "- **Draft model (speculator):** `%s`\n", draftRef)
		}
	}
	fmt.Fprintf(&b, "- **Target layout:** `tp=%d`", tp)
	if job.Target.TargetContextTokens > 0 {
		fmt.Fprintf(&b, ", context `%d` tokens", job.Target.TargetContextTokens)
	}
	b.WriteString("\n\n")

	if job.KLD != nil {
		b.WriteString("## Quality verification (KL divergence)\n\n")
		b.WriteString("| Metric | Value |\n|---|---|\n")
		fmt.Fprintf(&b, "| Mean KLD | `%.4f` |\n", job.KLD.MeanKLD)
		fmt.Fprintf(&b, "| Median KLD | `%.4f` |\n", job.KLD.MedianKLD)
		fmt.Fprintf(&b, "| p99 KLD | `%.4f` |\n", job.KLD.P99KLD)
		fmt.Fprintf(&b, "| Top-1 Agreement | `%.2f%%` |\n", job.KLD.Top1Agreement*100)
		if job.KLD.ScoredPositions > 0 {
			fmt.Fprintf(&b, "| Scored Positions | `%d` |\n", job.KLD.ScoredPositions)
		}
		b.WriteString("\n")
		if job.KLD.CalibrationText {
			b.WriteString("Measured on the text that the model was calibrated with. Expect higher values on other text.\n\n")
		}
	}

	b.WriteString("## Serve with Radiance\n\n")
	b.WriteString("```yaml\nmodels:\n")
	modelName := job.OutputSlug
	if modelName == "" {
		modelName = "model"
	}
	fmt.Fprintf(&b, "  %s:\n", modelName)
	fmt.Fprintf(&b, "    model: /models/%s\n", job.OutputFilename)
	fmt.Fprintf(&b, "    tp: %d\n", tp)
	if job.Target.TargetContextTokens > 0 {
		fmt.Fprintf(&b, "    max-model-len: %d\n", job.Target.TargetContextTokens)
	}
	b.WriteString("    max-num-seqs: 8\n")
	if job.Target.KVCacheDType != "" {
		fmt.Fprintf(&b, "    kv-cache-dtype: %s\n", job.Target.KVCacheDType)
	}
	if job.PlannedHostPoolMiB > 0 {
		fmt.Fprintf(&b, "    host-pool-mib: %d\n", job.PlannedHostPoolMiB)
	}
	if job.ServeHints != nil {
		if job.ServeHints.Temperature != nil {
			fmt.Fprintf(&b, "    temp: %g\n", *job.ServeHints.Temperature)
		}
		if job.ServeHints.TopP != nil {
			fmt.Fprintf(&b, "    top-p: %g\n", *job.ServeHints.TopP)
		}
		if job.ServeHints.TopK != nil {
			fmt.Fprintf(&b, "    top-k: %d\n", *job.ServeHints.TopK)
		}
		if job.ServeHints.MinP != nil {
			fmt.Fprintf(&b, "    min-p: %g\n", *job.ServeHints.MinP)
		}
	}
	b.WriteString("```\n")

	if strings.TrimSpace(job.RecipeText) != "" {
		b.WriteString("\n## Recipe\n\n```text\n")
		eff := job.RecipeText
		if job.StripCalib {
			eff = StripCalibration(eff)
		}
		b.WriteString(strings.TrimRight(eff, "\n"))
		b.WriteString("\n```\n")
	}
	return b.String()
}

// PolishModelCard asks the selected LLM to improve prose readability of a
// generated README while preserving the YAML frontmatter, models: serve YAML
// block, and KLD metrics verbatim. If the LLM alters those blocks, it returns
// the original deterministic draft with an error explaining why.
func PolishModelCard(ctx context.Context, llm *llmcall.Client, modelRef, draftMarkdown string) (string, error) {
	var raw struct {
		Markdown string `json:"markdown"`
	}
	schema := map[string]any{
		"type":                 "object",
		"properties":           map[string]any{"markdown": map[string]any{"type": "string"}},
		"required":             []string{"markdown"},
		"additionalProperties": false,
	}
	sys := `Polish the prose of this Hugging Face model card for clarity while keeping the YAML frontmatter (--- ... ---), the Radiance YAML code block (models: ...), the Recipe block, and every KLD number verbatim.`
	err := llm.JSON(ctx, modelRef, "radiance_readme_polish", schema, []llmcall.Message{
		{Role: "system", Content: sys},
		{Role: "user", Content: draftMarkdown},
	}, &raw)
	if err != nil {
		return draftMarkdown, err
	}
	polished := strings.TrimSpace(raw.Markdown) + "\n"
	if !strings.HasPrefix(polished, "---\n") || !strings.Contains(polished, "models:\n") {
		return draftMarkdown, errors.New("LLM polish dropped required YAML frontmatter or models: serve block; kept deterministic draft")
	}
	return polished, nil
}

func ternaryStr(cond bool, a, b string) string {
	if cond {
		return a
	}
	return b
}
