package benchmark

import (
	"strings"
	"testing"
)

func forkRun(id string) BenchmarkRun {
	return BenchmarkRun{
		ID: id, ModelName: "Qwen · avalon-1", Preset: "internal-quick", Status: StatusCompleted,
		Build:   BuildSnapshot{ID: "avalon-abc-rocm", Profile: "rocm", GitRef: "main"},
		BuildID: "avalon-abc-rocm",
		Engine:  &EngineSnapshot{Kind: "fork", Instance: "avalon-1", Name: "Avalon", ForkID: "avalon"},
		Summary: &BenchmarkSummary{AvgGenTokPerSec: 40, AvgPromptTokPerSec: 900},
	}
}

func radianceRun(id string) BenchmarkRun {
	return BenchmarkRun{
		ID: id, ModelName: "Qwen · main", Preset: "internal-quick", Status: StatusCompleted,
		Engine:  &EngineSnapshot{Kind: "radiance", Instance: "main", Name: "Radiance", Image: "stilldeadcode/radiance:2.5.0"},
		Summary: &BenchmarkSummary{AvgGenTokPerSec: 120, AvgPromptTokPerSec: 3000},
	}
}

func basaltRun(id string) BenchmarkRun {
	return BenchmarkRun{
		ID: id, ModelName: "Qwen · main", Preset: "internal-quick", Status: StatusCompleted,
		Engine:  &EngineSnapshot{Kind: "basalt", Instance: "main", Name: "Basalt", Image: "ghcr.io/tmac1973/basalt:0.11.0", ContextSize: 131072, KVCache: "int8"},
		Summary: &BenchmarkSummary{AvgGenTokPerSec: 290, AvgPromptTokPerSec: 20000},
	}
}

func strataRun(id, draft string) BenchmarkRun {
	return BenchmarkRun{
		ID: id, ModelName: "Qwen · main", Quant: "UD-Q4_K_XL", Preset: "internal-quick", Status: StatusCompleted,
		Engine:  &EngineSnapshot{Kind: "strata", Instance: "main", Name: "Strata", Image: "ghcr.io/niko1221/strata:0.2.44-cuda", ContextSize: 98304, DraftModel: draft},
		Summary: &BenchmarkSummary{AvgGenTokPerSec: 132, AvgPromptTokPerSec: 7000},
	}
}

func routerRun(id string) BenchmarkRun {
	return BenchmarkRun{
		ID: id, ModelName: "Qwen", Quant: "Q4_K_M", Preset: "internal-quick", Status: StatusCompleted,
		Build:   BuildSnapshot{ID: "b1", Profile: "rocm", GitRef: "b12600"},
		Config:  ConfigSnapshot{GPULayers: 999, ContextSize: 8192},
		Summary: &BenchmarkSummary{AvgGenTokPerSec: 30, AvgPromptTokPerSec: 800},
	}
}

func TestEngineAndVersionLabels(t *testing.T) {
	cases := []struct {
		run             BenchmarkRun
		engine, version string
	}{
		{routerRun("a"), "llama.cpp", "rocm · b12600"},
		{forkRun("b"), "Avalon · avalon-1", "rocm · main"},
		{radianceRun("c"), "Radiance · main", "2.5.0"},
		{basaltRun("d"), "Basalt · main", "0.11.0"},
		{strataRun("e", "on"), "Strata · main", "0.2.44-cuda"},
	}
	for _, c := range cases {
		if got := c.run.EngineLabel(); got != c.engine {
			t.Errorf("%s engine = %q, want %q", c.run.ID, got, c.engine)
		}
		if got := c.run.VersionLabel(); got != c.version {
			t.Errorf("%s version = %q, want %q", c.run.ID, got, c.version)
		}
	}
	for in, want := range map[string]string{
		"stilldeadcode/radiance:2.5.0": "2.5.0",
		"radiance":                     "radiance",
		"localhost:5000/radiance":      "localhost:5000/radiance",
		"localhost:5000/radiance:2.4":  "2.4",
	} {
		if got := ImageTag(in); got != want {
			t.Errorf("ImageTag(%q) = %q, want %q", in, got, want)
		}
	}
}

