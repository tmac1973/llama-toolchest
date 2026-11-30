# Phase 06 — Instance manager

**Depends on:** 02 (GPU unique IDs), 03 (engine client), 04 (socket in the toolchest container, for the manual test), 05 (store and config writer) · **Enables:** Phase 07 (API wiring), Phase 08 (UI actions), Phase 11 (host install)

## Goal

Run, watch, stop and adopt Radiance containers for the container install. The manager is its own small state machine, with the same states and the same log shape as `process.Instances`, so the Server page code can treat it alike. It is driven by Engine API calls. It also pulls images, checks configs with `radiance --check`, works out the read-only subpath mounts from toolchest's own container, and adopts a matching container after a restart. Nothing in the API uses it until Phase 07. This phase is tested against a fake engine, plus one manual run on asmodean.

## Files touched

- `internal/radiance/manager.go` (new) — `Manager`, per-instance state, start/stop/adopt/status/logs.
- `internal/radiance/spec.go` (new) — `ContainerSpec` from an instance and a `Placement`.
- `internal/radiance/mounts.go` (new) — the container install's mount plan from `containerapi.SelfInfo`.
- `internal/radiance/check.go` (new) — `Check` (throwaway `--check` container) and `EnsureImage` (pull with progress).
- `internal/radiance/seccomp.go` (new) + `internal/radiance/seccomp-radiance.json` (new, `//go:embed`) — upstream's profile at radiance `fe12b49`, sent as JSON text.
- `internal/radiance/*_test.go` (new).

## Steps

1. **States.** Each instance has `process.Status`-shaped state: `stopped`, `starting`, `running`, `failed`, plus `StartedAt`, `Err` and the container ID. Logs go to a `broadcast.Broadcaster[string]` (history 500 lines), as fork instances do. The manager also keeps `P2P string`: the last log line containing `reach each other's memory directly`, or `"no peer-to-peer"` once the server listens on a multi-GPU instance without that line.
2. **Network.** `PrepareNetwork(ctx, selfName)`: `EnsureNetwork("llama-toolchest-radiance")`, then `ConnectNetwork("llama-toolchest-radiance", selfName)`. Phase 07 calls it at startup and before each start, because a re-created toolchest container is not connected yet.
3. **Placement.** `type Placement struct { Mode "container"|"host"; SelfName, Network string; Mounts MountPlan; Bind string; DataDir, ModelsDir string }`, with `BaseURL(inst) string`. In this phase only `"container"` is built. `"host"` is Phase 11's.
4. **Mount plan (container install).** `PlanMounts(self SelfInfo, dataDir, modelsDir string, id string) (MountPlan, error)`:
   - Find the mount whose destination contains `modelsDir` (on asmodean the bind `/home/tim/llm → /data/models`; on a default install the volume `llama-toolchest-data → /data`). Mount it read-only at the same destination. If it is a volume and `modelsDir` is below its destination, use `Subpath` with the relative path and target `modelsDir`.
   - Find the mount that holds `<data>/radiance/<id>` and mount that subpath read-only at the same path.
   - When the engine lacks subpath support (`Version.SupportsSubpath` false) and a volume subpath is needed, return an error: "Radiance instances need Docker 26 or Podman 5 or newer (this engine is <engine> <version>)."
   - Never mount all of `/data`.
