# Phase 10 — Field test on asmodean (container install)

**Depends on:** 04 (socket access), 07 (API wiring), 08 (UI), 09 (downloads) · **Enables:** Phase 11 starts from a tested manager; Phase 13's release test

## Goal

Prove the container install on real hardware before the host install and the media routes are built on top of it. asmodean runs toolchest in rootless Podman 6.2 with 2× R9700. This phase changes no product code, except fixes for what the test finds, each in its own small PR. It writes the results to `plan/radiance/field-test.md`.

## Files touched

- `plan/radiance/field-test.md` (new) — what was run, results, numbers, findings and their fixes.
- Product files only for fixes found here, each in its own `fix(radiance): …` PR.

## Steps

1. **Prepare asmodean** (ask the user first; it is their machine):
   - Remove the manual `radiance-test` container from #746's tests.
   - Delete the step 1 external endpoint `radiance`, which routes `inkling-2-mini`. Otherwise it would clash with the managed instance's model name.
   - Run `setup.sh down`, then `setup.sh up --container --radiance-socket`. Swap in the test binary, built from `main` after Phase 09.
2. **One-GPU instance next to a generation instance.**
   - Turn Radiance on. Add instance `rad0` on GPU 0, the newest Hub tag, *Start with llama-toolchest* on, with the starter `inkling-2-mini`. The file is already in `~/llm/rad/`: move it to `rad/StillDeadcode--inkling-2-mini-iq4r-v4/`.
   - Save: the image pulls and `--check` passes. Start it.
   - Check:
     - `rocm-smi` shows ~21 GB on GPU 0 only;
     - `ROCR_VISIBLE_DEVICES` in `podman inspect` is the `GPU-…` ID of GPU 0;
     - the Server page shows `running` and the fleet row;
     - `/v1/models` lists `inkling-2-mini` as `radiance:rad0`.
   - Run `~/scratch/radiance-test/bench.py` through `:3000`. Generation and prompt speeds should be within 5 % of the #746 numbers.
   - Start `ltx25-distilled` on GPU 1 and run one short video job.
3. **Re-creation.** `setup.sh down` then `setup.sh up --container --radiance-socket` while `rad0` runs: `down` succeeds, `rad0` keeps running, and the new toolchest container is connected to `llama-toolchest-radiance` and adopts `rad0` (swap the test binary in again first).
4. **GPU holds.** While `rad0` runs:
   - a generation instance pinned to GPU 0 is refused at start, with `rad0 (Radiance)` as the occupant;
   - a router model whose plan puts layers on GPU 0 is refused.
   Stop `rad0`, and both are allowed again.
5. **tp 2.** Stop `rad0` and the generation instances on GPU 1. Add instance `rad01` on GPUs 0+1 with the Inkling file at `tp: 2` under the model name `inkling-tp2` (names are unique across instances) and MiniCPM5-2B (downloaded through the starter's Download button). Start it. Check:
   - the Server page shows the peer-to-peer line, or "no peer-to-peer";
   - chat works for both models;
   - parking one model through `/admin/models/<name>/park` shows `parked` in the fleet table and `unloaded` in `/v1/models`, with the context size kept.
   - Then stop `rad01` and start `rad0` again for the next steps.
6. **Image change and roll back.**
   - Set `rad0` to the tag before the newest, and save. The pull happens first, then a restart, and `PrevImage` is set.
   - Roll back. The original tag runs again.
   - Then set a tag that does not exist, such as `9.9.9`. The pull error shows, and the running container is untouched.
7. **Adoption.**
   - Check that `podman inspect llama-toolchest-radiance-rad0` shows it on `llama-toolchest-radiance` and that nothing is published, and that the `llama-toolchest` container is on that network too.
   - With `rad0` running and a model loaded: `podman restart llama-toolchest`. After the restart, `rad0` is `running` without a reload: `/admin/fleet` `loads` is unchanged and the model is still `resident`.
   - Stop the toolchest container only (`podman stop llama-toolchest`; `rad0` keeps running). Change `rad0`'s Inkling entry's `max_model_len` key in `config/radiance.json` in the data volume by hand. Start toolchest. Adopt finds that the config hash differs, removes the container with "config changed" in the log, and starts `rad0` again, because auto-start is on.
8. **Config check and reload.**
   - Save an entry with a YAML key that Radiance rejects. The save is refused with Radiance's message.
   - Change only an entry's `max-model-len` on a running instance. Reload applies it with no container restart (the container ID is the same).
9. **Switch off.** Turn Radiance off. All instances stop, and the GPUs are free in the GPU map.
10. **Restore asmodean:** ltx25-distilled running on GPU 1, as before. Leave `rad0` running only if the user asks.
11. Write `field-test.md`: every step with pass or fail, the numbers, each finding with the PR that fixed it, and what is left (RDNA3, host install). Update the asmodean memory notes.

## Build gate

- Each fix PR passes the normal gate: `go build ./... && go vet ./... && go test ./...`, `make js-test`, `make docs`.

## Test plan

This phase is the test plan: steps 2–9 above, each recorded as pass or fail in `field-test.md`. The phase is done when every step passes, or has a fix merged and passes on a re-run.

## Commit

`docs(plan): record the Radiance container-install field test (#746)`

## Rollback

Nothing to roll back in code. On asmodean: first remove the `llama-toolchest-radiance-*` containers (`podman rm -f -t 60`), then disconnect toolchest from the network (`podman network disconnect llama-toolchest-radiance llama-toolchest`) and remove the network (`podman network rm llama-toolchest-radiance`), then run `setup.sh install --no-radiance-socket`, and swap the release binary back in (`/usr/bin/llama-toolchest.<version>` kept in the container).
