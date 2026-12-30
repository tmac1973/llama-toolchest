# Phase 04 — Instances, images and model files

**Depends on:** 02 (`internal/managed`), 03 (`RunToEndLines`, `WorkingDir`, `ListImages`) · **Enables:** Phase 05 (containers), Phase 07 (API)

## Goal

`internal/strata` can store instances, choose the right image for a GPU, and ask Strata what a model file is. It has no copy of Strata's rules about files.

## Files touched

- `internal/strata/types.go`, `store.go`, `settings.go`, `image.go`, `links.go`, `scan.go`, `library.go` (new), with tests. `testdata/scan/` has answers of Strata's own scan code.
- `internal/shellwords/` (new) — the splitter for a line of options, which `internal/generation` had.
- `internal/monitor/monitor.go`, `internal/monitor/nvidia.go`, `internal/monitor/nvidia_test.go` — `Driver` in `GPUInfo`.
- `internal/models/registry.go`, `internal/models/registry_test.go` — skip `<models>/strata`.
- `internal/enginekey/enginekey.go` — `Strata = "strata:"`.
- `docs/guides/custom-models.md` — the folder in the table of skipped folders.

## Steps

1. **`Instance`** has: `id`, `gpus` (a list; `Validate` accepts exactly one entry until Phase 15), `image`, `prev_image`, `api_key`, `port`, `auto_start`, `idle_stop_min`, `locked`, `model`, `setup_args` and `env`.
2. **`Model`** has:
   - `name`: the name that clients use.
   - `files`: a list of path, size and role (`model`, `draft`, `image`, `table` or `tokenizer`). A path is below the models folder. The first is the model, or the first shard. The others are the other shards and the companion files.
   - `prepared`: the name of its folder with prepared files, which Phase 05 sets.
   - `family`, `build` and `custom`: what the scan said.
   - `context`, `parallel` (1 to 16, default 1), `vision` (`gpu`, `cpu` or `no`), `kv` ("" for Strata's default) and `no_draft` (default false).
3. **Store.** An `instancestore.Kind` with the name `Strata`, so the file is `<data>/config/strata.json` with mode 0600.
4. **Extra settings.** `setup_args` is a line of options for Strata's setup. Toolchest splits it at spaces, with quotes, and never passes it to a shell. `env` is a list of variables. `Validate` refuses:
   - Every option that toolchest sets, or that changes where files are, downloads, updates, builds or opens a page: `--yes`, `--no-start`, `--setup`, `--family`, `--model`, `--gguf-dir`, `--gguf-file`, `--models-dir`, `--data-dir`, `--set-default-data-dir`, `--move-data`, `--move-to-main`, `--context`, `--parallel`, `--vision`, `--kv`, `--mtp`, `--mtp-sidecar`, `--gpu`, `--gpus`, `--host`, `--port`, `--api-key`, `--custom-label`, `--build`, `--source`, `--set-source`, `--skip-build`, `--prebuilt`, `--prepared-beside-files`, `--update`, `--update-tier`, `--rollback-engine`, `--feed`, `--browser`, `--no-browser`, and every option that starts with `--image`. An abbreviation of one of them is refused too, because Python's option parser accepts it.
   - A variable whose name does not start with `STRATA_`, and these: `STRATA_API_KEY`, `STRATA_NO_ACQUIRE`, `STRATA_NO_AUTO_UPDATE`, `STRATA_UPDATE_CHECK`, `STRATA_CONTROL_INSTALL`, `STRATA_NEED_ENGINE`, `STRATA_HOME` and every name that ends with `_DIR`, because they change where Strata's files are.

   Each refusal says which field sets the value, or that toolchest does not allow it.
5. **Image.** `FlavorFor(gpu)` returns the flavor, or why there is none:

   | GPU | Flavor |
   | --- | --- |
   | `sm_75`, `sm_86`, `sm_89`, `sm_120` with driver 580 or newer | `cuda13` |
   | `gfx1200`, `gfx1201` | `rocm-gfx120x` |
   | `gfx1100`, `gfx1101`, `gfx1102` | `rocm-gfx110x` |
   | An older NVIDIA driver | None: "Strata needs NVIDIA driver 580 or newer. This machine has <version>." |
   | Every other GPU, and a GPU inside a CPU | None |

   `Driver` comes from `nvidia-smi --query-gpu=driver_version`, in the query that the monitor makes already. An unknown driver version is accepted, and the start then shows the engine's own message.
   The image is `ghcr.io/niko1221/strata:<version>-<flavor>`. `TestedVersion` is `0.2.44`.
6. **Links.** `WriteLinks(dir, modelsDir, files)` makes a folder with one link for each file. A link has the file's own name and points to `/models/<path>`, which is where the container sees the library. The host does not need to reach that target. A file of the library that is a link itself is followed first. Files with the role `tokenizer` get their links in a folder `tokenizer` below `dir`, because Strata looks for them there. Two files with the same name in one folder are an error. Every file must be below the models folder after links are resolved, because the container cannot see any other place.
   This is needed because the library keeps the image file of an Unsloth repo one folder above the shards, and Strata looks in one folder.
7. **Scan.** `Scanner.Scan(ctx, eng, place, image, groups)` takes groups of files, writes one link folder for each, and runs one container for all of them, with no network and no GPU. The command is a shell loop that runs `strata scan` six at a time, and prints each result on one line with the number of its group. It prints them at the end, because the lines of six programs could mix. The limit is 5 minutes. One scan runs at a time.
   `Build` has the names, the files with their roles, `can_start`, `missing[]` and the size of the prepared files. A group that Strata cannot start keeps the text of the reason, or "Strata does not know this model."
8. **Which files are scanned.** Every complete GGUF of the router's registry whose architecture is known, with its shards, image file and draft file as the registry knows them. In `<models>/strata/`, each GGUF model with the companion files of its folder, and all `.strata` files of a folder as one group. Only Strata knows which of its own files is a model, and it gives one build for each. Its Qwen4 builds also need a table of embeddings, which is a GGUF file. Generation, fork, Radiance and Basalt folders are left out.
   **Files from another place.** When a result has entries in `missing[]`, toolchest looks for each one in the registry and in `<models>/strata/`, by exact name and size. It adds the files that it finds to the group, and scans that group one more time. So a companion file can come from either place, and a downloaded one completes a model of the library. A draft model can also have another quantization than the missing one (added in Phase 05): the scan names only one draft file for Glimmer, `Q4_K`, but setup takes `Q4_K_M` and others too.
   **Tokenizer files.** A `.strata` build of Qwen4 has no tokenizer in its model file. The same is true for NemoChonk, with `tekken.json` in the place of `tokenizer_config.json`. For Qwen4 it needs `tokenizer.json`, `tokenizer_config.json`, `chat_template.jinja` and `generation_config.json`, which its repository has in the folder `tokenizer`. Strata's scan does not say when they are missing, and only the prepare step fails. For NemoChonk, prepare gives only a warning, and the start fails. Whether the `.strata` builds of Inkling need a `tokenizer.json` is not known, because no such build was tested. So toolchest looks for them itself, in the folder `tokenizer` beside the model file. It adds each missing one to `missing[]` as a required file, and the build then counts as one with missing files.
9. **Cache.** Results are in `<data>/strata/scan.json`, by image version and by the whole group: the path, size and modification time of each of its files. A group that has not changed is not scanned again. A group with an entry in `missing[]` is looked at again when a file is added.
   **Which image scans the library.** The newest installed version of the image, with the flavor of the first supported GPU that has one. When there is none, there is no scan, and the callers get "image missing". A scan never pulls an image.
10. `<models>/strata/` holds downloads in `<owner>--<repo>/`, and the prepared files in `prepared/`. `isAppModelsDir` skips it.

## Build gate

- `go build ./... && go vet ./...`
- `go test ./internal/strata/ ./internal/monitor/ ./internal/models/`
- `make docs`

## Test plan

- `FlavorFor` for each row of the table, for an RTX 4090 (`sm_89`), and for a machine with both vendors.
- Validation: each refused option, its abbreviation, `--kv=int8` written with an equals sign, quotes, and a variable that is not Strata's.
- Links: shards and an image file from two folders, tokenizer files in their own folder, two files with one name, and a file that is a link to a place outside the models folder.
- Scan with a fake engine: answers of Strata 0.2.44 for Qwen4, Glimmer with a missing draft model, Qwen3.6, a custom build and an unknown model. A `.strata` build with its tokenizer files, and one without them. Also text that is not JSON, and a timeout.
- The cache: no second container for unchanged files, and a new one for one new file.
- The registry does not list a GGUF below `<models>/strata/`.
- Live test (build tag `live`) with the real image and a real library. It needs no GPU.

## Results of the live test

asmodean, Podman 6.2.1 rootless, SELinux enforcing, image `0.2.44-rocm-gfx120x`, 34 models in the registry:

- The first scan took 13 seconds, with one container for all models. The second scan used the saved results.
- Strata can start four models: Qwen4 UD-Q4_K_XL, Muse Glimmer UD-Q4_K_XL, Qwen3.6 35B-A3B UD-Q4_K_XL, and Swift Inkling 2 Mini as a custom build closest to `SQ-20`. It names the Glimmer draft model as a missing file that is optional.
- It does not know the other 29. One of them is Unsloth's NemoChonk UD-Q4_K_XL. Strata's documentation has speeds for this file, but its test `test_nemochonk_gguf_import.py` says that the released engine refuses GGUF files of NemoChonk from other makers.
- No container was left, and the models folder did not change.

A limit: `strata scan` gives `can_start: false` for a custom model that is split into several files, so toolchest lists it as not known. A custom model in one file works. Strata has another command for such sets, `strata models import`, which was not tested.

Not tested with real files: Strata's own `.strata` builds, and Docker.

## Commit

`feat(strata): store Strata instances and recognise model files (#1046)`

## Rollback

Revert the commit. Nothing calls it yet.
