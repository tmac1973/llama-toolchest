# Phase 07 — Field test

**Depends on:** Phases 01–06 · **Enables:** the release

## Goal

Prove the whole change on real cards and real registries, and record the results. The upgrade of a stored GLM-5.3-Flash instance, the pull by digest on both engines and the settings of real cards run together here for the first time. Problems found here are fixed in this phase's pull request.

## Files touched

- `plan/radiance-community-models/field-test.md` (new) — the results.
- `docs/guides/radiance.md` — corrections.
- Any file that a found problem needs.

## Steps

**Machines.** Ask the user before each use, and before stopping any running model. Deploy a branch build only with their OK, and put back what was running afterwards. Check first that no other session uses the machine. `asmodean` has 2× R9700 and rootless Podman. Use Docker on a second machine that the user names, for steps 9 to 12 only; these need no AMD GPU up to the start of the model.

**On asmodean:**

1. Record every Radiance instance, its settings and the hash of its config file. Deploy the branch build with a Radiance instance running. The container is adopted and does not restart, and every config file has the same hash.
2. Copy `radiance.json` from before, and add a GLM-5.3-Flash instance from the old list by hand in the copy, without its model file. Load the copy with a toolchest on another port and another data folder, without the engine socket. The Instance YAML has the two settings, and the config file is the same as the one that the old build writes.
3. Open the Radiance models card. StillDeadcode's repos show, and their number is that of the Hub. Choose **All publishers**, click a name, and go back. Look at the card on a phone.
4. Open the files of five StillDeadcode repos from before 2026-11-14. None has a format note.
5. Download a small StillDeadcode model. Add an instance with it: **Add model**, **Use these**, save, start. It answers a chat.
6. Put `scheduler: load-timeout: 3600s` in the Instance YAML of a new instance with a card that sets the load timeout and the kernel order. **Use these** adds the kernel order, keeps 3600s and shows both values. Save. Radiance's log lists the kernel libraries of the list.
7. In an instance that is stopped, put `memory: gpu-memory-mib: 20000` in the Instance YAML and save. Radiance's check takes it. Take it out again. Change only the kernel order of a running instance. The dialog asks for a restart. Change only the GPU headroom. Radiance reloads.
8. Use a card with TP 4 on this machine. The line gives the number of GPUs by the file's size.
9. Open the files of a model whose card names a public image, and of one with a local image. Both lines show before a download.
10. Take a public image of a card whose model fits on two cards. **Use this image**, **Use these**, save, start, chat. The user chooses the model, because the download is large.
11. Make a new build without waiting for a publisher: on a registry of our own in a container with `https`, or, when that is too much work, on an account of the user's that they name. Push build A, start an instance, push build B under the same tag. The row shows the new build within 10 minutes. **Update**, chat, **Roll back**, chat. A second instance on the same tag keeps build A.
12. Stop the machine's way to the registries. The Server page loads as fast as before. Instances start and stop.
13. In Radiance Convert, browse the compatible models with the newest image, and make a plan for `Qwen/Qwen3.5-9B` without a conversion. The recommended recipe is `matilda-quokka-1-40b-iq8r.recipe`.

**Afterwards:** remove the test instances, images and models that this test added, each after a look at what it is, and put the release build back when the user wants that.

## Build gate

`go vet ./...`, `go test ./...`, `make js-test` and `make docs` pass on the final branch. Every step above has a result in `field-test.md`: passed, failed with the cause, or not done with the reason.

## Test plan

The steps are the test plan.

## Commit

`docs(plan): field test of the Radiance community models (#1110)`, and `fix(radiance): … (#1110)` for each found problem.

## Rollback

Nothing of its own. Each earlier phase has its own rollback.
