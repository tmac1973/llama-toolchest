# Phase 01 — Several model sets per fork (forks.json v2)

**Depends on:** nothing · **Enables:** 03 (presets live on a set), 04 (an instance chooses a set or a router model), 05 (llamAmpere has four sets)

## Goal

Change a curated fork from one fixed model set to a list of sets, and let each fork instance name the set it runs. Avalon becomes a fork with one set, and nothing changes for its users: an existing forks.json loads, Avalon's downloaded set stays complete, its instances start as before. Sampling defaults and the RAM and disk needs move from the fork to the set. This phase ships on its own: the Models page shows sets under their fork, and the instance dialog shows a set choice (Avalon has one).

## Files touched

- `internal/jsonstore/jsonstore.go`, `internal/jsonstore/file.go` — an upgrade hook so a store can read an older schema version.
- `internal/jsonstore/jsonstore_test.go` — tests for the hook.
- `internal/forks/types.go` — `SetSpec` (a curated set), `Fork.Sets`; set-level fields move off `Fork`; `ModelSet` and `Instance` gain `SetID`.
- `internal/forks/curated.go` — Avalon written as one set; `Fork.Set(id)` lookup.
- `internal/forks/store.go` — schema version 2, keys `ForkID/SetID`, v1 → v2 upgrade, instance validation of the set.
- `internal/forks/launch.go` — `Args` takes the `SetSpec`.
- `internal/forks/needs.go` — `MinRAMGiB` and `MinDiskGiB` read from the set.
- `internal/forks/forks_test.go` — updated and new tests.
- `internal/api/fork_models.go` — downloads, progress, completion and delete per set.
- `internal/api/fork_instances.go`, `internal/api/fork_instances_ui.go` — set in add/edit, start, rows, needs.
- `internal/api/fork_proxy.go` — sampling defaults from the instance's set.
- `internal/api/server.go` — set routes under `/api/forks/models`.
- `internal/api/fork_models_test.go`, `fork_instances_test.go`, `fork_instances_ui_test.go`, `fork_proxy_test.go` — updated.
- `web/templates/partials/fork_model_sets.html` — one row per set, grouped under the fork.
- `web/templates/partials/fork_instances.html` — set select in the form; set name in the row.
- `docs/guides/forks.md` — sets wording. (`docs/api.md` does not list the fork routes; no change there.)

## Steps

1. **jsonstore upgrade hook.** Add `OpenUpgrading[D any](path, what string, version int, empty D, upgrade func(from int, d *D) error) *File[D]`. `load` accepts a file whose `schema_version` is lower than `version` when an upgrade function is given: it unmarshals the file into `D` (the newer struct reads the older JSON, unknown fields absent), calls `upgrade(from, &d)`, and sets `d`'s schema version to `version`. An error from `upgrade` gives a read-only store with `readonly.ParseReason`. The upgraded data is kept in memory and written at the next change, as for any store (nothing is written on load). `Open` stays as it is (no hook → older versions are still refused).
2. **Types.** In `internal/forks/types.go` add:
   ```go
   type SetSpec struct {
       ID, Name                string   // ID: lowercase slug, unique within the fork
       Repo, Revision          string   // Hugging Face repo and pinned commit
       Files                   []ModelFile
       ModelFileArg, DraftFileArg, MmprojFileArg string // paths in Files; "" for none
       Args                    []string // fixed options for this set
       Env                     []string
       SamplingDefaults        map[string]any
       Notes                   string
       MinRAMGiB, MinDiskGiB   int
   }
   ```
   `Fork` loses `Recipe`, `ModelRepo`, `ModelRevision`, `ModelName`, `ModelFiles` and `SamplingDefaults`, and gains `Sets []SetSpec`. `Needs` loses `MinRAMGiB` and `MinDiskGiB`. `ModelSet` gains `SetID string \`json:"set_id"\``. `Instance` gains `SetID string \`json:"set_id,omitempty"\``. Add `func (f Fork) Set(id string) (SetSpec, bool)`. Delete the `Recipe` type.
