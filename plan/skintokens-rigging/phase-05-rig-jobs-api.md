# Phase 05 — Rig jobs API

**Depends on:** Phase 03 (the GLB code) and Phase 04 (`prepareRig`, `runRig`) · **Enables:** Phase 06 (the dialog runs the same jobs)

## Goal

`POST /v1/3d/rig/jobs` takes a finished 3D job or a GLB file and gives back the same model with a skeleton and skin weights. Jobs are queued, polled, cancelled and kept like 3D jobs.

## Files touched

- `internal/api/gen_rig.go` (new) — the job, the request, the run, the routes' handlers, and the rule that one model is read at a time.
- `internal/api/gen_job_request.go` (new), `internal/api/gen_3d.go` — the readers for a form and for JSON, which 3D jobs and rig jobs now share.
- `internal/api/server.go` — the store, its close in `Shutdown`, and the routes.
- `internal/api/gen_jobs.go` — open and prune the store, and remove leftover files.
- `internal/api/gen_timings.go` — the unit "rig".
- `internal/api/gen_images.go` — `usableInstances`: when `model` may be left out.
- `internal/api/v1models.go`, `available_models.go`, `gen_instances.go`, `gen_rig_run.go` — list the instances, with one rule for their state.
- `internal/glb/mesh.go`, `bones.go` — export the vertex limit and the list of naming schemes.
- `internal/api/gen_rig_test.go` (new).
- `web/apidocs/openapi.yaml`, `docs/api.md`, and the notes in `docs/guides/generation.md` and `docs/guides/builds.md`.

## Request

A multipart form with the file, or JSON or a form with the ID of a 3D job:

```bash
curl $BASE/v1/3d/rig/jobs -F file=@golem.glb -F seed=42
curl $BASE/v1/3d/rig/jobs -H 'Content-Type: application/json' \
  -d '{"job": "3f9c0a12b4d5e6f7", "bone_names": "godot"}'
```

| Field | Values | Default |
|---|---|---|
| `model` | an instance or set ID; may be left out when all usable rigging instances have the same model set. Toolchest then takes the one whose GPU has the fewest jobs | |
| `file` | a GLB file, up to 256 MiB; only in a multipart form | one of `file` and `job` is required |
| `job` | the ID of a succeeded 3D job of this server | |
| `seed` | 0–2147483647 | random, and reported in the job |
| `bone_names` | `mixamo`, `godot`, `none` | `mixamo` |

Unknown fields are refused, and so is a `file` in JSON (`bad_request`). A JSON request may be up to 64 KiB. The engine takes seeds up to 4294967295; the limit here is the one of 3D jobs, so that clients have one rule.

## Job

```json
{
  "id": "9a41c0de77b25f08", "model": "skintokens", "model_set": "skintokens-f16",
  "status": "succeeded", "queue_position": 0,
  "source_job": "3f9c0a12b4d5e6f7", "seed": 42, "bone_names": "godot",
  "skeleton": "humanoid", "joints": 34,
  "triangles": 291034, "vertices": 262144, "size_bytes": 17846092,
  "model_url": "/v1/3d/rig/jobs/9a41c0de77b25f08/model",
  "submitted": "…", "started": "…", "finished": "…"
}
```

- `skeleton` is `humanoid` when `glb.Humanoid` found the body parts, else `other`. A human-like skeleton normally has 22 named bones; it has fewer when it has no toes, no neck joint or a short trunk. With `other`, all joints are named `bone_N`, whatever `bone_names` says.
- `phase` while it is not finished: `queued`, `rigging`, `finishing`.

Routes: `POST` and `GET /v1/3d/rig/jobs`, `GET` and `DELETE /v1/3d/rig/jobs/{id}`, `GET /v1/3d/rig/jobs/{id}/model`. The last one takes `?bone_names=` and then gives the file with those names, so a client can change its mind without a new job. The download is named `<model set>-<id>.glb`.

## Steps

1. **Read the request.** Write an uploaded file straight to `<data>/gen-output/3d-rig/<id>-input.glb`; it does not go through memory. The size limit applies while the file is read, and a request whose `Content-Length` is over the limit is refused before any of it is read. Names and IDs from the request never become part of a path: the file name of the upload is ignored, and a 3D job's ID is only looked up. For a `job`, copy that job's file to the same place at once, because the 3D job can be deleted or pruned while this one waits.
2. **Check the file before the job is made.** `glb.ParseMesh` on the copy. Any refusal deletes the copy. The instance is chosen after the check, so that the requests that were checked before this one are already in the queues.

   **One model at a time.** Reading a file with a long JSON part (up to 16 MiB) can take 0.8 GB of memory. `WithRig`, `Rename`, `WithTestMotion` and `Read` parse the JSON again. So one guard covers every place that reads a model from outside, and the others wait:
   - the check of a request;
   - the read at the start of a run, which the first version of this plan had left out;
   - the phase `finishing`;
   - a download with `?bone_names=`, and the preview of Phase 06.

   A client that goes away while it waits frees its place at once, and its copy is deleted. The server sees that only after it has read the whole body, so the rest of the body after the form is read too. Nobody waits for a slow client: a renamed file goes to a temporary file first, and the guard is free again before the file is sent.
