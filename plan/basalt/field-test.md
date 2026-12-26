# Basalt field test on baphomet (#1010, Phases 11 to 13)

Run on 2026-12-26 on baphomet: Ubuntu 24.04.5, kernel 6.8.0-163, one NVIDIA RTX 5080 (16,303 MiB, Blackwell), 64 GB of RAM (62.7 GiB usable), an NVMe disk with the models at `/data/models`.

- toolchest: `main` at ff2fa3b8 (after Phase 10), built and installed with `./setup.sh install --container --from-source --radiance-socket --no-gen-ports --no-secure --yes` in 165 s, without sudo. From finding 1 on, builds of this phase's branch were copied into that container.
- Basalt: `ghcr.io/tmac1973/basalt:0.11.0`, the only published version.
- NVIDIA driver 595.112.07, NVIDIA Container Toolkit 1.20.3, Docker 29.10.2, Compose 5.8.1.
- llama.cpp b13719 and stable-diffusion.cpp master-1307-0a45f1e, both built for CUDA by toolchest, for the GPU conflicts.

## Results

| Step | What | Result |
| --- | --- | --- |
| 1 | Install, container access, the Basalt switch | Pass. With the switch off, the API answers 409. |
| 2 | The pack that was already on the disk | Pass. The dialog lists it without a download, and knows it as the tested pack. |
| 3 | Hand-run Basalt as an external endpoint | Pass. Finding 4. |
| 4 | Chat on all four APIs | Pass. `/v1/chat/completions`, `/v1/messages`, `/v1/completions` and `/v1/responses` answer. Finding 3 for the speeds. |
| 4 | `/v1/models` for a managed instance | Pass. Context 131,072, image input and the levels none, low, high, xhigh, the same as Basalt's own list. |
| 4 | Two models in one instance | Pass. See below. |
| 4 | llama.cpp and a generation backend on the same GPU | Pass. Finding 2 (wording). |
| 4 | Idle stop and wake | Pass. See below. |
| 4 | Restart of toolchest with a loaded model | Pass. See below. |
| 4 | A wrong key in a JSON box | Pass. HTTP 400 with "engine: --bogus-flag is not an engine flag" and "server.bogus: not a server option", and nothing is saved. |
| 4 | Update and roll back | Pass, between two names of the same image. See "Not tested". |
| 5, 6 | Six packs | All pass. See the tables. |
| 7 | Flash-Next, larger than memory | Pass. See below. |
| | First start of an instance | Failed at first (finding 1), passes with the fix |

### The container

`docker inspect` on the instance's container: read-only root, all capabilities dropped, at most 2,048 processes, user 1000:1000, no published port, only on the network `llama-toolchest-radiance`. `/models` is read-only. `/data` is the instance's own folder: the rest of toolchest's data is not visible in it.

### Two models

`qwen4` (128K) and `gemma` (64K) in one instance. Four requests that alternate took 12.6, 9.0, 12.8 and 11.2 s, each with a swap. Two requests at the same moment, one for each model: both answered, the second after its swap (19.2 s). After a swap, `/v1/models` can show the old state for up to 10 s, because toolchest keeps an instance's list that long, as it does for endpoints.

### GPU conflicts

- Basalt runs, a GGUF model gets a request: HTTP 507 `insufficient_vram`, and it names `main (Basalt, whole GPU)`. After the stop, the same request works.
- An idle GGUF model is loaded, Basalt starts: the model is unloaded and Basalt starts, as with Radiance.
- Basalt runs, the generation backend starts: refused, "only 0.0 GiB is left after … main (Basalt, whole GPU)". After the stop it starts.
- The backend runs, Basalt starts: 409 "GPU 0 holds esr (generation)". After the backend's stop it starts.

### Idle stop and restart

- Idle stop at 1 minute: the container stopped 66 s after the last answer, the GPU went from 15,188 to 18 MiB, and `/v1/models` still listed the model as unloaded. A streamed request then woke it: the first token came after 14.2 s (20.1 s while a compile used the CPU).
- The stop can come up to a minute later than the setting. Toolchest looks every 30 s, and counts a new run from the first look that sees it running. In a second try, right after a start, the instance still ran 100 s after its answer. One more request came then, and the stop followed 66 s later.
- `docker restart` of toolchest with the model loaded and five downloads running: toolchest stopped the instance's container, no container was left, and the instance with auto-start ran 18.2 s after the restart began. The downloads went on by themselves.

