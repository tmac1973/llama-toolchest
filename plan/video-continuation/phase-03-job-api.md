# Phase 03 — Job API: kept and continue jobs

**Depends on:** 01, 02 · **Enables:** 04, 05, 06

## Goal

`POST /v1/videos/jobs` and `/v1/videos/generations` take two new fields:

| Field | Type | Meaning |
| --- | --- | --- |
| `keep_latent` | bool | Run this job through the continuation template and keep its latent, so it can be continued. |
| `continue_from` | string | The ID of a finished job that kept its latent. This job continues it (and always keeps its own latent). |
| `overlap_frames` | int | Optional, continue only. Default 25. Must be 1 + 8k and less than `frames`. |

Both work in JSON and multipart forms.

## Checks (in `buildVideoRequest`, in this order, after the existing ones)

- `keep_latent` or `continue_from` on a set that cannot continue → 400 `input_not_supported`, "%s cannot keep or continue videos".
- `output_format` other than `avi` with either → 400 `bad_value`, "kept and continued videos are AVI, because …". (`avi` becomes a valid value only for these jobs; WebM with sound is a follow-up.)
- `end_image` with either → 400 `input_not_supported`.
- `start_image` with `continue_from` → 400 `bad_value` (the source's frames are the start).
- `continue_from`: unknown → 404 `source_not_found`; not succeeded → 409 `source_not_ready`; kept no latent → 409 `source_not_kept` ("send the first job with keep_latent"); different instance set, size or fps → 400 `source_mismatch`, naming both values.
- The measured-size check (`checkMeasuredSize`) uses this job's frames, as today.

## AVI work in Go (moved here from Phase 01)

`video::load` cannot read a joined video or a Full clip (256 MiB limit), so toolchest does the file work. In `internal/videofile`:

- `CutAVI(src, dst, from, count)` — copy MJPEG frames `[from, from+count)` and the matching PCM samples into a new AVI. Used for the tail clip a continue job loads (no sound needed there).
- `JoinAVI(dst, parts, crossfade)` — write one AVI from the source's joined video and the new clip with its held frames cut off; the PCM of the last `crossfade` (20 ms) before the cut is mixed with the new clip's held sound at the same time, as the prototype did.
- Both check that the parts share size, fps, sample rate and channels.
- Each job keeps three files: `<id>.clip.avi` (its own full clip, held part included; the tail of the next job comes from here), `<id>.avi` (the joined video so far; for a kept first job the same as its clip, so link it) and `<id>.npy`.

## Running

- `videoJob` gets a `Continue *videoContinue` (source ID, overlap) and private paths: `latentPath`, `segmentPath`.
- `runVideoJob`: when the job is kept or continued, render with `RenderContinue` and run with `runDGLJob` (as `runVUpscaleJob`), not `runVidGen`. Before the run, copy (hard link where possible) the source's AVI and `.npy` into the instance's `input/` folder; a start image is written there too. After the run, move the outputs from `output/` into `gen-output/videos/` as `<id>.avi`, `<id>.segment.avi`, `<id>.npy`, and remove everything the job left in `input/` and `output/` (success, failure and cancel).
- Progress: map `dglProgress` to the job's `Progress` as the upscale jobs do. Cancel: `cancelDGL`, as upscale jobs.
- The source job must not be deleted while a continue job uses its files: take a reference on the source in the store (or copy the files before the job is queued, if a reference is awkward with the 50-job trim). Pick one in the PR and test it.
- `videoJobVideo` gains `SegmentURL` (continue jobs only) and `Kept bool`. New route `GET /v1/videos/jobs/{id}/segment`.
- `state()` lists all of the job's files, so delete and the 50-job trim remove the latent too. `restored` reads the new private paths. A job restored after a restart keeps its latent and can still be continued.

## Files

- `internal/api/gen_video_jobs.go` — fields, checks, run path, routes.
- `internal/api/gen_dgl.go` — reuse `runDGLJob`; no change expected.
- `internal/api/server.go` — the segment route.
- `internal/api/gen_video_jobs_test.go` — every refusal above; a kept job and a continue job against a fake sd-server DGL route (as `gen_vupscale_jobs_test.go` does); files moved and cleaned; delete removes the `.npy`; restore keeps `Kept`; a source deleted during a continue job.

## Done when

Tests pass, and on asmodean a kept job plus two continue jobs in a row give a joined AVI with all three parts.
