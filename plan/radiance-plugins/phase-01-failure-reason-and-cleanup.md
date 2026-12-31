# Phase 01 — Show why a start failed, and clean up after it

**Depends on:** nothing · **Enables:** every later phase: a plugin problem that no check finds still shows its reason

## Goal

Two bugs that the hand test found are fixed. When Radiance exits during its start, the instance's status shows the error lines that Radiance wrote, wherever they are in the log. When a Radiance instance that failed is deleted or renamed, its stopped container goes too. Both are useful without any plugin support, so the phase ships alone.

## Files touched

- `internal/radiance/manager.go` — keep the error lines of a run; build the failure message from them; a new `Discard`.
- `internal/api/radiance_instances.go` — `handleRadianceDeleteInstance` calls `Discard`.
- `internal/api/radiance_ui.go` — `runRadianceSave` calls `Discard` for the old name after a rename.
- `internal/radiance/manager_test.go`, `internal/api/radiance_instances_test.go`, `internal/api/radiance_ui_test.go` — tests.
- `docs/guides/radiance.md` — the Troubleshooting section.

## Steps

1. **Keep the error lines.** Radiance starts each log line with its level, and in some lines the model it is about: `E `, `W[inkling-tp2] `. Its startup report has no level and is longer than the 20 lines that `run.tail` keeps.
   - Add `errs []string` and `moreErrs int` to `run`, guarded by the instance's `mu` like `tail`.
   - In `followLogs`, a line whose level is `E` goes to `errs` while it has fewer than `errLines = 8` lines. After that, only `moreErrs` counts up. The first errors name the cause; later ones follow from it. The level is what `logLevelTag` matches, so `E[model]` counts too; `splitLogLine` gives the text after it.
   - The list is for the start only. When `pollReady` sets the state to running, it empties `errs` and `moreErrs`, and `followLogs` adds nothing more. A crash after days then shows its last lines, as today, and not an old error. An adopted container sends its log again from the beginning, and this rule covers that too. A server with several models answers before it has loaded them, so its state is running by then. When one of its models does not load, Radiance answers requests for that model with the reason ("it did not load: …" in `core/fleet/fleet.cpp`), and nothing changes here.
2. **Build the message.** Move the text from `watch` into `func (r *run) exitMessage(code int, err error) string`:
   - The first line stays "Radiance exited with code N:" or "Lost track of the Radiance container: …".
   - Then the lines of `errs`, without the level. A line about a model keeps its name: "[inkling] …".
   - With `moreErrs > 0`: "… and N more errors; the log has them."
   - Then `tail`, without the lines that are in `errs` already.
   - A run without error lines gives the same message as today.
3. **Remove the container of a stopped or failed instance.** `Stop` does nothing for an instance that is not active, so the container of a failed one stays.
   - Add `func (m *Manager) Discard(ctx context.Context, id string) error`. It returns an error for an active instance. Otherwise it calls `m.eng.Remove(ctx, ContainerName(id), true)`, which is no error when there is no such container, and drops `id` from `m.insts`.
   - `handleRadianceDeleteInstance` calls it after `s.radiance.Delete`, when `s.radianceMgr` and `s.engine` are not nil. A failure is logged with `slog.Warn` and does not fail the request: `Adopt` removes the container at the next start of toolchest.
   - `runRadianceSave` calls it for `old.ID` after a successful rename. A running instance was stopped before, so the call is safe in both cases.
4. **Tests.**
   - A run that logs one `E ` line, then 40 lines without a level, then exits with 1: the status has the `E ` line's text and the last lines.
   - A run with 30 `E ` lines: the first 8 show, then "and 22 more errors".
   - A line that is in both `errs` and `tail` shows once.
   - `E[m] cannot load` counts as an error; `Error: x` and `EXL3 …` do not.
   - An `E ` line during the start, then the state running, then a crash: the message does not have that line.
   - `TestUnaskedExitFails` passes without a change.
   - Delete after a failed start: the fake engine has no container `llama-toolchest-radiance-main`.
   - Rename after a failed start: no container with the old name.
   - `Discard` on a running instance: an error, and the container still runs.
5. **Docs.** In Troubleshooting, add an entry for a start that fails: hover over the state to read Radiance's error lines; **⋯** → **Logs** has the whole log.

## Build gate

`gofmt -l .` prints nothing; `go vet ./...`; `go test ./internal/radiance/`; `make api-test`; `make docs`.

## Test plan

- The automated tests above.
- By hand in Phase 07: the instance of the hand test's last case (2.14.0, no set) shows "no architecture plugin claims 'mistrallarge5' at quantisation 'ktq'" in its status, and leaves no container after its deletion.

## Commit

`fix(radiance): show why a start failed, and remove a failed instance's container (#1076)`

## Rollback

Revert the commit. Nothing is stored, so there is nothing to undo. Containers left behind after that go at the next start of toolchest, as today.
