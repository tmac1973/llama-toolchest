# Phase 03 — Engine list and the shared top row

**Depends on:** nothing (it is ordered after 01–02 only so Live Performance work lands first) · **Enables:** 04 (Server page tabs are built from the engine list), 07 (Models page tabs use the same list)

## Goal

One Go function decides which engines the pages show, in which order, with what state. The top row of the Server page starts using it: a new Engines card, an Available Models card that lists models from every engine grouped by engine, and an API Endpoint card that also holds the Inventory counts. The Server card (in `server.html`, beside `#dashboard-cards` in the same grid) stays in the top row until phase 04 moves it into the llama.cpp tab, so after this phase the row still has four cards: Server, Available Models, Engines (in the Inventory slot), API Endpoint.

## Files touched

- `internal/api/engine_tabs.go` (new) — `engineTab` type, `(s *Server) engineTabs(ctx) []engineTab` and `(s *Server) moreForks() []forks.Fork`.
- `internal/api/engine_tabs_test.go` (new) — which tabs show and in which order.
- `internal/api/server.go` — `dashboardCardsData` gains `Engines []engineTab` and `Groups []availableModelGroup`; `handleDashboard` fills them; `availableModelRows` keeps its router rows as the llama.cpp group.
- `internal/api/available_models.go` (new) — builds the fork, Radiance, endpoint and Generation groups.
- `web/templates/partials/dashboard_cards.html` — Engines card; grouped Available Models; Inventory merged into API Endpoint.
- `web/templates/layout.html` — styles for the engine status dot and group headings (`.engine-dot`, `.engine-dot.running|.stopped|.partial|.error`).
- `internal/api/dashboard_render_test.go` — updated and extended.
- `docs/guides/server.md` (`#available-models`, `#api-endpoint-and-agent-configs`, new `## Engines { #engines }`), `web/templates/help.html` (`#server`) — describe the three cards.

## Steps

1. `engineTab`:
   ```go
   type engineTab struct {
       ID      string // URL hash and DOM id: "llama", "generation", "radiance", "fork-<forkID>", "endpoints"
       Label   string // "llama.cpp", "Generation", "Radiance", fork display name, "Endpoints"
       State   string // "running", "partial", "stopped", "error"
       Summary string // one line for the Engines card, e.g. "Running 2h36m · router", "2 of 6 running"
       Count   string // tab badge: "1 loaded", "2 / 6", "1 model"
       Models  int    // served model count, for the Engines card (see step 2 per engine)
   }
   ```
2. `engineTabs` order and rules:
   - `llama` — always. State from `s.process`: `running` for `StateRunning` and `StateStarting`, `error` for `StateFailed`, `stopped` otherwise. Count: loaded router models. Models: rows of the llama.cpp Available Models group (chat, embedding and reranking models the running router serves).
   - `generation` — when `s.generationOn()`. State over enabled instances: `stopped` when there are none or none run, `running` when all run, `partial` otherwise. Count: `running / enabled`. Models: running instances.
   - `radiance` — when `s.radianceEnabled()`. Same state rule over Radiance instances. Count: running / total. Models: models of running instances.
   - `fork-<id>` — for each curated fork (in `forks.Curated()` order) when `s.forksOn()` and the fork has at least one instance or at least one downloaded model set (the same data `forkModelsView` uses). Same state rule over that fork's instances (none → `stopped`). Models: running instances.
   - `endpoints` — when the endpoint store holds at least one endpoint. State from each endpoint's last probe: `running` when all succeeded, `partial` when some did, `error` when all probed ones failed, `stopped` when none has been probed yet. Count: endpoint count. Models: model names routed to endpoints.
   The function reads only in-memory state; it does no network calls.
   `moreForks()` returns the curated forks without a tab, in `forks.Curated()` order, or nil when forks are off.
3. Available Models groups, each `availableModelGroup{TabID, Label string; Rows []availableModelRow}`:
   - llama.cpp: today's `Available`, `Embedding` and `Reranking` rows, with their load buttons and kind headings, unchanged.
   - Each fork: one row per running instance, the name clients use (the instance name), State "loaded".
   - Radiance: one row per model of each running instance (`radiance` manager's model list), State "loaded".
   - Endpoints: the model names routed to each endpoint, State empty and no load button (`availableModelRow` gains `NoLoad bool`).
   - Generation: one row per running instance, name and kind ("image", "music", …), State "loaded".
   Groups for engines that serve nothing are left out. "None" shows only when every group is empty.
4. `dashboard_cards.html`: replace the Inventory article with an Engines article: one `<div class="engine-row" data-engine="<ID>">` per engine with dot, label, summary and model count. In this phase the rows are not links (the tabs they will open come in phase 04). Move the builds/models counts and the three links from Inventory to the foot of API Endpoint, under a line "One address for every engine. The model name picks the engine." Available Models renders groups with a heading per group (the llama.cpp heading is shown only when another group exists, so a llama.cpp-only install looks as today).
5. The header of Available Models shows the total number of served models.
6. Docs and Help as listed. Add the explicit `{ #engines }` id.

## Build gate

- `go build ./...`, `go vet ./...`
- `go test ./...`
- `make js-test`
- `make docs`

## Test plan

- `engine_tabs_test.go`: nothing on → only `llama`; Generation on with 6 instances, 2 running → `generation` partial, "2 / 6"; forks on, Avalon with no instance and no downloaded set → no fork tab; Avalon with a downloaded set → `fork-avalon`; one endpoint → `endpoints`; order is llama, generation, radiance, forks, endpoints.
- `dashboard_render_test.go`: llama.cpp-only data renders no group heading and the same rows as before; data with a Radiance group renders its heading and rows; the Engines card has a row with `data-engine="radiance"`; API Endpoint shows the counts.
- Manual on asmodean: with rad-main running, its models appear in Available Models under Radiance.

## Commit

`feat(server): Engines card and Available Models for every engine`

## Rollback

Revert the commit; the top row returns to Server, Available Models (router only), Inventory and API Endpoint. No stored data changes.
