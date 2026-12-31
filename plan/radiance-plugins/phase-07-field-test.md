# Phase 07 — Field test

**Depends on:** Phases 01–06 · **Enables:** closing issue #1076

## Goal

Prove the whole flow through toolchest itself on real cards, and record the results. The hand test used a set that was unpacked by hand on toolchest 2.80.0, so the dialog, the download, the update and the checks run on a GPU here for the first time. Problems found here are fixed in this phase's pull request.

## Files touched

- `plan/radiance-plugins/field-test.md` (new) — the results.
- `docs/guides/radiance.md`, `web/templates/help.html` — corrections, and one sentence with a link to `guides/radiance#plugins` in the Help section for Radiance.
- Any file a found problem needs.

## Steps

**Machines.** Ask the user before each use, and before stopping any running model. Deploy a branch build only with their OK, and put back what was running afterwards. Check first that no other session uses the machine.

- **asmodean**: 2× R9700, rootless Podman, a container install. It still has the set `radiance-ktq-2.14.0-r0.7.19`, the KTQ model `m357` (51.5 GB) and the images 2.13.0 and 2.14.0 from the hand test.
- **The local workstation**: RX 9070 XT with 16 GB, a host install. It shares its GPU with the desktop.

**Checks on asmodean:**

1. Record every Radiance instance, its image and its settings. Deploy the branch build. The running Radiance container is adopted and does not restart.
2. Open and save each existing Radiance instance without a change. None is refused.
3. Search for `nemochonk`. The KTQ repos have the label. The file lists show the labels of Phase 06.
4. Add an instance with `m357` on 2.14.0 without a set. The save is refused, and the message names the model, `mistrallarge5 at ktq` and radiance-ktq.
5. Rename the set's folder to a hand-made name, choose it, use the card's settings, save and start. Chat, tool call and picture answer correctly. Then give the folder its old name back; the instance refuses to start and says that the set is missing.
6. Delete the set. Download the build again from the dialog, and record the time. Stop the network during the download once; **Resume** goes on from there. The set is selected at the end. Save and start.
7. Choose the image 2.13.0 with the 2.14.0 set, with and without `plugin-options` in the model's YAML. Both saves are refused, and the running instance keeps answering.
8. Move the instance to 2.13.0 with `r0.7.14`, both in one save. It restarts and answers.
9. Press **Update**. The image and the newest build for its release come together, and the instance answers. Press **Roll back**: 2.13.0 with `r0.7.14`, and it answers. Press it again to return.
10. When a build newer than the installed one exists for the same release, press the plugin update. Otherwise choose the build before the newest one first, which makes the notice appear.
11. Try to delete the set in use, and the one that Roll back needs. Both are refused. Delete a free one.
12. Start an instance that fails: store one with `POST /api/radiance/instances`, which runs no check, on the stock image with the KTQ model. Its status shows "no architecture plugin claims 'mistrallarge5' at quantisation 'ktq'". Delete the instance. `podman ps -a` lists no container for it.
13. Block `git.stilldeadco.de` in toolchest's container. The dialog opens, says that the builds cannot be read, and saves. Instances start and stop.
14. Restart toolchest while the KTQ instance runs. The container is adopted.

**Checks on the workstation (host install):**

15. Download the set from the dialog. Download `nemotron-3.5-embed-8b-ktq-v1-m488.rad` (6.5 GB, needs 8 GB of VRAM, `tp: 1`). Add an instance with both, start it, and get one embedding. Then delete the instance, the set and the model.

**Clean up on asmodean.** Delete the test instances. Ask the user whether the set and the `m357` model may stay. Start again what was running before, and compare the Radiance settings with the record from check 1.

Not tested: RDNA3 cards, which radiance-ktq does not support, and Docker, for which there is no AMD machine. The docs say which cards the set supports.

## Build gate

`gofmt -l .` prints nothing; `go vet ./...`; `go test ./...`; `make js-test`; `make docs`.

## Test plan

Every check above passes, or has its own issue that the user has agreed to leave open. The results are in `field-test.md` and in a comment on issue #1076, which the user approves before it is posted.

## Commit

`docs(radiance): record the field test of plugin sets (#1076)`, plus one `fix(radiance): …` commit for each problem found.

## Rollback

The results can stay whatever happens. A fix reverts on its own. If the download does not work and cannot be fixed here, revert Phases 05 and 04 in that order; sets unpacked by hand keep working.
