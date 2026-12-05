# Phase 02 — Run instance cells in benchmark jobs

**Depends on:** 01 (`Target`, `EngineSnapshot`, instance cell expansion, `RunConfig.Instance`/`APIKey`) · **Enables:** 03 (jobs with instance models can be accepted), 04 (runs with an engine to show), 07 (field test)

## Goal

A job that holds `fork:` and `radiance:` model IDs runs them. For each instance cell the job resolves the instance, starts it if it is stopped (unloading idle router models on its GPUs first), claims its GPUs from image and music jobs, and sends the preset's requests through the toolchest's own `/v1` proxy with the toolchest API key. An instance the job started is stopped when the job moves to another target or ends. Router cells run as before. The job form does not offer instance models yet (phase 05), so only a hand-made JSON request to `/api/benchmark-jobs` reaches this code; such a request still needs a build ID and is not yet checked for sweeps or server overrides (phase 03 adds those rules).

## Files touched

- `internal/benchmark/job_runner.go` — `JobEnv` methods; `runInstanceCell`; instance lifecycle in `JobQueue.run`; build guard skips instance cells.
- `internal/benchmark/benchmark.go` — `CardsOnGPUs` beside `CardsInUse`.
- `internal/benchmark/job_runner_test.go`, `helpers_test.go` — fake env methods and tests.
- `internal/api/jobs_env.go` — implement the new `JobEnv` methods.
- `internal/api/server.go` — `selfBaseURL()`.
- `internal/process/instances.go` — `BinaryPath(id)`: the running supervisor's binary, "" when stopped.
- `internal/api/fork_instances.go` — `ensureForkStarted` (start, unloading idle router models, and wait).
- `internal/api/radiance_instances.go` — rename `unloadIdleForRadiance` to `unloadIdleRouterLLMsOn(ctx, gpus []int, who string)` and use it for both engines; `ensureRadianceStarted`.
- `internal/api/jobs_env_test.go` — tests.

## Steps

1. `JobEnv` gains:
   ```go
   // ResolveInstance describes an instance target for a cell.
   ResolveInstance(t Target) (InstanceInfo, error)
   // StartInstance starts the instance when it is stopped and waits until it
   // answers. started is true only when this call started it.
   StartInstance(ctx context.Context, t Target) (started bool, err error)
   // StopInstance stops an instance this job started.
   StopInstance(ctx context.Context, t Target) error
   // ClaimInstanceGPUs holds gpus from image and music jobs for owner, as
   // ClaimGPUs does for a router model.
   ClaimInstanceGPUs(ctx context.Context, gpus []int, who, owner string, makeRoom bool) (release func(), err error)
   // ProxyURL is the toolchest's own /v1 proxy; ProxyAPIKey its key ("" when none).
   ProxyURL() string
   ProxyAPIKey() string
   // InstanceLog returns the instance's recent log lines.
   InstanceLog(t Target) []string
   ```
   and
   ```go
   type InstanceInfo struct {
       Engine      EngineSnapshot
       Build       BuildSnapshot // fork: the build the instance runs; empty for Radiance
       DisplayName string        // "<model> · <instance>"
       HFRepoID    string        // tokenizer for llama-benchy
       ServedName  string        // name sent in requests
   }
   ```
2. `runCell`: right after logging, `t := ParseTarget(cell.ModelID)`; if `t.IsInstance()`, return `q.runInstanceCell(ctx, job, cell, t, lc)` before the build guard. The build guard, `ResolveModel`, `ClaimGPUs` and `ApplyEphemeralConfig` therefore never see an instance cell, and `prevBuildID` is left unchanged.
3. Instance lifecycle in `JobQueue.run`: keep `active *activeInstance{target Target, started bool}`. Before an instance cell whose target differs from `active.target`, stop the previous one if `started` (`StopInstance` with `context.WithoutCancel`); a log line and a warning in the job's failure log when stopping fails, never a cell failure. Then call `StartInstance` and record `started`. A deferred cleanup at job end (beside `ClearEphemeralConfig`) stops `active` if `started`, so cancel and failure also restore the machine. An instance that was running before the job is never stopped.
4. `runInstanceCell`:
   - `info, err := q.env.ResolveInstance(t)`; a missing instance fails the cell ("fork instance avalon no longer exists").
   - `release, err := q.env.ClaimInstanceGPUs(ctx, info.Engine.GPUs, job.Name, JobGPUOwner(job), job.MakeRoom)`; `defer release()`.
   - Build the `BenchmarkRun` as router cells do, with `ModelName = info.DisplayName`, `Quant = ""`, `Config` = only the sampling values from `samplingForCell(nil, cellOv)` (no server settings), `Build`/`BuildID`/`BuildRef`/`BuildProfile` from `info.Build`, `Engine = &info.Engine`, `GPUs` from `CurrentMetrics()`.
   - `q.runner.Run` with `RouterURL: q.env.ProxyURL()`, `RouterName: info.ServedName`, `HFRepoID: info.HFRepoID`, `Instance: true`, `APIKey: q.env.ProxyAPIKey()`, `Sampling: samplingForCell(nil, cellOv)`, `Memory: nil`, `ServerLog: func() []string { return q.env.InstanceLog(t) }`.
   - On success set `final.Cards = CardsOnGPUs(q.env.CurrentMetrics(), info.Engine.GPUs)`.
