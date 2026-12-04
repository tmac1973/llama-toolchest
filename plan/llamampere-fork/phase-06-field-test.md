# Phase 06 — Field test on compute2

**Depends on:** 01–05 merged to `main` · **Enables:** release

## Goal

Check the whole feature on real hardware before a release: compute2 (3× RTX A4000, sm_86, Ryzen 9 3950X, 62 GiB RAM, container install). Record the results in `plan/llamampere-fork/field-test.md` and fix what fails in follow-up PRs.

## Files touched

- `plan/llamampere-fork/field-test.md` (new) — results of every step below.
- Follow-up fixes, each in its own branch and PR, as the test finds them.

## Steps

1. **v1 file first.** On compute2, still on the old build: turn on forks, add an Avalon instance `avalon-mig` on GPU 0, start the Avalon set download and cancel it after the first file starts. `/data/config/forks.json` now has `schema_version` 1, one set entry and one instance. Copy it to `forks.json.v1-backup`.
2. **Deploy.** Build the `main` binary that has phases 01–05 and swap it into the compute2 container with `docker cp` (setup.sh installs only releases), keeping the old binary as `/usr/bin/llama-toolchest.<old-version>`. Restart the container.
3. **Migration.** Models shows Avalon's set as started, with *Resume*; the `avalon-mig` Edit form shows the set "Qwen3.8-Flash-Next Avalon IQ3_KS"; after saving the instance once, forks.json reads `schema_version` 2 with `set_id` `iq3ks` on both entries. Delete the instance and the set.
4. **Build.** Build project llamAmpere with the CUDA profile. The build succeeds, and `llama-server --help` of the build lists `--preset` with `16dense` and `12ink`.
5. **Monitor.** Open the Add instance dialog with llamAmpere, set `qwen27b-ai3` and GPU 1: no warning box. `/api/forks/needs?fork=llamampere&set=qwen27b-ai3&gpu=1` returns no warnings (sm_86 read and matched).
6. **Downloads.** Download all four sets; stop the toolchest container during the `qwen27b-ai4` download and start it again; *Resume* finishes it; all four show complete. The 24 GB sets are only downloaded: no 24 GB Ampere card is available to run them.
7. **Qwen AI3 instance.** Add an instance on GPU 1 with `qwen27b-ai3`. The dialog suggests `16dense`; tick "No display on this GPU" (compute2 has no display). Start: the launch has `--preset 16dense-headless`, the log shows `card preset 16dense` and a 500 MiB margin; a chat request to the instance name through port 3000 answers; decode at a 3K prompt is at least 40 tok/s (47 on 2026-12-04).
8. **Inkling instance.** Same with `inkling-12gb` and `12ink`: the log shows `[PINHOST] on` with no memlock error inside the container; a chat with a 3K prompt decodes at least 45 tok/s (56 on 2026-12-04); an image request (`image_url` part) answers, which checks the mmproj.
9. **Router model.** Add an instance with "Any chat model" = `Qwen3.8-27B-Uncensored-Q4_K_M` on GPUs 1 and 2. It starts with `--fit on -fa on --jinja`, answers a chat, and the request carries the router model's sampling defaults (Live traffic viewer). Deleting that model on Models is refused while the instance exists.
10. **Second GPU with a preset, and no preset.** Instance `qwen27b-ai3`, GPU 1 + second GPU 2: the dialog still suggests `16dense` (smallest GPU), and the instance starts. Then edit it to preset *None*: the launch has no `--preset`, and the instance starts with the fork's defaults.
11. **Host mode.** After asking the user (it is their desktop machine), install the build in the local workstation's user host install (RX 9070 XT, no NVIDIA GPU): put the v1 fixture of phase 01 in its `config/forks.json` and make Avalon's files at their listed sizes with `truncate -s` (as phase 01 does), start, and check that Models shows Avalon's migrated set as complete and llamAmpere's four sets; download `qwen27b-ai3` and check the files land in `<models>/fork-models/` under the systemd `ProtectHome` rules. Then delete the `qwen27b-ai3` set and the empty Avalon files, and restore the old forks.json and binary.
12. **Wrap-up.** Stop the instances; leave compute2 on the tested build and record its version in `field-test.md` and in the compute2 machine note. Delete the two 24 GB sets on Models (compute2 cannot run them).

## Build gate

- The CI checks of every merged phase are green on `main`.
- `field-test.md` lists every step with pass/fail and numbers.

## Test plan

The steps above are the test. A step that fails gets a GitHub issue (after the user confirms) and a fix PR, then the step runs again.

## Commit

`docs(plan): llamAmpere fork field test results`

## Rollback

On a test machine: copy the kept binary back to `/usr/bin/llama-toolchest` and `forks.json.v1-backup` back to `/data/config/forks.json`, then restart the container.
