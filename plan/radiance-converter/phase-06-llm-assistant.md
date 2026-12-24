# Phase 06 — Multi-Backend LLM Assistant

**Depends on:** Phases 01, 02, 03, 04, 05 · **Enables:** Phases 07, 08, 09, 10

## Goal

Build the on-demand LLM assistant for the converter, capable of calling **any chat model toolchest serves** (`llama-server` models, a running Radiance instance, or a configured external endpoint) and defaulting to toolchest's built-in 4B helper model (`internal/api/helper_model.go`). Wire clean Radiance restore-readiness checks so calling a Radiance model after a GPU job (such as Failure Triage) triggers restoration and reports readiness cleanly instead of deadlocking or timing out, and implement all four schema-validated assistant workflows grounded in Phase 02's deterministic fit math.

## Files touched

- `internal/llmcall/client.go` — add `BaseURL string` and `AuthHeader string` fields on `Target` (falling back to `Backend.RouterURL()` and no auth header when empty). Keep standard OpenAI-compatible `response_format: {type: "json_schema", ...}` and leave existing `internal/autoconfig` callers unchanged.
- `internal/llmcall/client_test.go` — tests verifying `Target.BaseURL` + `Target.AuthHeader` routing alongside existing router-URL tests.
- `internal/radconvert/assist.go` (new) — all four schema-constrained assistant functions using `*llmcall.Client`:
  1. `AdviseRecipe(ctx, llm, modelRef, mode string, spec ModelSpec, plan FitPlan, img ImageInfo, goal string) (RecipeAdvice, error)` — where `mode` is `"explain"` (plain-English fit explanation & stock recipe recommendation) or `"draft_recipe"` (also outputs nullable `custom_recipe_text` containing a complete proposed `.recipe` body, which `AdviseRecipe` re-validates via Phase 01's `ValidateRecipe` and re-scores via Phase 02's `Plan` before returning `VerifiedFit`).
  2. `ExtractModelCard(ctx, llm, modelRef, cardText string, spec ModelSpec) (ServeHints, error)` — extracts grounded quotes and structured hints from the source HF README into Phase 03's canonical `ServeHints` struct (draft head repo/method, vision/audio tower notes, chat template override, recommended sampler/context defaults, known Radiance quirks).
  3. `DiagnoseFailure(ctx, llm, modelRef, job Job, logTail string, spec *ModelSpec) (FailureDiagnosis, error)` — analyzes the failed stage log tail + recipe + `config.json` to return a plain-English root cause and concrete structured `SuggestedFixes` (`split_calib_layers`, `strip_calib_rtn`, `switch_image`, `reduce_context_or_tp`, `edit_recipe`), each carrying a concrete `JobPatch` ready for Phase 04's `UpdateJobForResume`.
  4. `GenerateCorpus(ctx, llm, modelRef, domainDescription string, count int) ([]string, error)` and `FormatCorpusText(ctx, llm, modelRef, rawText string) ([]string, error)` — generates or formats domain-specific prompts as valid `{"prompt": ...}` JSONL lines validated through Phase 03's `ValidateCorpusJSONL`.
- `internal/api/radconvert_llm.go` (new) — `AssistantModelOption` lister (`ListAssistantModels()`), `AssistantReadiness(ctx, modelRef)` (non-blocking readiness check / restore trigger returning `ready | restoring | busy | missing_helper` with optional `InstanceID` and `Reason`), and `multiModelBackend` implementing `llmcall.Backend` using one canonical colon-delimited model reference grammar:
  - `""` or `"default"` → resolves to the installed built-in 4B helper model via `helperBackend`.
  - `"llama:<modelID>"` → resolves to a registered `llama-server` chat model via `helperBackend`.
  - `"radiance:<instID>:<modelName>"` → resolves to a Radiance instance's model via `s.radianceMgr.BaseURL(inst, p)` with `Authorization: Bearer <inst.APIKey>`.
  - `"endpoint:<epID>:<modelName>"` → resolves to a configured external endpoint URL and optional Bearer key.
- `internal/radconvert/assist_test.go` (new) — unit tests with a fake OpenAI-compatible server for all 4 assistant actions, including verifying that an LLM-proposed `custom_recipe_text` failing `ValidateRecipe` or exceeding target VRAM is flagged/rejected by the deterministic re-check.
- `internal/api/radconvert_llm_test.go` (new) — tests for `ListAssistantModels`, `AssistantReadiness` (triggering restore on a suspended Radiance instance and returning `restoring` until `/v1/models` answers), routing across all 4 model-reference formats, and refusal when an active GPU conversion holds the target GPUs.

## Steps

