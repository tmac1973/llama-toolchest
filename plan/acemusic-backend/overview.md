# ACE Music backend (issue #906) — Project Overview

## Problem

ACE Music v1 Flash makes songs with better audio quality than ACE-Step 1.5, which llama-toolchest runs through acestep.cpp (`KindAce`). It cannot be another `KindAce` set. It is a different model chain (a looped Qwen3.5-2B language model, a 2B DiT and an audio decoder, safetensors only) with its own runtime: a Rust service that drives Python workers, with vLLM for the language model and PyTorch for the audio.

Phase 1 of the issue (PR #923) built that runtime as a container image, `ghcr.io/tmac1973/acemusic-rocm:v0.1.2`. Stopping the container frees all of its VRAM, even in the middle of a song. This plan is the issue's phase 2: a generation backend kind whose process is that container, managed like ace-server and sd-server (reservation, Measure, queue, eviction).

## Goals

- A new set kind, `acemusic` (`generation.KindAceMusic`), with one catalog set: ACE Music v1 Flash.
- The set downloads the needed folders of the Hugging Face repo `ACE-Music/ACE-Music-V1-Flash` (`lm/`, `dit/`, `decoder/`, `config.json`; about 10 GB) at a pinned revision.
- A generation instance of that set runs as a container through `internal/containerapi`, on one AMD GPU. Start, stop, restart, logs, auto-start, KeepRunning, eviction and engine notes work as they do for the other generation instances.
- `POST /v1/music/jobs` with an ACE Music model runs the song through the service's `/api/sessions` API. Status, cancel, list and the audio download work as for ACE-Step jobs.
- Measure works for ACE Music instances, so the reservation fits the real peak.
- Both install modes work: host install (toolchest on the host) and container install (toolchest in a container, the ACE Music container next to it).
- The "ACE Music" attribution link to acemusic.ai, which the weights license requires, is on the set's catalog and set details, in the docs and in the README.

## Non-goals

- No NVIDIA or Apple GPUs. The image is ROCm only, and `containerapi` passes only ROCm devices. A non-AMD GPU is refused when the instance is saved.
- No ACE Music-only features: songs over the `/v1/music/jobs` limits, scores, retake, cover, pause. They are issue phase 4.
- No ACE-Step-compatible routes (`/release_task`, `/query_result`, `/v1/audio`) for ACE Music instances. They stay ACE-Step only (issue phase 4).
- No full docs page and Help section. They are issue phase 3; this plan adds only what each phase needs to keep the docs true.
- No image build in the app. The image comes from GHCR.
- No adopting a running container after a toolchest restart. ACE Music instances stop with toolchest, like every other generation instance.

## Users & primary flow

1. The admin opens **Models → Download Models** and downloads the ACE Music v1 Flash set (about 10 GB).
2. On the **Server** page, the admin adds a generation instance for that set on an AMD GPU. There is no build to choose; the instance shows the image instead.
3. On the first start, the app pulls the image (5.4 GB) and shows the progress in the instance's log. The service then loads (cold start about 140 s, warm about 50 s).
4. The admin presses **Measure**. The app makes a short song, records the peak and sets the reservation.
5. A client sends `POST /v1/music/jobs` with `"model": "acemusic-v1-flash"`. The job waits in the GPU queue, starts the instance if needed (evicting other work), runs the song and stores the audio.

## Constraints

- **The image's service binds 127.0.0.1 only.** The image's entrypoint forwards container port 8080 to it with `socat`. The app reaches port 8080 through a published host port (host install) or the container network (container install).
- **VRAM.** vLLM claims a fraction of the whole card at start (`--gpu-memory-utilization`) and refuses to start if less is free. The audio models are capped by `ACEMUSIC_AUDIO_VRAM_GIB`. Measured on a 16 GiB RX 9070 XT: 6.6 GiB idle, 9.6 GiB peak.
- **PIDs.** The processes that use the GPU are inside the container. In a container install the app cannot see them. Per-process VRAM reads do not apply; whole-GPU reads do.
- **RDNA4.** `MIOPEN_DEBUG_CONV_GEMM=0` and no staged mode, both already set by the image.
- **License.** The code is Apache-2.0. The weights license requires the "ACE Music" link to acemusic.ai where users create or play music and in the docs, and a separate written license for music services offered to others (section 4.3).
- **Test machines.** Local RX 9070 XT (host install; ask first, the desktop shares the GPU), asmodean (2× R9700, container install; ask first).
- **Repository rules.** Branches off `origin/main`, Conventional Commits with no attribution, docs in the same pull request.

## Success criteria

- The set downloads; an instance on an AMD GPU starts, runs a 3-minute song from `/v1/music/jobs` and passes Measure, in both install modes.
- A music job for an ACE-Step model still goes to ace-server, and one for ACE Music goes to ACE Music.
- Eviction stops an ACE Music instance to make room for other work, and its VRAM comes back. A job for a stopped instance starts it.
- Stopping the instance, deleting it, or stopping toolchest leaves no container running.
- Cancelling a running job stops the song in the service and frees the queue.
- Start without a container engine fails with a message that says how to give the app one (the same socket setting as Radiance).
- Go build, vet, tests and JS tests pass in CI.

## Phases

1. [Container runner](phase-01-container-runner.md): run a generation instance as a container behind the same interface as the process supervisor.
2. [Kind, catalog set and download](phase-02-kind-catalog-download.md).
3. [Launch](phase-03-launch.md): from a set and an instance to a running container, in both install modes.
4. [Music jobs and Measure](phase-04-jobs-and-measure.md).
5. [Field test](phase-05-field-test.md).

One pull request per phase.

## Decisions

- **Process** → a container, through `containerapi`, managed like the other generation backends (issue #906).
- **Image** → `ghcr.io/tmac1973/acemusic-rocm`, tag pinned in the app per release; the instance stores the image it runs.
- **Lifecycle** → stops with toolchest, no adoption: the same rule as the other generation instances, and a warm start is under a minute.
- **VRAM reads** → whole-GPU for Measure; while running, the reservation counts as the instance's use.
- **vLLM share** → a fixed amount in GiB (5 GiB: the 3.7 GB BF16 weights, a 512 MiB KV cache and working room), turned into `--gpu-memory-utilization` from the card's size at launch, so it is the same on a 16 GiB and a 32 GiB card. The audio models keep their 4 GiB cap. The reservation before Measure is 10 GiB.
