# Phase 03 — Container limits in the engine client

**Depends on:** nothing · **Enables:** Phase 05 (Basalt's container)

## Goal

`containerapi.CreateSpec` can express the limits Basalt was tested with: a read-only root, a tmpfs, dropped capabilities and a process limit. `radiance.Placement` says whether the engine is rootless, which decides the user a container runs as. Radiance and ACE Music do not set these, so their containers stay the same.

## Files touched

- `internal/containerapi/containers.go` — four new fields and their JSON.
- `internal/containerapi/client_test.go` — the request body with and without them.
- `internal/containerapi/live_test.go` — one live case for both engines.
- `internal/radiance/spec.go` — `Placement.Rootless`.
- `internal/radiance/mounts.go` — a neutral text for the old-engine error.
- `internal/radiance/mountat_test.go` — the new cases.
- `docs/guides/radiance.md` — the new error text under Troubleshooting.

## Steps

1. Add to `CreateSpec`: `ReadOnlyRootfs bool`, `Tmpfs map[string]string` (path to options), `CapDrop []string`, `PidsLimit int64`. In `createBody` they become `HostConfig.ReadonlyRootfs`, `.Tmpfs`, `.CapDrop` and `.PidsLimit`. Each is left out of the JSON when it is not set.
2. Add `Rootless bool` to `radiance.Placement`, set from `containerapi.EngineInfo.Rootless` in `NewContainerPlacement` and `NewHostPlacement`.
3. `mountFor`'s error for an engine without subpath support names Radiance, but ACE Music gets it too. Change it to "Containers that llama-toolchest starts need Docker 26 or newer, or Podman (this engine is …)".

## Build gate

- `go build ./... && go vet ./...`
- `go test ./internal/containerapi/ ./internal/radiance/ ./internal/containerrun/ ./internal/generation/`

## Test plan

- A spec without the new fields gives byte for byte the same JSON as before.
- A spec with all four gives the expected `HostConfig`.
- Live test on baphomet (Docker) and on the workstation (rootless Podman): a container with these limits cannot write to `/`, can write to `/tmp`, reports no effective capabilities in `/proc/self/status`, and has the process limit. Done on 2026-12-25 with Docker 29.10.2 and Podman 6.2.1. The test uses a limit of 1000, because 2048 is Podman's own default.
- `Placement.Rootless` is true for the rootless fake engine and false for the rootful one.

## Commit

`feat(containerapi): support read-only root, tmpfs, dropped capabilities and a process limit (#1010)`

## Rollback

Revert the commit. No stored data uses these fields.
