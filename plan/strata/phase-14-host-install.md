# Phase 14 — Host installs

**Depends on:** 05 (specification for a host install), 07 (ports), 08 (Server page), 12 (tested container install) · **Enables:** the release

## Goal

Strata instances also run when toolchest is installed on the host, with Docker and with rootless Podman, and they still have no internet.

## Files touched

- `internal/containerapi/containers.go`, `client_test.go` — the container's address on a network.
- `internal/strata/spec.go`, `spec_test.go`, `internal/api/strata_instances.go`, `strata_instances_test.go`.
- `docs/guides/strata.md`, `docs/manual-install.md`, `docs/troubleshooting.md`, `README.md`.
- `plan/strata/field-test.md`.
- Every file that a problem found here needs.

## Steps

1. **How the host reaches the server.** Podman publishes the port on an internal network, also when it is rootless. Docker does not publish it, but the host can reach the container's own address there.
   - Podman: `127.0.0.1:<port>`, as Phase 05 describes.
   - Docker: this replaces the refusal of Phase 07. Toolchest uses the container's address on the network, port 8080. The network is `llama-toolchest-isolated-host`, made with `hostAccess`, because the host has no address on the network of a container install (Phase 03). The container can then reach programs of the host that listen on every address, and the guide says so. It reads the address after each start, because it can change. No port is published, and the port field is not shown.
   - Rootless Docker: the host cannot reach the container's address. The start is refused with: "Strata needs rootful Docker or Podman on a host install, because rootless Docker cannot give access to a container without internet." Toolchest never uses a network with internet in its place.
   - On the network of a host install, toolchest refuses connections that arrive at the host's own address, as Phase 12 does for the address of toolchest's container. `EnsureInternalNetwork` returns the subnets of the network, and `closedNets` closes them before the first container starts. That is one way for both installs, and it also covers the host's address on a network of rootful Podman, which is not there before the first start. Without this, a Strata container could use toolchest's API, and toolchest has internet access.
2. `basaltBaseURL`'s part in the shared code becomes a function of the engine, so Strata gives the address and Basalt stays the same. The address is known only after the start, so `containerrun.Config` gets a step `Started` that returns the health check's address.
   - Docker Desktop is refused at the start too: the host has no address on the network there.
3. On baphomet (NVIDIA), with the user's agreement: stop the container install, and make a user install with its own data folder and its own models folder. Copy the test model there. The container install's models folder is not used, because both installs would count the same prepared files as theirs. The user runs the parts that need sudo. With rootful Docker: get the image, add, start, chat, stop, delete.
4. The same with rootless Podman on baphomet. When the GPU does not work there, the docs say that Strata host installs with NVIDIA need Docker, and the start says so too.
5. On asmodean (AMD), the same with rootless Podman.
6. On each: no internet from the container, the port listens on `127.0.0.1` only, toolchest can delete the instance's folder and the prepared files, and no container is left after a stop of the service with a loaded model.
7. Return each machine to its container install.
8. **Other engines are unchanged.** On asmodean (Radiance), compute2 (ACE Music) and baphomet (Basalt), with the user's agreement and when no job runs: install the build, start one instance, send one request, and compare the container's settings with those before.
9. `docs/manual-install.md` says: "Do not share one models folder between two installs that both use Strata. One install can delete prepared files that the other one needs." It links to the Strata guide.
10. Troubleshooting gets: no container access, an old driver, no CDI file, an existing network with internet, no disk space for prepared files, and an option that a new version refuses.

## Build gate

- `go build ./... && go vet ./...`
- `go test ./internal/containerapi/ ./internal/strata/`
- `make api-test`
- `make js-test`, `make installer-test`
- `make docs`

## Test plan

Steps 3 to 8 are the test, and `field-test.md` records each one. Tests with a fake engine cover: the address of a Docker container that changes with a restart, a container without an address, and rootless Docker.

## Commit

`feat(strata): support host installs (#1046)`

## Rollback

Revert the commit. Container installs do not depend on it.

## Result

Tested on 2026-12-30 on baphomet with Docker and on asmodean with rootless Podman, each as a host install and again as a container install: see [field-test.md](field-test.md). Different from the plan:

- **Step 4** was not possible. Ubuntu 24.04 has Podman 4.9.3, and toolchest refuses it for NVIDIA. The guide says that rootless Podman with an NVIDIA card was not tested.
- **Step 8**: Basalt and Radiance are unchanged. ACE Music waits until compute2 is free.
- Rootless Docker and Docker Desktop were tested with the fake engine only.
- `./setup.sh uninstall --host` deletes the models by default. That is a fix of its own.
