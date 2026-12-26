# Phase 08 — Server page: tab and dialog

**Depends on:** 07 (API and routing) · **Enables:** Phase 09 (downloads), Phase 10 (image update), Phase 11 (field test)

## Goal

Basalt has a tab on the Server page. The user adds, edits, starts, stops, locks and deletes instances there, reads their logs, and sees each model's state. A wrong setting is refused before it is saved, with Basalt's own message.

## Files touched

- `internal/api/basalt_ui.go` (new) — the section, the form and the save progress.
- `internal/api/basalt_ui_test.go` (new).
- `internal/api/engine_tabs.go` — `tabBasalt`, after Radiance and before the forks.
- `internal/api/available_models.go` — a Basalt group with the Load button.
- `internal/api/server.go` — form routes and page data.
- `web/templates/partials/basalt_instances.html` (new) — the list, the form and the save progress.
- `web/templates/server.html` — the panel and the dialog.
- `web/static/basalt-form.js` (new) — add and remove model rows.
- `web/jstest/basalt_form_test.js` (new), `web/jstest/engine_tabs_test.js`, `web/jstest/server_page_test.js`. The new file gets a Go wrapper named `TestBasaltFormJS` in `internal/api/basalt_ui_test.go`, because `make js-test` runs only the tests whose name ends in `JS`.
- `docs/guides/basalt.md` (new), `zensical.toml`, `docs/guides/custom-models.md` (link the guide in the table of skipped folders), `docs/guides/server.md`, `docs/guides/settings.md`, `docs/index.md`, `web/templates/help.html`.

## Steps

1. **Tab.** `basaltTab()` mirrors `radianceTab()`. It shows while `basaltOn()` is true.
2. **Row.** Name, GPU, image tag, state with uptime, idle stop, lock, and each model with its state, context and copy button. The menu has Start, Stop, Restart, Logs, Edit, Lock and Delete. A row with a loaded model also shows its memory: the VRAM from the monitor, and the experts in RAM from `engine.ram_experts_mib` in the JSON of Basalt's `/metrics` (16,054 MiB for Qwen4-35B-A3B on baphomet). A figure is left out when Basalt does not answer or does not give it.
   - **Experts on the disk.** `engine.spill` in the same JSON is null when every expert is in memory, and else an object with `experts`, `total` and `bytes`. When it is an object, the row shows an amber "X GiB on disk". Its tooltip says: "This part of the model does not fit in VRAM and RAM. Basalt reads it from the disk while it generates, which is slower. To have less on the disk, free some RAM and load the model again, or use a smaller pack."
3. **Form fields per instance:** name; GPU, a choice of `sm_120` GPUs with what holds each one now; image; port on a host install, where empty means automatic; auto-start; idle stop in minutes; and "Extra settings (JSON)".
4. **Form fields per model:** file, from `ListModelFiles`; name; context, 32,768 in a new row; KV cache format, a text field with suggestions, where empty means Basalt's default, and a tooltip that says a format the model does not have shows only when the model loads; image input (Off, On the GPU, On the CPU); and "Extra settings (JSON)". Choosing a file that `FindCurated` recognises fills the tested values.
5. The tooltip of the context field says that an empty value means Basalt's default of 8,192 tokens. The tooltip of each JSON box links to upstream's settings page at the version of the instance's image.
6. **Save** starts Phase 07's `runBasaltSave` in the background, and the dialog shows its phase, because the image may need a pull. When the instance runs, the dialog asks before it starts the save. Every change to a running instance restarts it, since toolchest does not reload Basalt's config. Lock and Unlock are actions, not a save, and do not restart it.
7. **Errors.** A refused save opens the form again with all input kept, and each of Basalt's messages on its own line with the model's name.
8. **Engine missing.** The tab shows the same instruction as the Settings card (`basaltEngineNeeded`). The card on the Settings page and `docs/guides/settings.md` lose the sentences that say this version has only the switch, and the card's link goes to the Basalt guide.
9. **Docs.** `docs/guides/basalt.md` has: what Basalt is, what it needs (Blackwell, driver 580 or newer, container access, RAM for experts), add an instance, settings, sharing the GPU, models larger than memory, and troubleshooting. "Models larger than memory" (`#larger-than-memory`) explains the order VRAM, RAM, disk. It says that the split is made at each load from the memory free then, so other programs that use RAM push more of the model to the disk. It asks for an NVMe disk, and gives the measured speeds from the overview. It names `resident-budget-gib` as the setting that limits Basalt's RAM. Each heading that the app links to has an explicit ID. Help gets two sentences and a link.

## Build gate

- `go build ./... && go vet ./...`
- `go test ./internal/api/` in parallel parts
- `make js-test`
- `make docs`

## Test plan

- Form round trip: every field and both JSON boxes come back unchanged after a save and an edit.
- A refused key keeps the user's input and shows the message with the model's name.
- The tab is absent when the switch is off or there is no `sm_120` GPU.
- The row with `spill` null, with `spill` set, and without an answer from `/metrics`.
- The key does not appear in the HTML, in the JSON or in the log.
- A phone-width check of the row and the dialog.
- Manual in a browser, with this branch on baphomet, because the tab is hidden without an `sm_120` GPU: add, start, read the log, stop and delete.

## Commit

`feat(basalt): manage Basalt instances on the Server page (#1010)`

## Rollback

Revert the commit. Instances keep working through the JSON API.
