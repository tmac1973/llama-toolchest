# Managed Basalt Instances — Project Overview

## Problem

[Basalt](https://github.com/jesdga95/basalt) is a C++/CUDA inference engine for NVIDIA Blackwell GPUs, with a Python server in front (MIT). It reads its own `.basalt` model files, not GGUF. On baphomet (RTX 5080 16 GB), Basalt 0.11.0 runs Qwen4-35B-A3B at about 420 tok/s in chat and reads a 64K prompt at about 20,000 tok/s, with part of the model's experts in system RAM. Today a user who wants this must build the image, write the config, start the container and download the model by hand. Toolchest does not know which GPU the container holds. Added as an external endpoint, a Basalt model shows no context size and no vision, and always looks loaded, because toolchest's probe reads other field names.

This affects anyone with an RTX 50-series card or a Blackwell workstation card who wants Basalt's speed next to toolchest's other engines. Upstream changes fast: 0.8.0 to 0.11.0 took eight days, and 0.8.0 removed settings without a transition. The integration has to tolerate that pace.

Tracked in issue #1010.

## Goals

- Run Basalt as **managed instances**. Toolchest pulls the image, writes the config, and starts and stops the container through the container engine's API, as it does for Radiance and ACE Music.
- Let **one instance serve several models** on one whole GPU. Basalt loads one at a time and swaps when a request names another one.
- **Share the GPU the way Radiance does.** A running instance holds its whole GPU. With idle stop set, toolchest stops an unused instance, which frees the VRAM and the host RAM, and the next request starts it again. Lock, eviction and "take turns" treat it like a Radiance instance.
- **Route requests by model name** to the right instance, for `/v1/chat/completions`, `/v1/completions`, `/v1/responses` and `/v1/messages`. Its models appear in `/v1/models` with their state, context size, vision and reasoning levels, and its timings appear in Live Performance.
- **Publish our own image.** A manual GitHub Actions workflow builds upstream's Dockerfile at a release tag and pushes `ghcr.io/tmac1973/basalt:<version>`. Each instance pins a tag. The image field also takes any other image, such as an official one later.
- **Update and roll back.** Toolchest lists the tags on GHCR, offers a newer one, pulls it before it stops the running container, and keeps the previous tag for Roll back.
- **Edit with few fields plus JSON.** The dialog has fields for the model file, name, context size, KV cache format and vision. A free JSON box per model and one per instance take every other key. Basalt's own `config check` runs before a save.
- **Get models.** Download packs from a short curated list and from a Hugging Face search on the `basalt` tag.
- **Run models larger than memory.** Basalt reads the experts that fit neither in VRAM nor in RAM from the disk while it generates. Toolchest does not block such a model, and shows how much of it is on the disk.
- **Benchmark** Basalt models with Quick Benchmark and benchmark jobs, so the same model can be compared with llama.cpp.
- **Read Basalt's `/v1/models` fields** in the endpoint probe, for managed instances and for external endpoints.
- Support **container installs and host installs** of toolchest.
- Hide everything behind a **"Basalt (experimental)"** switch in Settings, off by default.

## Non-goals

- AMD, Apple, CPU-only and older NVIDIA GPUs. The switch is hidden unless a Blackwell GPU (`sm_120`) is present.
- More than one GPU per instance. Basalt can use several, but there is no machine to test it on.
- Two instances on one GPU, or anything else on a GPU that a running instance holds.
- Arm64 machines (DGX Spark, RTX Spark) and Windows.
- Converting models to `.basalt`.
- Keeping a Basalt container running while toolchest restarts.
- Calling Basalt's own unload or sleep from toolchest. Users can still set `idle-sleep` or `idle-unload` in the JSON box.
- A field for every Basalt setting.
- Moving Radiance's manager into a shared package. Radiance's behaviour does not change.
- Opening Basalt's own web page from outside the toolchest network.
- Autoconfigure and a VRAM estimate for Basalt models. Basalt places the model itself.

## Users & primary flow

The user runs toolchest on a Linux host with a Blackwell GPU, and serves models to their own clients.

1. The user runs `setup.sh` and allows llama-toolchest to start containers. This is the same question and the same socket access that Radiance and ACE Music use.
2. In Settings, the user turns on **Basalt (experimental)**.
3. On the Download Models page, in the **Basalt** tab, the user downloads a pack from the curated list or from the search. The Models page then lists it.
4. On the Server page, in the **Basalt** tab, the user adds an instance: a name, a free GPU, an image tag, and one or more models. Toolchest runs Basalt's `config check` and shows each error next to the form.
5. The user starts the instance. Toolchest unloads idle llama.cpp models from that GPU, pulls the image if needed, and starts the container. The page shows the log and each model's state.
6. Clients send requests with a model's name to toolchest's usual API. If the name belongs to another model of the instance, Basalt swaps models while the request waits.
7. After the idle time, toolchest stops the instance and the GPU is free. The next request starts it again.
8. When a newer image exists, the user selects Update. If it is worse, Roll back returns to the previous tag.

## Constraints

- **Go, no new dependencies.** Containers go through `internal/containerapi`.
- **Runner.** Basalt uses `internal/containerrun` with `process.Instances`, as ACE Music does. The runner removes its container when toolchest stops. Leftover containers from a crash are removed at the next start.
- **Placement.** `radiance.Placement` already works out mounts and the network for both install types, and `Placement.NVIDIAAccess` gives a container one NVIDIA GPU through CDI. Basalt containers join the network that Radiance and ACE Music use.
- **Host CUDA library.** The CUDA base image puts its own `libcuda` ahead of the host's. The container gets an `LD_LIBRARY_PATH` with the host's library folders (Phase 05), so it uses the host's driver library. This was measured on baphomet: there is no speed difference.
- **Container limits.** The container runs with a read-only root, a `/tmp` tmpfs, all capabilities dropped, `no-new-privileges`, a process limit of 2048 and an unlimited memlock. This exact set was tested on baphomet.
- **User and files.** The image runs as uid 1000 by default and writes to `/data`, the instance's folder. That folder must be writable by the container's user, which Phase 05 sets for each install type. Models are mounted read-only.
- **API key.** Each instance gets a random key. It reaches Basalt through a file, because Basalt refuses a key in its config, and a command-line key would show in the process list. `/health` answers without a key.
- **RAM and disk.** Basalt puts experts in VRAM first, then in RAM, and leaves the rest in the model file. It decides this by itself when it loads a model, from the memory that is free at that moment. For Qwen4-35B-A3B on a 16 GB card, about 16 GB of experts are in RAM. Toolchest's VRAM numbers contain neither the RAM nor the disk part, so the instance's row shows both.
- **Speed from the disk.** On baphomet (NVMe), Qwen4-35B-A3B with 4.6 GiB of experts on the disk ran at 274 to 306 tok/s, against 296 to 311 tok/s with all of them in memory. A larger share costs much more: upstream measured 2.8 tok/s for DeepSeek V4.1 Flash with 173 GiB on the disk. The models folder must be on an NVMe disk for such a model.
- **Driver.** Basalt needs driver branch R580 or newer.
- **Upstream pace.** The image tag is pinned per instance. Keys outside the form pass through untouched, and the config is checked with the image that will run it, also before an update.
- **Repository rules.** Each phase is one branch and one pull request. A phase that changes what a user sees updates its docs page in the same pull request.

## Success criteria

- On baphomet, with toolchest installed in a container: an instance serves Qwen4-35B-A3B through toolchest's `/v1/chat/completions` and `/v1/messages`, and its timings show in Live Performance.
- A request for a second model of the same instance is answered after a swap, without an error to the client.
- A llama.cpp model and a generation backend are refused on the held GPU, and allowed again after the instance stops.
- With idle stop on, the GPU is empty after the idle time, and the next request is answered after a new start.
- `/v1/models` shows the right context size, vision and reasoning levels for a managed instance and for a hand-run Basalt server added as an external endpoint.
- A wrong key in the JSON box is refused, and the message names the key.
- An image tag can be changed and rolled back in the UI. The new image is pulled and the config is checked with it before the old container stops.
- Every curated pack has started on baphomet and answered a chat request.
- On baphomet, a model whose experts do not fit in VRAM and RAM together answers a chat request, and its row shows how much is on the disk.
- A benchmark job compares Basalt and llama.cpp on the same model on baphomet.
- A host install starts an instance, answers a chat request and stops cleanly.
- On a machine without a Blackwell GPU, no Basalt switch, tab or menu entry is visible.
- Radiance and ACE Music tests still pass, and their code paths behave as before.

## Decisions

Asked in the interview:

- **GPU sharing** → Same as Radiance. The instance holds its whole GPU while it runs. Idle stop frees it, and a request starts it again. A full start took about 14 s and a reload after Basalt's own unload took 11 s, so a separate unload path gains little.
- **Models per instance** → Several. Basalt's own router swaps them.
- **Image** → We build and publish it to GHCR with a manual workflow. The image field accepts any other image.
- **Shared code** → Use `internal/containerrun` as it is. Containers are not adopted after a toolchest restart.
- **Extras in this plan** → All four: benchmarks, host installs, Hugging Face search, and the image update button.
- **Settings** → A few fields plus free JSON, checked by Basalt before saving.
- **Curated list** → Only packs we have tested on baphomet, about five.

Asked after the plan was approved:

- **Models larger than memory** → Supported and shown, with one such pack in the field test.

Set by this plan, not asked:

- **Engine order** → The external endpoint fix comes first, because it is small and useful alone.
- **GPUs per instance** → One.
- **Supported GPUs** → `sm_120` only, which `monitor.GPUInfo.Arch` already reports.
- **Image contents** → One image with every model engine. Measured for 0.11.0: 6.02 GB on disk, about 50 MB more than an image with the Qwen4 engine alone.
- **Loading** → An instance starts with no model loaded, and Basalt loads the one that a request names. The container then answers after about 3 s, and a wake never loads the wrong model first.
- **Model list** → A running instance's models are listed, and so are those of an instance that idle stop has stopped, because a request wakes it. An instance that the user stopped is not listed.
- **Changes to a running instance** → Always a restart, after a question. Toolchest does not reload Basalt's config.
- **Default state** → Off, and marked experimental, as Radiance started.
