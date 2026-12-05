package benchmark

import (
	"strings"
	"testing"
)

func benchyRow(conc int, tg float64) LlamaBenchyResult {
	return LlamaBenchyResult{
		Concurrency:  conc,
		PPThroughput: &LlamaBenchyMetric{Mean: 1000 * float64(conc)},
		TGThroughput: &LlamaBenchyMetric{Mean: tg, Values: []float64{tg}},
	}
}

// A run at several concurrencies keeps its concurrency-1 averages and
// gains the best total speed with its level.
func TestSummarizeBenchyPeak(t *testing.T) {
	s := summarizeBenchy([]LlamaBenchyResult{benchyRow(1, 60), benchyRow(4, 190), benchyRow(8, 344)})
	if s.AvgGenTokPerSec != 60 || s.AvgPromptTokPerSec != 1000 {
		t.Errorf("concurrency-1 averages changed: %+v", s)
	}
	if s.PeakGenTokPerSec != 344 || s.PeakConcurrency != 8 || s.PeakText() != "344 · c8" {
		t.Errorf("peak = %v at c%d (%q)", s.PeakGenTokPerSec, s.PeakConcurrency, s.PeakText())
	}
	// A llama.cpp model with one slot can peak below the top level.
	s = summarizeBenchy([]LlamaBenchyResult{benchyRow(1, 60), benchyRow(4, 62), benchyRow(8, 58)})
	if s.PeakConcurrency != 4 {
		t.Errorf("peak level = %d, want 4", s.PeakConcurrency)
	}
	// One level: no peak.
	s = summarizeBenchy([]LlamaBenchyResult{benchyRow(1, 60)})
	if s.PeakConcurrency != 0 || s.PeakText() != "" {
		t.Errorf("single-level run has a peak: %+v", s)
	}
	var none *BenchmarkSummary
	if none.PeakText() != "" {
		t.Error("nil summary has a peak")
	}
}

func TestConcurrencyPresetArgs(t *testing.T) {
	p := GetPreset("benchy-concurrency")
	if p.Name != "benchy-concurrency" || p.EffectiveSource() != PresetSourceBenchy {
		t.Fatalf("preset = %+v", p)
	}
	args := strings.Join(BuildBenchyArgs(BenchyConfig{Concurrency: p.Concurrency, PromptSizes: p.PromptTokens, GenSizes: []int{p.GenTokens}}), " ")
	if multi := strings.Join(BuildBenchyArgs(BenchyConfig{PromptSizes: []int{512, 2048}}), " "); !strings.Contains(multi, "--pp 512 2048") {
		t.Errorf("prompt sizes not one list: %s", multi)
	}
	// One flag with every level: llama-benchy keeps only the last of a
	// repeated flag, which is how the first field test measured only c8.
	if strings.Count(args, "--concurrency") != 1 {
		t.Errorf("--concurrency repeated: %s", args)
	}
	for _, want := range []string{"--concurrency 1 4 8", "--pp 2048", "--tg 128"} {
		if !strings.Contains(args, want) {
			t.Errorf("args lack %q: %s", want, args)
		}
	}
}

func TestComparisonHasPeak(t *testing.T) {
	a := routerRun("a")
	b := routerRun("b")
	if BuildComparison([]BenchmarkRun{a, b}).HasPeak {
		t.Error("HasPeak without a concurrency run")
	}
	b.Summary = &BenchmarkSummary{AvgGenTokPerSec: 30, PeakGenTokPerSec: 90, PeakConcurrency: 4}
	if !BuildComparison([]BenchmarkRun{a, b}).HasPeak {
		t.Error("HasPeak missing")
	}
}
