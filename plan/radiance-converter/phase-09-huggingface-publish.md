# Phase 09 — Hugging Face Publishing (LFS Upload & Auto-Generated README)

**Depends on:** Phases 02, 03, 04, 05, 06, 07, 08 · **Enables:** Phase 10

## Goal

Enable users to publish a completed conversion straight from the **Convert** tab to a new or existing Hugging Face repository — uploading the `.rad` file (via Git LFS HTTP batch upload with streaming progress and cancel support), the `.recipe` file, the optional `.kld.json` report, and an auto-generated `README.md` model card (tagged `radiance` + `tp<N>`, with ready-to-paste Radiance serve YAML and KLD summary, optionally polished by the LLM assistant) using only Go's `net/http` and the existing Hugging Face token in Settings, defaulting new repositories to **Private**.

## Files touched

- `internal/huggingface/upload.go` (new) — pure-Go Hugging Face Hub publishing client on `*huggingface.Client` (zero external `git-lfs` or `huggingface-cli` dependency):
  - `WhoAmI(ctx) (AccountInfo, error)` calling `GET /api/whoami-v2` to retrieve the authenticated username/orgs and validate write permission before starting a multi-gigabyte upload.
  - `EnsureRepo(ctx, repoID string, private bool) (RepoInfo, error)` calling `POST /api/repos/create` (`type: "model"`, `private: true` default), treating already-existing repos cleanly.
  - `UploadFiles(ctx, repoID, branch, commitMsg string, files []UploadFile, progress func(UploadProgress)) (CommitResult, error)`:
    - Computes SHA-256 for LFS files (`.rad`), calls `POST /api/models/<repo>/preupload/<branch>` to classify LFS vs. regular files,
    - For LFS files: negotiates upload URLs via `POST /<repo>.git/info/lfs/objects/batch` (supporting both single-part and HF multipart S3 uploads for large `.rad` files > 5 GiB, streaming via `io.SectionReader` with bounded RAM, per-part progress callbacks, and `ctx` cancellation), then verifies via the LFS verify endpoint,
    - Commits all files (regular text files inline base64 + LFS pointers) in a single atomic `POST /api/models/<repo>/commit/<branch>` NDJSON commit request.
