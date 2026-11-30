# Video continuation — memory test (Phase 05)

2026-11-29 on asmodean: Radeon AI PRO R9700 (32 GiB, GPU 1), ROCm, stable-diffusion.cpp master-1142, llama-toolchest `main` a697ca2 (all of #742, #743, #745, #747). Set: the LTX-2.5 distilled catalog set (`ltx25-distilled`). Peaks are rocm-smi's VRAM in use on the card, sampled every 0.5 s during each job; they include the weights sd-server keeps loaded between jobs. Times are wall time as the client sees it. Each continuation continues the kept job before it (25 held frames).

## Whole card: text model on the GPU, reservation 31.5 GiB

The instance as it was: text model on the GPU (#720), measured at Full in the whole room (peak 31.9 GiB, reservation 31.5 GiB, `--max-vram 28.8`).

| Size | Normal | Kept | Continue |
| --- | --- | --- | --- |
| Short (33 frames, 768×512) | 29.0 GiB, 54 s | 29.7 GiB, 44 s | 28.4 GiB, 44 s |
| Medium (65 frames, 1280×720) | 29.7 GiB, 110 s | 30.5 GiB, 102 s | 30.7 GiB, 132 s |
| Full (121 frames, 1280×720) | 28.1 GiB, 166 s | 26.9 GiB, 152 s | 30.5 GiB, 206 s |

Every job fills the card up to about its budget, because sd-server keeps weights in memory. A continuation's peak is at most 2.4 GiB above a normal job's (Full), and it stays under the reservation.

## A 24 GiB card: text model on the CPU, measured in a 23 GiB budget

The catalog default (`te=cpu`), measured at Full with a 23 GiB budget: peak 22.7 GiB, reservation 24.5 GiB, budget 23.0 GiB, 21 GB of system RAM.

| Size | Normal | Kept | Continue |
| --- | --- | --- | --- |
| Medium (65 frames, 1280×720) | 21.6 GiB, 158 s | 22.7 GiB, 142 s | 22.4 GiB, 156 s |
| Full (121 frames, 1280×720) | 22.9 GiB, 168 s | 23.1 GiB, 152 s | 23.1 GiB, **470 s** |

Everything fits: the highest peak is 23.1 GiB, so LTX-2.5 at Full, kept and continued, fits a 24 GiB card with the text model on the CPU.

**But a Full continuation is three times slower in this budget.** The diffusion model does not fit next to the Full-size compute buffers, so sd-server streams its weights in pieces (42 × "loading 84/4349 tensors" per step). A normal or kept job plans that once and keeps it for all 8 steps (about 8 s a step). A continuation samples one step per call (the per-step audio hold, see the overview, point 3), and each call streams the weights again: 52 s a step, 8 × 52 = 416 s of sampling. In the whole card the weights stay loaded and a continuation step takes about 6 s, as a normal step does. Medium fits without streaming, so its continuation is as fast as a normal job.

## Measure afterwards

- Text model on the CPU, whole room: Full peaks at 25.6 GiB (reservation 28.2 GiB, 21 GB of system RAM).
- Text model on the GPU again, whole room (how the instance was left): Full peaks at 29.9 GiB, reservation 31.0 GiB (31.9 and 31.5 GiB on 2026-11-25; Measure varies a little between runs).

## Conclusions

- **No change to Measure.** A continuation never needed more than the reservation Measure set for normal jobs, in either setup, and sd-server kept inside `--max-vram`.
- **Chain length does not change the GPU memory.** A continuation's GPU work is its own clip plus a 25-frame tail encode; the joined video is made in Go on disk. A chain of six (457 frames) on asmodean took the same time per link.
- **What a long chain does grow is disk:** each continuation keeps its own joined video (57 MB at 457 frames, 768×512), until it is deleted with its job (50 jobs, 24 hours). The joined video is AVI 1.0, which cannot pass 4 GiB; toolchest refuses a join that would.
- **The slow Full continuation on 24 GiB cards** goes away if sd.cpp gives LTX's audio tokens their own noise level from the mask, as it does for video tokens (`separate_audio_time` in `src/dgl/models/dit.cpp`). The hold could then be one `sample` call with `mask_input = true`. That is an upstream change; worth an issue on stable-diffusion.cpp.
- **#726** (text model on a second GPU) would help a 24 GiB card more than anything here. When it lands, `RenderContinue` must follow `--backend te=<device>` (today it knows only `te=cpu`), or kept and continue jobs put the text model back on the main GPU.
