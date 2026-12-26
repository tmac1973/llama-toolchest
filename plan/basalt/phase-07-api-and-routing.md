# Phase 07 — Start, stop, route and share the GPU

**Depends on:** 01 (probe fields), 04 (store), 05 (container and check), 06 (switch) · **Enables:** Phase 08 (Server page), Phase 09 (downloads), Phase 12 (benchmarks), Phase 13 (host install)

## Goal

Basalt instances work through the JSON API. They start and stop, hold their GPU, answer requests by model name, stop when idle, wake on a request, and appear in the model lists and the GPU map. The pages come in Phase 08.

## Files touched

- `internal/api/basalt_instances.go` (new) — start, stop, holds, model list and the JSON API.
- `internal/api/basalt_save.go` (new) — the save: pull, check, store, restart.
- `internal/api/basalt_instances_test.go`, `internal/api/basalt_save_test.go` (new).
- `internal/api/server.go` — `basalt`, `basaltMgr`, `basaltSwitchMu`; startup, shutdown and routes.
- `internal/api/instance_keys.go`, `internal/api/engine_label.go` — `basaltKey`, `upstreamBasalt`, the label.
- `internal/api/radiance_instances.go` — `upstream.Target` and `routeTarget` know Basalt.
- `internal/api/endpoints.go` — `endpointModel.Basalt`, `parallel`, `upstreamModels`, `endpointV1Model`, `proxyUpstream`, `modelNameOwner`.
- `internal/api/fork_instances.go` — `gpuOccupants` and `instancePorts`.
- `internal/api/whole_gpu_idle.go` — `basaltWhole` in `wholeInstances`, and `readyBasalt`.
- `internal/api/gen_vram.go`, `internal/api/gpu_map.go`, `internal/api/sidebar_map.go`, `internal/api/recommend.go`, `internal/api/store_notices.go`, `internal/api/v1models.go` — count Basalt where Radiance is counted.
- `internal/api/llm_room.go` — the refusal text names Basalt.
- `web/apidocs/openapi.yaml`, `docs/api.md`, `docs/gpu/eviction.md`, `docs/gpu/taking-turns.md`.

## Steps

