# Field test results

Phase 06, run on 2026-12-18 with main at 9aabc36 (all of Phases 01–05) plus the Measure fix in this pull request. Both machines ran a throwaway toolchest container next to the live install, on GPU 1 only: its own data folder and port, the live image (ROCm 10.2 on asmodean, CUDA 12.8 on compute2) and this branch's binary. The live installs were not touched. On compute2 the container got only host GPU 1 (`--gpus device=1`), and GPUs 0 and 2 kept the same use from start to end.

audio.cpp built at **v0.9.8**, still the newest release tag.

## Results

| Check | asmodean (R9700, ROCm) | compute2 (RTX A4000, CUDA) |
| --- | --- | --- |
| Build audio.cpp v0.9.8 on Builds | 4 min 24 s (`audiocpp-v0.9.8-rocm`) | 4 min 47 s (`audiocpp-v0.9.8-cuda`) |
| Download both sets | Done in Phase 03 | 80 s for both (5.3 GB) |
| Second download of a finished set | Refused, nothing fetched | Refused: "already downloaded" (409), file untouched |
| Measure SA3 | Peak 1536 MiB (per process), reservation 2048 | **Failed** before the fix; 1477 MiB (whole GPU), reservation 2048 after it, 3 of 3 |
| Measure MOSS | Peak 5476 MiB, reservation 6144 | Peak 5295 MiB, reservation 6144 |
| 1 take each at 2 s, instance stopped | SA3 3.3 s, MOSS 32.4 s, both including the start | SA3 2.7 s, MOSS 40.2 s, both including the start |
| SA3, 4 takes at 0.5 s and 1.5 s | 0.7 s per job; exact frames; −1 dBFS; crest 8–15; no full-scale samples | 0.6 s per job; the same |
| MOSS, 4 takes at 4 s | 109 s (27 s per take) | 148 s (37 s per take) |
| `"normalize": false` | Raw peaks −6.5 and −5.7 dB | Raw peaks −11 and −2.9 dB |
| Cancel MOSS mid-job | Phase 04: take 0 kept, the rest cancelled | The same; the next MOSS job took 74 s, because audio.cpp first finished the cancelled take unseen |
| Sound job while another job holds the GPU | Waited at position 1, started 4 ms after | Waited at position 1, started 6 ms after |
| A job for a stopped instance starts it | Yes | Yes |
| Eviction between the two instances | Phase 03 | Yes, both ways (MOSS reservation raised to 12.5 GiB for the test); VRAM 5299 ↔ 1413 MiB |
| Try it dialog | Phase 05: both sets; reopen; cancel | SA3: 4 takes, played, download names right |
| `/v1/models` | Both sets, `sound.jobs`, meta, Stability credit | The same |
| Restart during a job | Job `failed` ("the server restarted before the job finished"), no `audiocpp_server` left | The same; GPU 1 back to 4 MiB |

## The Measure failure on CUDA

The first SA3 Measure on compute2 failed with "no GPU memory use was seen during the test generation". In a container, NVIDIA hides the backend's PID, so Measure has no per-process reading and falls back to the monitor's whole-GPU figure, which is read every 3 seconds. On the A4000, SA3 started, loaded and made its 30-second test take in 3.6 s, all between two readings. Any NVIDIA container install would hit this, the live compute2 one too. MOSS, at 50 s, was not affected.

The fix: when Measure has no per-process reading, it waits for one monitor reading taken after the test run, before it stops the backend. The backend still holds its weights and buffers then, so the reading sees them. It adds up to 3 s to such a Measure and nothing to one with per-process readings (ROCm, NVIDIA on a host install).

## Against the #955 tests (audio.cpp f5e8606)

- Builds are faster: under 5 minutes against 8–9 (the toolchest build reuses its ccache state).
- VRAM is the same: SA3 about 1.5 GiB, MOSS 5.2–5.4 GiB.
- Speed is the same: MOSS about 30 s per take on the R9700 (27 s here) and 37 s on the A4000. SA3 is about 0.15 s per take on both cards once loaded.

## audio.cpp#1780

Upstream closed it today with 0xShug0/audio.cpp#1782 (commit 20f60f6, not in a release yet). The fix rounds only the `seconds_total` conditioning up to whole seconds, and says whole-second outputs stay byte-identical. Toolchest only ever asks SA3 for whole seconds, so its results do not change with the fix. Once a release has the fix, toolchest could send the exact length and stop cutting; the result would then be a real 0.5 s sound instead of the first half of a 1 s one.
