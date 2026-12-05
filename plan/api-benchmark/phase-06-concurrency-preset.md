# Phase 06 — Concurrency preset and peak column

**Depends on:** 04 (the job table and Compare layout with the engine column, which this phase extends) · **Enables:** 07 (field test of Radiance at concurrency)

## Goal

Add a `benchy-concurrency` preset that sends 1, 4 and 8 requests at once, for router, fork and Radiance models alike, and show its best result where users compare runs: a "Peak gen t/s" value with its concurrency level in the job table and in Compare. The run detail already lists every concurrency row and stays as is.

## Files touched

- `internal/benchmark/benchmark.go` — the preset; `BenchmarkSummary.PeakGen` fields.
- `internal/benchmark/benchy.go` — `summarizeBenchy` fills the peak.
- `internal/benchmark/benchy_summary_test.go` — tests.
- `internal/benchmark/stats.go` (`BuildComparison`) — the peak as a compared metric.
- `internal/benchmark/compare_columns_test.go` — test.
- `internal/api/bench_jobs.go` (`renderJobDetail`) — peak value per cell.
- `web/templates/partials/job_detail.html`, `benchmark_compare.html` — the column.
- `internal/api/bench_job_columns_test.go` — render test.
- `docs/guides/benchmarks.md` — the preset in `{ #speed-presets }`, and how to read the peak column.

## Steps

1. Preset, after `benchy-standard`:
   ```go
   {
       Name:         "benchy-concurrency",
       Label:        "benchy-concurrency — 2048 prompt / 128 gen at 1, 4 and 8 requests at once via llama-benchy (~3 min)",
       Description:  "Total generation speed when several requests run at the same time. Engines built for many users (Radiance) gain the most; a llama.cpp model with one slot answers them one after another.",
       Source:       PresetSourceBenchy,
       PromptTokens: []int{2048}, GenTokens: 128, Repetitions: 3, Concurrency: []int{1, 4, 8},
   }
   ```
   `BuildBenchyArgs` already emits every value of `Concurrency` (its loop over `c.Concurrency`); a test pins that for this preset.
2. `BenchmarkSummary` gains `PeakGenTokPerSec float64 \`json:"peak_gen_tok_per_sec,omitempty"\`` and `PeakConcurrency int \`json:"peak_concurrency,omitempty"\``. `summarizeBenchy` keeps today's concurrency-1 fields and, when the results hold more than one concurrency level, sets the peak from the row with the highest `TGThroughput.Mean` (total tokens per second over all requests), with that row's `Concurrency`. Runs with one level leave both 0, so nothing new shows for them.
3. Job table: a "Peak gen t/s" column, shown only when at least one run in the job has a peak; the cell reads "344 · c8" (rounded to whole tokens per second), "—" for runs without a peak. Tooltip (short, plain): "Total generated tokens per second at the best number of requests at once. c8 = 8 requests."
4. Compare: a "Peak gen t/s" column in the same "344 · c8" form, added in `BuildComparison` and `benchmark_compare.html`, shown only when a compared run has a peak.
5. Update the descriptions of `benchy-quick` and `benchy-standard` from "against the router" to "against the model's server", since they now also run on fork and Radiance models.
6. Docs: add the preset to the speed presets list and one paragraph on the peak column.

## Build gate

```bash
go build ./... && go vet ./... && go test ./... && make js-test && make docs
```

## Test plan

- `summarizeBenchy` with rows at c1/c4/c8: concurrency-1 averages unchanged; peak from the highest total `TGThroughput`; a single-level result has no peak.
- `BuildBenchyArgs` for the new preset contains all three levels.
- Render tests: a job with one concurrency run shows the column; a job without one does not.
- Old runs on disk (no peak fields) render unchanged.

## Commit

`feat(benchmark): benchy-concurrency preset and peak throughput column`

## Rollback

Revert the commit. Runs made with the preset keep their full llama-benchy rows; after a revert they show only their concurrency-1 summary. `GetPreset` falls back to `internal-standard` for an unknown name, so a job with unfinished `benchy-concurrency` cells would run them as `internal-standard` after a revert: finish or delete such jobs first.
