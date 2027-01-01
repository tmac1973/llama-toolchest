# Phase 05 — Update the image and the set together

**Depends on:** Phase 04 · **Enables:** Phase 07 (the update test)

## Goal

**Update** on an instance with radiance-ktq moves the image and the set in one step, and only to a Radiance release that radiance-ktq has a build for. The row also shows a newer build for the same release, with its own **Update** button. Nothing changes until the user presses a button.

## Files touched

- `internal/api/radiance_instance_updates.go` (new) — which updates an instance can get, their buttons in the row, `handleRadianceUpdateImage` (moved here), a new handler for the set alone, the wait for the download.
- `internal/api/radiance_ui.go`, `internal/api/radiance_instances.go` — the row's field, the download step in `runRadianceSave`, one answer to the API for an edit and an update.
- `internal/radiance/ktq.go`, `internal/radiance/pluginsets.go` — `KTQSetBuild` reads the build from a set's name, `CompareVersions`.
- `internal/api/server.go` — `POST /api/radiance/instances/{id}/update-plugins`, before the `/{id}/{action}` route.
- `internal/api/instance_row.go`, `web/templates/partials/instance_row.html` — the save phase `plugins`.
- `web/templates/partials/radiance_instances.html` — the row.
- `internal/api/radiance_instance_updates_test.go` (new) — tests.
- `docs/guides/radiance.md` — "Updates and roll back", the JSON API.

## Steps

1. **What an instance can get.** `func radianceUpdates(inst radiance.Instance, version string, tags []containerapi.Tag, builds []radiance.KTQBuild) radianceUpdateOffer` is a pure function. `version` is the image's Radiance version (`radianceImageVersion`).
   - `type radianceUpdateOffer struct{ ImageTag string; Set *radiance.KTQBuild; Waiting string; NewBuild *radiance.KTQBuild }`.
   - **No set, or a set that is not radiance-ktq:** `ImageTag` is what `radianceImageInfo` gives today. For a hand-made set the check then decides, so an update that does not fit is refused and nothing changes.
   - **radiance-ktq:** look at the Hub tags that are versions and newer than `version`, by number and not by the day of the push, newest first. The first one with a build is `ImageTag`, and its newest build is `Set`. When the newest tag has no build, `Waiting` names it.
   - An image from another repo than `stilldeadcode/radiance` never gets an `ImageTag`, as today: its owner's releases are not on that list. It can get `NewBuild`.
   - `NewBuild` is the newest build for the instance's own `version`, when it is newer than the set's build, or when the set is for another release.
   - With an unknown `version` or an empty list of builds, a radiance-ktq instance gets no offer. The image alone is never offered to it.
2. **The row.**
   - `ImageTag` with `Set`: "update available: 2.15.0 with plugins r0.8.0" and **Update**. The confirm text names the image and the set it moves to, and says that Roll back returns to both.
   - `Waiting`: "Radiance 2.16.0 is out. radiance-ktq has no build for it yet." No button.
   - `NewBuild`: "plugin update: r0.7.20" and **Update**, with its own confirm text.
   - The section reads both lists from their caches without waiting, as it does for the tags today. It asks the site of radiance-ktq only when an instance uses radiance-ktq.
3. **Update of both.** `handleRadianceUpdateImage` takes its target from `radianceUpdates`. It sets the new image and the new set, and `PrevImage` and `PrevPlugins` to the old pair. When nothing is offered it answers 409 with the reason: "already runs the newest image"; the `Waiting` text; "The Radiance version of <image> is not known, so the plugin build that fits is not known."; or, when the list of builds is empty, 502 with the error of the site.
4. **Update of the set.** `handleRadianceUpdatePlugins` does the same with `NewBuild` and leaves the image. `PrevImage` is then the same image and `PrevPlugins` the old set, so Roll back returns to the old build. Without a new build it answers 409.
5. **The download inside a save.** `radianceSaveJob` gets `IsUpdate`, which both handlers set. The build to have on the disk comes from the name of the new set (`KTQSetBuild`). `runRadianceSave` runs a new phase `plugins` after the image pull and before the check:
   - Nothing to do when the set is on the disk already.
   - Otherwise it calls `startKTQDownload` and asks `ktqDownloadView` every half second. `downloading` and `unpacking` go on, with the percentage in `Line`. `done` ends the phase. Every other state ends the save with an error: the reason of `failed`, or "The download was stopped." for `unfinished` and `missing`. The wait ends with an error after 30 minutes; the download itself goes on.
   - A failure ends the save as a failed image pull does: the dialog shows the reason, and the instance keeps its image and its set.
   - `instance_save_busy` shows "Getting the plugin set radiance-ktq r0.8.0…" for this phase, and `Busy` includes it.
6. **A change during the wait.** `runRadianceSave` stores the copy of the instance that it got at the start, and a download makes that copy older than today. With `IsUpdate` it reads the stored instance again right before it saves:
   - When the image, the set, the environment or the config file (`Placement.Config`) are not those of `old`, the save ends with "Radiance instance main was changed during the update, so it was not updated. Try again." The dialog then shows the stored instance with the new image and set chosen, so a save from there keeps the change.
   - Otherwise it takes the stored instance and sets only the image, the set and the two values for Roll back. A Lock or a new idle time set in the meantime stays.
7. **After the check**, the save restarts a running instance (Phase 03). A stopped one stays stopped.
8. **Tests.**
   - `radianceUpdates`: no set; a hand-made set; radiance-ktq with a build for the newest tag; with a build only for the tag before it (both `ImageTag` and `Waiting`); with none; a new build for the same version; `r0.7.10` after `r0.7.9`; an unknown version; an empty list of builds; the tag `latest` in the list; an image from another repo (only `NewBuild`).
   - Update of both on a running instance: one pull, one download, one restart; the store has the new pair and the old pair.
   - The new set is refused by the check: the store is unchanged and the container has no stop call.
   - The download fails, or is paused: the same.
   - The instance gets a Lock during the download: it is still locked afterwards. It gets another context: the update ends with the message, and the new context stays.
   - Update of the set alone, then Roll back: the old build is back, the image never changed.
   - `POST …/update-plugins` without a new build: 409.
   - The row's texts for each case.
9. **Docs.** "Updates and roll back" describes both updates, the waiting line, and that old builds stay on the disk until the user deletes them on the Models page. The API table gets the new route and says what `update` does for an instance with radiance-ktq.

## Build gate

`gofmt -l .` prints nothing; `go vet ./...`; `make api-test`; `make js-test`; `make docs`.

## Test plan

- The automated tests above.
- By hand in Phase 07: 2.13.0 with `r0.7.14` to 2.14.0 with the newest build, on a running instance, then Roll back.

## Commit

`feat(radiance): update the image and its plugin set together (#1076)`

## Rollback

Revert the commit. The **Update** button then moves only the image again, and the check from Phase 02 refuses that for an instance with a set, so no instance breaks. Instances keep their images and sets.
