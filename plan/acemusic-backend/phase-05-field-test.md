# Phase 05 — Field test

**Depends on:** Phases 01–04

## Machines

- Local RX 9070 XT, host install (ask first: the desktop shares the GPU).
- asmodean, container install, GPU 1 (ask first; Radiance may hold the GPUs).

## Checks (both machines)

- Download the set; the files are in place at their sizes.
- Add an instance; first start pulls the image (log shows it); cold and warm start times.
- Measure; record peak and reservation. Compare the 16 GiB and 32 GiB cards: the vLLM share should be the same in GiB.
- `/v1/music/jobs`: a 30 s and a 3-minute song, mp3 and wav; the audio plays and has the right length.
- An ACE-Step job on the same machine still goes to ace-server.
- Cancel a running job: the song stops, the queue moves on.
- Eviction: a job for another generation set on the same GPU stops the ACE Music instance, and its VRAM comes back; then an ACE Music job starts it again.
- Stop, delete, and a toolchest restart: no container is left (`docker ps -a`).
- No engine socket (host install with the setting removed): start fails with the engine message.

Write the results to `field-test.md` in this folder, with the numbers.
