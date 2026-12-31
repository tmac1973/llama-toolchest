# Phase 04 — 3D jobs API

**Depends on:** Phase 02 (the kind and its label) and Phase 03 (`runTrellis`, `TrellisLimit`, a running instance) · **Enables:** Phase 05 (the dialog uses the same submit path)

## Goal

`POST /v1/3d/jobs` makes one GLB from one picture. The job waits in the GPU's queue, starts the instance when needed, shows the stage of the work, and stores the file. Status, list, cancel and download work like the other jobs. Bad pictures and values are refused before they reach the engine.

## Files touched

- `internal/api/gen_3d.go` (new) — the request, its checks, the job, submit, run, cancel, handlers.
- `internal/api/gen_3d_picture.go` (new) — check the picture; WebP to PNG.
- `internal/glb/glb.go` (new) — read a GLB's header and count its triangles and vertices.
- `internal/api/gen_images.go` — `pickInstance` with a condition on the instance (step 3).
- `internal/api/server.go` — the job store `gen3D`, the routes under `/v1`, and `s.gen3D.close()` in `Shutdown`, before the backends stop.
- `internal/api/gen_jobs.go` — the store `3d` in `openGenJobs`, with the output folder `<data>/gen-output/3d`; pruning.
- `internal/api/gen_timings.go` — the unit `3D model`.
- `internal/api/v1models.go` — trellis instances in `/v1/models`.
- `go.mod`, `go.sum` — `golang.org/x/image` for its WebP decoder. The standard library has none.
- `web/apidocs/openapi.yaml` — a "3D" tag, the paths and the schemas; `3d` and `3d.jobs` in the enums.
- `docs/api.md` — a 3D row in the table, the fields and a `curl` example.
- Tests next to each file.

## Request

A multipart form with the picture as the `image` file, or JSON with `image` as base64 or a data URL.

```json
{
  "model": "trellis2-4b-q8",
  "image": "data:image/png;base64,iVBORw0…",
  "resolution": 1024,
  "seed": 42,
  "faces": 25000,
  "texture_size": 2048,
  "texture_format": "png",
  "normal_map": false,
  "bg_removal": "auto",
  "uv": "xatlas"
}
```