1. Extend `internal/llmcall/client.go`:
   - Add `BaseURL string` and `AuthHeader string` to `llmcall.Target`.
   - In `complete`, use `target.BaseURL` when non-empty (else `c.Backend.RouterURL()`), and set the `Authorization` header when `target.AuthHeader != ""`.
   - Verify existing `internal/llmcall` and `internal/autoconfig` tests pass unchanged.
2. Implement `internal/api/radconvert_llm.go`:
   - Enforce the single canonical colon-delimited model reference format (`""` / `"default"`, `"llama:<modelID>"`, `"radiance:<instID>:<modelName>"`, `"endpoint:<epID>:<modelName>"`).
   - Implement `ListAssistantModels()` returning available choices with display labels, engine badges (`Radiance`, `llama.cpp`, `Endpoint`, `Helper`), and readiness (`resident`, `restoring`, `loads on use`).
   - Implement `AssistantReadiness(ctx, modelRef)`:
     - If an active GPU converter stage holds the target model's GPUs, return `status: "busy"` with a plain-English reason (never evicting an active conversion).
     - For `"radiance:<instID>:<modelName>"`: if `<instID>` was suspended by a converter job and is currently stopped, call `s.radConvertRunner.RestoreInstance(ctx, instID)` to start bringing it back and return `status: "restoring", instance: instID`; if it is `starting`, return `status: "restoring", instance: instID`; once `running`, return `status: "ready"`.
     - For `"default"`, `"llama:<modelID>"`, and `"endpoint:<epID>:<modelName>"`: return `status: "ready"` (or `"missing_helper"` if `"default"` has no installed helper model, matching Autoconfigure's download prompt).
   - Implement `multiModelBackend.Prepare(ctx, modelRef)`:
     - Check `AssistantReadiness`; return a typed `ErrModelRestoring{InstanceID}` if `"restoring"`, `llmcall.ErrBusy` if `"busy"`, or prepare and return `llmcall.Target{RouterName, BaseURL, AuthHeader, Thinking}`.
3. Implement `internal/radconvert/assist.go` with strict JSON Schemas (`additionalProperties: false`, flat fields, explicit nullability) for all four assistant functions:
   - `AdviseRecipe`: passes `ModelSpec`, Phase 02's `FitPlan` (exact GiB/headroom/verdict per recipe), `mode` (`"explain"` or `"draft_recipe"`), and user goal. Never lets the LLM override an infeasible verdict; when `custom_recipe_text` is non-null, parses it, validates via `ValidateRecipe`, re-runs `Plan(spec, img, target, []StockRecipe{custom})`, and attaches the deterministic `VerifiedFit`.
   - `ExtractModelCard`: truncates README safely to context budget, enforces grounded quotes in `ServeHints.Quotes` (matching `internal/autoconfig/advice.go`), and returns Phase 03's canonical `ServeHints`.
   - `DiagnoseFailure`: passes failed stage name, exit code, last 120 lines of log, active recipe, and `ModelSpec`; returns plain-English summary, root cause, and structured `SuggestedFixes` where each fix carries an actionable `JobPatch`.
   - `GenerateCorpus` & `FormatCorpusText`: constrains output to `{"prompts": [...]}` JSON array, encodes each entry as `{"prompt": ...}` JSONL, and validates with Phase 03's `ValidateCorpusJSONL`.
4. Write unit and integration tests in `client_test.go`, `assist_test.go`, and `radconvert_llm_test.go`.

## Build gate

- `go vet ./...`
- `go test -race ./internal/llmcall/... ./internal/autoconfig/... ./internal/radconvert/... ./internal/api/...`

## Test plan

- `multiModelBackend` successfully routes structured JSON calls to `"default"` (built-in helper), `"llama:<id>"`, `"radiance:<inst>:<model>"` (with Bearer key), and `"endpoint:<id>:<model>"`.
- `AssistantReadiness` / `Prepare` targeting a Radiance instance suspended by a failed conversion triggers restore, returns `ErrModelRestoring` / `restoring` while starting, and returns `ready` once `/v1/models` answers — with zero deadlocks.
- `AdviseRecipe` with `mode: "draft_recipe"` re-checks `custom_recipe_text` with `ValidateRecipe` + Phase 02's `Plan` and flags invalid syntax or VRAM overflow.
- `DiagnoseFailure` parses an OOM calibration log into a `SuggestedFix` containing a concrete `JobPatch{CalibLayersOverride: ...}`.
- `GenerateCorpus` produces valid JSONL that passes `ValidateCorpusJSONL`.

## Commit

`feat(radconvert): add multi-backend LLM assistant with Radiance restore readiness`

## Rollback

Revert the commit. The additive `BaseURL`/`AuthHeader` fields on `llmcall.Target` default to empty strings so reverting leaves `internal/autoconfig` unaffected.
