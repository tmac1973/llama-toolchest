# Phase 09 — Model downloads and search

**Depends on:** 04 (curated list, file list), 06 (switch), 07 (instances that use a file), 08 (the dialog's file list) · **Enables:** Phase 11 (field test of the curated packs)

## Goal

The user downloads `.basalt` packs from the curated list or from a Hugging Face search, sees them on the Models page, and deletes them there. An interrupted download resumes after a restart.

## Files touched

- `internal/api/basalt_models.go` (new) — download, status, list and delete.
- `internal/api/basalt_search.go` (new) — search on the tag `basalt`.
- `internal/api/basalt_models_test.go`, `internal/api/basalt_search_test.go` (new).
- `internal/api/download_resume.go` — the owner kind `basalt`.
- `internal/api/engine_tabs.go`, `internal/api/server.go` — the Models page count, routes and page data.
- `web/templates/partials/basalt_models.html` (new), `web/templates/models.html`, `web/templates/models_browse.html`.
- `web/jstest/browse_tabs_test.js`, `web/apidocs/openapi.yaml`.
- `docs/guides/basalt.md`, `docs/guides/download-models.md`, `docs/guides/models.md`.

## Steps

1. Files go to `<models>/basalt/<Owner>--<repo>/<file>` through `downloader.StartTo` and `huggingface.FilePath`, with the expected size and the free-space check. The completion step keeps them out of the GGUF registry.
2. A target is one repo and one `.basalt` file. Basalt packs hold everything in one file, so there are no companion files and no whole-repo downloads.
3. `ownerBasalt` in `download_resume.go` carries the repo and the file. A restart resumes it as it does a Radiance file, and only while Basalt is on.
4. **Download Models page.** A Basalt tab in `models_browse.html` shows the curated list first, then the search. A curated entry shows its size and tested values, and its download state.
5. **Search.** `SearchTag` with the tag `basalt`, cached as `radianceHubSearch` does. The tag works today: Hugging Face returns the first 100 repos with it, so there are at least that many, and the list shows the most downloaded first. A text query searches the rest. Opening a row lists the repo's `.basalt` files with their sizes. An unknown license is shown as such.
6. Each file shows its size next to this machine's VRAM and RAM. There is no "fits" verdict and no refusal, because Basalt can read experts from the disk, and toolchest cannot predict the split. When a file is larger than the VRAM of the largest `sm_120` GPU plus the host's total RAM (`hostRAMMiB()`), a note says: "Larger than this machine's VRAM and RAM. Basalt may read a part from the disk, which is slower." The note links to `#larger-than-memory` in the Basalt guide. It says "may", because a file also holds tables that Basalt always reads from the disk.
7. **Models page.** A Basalt tab in `models.html` lists the files on disk: file, repo, size, the instances that use it, and Delete. Delete is refused while an instance uses the file.
8. A file that no instance uses has a menu "Add to an instance". It lists "New instance" and each instance. The choice opens that dialog with a new model row for the file.

## Build gate

- `go build ./... && go vet ./...`
- `go test ./internal/api/` in parallel parts, and `go test ./internal/huggingface/`
- `make js-test`
- `make docs`

## Test plan

- With a fake Hub: search, list files, download, resume after a restart, a wrong size, too little disk space.
- The note about size: just below the limit, just above it, and on a machine whose RAM size is unknown (no note).
- `../` in a repo or a file name is refused.
- Delete is refused for a file in use, and works after the entry is removed.
- With Basalt off, none of the tabs or routes is there, and an interrupted download waits.
- Manual, with this branch on baphomet: download one pack found through the search, `Muse-Glimmer-1.5-30B-STQ-2.00bpw-Attn2.50.basalt` (11.7 GB), and delete it again.

## Commit

`feat(basalt): download and search Basalt models (#1010)`

## Rollback

Revert the commit. Downloaded files stay in `<models>/basalt/` and can be deleted by hand.
