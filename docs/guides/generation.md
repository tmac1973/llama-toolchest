# Image, video and music generation

Image and video generation (`sd-server` of stable-diffusion.cpp), music (`ace-server` of acestep.cpp) and sound effects (`audiocpp_server` of audio.cpp) can run next to llama-server, and so can [ACE Music](acemusic.md), a second music model that runs in a container. [3D models](#models-3d) made from a picture (`trellis-server` of trellis.cpp) work through the API; their page in the app is still to come. All of these are off until you turn them on.

1. **Turn on** *Generation backends* in Settings (`/settings`).
2. **Build** what you need on Builds (`/builds`): stable-diffusion.cpp for images and video, acestep.cpp for music, audio.cpp for sound effects, or trellis.cpp for 3D models. Each builds with ROCm, CUDA, Vulkan in host installs, or Metal on a Mac. ACE Music needs no build.
3. **Get a model set.** A set is the files one model needs, and the settings it runs with.
    - **Download one** with the *Model sets* tab on Download Models (`/models/browse#generation`). Files go in the `gen-models` folder of the models folder. Video upscaler sets (RelayVSR, SeedVR2) carry the *video* tag.
    - **See how a set runs:** press *Details* on a catalog set or on a set on Models (`/models`). It shows each file, each setting with the reason for it, and the command that toolchest starts. Values in angle brackets, such as `<port>`, are set for each instance.
    - **Use your own files:** press *Add a custom set* on Models (`/models`). Choose the backend and the recipe. The recipe list comes from stable-diffusion.cpp's own recipe files (see [Where recipes come from](#recipes)). It has three groups: the recipes the catalog uses, the other recipes, and the recipes llama-toolchest cannot run. These last ones are greyed, and each shows why, for example a file or an input that llama-toolchest cannot pass to sd-server. Under the list, the form shows the chosen recipe's description from stable-diffusion.cpp, when it has one. The form then shows one field for each file the recipe needs. Type part of a file name to see matching files in the models folder, or paste a Hugging Face file link to download the file (see [Download files for a custom set](#custom-set-downloads)). Toolchest checks that each file exists and is a model file. It never deletes the files you give as paths. A new set's extra launch arguments and test size start from the recipe's own defaults, such as its steps, CFG scale and sampler. sd-server uses a recipe's defaults only when it loads the recipe itself, and llama-toolchest gives it the files one by one, so the form writes them out as flags. Change or clear them as you need. When you choose another recipe, the fields you did not change take that recipe's defaults, and the ones you changed stay. A copy keeps the settings of the set it was copied from.
    - **Start from a known set:** in *Details*, press *Copy as custom set*. The form opens with the recipe, settings and sizes of that set. Files that are on this machine are filled in with their paths. A file that is not gets its Hugging Face link, so *Add set* downloads it. A LoRA file must be local, so for a missing LoRA the field shows the file name. Change what you need, then save. Use this for a different quantization, a fine-tune, or files you already have from ComfyUI.
    - **Video upscaler sets** (backend *Video upscaler*) take two files, a diffusion model and its VAE, and a *Script* in place of the recipe: RelayVSR or SeedVR2. See [Video upscaling](#video-upscaling).
    - **Change a custom set:** press *Edit*. Its name, backend and recipe stay; to change them, copy the set. Stop its instance first. After you change its files or settings, measure the instance again.
    - **Files in a container:** the models folder is `/data/models` inside the container. Toolchest cannot see other host folders. Put the files under the models folder, or mount their folder under it.
4. **Create an instance**: on Models (`/models`), on the *Generation* tab, press *New instance* and choose a build and GPU. It shows on Server (`/server`), on the *Generation* tab.
5. **Measure it.** One test generation records the peak VRAM. The reservation is that plus 10%, rounded up to 512 MiB. *Start* on an unmeasured instance offers to measure first. [Generation reservations](../gpu/reservations.md#measure) explains video sizes, edits, budgets and when Measure stops.
6. **Start it**, or turn on auto-start. Change it with *Edit* while it is stopped. Changes other than auto-start and the port clear the reservation, except a move to an identical GPU, which keeps it ([Measure again](../gpu/reservations.md#remeasure)).

## Where recipes come from { #recipes }

A recipe is stable-diffusion.cpp's description of a model: which files it needs, and its default settings. Each stable-diffusion.cpp build keeps the recipe files of the commit it was built from. The custom set form uses the recipes of the newest build. When there is no build yet, or the newest one is older than this feature, it uses a copy built into llama-toolchest. So a new model that stable-diffusion.cpp adds can be used after the next build, without a llama-toolchest update.

An instance starts only on a build that knows its set's recipe. If you run a set on an older build that does not have the recipe, the start is refused and says so; choose a newer build for the instance. A set whose recipe the current list does not know is kept. *Details* shows a warning, and *Copy* and *Edit* still open it.

### Flags that newer builds removed { #removed-flags }

stable-diffusion.cpp master-1116 removed the separate settings for the high-noise expert of a Wan2.2 A14B pair, such as `--high-noise-cfg-scale` and `--high-noise-sampling-method`. On those builds, both experts use `--cfg-scale` and `--sampling-method`. `--high-noise-steps` and `--moe-boundary` are still there.

Older builds still need these flags, because without them the high-noise expert uses its own default of CFG 7. So the Wan2.2 A14B sets keep them. When an instance starts, toolchest reads the build's `sd-server --help`. If the build does not list one of these flags, toolchest leaves the flag and its value out. *Details* still shows the flags. In the catalog sets, each one has the same value as the flag that replaces it, so the video does not change. If a custom set or an instance gives the high-noise expert a different value, llama-toolchest's log has a warning, and the high-noise expert uses the low-noise value. A request cannot set them either: newer builds refuse high-noise settings other than the step count in a request (*requires an explicit DGL workflow*). That is why Wan2.2 T2V A14B uses CFG 3.5 on both experts, where Wan itself uses 4 and 3.

## Ming-Image { #ming-image }

Ming-Image from inclusionAI makes images for design work: posters, UI drafts, product shots and pictures with a lot of text. It is also the one freely licensed image model in the catalog that makes PNGs with transparent backgrounds. The catalog has two versions:

- **Ming-Image 0.2 Design** (`ming-image-0.2`) is the newer one. inclusionAI retrained the image model and the part that connects it to the text model; the text model itself, the tokenizer and the VAE did not change. In our side-by-side tests it spelled text more cleanly, kept pixel art crisper, and gave transparent images clean edges where 0.1 left a white outline.
- **Ming-Image 0.1 Design** (`ming-image`) is the version Haruspex uses. It stays in the catalog, so existing instances and API calls keep working.

Both use the same settings and about the same memory: the 10 GB text model runs on the CPU, so a set needs about 10.5 GiB of VRAM. They share the VAE, so the second version downloads only its own image model, text model and tokenizer (about 17 GB).

For transparent backgrounds, see [the API page](../api.md#ming-transparent).

### Builds that cannot run Ming-Image { #ming-image-builds }

stable-diffusion.cpp master-1116 to master-1141 take Ming-Image for Z-Image and stop with *cap_pad_token not in model metadata*. master-1142 fixed this. On one of those builds, a Ming-Image instance does not start: the start is refused with a message that names the builds that work, and the Server page shows the same note under the instance. Build master-1142 or newer on Builds, or pick another build for the instance. Builds from before master-1116 still work.

## LTX-2.5 { #ltx-2-5 }

The LTX-2.5 distilled set is the newest LTX model from Lightricks. Like LTX-2.3, it makes video from text, a start image, or a start and an end image, with a sound track in WebM. Its text model is a version of Gemma 4 12B made for LTX, and Lightricks says it keeps hold of long prompts with several people, camera moves and lighting better than LTX-2.3 did.

That text model is only published as a 26 GB bf16 file. The set converts it to Q8_0 while it loads (`--tensor-type-rules`) and runs it on the CPU, so it needs about 13 GB of system RAM and the first load takes longer. Plan for about 42 GB of downloads in all.

LTX-2.5 needs stable-diffusion.cpp master-833 or newer. stable-diffusion.cpp does not support two LTX-2.5 features: multishot scenes, and choosing the length from the prompt. Always send `frames` or `seconds`, or the set's default length is used.

A WebM with sound also needs `ffmpeg`; see [the next section](#ffmpeg).

## Videos with sound need ffmpeg { #ffmpeg }

stable-diffusion.cpp's own WebM writer makes silent video. When a clip has sound, sd-server hands the encode to `ffmpeg` instead, with the `libvpx-vp9` and `libopus` encoders. That covers every WebM from the LTX-2.3 and LTX-2.5 sets, and from Wan2.2 S2V on builds that put the speech in the video.

The container images and the Linux packages bring `ffmpeg` with them; the packages recommend it, and `./setup.sh install --host` offers to install it. Without `ffmpeg`, sd-server would only fail when it writes the file, after all the GPU work. So toolchest checks first: a WebM job from one of these sets is refused with `ffmpeg_missing` (HTTP 503), and Measure for one of them does not start. Each message names `ffmpeg`.

Some sd-server builds (stable-diffusion.cpp master-1163, for one) write the sound of a WebM as PCM, which the WebM format does not allow. A browser may then play the video with no sound, and `ffmpeg` refuses to copy that sound into another WebM. When toolchest gets such a file, it makes the sound Opus (128 kbit/s) with `ffmpeg` and copies the video as it is. If that fails, the job keeps the file as sd-server wrote it, and the server log says why.

To fix it, install `ffmpeg` where llama-toolchest runs (`sudo apt-get install ffmpeg`, `sudo dnf install ffmpeg-free`, or `brew install ffmpeg`), or set `SD_FFMPEG_PATH` to an `ffmpeg` that has both encoders. The check runs for each job, so no restart is needed. In a container, rebuild the image with `./setup.sh rebuild`. Animated WebP and the AVI of kept and continued videos do not need `ffmpeg`.

## Continuing a video { #continue }

A video model makes a few seconds at a time, so a longer video is a chain of clips. The usual way to chain them is to start each clip from the last frame of the one before. One frame carries the picture but not the motion: in our tests a man walking across the shot stopped at the join, and his voice started over. With the LTX-2.5 set, toolchest can instead continue a clip from its last second.

The first clip is sent with `keep_latent: true`. Toolchest then makes it with its own script rather than sd-server's video route, and keeps the model's final latent next to the video. A later request with `continue_from` set to that job's ID holds the first clip's last 25 frames (`overlap_frames`) and its sound for the same second, and makes the rest. In the same test the man kept walking at the same pace, and in two of three tries the join could not be heard. The continuation keeps its own latent too, so a chain can go on as long as you like.

```bash
curl $BASE/v1/videos/jobs -H "Content-Type: application/json" -d '{
  "model": "ltx25-distilled", "keep_latent": true, "frames": 97,
  "prompt": "A man in a yellow jacket walks along a park path, static camera. He says: \"I think I left the keys near the old fountain, I really need to find them before it gets dark.\""}'
# {"id": "7c2e…", …}
curl $BASE/v1/videos/jobs -H "Content-Type: application/json" -d '{
  "model": "ltx25-distilled", "continue_from": "7c2e…", "frames": 97,
  "prompt": "The man keeps walking along the park path at the same pace. He finishes his sentence: \"…before it gets dark. Maybe they fell out of my pocket.\""}'
# {"id": "91ab…", …}
curl $BASE/v1/videos/jobs/91ab…/video -o walk.avi       # both clips, joined
curl $BASE/v1/videos/jobs/91ab…/segment -o walk-2.avi   # the new part alone
```

### Prompts for a continuation { #continue-prompts }

The model plans the whole clip from the prompt, held second included, and it can hear the held sound. So a continuation's prompt has to describe the held second as well as what comes after it, and a spoken line has to start with **exactly the words spoken in the held second: no fewer, and no more.**

- **Too few words.** If the prompt starts a new sentence while the held second still has speech in it, the model plans the start of that sentence for the held second. The held sound replaces it, so the new speech starts in the middle of a sentence ("…my pocket when I sat down").
- **Too many words.** If the quoted words were spoken before the held second, the held sound doesn't have them, and the model says them after the join. You hear them twice ("…by the gate. By the gate. I will look there first").

The example above works because the first clip runs out of time on "dark": its last second is "…before it gets dark", so that is where the second prompt starts. The held second is the last `overlap_frames` frames (25 frames, about 1 s at 24 fps) of the clip being continued.

What helps:

- **Know what the held second says.** Listen to the last second of the clip, or run it through speech-to-text. If you wrote the line yourself and it runs to the very end of the clip, its last few words are usually it.
- **End a clip in silence** if you can. Give it a short line, or end the prompt with a pause ("…he stops and looks around"). When the held second has no speech, the continuation's prompt needs no quote from it: start the new line fresh.
- **Keep the new speech short enough for the new part.** A 4 s clip with a 1 s hold has about 3 s for new speech. In one of our tries the speech after the join felt rushed.
- If you can't tell what the held second says, describe it without quoting ("He finishes his sentence, then says: '…'"). The model then makes up the end of the sentence, but it doesn't repeat or cut words.

### What to know { #continue-limits }

- **The result** of a continuation is the whole video so far, with a 20 ms sound crossfade at each join. `video.segment_url` gives the new part alone, for tools that join clips themselves.
- **AVI only.** These jobs are made by a DGL script, and DGL writes sound only into AVI (MJPEG with PCM). `output_format` defaults to `avi`; `webm` and `webp` are refused.
- **Same settings along a chain.** A continuation must use the same model, size and fps as the clip it continues. Its length may differ. It takes no start image; a kept first clip may have one. Neither can end on an image.
- **Lengths** are rounded down to 1 + 8k frames (97, 105, 113, 121). `overlap_frames` must be 1 + 8k too, and fewer than the new clip's frames.
- **A clip made without `keep_latent` cannot be continued.** stable-diffusion.cpp has no encoder for LTX sound, so the held sound must come from the kept latent, not from a video file.
- **Files.** A kept job's latent is about 3 MB at 768×512. It is deleted with its job, like the video (50 video jobs, 24 hours). A continuation takes its own copy of what it needs when it is accepted, so deleting the earlier job does not break a continuation that is waiting.
- **Memory and speed.** A continuation fits in the reservation Measure sets for normal jobs, and a long chain needs no more GPU memory than one clip: the joining happens on disk. On a 32 GB Radeon AI PRO R9700 a 121-frame 1280×720 continuation took 206 s, about 40 s more than a normal clip. With the text model on the CPU and a 23 GiB budget (a 24 GB card), it still fit, but took 470 s: the model then has to stream its weights, and a continuation does that once per step. Medium sizes are as fast as normal clips there. Chains do take disk space, as each continuation keeps the whole video so far, and an AVI cannot pass 4 GiB.
- **Which models:** only LTX-2.5 for now, on stable-diffusion.cpp builds with DGL. `/v1/models` lists `continue` in such an instance's `capabilities`, and the *Model sets* tab on Download Models tags the set *continue*. On a build without DGL, `keep_latent` is refused with `backend_unavailable`. Its instance starts with `--model-dir` for the set's folders, because sd-server only lets a DGL script load models from there. Other models will follow once each has been tested.

## Speech-to-video { #speech-to-video }

Wan2.2 S2V (the `wan22-s2v` recipe) makes the person in a picture speak or sing along with an audio track. A set for it needs one more file than the other Wan sets, the *Audio encoder* (wav2vec2 Large English), and it has the `start_image` and `audio` capabilities.

- **Both inputs are needed:** a `start_image` with the face, and an `audio` track as a WAV, MP3 or FLAC file. A job without one of them is refused.
- **Length:** with no `frames` or `seconds`, the video is as long as the audio. Audio that is longer than the set's limit is then refused. Send a length to cut it instead.
- **Frame rate:** the model always makes 16 fps. A different `fps` in a request is replaced, and the custom set form saves 16.
- **Sound:** sd-server builds from stable-diffusion.cpp 6cd0ef1 (2026-11-22) put the audio in the WebM, which needs [ffmpeg](#ffmpeg). Older builds make a silent video; add the track yourself, as the [API page](../api.md#generation-api) shows.
- **Measure** sends a test picture and a test tone as long as the test video.

## ACE Music { #acemusic }

[ACE Music](https://acemusic.ai) v1 Flash is a second music model, next to ACE-Step, with clearly better sound in our tests. It runs on AMD and NVIDIA GPUs, from a container image that toolchest pulls and starts, so it needs Docker or Podman and no build. Through `/v1/music/jobs` it makes new songs, covers that follow the score of an earlier song, and retakes. Covers of uploaded songs, repaints and stems stay with ACE-Step. Its license asks for the "ACE Music" credit, and offering music generation to other people needs a separate license. [ACE Music](acemusic.md) has the setup, the request fields, the VRAM figures and the license terms.

## Sound effects { #sound-effects }

Sound effects for games and videos come from [audio.cpp](https://github.com/0xShug0/audio.cpp), a separate engine you build on Builds (`/builds`) like the others. The catalog has two sets, both with *Sound* in the Backend column: **Stable Audio 3 Small-SFX**, fast and the better-sounding of the two in our tests, and **MOSS-SoundEffect v2**, slower but under Apache-2.0. Sound-effect sets come only from the catalog. An instance runs `audiocpp_server` with a config file that toolchest writes into the instance's folder at each start; *Details* shows both the command and the file.

A measured instance has a *Try it* button on the Server page for making, playing and downloading takes, and clients use [`/v1/sound/jobs`](../api.md#generation-api). [Sound effects](sound-effects.md) has the setup, the dialog, prompt tips and the licenses.

## 3D models { #models-3d }

[trellis.cpp](https://github.com/pwilkin/trellis.cpp) runs Microsoft's TRELLIS.2-4B, which turns one picture of an object into a textured 3D model (a GLB file). [Build trellis.cpp](builds.md#trellis), download a set, add an instance and measure it. Then send your pictures to [`/v1/3d/jobs`](../api.md#generation-api). There is no page in the app for it yet.

The catalog has two sets, tagged *image* and *GLB*. They come only from the catalog, and they share two of their ten files, so having both takes less disk space than the two sizes added together.

| Set | Download | Peak VRAM at resolution 1024 |
| --- | --- | --- |
| **TRELLIS.2 4B Q8** | 10.0 GB | 5.6 GiB |
| **TRELLIS.2 4B F16** | 16.5 GB | about 6.4 GiB |

We measured the peaks with a detailed character on a Radeon AI PRO R9700. Each set took about 6 minutes for it; simpler objects need less time and less memory. The Q8 figures on this page come from *Measure*. The F16 ones are the use of the whole card in a test outside toolchest, so they can be a little high.

### Measure { #models-3d-measure }

*Measure* asks for a resolution: 512, 1024 or 1536. A higher one gives a more detailed model and needs more time and memory. Toolchest then makes one model from a test picture, a character with many small parts, with nothing else on the GPU, and reserves the peak plus 10%. The row shows the result as *measured for up to 1024*, for example. That is the highest resolution the instance takes; to allow more, measure again at a higher one. An instance whose reservation you typed in by hand takes 512 only.

| Resolution | Time on an R9700 | Peak VRAM, Q8 set | Peak VRAM, F16 set |
| --- | --- | --- | --- |
| 512 | about 1.5 minutes | 2.4 GiB | about 3.6 GiB |
| 1024 | about 6.5 minutes | 5.6 GiB | about 6.4 GiB |
| 1536 | about 15 minutes | not measured | about 13.4 GiB |

`trellis-server` has no setting that limits its memory. Toolchest watches the test instead, and stops it when it needs more than the card can give the instance. The memory a model takes depends on the picture as well as the resolution, so an object even more complex than the test character can go past the reservation.

Each instance keeps its temporary files in a folder of its own, `gen-instances/<instance>/tmp` in the data folder, which toolchest empties at each start. Deleting the instance deletes that folder too.

### Jobs { #models-3d-jobs }

A job takes one picture and gives back one GLB file. There is no prompt, so to start from text, make the picture with an image model first. PNG, JPEG and WebP pictures all work, and toolchest checks the picture before the job joins the queue, so a damaged file gets a clear error at once instead of a failure some minutes later.

- **One object, all of it in view.** Use a plain or a transparent background. If the picture has no transparency, the BiRefNet model takes the background out.
- **Save it upright.** Phone pictures often carry a mark that says how to turn them, and trellis.cpp does not read it.
- **Set `faces` for games.** The default is up to 300,000 triangles. 5,000 to 25,000 suits most props, and `normal_map` brings back some of the lost detail.

`trellis-server` cannot stop a model once it has begun. When you cancel a running job, toolchest therefore restarts the instance's server, and the next job starts as soon as the server answers again.

### License { #models-3d-license }

The models are under the MIT license, except for the DINOv3 image encoder, which has Meta's [DINOv3 License](https://ai.meta.com/resources/models-and-libraries/dinov3-license). That license rules out some uses, such as weapons, so read it before you use the models in a product.

## Video upscaling { #video-upscaling }

A video upscaler set makes a clip larger and sharper. Unlike an image upscaler run on each frame, it looks at several frames at once, so the result stays steady from one frame to the next instead of flickering. Two models are supported, both from stable-diffusion.cpp:

- **RelayVSR**, as ×2 and ×4 catalog sets. It works on windows of frames that share one frame with the next window, so the joins are smooth. It has a fast CUDA path on NVIDIA cards; ROCm and Vulkan use a slower tiled path.
- **SeedVR2**, as the 3B catalog set. It restores detail well. By default it works on one frame at a time to save memory; a larger window gives smoother motion. The 7B Sharp model works as a custom set (see [Custom sets](#video-upscaling-custom)).

Clients send clips to [`/v1/videos/upscale/jobs`](../api.md#generation-api). There is no page in the app for it.

What it takes, for an 81-frame 832×480 clip (more in [Measured reservations](../reference/measured-reservations.md#table)):

| Set | Radeon AI PRO R9700 (32 GB, ROCm) | RTX A4000 (16 GB, CUDA) |
| --- | --- | --- |
| RelayVSR ×2 | ~11 GiB, ~70 s | ~10 GiB, ~30 s |
| RelayVSR ×4 | ~27 GiB, ~5 min | Does not fit; 512×288 does (~12 GiB) |
| SeedVR2 3B, window 1 | ~11 GiB, ~4 min | ~11 GiB, ~5 min |
| SeedVR2 3B, window 5 | ~26 GiB, ~12 min | Does not fit |

RelayVSR is fast on NVIDIA cards (a fused CUDA kernel) and slower, but working, on Radeon.

### What you need { #video-upscaling-build }

Both models run as DGL scripts (stable-diffusion.cpp's graph language), which came in stable-diffusion.cpp master-1116. An instance on an older build does not start; it says *video upscaler sets need stable-diffusion.cpp master-1116 or newer (DGL)*, and the Server page shows the same note under the instance. Build a newer stable-diffusion.cpp on Builds, or pick a newer build for the instance.

Toolchest sends its own two scripts to sd-server with each job. You do not need to set up anything else.

### Clip formats { #video-upscaling-formats }

The upscaler reads what stable-diffusion.cpp reads, and toolchest checks a clip before it gives it to the GPU:

- **AVI** with 24-bit RGB or MJPEG video, and PCM or 32-bit float audio (or none).
- **WebM** with VP8 video where every frame is a keyframe, and PCM16, Opus or Vorbis audio, or none. stable-diffusion.cpp cannot read Opus or Vorbis, so a clip with that sound is upscaled without it. Video jobs on builds that write VP8 make this kind of WebM, so their videos can go straight into the upscaler. Newer builds write VP9 when the video has sound; send those clips as AVI.
- **WebP**, animated (all frames the same length) or still.

MP4 is not accepted, and neither are VP9, ordinary VP8 WebM with in-between frames, or AAC audio. The error says what was wrong. To convert a clip on the client, MJPEG AVI is the simplest target:

```bash
ffmpeg -i in.mp4 -c:v mjpeg -q:v 3 -c:a pcm_s16le out.avi
```

The result comes back as `webm` (the default; it has no sound) or `avi` (MJPEG with the clip's sound). When the result has no sound but the clip had some, the job says `audio_dropped`: webm output, or a WebM clip with Opus or Vorbis sound.

While the job runs, its `progress` says which window is being upscaled: `pass` of `passes`. Each window is one pass, and the count comes from the clip's frames and the window size. `completed` and `total` count the steps of the current stage only, so they start again at each stage and each window. To draw one progress bar that only goes up, use `pass` and `passes`. Older stable-diffusion.cpp builds (master-1132, for one) report the whole script as one `executing` stage with no pass, so `pass` is left out there; `passes` is still given.

### Limits { #video-upscaling-limits }

stable-diffusion.cpp holds the whole decoded clip in memory, and refuses more than 256 MiB of it: 3 bytes × width × height × frames. That is about:

| Clip size | Most frames |
| --- | --- |
| 832×480 | 224 |
| 1280×720 | 97 |
| 1920×1080 | 43 |

Split longer clips on the client and upscale the parts. The joined result may be up to 4 GiB, and one window has its own limit (1 GiB for RelayVSR, 256 MiB of float data for SeedVR2). The error gives a window size that fits.

After [Measure](#video-upscaling-measure), the instance also refuses clips larger than the one it was measured with. Width, height, frame count and window are each checked on their own, so a portrait clip needs a portrait measurement.

### Window size { #video-upscaling-window }

`window_size` is how many frames the model looks at together. More frames give smoother motion and use more GPU memory.

- **RelayVSR:** 2 to 32, default 16. Each window shares its last frame with the next one:

```mermaid
flowchart LR
    A["Clip<br/>frames 1–31"] --> B["Window 1<br/>frames 1–16"]
    A --> C["Window 2<br/>frames 16–31"]
    B --> D["Upscale"]
    C --> E["Upscale"]
    D --> F["Join, frame 16 once"]
    E --> F
```

- **SeedVR2:** 1, or 5, 9, 13 and so on up to 33 (the model pads windows to 4n+1 frames, so other sizes would waste work). The default, 1, treats each frame on its own. Larger windows smooth the motion, but the joins between windows can show.

### Custom sets { #video-upscaling-custom }

In *Add a custom set*, choose the *Video upscaler* backend, then the *Script*, the two files and the scale. The files must match the script, and for RelayVSR the scale must match the files: the ×2 and ×4 files are different models, and the form refuses a mismatch when the file name says which one it is. SeedVR2 can make a clip 2, 3 or 4 times larger with the same files.

For SeedVR2 7B Sharp, use `diffusion_models/seedvr2_7b_sharp_int8_convrot.safetensors` (8.3 GB) and `vae/seedvr2_ema_vae_fp16.safetensors` from [Comfy-Org/SeedVR2](https://huggingface.co/Comfy-Org/SeedVR2). That repository also has fp16, fp8, mxfp8 and nvfp4 variants, but stable-diffusion.cpp's guide names only the int8_convrot files. On a 16 GiB RTX A4000 the 7B model peaked at 14.0 GiB for 33 frames at 832×480 and took 155 s for that clip, about 1.2 times as long per frame as the 3B set. Memory grows with the frame count, so on a 16 GiB card measure it at the clip length you need.

### Measure { #video-upscaling-measure }

*Measure* asks for a test clip: its width and height before scaling (multiples of 16), its frame count, and the window size. Toolchest writes a clip of that size, upscales it once with nothing else on the GPU, and reserves the peak plus 10%. Clips up to that size are then allowed. The default is 832×480 with 81 frames, five seconds of Wan video, with the script's default window.

The frame count matters as well as the size: RelayVSR ×2 at 832×480 needed 6.8 GiB for 33 frames and 8.6 GiB for 81 on an RTX A4000. Measure the longest clip you plan to send.

On stable-diffusion.cpp master-1129 and newer, a video upscaler instance runs inside `--max-vram`, as image and video instances do. Measure runs the test clip inside the room the card can give the instance, and the instance then keeps to its reservation. If a step needs more than the limit, sd.cpp keeps part of the weights in system RAM, which is a little slower.

Older builds run video upscalers without `--max-vram`. Their DGL engine plans for far more memory than the run uses and fails under a limit (*diffusion output shape [] does not match input*), even when the limit is above the measured peak. On those builds, as for the ESRGAN upscaler, ace-server and audiocpp_server, the reservation is only used for planning. When a clip does not fit, the job fails with *sd.cpp ran out of GPU memory for this clip size or window*. From master-1129, sd.cpp's part of that message also says which step ran short and how much memory it needed and had.

### Cancelling { #video-upscaling-cancel }

A job still waiting in the queue is simply taken out of it. For a running job, toolchest asks stable-diffusion.cpp to cancel it, which works from master-1132. sd.cpp stops at its next cancellation check, so the step it is on may finish first; toolchest waits up to 30 seconds for that, and the instance stays loaded for the next job.

Older builds cannot stop a running upscale, and a job that is still running after 30 seconds is treated the same way: toolchest stops the instance to free the GPU. The next job starts it again, which means loading the weights again.

## Download files for a custom set { #custom-set-downloads }

A file field of the custom set form takes a path in the models folder, or a link to one file on Hugging Face. One set can have both local files and links. LoRA files must be local files.

To choose a file, press *Browse* next to the field. The dialog shows:

- **Suggested repositories:** the repository the recipe links to, and the repositories that catalog sets use for this slot. Press one to list its files.
- **Files that catalog sets use for this slot**, for example the text encoder of the FLUX.2 klein set when you make a FLUX.2 klein set of your own.
- **The files of one repository**, with their sizes. Type any repository (`org/name`) or paste a Hugging Face link, and press *List files*. The list shows model files only (`.safetensors`, `.gguf`, `.ckpt`, `.pt`, `.pth`; `.json` for the tokenizer). *Show all files* shows the rest. A repository in the Diffusers layout gets a note: sd-server needs one combined file, so look for a single-file or GGUF version.

*Use* writes the file's link into the field. You can also paste a link yourself: copy it from the file's page on Hugging Face, for example `https://huggingface.co/stabilityai/sd-turbo/blob/main/sd_turbo.safetensors`. Links with `/resolve/` in place of `/blob/` work too.

A copy of a set (*Copy as custom set*) fills each file that is not on this machine with its Hugging Face link. *Add set* then downloads only those files. To change one file first, for example to a different quantization, press *Browse* next to it.

Above *Add set*, the form shows how much the links download and how much space is free. It changes when a field changes.

When you press *Add set*:

1. Toolchest asks Hugging Face for the commit that the link's branch points to now, and the file's size. The set keeps that commit, so a resumed download gets the same file even if the repository changes later.
2. A file that is already in the `gen-models` folder at the same size is used as it is. A catalog set may have downloaded it before.
3. If the other files do not fit in the free space of the models folder, the set is not added. The message gives both sizes.
4. Toolchest saves the set and starts the downloads. The set's row on Models shows the progress. An instance cannot start until all the files are there.

When a file finishes, toolchest checks that it is a model file (GGUF, safetensors or PyTorch; a JSON file for the tokenizer). If it is not, for example a README or an HTML page, toolchest deletes it. The row then shows *Incomplete (wrong file)*, and its tooltip gives the reason. Edit the set to give another file. Saving the edit starts its download, so you do not need *Resume*.

*Resume* also continues a download that stopped. A download that a restart stopped starts again by itself (see [After a restart](models.md#downloads-restart)). Both download from the commit the set keeps.

When you delete the set, toolchest deletes the files it downloaded for it, and the folders that are then empty, but not the files another set still uses. It never deletes files you gave as paths.

A gated model needs a Hugging Face token in Settings, and you must agree to the model's terms on Hugging Face first. Browse lists a gated repository's files even without access, so *Add set* checks each file to download first. If the token cannot download it, the set is not added, and the message (also in the line above *Add set*) says what to do. See [HuggingFace token](settings.md#hf-token).

## GPU memory { #gpu-memory }

Generation backends share the GPUs with the LLMs. These pages explain how:

- [Generation reservations](../gpu/reservations.md): the room that each instance keeps free, and how Measure sets it.
- [LLMs and generation backends on one GPU](../gpu/taking-turns.md): the job queue, and how LLMs and backends take turns when both do not fit.
- [Measured reservations](../reference/measured-reservations.md): what each catalog set needed on two test cards.
