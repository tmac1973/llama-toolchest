# Video continuation (issue #740) — Project Overview

## Problem

Long videos are made as a chain of short clips. Today each clip starts from the last frame of the one before (`start_image`). One frame carries the picture but not the motion: in a test with a man walking across a static shot, he stopped at the join (3.0 px/frame in A, 0.6 in B). The sound also starts fresh, so the voice changes at each join.

sd.cpp has no option to continue from several frames (#681). Upstream's answer is a DGL script, and sd.cpp PR #2440 shows one for MiniMax-H3. A prototype for LTX-2.5 (issue #740 and its comment with `walk4.dgl`) works without any sd.cpp patch: the man keeps walking (2.5–3.5 px/frame), and in two of three seeds the join was hard to hear.

## Goals

- A video job on a continuable set can be **kept for continuing** (`keep_latent: true`). Toolchest then runs it through its own DGL template instead of sd-server's `/sdcpp/v1/vid_gen` route and keeps the final latent beside the video.
- A video job can **continue** a kept job (`continue_from: "<job id>"`). It holds the source's last 25 frames (`overlap_frames`) and the sound latents for the same second, makes the rest, and keeps its own latent, so it can be continued in turn.
- A continue job returns the **joined video so far**: the source's video plus the new part, joined by toolchest with a 20 ms sound crossfade. A second URL gives the new part alone.
- `/v1/models` says which sets can do this, with the overlap and the formats.
- Start with the LTX-2.5 distilled set (recipe `ltx25-dev`). The recipe gate is a list, so LTX-2.3 and MiniMax-H3 can join later after a test each.

## What the prototype established

These are fixed by the tests on asmodean (2026-11-29, sd.cpp master-1142, R9700):

1. **Video tail:** decode the source's last 25 frames and encode them again with the LTX VAE (4 latents). A's own last latents cannot be copied, because the LTX VAE wants a clip's first latent to hold one frame.
2. **Sound tail:** copy the source's audio latents for the same time (LTX-2.5: 25 per second, `floor(frames × 25 / fps)`). **sd.cpp has no LTX audio encoder** (`audio_vae_encode` fails; only MiniMax-H3's audio VAE encodes), so held sound must come from a kept latent, never from a video file. This is why continuing needs `keep_latent` on the source.
3. **Hold per step:** LTX gives each video token its own noise level from the mask, but the whole audio stream one level (`separate_audio_time` in `src/dgl/models/dit.cpp`). With `mask_input = true`, held sound goes in clean at the wrong level and B's speech comes out nearly silent. The template runs the Euler steps one at a time with `fold`: held video clean, held audio noised to the step's sigma, and the exact held latents put back at the end.
4. **Prompt rule:** B's prompt must also describe the held second. A spoken line must start with the words A ends on ("…before it gets dark. Maybe…"). If not, the start of B's planned sentence falls in the held second and is lost. Toolchest cannot know those words; the docs must say so.
5. **20 ms crossfade** at the join removes the click.
6. **sd-server's DGL route reads models only from under `--model-dir`.** Video instances start without it today.
7. **Weights are partly shared** between sd-server's own route and DGL jobs in the same server (most of the DiT was reused; the text model and VAE were loaded again). Phase 05 measures what this costs.
8. **DGL writes sound only into AVI** (MJPEG + PCM16). `video::save` to WebM refuses audio. Kept and continue jobs therefore return AVI.
9. **`video::load` reads at most 256 MiB of frames** (about 92 frames at 1280×720, 217 at 768×512). A DGL job therefore cannot load a joined video, nor even a Full clip. The script only does the model work: it takes a short clip of the source's last frames and the source's latent, and writes its own full clip and latent. Toolchest cuts the tail clip out of the source's AVI and joins the clips (with the crossfade) in Go. MJPEG frames are independent JPEG images, so cutting and joining AVI needs no video codec. (Found while building Phase 01.)

## Decisions

- **Opt-in** (user, 2026-11-29): only jobs sent with `keep_latent` (and every continue job) run through toolchest's template. Normal jobs stay on sd-server's route, unchanged.
- **Joined output** (user, 2026-11-29): a continue job's video is the whole video so far; `segment_url` gives the new part.
- **Kept latents live with their job:** the `.npy` is one of the job's files, deleted with the job (the 50-job video limit, `videoJobMax`). About 30 MB for Short, 120 MB for Full (F32).
- **Same settings along a chain:** a continue job must use the source's instance set, size and fps; frames may differ.
- **No end image** on kept or continue jobs in this project. A start image is allowed on a kept first job (it is the LTX I2V path), not on a continue job.

## Not in this project

- WebM with sound from kept/continue jobs (needs a Go Matroska muxer: VP8 from DGL plus PCM). Follow-up.
- Continuing a normal job or an uploaded clip (picture-only hold). Possible later with `video::load`; the sound would not carry over.
- MiniMax-H3 (#728) and LTX-2.3. Each needs its own test before it joins the recipe list.
- Wan2.2 S2V: its model has no motion-frame input (#681).

## Phases

| Phase | Title | Depends on |
| --- | --- | --- |
| 01 | DGL template and renderer for LTX kept and continue jobs | — |
| 02 | Launch: `--model-dir` and work folders for continuable video instances | — |
| 03 | Job API: `keep_latent`, `continue_from`, files and lifecycle | 01, 02 |
| 04 | `/v1/models` and the capability | 03 |
| 05 | Memory: Measure and the reservation for continue jobs | 03 |
| 06 | Docs and Help | 03, 04 |
| 07 | Field test on asmodean (and compute2 Short) | all |

Phases 01 and 02 can be built in parallel.
