# Managed Strata Instances — Project Overview

## Problem

Toolchest has a fast engine for most modern GPUs: llamAmpere for RTX 30, Basalt for RTX 50, Avalon for RX 7000, and Radiance and the RDNA patches for RX 9000. It has none for RTX 40. A user with an RTX 4080 or 4090 gets stock llama.cpp.

[Strata](https://github.com/Niko1221/Strata) (MIT) is an inference engine with its own code for RTX 40 (`sm_89`), which also runs on RTX 20 to 50 and on Radeon cards. On asmodean (one R9700), Strata 0.2.44 wrote Qwen4-35B-A3B at 118 tok/s for prose and 163 for code, against 99 and 136 for our fastest llama.cpp build. It read long prompts about 1.7 times faster. Run by hand, however, its default start command downloads engines and models by itself, which many users do not want on their server. A user must also choose the right image, prepare each model, and tell toolchest nothing about the GPU that Strata holds.

The work is tracked in issue #1046. Strata was first proposed in issue #494.

## Goals

- Run Strata as **managed instances**: toolchest pulls the official image, prepares the model, and starts and stops the container through the container engine's API, as it does for Basalt.
- **No internet for Strata.** The prepare step has no network. The running container is on a network without internet, where it reaches toolchest and other Strata containers. On a container install with Docker 28 or newer, and with rootless Podman, it does not reach the host either. With an older Docker, or on a host install with Docker, it can reach programs on the host that listen on every address. Toolchest does every download itself.
- Support **RTX 20 to 50** (driver 580 or newer), **RX 9000 / R9700** and **RX 7000**. Toolchest picks the image that fits the GPU. RTX 40 is the main target.
- **One instance serves one model**, on one GPU first. A later phase adds several GPUs for one instance.
- **Use the files the user has.** A GGUF that Strata recognises works without a second download. Strata's own `scan` decides, so toolchest has no copy of Strata's rules.
- **Get models** from a short list of builds that we tested, and from a Hugging Face search on the `strata` tag.
- **Turn the draft model on.** Strata's offline prepare step leaves it out without a warning. On asmodean that cost a quarter of the speed for prose and almost half for code. Toolchest always passes it, or says that there is none.
- **Share the GPU** as Radiance and Basalt do: a running instance holds its GPU, idle stop frees it, and a request starts it again. Lock, eviction and "take turns" work the same.
- **Route requests by model name** for `/v1/chat/completions`, `/v1/completions`, `/v1/responses` and `/v1/messages`. The models are in `/v1/models`, and the timings are in Live Performance.
- **Image input and parallel requests** as normal settings.
- **Update and roll back.** Toolchest offers every new version that Strata publishes, and marks the one that this toolchest release was tested with.
- **Benchmark** Strata models with Quick Benchmark and benchmark jobs.
- Support **container installs and host installs** of toolchest.
- Hide everything behind a **"Strata (experimental)"** switch in Settings, off by default.

## Non-goals

- Forks of Strata. UnbiasedStrata has no image and runs on NVIDIA only. PolyStrata publishes no image. strata-slim stopped at 0.2.17.
- Building or publishing our own Strata image. The image field accepts another image, but toolchest offers only the official ones.
- Older NVIDIA cards (GTX 10, P100, V100, or a driver older than 580), Strix Halo, Radeon graphics inside a CPU, Intel Arc and Apple.
- Strata's web page, monitor, tuner, MCP tools, image generation and its own update command.
- Strata's `launch` command. Toolchest uses `setup.py`, `scan` and `serve`.
- Several models in one instance. A Strata server holds one model.
- Two instances on one GPU, or anything else on a GPU that a running instance holds.
- Autoconfigure, Autotune and a VRAM estimate for Strata models. Strata places the model itself.
- Downloads with a Hugging Face `.safetensors` source, which need a conversion.
- Keeping a Strata container running while toolchest restarts.

## Users & primary flow

The user runs toolchest on a Linux host with a supported GPU and serves models to their own clients.

1. The user allows llama-toolchest to start containers. This is the same question and the same access that Radiance, ACE Music and Basalt use.
2. In Settings, the user turns on **Strata (experimental)**.
3. On the Server page, in the **Strata** tab, the user selects **Get Strata**. Toolchest pulls the image, and then checks which files of the library Strata can run.
4. On the Download Models page, in the **Strata** tab, the user downloads a tested build, or finds one with the search. A user who already has a GGUF that Strata knows skips this step.
5. On the Server page, in the **Strata** tab, the user adds an instance: a name, a free GPU, the model and the context. The dialog shows what Strata says about the file: the build, missing files with a Download button, and the disk space for prepared files.
6. Save prepares the model without a network, and shows the progress. A problem is shown in Strata's own words, and nothing is stored.
7. The user starts the instance. Toolchest unloads idle llama.cpp models from that GPU and starts the container. The model loads in half a minute to a minute, and the page shows the log.
8. Clients send requests with the model's name to toolchest's usual API.
9. After the idle time, toolchest stops the instance. The next request starts it again and waits for the load.
10. When Strata publishes a new version, the user selects Update. If it is worse, Roll back returns to the previous image.

## Constraints

- **Go, no new dependencies.** Containers go through `internal/containerapi` and `internal/containerrun`.
- **Official images, pinned.** `ghcr.io/niko1221/strata:<version>-<flavor>`, with flavor `cuda13` (RTX 20 to 50), `rocm-gfx120x` (RX 9000, R9700) or `rocm-gfx110x` (RX 7000). The first tested version is 0.2.44. The R9700 image is 6.6 GB on disk.
- **Release pace.** Strata published 14 releases from 14 to 25 December 2026. Each version of an image must prepare the model again, which took about 30 s for files that were already prepared.
- **What the default start does.** The image's entrypoint runs `strata launch`, which can replace engines and download models. `STRATA_NO_AUTO_UPDATE=1` stops only a part of that. So toolchest never uses the entrypoint.
- **Prepare.** `setup.py --yes --no-start` in the image, with `STRATA_CONTROL_INSTALL=1`, checks the files, writes the prepared files and writes the run config. It needs no network. It plans for the card that it sees, so an NVIDIA card must be in its container. On NVIDIA it counts only the memory that is free at that moment, so toolchest makes it see the total (Phase 05). This was tested with 0.2.44. The variable is an internal one of Strata, so every new version is checked before toolchest names it as tested.
- **Disk space.** For Qwen4-35B-A3B UD-Q4_K_XL (36 GB), the prepared files take 24 GB more. `scan` gives the sizes before the prepare step. Strata's own `.strata` builds need less, but not nothing: 6 GB for Compact, although `scan` names none. They also need the four files of the `tokenizer` folder of their repository, and `scan` does not say when these are missing.
- **Serve.** `strata serve --profile <run config> --host 0.0.0.0 --offline` downloads nothing. It answers `/health` only when the model is loaded. It reads the key from `STRATA_API_KEY`.
- **Container limits.** Tested on asmodean with rootless Podman: user 1000, read-only root, all capabilities dropped, `no-new-privileges`, a process limit of 2048, `/tmp` and `/run` as tmpfs, 2 GB of shared memory, unlimited memlock, model files and prepared files read-only.
- **Network.** An internal network blocks the internet. Docker gives the host an address on it, except in the gateway mode `isolated` of Docker 28 and newer (Phase 03). A toolchest container that joins it keeps its own internet access. On rootless Podman, a published port works on such a network. Docker does not publish ports there, so a host install on Docker uses the container's address (Phase 14).
- **NVIDIA.** The first tests ran on Radeon. Phase 01 repeated them with the `cuda13` image on a rented RTX 4090 and an RTX PRO 6000 Blackwell, before other work started. The results are in `field-test.md`.
- **RTX 40.** No machine of ours has such a card. On the rented RTX 4090, Strata wrote 1.5 times as fast as llama.cpp with the same file, and read a 38K prompt 1.2 times as fast. Open Strata reports describe Qwen4 that stalls or crashes on an RTX 4090 with prompts above 220K tokens (its issue 11872, on Windows). A second rented card did not show this on Linux.
- **JSON output.** Strata checks structured output after it wrote it, and does not force the grammar while it writes. The docs say so.
- **Repository rules.** Each phase is one branch and one pull request. A phase that changes what a user sees updates its docs page in the same pull request.

## Success criteria

- An instance on an RTX A4000, an RTX 5080 and an R9700 serves Qwen4-35B-A3B through toolchest's `/v1/chat/completions` and `/v1/messages`, and its timings show in Live Performance.
- On a rented RTX 4090, the test script passes: prepare, start, chat, a tool call, an image, a 100K prompt, a clean stop, and a speed comparison with llama.cpp.
- From inside a running Strata container, `github.com`, `huggingface.co` and the local network cannot be reached, on Docker and on Podman.
- The engine files in the container have the same checksums after a run as in the image.
- A new instance of a build with a draft model starts with it on, and the instance's row says so.
- A GGUF in the library that Strata recognises runs without a download. A file that Strata does not run is refused with the reason, before anything is stored.
- A missing companion file is named with its size and can be downloaded from the dialog.
- A llama.cpp model, a generation backend, a fork, a Radiance instance and a Basalt instance are refused on the held GPU, and allowed again after the stop.
- With idle stop on, the GPU is empty after the idle time, and the next request is answered after a new start.
- An image can be updated and rolled back in the UI. The new image is pulled and the model prepared with it before the old container stops.
- Every build in the tested list has started on our hardware through toolchest and answered a chat request.
- An instance on two GPUs starts and answers on compute2 and on asmodean.
- A benchmark job compares Strata and llama.cpp on the same model.
- A host install starts an instance, answers a chat request and stops cleanly.
- On a machine without a supported GPU, no Strata tab or menu entry is visible. The switch is visible only when it is on already, so that the user can turn it off.
- Radiance, Basalt and ACE Music tests still pass, and their containers have the same specification as before.

## Decisions

Asked in the interview:

- **GPUs** → RTX 40 is the main reason for Strata, because the other modern cards have a fast engine already. Other GPUs are supported too.
- **Other GPUs** → RX 9000 and RX 7000. RX 7000 is marked as not tested until someone with such a card has tried it.
- **RTX 40 test** → Rent an RTX 4090 for a short test, with a script from this plan.
- **Models** → A tested list, the user's own files, and a Hugging Face search.
- **GPUs per instance** → One first. A later phase of this plan adds several.
- **Updates** → Offer every new version, as with Basalt.
- **Extras** → Benchmarks and host installs. Strata's own tuner is left out.
- **Programs of the host** (asked in Phase 03) → Blocked too, where Docker can do it.

Set by this plan, not asked:

- **Which Strata** → Upstream's official images, not a fork and not our own build.
- **Default state** → Off, and marked experimental, as Basalt started.
- **Tested version** → Toolchest marks the version that it was tested with in the list of versions. A new instance starts with that one.
- **Settings** → A few fields, plus a text box for extra engine arguments and `STRATA_*` variables. Toolchest refuses the ones that it sets itself or that would turn downloads on.
- **Who decides about files** → `strata scan`, in the image that will run the model.
- **Prepared files** → Kept in `<models>/strata/prepared/`, once per model build, and shared by the instances that use it. They are deleted with the last instance that uses them. Two installs of toolchest that both use Strata need a models folder each, because one does not know the instances of the other. The dialog shows the size. A finished folder is never written again. When a new version of Strata needs other files, it gets a folder of its own, so a running instance is never disturbed.
- **Changes to a running instance** → Name for clients, auto-start, idle stop and lock change at once, without a restart. Every other change restarts the instance, after a question.
- **Model list** → A running instance's model is listed, and so is that of an instance that idle stop has stopped. An instance that the user stopped is not listed.
- **Model name** → Toolchest routes by the name of the instance's model. Strata itself answers to any name.
