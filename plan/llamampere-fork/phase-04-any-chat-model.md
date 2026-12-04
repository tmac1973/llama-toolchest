# Phase 04 — Fork instances that run a router chat model

**Depends on:** 01 (an instance chooses its model; `Args` takes a set), 03 (`Args` and validation already handle presets, which this phase turns off for router models) · **Enables:** 05 (llamAmpere turns the option on)

## Goal

A curated fork can say that it runs ordinary GGUF files. For such a fork, the instance dialog offers "Any chat model" next to the curated sets: the user picks one of the chat models already downloaded for the router. The instance launches with that model's file and its vision projector, the fork's base flags for any GGUF and the instance's extra arguments. Requests get the router model's sampling defaults. No fork turns this on in this phase (Avalon stays curated-only), so the code ships with test forks only.

## Files touched

- `internal/forks/types.go` — `Fork.AnyModel`, `Fork.AnyModelArgs`, `Instance.ModelID`.
- `internal/forks/launch.go` — the `Model` launch input (set or router model); `Args` for both cases.
- `internal/forks/store.go` — validation: a set or a model, never both.
- `internal/forks/forks_test.go` — tests.
- `internal/api/fork_instances.go` — add/edit read `model_id`; start resolves the router model's files.
- `internal/api/fork_instances_ui.go` — the model list in the form; row label.
- `internal/api/fork_proxy.go` — sampling defaults from the router model.
- `internal/api/proxy.go` — split `injectSamplingDefaults` so a given model config can be applied.
- `internal/api/models.go` (`handleDeleteModel`) — refuse to delete a model a fork instance uses.
- `internal/api/fork_instances_test.go`, `fork_instances_ui_test.go`, `fork_proxy_test.go`, `models_handlers_test.go` — tests.
- `web/templates/partials/fork_instances.html` — "Any chat model" option and model select.
- `docs/guides/forks.md` — section `## Run a downloaded chat model { #any-model }`.
- `web/templates/help.html` — one sentence in the forks section.

## Steps

1. Types: `Fork.AnyModel bool` ("the fork also runs a chat model downloaded for the router") and `Fork.AnyModelArgs []string` (its fixed options for such a model). `Instance.ModelID string \`json:"model_id,omitempty"\`` — the router registry ID. Optional fields of schema v2; no version bump.
2. Validation (`validateInstance`): exactly one of `SetID` and `ModelID` is set ("choose a model set or a chat model"); `ModelID` only for a fork with `AnyModel` ("%s runs only its own model sets"); `Preset` and `Headless` must be empty with `ModelID`. Whether the model exists is checked by the API (the store does not know the registry).
3. Launch input: replace the `(set SetSpec, dir string)` parameters of `Args` with a `forks.Model` value the caller builds:
   ```go
   type Model struct {
       Path, DraftPath, MmprojPath string   // absolute paths
       Args, Env                   []string // a set: set.Args and set.Env; a router model: f.AnyModelArgs and nil
   }
   ```
   For a set, the API fills it from the `SetSpec` and the set folder (as phase 01 does); for a router model, from the registry: `Path` = the model file (for a split GGUF, its first shard, which llama-server reads the rest from), `MmprojPath` = the config's `MmprojPath` unless `MmprojDisabled`, no `DraftPath`, `Args` = `f.AnyModelArgs`. No other field of the router config is used (decision: only the files). `Args(f Fork, m Model, inst Instance)` then emits `-m`, `-md`, `--mmproj`, `m.Args`, the preset (sets only), extra arguments; `Env(f Fork, m Model, inst Instance, backend string, devices []int)` uses `m.Env` where phase 01 used `set.Env`.
4. Start (`startForkInstance`): with `ModelID`, look the model up in the registry; refuse when it is missing or not a chat model ("<model> is not a downloaded chat model; choose another model in the instance"). `WorkDir` is the model file's folder. RAM and disk needs: none for a router model (`CheckNeeds` gets a nil set, as phase 01 allows).
5. Form: the model select has two groups, "Model sets" (the fork's sets, as in 01) and, when `f.AnyModel`, "Downloaded chat models" (registry models of `KindChat`, sorted by name; a split model is one entry, labelled with its model name). The preset field (phase 03) is hidden for a chat model. The Server row shows the model's name for a router model.
6. Sampling: split `injectSamplingDefaults` into `samplingDefaultsFor(cfg *models.ModelConfig, body []byte) []byte` and the current lookup by the request's model name. `serveFork` calls `samplingDefaultsFor` with the router model's config for a `ModelID` instance, and `addSamplingDefaults(body, set.SamplingDefaults)` for a set instance.
7. Router model delete: refuse with 409 "Fork instance %s runs this model. Change or delete the instance first." when any fork instance has that `ModelID`. The router's own model list, routing and presets are unchanged: the router still serves the model under its own name; the fork instance serves it under the instance name.
8. Docs and Help: what the option is for, that the fork's base flags apply and router settings (context, KV cache, draft) do not, and that extra arguments add more.

## Build gate

- `go build ./...`
- `go vet ./...`
- `go test ./...`
- `make js-test`
- `make docs`

## Test plan

- Unit: validation of set vs model (both, neither, model on a curated-only fork, preset with a model).
- Unit: `Args` for a router model with mmproj, with `MmprojDisabled`, and with extra arguments.
- API tests with a test fork that has `AnyModel`: add an instance on a registry chat model, start it with a fake binary and check the arguments; a deleted model gives the start error; deleting the router model is refused while the instance exists.
- Proxy test: a chat request to the instance gets the router model's sampling defaults; a set instance still gets the set's.

## Commit

`feat(forks): fork instances can run a chat model downloaded for the router`

## Rollback

Revert the commit. Instances saved with `model_id` fail validation in a build without this phase (no set) and cannot start; delete them, or restore forks.json from before. No fork uses the option until phase 05, so before 05 ships no saved instance has it.
