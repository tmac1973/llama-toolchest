# Phase 04 — Sound jobs API

**Depends on:** Phase 03 · **Enables:** Phase 05 (the dialog uses the same submit path)

## Goal

`POST /v1/sound/jobs` makes 1–8 takes of a sound effect with a chosen audiocpp model. The job waits in the GPU queue, starts the instance if needed (evicting other work), applies the toolchest fixes, and stores one WAV per take. Status, list, cancel and audio download work like music jobs.

## Files touched

- `internal/api/gen_sound.go` (new) — request, job, submit, run, handlers.
- `internal/api/server.go` — the job store and the routes under `/v1` (API key).
- `internal/api/gen_jobs.go` — register the `sound` store (`openGenJobs`, pruning).
- `internal/audiofile` — WAV trim and peak normalize (step 4).
- `internal/api/v1models.go` — audiocpp sets in `/v1/models` with `meta.api: ["sound.jobs"]`, the kind "sound", the length range and the attribution.
- `internal/api/gen_timings.go` — a timing unit for takes.
- `web/apidocs/openapi.yaml` — a "Sound" tag, the paths and the schemas.
- `docs/api.md` — the generation API table gets a Sound row and the request fields.

## Request

```json
{
  "model": "stable-audio-3-small-sfx",
  "prompt": "Metal sword swing and impact on a wooden shield",
  "negative_prompt": "",
  "duration": 2.0,
  "takes": 4,
  "seed": 11,
  "normalize": true
}
```

- `model` is required and must be an audiocpp set with a usable instance. If it is missing and there is exactly one audiocpp instance, use that one, as music does.
- `prompt`: 1–2,000 characters.
- `duration`: 0.1–30 s, default 3; rounded to 0.1 s.
- `takes`: 1–8, default 1.
- `seed`: 0–4294967295. If it is missing, pick one at random and report it.
- `normalize`: default true.
- Advanced: `steps` and `guidance_scale` pass through to audio.cpp as `num_steps` for MOSS, `num_inference_steps` for SA3, and `guidance_scale`. They are checked against sane ranges.

## Job

```json
{
  "id": "…", "status": "succeeded", "model": "…", "prompt": "…",
  "duration": 2.0, "seed": 11, "normalize": true,
  "takes": [
    {"index": 0, "seed": 11, "status": "succeeded", "audio_url": "/v1/sound/jobs/<id>/takes/0/audio", "peak_db": -1.0},
    …
  ],
  "created_at": "…", "started_at": "…", "finished_at": "…"
}
```

Routes: `POST /v1/sound/jobs`, `GET /v1/sound/jobs`, `GET /v1/sound/jobs/{id}`, `GET /v1/sound/jobs/{id}/takes/{n}/audio`, `DELETE /v1/sound/jobs/{id}` (cancels a running job, deletes a finished one). Files go to `<data>/gen-output/sound/<id>-<n>.wav`. Keep and prune them like music jobs (24 h, 200 jobs).

## Steps

1. **Submit and run.**
   - Copy the music job flow (`submitMusic` / `runMusicJob`): validate, `genQueue.Submit(gpu, inst, KindAudioCpp)`, `ticket.Wait`, `genReady`.
   - Then run the takes one after another on the loaded model. A take's status is set as it finishes, so a client sees takes arrive.
   - A failed take fails the job, and the takes already made stay downloadable.
   - Cancel stops after the current take.
2. **SA3 length fix (#1780).**
   - For `family == stable_audio`, send `duration_sec = ceil(duration)` as a whole number. Then cut the WAV to `round(duration × rate)` frames.
   - MOSS takes the length as asked.
   - Keep the rule in one function with a comment that names the upstream issue, so it is easy to drop when audio.cpp fixes it.
3. **Seeds.** Take *n* uses `seed + n` (wrapping at 2³²).
4. **WAV processing** (in `internal/audiofile`, pure Go, no ffmpeg):
   - Read 16-bit PCM WAV.
   - **Trim** to a frame count.
   - **Peak-normalize**: scale so the peak is −1 dBFS (0.891). A silent take (peak 0) is left as it is.
   - Write the WAV back.
   - Unit tests with small WAVs: mono and stereo, trim, normalize, silence.
5. **`/v1/models`.** Each running or startable audiocpp set lists:
   - `meta.kind = "sound"` and `meta.api = ["sound.jobs"]`
   - `meta.duration = {min: 0.1, max: 30}`
   - `meta.sample_rate` and `meta.channels` from the catalog
   - `meta.attribution` for SA3
6. **Refusals with clear messages:**
   - unknown model
   - not an audiocpp set
   - no instance ("add an instance on the Server page")
   - a length or takes value out of range
   - an empty prompt
   - generation off (`writeNotEnabled`)
7. **Tests** with a fake audiocpp server (like `fakeAce`):
   - a job succeeds with 3 takes and seeds 11, 12, 13
   - SA3 gets whole seconds and the WAV is trimmed
   - normalize on and off
   - cancel mid-job
   - a backend error
   - refusals
   - pruning
   - the API key is required
   - `/v1/models` meta

## Done when

On asmodean, a `curl` job for each set returns the takes. A 0.5 s SA3 job gives a clean 0.5 s WAV. A 4-take job's WAVs peak at −1 dBFS with different seeds.
