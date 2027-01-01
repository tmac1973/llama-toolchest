# Field test — rigging 3D models with SkinTokens

Run on 2027-01-01 with main ac1d3e9e (phases 01–06 merged). skin-tokens.cpp was
`43aac7b` with toolchest's patch, the model set SkinTokens F16. Every check
passed on its machines. No fault was found in toolchest, so this phase has no
fix.

| | asmodean | baphomet |
| --- | --- | --- |
| GPU | 2× Radeon AI PRO R9700, 32 GiB | GeForce RTX 5080, 16 GiB |
| Install | A second toolchest in its own container (rootless Podman 6.2), ROCm 10.2; for Vulkan a third one on the host, in its own folder (Mesa 26.3.2) | A second toolchest in its own container (Docker 29.10), CUDA 12.8, driver 595.112.13 |

No CI job ran on baphomet during the test.

The models: the golem (291,488 triangles; Measure uses it with 25,000) and the
knight (289,442) of trellis.cpp; a ranger in a T-pose, a fox, a horse, a bird
with open wings and a chair, each from a Ming-Image 0.2 picture through
TRELLIS.2 on asmodean (resolution 512, at most 25,000 faces, seed 42); and a
figure of 12 parts that Blender exported (12,032 triangles, nested transforms,
meshes used more than once).

## Results

A dash means that the check did not run on that machine.

