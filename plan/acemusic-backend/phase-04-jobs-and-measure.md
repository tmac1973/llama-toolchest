# Phase 04 — Music jobs and Measure

**Depends on:** Phase 03 · **Enables:** Phase 05

## Goal

Run `/v1/music/jobs` on ACE Music instances, list them in `/v1/models`, and make Measure work for them.

## Files touched

- `internal/api/gen_acemusic.go` (new) — the client for the service's session API.
- `internal/api/gen_music.go` — `pickMusicInstance` and `runMusicJob` per kind; field checks per kind.
- `internal/api/v1models.go` — list ACE Music instances, `meta.kind` "music", their `api` groups (`music.jobs` only).
- `internal/api/gen_vram.go` — `runMeasureGeneration` and `measureTimeout` for the kind.
- `docs/api.md`, `openapi.yaml` — the model id and which fields ACE Music uses.

## Steps

1. **Pick.** `pickMusicInstance(model)` looks for both music kinds; the model id decides. A request with no model keeps today's ACE-Step choice.
2. **Fields.** Map `musicRequest` to the session body: `caption`, `lyrics`, `duration`, `bpm`, `keyscale`, `timesignature` (a number: parse "4" or "4/4"), `seed`, `vocal_language` (drop it: the service finds the language itself), `"streaming": false`. Refuse fields that only ACE-Step has (task types other than text-to-music, stems, reference audio) with a message that says ACE Music does not support them yet. Keep the existing duration limit.
3. **Run.** In `runMusicJob`, after the queue and `genReady`:
   - `POST <base>/api/sessions` → id.
   - Poll `GET <base>/api/sessions/<id>/events?since=N` every 1 s for progress (the `music` stage's `lm_progress` tokens against `duration × 25`) and the status.
   - `complete` → `GET <base>/api/sessions/<id>/mp3` or `/wav` per `output_format`; write it where ACE-Step jobs write theirs; the length from the last `status` event's `samples / 48000`.
   - `failed` → the job fails with the last `error` event's message.
   - Cancel → `POST <base>/api/sessions/<id>/stop`, then the job is cancelled.
4. **Measure.** A 30-second instrumental song (fixed caption and seed). Whole-GPU peak, as `measureInstance` already does when no PID is readable. Timeout 15 min (a cold start is about 140 s). `applyMeasurement` takes the non-sd path (`SuggestReservation(peak)`).
5. **Tests.** Against a fake service: the body mapping, progress, complete, failed, cancel; the pick per model id; refused fields; Measure's request.

## Done when

A real `/v1/music/jobs` request with `"model": "acemusic-v1-flash"` makes a song, and Measure sets a reservation, on one machine.