### Update and roll back

The instance ran on the tag `0.10.9`, a second local name for the 0.11.0 image. The row offered *Update to 0.11.0*. The update took 7.2 s until the instance ran again, and two roll backs 3.7 and 4.1 s.

## The packs

Each pack ran in an instance of its own with the settings that are now on the curated list. Tried contexts: 256K, 128K, 64K, 32K, the first that worked. Every pack answered a question, solved a small puzzle with thinking, made a correct tool call and used its result, named the shapes, colours and sides in a test picture, found one line in a long log, and left 18 MiB on the GPU after the stop, the same as before.

| Pack | Settings | GPU | Experts in RAM | On the disk | First answer with the load |
| --- | --- | ---: | ---: | ---: | ---: |
| Qwen4-35B-A3B NVFP4 | 256K, int8 | 15,192 MiB | 17,607 MiB | 0 | 13.0 s |
| Qwen4-35B-A3B STQ 3.0 bpw | 256K, int8 | 15,176 MiB | 11,941 MiB | 0 | 13.2 s |
| Inkling 2 Mini NVFP4-MX8 | 256K, fp8 | 15,602 MiB | 10,575 MiB | 0 | 12.7 s |
| Gemma 4 26B A4B NVFP4-F8 | 256K, fp8 | 13,462 MiB | 4,594 MiB | 0 | 8.8 s |
| Muse Glimmer 1.5 30B STQ 3.0 bpw | 64K, int8 | 14,116 MiB | dense | 0 | 5.1 s |
| Qwen3.8 Flash-Next NVFP4-DQ8 | 256K, int8 | 15,008 MiB | 46,517 MiB | 10.2 GiB | 35.6 s |

Speeds in tokens per second, up to 600 tokens, temperature 0.7, thinking off, one request at a time. The first run of each pack was next to a compile; these are from a second run without it, while the last download still ran. Flash-Next ran once, with nothing else on the machine.

| Pack | Chat | Code | Story | Long prompt |
| --- | ---: | ---: | ---: | --- |
| Qwen4-35B-A3B NVFP4 | 293 | 472 | 283 | 25,255 tokens in 1.25 s |
| Qwen4-35B-A3B STQ 3.0 bpw | 318 | 578 | 306 | 25,255 tokens in 2.21 s |
| Inkling 2 Mini NVFP4-MX8 | 146 | 178 | 151 | 20,004 tokens in 2.42 s |
| Gemma 4 26B A4B NVFP4-F8 | 253 | 330 | 240 | 25,245 tokens in 3.07 s |
| Muse Glimmer 1.5 30B STQ 3.0 bpw | 122 | 238 | 124 | 18,414 tokens in 6.42 s |
| Qwen3.8 Flash-Next NVFP4-DQ8 | 56 | 49 | 64 | 25,244 tokens in 12.60 s |

- **Muse Glimmer** is a dense model, so all of it has to be on the GPU. 128K needs 3,061 MiB for the context and 2,730 are free, and 256K needs more. The client gets Basalt's message with these numbers. Basalt keeps 1 GiB of the GPU free for this model; a smaller `vram-reserve-mib` in the JSON box could make 128K fit, which was not tried.
- **Gemma 4** has only the KV cache formats `fp16` and `fp8`. The dialog did not suggest `fp8`; now it does.

### Flash-Next, larger than memory

132.4 GB on the disk, against 15.9 GiB of VRAM and 62.7 GiB of RAM.

- The Download Models page shows the note about the size, and the entry's own note.
- Added through the dialog from the Models page: the name, the context, the KV format and the image input were filled in.
- The first request waited for the whole load without an error: 35.6 s to the full answer. A second load, streamed, gave the first token after 27.3 s.
- `engine.spill` is set: 3,970 of 24,576 experts, 10,976,319,520 bytes. The row shows "14.6 GiB VRAM · 45.4 GiB in RAM · 10.2 GiB on disk".
- Basalt's author measured 13 GiB on the disk and 47 to 52 tokens per second on the same GPU and the same amount of RAM.

