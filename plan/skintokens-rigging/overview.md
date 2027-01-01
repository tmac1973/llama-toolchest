# Rigging 3D models with skin-tokens.cpp — Project Overview

## Problem

Since 2.82.0, llama-toolchest makes a textured 3D model from a picture (TRELLIS.2, `plan/trellis-3d/`). Such a model is a statue. To make a character walk in a game it needs a *rig*: a skeleton, and skin weights that say how much each vertex follows each bone. Making one by hand takes an artist hours, and the online services want the file uploaded.

[SkinTokens](https://github.com/VAST-AI-Research/SkinTokens) is a model that makes the skeleton and the skin weights together. It is the successor of UniRig, from the same team. [skin-tokens.cpp](https://github.com/localai-org/skin-tokens.cpp) is a C++/ggml port of it that needs no Python and no Blender. A hand test on 2027-01-01 rigged two TRELLIS.2 models with it on an R9700. This plan adds it as a new generation kind next to TRELLIS.2.

### What the hand test found

Radeon AI PRO R9700 (asmodean, GPU 1), commit `43aac7b`, F16 weights. The inputs were two sample models of trellis.cpp with about 290,000 triangles: a golem with free limbs, and a knight with a sword and a cape. The peak is the whole card's use and includes the 80 MiB that the empty card shows.

| Run | Golem | Knight | Peak VRAM |
|---|---|---|---|
| ROCm, 10 beams (the engine's default) | 38 s | 30 s | 7.7–8.5 GiB |
| ROCm, 4 beams | 18 s | 15 s | 3.9 GiB |
| ROCm, 1 beam | 10 s | – | 3.0 GiB |
| ROCm, 4 beams, reduced to 25,000 triangles | 17 s | 33 s | 3.9–4.3 GiB |
| Vulkan, 10 beams | 30 s | – | 7.0 GiB |
| CPU, 10 beams, 8 cores | not finished after 9 minutes | not finished after 9 minutes | – |

- **It builds for ROCm with no source change**, in 101 s, though its README names only CPU and Vulkan. `--device auto` takes the first GPU.
- **Held things bend.** The golem moved well in every run. The knight's body did too, but its sword bent like rubber and its cape partly followed the leg.
- **The textures are lost, and can be put back.** The engine writes no texture coordinates and no textures. But it returns every vertex at the same position and in the same order, so the skeleton and the weights can be added to the original file. This was done for all the test files.
- **Bones have no real names**, only `bone_0`, `bone_1` and so on. Every bone has only a position, no rotation of its own.
- **No server.** There is a command-line program and a C library. The program loads in about 1.5 s, ends after one model and leaves no GPU memory behind.
- **No seed option.** The library takes a seed, but the program always uses 0, and the same input gave the same file. Phase 01 added the option; [the seed test](#what-the-seed-test-found) used it.
- **It can end up on the CPU without a word.** `--device auto` takes the CPU when it finds no GPU, and prints nothing about it.
- **The build needs `nlohmann_json` 3.11.** The ROCm 10 image has it inside ROCm, as Phase 01 found out. The other builds have to download it.
- Not tested: CUDA, Metal, animals and other shapes that are not human-like, a real animation on the rig.

### What the seed test found

On the same day, after Phase 01, the engine with our patch rigged the golem and the knight with the seeds 0 to 9, at 4 beams on the same kind of card.

| Model | Different joint trees | Joints | Against seed 0 |
|---|---|---|---|
| Golem | 1 | 34 | the joints are 1–2% of the model's size away on average, 5% at most |
| Knight | 8 | 28 to 67 | most of the extra joints are in the hands |

- **The seed hardly matters for an easy model and a lot for a hard one.** No golem was clearly better or worse than another.
- **A few seeds keep the sword stiff.** With both upper arms turned by 40°, the sword kept its shape and turned with the hands for seeds 1 and 3. For the other eight it lost its shape, by 1.5 to 5% of the knight's height on average. Seed 0, the only one the engine uses without our patch, is one of those. This was one model, so 2 of 10 is not a rate to expect elsewhere.
- **More joints take longer.** With two runs on each card at once, the knights with 60 or more joints took 38 to 59 s, and the others 18 to 38 s. The hand test had the same: 33 s for 59 joints, 15 s for 28.
- **The same seed gives the same file**, also on the other card and with four runs at the same time.
- **The first rule for the body parts was too strict.** It called the knight of seed 1 not human-like, because one upper arm had an extra joint next to the lower arm. Seed 1 is one of the two with a stiff sword. In three other knights it left out toes, because the foot had a heel joint too. Phase 03 has the changed rule.

## Goals

- A builder project `skin-tokens.cpp` that builds `skintokens-cli` from source for ROCm, CUDA, Vulkan and Metal, at a pinned commit with a small patch of our own. The patch adds `--seed`, prints whether the engine runs on the GPU, and downloads `nlohmann_json` when the machine does not have it.
- A generation kind `skintokens` with one catalog set, SkinTokens F16 (1.25 GB).
- Instances that run the engine once per job. Between jobs nothing runs. With eviction on, an idle instance blocks no GPU memory; with eviction off, its reservation is held, as for every other instance. The queue, eviction, logs, Measure and engine notes work as for the other kinds.
- An async job API, `/v1/3d/rig/jobs`: a finished 3D job of this server or a GLB file in, a rigged GLB out. Textures, materials and geometry of the input stay as they were.
- Names for the 22 body bones of human-like skeletons: Mixamo's, Godot's, or none.
- In the browser, a **Rig it** button for a finished 3D model and a **Try it** dialog for a GLB file, both with a viewer that plays a short test motion, so that a bad rig is seen before the download.
- Clear refusals for files the engine or the texture step cannot handle.

## Non-goals

- No skin weights for a skeleton that exists already. A file that has a skeleton is refused.
- No animations in the result, no text to motion, no retargeting. The test motion exists only in the browser's preview.
- No single request that makes a model from a picture and rigs it. A client sends two jobs; the second names the first.
- No names for fingers. The engine gave between one and five finger chains per hand, so there is no safe way to say which finger is which. They keep `bone_N`.
- No choice of beams, sampling values or the engine's weight clean-up (`--postprocess`). The clean-up took 13 s more and did not help the knight.
- No separate bones for weapons, capes or hair, and no cutting of such parts from the model. The docs say to make the character without them.
- No editing of the skeleton or the weights in the browser.
- No CPU instances. With the engine's defaults a rig was not finished there after 9 minutes.
- No UniRig, Puppeteer or other rigging model, no PyTorch container, no custom sets, no F32 set.
- No formats other than GLB.

## Users & primary flow

1. The admin builds skin-tokens.cpp on the **Builds** page.
2. On **Models → Download Models**, the admin downloads *SkinTokens F16*.
3. On the **Server** page, the admin adds an instance for the set on a GPU and presses **Measure**. The row then reads *Ready*.
4. In the Try it dialog of a TRELLIS.2 instance, the admin makes a model of a character and presses **Rig it**. About 20 seconds later the viewer shows the character raising its arms and bending its knees.
5. The result bends in the wrong place. The admin presses **Rig it** again, tries a few other seeds, is happy with one of them, chooses Godot bone names and downloads the GLB.
6. A game tool does the same with the API: `POST /v1/3d/jobs`, wait, `POST /v1/3d/rig/jobs` with `job` set to the first job's ID, wait, download.

## Constraints

- **Version.** skin-tokens.cpp has no tags. Toolchest builds commit `43aac7b0fe45f5cd802365e6964c13bfc5e5fb52` only, with its own patch. A newer commit needs a toolchest release, and a check of the patch.
- **One process per job.** The other kinds are servers that stay up. Code that expects a running backend needs a case for a kind that has none between jobs.
- **Vertex order.** The texture step depends on the engine returning the input's vertices unchanged. Toolchest checks this for every job and fails the job when it is not so.
- **Engine limits.** At most 4,194,304 vertices and 512 MiB per file. No sparse accessors. Draco and meshopt compression are not supported. On AMD, Intel and NVIDIA it takes dedicated GPUs only, not the graphics part of a processor.
- **glTF limits.** A skin uses at most 4 bones per vertex here.
- **VRAM.** With 4 beams and the fixed token limit the need hardly depends on the model: 3.9 to 4.3 GiB for the whole card in the tests. About a second after its start the engine also has a peak of 5.3 GiB for 15 ms, the same for every model. The hand test read the card too seldom to see it; phase 04 found it. So a run needs 5.5 GiB.
- **Licences.** The port is Apache-2.0. The weights are MIT. nlohmann/json is MIT.
- **Offline use.** The preview must work with no internet access, like the 3D viewer. The viewer downloads its decoders for Draco and for KTX2 textures from another host, so files with either are refused. It would also load images that are not inside the file, so files with such images are refused too.
- **Test machines.** asmodean (2× R9700, ROCm) and baphomet (RTX 5080, CUDA). Ask before each use, and before stopping any running model.
- **Repository rules.** Branches off `origin/main`, Conventional Commits with no attribution, docs in the same pull request as the change.

## Success criteria

- skin-tokens.cpp builds from the Builds page on ROCm (asmodean) and CUDA (baphomet), in the images as they are.
- The golem as a GLB upload, and a new TRELLIS.2 character as a job, come back rigged on both machines in under a minute at 4 beams.
- The rigged file has the same vertices, triangles, materials and textures as the input. The Khronos glTF validator reports no error that the input did not have.
- The golem's bones have Mixamo names by default, and Godot names when asked. With Godot names, Godot's bone map finds all 22 body bones without work by hand.
- The same seed gives the same rig, and another seed gives a different one.
- With eviction on, an LLM can use the whole card while a rigging instance is idle, and the row reads *Ready*.
- Cancelling a running job frees the GPU within 5 seconds, and the next job works.
- A text file, a file with a skeleton, a Draco file and a file without triangles each give HTTP 400 with a clear message.
- The browser preview moves the rigged model, and the downloaded file has no animation in it.
- `go vet`, `go test ./...` and `make js-test` pass in CI.

## Decisions

Answered by the user on 2027-01-01:

- **Job input** → a finished 3D job of this server, or a GLB upload.
- **Bone names** → a request field picks Mixamo or Godot names, or none.
- **Process** → one run of the engine per job. No Start button; the row reads Ready between jobs.
- **Browser** → a Rig it button and a Try it dialog, with a test motion in the viewer only.
- **Files that already have a skeleton** → refused.
- **Beams** → always 4.
- **Seed** → toolchest pins commit `43aac7b` and adds `--seed` with its own patch. A pull request for upstream is prepared and sent only after the user approves it. The seed part of the patch goes when upstream has the option; the other two parts stay.
- **Reservation with eviction off** → held all the time, like the reservation of every other enabled instance.

Settled by the hand test, or by how the other kinds work:

- **Engine** → skin-tokens.cpp, not UniRig. UniRig needs Python, Blender's module and two models, and its authors name SkinTokens as its successor.
- **Kind name** → `skintokens` in the code. `/v1/models` shows `meta.kind: "rig"` and `meta.api: ["3d.rig.jobs"]`.
- **Weights** → F16 from `LocalAI-io/SkinTokens-GGUF`. The repository calls F16 the normal distribution and keeps F32 for number checks.
- **Default names** → Mixamo.
- **Default seed** → random, and reported in the job, as for 3D jobs.
- **Mesh for the engine** → toolchest writes a file of its own with only the positions and the triangles, in the order of the input. So the engine never reads an uploaded file, and every vertex it returns has a known place in the input.
- **Bone rule** → toolchest finds the body parts from the shape of the skeleton. The rule finds all 22 body bones in the 28 saved skeletons of the hand test and the seed test ([in this file](hand-test-skeletons.json)), also in the knight, whose hands cross.
- **Extra launch arguments** → none for this kind. The engine ignores flags that it does not know, so a mistake would change nothing and say nothing.
- **Textures** → the rig is added to the input file. The engine's own file is only read for the skeleton and the weights.

## Phases

One pull request per phase, each from a fresh branch off `origin/main`.

| Phase | What it adds | Depends on |
|---|---|---|
| [01](phase-01-builder-project.md) | skin-tokens.cpp on the Builds page | – |
| [02](phase-02-kind-catalog-download.md) | The kind, the catalog set, the download | 01 |
| [03](phase-03-glb-rig.md) | GLB code: read a mesh, add a rig, name bones, test motion | – |
| [04](phase-04-run-and-measure.md) | One run per job, Ready, Measure | 01, 02, 03 |
| [05](phase-05-rig-jobs-api.md) | `/v1/3d/rig/jobs` | 03, 04 |
| [06](phase-06-browser-and-docs.md) | Rig it, Try it, the docs page | 03, 05 |
| [07](phase-07-field-test.md) | Field test on ROCm and CUDA, the seed for upstream | 01–06 |
