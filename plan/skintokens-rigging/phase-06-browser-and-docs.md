# Phase 06 — Rig it, Try it, and the docs

**Depends on:** Phase 03 (the test motion) and Phase 05 (the jobs) · **Enables:** Phase 07

## Goal

A finished 3D model in the Try it dialog has a **Rig it** button, and a rigging instance has its own **Try it** for a GLB file. Both open the same dialog. It shows the rigged model with a test motion, so that a bad rig is seen before the download. The docs explain rigging.

## Files touched

- `web/templates/partials/rig_try.html` (new) — the dialog.
- `web/static/rig-try.js`, `web/static/model3d-view.js`, `web/jstest/rig_try_test.js` (new).
- `internal/api/js_rig_try_test.go` (new) — runs the script's tests: `make js-test` runs the Go tests whose names end in `JS`. `js_model3d_try_test.go` also loads `model3d-view.js`.
- `web/templates/partials/model3d_try.html`, `web/static/model3d-try.js` — the Rig it button.
- `web/templates/partials/gen_instances.html`, `web/templates/server.html` — the Try it button and the dialog.
- `internal/api/gen_rig_try.go` (new), `internal/api/server.go` — the UI routes, and the list of usable rigging instances.
- `internal/api/gen_instances.go`, `internal/api/gen_images.go` — the list goes into the instance table; the rule for a usable instance is one function for the API and the page.
- `web/templates/help.html` — a short section with `id="rigging"`.
- `docs/guides/rigging.md` (new), `zensical.toml` (the menu, after 3D models).
- `docs/guides/3d-models.md`, `generation.md`, `builds.md`, `docs/concepts.md`, `docs/index.md`, `docs/macos.md`, `README.md` — a line and a link each.

## Routes

Under `/api`, without an API key, like the rest of the browser's routes. They use the code of Phase 05, with addresses under `/api`.

| Route | What |
|---|---|
| `POST /api/gen/3d/rig/jobs` | a job; the dialog sends `model` unless *Automatic* is selected |
| `GET`, `DELETE /api/gen/3d/rig/jobs/{id}` | read, cancel or delete |
| `GET /api/gen/3d/rig/jobs/{id}/model` | the file, with `?bone_names=`. As for 3D models, this route sends no file name, because it would replace the one of the dialog's link |
| `GET /api/gen/3d/rig/jobs/{id}/preview` | the file with the test motion (`glb.WithTestMotion`); only for the viewer. It is made with `serveRigCopy` of Phase 05, so that only one model is read at a time |

## Usable rigging instances

The table of generation instances has an attribute `data-rig-try` with JSON: the upload limit in MiB (`rigFileLimit`), the rigging instances that can take a job now, each with its name, GPU and model set, and whether there are others that cannot. The page refreshes the table every 5 seconds, so Rig it and the choice of the instance follow a change without a page reload. The rule for "can take a job" is the one of the API (`genUnusable`).

## Dialog

- **Model**: from Rig it, a line with the name of the 3D model. From Try it, a file field that also takes a dropped GLB file. Each dialog adds its own handlers for dropped files, once, so it does not matter which one opens first.
- **Instance**: a choice, shown only when more than one rigging instance can be used. From Try it, the row's instance is selected. From Rig it, *Automatic* is selected: toolchest takes the usable instance whose GPU has the fewest jobs. *Automatic* sends no `model`. It must not send the set ID: the first instance has the same name by default, and an instance wins over a set. *Automatic* is offered only when the usable instances have one model set; otherwise the first instance is selected. When the choice is hidden, Try it sends the row's instance, and Rig it sends no `model`.
- **Seed**: empty for a random one. Tooltip: "Another seed gives another rig. Try a few when the model bends in the wrong place. A simple character changes little; one that holds or wears something can change a lot."
- **Rig model** starts the job. A file above the limit is refused in the browser, before the upload. Before the job exists, the status line says "Sending the model" for a file, or "Checking the model" for a 3D job. Then it says "Waiting for the GPU (position 2)", "Making the skeleton and the skin weights", "Putting the rig into the model", "Done. Loading the preview", then "Done" or the error. The preview has no time limit in the browser, because it can wait until another model has been read.
- **The result**: the viewer with the preview, and under it:
  - **Test motion**, a switch, on at first. Off shows the file as it is downloaded, standing still.
  - The facts: joints, "human-like skeleton" or "other skeleton", file size, seed.
  - **Bone names**: Mixamo, Godot, or none. It only changes the download link, and does not load the viewer again. For a skeleton that is not human-like it shows None and is disabled: "Toolchest names the bones of human-like skeletons only."
  - **Download GLB**, named after the source and the seed of the rig, because that is what differs between two tries: `goblin-s42-rigged.glb`.
