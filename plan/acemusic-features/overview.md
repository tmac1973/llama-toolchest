# ACE Music features (issue #906, phase 4) — Project Overview

## Problem

ACE Music instances make new songs from text through `/v1/music/jobs` (plan `plan/acemusic-backend/`, merged in #929–#941). The service can do more: songs up to 10 minutes, a score (ABC) for every song, retakes that keep the start of a song and write the rest again, and covers that follow another song's score. None of this reaches toolchest's clients yet.

A test on asmodean's R9700 on 2026-12-17 also found a bug in the merged code. Toolchest asks for batch mode (`streaming: false`). In batch mode the DiT runs over the whole song at once, and with the 4 GiB audio cap that fails for songs longer than about 3 minutes (5, 7 and 10 minutes failed with out-of-memory). The same test showed that Measure's 30-second song does not reach the cap, so the 10 GiB reservation is too low for a 3-minute song.

| Song | Mode | Time | Whole-GPU peak |
| --- | --- | --- | --- |
| 30 s (Measure's song) | batch | – | 9.16 GiB |
| 3 min | batch | 80 s | 10.34 GiB |
| 3 min | streaming | 111 s | 9.59 GiB |
| 5 min, 7 min | batch | out of memory | – |
| 10 min | streaming | 301 s (566 s of audio) | 10.30 GiB |
| Retake of a 40 s song, kept 20 s | – | 10 s | – |
| Cover of a 40 s song from its score | – | 17 s | – |

## Goals

- Songs of any length up to 600 s work, and the reservation covers them.
- Every ACE Music job keeps its score, and clients can read it.
- A cover follows the score of an earlier ACE Music job, or an ABC score in the request.
- A retake keeps the start of an earlier ACE Music job and writes the rest again.
- The docs page, the API page, the OpenAPI file and Help say what each feature does.

## Non-goals

- Covers of uploaded songs. They need SheetSage2 (gated download, CC BY-NC weights, its own Python 3.11 environment, about 6 GB of GPU memory), which the image does not have. Uploaded audio stays refused; ACE-Step's cover takes it.
- Pause and resume, batches of songs, per-stage sampling settings.
- NVIDIA support and the ACE-Step-compatible routes for ACE Music (the other parts of issue phase 4).
- A music page in the app. These features are API only, like the rest of `/v1/music/jobs`.

## Users & primary flow

1. A client (Haruspex, a script) sends a song to `/v1/music/jobs` with an ACE Music model, any length up to 600 s.
2. When the job succeeds, the client downloads the audio and, if it likes, the score from `/v1/music/jobs/{id}/score`.
3. To change the style but keep the tune, the client sends `task_type: "cover"` with `source_job` set to that job (or `score` set to an ABC text) and a new caption.
4. To keep the start of a song and redo the rest, the client sends `task_type: "retake"` with `source_job` and `retake_from` in seconds.

## Constraints

- **The service's library.** A retake needs the source song in the service's own library, on the same instance. Today toolchest deletes each song from that library when the job ends.
- **The library can only be changed while the service runs.** Deletions for jobs pruned while the instance is stopped must wait until it runs again.
- **Memory.** vLLM's fixed 5.5 GiB plus the 4 GiB audio cap plus overhead peaks at about 10.3–10.6 GiB on the whole GPU. A 16 GiB card that drives a desktop has little room left.
- **Test machines.** asmodean GPU 1 (container install) and the local RX 9070 XT (host install, often shared with the desktop and other programs). Ask before each use.
- **Repository rules.** Branches off `origin/main`, Conventional Commits with no attribution, docs in the same pull request.

## Success criteria

- A 10-minute song and a 3-minute song both succeed through `/v1/music/jobs`, and Measure sets a reservation that covers both.
- `GET /v1/music/jobs/{id}/score` returns the ABC score of a finished ACE Music job, and answers 404 `no_score` for an ACE-Step job.
- A cover of an earlier job and a cover of a pasted score both succeed and keep the source's tune.
- A retake keeps the requested seconds (the `fork` event's cut) and succeeds, also after the instance was stopped and started again in between.
- The service's library holds only songs of jobs that toolchest still has.
- Go build, vet, tests and the strict docs build pass in CI.

## Phases

1. [Long songs and the reservation](phase-01-long-songs.md): the bug fix.
2. [Scores and covers](phase-02-scores-covers.md).
3. [Retake](phase-03-retake.md).
4. [Field test](phase-04-field-test.md).

One pull request per phase. Phase 1 is a fix to merged code and ships first.

## Decisions

- **Song mode** → batch mode up to 180 s (the tested 3-minute song: 80 s), streaming mode above 180 s and when the request gives no duration (2026-12-17, user).
- **Retake** → toolchest keeps a song in the service's library as long as its toolchest job exists (24 hours, or until the job is deleted); a retake names the earlier job (2026-12-17, user).
- **Covers** → from scores only: an earlier ACE Music job's score, or an ABC score in the request. Uploaded songs are refused (2026-12-17, user).
- **Score output** → saved as a file next to the audio when the job ends, so it outlives the service's library entry and survives restarts.
