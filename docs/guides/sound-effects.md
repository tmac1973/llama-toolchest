# Sound effects

Llama-toolchest can make short sound effects for games and videos: a sword hitting a shield, a door creaking, rain on a tin roof. They come from [audio.cpp](https://github.com/0xShug0/audio.cpp), a separate engine that runs next to llama-server and shares the GPU with your other models the same way image and music models do. Each job makes several takes of one prompt, so you can listen and keep the best.

## The two models { #models }

The catalog has two sound-effect sets, both with *Sound* in the Backend column. Both write 16-bit WAV files of up to 30 seconds.

| | Stable Audio 3 Small-SFX | MOSS-SoundEffect v2 |
| --- | --- | --- |
| Output | 44.1 kHz stereo | 48 kHz mono |
| One take, once loaded (R9700) | about 1.2 s | about 30 s, whatever the length |
| Peak VRAM / reservation | 1.5 GiB / 2 GiB | 5.3 GiB / 6 GiB |
| Prompts | English | English or Chinese |
| License | Stability AI Community License | Apache-2.0 |

**Stable Audio 3** is the one to start with. It is fast enough that eight takes of a short sound come back in a few seconds, and in our tests it sounded the better of the two: sharp hits, clean tails. **MOSS** works on its whole 30-second window for every take, so a half-second click costs as much as a 30-second ambience. It is good at longer sounds and scenes, and its license puts no limits on use.

## Set it up { #setup }

1. **Turn on generation backends** in Settings (`/settings`), if they are not on already.
2. **Build audio.cpp** on Builds (`/builds`): pick the *audio.cpp* project and a release tag (`latest` is the newest). The ROCm 10 and CUDA container images have everything it needs. On a host install with ROCm on Fedora, install `hipcub-devel` and `rocprim-devel` first; the build stops with a missing-header error without them.
3. **Download a set** on Download Models (`/models/browse#generation`), on the *Model sets* tab: *Stable Audio 3 Small-SFX* (about 1.7 GB) or *MOSS-SoundEffect v2* (about 4 GB).
4. **Add an instance** on Models (`/models`), on the *Generation* tab: press *New instance* and choose the build and the GPU. It then shows on the Server page.
5. **Measure it.** Measure makes one 30-second take alone on the GPU and reserves its peak plus a margin. A sound-effect instance can only start once it has a reservation, so the first *Start* measures for you.

## Try it { #try-it }

A measured sound-effect instance has a **Try it** button on the Server page. It opens a dialog where you write a prompt, pick the length, the number of takes and, if you like, a seed, and press **Make sounds**. A stopped instance starts on its own.

Takes come in one at a time, each with a player, its seed and a **Download WAV** link. The file name is made from the prompt and the seed, such as `metal-sword-swing-s12.wav`. **Keep seed** copies a take's seed into the form: with the same seed and a slightly changed prompt, you get a variation of that sound instead of a new one.

Closing the dialog does not stop the job; open it again to see where it is. **Cancel job** stops it after the take in progress, and the takes made so far stay.

## The API { #api }

Clients use [`/v1/sound/jobs`](../api.md#generation-api). Name the instance or the set as `model`, or leave it out when there is only one sound-effect instance.

```bash
curl $BASE/v1/sound/jobs -H "Content-Type: application/json" \
  -d '{"model": "stable-audio-3-small-sfx", "prompt": "Metal sword swing and impact on a wooden shield", "duration": 1.5, "takes": 4}'
# {"id": "9a1d…", "status": "running", "phase": "generating", "queue_position": 0}
curl $BASE/v1/sound/jobs/9a1d…
curl -o sword-0.wav $BASE/v1/sound/jobs/9a1d…/takes/0/audio
```

Take *n* uses seed `seed + n`. Each take's WAV can be downloaded as soon as its `status` is `succeeded`. The request can also set `negative_prompt`, `steps`, `guidance_scale` and `normalize`; `/v1/models` lists each instance's length range, sample rate and default steps and guidance under `meta`. The [API page](../api.md#generation-api) has every field.

## Prompts and takes { #tips }

- **Describe the sound, not the scene.** Say what makes the sound, what it hits and where: "heavy wooden door creaking open slowly in a stone hall" works better than "a spooky castle".
- **A weak take is usually a bad seed.** The same prompt can give one great take and three dull ones. Make four or eight takes before you change the prompt.
- **Keep sounds short for Stable Audio 3.** It is at its best with one event: a hit, a step, a pickup chime.
- **Use a negative prompt** to keep out what you keep hearing, such as "music, voice".

## Length and loudness { #length }

Every take is cut to exactly the length you asked for, in steps of 0.1 s. Stable Audio 3 makes loud noise when it is asked for a length that is not a whole number of seconds ([audio.cpp#1780](https://github.com/0xShug0/audio.cpp/issues/1780)), so toolchest asks it for the next whole second and cuts the end off. You get a 0.5 s take that sounds like the start of a 1 s one.

With **Normalize loudness** (`normalize`, on by default), each take is scaled so its loudest point is -1 dBFS. Takes from both models then play at a similar level, and the quiet takes MOSS sometimes makes become usable. Turn it off to get the model's own level; the job still reports each take's peak as `peak_db`.

## Licenses { #license }

- **MOSS-SoundEffect v2** is Apache-2.0. You can use its sounds as you like.
- **Stable Audio 3 Small-SFX** is under the [Stability AI Community License](https://stability.ai/community-license-agreement). It is free for research and for commercial use by people and companies with less than USD 1 million of yearly revenue, who must register with Stability AI for commercial use. Above that you need an enterprise license. It asks for "Powered by Stability AI" where the model is offered; the Try it dialog shows it, and `/v1/models` gives it as `meta.attribution` so your own tools can show it too.
