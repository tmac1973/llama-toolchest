# Phase 03 — One plugin set per instance

**Depends on:** Phase 02 · **Enables:** Phase 04 (a downloaded set can be chosen), Phase 05 (image and set move together)

## Goal

An instance can use one plugin set from `<models>/rad-plugins/`. The user picks it in the dialog; toolchest builds the search path, checks the plugins, and restarts a running instance. Roll back restores the image and the set. The Models page lists the sets and deletes them. A set that the user unpacks by hand works from this phase on.

## Files touched

- `internal/models/registry.go` — `RadPluginsDirName = "rad-plugins"`; the folder joins `isAppModelsDir` and `IsAppModelsDirName`.
- `internal/radiance/pluginsets.go` (new) — finds and names the sets on the disk.
- `internal/radiance/types.go`, `store.go` — `Instance.Plugins` and `Instance.PrevPlugins`; their checks.
- `internal/radiance/spec.go`, `check.go`, `plugins.go`, `manager.go` — the effective environment, and the refusal of a missing set.
- `internal/api/radiance_instances.go` — stored fields, start, Roll back.
- `internal/api/radiance_ui.go` — the form, the row, the save.
- `internal/api/radiance_plugins.go` (new), `internal/api/server.go` — `GET` and `DELETE /api/radiance/plugins`.
- `web/templates/partials/radiance_instances.html`, `radiance_models.html`, `web/templates/models.html` — the dialog's field, the row, the list of sets.
- `internal/radiance/pluginsets_test.go`, `internal/api/radiance_plugins_test.go` (new) and the existing Radiance tests.
- `docs/guides/radiance.md` — a new section "Plugin sets" with the id `plugins`; the JSON API.

## Steps

1. **Sets on the disk.** In `pluginsets.go`:
   - `type PluginSet struct{ Name, RadianceVersion, Build string; SizeBytes int64 }`.
   - `func ListPluginSets(modelsDir string) []PluginSet`: each folder directly under `<models>/rad-plugins/` whose name matches `^[A-Za-z0-9][A-Za-z0-9._-]*$` and that has at least one `.so` file in `kernels/`, `architectures/` or `quantizers/`. Sorted by name.
   - A name that matches `^radiance-ktq-(\d+\.\d+\.\d+)-(r\d+(?:\.\d+)*)$` is a radiance-ktq build and gives `RadianceVersion` and `Build`. Every other set has both empty.
   - `Label()`: "radiance-ktq r0.7.19 (Radiance 2.14.0)", or the folder's name.
2. **The instance.** Add `Plugins string` (`json:"plugins,omitempty"`) and `PrevPlugins string` (`json:"prev_plugins,omitempty"`): folder names, empty for none. `Validate` refuses:
   - a name that does not match the pattern above, in either field;
   - `Plugins` together with `RADIANCE_HOME` in `Env`: "Choose a plugin set or set RADIANCE_HOME in the environment, not both.";
   - `Plugins` when `curatedNeeds` returns a kernel list: "<model> needs its own list of kernel libraries, which leaves out the plugin set's. Put it in another instance."
3. **The environment.** `func (inst Instance) environment(modelsDir string) []string` returns `Env`, plus `RADIANCE_HOME=<modelsDir>/rad-plugins/<Plugins>:/opt/radiance/share/radiance` when `Plugins` is set. `/opt/radiance/share/radiance` is a constant, `stockHome`: the image compiles it in.
   - `BuildSpec`, `Check` and `pluginTable` use it in place of `inst.Env`. `LabelEnv` is the `EnvHash` of it, so an adopted container with another set does not match. Without a set the list equals `Env`, so the labels of running containers stay the same and nothing restarts after the update of toolchest.
   - The models folder is mounted already, read-only and at the same path. No mount changes.
   - A models folder whose path has a `:` cannot be on the search path. `CheckPluginSet` (step 4) refuses it: "The models folder's path has a colon, so Radiance cannot find plugin sets in it."
   - The cache key of `pluginTable` also gets the names, sizes and times of the set's `.so` files, so a set that was replaced under the same name is read again.
4. **A missing set.** `func CheckPluginSet(modelsDir string, inst Instance) error` returns an error when the set's folder is not there, or has no plugin in it: "The plugin set <name> is not in <models>/rad-plugins. Choose another one, or put it back." Without this, Radiance would skip the folder and fail with a message about the model.
   - `Manager.Start` and `StartAsync` call it before `begin`. Every start goes through them: the Start button, auto-start, a load on demand, the start after a rename, and the restore after a conversion.
   - `Restart`, which `ChangeImage` uses, and `RestartAsync` call it before they stop anything, so a running instance stays up.
   - The **Restart** button does not use `RestartAsync`: `handleRadianceInstanceAction` stops the instance, then starts it. It calls `CheckPluginSet` before the stop. `prepareRadianceStart` calls it before `checkRadianceGPUs`, so a start that is refused unloads no other model.
   - `PluginProblems` calls it first, so the dialog's notes show it.
   - `checkRadianceInstance` calls it, so a save, an **Update** and a JSON `POST` are refused before the image is pulled.
