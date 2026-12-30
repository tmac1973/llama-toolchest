# Phase 05 — Prepare a model and describe the server's container

**Depends on:** 01 (`libcuda`, Strata's own builds), 02 (`Place`, limits, folders), 03 (network, `RunToEndLines`), 04 (instances, links, scan) · **Enables:** Phase 07 (API)

## Goal

`internal/strata` can prepare a model without a network, and describe the container that serves it. The commands are those of `hand-test.md`.

## Files touched

- `internal/strata/spec.go`, `prepare.go`, `prepared.go`, `folder.go` (new), with their tests.
- `internal/strata/live_test.go` (extend).

## Steps

1. **Folders.** Each instance has `<data>/strata/<id>/`, which is `/data` in its containers. Its links are in `<data>/strata/<id>/model/`, which is `/model`. The models folder is `/models`, read-only.
2. **Prepared files** are in `<models>/strata/prepared/<key>/`, which is `/data/Strata-data`. The key is `<family>-<build>-<hash>`, where the hash is the first 12 characters of a SHA-256 over the names, sizes and modification times of the files with the role `model`, `draft`, `table` or `tokenizer`. The time is needed because a publisher can replace a file with one of the same size, as Unsloth did with UD-Q4_K_XL. The image file is not in the key, because Strata reads it where it is. Instances with the same files share one folder. **A finished folder is never written again.**
3. **`Prepare(ctx, eng, inst, place, options)`** makes the run config, and the prepared files when they are not there:
   - Make a new folder `<data>/strata/<id>+prepare/` with the links. No instance can have a name with a plus sign.
   - Run the setup command in a throwaway container with the limits of the server (step 7), the working folder and `NetworkMode` `none`. The root is writable in the same case as for the server: Podman with an NVIDIA GPU.
   - Strata plans for the card that it sees. An NVIDIA card is visible only as a device, so the container gets the instance's GPU, and `--gpu 0`. A Radeon card is visible in `/sys` in every container, so it gets no device, and `--gpu <index>` with toolchest's index of the card. Both count the cards in the order of the kernel driver.
   - **Total memory on NVIDIA.** Strata plans for the smaller of the card's total and free memory. A save or an update prepares while the old server still has the card, so Strata would write a run config for a small card: `--kv-resident` was 4,096 instead of 32,768 on the RTX 4090. An instance has the whole card when it starts, so the total is the right number. The working folder therefore gets `bin/nvidia-smi`, an executable script with these two lines:

     ```bash
     #!/bin/bash
     exec /usr/bin/nvidia-smi "${@//memory.free/memory.total}"
     ```

     The setup command starts as `sh -c 'PATH="/data/bin:$PATH" exec "$@"' sh <setup command>`, so the image's own `PATH` stays. Only the prepare container of an NVIDIA card has this. The server does not, because it must see the real free memory. Phase 01 tested this with two builds: the run config was the same as with an empty card. On Radeon, prepare gave the same run config in both cases without it.
   - Then set `gpu` in the run config to `0`, because the server sees only its own card. This is a field that Strata's guide tells users to edit.
   - Options from the instance: `--family`, `--model`, `--context`, `--parallel`, `--vision` (`gpu`, `cpu` or `no`), `--kv` when it is set, then `setup_args`. A model without an image file gets `--vision no`, because setup would else try to download one.
   - A custom build also gets `--custom-label=<name of the model file>`, and `--gguf-dir` names the file itself, because setup takes the size of that file for its plan. Setup puts the label into the names of the prepared files. The ID of the instance would be wrong there: two instances of one file could not share the prepared files.
   - The draft model has these rules:

     | Model | Options |
     | --- | --- |
     | The user turned the draft model off | `--mtp off` |
     | Family `qwen4-35b-a3b`, a GGUF whose first shard has the draft layer | `--mtp on --mtp-sidecar /model/<first shard>` |
     | Family `qwen4-35b-a3b`, a `.strata` build with `Qwen4-35B-A3B-MTP.strata` | `--mtp on` |
     | Every other case | None. Strata uses the draft model that it finds, as it did for Glimmer |

     The GGUF has the draft layer when `GGUFMeta.HasNextNTensors` is true for its first shard. Toolchest's GGUF reader sets it already.

     Setup can fail to prepare the draft model and still end without an error, with the draft model off. When toolchest asked for `--mtp on`, that is an error.
   - The limit is 60 minutes. Each line goes to `onLine`.
   - On success, the folder has exactly one `install/strata-*.json`. Its name is stored in `install/profile`, and a hash of the settings in `install/settings`.
   - On failure, the error is the lines from the first `[X]` line or from the `error:` line, else the last 20 lines. The folder is removed.
4. **The prepared folder**, in this order:
   - Toolchest tries each folder of the key that is there: the one that the instance has in `prepared`, then the others from the highest number down to `<key>`. The container gets a new empty folder at `/data/Strata-data`, and `models`, `packs` and `mtp` of the prepared folder read-only inside it. Every prepared folder has all three, also when one is empty. The first folder that passes is the instance's.
   - The output has "Read-only file system", with any exit code: this image needs other files, and toolchest tries the next folder. Every other error ends the prepare.
   - When no folder passes, a new one is made: `<key>`, or `<key>+<n>` with the next free number from 2, when a folder of the key exists. The container writes to `<name>.<random>.new`, which gets its final name after success and is removed after a failure. A partial folder is never used again. Its name is written to `<data>/strata/<id>+prepare/new-folder` before it is made, so that toolchest finds it after a crash. The draft model is always on in this run when there is one, so that the folder is complete for each later instance. When the user turned it off, the prepare runs a second time with `--mtp off` and the finished folder. When the user turned it off and the run with it fails, a new folder is made without it. An instance that needs the draft files then gets a folder of its own.
   - `Prepare` calls `NeedSpace()` before it makes a new folder, so Phase 07 can refuse it. It calls `Claim(name)` before it looks at a folder or makes one, so that Phase 07 can keep the folder from a delete.
   - The name goes into `prepared` of the model.
5. **`Commit(dataDir, id)`** puts the new folder in the place of the instance's folder with a rename. Paths in the run config stay right, because the container sees the folder at the same place. The old folder is kept as `<id>+old` until the store has the change, and `Undo` puts it back. `DropOld` deletes it. `Recover`, at the start of toolchest, handles what a stop in the middle left. When the store has an instance and both of its folders are there, the hash of the settings says which folder belongs to the store.
6. **`DraftState(dir)`** reads the run config: on when `qwen4_mtp_mode` is `on`, or when the engine's arguments name a draft model (`--mtp`, `--draft`, `--dmtp5`, `--dspark`, `--dspark-gguf`), else off. The row of the instance shows it.
7. **`Spec(inst, place, gpu)`** describes the server:
   - Name `llama-toolchest-strata-<id>`, and the labels `llama-toolchest.strata-instance` and `llama-toolchest.image`.
   - `Entrypoint` `/usr/bin/tini -- /opt/strata/terminal/bin/strata`, and the `serve` command with the profile from `install/profile`. `Init` is off, because the image has `tini`.
   - The environment: the instance's `env` first, then toolchest's own variables.
   - Limits as in `hand-test.md`: read-only root, `/tmp` and `/run` in RAM, no capabilities, 2,048 processes, `no-new-privileges`, memlock unlimited, 2 GB of shared memory.
   - Mounts: the instance's folder at `/data`, writable. The whole prepared folder at `/data/Strata-data`, the links at `/model` and the models folder at `/models`, all three read-only.
   - On Podman with an NVIDIA GPU, the root is writable, for the reason that Basalt's code gives.
   - GPU: `GPUAccess` and `ROCR_VISIBLE_DEVICES` for AMD. `NVIDIAAccess` for NVIDIA. Phase 01 found that the image uses the host's `libcuda` without Basalt's `LD_LIBRARY_PATH`.
   - Container install: the network `llama-toolchest-isolated`, and no published port. Host install: the same network, and port 8080 on `127.0.0.1:<port>`.
   - `StopTimeout` 60 s, because Strata finishes its answer first.
8. **User and owner** come from `managed.ContainerUser`. The prepared folder gets the same owner as the instance's folder.
9. **`Ready(body)`** reads `/health`: ready when `status` is `ok` and `loaded` is true. The start limit is 15 minutes, because Strata answers only when the model is loaded, and a large model on a slow disk needs time.
10. **`RemovePrepared(modelsDir, name, inUse)`** deletes the one folder `name` below `prepared/`, and only when `name` is not in `inUse`. It never follows a link, and it refuses a name that has not the form of a key, with or without a number. It never looks for other folders to delete. Phase 07 calls it with the folder that a deleted or changed instance had.

## Build gate

- `go build ./... && go vet ./...`
- `go test ./internal/strata/`

## Test plan

- The GPU options: the second of two Radeon cards gets `--gpu 1`, and the run config has `0` afterwards. An NVIDIA card gets its device and `--gpu 0`.
- The script in front of `nvidia-smi`: a prepare for NVIDIA has it, a prepare for Radeon and every server do not. With a fake `nvidia-smi`, a question for `memory.free` gives the total, and every other question goes through unchanged.
- The key: a file with another modification time gives another key.
- Golden specifications: AMD and NVIDIA, container and host install, Docker and Podman, root and not root.
- The setup command for a Qwen4 GGUF, a `.strata` build, Glimmer, a custom build, the draft model off, and extra settings.
- Prepare with a fake engine: success, a refused option, no run config, two run configs, a timeout and a cancel. No `+prepare` and no `.new` folder is left.
- The prepared folder: the first instance makes it, the second uses it read-only, an image that needs other files makes `<key>+2`, a third one makes `<key>+3`, a save uses `<key>+2` when only that one is left, and the first folder has the same files and times as before.
- A new folder with the draft model turned off: two runs, and the folder has the draft files. The same when the draft model cannot be prepared.
- `Commit` and `Undo`, also when toolchest stops between the two steps: at the next start, a left `+old` folder is put back when the instance has no folder or when it fits the stored settings, and else removed.
- `RemovePrepared` keeps a folder in `inUse`, refuses a name of another kind and `..`, does not follow a link, and leaves every other folder.
- Live test on asmodean: scan, prepare, start, chat and stop on the second card with Qwen4, Glimmer and the custom build Swift Inkling 2 Mini, which Strata recognised as closest to `SQ-20`. The GPU is empty afterwards.

## Live test, 2026-12-29

On asmodean's second R9700, Podman 6.2.1 without root, Strata 0.2.44, context 32K. Each build was prepared, prepared again for a second instance with the draft model off, started, asked one question and stopped.

| Build | First prepare | Second prepare | Prepared files | Ready | VRAM |
| --- | --- | --- | --- | --- | --- |
| Qwen4-35B-A3B UD-Q4_K_XL, draft model on | 116 s | 27 s | 24,382 MB | 30 s | 28,956 MiB |
| Muse Glimmer UD-Q4_K_XL, no draft model | 3 s | 1 s | 9 MB | 57 s | 16,879 MiB |
| Muse Glimmer UD-Q4_K_XL, draft model Q4_K_M | 2 s | 1 s | 9 MB | 22 s, from the page cache | 19,307 MiB |
| Swift Inkling 2 Mini, custom, closest to SQ-20 | 12 s | 1 s | 17 MB | 32 s | 18,417 MiB |

The second prepare and the server changed no prepared file. A wrong key got 401. After each stop the container was gone and the card was empty.

The scan did not offer Glimmer's draft file of the library, because it names only the `Q4_K` file. Setup takes `Q4_K_M` too, so the library now adds it (Phase 04, step 8).

Not tested on a real card: NVIDIA, Docker, a `.strata` build.

## Commit

`feat(strata): prepare models offline and describe the server's container (#1046)`

## Rollback

Revert the commit. Nothing calls it yet. Delete `<models>/strata/prepared/` after a live test.
