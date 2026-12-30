# Phase 03 — A network without internet, and missing container options

**Depends on:** 01 (the decision to continue) · **Enables:** Phase 04 (scan container), Phase 05 (prepare and serve)

## Goal

Toolchest can put a container on a network that has no internet, and still reach it. The container API gets the few options that Strata's containers need. No existing engine changes.

## Files touched

- `internal/containerapi/networks.go`, `engine.go` — `EnsureInternalNetwork`, and which Docker can close the network to the host.
- `internal/containerapi/containers.go` — `ShmSizeBytes` and `WorkingDir` in `CreateSpec`.
- `internal/containerapi/images.go` — `ListImages`.
- `internal/containerapi/client_test.go`, `internal/containerapi/live_test.go`.
- `internal/containerrun/oneshot.go`, `oneshot_test.go` — `RunToEndLines`.
- `internal/containerrun/live_test.go` — `RunToEndLines` with a real engine.
- `internal/radiance/radiancetest/fake.go` — the fake engine keeps the lines that a test sends.
- `plan/strata/check/inside.py` — the check for internet access uses port 80.

## Steps

1. `EnsureInternalNetwork(ctx, name, hostAccess)` creates a bridge network with `"Internal": true` and the label `llama-toolchest=isolated`. When a network of that name exists, it reads the network's `Internal` value. A network that is not internal is an error, with the text: "The network <name> exists and has internet access. Remove it, and llama-toolchest makes it again." It never changes or removes a network. After it has made one, it reads the value back, so an engine that ignores the option is an error too.
2. The name is `llama-toolchest-isolated`. Phase 07 connects toolchest's own container to it with `ConnectNetwork`. That call keeps toolchest's default route already.
3. `ShmSizeBytes` sets `HostConfig.ShmSize`. `WorkingDir` sets the working folder. Zero values send nothing, so the containers of the other engines stay the same.
4. `RunToEndLines(ctx, eng, spec, onLine)` runs a throwaway container as `RunToEnd` does, and calls `onLine` for each line while the container runs. Each line comes once, also when the stream ends too early. `RunToEnd` calls it without a function. The prepare step can take minutes, and its lines are the progress.
5. `ListImages(ctx, repo)` returns the installed images of a repository, each with its tags, its ID and its size. It compares the names itself, because Docker leaves out `docker.io` and Podman does not. Phase 04 uses it to find the installed versions, and Phase 11 for the sizes.
6. **Programs of the host.** On Docker, a container on an internal network can open the host's own address on that network. Programs that listen on every address of the host answer there, such as toolchest on port 3000. Docker 28 and newer can make the network without that address (gateway mode `isolated`), and `EnsureInternalNetwork` does so when `hostAccess` is false. A container install uses that. A host install with Docker needs the address, to reach the container (Phase 14). An existing network that has the address is used, with a warning in the log: it was made before an update of Docker. An older Docker and rootful Podman have no such mode. The guide of Phase 08 says this to users, because no engine uses the network before Phase 07.
   The field test (Phase 12) found another way: toolchest's own container is on the network too, and it answered there with its full API. Toolchest now drops the connections that arrive at its address on this network (`internal/api/closed_addresses.go`).

## Build gate

- `go build ./... && go vet ./...`
- `go test ./internal/containerapi/ ./internal/containerrun/`

## Test plan

- Fake engine: the network is created with `Internal`. An existing internal one is used. One with internet is refused. The gateway mode is sent only to Docker 28 and newer, and only without `hostAccess`.
- `ListImages` with the answers of Docker and of Podman, an image with two tags, and none.
- The request body of a container without the new options is the same as before.
- `onLine` gets the lines before the container ends. A cancelled run still removes the container.
- Live test (build tag `live`) on Docker and on rootless Podman, with a small public image and no GPU:
  - The isolated container cannot connect to `1.1.1.1` and cannot look up a public name.
  - A second container, on a normal network and connected to the isolated one, reaches it by name and still reaches the internet.
  - What the isolated container gets from the host's address on the network. Record it.
  - The second container shows that each probe can succeed. The probe by address uses port 80: some home networks refuse port 443 of public name servers, and the check then passes with internet too.

## Results of the live test

| | Podman 6.2.1, rootless | Docker 29.10.2 | Docker 29.10.2, `hostAccess` |
| --- | --- | --- | --- |
| Isolated: connects to 1.1.1.1 | No | No | No |
| Isolated: finds a public name | No | No | No |
| Isolated: reaches the host at its address on the network | No | No | **Yes** |
| Isolated: reaches the host at its LAN address | No | No | No |
| On both networks: reaches the isolated one by name | Yes | Yes | Yes |
| On both networks: internet, by address and by name | Yes | Yes | Yes |

On Podman, `hostAccess` changes nothing. Not tested: a Docker older than 28, rootful Podman and rootless Docker.

## Commit

`feat(containers): add a container network without internet (#1046)`

## Rollback

Revert the commit. Nothing uses it yet. A network that a live test left can be removed with `docker network rm llama-toolchest-isolated`.
