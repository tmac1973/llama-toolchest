# Phase 02 — Instance settings from the model card

**Depends on:** nothing · **Enables:** Phase 03 (the settings that the curated list gives today) and Phase 05 (settings that only a fork knows)

## Goal

**Use these** also takes the settings that a card makes for the whole instance: the GPU headroom, the scheduler settings, the kernel order and the plugin options. They go into the Instance YAML of the dialog, where the user can see and change them. A value that the user has set always stays, and the dialog shows the difference.

## Files touched

- `internal/radiance/cardkeys.go` — which instance keys are taken, and the reasons for the others.
- `internal/radiance/cardsettings.go` — `CardSettings.InstanceYAML`.
- `internal/radiance/instanceyaml.go` (new) — merges the card's settings into the user's text.
- `internal/radiance/config.go` — `server.kernels` from the Instance YAML; the headroom default.
- `internal/radiance/store.go` — `server: kernels:` is allowed.
- `internal/radiance/plugins.go` — the names of an image's kernel libraries.
- `internal/api/radiance_ui.go` — the merge route, what needs a restart, and the note about a kernel order.
- `internal/api/radiance_card.go` — the size note for a tp that is too high.
- `internal/api/server.go` — the route.
- `web/templates/partials/radiance_instances.html`, `web/templates/server.html` — the button, its result, and the hints of the Instance YAML.
- `internal/radiance/instanceyaml_test.go` (new), `cardsettings_test.go`, `radiance_test.go`, `internal/api/radiance_ui_test.go`, `internal/api/radiance_card_test.go`, `web/jstest/radiance_form_test.js` — tests.
- `docs/guides/radiance.md` — the dialog, "Settings from the model card", and what a save does to a running instance.

## Steps

1. **Which keys.** The card's keys of other levels are sorted like this, by their path in the config:

   | Key | What happens |
   |---|---|
   | `memory.gpu-headroom-mib` | taken |
   | each key of `scheduler` that is in `radiance-help.txt` | taken |
   | `server.kernels` | taken, as text with commas (`libr4d:spechub` becomes `libr4d,spechub`) |
   | `plugin-options.<plugin>.<key>` | taken |
   | …with a path as its value (it starts with `/`, `~` or `.`) | not used: "a path on the card author's machine" |
   | the other keys of `memory` in the help | not used: "it depends on the card author's machine" |
   | other keys of `server` | not listed, as today: llama-toolchest sets them |
   | a key of `memory` or `scheduler` that the help does not have | not used: "not a key in Radiance 2.14.0" |

   "Not used" means that **What the publisher wrote** lists the key with this reason, as it does today. A card's `defaults:` block stays what it is today: its keys count as keys of the model, and go into the row.

   `parseHelp` keeps a key that is both a model key and an instance key as a model key. So the sorting of the `memory:` and `scheduler:` blocks uses a second map, `instanceKeys[level][key]`, filled from the same help text. On a command line, `--gpu-headroom-mib`, the `scheduler` flags and `--kernels` come without a level; `placeKey` gives the level from `knownKeys`, and `settingsFrom` puts them in the same place. `RADIANCE_KERNELS=…` in front of a command line, or after `-e` in a `docker run` or `podman run`, counts as `--kernels`.

   `CardSettings` gets `InstanceYAML string`: these keys as YAML with the levels `memory`, `scheduler`, `server` and `plugin-options`. `Empty` and `radianceCardView.Usable` count it. `whyInstance` goes.
2. **`server: kernels:` in the Instance YAML.** `Validate` allows the key `server` when it is a mapping with the one key `kernels`, whose value is a text or a list of texts. Any other key of `server`, and `cards`, is refused as today: `instance YAML may not set "server.port": llama-toolchest sets it`. `WriteConfig` takes the value out of the merged map and writes it as `server.kernels`, a list joined with commas. The Instance YAML wins over the curated model's `Kernels`, which still exist in this phase. The rule that refuses a plugin set together with a curated model's kernel order also stays until Phase 03.
3. **The headroom default.** `WriteConfig` leaves `memory.gpu-headroom-mib` out when the Instance YAML sets `memory.gpu-memory-mib` and no headroom. When it sets both, both are written, and Radiance's check refuses them with its own text.
4. **The merge.** In `instanceyaml.go`:

   ```go
   type KeptSetting struct{ Key, Yours, Card string }
   func MergeInstanceYAML(yours string, env []string, card string) (merged string, added []string, kept []KeptSetting, err error)
   ```

   - It works on `yaml.Node`, so comments and the order of the user's keys stay. Two-space indent. With nothing to add, `merged` is `yours`, byte for byte.
   - It goes through the card's leaves: `memory.*`, `scheduler.*`, `server.kernels`, `plugin-options.<plugin>.<key>`. A key that the user does not have is added at the end of its mapping. A key that has the same value is neither added nor listed. A key with another value stays, and is listed in `kept`.
   - Where the user has a value that is no mapping in place of one (`scheduler: null`), that is the user's value: nothing is added below it, and it is listed.
   - `memory.gpu-headroom-mib` is not added when the user sets `memory.gpu-memory-mib`. It is listed with the key and value of the user's setting.
   - `server.kernels` is not added when `env` has `RADIANCE_KERNELS`. It is listed with that value, unless the two lists are the same.
   - Two lists of kernels are the same when their names are the same in the same order, whatever separates them.
   - Text that is no YAML mapping gives an error, and nothing changes.