- A line under the fields: "Takes about 20 seconds on a Radeon AI PRO R9700, and up to twice as long for a skeleton with many joints. Swords, capes and other held things often bend with the body. Make the character without them, or try a few seeds."
- Closing the dialog does not stop the job; **Cancel job** does. The last job of each source is kept in the tab's `sessionStorage`, as in the 3D dialog.

## Steps

1. **Rig it** in `model3d_try.html`, next to the download link of a finished model. It opens the rig dialog with the 3D job's ID. When no rigging instance can be used, the button is disabled, with the tooltip "Download SkinTokens and add an instance on this page first." When there is one, but it is disabled or not measured: "No rigging instance is ready. Enable or measure one on this page first."
2. **Share the viewer code.** Loading `<model-viewer>`, the file size text, the name of the download, the common status texts, the saved jobs, the reads of a running job and the dropped files are in `model3d-try.js` today. Move them to `web/static/model3d-view.js`, and use them from both scripts. `server.html` loads it before them.
3. **The viewer** gets `autoplay` and the preview's address. It respects `prefers-reduced-motion`: the switch is then off at first. The camera stands a little to the side and farther away than the viewer's default, so that a leg that swings forward shows and the arms stay in the picture.
4. **Help.** Two or three sentences and the link, built with `docsURL`.
5. **Docs page** `docs/guides/rigging.md`, with explicit ids on the headings the app links to:
   - What a rig is and what toolchest makes, with pictures of a model standing and moving.
   - Setup: build, download, instance, Measure. Why the instance has no Start button, and when it holds its memory.
   - From a picture to a rigged character: both steps in the browser and with `curl`.
   - Models that work well: one character, arms away from the body (T-pose or A-pose), no weapons, cape or long hair. Both poses were tested with the real engine in this phase.
   - How to judge a rig, and what to do about a bad one: a few other seeds, another pose, a model with fewer faces. Say what the seed test found: a simple character hardly changes, and for the knight 2 of 10 seeds kept the sword stiff. Four seeds did not save the goblin's mace, so the page does not promise that a seed helps.
   - Bone names. In Godot: import with the humanoid bone map. In Blender and Unity: what the Mixamo names are good for. The names do not turn the bones: an animation still has to be fitted to this skeleton (retargeting). Fingers keep `bone_N`.
   - Files that are refused, and how to make them fit.
   - Limits: no weights for an existing skeleton, no animations; Metal and Vulkan are not tested in toolchest (Phase 07 tests Vulkan and changes this line).
   - Licences: the engine Apache-2.0, the weights MIT.
6. **Tests.**
   - JS: a file or a 3D job is needed; the status texts; a finished job sets the viewer and the download link; the switch changes between the two addresses; the bone names change only the link; a skeleton that is not human-like disables the choice; cancel; an error from the server shows; Rig it is disabled without an instance; what is sent as `model`: nothing with *Automatic* and from Rig it with the choice hidden, and the row's instance from Try it.
   - Go: the routes work without the API key and give `/api` addresses; the preview has an animation and the model has none; the Try it button shows only on an enabled rigging instance with a reservation.

## Build gate

`gofmt -l .` prints nothing; `go vet ./...`; `go test ./...`; `make js-test`; `make docs`.

## Test plan

- The automated tests above.
- In a browser, on asmodean and after asking the user: make a model at 512, press Rig it, watch the motion, switch it off, try another seed, download with each kind of names. Then Try it with the golem and with a file that is refused. At desktop size and at phone size (375 px). Take the docs pictures here.
- The browser's network list shows no request to another host.

## Commit

`feat(web): rig 3D models on the Server page, with docs`

## Rollback

Revert the commit. The API of Phase 05 keeps working. The docs page and its menu line go away together, so no link breaks.
