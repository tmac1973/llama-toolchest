# Image to 3D with trellis.cpp (issue #1077) — Project Overview

## Problem

llama-toolchest makes images, video, music, sound effects and speech, but no 3D models. A game maker who draws a character or a prop with an image model has to leave the server to turn that picture into something a game engine can load.

[trellis.cpp](https://github.com/pwilkin/trellis.cpp) is a C++/ggml port of Microsoft's TRELLIS.2-4B. It takes one picture of an object and makes a textured 3D model as a GLB file. It has an HTTP server (`trellis-server`), needs no Python, and builds for ROCm, CUDA, Vulkan and Metal. A hand test on an R9700 on 2026-12-31 passed. This plan adds it as a new generation kind, built like the audio.cpp kind (`plan/audiocpp-sfx/`).

### What the hand test found

Radeon AI PRO R9700 (asmodean, GPU 1), seed 42. The peak is the whole card's use. It includes the 80 MiB that the empty card shows, which Measure does not count.

| Backend, weights | Picture | Resolution | Time | Peak VRAM | Peak RAM |
|---|---|---|---|---|---|
| ROCm, F16 | goblin (complex) | 512 | 81 s | 3.6 GiB | 2.8 GiB |
| ROCm, F16 | goblin | 1024 | 377 s | 6.4 GiB | 5.7 GiB |
| ROCm, Q8 | goblin | 1024 | 373 s | 5.9 GiB | 5.8 GiB |
| ROCm, F16 | goblin | 1536 | 873 s | 13.4 GiB | 11.3 GiB |
| ROCm, F16 | knight (simpler) | 1024 | 141 s | 4.7 GiB | 2.8 GiB |
| ROCm, F16 | knight | 1536 | 332 s | 6.5 GiB | 5.7 GiB |
| Vulkan, F16 | goblin | 1024 | 448 s | 5.0 GiB | 5.1 GiB |

- **Time and VRAM depend on the object**, not only on the resolution. A measurement needs a complex picture.
- **Two servers that share `/tmp` mix up their jobs.** Both write `trellis-req-0.png`, and one request returned the other one's model. Each instance needs its own `TMPDIR`.
- **A running job cannot be cancelled** (`DELETE` answers 409). Stopping the server takes 0.1 s, and it answers again within 0.4 s.
- **Bad input gives poor errors.** A text file, an empty picture or a WebP picture gives HTTP 500 "3D reconstruction failed". Resolution 700 is accepted.
- **`/health` says ok even when the model files are missing.**
- After a job the server keeps 0.6–3.6 GiB of VRAM. It does not grow over repeated jobs, and a stop frees it.
- Textures are WebP by default, and the GLB then *requires* `EXT_texture_webp`.
- **The texture can come from the smaller model.** For the goblin at 1536 the engine used its 512 texture model instead of the 1024 one. The shape and the size of the texture image stay as asked; the texture has less detail.
- Not tested: CUDA, Metal, Q4 weights.

## Goals

- A builder project `trellis.cpp` that builds `trellis-server` from source for ROCm, CUDA, Vulkan and Metal, at v0.9.1 or newer. Upstream has verified Metal; this plan does not test it, and the docs say so.
- A generation kind `trellis` with two catalog sets, TRELLIS.2 4B in Q8 and in F16.
- One set per instance, as for every other kind: start, stop, logs, auto-start, queue and eviction work as for the other backends.
- Measure at a resolution the user chooses. Jobs above the measured resolution are refused with a message that says what to do.
- An async job API, `/v1/3d/jobs`: one picture in, one GLB out, with the stage of the work while it runs, and a cancel that really stops the work.
- Pictures checked before they reach the engine, with clear errors. PNG, JPEG and WebP all work.
- A **Try it** dialog on the row of each instance that has a reservation: choose a picture, make the model, turn it around in the browser and download it.

## Non-goals

- No text prompt. A client makes the picture with an image model first and sends it.
- No job that takes the ID of an image job as its input.
- No route that holds the connection open until the model is ready, and no copy of Lemonade's `/v1/3d/generations`.
- No Q4 set, and no custom sets: both sets come from the catalog.
- No other model families from trellis.cpp (Pixal3D, Direct3D-V3), no several views of one object, no refining or texturing of an existing mesh, no quad retopology.
- No model without a texture. The engine returns the raw mesh for that (over a million faces, no face limit).
- No formats other than GLB.
- No reading of the EXIF rotation in phone pictures. The docs tell the user to save the picture upright.
- No sidebar page. The dialog is the browser UI.

## Users & primary flow

1. The admin builds trellis.cpp on the **Builds** page (project `trellis.cpp`, `latest`).
2. On **Models → Download Models**, the admin downloads *TRELLIS.2 4B Q8*.
3. On the **Server** page, the admin adds an instance for the set on a GPU, presses **Measure** and picks 1024.
4. The admin presses **Try it**, chooses a picture of a goblin, and presses **Make 3D model**. The dialog shows each stage. Some minutes later the model shows in the dialog, where it can be turned and zoomed, and downloaded.
5. A game tool sends a sprite to `POST /v1/3d/jobs` with `faces=25000`, polls the job and downloads the GLB.

## Constraints

- **Versions.** The face limit, the texture size and the normal map exist only from v0.9.1. That version is commit `6b9d57f` on `main` (2026-12-14) and has no tag yet. The newest tag, v0.8.1, ignores a face limit without an error.
- **Build.** The programs land in the root of the build folder, not in `bin/`. ggml is a submodule (`thirdparty/ggml`, a fork). CMake downloads libwebp 1.5.0 from GitHub during the build. ROCm builds need `-DGGML_HIP_GRAPHS=OFF`.
- **Model files.** The server takes one folder and expects ten fixed file names in it.
- **VRAM.** `trellis-server` has no memory limit flag. The reservation is the measured peak plus the usual margin, and an object more complex than the test picture can need more.
- **Licences.** TRELLIS.2 and BiRefNet are MIT. DINOv3 is under Meta's DINOv3 License, which limits some uses (military, weapons, nuclear, espionage). The catalog card and the docs must say so and link the licence.
- **Offline use.** The 3D viewer is served by toolchest itself. The app must work with no internet access.
- **Test machines.** asmodean (2× R9700, ROCm; GPU 1, and both GPUs for the check with two instances) and baphomet (RTX 5080, 16 GB, CUDA). Ask before each use, and before stopping any running model.
- **Repository rules.** Branches off `origin/main`, Conventional Commits with no attribution, docs in the same pull request as the change.

## Success criteria

- trellis.cpp builds from the Builds page on ROCm (asmodean) and CUDA (baphomet).
- The Q8 set downloads, starts, passes Measure at 1024 and makes a good goblin on both machines. The F16 set does so on asmodean.
- A job with `faces=25000` returns a GLB with at most 25,000 triangles.
- By default the GLB has PNG textures and lists no required extension.
- A 1536 job on an instance measured at 1024 is refused, and the message names Measure.
- Cancelling a running job frees the GPU within 5 seconds, and the next job works.
- Two instances that run at the same time each return their own model.
- A WebP picture works. A text file gives HTTP 400 with a clear message.
- The Try it dialog shows, turns and downloads the model with no request to another host.
- `go vet`, `go test ./...` and `make js-test` pass in CI.

## Phases

1. [Builder project](phase-01-builder-project.md): build `trellis-server` from source.
2. [Kind, catalog sets and download](phase-02-kind-catalog-download.md).
3. [Launch and Measure](phase-03-launch-and-measure.md), with the resolution limit.
4. [3D jobs API](phase-04-3d-jobs-api.md): `/v1/3d/jobs`.
5. [Try it dialog and docs](phase-05-try-it-and-docs.md).
6. [Field test](phase-06-field-test.md): asmodean (ROCm) and baphomet (CUDA).

One pull request per phase.

## Decisions

Answered by the user on 2026-12-31:

- **Job input** → one picture (PNG, JPEG or WebP). No prompt and no image job ID in the first version.
- **Version** → v0.9.1 or newer. "Latest" builds `main` until a tag v0.9.1 or newer exists, then the newest tag. Older tags are not offered.
- **Model sets** → Q8 (10.0 GB, the default) and F16 (16.5 GB). No Q4.
- **API** → jobs only, at `/v1/3d/jobs`, with Lemonade's field names where the two overlap (`image`, `resolution`, `bg_removal`, `uv`, `seed`).
- **Textures** → PNG by default; a request can ask for WebP.
- **Measure** → the user chooses 512, 1024 (selected) or 1536 in the Measure dialog. Jobs above the measured resolution are refused.

Settled by the hand test, or by how the other kinds work:

- **Runtime** → build from source, like sd.cpp, acestep.cpp and audio.cpp.
- **Kind name** → `trellis` in the code. `/v1/models` shows `meta.kind: "3d"` and `meta.api: ["3d.jobs"]`.
- **Backend call** → the server's synchronous `POST /generate`. Toolchest has its own queue and job store, so the server's own `/jobs` adds nothing.
- **Cancel** → stop the instance's server and start it again while the job still holds the GPU's turn. It is the only way to stop the work.
- **Progress** → read from the `[n/6]` and `[n/7]` stage lines in the server's log.
- **Default resolution of a job** → 1024, or the measured limit when that is lower.
- **Measure picture** → trellis.cpp's own `assets/goblin.png` (MIT, 512×512, 263 KB), the more demanding of the two pictures in the hand test.
- **Browser viewer** → `<model-viewer>` 4.4.0 (Apache-2.0, 1.07 MB), kept in the repository and loaded only when the dialog opens.
