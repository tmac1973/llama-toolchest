# Phase 12 — Benchmarks

**Depends on:** 07 (start and routing), 08 (instances to choose from), 11 (toolchest on baphomet) · **Enables:** the comparison with llama.cpp inside toolchest

## Goal

Quick Benchmark and benchmark jobs run Basalt models, with the same rules as Radiance models. A first comparison with llama.cpp on the same model is recorded.

## Files touched

- `internal/benchmark/target.go`, `internal/benchmark/target_test.go` — `TargetBasalt`, `BasaltTargetID`, `ParseTarget`, `IsInstance`, `ID`.
- `internal/benchmark/instance_cell.go`, `job_runner.go`, `stats.go`, `compare_labels.go` — cases that name Radiance.
- `internal/benchmark/runner_stream_test.go` — a stream of keep-alive comments is not a stall.
- `internal/api/bench_instances.go`, `bench.go`, `bench_jobs.go` — resolve, start, stop, log, validate, labels and form targets.
- `internal/api/bench_instances_test.go`.
- `web/templates/partials/job_form.html`, `web/templates/partials/benchmark_form.html`, `web/static/benchmarks.js`, `web/jstest/benchmarks_page_test.js`, `web/jstest/quick_bench_test.js`.
- `docs/guides/benchmarks.md`, `plan/basalt/field-test.md`.

## Steps

1. A target ID is `basalt:<instance>/<model>`, parsed as Radiance's is.
2. `basaltBenchInfo` gives the engine name `Basalt`, the image as its version, the GPU, the file's repository, the context, and the KV cache format.
3. `StartInstance` starts a stopped instance and stops it afterwards, only if the job started it. The runner already sends a warm-up request before it measures, in jobs and in Quick Benchmark, and retries it (`runner.go`, step 2). That request loads the model, also after a swap from another model of the instance, so the load does not count. The present time limits stay: 10 minutes for a request (`benchRequestTimeout`) and 3 minutes without data (`benchStallTimeout`). Basalt sends a keep-alive comment every 10 s in a stream while a model loads, and `readStreamTimings` already counts every line as progress. So a load of more than 3 minutes does not end the run. A test keeps it that way.
4. The limits for instance targets stay: no sweeps, no capability presets, no saved profiles, and sampling settings only. Their messages say "fork, Radiance and Basalt models".
5. Speeds come from the `timings` object, which Basalt sends in llama.cpp's form, also at the end of a stream (tested on 0.11.0). `cache_n` tells cached prompt tokens apart.
6. On baphomet, run one job with the Basalt pack Qwen4-35B-A3B NVFP4 and the nearest GGUF of the same model that fits, at the same context and prompts. Record both, with the quantization of each, since they are not the same file.

## Build gate

- `go build ./... && go vet ./...`
- `go test ./internal/benchmark/` and `go test ./internal/api/` in parallel parts
- `make js-test`
- `make docs`

## Test plan

- `ParseTarget` for a Basalt ID, one with a missing part, and a model name with a slash.
- A job over a router model and a Basalt model against fakes: the warm-up request is not in the result, also for a second model of the same instance, and the instance stops only when the job started it.
- Old saved jobs load unchanged.
- A stream that sends only comment lines for longer than a shortened `benchStallTimeout`, and then answers, is not ended.
- Quick Benchmark on baphomet gives chat speeds near the hand-measured 398 to 453 tok/s for a comparable prompt.

## Commit

`feat(benchmark): run benchmarks on Basalt models (#1010)`

## Rollback

Revert the commit. Saved jobs with Basalt targets then show as unknown models, and can be deleted.
