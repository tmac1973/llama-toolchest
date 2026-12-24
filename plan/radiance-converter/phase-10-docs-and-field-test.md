# Phase 10 — Documentation, Help, OpenAPI & End-to-End Field Test

**Depends on:** Phases 01, 02, 03, 04, 05, 06, 07, 08, 09 · **Enables:** release readiness

## Goal

Bring documentation, the in-app Help page, and the OpenAPI specification up to parity with the new **Convert** tab (satisfying `CLAUDE.md`'s same-PR docs rule and Zensical's strict link/anchor validation), run the complete automated quality gate, and execute a structured end-to-end field test on a real multi-GPU AMD host running Radiance (such as a 4× R9700 box with a `tp=4` server) to verify every user-visible guarantee under real workloads.

## Files touched

- `docs/guides/radiance-convert.md` (new) — full user guide with explicit heading anchors (`{ #... }`):
  - Overview & turning it on (gated by Settings → Radiance)
  - Guided Conversion Wizard walkthrough (Steps 1–4) & Advanced mode
  - Target TP, VRAM, host RAM & MoE offload feasibility planner (including how "Not possible" verdicts work)
  - Calibration (`calib-corpus`, bundled starter vs. custom JSONL, reusable Hessians, `calib-layers` auto-chunking) and KLD verification (`kld-record` / `kld-ref`)
  - Single-swap GPU lifecycle Mermaid `sequenceDiagram` showing zero swaps during planning/downloads/CPU-only conversion and one batched swap window for GPU stages with automatic Radiance server restore
  - LLM assistant guide (selecting any served model vs. default helper, all 4 actions, `202 restoring` readiness behavior)
  - Handoff to Radiance instances, checkpoint cleanup, and Hugging Face publishing (Private default, write-scope HF token, auto-generated README)
  - Troubleshooting (disk space, locked instances, OOM calibration, read-only HF token, permissions)
- `docs/guides/radiance.md` — add a short `## Convert models to .rad { #convert }` section linking to `radiance-convert.md`.
- `zensical.toml` — add `{ "Radiance Converter" = "guides/radiance-convert.md" }` right after `{ "Radiance" = "guides/radiance.md" }`.
- `web/templates/help.html` — add a concise **Radiance Converter** section (3–4 sentences + `docsURL "guides/radiance-convert"` link, keeping Help short per `CLAUDE.md`).
- `docs/api.md` & `web/apidocs/openapi.yaml` — document all `/api/radiance/convert/*` endpoints, request/response schemas, `202 restoring` readiness flow, and `409` error conditions.
- `plan/radiance-converter/field-test.md` (new) — concrete field-test record capturing live-host verification results on a multi-GPU AMD host.

## Steps

1. Write `docs/guides/radiance-convert.md` with explicit `{ #anchor }` IDs on every heading linked by the app, plus a Mermaid `sequenceDiagram` illustrating the single-swap Radiance coordination lifecycle.
2. Add the nav entry in `zensical.toml`, cross-link from `docs/guides/radiance.md`, and add the short Help section + `docsURL` link in `web/templates/help.html`.
3. Document all converter endpoints in `docs/api.md` and `web/apidocs/openapi.yaml`.
4. Run all automated quality checks:
   - `make build`
   - `go vet ./...`
   - `go test -race ./...`
   - `make js-test`
   - `make docs` (strict link & anchor validation)
5. Execute the live field-test checklist on a multi-GPU AMD host running a `tp=4` Radiance instance (recording timings, disk usage, and any fixes in `plan/radiance-converter/field-test.md`):
   - **Test 1 — Visibility:** Verify **Convert** tab disappears when Radiance is off and reappears immediately after **Download Models** when on (desktop + phone viewport).
   - **Test 2 — Pre-download TP/VRAM fit check:** In the Wizard, enter a large HF repo not on disk with `tp=1` (32 GB) → verify `config.json` is fetched without downloading weights, "Not possible" verdict explains why and suggests the minimum `tp`, and switching to `tp=2`/`tp=4` shows fitting recipes.
   - **Test 3 — LLM Advisor on hot `tp=4` Radiance server:** Click **Ask Assistant** and **Read HF model card** targeting the running `tp=4` Radiance model → verify fast response with **zero** container stop/swap.
   - **Test 4 — CPU-only RTN conversion:** Run an uncalibrated conversion without KLD → verify the `tp=4` Radiance server never stops, logs stream live, and `.rad` promotes atomically into `<models>/rad/local--<slug>/`.
   - **Test 5 — Calibrated + KLD conversion (single swap window):** Run a calibrated + KLD job on GPUs held by the unlocked `tp=4` Radiance server with the Step 4 pause/restore checkbox confirmed → verify download runs while `tp=4` stays up, then `tp=4` pauses **once**, combined `calib-dir`+`kld-record` → `rad-convert` → `promote` → `kld-ref` run back-to-back, KLD metrics display, and `tp=4` restores **once** automatically.
   - **Test 6 — Reuse saved calibration:** Convert a second recipe using the saved Hessian directory → verify calibration is skipped.
   - **Test 7 — Failure triage & restore-wait:** Trigger a controlled failure (e.g. invalid recipe or `calib-layers` test) and click **Diagnose with LLM** using the `tp=4` Radiance model → verify `202 restoring` readiness status, plain-English diagnosis, and successful `PATCH` + `Resume`.
   - **Test 8 — Handoff & HF Publish:** Click **Add to Radiance instance** → verify pre-filled dialog passes `radiance --check`; click **Publish to Hugging Face** → verify Private repo creation, LFS `.rad` upload progress, `.recipe`, `.kld.json`, and `README.md` visible on Hugging Face (and readable back by toolchest's card parser).

## Build gate

- `make build`
- `go vet ./...`
- `go test -race ./...`
- `make js-test`
- `make docs`

## Test plan

- `TestDocsLinksExist` and `make docs` pass with zero broken links or anchors.
- Full test suite passes with `-race` enabled and zero skipped or weakened tests.
- All 8 live field-test scenarios pass on a multi-GPU AMD host and are recorded in `plan/radiance-converter/field-test.md`.

## Commit

`docs(radiance): document the Radiance Model Converter tab and record field test`

## Rollback

Revert the commit. Documentation and OpenAPI changes are cleanly separable from the runtime implementation.
