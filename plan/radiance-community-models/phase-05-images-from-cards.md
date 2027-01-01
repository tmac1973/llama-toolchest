# Phase 05 — Images from the card

**Depends on:** Phase 02 (`InstanceYAML`, the merge, the result line) and Phase 03 (every row of the dialog has the card's block) · **Enables:** Phase 06

## Goal

toolchest finds the image that a model card runs its model with, for all 33 cards of the survey that name one, and shows it before the download. In the instance dialog, **Use this image** puts a public image under **Image**. With that image chosen, **Use these** also takes the settings that stock Radiance does not know. For an image that exists only on its author's machine, toolchest says so and offers nothing.

## Files touched

- `internal/radiance/cardimage.go` (new) — finds the image in a card's text.
- `internal/radiance/cardsettings.go`, `cardkeys.go` — the image comes from there; the settings of a fork.
- `internal/containerapi/images.go` — names with a digest.
- `internal/api/radiance_models.go` — the route for a repo's image.
- `internal/api/radiance_card.go` — the image also without settings.
- `internal/api/radiance_ui.go` — names with a digest; the size text of a pull.
- `internal/api/server.go` — the route.
- `web/templates/partials/radiance_models.html`, `radiance_instances.html`, `web/templates/server.html` — the line, the button and its script.
- `internal/radiance/cardimage_test.go` (new) with `internal/radiance/testdata/card_images.json` (new), `cardsettings_test.go`, `internal/containerapi/images_test.go`, `internal/api/radiance_models_test.go`, `radiance_card_test.go`, `web/jstest/radiance_form_test.js` — tests.
- `docs/guides/radiance.md` — "Settings from the model card", "Radiance models", "Security", the API table.

## Steps

1. **Find the image.** `CardImage(card string) (ref string, local bool)` replaces `otherImage`. A name counts only with a tag or a digest (`@sha256:` and 64 hex digits), and only when no `/` follows it, which would make it a link to a branch. It looks at:
   - in code blocks, with continued lines joined: the value of an `image:` line, and the image names in a line that has `docker` or `podman` with `run`, `pull` or `create`;
   - anywhere in the card: names with "radiance" in the repository's name and at least one `/`.

   Lines that start with `FROM` do not count: they name what an image is built from. Neither does the stock image, with or without `docker.io/`.

   **Local** is a name whose registry is `localhost`, or that has no `/`, such as `radiance:tree`. Of several names it takes the first public one with "radiance" in it, then any public one from a command or an `image:` line, then a local one.
2. **Where it is used.** `CardSettings.Image` is the full name with its tag or digest (until now without a tag), and `ImageLocal` is new. `radianceCardSource` sets both from the README in every case, as it does `Plugins`: also when the settings come from a config file, and when there are none. `handleRadianceModelCard` shows the block when there is only an image.
3. **Before the download.** `GET /api/radiance/models/image?repo=<Owner/name>` answers `{"image": "ghcr.io/pearcenator/radiance-tp4-lab:latest", "local": false}`, with an empty `image` when the card names none or cannot be read. In a repo's file list, one line above the table loads it with htmx after the list shows:
   - public: "The model card runs this model with the image `…`, not with the stock one. You can choose it in the dialog of an instance."
   - local: "The model card runs this model with `…`, an image that its author built. It cannot be downloaded. The card may say how to build it.", with a link to the card.
4. **In the dialog.** The block of the card says:
   - public: "The card runs the model with the image `…`, not with the stock one. The model or its settings may need it. **Use this image**", and under it in the muted colour: "The image is code from a third party. It can use the GPUs, this instance's API key and your models (read-only). It runs all models of this instance."
   - local: the text of step 3, without a button.

   **Use this image** calls `radianceUseImage(btn)`. It selects **Other image…**, writes the name into the field, shows the field, and sends the `change` event of both, so the list of plugin builds and the notes follow. Nothing is pulled or saved until the user saves. The save then pulls the image, reads its plugins and runs its `--check`, as for any image.
5. **Settings that only the fork knows.** The keys of the model, and those of `memory` and `scheduler`, that the help text does not have. `CardSettings` gets three fields for them:
   - `ForkKeys`, their names, for the texts;
   - `ForkYAML`, the whole `ExtraYAML` with the fork's keys of the model added;
   - `ForkInstanceYAML`, the whole `InstanceYAML` with the fork's keys of `memory` and `scheduler` added.

   So the script uses one pair of texts or the other, and merges nothing itself. These rules apply:
   - On a `docker run` or `podman run` line, only flags after the image's name count; those before it are the engine's own.
   - A value that names a file of the repo is the path of the downloaded copy, as `UseRepoFiles` already works it out. Any other value that is a path is left out, and is listed as "a path on the card author's machine".
   - The three are filled only when the card names an image, public or local: a user can have a build of the same name. A card that has only such keys counts as usable, so it gets the button **Use these**. Without any such key, `ForkYAML` and `ForkInstanceYAML` are the same texts as `ExtraYAML` and `InstanceYAML`, so **Use these** never loses the card's other settings.

   The button **Use these** gets them as `data-fork-yaml` and `data-fork-instance-yaml`, and the image as `data-image`. When the dialog's image is the same repository as the card's, `radianceUseCard` uses them in place of `data-yaml` and `data-instance-yaml`: one goes into the row, the other to the merge route of Phase 02, in one call. `radianceSameImage(a, b)` compares without tag, digest and `docker.io/`.

   The line under the button names them: "This image's own settings: place-shadow-slots." With another image, "Not used" lists each with the reason "not a key in Radiance 2.14.0; Use these takes it when the instance uses the image from the card". When the user presses **Use this image** after **Use these**, the result line says: "Press Use these again to take the settings that only this image knows: place-shadow-slots."
6. **Names with a digest.** `splitRef` and `radianceSplitImage` treat what follows `@` as the digest, not the last `:`. `PullImage` sends `fromImage=<name>` and `tag=sha256:…`, which Docker and Podman both take. Today a name with a digest is cut in the wrong place. `radianceImageWithTag` replaces a digest too.
7. **The size of a pull.** The save's progress says "about 1 GB" for every image. It says so only for the stock image now.
8. **Docs.** "Settings from the model card" gets "An image of its own", with the button, the fork's settings and the local images. "Radiance models" gets the line of the file list. "Security" gets a bullet: other images are native code from third parties, with the same reach as plugin sets, and toolchest runs one only after you save an instance with it. The API table gets the route.

## Build gate

`gofmt -l .` prints nothing; `go vet ./...`; `go test ./internal/radiance/ ./internal/containerapi/`; `make api-test`; `make js-test`; `make docs`.

## Test plan

- `card_images.json` is made from the cards of the plan's `testdata/survey.json`, each read once at its revision. It has the 33 cards that name an image, each with the repo, the lines around each image name, and the expected answer: 21 public, 12 local. It also has cards that must give nothing: the stock image only, a `FROM` line only, `quay.io/repository/wvdschel/radiance` (a web page), and `ominiverdi/radiance:feature/unlimited-svg-214` (a branch).
- The image of a card whose settings come from a config file, and of a card without settings.
- The route: public, local, none, and a card that answers 401 (empty, no error).
- `splitRef` and `PullImage`: a tag, a port without a tag, a digest, a port with a digest.
- The fork's settings: `place-shadow-slots` from a YAML block and from a command line, `--pull always` before the image (not taken), a path, and a card that names no image (not taken).
- JavaScript: `radianceUseImage` with a stock image and with another one chosen before; `radianceSameImage`; **Use these** with the card's image, with another tag of it, and with the stock image.

## Commit

`feat(radiance): offer the image that a model card names (#1110)`

## Rollback

Revert the commit. An instance that uses such an image keeps it, because **Other image** existed before.