1. **Manager.** `s.basaltMgr` is a `process.Instances`. A start uses `process.StartWith` with `containerrun.New("Basalt", …)`, as `launchAceMusic` does. Health is `GET /health` with `basalt.Ready`, and the limit is 3 minutes without the pull.
2. **Placement.** Use `radiancePlacement`, `PrepareNetwork`, `MountAt` and `NVIDIAAccess`. `AceMusicCDIHint` explains a missing CDI file, so move its text to a shared function that names the engine it is for.
3. **Start.** Same order as `prepareRadianceStart`: switch on, instance exists, not active, placement, port, GPU free with idle LLMs not counted, unload the idle LLMs, GPU free. Refuse a GPU that is not `sm_120`, and refuse a model whose file is missing or still downloading. **Port:** a container install stores 0. On a host install, a port the user gave is used when it is free, and an empty one gets the lowest free port of the generation range through `pickPort`. It is saved with the instance. At a start, a saved port that something else uses refuses the start, and the message names the port and its user.
4. **Hold.** An active or locked instance reserves its whole GPU with `reserveWholeGPU` and the name `<id> (Basalt, whole GPU)`. `gpuOccupants` gets a `skipBasalt` argument beside the other two, so forks and Radiance refuse a GPU that Basalt holds, and the reverse.
5. **Routing.** `routeTarget` asks the endpoints, then Radiance, then Basalt. The upstream carries the instance's key. `readyBasalt` waits for a start or wakes the instance, as `readyRadiance` does. It needs no change in `proxy.go`.
6. **Names.** `modelNameOwner` includes Basalt's models, so a name can belong to one thing only.
7. **Idle stop, wake, lock and contention** come from `wholeInst`: kind `Basalt`, one GPU, and the store's `IdleStopMin` and `Locked`. A Stop by the user is recorded, so a request does not wake it.
8. **Model list.** `basaltModels(ctx)` probes running instances with the existing prober under the key `basalt:<id>`. A starting instance's models are `loading`. An instance that idle stop has stopped and that a request may wake (`wakeable`) has its models listed as `unloaded`, with the details the prober remembers. An instance that the user stopped is left out, as for Radiance. A running server lists context, vision and reasoning about 4 s after its start, also before any model is loaded (tested on 0.11.0), so the details do not wait for a load. A model's entry has `meta.basalt` with the instance ID, and `meta.gpus`. `parallel` is the entry's `max-running` from its JSON, then the instance's, else 1. The requests share no context pool.
9. **JSON API** under `/api/basalt/instances`: list, add, edit, delete, `/{id}/logs`, `/{id}/load?model=`, and the actions `start`, `stop`, `restart`, `lock` and `unlock`. The key is never in an answer. `load` calls `POST /v1/load` in the background and counts as a request in flight. It refuses an instance that is not running, as Radiance's does.
   - **Save.** `runBasaltSave(job, inst, old)` in `basalt_save.go` pulls the image if needed, runs `basalt.Check`, stores the instance, and restarts it when it was running. The job holds its phase (`image`, `check`, `apply`, `done` or `failed`) and its error. Add and edit through JSON run it to the end and answer with the instance, so the request also waits for a pull. Phase 08's dialog runs the same function in the background and shows the phase.
   - **Previous image.** Any save that changes `Image` sets `PrevImage` to the image before it.
   - **Rename.** An edit may change the ID. A running instance is stopped, its folder is renamed, the store is changed with `Rename`, and the instance starts again under the new name. A name that is taken is refused first.
10. **Switch.** Off stops every instance. On starts the auto-start ones. One change at a time, with a mutex, as for Radiance.
11. **Toolchest start and stop.** At start, before any auto-start, remove containers with the label `llama-toolchest.basalt-instance`, also when the switch is off. Then start the auto-start instances through `autoStartInstances`. `Shutdown` calls `basaltMgr.StopAll()` after the forks.
12. **Delete** removes a stopped instance and its folder. The folder belongs to the container's user, which toolchest can remove in every row of Phase 05's table.

## Build gate

- `go build ./... && go vet ./...`
- `go test ./internal/basalt/ ./internal/endpoints/`
- `go test ./internal/api/` in parallel parts
- `make docs`

## Test plan

- With a fake engine and a fake Basalt server: add, start, chat, stop, delete. The request reaches the server with the instance's key and without the client's. One request each on `/v1/chat/completions`, `/v1/completions`, `/v1/responses` and `/v1/messages`.
- Conflicts: a loaded busy LLM, a generation backend, a fork, a Radiance instance and a second Basalt instance each block the start with a message that names them. An idle LLM is unloaded instead.
- While the instance runs, a llama.cpp load and a generation start on that GPU are refused. After the stop they are allowed.
- Idle stop ends the instance, and the next request starts it and is answered. A locked instance stays. An instance stopped by the user is not woken.
- `/v1/models` has the right state, context, vision and efforts. `parallel` follows `max-running`. The models of an instance stopped by idle stop are listed as `unloaded`, and those of one the user stopped are not listed.
- A save that changes the image, a refused check that leaves the store as it was, and a rename of a running and of a stopped instance.
- A name used by a router model, an endpoint or a Radiance model is refused, in both directions.
- A failed start shows the last log lines. A leftover container is removed at startup.
- The existing Radiance, fork and generation tests pass without a change to what they expect, except for the new argument.

## Commit

`feat(basalt): run Basalt instances and route their models (#1010)`

## Rollback

Turn the switch off first, which stops the containers, then revert. `<data>/config/basalt.json` and `<data>/basalt/` can stay. An older version ignores them.
