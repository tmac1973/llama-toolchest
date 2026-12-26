# Phase 05 — Basalt's container and config check

**Depends on:** 02 (the default image, for the live test), 03 (container limits, `Rootless`), 04 (store and config) · **Enables:** Phase 07 (API), Phase 08 (dialog)

## Goal

`internal/basalt` can describe the container of an instance and check a config with the image that will run it. The container is started by the existing `internal/containerrun`, which needs no change.

## Files touched

- `internal/basalt/spec.go` (new) — `Place`, `Spec`, `BaseURL`, `Ready`, `ContainerUser`.
- `internal/basalt/check.go` (new) — `Check`.
- `internal/basalt/spec_test.go`, `internal/basalt/check_test.go`, `internal/basalt/live_test.go` (new).

## Steps

1. `Place` is a `radiance.Placement` with the container's `User` and the owner of the instance folder. `NewPlace(placement)` makes it. The placement gives the network, the mounts (`MountAt`) and the GPU access (`NVIDIAAccess`), so `Check` can mount its temporary folder too.
2. `Spec(inst, place, device)`, where `device` is the GPU's CDI name:
   - Name `llama-toolchest-basalt-<id>`. Labels `llama-toolchest.basalt-instance=<id>` and `llama-toolchest.image=<image>`.
   - `Cmd`: `--api-key-file /data/api_key`. The image's entrypoint already has the config path and `--host 0.0.0.0`.
   - `Env`: `LD_LIBRARY_PATH=/lib/x86_64-linux-gnu:/usr/lib64:/usr/lib`, so the container uses the host's `libcuda` and not the copy in the CUDA base image, which is otherwise found first. The NVIDIA toolkit mounts the driver's libraries at their paths on the host: the first folder on Debian and Ubuntu, the second on Fedora and openSUSE, the third on Arch. Only Ubuntu is tested.
   - `<models>/basalt` at `/models`, read-only. The instance folder at `/data`, writable.
   - `ReadOnlyRootfs`, `Tmpfs` `/tmp`, `CapDrop` `ALL`, `PidsLimit` 2048, `MemlockUnlimited`, `Init`, and `no-new-privileges` in `SecurityOpt`.
   - `NVIDIAAccess` runs last. It adds the CDI device and, where needed, `label=disable`.
   - Container install: join `place.Network`, publish nothing. Host install: publish container port 8080 on `127.0.0.1:<inst.Port>`.
   - `StopTimeout` 30 s. An idle server stopped in 1 s on baphomet.
3. `ContainerUser(rootless, hostInstall bool, uid, gid int)` returns the container's user and the owner for the instance folder:

   | Install | Engine | Container user | Folder owner |
   | --- | --- | --- | --- |
   | Container | any | `1000:1000` | 1000:1000 (toolchest is root there) |
   | Host, toolchest not root | rootful | toolchest's `uid:gid` | unchanged |
   | Host, toolchest not root | rootless | `0:0`, which is the user on the host | unchanged |
   | Host, toolchest is root | any | `1000:1000` | 1000:1000 |

   The image was tested on baphomet as uid 1234 with these limits: it starts, loads a model and writes its folder.
4. `BaseURL(inst, inContainer)`: the container's name and port 8080 on the network, or `127.0.0.1:<Port>`.
5. `Ready(body)` reads `/health`, which answers without a key: ready when `service` or `status` shows Basalt's answer (`status` is `ok`), an error when the body is not JSON. It does not wait for a model, because the server starts with none loaded.
6. `Check(ctx, eng, inst, place, progress)`: pull the image when it is missing, write the config (without the API key) to a temporary folder beside the instance's own, and run `basalt config check /data/basalt_config.json --json` in a throwaway container. `CreateSpec.Entrypoint` (it exists already) replaces the image's entrypoint with `basalt`. The container has the same user and limits, no GPU and `NetworkMode` `none`. It may run for 60 s, and the pull before it does not count. Remove the container and the folder afterwards.
7. Turn the result into messages. `ok: true` gives no error. Otherwise each `{path, message}` becomes one line, and `models[1]` becomes the model's name. Output that is not JSON gives the last 20 log lines.
   The container and the folder have names that no instance can have, so a check never touches another instance.
8. The check does not find a missing model file, so `Check` also tests that each file exists under `<models>/basalt/`. It does this before the pull. A link to a file outside that folder is refused, because the container cannot see its target.
9. The check does not find a KV cache format that the model does not have. The server then starts, and a request for that model gets an error with the formats that the model accepts. The other models of the instance still work (tested with 0.11.0).

## Build gate

- `go build ./... && go vet ./...`
- `go test ./internal/basalt/`

## Test plan

- Golden specs for the four rows of the user table.
- A fake engine: a good check, a refused key (`--bogus-key is not an engine flag` with the model's name), text that is not JSON, a timeout, and a failed pull. The throwaway container and folder are gone in every case.
- Live test on baphomet (build tag `live`): `Spec` through `containerrun.Runner` starts the Qwen4 pack, `/health` answers, a chat request loads the model and gets an answer, Stop leaves no container and frees the VRAM.
- The process maps in the live test show the host's `libcuda`, not the one under `/usr/local/cuda-*/compat`.
- Done on 2026-12-25 on baphomet, as a host install and as a container install with its data in a volume: ready after 2 s, first answer with the load after 11 s, stop in under 2 s, VRAM free again. The config check also passed on rootless Podman 6.2.1. Basalt on a GPU with rootless Podman is not tested, because baphomet has only Docker.

## Commit

`feat(basalt): describe Basalt's container and check its config (#1010)`

## Rollback

Revert the commit. Nothing calls it yet. A container left from a live test can be removed with `docker rm -f llama-toolchest-basalt-<id>`.
