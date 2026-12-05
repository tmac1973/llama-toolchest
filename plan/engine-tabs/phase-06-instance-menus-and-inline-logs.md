# Phase 06 — Instance action menus and inline logs

**Depends on:** 04 (engine tab panels, `engine-tab-shown`, `engineTabs.isOpen`, `LiveStream.setActive`) · **Enables:** 08 (field test)

## Goal

Generation, fork and Radiance instance rows become short. Each row keeps one primary button: Stop when running, Start when stopped (with today's measure-first variants), Enable when disabled. Every other action moves into a ⋯ menu: Restart, Logs, Measure, Lock or Unlock, Disable, Update, Roll back, Edit, Delete, as each engine has them today. Each of these tabs gets an inline log panel under its instance list, with an instance picker, in place of the per-instance log dialogs. The menu's Logs item selects that instance in the panel and scrolls it into view.

## Files touched

- `web/templates/partials/instance_menu.html` (new) — `instance_menu_open` / `instance_menu_close` templates: a Pico `<details class="dropdown">` with a `⋯` `<summary aria-label="More actions for <name>">` and a `<ul>` of menu items.
- `web/templates/partials/gen_instances.html` — primary button + menu; menu items are today's buttons as `<li><button>` with the same `hx-*` and `onclick` attributes and titles.
- `web/templates/partials/fork_instances.html` — same pattern.
- `web/templates/partials/radiance_instances.html` — same pattern (Update and Roll back move into the menu).
- `web/templates/partials/instance_log_panel.html` (new) — `instance_log_panel` template: heading, instance `<select>`, the existing `.log-panel` markup (Live tail, Copy, Clear).
- `web/static/instance-logs.js` (new) — `instanceLogs.attach(panel, urlFor)`, `instanceLogs.show(engine, id)`, and the menu close handlers.
- `web/templates/server.html` — one log panel at the end of the Generation, Radiance and each fork panel; remove `#gen-log-dialog`, `#fork-log-dialog`, `#radiance-log-dialog`; `openGenLog`, `openForkLog`, `openRadianceLog` keep their names and now call `instanceLogs.show` on their tab's panel.
- `web/templates/layout.html` — load `instance-logs.js`; menu styles (right-aligned list, danger colour for Delete).
- `web/jstest/instance_logs_test.js` (new), `internal/api/js_instance_logs_test.go` (new).
- `internal/api/fork_instances_ui_test.go`, `internal/api/gen_dashboard_test.go` and the Radiance UI tests — updated for the menu markup.
- `docs/guides/generation.md`, `docs/guides/forks.md`, `docs/guides/radiance.md`, `docs/guides/server.md` (`#server-logs`), `web/templates/help.html` (`#generation`, `#forks`, `#radiance`) — "open the ⋯ menu", logs under the list.

## Steps

1. Menu template: `<details class="dropdown instance-menu"><summary role="button" class="outline secondary" aria-label="More actions for {{.Name}}">⋯</summary><ul dir="rtl">` … `</ul></details>`. Each item is a `<li>` holding a `<button type="button" class="menu-item">` with the existing attributes. Delete items get the class `danger`. A delegated `click` listener in `instance-logs.js` closes the `<details>` when any `.menu-item` inside it is clicked (htmx and `onclick` items alike), a document click outside an open `.instance-menu` closes it, and Escape closes the open menu and returns focus to its summary.
2. Primary button rules: running or starting → Stop; stopped and enabled → today's Start variant (direct, or a measure-first dialog); disabled → Enable as the primary button. Everything else that the row offers today goes in the menu in this order: Restart, Logs, Measure, Lock/Unlock, Disable/Enable (when not primary), Update, Roll back, Edit, Delete. Items that today's row hides in a state stay hidden in that state.
3. Gen rows keep their "Change ›" details for reservation info; only the action cell changes. Each instance `<tr>` (or row element) in the three partials gains `data-engine` (`generation`, `fork` or `radiance`), `data-instance-id="{{.ID}}"` and `data-instance-name="{{.Name}}"` (Radiance and fork rows use the instance id as the name when they have no separate name).
4. Log panel: `instanceLogs.attach(panel, urlFor)` fills the `<select>` from the instance rows in the same tab (each row carries `data-instance-id` and `data-instance-name`), re-fills it after each list swap, and keeps the current choice when it still exists. Choosing an instance closes the old `LiveStream` and opens `new LiveStream(urlFor(id))`, clearing the lines first. The stream is `setActive(engineTabs.isOpen(<tab id>))` and is updated on each `engine-tab-shown` event. With no instances, the panel shows "No instances yet." With instances but no choice, it picks the first running one, else the first.
5. URLs: Generation `/api/gen/instances/{id}/logs`, fork `/api/forks/instances/{id}/logs`, Radiance `/api/radiance/instances/{id}/logs` (all existing).
6. `openGenLog(id, name)`, `openForkLog(id)`, `openRadianceLog(id)` call `instanceLogs.show(engine, id)`. It finds the row `[data-instance-id="<id>"][data-engine="<engine>"]` (each function passes its own engine: `generation`, `fork`, `radiance`), takes the log panel inside that row's `[role=tabpanel]` (so a fork instance finds its own fork's panel), selects the instance there and scrolls the panel into view. Their names stay because templates and `TestServerPageJS` refer to them.
7. Remove the three log dialogs and their JS.

## Build gate

- `go build ./...`, `go vet ./...`
- `go test ./...`
- `make js-test`
- `make docs`

## Test plan

- `instance_logs_test.js`: attach with three rows fills three options and picks the running one; a list swap that removes the chosen instance falls back to the first; `show(engine, id)` switches the stream URL of the panel in the row's own tab panel; a hidden tab keeps the stream closed.
- Render tests: a running gen instance row has one Stop button and a menu with Restart, Logs, Edit absent (running), Delete absent (running); a stopped Radiance row with a previous image has Roll back in the menu; a disabled gen row shows Enable as primary.
- Manual in a browser: the menu opens and closes with mouse and keyboard (Enter on summary, Tab through items, Escape); Logs in the menu shows that instance's log under the list; switching to another tab closes the stream (network panel).

## Commit

`feat(server): action menus and inline logs for engine instances`

## Rollback

Revert the commit; rows get their full button sets back and the log dialogs return. Phases 01–05 do not depend on this phase.