3. **Avalon as one set.** In `curated.go`, Avalon gets one `SetSpec` with ID `iq3ks`, Name "Qwen3.8-Flash-Next Avalon IQ3_KS", the current repo, revision, files, args, draft file, sampling defaults, MinRAMGiB 32, MinDiskGiB 98. No other change to its values.
4. **Store v2.** `SchemaVersion = 2`. `Load` uses `OpenUpgrading`. The v1 → v2 upgrade sets, for every model set and every instance with an empty `SetID`, the `SetID` of its fork's first set (`Find(forkID)`; a fork that is no longer known keeps an empty `SetID`, and its entries are kept as they are). Model sets are keyed by `ForkID + "/" + SetID` in `setList` (`ID` function). `ModelSet(forkID, setID)`, `DeleteModelSet(forkID, setID)` take both IDs. `validateInstance` refuses an instance whose `SetID` is not a set of its fork ("unknown model set %q for %s").
5. **Set folders.** `forkSetDir` takes the `SetSpec` and stays `huggingface.FilePath(s.forkModelsDir(), set.Repo, "")`, so Avalon's existing folder is the same path. Add a test in `forks_test.go`: no two curated sets (in any fork) share a `Repo`, because two sets in one folder would delete each other's files.
6. **Launch.** `Args(f Fork, set SetSpec, dir string, inst Instance)` builds `--host 0.0.0.0 --port N -m <dir/ModelFileArg>`, then `-md` and `--mmproj` when the set has those files, then `set.Args`, then `inst.ExtraArgs`. `Env(f Fork, set SetSpec, inst Instance, backend string, devices []int)` appends `set.Env` before `inst.ExtraEnv`. `Fork` keeps its existing `License`, `Notes`, `Backends`, `MaxGPUs` and `Needs` fields.
7. **Downloads and the Models page.** Every per-fork function in `fork_models.go` becomes per set: file groups, progress rows, the downloads tracker key (`forkID/setID|first`), `forkFileDone(forkID, setID)`, delete. Routes: `POST /api/forks/models/{fork}/{set}/download` and `DELETE /api/forks/models/{fork}/{set}`; the old two routes are removed. Delete is refused while an instance uses that set (not the whole fork). The partial shows a heading per fork and one row per set with its size, state and buttons.
8. **Instances.** The form's model select lists the chosen fork's sets with "(downloaded)" or "(not downloaded)"; it defaults to the first downloaded set, else the first set. Add/edit takes `set_id`. Start reads `s.forks.ModelSet(f.ID, inst.SetID)` and refuses when it is not complete ("<set name> is not fully downloaded yet; download it on the Models page"). The Server row shows the set name and `SetReady` for that set. `CheckNeeds(f Fork, set *SetSpec, host HostInfo)` takes the set for the RAM and disk checks; with a nil set only the fork-level checks run. `handleForkNeeds` reads `set` from the query; a missing or unknown `set` gives nil (fork-level checks only).
9. **Sampling.** `serveFork` adds the instance's set's `SamplingDefaults`.
10. **Docs.** `docs/guides/forks.md`: a fork can offer several model sets; step 3 downloads "a model set", step 4 chooses it. Keep every heading id.

## Build gate

- `go build ./...`
- `go vet ./...`
- `go test ./...`
- `make js-test`
- `make docs`

## Test plan

- Unit: jsonstore upgrades a v1 file through the hook and refuses it without one; a failing hook gives a read-only store.
- Unit: forks store loads a v1 forks.json with an Avalon set and two Avalon instances; both get `SetID` `iq3ks`; after a change the file is written with `schema_version` 2; a v3 file is read-only.
- Unit: instance validation refuses an unknown set; `Args` order (model, draft, mmproj, set args, extra args).
- Unit (golden): `Args` and `Env` for Avalon's set and a sample instance equal the lists the pre-change code produced (copy them from the current `forks_test.go` expectations before changing the code).
- API tests: download, progress, completion and delete per set; delete refused while an instance uses the set.
- Manual, local: start the build with a data dir whose `config/forks.json` is the v1 fixture from the unit test (Avalon set marked complete, one instance) and empty Avalon files at the listed sizes made with `truncate -s`. The Models page shows Avalon's one set complete; the instance's edit form shows the set; no download starts. Starting Avalon is not part of this change and is not tested.

## Commit

`feat(forks): several model sets per fork, forks.json v2`

## Rollback

Revert the commit. Caution: once the new build has written forks.json as v2, an older build reads it as "newer version" and makes the fork store read-only (instances still listed, no changes saved). To roll back fully, restore `config/forks.json` from before the upgrade, or set `schema_version` back to 1 by hand (v1 builds ignore `set_id`).
