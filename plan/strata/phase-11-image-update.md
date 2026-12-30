# Phase 11 — Update and roll back

**Depends on:** 02 (shared update code), 03 (`ListImages`), 05 (prepared folders), 07 (the save), 08 (list of versions, dialog and progress) · **Enables:** Phase 12 (tests an update)

## Goal

Toolchest shows when Strata has published a newer version. Update pulls it and prepares the model with it, and only then replaces the running container. Roll back returns to the version before.

## Files touched

- `internal/api/strata_update.go`, `strata_update_test.go` (new).
- `internal/containerapi/images.go`, `client_test.go` — `RemoveImage`.
- `internal/api/strata_ui.go`, `web/templates/partials/strata_instances.html`.
- `web/apidocs/openapi.yaml`, `docs/api.md`, `docs/guides/strata.md`.

## Steps

1. The versions are those of the dialog (Phase 08, step 4).
2. A row shows "Update to X.Y.Z" when a higher version exists for its flavor. When the version is not the one that toolchest was tested with, the question before the update says: "llama-toolchest was tested with <TestedVersion>. Strata publishes often. Roll back returns to <current version>."
3. When the instance is older than `TestedVersion`, and that is not the newest, the menu also has "Change to the tested version".
4. **Update** runs the save with only the image changed: pull, scan, prepare, store, restart when it ran. A refused prepare leaves the old container running, with the reason in the dialog.
5. **Prepared files.** Most versions use the files that are there. A version that needs others makes its own folder next to the old one, so the disk needs room for both during the update. The dialog shows the size when this happens. The old folder is removed at the end when no instance uses it.
6. **Roll back** is the same save with the image before. It also prepares again, because each version writes its own run config. When the old prepared folder is gone, it is made again.
7. After an update, the library is scanned with the new version, because a new version can know more models.
8. **Old images.** When there are any, the row's menu has "Remove old images", with the size that the engine reports. It removes only images of `ghcr.io/niko1221/strata` that no instance uses as its image or its previous image. Nothing is removed without this action.
9. An update does not change `TestedVersion`. That is a code change, made after the script of Phase 01 has passed with the new version on an NVIDIA card and on asmodean.

## Build gate

- `go build ./... && go vet ./...`
- `make api-test`
- `make docs`

## Test plan

- An update that Strata refuses: the old container still runs, and the store is unchanged.
- An update that needs other prepared files, with two instances on the old ones: the other instance keeps running. With too little disk space, the update is refused and nothing changes.
- Roll back, and roll back again.
- An update of a stopped instance does not start it.
- "Remove old images" keeps the image and the previous image of each instance, and every other image on the machine.
- On asmodean: from 0.2.43 to 0.2.44 and back, with a running instance.

## Commit

`feat(strata): update and roll back the Strata image (#1046)`

## Rollback

Revert the commit. The image can still be chosen in the dialog.

## What changed while building

- **Most of steps 4 to 7 was there already.** Phase 07 made the update and the roll back a save that changes only the image, and the save scans the library with the new image. New here are the buttons, the questions, the size of new prepared files in the progress, the tested version and the old images.
- **The change to the tested version is an action of its own**, `POST /api/strata/instances/{id}/tested`. Basalt has none: its images come from this repo, one at a time.
- **The API for the old images** is `DELETE /api/strata/image/old`, and `GET /api/strata/image` lists them. `web/apidocs/openapi.yaml` stays as it is, because it has only the public routes.
- **An image is old by its ID, not by its name.** An instance can name an image by a digest, or by a name that the user gave it.
- **No removal during a save.** A save has a new image for minutes before the instance names it.
- **The size is "up to".** The engines count the parts that images share for each image.
- **The row does not offer a roll back to an image for another kind of GPU**, which a move of the instance to another card leaves behind. The save would refuse it.

Strata published 0.2.45 to 0.2.47 after the tested 0.2.44. Its scan has the same form in 0.2.47: of the 384 community models from phase 10, 380 have the same answer, and 4 more can start. The setup has the same options and one new one.

The live test on asmodean ([field-test.md](field-test.md)) added four fixes: the engine's slow answers are kept for a minute (`containerapi.Cached`), a refresh of a table leaves a row alone that is in use, the version field of the dialog waits for its list, and the log hides the API key. The first two are for all engines with containers.

The test also found that **image input does not work in Strata 0.2.47** with Qwen4 on a Radeon AI PRO R9700. So 0.2.47 cannot become the tested version. The script of phase 01 has a request with a picture, so it finds this.
