# Phase 06 — Field test

**Depends on:** Phases 01–05 · **Enables:** closing issue #1077

## Goal

Prove the whole flow on AMD and NVIDIA through toolchest itself, and record the numbers. CUDA was not part of the hand test, so this phase is the first run there. Problems found here are fixed in this phase's pull request.

## Files touched

- `plan/trellis-3d/field-test.md` (new) — the results.
- `docs/reference/measured-reservations.md`, `docs/guides/3d-models.md` — the measured numbers for both cards.
- `internal/generation/trellis.go` (catalog notes), `web/templates/server.html` (Measure dialog), `web/templates/partials/model3d_try.html` (the time line) — new times and VRAM, when they differ from the hand test.
- Any file a found problem needs.

## Steps

**Machines.** Ask the user before each use, and before stopping any running model. Deploy a branch build only with their OK, and put back what was running afterwards.

- **asmodean**: 2× R9700, Podman, ROCm 10 image. Both GPUs for check 6, GPU 1 for the rest.
- **baphomet**: RTX 5080 with 16 GB, Docker, CUDA image. It is also a GitHub runner: do not record speeds while a job of its runner user is running, and leave those jobs alone.

**Checks on both machines:**

1. Build trellis.cpp at `latest` from the Builds page. Record the time and the build ID.
2. Download the Q8 set. On asmodean also the F16 set: it downloads only the eight files that are not shared.
3. Add an instance with the Q8 set. Measure at 512, 1024 and 1536. Record the times, the peaks and the reservations. On baphomet, 1536 may be refused because of the room on the card; the message must then say "measure a smaller resolution". Then measure at 1024 again, for the checks below.
4. API jobs with the goblin and one new sprite: the defaults at 512 and 1024; `faces=25000`; `faces=500000` with `texture_size=4096`; `texture_format=webp`; `normal_map=true`; a WebP picture; a JPEG; `uv=box`. Run the job with 500,000 faces and a 4096 texture twice: at 1024 on the instance measured at 1024, and at 512 right after the Measure at 512 in check 3. Measure itself uses fewer faces and a smaller texture. Record both peaks. If one is above its reservation, lower the maximums for that resolution in the API, the docs and the dialog to the values Measure uses there (512: 150,000 and 1024; 1024 and 1536: 300,000 and 2048).
5. Look at every model in the Try it dialog. Open one PNG and one WebP model in Blender or Godot.
6. Two instances on two GPUs at the same time, with different pictures: each returns its own model (asmodean only).
7. Cancel in the shape stage. The GPU is free within 5 seconds. Run the next job.
8. Queue and eviction: a 3D job waits while an image job holds the GPU, then runs. A job for a stopped instance starts it. An LLM load stops the instance, and its VRAM comes back.
9. Ten jobs in a row on one instance: VRAM between jobs does not grow.
10. Bad input: a text file, a cut-off PNG, resolution 1536 on an instance measured at 1024.
11. Restart toolchest during a job: no `trellis-server` process is left, and the job shows as failed.
12. The Try it dialog in the browser: no request to another host.

13. Turn auto-start on and restart toolchest: the instance starts by itself.

**asmodean only:** the F16 set at 1024, and a Vulkan build measured at 1024 and 1536. For the 1536 runs on ROCm and Vulkan, record the longest silence in the log. Measure must not stop them as stuck.

**Clean up.** Delete `~/scratch/trellis-test` on asmodean (25 GB from the hand test) after asking the user.

## Build gate

`gofmt -l .` prints nothing; `go vet ./...`; `go test ./...`; `make js-test`; `make docs`.

## Test plan

Every check above passes on its machines, or has its own issue that the user has agreed to leave open. The results are in `field-test.md` and in a comment on issue #1077, which the user approves before it is posted.

## Commit

`docs(3d): record the field test on ROCm and CUDA`, plus one `fix(…)` commit for each problem found.

## Rollback

The results and the docs numbers can stay whatever happens. A fix reverts on its own. If CUDA does not work and cannot be fixed here, take `cuda` out of the project's `Backends` list, say so in the docs, and open an issue.
