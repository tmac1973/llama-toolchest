# Phase 06 — Field test

**Depends on:** Phases 01–05 · **Enables:** closing issue #955

## Goal

Prove the whole flow on AMD and NVIDIA through toolchest itself, and record the numbers in `plan/audiocpp-sfx/field-test.md`.

## Machines

- **asmodean** (2× R9700, container install, ROCm 10.2 image): use GPU 1. Ask before deploying a branch build.
- **compute2** (3× A4000, container install, CUDA 12.8 image): use GPU 1 only, after stopping the amp-qwen4 llamAmpere instance. Never touch GPUs 0 and 2. Ask before deploying a branch build, and ask whether to start amp-qwen4 again afterwards.

## Checks (each machine)

1. Build audio.cpp from the Builds page at the latest tag. Record the time and the build ID.
2. Download both sets. A second download of a finished set reuses the file.
3. Add an instance per set on GPU 1 and Measure each. Record the peak and the reservation.
4. API:
   - 1 take of each set at 2 s.
   - 4 takes of SA3 at 0.5 s and 1.5 s: clean, exact length, peaks at −1 dBFS.
   - 4 takes of MOSS at 4 s.
   - `"normalize": false` gives the raw level.
   - Cancel a MOSS job in the middle.
5. Queue and eviction:
   - A sound job while an LLM or image job holds the GPU waits, then runs.
   - A job for a stopped instance starts it.
   - Eviction stops an audiocpp instance for other work, and its VRAM comes back.
6. Try it dialog: make, play and download takes with both sets.
7. `/v1/models` lists both sets with `sound.jobs`.
8. Restart toolchest during a job: no leftover `audiocpp_server` process, and the job shows as failed.

## Also

- Compare the release-tag build with the f5e8606 numbers from #955 (speed, VRAM).
- If audio.cpp has fixed #1780 by then, check that the SA3 workaround still gives the same clean result. The workaround stays harmless either way.

## Done when

Every check passes on both machines (or a failure has its own issue), the results are in `field-test.md` and on issue #955, and the issue can be closed.
