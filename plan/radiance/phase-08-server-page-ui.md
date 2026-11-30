# Phase 08 — Server page UI

**Depends on:** 01 (switch, host note), 03 (Hub tags), 05 (store, starters), 06 (check, reload, change image), 07 (API wiring) · **Enables:** Phase 09 (starter downloads plug into the dialog), Phase 10 (field test)

## Goal

Everything a user does with Radiance instances, on the Server page, behind the switch: the list, an add and edit dialog with model entries, the config check on save, start, stop and restart, logs, per-model residency, the peer-to-peer line, the image tag picker with update and roll back, and the warnings (host notes, host RAM). After this phase, the overview's primary flow works end to end, apart from downloads, which are Phase 09.

## Files touched

- `web/templates/server.html` — a `Radiance` section after the fork instances section, shown when `radianceOn()`.
- `web/templates/partials/radiance_instances.html` (new) — the instance table and rows.
- `web/templates/partials/radiance_form.html` (new) — the add/edit dialog, including the model entries editor.
- `internal/api/radiance_ui.go` (new) — view models and HTML handlers.
- `internal/radiance/files.go` (new) — `ListModelFiles(modelsDir) []ModelFile{Path, SizeBytes, IsDir}`, with a test.
- `internal/api/server.go` — HTML routes under `/api/radiance/…`.
- `internal/api/radiance_ui_test.go` (new).
- `web/templates/partials/radiance_form.html` holds the entry editor's script inline (add a row, remove a row, limit the TP select to the number of chosen GPUs). The existing `templateScripts` node test parses it, and a new `TestRadianceFormJS` exercises it in `make js-test`.
- `docs/guides/radiance.md`, `web/templates/help.html` — the instance dialog, updates and roll back, logs.

## Steps

1. **Section header.** When the engine is missing (`engineErr`), the section shows one callout: what failed (from `Discover`'s error), and for a container install "Run `setup.sh install` and answer yes to 'Let llama-toolchest start Radiance containers?'". There is a link to the docs section. When the placement fails (old engine, host install before Phase 11), show that message. Otherwise show the table and an **Add instance** button.
2. **Table.** One row per instance: name, GPUs (indices and names), image tag (with "update available" when the Hub lists a tag whose `last_updated` is later than that of the instance's tag; images that are not on the Hub, such as local builds, never show it), state badge, the P2P line for multi-GPU instances, and actions: Start/Stop/Restart, Logs, Edit, Delete (Delete only when stopped). Below a running row is a small model table from `GET /admin/fleet` (polled with the row every 5 s, through the instance's key): model name, state (`resident`/`parked`/`cold`/`loading`), VRAM per card, in flight, waiting.
3. **Dialog — instance fields.**
   - Name (on add only).
   - GPUs as checkboxes. Busy GPUs are disabled, with the occupants as the tooltip (`gpuOccupants`).
   - Image: a select of Hub tags (`HubTags`, newest first, with the date) plus "Other image…" with a text field for a local image such as `radiance:2.4.1`. The default for a new instance is the newest Hub tag.
   - *Allow io_uring* (off by default). Tooltip: "Turns off SELinux labels for this container, so Radiance can use io_uring. Faster for some models (Flash-Next). Leave off unless you need it."
   - *Start with llama-toolchest*.
   - *Instance YAML* (textarea, placeholder showing `memory:\n  gpu-headroom-mib: 160`).
4. **Dialog — model entries.** A list of entry rows: Name, Model file (a select built by `radiance.ListModelFiles(modelsDir)`, new in this phase: every `.rad` file and every folder holding a `config.json`, found two levels below `<models>/rad/`, shown with its size; plus "Other…" for a typed path relative to `rad/`), TP (1..number of chosen GPUs), Max model length (blank = default), and a collapsible *Extra YAML* textarea. **Add from starter** adds a row filled from `radiance.Starters()`. A starter whose file is not downloaded yet shows "not downloaded" next to the file (Phase 09 adds the download button there). **Add model** adds an empty row.
5. **Save flow.** On submit: store validation → `modelNameOwner` clash check for every name → GPU checks → `radianceMgr.Check` (pulls the image if needed; the dialog shows "Getting image <tag>…" with the pull progress through an htmx polling fragment; then "Checking the config…"). A failed check keeps the dialog open with Radiance's message in a callout. On success the instance is saved. If it is running: when only model entries or allowed top-level YAML changed, `Reload`; otherwise ask "Restart <id> now to apply? Its models unload." with Restart / Later.
6. **Image change.** Changing the image of a running instance and saving runs `ChangeImage`: pull first, then replace the container. `PrevImage` is set to the old image. A **Roll back to <PrevImage>** action on the row swaps `Image` and `PrevImage` and runs `ChangeImage`.
7. **Logs.** The same log modal as fork instances: `GET /api/radiance/instances/{id}/logs` streams the manager's broadcaster as SSE.
8. **Warnings in the dialog** (they do not block a save):
   - the host note from `radianceSupported()` (RDNA3 or other arch);
   - host RAM: the sum of `host-pool-mib` values found in the entries' Extra YAML, plus 8 GiB (Radiance's free-host floor), plus the RAM reservations of enabled generation instances, compared with the monitor's total RAM. Above it: "Radiance may not have enough host RAM: about N GiB needed, M GiB in this machine."
   - more than one GPU chosen and every entry has `tp: 1`: "Each model uses only one of the GPUs. Set tp to use more."
9. **Delete** removes the instance from the store and deletes `<data>/radiance/<id>/`. The model files are not touched.

## Build gate

- `go build ./... && go vet ./...`
- `go test ./internal/api/`
- `make js-test`
- `make docs`

## Test plan

- Render tests: section hidden when the switch is off; the engine-missing callout with the setup.sh hint; the table with a running fake instance and its fleet rows; the busy GPU checkbox disabled with its tooltip; the Hub tag select (fake tags) and "Other image".
- Save: a failed fake `--check` keeps the form with the message; a clash with an endpoint name is refused; a models-only change on a running instance calls `Reload`, and a GPU change asks to restart.
- Image change: `ChangeImage` called with the new tag, and `PrevImage` set; Roll back swaps them.
- Browser check in a sandbox (as for #758): the dialog at desktop and at phone width, adding a starter row, the TP select limited by the GPU count.

## Commit

`feat(server): manage Radiance instances on the Server page (#746)`

## Rollback

Revert the commit. The JSON API of Phase 07 stays, so instances can still be started and stopped. Saved instances are kept.
