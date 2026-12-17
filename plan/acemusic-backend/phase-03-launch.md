# Phase 03 — Launch

**Depends on:** Phase 01, Phase 02 · **Enables:** Phase 04

## Goal

Start an ACE Music instance as a container, in both install modes, and fit it into VRAM accounting and eviction.

## Files touched

- `internal/generation/acemusic.go` (new) — the container spec for a set and an instance.
- `internal/generation/launch.go` — `LaunchSpec` stays exec-only; a new `ContainerLaunchSpec` for this kind.
- `internal/api/gen_instances.go` — `launchGenInstance` branches on the kind; `startGenInstance` refuses with a clear message when there is no container engine.
- `internal/api/gen_base_url.go` (new) — `s.genBaseURL(inst)`, used instead of `inst.BaseURL()` at every call site.
- `internal/api/gen_vram.go`, `gen_evict.go` — VRAM without a PID.
- `internal/radiance/mounts.go` — a mount helper with a free target path (step 3), or a move of `mountFor` to `containerapi`.
- `internal/api/server.go` — on startup, remove leftover ACE Music containers (by label); `Shutdown` already stops every generation instance.

## Steps

1. **Container spec.**
   - Name `llama-toolchest-acemusic-<instance id>`, labels `llama-toolchest.gen-instance=<id>` and the image.
   - Image `inst.Image`.
   - `Devices` `/dev/kfd`, `/dev/dri`; groups and `label=disable` from the same `Placement` code as Radiance (`setGroups`, keep-groups on rootless Podman); `ROCR_VISIBLE_DEVICES` from the instance's GPU (lift `ROCrDevices` to work on one `monitor.GPUInfo`).
   - Mounts: the set's folder read-only at `/models`; `<data>/gen-instances/<id>/acemusic` at `/data` (songs and the kernel caches; deleted with the instance).
   - `Cmd`: `--gpu-memory-utilization <5 GiB / card size, 3 decimals>` and `--kv-cache-memory-bytes 536870912`, then the instance's extra args. Env `ACEMUSIC_AUDIO_VRAM_GIB=4`.
   - `StopTimeout` 15 s.
2. **Network and address.**
   - Host install: the default bridge network, with port 8080 published on `127.0.0.1:<inst.Port>`. Address `http://127.0.0.1:<inst.Port>`.
   - Container install: the container network Radiance uses (`PrepareNetwork`), no published port. Address `http://<container name>:8080`.
   - `s.genBaseURL(inst)` returns the right address for every kind (the old `127.0.0.1:<port>` for the others), and the health URL is `<address>/api/info`.
3. **Mounts in a container install.** The set's folder and the instance folder are inside toolchest's own mounts. Use the `mountFor` logic (bind subdir, volume subpath on Docker 26+, Podman's volume `HostPath`) with a target of `/models` or `/data` instead of the same path. Refuse to start, with the reason, when a folder is not on any mount.
4. **Engine.** No engine (`s.engine == nil`) → "ACE Music needs a container engine: …" with the same help as Radiance's engine message.
5. **VRAM.**
   - `genVRAM`, `genReservationAllocations`, `stopGenUntil`: an instance with PID 0 that is active counts its `ReservedMiB` as its use, not 0, so its real use is not also counted as "other programs".
   - The whole-GPU `waitGPUFreed` after a stop already works.
6. **Shutdown and leftovers.** `StopAll` covers the runner. At startup, remove containers with the gen-instance label that no running instance owns.
7. **Tests.** The spec for host and container installs (mounts, ports, network, env, args, the share for a 16 and a 32 GiB card); the base URL per kind and mode; VRAM accounting with PID 0; refusal with no engine and with a folder outside every mount.

## Done when

On a real AMD machine, an instance starts from the Server page, its log shows the pull and the service's start, it reaches running, stop frees its VRAM, and eviction can stop it. Jobs come in Phase 04.
