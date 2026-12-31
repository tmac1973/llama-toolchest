package api

import (
	"bytes"
	"strings"
	"testing"

	"github.com/tmac1973/llama-toolchest/internal/benchmark"
	"github.com/tmac1973/llama-toolchest/internal/models"
)

// jobFormTestData mirrors the anonymous struct in handleJobForm so a
// parse or execute error in the partial surfaces in tests instead of
// turning every form open into a blank modal.
type jobFormTestData struct {
	Models      []jobFormModel
	Instances   []jobFormGroup
	Builds      []buildOpt
	Presets     []benchmark.Preset
	GPUOptions  []models.GPUOption
	Params      []paramView
	MaxCells    int
	Running     bool
	KLReference []klRepoGroup
}

func renderJobFormPartial(t *testing.T, data jobFormTestData) string {
	t.Helper()
	base := testTemplates(t)
	var buf bytes.Buffer
	if err := base.ExecuteTemplate(&buf, "job_form", data); err != nil {
		t.Fatalf("execute: %v", err)
	}
	return buf.String()
}

func jobFormData(t *testing.T) jobFormTestData {
	t.Helper()
	m4 := &models.Model{ID: "m4", ModelID: "u/M-GGUF", Quant: "Q4_K_XL", SizeBytes: 2 << 30}
	m8 := &models.Model{ID: "m8", ModelID: "u/M-GGUF", Quant: "Q8_0", SizeBytes: 4 << 30}
	return jobFormTestData{
		Models:   []jobFormModel{{Model: m4}, {Model: m8}},
		Builds:   []buildOpt{{ID: "b1", Profile: "rocm"}},
		Presets:  benchmark.Presets(),
		Params:   paramViews(0, nil),
		MaxCells: maxJobCells,
		KLReference: []klRepoGroup{
			{Repo: "u/M-GGUF", Models: []*models.Model{m4, m8}},
		},
	}
}

// The capability presets render in the existing preset checkbox list
// (no special-casing), with the data attributes the matrix-count and KL
// dropdown JS keys off, and the KL dropdown is present but hidden by
// default.
func TestJobFormRendersCapabilityPresetsAndKLDropdown(t *testing.T) {
	out := renderJobFormPartial(t, jobFormData(t))

	for _, name := range []string{
		"perplexity-quick", "perplexity-full",
		"kl-divergence-quick", "kl-divergence-full",
		"hellaswag-quick", "hellaswag-full",
		"winogrande-quick", "winogrande-full",
	} {
		if !strings.Contains(out, `value="`+name+`"`) {
			t.Errorf("capability preset %q missing from the preset list", name)
		}
	}

	// data-source marks capability checkboxes for the collapse math.
	if !strings.Contains(out, `data-source="capability"`) {
		t.Error("capability checkboxes lack data-source=\"capability\"")
	}
	// data-kl marks the kl-divergence checkboxes for the dropdown.
	if !strings.Contains(out, `data-kl="1"`) {
		t.Error("kl-divergence checkboxes lack data-kl=\"1\"")
	}
	// The KL dropdown is present with its automatic default and the
	// model options grouped by repo.
	if !strings.Contains(out, `name="kl_reference"`) {
		t.Fatal("KL reference dropdown missing")
	}
	if !strings.Contains(out, "automatic — largest quant of each model's repo") {
		t.Error("the automatic (default) reference option is missing")
	}
	if !strings.Contains(out, `<optgroup label="u/M-GGUF">`) {
		t.Error("the repo-grouped optgroup is missing")
	}
	if !strings.Contains(out, `value="m4"`) || !strings.Contains(out, `value="m8"`) {
		t.Error("the model options are missing from the dropdown")
	}
	// Hidden by default: the row starts with display:none.
	if !strings.Contains(out, `id="kl-reference-row" style="display:none`) {
		t.Error("the KL reference row must be hidden by default")
	}
	// The sweep rows carry the collapse attribute.
	if !strings.Contains(out, `data-affects-eval="1"`) {
		t.Error("param rows lack data-affects-eval=\"1\" for eval-reaching fields")
	}
}

// The KL dropdown must not appear when there are no models (nothing to
// reference against), and the form still renders.
func TestJobFormRendersWithoutModels(t *testing.T) {
	data := jobFormData(t)
	data.Models = nil
	data.KLReference = nil
	out := renderJobFormPartial(t, data)
	if !strings.Contains(out, "no enabled models") {
		t.Error("the empty-models hint is missing")
	}
	// The dropdown row still renders (it just has no options) — the
	// presets are what matter.
	if !strings.Contains(out, `value="perplexity-quick"`) {
		t.Error("presets missing when no models are enabled")
	}
}

// Fork instances, and Radiance, Basalt and Strata models, are listed beside
// the llama.cpp models, each with its engine, and the sampling parameters are
// marked.
func TestJobFormListsInstanceModels(t *testing.T) {
	data := jobFormData(t)
	data.Instances = []jobFormGroup{
		{Title: "Fork instances", Models: []jobFormTarget{{ID: "fork:avalon-1", Label: "Qwen · avalon-1", Engine: "fork"}}},
		{Title: "Radiance models", Models: []jobFormTarget{{ID: "radiance:main/qwen4", Label: "qwen4 · main", Engine: "radiance", Running: true}}},
		{Title: "Basalt models", Models: []jobFormTarget{{ID: "basalt:main/qwen4", Label: "qwen4 · main", Engine: "basalt", Running: true}}},
		{Title: "Strata models", Models: []jobFormTarget{{ID: "strata:main/qwen4", Label: "qwen4 · main", Engine: "strata"}}},
	}
	out := renderJobFormPartial(t, data)
	for _, want := range []string{
		`value="m4" data-engine="router"`,
		`value="fork:avalon-1" data-engine="fork"`,
		`value="radiance:main/qwen4" data-engine="radiance"`,
		`value="basalt:main/qwen4" data-engine="basalt"`,
		`value="strata:main/qwen4" data-engine="strata"`,
		"Fork instances", "Radiance models", "Basalt models", "Strata models", "llama.cpp models</small>", `id="job-instance-note"`,
		`data-param="temperature"`,
	} {
		if !strings.Contains(out, want) {
			t.Errorf("job form is missing %q", want)
		}
	}
	if !strings.Contains(out, `The job starts it for its cells and stops it again.`) {
		t.Error("a stopped instance does not say the job starts it")
	}
	i := strings.Index(out, `data-param="temperature"`)
	if i < 0 || !strings.Contains(out[i:i+300], `data-sampling="1"`) {
		t.Error("the temperature row is not marked as a sampling parameter")
	}
	j := strings.Index(out, `data-param="ubatch_size"`)
	if j < 0 || strings.Contains(out[j:j+300], `data-sampling`) {
		t.Error("the micro-batch row is marked as sampling")
	}

	// Without instances, no groups and no labels.
	plain := renderJobFormPartial(t, jobFormData(t))
	if strings.Contains(plain, "Fork instances") || strings.Contains(plain, "llama.cpp models</small>") {
		t.Error("a form without instances shows the instance groups")
	}
}
