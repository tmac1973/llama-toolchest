# Video continuation — field test (Phase 07)

2026-11-29. Build `2.69.0-main-a697ca2` (main with #742, #743, #745 and #747; #748 changed only docs), swapped into the container on both machines. The 2.69.0 release is kept in each container as `/usr/bin/llama-toolchest.2.69.0`.

| Machine | GPU | stable-diffusion.cpp | Instance |
| --- | --- | --- | --- |
| asmodean | Radeon AI PRO R9700 32 GiB (GPU 1), ROCm | master-1142 (908965d) | `ltx25-distilled`, text model on the GPU, measured Full in the whole room (reservation 31.0 GiB) |
| compute2 | RTX A4000 16 GiB (GPU 2), CUDA | master-1132 (5fa203c) | `ltx25`, new for this test: text model on the CPU (catalog default), measured at 97 frames, 768×512: peak 12.4 GiB, reservation 13.5 GiB, 31 GB of system RAM |

compute2 had the LTX-2.5 files from #716 but no set; adding the catalog set found them on disk and finished at once.

All jobs: LTX-2.5 distilled, 97 frames at 768×512, 24 fps, 25 held frames. The script is [fieldtest.py](fieldtest.py); it only calls the public API.

## Chains

| Case | Machine | Jobs | Time per job | Result |
| --- | --- | --- | --- | --- |
| Walking man, kept from text, two continuations | asmodean | 3 | 82, 88, 80 s | 241 frames (10 s). Speed across the joins 2.8 → 3.3 and 4.4 → 2.5 px/frame. Sound all through. The same seeds gave exactly the same numbers as the end-to-end run of #745. |
| Walking man, kept from text, two continuations | compute2 | 3 | 224, 240, 242 s | 241 frames. He walks steadily right for all 10 s, no break at either join; no blank or white frames (the CUDA white-frame problem of #716 was at Full only). Sound all through. |
| Kept from a start image, one continuation | asmodean | 2 | 82, 82 s | 169 frames. No break at the join: in A the camera turns while he walks, then he slows; in B he stands and walks left, as the prompt says. Pixel speed is not a fair measure here because the camera moves. The sound has a pause around the join, with his pause in walking. |
| Restart, then continue the walking chain | asmodean | 1 | 104 s (with the instance start) | The kept job came back kept after `docker restart`; the continuation made 313 frames. |

## Refusals (asmodean, real API)

| Request | Answer |
| --- | --- |
| `keep_latent` with an `end_image` | 400 `input_not_supported` |
| `start_image` on a continuation | 400 `bad_value` |
| Another fps / another size than the source | 400 `source_mismatch`, naming both values |
| `overlap_frames` without `continue_from` | 400 `bad_value` |
| `overlap_frames` 20 (not 1 + 8k); 33 with 33 frames | 400 `bad_value` |
| `webm` with `keep_latent`; `avi` without it | 400 `bad_value` |
| An unknown source | 404 `source_not_found` |
| A source still running | 409 `source_not_ready` |
| A normal (WebM) job as the source | 409 `source_not_kept` |
| `keep_latent` on the Wan2.2 TI2V instance | 400 `input_not_supported` |
| Continue a kept job after deleting it | 404 `source_not_found` |

## Cancel and clean-up

- A continuation cancelled at step 3 of 8 (`DELETE`): sd-server stopped it in 8 s, the job shows `cancelled`, the instance stayed running and healthy, and the next continuation of the same source worked (72 s).
- The instance's `input/` and `output/` folders were empty after every job on both machines, including the cancelled one.

## Not covered

- Medium and Full were covered by Phase 05 ([memory-test.md](memory-test.md)), not repeated here.
- Host mode (systemd install) was not tried; continuation uses only paths under the data folder and the instance folder.
- The user listens to the joined videos; the numbers above cannot judge speech.
