# Phase 06 — Say what a model needs before the download

**Depends on:** Phases 02 and 03 · **Enables:** Phase 07

## Goal

The user sees that a model needs plugins before downloading many gigabytes: a label in the search results from the repo's name, and the exact answer in a repo's file list, read from the file's header on Hugging Face. In the instance dialog, a card that names radiance-ktq gives a note, for the files whose header does not show the need.

## Files touched

- `internal/modelsource/remote.go` — an exported constructor for the range reader.
- `internal/api/radiance_needs.go` (new) — what a remote file needs, with a cache, and its route.
- `internal/api/radiance_search.go` — the label of a search result.
- `internal/api/radiance_models.go`, `internal/api/server.go` — the file list and the route.
- `internal/radiance/cardsettings.go` (a field), `internal/api/radiance_card.go` — the note from the card.
- `web/templates/partials/radiance_models.html`, `radiance_instances.html` — the labels and the note.
- `internal/api/radiance_needs_test.go` (new), `internal/api/radiance_search_test.go`, `internal/api/radiance_card_test.go` — tests.
- `docs/guides/radiance.md` — the labels.

## Steps

1. **Search results.** `radianceSearchRow` gets `Plugins string` (`json:"plugins,omitempty"`). It is `radiance-ktq` when the repo's name, without the owner, matches `(?i)(?:^|[-_.])(?:ktq|exl3)(?:[-_.]|$)`. In the survey of 2026-12-31 this found all 23 repos with KTQ or EXL3 files. The row shows "needs radiance-ktq" with the tooltip "By its name, this repo has models in a format that needs the radiance-ktq plugin set. Files shows it for each file."
2. **Read a remote header.** `modelsource.NewRemoteFile(ctx, client, url, token string, size int64) io.ReadSeeker` wraps `newRangeReader` with a first chunk of 16 KB and a budget of 256 KB. `ReadRadNeed` (Phase 02) reads from it.
3. **What a file needs.** `GET /api/radiance/models/needs?repo=<Owner/name>&file=<file>`:
   - Take the file's size and SHA-256 from `repoFiles`. A file that the repo does not have answers 404. Keep the need (`arch` and `quant`) in memory by SHA-256. `served` is worked out for each answer, because the image can change. A failed read is not kept.
   - At most four reads at once, each with a timeout of 15 seconds. The Hugging Face token goes along for gated repos.
   - JSON: `arch`, `quant`, `served` (`yes`, `no` or `unknown`) and `plugins` (`radiance-ktq` or empty).
   - **`served`** compares the need with the plugin table of the newest stock Radiance image on the disk: of the local tags of `stilldeadcode/radiance`, the one with the highest version (`parseSemver`), then `Manager.PluginTable`, which this phase exports, for an instance without a set. A tag that is no version, such as `latest`, does not count. It is `unknown` without such an image, for `fp8_e4m3`, and for the quants `sidecar` and `drafter`, which are not models of their own.
   - **`plugins`** is `radiance-ktq` when the quant is `ktq` or `exl3`, whether an image is there or not.
4. **File list.** In `radiance_repo_files`, each `.rad` row loads its label with htmx after the list shows, so a slow answer does not hold up the list:
   - `plugins` set: "needs radiance-ktq".
   - `served` is `no` and `plugins` is empty: "needs a plugin for quokka at w8a8_fwht128", with the tooltip "The Radiance image on this machine has no plugin for this model. Its model card may say where to get one."
   - Everything else, a failed read included: no label.
   - The JSON answer of `/api/radiance/models/repo` does not change.
5. **The card's note.** `CardSettings` gets `Plugins string`, set to `radiance-ktq` when the card's text has `radiance-ktq` in it, in any case. `radianceCardSource` sets it from the README, whether `FromCard` finds settings there or they come from a file of the repo or from nowhere. `handleRadianceModelCard` leaves early when it has no settings and no `tp`; with a note to show it does not. `radiance_card_settings` shows a note when it is set, the instance dialog's file is on the disk, and the file's own header needs neither `ktq` nor `exl3`: "The model card mentions the radiance-ktq plugin set. If the model does not start, choose that set under Plugins." It never blocks a save. For a file whose header does need the set, the check's own message is there already.
6. **Tests.**
   - The name rule: the repos of the survey, `mktq-model` (no match), `exl3` alone, a match only in the owner's name (no label).
   - A remote header through a local server that answers range requests: the need, at most two requests, and a second call without a request.
   - A server that ignores ranges, one that answers 401, and a file that is no `.rad`: `unknown`, no label, no error page.
   - `served` for each case of step 3.
   - The card's note: shown for a file with a stock pair, not shown for a KTQ file. Shown for a card without settings, and for one whose settings are in a config file.
7. **Docs.** "Radiance models" says what the two labels mean, and that the one in the search results comes from the name only. The API table gets the route and the new field of the search.

## Build gate

`gofmt -l .` prints nothing; `go vet ./...`; `go test ./internal/radiance/ ./internal/modelsource/`; `make api-test`; `make docs`.

## Test plan

- The automated tests above.
- By hand in Phase 07: search for `nemochonk`, open the files of `ktquant/nemochonk-nano-95B-a7b-preview-uncensored-ktq`, and compare the labels with `Aijuus/Matilda-Quokka-1-40B-IQ8R` and `StillDeadcode/qwen3.8-next-flash-iqr-v4`.

## Commit

`feat(radiance): say which models need plugins before the download (#1076)`

## Rollback

Revert the commit. Only labels and a note go; nothing is stored.
