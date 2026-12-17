# Phase 01 — Container runner

**Depends on:** nothing · **Enables:** Phase 03 (launch uses the runner)

## Goal

Let `process.Instances` hold a generation instance whose process is a container. Today `Instances` holds `*Supervisor` values, which wrap `exec.Cmd`. After this phase it holds a `Runner` interface; `*Supervisor` is one implementation and a new container runner is the other. Nothing uses the container runner yet, so the app behaves exactly as before.

## Files touched

- `internal/process/runner.go` (new) — the `Runner` interface.
- `internal/process/instances.go` (or where `Instances` lives) — store `Runner`; add `StartRunner(id string, r Runner) error`.
- `internal/containerrun/` (new package) — the container runner. It imports `containerapi` and `process` (for `Status`, `State`, `ExitInfo`); `process` must not import `containerapi`.
- `internal/containerapi/containers.go` — `CreateSpec.Ports` (published ports) and `Inspect` reads `State.ExitCode`.
- `internal/api/instances_common.go` — `deleteStoppedInstance` takes the interface it needs, not `*process.Instances`, if the change to `Instances` requires it.
- Tests for each.

## Steps

1. **Runner interface.** The methods the API already calls on a supervisor, through `Instances`:
   `Start() error` (with its config bound at construction), `Stop() error`, `GetStatus() Status`, `IsRunning() bool`, `PID() int`, `WaitRunning(ctx) error`, `Subscribe() chan string`, `Unsubscribe(chan string)`, `RecentLogs() []string`. Check `Instances` for any other method it calls on `*Supervisor` and add it. `*Supervisor` must satisfy the interface with no behaviour change (compile-time assertion `var _ Runner = (*Supervisor)(nil)`).
2. **Instances.** Keep `Start(id, cfg SupervisorConfig)` as it is (it builds a `*Supervisor`). Add `StartRunner(id, r)`, which replaces a stopped runner under the same id and starts `r`, with the same "already running" rule as `Start`.
3. **Container config.** `containerrun.Config`:
   - `Engine` (the `containerapi` client interface the runner needs: create, start, stop, wait, remove, inspect, logs, image exists, pull),
   - `Spec containerapi.CreateSpec`,
   - `HealthURL string`, `HealthTimeout time.Duration`,
   - `StopTimeout time.Duration`,
   - `OnReady func()`, `OnExit func(process.ExitInfo)`.
4. **Start.** In a goroutine, so `Start` returns at once like the supervisor:
   - State `starting`.
   - If the image is missing, pull it, with each progress line broadcast to the log (reuse `radiance.EnsureImage`, or move it to `containerapi` if importing `radiance` would be odd).
   - Remove a leftover container with the spec's name (a crash can leave one).
   - Create and start the container. Follow its logs (`Logs(follow)`) into the same line broadcaster the supervisor uses (500-line history).
   - Poll `HealthURL` every 2 s until 200, then state `running` and `OnReady()`. On timeout: state `failed` with "health check timeout", stop and remove the container.
   - `Wait` on the container. When it exits, without a `Stop` call: state `failed` (exit code ≠ 0) or `stopped`, then `OnExit(ExitInfo{...})` with the exit code and the last log lines, then remove the container.
5. **Stop.** Engine `Stop` with `StopTimeout` (the image stops in about 7 s), then `Remove`. State `stopped`; `OnExit` with `Stopped: true`. Safe to call in any state.
6. **PID** returns 0. The GPU processes are inside the container; Phase 03 handles VRAM without a PID.
7. **containerapi.**
   - `CreateSpec.Ports []PortBinding{HostIP, HostPort, ContainerPort}` → `ExposedPorts` and `HostConfig.PortBindings` in the create body. Docker and Podman both take this form.
   - `Inspect` fills `State.ExitCode` (if `Wait` does not already return it).
8. **Tests.**
   - `containerrun` against a fake engine: start → running after health OK; health timeout → failed and the container removed; container exit → `OnExit` with the exit code and log tail; `Stop` → stopped, `OnExit` with `Stopped`, container removed; image missing → pull lines in the log.
   - `containerapi`: the create body carries the port bindings.
   - `process`: `Instances` with a fake runner; the existing supervisor tests still pass.

## Done when

`go test ./...` passes, `Instances` holds runners, and `containerrun` passes its tests. The app's behaviour is unchanged.
