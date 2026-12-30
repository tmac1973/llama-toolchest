# Phase 07 — Start, stop, route and share the GPU

**Depends on:** 02 (engine type), 03 (network), 04 (store, scan), 05 (prepare, specification), 06 (switch) · **Enables:** Phase 08 to 15

## Goal

Strata instances work through the JSON API. They start and stop, hold their GPU, answer requests by model name, stop when idle, wake on a request, and appear in the model lists and the GPU map. The pages come in Phase 08.

## Files touched

- `internal/api/strata_instances.go`, `strata_save.go`, `strata_scan.go` (new), each with a test file.
- `internal/api/server.go` — the engine, its start and stop, and the routes.
- `internal/strata/choose.go` (new), `folder.go`, `image.go` — the build for the chosen files, the checks before a start, and the flavor of an image.
- `internal/api/managed_engine.go`, `managed_save.go`, `managed_list.go` — hooks for an engine with its own save, its own check of the image and one model under a name of its own.
- `internal/api/instance_keys.go`, `available_models.go`, `hf.go` — `upstreamStrata`, and the scan after a download. The label, the routing and the model's entry come from the list of Phase 02.
- `internal/api/whole_gpu_idle.go` — a wait time for each engine.
- `internal/endpoints/probe.go`, `probe_test.go` — a saved answer of Strata.
- `web/apidocs/openapi.yaml`, `docs/api.md`, `docs/gpu/eviction.md`, `docs/gpu/taking-turns.md`.

## Steps

1. **The engine.** Strata is a `managedKind` in the list of Phase 02. So the holds, the reservations, the GPU map, the ports, auto-start, lock, idle stop, wake and the messages of the other engines include it. The line for Strata in `llamaCppBlocked` (`internal/api/eviction.go`) goes, because the list gives the name.
2. **Network.** On a container install, a start makes sure that `llama-toolchest-isolated` exists, without access to the host, and that toolchest's container is on it. On a host install with Podman, it only makes the network. A host install with Docker is refused until Phase 14: "Strata does not run with Docker on a host install yet. Use Podman, or run llama-toolchest in a container."
3. **GPU check.** `CheckGPU` uses `FlavorFor`. It also refuses an image of ours whose flavor is not the GPU's: "The image <…> is for NVIDIA GPUs. GPU <n> needs an image for the Radeon RX 9000 series, whose name ends in -rocm-gfx120x." An image that is not ours is accepted.
4. **Save.** The phases are `image`, `check`, `prepare`, `apply`, then `done` or `failed`:
   - `check` scans the chosen files with the instance's image. A model that cannot start is refused with Strata's reason. Missing required files are refused, with their names and sizes. Missing optional files do not refuse the save.
   - `prepare` runs `Prepare` and passes its lines to the job. No instance stops for it, because a finished prepared folder is never written again.
   - `apply` puts the new folder in place (`Commit`), stores the instance, deletes the old folder (`DropOld`, or `Undo` when the store fails), and restarts the instance when it ran.
   - A change of the name for clients, auto-start or idle stop only is stored at once: no image, no scan, no prepare and no restart. Lock and Unlock are actions and do not restart either. A new ID, another port or another API key needs a restart but no prepare. Every other change goes through all phases, and restarts an instance that runs.
5. **One prepare at a time** for each key of prepared files, with a lock. Two instances of the same new model then prepare it once. An instance takes one save at a time: a second one is refused with 409, because both would write the same `+prepare` folder.
6. **Free space.** When `Prepare` must make a new folder, its `NeedSpace` compares the sizes of `prepared[]` from the scan with the free space of the models folder. The scan names no prepared files for Strata's own builds, but prepare writes some, so toolchest counts 40% of the size of the model file for them. For Compact, 6 GB of 15.3 GB was measured. Phase 12 measures the others. When 5 GB would not be left, the save is refused with both numbers. The check is the one that the downloads use (`checkSpace`).
7. **Start.** The order of checks is the shared one. Before the launch, it checks that each model file still has the size of the scan, that the links are right, and that the prepared folder is there. When the prepared folder is missing, the start says: "The prepared files are missing. Save the instance again to make them."
8. **Routing.** `routeTarget` finds the instance by its model name. Toolchest changes nothing in the request except the key. The name goes through as it is, because Strata answers to any name.
9. **Wake.** `wholeInst` gets a `hold` time. It is 2 minutes for the present engines, and 5 minutes for Strata, because Strata loads the model during the start. After that, the answer is 503 with `Retry-After`, as today.
10. **Model list.** The entry has the name of the instance's model, the context, the image input and `parallel` from the instance, and `meta.strata` with the instance's ID and `meta.gpus`. The live details come from Strata's `/v1/models`, which has one model with its own name, so the entry is matched by instance and not by name. The rules for starting, idle-stopped and user-stopped instances are Basalt's. Available Models does not show them before Phase 08, which gives them a tab.
11. **JSON API** under `/api/strata/instances`: the routes of Basalt without `load`, because the model loads with the start. Also `GET /api/strata/library`, the builds that the scan found, and `POST /api/strata/library/scan`, which scans now. The key is never in an answer.
12. **Library scan.** It runs in the background after the image is there, at the start of toolchest, and when a download ends. One scan runs at a time.
13. **Delete** removes the stopped instance, its folder, and its prepared folder when nothing else uses it. A save that moves an instance to another prepared folder does the same with the old one. `strataPreparedInUse()` gives the folders in use: those that an instance names, and those that a running save has chosen or makes. A save registers its folder before it looks at it (`Claim` of `Prepare`), and gives it back at its end. One lock covers this list and the deletes. The answer has the number of bytes that are free again.
14. **Start of toolchest.** Containers with Strata's label are removed first, also while the switch is off. For each `+prepare` folder, the partial folder that its `new-folder` file names is removed first, and then the folder itself. Other `.new` folders are removed when they are older than a day, because they can belong to another install. `+old` folders are handled as in Phase 05. `strata.Recover` does all of this after the containers are gone.

## Build gate

- `go build ./... && go vet ./...`
- `go test ./internal/strata/ ./internal/endpoints/`
- `make api-test`
- `make docs`

## Test plan

- With a fake engine and a fake Strata server: add, start, chat on the four routes, stop and delete. The server gets the instance's key and not the client's.
- Conflicts in both directions with a busy LLM, a generation backend, a fork, a Radiance instance, a Basalt instance and a second Strata instance.
- Save: a model that Strata does not know, a missing required file, a `.strata` build without its tokenizer files, a missing optional file, a refused option, too little space, and a lost client.
- A save with an image that needs other prepared files, while a second instance runs with the old ones: the second one keeps running, and its files do not change. After the change, the old folder is removed when no instance uses it.
- A host install with Docker is refused, and one with Podman is not.
- Two instances share the prepared files. The delete of one keeps them, and the delete of the other removes them.
- A delete while a save for the same model runs: the folder stays, and the save ends well.
- A folder below `prepared/` that no instance names is never deleted by a delete of an instance.
- A change of the name for clients on a running instance: no restart, and the new name works at once.
- A start waits for a server that answers after some time. A request that wakes an instance waits longer than 2 minutes and is then answered.
- A stop during an answer: the answer is complete.
- A name that another engine uses is refused, in both directions.
- Basalt's and Radiance's tests pass without a change.

## Commit

`feat(strata): run Strata instances and route their models (#1046)`

## Rollback

Turn the switch off first, which stops the containers, then revert. `<data>/config/strata.json`, `<data>/strata/` and `<models>/strata/` can stay. An older version ignores the first two. It can list GGUF files below `<models>/strata/` as its own models.
