# Phase 03 — Container engine client

**Depends on:** nothing · **Enables:** Phase 06 (manager), Phase 07 (socket status), Phase 08 (tag list)

## Goal

A small Go client for the Docker Engine REST API over a unix socket. Docker serves it, and so does Podman's compat API, rootful or rootless. It covers exactly what the manager needs: version, image pull with progress, inspect, create/start/stop/wait/logs/remove, list by label, and inspecting toolchest's own container. It adds no SDK dependency and needs no CLI. A Docker Hub tag lister lives beside it. Nothing in the app calls the client yet.

## Files touched

- `internal/containerapi/client.go` (new) — `Client`, socket discovery, `Info`, `Version`, request helpers, error type.
- `internal/containerapi/images.go` (new) — `ImageExists`, `PullImage`.
- `internal/containerapi/containers.go` (new) — create/start/stop/wait/logs/remove/inspect/list, and the `CreateSpec` type.
- `internal/containerapi/self.go` (new) — `Self()`: toolchest's own container, its mounts and network mode.
- `internal/containerapi/networks.go` (new) — `EnsureNetwork`, `ConnectNetwork`.
- `internal/containerapi/hub.go` (new) — `HubTags(ctx, repo)`.
- `internal/containerapi/*_test.go` (new) — tests against an `httptest` server listening on a unix socket in `t.TempDir()`.

## Steps

1. **Socket discovery.** `Discover() (path string, err error)` tries, in order: `$LLAMA_TOOLCHEST_ENGINE_SOCKET`; `/run/llama-toolchest/engine.sock` (where Phase 04's compose override mounts the host socket); `$XDG_RUNTIME_DIR/podman/podman.sock`; `/run/podman/podman.sock`; `/var/run/docker.sock`. It returns the first path where `GET /_ping` answers `OK` within 2 s. The error names every path tried and why it failed (missing, permission denied, no answer), because the Settings card shows it.
2. **Client.** `New(socket string) *Client` builds an `http.Client` whose transport dials the socket. Requests use API version path `/v1.41` (supported by Docker 20.10+ and Podman 3+). Non-2xx answers become `*APIError{Status int; Message string}` from the body's `message` field.
3. **Info.** `Info(ctx) (EngineInfo, error)` from `GET /info`: `Rootless bool` (Podman: `host.security.rootless`; Docker: `SecurityOptions` contains `name=rootless`). Phase 06 uses it to pick the group setting.
4. **Version.** `Version(ctx) (Version, error)`, read from `GET /version`: `Engine` ("docker" or "podman", from `Components[].Name` or `Platform.Name`), `Version`, and `SupportsSubpath bool`. That is true for Docker ≥ 26.0 and Podman ≥ 5.0.
5. **Images.** `ImageExists(ctx, ref) (bool, error)` uses `GET /images/{ref}/json`. `PullImage(ctx, ref, progress func(PullProgress)) error` uses `POST /images/create?fromImage=&tag=`. It reads the JSON-lines stream, reports `{Status, Current, Total}` for each layer, and returns an error when a line has an `error` field.
6. **Containers.** `CreateSpec` holds what the manager sets: `Name`, `Image`, `Cmd []string`, `Env []string`, `Labels map[string]string`, `User string`, `Init bool`, `NetworkMode string`, `Devices []string` (host paths, same path inside), `GroupAdd []string`, `SecurityOpt []string`, `Memlock unlimited bool`, `Mounts []Mount{Type "volume"|"bind", Source, Target, ReadOnly, Subpath}`, `StopTimeout int`. `Create` sends `POST /containers/create?name=` with `HostConfig` filled from it (`RestartPolicy: {Name: "no"}`, `Ulimits` memlock −1, `Mounts[].VolumeOptions.Subpath` for volume subpaths, `BindOptions` for binds). The functions are `Start(id)`, `Stop(id, timeout)` (`POST /containers/{id}/stop?t=`; 304 means already stopped, not an error), `Wait(ctx, id) (exitCode int, err)` (`POST /containers/{id}/wait?condition=not-running`), `Remove(id, force)`, `Inspect(id) (ContainerInfo, error)` (state, labels, image, the env without values of keys ending in `_KEY`, start time), and `List(labelKey) ([]ContainerSummary, error)` (`GET /containers/json?all=1&filters={"label":["<key>"]}`).
7. **Logs.** `Logs(ctx, id, follow bool, since time.Time) (<-chan string, error)` uses `GET /containers/{id}/logs?stdout=1&stderr=1&follow=&timestamps=0`. It decodes the 8-byte multiplexed frame headers (no TTY is set), splits the output into lines, and closes the channel when the stream ends or `ctx` is cancelled.
8. **Self.** `Self(ctx) (SelfInfo, bool, error)` finds toolchest's own container: by `$LLAMA_TOOLCHEST_CONTAINER_NAME` (set by the compose override), otherwise by `os.Hostname()`. `ok` is false when toolchest is not in a container (no `/.dockerenv` and no `/run/.containerenv`). `SelfInfo` has `ID`, `Name`, `Mounts []Mount` (type, source: the volume name or host path, destination), `NetworkMode string` and `Networks []string` (the names of the networks it is attached to). Phase 06 maps container paths to host sources with it, and Phase 07 refuses a host-network toolchest container with it.
9. **Networks.** `EnsureNetwork(ctx, name) error`: `GET /networks/{name}`, and on 404 `POST /networks/create` with `{Name, Driver: "bridge", Labels: {"llama-toolchest": "radiance"}}`. `ConnectNetwork(ctx, name, container) error`: `POST /networks/{name}/connect`; an "already connected" answer (Docker 403 "already exists", Podman 500 "already connected") is not an error.
10. **Hub tags.** `HubTags(ctx, "stilldeadcode/radiance")` reads `https://hub.docker.com/v2/repositories/<repo>/tags?page_size=50&ordering=last_updated`. It returns `[]Tag{Name, Updated, SizeBytes}`, newest first, with `latest` left out. Timeout 10 s. Results are cached for 10 minutes per repo.

## Build gate

- `go build ./... && go vet ./...`
- `go test ./internal/containerapi/`
- `govulncheck ./...` (CI runs it)

## Test plan

- A fake engine on a unix socket answers `/_ping`, `/version` (a Docker and a Podman shape), image create (a progress stream with one error line), container create (the test asserts the JSON: `RestartPolicy` "no", memlock −1, a volume mount with a subpath, a read-only bind), stop (204 and 304), wait, logs (multiplexed frames split across reads), list by label, inspect.
- Discover: env path wins; a missing path and a permission-denied path are reported by name in the error.
- `SupportsSubpath`: Docker 25.0 false, 26.1 true; Podman 4.9 false, 5.0 and 6.2 true.
- HubTags: a recorded Hub page, `latest` dropped, sorted newest first; a second call inside 10 minutes makes no request.
- Networks: `EnsureNetwork` creates once and then finds the existing one; `ConnectNetwork` treats both "already connected" answers as success.
- `Info`: a Podman body with `rootless: true` and a Docker body with `name=rootless` both give `Rootless`; a rootful Docker body does not.
- Manual, on asmodean, where the rootless `podman.socket` is already active (seen 2026-11-29 at `/run/user/1000/podman/podman.sock`): a throwaway `go test -run Live` with `-tags live` (skipped without the tag), run on the host, pings that socket, lists containers and inspects `llama-toolchest`. It reports the volume `llama-toolchest-data → /data` and the bind `/home/tim/llm → /data/models`.

## Commit

`feat(containerapi): add a Docker Engine API client for Docker and Podman (#746)`

## Rollback

Revert the commit. Nothing outside the new package uses it yet.
