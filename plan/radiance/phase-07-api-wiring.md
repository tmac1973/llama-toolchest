# Phase 07 — API wiring: GPU holds, routing, model lists, startup

**Depends on:** 01 (switch), 02 (GPU IDs, through the manager), 03 (socket discovery), 05 (store), 06 (manager) · **Enables:** Phase 08 (UI), Phase 10 (field test), Phase 12 (media routes)

## Goal

Connect the manager to the rest of toolchest, with no UI yet. Instances can be added, started and stopped through a JSON API, for tests and for Phase 10's first checks. A running Radiance instance holds its GPUs against the router, generation and fork instances. Its model names route to it through the same path as external endpoints. Its models show in `/v1/models`, `loaded-models` and Live Performance. Toolchest adopts or auto-starts instances when it starts, and stops them when the switch goes off.

## Files touched

- `internal/api/server.go` — fields `radiance *radiance.Store`, `radianceErr error`, `radianceMgr *radiance.Manager`, `engine *containerapi.Client`, `engineErr error`; load at startup; JSON routes under `/api/radiance/instances`.
- `internal/api/radiance_instances.go` (new) — placement, start/stop handlers (JSON), GPU and port checks, startup adopt and auto-start, switch-off.
- `internal/api/fork_instances.go` — `gpuOccupants` lists Radiance instances. `instancePorts` includes a Radiance instance's port when it has one (host installs, Phase 11).
- `internal/api/radiance_instances.go` — `radianceVRAM(out, exclude)`: a starting or running instance reserves each of its GPUs whole.
- `internal/api/gen_vram.go` — `genVRAM` calls `radianceVRAM` right after `forkVRAM`. Router loads and generation placement read `genVRAM`, as they do for fork instances, so they need no change of their own. A test (below) proves the router path refuses a load on a held GPU.
- `internal/api/endpoints.go` — `routeTarget(model)` returns either an endpoint or a Radiance instance as one `upstream{ID, Kind, BaseURL, APIKey}`. `serveEndpoint` becomes `serveUpstream`. Probing and the model lists handle both kinds.
- `internal/api/endpoints_ui.go` — `endpointNameClash` also checks Radiance model names.
- `internal/api/proxy.go` — uses `routeTarget`.
- `internal/api/v1models.go`, `internal/api/service.go` — list Radiance models (through the shared prober).
- `internal/api/settings.go` — switching Radiance off calls `radianceMgr.StopAll()`.
- `internal/api/radiance_instances_test.go` (new).
- `docs/guides/radiance.md` — routing, GPU holds, the model list.

## Steps

1. **Load.** At startup: `radiance.Load(dataDir)` (error kept in `radianceErr` like `forksErr`). Then `containerapi.Discover()`; on success `engine = containerapi.New(path)` and `Version()`; the error goes to `engineErr`. `radianceMgr = radiance.NewManager(engine)`.
2. **Placement.** `s.radiancePlacement()`: if `containerapi.Self` reports a container whose `NetworkMode` is `host`, refuse with "Radiance instances need the llama-toolchest container on a bridge network, not the host network." If it reports any other container, mode `container` with `PlanMounts`, and `PrepareNetwork` with toolchest's container name. If not, Phase 11 adds host mode; until then the placement error is "Radiance instances on a host install come in a later release; use an external endpoint." Placement errors are shown wherever a start is refused.
3. **Port.** On a container install an instance has no host port (`Port` 0; Radiance listens on 8000 in its own container). `instancePorts` lists Radiance ports that are set, so Phase 11's host-install ports are already respected by generation and fork instances.
4. **GPU holds.**
   - `gpuOccupants(gpu, skip)` adds `<id> (Radiance)` for every instance that is active (`starting`/`running`) on that GPU.
   - `startForkInstance` and generation starts already refuse a busy GPU through `gpuOccupants`.
   - `startRadianceInstance` refuses when any of its GPUs has occupants (router models, generation instances that hold, fork instances, other Radiance instances), with the same message format as forks.
   - `radianceVRAM(out, exclude)` adds a whole-GPU reservation (`VRAMTotalMiB`) for each GPU of an active instance. It is called next to `forkVRAM` in `genVRAM`, so router loads and generation placement see the GPU as full.
