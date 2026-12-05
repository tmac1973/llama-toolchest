# Phase 04 — Show the engine of every run

**Depends on:** 01 (`BenchmarkRun.Engine`), 02 (runs that carry it), 03 (jobs that hold instance IDs) · **Enables:** 05 (the form can offer instance models with results that read correctly), 06 (the peak column sits in the same tables)

## Goal

Every place that shows a run says which engine measured it: llama.cpp (router), the fork and its instance, or Radiance and its instance and image. A fork run's build shows in the build column as for router runs; a Radiance run shows its image there. Views that offer to use a result's settings do not offer it for instance runs.

## Files touched

- `internal/benchmark/benchmark.go` — `BenchmarkRun.EngineLabel()` and `VersionLabel()`.
- `internal/benchmark/compare_labels.go` — an `engine` dimension; `compareBuildLabel` uses `VersionLabel`.
- `internal/api/bench_jobs.go` (`renderJobDetail`) — model name, build label and engine for instance cells.
- `internal/api/bench.go` (`benchListRowFor`) — search text includes engine and instance.
- `internal/api/bench_use.go` (`benchUseOffer`) — no offer for instance runs.
- `internal/api/bench_export.go` — `engine`, `instance`, `image` CSV columns.
- `web/templates/partials/job_detail.html`, `benchmark_detail.html`, `benchmark_list.html`, `benchmark_compare.html` — engine label.
- Tests: `compare_labels_test.go`, `bench_job_columns_test.go`, `bench_list_render_test.go`, `bench_export_test.go`, `bench_use_test.go`.

## Steps

1. `EngineLabel()`: `"llama.cpp"` when `Engine == nil`, otherwise `Engine.Name + " · " + Engine.Instance` ("Avalon · avalon-1", "Radiance · main"). The name is stored on the run (`EngineSnapshot.Name`, filled in phase 02), so the benchmark package, the handlers and Compare all use the same method and need no lookup.
2. `VersionLabel()`: router and fork runs return the existing build label (`compareBuildLabel` logic: profile · git ref, else ID); Radiance runs return the image tag (the part after the last `:` of `Engine.Image`, or the whole image when it has no tag).
3. Job table (`renderJobDetail`): for a cell whose `ParseTarget(c.ModelID).IsInstance()`, the model name comes from the run's `ModelName` or, before the cell ran, from the instance (fork: `<fork model name> · <instance>`; Radiance: `<model> · <instance>`); `Quant` is left empty; `BuildLbl` is the run's `VersionLabel()` or `"—"` before the cell ran. Add an Engine column after Model, filled by `run.EngineLabel()` (before the cell ran: `"llama.cpp"` for router IDs, the instance's engine name · instance for instance IDs).
4. Run detail: an "Engine" row above the build block; for Radiance show the full image instead of the build block, for forks keep the build block.
5. List: `benchmark_list.html` shows the engine label as a badge beside the existing `benchy` badge when it is not llama.cpp; `benchListRowFor` adds engine and instance to the search text.
6. Compare: add an `engine` dimension (`run.EngineLabel()`) before `build` in `compare_labels.go`, so runs that differ only by engine get labels like "Avalon · avalon-1" vs "llama.cpp". Existing comparisons of router runs only produce no engine label (the dimension is constant and dropped as today's constant dimensions are).
7. `benchUseOffer` returns no offer with the reason "Settings of fork and Radiance runs are set on the instance." when `run.Engine != nil`.
8. CSV export: three new columns at the end so existing column positions do not move.

## Build gate

```bash
go build ./... && go vet ./... && go test ./... && make js-test
```

## Test plan

- Label tests: router run → "llama.cpp" and its build label; fork run → fork name · instance and the fork build; Radiance run → "Radiance · main" and "2.5.0" from `stilldeadcode/radiance:2.5.0`.
- Job table render test with one router, one fork and one Radiance cell, before and after their runs.
- Compare of a router run and a fork run of the same preset: labels differ by engine; Compare of two router runs is unchanged (golden output of the existing tests).
- `benchUseOffer` on a Radiance run → no offer.
- CSV export of an old run (no `engine`) has empty new columns.
- Manual: open an old job saved before this work; it renders exactly as before.

## Commit

`feat(benchmark): show the engine, instance and version of each run`

## Rollback

Revert the commit. Runs keep their `engine` field on disk; without this phase they render with the router layout and an empty build label for Radiance, which is readable and loses nothing.
