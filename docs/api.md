# Using the API

The server speaks the OpenAI `/v1/*` API. Point any OpenAI-compatible client at it. The API reference is in the app, at `/docs/api` on your own install. It lists the `/v1` routes that toolchest handles or checks itself, `/tts`, `/rerank` and the ACE-Step routes, with a form to try each one. `/openapi.json` has the same for code generators. The `/api` routes for [Basalt](#basalt-api), [Strata](#strata-api) and the [Radiance Converter](#radiance-convert-api) are described only on this page.

```bash
curl $BASE/v1/chat/completions \
  -H "Content-Type: application/json" \
  -d '{
    "model": "unsloth-Qwen3.5-4B.Q4_K_M",
    "messages": [{"role": "user", "content": "hello"}]
  }'
```

## Default model name { #default-model }

Set a client's model to `default` and it works with whichever chat model you use, so you don't have to edit each client when you switch models. It can stand for a llama.cpp chat model or a fork instance. For a model of Radiance, Basalt, Strata or an external endpoint, send its own name. Real model names and aliases still work as before. On each chat request, `default` becomes one real model, picked in this order:

1. The model or fork instance you pinned.
2. The loaded chat model, or running fork, that answered a chat request most recently.
3. The chat model you used last before the server restarted. It loads with the usual room checks.

If none of these exists, the request gets a `503` with the code `no_default_model`. A pinned model that is not loaded loads as it would under its own name. A pinned fork that is stopped answers `503`, unless it has an idle stop: then the request starts it. When a pinned model is deleted or disabled, or its fork instance is removed, the pin is cleared.

The name applies to `/v1/chat/completions`, `/v1/completions`, `/v1/messages` and `/v1/responses`. A chat request with no `model` field counts as `default`. On any other route, `default` gets a `400` with the code `default_model_chat_only`, because embedding, reranking and generation models keep their own names. The response's `model` field names the model that actually answered.

`/v1/models` lists the name first, so a client's model picker shows it. Its `meta` says that it's virtual and which model it goes to right now, and why: `pinned`, `loaded` (the loaded model used last) or `last used` (the next request loads it). The entry is left out while the name is off or has nowhere to go.

```json
{"id": "default", "object": "model", "created": 0, "owned_by": "llama-toolchest",
 "meta": {"kind": "text", "virtual": true, "target": "unsloth-gemma-4-12b-it.UD_Q6_K_XL", "target_reason": "loaded"}}
```

If a model, alias or fork instance already has the name `default`, that one wins and the virtual name stays off until you rename it. Set the name and the pin in [Settings → Default model](guides/settings.md#default-model). They are kept in the config file as:

```yaml
default_model:
  name: default    # what clients send; empty means "default"
  pin: ""          # a model ID, or fork:<instance ID>; empty means no pin
  off: false       # true turns the name off
```

## Speech API { #speech-api }

`POST /tts` goes to llama-server's own `/tts` as it is, behind the same API key as `/v1/*`. If the model is not loaded, toolchest loads it first. The answer is a WAV file. Send JSON, or a multipart form with the voice to copy as a `speaker_ref` file. Get a model from [Get speech models](guides/download-models.md#speech-models).

```bash
curl $BASE/tts -o line.wav \
  -F model=moonbox-dev-Qwen3-TTS-12Hz-1.7B-Base.Q8_0 -F input="The ship left at dawn." -F lang=en \
  -F speaker_ref=@voice.wav -F speaker_ref_text="What is said in voice.wav." -F seed=7
```

With a model that has voices of its own, name one instead of sending a recording:

```bash
curl $BASE/tts -o line.wav -H 'Content-Type: application/json' \
  -d '{"model": "ggml-org-Kokoro-82M.F32", "input": "The ship left at dawn.", "voice": "am_michael", "speed": 1.1}'
```

The fields are llama-server's. Which ones a model uses depends on the model:

| Field | What it does | Models that use it |
| --- | --- | --- |
| `seed` | `-1` (the default) is random. Another seed gives another take. The same seed gives the same audio on the CPU, but on a GPU it can give a slightly different take. | All |
| `temperature`, `top_k`, `top_p` | Sampling. Leave them out for the server's and the model's own values. | Qwen3-TTS. ZONOS3 and VoxCPM2 take only `temperature`. Kokoro and S2 Pro use their own values. |
| `voice` | One of the model's own voices. llama-server's `GET /props` lists them. Not with `speaker_ref`. | Kokoro (54), ZONOS3 (27), Reverb-TTS (16), Chatterbox (`default`) |
| `speaker_ref`, `speaker_ref_b64` | A recording of the voice to copy. | Qwen3-TTS, Chatterbox, ZONOS3, VoxCPM2, S2 Pro, Reverb-TTS. Kokoro answers `400`. |
| `speaker_ref_text` | What is said in that recording. The copy is closer. Qwen3-TTS needs a recording of 30 s or less, llama.cpp b12491 or newer, and a projector with the reference encoder. S2 Pro uses the first 30 s. Reverb-TTS needs it, with a recording of 3 to 10 s. | Qwen3-TTS, S2 Pro, Reverb-TTS |
| `speed` | Pace as a factor of the model's own (`1.0`). Needs b12238 or newer. | Kokoro, ZONOS3, Reverb-TTS. The others answer `400` for any value other than `1.0`. |
| `loudness` | Target loudness in LUFS, below `0`. | ZONOS3 |
| `flow_steps`, `cfg_scale` | Steps of the audio generator (2 to 32, default 10), and how closely it follows the text (default 2.0). Fewer steps are faster. Reverb-TTS takes only `flow_steps` (default 8). | VoxCPM2, Reverb-TTS |
| `raw_prompt` | Give `input` to the model as it is, without its own text preparation. With Kokoro, use it to send phonemes. | Kokoro, ZONOS3 |
| `lang` | Language of the text. | Qwen3-TTS, Kokoro (`en-us`, `en-gb`), ZONOS3 (numbers and times only), Reverb-TTS (`en`, `de`, `es`, `fr`, `it`, `pl`, `pt`). The others read the language from the text. |
| `response_format`, `stream` | `wav`/`pcm`/`pcm16`, and audio sent as it is made. | All |

A model that cannot change its pace answers `400` for `speed`, so a client that needs another pace has to time-stretch the audio itself. Some models read tags in the text: VoxCPM2 a voice description in brackets at the start, S2 Pro tags such as `[laughing]` and speaker tags such as `<|speaker:0|>`. The API reference (`/docs/api`) has every field. llama-server also answers the OpenAI-style `POST /v1/audio/speech` with the same models.

## Decision API { #decision-api }

A decision model reads a state, such as a customer message, and answers questions about it with probabilities. It does not write a reply. Toolchest reads from the model file whether it is one and gives it the *decision* badge. Clef-2 and NVIDIA Nemotron 3.5 Decision 8B are examples; llama.cpp v1.2.0 or newer runs both. Send the questions to `POST /v1/systemone`, behind the same API key as `/v1/*`. If the model is not loaded, toolchest loads it first. Get a model from [Decision models](guides/download-models.md#decision-models).

```bash
curl $BASE/v1/systemone \
  -H "Content-Type: application/json" \
  -d '{
    "model": "dbirks-NVIDIA-Nemotron-3.5-Decision-8B-GGUF.Q4_K_M",
    "state": "Customer message: I was charged twice for my order last week and nobody has replied.",
    "questions": {
      "route":   {"type": "choice", "instructions": "Which team should handle this?",
                  "criteria": {"billing": null, "shipping": null, "technical": null}},
      "angry":   {"type": "noul", "instructions": "Is the customer angry?"},
      "urgency": {"type": "score", "instructions": "How urgent is this?",
                  "criteria": ["can wait", "this week", "today", "right now"]}
    }
  }'
```

Each answer has the probabilities of the options. A `choice` gives the most likely option, a `noul` the chance of yes, and a `score` the expected level, which can fall between two levels. The example above gave `billing` at 0.999, yes at 0.76, and 1.04 (this week).

Most decision models answer nothing else: llama-server refuses a chat request with `501`. Toolchest lists them in their own *Decision* section of *Available Models*, leaves them out of the agent configs, and does not offer them for benchmarks, which send chat requests. A decision model that also writes text, such as granite-switch, stays with the chat models.

Some models read the whole prompt in one micro-batch: Clef-2 and the other clef models, laya, LFM2-D1 Omni, the LFM3 decision models and vllm-d3. For these, the state, the files and all the questions must fit in `--ubatch-size`. At llama.cpp's default of 512, one image is already too much, so toolchest starts these models with a micro-batch and batch of 2048 when they are added. A model added before that keeps its settings: set Micro-batch to 2048 on its Configure page. If a long request still fails, raise the micro-batch and the batch together. The [llama.cpp server documentation](https://github.com/ggml-org/llama.cpp/blob/master/tools/server/README.md#post-v1systemone-typesafe-compatible-system-one-api) has the image and audio input and each model's limits.

## Image, video, music, sound, 3D and rigging API { #generation-api }

Instances show in `/v1/models` with `meta.kind` `image`, `video`, `music`, `upscale`, `vupscale`, `sound`, `3d` or `rig`. Use the instance or set ID as `model`. `meta.api` lists the routes of each instance, `meta.video` the limits of a video instance, and `meta.tasks` the tasks of a music instance. A music instance also says what it takes: `meta.uploads` is true when it takes an uploaded song (`audio` or `ref_audio`), `meta.score` is true when a cover takes an ABC `score`, and `meta.max_duration` is the longest song in seconds. ACE Music adds `meta.max_request_bytes`, the largest body its service reads. `meta.max_edit_images` gives the most reference images of an edit, and `meta.scale` the factor of an upscaler. A rigging instance gives the largest file and the most vertices it takes in `meta.max_file_bytes` and `meta.max_vertices`. `meta.measuring` is true while an instance is being measured. It refuses requests until the measurement ends. The API reference (`/docs/api`) has every field and error.

| Kind | Wait for the result | Job (answers at once with an ID) | Download |
| --- | --- | --- | --- |
| Image | `POST /v1/images/generations`, `/v1/images/edits` | `POST /v1/images/jobs` | `…/jobs/{id}/image/0` |
| Upscale | `POST /v1/images/upscale` | – | In the answer |
| Video | `POST /v1/videos/generations` | `POST /v1/videos/jobs` | `…/jobs/{id}/video` |
| Video upscale | – | `POST /v1/videos/upscale/jobs` | `…/jobs/{id}/video` |
| Music | – | `POST /v1/music/jobs`, or the ACE-Step routes `/release_task`, `/query_result`, `/v1/audio` | `…/jobs/{id}/audio` |
| Sound | – | `POST /v1/sound/jobs` | `…/jobs/{id}/takes/{n}/audio` |
| 3D model | – | `POST /v1/3d/jobs` | `…/jobs/{id}/model` |
| Rig (a skeleton for a 3D model) | – | `POST /v1/3d/rig/jobs` | `…/jobs/{id}/model` |

- **Jobs:** `GET` a job until `status` is `succeeded`, `failed` or `cancelled`. `phase` shows progress (`starting`, `queued`, `generating` or `composing`/`synthesizing`, `saving`) and `queue_position` the jobs ahead. `GET /v1/{images,videos,music,sound,3d}/jobs?status=…` lists jobs, `GET /v1/videos/upscale/jobs` the video upscales, and `GET /v1/3d/rig/jobs` the rig jobs.
- `DELETE` cancels an unfinished job or deletes a finished one. A running image cannot stop. A running video or video upscale can; on stable-diffusion.cpp builds before master-1132, cancelling a video upscale stops its instance. Cancelling a running 3D job restarts its instance. Cancelling a running rig job stops its engine, and the next job can start at once. Results stay 24 hours, up to 200 image, music, sound, 3D or rig jobs and 50 video or video upscale jobs. Jobs survive a restart, but unfinished ones show `failed`.
- **Image:** a job takes the JSON of `/v1/images/generations`, or the multipart form of `/v1/images/edits` for an edit. Edits need a set with the `edit` capability.
- **Masked edits:** add a `mask` file to an edit to change only part of the picture: white where it may change, black where it stays. sd-server's edit route gives the pictures to the model only as references, and stable-diffusion.cpp builds with DGL refuse a mask without a start picture (`mask_image requires init_image`). So toolchest sends a masked edit to sd-server's `/sdapi/v1/img2img` route instead, with the first picture as the start picture and `strength` 1.0, and gives the answer back in the usual edit shape. To use another strength, set `strength` in the prompt's `<sd_cpp_extra_args>` block. A masked edit always comes back as PNG. A photo is too long for that block, which has a [length limit](#extra-args-limit). Outside the mask, the picture can still change a little, because it goes through the model's VAE.
- **Upscale:** JSON with `image` (base64) and, if you like, `repeats` (1–4), `tile_size` and `output_format`. It needs an upscaler set, such as Real-ESRGAN x4plus: each run makes the image 4 times wider and higher, up to 8192 pixels. stable-diffusion.cpp master-1119 removed sd-server's own upscale route, so on builds with DGL (master-1116 and newer) toolchest runs the upscale as a DGL script. The answer has the same form, but the image must be PNG, JPEG or GIF, and the result is PNG or JPEG (no WebP). The upscaler sees only the colors; when the image has transparency, a PNG result gets it back, scaled to the new size. A JPEG result, and the result on older builds, has no transparency.
- **Video:** JSON or multipart with `prompt`, `size`, `frames` or `seconds`, `fps`, `start_image`, `end_image`, `audio`, `output_format` (`webm`, with sound for LTX-2.3 and LTX-2.5, or `webp`), `extra`. Requests above the measured size are refused (`over_measured_size`). A WebM with sound needs `ffmpeg` where llama-toolchest runs; without it the request is refused with `ffmpeg_missing` (HTTP 503) before any GPU work. Its sound is Opus: when sd-server writes PCM into the WebM, toolchest converts the sound. See [Videos with sound need ffmpeg](guides/generation.md#ffmpeg).
- **Continuing a video:** on an instance with the `continue` capability (LTX-2.5 on a build with DGL; `meta.video.continue` gives the defaults), send the first clip with `keep_latent: true`, then `continue_from` with its job ID (and, if you like, `overlap_frames`). The continuation holds the last second of picture and sound, so motion and speech carry over. Its `video` is the joined video so far, as AVI, and `video.segment_url` the new part alone. Its prompt must describe the held second too: a spoken line starts with exactly the words spoken in that last second, no fewer (or the new speech starts mid-sentence) and no more (or they are said twice); see [Prompts for a continuation](guides/generation.md#continue-prompts). Errors: `source_not_found`, `source_not_ready`, `source_not_kept`, `source_mismatch`. See [Continuing a video](guides/generation.md#continue).
- **Video upscale:** a multipart form with the clip as the `video` file (up to 512 MiB), or JSON with `video` as base64 or a data URL. `model` is a video upscaler instance or set (`meta.kind` `vupscale`), and `output_format` is `webm` (default, no sound) or `avi` (keeps the sound). `seed` and `window_size` are optional. The clip must be AVI (RGB or MJPEG), WebM with VP8 keyframes, or WebP; MP4 is refused. A WebM's Opus or Vorbis sound cannot be read, so it is dropped (`audio_dropped`). While the job runs, `progress.pass` of `progress.passes` is the window being upscaled; draw a progress bar from these, because `completed`/`total` start again at each stage. It is checked before it reaches the GPU, against stable-diffusion.cpp's limits and the size the instance was measured with, and the error says what to change. `meta.vupscale` gives the scale, the window sizes and the measured size. Cancelling a running upscale cancels it in stable-diffusion.cpp (master-1132 and newer); on older builds, or when the job has not stopped after 30 seconds, toolchest stops the instance instead. See [Video upscaling](guides/generation.md#video-upscaling).
- **Speech-to-video:** a set with the `audio` capability (Wan2.2 S2V) needs a `start_image` (the face) and an `audio` track: a WAV, MP3 or FLAC file, as a multipart file or base64. With no `frames` or `seconds`, the video is as long as the audio. The model makes only 16 fps (`meta.video.fixed_fps`), so a different `fps` is replaced. sd-server builds from stable-diffusion.cpp 6cd0ef1 (2026-11-22) put the audio in the WebM. Older builds make a silent video, so add the track yourself, for example with `ffmpeg -i video.webm -i speech.wav -c:v copy -c:a libopus -shortest out.webm`.
- **Music:** `caption`, `lyrics`, `duration` (up to 600 seconds). To work on an existing song, set `task_type` (`cover`, `repaint`, `lego`, `extract`, `complete`) and post it as multipart with an `audio` part. `lego`, `extract` and `complete` need a base model.
- **ACE Music:** an [ACE Music](guides/acemusic.md#songs) instance takes `/v1/music/jobs` and the ACE-Step routes (its `meta.api` is `music.jobs` and `music.ace_step`), and makes new songs from text. It reads `caption`, `lyrics`, `duration` (up to 600 seconds), `bpm`, `keyscale`, `timesignature`, `seed` and `output_format`. It ignores `vocal_language`, `inference_steps`, `guidance_scale` and `rewrite_caption`, and refuses other task types, `track` and uploaded audio (`task_not_supported`). Each ACE Music song keeps its score: the job shows `score_url`, and `GET /v1/music/jobs/{id}/score` returns it in ABC notation. A `task_type` `cover` follows a score, from an earlier job (`source_job`) or one you send (`score`); see [Scores and covers](guides/acemusic.md#covers). A `task_type` `retake` keeps the first `retake_from` seconds of an earlier job's song and writes the rest again; see [Retakes](guides/acemusic.md#retake). A request with no `model` goes to an ACE-Step instance first, so name the ACE Music instance or set when you have both. The ACE-Step routes follow the same rule: `/release_task` reaches ACE Music when its `model` names it, or when there is no ACE-Step instance; covers, retakes and scores need `/v1/music/jobs`.

- **Sound:** JSON with `prompt` and, if you like, `negative_prompt`, `duration` (0.1–30 s, default 3), `takes` (1–8), `seed`, `normalize`, `steps` and `guidance_scale`. `model` is a sound-effect instance or set (`meta.kind` `sound`; `meta.duration`, `meta.sample_rate`, `meta.channels` and `meta.defaults` describe it). Takes run one after another on the loaded model, take *n* with `seed + n`, and each take's WAV can be downloaded as soon as its `status` is `succeeded`. If one take fails, the job fails, but the takes made before it stay. Every take is cut to `duration`. Stable Audio 3 makes noise for lengths that are not whole seconds, so toolchest asks it for the next whole second and cuts the rest off. With `normalize` on (the default) each take is scaled so that it peaks at -1 dBFS, and `peak_db` reports the level. Stable Audio 3's license asks for "Powered by Stability AI" where people make sounds with it (`meta.attribution`). See [Sound effects](guides/generation.md#sound-effects).

Four takes of a sword hit, then the first one:

```bash
curl $BASE/v1/sound/jobs -H "Content-Type: application/json" \
  -d '{"model": "stable-audio-3-small-sfx", "prompt": "Metal sword swing and impact on a wooden shield", "duration": 1.5, "takes": 4}'
# {"id": "9a1d…", "status": "running", "phase": "generating", "queue_position": 0}
curl $BASE/v1/sound/jobs/9a1d…
curl -o sword-0.wav $BASE/v1/sound/jobs/9a1d…/takes/0/audio
```

- **3D model:** a multipart form with the picture as the `image` file, or JSON with `image` as base64 or a data URL. There is no prompt. The picture must be a PNG, JPEG or WebP file of up to 32 MiB, with sides from 64 to 8192 pixels and at most 40 megapixels. `model` is a 3D instance or set (`meta.kind` `3d`). Everything else is optional:

    | Field | Values | Default |
    | --- | --- | --- |
    | `resolution` | 512, 1024, 1536 | 1024, or `meta.max_resolution` when that is lower |
    | `seed` | 0–2147483647 | random, and reported in the job |
    | `faces` | 1,000–500,000, the most triangles the model may have | 150,000 at 512; 300,000 at 1024 and 1536 |
    | `texture_size` | 512, 1024, 2048, 4096 | 1024 at 512; 2048 at 1024 and 1536 |
    | `texture_format` | `png`, `webp` | `png` |
    | `normal_map` | `true`, `false` | `false` |
    | `bg_removal` | `auto` (keeps the transparency of a picture that is already cut out, and otherwise uses the BiRefNet model), `birefnet`, `threshold` (only for a plain white background) | `auto` |
    | `uv` | `xatlas`, `box` (faster, uses the texture less well) | `xatlas` |

    `phase` goes through `preparing`, `structure`, `shape`, `texture` and `finishing`. A finished job gives the model's `triangles`, `vertices` and `size_bytes`, and the file is a GLB. A resolution above the one the instance was measured at is refused (`over_measured_resolution`), and the message says how to allow it. A job that takes more than 2 hours fails. With `webp` textures the file is smaller, but it opens only in programs that know the glTF extension `EXT_texture_webp`. See [3D models](guides/3d-models.md).

Make a game prop with at most 25,000 triangles from a picture:

```bash
curl $BASE/v1/3d/jobs -F image=@goblin.png -F faces=25000 -F seed=42
# {"id": "3f9c…", "status": "running", "phase": "preparing", "queue_position": 0}
curl $BASE/v1/3d/jobs/3f9c…
curl -o goblin.glb $BASE/v1/3d/jobs/3f9c…/model
```

Upscale a clip two times with RelayVSR, keep its sound, and download the result:

```bash
curl $BASE/v1/videos/upscale/jobs -F model=relayvsr-x2 -F video=@clip.webm -F output_format=avi
# {"id": "7c2e…", "status": "queued", "phase": "queued", "queue_position": 0}
curl $BASE/v1/videos/upscale/jobs/7c2e…
curl $BASE/v1/videos/upscale/jobs/7c2e…/video -o clip-2x.avi
```

```bash
curl $BASE/v1/images/jobs -H "Content-Type: application/json" \
  -d '{"model": "ming-image", "prompt": "a red fox", "size": "1024x1024"}'
# {"id": "3f9c…", "status": "queued", "phase": "queued", "queue_position": 2}
curl $BASE/v1/images/jobs/3f9c…
curl -o fox.png $BASE/v1/images/jobs/3f9c…/image/0
curl $BASE/v1/images/jobs -F model=qwen-image-edit-2511 -F prompt="make the fox blue" -F "image[]=@fox.png"
jq -n --rawfile img <(base64 -w0 fox.png) '{model: "real-esrgan-x4plus", image: $img}' |
  curl $BASE/v1/images/upscale -H "Content-Type: application/json" -d @- | jq -r '.images[0].b64_json' | base64 -d > fox-4x.png

curl $BASE/v1/videos/generations -F prompt="the waves start to roll" -F start_image=@photo.png
```

### Rig jobs { #rig-jobs }

A rig job gives a 3D model a skeleton and skin weights, so that it can be animated. It needs a measured [rigging instance](guides/generation.md#rigging). The result is the same model, with its materials and textures.

Make a picture, turn it into a 3D model, and give that model a skeleton:

```bash
curl $BASE/v1/images/generations -H "Content-Type: application/json" \
  -d '{"model": "ming-image", "prompt": "a stone golem, full body, arms away from the body, plain white background", "size": "1024x1024"}' |
  jq -r '.data[0].b64_json' | base64 -d > golem.png
curl $BASE/v1/3d/jobs -F image=@golem.png -F faces=25000
# {"id": "3f9c0a12b4d5e6f7", "status": "running", "phase": "preparing", "queue_position": 0}
curl $BASE/v1/3d/jobs/3f9c0a12b4d5e6f7      # until status is succeeded
curl $BASE/v1/3d/rig/jobs -H "Content-Type: application/json" -d '{"job": "3f9c0a12b4d5e6f7"}'
# {"id": "9a41c0de77b25f08", "status": "running", "phase": "rigging", "queue_position": 0}
curl $BASE/v1/3d/rig/jobs/9a41c0de77b25f08  # until status is succeeded
curl -o golem-rigged.glb $BASE/v1/3d/rig/jobs/9a41c0de77b25f08/model
```

To rig a file of your own, send it in a form: `curl $BASE/v1/3d/rig/jobs -F file=@knight.glb -F seed=42`. An ID in `job` goes into JSON or into a form. Send `file` or `job`, not both.

| Field | Values | Default |
| --- | --- | --- |
| `model` | A rigging instance or set | The instance whose GPU has the fewest jobs. With instances of different sets, `model` is required |
| `file` | A GLB file, up to 256 MiB | – |
| `job` | The ID of a finished 3D job | – |
| `seed` | 0 to 2147483647 | Random, and shown in the job |
| `bone_names` | `mixamo`, `godot`, `none` | `mixamo` |

- **The file** is checked before the job is made, and the message says what to change. It must be a GLB file with triangles, at most 4,194,304 vertices and 8,388,608 triangles. A file that already has a skeleton or an animation is refused, and so is one with Draco or meshopt compression, quantized positions or KTX2 textures.
- **Bone names:** `skeleton` in the finished job is `humanoid` when toolchest found the body parts of a human-like figure. The bones then get the names of Mixamo or of Godot's humanoid profile, so other tools can match them to animations made for those skeletons. The names do not turn the bones: an animation still has to be fitted to the new skeleton (retargeting). With `other`, and with `none`, they are named `bone_0`, `bone_1` and so on. `GET …/model?bone_names=godot` gives the finished file with other names, without a new job.
- **Seeds:** another seed gives another skeleton. When one is not good, try a few. Things that a character holds or wears, such as a sword or a cape, often bend with the body.
- **One file at a time:** reading a large model takes much memory, so toolchest reads one at a time. A request, a download with other bone names, and a job can wait for that for a short time. A rig job gives its GPU back before it adds the skeleton (`phase` `finishing`).
- **Time:** in our tests, a character took 12 to 42 seconds on a Radeon AI PRO R9700, and 6 to 21 seconds on a GeForce RTX 5080. A run that takes more than 10 minutes fails.

### Video jobs at /v1/videos { #upstream-videos }

`POST /v1/videos` is OpenAI's video job route. It works for models of [Radiance instances](guides/radiance.md) and [external endpoints](guides/endpoints.md): toolchest sends the request there and remembers which one holds the job ID it answers with. `GET /v1/videos/{id}`, `GET /v1/videos/{id}/content` and `DELETE /v1/videos/{id}` then go to the same place. Toolchest keeps these IDs in memory, up to 1,000 of them for 24 hours, and forgets them when it restarts; an unknown ID answers `404` (`job_not_found`). A model that belongs to neither answers `404` (`model_not_found`): the generation backends' video jobs are at `/v1/videos/jobs`.

**Transparent backgrounds with Ming-Image**{ #ming-transparent } need both: a prompt that starts with `RGBA, 4-channel, transparent background.`, and a fully transparent start image of the output size at strength 0.9, in an `<sd_cpp_extra_args>` block. With 0.1 (`ming-image`), 84–89% of pixels came back clear; with 0.2 (`ming-image-0.2`), about 94%, with cleaner edges:

```json
{"model": "ming-image", "size": "1024x1024", "response_format": "b64_json",
 "prompt": "<sd_cpp_extra_args>{\"init_image\": \"iVBORw0KGgo…\", \"strength\": 0.9}</sd_cpp_extra_args>RGBA, 4-channel, transparent background. a red fox sticker"}
```

Save the transparent image as a PNG with normal compression, so that it fits in the block. In base64 it then takes about 5,500 characters at 1024x1024 and 22,000 at 2048x2048. With the fastest compression, 1024x1024 already takes 54,000, which is over the limit.

**Length limit of the `<sd_cpp_extra_args>` block**{ #extra-args-limit }: at most 32,768 bytes between the tags. Toolchest refuses an image request, edit or job with a longer block (HTTP 400, `extra_args_too_long`). A block with no closing tag counts to the end of the prompt. The limit protects sd-server: when it is built with an older compiler, such as GCC 13 or 14, a long block overflows its stack, and it crashes for every client of that instance. To work from a photo, send it as the `image[]` file of an edit, on a set with the `edit` capability. Toolchest does not check requests that go straight to a backend's own port.

*Open web UI →* on the Server page opens the own web page of a running stable-diffusion.cpp, acestep.cpp or fork instance (port 8081 and up). Sound-effect, 3D and ACE Music instances have no such link. In a container, toolchest publishes those ports only if you chose that in `setup.sh`.

## Basalt instances API { #basalt-api }

With Basalt turned on in [Settings](guides/settings.md#basalt), you manage its instances under `/api/basalt/instances`. They are the same ones that the Server page shows on its [Basalt](guides/basalt.md) tab. An instance is one Basalt server in its own container. It uses one whole GPU, which must be an NVIDIA Blackwell card, and serves one or more models. The model files are `.basalt` packs in the folder `basalt/` of the models folder; [`/api/basalt/models`](#basalt-models-api) downloads and deletes them.

```bash
curl http://localhost:3000/api/basalt/instances -H 'Content-Type: application/json' -d '{
  "id": "main", "gpu": 0, "idle_stop_min": 30,
  "models": [{"name": "qwen4", "file": "Qwen4-35B-A3B-NVFP4.basalt",
              "max_context": 131072, "kv": "int8", "vision": "dynamic"}]}'

curl -X POST http://localhost:3000/api/basalt/instances/main/start
```

After that, `qwen4` works as a `model` in `/v1/chat/completions`, `/v1/completions`, `/v1/responses` and `/v1/messages`, and `/v1/models` lists it.

| Request | What it does |
| --- | --- |
| `GET /api/basalt/instances` | Lists the instances with their `status`. A failed one also has `last_log`, the end of its log. |
| `POST /api/basalt/instances` | Adds an instance. |
| `PUT /api/basalt/instances/{id}` | Replaces an instance's settings. Another `id` in the body renames it. |
| `DELETE /api/basalt/instances/{id}` | Deletes a stopped instance and its folder. The model files stay. |
| `POST /api/basalt/instances/{id}/start` | Starts the instance. `stop` and `restart` work the same way. |
| `POST /api/basalt/instances/{id}/lock` | Keeps the instance running, and its GPU reserved while it is stopped. `unlock` ends that. |
| `POST /api/basalt/instances/{id}/update` | Moves the instance to the newest published version of toolchest's Basalt image. `409` when it has that already, or uses another image; `502` when the list of versions cannot be read. |
| `POST /api/basalt/instances/{id}/rollback` | Goes back to the image before the last change, `prev_image`. A second one goes forward again. `409` when there is none. |
| `POST /api/basalt/instances/{id}/load?model=qwen4` | Loads one model of a running instance now, before the first request for it. |
| `GET /api/basalt/instances/{id}/logs` | The instance's log as server-sent events. |

An instance has these fields. Only `id`, `gpu` and `models` are needed.

| Field | Meaning |
| --- | --- |
| `id` | The instance's name. |
| `gpu` | The number of its GPU. |
| `image` | The container image. Left out, a new instance gets the one this version of toolchest was made for, and an edit keeps the old one. |
| `port` | On a host install only: the port on 127.0.0.1. Left out, toolchest takes a free one of the generation port range. |
| `api_key` | The key toolchest uses with the server. Left out, a new instance gets a random one and an edit keeps the old one. No answer contains it. |
| `idle_stop_min` | Stops the instance after this many minutes without a request. The next request starts it again. 0 or left out: never. |
| `auto_start` | Starts the instance with toolchest. |
| `models[].name`, `models[].file` | The name for requests, and the pack's path inside the `basalt/` folder. |
| `models[].max_context`, `models[].kv`, `models[].vision` | The context in tokens, the format of the KV cache, and where the vision part runs. Left out, Basalt decides. |
| `models[].extra_json`, `extra_json` | More Basalt settings as JSON text, for one model or for the whole instance (with the sections `server` and `engine`). |

A save first pulls the image when it is not there, which can take minutes. `update` and `rollback` are saves too, and answer in the same way. Then Basalt checks the settings, and a setting it refuses gives HTTP `400` with its own words and changes nothing. A running instance starts again when the change needs it, and `message` says so. That check does not find every mistake: a wrong `kv`, for example, shows only when the model loads.

A start answers `202` and goes on in the background: read `status.state` until it is `running`. It answers `409` when something else holds the GPU, and says what. Models of llama-server that are loaded there but idle do not count, since the start unloads them. A running instance loads each model at the first request for it, and that request waits for the load.

### Basalt models { #basalt-models-api }

These requests download the [model files](guides/basalt.md#files) and delete them. While Basalt is off they answer HTTP `409`.

```bash
curl http://localhost:3000/api/basalt/models/download -H 'Content-Type: application/json' \
  -d '{"repo": "jesdga/Qwen4-35B-A3B-Basalt", "file": "Qwen4-35B-A3B-NVFP4.basalt"}'
```

| Request | What it does |
| --- | --- |
| `GET /api/basalt/models` | Lists the packs in the folder `basalt/`: `path` (what `models[].file` of an instance takes), `repo`, `size_bytes`, `used_by` (the instances) and `state`. |
| `GET /api/basalt/models/search?q=qwen4&sort=downloads` | Searches Hugging Face for repos tagged `basalt` that have packs. `sort` is `downloads`, `likes` or `lastModified`. |
| `GET /api/basalt/models/repo?repo=Owner/name` | Lists the packs of a repo, with their size and their `state` on this machine. |
| `POST /api/basalt/models/download` | Starts the download of a pack, or goes on with one that stopped. The body has `repo` and `file`. Answers `507` when the disk does not have enough free space. |
| `GET /api/basalt/models/status?repo=…&file=…` | The `state` and `percent` of a pack. |
| `DELETE /api/basalt/models?path=…` | Deletes the files of a pack and stops its download. Answers `409` while an instance uses the pack. |

`state` is `missing`, `downloading`, `unfinished` (a part is on the disk, and nothing downloads the rest), `failed` (with an `error`) or `done`. A pack in [several files](guides/basalt.md#parts) has the name of its first file, and every request covers all its files.

## Strata instances API { #strata-api }

With Strata turned on in [Settings](guides/settings.md#strata), you manage its instances under `/api/strata/instances`. They are the same ones that the Server page shows on its [Strata](guides/strata.md) tab. An instance is one Strata server in its own container, without internet access. It has one model on one whole GPU, or on several, and loads the model when it starts.

```bash
curl http://localhost:3000/api/strata/library

curl http://localhost:3000/api/strata/instances -H 'Content-Type: application/json' -d '{
  "id": "main", "gpus": [0], "idle_stop_min": 30,
  "model": {"name": "qwen4", "context": 65536,
            "files": [{"path": "unsloth--Qwen4-35B-A3B-GGUF/Qwen4-35B-A3B-UD-Q4_K_XL-00001-of-00002.gguf"}]}}'

curl -X POST http://localhost:3000/api/strata/instances/main/start
```

After that, `qwen4` works as a `model` in `/v1/chat/completions`, `/v1/completions`, `/v1/responses` and `/v1/messages`, and `/v1/models` lists it.

| Request | What it does |
| --- | --- |
| `GET /api/strata/library` | Lists the models on the disk that Strata knows (`builds`), and the files it cannot use, each with the `reason` (`unknown`). |
| `POST /api/strata/library/scan` | Looks at the files again and answers with the new list. Toolchest also does this by itself when it starts and when a download ends. `409` when no Strata image is on the machine yet: `POST /api/strata/image` gets it, and so does the first save of an instance. |
| `GET /api/strata/image` | Says which image is `installed`, and while none is, which `image` toolchest would get for this machine's GPU and how large that download is (`download_bytes`, left out when the registry does not say). `pulling`, `line` and `error` tell how a pull goes. `old` has the `images` that no instance needs, and their `size_bytes`. |
| `POST /api/strata/image` | Gets that image, and answers `202` at once. Read `GET /api/strata/image` until `pulling` is `false`. Then toolchest looks at the model files by itself. |
| `DELETE /api/strata/image/old` | Removes the images that no instance needs: all of Strata's published images on this machine except the `image` and the `prev_image` of each instance. Answers with the `images` it removed and their `size_bytes`. Images can share parts, so this can free less. `409` while an instance is being saved; `502` when the engine refuses one, for example because a container of yours uses it. |
| `GET /api/strata/instances` | Lists the instances with their `status`. A failed one also has `last_log`, the end of its log. |
| `POST /api/strata/instances` | Adds an instance. |
| `PUT /api/strata/instances/{id}` | Replaces an instance's settings. Another `id` in the body renames it. |
| `DELETE /api/strata/instances/{id}` | Deletes a stopped instance, and its prepared files when no other instance uses them. `freed_bytes` in the answer is what that freed. The model files stay. |
| `POST /api/strata/instances/{id}/start` | Starts the instance. `stop` and `restart` work the same way. |
| `POST /api/strata/instances/{id}/lock` | Keeps the instance running, and its GPU reserved while it is stopped. `unlock` ends that. |
| `POST /api/strata/instances/{id}/update` | Moves the instance to the newest published version of Strata. `409` when it has that already, or uses another image; `502` when the list of versions cannot be read. |
| `POST /api/strata/instances/{id}/tested` | Moves the instance to the version of Strata that this version of toolchest was tested with. `409` when it has that already, or uses another image. |
| `POST /api/strata/instances/{id}/rollback` | Goes back to the image before the last change, `prev_image`. A second one goes forward again. `409` when there is none. |
| `GET /api/strata/instances/{id}/logs` | The instance's log as server-sent events. |

An instance has these fields. Only `id`, `gpus`, `model.name` and `model.files` are needed.

| Field | Meaning |
| --- | --- |
| `id` | The instance's name. |
| `gpus` | A list with the numbers of its GPUs, up to 8 of one kind. With more than one, the last one is the [Main card](guides/strata.md#several-gpus). A model that Strata cannot split gives `400` at the end of the save. |
| `image` | The container image. Left out, a new instance gets the one this version of toolchest was made for, in the build for its GPU, and an edit keeps the old one. |
| `port` | On a host install with Podman only: the port on 127.0.0.1. Left out, toolchest takes a free one of the generation port range. With Docker the instance has none. |
| `api_key` | The key toolchest uses with the server. Left out, a new instance gets a random one and an edit keeps the old one. No answer contains it. |
| `idle_stop_min` | Stops the instance after this many minutes without a request. The next request starts it again. 0 or left out: never. |
| `auto_start` | Starts the instance with toolchest. |
| `model.name` | The name for requests. |
| `model.files[].path` | The model's files, inside the models folder and with the model itself first. Toolchest adds the other parts of a split GGUF. An image file (`mmproj`) or a file with a draft model goes in the list too. |
| `model.family`, `model.build` | Strata's names for the model, as the library lists them. Needed only when several models share the files. |
| `model.context` | The context in tokens. Left out, Strata decides. |
| `model.parallel` | How many requests the model answers at once, 1 to 16. Each has the whole context. With several GPUs, it must be 1. |
| `model.vision` | Where the model reads images: `gpu`, `cpu` or `no`. Left out, it is `gpu` when the files include an image file. |
| `model.kv` | The format of the KV cache, such as `int8`. Left out, Strata decides. |
| `model.no_draft` | `true` turns the draft model off. |
| `setup_args` | More options for Strata's setup, as one line, such as `--vram-reserve-mib 1024`. |
| `env` | More environment variables for the server, as a list of `STRATA_NAME=value`. |

A save does more than store the settings. It pulls the image when it is not there, lets Strata look at the files, and then lets it prepare the model, which writes files next to your models that can take several GB. That can last minutes the first time. Later instances of the same model use the same prepared files. A model that Strata cannot start, a missing file or an option it does not know gives HTTP `400` with Strata's own words and changes nothing; so does a disk that would have less than 5 GB left. When the draft model is wanted and Strata found none for the file, the save works and `message` says so. A running instance goes on until the end of the save and then starts again when the change needs it, and `message` says so. A change of the name for requests, `auto_start` or `idle_stop_min` is stored at once. An instance takes one save at a time: a second one gets `409`.

A start answers `202` and goes on in the background: read `status.state` until it is `running`. It answers `409` when something else holds one of its GPUs, and says what. Models of llama-server that are loaded there but idle do not count, since the start unloads them. Large models take a while to load, so a request that wakes an instance waits up to 5 minutes. After that it gets `503` with a `Retry-After` header, and the model goes on loading.

On a host install, a save and a start answer `409` with rootless Docker, and a start does with Docker Desktop: toolchest cannot reach [the containers](guides/strata.md#host-install) there.

### Strata models { #strata-models-api }

These requests download the [files for Strata](guides/strata.md#files) and delete them. While Strata is off they answer HTTP `409`.

```bash
curl http://localhost:3000/api/strata/models/download -H 'Content-Type: application/json' \
  -d '{"build": "qwen4-35b-a3b-ud-iq4_xs"}'
```

| Request | What it does |
| --- | --- |
| `GET /api/strata/models/catalog` | Lists the [tested builds](guides/strata.md#tested), the best first: `build` (its ID), `title`, `vram_gb` (the GPU it is for), `context`, `total_bytes`, `state`, and `size_bytes`, which is what this machine does not have yet. `best` marks the first one for the largest GPU here. |
| `GET /api/strata/models/search?q=qwen4&sort=downloads` | Searches Hugging Face for repos tagged `strata`. `sort` is `downloads`, `likes` or `lastModified`. A full `Owner/name` in `q` gives that repo in any case. |
| `GET /api/strata/models/repo?repo=Owner/name` | Lists the models of a repo, with what Strata says of them [before a download](guides/strata.md#community). For each one: `files`, which is what `download` takes, `size_bytes`, `state`, `known` (the build, or `null`), `missing` (other files that Strata needs) and `companions`. `checked` is `false` when Strata was not asked, and `note` says why. |
| `POST /api/strata/models/download` | Starts a download, or goes on with one that stopped. The body has either `build`, or `repo` and `files` for files of a Hugging Face repo. Files that are on the machine are left out. Answers `507` when the disk does not have enough free space. |
| `GET /api/strata/models/status?build=…` | The `state` and `percent` of a download. For single files, use `repo=…&file=…`, with `file` once for each. |
| `GET /api/strata/models/find?repo=…&sha256=…` | Looks in a repo for the file with this checksum, such as one that the library lists as `missing`. Answers like `status`, with the `files` for a download, or `404`. |
| `GET /api/strata/models` | Lists what is on the disk. `files` has the downloads: `path`, `repo`, `files`, `size_bytes`, `used_by` (the instances) and `state`. `prepared` has the folders that Strata made: `name`, `size_bytes` and `used_by`. |
| `DELETE /api/strata/models?path=…` | Deletes a download, with the `path` from the list, and stops it. Answers `409` while an instance uses it. |
| `DELETE /api/strata/models/prepared?name=…` | Deletes a prepared folder. Answers `409` while an instance uses it. |

`state` is `missing`, `downloading`, `unfinished` (a part is on the disk, and nothing downloads the rest), `failed` (with an `error`) or `done`. A split GGUF has the name of its first file, and every request covers all its parts.

## Radiance Converter API { #radiance-convert-api }

When Radiance is turned on in Settings, the model converter exposes its management routes under `/api/radiance/convert/*`: image probing (`/probe`), pre-download TP/VRAM fit planning (`/inspect`), conversion job lifecycle (`/jobs`, `/jobs/{id}/logs`, `/resume`, `/cancel`, `/restore-gpus`), reusable Hessian calibrations and JSONL corpora (`/calibrations`, `/corpora`), on-demand LLM assistant endpoints (`/assistant/*`), and Hugging Face LFS publishing (`/publish/whoami`, `/jobs/{id}/readme`, `/jobs/{id}/publish`).

Assistant routes return HTTP `202` (`{"status": "restoring", "instance": "…"}`) when the selected Radiance model is still warming back up after a GPU swap; poll `GET /api/radiance/convert/assistant/readiness?model=<ref>` until `status` is `ready`. Job creation returns `409` if a locked Radiance instance holds a selected GPU. Without the confirmation to pause a running instance, the job is created, but it fails when its GPU stage starts. `/inspect` reports whether the disk has enough room. See the full endpoint table in [Radiance Model Converter](guides/radiance-convert.md#api).
