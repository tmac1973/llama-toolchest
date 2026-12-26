# Phase 13 — Host install and release check

**Depends on:** 07 (start and ports), 08 (Server page), 11 (tested container install) · **Enables:** the release, and closing issue #1010

## Goal

Basalt instances also run when toolchest is installed on the host. The docs are complete, and Radiance and ACE Music are confirmed unchanged on real machines.

## Files touched

- `internal/basalt/spec_test.go`, `internal/api/basalt_instances_test.go` — host cases that the test finds missing.
- `docs/guides/basalt.md`, `docs/manual-install.md`, `docs/troubleshooting.md`, `README.md`.
- `plan/basalt/field-test.md` — the host results.
- Any file that a problem found here needs.

## Steps

1. The code for a host install is already in place: the port from the generation range (Phase 07), the published port on `127.0.0.1` and the container user (Phase 05). This phase proves it.
2. On baphomet, stop the container install and make a user install with `setup.sh install --host`, with its own data folder and the same models folder. The user agrees first, and runs the parts that need sudo.
3. With rootful Docker: start an instance, chat, stop, delete. Check that the port listens on 127.0.0.1 only, and that toolchest can delete the instance's folder.
4. With rootless Podman on the same host: the same four steps. Ubuntu 24.04 has Podman 4.9.3, and host installs use bind mounts, so no subpath support is needed. The CDI file must be readable to Podman.
5. Stop the service with systemd while a model is loaded. No Basalt container may be left after the next start.
6. Remove the host install, and return baphomet to the container install.
7. **Unchanged engines.** On asmodean (Radiance) and on compute2 (ACE Music), with the user's agreement and only when no job runs: install the build, start one instance, send one request, and compare the container's settings with those before.
8. Troubleshooting gets: no container access, no CDI file, a driver older than 580, too little RAM, and a refused setting after an update.

## Build gate

- `go build ./... && go vet ./...`
- `go test ./...`, with `internal/api` in parallel parts
- `make js-test`, `make installer-test`
- `make docs`

## Test plan

Steps 3 to 7 are the test. `field-test.md` records each one. If rootless Podman cannot give the GPU to the container, the docs say that Basalt host installs need Docker, and the start refuses Podman with that reason.

## Commit

`feat(basalt): support host installs and finish the Basalt guide (#1010)`

## Rollback

Revert the commit. Container installs do not depend on it.
