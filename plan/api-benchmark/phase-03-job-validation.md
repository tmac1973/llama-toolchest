# Phase 03 — Accept and check jobs with instance models

**Depends on:** 01 (`ParseTarget`), 02 (instance cells run) · **Enables:** 04 (display of stored instance jobs), 05 (the form submits instance models), 07 (field test)

## Goal

`POST /api/benchmark-jobs` and `PUT /api/benchmark-jobs/{id}` accept `fork:` and `radiance:` IDs in `model_ids` and refuse every combination this work does not support, with a message that names the fix. A job of only instance models needs no build. After this phase the feature works end to end through the JSON API.

## Files touched

- `internal/api/bench_jobs.go` — `validateJobRequest`, `validateBatchMatrix`, `validateGPUAssignment`, `validateKLJob`, `decodeJobRequest`; new `validateInstanceTargets`.
- `internal/api/bench_jobs_handlers_test.go` — tests.

## Steps

1. New `(s *Server) validateInstanceTargets(req jobCreateRequest) error`, called in `decodeJobRequest` right after `resolveSweeps` (so `req.Sweeps` and `req.Overrides` are final). It splits `req.ModelIDs` with `benchmark.ParseTarget`. With no instance IDs it returns nil. Otherwise, in this order:
   - each fork ID names an existing instance in `s.forks` while `s.forksEnabled()`; each Radiance ID names an existing instance in `s.radiance` that has a model entry of that name while `s.radianceEnabled()`; error "fork instance %q does not exist" / "Radiance instance %q does not serve %q";
   - a Radiance model that `radianceModels` reports as an image model is refused: "%s is an image model; benchmarks measure chat models". When the instance is stopped the probe cannot tell, so the job is accepted and the cell fails with the same message at run time (phase 02);
   - `len(req.Sweeps) > 0` → "Sweeps need llama.cpp router models only. Remove the fork and Radiance models, or the sweep.";
   - any capability preset (`GetPreset(p).EffectiveSource() == PresetSourceCapability`) → "Capability benchmarks need llama.cpp router models only. Remove the fork and Radiance models, or the capability preset.";
   - `req.Overrides` with any field that restarts the router (every field except `Temperature`, `TopP`, `TopK`, `MinP`, `RepeatPenalty`) → "Fork and Radiance models take sampling settings only. Remove %s, or the fork and Radiance models." naming the first such parameter by its form label;
   - `len(req.Starts) > 0` → "Saved profiles need llama.cpp router models only."
   - `req.KLReference != ""` is already covered by the capability rule.
   Add `benchmark.ConfigOverrides.ServerSettingNames() []string` in `internal/benchmark/job.go` that lists the set non-sampling fields, so the rule does not repeat the field list.
2. `validateJobRequest`: the "builds required" check becomes "at least one model, one preset, and — when any model ID is a router ID — one build". The cell-count cap counts instance cells as `len(instanceIDs) × len(Presets)` and router cells as today.
3. `validateBatchMatrix`, `validateGPUAssignment`, `validateKLJob`: skip instance IDs explicitly (`ParseTarget(id).IsInstance()`) instead of relying on `registry.GetConfig` failing.
4. `handleUpdateJob` uses `decodeJobRequest`, so edits get the same rules; no extra code.

## Build gate

```bash
go build ./... && go vet ./... && go test ./...
```

## Test plan

Handler tests with a test server that has one fork instance and one Radiance instance (chat model `m1`, image model `img`):
- `[fork:f1]` + `internal-quick`, no builds → 201, cells = 1.
- `[router-a, fork:f1, radiance:r1/m1]` + 2 presets + 1 build → 201, 6 cells, router cells first.
- `[router-a]` with no builds → 400 as today.
- Instance ID + sweep, + capability preset, + `ctx_size` override, + starts → 400 with the messages above.
- Instance ID + `temperature` override → 201.
- Unknown instance, unknown Radiance model, Radiance image model → 400.
- Forks turned off in Settings with a `fork:` ID → 400 "fork instance … does not exist".

## Commit

`feat(benchmark): accept fork and Radiance models in benchmark jobs`

## Rollback

Revert the commit. Jobs created while it was live keep their instance IDs and still run (phase 02 stays); new API requests fall back to today's checks.
