# Phase 10 — Image update and roll back

**Depends on:** 02 (published image), 07 (the save), 08 (dialog and progress) · **Enables:** Phase 11 (tests an update)

## Goal

Toolchest shows when a newer Basalt image exists on GHCR. Update pulls it, checks the instance's config with it, and only then replaces the running container. Roll back returns to the image before.

## Files touched

- `internal/containerapi/ghcr.go` (new) — `GHCRTags`.
- `internal/containerapi/ghcr_test.go` (new).
- `internal/api/basalt_update.go` (new) — the tag cache, the update and the roll back.
- `internal/api/basalt_update_test.go` (new).
- `internal/api/basalt_ui.go`, `web/templates/partials/basalt_instances.html` — the tag choice, the Update button and Roll back.
- `web/apidocs/openapi.yaml`, `docs/guides/basalt.md`.

## Steps

1. `GHCRTags(ctx, "tmac1973/basalt")` gets an anonymous token from `ghcr.io/token` and reads `/v2/<repo>/tags/list`. Both work today without a login for the public ACE Music package. It follows the `Link` header for more pages, up to 1,000 tags. The answer has no dates, so the function returns names only.
2. The list keeps names of the form `X.Y.Z` and sorts them by version, newest first. It is cached for 10 minutes, and a failed lookup for 1 minute, as `radianceTags` does.
3. The dialog's image field offers these tags for our repository, and accepts any other image as text.
4. A row shows "Update to X.Y.Z" when its image is from our repository and a higher version exists. Another image, a tag that is not a version, or a failed lookup shows no button.
5. **Update** is `POST /api/basalt/instances/{id}/update`. It runs Phase 07's save with the newest version as the image: pull, check, store, restart if it runs. The button asks first when the instance runs. The JSON route waits to the end, as an edit does. The buttons run the save in the background and open Phase 08's progress view, for Roll back too. A refused config leaves the old container running and shows Basalt's messages. This is the case that matters, because upstream has removed settings between versions.
6. **Roll back** is `POST /api/basalt/instances/{id}/rollback`. It swaps `Image` and `PrevImage` through the same save, and asks first in the same way. It is offered whenever `PrevImage` is set, also after a tag was changed by hand in the dialog.
7. An update does not change `DefaultImage`. That is a code change, made after the new image has been tested on baphomet.

## Build gate

- `go build ./... && go vet ./...`
- `go test ./internal/containerapi/ ./internal/api/ -run 'GHCR|Basalt'`
- `make docs`

## Test plan

- A fake registry: the token step, two pages, 403 for a missing package, and a timeout.
- Sorting: 0.11.0 is newer than 0.9.0. `latest` and `sha-…` are left out.
- Update with a config that the new image refuses: the old container still runs, and the store is unchanged.
- Update of a stopped instance changes the image and does not start it.
- Roll back returns to the first image, and a second Roll back goes forward again.

## Commit

`feat(basalt): update and roll back the Basalt image (#1010)`

## Rollback

Revert the commit. `prev_image` in the store is ignored, and the image can still be typed in the dialog.
