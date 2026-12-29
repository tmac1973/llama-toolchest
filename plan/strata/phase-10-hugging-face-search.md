# Phase 10 — Hugging Face search

**Depends on:** 04 (scan), 09 (downloads) · **Enables:** nothing that a later phase needs

## Goal

The user finds community builds for Strata on Hugging Face and downloads them. Strata's own scan says if a build runs, because toolchest cannot know it from the name.

## Files touched

- `internal/api/strata_search.go`, `strata_search_test.go` (new).
- `internal/api/strata_models.go`, `internal/api/server.go`.
- `web/templates/partials/strata_models.html`, `web/templates/models_browse.html`.
- `docs/guides/strata.md`, `docs/guides/download-models.md`.

## Steps

1. The search uses `hubTagSearch` with the tag `strata`, most downloads first, with the cache that Basalt's search uses.
2. Opening a repo lists its `.strata` and `.gguf` files with their sizes. Parts `-00001-of-0000N` are one entry. Files whose name starts with `mmproj`, or contains `MTP`, `dflash`, `Vision` or `PLE`, are listed as companion files.
3. The user chooses one model file. The companion files of the same repo are chosen too, and the user can clear each one. The files of a folder `tokenizer` in the repo always come with a `.strata` file, because Strata cannot prepare it without them. When there is more than one of a kind, only the smallest is chosen.
4. After the download, toolchest scans the folder and shows one of these:
   - "Ready", with "Add an instance".
   - "Files missing", with the Download buttons of Phase 09.
   - "Strata cannot run this build", with Strata's reason and Delete.
   - "Get Strata to check this build", with the button of Phase 08, when no image is installed.
5. The page says above the results: "Community builds are not tested. Strata checks a build after the download." The license is shown, and "not given" when it is unknown.
6. A repo whose files are `.safetensors` only shows: "This repo has no .strata or .gguf file."
7. A build that needs access on Hugging Face shows the message that ordinary downloads have.

## Build gate

- `go build ./... && go vet ./...`
- `make api-test`
- `make js-test`
- `make docs`

## Test plan

- With a fake Hub: search, an empty result, a repo with parts, a `.strata` repo with a `tokenizer` folder, one with two image files, one with `.safetensors` only, and one that needs access.
- The three results of the scan after a download, and a download without an image.
- In a browser on asmodean: find a community build, download it, add an instance, chat, and delete all of it.

## Commit

`feat(strata): search Hugging Face for Strata builds (#1046)`

## Rollback

Revert the commit. Downloaded builds stay, and instances that use them keep working.
