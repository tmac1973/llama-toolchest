# Phase 02 — Scores and covers

**Depends on:** Phase 01 · **Enables:** Phase 04

## Goal

Clients can read each ACE Music song's score, and make a cover that follows the score of an earlier job or a score they send.

## Files touched

- `internal/api/gen_acemusic.go` — score download, cover body.
- `internal/api/gen_music.go` — the score file, the `score` route, the request fields, the checks.
- `internal/api/server.go` — `GET /v1/music/jobs/{id}/score`.
- `internal/api/v1models.go` — `meta.tasks` for ACE Music.
- `docs/guides/acemusic.md`, `docs/api.md`, `web/apidocs/openapi.yaml`, `web/templates/help.html`.

## Steps

1. **Keep the score.** When an ACE Music song completes, `POST /api/sessions/{id}/score` returns its ABC (`source: song`; every v0.1.2 song writes one). Save it as `<job>.abc` next to the audio, as one of the job's files, so pruning deletes it. A missing score is a warning, not a failed job.
2. **Score route.** `GET /v1/music/jobs/{id}/score` returns the ABC as `text/vnd.abc; charset=utf-8`. A finished job without one (every ACE-Step job) answers 404 `no_score`; an unfinished job 409 `not_ready`. The job's JSON gets `score_url` when there is a score.
3. **Request fields.** `source_job` (a job ID) and `score` (ABC text, up to 64 kB with the rest of the body, the service's own limit).
4. **Cover.** On ACE Music, `task_type: "cover"` takes exactly one of `source_job` (an ACE Music job that succeeded and has a score) or `score`. The body to `/api/sessions` is the caption, lyrics and seed of the request, the score, and `duration`: the request's, or the source job's length. Uploaded audio is still refused, with a pointer to ACE-Step's cover.
5. **Checks.** `source_job` unknown or not finished, a source from an ACE-Step job, a source without a score, both or neither of `source_job` and `score`, and `score` on another task: each refused with its own message.
6. **meta.tasks** for ACE Music becomes `["text2music", "cover"]`.
7. **Tests** against the fake service: the score file and route, `score_url`, a cover from a job (body has the score and the source's length), a cover from a pasted score, each refusal, pruning deletes the score file.
8. **Docs**: the score route, covers and their limits.

## Done when

On one machine, a cover of an earlier job keeps its tune, and the score route returns the ABC of a finished ACE Music job.

## Result (asmodean R9700, 2026-12-18)

- A 40 s song with lyrics: succeeded (118 s with the start). `score_url` set; the route returned 637 bytes of ABC as `text/vnd.abc`.
- Cover of that job (new caption only): succeeded in 22 s, 40.0 s long. It took the source's duration (39.96) and lyrics, and followed its score: tempo 148 and D major, where the source's plan said 150.
- Cover of a pasted score (the same score with the tempo changed to 100): succeeded in 22 s at 100 BPM.
- `source_job: "nope"` refused with `bad_request`.
- Toolchest's songs were deleted from the service's library as before.
