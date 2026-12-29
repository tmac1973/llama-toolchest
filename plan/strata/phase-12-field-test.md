# Phase 12 — Field test and the tested builds

**Depends on:** 01 (test script), 08 (Server page), 09 (tested builds), 10 (search), 11 (update) · **Enables:** Phase 13, 14 and 15

## Goal

Toolchest runs Strata under real conditions on an RTX A4000, an RTX 5080 and an R9700, each as a container install. The script of Phase 01 runs again on a rented RTX 4090 with the version that this release uses. The tested builds get their final values.

## Files touched

- `plan/strata/field-test.md` — what ran, on which versions, with the results.
- `internal/strata/curated.go`, `curated_test.go` — the final list.
- `internal/strata/image.go` — `TestedVersion`.
- `docs/guides/strata.md` — a table with the measured numbers, and which GPUs were tested.
- `web/templates/settings.html` and `internal/api/strata_settings.go`, when a tester has run RX 7000.
- Every file that a problem found here needs.

## Steps

1. Choose the version: the newest one that is at least three days old. Run `plan/strata/check/run.sh` with it on compute2 (`cuda13`) and on asmodean (`--engine podman`, `rocm-gfx120x`) first. This is `TestedVersion`.
2. Ask the user before each machine. Install this branch's image with `setup.sh`: compute2 (Docker, 3× A4000), baphomet (Docker, RTX 5080), asmodean (rootless Podman, 2× R9700). Do not stop jobs of other people on compute2.
3. **On each machine:**
   - Get the image, add an instance, start, chat through `/v1/chat/completions` and `/v1/messages`, and see the timings in Live Performance. One request each on `/v1/completions` and `/v1/responses`.
   - `/v1/models` has the right name, context, image input and `parallel`.
   - A llama.cpp model, a generation backend and another engine's instance are refused while it runs, and allowed after the stop.
   - Idle stop at 1 minute, then a request that wakes it. Record the time to the first token.
   - Restart the toolchest container while a model is loaded: no container is left over, and auto-start brings it back.
   - No internet: from the Strata container, `github.com`, `huggingface.co`, the router of the local network and another machine cannot be reached. On Docker 28 or newer, toolchest's port on the host cannot be reached either. The checksums of the engine files are the same after a day of use.
4. **Files.** On asmodean, Qwen4 UD-Q4_K_XL and Muse Glimmer UD-Q4_K_XL start from the library without a download of the model. A file that Strata does not know is not in the list.
5. **Update and roll back** on one machine, with a running instance.
6. **Tested builds.** Each build of Phase 09 runs on the card that it is for: Compact on the A4000 and the RTX 5080, and Balanced, Ultra, UD-IQ4_XS, UD-Q4_K_XL and Glimmer on the R9700. UD-IQ4_XS, Balanced and Glimmer also run on the rented RTX 4090, without toolchest (step 8). A build stays on the list when it starts with the stored values, answers sensibly, makes a correct tool call, describes a test picture, finds the fact in a long prompt, and leaves the GPU empty. Record load time, VRAM, RAM, the size of the prepared files, tokens per second, whether the draft model is on, and which thinking levels change the answer. A build that fails is removed from the list, and `field-test.md` says why.
   The long prompt has 100K tokens, or 75% of the context when that is less.
   **Long prompts on the R9700.** With 0.2.44, Compact ended with "Memory access fault by GPU" at 98K and 120K tokens, and UD-Q4_K_XL did not ([Strata issue 11524](https://github.com/Niko1221/Strata/issues/11524)). Each build runs the long prompt there three times. When a build still fails, test it with `STRATA_R9700_Q4_PF_SEL_H16=0`. When that helps, the tested build stores this variable for `gfx1201`, and the instance gets it when the user chooses the build.
7. The stored context is the largest of 32K, 64K, 128K and 256K that starts and passes the long prompt. The stored values of a build come from a card of the size in its title. For UD-IQ4_XS, Balanced and Glimmer, that is the RTX 4090 of step 8. The R9700 shows only that they work in toolchest.
8. **RTX 4090.** The user rents the card again. `inside.py` runs with `TestedVersion`, with UD-IQ4_XS, Balanced and Glimmer, at each context of step 7. The result goes into the docs, with the words "tested on a rented RTX 4090, without llama-toolchest".
9. **Long prompts on RTX 40.** On the RTX 4090, the script also runs with `--long-prompt 220000` at a context of 256K, because an open report of Strata (issue 11872) describes a crash there on Windows. When it fails, the largest context that toolchest offers for `sm_89` is 128K, and the guide says why.
10. **RX 7000.** Ask the user if a friend with an RX 7900 XTX can run `run.sh` with the `rocm-gfx110x` image. When it passes, remove "Not tested on RX 7000 yet". The phase does not wait for it.

## Build gate

- `go build ./... && go vet ./...`
- `go test ./internal/strata/`
- `make api-test`
- `make docs`

## Test plan

The steps are the test. Each check has a pass or a fixed problem in `field-test.md`, with the versions of toolchest, Strata, the driver and the container engine.

## Commit

`feat(strata): add the field test and the tested builds (#1046)`

## Rollback

Revert the commit. Instances keep their own settings when a build leaves the list.
