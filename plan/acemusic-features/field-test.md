# ACE Music features — field test results

Phase 04 of this plan, run on 2026-12-18 with a build of main `6862bb7`, which has phases 01–03 (#944, #945, #948). The same script ran on both machines; asmodean also ran the eviction and cancel checks.

| | Local workstation | asmodean |
| --- | --- | --- |
| GPU | RX 9070 XT, 16 GiB (shares the desktop, 2.3 GiB in use) | Radeon AI PRO R9700, 32 GiB (GPU 1) |
| Install | Host install (scratch toolchest, rootless Podman) | Container install (`llama-toolchest` container) |
| Image | `acemusic-rocm:v0.1.2` | `acemusic-rocm:v0.1.2` |

All checks passed.

## Measure

Measure now makes a 3-minute instrumental in batch mode (phase 01).

| | Local (16 GiB) | asmodean (32 GiB) |
| --- | --- | --- |
| Time | 165 s | 206 s |
| Peak | 9,898 MiB | 10,044 MiB |
| Reservation | 11,264 MiB (11 GiB) | 11,264 MiB (11 GiB) |

Both match the 11 GiB default. With the old 30-second song, both cards measured about 9,150 MiB.

## Long songs

| Song | Local | asmodean |
| --- | --- | --- |
| 600 s instrumental (streaming) | 431 s in total (64 s start), 594.2 s of audio | 494 s in total (93 s start), 594.2 s of audio |
| 180 s with lyrics, WAV (batch) | 103 s, 179.2 s | 87 s, 179.2 s |
| No `duration` (streaming) | 149 s; the model chose 185 s | 125 s; the model chose 185 s |

The same seeds gave the same plans on both cards (tempo, key, length).

## Scores and covers

- Every ACE Music job had `score_url`. The 60 s source's score was 939 bytes (4/4 with 2/4 bars, 112 BPM, D major).
- Cover of the job, with only a new caption: 35 s local, 30 s asmodean. It took the source's length (59.18 s) and lyrics, and followed its score: 112 BPM and D major, where the source's plan said 111.
- Cover of the same score pasted with the tempo changed to 90: 35 s / 30 s, at 90 BPM.

## Retake

Source: 120 s with lyrics, as WAV. Audio compared at 8 kHz mono; the difference is the mean absolute difference as a share of the signal level.

| | Local | asmodean |
| --- | --- | --- |
| Retake at 30 s | 55 s; 0–29.5 s: 6%; 31–119 s: 133% | 51 s; 0–29.5 s: 6%; 31–119 s: 133% |
| Instance stopped, then a retake at 60 s with no `model` | 93 s with the start; 0–59.5 s: 1%; 61–119 s: 128% | 128 s with the start; 0–59.5 s: 4%; 61–119 s: 127% |

The kept part matches the source (the small difference comes from decoding again), and the rest is new music. The retake found its instance by itself, after a restart.

## The service's library

- Deleting job X while the instance ran removed X's song at once (local 11 → 10 songs, asmodean 14 → 13).
- Job Y was deleted while the instance was stopped. The next job started the instance and removed Y's song before it ran (count as expected on both machines).
- On asmodean, deleting all 29 test jobs with the instance running left the library empty.

## Eviction and cancel (asmodean)

- FLUX.3 Klein (18 GiB) and ACE Music (11 GiB) now fit on the card together, so the first image job needed no eviction.
- Chroma1-Flash (12 GiB) next to both: toolchest stopped FLUX to make room, and ACE Music kept running. Then FLUX stopped Chroma. Both times the planner chose the image model that freed enough room, so ACE Music was not stopped here. The #940 field test showed ACE Music being stopped and started again on the same code path.
- Music jobs after each image job succeeded (28–32 s for 20 s songs).
- Cancel of a 600 s song 20 s into synthesizing: the next job started 2.5 s later and succeeded; the long job ended `cancelled`.

## Left as it was

- asmodean runs main `6862bb7`; ACE Music and FLUX are stopped; GPU 1 is free; the ACE Music library is empty.
- The local scratch toolchest (`/home/tim/acemusic/tc-test`) is stopped. Its instance folder holds 1.7 GB of test songs, which the next start removes once their jobs are pruned.
