# Phase 03 — Remove the curated list

**Depends on:** Phase 01 (the first view of the search) and Phase 02 (`server: kernels:` in the Instance YAML, `MergeInstanceYAML`, the settings of the cards) · **Enables:** Phase 05 (every row of the dialog has the card's block) and Phase 06 (the store's version 2)

## Goal

The 8 curated Radiance models go, with their settings, from the code, the models card and the instance dialog. An instance with GLM-5.3-Flash gets what the list gave it, the kernel order and the load timeout, written into its own Instance YAML. Its config file stays the same, so its running container is kept.

## Files touched

- `internal/radiance/curated.go` — deleted.
- `internal/radiance/upgrade.go` (new) — the upgrade of stored instances.
- `internal/instancestore/instancestore.go` — a store can have its own schema version and upgrade.
- `internal/radiance/types.go`, `store.go`, `config.go` — `ModelEntry.Curated`, `curatedNeeds` and the rule about plugin sets go.
- `internal/api/radiance_models.go`, `radiance_search.go`, `radiance_ui.go`, `bench_instances.go` — everything that reads the list.
- `web/templates/partials/radiance_models.html`, `radiance_instances.html`, `web/templates/server.html`, `models_browse.html`, `models.html`, `help.html` — the curated rows, the picker and the texts.
- `internal/radiance/upgrade_test.go` (new), `radiance_test.go`, `pluginsets_test.go`, `internal/instancestore/instancestore_test.go`, `internal/api/radiance_models_test.go`, `radiance_search_test.go`, `radiance_ui_test.go`, `bench_instances_test.go`, `download_resume_test.go`, `web/jstest/radiance_form_test.js` — tests.
- `docs/guides/radiance.md`, `docs/guides/download-models.md`, `README.md` — the texts.

## Steps

1. **A golden test first.** Before any other change, save what `WriteConfig` gives today for five instances in `internal/radiance/testdata/upgrade/`: GLM-5.3-Flash added from the list, the same file picked by hand without `starter`, GLM with `scheduler: {load-timeout: 3600s}` and a comment in the Instance YAML, GLM with `RADIANCE_KERNELS` in the Environment, and an instance without GLM. Each has its stored JSON and its config file. The upgrade must give the same config files.
2. **The store's upgrade.** `instancestore.Kind` gets `Version int` (0 means `SchemaVersion`, which is 1) and `Upgrade func(from int, instances []I) error`. `Load` uses `jsonstore.OpenUpgrading` with both, and sets the file's schema version after the upgrade. Basalt and Strata set neither, and nothing changes for them. Radiance sets `Version: 2` and `Upgrade: upgradeInstances`. As with the fork settings, the upgraded data is in memory after the load, and is written at the next change.
3. **What the upgrade does.** For each instance that has a model with the old ID `glm-5.3-flash`, or with the file `animusnull--glm-5.3-flash-iqr-v4/glm53-flash-iqr-v4.rad`, it merges this into the Instance YAML with `MergeInstanceYAML`:

   ```yaml
   scheduler:
     load-timeout: 1800s
   server:
     kernels: glm,libr4d,libavx,libref
   ```

   It passes no environment, because the list was written into the config even when `RADIANCE_KERNELS` was set. A setting that the user has stays, as it did before. An Instance YAML that is no YAML mapping stays as it is, and a warning goes to toolchest's log; such an instance could not start before either. The old ID is read through `ModelEntry.LegacyStarter` (`json:"starter,omitempty"`), which the upgrade empties on every entry. Requests to the API that send `starter` in a model have it emptied too. These constants and the field are all that is left of the list, in `upgrade.go` and `types.go`.
