package api

import (
	"encoding/csv"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/tmac1973/llama-toolchest/internal/benchmark"
)

func engineRuns() []benchmark.BenchmarkRun {
	return []benchmark.BenchmarkRun{
		{ID: "run-router", ModelID: "m1", ModelName: "Qwen", Quant: "Q4_K_M", Status: benchmark.StatusCompleted,
			BuildID: "b1", Preset: "internal-quick", Summary: &benchmark.BenchmarkSummary{AvgGenTokPerSec: 30}},
		{ID: "run-fork", ModelID: "fork:avalon-1", ModelName: "Qwen · avalon-1", Status: benchmark.StatusCompleted,
			BuildID: "avalon-abc-rocm", Build: benchmark.BuildSnapshot{ID: "avalon-abc-rocm", Profile: "rocm", GitRef: "main"},
			Engine: &benchmark.EngineSnapshot{Kind: "fork", Instance: "avalon-1", Name: "Avalon"},
			Preset: "internal-quick", Summary: &benchmark.BenchmarkSummary{AvgGenTokPerSec: 40}},
		{ID: "run-rad", ModelID: "radiance:main/qwen4", ModelName: "qwen4 · main", Status: benchmark.StatusCompleted,
			Engine: &benchmark.EngineSnapshot{Kind: "radiance", Instance: "main", Name: "Radiance", Model: "qwen4", Image: "stilldeadcode/radiance:2.5.0"},
			Preset: "internal-quick", Summary: &benchmark.BenchmarkSummary{AvgGenTokPerSec: 120}},
	}
}

// The job table gains an Engine column when a cell measures a fork or
// Radiance model, names pending instance cells, and shows a Radiance
// run's image tag as its build.
func TestJobDetailShowsTheEngine(t *testing.T) {
	s := benchListServer(t)
	s.bench = benchmark.NewStore(t.TempDir(), nil)
	runs := engineRuns()
	for _, r := range runs {
		s.bench.Save(r)
	}
	job := &benchmark.BenchmarkJob{ID: "job-e", Cells: []benchmark.JobCell{
		{ModelID: "m1", BuildID: "b1", Preset: "internal-quick", Status: benchmark.CellStatusCompleted, BenchmarkRunID: "run-router"},
		{ModelID: "fork:avalon-1", Preset: "internal-quick", Status: benchmark.CellStatusCompleted, BenchmarkRunID: "run-fork"},
		{ModelID: "radiance:main/qwen4", Preset: "internal-quick", Status: benchmark.CellStatusCompleted, BenchmarkRunID: "run-rad"},
		{ModelID: "radiance:main/other", Preset: "internal-quick", Status: benchmark.CellStatusPending},
	}}
	rec := httptest.NewRecorder()
	s.renderJobDetail(rec, job)
	out := rec.Body.String()
	for _, want := range []string{">Engine</th>", "<small>llama.cpp</small>", "<small>Avalon · avalon-1</small>",
		"<small>Radiance · main</small>", "<kbd>2.5.0</kbd>", "<kbd>rocm · main</kbd>", "other · main", `colspan="12"`} {
		if !strings.Contains(out, want) {
			t.Errorf("job table is missing %q\n%s", want, out)
		}
	}

	// A router-only job has no Engine column.
	rec = httptest.NewRecorder()
	s.renderJobDetail(rec, &benchmark.BenchmarkJob{ID: "job-r", Cells: job.Cells[:1]})
	if strings.Contains(rec.Body.String(), ">Engine</th>") {
		t.Error("a router-only job shows the Engine column")
	}
}

func TestRunDetailShowsTheEngine(t *testing.T) {
	rad := engineRuns()[2]
	rad.Cards = []benchmark.CardMemory{{Index: 0, UsedMiB: 32000, TotalMiB: 32624}}
	var b strings.Builder
	if err := benchTemplates(t).ExecuteTemplate(&b, "benchmark_detail", &rad); err != nil {
		t.Fatal(err)
	}
	out := b.String()
	for _, want := range []string{"Radiance · main", "<kbd>stilldeadcode/radiance:2.5.0</kbd>", "Not measured for fork, Radiance, Basalt and Strata runs"} {
		if !strings.Contains(out, want) {
			t.Errorf("run detail is missing %q\n%s", want, out)
		}
	}
	if strings.Contains(out, "too little for normal use") || strings.Contains(out, "KV Quant") {
		t.Errorf("run detail shows router-only notes for a Radiance run\n%s", out)
	}

	bas := engineRuns()[2]
	bas.Engine = &benchmark.EngineSnapshot{Kind: "basalt", Instance: "main", Name: "Basalt", Model: "qwen4", Image: "ghcr.io/tmac1973/basalt:0.11.0", ContextSize: 131072, KVCache: "int8"}
	b.Reset()
	if err := benchTemplates(t).ExecuteTemplate(&b, "benchmark_detail", &bas); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"Basalt · main", "<kbd>ghcr.io/tmac1973/basalt:0.11.0</kbd>", "Context: 131072 | KV cache: int8"} {
		if !strings.Contains(b.String(), want) {
			t.Errorf("Basalt run detail is missing %q\n%s", want, b.String())
		}
	}
}

