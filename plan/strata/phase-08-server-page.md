# Phase 08 — Server page: tab and dialog

**Depends on:** 07 (API, library scan) · **Enables:** Phase 09 (downloads), Phase 11 (update), Phase 12 (field test)

## Goal

Strata has a tab on the Server page. The user adds, edits, starts, stops, locks and deletes instances there, and reads their logs. The dialog shows what Strata says about a model before the user saves.

## Files touched

- `internal/api/strata_ui.go`, `strata_ui_test.go` (new).
- `internal/strata/image.go`, `image_test.go` — the versions of a flavor, from a list of tags.
- `internal/api/engine_tabs.go` — `tabStrata`, after Basalt.
- `internal/api/available_models.go` — a Strata group with a Start button.
- `internal/api/server.go` — form routes and page data.
- `web/templates/partials/strata_instances.html` (new), `web/templates/server.html`.
- `web/static/strata-form.js`, `web/jstest/strata_form_test.js` (new), with the Go wrapper `TestStrataFormJS`.
- `web/jstest/engine_tabs_test.js`, `web/jstest/server_page_test.js`.
- `docs/guides/strata.md` (new), `zensical.toml`, `docs/index.md`, `docs/guides/server.md`, `docs/guides/settings.md`, `web/templates/settings.html`, `web/templates/help.html`, `README.md`.

## Steps

1. **No image yet.** The tab shows one button: "Get Strata 0.2.44 (<size> download)". The size is the sum of the layers in the registry's manifest, or no size when the registry does not answer. The library scan needs the image, so this comes before the first instance. The pull shows its progress, and then the scan runs.
2. **Row.** Name, GPU, version, state with uptime, idle stop, lock, the model with context and copy button, "Draft model on" or "off", and the VRAM in use. The menu has Start, Stop, Restart, Logs, Edit, Lock and Delete.
3. **Start.** While the model loads, the row says "Loading the model" with the time since the start. Strata gives no percentage.
4. **Form.** Fields: name; GPU, with what holds each one now; model; name for clients, filled from the model; context, a list of 32K, 64K, 128K and 256K with 64K chosen; requests at the same time, 1; image input (On the GPU, On the CPU, Off), Off when the model has no image file; draft model, on; image, a list of versions with the tested one marked, and "Another image" with a text field; port on a host install; auto-start; idle stop. Under "More": KV cache format, extra setup options, and environment variables. The KV cache format is a text field that suggests `int8`, `k8v4`, `q4_0` and `fp16`. Empty means Strata's default, and Strata refuses an unknown value at the save.
   **The list of versions** comes from `GHCRTags` for `niko1221/strata`. Only names of the form `X.Y.Z-<flavor>` count, for the flavor of the chosen GPU. `latest-<flavor>` and `0.2.23-inkling0.1.71-cuda13` do not. The shared version cache of Phase 02 keeps the list.
5. **Model list.** It has the builds from the scan, in two groups: "Ready", and "Files missing". A build that Strata cannot start is not in the list. A line below says how many files of the library Strata does not know. "Scan again" starts a new scan.
6. **What the dialog says about the chosen model:** the build's name, "Custom: runs as <closest build>" for a custom one, each missing file with its size, and "Strata writes <n> GB of prepared files, once for this model". For Strata's own builds, <n> is the estimate of Phase 07, step 6, with the word "about". When another instance has them already, it says so. Phase 09 adds the Download button. Until then, the dialog names the file and its source.
7. **A model without a draft model.** Only the run config says for certain if the draft model is on. So the message comes after the save, when the user asked for it and `DraftState` is off: "Saved. Strata found no draft model for this file, so it writes more slowly."
8. **Save** shows the phase and the last line of the output, with a "Show output" field for all lines. A refused save opens the form again with the input kept, and shows Strata's own words.
9. **Questions before a restart.** A save that restarts a running instance asks first.
10. **Delete** says how much disk space it frees.
11. **Tooltips** are short. The one for extra setup options says: "Options of Strata's setup, such as --vram-reserve-mib 1024. Strata checks them when you save." The one for the context says: "A larger context needs more VRAM. Strata then keeps more of the model in RAM, which is slower."
12. **Guide.** `docs/guides/strata.md` has: what Strata is and which GPUs it runs on (`#gpus`), no internet and what that means (`#network`), with what the container can still reach on a Docker older than 28, and how to make the network again after an update of Docker, add an instance, use your own files (`#files`), prepared files and disk space (`#prepared`), with the rule that two installs of llama-toolchest which both use Strata need a models folder each, share the GPU, limits, and troubleshooting. Limits are: one model for each instance, JSON output that is checked after it is written and not forced, and RTX 40 tested on a rented card only. The card and the docs lose the sentence that this version has only the switch.

## Build gate

- `go build ./... && go vet ./...`
- `make api-test`
- `make js-test`
- `make docs`

## Test plan

- Every field comes back unchanged after a save and an edit.
- Sorting and filtering of the real list of tags, saved as a test file.
- The tab without an engine, without an image, without a usable model, and with the switch off.
- An image that is typed in. The list of versions for each flavor, and without an answer of the registry: the dialog then offers the current image, the tested one and the text field.
- A model with a missing optional file, with a missing required file, and a custom one.
- A refused option keeps the input and shows Strata's message.
- The question before a restart, and "Cancel": nothing changes.
- The key is not in the HTML, the JSON or the log.
- The row and the dialog at phone width.
- In a browser on asmodean: get the image, add Qwen4 from the library without a download, start, chat, read the log, stop and delete.

## Commit

`feat(strata): manage Strata instances on the Server page (#1046)`

## Rollback

Revert the commit. Instances keep working through the JSON API.
