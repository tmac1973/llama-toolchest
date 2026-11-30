# Phase 07 — Field test

> **Done 2026-11-29.** Results in [field-test.md](field-test.md).

**Depends on:** all

## Machines

- asmodean (R9700, ROCm, sd.cpp master-1142 or newer): the main test.
- compute2 (A4000, CUDA): Short only (LTX-2.5 Full comes out white on CUDA, see #716).

Binary swap as usual; ask the user before deploying.

## Cases

1. The walking test from #740: a kept job (text), then two continue jobs. Measure the jacket's speed across both joins and the sound level after each; the user listens.
2. A kept job from a start image, then one continue job.
3. Short, Medium and Full on asmodean; Phase 05's memory numbers.
4. Normal jobs on the same instance before and after (unchanged output and time; `--model-dir` has no side effect).
5. Every refusal from Phase 03 through the real API.
6. Cancel a running continue job: the instance stays healthy, `input/` and `output/` are empty.
7. Restart the container after a kept job: it can still be continued.
8. Delete a kept job, then try to continue it: `source_not_found`.
9. compute2 Short: one kept + one continue.

## Record

Results in `plan/video-continuation/field-test.md` (format as `plan/video-upscale/field-test.md`), and a comment on #740.