## Benchmarks (Phase 12)

On 2026-12-26, with a build of the Phase 12 branch. One job ran the same presets on both engines, with 256K of context, and nothing else on the machine.

- **Basalt** 0.11.0: `Qwen4-35B-A3B-NVFP4.basalt`, 32.0 GiB, KV cache int8.
- **llama.cpp** b13719 (CUDA): `unsloth/Qwen4-35B-A3B-GGUF` UD-Q4_K_M, 32.7 GiB, the nearest in size. Settings from Autoconfigure: KV cache q8_0, the experts of 30 layers in RAM, the model's own MTP draft layers. A second job used a batch and micro-batch of 2048, with the experts of 36 layers in RAM to make room.

The two files are not the same quantization, so this compares speed at about the same size, not the same model file. Speeds in tokens per second, the mean of three requests (one for the long prompt).

| Prompt | Basalt reads | llama.cpp reads | with 2048 | Basalt writes | llama.cpp writes | with 2048 |
| ---: | ---: | ---: | ---: | ---: | ---: | ---: |
| about 130 tokens | 1,713 | 165 | 135 | 358 | 68 | 58 |
| about 430 tokens | 3,797 | 446 | 369 | 340 | 66 | 56 |
| 1,619 tokens | 9,463 | 516 | 1,079 | 352 | 61 | 57 |
| 25,159 tokens | 22,783 | 700 | 1,596 | 350 | 69 | 61 |

The first token of the long prompt came after 1.1 s with Basalt, and after 36.0 s and 15.8 s with llama.cpp. Autotune did not run, so better llama.cpp settings are possible.

- Quick Benchmark on the running instance (`internal-standard`): 316 to 425 tokens per second. The hand-made measurement gave 398 to 453 with another prompt.
- A job on the stopped instance started it, and stopped it after the last cell. An instance that ran before a job still ran after it.
- Two packs in one instance (Gemma 4 and the STQ pack): one start, a warm-up for each model, 234 and 378 tokens per second, then the stop.
- `benchy-concurrency` with one slot: 390 tokens per second in total for one request, 107 for four and 97 for eight. Basalt takes turns between the requests that wait: with four, each answer took about 1 s of work but came in over 3 s.
- A llama.cpp cell does not stop a running instance. The model then runs out of memory, and the cell fails with that message. Radiance and forks have the same rule. The docs now say to stop the instance first.

## Host install (Phase 13)

On 2026-12-26, with builds of the Phase 13 branch. The container install was stopped first and started again after the test. The host install had its own data folder and the same models folder.

`./setup.sh install --host --from-source --radiance-socket --yes` ran as a normal user in 9 s, without sudo. The model was `Qwen4-35B-A3B-NVFP4.basalt`.

| What | Docker 29.10.2 | Podman 4.9.3, rootless | Podman 5.4.2, root |
| --- | --- | --- | --- |
| Start, then chat | Pass. Running after 2 s, first answer with the load after 9.9 s. | Refused, with the reason. Finding 6. | Pass. 2 s and 11.6 s. |
| Port on `127.0.0.1` only | Pass (8081) | | Pass |
| Stop | Pass. The GPU is free. | | Pass |
| Delete, with the instance's folder | Pass. The folder belongs to the user. | | Pass |
| `systemctl --user stop` with a loaded model | Pass. 2.4 s, no container left. | | not run |
| `kill -9` of toolchest with a loaded model | Pass. The container stayed; the next start removed it. | | not run |
| Start with llama-toolchest | Pass | | not run |

- **Podman 5.4.2** ran inside a Docker container, because Ubuntu 24.04 has no newer package than 4.9.3. Toolchest ran next to it, in the same network. Rootless Podman in that container gave no working CUDA, also without any of toolchest's limits, so that says nothing about a normal installation.
- **Podman 4.9.3** by hand, on the command line, gave the GPU to a container with all of toolchest's limits, after the CDI file was written in an older format (`nvidia-ctk cdi generate --feature-flag=no-additional-gids-for-device-nodes`). Through its API it cannot.
- The container also answered as uid 1234, so a user ID other than 1000 works.
- `./setup.sh uninstall --host` removed the program and the service, and kept the settings and the data.

