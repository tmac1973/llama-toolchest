# Phase 04 — Instance store and config writer

**Depends on:** nothing · **Enables:** Phase 05 (container), Phase 07 (API), Phase 09 (downloads)

## Goal

A new package `internal/basalt` holds the instances and turns one into Basalt's `basalt_config.json`. It has no user-visible effect yet.

## Files touched

- `internal/basalt/types.go` (new) — `Instance`, `ModelEntry`, `DefaultImage`.
- `internal/basalt/store.go` (new) — the store on `jsonstore`, with validation.
- `internal/basalt/config.go` (new) — `WriteConfig` and the instance folder.
- `internal/basalt/files.go` (new) — `ListModelFiles`.
- `internal/basalt/curated.go` (new) — the curated list, with one entry.
- `internal/basalt/*_test.go` (new).
- `internal/enginekey/enginekey.go` — `Basalt = "basalt:"`.
- `docs/guides/custom-models.md` — the `basalt/` folder in the list of folders that the scan skips. Phase 08 links the Basalt guide there.
- `containers/basalt/README.md`, `.github/workflows/basalt-image.yml` — the real build time and disk space, from the first run.
- `internal/models/registry.go` — `BasaltModelsDirName = "basalt"`, in `isAppModelsDir` and `IsAppModelsDirName`.

## Steps

1. `Instance`: `ID`, `GPU int`, `Port` (host installs only), `Image`, `PrevImage`, `AutoStart`, `IdleStopMin`, `Locked`, `APIKey`, `ExtraJSON string`, `Models []ModelEntry`. The fields that Radiance also has keep the same JSON names and meaning.
2. `ModelEntry`: `Name`, `File` (relative to `<models>/basalt/`), `MaxContext int`, `KV string`, `Vision string` (`off`, `dynamic` or `cpu`), `ExtraJSON string`, `Curated string`.
3. `DefaultImage = "ghcr.io/tmac1973/basalt:0.11.0"`.
4. The store is `<data>/config/basalt.json`, mode 0600, with a schema version. Its methods match `radiance.Store`: `Instances`, `Instance`, `ModelOwner`, `Add`, `Update`, `Rename`, `Delete`, `ReadOnlyReason`. `Add` makes a random key when there is none.
5. Validation refuses: an ID that Radiance's rule refuses, the IDs `.` and `..` (the ID names a folder that a delete removes), no models, two models with the same name (also across instances), a file that is not local to `<models>/basalt/` or does not end in `.basalt`, a negative context, and an unknown `Vision`. `KV` is any single word: each model has its own list, and Basalt tests the value when it loads the model.
6. `ExtraJSON` must be a JSON object, or empty.
   - For an entry: any keys except `alias`, `model`, `max-context`, `kv`, `vision` (they have fields) and `gpu` (the container sees one GPU).
   - For an instance: only the objects `engine` and `server`. Refused inside them: `engine.gpu`, and `server.host`, `port`, `listen-fd`, `web-host`, `web-port`, `lazy` and `max-loaded-models`, which toolchest sets or which cannot work on one GPU.
   - Refused on every level: any spelling of `api-key` and `api-key-file`, which Basalt takes only on its command line.
   - The keys are compared as Basalt reads them: `Max_Context` and `--max-context` are both `max-context`.
   - The error names the key and says which field to use, or that toolchest sets it.
7. `WriteConfig(inst)` returns stable, indented JSON: `version` 2; `server` with `port` 8080 and `lazy` true, then the instance's `server` keys; `engine` with the instance's keys; and one entry per model with `alias`, `model` as `/models/<file>`, and `max-context`, `kv` and `vision` when set, then its own keys.
8. `lazy` is always true. The server then answers after about 3 seconds (measured), and loads only the model that a request names. Without it, a start or a wake would load the first model, also when the request wants the second. Image input works in this mode with `vision` set to `dynamic` (tested on baphomet: the first image request took 11.2 s and was correct).
9. `Dir(dataDir, id)` is `<data>/basalt/<id>`. `Prepare(dir, inst, uid, gid)` creates it with mode 0700, writes `basalt_config.json` and `api_key` (mode 0600) atomically, and changes the owner of the folder and these files when uid is not -1.
10. `ListModelFiles(modelsDir)` finds `.basalt` files under `<models>/basalt/`, at the top and in `<Owner>--<repo>` folders. It skips unfinished downloads.
11. The curated list starts with the one pack that is already tested: Qwen4-35B-A3B NVFP4, `Qwen4-35B-A3B-NVFP4.basalt` from `jesdga/Qwen4-35B-A3B-Basalt`, 34,384,266,513 bytes, `kv` int8, 131072 tokens, vision `dynamic`. Phase 11 adds the others. An entry has an ID, the repository, the file name, the size and the tested values. `FindCurated(name, size)` matches a file on disk by file name and size, in any folder, so a pack that was copied by hand is recognised too. `ModelEntry.Curated` stores the entry's ID.

## Build gate

- `go build ./... && go vet ./...`
- `go test ./internal/basalt/ ./internal/models/ ./internal/enginekey/`

## Test plan

- A golden file for a two-model instance with extra keys on both levels. The same instance always gives the same bytes.
- Each reserved key is refused, with its name in the message.
- Name clashes within an instance and across instances are refused.
- `../x.basalt`, an absolute path and `x.gguf` are refused.
- `ScanModels` ignores `<models>/basalt/`.
- On baphomet, `basalt config check --json` in the 0.11.0 image accepts the golden file. Done on 2026-12-25. A server started from a folder that `Prepare` wrote answered after 1.8 s with no model loaded, and a first request for the second model loaded that one.

## Commit

`feat(basalt): store instances and write Basalt's config (#1010)`

## Rollback

Revert the commit. Nothing calls the package yet, and no file is written until an instance is added.
