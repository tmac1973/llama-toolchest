# Phase 04 — Tab component and Server page tabs

**Depends on:** 03 (`engineTabs`, the Engines card) · **Enables:** 05 (per-tab engine notes), 06 (instance rows and inline logs inside tabs), 07 (Models page uses the tab component), 08 (field test)

## Goal

The app gets one small tab component, and the Server page uses it. Below the shared row and Live Performance, a tab bar shows one tab per entry of `engineTabs`. The llama.cpp tab holds the Server card (moved out of the top row), Engine notes and Server logs. Generation, Radiance, each fork in use and Endpoints get their own panels with today's content. The open tab is in the URL hash. Only the open tab's lists poll and only its log stream is open. An install with only llama.cpp on shows one tab. Instance rows and log dialogs are unchanged in this phase (phase 06 changes them).

## Files touched

- `web/static/engine-tabs.js` (new) — the tab component.
- `web/static/live-stream.js` — `setActive(bool)` so a stream can close while its tab is hidden.
- `web/templates/layout.html` — load `engine-tabs.js`; tab styles (`.engine-tabs`, `[role=tab]`, `[role=tabpanel]`), matching the mockup: underline bar, selected tab joined to its panel, status dot and count badge.
- `web/templates/partials/engine_tabs.html` (new) — `engine_tab_bar` template, data `engineTabBar{Page string; Tabs []engineTab; MoreForks []forks.Fork}`: the tablist, plus the "+ Fork" control when `Page == "server"` and `MoreForks` is not empty.
- `web/templates/partials/dashboard_cards.html` — the Engines card rows become `<a href="#<ID>">` links that select the tab.
- `web/templates/server.html` — restructure into the shared row, Live Performance and the tab panels.
- `internal/api/server.go` — `handleServerPage` passes `TabBar: engineTabBar{Page: "server", Tabs: s.engineTabs(ctx), MoreForks: s.moreForks()}`; the Server card `<article class="server-card">` (today in `server.html` beside `#dashboard-cards`) moves into the llama.cpp panel, so the top grid holds only `#dashboard-cards`; new route `GET /api/engine-tabs` returns the tab bar partial (polled every 10 s so dots and counts stay current).
- `internal/api/fork_instances.go` — `GET /api/forks/instances?fork=<id>` lists only that fork's instances (no parameter: all, as today); the create handler's response sets `HX-Trigger: {"forkInstancesChanged": {"fork": "<forkID>"}}`.
- `internal/api/fork_instances_ui.go` — `handleForkInstanceForm` accepts `?fork=<id>` and preselects it.
- `internal/api/endpoints_ui.go`, `web/templates/partials/endpoints_status.html` (new) — `GET /api/endpoints/status`: read-only list (name, URL, models, last probe) with an "Edit in Settings" link to `/settings#endpoints`.
- `web/jstest/engine_tabs_test.js` (new), `internal/api/js_engine_tabs_test.go` (new) — component tests.
- `web/jstest/live_stream_test.js` — `setActive` tests.
- `internal/api/js_server_test.go`, `web/jstest/server_page_test.js` — keep passing; functions keep their names.
- `internal/api/engine_tabs_ui_test.go` (new) — page render tests.
- `docs/guides/server.md` (new `## Engine tabs { #engine-tabs }`; `#server-card`, `#server-logs`, `#engine-notes` say they are on the llama.cpp tab), `docs/guides/radiance.md` (`#instances`: "the Radiance tab"), `docs/guides/forks.md`, `docs/guides/generation.md`, `docs/guides/endpoints.md`, `web/templates/help.html` (`#server`, `#generation`, `#forks`, `#endpoints`, `#radiance`) — tab wording.

## Steps

1. `engine-tabs.js` exposes `window.engineTabs` with:
   - `init(root)` — finds `[role=tablist]` inside `root` and the panels named by each tab's `aria-controls`. Picks the tab whose id matches `location.hash` (without `#`), else the first tab. Shows that panel (`hidden` off), hides the others, sets `aria-selected` and `tabindex` (0 on the selected tab, -1 on the others).
   - Click and keyboard: Left/Right/Home/End move focus and select (WAI-ARIA tabs pattern, automatic activation).
   - On select: `history.replaceState(null, '', '#' + id)`; dispatch `engine-tab-shown` (bubbles) on the panel; `hashchange` selects the matching tab, so `/server#radiance` links within the page work.
   - `isOpen(id)` — true when that tab is selected; used in htmx trigger filters.
   - Re-rendering the tab bar (step 6) keeps the selected tab: `init` is re-run on `htmx:afterSwap` of the tab bar and keeps the current selection when its id still exists, else falls back to the first tab.
