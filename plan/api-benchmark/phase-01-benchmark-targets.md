# Phase 01 — Benchmark targets in the benchmark package

**Depends on:** nothing · **Enables:** 02 (the job runner runs instance cells), 03 (request validation reads targets), 04 (display reads `Engine`)

## Goal

Teach `internal/benchmark` that a job's model can be an instance model, without any change to how router models run. This phase adds the target syntax, the record of which engine a run measured, cell expansion for instance models, and an instance mode in `Runner.Run` (no router load/unload, an API key on every request). Nothing calls the new paths yet, so the app behaves exactly as before; the package's unit tests cover the new code.

## Files touched

- `internal/benchmark/target.go` (new) — `Target`, `ParseTarget`, `ForkTargetID`, `RadianceTargetID`.
- `internal/benchmark/target_test.go` (new) — parse and format tests.
- `internal/benchmark/benchmark.go` — `EngineSnapshot` type; `BenchmarkRun.Engine`.
- `internal/benchmark/job_runner.go` — `ExpandCellsWithStarts` places instance cells.
- `internal/benchmark/runner.go` — `RunConfig.Instance`, `RunConfig.APIKey`; skip router steps; auth header.
- `internal/benchmark/benchy.go` — pass the API key to llama-benchy.
- `internal/benchmark/sweep_test.go`, `runner_stream_test.go`, `benchy_command_test.go` — tests for the new behaviour.

## Steps

1. `target.go`:
   ```go
   type TargetKind string
   const (
       TargetRouter   TargetKind = "router"
       TargetFork     TargetKind = "fork"
       TargetRadiance TargetKind = "radiance"
   )
   type Target struct {
       Kind     TargetKind
       Instance string // fork or Radiance instance ID; "" for router
       Model    string // Radiance model name; registry ID for router; "" for fork
   }
   func ParseTarget(modelID string) Target
   func ForkTargetID(instance string) string           // "fork:<instance>"
   func RadianceTargetID(instance, model string) string // "radiance:<instance>/<model>"
   func (t Target) IsInstance() bool
   ```
   `ParseTarget` returns `TargetRouter` with `Model = modelID` for any ID without a `fork:` or `radiance:` prefix, so every existing job keeps its meaning. A Radiance ID is split on the first `/` after the prefix (instance IDs cannot hold `/`; model names may). A prefixed ID with an empty instance or (Radiance) an empty model parses as `TargetRouter` with the whole string as `Model`; it then fails as an unknown registry model, which is the right error.
2. `EngineSnapshot` in `benchmark.go`, and `BenchmarkRun.Engine *EngineSnapshot \`json:"engine,omitempty"\``:
   ```go
   type EngineSnapshot struct {
       Kind     string `json:"kind"`               // "fork" | "radiance"
       Instance string `json:"instance"`           // instance ID
       Name     string `json:"name"`               // display name of the engine: the curated fork's name, or "Radiance"
       Model    string `json:"model,omitempty"`    // name the client sends
       ForkID   string `json:"fork_id,omitempty"`  // fork runs: curated fork ID
       Image    string `json:"image,omitempty"`    // Radiance runs: container image
       GPUs     []int  `json:"gpus,omitempty"`     // the instance's GPUs
   }
   ```
   Router runs leave it nil. Fork runs keep their fork build in the existing `Build`/`BuildID` fields (phase 02 fills them), so the build column works for forks unchanged. No schema version bump: the field is optional, and an older build that reads a job holding `fork:` IDs only fails those cells as unknown models on retry.
3. `ExpandCellsWithStarts`: split `modelIDs` into router IDs and instance IDs with `ParseTarget`. Router IDs expand exactly as today (build → model → start → sweep → preset). Instance IDs come after all router cells, in the order the user listed them, one cell per preset, `BuildID = ""`, no starts and no sweep values. When `buildIDs` is empty, router IDs give no cells (as today) but instance IDs still do. Keeping instance cells last means no router restart is ever needed after an instance cell, and each instance's cells sit together so it is started and stopped once.
4. `RunConfig` gains `Instance bool` and `APIKey string`. In `Runner.Run`, when `Instance` is true:
   - skip step 0 (`unloadAllModels`) and step 1 (`ensureModelLoaded`);
   - keep the warmup (it also loads a cold Radiance model) and its 5 attempts;
   - send stage `"loading"` with the text "Waiting for the instance to answer..." instead of the unload/load texts.
   `RouterURL` and `RouterName` keep their names; for an instance cell they carry the proxy URL and the instance model name.
5. Auth: `sendCompletionWithTimings` adds `Authorization: Bearer <APIKey>` when `APIKey != ""`. `BenchyConfig.APIKey` is set from `RunConfig.APIKey` when it is not empty, otherwise `"EMPTY"` as today; `FormatBenchyCommand` and `benchyStderr` already mask it — add a test that proves the real key never appears in the stored command or error.
6. `Runner.Run` stores `cfg.Run.Engine` unchanged (the caller fills it); no other result field changes.

## Build gate

```bash
go build ./... && go vet ./... && go test ./internal/benchmark/...
```

## Test plan

- `target_test.go`: router IDs, `fork:avalon`, `radiance:main/qwen4`, `radiance:main/org/model` (model keeps its `/`), malformed prefixes fall back to router.
- `ExpandCellsWithStarts`: a mixed list gives router cells first in today's order, then instance cells with `BuildID ""`; instance-only with no builds gives one cell per preset; existing expansion tests pass unchanged.
- Runner with an `httptest` server: `Instance: true` sends no `/models`, `/models/load` or `/models/unload` request; the chat request carries the bearer key; without a key no header is sent (existing tests).
- Benchy command test: the API key is masked in `FormatBenchyCommand`.

## Commit

`feat(benchmark): targets for fork and Radiance models in the benchmark package`

## Rollback

Revert the commit. Nothing outside `internal/benchmark` calls the new code, and no stored data uses the new field yet, so the revert is safe at any time.
