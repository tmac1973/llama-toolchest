# Phase 05 — Memory: Measure and the reservation

> **Done 2026-11-29.** Results in [memory-test.md](memory-test.md): continuations fit in the reservation Measure sets for normal jobs, on the whole card and in a 23 GiB budget, so Measure is unchanged. A Full continuation in a tight budget is about three times slower (the per-step hold streams the weights each step); the fix is upstream.

**Depends on:** 03

## Goal

A continue job must fit in the instance's reservation and `--max-vram`, like a normal job. Today Measure runs only sd-server's own video route.

## What is known

- In one sd-server, a DGL job after a normal job reused most of the DiT but loaded the text model and the VAE again (asmodean, master-1142, 2026-11-29). With matched loader options (Phase 01) more may be shared. sd-server's context reclaims idle weights under `--max-vram`, so a second copy should be evicted, not crash; this must be checked, not assumed.
- Extra work in a continue job: one VAE encode of 25 frames, decoding twice (joined source + new part), and the per-step sampling (same peak as one step of normal sampling).

## Work

1. On asmodean, at Short, Medium and Full: run a normal job, then a kept job, then a continue job, in the same instance, and read the peak (rocm-smi or the engine notes' per-process VRAM). Also run a continue job right after a fresh start.
2. If the continue peak is within the normal reservation: no code change; write the numbers in the field test notes.
3. If not: Measure runs a continue job too (a kept Short job plus a continue job at the measured size), and the reservation takes the larger peak. Follow `runMeasureVideo` and `applyMeasurement`; the size check (`checkMeasuredSize`) then covers both.
4. Fix loader options in the template if the field numbers show a second copy that a matching option avoids.

## Done when

The field numbers are in `plan/video-continuation/field-test.md`, and a continue job at the measured size never goes past the reservation.
