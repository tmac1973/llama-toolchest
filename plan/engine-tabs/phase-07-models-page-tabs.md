# Phase 07 — Models page tabs

**Depends on:** 03 (`engineTabs`, `moreForks`), 04 (tab component `engine-tabs.js`, tab styles, `engine_tab_bar` and `engineTabBar`), 06 (the rewritten instance partials whose links step 5 changes) · **Enables:** 08 (field test)

## Goal

The Models page gets the same tab bar as the Server page. The toolbar (Scan for Models, Upload Model), the GPU Allocation Map and the downloads panel stay above the tabs, because they cover every engine. Each tab holds one engine's models and its "Get … models" link. The open tab is in the URL hash (`/models#generation`).

## Files touched

- `internal/api/server.go` — `handleModelsPage` passes `TabBar: engineTabBar{Page: "models", Tabs: s.engineTabs(ctx), MoreForks: s.moreForks()}`.
- `web/templates/models.html` — tab bar and panels.
- `web/templates/partials/engine_tabs.html` — when `Page == "models"`: badge shows `ModelsCount`, no "+ Fork" button, no Settings link, and a trailing "More forks" tab (`id="more-forks"`, `aria-controls="models-panel-more-forks"`) when `MoreForks` is not empty.
- `web/templates/server.html`, `web/templates/partials/fork_instances.html`, `web/templates/partials/gen_instances.html`, `web/templates/partials/gen_set_form.html` — links to `/models` from a specific engine point at its tab (step 5).
- `internal/api/engine_tabs.go` — `engineTab.ModelsCount string` for the Models page badge: llama.cpp model count, generation set count, Radiance model count, fork downloaded set count, endpoint model count.
- `internal/api/fork_models.go` — `GET /api/forks/models?fork=<id>` lists only that fork's sets; `?fork=` with several ids comma-separated lists those.
- `internal/api/models_page_tabs_test.go` (new) — render tests.
- `web/jstest/models_test.js` — still passes with panels.
- `docs/guides/models.md` (new `## Engine tabs { #engine-tabs }`; existing headings keep their ids), `web/templates/help.html` (`#models`) — tab wording.

## Steps

1. Above the tabs, unchanged: the toolbar, `#gpu-map`, `#downloads-panel`.
2. Tab panels, ids `models-panel-<ID>`, tab ids the same as on the Server page (`llama`, `generation`, `radiance`, `fork-<id>`, `endpoints`):
   - `llama`: `#model-list`, Embedding Models, Reranking Models and helper list, with their existing "Get … models" links; the `<hr>`s between them stay inside the panel.
   - `generation`: the Generation models section with "Get generation models", its dialogs unchanged.
   - `radiance`: the Radiance models section with "Get Radiance models".
   - `fork-<id>`: that fork's sets from `/api/forks/models?fork=<id>`.
   - `endpoints`: the model names each endpoint serves (read-only, from the same data as `/api/endpoints/status`) and an "Edit in Settings" link.
   - `more-forks` (only when `MoreForks` is not empty): label "More forks", the sets of curated forks that have no tab yet, from `/api/forks/models?fork=<ids>`, so a first set can be downloaded. Once a set is downloaded, that fork gets its own tab on the next page load.
3. Lists in hidden panels load once on page load (`hx-trigger="load, modelsChanged from:body"` stays) and are not polled, except `#downloads-panel` which stays above the tabs. No list on this page polls on a timer except the downloads panel, so no trigger filter is needed.
4. `engineTabs.init` runs on the Models page root; `hashchange` and `replaceState` behave as on the Server page.
5. Server-page cross-links that pointed at plain `/models` from a specific engine now point at its tab: `server.html` Generation hint → `/models#generation`; `fork_instances.html` → `/models#fork-<id>`; the hint link at the top of `gen_instances.html` → `/models#generation`; `gen_set_form.html:199` → `/models#generation`.
6. Docs and Help as listed.

## Build gate

- `go build ./...`, `go vet ./...`
- `go test ./...`
- `make js-test`
- `make docs`

## Test plan

- `models_page_tabs_test.go`: llama.cpp-only config renders one tab with the model list, embedding and reranking sections; Generation and Radiance on renders their panels; forks on with Avalon in use and another curated fork unused renders `fork-avalon` and `more-forks`; `/api/forks/models?fork=avalon` lists only Avalon sets.
- `models_test.js` still passes.
- Manual in a browser: `/models#generation` opens Generation; the Server page's Generation hint lands on that tab; downloading the first set of an unused fork from More forks gives it a tab after reload.

## Commit

`feat(models): one tab per engine on the Models page`

## Rollback

Revert the commit; the Models page returns to one long list. The `?fork=` filter is additive. The cross-links revert with it.