2. `live-stream.js`: `LiveStream.prototype.setActive(active)` stores `this._active` (default true) and calls `_sync`; `_sync` disconnects when `document.hidden || this._active === false`.
3. `server.html` layout, top to bottom:
   - Store notices (unchanged).
   - `#dashboard-cards` (Engines, Available Models, API Endpoint).
   - Live Performance (unchanged position and polling).
   - `<section class="engine-tabs" id="engine-tabs-root">`: `#engine-tab-bar` (`hx-get="/api/engine-tabs"`, `hx-trigger="every 10s"`, first render inline from `.TabBar`), then one `<div role="tabpanel" id="panel-<ID>" aria-labelledby="<ID>" hidden>` per engine.
4. Panel content:
   - `llama`: the Server card (status, build picker, eviction line, Start/Stop/Restart) beside the Engine notes strip, then the Server logs panel. Server logs' `LiveStream` gets `setActive(engineTabs.isOpen('llama'))` on load and on every `engine-tab-shown` event on the root.
   - `generation`: today's Generation backends article content (`#gen-instances` and the hint line). Its trigger becomes `load, every 5s [!genInstancesBusy() && engineTabs.isOpen('generation')], genInstancesChanged from:body, engine-tab-shown from:#panel-generation`.
   - `radiance`: today's Radiance article content with its Add instance button; trigger gains `[engineTabs.isOpen('radiance')]` and `engine-tab-shown from:#panel-radiance`. The panel's wrapper is the old `<article id="radiance">`'s replacement; the id `radiance` moves to the tab button, so `/server#radiance` opens the tab.
   - `fork-<id>`: the fork's instances from `/api/forks/instances?fork=<id>` with an Add instance button that opens the form with `?fork=<id>`; same trigger pattern; the "Autotune, Autoconfigure and benchmarks do not cover fork instances" line stays.
   - `endpoints`: `/api/endpoints/status`, loaded on `engine-tab-shown` and every 30 s while open.
   - All dialogs (`#fork-form-dialog`, `#radiance-form-dialog`, gen dialogs, log dialogs, traffic dialog) stay at the end of `server.html`, outside the panels, unchanged.
5. "+ Fork" control: when `MoreForks` is not empty, the tab bar ends with a `+ Fork` button. It opens `#fork-form-dialog` with the form from `/api/forks/instances/form` (no preselect, every curated fork offered, as the Decision says). Forks that already have a tab also have their own Add instance button in their panel; the "+ Fork" button is shown only while some curated fork has no tab. The create handler's response sets `HX-Trigger: {"forkInstancesChanged": {"fork": "<forkID>"}}`. A listener on `forkInstancesChanged` with a `fork` in its detail first sets `history.replaceState(null, '', '#fork-<forkID>')`, then requests `#engine-tab-bar`; that response answers `HX-Refresh: true` (step 6) and the reload opens the new tab from the hash.
6. `/api/engine-tabs` renders `engine_tab_bar` with `Page: "server"`, `s.engineTabs` and `s.moreForks()`. When the set of tab ids changes (an engine was turned on, a fork gained its first instance), the response carries `HX-Refresh: true` so the page reloads with the new panels; when only states and counts change, it swaps the bar in place. The handler compares against the ids sent by the page in the `HX-Current-Tabs` request header (set by `hx-headers` from the rendered ids).
7. `engine_tab_bar` markup: `<div role="tablist" aria-label="Engines">`, each tab a `<button role="tab" id="<ID>" aria-controls="panel-<ID>">` with `.engine-dot`, label and count badge, and a trailing "Turn engines on or off in Settings" link.
8. Docs and Help: explain the tab bar and that each engine's controls and logs live on its tab; every Help anchor stays (they describe tabs now); the `/server#radiance` link in Help keeps working.

## Build gate

- `go build ./...`, `go vet ./...`
- `go test ./...`
- `make js-test`
- `make docs`

## Test plan

- `engine_tabs_test.js` (jsdom-style helpers in `web/jstest/dom.js`): hash `#radiance` selects Radiance; no hash selects the first; Right arrow from the last wraps to the first; selecting sets the hash and fires `engine-tab-shown` on the panel; re-init after a swap keeps the selection; a missing id falls back to the first tab.
- `live_stream_test.js`: `setActive(false)` closes the native stream; `setActive(true)` opens a new one; a hidden document stays closed whatever `setActive` says.
- `engine_tabs_ui_test.go`: llama.cpp-only config renders one tab and the Server card inside `panel-llama`; Generation, Radiance and forks on renders their panels; `/api/forks/instances?fork=avalon` lists only Avalon instances; `/api/engine-tabs` with a stale `HX-Current-Tabs` header answers `HX-Refresh: true`.
- `TestServerPageJS` still passes.
- Manual in a browser: switching tabs changes the hash; reload keeps the tab; the network panel shows `/api/gen/instances` polling only while Generation is open and `/api/service/logs` closed while another tab is open.

## Commit

`feat(server): one tab per engine on the Server page`

## Rollback

Revert the commit. Phases 01–03 stay valid: the top row then shows the Engines card and the Server card again, and the engine sections return to the bottom of the page. The `?fork=` parameter and `/api/endpoints/status` are additive and can stay or go with the revert.
