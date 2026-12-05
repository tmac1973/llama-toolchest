# Engine tabs on the Server and Models pages — Project Overview

## Problem

The Server and Models pages were laid out for one engine, llama-server. Every other engine was added as one more full-width section at the bottom: Generation backends, llama.cpp forks, Radiance. On a machine with six generation instances, a Radiance instance and a fork, the Radiance and fork sections sit far below the fold, and the llama-server logs and engine notes take the best space on the page even when llama.cpp serves little of the traffic. The Models page has the same shape: chat, embedding and reranking lists first, then generation sets, fork sets and Radiance models one after the other.

The shared cards also still think in llama-server terms. Available Models lists only models the running router knows, so a Radiance or fork model that clients can call does not appear there. Live Performance already records router, fork and Radiance requests, but keys them by model name only, so you cannot tell which engine served a row, and generation jobs record nothing.

## Goals

- The Server page has one tab per enabled engine: llama.cpp (always), Generation, Radiance, one tab per fork in use, and Endpoints. Each tab holds that engine's controls and instances, its logs where the engine has them (llama.cpp, Generation, Radiance, forks), and its engine notes where the engine records them (llama.cpp, Generation).
- Above the tabs, a shared row shows every engine at once: an Engines card (state and model count per engine; a click opens its tab), an Available Models card that lists models from every engine grouped by engine, and the API Endpoint card with the Inventory counts merged into it.
- Live Performance covers every engine in one table with an Engine column: llama.cpp, forks, Radiance and endpoints in tokens per second, generation jobs as a job count and seconds per output (s / image, s / video, s / song, s / upscale).
- The Models page has the GPU map above the tabs and one tab per engine with that engine's models and its "Get … models" link.
- Instance rows (Generation, forks, Radiance) keep one primary button (Stop when running, Start when stopped, Enable when disabled) and move every other action into a ⋯ menu.
- Fork, Radiance and Generation logs show in an inline log panel in their tab, with an instance picker, in place of the per-instance log dialogs.
- The open tab is in the URL hash, so links, reloads and the Help page land on the right tab.
- Help and the docs describe the new layout, and existing Help anchors and the `/server#radiance` link still work.

## Non-goals

- No change to how the proxy routes requests, how instances start or stop, or how models load.
- Autotune, Autoconfigure, flag sets and eviction stay llama.cpp features on the llama.cpp tab; they do not learn other engines.
- No benchmarking of other engines. That is the api-benchmark plan (`plan/api-benchmark/`), run in its own session.
- No new engine-notes events for forks or Radiance. Their tabs get a notes strip only when those engines record events in a later project.
- No change to the Download Models page, Settings, or how engines are turned on.
- No live-traffic recording for generation requests.

## Users & primary flow

The user runs toolchest on one or more GPU machines and uses several engines at once.

1. The user opens the Server page. The shared row shows each engine's state, every served model and the API address. Live Performance shows recent speeds for every engine.
2. The user clicks the Radiance tab (or the Radiance row in the Engines card). The URL becomes `/server#radiance`. The tab shows the Radiance instances, an Add instance button and a log panel for the selected instance.
3. The user opens the ⋯ menu on an instance and picks Logs. The log panel in the same tab switches to that instance.
4. The user reloads the page or follows a link from Help; the same tab opens.
5. The user opens the Models page, sees the GPU map, clicks the Generation tab and creates a new instance from a model set.

An install with only llama.cpp on shows the same layout with a single llama.cpp tab.

## Constraints

- Go server with html/template partials and htmx polling; vendored Pico CSS and plain JS in `web/static`. No new front-end library or build step.
- There is no tab component in the app yet; this project adds one, used by both pages.
- `TestServerPageJS` extracts named functions from `server.html` scripts (`forkFormChanged`, `radianceTPMax`, `markNewEngineNotes`, …); moved functions must keep their names or the test must change with them. `make js-test` runs in CI.
- Live Performance samples live in memory in `benchmark.Store` (`TimingSample`, keyed by `ModelID`). The engine label reuses the target strings the live traffic viewer already uses: `router`, `fork:<id>`, `radiance:<id>`, `endpoint:<id>`, plus a new `gen:<id>`.
- The api-benchmark plan adds a `benchmark.Target` type for job cells. This project must not depend on it landing first. Its phases change the job runner and job form (`internal/benchmark` runner and target files, `internal/api/bench_jobs.go`, the job templates), not `TimingSample`, `captureTimings` or the Live Performance partial, so the two plans touch different code; whichever merges second rebases.
- `{{docsURL}}` links are checked by `TestDocsLinksExist`; every docs heading the app links to keeps an explicit id. Help stays short with "More in the docs" links (CLAUDE.md).
- Polling: hidden tabs must not keep polling their instance lists or keep log streams open.

## Success criteria

- With Generation, Radiance and one fork on, the Server page fits the shared row, Live Performance and the open tab without the other engines' sections below; each engine is one click away.
- Available Models lists a running Radiance model and a running fork instance next to router models, grouped by engine.
- After one chat request to each text engine in use (router model, Radiance model, fork instance) and one image job, Live Performance shows one row per engine and model, each with the right Engine label (llama.cpp, Radiance, the fork's name, Generation).
- `/server#radiance` opens the Radiance tab directly; a reload keeps the tab; `/models#generation` opens the Generation tab.
- An install with only llama.cpp on shows one tab and works as today.
- Only the open tab's lists poll and only its log stream is open (checked in the browser's network panel).
- `go test ./...`, `make js-test`, `go vet` and the docs build pass.
- Field test on asmodean (Radiance, generation instances) passes.

## Decisions

- **Engines card vs. tab bar** → keep both: the Engines card is a summary that also switches tabs.
- **Remembering the open tab** → URL hash (`/server#radiance`); no hash opens the first tab.
- **Live Performance scope** → text engines and generation jobs in one table with an Engine column.
- **Generation speed unit** → seconds per output (s / image, s / video, s / song, s / upscale), successful jobs only; the Requests column shows the job count.
- **External endpoints** → their own tab when at least one endpoint exists; their models show in Available Models and Live Performance.
- **Fork tabs** → one tab per fork that has an instance or a downloaded model set, plus a "+ Fork" control that opens the Add instance form for any curated fork.
- **Single-engine installs** → still show the tab bar with one llama.cpp tab.
- **Instance row actions** → one primary button (Stop when running, Start when stopped, Enable when disabled); every other action the row has today (Restart, Logs, Measure, Lock/Unlock, Disable, Update, Roll back, Edit, Delete) moves into a ⋯ menu, for Generation, fork and Radiance rows.
- **Instance logs** → an inline log panel per tab with an instance picker; the ⋯ menu's Logs item selects the instance in that panel.
- **Tab loading** → every enabled engine's panel is in the page, hidden until chosen; only the open tab polls and only its log stream is open.
- **Engine notes** → a strip in each tab filtered to that engine's events (llama.cpp: router; Generation: gen instances); Review still opens the full list.