5. **Routing.** `routeTarget(model)` checks the enabled endpoints first, then (while `radianceOn()`) the Radiance store's `ModelOwner`. For a Radiance owner: an instance that is not `running` answers 503. Its body says "Radiance instance <id> is loading. Try again in a few minutes." (with `Retry-After: 30`) or "… is not running. Start it on the Server page.", as fork instances do. A running instance's `upstream` has `BaseURL` from `Placement.BaseURL(inst)` (`http://llama-toolchest-radiance-<id>:8000`) and the instance's key. The proxy order is fork instance → `routeTarget` → router. The traffic viewer target is `radiance:<id>` (endpoints stay `endpoint:<id>`).
6. **Model lists.** `endpointModels` becomes `upstreamModels`: it iterates the endpoints and the running Radiance instances, through the same `endpoints.Prober` (keyed `radiance:<id>`). `/v1/models` entries for Radiance have `owned_by: "radiance:<id>"`, `meta.radiance: <id>`, `meta.gpus`, and the same `meta.state` and context fields. `loaded-models` adds them the same way. An instance that is starting is listed with status `loading` for all its model names, as a starting fork is.
7. **Name clashes.** One function `modelNameOwner(name, skip)` reports router model, default name, fork instance, generation instance, endpoint name or Radiance model. Endpoint saves (step 1 code) and Radiance saves (Phase 08) both call it.
8. **JSON API** (for tests and scripts; the UI comes in Phase 08): `GET /api/radiance/instances` (list with status, no keys); `POST /api/radiance/instances` and `PUT /api/radiance/instances/{id}` with a JSON `Instance` body (validated by the store and by the name, port and GPU checks; no `--check` yet, which Phase 08 adds); `DELETE /api/radiance/instances/{id}` (refused while it runs); `POST /api/radiance/instances/{id}/start|stop|restart`. Each answers 409 with the reason when the switch is off, the engine is missing, or a GPU is busy.
9. **Startup.** After the router and the fork auto-start (same place as `autoStartForkInstances`): if `radianceOn()` and the engine is reachable, run `PrepareNetwork`, then `Adopt`, then start every `AutoStart` instance that is not running and whose GPUs are free. A failure is logged and shown in the instance's status. It does not stop toolchest.
10. **Switch off and shutdown.** Saving `radiance_enabled=false` runs `StopAll` in the background, as the forks switch does. Toolchest's own shutdown (SIGTERM, a container restart, a binary swap) leaves Radiance containers running on purpose. Step 9's `Adopt` takes them back at the next start, with their models still loaded, or removes them when they no longer match.
11. **Eviction.** Nothing new: `HoldsVRAMOutsideRouter` already includes Radiance (Phase 01).

## Build gate

- `go build ./... && go vet ./...`
- `go test ./internal/api/ ./internal/radiance/ ./internal/endpoints/`
- `make js-test`
- `make docs`

## Test plan

- With a fake engine and a fake Radiance HTTP server (like `fakeEndpoint` in `endpoints_test.go`):
  - start via the JSON API → `running`; a chat request for its model name goes to the fake with the instance's key; timings show under the model name.
  - while it runs, `gpuOccupants(0, …)` lists it; a fork instance and a generation instance on GPU 0 are refused; `genVRAM` shows GPU 0 as full; a router load planned on GPU 0 is refused (existing fit check path).
  - after stop, all of the above are allowed again.
  - a request while `starting` → 503 with `Retry-After`; while stopped → 503 "not running".
  - `/v1/models` lists the model with `owned_by: radiance:<id>`; `loaded-models` has it with capabilities.
  - name clash: an endpoint save with a Radiance model name is refused, and the other way round.
  - startup: a fake engine with one matching container → adopted, no create call; an `AutoStart` instance not running → started.
  - switch off → `StopAll` called.
- Placement on a host install (no container) → the start is refused with the "later release" message.
- Placement in a toolchest container with `NetworkMode host` → refused with the bridge-network message.
- Startup with a fake engine → `llama-toolchest-radiance` is created and toolchest's container is connected to it.

## Commit

`feat(api): hold GPUs for and route requests to Radiance instances (#746)`

## Rollback

Revert the commit. Instances in `radiance.json` stay but are not run. Containers already started keep running until removed by hand (`podman rm -f llama-toolchest-radiance-<id>`); the GPU holds disappear with the revert, so stop instances first.
