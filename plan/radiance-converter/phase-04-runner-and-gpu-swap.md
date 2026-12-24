# Phase 04 — Serialized Runner, `rad-convert` Stage & Single-Swap Radiance GPU Coordination

**Depends on:** Phases 01, 02, 03 · **Enables:** Phases 05, 06, 07, 08, 09, 10

## Goal

Implement the serialized conversion job runner, live log streaming, cancellation, resumable job patching (`UpdateJobForResume`), restart cleanup/recovery, the CPU-only `rad-convert` container execution stage, and the **single batched GPU swap window** integrated with toolchest's whole-GPU reservation and Radiance instance manager. Planning, downloads, and CPU-only conversion never touch GPUs; when GPU stages (`RunCalibration` or `RunKLD`) are scheduled, conflicting unlocked Radiance instances (e.g., a running `tp=4` server) are paused **once**, all stages run back-to-back in that single window, and suspended instances are restored **once** afterward (and automatically on startup recovery if toolchest restarted mid-job).

## Files touched

- `internal/radconvert/runner.go` (new) — serialized queue worker (`Runner`), job lifecycle (`Enqueue`, `Cancel`, `UpdateJobForResume`, `Resume`, `RestoreJobGPUs`, `RestoreInstance`, `Delete`, `Status`, `SubscribeLogs`, `UnsubscribeLogs`, `RecentLogs`), `GPUCoordinator` interface, `CheckpointFetcher` interface (bridging inline HF checkpoint downloads), startup recovery (`RecoverOnStartup`), and `rad-convert` container execution + atomic promotion.
- `internal/radconvert/swap.go` (new) — `SwapWindow` state machine managing the single GPU acquisition/release window: acquires whole-GPU reservation, unloads idle `llama-server` models (including the helper model), pauses confirmed conflicting unlocked Radiance instance(s) once, persists `SuspendedRadianceIDs` to `Store` *before* launching GPU containers, and restores them once on exit (respecting `KeepGPUsOnFailure` when the user opts to hold GPUs for an immediate retry, and backing `Runner.RestoreJobGPUs(ctx, jobID)` and `Runner.RestoreInstance(ctx, instID)` for explicit or assistant-triggered restores).
- `internal/api/radconvert_gpu.go` (new) — concrete `GPUCoordinator` and `CheckpointFetcher` implementations on `*Server` wiring into:
  - `wholeGPUName` / `reserveWholeGPU` / `wholeGPUAllocation` in `internal/api/whole_gpu.go` so active GPU conversion/calibration jobs appear on `/api/gpu-map` and block `llama-server`, generation backends, fork instances, and Radiance instances from colliding on those GPUs.
  - Conflicting Radiance instance inspection (`ConflictingRadianceInstances(gpus)` returning running/starting instances, whether each is locked, and whether any requests are in flight).
  - Unloading idle `llama-server` models on target GPUs via `s.unloadIdleRouterLLMsOn(ctx, gpus, "Radiance Convert")` (in `internal/api/radiance_instances.go`) and stopping/restarting unlocked Radiance instances via `s.radianceMgr.Stop` / `s.radianceMgr.StartAsync` + `s.radianceMgr.WaitRunning`.
  - Inline HF checkpoint downloads via `s.startRadianceDownload` (`radianceTarget{Repo: repo}` whole-repo download) with progress forwarding and cancel propagation.