5. **Save.**
   - `carryStoredFields` keeps `PrevImage` and `PrevPlugins`. When the image or the set changes, both take the old instance's values, so they always belong together. `handleRadianceUpdateImage` sets `PrevImage` itself and does not use this function, so it gets `PrevPlugins = old.Plugins` in this phase as well.
   - `CheckPlugins` uses the set through `environment`. Its message about a model without a plugin names the set too: "No plugin of <image> or of <set> can load …".
   - In `runRadianceSave`, a change of the set on a running instance restarts it, as a change of the image does: "Saved. The instance restarts with the plugin set <label>.", or "… restarts without a plugin set."
6. **Roll back.** The action `rollback` swaps the image and the set together. Before it stores anything, it tests the swapped instance: `CheckPluginSet` always, and `CheckPlugins` when either side has a set and the old image is on the disk. A refusal answers with the message and changes nothing. When the image is not on the disk, only the second test is left out, and the start pulls the image, as today. The menu item's text says "Go back to <image> with <set>", or "without a plugin set" when only the set goes.
7. **Dialog.** A select **Plugins** under **Image**: "None", then each set's label. The tooltip: "Extra plugins for models that the Radiance image cannot load. A set fits only one Radiance version." A stored set that is not on the disk shows as "<name> (missing)" and stays selected. `radianceFromForm` reads the field `plugins`. The warnings refresh when it changes, as for every other field. Without a set on the disk, a line under it links to the docs.
8. **Row.** Under the image, a small line with the set's label. Its tooltip names the folder.
9. **Models page.** In the Radiance panel, below the models: **Plugin sets**, with a row for each set: label, folder, size, the instances that use it (with "for Roll back" when only `PrevPlugins` names it), and **Delete**. An instance uses a set when `Plugins` names it, or when a part of a hand-written `RADIANCE_HOME` is the set's folder or a folder in it. The section shows only when there is a set.
   - `GET /api/radiance/plugins` answers the list as JSON (`name`, `radiance_version`, `build`, `size_bytes`, `used_by`, `rollback_of`), or the section for htmx.
   - `DELETE /api/radiance/plugins?name=<name>` refuses with 409 while an instance uses the set or names it in `PrevPlugins`: "Instance <id> uses this set.", or "Roll back of instance <id> needs this set. Change the instance again, or delete it, first." The name must match the pattern, and only a folder directly under `rad-plugins` is deleted.
10. **Tests.**
    - `ListPluginSets`: a radiance-ktq folder, a hand-made one, one without `.so` files, a file, a name that starts with a dot.
    - `Validate`: each of the three refusals.
    - `BuildSpec`: with a set, `RADIANCE_HOME` and another `LabelEnv`; without one, the same spec as before, byte for byte.
    - `Adopt`: a running container without a set, and an instance that now has one: removed.
    - Save with a set for another release (the fake engine answers with the refused table): refused, nothing stored.
    - Set changed on a running instance: restarted; `PrevImage` and `PrevPlugins` hold the old pair.
    - Roll back restores both; a second Roll back returns; a refused one changes nothing.
    - A set whose folder is gone: `Start`, `StartAsync`, a save and Roll back are refused; `RestartAsync` and `POST …/restart` do not stop the running container. Roll back is refused too when the old image is not on the disk, and the store is unchanged.
    - The **Update** button on an instance whose earlier set is in `PrevPlugins`: afterwards the pair is the old image with the old set.
    - Delete: refused while used, refused for a set in a hand-written `RADIANCE_HOME`, refused for Roll back, done when free. A name such as `../rad` answers 400.
    - `ScanModels` does not enter `rad-plugins`.
    - The form keeps a missing set selected.
11. **Docs.** The new section "Plugin sets" says what a set is, where to unpack one, that it fits one Radiance version, what the check does, and what a plugin may touch: native code in the Radiance container with the GPUs, the instance's API key and the models folder, read-only. The old workaround with `RADIANCE_HOME` stays documented for folders elsewhere. "Updates and roll back" says that Roll back restores both. The API tables get the new field and routes.

## Build gate

`gofmt -l .` prints nothing; `go vet ./...`; `go test ./internal/radiance/ ./internal/models/`; `make api-test`; `make js-test`; `make docs`.

## Test plan

- The automated tests above.
- By hand in Phase 07: the set of the hand test, which is still on asmodean, shows in the dialog and loads the KTQ model.

## Commit

`feat(radiance): use a plugin set per instance (#1076)`

## Rollback

Revert the commit. An instance that has a set keeps `plugins` in `radiance.json`; the older code ignores the field, so a KTQ model fails to load until the user sets `RADIANCE_HOME` by hand. The folders in `rad-plugins` stay.
