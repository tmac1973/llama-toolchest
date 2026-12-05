# Phase 07 — Field test on asmodean and compute2

**Depends on:** 01–06 (all merged to `main`) · **Enables:** closing the GitHub issue; a release note

## Goal

Prove on real hardware that mixed jobs run, that instances end in the state they started in, and that the numbers make sense next to the llama.cpp numbers. Write the results to `plan/api-benchmark/field-test.md` and fix any bug found in its own PR before the issue is closed.

## Files touched

- `plan/api-benchmark/field-test.md` (new) — machines, builds, jobs, results, findings.

## Steps

1. Build a test binary from `main` and install it on asmodean and compute2 the usual way (`docker cp` of the binary, previous binary kept as `/usr/bin/llama-toolchest.<version>`). asmodean builds use the ROCm 10 image.
2. asmodean (2× R9700):
   - Stop the Radiance instance that serves Qwen4-35B-A3B; leave the Avalon fork instance running.
   - Create one job from the form: the llama.cpp Qwen3.5-4B Q4 model (the helper model already on asmodean), the Avalon instance, and Radiance `Qwen4-35B-A3B`; presets `internal-standard`, `benchy-standard`, `benchy-concurrency`; one llama.cpp build; `temperature` = 0.7.
   - Check: all 9 cells complete; Radiance was started for its cells and is stopped after the job; Avalon is still running; the job table shows engine, instance and version for each run, and the peak column for the concurrency runs; Compare of the three `benchy-concurrency` runs shows Radiance's peak well above llama.cpp's.
   - Cancel a second job in the middle of a Radiance cell; Radiance must be stopped again.
   - Start Radiance by hand, then run a job with only the Radiance model and `benchy-quick`; Radiance must still be running after the job.
   - Submit a job with Avalon and a `ctx_size` sweep; the form disables the sweep, and a hand-made API request is refused with the phase 03 message.
3. compute2 (3× A4000):
   - One job with the llamAmpere fork instance and the same model on llama.cpp; presets `internal-standard` and `benchy-standard`.
   - Check: the fork's decode speed is clearly higher than llama.cpp's (the fork's known 3–6× gain on A4000); the fork's run shows its fork build.
   - With an idle llama.cpp model loaded on the fork's GPU and the fork stopped, run a fork cell: the idle model is unloaded and the fork starts. Repeat with that model busy (a long chat running): the cell fails with the GPU-busy message.
4. Both machines: open a job and a Compare saved before the test build; they look as before.
5. Record every finding. A bug gets a fix PR on its own branch; re-test it on the machine where it showed.

## Build gate

The field test is done when every check in steps 2–4 is recorded as passed in `field-test.md`, or as a finding with a merged fix that was re-tested.

## Test plan

Steps 2–4 are the test plan.

## Commit

`docs(plan): field test of fork and Radiance benchmarks`

## Rollback

Nothing to roll back in code. To restore a test machine, copy the kept binary back to `/usr/bin/llama-toolchest` and restart the service or container.