- `internal/api/server.go` — add `radConvert *radconvert.Store` and `radConvertRunner *radconvert.Runner` fields; initialize and call `RecoverOnStartup` during startup when Radiance is enabled (and cancel/clean up when Radiance is switched off); include active converter GPU reservations in `s.gpuReservations()` and `s.gpuMapAllocations()`.
- `internal/radconvert/runner_test.go` (new) — fake engine + fake `GPUCoordinator` tests for queueing, CPU-only `rad-convert` execution (stock recipe, custom recipe, `StripCalib`, `--reuse`), atomic promotion, cancellation, `UpdateJobForResume` + `Resume` from failed stage, and startup orphan cleanup.
- `internal/radconvert/swap_test.go` (new) — tests for zero-swap CPU-only runs, single-swap GPU window, locked-instance refusal, in-flight-request refusal, `KeepGPUsOnFailure` hold + explicit `RestoreJobGPUs` / `RestoreInstance`, and startup restore of `SuspendedRadianceIDs`.
- `internal/api/radconvert_gpu_test.go` (new) — integration tests verifying converter GPU holds show up on `/api/gpu-map`, refuse conflicting starts, unload idle router models via `unloadIdleRouterLLMsOn`, and cleanly pause/restore a fake Radiance instance.

## Steps

1. Define clean interfaces in `internal/radconvert/runner.go` so the runner has zero circular dependency on `internal/api`:
   - `GPUCoordinator`:
     - `CheckConflicts(gpus []int) (GPUConflictReport, error)` (lists conflicting Radiance instances with `Locked`/`InFlight`, busy router models, generation/fork holds)
     - `AcquireGPUs(ctx context.Context, jobID string, gpus []int, pauseRadianceIDs []string) (suspendedIDs []string, err error)`
     - `ReleaseGPUs(ctx context.Context, jobID string, restoreIDs []string) error`
     - `ActiveJobGPUs() (jobID string, gpus []int)`
     - `WaitRadianceReady(ctx context.Context, instanceID string) error`
   - `CheckpointFetcher`:
     - `EnsureCheckpoint(ctx context.Context, repo string, logf func(string)) (localDir string, err error)`
2. Implement `RecoverOnStartup(ctx)` in `internal/radconvert/runner.go`:
   - List containers with label `llama-toolchest.radconvert-job` via `eng.List`; stop and force-remove every orphan container.
   - Scan persisted jobs in `Store`: any job in `running` state has its active stage marked `failed` with `"Interrupted by llama-toolchest restart. Click Resume to retry from this stage."`, and its `SuspendedRadianceIDs` are restored via `GPUCoordinator.ReleaseGPUs`, then cleared once restore starts.
3. Implement `UpdateJobForResume(id string, patch JobPatch) error` and `Resume(id string) error`:
   - `UpdateJobForResume` applies non-nil fields from `JobPatch` (recipe text, `StripCalib`, `CalibLayersOverride`, image, target, `PlannedHostPoolMiB`, `KeepGPUsOnFailure`, `ServeHints`) only when the job is `failed` or `canceled`, validating any edited recipe with `ValidateRecipe`.
   - `Resume` resets the failed stage (and any downstream incomplete stages) back to `pending` and re-queues the job without re-running already-`completed` stages.
4. Implement `SwapWindow` in `internal/radconvert/swap.go` and the restore helpers on `Runner`:
   - `SwapWindow.Open(ctx, job)` acquires whole-GPU reservation via `GPUCoordinator.AcquireGPUs` (unloading idle router/helper models via `unloadIdleRouterLLMsOn` and pausing confirmed unlocked Radiance instances) and persists `SuspendedRadianceIDs` onto the job in `Store` *before* any GPU container starts.
   - `SwapWindow.Close(ctx, job, failed)` restores `SuspendedRadianceIDs` via `GPUCoordinator.ReleaseGPUs` and clears the list, skipping restore only when `failed && job.KeepGPUsOnFailure`.
   - `Runner.RestoreJobGPUs(ctx, jobID)` restores and clears all `SuspendedRadianceIDs` held by a failed job; `Runner.RestoreInstance(ctx, instID)` finds any failed job holding `instID` in `SuspendedRadianceIDs` and restores `instID` via `GPUCoordinator.ReleaseGPUs`, removing it from the held list.
