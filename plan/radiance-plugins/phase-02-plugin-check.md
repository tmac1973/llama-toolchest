# Phase 02 — Check the plugins at every save

**Depends on:** Phase 01 · **Enables:** Phase 03 (the check of a chosen set), Phase 04 (the offer), Phase 05 (updates), Phase 06 (labels)

## Goal

toolchest knows what each `.rad` file needs and what the plugins of an image serve. A save is refused when a model has no plugin, or when Radiance refuses a plugin on the search path. A running instance is left alone. The check already covers instances that set `RADIANCE_HOME` by hand, so the phase is useful before plugin sets exist in toolchest.

## Files touched

- `internal/radiance/radfile.go` (new) — reads a `.rad` header.
- `internal/radiance/plugins.go` (new) — parses the plugin table, runs `rad-info --plugins`, checks an instance.
- `internal/radconvert/probe.go` — `parseRadInfoPlugins` uses the new parser.
- `internal/radiance/manager.go` — a cache field on `Manager`.
- `internal/api/radiance_ui.go` — `runRadianceSave` runs the check; `radianceWarnings` shows its result while the dialog is open.
- `internal/radiance/radiancetest/fake.go` — an answer for `rad-info` containers.
- `internal/radiance/testdata/plugins-2.14.0.txt`, `plugins-refused.txt` (new) — copied from [testdata](testdata/) in this plan: real output from the hand test.
- `internal/radiance/radfile_test.go`, `internal/radiance/plugins_test.go` (new), `internal/api/radiance_ui_test.go` — tests.
- `docs/guides/radiance.md` — what a save checks.

## Steps

1. **Read a `.rad` header.** In `radfile.go`:
   - `type RadNeed struct{ Arch, Quant string }`, with `String()` as `mistrallarge5 at ktq`, or `qwen4exp (unquantised)` when `Quant` is empty.
   - `func ReadRadNeed(r io.ReadSeeker) (RadNeed, error)`. The header is 248 bytes, little-endian: a `uint32` magic `0x31444152` at 0, a `uint32` format version at 4, then `uint64` fields. The offsets of the strings `arch_id` and `quant` are at bytes 16 and 32. The string blob starts at the offset in byte 56 and has the size in byte 64. Read each string from blob start + its offset, up to a NUL, at most 128 bytes.
   - Return `ErrRadHeader` for another magic, a format version other than 2, an offset outside the blob, a string without a NUL, or an empty architecture. The callers treat every error as "not known".
2. **Parse the plugin table.** In `plugins.go`:
   - `type Plugin struct{ Name, Version, Kind, Path string; Serves []RadNeed; Quantizers []string }` and `type PluginTable struct{ Home string; Plugins []Plugin; Errors []string }`.
   - `func ParsePlugins(lines []string) (PluginTable, bool)`. The bool says that the output has a table: a `plugins on …` line, and no architecture row without pairs. `rad-info` prints the table only when Radiance loaded all plugins, and an old `rad-info` answers `--plugins` with a usage error.
   - A row is an index, the name, the version, the kind (`kernels`, `architecture`, `quantizers`) and the rest; the next line has the path. `(unquantised)` is an empty `Quant`. A line with the level `E` (`logLevelTag`, as in Phase 01) goes to `Errors`, without the level.
   - `func (t PluginTable) Serves(n RadNeed) bool` compares the pair exactly, as `pick_arch` in Radiance's `core/build/startup.cpp` does for a `.rad` file.
   - Change `parseRadInfoPlugins` in `internal/radconvert/probe.go` to call `ParsePlugins` and build its `ArchPluginInfo` list from the result. Its tests stay as they are.
3. **Run it.** `func (m *Manager) pluginTable(ctx context.Context, inst Instance, p Placement) (PluginTable, error)`:
   - A throwaway container through `containerrun.RunToEnd`, like `Check`: the instance's image, entrypoint `rad-info`, argument `--plugins`, the instance's `Env`, no GPUs, no network, `Init`, the label `LabelCheck`, the security options of `Check`, a limit of 60 seconds. The program is on the image's `PATH` (checked in 2.13.0 and 2.14.0).
   - Its only mount is the models folder: `p.MountAt(p.ModelsDir, p.ModelsDir, true)`. It does not use `p.mounts`: that needs the instance's config folder, which a new instance does not have yet, and on a host install it makes that folder.
   - The name is `llama-toolchest-plugins-radiance-` plus the first 12 hex digits of the cache key, so two dialogs do not remove each other's container. One run at a time for each key, with a lock of its own. `Manager.mu` is not held during a run, because every status call takes it.
   - `errNoPluginTable` when `ParsePlugins` returns false, for example in an old image without `rad-info`.
   - Cache the table in memory by the image ID (`InspectImage`) and `EnvHash(inst.Env)`. Do not cache when `Env` has `RADIANCE_HOME`: toolchest cannot see when the files there change.
