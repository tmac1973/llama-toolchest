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
- `docs/guides/basalt.md` (new), `zensical.toml`, `docs/guides/server.md`, `docs/guides/settings.md`, `docs/index.md`, `web/templates/help.html`.

## Steps

1. **Tab.** `basaltTab()` mirrors `radianceTab()`. It shows while `basaltOn()` is true.
2. **Row.** Name, GPU, image tag, state with uptime, idle stop, lock, and each model with its state, context and copy button. The menu has Start, Stop, Restart, Logs, Edit, Lock and Delete. A row with a loaded model also shows its memory: the VRAM from the monitor, and the experts in RAM from `engine.ram_experts_mib` in the JSON of Basalt's `/metrics` (16,054 MiB for Qwen4-35B-A3B on baphomet). The figure is left out when Basalt does not answer or does not give it.
3. **Form fields per instance:** name; GPU, a choice of `sm_120` GPUs with what holds each one now; image; port on a host install, where empty means automatic; auto-start; idle stop in minutes; and "Extra settings (JSON)".
4. **Form fields per model:** file, from `ListModelFiles`; name; context, 32,768 in a new row; KV cache format, a text field with suggestions, where empty means Basalt's default; image input (Off, On the GPU, On the CPU); and "Extra settings (JSON)". Choosing a file that `FindCurated` recognises fills the tested values.
5. The tooltip of the context field says that an empty value means Basalt's default of 8,192 tokens. The tooltip of each JSON box links to upstream's settings page at the version of the instance's image.
6. **Save** starts Phase 07's `runBasaltSave` in the background, and the dialog shows its phase, because the image may need a pull. When the instance runs, the dialog asks before it starts the save. Every change to a running instance restarts it, since toolchest does not reload Basalt's config. Lock and Unlock are actions, not a save, and do not restart it.
7. **Errors.** A refused save opens the form again with all input kept, and each of Basalt's messages on its own line with the model's name.
8. **Engine missing.** The tab shows the same instruction as the Settings card.
9. **Docs.** `docs/guides/basalt.md` has: what Basalt is, what it needs (Blackwell, driver 580 or newer, container access, RAM for experts), add an instance, settings, sharing the GPU, and troubleshooting. Each heading that the app links to has an explicit ID. Help gets two sentences and a link.

## Build gate

- `go build ./... && go vet ./...`
- `go test ./internal/api/` in parallel parts
- `make js-test`
- `make docs`

## Test plan

- Form round trip: every field and both JSON boxes come back unchanged after a save and an edit.
- A refused key keeps the user's input and shows the message with the model's name.
- The tab is absent when the switch is off or there is no `sm_120` GPU.
- The key does not appear in the HTML, in the JSON or in the log.
- A phone-width check of the row and the dialog.
- Manual in a browser, with this branch on baphomet, because the tab is hidden without an `sm_120` GPU: add, start, read the log, stop and delete.

## Commit

`feat(basalt): manage Basalt instances on the Server page (#1010)`

## Rollback

Revert the commit. Instances keep working through the JSON API.
