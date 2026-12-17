# ACE Music

[ACE Music](https://acemusic.ai) v1 Flash is a music model that llama-toolchest runs next to [ACE-Step](generation.md). It makes songs from a caption and lyrics, in 48 kHz stereo, with vocals in many languages. You send it songs through the same `/v1/music/jobs` API as ACE-Step, and it shares the GPU with your other models in the same way: it has a VRAM reservation, waits its turn in the GPU's job queue, and steps aside when another model needs the room.

Unlike ACE-Step, it is not an acestep.cpp model. It is its own service (a Rust server driving vLLM and PyTorch), and toolchest runs it from a container image instead of building it. That is why it needs an AMD GPU and a container engine.

## ACE Music or ACE-Step? { #compare }

We gave both models the same prompts. ACE Music had clearly better sound: cleaner vocals and a more finished mix. ACE-Step wrote the more inventive instrumental parts, and it can do things ACE Music cannot do here yet: covers, repaints, single stems and work on a song you upload.

| | ACE Music v1 Flash | ACE-Step 1.5 |
| --- | --- | --- |
| Runs as | A container (`ghcr.io/tmac1973/acemusic-rocm`) | `ace-server`, built on the Builds page |
| GPUs | AMD (ROCm) only | NVIDIA, AMD, Vulkan, Apple |
| Tasks | New songs from text | New songs, cover, repaint, lego, extract, complete |
| Reservation | 10 GiB | 7.5–8 GiB |
| Starting a stopped instance | 65–90 s | A few seconds |
| A 3-minute song | 86 s (R9700), about 100 s (RX 9070 XT) | 64 s (RTX A4000, XL base) |

You can keep both. A request with no `model` goes to ACE-Step first, so name the ACE Music instance when you want it (see [Make songs](#songs)).

## What you need { #requirements }

- **An AMD GPU with ROCm** and at least 16 GiB of VRAM. The image is built for ROCm only, so toolchest refuses an ACE Music instance on a machine with NVIDIA GPUs. It does not run on macOS.
- **A container engine**, Docker or Podman, that toolchest can reach. It is the same access [Radiance](radiance.md#engine-access) uses: on a container install, answer yes when `setup.sh` asks to let llama-toolchest start containers. On a host install, toolchest finds Podman's user socket or Docker's socket on its own.
- **Generation backends** turned on in Settings (`/settings`).
- **About 27 GB of disk**: 10.6 GB for the model set and 16 GB for the image.

## Set it up { #setup }

1. On Download Models (`/models/browse#generation`), on the *Model sets* tab, download **ACE Music v1 Flash**. It takes the `lm/`, `dit/` and `decoder/` folders and `config.json` from the Hugging Face repo `ACE-Music/ACE-Music-V1-Flash`, at the revision the image was tested with.
2. On Models (`/models`), on the *Generation* tab, press *New instance*. There is no build to choose: the form shows the image the instance runs. Pick an AMD GPU.
3. On Server (`/server`), on the *Generation* tab, press *Start*. The first start downloads the image, so it takes a few minutes (see [Starting and stopping](#lifecycle)).
4. If you like, press *Measure* to check the reservation on your card (see [GPU memory](#vram)). A new instance already has a 10 GiB reservation, so it can take songs without this step.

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
| `duration` | Seconds, up to 600. Without it the model picks a length. |
| `bpm`, `keyscale` | Replace the tempo and key the model would choose. |
| `timesignature` | Beats per bar: `4`, or `4/4`, which ACE Music reads as 4. |
| `seed` | Random when left out. The result gives the seed that was used. |
| `output_format` | `mp3` (the default, 320 kbps) or `wav` (24-bit). |

ACE Music finds the vocal language itself and uses its own tested sampling settings, so it ignores `vocal_language`, `inference_steps`, `guidance_scale` and `rewrite_caption`. It refuses `task_type` values other than `text2music`, `track`, and uploaded audio with `task_not_supported`: use ACE-Step for those. The ACE-Step-compatible routes (`/release_task`, `/query_result`, `/v1/audio`) never use ACE Music.

**Which instance gets a request.** A request with no `model`, or one that names an ACE-Step instance, goes to ACE-Step as before. Only a `model` that names an ACE Music instance or set reaches ACE Music. `GET /v1/models?kind=music` lists both: an ACE Music instance has `meta.api` `["music.jobs"]` and `meta.tasks` `["text2music"]`.

**The result.** While the job runs, `phase` goes from `composing` (the model plans the song) to `synthesizing` (it makes the audio) to `saving`. The finished job's `result` has the tempo, key, time signature, seed and real length that the model chose. Its `caption` is the model's own description of the song, which can be long and differ from yours.

**Cancelling** a running job stops the song on the service, and the next job in the GPU's queue starts at once. The service keeps a library of its songs; toolchest deletes each song from it once the job ends, so the instance's folder does not grow.

## GPU memory { #vram }

The service holds its memory from the start, not only while it makes a song:

- The language model (vLLM) takes a fixed 5 GiB, plus a 512 MiB cache, whatever the card's size.
- The DiT and the audio decoder are capped at 4 GiB.

On both test cards the service used about 6.5 GiB when idle and peaked at 8.9 GiB while making a song. A new instance starts with a 10 GiB reservation, which is what Measure suggests on both cards (the peak plus 10%, rounded up to 512 MiB).

Toolchest cannot read a container's own VRAM use. So while an ACE Music instance runs, its reservation stands for its use, and **Measure** reads the use of the whole GPU instead. Stop other programs on the card before you measure. Measure makes a 30-second instrumental and replaces the reservation each time, because the memory comes from the launch settings above and not from the song.

**Taking turns.** With [take turns](../gpu/taking-turns.md#take-turns) on, an image or video job that needs the room stops the ACE Music instance, and the next song starts it again (about 90 s on the R9700). To keep it running, lock it on the Server page, if the card has room for both.

| Card | Idle | Measured peak | Reservation | 30 s song | 3-minute song |
| --- | --- | --- | --- | --- | --- |
| RX 9070 XT, 16 GiB | 6.6 GiB | 9,151 MiB | 10 GiB | – | about 100 s |
| Radeon AI PRO R9700, 32 GiB | 6.5 GiB | 9,158 MiB | 10 GiB | 46 s | 86 s |

## License and the ACE Music credit { #license }

The ACE Music code is Apache-2.0. The weights use the [ACE Music v1 Flash Community License](https://huggingface.co/ACE-Music/ACE-Music-V1-Flash/blob/main/LICENSE), which you accept when you download the set. Two of its terms matter when you run it:

- **The credit.** Anything that offers the model to other people must show "ACE Music", linked to [acemusic.ai](https://acemusic.ai), where they make or play music, and in its help and documentation if it has no screen of its own. Toolchest shows the link in the catalog, next to the set on the Models page, on the Help page and here. `/v1/models` gives it as `meta.attribution` (`text` and `url`) for an ACE Music instance, so an app that plays the songs can show it too.

!!! warning "Offering music generation to other people (section 4.3)"
    Offering the model to others as a service whose main purpose is making music, such as a music API or a music website, needs a separate written license from TimeDomain, however much or little it earns. Using it yourself is fine. If you share your toolchest's music API with people outside your own use, read section 4.3 of the license first.

## Not supported yet { #not-yet }

- **NVIDIA and Apple GPUs.** The container engine client passes only ROCm devices, and the image is ROCm only.
- **ACE Music's own features:** songs longer than the API's limits, writing a score first, retaking a song from a point, and covers.
- **The ACE-Step-compatible routes** for ACE Music instances.
- **Docker** has not been tested yet; Podman (rootless) has, on a host install and a container install.

## Troubleshooting { #troubleshooting }

**"ACE Music instances run in a container, and no container engine answered."** Toolchest found no engine socket. On a host install, start Podman's socket (`systemctl --user enable --now podman.socket`) or Docker. On a container install, run `setup.sh` again and allow llama-toolchest to start containers.

**"Not enough VRAM on GPU …".** The 10 GiB reservation does not fit next to what else is on the card. Free the card, turn on taking turns, or move the instance to another GPU. The desktop counts too, on a card that drives a screen.

**The instance stays *starting* for a long time.** The first start downloads the image and compiles the GPU kernels, which can take several minutes; the log shows what it is doing. Toolchest gives up after 10 minutes of starting, or at once when the service reports that its models failed to load. The end of the instance's log says why.

**A container is left after a crash.** Toolchest removes it when it starts. To remove it by hand: `podman rm -f llama-toolchest-acemusic-<instance>` (or `docker rm -f`).
