# Phase 01 — Engine label on Live Performance samples

**Depends on:** nothing · **Enables:** 02 (generation samples use the same label and column)

## Goal

Every Live Performance sample records which engine served it, and the table shows an Engine column. Today `TimingSample` is keyed only by `ModelID`, so a Radiance model and a router model with the same name share a row, and nobody can tell a fork row from a router row. After this phase the table groups by (engine, model) and labels each row: llama.cpp, the fork's name, Radiance, or the endpoint's name. The layout of the Server page does not change yet.

## Files touched

- `internal/benchmark/benchmark.go` — `TimingSample.Engine`, `TimingModelSummary.Engine`; `TimingSummary` groups by (Engine, ModelID); `ClearTimings(engine, modelID)`.
- `internal/benchmark/benchmark_test.go` (or the existing timing test file) — grouping and clearing tests.
- `internal/api/bench.go` — `captureTimings(engine, modelID, timings)`; `handleTimingsReset` reads an `engine` form field; `handleTimings` passes labels.
- `internal/api/proxy.go` — router calls pass `"router"`.
- `internal/api/fork_proxy.go` — `forkTimings` passes `forkKey(id)` (`"fork:<id>"`).
- `internal/api/endpoints.go` — `endpointTimings` takes the `upstream` and passes `u.Target()` (`"radiance:<id>"` / `"endpoint:<id>"`).
- `internal/api/engine_label.go` (new) — `engineLabel(target string) string`, shared with the live traffic viewer.
- `internal/api/traffic.go`, `web/static/traffic.js` — the viewer sends the label from `engineLabel` so Radiance and endpoint targets stop showing raw.
- `web/templates/partials/timings_summary.html` — Engine column (first column, a small pill); the per-row Reset form posts `engine` and `model`.
- `internal/api/live_perf_cache_test.go`, `web/jstest/traffic_test.js` — updated for the new key and labels.
- `docs/guides/server.md` (`#live-performance`, `#live-traffic`), `web/templates/help.html` (`#live-performance`, `#live-traffic`) — say the table and the viewer cover every text engine.

## Steps

1. `TimingSample` gains `Engine string \`json:"engine,omitempty"\``. An empty Engine reads as `"router"` everywhere (old samples kept in memory across a hot reload do not exist, but tests may build samples without it).
2. `TimingModelSummary` gains `Engine string`. `TimingSummary` builds its map with the key `engine + "\x00" + modelID`; sort order stays as today (most recent first), ties broken by engine then model.
3. `ClearTimings(modelID string)` becomes `ClearTimings(engine, modelID string) bool` and removes only samples with that engine and model. All callers change in this phase.
4. `captureTimings(engine, modelID string, timings map[string]any)` sets `Engine`. Call sites: `proxy.go:79` and `:108` pass `"router"`; `forkTimings` passes `forkKey(instanceID)`; `endpointTimings(resp, model)` becomes `endpointTimings(resp, u upstream, model)` and passes `u.Target()`; `serveUpstream` passes its `u`.
5. `engine_label.go`: `engineLabel(target string) string` returns `"llama.cpp"` for `"router"`; for `"fork:<id>"` the fork's display name from `forks.Find` on the instance's fork, or the id when the instance is gone; `"Radiance"` for `"radiance:<id>"`; the endpoint's name for `"endpoint:<id>"`, or the id when it is gone; `"Generation"` for `"gen:<id>"` (used from phase 02). The traffic viewer's SSE events gain a `label` field filled from it, and `targetLabel` in `traffic.js` uses `label` when present.
6. `handleTimings` maps each summary row to a view row with `EngineLabel` and `Engine`. `timings_summary.html` adds the Engine column and a hidden `engine` input in the Reset form. `handleTimingsReset` reads `engine` (empty means `"router"`) and calls `ClearTimings(engine, model)`.
7. Update Help (two sentences) and `docs/guides/server.md` for the Engine column and the viewer labels.

## Build gate

- `go build ./...`, `go vet ./...`
- `go test ./...`
- `make js-test`
- `make docs`

## Test plan

- Unit: two samples with the same ModelID and engines `router` and `radiance:r1` produce two summary rows; `ClearTimings("radiance:r1", m)` leaves the router row.
- `internal/api`: a fake fork instance response records `Engine == "fork:<id>"`; the fake Radiance endpoint in `radiance_instances_test.go` records `"radiance:<id>"`; a router response records `"router"`.
- Render test: `timings_summary` shows the labels and posts `engine` in the Reset form.
- `traffic_test.js`: a Radiance event with `label` shows "Radiance".
- Manual on asmodean: one chat to a router model and one to the Radiance model show two rows with different Engine pills; Reset on one leaves the other.

## Commit

`feat(live-perf): label each Live Performance row with its engine`

## Rollback

Revert the commit. Samples are in memory only, so nothing on disk changes; a restart after the revert starts with an empty table.
