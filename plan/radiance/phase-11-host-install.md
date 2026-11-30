# Phase 11 — Host install

**Depends on:** 03 (socket discovery), 04 (the socket question and flags in setup.sh), 06 (manager, `Placement`), 07 (placement hook), 08 (UI messages), 10 (manager tested on real hardware) · **Enables:** Phase 13's host-mode test

## Goal

Run Radiance instances when toolchest itself runs on the host (the systemd user or system unit from `setup.sh install --host`, or a hand-run binary). Toolchest reaches the engine through the user's rootless Podman socket or the Docker socket. Radiance runs on the host network, bound to `127.0.0.1`, with the data and models folders bind-mounted at their own paths. The systemd unit's sandboxing must allow the socket.

## Files touched

- `internal/radiance/spec.go` — host placement: network, binds, bind address.
- `internal/radiance/mounts.go` — `PlanHostMounts(dataDir, modelsDir, id)`.
- `internal/api/radiance_instances.go` — `radiancePlacement()` returns host mode instead of the "later release" error; the port check through `portFromForm`/`instancePorts`.
- `web/templates/partials/radiance_form.html` — the Port field, shown on host installs only.
- `setup.sh` — host mode: the socket question (same text as Phase 04), enabling `podman.socket` for the user, and the unit's `ReadWritePaths`/`BindPaths` for the socket path.
- `internal/radiance/*_test.go`, `internal/api/radiance_instances_test.go`.
- `docs/guides/radiance.md`, `docs/manual-install.md` — host install steps; the `docker` group warning.

## Steps

1. **Placement.** When `containerapi.Self` reports no container, `radiancePlacement()` returns `Placement{Mode: "host", Bind: "127.0.0.1", DataDir, ModelsDir}`, and `BaseURL` is `http://127.0.0.1:<Port>`.
2. **Mounts.** `PlanHostMounts`: a read-only bind of `<data>/radiance/<id>` at the same path, and a read-only bind of `ModelsDir` at the same path. If `ModelsDir` is a symlink, resolve it first and mount the target at the link's path. No subpath support is needed.
3. **Spec.** `NetworkMode host`. Config `server.host` `127.0.0.1`, so only local processes reach it and the API key guards it. Everything else as in Phase 06 (devices, groups, seccomp, io_uring choice, labels, env).
4. **Port.** On a host install each instance gets a `Port` from the generation range (the dialog shows a Port field only on host installs, like the generation instance form). On a host install that range is host ports, so the existing port-free check (`is the port in use on the host`) applies to it as it does for generation instances.
5. **Socket in the unit.** The systemd unit written by `setup.sh install --host` has `ProtectHome` and related sandboxing (see the host-mode notes for #475). When the user answers yes to the socket question, setup.sh picks the case from the install type and the runtime `detect_container_runtime` finds:
   - **User install, Podman (rootless):** `systemctl --user enable --now podman.socket`; the unit gets `BindReadOnlyPaths=%t/podman/podman.sock` and `Environment=LLAMA_TOOLCHEST_ENGINE_SOCKET=%t/podman/podman.sock`.
   - **User install, Docker:** the user must be in the `docker` group. setup.sh checks with `id -nG`, and if the user is not in it, prints the `usermod -aG docker` command and turns the choice off. The unit gets `BindReadOnlyPaths=/var/run/docker.sock` and the env line.
   - **System install, Docker:** `SupplementaryGroups=docker`, `BindReadOnlyPaths=/var/run/docker.sock` and the env line.
   - **System install, Podman (rootful):** `run_sudo systemctl enable --now podman.socket`; `BindReadOnlyPaths=/run/podman/podman.sock` and the env line. The unit already runs as root there.
   The question text says that Docker group membership and rootful sockets are root-equivalent, as in Phase 04.
6. **Self detection.** `Self()` already returns "not a container" by checking `/.dockerenv` and `/run/.containerenv`. Add a test for a host with neither.
7. **Docs.** Host install section: the question, rootless Podman recommended, the `docker` group warning, and that Radiance listens on `127.0.0.1:<port>`.

## Build gate

- `go build ./... && go vet ./... && go test ./...`
- `make installer-test`
- `make docs`

## Test plan

- Unit: host placement → `NetworkMode host`, binds at their own paths, read-only, `server.host: 127.0.0.1`; a symlinked models dir is resolved.
- Installer test: host mode + yes → the unit has the socket path and env; no → unchanged.
- Manual (the full host test is Phase 13): on the local workstation (ask first; it shares its GPU with the desktop and ComfyUI), a sandboxed user install starts a MiniCPM5-2B instance on the RX 9070 XT, serves one chat request through toolchest, and stops. Nothing is left in `podman ps -a`.

## Commit

`feat(radiance): run Radiance instances on host installs (#746)`

## Rollback

Revert the commit. Host installs go back to the "later release" message. Container installs are not affected. Units written with the socket lines keep working; the lines are unused.
