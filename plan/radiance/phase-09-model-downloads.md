# Phase 09 — Radiance model downloads and starter downloads

**Depends on:** 01 (switch), 05 (starters, file paths), 08 (model file select, starter rows) · **Enables:** Phase 10 (field test with downloaded models)

## Goal

Download Radiance models from Hugging Face into `<models>/rad/<Owner>--<repo>/`: single `.rad` files, and whole repos for checkpoint folders such as Qwen3-ASR or the Nemotron reranker. Add a Radiance model list on the Models page, and a download button on starter rows in the instance dialog. Downloads use the existing downloader (resume, size checks, HTTP/1.1, gated-repo errors), so this phase only adds the destination, the listing and the UI.

## Files touched

- `internal/api/radiance_models.go` (new) — handlers: repo file list, start a file or whole-repo download, the model list, delete.
- `internal/api/server.go` — routes under `/api/radiance/models`.
- `internal/models/registry.go` — `RadModelsDirName = "rad"` beside `GenModelsDirName`/`ForkModelsDirName`, and `isAppModelsDir` skips it, so `ScanModels` and `OrphanParts` never walk Radiance files.
- `web/templates/models_browse.html` and `web/templates/partials/hf_files.html` — when `radianceOn()`, a repo whose files include `.rad`, or that holds a `config.json` with safetensors next to it, shows "Download for Radiance" actions.
- `web/templates/models.html` + `web/templates/partials/radiance_models.html` (new) — a "Radiance models" section.
- `web/templates/partials/radiance_form.html` — a **Download** button on starter rows whose file is missing.
- `internal/api/radiance_models_test.go` (new).
- `docs/guides/radiance.md`, `docs/guides/download-models.md` — the download steps.

## Steps

1. **Destination.** `radModelsDir() = <ModelsPath>/rad`. A file download goes to `<rad>/<Owner>--<repo>/<path in repo>` (owner case kept, as GGUF folders are) through `downloader.StartTo("hf", repo, file, <rad>/<Owner>--<repo>, size, onDone)`, the call custom set downloads use. Repo file lists come from the existing `s.repoFiles(ctx, repo, "main")` (`gen_set_resolve.go`, cached).
2. **Whole repo.** `POST /api/radiance/models/download` with `{repo, whole: true}` lists every file with `s.repoFiles`, leaves out `.gitattributes`, `README.md`, `LICENSE*`, `*.recipe` and folders named `recipes`, `tools` or `data`, and starts one download per file into the same folder. The UI shows the group as one row with summed progress, like a custom set download.
3. **Download Models page.** In the file list of a repo (`hf_files.html`), when `radianceOn()`:
   - each `.rad` file gets **Download for Radiance**;
   - a repo with a `config.json` and `*.safetensors` files gets **Download whole repo for Radiance**, with the total size.
   GGUF actions are unchanged.
4. **Models page section** "Radiance models" (only when `radianceOn()`): from `radiance.ListModelFiles` (Phase 08), one row per `.rad` file or checkpoint folder: path, size, the instances whose entries use it, and **Delete** (refused while a running instance uses it; otherwise removes the file or folder, and the repo folder once it is empty). Downloads in progress show in the existing downloads panel.
5. **Starter download.** On a starter row whose file is missing, **Download** starts the starter's file (or the whole repo when `WholeRepo`). The row shows progress by polling the download status. When the download is done, the file select picks the file. Saving the instance while a starter file is still downloading is refused: "<file> is still downloading."
6. **Gated repos.** The downloader's existing auth errors (#657) show unchanged, with the HF token hint.

## Build gate

- `go build ./... && go vet ./...`
- `go test ./internal/api/ ./internal/huggingface/ ./internal/radiance/`
- `make js-test`
- `make docs`

## Test plan

- A fake HF provider (as in the custom set download tests):
  - a `.rad` file download lands in `<models>/rad/StillDeadcode--inkling-2-mini-iq4r-v4/`;
  - a whole-repo download skips README, recipes and `.gitattributes`, and fetches `config.json` and the shards;
  - the registry does not list anything under `rad/`.
- Download Models render: `.rad` actions present with the switch on, absent with it off.
- Models page: the list shows a file and which instance uses it; Delete is refused while that instance runs.
- Starter row: missing file → Download button; save refused while it downloads.
- Manual on asmodean: download MiniCPM5-2B (3 GiB) as a starter from the dialog.

## Commit

`feat(radiance): download Radiance models and starter files (#746)`

## Rollback

Revert the commit. Files already downloaded stay under `<models>/rad/` and can still be typed into an entry with "Other…" (Phase 08).