5. **Spec.** `BuildSpec(inst, placement, gpus []monitor.GPUInfo) containerapi.CreateSpec`:
   - `Name` `llama-toolchest-radiance-<id>`; labels `llama-toolchest.instance=<id>`, `llama-toolchest.config=<sha256 of the config bytes>`, `llama-toolchest.image=<inst.Image>`, `llama-toolchest.gpus=<comma list of ROCrDevice()>`.
   - `Cmd ["--config", "<data>/radiance/<id>/radiance.yaml"]`. `Init` is true, `StopTimeout` 60.
   - `Env`: `RADIANCE_API_KEY=<inst.APIKey>` and `ROCR_VISIBLE_DEVICES=<comma list of each GPU's ROCrDevice()>`.
   - `Devices` `/dev/kfd`, `/dev/dri`. When `Version.Engine` is podman and `Info.Rootless` is true: the annotation `run.oci.keep_original_groups=1` in `HostConfig.Annotations`, which is what `--group-add keep-groups` sets (the API's `GroupAdd` takes `keep-groups` as a group name and fails; found in the asmodean test). Otherwise the host's numeric GIDs: `$HOST_RENDER_GID` and `$HOST_VIDEO_GID` from the environment first (setup.sh writes them to `.env`, and `docker-compose.rocm.yml` passes them in). When they are unset, use the `render` and `video` entries of `/etc/group` as seen by toolchest (on a host install that is the host's own file). When neither gives a GID, leave it out, and log "render/video group not found; Radiance may not see the GPU".
   - `SecurityOpt`: `seccomp=<embedded profile JSON>`, plus `label=disable` when `AllowIOURing` is set. Memlock is unlimited.
   - `NetworkMode`: `llama-toolchest-radiance` (`Placement.Network`). The container name is its DNS name there. The config gets `server.host: 0.0.0.0` and `server.port: 8000`. That address is inside the Radiance container's own namespace and is published nowhere, and the API still needs the key.
   - `User` empty: the image's default.
6. **Image.** `EnsureImage(ctx, ref, progress)`: if `ImageExists`, do nothing; otherwise `PullImage`. Progress goes to the instance log as one line per layer per 10 % step.
7. **Check.** `Check(ctx, inst, placement) error`: `EnsureImage`, write the config to a temp file `<data>/radiance/<id>/radiance.check.yaml`, create a container with the same mounts (no devices, `NetworkMode none`, `RADIANCE_API_KEY=check`), `Cmd ["--config", <that path>, "--check"]`, start it, `Wait`, read the logs, then remove the container and the temp file. A non-zero exit returns an error with the last 20 log lines. Timeout 120 s.
8. **Start.** `Start(ctx, inst, placement, gpus)`: state `starting`; `EnsureImage`; `radiance.SaveConfig`; remove a stopped container with the same name if one exists; `Create`; `Start`; follow `Logs`; `Wait` in a goroutine (an exit not asked for → `failed` with the exit code and the last log lines; asked for → `stopped`); poll `<base>/ping` every 2 s, where `<base>` is `Placement.BaseURL(inst)`: `http://llama-toolchest-radiance-<id>:8000` for a container install (`http://127.0.0.1:<Port>` for Phase 11's host install). On 200 the state becomes `running`. Use `/ping`, never `/health`, which is 503 while no model is loaded. Start timeout 15 min (upstream's healthcheck start period). On timeout, stop the container and set `failed`.
9. **Stop.** `Stop(id)`: `Stop` with a 60 s timeout, then `Remove`. The state becomes `stopped`.
10. **Adopt.** `Adopt(ctx, insts, placement, gpus)` runs once at startup:
   - `List("llama-toolchest.instance")`.
   - A running container whose instance exists and whose `config`, `image` and `gpus` labels equal what `BuildSpec` and `WriteConfig` would give now: attach `Logs` with `since=StartedAt`, `Wait`, and `/ping`. The state becomes `running`, and models stay loaded.
   - Any other labelled container: stop it with a 60 s timeout and remove it, with a log line saying why: "instance deleted", "config changed", "image changed", "GPUs changed" or "stopped container".
11. **Restart and update.** `Restart(ctx, inst, …)` = Stop + Start. `ChangeImage(ctx, inst, newImage, …)` = `EnsureImage(newImage)` first, then Stop + Start with the new image. The caller (Phase 08) stores `PrevImage`. If the pull fails, the running container is never touched.
12. **Reload.** `Reload(ctx, inst)` writes the config, then `POST <base>/admin/reload` with the key. It is used when only model entries changed. The caller (Phase 08) decides Reload or Restart: a change to `GPUs`, `Port` (host installs, Phase 11), `Image`, `AllowIOURing` or a top-level `ExtraYAML` key `memory.queue-reserve` → Restart; a change only to `Models` or to other top-level YAML → Reload.
13. **StopAll** stops every instance in parallel, with the 60 s timeout each. Only switching Radiance off calls it (Phase 07). Toolchest's own shutdown never does, so Adopt can take the containers back.

## Build gate

- `go build ./... && go vet ./...`
- `go test ./internal/radiance/ ./internal/containerapi/`

## Test plan

- Mount plan: asmodean's layout (volume on `/data`, bind on `/data/models`) → a read-only bind of `/home/tim/llm` at `/data/models`, and a volume subpath `radiance/<id>` at `/data/radiance/<id>`. Default layout (volume only) → two volume subpaths. Engine without subpath support → the error message.
- Network: `PrepareNetwork` creates `llama-toolchest-radiance` once and connects toolchest; an existing connection is fine.
- Spec: rootless Podman → the keep-groups annotation; Docker → numeric GIDs; `AllowIOURing` → `label=disable` present; GPUs with unique IDs → `ROCR_VISIBLE_DEVICES=GPU-…,GPU-…`; labels carry the config hash.
- Fake engine + fake `/ping` server: start reaches `running`; an exit not asked for → `failed` with the last lines; stop → `stopped` and the container removed; a `--check` exit 1 → error with the log tail; `ChangeImage` with a failing pull leaves the old container running.
- Adopt: a matching container → `running` without a create call; a container with another config hash → stopped and removed with "config changed"; a container of a deleted instance → removed.
- P2P: a log line with the phrase sets `P2P`; a 2-GPU instance that reaches `running` without it → `"no peer-to-peer"`.
- Manual, on asmodean, with Phase 04's socket access set up there: build the live test with `go test -c -tags live ./internal/radiance/`, `podman cp` the test binary into the `llama-toolchest` container, and run it there, so `Self()` sees the container and the placement is `container`. It starts a one-model Inkling instance on GPU 0 through the mounted socket, sees `running`, and stops it.

## Commit

`feat(radiance): run, stop and adopt Radiance containers (#746)`

## Rollback

Revert the commit. Nothing calls the manager until Phase 07. A container left from a manual live test can be removed with `podman rm -f llama-toolchest-radiance-<id>`.