4. **What goes from `internal/radiance`.** `Curated`, `CuratedModels`, `FindCurated`, `curatedNeeds`, and in `Validate` the refusal of a plugin set beside a curated model's kernel order. The note of Phase 02, step 8, says now when a kernel order leaves the set's libraries out. `WriteConfig`'s comment says where the kernels come from.
5. **Downloads.** `radianceTarget.Curated`, `curatedTarget` and the curated pairs in `StatusURL` and `Download` go. `radianceTargetFromRequest` still reads `curated` and `starter`, only to answer 404 with "The list of curated models is gone. Ask with repo and file." An interrupted download from the list resumes after the update: its stored target has the repo and the file, and the unknown key is ignored.
6. **The search.** `radianceSearchRow.Curated`, its "· curated model" and the curated part of `radianceRepoTPs` go.
7. **The models card.** The block **Curated models** goes, and with it the data of `radiance_catalog` except the publisher of Phase 01. The heading of the search becomes "**Models on Hugging Face** · repos tagged radiance. Some state a tp in their tags or file names. The instance dialog reads the settings from the model card." The tooltips on `models_browse.html` and `models.html` no longer name curated models.
8. **The instance dialog.** The picker **Curated model**, its templates, `CuratedRow`, `radianceCuratedView`, the hidden field `model_curated`, the download line in a row, the `radianceFileReady` event and its listener go. **Add other model** becomes **Add model**, with the tooltip "Adds a row. Pick a .rad file or a checkpoint folder that you downloaded. The settings of its model card show below it." Every row has the block with the card's settings, also rows that came from the list. Without a model on the disk, a line above the button says: "No Radiance models on the disk. [Get Radiance models](/models/browse#radiance)."
9. **The image note.** `radianceImageTooOld` goes. An image that is too old has no plugin for the model, or does not know a key, and the two checks at the save say so.
10. **Benchmarks.** `radianceEntryRepo` takes the repo from the model's folder only. The folder of each curated model has the same repo as the list.
11. **Docs.**
    - `radiance.md`: "The instance dialog" loses the picker and the long text about the curated models' settings, and says how **Add model** and **Use these** work together. "Radiance models" loses the curated bullet. In "Plugin sets", "Models with their own kernel order" says that a list must name the set's libraries too, and that the dialog notes a list that does not. The API tables lose `curated`, `starter` and the `curated` field of the search. The settings in the context section that are true for a model stay, without "curated".
    - A short paragraph in "Radiance models", "If you used the curated list": the models stay, the instances keep their settings, and GLM-5.3-Flash now has its kernel order in the Instance YAML.
    - `download-models.md`, the Help page and `README.md`: "a search of Hugging Face that opens with the models of Radiance's author".

## Build gate

`gofmt -l .` prints nothing; `go vet ./...`; `go test ./internal/radiance/ ./internal/instancestore/ ./internal/jsonstore/`; `make api-test`; `make js-test`; `make docs`. `grep -rni curated internal/radiance` finds only `upgrade.go` and its test.

## Test plan

- The upgrade gives the golden config files of step 1, byte for byte. A second load of the saved file changes nothing. When the user removes the kernels from the upgraded instance, they do not come back.
- A store of version 1 with no GLM instance; an empty store; a store of version 3 (read-only, with today's text).
- The manager adopts a running container of an upgraded instance, with the fake engine: no stop, no start.
- Basalt and Strata stores load a file of version 1 as before.
- `{"curated":"minicpm5-2b"}` and `{"starter":"minicpm5-2b"}` answer 404 with the text. The download tests use `repo` and `file`.
- The dialog has no picker, a row from the list has the block with the card's settings, and the line for an empty disk shows.
- A GLM row with a plugin set saves, and the note about the kernel order shows.

## Commit

`feat(radiance): remove the curated model list (#1110)`. The body says that `POST /api/radiance/models/download` no longer takes `curated` or `starter`. It is not marked as a breaking change, because that would make the next release 3.0.0.

## Rollback

Revert the commit before a release. After the upgraded store is saved it has version 2, and an older toolchest opens it read-only and says so: instances still start and stop, but cannot be edited. To go back for good, set `schema_version` to 1 in `<data>/config/radiance.json` and remove `server` from the Instance YAML of the GLM instance.