// The run of a Strata model shows its settings, and says when toolchest had
// to measure the speeds itself.
func TestRunDetailShowsStrataSettings(t *testing.T) {
	run := engineRuns()[2]
	run.Engine = &benchmark.EngineSnapshot{Kind: "strata", Instance: "main", Name: "Strata", Model: "qwen4", Image: strataImage, ContextSize: 98304, KVCache: "int8", DraftModel: "on"}
	run.Results = []benchmark.BenchmarkResult{{PromptTokens: 200, GenTokens: 128, GenTokPerSec: 130}}
	detail := func() string {
		t.Helper()
		var b strings.Builder
		if err := benchTemplates(t).ExecuteTemplate(&b, "benchmark_detail", &run); err != nil {
			t.Fatal(err)
		}
		return b.String()
	}
	out := detail()
	for _, want := range []string{"Strata · main", "<kbd>" + strataImage + "</kbd>", "Context: 98304 | KV cache: int8 | Draft model: on"} {
		if !strings.Contains(out, want) {
			t.Errorf("run detail is missing %q\n%s", want, out)
		}
	}
	const note = "The engine sent no timings for some requests"
	if strings.Contains(out, note) {
		t.Error("the note on missing timings shows for a run that has them")
	}
	run.Results[0].FromStream = true
	if !strings.Contains(detail(), note) {
		t.Error("the note on missing timings is not there")
	}
}

// The expert layers on the CPU say whether a comparison with an engine that
// uses the GPU only is fair.
func TestRunDetailShowsCPUExpertLayers(t *testing.T) {
	run := engineRuns()[0]
	run.Config.CPUMoE = 12
	var b strings.Builder
	if err := benchTemplates(t).ExecuteTemplate(&b, "benchmark_detail", &run); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(b.String(), "CPU expert layers: 12") {
		t.Errorf("run detail has no CPU expert layers\n%s", b.String())
	}
}

func TestBenchUseRefusesInstanceRuns(t *testing.T) {
	s := benchListServer(t)
	run := engineRuns()[1]
	if ok, tip := s.benchUseOffer(&run); ok || !strings.Contains(tip, "set on the instance") {
		t.Errorf("use offer = %v %q", ok, tip)
	}
}

func TestCSVEngineColumns(t *testing.T) {
	runs := engineRuns()
	for _, write := range []func(*csv.Writer) error{
		func(cw *csv.Writer) error { return writeCSVCells(cw, runs, nil) },
		func(cw *csv.Writer) error { return writeCSVSummary(cw, runs, nil) },
	} {
		rows := parseCSV(t, write)
		n := len(rows[0])
		if rows[0][n-3] != "engine" || rows[0][n-1] != "image" {
			t.Fatalf("header ends %v", rows[0][n-3:])
		}
		for i, row := range rows {
			if len(row) != n {
				t.Errorf("row %d has %d fields, header has %d", i, len(row), n)
			}
		}
		last := rows[len(rows)-1]
		if last[n-3] != "Radiance" || last[n-2] != "main" || last[n-1] != "stilldeadcode/radiance:2.5.0" {
			t.Errorf("Radiance row ends %v", last[n-3:])
		}
		if rows[1][n-3] != "llama.cpp" || rows[1][n-1] != "" {
			t.Errorf("router row ends %v", rows[1][n-3:])
		}
	}
}

// A job with a concurrency run shows the Peak column; one without does not.
func TestJobDetailPeakColumn(t *testing.T) {
	s := benchListServer(t)
	s.bench = benchmark.NewStore(t.TempDir(), nil)
	run := engineRuns()[2]
	run.Summary = &benchmark.BenchmarkSummary{AvgGenTokPerSec: 120, PeakGenTokPerSec: 344, PeakConcurrency: 8}
	s.bench.Save(run)
	job := &benchmark.BenchmarkJob{ID: "job-p", Cells: []benchmark.JobCell{
		{ModelID: "radiance:main/qwen4", Preset: "benchy-concurrency", Status: benchmark.CellStatusCompleted, BenchmarkRunID: run.ID},
	}}
	rec := httptest.NewRecorder()
	s.renderJobDetail(rec, job)
	if out := rec.Body.String(); !strings.Contains(out, ">Peak gen t/s</th>") || !strings.Contains(out, "<td>344 · c8</td>") {
		t.Errorf("peak column missing\n%s", out)
	}
	run.Summary.PeakConcurrency = 0
	s.bench.Save(run)
	rec = httptest.NewRecorder()
	s.renderJobDetail(rec, job)
	if strings.Contains(rec.Body.String(), "Peak gen t/s") {
		t.Error("peak column shown without a concurrency run")
	}
}