3. **Errors.**

   | Case | HTTP | Code |
   |---|---|---|
   | Neither `file` nor `job` | 400 | `missing_input` |
   | Both, two files, or two IDs | 400 | `too_many_inputs` |
   | File over 256 MiB, or JSON over 64 KiB | 413 | `too_large` |
   | A refusal of `ParseMesh` | 400 | its code: `bad_glb`, `already_rigged`, `has_animation`, `unsupported_glb`, `no_triangles`, `too_many_vertices`, `too_many_triangles` |
   | Unknown 3D job | 404 | `job_not_found` |
   | The 3D job has not succeeded | 409 | `job_not_ready`, with its status |
   | A wrong value | 400 | `bad_seed`, `bad_bone_names` |
   | Unknown model | 404 | `model_not_found` |
   | A model of another kind | 400 | `not_rig_model` |
   | No `model`, and the usable instances have different model sets | 400 | `model_required`, with their IDs |
   | No usable instance | 503 | `backend_unavailable` |
   | No rigging instance at all | 404 | `model_not_found`, "there is no rigging instance; download SkinTokens and add an instance on the toolchest's Server page" |
   | Queue full | 429 | as for the other kinds, with `Retry-After` |

   The text for `already_rigged`: "the model already has a skeleton; send it without one". For `unsupported_glb` the text names what was found, for example "the file is compressed with KHR_draco_mesh_compression; save it without compression", or "the file has KTX2 textures (KHR_texture_basisu); save it with PNG, JPEG or WebP textures".
4. **Run.** Follow `submit3D` and `run3DJob`, without their restart code. `usableInstances` answers `model_required` for every request without a model when several instances can serve it; for a per-job kind it does so only when their sets differ:
   - `genQueue.Submit(gpu, inst, KindSkinTokens)`, `ticket.Wait`, then phase `rigging`.
   - Read the copy. Call `prepareRig` with the instance's ID and the GPU of the ticket, and then `runRig` with the instance that it returns and `EngineFile()`.
   - Give the GPU's turn back. `runRig` has seen the memory free by then, and the result is in memory.
   - The phase `finishing`, which needs no GPU: `ReadRig`, `WithRig` with the names, write `<data>/gen-output/3d-rig/<id>.glb`, count with `glb.Read`, and set the job to succeeded.
   - The input copy is deleted when the job ends, in every case.
   - A run has 10 minutes, counted from the start of `runRig`. The time in `prepareRig` does not count; as for 3D jobs, the wait for requests to an LLM has no limit, and the user can cancel the job. After 10 minutes the program is stopped, and the job fails: "the rig was not ready after 10 minutes".
5. **Cancel.** `cancelJob` ends the context, and `runRig` stops the program. Nothing is started again.
6. **Keeping.** 24 hours and 200 jobs, as for the other kinds. Leftover input copies and renamed files are removed at the start.

   **Shutdown.** `Shutdown` closes the list of rig jobs next to the other lists, before it stops the instances. So a job that waits or runs when toolchest stops is not written as failed with "the instance was stopped while it worked". After the restart it is failed with the text of the other kinds, "the server restarted before the job finished". Finished jobs keep their files.
7. **`/v1/models`.** Per-job instances are listed from now on, so `genListed` goes away, and `v1ModelKinds` gets `rig`. Instances that are enabled and have a reservation are listed with `meta.kind: "rig"`, `meta.api: ["3d.rig.jobs"]`, `meta.input_formats: ["glb"]`, `meta.bone_names: ["mixamo", "godot", "none"]`, `meta.max_file_bytes` and `meta.max_vertices`. `?kind=rig` works. `meta.state` keeps its known values: `running` during a job, else `stopped`, also after a failed run. Clients already know that `stopped` takes jobs.
8. **Docs.** The OpenAPI file with all routes, fields and codes; `docs/api.md` gets a line in its job table and a `curl` example of both steps, picture to model to rig.
9. **Tests** with the fake `skintokens-cli`, which writes an engine file for the mesh it gets:
   - A job from an upload and a job from a 3D job succeed. The result has the input's textures, materials and vertex count.
   - The 3D job is deleted while the rig job waits: the rig job still works.
   - Every line of the error table, and that a refused request leaves no file.
   - No `model` with two instances of one set: the idle one is taken, also when the instance that is named like the set is disabled. With two sets: `model_required`.
   - Each `bone_names` value, the download with another one, and an unknown one.
   - Two jobs on one instance, sent together: each result belongs to its own model.
   - Disable with one job running and one waiting: both fail, "the instance was stopped while it worked" and "the instance is disabled".
   - Cancel in the queue and during a run; the next job works.
   - The time limit; a crash; an engine that moves a vertex: "the engine changed the mesh".
   - A shutdown with one job running and one waiting, and the start after it; pruning; the API key; generation off.
   - One model at a time: each of the places above waits for the guard, and a job in `finishing` has given its GPU back. A client that goes away while it waits frees its place and leaves no file and no job, also when it sent its body in chunks.
   - `/v1/models` with `?kind=rig`, and its state after a failed run.

## Build gate

`gofmt -l .` prints nothing; `go vet ./...`; `go test ./...`; `govulncheck ./...`; `make docs`.

## Test plan

- The automated tests above.
- By hand, on asmodean GPU 1 and after asking the user:
  - Rig the golem from an upload. It takes about 20 seconds. Open the result in Blender: it has its textures, and arms and legs bend.
  - Make a model with TRELLIS.2 and rig it by its job ID.
  - Seeds 1, 2 and 2 again: the last two files are identical, and the first one differs. Phase 01 tested the same on the engine alone.
  - `DELETE` during a run frees the GPU within 5 seconds.

## Commit

`feat(api): rig 3D models with /v1/3d/rig/jobs`

## Rollback

Revert the commit. The routes go away, and instances can still be measured. Files in `<data>/gen-output/3d-rig` and records in `<data>/gen-output/jobs/3d-rig` stay and can be deleted by hand.
