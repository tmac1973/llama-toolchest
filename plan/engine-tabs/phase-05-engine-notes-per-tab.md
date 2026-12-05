# Phase 05 — Engine notes strip per tab

**Depends on:** 04 (tab panels, `engine-tab-shown`, `engineTabs.isOpen`) · **Enables:** 08 (field test)

## Goal

The Engine notes strip shows only the open engine's events. The llama.cpp tab's strip counts llama-server loads, crashes and router restarts; the Generation tab gets its own strip that counts generation instance events. The Review dialog opens with the same engine pre-filtered and has a filter to show all engines. Forks, Radiance and Endpoints have no strip, because they record no engine-notes events (a non-goal of this project).

## Files touched

- `internal/enginenotes/summary.go` — `Summary` gains a variadic `sources ...string` filter (step 1).
- `internal/enginenotes/summary_test.go` — filter tests.
- `internal/api/engine_notes.go` — `notesSummary(period, engine string)`; `engineSources(engine)` maps `"llama"` → `{SourceLlamaServer}`, `"generation"` → `{SourceSDServer, SourceAceServer}`, `""` → all.
- `internal/api/engine_notes_view.go` — `handleEngineNotesStrip` and the Review handlers read `?engine=`; the strip text names the engine scope only when filtered ("llama.cpp — 6 loads in the last 24 h, no crashes").
- `web/templates/partials/engine_notes.html` — Review dialog gets an engine select (All engines, llama.cpp, Generation; Generation only when on) that re-requests the body.
- `web/templates/server.html` — llama.cpp panel strip uses `?engine=llama`; Generation panel gains a strip with `?engine=generation` above `#gen-instances`; both strips poll only while their tab is open (`[engineTabs.isOpen('…')]`) and refresh on `engine-tab-shown`; Review buttons open the dialog with that engine.
- `internal/api/engine_notes_view_test.go` — strip and body filter tests.
- `web/jstest/server_page_test.js` — `markNewEngineNotes` and `localEngineNotesTimes` keep working when two strips exist (each strip's root is passed in).
- `docs/guides/server.md` (`#engine-notes`), `docs/guides/generation.md`, `web/templates/help.html` (`#engine-notes`) — per-tab strips and the Review filter.

## Steps

1. `enginenotes.Summary(window, open, resolve)` gains a variadic `sources ...string`; when given, events and model rows with other sources are dropped before counting. Existing callers pass nothing and get all engines, so downloads and deletes are unchanged.
2. `notesSummary(period, engine)` passes `engineSources(engine)`. An unknown engine answers 400 in the handlers.
3. Strip: `GET /api/service/notes/strip?engine=llama|generation`. Review body: `GET /api/service/notes?period=…&engine=…`. Download and delete stay unfiltered.
4. `server.html`: each strip has its own element id (`engine-notes-llama`, `engine-notes-generation`) and the class `engine-notes-strip`. `markNewEngineNotes(strip)` takes the strip element instead of looking up `#engine-notes`, and keeps the last signature per strip in `strip.dataset.lastSig` in place of the global `lastEngineNotesSig`, so one strip's change does not pulse the other. The `htmx:afterSwap` listener calls it for any target with the class `engine-notes-strip`.
5. The Review dialog's engine select defaults to the engine of the strip that opened it.

## Build gate

- `go build ./...`, `go vet ./...`
- `go test ./...`
- `make js-test`
- `make docs`

## Test plan

- Unit: a store with two llama-server loads and one sd-server crash gives the llama filter 2 loads and 0 crashes, the generation filter 0 loads and 1 crash, no filter both.
- Handler: `?engine=bogus` answers 400; `?engine=generation` strip text says "Generation".
- `server_page_test.js`: `markNewEngineNotes` on two strips keeps a signature per strip; a change in one strip pulses only that strip; a quiet strip never pulses.
- Manual on asmodean: start and stop a generation instance; its events show in the Generation strip and not in the llama.cpp strip.

## Commit

`feat(engine-notes): show each engine's notes on its own tab`

## Rollback

Revert the commit; the single unfiltered strip returns to the llama.cpp tab. Nothing is stored, so nothing needs cleaning up.