4. **Check an instance.** `func (m *Manager) PluginProblems(ctx context.Context, inst Instance, p Placement) []string` gives one text for each problem, and `CheckPlugins` returns them as one error:
   - Get the table. When the container cannot run, or there is no table and no error about a plugin, log it at `Info` and return nil: `radiance --check` still runs, and it reports an engine that does not work.
   - When there is no table, and `Errors` has lines about a plugin, return: "Radiance refused the plugins: " and the first three of them, plus "and N more". For another ABI version, add "A plugin works only with the Radiance release it was built for."
   - For each model whose `File` ends in `.rad`: open `<models>/rad/<File>` and read its need. Skip a file that is missing, cannot be read, or has the quant `fp8_e4m3`.
   - When the table does not serve the need, return: "No plugin of <image> can load <model>: it needs one for mistrallarge5 at ktq." When the table has other pairs of the same architecture, add "There are plugins for mistrallarge5 (unquantised), mistrallarge5 at w8a8_fwht128." When the quant is `ktq` or `exl3` (`ktqQuants`; a HEPH file has the quant `ktq` too), add "The radiance-ktq plugin set has plugins for this format."
   - List every such model, one text each.
5. **Refuse the save.** In `runRadianceSave`, call `CheckPlugins` right before `Check`, in the phase `check`. A failure takes the path that a failed `Check` takes: the dialog opens again with the message, the stored instance does not change, and a renamed instance's new config folder goes. The JSON `PUT` and the **Update** button use the same function, so they get the check too. The JSON `POST` runs no container today, and that stays so.
6. **Show it early.** `radianceWarnings` runs `PluginProblems` when Radiance is on, `Validate` accepts the form's values, the image is on the disk (`ImageExists`) and an engine answers, and adds the texts to the dialog's notes. The cache makes later calls cheap.
7. **The fake engine.** Today it answers every container that has `LabelCheck` with `CheckExit` and `CheckLogs`. A container with that label and the entrypoint `rad-info` gets `PluginsExit` and `PluginsLogs` instead. Both are empty by default, which is "no plugin table", so the existing tests save as before. `PluginsRuns` has these containers. `radiancetest` also writes small `.rad` files and plugin tables for the tests.
8. **Tests.**
   - Header: a good one; wrong magic; version 3; an offset past the blob; a file of 100 bytes.
   - Table: the stock 2.14.0 output has 101 pairs, and `mistrallarge5` has two of them; the same output with the row `  22 nemochonk_ktq    0.1.0    architecture  mistrallarge5 @ ktq, mistrallarge5 @ exl3` and its path line serves both pairs; the refused output gives no table and one line in `Errors`; an empty output gives false.
   - Save with a KTQ file on a stock image: refused, the message names the model and the pair, the store is unchanged, and the running container has no stop call.
   - Save with a file that the image serves, with an `fp8_e4m3` file, with a checkpoint folder and with a file that is missing: accepted.
   - An image without `rad-info`: accepted.
   - A new instance, before its config folder exists: the check runs, its container has one mount, and no config folder is made. The same for a form with the name `../x`, which runs nothing.
   - Two saves with the same image and environment run `rad-info` once. With `RADIANCE_HOME` in `Env` they run it twice.
   - The tests that make `radiance --check` fail through `CheckLogs` still see that check's own message.
9. **Docs.** In "The instance dialog", the paragraph on saving says that toolchest first compares what each `.rad` file needs with the plugins of the image, and refuses the save when none fits. It names the cases that are not checked. Troubleshooting says what to do about each refusal, with the `RADIANCE_HOME` line for a set unpacked by hand.

## Build gate

`gofmt -l .` prints nothing; `go vet ./...`; `go test ./internal/radiance/ ./internal/radconvert/`; `make api-test`; `make docs`.

## Test plan

- The automated tests above.
- By hand in Phase 07: every Radiance model on asmodean that works today can still be saved.

## Commit

`feat(radiance): refuse a model that no plugin can load (#1076)`

## Rollback

Revert the commit. Nothing is stored. If the check ever refuses a model that Radiance does load, returning nil in `CheckPlugins` turns it off in one line.
