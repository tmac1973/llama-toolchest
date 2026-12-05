# Field test — fork and Radiance benchmarks

Run on 2026-12-05 with test builds of branch `feat/api-benchmark`
(final: `2.71.0-apibench-test3`, commit 77ca959), installed by binary swap.
The binaries they replaced stay in the containers:
`/usr/bin/llama-toolchest.2.71.0-imgupdate830-test` on asmodean and
`/usr/bin/llama-toolchest.2.71.0-llamampere-test4` on compute2.

## Changes from the plan

- **No Avalon on asmodean.** asmodean has no Avalon build or instance, and
  Radiance `qwen4` holds both R9700s, so Avalon could not run beside it.
  Forks were tested on compute2 with llamAmpere instead.
- **No temperature override in job A.** The job uses benchy presets, and
  benchy presets refuse sampling settings (existing rule).
- **Router build.** The active asmodean build `rdna-b12866-r421-rocm` shows as
  failed in the build list, and `rdna-b12866-r412-rocm` cannot load Qwen4
  ("unknown pre-tokenizer type: 'qwen4'"). The job used
  `b12973-rocm-llama-optimized`.

## asmodean (2× R9700): Qwen4-35B-A3B on llama.cpp and on Radiance

Radiance `qwen4` (tp 2, image `stilldeadcode/radiance:2.5.0`) was stopped
before the job. llama.cpp model: `unsloth/Qwen4-35B-A3B` UD-Q4_K_XL, tensor
split over both cards.

| Engine | Preset | TG t/s | PP t/s | TTFT ms | Peak gen t/s |
| --- | --- | --- | --- | --- | --- |
| llama.cpp | internal-standard | 70.2 | 1653 | 353 | |
| llama.cpp | benchy-standard | 62.7 | 2538 | 680 | |
| llama.cpp | benchy-concurrency | 67.2 | 2614 | 712 | 116 · c4 |
| Radiance · qwen4 | internal-standard | 274.9 | 7023 | 84 | |
| Radiance · qwen4 | benchy-standard | 238.5 | 13257 | 161 | |
| Radiance · qwen4 | benchy-concurrency | 254.5 | 13261 | 162 | 335 · c8 |

Checks:

- [x] Router cells ran first; the job started Radiance after them (unloading
  the idle router model) and stopped it after its last cell.
- [x] A cancelled job stopped Radiance again (cancel during a
  `benchy-concurrency` cell).
- [x] Radiance started by hand before a job was still running after it.
- [x] Refusals over the API: a sweep, a capability preset, an unknown
  Radiance model and an unknown fork instance each gave 400 with the
  message from phase 03.
- [x] Runs record the engine, the image and the instance GPUs.

## compute2 (3× A4000): Qwen3.8 27B on llama.cpp and on llamAmpere

llamAmpere instance `amp-qwen` (set `qwen27b-ai3`, preset 16dense, GPU 1,
build `llamampere-v0.8.0.5-cuda`) was stopped before the job. llama.cpp
model: `orcarouter/Qwen3.8-27B-Uncensored` Q4_K_M, build
`b12974-cuda-optimized`.

| Engine | Preset | TG t/s | PP t/s | TTFT ms |
| --- | --- | --- | --- | --- |
| llama.cpp | internal-standard | 20.0 | 629 | 940 |
| llama.cpp | benchy-standard | 19.9 | 903 | 1907 |
| llamAmpere · amp-qwen | internal-standard | 47.0 | 694 | 981 |
| llamAmpere · amp-qwen | benchy-standard | 42.3 | 829 | 2281 |

Checks:

- [x] The job unloaded the idle router model on GPU 1, started the fork,
  and stopped it after its cells.
- [x] The fork runs record the fork build that answered.
- [x] With the router model busy (a long chat) on GPU 1, the fork cell
  failed with "GPU 1 holds … (router). A fork instance uses each of its
  GPUs whole".
- [x] The job form, in a browser: fork group listed with its state, the note
  shows, `internal-echo` and the server settings turn off, temperature
  stays, and a fork-only job needs no build.

## Both machines

- [x] A job saved before the test build renders as before (no Engine
  column); a new job shows it.

## Findings, fixed on the branch

1. **Vision models refused.** Radiance's `capabilities.image` means image
   *input* (the toolchest shows it as `vision`), so Qwen4's second and third
   cells failed as "an image model". The image check is gone: Radiance does
   not mark models that make images, so their cells fail on the first chat
   request with Radiance's own error. Fixed in 4bf6118.
2. **llama-benchy lists.** `--concurrency 1 --concurrency 4 --concurrency 8`
   measured only 8 requests at once: llama-benchy keeps the last of a
   repeated flag. Lists now go after one flag (`--concurrency 1 4 8`), which
   also fixes presets with several prompt sizes. Fixed in 77ca959.
3. Review findings (fixed in 4bf6118): a failed instance start is tried
   again by the next cell; the instance stops before the router is
   restored; one instance's cells are grouped; `internal-echo` is refused
   for fork and Radiance models; the form unlocks its parameters after a
   profile is unchecked and drops hidden server overrides.

The first run of job A (before these fixes) left failed runs in the
asmodean history: "apibench field test A" and "apibench field test A2"'s
concurrency rows measured c8 only.