5. `CardsOnGPUs(m monitor.Metrics, gpus []int) []CardMemory` — the same card records `CardsInUse` builds, for the given discrete GPU indices.
6. `jobEnv` in `internal/api/jobs_env.go`:
   - `ResolveInstance`, fork: `s.forks.Instance(id)` and `forks.Find(inst.ForkID)`; `Build` from `s.resolveForkBuild(f.ID, inst.BuildID)` passed through `builderResolver(s.builder)` — resolved at cell time, after `StartInstance`. When the instance runs, the build is the one whose `BinaryPath` equals the running supervisor's binary (new `process.Instances.BinaryPath(id)`, read from the supervisor's `SupervisorConfig`), so a run on an instance started before a newer build finished names the binary that answered; `resolveForkBuild` is the fallback when no build matches. `HFRepoID = f.ModelRepo`, `DisplayName = f.ModelName + " · " + inst.ID`, `ServedName = inst.ID`, `Engine.Name = f.Name`, `Engine.GPUs = inst.GPUs()`.
   - `ResolveInstance`, Radiance: `s.radiance.Instance(id)` and the `ModelEntry` named `t.Model` (missing → "Radiance instance main no longer serves qwen4"); an image model (from `radianceModels`, `Capabilities.Image`) fails the cell ("qwen-image is an image model; benchmarks measure chat models"). `HFRepoID`: the starter's `Repo` when `ModelEntry.Starter` names one, otherwise the first path segment of `File` with its first `--` replaced by `/`. `Engine.Name = "Radiance"`, `Engine.Image = inst.Image`, `Engine.GPUs = inst.GPUs`, `DisplayName = t.Model + " · " + inst.ID`, `ServedName = t.Model`.
   - `StartInstance`, fork → `ensureForkStarted`: if `forkMgr.IsRunning(id)` return `false`; if starting, `WaitRunning`; otherwise unload idle router LLMs on `inst.GPUs()` with `unloadIdleRouterLLMsOn`, call `startForkInstance(id)`, then `forkMgr.WaitRunning(ctx, id)`. A router model that is busy on those GPUs leaves the start refused by `gpuOccupants`; the cell fails with that message.
   - `StartInstance`, Radiance → `ensureRadianceStarted`: same shape with `radianceStatus`, `startRadianceInstance(ctx, id)` (which already unloads idle LLMs in `prepareRadianceStart`) and `radianceMgr.WaitRunning`. `WaitRunning` returns once the instance's `/v1/models` answers (the manager's `readyPath`), never on `/health`, which answers 503 while a model is cold. A cold or parked model is then loaded by the runner's warmup request, which already retries 5 times; no further readiness check is added.
   - `StopInstance`: `s.forkMgr.Stop(id)` or `s.radianceMgr.Stop(id)`.
   - `ClaimInstanceGPUs`: the second half of `ClaimGPUs` — no-op when generation is off; `genQueue.Hold(ctx, gpus, who)`, `makeRoomForConfig`'s GPU-based part when `makeRoom`, then `keepGPUs(owner, gpus)`. Extract the shared code into one helper used by both methods.
   - `ProxyURL`: `s.selfBaseURL()` — `ListenAddr` with an empty host or `0.0.0.0`/`::` replaced by `127.0.0.1`, prefixed `http://`. `ProxyAPIKey`: `s.apiKey()`.
   - `InstanceLog`: `s.forkMgr.RecentLogs(id)` or `s.radianceMgr.RecentLogs(id)`.
7. Requests go through `/v1`, so a fork cell gets the fork's sampling defaults for any value the job does not set, as a client would. Router cells keep going to llama-server directly; this difference is stated in the docs (phase 05).

## Build gate

```bash
go build ./... && go vet ./... && go test ./...
```

## Test plan

- Fake `JobEnv` (`helpers_test.go`) records calls. A job `[router-a, fork:f1, radiance:r1/m1]` × 2 presets: router cells run first and call `EnsureBuildActive`/`ResolveModel`; instance cells call none of them; `StartInstance` is called once per target; `StopInstance` is called for `f1` before `r1` starts and for `r1` at job end, only when `started` was true.
- An instance that was already running (`started=false`) is not stopped; a cancelled job still stops a started instance.
- Run records: `Engine` filled, `Build` filled for the fork and empty for Radiance, `Memory` nil, `Cards` from the instance GPUs.
- `jobEnv` with fake fork and Radiance stores: `ResolveInstance` repo derivation (starter repo, `Owner--repo/file`), image model refused, missing instance message; `selfBaseURL` for `:3000`, `0.0.0.0:3000`, `127.0.0.1:8080`.
- End-to-end in `internal/api` with the existing fake Radiance endpoint (as in `radiance_instances_test.go`): a job cell posts to the proxy with the toolchest key, the proxy forwards with the instance key, and the run completes with timings.

## Commit

`feat(benchmark): run fork and Radiance cells through the /v1 proxy`

## Rollback

Revert the commit. Only a hand-made API request can have stored a job with instance IDs; after a revert its instance cells fail on retry as unknown models, which is harmless. The `unloadIdleForRadiance` rename is reverted with it.