- `internal/huggingface/upload_test.go` (new) — `httptest.Server` tests covering `WhoAmI` (valid write token, read-only token error, missing token error), `EnsureRepo` (create private, already exists), single-part & multipart LFS upload, progress callbacks, cancellation, and atomic commit NDJSON payload verification.
- `internal/radconvert/readme.go` (new) — deterministic `GenerateModelCard(job Job, repoID string) string` generating a clean Hugging Face `README.md` with:
  - YAML frontmatter (`base_model`, `tags: [radiance, tp<N>]`, `library_name: radiance`),
  - Conversion metadata (source model, Radiance image tag, recipe name & embedded `.recipe` block, calibration corpus summary if calibrated),
  - KLD verification table (when `job.KLD != nil`),
  - Ready-to-use `models:` Radiance serve YAML block (including `tp: job.Target.TP`, `max-model-len: job.Target.TargetContextTokens`, `kv-cache-dtype: job.Target.KVCacheDType`, `host-pool-mib: job.PlannedHostPoolMiB` when `> 0`, and `job.ServeHints` — formatted so `internal/radiance/cardsettings.go`'s parser reads it cleanly),
  - Optional `PolishModelCard(ctx, llm, modelRef, draftMarkdown string) (string, error)` via Phase 06's multi-backend assistant (preserving YAML frontmatter, Radiance config YAML, and KLD numbers verbatim, with a post-check verifying numeric/YAML blocks were not altered or stripped).
- `internal/radconvert/readme_test.go` (new) — tests verifying generated `README.md` parses cleanly through `internal/radiance/cardsettings.go`, never leaks tokens or local host paths, and `PolishModelCard` preserves required blocks.
- `internal/api/radconvert_publish.go` (new) — HTTP handlers:
  - `GET /api/radiance/convert/publish/whoami` — checks Settings HF token write scope and returns user/namespace defaults.
  - `POST /api/radiance/convert/jobs/{id}/readme` — returns deterministic `README.md` preview (with optional `polish=true` + `assistant_model`, using Phase 07's `202 restoring` protocol if targeting a suspended Radiance model).
  - `POST /api/radiance/convert/jobs/{id}/publish` — starts background upload (tracking live progress + cancel handle), persists Phase 03's `PublishRecord` (repo ID, URL, commit SHA, visibility, files, timestamp) onto the job in `Store`.
  - `GET /api/radiance/convert/jobs/{id}/publish/status` & `POST /api/radiance/convert/jobs/{id}/publish/cancel`.
- `web/templates/partials/convert_publish.html` (new) — `<dialog id="convert-publish-dialog">`: repo name input (pre-filled `<username>/<slug>-rad`), **Private** (checked by default) / **Public** toggle, file checklist (`.rad`, `.recipe`, `.kld.json`, `README.md`), live-editable `README.md` textarea with **Polish with LLM** button, upload progress bar + cancel button, and clickable Hugging Face repo link on success.
- `web/templates/convert.html`, `web/templates/partials/convert_jobs.html`, `web/static/radiance-convert.js`, `internal/api/server.go` — mount publish routes and wire the **Publish to Hugging Face** button on completed job rows.
- `web/jstest/radiance_convert_test.js` — add browser-JS tests for the Publish dialog (Private default, README preview/polish, progress polling, cancel).
- `internal/api/radconvert_test.go` — add API handler tests for `/publish/whoami`, `/jobs/{id}/readme`, `/jobs/{id}/publish`, status polling, and cancel.

## Steps

1. Implement `internal/huggingface/upload.go`:
   - Implement `WhoAmI`, `EnsureRepo`, and `UploadFiles` against Hugging Face's Hub HTTP + Git LFS batch + multipart S3 + NDJSON commit APIs.
   - Stream `.rad` files directly from disk (`os.Open` + `io.SectionReader` per multipart chunk) so uploading a 100 GiB `.rad` uses bounded O(chunk-size) RAM.
   - Redact tokens from all error messages and logs.
2. Implement `internal/radconvert/readme.go`:
   - Generate deterministic Markdown with valid frontmatter and a `models:` YAML snippet verified against `internal/radiance/cardsettings.go` in unit tests, populating `tp`, `max-model-len`, `kv-cache-dtype`, `host-pool-mib` (from `job.PlannedHostPoolMiB` when `> 0`), and `job.ServeHints`.
   - Implement `PolishModelCard` using Phase 06's `llmcall` multi-backend assistant, verifying that the YAML frontmatter, `models:` code block, and KLD metrics remain intact.
3. Implement `internal/api/radconvert_publish.go` and register routes in `internal/api/server.go`.
4. Build `web/templates/partials/convert_publish.html`, wire the **Publish to Hugging Face** button in `convert_jobs.html` / `convert.html`, and add its modal controller + progress polling to `web/static/radiance-convert.js`.
5. Add unit and UI tests in `upload_test.go`, `readme_test.go`, `internal/api/radconvert_test.go`, and `web/jstest/radiance_convert_test.js`.

## Build gate

- `go vet ./...`
- `go test -race ./internal/huggingface/... ./internal/radconvert/... ./internal/api/...`
- `make js-test`

## Test plan

- `UploadFiles` test against a mock HF Hub + LFS + multipart S3 `httptest.Server` uploads a multi-chunk `.rad`, `.recipe`, `.kld.json`, and `README.md` with bounded memory, reports monotonic byte progress, handles cancellation, and sends a valid NDJSON commit payload.
- `WhoAmI` rejects a missing or read-only token with an actionable message pointing to Settings.
- Generated `README.md` round-trips through `internal/radiance/cardsettings.go` and yields the exact `tp`, `max-model-len`, `host-pool-mib`, and extra YAML expected by the Radiance instance dialog.
- Publish dialog defaults **Private** to checked and displays the live progress bar and resulting repo link.

## Commit

`feat(radconvert,hf): add Hugging Face publishing with LFS upload and README generator`

## Rollback

Revert the commit. Completed local conversions and the Convert tab remain fully functional; `PublishRecord` in `radiance_convert.json` is `omitempty` and safely ignored by older builds.