| Field | Values | Default |
|---|---|---|
| `model` | an instance or set ID; may be left out when there is one trellis instance | |
| `image` | PNG, JPEG or WebP; one picture; up to 32 MiB; sides from 64 to 8192 px; at most 40 megapixels | required |
| `resolution` | 512, 1024, 1536, not above the limit | 1024, or the highest limit of the usable instances when it is lower |
| `seed` | 0–2147483647 (the server reads a signed 32-bit number) | random, and reported in the job |
| `faces` | 1,000–500,000 | 150,000 at 512; 300,000 at 1024 and 1536 |
| `texture_size` | 512, 1024, 2048, 4096 (the server's `atlas`) | 1024 at 512; 2048 at 1024 and 1536 |
| `texture_format` | `png`, `webp` | `png` |
| `normal_map` | true, false | false |
| `bg_removal` | `auto` (keep a picture's own transparency, else remove the background with BiRefNet), `birefnet`, `threshold` (only for a plain white background) | `auto` |
| `uv` | `xatlas`, `box` (faster, uses the texture less well) | `xatlas` |

Unknown JSON fields are refused, as for sound.

## Job

```json
{
  "id": "3f9c0a12b4d5e6f7", "model": "trellis-q8", "model_set": "trellis2-4b-q8",
  "status": "succeeded", "queue_position": 0,
  "resolution": 1024, "seed": 42, "faces": 25000, "texture_size": 2048,
  "texture_format": "png", "normal_map": false, "bg_removal": "auto", "uv": "xatlas",
  "triangles": 24876, "vertices": 19240, "size_bytes": 7340112,
  "model_url": "/v1/3d/jobs/3f9c0a12b4d5e6f7/model",
  "submitted": "…", "started": "…", "finished": "…"
}
```

Routes: `POST /v1/3d/jobs`, `GET /v1/3d/jobs`, `GET /v1/3d/jobs/{id}`, `GET /v1/3d/jobs/{id}/model` (`model/gltf-binary`), `DELETE /v1/3d/jobs/{id}` (cancels an unfinished job, deletes a finished one). Files go to `<data>/gen-output/3d/<id>.glb` and are kept and pruned like the other jobs' files (24 h, 200 jobs).

## Steps

1. **Check the picture** (`gen_3d_picture.go`):
   - Limit the request body to 48 MiB, which leaves room for base64, and the picture itself to 32 MiB.
   - Find the type from the content, not from the file name. Read the size first (`DecodeConfig`), check it, and only then decode the whole picture, so a cut-off file is refused here.
   - Pass PNG and JPEG on unchanged. Decode WebP and write it as PNG, with its transparency. An animated WebP is refused.
2. **Errors before a job is made.** Every message names the allowed values.

   | Case | HTTP | Code |
   |---|---|---|
   | No picture | 400 | `missing_image` |
   | More than one picture | 400 | `too_many_images` |
   | Not a PNG, JPEG or WebP file, or damaged | 400 | `bad_image` |
   | An animated WebP | 400 | `bad_image`, "animated WebP files do not work; send a still picture" |
   | A side or the megapixels out of range | 400 | `bad_image_size` |
   | Body over 48 MiB, or picture over 32 MiB | 413 | `too_large` (`tooLargeError`) |
   | A wrong value | 400 | `bad_resolution`, `bad_seed`, `bad_faces`, `bad_texture_size`, `bad_texture_format`, `bad_normal_map`, `bad_bg_removal`, `bad_uv` |
   | Resolution above the limit | 400 | `over_measured_resolution` |
   | Unknown model | 404 | `model_not_found` |
   | A model of another kind | 400 | `not_3d_model` |
   | No `model`, and more than one usable trellis instance | 400 | `model_required`, with their IDs |
   | No usable instance | 503 | `backend_unavailable`, as for the other kinds |
   | Queue full | 429 | as for the other kinds, with `Retry-After` |

   The text for the limit on a measured instance: "<instance> is measured for resolutions up to <limit>. This request is <requested>, which needs more GPU memory than the reservation covers. To allow it, measure the instance at <requested> on the Server page." On an instance that is limited to 512 because it has no valid measurement: "<instance> is only allowed resolution 512, because it has not been measured at a higher one (or its reservation was set below what that measurement needs). To allow <requested>, measure the instance at <requested> on the Server page."
3. **Pick, submit and run.** Copy the sound job flow (`submitSound`, `runSoundJob`): pick the instance, `genQueue.Submit(gpu, inst, KindTrellis)`, `ticket.Wait`, `genReady`, `runTrellis`.
   - Two instances of one set can have different limits. Give `pickInstance` a form that also takes a condition, `pickInstanceWhere(model, kind, ok func(generation.Instance) bool)`; `pickInstance` calls it without one. Here the condition is that the limit covers the resolution. "Usable" has the meaning it has in `pickInstance` today: enabled, not being measured, and with a reservation. Among the instances that meet the condition, today's order decides: a running one first, then the shortest queue, then the ID. When usable instances exist but none meets it, the request is refused with the message above, for the one with the highest limit.
   - A job has 2 hours, as Measure does, from the moment `runTrellis` starts. After that it fails with "the model was not ready after 2 hours", and the instance is restarted as in step 7, so a hung engine does not hold the GPU for ever.
   - A job keeps its checked picture in memory until it has run. It is not saved. When toolchest restarts, finished jobs and their files stay. Queued and running jobs become failed with "the server restarted before the job finished", as for the other kinds.
4. **Stages.** While the request runs, subscribe to the instance's log (`genMgr.Subscribe`) and set the job's `phase` from the lines that start with a stage number:

   | Log line starts with | `phase` |
   |---|---|
   | (the request is sent) | `preparing` |
   | `[1/6]`, `[2/6]` | `preparing` |
   | `[3/6]` | `structure` |
   | `[4/7]`, `[5/7]` | `shape` |
   | `[6/7]` | `texture` |
   | `[7/7]` | `finishing` |

   Before that, `phase` is `queued` or `starting`, as for sound. The job goes to `preparing` when `runTrellis` sends the request, whatever the log says. A phase never moves back. When no line matches, for example after upstream changes its text, the phase stays `preparing` and the job works as before.
5. **Finish.** Check the answer with `internal/glb`: the magic number, version 2, and the length. Count the triangles and vertices from the JSON chunk. Write the file, then set the job to succeeded. An answer that is not a GLB fails the job.
6. **Errors from the engine.** "3D reconstruction failed" says nothing, so add the cause from the log with `generation.LastErrorLine`. When the backend has stopped, the job says "the backend stopped while making the model; its log on the Server page says why".
7. **Cancel.** `cancelJob` marks the job cancelled and ends its context.
   - A queued job leaves the queue. A job that waits for the instance to start needs nothing more.
   - When `runTrellis` was running, the server goes on with the work after the request is dropped. So the run function stops the instance (`genMgr.Stop`), starts it again (`startGenInstance`) and waits until it runs, and only then gives the GPU's turn back with `ticket.Done()`. The next job then finds a free GPU.
   - Restart the server only when the job's context has ended: by a cancel or by the time limit. When the server stopped for another reason (a crash, eviction, a user's Stop, or toolchest's own shutdown), the context has not ended, and the job fails without a restart. So a shutdown never starts a new server.
   - When the start fails, write a warning to the log and leave the instance stopped. The next job starts it through `genReady`.
8. **`/v1/models`.** Trellis instances that are enabled and have a reservation are listed, as for the other kinds (`genServed`), with `meta.kind: "3d"`, `meta.api: ["3d.jobs"]`, `meta.resolutions: [512, 1024, 1536]`, `meta.max_resolution` (from `TrellisLimit`), `meta.faces: {"min": 1000, "max": 500000}` and `meta.input_formats: ["png", "jpeg", "webp"]`. The `?kind=` filter takes `3d`. Its error text leaves out `sound` today; name both there.
9. **Other refusals**, as for sound: generation off (`writeNotEnabled`), and no trellis instance at all (404 `model_not_found`, "there is no 3D instance; download a TRELLIS.2 set and add an instance on the toolchest's Server page").
10. **Tests** with a fake `trellis-server`:
    - A PNG, a JPEG and a WebP job succeed. The fake server gets PNG bytes for the WebP one, with the same size and transparency.
    - A text file, an empty file, a cut-off PNG, a 9000 px side and two pictures are refused.
    - The defaults at each resolution, and every field in the form the server gets.
    - The resolution limit: refused above it with each of the two texts; a lower default on an instance measured at 512; and with two instances of one set, measured at 1024 and 1536, a 1536 job always goes to the second one.
    - The stages move forward from a scripted log, and an unknown log changes nothing.
    - Cancel in the queue; cancel while it runs: the fake server is stopped and started again, and a second job that waits for the GPU then succeeds.
    - The time limit (shortened in the test) fails the job and restarts the server.
    - An engine error carries the log line; an answer that is not a GLB fails.
    - A server that stops by itself fails the job, and nothing starts it again. `Shutdown` with a running job starts no server.
    - After a restart a finished job still has its file, and a running one is failed. Pruning removes the file. The API key is needed.
    - `internal/glb`: a small hand-made GLB, a wrong magic number, a wrong length, a JSON chunk that is cut off.

## Build gate

`gofmt -l .` prints nothing; `go vet ./...`; `go test ./...`; `go mod tidy` changes nothing; `govulncheck ./...`; `make docs`.

## Test plan

- The automated tests above.
- By hand, on asmodean and after asking the user:
  - `curl -F image=@goblin.png -F faces=25000 …/v1/3d/jobs` returns a GLB with at most 25,000 triangles, and its `extensionsRequired` is empty.
  - Polling shows `preparing`, `structure`, `shape`, `texture` and `finishing`.
  - `DELETE` in the shape stage frees the GPU within 5 seconds, and the next job works.

## Commit

`feat(api): make 3D models from a picture with /v1/3d/jobs`

## Rollback

Revert the commit. The routes go away, and instances can still be started and measured. Files in `<data>/gen-output/3d` and records in `<data>/gen-output/jobs/3d` stay and can be deleted by hand. `golang.org/x/image` leaves `go.mod` with the revert.
