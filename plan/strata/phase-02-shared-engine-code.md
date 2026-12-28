# Phase 02 — Move the common part of Basalt to shared code

**Depends on:** 01 (the decision to continue) · **Enables:** Phase 04, 05, 07, 08 and 11, which use this code for Strata

## Goal

The parts of Basalt that a second engine also needs are in shared code. Basalt uses that code and behaves as before. Users see no change. Radiance keeps its own code.

## Files touched

- `internal/managed/` (new) — `place.go`, `folder.go`, `version.go` and their tests.
- `internal/basalt/spec.go`, `config.go`, `image.go` — call `internal/managed`.
- `internal/api/managed_engine.go` (new) — the engine type, holds, start, stop, auto-start and switch.
- `internal/api/managed_save.go` (new) — the save job and its steps.
- `internal/api/managed_ui.go` (new) — the parts of the page data that do not depend on the engine.
- `internal/api/managed_engine_test.go` (new) — the shared code with a small fake engine.
- `internal/api/basalt_instances.go`, `basalt_save.go`, `basalt_ui.go`, `basalt_update.go`, `basalt_settings.go` — keep only what is Basalt's.
- `internal/api/whole_gpu_idle.go`, `gen_vram.go`, `gpu_map.go`, `sidebar_map.go`, `recommend.go`, `store_notices.go`, `v1models.go`, `llm_room.go`, `eviction.go`, `engine_label.go`, `endpoints.go`, `fork_instances.go`, `radiance_instances.go`, `server.go` — ask the list of managed engines where they name Basalt.

## Steps

1. **`internal/managed`** gets, from `internal/basalt`:
   - `Place`, `NewPlace` and `ContainerUser`: where a container runs, its user, and the owner of its folder.
   - `LimitedSpec`: the container limits.
   - `Dir`, `RemoveDir`, `MoveDir` and `WriteFolder`: the folder of an instance, for a named engine.
   - `Versions` and `NewerVersion`: version tags, with an optional suffix such as `-cuda13`. Basalt passes no suffix.

   `internal/basalt` keeps its exported names, and they call the new functions.
2. **The engine type.** `managedEngine[I]` in `internal/api` holds the store, the `process.Instances`, the locks, the save jobs and the version cache of one engine. A `managedKind[I]` tells it what differs:
   - The name, the key prefix, the switch in the config and the container labels.
   - `View(I)`: ID, GPUs, image, previous image, API key, port, auto-start, idle stop, lock and model names. **GPUs is a list** from the start, because Phase 15 needs it. Basalt's list has one entry.
   - `CheckGPU`, `CheckStart`, `Prepare` (the work between the image pull and the store), `Spec`, `HealthReady`, the time limits and `NeedsRestart`.
3. **The shared parts** are: status and active state, GPU holds and their names, reservations, GPU map entries, ports, the order of checks at a start, the launch, the exit log, auto-start, the switch, wake and idle stop, the save with its phases, the rename, the update and the roll back, and the settings card.
4. **The list.** `s.managedEngines()` returns the engines as an interface without type parameters. The files that name Basalt in a loop or a sum use this list. So a new engine is in all of them when it is in the list. A new function `gpuHolders(gpu, skipKey, skipIdleLLMs)` takes one key, such as `basalt:<id>`. `gpuOccupants` keeps its five arguments, because the tests of Basalt, Radiance and the forks call it, and it calls `gpuHolders`.
5. **What stays Basalt's:** the config and its check, the model entries, the pack files, the list of tested packs, the form and the memory figures.
6. The tests of Basalt do not change. Every name of the package that they use stays, such as `basaltOn`, `basaltMgr`, `initBasalt`, `basaltTags`, `basaltVersions`, `basaltStatus` and the fields of `testBasalt`. Where the code behind a name moves, the name becomes a short call to the shared code.
7. Move in small commits: first `internal/managed`, then the holds and lists, then start and stop, then the save, then the page parts. Each commit passes all tests.

## Build gate

- `go build ./... && go vet ./...`
- `go test ./internal/managed/ ./internal/basalt/ ./internal/containerrun/ ./internal/instancestore/`
- `make api-test`
- `make js-test`

## Test plan

- No file `internal/api/basalt_*_test.go` and no file `internal/basalt/*_test.go` has a change in the diff.
- A test compares the container specification of a Basalt instance with one that was saved before this phase, for a container install and for a host install.
- The fake engine with two GPUs: a start is refused when one of them is held, and both are free after the stop.
- On baphomet, with the user's agreement: start, chat, update dialog, idle stop, wake, and stop of a Basalt instance.

## Commit

`refactor(engines): share the code that runs Basalt instances (#1046)`

## Rollback

Revert the pull request. The files on disk have the same format before and after.
