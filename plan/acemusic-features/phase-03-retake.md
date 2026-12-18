# Phase 03 — Retake

**Depends on:** Phase 02 · **Enables:** Phase 04

## Goal

A client can keep the start of an earlier ACE Music song and have the rest written again.

## Files touched

- `internal/api/gen_acemusic.go` — keep songs, the retake call, library clean-up.
- `internal/api/gen_music.go` — the service song ID in the job record, the request field, the checks, deletion on prune.
- `internal/api/gen_jobs.go` — a hook when a music job is pruned or deleted.
- `docs/guides/acemusic.md`, `docs/api.md`, `web/apidocs/openapi.yaml`.

## Steps

1. **Keep songs.** `runAceMusicSong` no longer deletes a song that completed. The job records the service's song ID (private, in the job record, so it survives a restart). Failed and cancelled songs are still deleted at once.
2. **Delete with the job.** When a music job with a service song is pruned or deleted, delete the song from the service's library if the instance runs. If it does not, nothing is lost: step 3 catches it.
3. **Clean up at start.** When an ACE Music instance reaches *running*, list the service's library (`GET /api/sessions`, paged) and delete every song that no live job of this instance names. This also covers songs left by jobs pruned while it was stopped, and by a crash.
4. **Retake.** `task_type: "retake"` with `source_job` and `retake_from` (seconds). The source must be an ACE Music job on the same instance that succeeded, and `0 < retake_from <` its length. `POST /api/sessions/{song}/retake` with `{"seconds": retake_from, "seed": seed}`; follow the new song as any other. The service keeps the source's caption and lyrics; a `caption` or `lyrics` in the request is refused for retake, so clients are not misled. The job result gets `retake_from`, the cut the `fork` event reports (rounded down to 80 ms).
5. **Gone source.** When the service answers that the song does not exist (instance deleted and created again, library cleared), the job fails with "the source song is no longer on the instance; make it again".
6. **meta.tasks** for ACE Music becomes `["text2music", "cover", "retake"]`.
7. **Tests** against the fake service: songs kept, deleted on prune and delete, clean-up at start keeps live jobs' songs and deletes the rest, a retake (body and result), each refusal, a gone source.
8. **Docs**: retake, the limits, and that songs stay in the instance folder for a day.

## Done when

On one machine, a retake of a song made before an instance stop and start succeeds and keeps the requested seconds, and the library holds only live jobs' songs.

## Result (asmodean R9700, 2026-12-18)

- Source A, 60 s with lyrics, as WAV: succeeded (147 s with the start).
- Retake of A at 30 s, seed 43: succeeded in 18 s, `retake_from` 30, same tempo and key, 59.96 s long. Over the first 29.5 s the mean difference to A was 4% of the signal level (decoding again); after 31 s the music differs.
- Library after A and B: both. After deleting job B: only A.
- Song C made, instance stopped, job C deleted while stopped. Retake of A at 15 s with no `model`: it started the instance and succeeded (123 s); the cut was 14.96 s (whole 80 ms tokens). The library then held A and the new song: C's song was removed before the job.
- Retake of that retake at 20 s: succeeded in 25 s.
- `caption` on a retake: refused.
- Disk: a kept song takes about 0.8 MB per second of music (47 MB for 60 s: the raw audio twice, for retakes). The docs say so.