### Radiance and ACE Music are unchanged

The same day, both machines went from release 2.78.0 to the build of this branch (63b95a6f), with no job running. `inspect` of each container before and after shows the same settings, mounts, command, labels and environment. Only the random host name differs.

- **Radiance** on asmodean (two R9700, rootless Podman 6.2.1): Inkling 2 Mini restarted and answered a chat. Its container ran on through the restart of toolchest. A restart request came in before toolchest had taken it over again, so that step was not seen; the labels it compares are the same.
- **ACE Music** on compute2 (RTX A4000, Docker 29.10.2): the instance started, and a 30-second song took 34 s. Its log in toolchest now shows the service's own lines (finding 7).

## Findings

1. **The first start cut every open connection to toolchest** (fixed). The start joins toolchest's own container to the network of the instances. Docker gives a container's default route, and with it the published ports, to the network whose name sorts first, and `llama-toolchest-radiance` sorts before `llama-toolchest_default`. The browser got "connection closed" for the start, live pages lost their stream, and the start itself stopped, because its request was gone. Radiance and ACE Music use the same step. Now toolchest joins with a lower gateway priority, so the route stays: an open stream went on through a first start. Docker before 28 and Podman do not know this setting. Podman 6.2.1 was checked: it accepts the request, also for a container that is on the network already. For older Docker, a Basalt start also goes on now when its client is gone.
2. **The message about a stopped generation instance did not help** (fixed). With eviction off, a stopped generation instance keeps its reservation, so it blocks a Basalt, Radiance or fork start. The message said to stop it. Now it says that the memory stays reserved, and what frees it.
3. **Live Performance left out `/v1/messages`** (fixed). Basalt sends its speeds there too, whole and streamed. Toolchest now records them for Basalt, Radiance and external endpoints. `/v1/responses` has no speeds.
4. **`video` is missing from the input types.** Basalt's own list names `video` for the models that read it, and toolchest's `/v1/models` gives text and image only. Left as it is: toolchest has no video input for any engine.
5. **llama-benchy gave a prompt speed of 888,035 tokens per second** (fixed). Basalt sends an empty message before it reads the prompt, and llama-benchy takes the first message as the end of the prompt. Toolchest now works out this speed from the first token, which gives 3,780 for the same prompt size; Basalt's own number is about 3,800. TTFR, which times the empty message, is left out.
6. **An old Podman starts the container without the GPU, and gives no error** (fixed). Podman reads the GPU from an API request only from version 5.4 on. Toolchest now refuses to add or start a Basalt instance, or an ACE Music instance on NVIDIA, with an older Podman or a Docker before 25, and names what is needed. `setup.sh` takes Docker when Podman is too old and both are installed.
7. **The instance log had only toolchest's own lines** (fixed). Toolchest asked for the log before it started the container, and every engine ends such a log at once. It did this for ACE Music too: on compute2 the log had two lines, and Docker's had 1,064. The log is now read after the start.
8. **The read-only root does not work with `crun`,** Podman's usual runtime. The NVIDIA toolkit's hook writes links to the driver's libraries when the root is read-only already, and the start fails. The container has a writable root on Podman; the other limits stay.
9. **A failure of the toolkit's hook gave the advice to write a CDI file** (fixed). The hook's name has "cdi" in it.
10. **A test in `scripts/test-lib.sh` that stopped early counted as passed** (fixed). The checks after that point did not run, and nothing said so. A test that stops early is now a failure.

## Not tested

- An update between two real releases, because only 0.11.0 is published. Phase 10 tested a refused configuration with Basalt's real message.
- Docker before 28, and rootless Podman 5.4 or newer with an NVIDIA GPU.
- A driver older than 580.
- A pack in several files: the smallest one found is 237 GB.
- Two Blackwell GPUs in one machine.
- A host install as a system service.