5. Implement the serialized queue loop (`Runner`):
   - Single worker goroutine pulling `queued` jobs in FIFO order; `Enqueue` persists and wakes the worker.
   - Stage execution order:
     - Stage `download` (when `Source.Kind == "hf_repo"` and checkpoint is not already complete): runs *before* any GPU swap via `CheckpointFetcher.EnsureCheckpoint`.
     - `NeedsGPUWindow(job)` is `job.RunCalibration || job.RunKLD` (`rad-convert` itself runs CPU-only with no GPU devices attached).
     - When `NeedsGPUWindow(job)` is false: zero GPU swap; run `convert` (`rad-convert`) → `promote` directly while running Radiance servers stay untouched.
     - When `NeedsGPUWindow(job)` is true: open `SwapWindow` **once**, run the registered pre-convert GPU stage hook (no-op until calibration/KLD stages register) → `convert` → `promote` → post-promote GPU stage hook, and close `SwapWindow` in `defer`.
   - Stream container logs via `eng.Logs` into both the in-memory `broadcast.Broadcaster` and `<data>/radiance/convert/logs/<job-id>.log`.
6. Implement `runConvertStage` (CPU-only `rad-convert`):
   - Write the effective recipe (applying `StripCalibration` when `job.StripCalib` is true) to `<data>/radiance/convert/recipes/<job-id>.recipe`.
   - Build `containerapi.CreateSpec`: `Name: "llama-toolchest-radconv-" + job.ID`, `Image: job.Image`, `Entrypoint: []string{"rad-convert"}`, `Cmd` matching Phase 01's verified CLI contract (`--recipe`, source path, optional `--reuse`, `-o <staging>/<filename>`), `Env` including `CALIB=<calib-dir>` when calibrated, `NetworkMode: "none"`, no GPU devices, `Labels: {"llama-toolchest.radconvert-job": job.ID}`, `Mounts` from `ConvertMounts`, and `User` from Phase 03.
   - On exit code 0, run `promote` via `PromoteStagedOutput` to atomically move `<staging>/<filename>` into `<models>/rad/local--<slug>/<filename>` with its sibling `.recipe`, then delete `<models>/rad/.staging/<job-id>/`.
   - On cancel (`ctx.Done()`), stop and remove the container and delete `<models>/rad/.staging/<job-id>/`.
7. Wire `internal/api/radconvert_gpu.go` and `internal/api/server.go`:
   - Register the active converter job's GPUs in `s.gpuReservations()` and `s.gpuMapAllocations()` using `wholeGPUName("convert", "Radiance Convert")`.
   - Ensure `radianceSwitch` turning Radiance off cancels any active converter job and restores/cleans up cleanly.
8. Write unit and integration tests across `runner_test.go`, `swap_test.go`, and `radconvert_gpu_test.go`.

## Build gate

- `go vet ./...`
- `go test -race ./internal/radconvert/... ./internal/api/...`

## Test plan

- CPU-only `rad-convert` job (`RunCalibration=false, RunKLD=false`) runs end-to-end with a fake engine, promotes `.rad` atomically, cleans up staging, and triggers **zero** calls to `AcquireGPUs` or Radiance stop/start.
- GPU-window job pauses a conflicting unlocked `tp=4` Radiance instance **once**, persists `SuspendedRadianceIDs`, runs stages back-to-back, and restores the instance **once** on completion or cancellation.
- Locked Radiance instance or instance with active in-flight requests is refused with a clear conflict error before stopping anything.
- Failed job with `KeepGPUsOnFailure=true` leaves GPUs free for immediate `UpdateJobForResume` + `Resume`, and `RestoreJobGPUs` / `RestoreInstance` brings the suspended Radiance instance back cleanly.
- `RecoverOnStartup` removes orphaned `llama-toolchest-radconv-*` containers, marks interrupted stages failed/resumable, and restores `SuspendedRadianceIDs`.
- Active GPU conversion job appears on `/api/gpu-map` and blocks conflicting `llama-server` / Radiance / generation starts.

## Commit

`feat(radconvert): add serialized job runner, rad-convert stage, and single-swap GPU coordination`

## Rollback

Revert the commit. Remove any test job records in `<data>/config/radiance_convert.json`; existing Radiance instance management and GPU reservation behavior are unaffected once reverted.
