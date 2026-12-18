# Phase 01 — Long songs and the reservation

**Depends on:** nothing · **Enables:** Phases 02–04

## Goal

Every song length up to 600 s works on ACE Music, and the reservation covers the real peak.

## Files touched

- `internal/api/gen_acemusic.go` — `aceMusicBody` picks the mode.
- `internal/api/gen_vram.go` — Measure's ACE Music song.
- `internal/generation/acemusic.go` — the default reservation.
- `docs/guides/acemusic.md`, `docs/reference/measured-reservations.md` — figures and the mode rule.

## Steps

1. **Mode.** `streaming: false` (batch) when `0 < duration <= 180`; otherwise `streaming: true`. Name the limit `aceMusicBatchMaxSeconds = 180` with the test that set it. The job flow does not change: toolchest still waits for `complete` and downloads the file.
2. **Duration.** Refuse `duration` above 600 with `bad_request` instead of letting the service cut it to 600 without a word.
3. **Measure.** Make Measure's song a 180-second instrumental in batch mode: it reaches the audio cap (10.34 GiB on the R9700), where the 30-second song did not (9.16 GiB). Measure takes about 80 s longer.
4. **Default reservation.** 11 GiB, what Measure set on the R9700 with the 3-minute song (peak 10,044 MiB × 1.1, rounded up to 512 MiB), in place of 10 GiB. (rocm-smi read 10.34 GiB for the same song; it counts about 0.3 GiB that Measure does not.) Existing instances keep theirs; the docs tell users to measure again.
5. **Tests.** The body's mode at 30, 180, 181, 600 s and with no duration; the 600-second limit; Measure's request.
6. **Docs.** The mode rule, the 10-minute time, the new reservation and the advice to measure again.

## Done when

A 600-second and a 180-second song succeed through `/v1/music/jobs` on one machine, and Measure suggests at least 11 GiB there.

## Result (asmodean R9700, 2026-12-18)

- Measure: 208 s, peak 10,044 MiB, reservation 11,264 MiB (11 GiB). With the 30-second song it was 9,158 MiB and 10 GiB.
- 600-second song through `/v1/music/jobs`: succeeded, 594 s of audio, 492 s in total (94 s start, 88 s composing, 310 s synthesizing).
- 240-second song, seed 4: succeeded with 28.7 s. The model wrote a short score and stopped; seed 5 and another caption gave 240 s. Not a mode problem; the docs now explain `planned_duration`.
- `duration: 900`: refused with `bad_request`.
