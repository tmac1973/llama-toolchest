# Phase 07 — Field test, and the seed for upstream

**Depends on:** Phases 01–06 · **Enables:** nothing; this is the last phase

## Goal

Prove the whole flow on AMD and NVIDIA through toolchest itself, and record the numbers. The hand test had no CUDA run, no animals and no animation clip, so this phase is their first test. Problems found here are fixed in this phase's pull request. Prepare the pull request that offers `--seed` to skin-tokens.cpp.

## Files touched

- `plan/skintokens-rigging/field-test.md` (new) — the results.
- `plan/skintokens-rigging/upstream-seed.md` (new) — the text and the patch for upstream.
- `docs/reference/measured-reservations.md`, `docs/guides/rigging.md` — the numbers of both cards.
- `docs/guides/builds.md` — the line about Vulkan.
- `internal/generation/skintokens.go` (catalog notes), `web/templates/partials/rig_try.html` (the time line) — when the numbers differ from the hand test.
- Any file that a found problem needs.

## Steps

**Machines.** Ask the user before each use, and before stopping any running model. Deploy a branch build only with their OK, and put back what was running afterwards.

- **asmodean**: 2× R9700, Podman, ROCm 10 image. GPU 1; both GPUs for check 8.
- **baphomet**: RTX 5080 with 16 GB, Docker, CUDA image. It is also a GitHub runner: record no speeds while a job of its runner user runs, and leave those jobs alone.

**Checks on both machines:**

1. Build skin-tokens.cpp from the Builds page, in the image as it is. Record the time and the build ID.
2. Download the set, add an instance, press Measure. Record the time, the peak and the reservation. On baphomet, the memory of one process cannot be read in a container: check that Measure found a peak, and compare it with `nvidia-smi` on the host.
3. Rig the golem from an upload, and a new TRELLIS.2 character through Rig it. Each takes less than a minute. Record the times and the peaks; no peak is above its reservation.
4. The same seed twice: identical files. The [seed test](overview.md#what-the-seed-test-found) covered the golem and the knight on ROCm, with the engine alone. Here, rig the knight with the seeds 0, 1 and 3: on ROCm the sword is stiff for 1 and 3. Record if CUDA gives the same skeletons. Then five seeds on a new TRELLIS.2 character: how many give a different skeleton, and is any better or worse? (Phase 06 tried four seeds on the goblin of the docs page. They gave 29 to 34 joints, and the mace broke with each.)
5. Run the Khronos glTF validator on the input and the result of each job. The result has no error that the input did not have.
6. Cancel during a run: the GPU is free within 5 seconds, and the next job works.
7. Queue and eviction: a rig job waits while a 3D job holds the GPU, then runs. With eviction on, an LLM loads into the whole card while the instance is idle, and a rig job then unloads it. With eviction off, the reservation is held.
8. Two instances on two GPUs at the same time, with different models: each returns its own (asmodean only).
9. Ten jobs in a row: the memory in use between the jobs does not grow.
10. Bad input, each with HTTP 400, its code and a clear message: a text file (`bad_glb`), a rigged file (`already_rigged`), a Draco file (`unsupported_glb`), a file with points only (`unsupported_glb`), a file with an empty scene (`no_triangles`).
11. Restart toolchest during a job: no `skintokens-cli` is left, and the job shows as failed.
12. The browser dialog, at desktop and phone size, with no request to another host. Phase 06 checked this on asmodean with the real engine, so here it is for baphomet, and with two rigging instances, which Phase 06 checked only with a script in place of the engine.

**Checks on one machine:**

13. Shapes: a four-legged animal, a bird, a chair. Record what the skeleton looks like, if toolchest called it human-like, and if the test motion looks sensible. (Phase 06 rigged a character in a T-pose and one in an A-pose on asmodean: 34 to 52 joints, human-like, and a clean motion with every seed that was looked at.) An animal that is called human-like is a fault in the rule of Phase 03.
14. Godot: import the golem with Godot names and with the humanoid bone map. All 22 body bones are found without work by hand. Play a walk animation from another source on it.
15. Blender: the file with Mixamo names, with a Mixamo walk.
16. A GLB file that no AI made: several parts, node transforms and a shared mesh, from Blender's exporter. The parts stay in place when the character moves.

17. Vulkan, on asmodean, with a toolchest that runs on the host (host mode) and its own data folder, because container installs do not offer Vulkan builds: build with the Vulkan profile, press Measure, rig the golem. Remove that toolchest afterwards. Then change the line about Vulkan in `builds.md` and `rigging.md`.

**Upstream.**

18. Write `upstream-seed.md`: a patch on the newest `main` of skin-tokens.cpp with only the `--seed` change, a title, and a short text that says what it does and how it was tested. It does not name the user's machines or projects. The device line and the nlohmann/json change are ours and are not offered.
19. Show it to the user. Open the pull request only after they approve the text, and add its link to `field-test.md`.

## Build gate

`gofmt -l .` prints nothing; `go vet ./...`; `go test ./...`; `make js-test`; `make docs`.

## Test plan

Every check above passes on its machines, or has its own issue that the user has agreed to leave open. The results are in `field-test.md`.

## Commit

`docs(3d): record the rigging field test on ROCm and CUDA`, plus one `fix(…)` commit for each problem found.

## Rollback

The results and the numbers in the docs can stay whatever happens. A fix reverts on its own. If CUDA does not work and cannot be fixed here, take `cuda` out of the project's `Backends`, say so in the docs, and open an issue after the user agrees.
