# Phase 08 — Guided Conversion Wizard Modal, Advanced Mode & Radiance Instance Handoff

**Depends on:** Phases 01, 02, 03, 04, 05, 06, 07 · **Enables:** Phases 09, 10

## Goal

Build the wizard-first user experience on the **Convert** tab so users who don't know `rad-convert` flags, recipes, or Hessian math can go from a Hugging Face repo (or local checkpoint) to a running `.rad` model effortlessly — while giving power users an **Advanced / Edit raw recipe** switch, on-demand LLM assistance (recipe advisor, custom recipe drafting, model-card extraction, corpus assistant, failure triage with restore-wait polling), and one-click **Add to Radiance instance** handoff pre-filled with the new `.rad`, target `tp`, context, `host-pool-mib`, and `ServeHints`.

## Files touched

- `web/templates/partials/convert_wizard.html` (new) — 4-step `<dialog id="convert-wizard-dialog">` modal:
  - **Step 1 — Model & Image:** Radiance image selector (Docker Hub tags + custom local image via `/api/radiance/convert/images`), source type tabs (*Hugging Face repo* or *Local checkpoint*, populated from `GET /api/radiance/convert/sources`), optional **Reuse unchanged tensors from existing `.rad`** picker (populated from `.rad` entries in `GET /api/radiance/convert/sources`, mapping to `Job.ReuseRADPath` / `--reuse`), and an explicit **Inspect** button showing parameter count, dense vs. MoE, vision/draft badges, and architecture support check against the chosen image.
  - **Step 2 — Target Hardware & Goal:** One-click detected-GPU presets (e.g., `1× R9700 (tp=1, 32 GB)`, `2× R9700 (tp=2, 64 GB)`, `4× R9700 (tp=4, 128 GB)`), editable custom `tp` / VRAM per card / host RAM budget, target context (in K tokens), KV-cache dtype (`i8` default / `bf16`), **Allow MoE host-RAM offload** toggle, and priority (*Balanced quality*, *Max quality*, *Fast / no calibration*). Clicking **Next** (or **Recalculate**) calls `/api/radiance/convert/inspect` explicitly.
  - **Step 3 — Conversion Plan (Easy + Advanced):**
    - Deterministic feasibility verdict banner: green (**Fits in VRAM**), amber (**Fits with MoE host-RAM offload** + `host-pool-mib`), or red (**Not possible on this target** with exact shortfall and one-click **"Switch to tp=N"** button that updates Step 2 values and re-runs `/inspect`).
    - Candidate recipe cards (quant family, estimated `.rad` size, VRAM headroom, estimated max context, calibration recommendation).
    - Calibration & KLD panel (reuse saved calibration dir OR pick corpus: *Bundled starter*, *Upload/paste JSONL*, *Blend with LLM-generated domain prompts*; toggle **Verify quality with KLD**; pick local AMD GPU(s) to run GPU stages).
    - **Assistant panel** (model selector defaulting to `"default"` built-in helper or any running Radiance/`llama.cpp`/external chat model; five explicit on-demand buttons: **Ask Assistant to explain & recommend** → `POST /assistant/advise` with `mode: "explain"`, **Draft custom recipe** → `POST /assistant/advise` with `mode: "draft_recipe"`, **Read HF model card** → `POST /assistant/card`, **Generate domain corpus** → `POST /assistant/corpus` with `mode: "generate"`, and **Format pasted text as JSONL** → `POST /assistant/corpus` with `mode: "format"`).
    - **Advanced / Edit raw recipe** toggle revealing the raw `.recipe` editor (with explicit **Re-check fit** button calling `/inspect` with the custom recipe text), **Strip `calib=$CALIB` (RTN fallback)** toggle, `calib-layers` override input (showing the auto-computed chunk plan), and the `--reuse` base `.rad` selector (synced with Step 1's `ReuseRADPath`).
  - **Step 4 — Review & Run:** Plain-English stage breakdown (showing whether zero swaps or one GPU swap window will occur), disk space check (`<models>` and `<data>`), conflicting Radiance instance notice with checked-by-default **Pause for GPU stages & restore when done** checkbox (disabled with explanation if an instance is locked), **Keep GPUs free on failure for quick retry** checkbox (defaulting to **unchecked** so suspended Radiance instances restore automatically on failure), output name/slug, and **Start conversion** button.
- `web/templates/partials/convert_diagnose.html` (new) — `<dialog id="convert-diagnose-dialog">` for failed jobs: assistant model picker, live restore-wait banner when `/assistant/diagnose` returns `202 {"status":"restoring"}` (polling `GET /api/radiance/convert/assistant/readiness` every 2 s and retrying automatically once `ready`), plain-English root-cause explanation, and one-click recovery buttons that call `PATCH /api/radiance/convert/jobs/{id}` with the fix's `JobPatch` followed by `POST /api/radiance/convert/jobs/{id}/resume`.
- `web/templates/convert.html` & `web/templates/partials/convert_jobs.html` — add **New conversion** header button opening `convert-wizard-dialog`, **Diagnose with LLM** button on failed jobs, **Add to Radiance instance** link (`/server?add_radiance_convert=<jobID>#radiance`) on completed jobs, include the two modal partials, and load `/static/radiance-convert.js`.
- `web/static/radiance-convert.js` (new) — vanilla JS driving the 4-step wizard state machine, explicit `/api/radiance/convert/inspect` calls, live feasibility rendering, Advanced mode toggle, on-demand LLM assistant actions (including `202 restoring` polling), corpus upload/blend, failure diagnosis modal, and SSE log attachment.
- `web/templates/server.html` & `internal/api/radiance_ui.go` — handle `/server?add_radiance_convert=<jobID>#radiance` by loading `job` from `s.radConvert` on the server and opening the Radiance instance dialog pre-populated with a model row (`file: job.OutputRelPath`, `tp: job.Target.TP`, `max_model_len: job.Target.TargetContextTokens`, `extra_yaml` populated with `kv-cache-dtype`, `host-pool-mib: job.PlannedHostPoolMiB` when `> 0`, and `job.ServeHints`), while still running `radiance --check` on save.
- `web/jstest/radiance_convert_test.js` (new) — Node browser-JS tests (run by `make js-test`) covering wizard step navigation, GPU preset selection, infeasible target banner + one-click minimum-target switch, Advanced mode raw-recipe toggle, conflicting Radiance pause confirmation, `Keep GPUs free on failure` defaulting to unchecked, and failure-triage `202 restoring` polling + `PATCH` + `resume` flow.
- `internal/api/js_radiance_test.go` — register `radiance_convert_test.js` in the Go-driven `make js-test` harness.
- `internal/api/radiance_ui_test.go` — Go handler/render test verifying `/server?add_radiance_convert=<jobID>#radiance` pre-fills the Radiance instance dialog with `OutputRelPath`, `Target.TP`, `Target.TargetContextTokens`, `PlannedHostPoolMiB`, and `ServeHints`.

## Steps

1. Build `web/templates/partials/convert_wizard.html` and `web/static/radiance-convert.js`:
   - Enforce step validation cleanly (Step 1 requires an explicit inspected source; Step 2 requires valid `tp`/VRAM; Step 3 requires a feasible recipe or explicit Advanced override; Step 4 blocks submit if disk preflight fails or a locked Radiance instance blocks the chosen GPUs).
   - Render plain-English tooltips/help text for *TP*, *Quantization*, *Calibration (Hessians)*, *KLD verification*, and *MoE host-RAM offload*.
   - Wire all five on-demand LLM assistant buttons (`mode: "explain"`, `mode: "draft_recipe"`, `/card`, `/corpus` `mode: "generate"`, and `/corpus` `mode: "format"`) with shared `202 restoring` → poll `/assistant/readiness` every 2 s → retry handling and strict error banners.
   - Ensure switching between Wizard mode and **Advanced / Edit raw recipe** preserves all fields and exposes an explicit **Re-check fit** button for edited recipes.
   - Set **Pause for GPU stages & restore when done** checked by default (when unlocked conflicting instances exist) and **Keep GPUs free on failure for quick retry** unchecked by default.
2. Build `web/templates/partials/convert_diagnose.html`:
   - Call `POST /api/radiance/convert/assistant/diagnose`, display live `"Restoring Radiance instance '<id>'..."` status while polling `/assistant/readiness` on `202`, render `FailureDiagnosis`, and wire each `SuggestedFix` button to `PATCH /api/radiance/convert/jobs/{id}` + `POST /api/radiance/convert/jobs/{id}/resume`.
3. Update `web/templates/convert.html` and `web/templates/partials/convert_jobs.html` to include `convert_wizard.html` and `convert_diagnose.html`, add the **New conversion** header button, **Diagnose with LLM** button on failed jobs, and **Add to Radiance instance** link (`/server?add_radiance_convert=<jobID>#radiance`) on completed jobs, and load `/static/radiance-convert.js`.
4. Wire one-click **Add to Radiance instance** handoff via `/server?add_radiance_convert=<jobID>#radiance` in `internal/api/radiance_ui.go` and `web/templates/server.html`, populating the model row's `file`, `tp`, `max_model_len` (Radiance config key `max-model-len`), and `extra_yaml` (`kv-cache-dtype`, `host-pool-mib` from `job.PlannedHostPoolMiB` when `> 0`, and `job.ServeHints`).
5. Add browser-JS tests in `web/jstest/radiance_convert_test.js` (registered in `internal/api/js_radiance_test.go`) and Go prefill tests in `internal/api/radiance_ui_test.go`.

## Build gate

- `go vet ./...`
- `go test -race ./internal/api/... ./internal/radconvert/...`
- `make js-test`

## Test plan

- `make js-test` verifies:
  - Opening **New conversion** starts on Step 1; clicking **Inspect** advances to Step 2 with detected GPU presets (`1×`, `2×`, `4× R9700`).
  - Choosing an infeasible target displays the red "Not possible" banner and clicking **"Switch to tp=2"** updates the target and re-inspects to show fitting recipes.
  - Toggling **Advanced / Edit raw recipe** reveals the raw recipe editor and `calib-layers` override without losing wizard state.
  - Step 4 displays conflicting unlocked Radiance instances with pause/restore checked by default, keeps `Keep GPUs free on failure` unchecked by default, and disables Start when a locked instance conflicts.
  - Failure Diagnose modal handles `202 restoring` → `/assistant/readiness` polling → `200`, then sends `PATCH /jobs/{id}` + `POST /jobs/{id}/resume` on fix click.
- `internal/api/radiance_ui_test.go` verifies `/server?add_radiance_convert=<id>#radiance` pre-fills the Radiance instance dialog with the converted `.rad`, target `tp`, context, `host-pool-mib`, and `ServeHints`.

## Commit

`feat(ui): add Guided Conversion Wizard, Advanced mode, LLM UI, and instance handoff`

## Rollback

Revert the commit. The Convert page and API from Phase 07 remain intact and Server's Radiance dialog returns to normal without `add_radiance_convert` prefill.
