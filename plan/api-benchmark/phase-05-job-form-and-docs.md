# Phase 05 — Pick fork and Radiance models in the job form; docs

**Depends on:** 03 (the API accepts and checks instance IDs), 04 (their results show the engine) · **Enables:** 07 (field test through the UI)

## Goal

The New job form lists fork instances and Radiance chat models beside the registry models. Picking one turns off the form parts that need router models, and the form explains why. The docs and the Help page describe what fork and Radiance cells measure and what they cannot do. This is the phase where users first see the feature.

## Files touched

- `internal/api/bench_jobs.go` (`handleJobForm`) — instance groups in the form data.
- `web/templates/partials/job_form.html` — two model groups; a note for instance models.
- `web/templates/benchmarks.html` — `updateMatrixCount()`, `submitNewJob()` and the disable logic.
- `internal/api/job_form_render_test.go` — form render tests.
- `web/` JS tests (run by `make js-test`) — the disable logic.
- `docs/guides/benchmarks.md` — new section `## Fork and Radiance models { #fork-and-radiance-models }`.
- `docs/guides/forks.md` — replace the line "Autotune, Autoconfigure and benchmarks do not cover fork instances."
- `docs/guides/radiance.md` — one paragraph that links to the new section.
- `web/templates/help.html` — one sentence in the Benchmarks section, with a `docsURL` link.

## Steps

1. `handleJobForm`: besides `models` and `builds`, pass `forkTargets` (when `s.forksEnabled()`: every fork instance, value `benchmark.ForkTargetID(inst.ID)`, label `<fork model name> · <instance>`, state from `forkMgr.Status`) and `radianceTargets` (when `s.radianceEnabled()`: every model entry of every instance, value `benchmark.RadianceTargetID(inst.ID, e.Name)`, label `<model> · <instance>`, state from `radianceStatus`; image models left out when the probe knows them). The state shows as "running" or "stopped — the job starts it and stops it again" next to the label.
2. `job_form.html`: the model list gets three groups — "llama.cpp models" (as today), "Fork instances", "Radiance models" — each a set of `name="model"` checkboxes with `data-engine="router|fork|radiance"`. Empty groups are not shown.
3. Form behaviour in `benchmarks.html` when any checked model has `data-engine` other than `router`:
   - capability presets (`data-source="capability"`), saved-profile checkboxes (`name="start"`), the KL reference select and every parameter row that is not a sampling parameter are disabled, with one note under the model list: "Fork and Radiance models run with the settings of their instance. Saved profiles, server settings, sweeps and capability tests apply to llama.cpp models only, so they are off while one is picked. Builds apply to the llama.cpp models in the job only.";
   - a sampling parameter row with several values (a sweep) is reduced to its first value with the same note — sweeps are refused for these jobs;
   - the build list stays enabled but becomes optional when no router model is checked; `updateMatrixCount()` counts `routerModels × builds × presets × sweeps + instanceModels × presets` and enables Submit when that count is above 0;
   - unchecking the last instance model enables everything again.
   The server still checks every rule (phase 03); the form only saves the user a refused submit.
4. Docs `benchmarks.md`, section `{ #fork-and-radiance-models }`:
   - what you can pick and that a job may mix them with llama.cpp models;
   - requests go through the toolchest's `/v1` API, as clients' requests do, so a fork gets its own sampling defaults for any value the job does not set; llama.cpp cells talk to llama-server directly;
   - a stopped instance is started for its cells and stopped again; idle llama.cpp models on its GPUs are unloaded first;
   - what is not available: builds, server settings, sweeps, saved profiles, capability tests, the memory breakdown (only GPU totals are recorded), "Use these settings";
   - how the engine and version show in results.
   Use plain words for a non-developer reader. Add a small Mermaid diagram of the request path (job → /v1 proxy → router / fork / Radiance), as other docs pages do.
5. `forks.md`: "Autotune and Autoconfigure do not cover fork instances. Benchmarks do: see [Fork and Radiance models](benchmarks.md#fork-and-radiance-models)." `radiance.md`: one paragraph with the same link.
6. `help.html` Benchmarks section: add "Jobs can also measure fork instances and Radiance models, with speed tests only." and a "More in the docs" link to `guides/benchmarks#fork-and-radiance-models`. Keep the existing `id="benchmarks"` anchor.

## Build gate

```bash
go build ./... && go vet ./... && go test ./... && make js-test && make docs
```

## Test plan

- Render test: with forks and Radiance on, the form shows both groups with the right values; with both off, neither group shows; a Radiance image model is not listed.
- JS test: checking a fork model disables capability presets, profiles, KL select and server parameter rows; Submit is enabled with a fork model, a preset and no build; unchecking restores the form.
- Manual in the browser: create a mixed job from the form; it is accepted and its cells show in the job table with the engine column.
- `make docs` builds with no broken links; the new heading id resolves from Help.

## Commit

`feat(benchmark): pick fork and Radiance models in the job form`

## Rollback

Revert the commit. The API keeps accepting instance IDs (phase 03), so only the form option and the docs go away; existing jobs and runs are unaffected.
