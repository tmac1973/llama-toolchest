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

## What changed while building

A look at 116 real repos (2026-12-30, Strata 0.2.44) changed three things:

- **Strata checks a repo before the download too.** It knows a build by the exact size of its files, and most community builds do not fit. So toolchest gives its scan empty stand-in files with the names and sizes of the repo. The page says which models Strata knows, and which other files they need. Each model has a folder of its own in this scan, and in the scan of the library: Strata names a build once per folder, so the v2 and v3 files of Balanced in one repo looked like one known model and one unknown one. The text above the results is now: "They are not tested with llama-toolchest. Strata checks the names and sizes of the files before the download, and the files after it."
- **Fine-tunes in Strata's own format run as custom builds.** They have the size of a published build and another name. Strata's setup refuses them under the published name, because the checksum differs, and takes them as a file of their own. Their other files get the names that the setup looks for.
- **The companion files that Strata names for a build are chosen**, and the smallest of a kind only when it names none. The smallest is wrong for Inkling 2 Mini.

A full `Owner/name` also lists a repo without the tag, since at least 16 repos with `.strata` files have none. A model of a community repo always downloads, even when the library has a file with the same name and size, because that is often the original of a fine-tune.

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