5. **The route.** `POST /api/radiance/instances/merge-settings` with the form fields `extra_yaml`, `env` and `card_yaml` (at most 64 KiB each) answers `{"yaml": "…", "added": ["server.kernels"], "kept": [{"key": "scheduler.load-timeout", "yours": "3600s", "card": "1800s"}]}`, or 400 with the error's text. It stores nothing. It is a route for the page, so it is not in the API docs.
6. **Use these.** The button gets `data-instance-yaml`. `radianceUseCard` sets the row's fields as today, then sends the three fields to the route. With the answer it:
   - sets the Instance YAML, opens its `<details>` when something was added, and sends its `change` event, so the notes of the dialog are worked out again;
   - fills a `<p class="radiance-card-result" role="status">` under the button: "Added to the Instance YAML: server.kernels, memory.gpu-headroom-mib." and, for each kept setting, "Your scheduler.load-timeout stays 3600s. The card has 1800s."

   An error shows there too: "The instance settings were not added: …". While a request runs, the button is disabled, so a second click cannot send the old text. The button's tooltip says: "Put these settings in this row, and the instance settings in the Instance YAML. The name is set only when the row has none. Extra YAML is replaced. Instance settings that you have stay."
   The line with the card's settings names them: "…, Extra YAML, instance settings (server.kernels)."
7. **What needs a restart.** Radiance 2.14.0 refuses a reload when `server`, `cards`, `scheduler.keepalive`, `memory.host-mib`, `memory.host-floor-mib`, `memory.card-headroom-mib` or `memory.queue-reserve` changes (`core/fleet/fleet.cpp`, the check before a reload). `radianceNeedsRestart` compares `server.kernels`, `scheduler.keepalive` and these four `memory` keys in both Instance YAMLs. Today it knows only `queue-reserve`. All other instance settings are reloaded.
8. **A kernel order that leaves libraries out.** Radiance loads only the libraries that the list names, and only logs a name that it does not find. The dialog's notes (`handleRadianceWarnings`) compare the list, from the Instance YAML or from `RADIANCE_KERNELS`, with the rows of kind `kernels` of the instance's plugin table, when the image is on the disk. `PluginTable` is cached already.
   - A name that is not there: "The kernel order names libhalo. This image and its plugin set do not have it."
   - A plugin set is chosen, it has kernel libraries of its own (by their `Path` in the set's folder), and the list names none of them: "The kernel order leaves out the libraries of the plugin set: …. Add them to the list, or remove the list."

   A name in the list matches a library by the library's name or by its file name, with or without the ending, as in Radiance's own loader (`core/plugin/loader.cpp`). These are notes. They refuse nothing.
9. **Fewer GPUs than the card's tp.** **Use these** lowers the tp to the GPUs there are. `radianceCardView` gets `SizeTP`, which is `radianceEstimateTP` of the file, also when the card gives a tp. The line for a card's tp above `MaxTP` then says one of:
   - `SizeTP` is 1 to `MaxTP`: "The card uses TP 2, but this machine has 1 GPU. By its file size the model fits on 1. You may have to lower the context."
   - `SizeTP` is higher: "The card uses TP 4, but this machine has 2 GPUs. By its file size the model needs about 3."
   - `SizeTP` is 0 (no size): today's text.
10. **Hints and docs.** The tooltip of the Instance YAML says: "YAML merged into Radiance's config file: memory, scheduler, plugin-options, defaults, and server with only kernels in it. llama-toolchest sets the rest of server, and cards." The docs page:
    - "The instance dialog" and "Settings from the model card" say which instance settings are taken, that the user's own stay, and which are left out because they depend on a machine;
    - the list "Saving a running instance applies the change" gets the keys of step 7;
    - "Plugin sets" keeps its text about GLM-5.3-Flash until Phase 03.

## Build gate

`gofmt -l .` prints nothing; `go vet ./...`; `go test ./internal/radiance/`; `make api-test`; `make js-test`; `make docs`.

## Test plan

- Cards, as short samples in the test: a YAML block with all four levels, a command line with `--kernels a:b --gpu-headroom-mib 512`, `RADIANCE_KERNELS=` in front of a command and after `-e`, a `plugin-options` value that is a path, and a `scheduler` key that Radiance does not know.
- `MergeInstanceYAML`: empty text, text with comments (they stay), the same value, another value, `scheduler: null`, `gpu-memory-mib` against the headroom, `RADIANCE_KERNELS` against the list, no change gives the same bytes, and bad YAML.
- `Validate`: `server: {kernels: x}` is taken; `server: {port: 1}`, `server: {kernels: x, port: 1}` and `server: 5` are refused.
- `WriteConfig`: the kernels of the Instance YAML; the default headroom with and without `gpu-memory-mib`; an instance without these keys gives the same bytes as before this phase (a golden test that is written first).
- `radianceNeedsRestart` for each key of step 7, and for `gpu-headroom-mib` (no restart).
- The notes of step 8 with a fake plugin table, and none when the image is not on the disk.
- The three texts of step 9.
- JavaScript: the fields after an answer with added and kept settings, after an error, and that a second click while a request runs does nothing.
- By hand, once: a throwaway test gets the card of each repo in `testdata/survey.json` at its revision (`https://huggingface.co/<repo>/raw/<revision>/README.md`), and compares `InstanceYAML` with the values there. 62 cards give a headroom and 19 a kernel order. It is not part of CI, which must not need Hugging Face.

## Commit

`feat(radiance): take the instance settings of a model card (#1110)`

## Rollback

Revert the commit. An instance whose Instance YAML has `server: kernels:` keeps running, but the older version writes its config without the list and refuses to save it until the user removes `server`. Put the list in the Environment as `RADIANCE_KERNELS=…` instead.
