# Phase 05 — Calibration (`calib-corpus`) & KLD Verification (`kld-record` / `kld-ref`) Stages

**Depends on:** Phases 01, 02, 03, 04 · **Enables:** Phases 06, 07, 08, 09, 10

## Goal

Implement the GPU-bound calibration and KL-divergence verification stages inside Phase 04's single GPU swap window. When both calibration and KLD reference recording are enabled, combine them into a single `radiance` pass (`kld-record` + `calib-dir`) to avoid loading the source checkpoint twice; support automatic and manual `calib-layers: LO:HI` chunking when host RAM is tight; persist calibration Hessian directories as reusable artifacts across multiple conversion recipes; and score the promoted `.rad` output with `kld-ref` / `kld-out` inside the same swap window to record mean, median, p99/p99.9/p99.99 KL divergence and top-1 agreement.

## Files touched

- `internal/radconvert/calib.go` (new) — generates throwaway Radiance YAML configs for `calib-corpus` / `calib-dir` / `calib-layers` and combined `kld-record` + `calib-dir` passes; runs sequential `LO:HI` chunk containers inside the active `SwapWindow`; updates `CalibrationRecord.LayersCompleted` after each chunk so a resumed job skips already-completed layer chunks; computes saved directory size.
- `internal/radconvert/kld.go` (new) — generates throwaway Radiance YAML configs for standalone `kld-record` (when reusing existing calibration or running uncalibrated KLD) and post-promote `kld-ref` + `kld-out`; parses the `kld-out` JSON report (matching Phase 01's captured `internal/radconvert/testdata/kld-out-sample.json` fixture) into Phase 03's `KLDReport`.
- `internal/radconvert/runner.go` — wire the pre-convert (`calibrate` / `kld_record`) and post-promote (`kld_ref`) hooks into the single `SwapWindow` pipeline, plus add `DeleteCalibration(id)` and `DeleteCorpus(id)` (refusing deletion while any queued or running job references them).
- `internal/radconvert/calib_test.go` (new) — tests for generated calibration/KLD YAML configs, combined `kld-record` + `calib-dir` single-pass optimization, multi-chunk `calib-layers` execution and resume-after-chunk-failure, and saved `CalibrationRecord` reuse across two jobs.
- `internal/radconvert/kld_test.go` (new) — tests for `kld-ref` config generation, `kld-out` JSON parsing against `testdata/kld-out-sample.json` (plus malformed report handling), sibling `<name>.kld.json` persistence, and verifying `kld_ref` executes inside the same `SwapWindow` before `ReleaseGPUs`.

## Steps

1. Write `internal/radconvert/calib.go`:
   - Build the temporary Radiance config YAML for calibration/reference runs (`cards: [0..N-1]`, `memory.gpu-headroom-mib: 160`, `models.calib-target` with `model`, `tp: len(gpus)`, `calib-corpus`, `calib-dir`, optional `calib-layers: "LO:HI"`, and when `RunKLD` is enabled, `kld-record`, `kld-corpus`, and `kld-top: 64` so reference log-prob storage stays compact while preserving exact top-64 + tail-mass KL divergence and top-1 agreement).
   - Run the container with `radiance.Placement.GPUAccess`, `ROCR_VISIBLE_DEVICES` via `radiance.ROCrDevices`, `MemlockUnlimited: true`, `seccompOpt`, `NetworkMode: "none"`, `CalibKLDMounts`, and label `llama-toolchest.radconvert-job`.
   - Call `PlanCalibLayerChunks` from Phase 02 to determine layer chunks. Persist completed `LayerRange` entries onto `CalibrationRecord` in `Store` after each chunk finishes so resuming a job interrupted mid-calibration resumes at the next unfinished chunk.
   - Mark the `CalibrationRecord` complete with its computed `SizeBytes` so future conversion jobs can pick it without re-running calibration.
2. Write `internal/radconvert/kld.go`:
   - Build the temporary Radiance config YAML for `kld-ref` scoring against the newly promoted `.rad` (`model: <models>/rad/<job.OutputRelPath>`, `tp: len(gpus)`, `kld-ref: <ref-dir>`, `kld-out: <data>/radiance/convert/kld/<job-id>/kld.json`).
   - Run the container inside the active `SwapWindow` with GPU access and `NetworkMode: "none"`.
   - Parse `kld.json` into Phase 03's `KLDReport` (using the exact schema captured in `internal/radconvert/testdata/kld-out-sample.json`), atomically copy the JSON report to `<models>/rad/local--<slug>/<stem>.kld.json`, set `ReportRelPath`, and persist `job.KLD` in `Store`.
3. Lock the exact GPU-window stage sequence in `internal/radconvert/runner.go`:
   `AcquireGPUs (SwapWindow open) → [combined calib+kld_record OR calib OR kld_record] → convert (rad-convert) → promote (.rad + .recipe into <models>/rad/local--<slug>/) → [kld_ref on promoted .rad + sibling .kld.json] → ReleaseGPUs (restore suspended Radiance once)`.
   Because `promote` completes before `kld_ref`, a failed `kld_ref` preserves the valid `.rad` on disk and allows resuming strictly from `kld_ref` without re-running conversion.
4. Add `DeleteCalibration(id)` and `DeleteCorpus(id)` to `Runner`, refusing deletion if any queued or running job references the ID, and deleting the backing files under `<data>/radiance/convert/{calib,kld,corpora}/`.
5. Write unit tests in `calib_test.go` and `kld_test.go`.

## Build gate

- `go vet ./...`
- `go test -race ./internal/radconvert/...`

## Test plan

- Full calibrated + KLD job executes in **one** `SwapWindow`: `AcquireGPUs` called once → combined `calib-dir` + `kld-record` container → `rad-convert` container with `CALIB=...` → `promote` → `kld-ref` container scoring promoted `.rad` → `ReleaseGPUs` called once.
- Second conversion job reusing the saved `CalibrationRecord` skips calibration entirely and passes the saved Hessian directory directly to `rad-convert`.
- Multi-chunk calibration (`0:16`, `16:32`) that fails on chunk 2 resumes at chunk 2 (`16:32`) without re-running chunk 1.
- Failed `kld_ref` keeps the promoted `.rad` intact and `Resume` re-runs only `kld_ref`.
- `DeleteCalibration` removes `<data>/radiance/convert/calib/<id>` and frees space, and returns an error if a queued/running job references it.
- `kld-out` JSON parser accurately populates `KLDReport` from `testdata/kld-out-sample.json` and fails cleanly on empty/corrupt JSON.

## Commit

`feat(radconvert): add calibration, layer chunking, and KLD verification stages`

## Rollback

Revert the commit. Existing CPU-only `rad-convert` jobs from Phase 04 continue to work untouched; any partial `<data>/radiance/convert/{calib,kld}` folders can be removed safely.
