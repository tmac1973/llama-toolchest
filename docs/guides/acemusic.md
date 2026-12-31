# ACE Music

[ACE Music](https://acemusic.ai) v1 Flash is a music model that llama-toolchest runs next to [ACE-Step](generation.md). It makes songs from a caption and lyrics, in 48 kHz stereo, with vocals in many languages. You send it songs through the same `/v1/music/jobs` API as ACE-Step, and it shares the GPU with your other models in the same way: it has a VRAM reservation, waits its turn in the GPU's job queue, and steps aside when another model needs the room.

Unlike ACE-Step, it is not an acestep.cpp model. It is its own service (a Rust server driving vLLM and PyTorch), and toolchest runs it from a container image instead of building it. That is why it needs an AMD or NVIDIA GPU and a container engine.

## ACE Music or ACE-Step? { #compare }

We gave both models the same prompts. ACE Music had clearly better sound: cleaner vocals and a more finished mix. ACE-Step wrote the more inventive instrumental parts, and it can do things ACE Music cannot do here yet: repaints, single stems, and covers and other work on a song you upload.

| | ACE Music v1 Flash | ACE-Step 1.5 |
| --- | --- | --- |
| Runs as | A container (`ghcr.io/tmac1973/acemusic-rocm` or `acemusic-cuda`) | `ace-server`, built on the Builds page |
| GPUs | AMD (ROCm) and NVIDIA (CUDA) | NVIDIA, AMD, Vulkan, Apple |
| Tasks | New songs from text, [covers](#covers) from a score, [retakes](#retake) | New songs, cover, repaint, lego, extract, complete |
| Reservation | 11 GiB | 7.5–8 GiB |
| Starting a stopped instance | 65–90 s | A few seconds |
| A 3-minute song | 80–86 s (R9700), about 100 s (RX 9070 XT) | 64 s (RTX A4000, XL base) |
| Longest song | 10 minutes (301 s to make on the R9700) | 10 minutes |

You can keep both. A request with no `model` goes to ACE-Step first, so name the ACE Music instance when you want it (see [Make songs](#songs)).

## What you need { #requirements }

- **An AMD GPU with ROCm, or an NVIDIA GPU**, with at least 16 GiB of VRAM. Toolchest picks the image that fits the machine: `acemusic-rocm` for AMD, `acemusic-cuda` for NVIDIA. An NVIDIA GPU also needs driver 580 or later and the NVIDIA Container Toolkit; see [NVIDIA GPUs](#nvidia). ACE Music does not run on macOS.
- **A container engine**, Docker or Podman, that toolchest can reach. It is the same access [Radiance](radiance.md#engine-access) uses: on a container install, answer yes when `setup.sh` asks to let llama-toolchest start containers (or pass `--radiance-socket`). An NVIDIA machine gets this question too. On a host install, toolchest finds Podman's user socket or Docker's socket on its own.
- **Generation backends** turned on in Settings (`/settings`).
- **About 27 GB of disk**: 10.6 GB for the model set and 16 GB for the image (about 10 GB for the CUDA image).

## Set it up { #setup }

1. On Download Models (`/models/browse#generation`), on the *Model sets* tab, download **ACE Music v1 Flash**. It takes the `lm/`, `dit/` and `decoder/` folders and `config.json` from the Hugging Face repo `ACE-Music/ACE-Music-V1-Flash`, at the revision the image was tested with.
2. On Models (`/models`), on the *Generation* tab, press *New instance*. There is no build to choose: the form shows the image the instance runs. Pick a GPU.
3. On Server (`/server`), on the *Generation* tab, press *Start*. The first start downloads the image, so it takes a few minutes (see [Starting and stopping](#lifecycle)).
4. If you like, press *Measure* to check the reservation on your card (see [GPU memory](#vram)). A new instance already has an 11 GiB reservation, so it can take songs without this step.

The set cannot be copied as a custom set, because the image only knows this one model.

## Starting and stopping { #lifecycle }

The first start pulls the image (about 5.4 GB to download). The instance's log shows the download. Then the service loads its models and makes a short warm-up song, and the instance shows *running* only after that song is done. On the first start the GPU kernels are also compiled, which adds a few minutes. On asmodean's R9700 the pull took 90 s and the first warm-up about 3.5 minutes.

After that, a start takes 65 to 90 seconds. A stopped instance starts on its own when a song request arrives, so the first song after a stop waits that long.

| | RX 9070 XT (16 GiB) | Radeon AI PRO R9700 (32 GiB) |
| --- | --- | --- |
| Image pull | – | 90 s |
| First start, after the pull | – | about 3.5 min |
| Start | 65 s | 89 s |
| Stop | 6 s | 9 s |

Stopping the instance removes its container and frees all of its VRAM. The container also stops when toolchest stops, and toolchest removes any ACE Music container it finds when it starts, for example one left after a crash. The containers are named `llama-toolchest-acemusic-<instance>`.

The service keeps its compiled kernels in `gen-instances/<instance>/acemusic` in the data folder, so later starts are faster. Toolchest deletes this folder with the instance.

## NVIDIA GPUs { #nvidia }

On a machine with NVIDIA GPUs, the instance runs `ghcr.io/tmac1973/acemusic-cuda`, the same service release built with the CUDA builds of PyTorch and vLLM. It needs two things on the host that runs the container engine:

- **NVIDIA driver 580 or later.** The image uses CUDA 13. With an older driver, such as Debian 13's 550, the service starts, but its language model fails with "The NVIDIA driver on your system is too old", so the warm-up song fails and the instance stops with an error.
- **The NVIDIA Container Toolkit, with its CDI file.** Toolchest gives the container only the instance's GPU, by its CDI name (`nvidia.com/gpu=<n>`, the number `nvidia-smi` shows). The engine looks that name up in the toolkit's CDI file. Recent toolkit packages write the file at every boot (`/var/run/cdi/nvidia.yaml`); with an older one, write it yourself:

    ```sh
    sudo nvidia-ctk cdi generate --output=/etc/cdi/nvidia.yaml
    nvidia-ctk cdi list    # shows nvidia.com/gpu=0, nvidia.com/gpu=1, ...
    ```

  Docker reads CDI files from version 25 on, and a toolchest that itself runs in a Docker container needs version 26. Podman takes a GPU by its CDI name from toolchest from version 5.4 on, so on Ubuntu 24.04, which has Podman 4.9, use Docker. With an older engine the instance does not start, and the message says why. After a driver update, check that the file names the new driver's libraries (`grep libcuda.so /var/run/cdi/nvidia.yaml`); the boot-time refresh does that for you.

Everything else works as on AMD: Measure, the reservation, taking turns, long songs, covers and retakes. On an RTX A4000 (16 GiB) the first start took 190 s after the image pull, the service held 5.8 GiB when idle, and a 30-second song took 26 s with a peak of 8.3 GiB. Docker with NVIDIA has been tested; Podman with NVIDIA has not.

## Where it runs { #placement }

- **Host install:** the container publishes its port on `127.0.0.1` only, at the instance's port. Nothing outside the machine can reach the service directly.
- **Container install:** the ACE Music container joins the network that Radiance containers use, and the toolchest container reaches it by its container name. It publishes no port on the host.

In both cases the model set is mounted read-only, and the service sees only one GPU, the instance's.

## Make songs { #songs }

Send a job to `/v1/music/jobs`, with the instance or the set as `model`:

```bash
curl $BASE/v1/music/jobs -H "Authorization: Bearer $KEY" -H "Content-Type: application/json" -d '{
  "model": "acemusic-v1-flash",
  "caption": "Indie rock ballad, warm female vocal, electric guitar, slow build",
  "lyrics": "[Verse]\nCity lights are fading into grey\n[Chorus]\nHold on, hold on",
  "duration": 180,
  "output_format": "wav"
}'
# {"id": "e66f…", "status": "running", "phase": "starting", "queue_position": 0}
```

Then `GET /v1/music/jobs/{id}` until `status` is `succeeded`, and download the song from `/v1/music/jobs/{id}/audio`. The [API page](../api.md#generation-api) describes jobs, cancelling and the result.

What ACE Music reads from the request:

| Field | Notes |
| --- | --- |
| `caption` | Required: the style, instruments, mood and voice. |
| `lyrics` | With section tags such as `[Verse]` and `[Chorus]`. Leave it out for an instrumental. |
| `duration` | Seconds, up to 600; more is refused. Without it the model picks a length. See [Long songs](#long-songs). |
| `bpm`, `keyscale` | Replace the tempo and key the model would choose. |
| `timesignature` | Beats per bar: `4`, or `4/4`, which ACE Music reads as 4. |
| `seed` | Random when left out. The result gives the seed that was used. |
| `output_format` | `mp3` (the default, 320 kbps) or `wav` (24-bit). |
| `task_type` | `text2music` (the default), `cover` (see [Scores and covers](#covers)) or `retake` (see [Retakes](#retake)). |
| `source_job`, `score` | For a cover: the song or the score to follow. For a retake: the song to start from (`source_job` only). |
| `retake_from` | For a retake: how many seconds of the source to keep. |

ACE Music finds the vocal language itself and uses its own tested sampling settings, so it ignores `vocal_language`, `inference_steps`, `guidance_scale` and `rewrite_caption`. It refuses the other `task_type` values, `track`, and uploaded audio with `task_not_supported`: use ACE-Step for those.

**Which instance gets a request.** A request with no `model` goes to ACE-Step, or to ACE Music when there is no ACE-Step instance. A [retake](#retake) with no `model` goes to the instance that made the source song. Otherwise, name the instance or the set. `GET /v1/models?kind=music` lists both: an ACE Music instance has `meta.api` `["music.jobs", "music.ace_step"]` and `meta.tasks` `["text2music", "cover", "retake"]`.

**Telling the two apart.** Every music instance in `/v1/models` says what it takes, so a client with a list of music models can send each request to the first one that can do it:

| Field | ACE Music | ACE-Step | Meaning |
|---|---|---|---|
| `meta.uploads` | `false` | `true` | Takes an uploaded song, as `audio` (the source of a cover, repaint, lego, extract or complete) or `ref_audio` (a style reference). |
| `meta.score` | `true` | `false` | A `cover` takes an ABC `score`, and each job keeps one at `/v1/music/jobs/{id}/score`. |
| `meta.max_duration` | `600` | `600` | The longest song, in seconds. A longer `duration` is refused. Toolchest knows of no shortest song for either model, so there is no `min_duration`. |
| `meta.max_request_bytes` | `64000` | (none) | The largest body the ACE Music service reads. The caption, lyrics and score together must fit. |

Toolchest versions before these fields came in leave them out, so treat a missing field as "unknown", not as "no".

### ACE-Step-compatible routes { #acestep-routes }

Tools written for the official ACE-Step server can use ACE Music through the same routes as ACE-Step: `/release_task` to start a song, `/query_result` to check it, and `/v1/audio` to download it. Set `model` in `/release_task` to the ACE Music instance or set. Such tools send their own model names, such as `acestep-v15-turbo`, which match nothing here. Toolchest then picks the only ACE-Step instance, and ACE Music only when there is no ACE-Step instance.

ACE Music reads `prompt` (or `caption`), `lyrics`, `audio_duration`, `bpm`, `key_scale`, `time_signature`, `seed` and `audio_format` (`flac` gives WAV, as with ACE-Step). It ignores `thinking`, `vocal_language`, `inference_steps` and `guidance_scale`, and refuses uploaded audio and other task types, as on `/v1/music/jobs`. In `/query_result`, `lm_model` and `dit_model` both give the set's name. Covers, retakes and scores have no place in the official API, so they need `/v1/music/jobs`.

**The result.** While the job runs, `phase` goes from `composing` (the model plans the song) to `synthesizing` (it makes the audio) to `saving`. The finished job's `result` has the tempo, key, time signature, seed and real length that the model chose. Its `caption` is the model's own description of the song, which can be long and differ from yours.

**Cancelling** a running job stops the song on the service, and the next job in the GPU's queue starts at once.

**The service's library.** The service keeps its own copy of every song it makes, in the instance's folder. Toolchest leaves a finished song there as long as its job exists, so that it can be retaken: 24 hours, or until you delete the job. Then toolchest deletes it from the library too. If the instance is stopped at that time, the song is deleted before the instance's next job. Failed and cancelled songs are deleted at once.

The service keeps each song as raw audio, which is what a retake starts from, so a kept song takes about 0.8 MB per second of music: about 140 MB for a 3-minute song and 470 MB for a 10-minute song. A busy day can add several GB to the instance's folder. To free the space sooner, delete the jobs you no longer need (`DELETE /v1/music/jobs/{id}`).

### Long songs { #long-songs }

ACE Music makes songs of up to 10 minutes. The service can work in two ways, and toolchest picks one by the song's length:

- **Up to 3 minutes (180 s):** batch mode. The language model writes the whole song first, then the DiT and the decoder turn all of it into audio in one step. This is the fastest way: a 3-minute song took 80 s on the R9700.
- **Longer, or with no `duration`:** streaming mode. The DiT and the decoder work in windows of about 30 s while the language model writes, and the service slows the language model down to keep pace. A 10-minute song took 301 s; a 3-minute song would take 111 s this way.

The one-step audio pass of batch mode needs more memory the longer the song is, and under the 4 GiB cap for the audio models it runs out a little after 3 minutes. Streaming mode stays under the cap at any length. You do not choose the mode; the result is the same kind of file either way.

`duration` is a target, not a promise. The model writes a score for the song first and ends the music where the score ends, and now and then it writes a short one: in one test a 240-second request gave a 29-second song, and the same request with another seed gave 240 s. The job result has both lengths, `planned_duration` (what was asked) and `duration` (what came out), so a client can see this and try again with another seed.

### Scores and covers { #covers }

ACE Music writes a score for every song before it makes the audio: the melody, the chords, the tempo, the key and the metre, in [ABC notation](https://abcnotation.com). Toolchest keeps that score with the song. When a job has one, it shows `score_url`, and `GET /v1/music/jobs/{id}/score` returns the score as text. ACE-Step songs have no score, and that route answers 404 `no_score` for them.

A **cover** is a new song that follows a score: it keeps the tune and the chords, and the caption decides everything else, such as the style, the instruments and the voice. Send `task_type` `cover` with one of these:

- `source_job`: the ID of an earlier ACE Music job that succeeded. The cover follows its score. If you leave out `duration` and `lyrics`, the cover takes them from that job, so it is as long as the original and sings the same words. Send other lyrics to change the words.
- `score`: an ABC score of your own, for example one you downloaded from a job and then edited. Send `duration` and `lyrics` with it, as for a new song.

```bash
curl $BASE/v1/music/jobs -H "Authorization: Bearer $KEY" -H "Content-Type: application/json" -d '{
  "model": "acemusic-v1-flash",
  "task_type": "cover",
  "source_job": "e66f…",
  "caption": "Smoky jazz trio, brushed drums, upright bass, gentle male vocal"
}'
```

In a test, a cover of a 40-second song took 17 s on the R9700.

The score, the lyrics and the caption together must fit in 64,000 bytes, the most the service reads in one request. A score of a 10-minute song is well below that.

ACE Music can also make a cover of a song it did not make. For that it first needs SheetSage2 to write the song's score. SheetSage2 is a separate download that the image does not include: it is gated on Hugging Face, its weights are for non-commercial use only, and it needs about 6 GB more GPU memory. So toolchest does not take uploaded audio for ACE Music covers. An ACE-Step cover takes an uploaded song.

### Retakes { #retake }

A **retake** keeps the start of an earlier song and writes the rest again: the first verse stays as it is, and the music after it changes. Send `task_type` `retake` with:

- `source_job`: the ID of an earlier ACE Music job that succeeded and still exists.
- `retake_from`: how many seconds of it to keep. It must be more than 0 and less than the song's length.
- `seed`, if you like. Without it toolchest picks a random one, so each retake is different.

```bash
curl $BASE/v1/music/jobs -H "Authorization: Bearer $KEY" -H "Content-Type: application/json" -d '{
  "task_type": "retake",
  "source_job": "e66f…",
  "retake_from": 30
}'
```

A retake keeps the source's caption, lyrics, length, tempo and key, so it refuses `caption`, `lyrics`, `duration`, `bpm`, `keyscale`, `timesignature` and `score`. It runs on the instance that made the source, because the source is in that instance's library; you can leave out `model`. The service cuts at a whole music token, every 80 ms, so the real cut can be up to 0.08 s earlier than you asked; the result's `retake_from` gives it. A retake is also a song with a score, so you can retake a retake, or make a cover of it.

In a test on the R9700, a retake of a 60-second song that kept 30 s took 18 s, and its first 30 s matched the source. A retake that has to start the instance first takes as long as the start.

If the source song is no longer in the library (for example, the instance was deleted and added again), the job fails and says so. Make the song again.

## GPU memory { #vram }

The service holds its memory from the start, not only while it makes a song:

- The language model (vLLM) takes a fixed 5 GiB, plus a 512 MiB cache, whatever the card's size.
- The DiT and the audio decoder are capped at 4 GiB.

The service uses about 6.5 GiB when idle. While it makes a song, the audio models grow toward their cap, and the longer the song, the closer they get: on the R9700 Measure read a peak of 8.9 GiB with a 30-second song and 9.8 GiB with a 3-minute song. A 10-minute song in streaming mode stayed below that. A new instance starts with an 11 GiB reservation: the 3-minute peak plus 10%, rounded up to 512 MiB.

Toolchest cannot read a container's own VRAM use. So while an ACE Music instance runs, its reservation stands for its use, and **Measure** reads the use of the whole GPU instead. Stop other programs on the card before you measure. Measure makes a 3-minute instrumental in batch mode, which takes the audio models to their cap (about 3.5 minutes with the start), and replaces the reservation each time, because the memory comes from the launch settings above and not from the song.

!!! note "Instances from the first ACE Music release"
    Instances made before this was fixed start with 10 GiB, and Measure then used a 30-second song, which gave 10 GiB too. That is too little for songs of 3 minutes and more. Press *Measure* again, or set 11 GiB by hand.

**Taking turns.** With [take turns](../gpu/taking-turns.md#take-turns) on, an image or video job that needs the room stops the ACE Music instance, and the next song starts it again (about 90 s on the R9700). To keep it running, lock it on the Server page, if the card has room for both.

| Card | Idle | Peak, 30 s song | Peak, 3-minute song | Reservation | 30 s song | 3-minute song | 10-minute song |
| --- | --- | --- | --- | --- | --- | --- | --- |
| RX 9070 XT, 16 GiB | 6.6 GiB | 9,151 MiB | 9,898 MiB | 11 GiB | – | 100–103 s | 431 s, start of the instance included |
| Radeon AI PRO R9700, 32 GiB | 6.5 GiB | 9,158 MiB | 10,044 MiB | 11 GiB | 46 s | 80–87 s | 301 s; 494 s with the start of the instance |

## License and the ACE Music credit { #license }

The ACE Music code is Apache-2.0. The weights use the [ACE Music v1 Flash Community License](https://huggingface.co/ACE-Music/ACE-Music-V1-Flash/blob/main/LICENSE), which you accept when you download the set. Two of its terms matter when you run it:

- **The credit.** Anything that offers the model to other people must show "ACE Music", linked to [acemusic.ai](https://acemusic.ai), where they make or play music, and in its help and documentation if it has no screen of its own. Toolchest shows the link in the catalog, next to the set on the Models page, on the Help page and here. `/v1/models` gives it as `meta.attribution` (`text` and `url`) for an ACE Music instance, so an app that plays the songs can show it too.

!!! warning "Offering music generation to other people (section 4.3)"
    Offering the model to others as a service whose main purpose is making music, such as a music API or a music website, needs a separate written license from TimeDomain, however much or little it earns. Using it yourself is fine. If you share your toolchest's music API with people outside your own use, read section 4.3 of the license first.

## Not supported yet { #not-yet }

- **Apple GPUs.** The service runs on MLX there, outside a container.
- **NVIDIA cards under 16 GiB.** The set downloads only the full-size language model; the service's smaller INT8 and INT4 versions are not offered.
- **Covers of uploaded songs** (see [Scores and covers](#covers)).
- **Docker with AMD and Podman with NVIDIA** have not been tested yet. Podman (rootless) with AMD has, on a host install and a container install, and so has Docker with NVIDIA on a container install.

## Troubleshooting { #troubleshooting }

**"ACE Music instances run in a container, and no container engine answered."** Toolchest found no engine socket. On a host install, start Podman's socket (`systemctl --user enable --now podman.socket`) or Docker. On a container install, run `setup.sh` again and allow llama-toolchest to start containers.

**"Not enough VRAM on GPU …".** The 11 GiB reservation does not fit next to what else is on the card. Free the card, turn on taking turns, or move the instance to another GPU. The desktop counts too, on a card that drives a screen.

**The instance stays *starting* for a long time.** The first start downloads the image and compiles the GPU kernels, which can take several minutes; the log shows what it is doing. Toolchest gives up after 10 minutes of starting, or at once when the service reports that its models failed to load. The end of the instance's log says why.

**"Docker has CDI devices turned off."** Docker before 28.3 needs a setting before a container can get a GPU by its CDI name. Run `./setup.sh install` again, which turns it on, or [do it yourself](../getting-started.md#docker-nvidia). Then start the instance again.

**"…CDI devices…" when the instance starts on NVIDIA.** The engine could not find the GPU's CDI name. Install the NVIDIA Container Toolkit and write its CDI file (`sudo nvidia-ctk cdi generate --output=/etc/cdi/nvidia.yaml`), then start the instance again. See [NVIDIA GPUs](#nvidia).

**"The NVIDIA driver on your system is too old" in the instance's log.** The CUDA image needs driver 580 or later. Update the driver on the host and restart it.

**A container is left after a crash.** Toolchest removes it when it starts. To remove it by hand: `podman rm -f llama-toolchest-acemusic-<instance>` (or `docker rm -f`).