// Runs that differ only by engine are told apart by it; their missing
// config is not shown as llama.cpp defaults.
func TestCompareLabelsByEngine(t *testing.T) {
	runs := []BenchmarkRun{routerRun("r"), forkRun("f"), radianceRun("x")}
	labels := BuildRunLabels(runs)
	seen := map[string]bool{}
	for _, r := range runs {
		l := labels[r.ID].Short
		if seen[l] {
			t.Errorf("label %q used twice", l)
		}
		seen[l] = true
	}
	if !strings.Contains(labels["f"].Short, "Avalon · avalon-1") || !strings.Contains(labels["x"].Short, "Radiance · main") {
		t.Errorf("labels = %+v", labels)
	}
	if strings.Contains(labels["x"].Full, "KV cache") || strings.Contains(labels["x"].Full, "flash attention") {
		t.Errorf("a Radiance run's tooltip states llama.cpp settings:\n%s", labels["x"].Full)
	}
	if CompareCellText("context", runs[2]) != "—" || CompareCellText("size", runs[1]) != "—" {
		t.Error("instance runs must show a dash for settings they did not record")
	}
	if CompareCellText("build", runs[2]) != "2.5.0" {
		t.Errorf("Radiance build cell = %q", CompareCellText("build", runs[2]))
	}

	// Router runs alone are labelled as before: no engine in the label,
	// and no "engine llama.cpp" in the shared-columns line.
	a, b := routerRun("a"), routerRun("b")
	b.Preset = "internal-standard"
	only := BuildRunLabels([]BenchmarkRun{a, b})
	if strings.Contains(only["a"].Short, "llama.cpp") {
		t.Errorf("router-only label names the engine: %q", only["a"].Short)
	}
	_, common := compareColumnVariance([]BenchmarkRun{a, b})
	for _, c := range common {
		if c.Name == "engine" {
			t.Errorf("router-only comparison lists the engine as shared: %+v", c)
		}
	}
}

// A Basalt run shows the context and the KV cache format of its model's
// entry, and no other setting.
func TestCompareShowsBasaltSettings(t *testing.T) {
	bas, router := basaltRun("b"), routerRun("r")
	for name, want := range map[string]string{
		"context": "131072", "KV cache": "int8", "build": "0.11.0", "flash attention": "—", "batch": "—", "size": "—",
	} {
		if got := CompareCellText(name, bas); got != want {
			t.Errorf("%s = %q, want %q", name, got, want)
		}
	}
	// Left to the engine's defaults: a dash, not 0 or f16.
	unset := basaltRun("u")
	unset.Engine.ContextSize, unset.Engine.KVCache = 0, ""
	if c, k := CompareCellText("context", unset), CompareCellText("KV cache", unset); c != "—" || k != "—" {
		t.Errorf("default settings = %q and %q, want dashes", c, k)
	}
	// The label's tooltip has them too.
	if full := BuildRunLabels([]BenchmarkRun{bas, router})["b"].Full; !strings.Contains(full, "131072") || !strings.Contains(full, "int8") || strings.Contains(full, "flash attention") {
		t.Errorf("tooltip = %s", full)
	}
	router.Config.ContextSize = 131072
	if varies, _ := compareColumnVariance([]BenchmarkRun{bas, router}); varies["context"] || !varies["KV cache"] {
		t.Errorf("varies = %v, want the KV cache and not the context", varies)
	}
}

// Two Strata runs that differ in the draft model alone have labels that say
// so, and a llama.cpp run names its expert layers on the CPU.
func TestLabelsShowDraftModelAndCPUExperts(t *testing.T) {
	labels := BuildRunLabels([]BenchmarkRun{strataRun("on", "on"), strataRun("off", "off")})
	if on, off := labels["on"].Short, labels["off"].Short; on != "speculative decoding draft model" || off != "speculative decoding no draft model" {
		t.Errorf("labels = %q and %q", on, off)
	}
	if got := strataRun("x", "off").Engine.SettingsText(); got != "Context: 98304 | Draft model: off" {
		t.Errorf("settings = %q", got)
	}
	whole, split := routerRun("a"), routerRun("b")
	split.Config.CPUMoE = 12
	labels = BuildRunLabels([]BenchmarkRun{whole, split})
	if got := labels["b"]; got.Short != "CPU expert layers 12" || !strings.Contains(got.Full, "GPU layers: 999\nCPU expert layers: 12") {
		t.Errorf("label = %+v", got)
	}
}
