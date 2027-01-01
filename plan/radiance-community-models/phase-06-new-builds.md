# Phase 06 — New builds of other images

**Depends on:** Phase 03 (the store's version 2) and Phase 05 (names with a digest) · **Enables:** Phase 07

## Goal

For an instance with an image other than the stock one, toolchest compares the build on the disk with the one that the registry has under the same tag. A difference shows on the instance's row with an **Update** button. The instance then runs that exact build, named by its digest, so **Roll back** can go back to the one before, and another instance on the same tag does not change.

## Files touched

- `internal/containerapi/digest.go` (new) — the digest of a tag in a registry.
- `internal/radiance/types.go` — the digests and `ImageRef`.
- `internal/radiance/spec.go`, `manager.go`, `plugins.go`, `check.go` — use `ImageRef`.
- `internal/api/tag_cache.go`, `server.go` — a cache of digests by image name.
- `internal/api/radiance_instance_updates.go`, `radiance_instances.go`, `radiance_ui.go` — the offer, the update, Roll back, and edits.
- `web/templates/partials/radiance_instances.html` — the tooltip of the image.
- `internal/containerapi/digest_test.go` (new), `internal/radiance/manager_test.go`, `radiance_test.go`, `internal/api/radiance_instance_updates_test.go`, `radiance_instances_test.go`, `internal/radiance/radiancetest/fake.go` — tests.
- `docs/guides/radiance.md` — "Updates and roll back", the API table.

## Steps

1. **Ask the registry.** `RemoteDigest(ctx, ref string) (string, error)` in `internal/containerapi`:
   - The name goes through `QualifyRef` and `splitRef`; no tag means `latest`. `docker.io` and `index.docker.io` mean the host `registry-1.docker.io`.
   - `HEAD https://<host>/v2/<name>/manifests/<tag>`, with `manifestTypes` as `Accept`. A `HEAD` does not count as a pull on Docker Hub.
   - On 401 it reads `WWW-Authenticate: Bearer realm=…,service=…,scope=…`, gets a token from the realm without a login, and asks once more. The realm must be `https`. The token goes only to the registry's own host.
   - The answer is the header `Docker-Content-Digest`, which must match `^sha256:[0-9a-f]{64}$`. All together it takes at most `registryTimeout` (10 seconds).
   - Names with a digest, without a `/`, or with the registry `localhost` give an error at once, without a request.
2. **The instance stores digests.** `Instance` gets `ImageDigest` (`image_digest`) and `PrevImageDigest` (`prev_image_digest`), both empty when they are not set. `ImageRef()` is `Image` without a digest, else `<name without the tag>@<digest>`. An instance without a digest runs by its tag, as today: same spec, same label, same hash.
   - `EnsureImage`, `InspectImage`, `ImageExists`, the specs of the server, the check and the plugin list, and the container's label `LabelImage` all use `ImageRef()`. Texts for the user use `Image`.
   - The store's version stays 2: the new fields are optional.
3. **The offer.** `radianceUpdateOffer` gets `NewDigest`. For an image whose repository is not the stock one, `radianceUpdatesOf` asks the cache for the digest of the tag. With a stored `ImageDigest`, there is a new build when the two digests differ. Without one, there is a new build when the image on the disk (`InspectImage(Image)`) has `RepoDigests`, and none of them ends in `@<digest>`. Without a stored digest, an image that is not on the disk or has no `RepoDigests` gives no offer. Neither does a registry that cannot be read.
   - The cache has one `imageTags[string]` for each image name, so it keeps the rules of the tag lists: an answer counts for 10 minutes, a failure for 1 minute, and a page never waits for it. An entry that no instance uses any more is dropped.
   - The update route asks the registry itself when the cache has no fresh answer, and waits for it, at most `registryTimeout`. Only pages use the cache without waiting.
   - Such an instance does not need the tags of Docker Hub, so `handleRadianceUpdateImage` does not read them for it.
4. **The row.** The text is "new build of latest", the tooltip "The registry has a newer build under this tag." The button is **Update**, and its question: "Update coder to the new build of ghcr.io/pearcenator/radiance-tp4-lab:latest? llama-toolchest gets the image and checks the config with it first. Then the instance restarts, and its models unload. Roll back goes back to the build it uses now." The image's label has a tooltip with the first 12 characters of the digest when one is stored.
5. **The update.** It goes through the same route, `POST /api/radiance/instances/<id>/update`, and the same save as other updates:
   - `radianceMoved` takes an image, a digest and a plugin set. The new digest becomes `ImageDigest`. The one before becomes `PrevImageDigest`; when the instance had none, that is the digest in `RepoDigests` of the image on the disk whose name is the same repository.
   - The pull is of `<name>@<digest>`. The tag on the disk does not move, so another instance on the same tag stays on its build and gets its own offer.
   - The plugin set stays. When it does not fit the new build, the check refuses, and nothing changes.
   - `radianceEdited` and the comparison of a saved instance with the old one (`runRadianceSave`) use `ImageRef()`, so the instance restarts although the name is the same. The text is "Saved. The instance restarts on the new build of latest."
   - Without an offer the route answers the first of these that fits:
     - 409 "The image is fixed to one build by its digest." for a name with a digest;
     - 409 "… is a local build. There is no registry to ask for a newer one." for `localhost`, a name without a `/`, and an image on the disk without `RepoDigests`;
     - 409 "The image … is not on the disk yet. Starting the instance gets its newest build." when it was never pulled and no digest is stored;
     - 502 with the registry's error when it could not be read;
     - 409 "Radiance instance … already runs the newest build of …" when the digests are the same.
6. **Roll back** swaps the two digests with the two images. `RollbackTo` says "the build of latest from before (sha256:3f9a1c20b7de)" when only the digest differs. The pull is by digest again; a registry that has deleted the old build gives its error, when the build is no longer on the disk either, and the instance stays as it is.
7. **Edits.** `carryStoredFields` keeps `ImageDigest` when the edit has the same `Image`. Another image empties it, and the old pair goes to `PrevImage` and `PrevImageDigest`. The dialog and the API cannot set a digest field; a user who wants a fixed build writes `name@sha256:…` as the image.
8. **Docs.** "Updates and roll back" gets "Images other than the stock one": what is compared, that the instance then stays on that exact build, and that `docker image prune` or `podman image prune` can remove a build that only has a digest, so that it is pulled again at the next start. The API table gets `image_digest`, `prev_image_digest` and the answers of `update`.

## Build gate

`gofmt -l .` prints nothing; `go vet ./...`; `go test ./internal/containerapi/ ./internal/radiance/`; `make api-test`; `make docs`.

## Test plan

- `RemoteDigest` against a local registry server: with and without a token, a realm with `http` (refused), a wrong digest header, 404, 429, a server that hangs (ends after the limit), and the three names that send no request.
- `ImageRef` with a tag, a port and a digest. The spec, label and hash of an instance without a digest are the same as before (golden test).
- The offer: the same digest, another one, an image that is not on the disk, a local build, a registry error, and the stock image (never). The route gives each of the five answers of step 5, and updates with an empty cache.
- Two instances on one tag: one is updated, and the other keeps its spec and its offer.
- Update, then Roll back, then Roll back again: image, digest and plugin set each time.
- An edit that keeps the image keeps the digest; another image empties it; `PUT` with an `image_digest` of its own has no effect.
- A new build that the plugin set does not fit: refused, and the instance is unchanged.
- The manager adopts a running container that was started by digest.
- The Server page does not wait for a registry that hangs.

## Commit

`feat(radiance): offer new builds of images other than the stock one (#1110)`

## Rollback

Revert the commit. An instance with a stored digest then runs by its tag again: toolchest replaces its container at the next start, with the build that the tag has on the disk, or pulls it.
