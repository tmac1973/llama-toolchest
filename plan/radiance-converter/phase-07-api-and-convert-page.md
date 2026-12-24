# Phase 07 — Convert HTTP API, Conditional Sidebar Tab & Job Monitor UI

**Depends on:** Phases 01, 02, 03, 04, 05, 06 · **Enables:** Phases 08, 09, 10

## Goal

Expose the complete converter backend over HTTP/SSE endpoints (gated on `s.radianceOn()`), add the conditional **Convert** sidebar navigation tab in `web/templates/layout.html` immediately after **Download Models** (hidden whenever Radiance is off or unsupported), and build the main `/convert` page showing active and queued jobs, live streaming logs, GPU swap status, saved calibrations, custom corpora, and completed job history with size/KLD summaries, job control actions, and source-checkpoint cleanup.

## Files touched

- `internal/api/radconvert.go` (new) — all HTTP and HTMX/JSON handlers under `/convert` and `/api/radiance/convert/*`:
  - `GET /convert` — renders `web/templates/convert.html` when `s.radianceOn()`, and returns `404 Not Found` when `!s.radianceOn()`.
  - `GET /api/radiance/convert/images` — lists Radiance tags (reusing `s.radianceTags`) + local images.
  - `GET /api/radiance/convert/sources` — lists existing local checkpoint folders (`IsDir == true`) and existing `.rad` files (`IsDir == false`, for `--reuse`) under `<models>/rad/` via `radiance.ListModelFiles`, including file/folder sizes.
  - `POST /api/radiance/convert/probe` — probes/caches `ImageInfo` (stock recipes, architectures, CLI capabilities) for a chosen image.
  - `POST /api/radiance/convert/inspect` — inspects a local checkpoint or HF repo (pre-download `config.json` + README), runs Phase 02's `TargetPresets` + `Plan` for the requested `TargetSpec` (and optional custom recipe text), and returns `ModelSpec`, `FitPlan`, `TargetPresets`, disk space estimates, and GPU conflict preview.
  - `GET /api/radiance/convert/jobs`, `POST /api/radiance/convert/jobs` (enqueue after disk preflight + conflict validation), `GET /api/radiance/convert/jobs/{id}`, `PATCH /api/radiance/convert/jobs/{id}` (applies `JobPatch` via Phase 04's `UpdateJobForResume` on a failed/canceled job), `POST /api/radiance/convert/jobs/{id}/cancel`, `POST /api/radiance/convert/jobs/{id}/resume`, `POST /api/radiance/convert/jobs/{id}/restore-gpus` (calls Phase 04's `RestoreJobGPUs`), `DELETE /api/radiance/convert/jobs/{id}`.
  - `GET /api/radiance/convert/jobs/{id}/logs` — SSE live log stream (reusing toolchest's SSE log streaming convention).
  - `DELETE /api/radiance/convert/jobs/{id}/source-checkpoint` — safe optional cleanup of the source checkpoint folder after conversion (refusing with `409` if any running/starting Radiance instance or active converter job uses that checkpoint).
  - `GET /api/radiance/convert/calibrations`, `DELETE /api/radiance/convert/calibrations/{id}`.
  - `GET /api/radiance/convert/corpora`, `POST /api/radiance/convert/corpora` (upload/paste/blend custom JSONL), `DELETE /api/radiance/convert/corpora/{id}`.
  - `GET /api/radiance/convert/assistant/models` — lists available assistant models.
  - `GET /api/radiance/convert/assistant/readiness?model=<ref>` — triggers restore if targeting a suspended Radiance instance and returns JSON `{"status": "ready|restoring|busy|missing_helper", "instance": "<id>", "reason": "..."}`.
  - `POST /api/radiance/convert/assistant/advise` (accepts `"mode": "explain" | "draft_recipe"`), `POST /api/radiance/convert/assistant/card`, `POST /api/radiance/convert/assistant/diagnose`, `POST /api/radiance/convert/assistant/corpus` (accepts `"mode": "generate"` with `domain_description`/`count` → `GenerateCorpus`, or `"mode": "format"` with `raw_text` → `FormatCorpusText`) — returns `200 OK` JSON on completion, or `202 Accepted` with `{"status": "restoring", "instance": "<id>"}` when `multiModelBackend` returns `ErrModelRestoring` so the client polls `/assistant/readiness` every 2 s and retries once ready.
- `internal/api/server.go` — mount `/convert` and `/api/radiance/convert/*` routes, pass `RadianceOn: s.radianceOn()` into every page's template data so the sidebar item toggles consistently across all pages.
- `web/templates/layout.html` — add conditional `{{if .RadianceOn}}<li><a href="/convert"{{if eq .Nav "convert"}} aria-current="page"{{end}}><span class="nav-label">Convert</span><span class="nav-hint">Build Radiance .rad models</span></a></li>{{end}}` immediately after **Download Models** in `ul.section-nav` (works in both desktop sidebar and phone shell launcher).
- `web/templates/convert.html` (new) — Convert page template: engine-socket readiness notice (reusing Server → Radiance guidance when socket is missing), active/queued job card with stage stepper + GPU swap banner + Cancel/Resume/Restore-GPUs controls + resizable live SSE log panel, completed job table (output `.rad`, size, KLD metrics, source-checkpoint cleanup, Delete), and collapsible **Saved calibrations & corpora** section with disk sizes and delete controls.
- `web/templates/partials/convert_jobs.html` (new) — HTMX partial for active/queued/completed jobs table.
- `web/templates/partials/convert_calibrations.html` (new) — HTMX partial for saved calibration directories and corpora.
- `internal/api/radconvert_test.go` (new) — handler tests verifying `404` on `GET /convert` and `409` on `/api/radiance/convert/*` when Radiance is off, sidebar visibility on/off across all pages, inspect/plan endpoint, job enqueue/patch/cancel/resume/delete, SSE log streaming, `202 restoring` + `/assistant/readiness` protocol, source-checkpoint cleanup refusal when in use, and calibrations/corpora CRUD.

## Steps

1. Update `internal/api/server.go` to pass `RadianceOn: s.radianceOn()` into every rendered page's template data struct and mount the `/convert` page route and `/api/radiance/convert/*` route group.
2. Add the conditional **Convert** nav item in `web/templates/layout.html` immediately after **Download Models**.
3. Implement `internal/api/radconvert.go`:
   - `GET /convert` returns `404 Not Found` when `!s.radianceOn()`; all `/api/radiance/convert/*` endpoints run `requireRadianceConvert(w)` returning `409 Conflict` with a plain-English message when `!s.radianceOn()` (or when `s.engine == nil` for container-dependent operations).
   - Wire `/api/radiance/convert/inspect` to call Phase 01's `ProbeImage` + Phase 02's `FetchRawFile` / `ReadLocalConfigJSON` + `Plan` + `TargetPresets` + Phase 03's `CheckDiskSpace` + Phase 04's `CheckConflicts`.
   - Wire `PATCH /api/radiance/convert/jobs/{id}` to decode `radconvert.JobPatch` and call `s.radConvertRunner.UpdateJobForResume`.
   - Wire all assistant endpoints with the explicit `202 Accepted` (`{"status": "restoring", "instance": "<id>"}`) + `GET /api/radiance/convert/assistant/readiness?model=<ref>` protocol when targeting a suspended Radiance instance.
   - Support dual HTMX HTML partials and JSON responses on list endpoints (`jobs`, `calibrations`, `corpora`) matching toolchest's existing convention.
4. Create `web/templates/convert.html` and its HTMX partials (`convert_jobs.html`, `convert_calibrations.html`), reusing Pico CSS variables, `.log-panel`, and `log-resize.js` so it works cleanly in Dark, Light, Graphite, and phone-shell layouts.
5. Write full API and template-rendering tests in `internal/api/radconvert_test.go`.

## Build gate

- `go vet ./...`
- `go test -race ./internal/api/... ./internal/radconvert/...`
- `make js-test`

## Test plan

- Rendering `/server`, `/models`, `/models/browse`, `/builds`, `/benchmarks`, `/settings`, `/help` with Radiance OFF omits the **Convert** sidebar link; turning Radiance ON renders it immediately after **Download Models** on every page.
- When Radiance is OFF, `GET /convert` returns `404` and all `/api/radiance/convert/*` routes return `409`.
- `POST /api/radiance/convert/inspect` returns deterministic fit results, hardware presets, and GPU conflict info for both local checkpoints and mocked HF repos.
- `POST /api/radiance/convert/jobs` enqueues a job, `GET .../logs` streams lines over SSE, `PATCH .../jobs/{id}` patches a failed job, `POST .../resume` re-queues it, and `POST .../cancel` stops it cleanly.
- `POST /api/radiance/convert/assistant/diagnose` returns `202 {"status":"restoring"}` when targeting a suspended Radiance instance, and `200` once `/assistant/readiness` reports `ready`.
- `DELETE /api/radiance/convert/jobs/{id}/source-checkpoint` deletes an unused source checkpoint folder and returns `409` when a running Radiance instance uses it.

## Commit

`feat(api,ui): add conditional Convert tab, HTTP/SSE endpoints, and job monitor`

## Rollback

Revert the commit. Removing the routes and sidebar link hides the feature completely without affecting any existing tabs or Radiance instances.
