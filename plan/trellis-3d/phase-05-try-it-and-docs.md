# Phase 05 — Try it dialog and docs

**Depends on:** Phase 03 (the resolution limit) and Phase 04 (the job code) · **Enables:** Phase 06

## Goal

Each trellis instance that is enabled and has a reservation has a **Try it** button on the Server page, as sound-effect instances do. It opens a dialog where the user chooses a picture, makes a 3D model, turns it around in the browser and downloads it. The Help page and the docs describe image to 3D.

## Files touched

- `web/static/model-viewer.min.js` (new) — `@google/model-viewer` 4.4.0, `dist/model-viewer.min.js`, 1,069,272 bytes, Apache-2.0.
- `web/static/VENDORED.md` — its line, with the version and the licence.
- `web/templates/partials/model3d_try.html` (new) — the dialog, like `sound_try.html`.
- `web/static/model3d-try.js` (new) — choose, submit, poll, show; `web/jstest/model3d_try_test.js` (new).
- `web/templates/partials/gen_instances.html`, `web/templates/server.html` — the button and the dialog.
- `internal/api/gen_instances.go` — the dialog's data for the row (`TryJSON3D`: the limit, the defaults, the note).
- `internal/api/gen_3d.go`, `internal/api/server.go` — UI routes outside the API key, like the rest of `/api`: `POST /api/gen/instances/{id}/3d`, and `GET`, `DELETE` and `GET …/model` under `/api/gen/3d/jobs/{id}`. They call the same code as `/v1/3d/jobs`.
- `web/templates/help.html` — a short section with `id="image-to-3d"` and a "More in the docs" link.
- `docs/assets/3d-models/goblin.png` and `docs/assets/3d-models/goblin-model.png` (new) — trellis.cpp's test picture (MIT, credited on the page) and a screenshot of the model that the dialog made from it.
- `docs/guides/3d-models.md` (new), `zensical.toml` (nav, after Sound effects), `docs/guides/generation.md` (a link), `docs/guides/builds.md` (Phase 01 wrote there that nothing uses the build yet; take that sentence out), `README.md` (the engine list).

## Dialog

- **Picture**: a file field that also takes a dropped file, with a small preview. Accepts PNG, JPEG and WebP.
- **Resolution**: 512, 1024, 1536. 1024 is selected, or the instance's limit when that is lower. Choices above the limit are disabled, with the tooltip "Measure the instance at this resolution first."
- **Faces**: a number, empty for the default of the resolution. Tooltip: "The most triangles the model may have. 5,000 to 25,000 suits most game props."
- **Seed**: empty for a random one.
- **More options** (closed at first): texture size, texture format, normal map, background removal, UV layout.
- **Make 3D model** submits. The dialog then shows the job's phase in plain words:

  | `phase` | Text |
  |---|---|
  | `queued` | "Waiting for the GPU (position 2)" |
  | `starting` | "Starting trellis-server" |
  | `preparing` | "Preparing the picture" |
  | `structure` | "Finding the rough shape" |
  | `shape` | "Building the surface" |
  | `texture` | "Painting the texture" |
  | `finishing` | "Reducing and packing the model" |

- **The result**: the model in `<model-viewer>` with mouse and touch control; its triangles, file size and seed; **Download GLB**, with a file name from the picture's name and the seed, such as `goblin-s42.glb`.
- Closing the dialog does not stop the job. **Cancel job** does.
- A line under the fields: "A 1024 model takes about 2 to 6 minutes on a Radeon AI PRO R9700. Complex objects take longer." The DINOv3 licence link is next to it.

## Steps

1. **Viewer.** Copy the file from the npm package and check its size and version. Load it with a `<script type="module">` that `model3d-try.js` adds the first time the dialog opens, so other pages do not load a megabyte. The file names two outside addresses, decoders for Draco and Basis textures. It asks for them only when a GLB uses those formats, and trellis.cpp's GLBs use neither. Use `camera-controls`, a neutral background, no AR button and no automatic turning.
2. **UI routes** with the same submit, check and job code, and `model_url` under `/api`.
3. **Dialog and script.** Follow `sound-try.js` for polling, errors and reopening on a running job. The viewer's `src` is the job's `model_url`.
4. **Help.** Two or three sentences and the link, built with `docsURL`.
5. **Docs page** `docs/guides/3d-models.md`, with explicit ids on the headings the app links to:
   - What it makes, with the goblin picture and the model made from it.
   - The two sets, with times and VRAM from the hand test, and why complex objects take longer.
   - Setup: build trellis.cpp, download a set, add an instance, Measure and what the resolution limit means.
   - Tips for the picture: one object, all of it in view, on a plain or transparent background, upright. Phone pictures that carry a rotation mark must be saved upright first. Make the picture with an image model when you start from text.
   - Models for games: a face limit, a texture size, PNG or WebP textures, the normal map.
   - The API with a `curl` example, and a link to `docs/api.md`.
   - Limits: complex objects can need more memory than Measure saw; for very complex objects at 1536 the engine paints the texture with its smaller model, so it has less detail; Metal is not tested.
   - Licences: TRELLIS.2 and BiRefNet MIT; DINOv3 under Meta's DINOv3 License, with the link and the kinds of use it does not allow.
6. **Tests.**
   - JS: a file is needed before submit; choices above the limit are disabled; each stage has its text; a finished job sets the viewer's `src` and the download link; cancel; an error from the server shows.
   - Go: the UI routes work without the API key and give `/api` addresses; the button shows only on an enabled trellis instance with a reservation.

## Build gate

`gofmt -l .` prints nothing; `go vet ./...`; `go test ./...`; `make js-test`; `make docs`.

## Test plan

- The automated tests above.
- In a browser, on asmodean and after asking the user, at resolution 512 (about 1.5 minutes per model): choose a picture, make a model, turn it, zoom, download it, close and open the dialog while a job runs and after it. Do this at desktop size and at phone size. Take the docs screenshot here.
- The browser's network list shows no request to another host.
- The docs build with the new page in the nav, and the links from the app reach the right headings.

## Commit

`feat(web): try image to 3D on the Server page, with docs`

## Rollback

Revert the commit. The API from Phase 04 keeps working without the dialog. The docs page and its nav line go away together, so no link breaks.
