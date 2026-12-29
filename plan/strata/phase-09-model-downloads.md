# Phase 09 — Tested builds and missing files

**Depends on:** 04 (scan), 07 (API), 08 (dialog) · **Enables:** Phase 10 (search), Phase 12 (field test of the list)

## Goal

The user downloads tested builds on the Download Models page, gets missing files from the dialog, and sees and deletes the files on the Models page. Toolchest does every download, and Strata does none.

## Files touched

- `internal/strata/curated.go`, `curated_test.go` (new) — the tested builds.
- `internal/api/strata_models.go`, `strata_models_test.go` (new).
- `internal/api/repo_files.go` — a set of files from more than one repo.
- `internal/api/download_resume.go` — the owner `strata`.
- `internal/api/engine_tabs.go`, `internal/api/server.go`, `internal/api/endpoints.go`.
- `web/templates/partials/strata_models.html` (new), `web/templates/models.html`, `web/templates/models_browse.html`, `web/templates/partials/strata_instances.html`, `web/static/strata-form.js`, `web/jstest/strata_form_test.js`.
- `docs/guides/strata.md`, `docs/guides/download-models.md`, `docs/guides/models.md`, `docs/api.md`.

## Steps

1. **A tested build** has a title, the files (repo, path, revision, size, SHA-256, and optional or not), the family and build, the VRAM that it was tested with, a context, image input, and the thinking levels that it accepts. The list starts with these builds. The order is the order of recommendation. In this phase, the VRAM is the size in the build's title, the context is 64K, and there are no thinking levels. Phase 12 replaces these values with tested ones:

   | Build | Model file | Other files |
   | --- | ---: | --- |
   | Qwen4-35B-A3B Ultra, for 32 GB | 28.1 GB | PLE-Q4 11.5 GB, Vision 0.9 GB, MTP 0.4 GB, four tokenizer files 13 MB |
   | Qwen4-35B-A3B UD-Q4_K_XL (GGUF), for 32 GB | 36.2 GB | Image file 0.9 GB |
   | Qwen4-35B-A3B UD-IQ4_XS (GGUF), for 24 GB | 32.0 GB | Image file 0.9 GB |
   | Qwen4-35B-A3B Balanced, for 24 GB | 24.9 GB | The same as Ultra |
   | Muse Glimmer 1.5 30B GSQ-RCO-IQ3_S (GGUF), for 24 GB | 13.4 GB | Draft model 1.6 GB, image file 2.1 GB |
   | Qwen4-35B-A3B Compact, for 16 GB | 15.3 GB | The same as Ultra |

   UD-IQ4_XS is before Balanced, because it fits completely on a 24 GB card with a context of 128K and Balanced does not. On the RTX 4090, it wrote 255 tokens per second for prose and 375 for code, and Balanced 174 and 136. The quality of the answers was not compared.

   The repos are `strata-engine/Qwen4-35B-A3B-Strata`, `unsloth/Qwen4-35B-A3B-GGUF` and `ISTA-DASLab/Muse-Glimmer-1.5-30B-GSQ-RCO-GGUF`. The revision of each file is the one that Strata 0.2.44 names in `terminal/strata_control/qwen4_family.py` and `glimmer_family.py`, and so are its size and SHA-256.

2. **Where files go.** `<models>/strata/<owner>--<repo>/<path>`. Strata's three Qwen4 builds share their other files, so a second build does not download them again. The tokenizer files keep their folder `tokenizer`, where Phase 04 looks for them.
3. **Files that are there already.** Before a download, toolchest looks for each file in the library, by name and exact size. A file that is there is not downloaded, and the scan of Phase 04 finds it where it is. So the UD-Q4_K_XL build needs no download on a machine that has it for llama.cpp.
4. **Check.** Each finished file is compared with its SHA-256. A wrong file is deleted, and the download shows the error.
5. **Missing files in the dialog.** Next to each missing file is "Download (<size>)". The repo comes from the tested list when a file there has the same SHA-256, else from the scan's source when it names a Hugging Face repo. Toolchest reads that repo's list of files and takes the one with the same SHA-256. When it finds none, the dialog has no button, and shows the file's name and source as text. After the download, the dialog scans again.
6. **Resume.** The owner note has the build or the single file. A restart continues the download while Strata is on.
7. **Download Models page.** A Strata tab lists the tested builds with their sizes, and marks one as "Best for this machine": the first in the list whose VRAM is not more than that of the largest supported GPU. Sizes are compared in whole GB, rounded up, so a card that reports 23.9 GB counts as 24. This is a mark and not a promise, and its tooltip says so.
8. **Models page.** A Strata tab lists the downloads in `<models>/strata/`, with the instances that use each file, and Delete. A file in use is not deleted. A second list shows the prepared files with their size and their instances. Prepared files that are not in `strataPreparedInUse()` have a Delete button. It asks first, and says: "No Strata instance of this llama-toolchest uses these files. Another install with the same models folder can still use them."
   Choosing a tested build in the instance dialog also sets its context.
9. **Library models.** Deleting a GGUF of the router's library that a Strata instance uses is refused, and the message names the instance.
10. **Thinking levels.** An instance whose files are a tested build has the levels of that build in `/v1/models`. Strata does not list them, so other instances have none.

## Build gate

- `go build ./... && go vet ./...`
- `go test ./internal/strata/`
- `make api-test`
- `make js-test`
- `make docs`

## Test plan

- With a fake Hub: a build with files from two repos, one file there already, a wrong SHA-256, too little space, and a restart in the middle.
- A second one of Strata's Qwen4 builds downloads only its model file. The first one downloads the tokenizer files too.
- The mark for cards of 12, 16, 23.9, 24 and 32 GB. A card of 12 GB has no mark.
- A tested build in the dialog sets the context, and another model sets 64K.
- A missing file: found in the tested list, found in the repo that the scan names, and not found.
- Delete: a file in use, a shared file that one instance still uses, and prepared files.
- `../` in a path is refused.
- With Strata off, no tab and no route is there.
- In a browser on asmodean: download the Glimmer draft model that the scan names for the UD-Q4_K_XL file in the library, and start the model with it.

## Commit

`feat(strata): download tested builds and missing files (#1046)`

## Rollback

Revert the commit. The files stay in `<models>/strata/` and can be deleted by hand.