| Check | asmodean | baphomet |
| --- | --- | --- |
| 1. Build at `latest` | `skintokens-43aac7b-rocm` in 2 min 1 s; Vulkan (host) in 3 min 26 s | `skintokens-43aac7b-cuda` in 3 min 21 s |
| 2. Download, Measure | 1.25 GB; see the next table | 1.25 GB in 14 s. Measure found a peak, 3898 MiB; `nvidia-smi` on the host showed at most 3910 |
| 3. Golem from an upload | 20.4 s, 34 joints | 9.9 s, 34 joints |
| 3. New TRELLIS.2 character through Rig it | 30 s, 52 joints | 9 to 11 s, 34 joints (another 3D model of the same picture, made on the RTX 5080) |
| 4. Same seed twice | Identical files | Identical files |
| 4. Knight and ranger with several seeds | See [Seeds](#seeds) | The same |
| 5. Khronos glTF validator | 9 inputs, 20 results of ROCm, 2 of Vulkan and 10 previews: no error and no warning | 11 results: no error and no warning |
| 6. Cancel after 1 s and after 6 s | GPU free after 0.1 s; the next job ran | GPU free after 0.1 s; the next job ran |
| 7. Queue | A rig job waited for the 3D job on its GPU and started 0.01 s after it | The same |
| 7. Eviction on | An LLM took 28.6 GiB while the instance was idle. A rig job unloaded it and ran; a chat request during the next rig job waited for its end, then the LLM loaded again | The same, with 13.2 GiB |
| 7. Eviction off | The same LLM was refused (HTTP 507): "5.5 GiB reserved for generation backends on GPU 0" | The same |
| 8. Two instances on two GPUs, five jobs on one and seven on the other at the same time | Each result has the vertices of its own model | – |
| 9. Ten jobs in a row | 17.7 to 18.0 s each; 80 to 136 MiB between jobs, no growth | 9.0 s each after the first; no growth |
| 10. Bad input | Five files, HTTP 400 each: `bad_glb`, `already_rigged`, `unsupported_glb` (Draco, points only), `no_triangles`, each with a clear message | The same |
| 11. Restart during a job, with a second job waiting | No `skintokens-cli` left; both jobs say "the server restarted before the job finished"; the next job ran | The same |
| 12. Dialog | Two instances: Automatic, and the choice by name. Chromium at phone size, Firefox at desktop size. No request to another host | Chromium at desktop size, Firefox at phone size; the 3D dialog, then Rig it, in Firefox. No request to another host |
| 13. Shapes | See [Shapes](#shapes) | – |
| 14, 15. Godot and Blender | See [Animations](#animations) | – |
| 16. File from Blender with 12 parts | 12 s, 22 joints, human-like. Every part stays in place in the test motion | 6 s, 22 joints |
| 17. Vulkan | Golem in 17.5 to 19.2 s, 34 joints, identical files on both R9700s | – |

## Memory

Read about 1,400 times a second from outside the container. The use of an empty
card is taken off.

| | R9700, ROCm | R9700, Vulkan | RTX 5080, CUDA |
| --- | --- | --- | --- |
| Measure | 22 s, 3.7 GiB → 5.5 GiB | 22 s, 3.5 GiB → 5.5 GiB | 17 s, 3.8 GiB → 5.5 GiB |
| Highest use of any job | 5.2 GiB, for 15 ms at the start | 5.2 GiB, at the start | 3.9 GiB (the chair with 148 joints); 3.8 GiB for the others |

So 5.5 GiB (`SkinTokensNeedMiB`) is enough on all three. CUDA has no peak at
the start and needs less. The reservation stays the same for all: one number is
simpler, and a user with a small NVIDIA card can lower it by hand.

**Nearly full card.** With only the reservation left free, the job ran on all
three. For that we set the GPU memory margin to 0, because toolchest keeps the
margin free as well. With less, it refused the job before the start and named
what uses the card. To get past that check we set a reservation that was too
low:

- CUDA: with 4100 MiB free the golem still worked. With 3700, 3000 and 2000 MiB
  the job failed after 2.5 s with "the GPU memory ran out; free memory on this
  GPU", and the next job ran.
- ROCm: the same message. The LLM that filled the card went on.
- Vulkan: with 2360 MiB free the job still worked and took 28 s instead of 21.
  Mesa puts what does not fit into system memory.

**The right GPU with Vulkan.** On asmodean an Intel Arc A310 is Vulkan's device
0. Each rigging instance used its own R9700, and the other one stayed at 80 MiB.

## Times

| Model | Joints | R9700, ROCm | Joints | RTX 5080 |
| --- | --- | --- | --- | --- |
| Figure from Blender | 22 | 12 s | 22 | 6 s |
| Fox | 26 | 14 s | 26 | 9 s |
| Horse | 27 | 15 s | 29 | 9 s |
| Golem | 34 | 18 to 21 s | 34 | 9 to 12 s |
| Bird | 51 | 30 s | 57 | 18 s |
| Ranger | 52 | 30 s | 52 | 15 s |
| Knight, seed 1 | 67 | 42 s | 65 | 21 s |
| Chair | 128 | 147 s | 148 | 76 s |

Vulkan on the R9700 is as fast as ROCm: 15 s for the fox, 40 s for the knight of
seed 1 (68 joints). The time follows the joints and not the triangles.

## Seeds

- **Ranger, seeds 0 to 4.** One skeleton: 52 joints in the same tree, on both
  machines. The joints moved by at most 1.7% of the height, and no result was
  better or worse than another.
- **Knight, seeds 0, 1 and 3.** The cards do not agree:

  | Seed | ROCm | CUDA |
  | --- | --- | --- |
  | 0 | 28 joints, the sword bends | 34 joints, the sword bends |
  | 1 | 67 joints, the sword is stiff | 65 joints, the sword bends |
  | 3 | 60 joints, the sword is stiff | The same tree, the sword is stiff |

- **The same seed on another backend.** The golem, the ranger and the fox kept
  their skeleton. The knight, the horse and the bird did not. A seed is good for
  one kind of card only, and the docs say so now.

## Shapes

Toolchest called all of them *other skeleton*, as it should.

| Model | Skeleton | Test motion |
| --- | --- | --- |
| Fox | A spine, four legs, a tail, two ears | Lifts a front leg and turns the head; clean |
| Horse | The same without ears | The same |
| Bird | Wings with three to five long bones each, a tail, feet with toes | Lifts one wing and then the other; clean |
| Chair | 128 joints, most of them on one spot under the seat | Bends the seat. No use, as expected |

## Animations

The walk is from the animation library of Mesh2Motion (CC0). Clips from
Mixamo need an Adobe account, so this test used open files only. **Check 15 is
open for a real Mixamo clip**, as agreed with the user.

- **Godot 4.8.** With a BoneMap and *SkeletonProfileHumanoid*, Godot found the
  22 body bones of the golem without work by hand, with the Godot names and with
  the Mixamo names. With *None* it found nothing.
- **Arms.** The golem rests with its arms down and the walk starts from a
  T-pose. Without *Fix Silhouette* the arms were 62 to 74 degrees off. With it
  they were 1.5 degrees off, the thighs 2.5 and the shins 9.
- **No shoulder bones.** A first clip, from a KayKit character (CC0), put the
  arms 90 to 110 degrees off. Its skeleton goes from the chest straight to the
  upper arms.
- **Blender 5.3.** The golem with the Mixamo names walks with the same clip. A
  script copied the turn of each bone away from the rest pose, as retargeting
  add-ons do. The textures were intact.

## Notes

- **Just after another program ends**, a rig job can still be refused for lack
  of memory, because toolchest reads the cards every 3 seconds. This
  happened when the job came 0.5 s later. All generation backends share it.
- **A stop with an open log page** took 15 seconds in this build. #1120 fixed
  that while the test ran.

## Not tested

- Metal, Safari, Unity and Unreal Engine.
- A clip from Mixamo (see above).
- AMD cards other than the R9700, and NVIDIA cards other than the RTX 5080.

## Upstream

The text and the patch for the `--seed` option are in
[upstream-seed.md](upstream-seed.md). The user approved the text, and the pull
request is [localai-org/skin-tokens.cpp#7](https://github.com/localai-org/skin-tokens.cpp/pull/7),
open since 2027-01-01. When it is merged, a newer pin can drop that part of
toolchest's patch.
