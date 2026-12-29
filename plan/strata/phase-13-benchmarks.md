# Phase 13 — Benchmarks

**Depends on:** 07 (start and routing), 08 (instances to choose from), 12 (toolchest on the test machines) · **Enables:** nothing that a later phase needs

## Goal

Quick Benchmark and benchmark jobs run Strata models, with the rules that fork, Radiance and Basalt models have. A comparison with llama.cpp on the same file is recorded.

## Files touched

- `internal/benchmark/target.go`, `target_test.go` — `TargetStrata`.
- `internal/benchmark/instance_cell.go`, `job_runner.go`, `stats.go`, `compare_labels.go`, `benchmark.go`, `benchy.go`.
- `internal/api/bench_instances.go`, `bench_instances_test.go`, `bench.go`, `bench_jobs.go`, `bench_use.go`, `bench_export.go`.
- `web/templates/partials/job_form.html`, `benchmark_form.html`, `web/static/benchmarks.js`, `web/jstest/benchmarks_page_test.js`, `web/jstest/quick_bench_test.js`.
- `docs/guides/benchmarks.md`, `plan/strata/field-test.md`.

## Steps

1. A target ID is `strata:<instance>/<model>`.
2. The result has the engine name `Strata`, the version of the image, the GPU, the build, the context, the KV cache format, and "draft model on" or "off".
3. A job starts a stopped instance, and stops it afterwards only when the job started it. The start waits up to 15 minutes, because the model loads then.
4. The limits for instance targets stay: no sweeps, no presets, no saved profiles, and sampling settings only.
5. Speeds come from the `timings` object of the answer, which Strata sends in llama.cpp's form. `cache_n` tells cached prompt tokens apart. When an answer has no `timings`, the speeds are measured from the stream, as for an external endpoint.
6. On asmodean, run one job with Qwen4-35B-A3B UD-Q4_K_XL on Strata and on llama.cpp, with the same file, context and prompts. The numbers must be near those of `hand-test.md`: 118 tokens per second for prose and 163 for code. A difference of more than 15% is looked into before the merge.
7. **A fair comparison.** llama.cpp moves a part of a model to the CPU when it does not fit with the free space that llama.cpp keeps. On the RTX 4090, this made it up to a quarter slower, and the comparison was wrong. So the guide says: compare Strata with a llama.cpp model only when all layers of that model are on the GPU and its number of CPU expert layers is 0. The result has both values.

## Build gate

- `go build ./... && go vet ./...`
- `go test ./internal/benchmark/`
- `make api-test`
- `make js-test`
- `make docs`

## Test plan

- `ParseTarget` for a Strata ID, one with a missing part, and a model name with a slash.
- A job over a router model and a Strata model against fakes: the warm-up request is not in the result, and the instance stops only when the job started it.
- An answer with `timings` and one without.
- Saved jobs from before load unchanged.

## Commit

`feat(benchmark): run benchmarks on Strata models (#1046)`

## Rollback

Revert the commit. Saved jobs with Strata targets then show as unknown models, and can be deleted.
