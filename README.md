# Llama Toolchest

Click this screenshot to watch the explainer video:

[![Watch the video](https://img.youtube.com/vi/-HOuApAhLp4/maxresdefault.jpg)](https://youtu.be/-HOuApAhLp4)

A self-hosted web app for running local AI models on your own GPUs. Llama Toolchest sets up the inference engines, downloads their models, works out what fits in VRAM, and serves everything behind one OpenAI-compatible API. Some engines it compiles from source for your GPU; others it runs from ready-made container images.

It started as a front end for [llama.cpp](https://github.com/ggml-org/llama.cpp), and llama.cpp is still the default engine. Today it also runs:

- **Curated llama.cpp forks** that are much faster than upstream for the models they were tuned for.
- **[Radiance](https://git.radiance.stilldeadco.de/radiance/radiance-ro)**, an inference server for AMD GPUs with its own model format (experimental).
- **[Basalt](https://github.com/jesdga95/basalt)**, an inference server for NVIDIA Blackwell GPUs (RTX 50 series) with its own model format (experimental).
- **[Strata](https://github.com/Niko1221/Strata)**, an inference server for chosen models on NVIDIA RTX 20 to 50 and AMD RX 7000 and RX 9000 GPUs, and the fast engine for RTX 40 cards (experimental).
- **[stable-diffusion.cpp](https://github.com/leejet/stable-diffusion.cpp)** for image and video generation, image editing and upscaling.
- **[acestep.cpp](https://github.com/ServeurpersoCom/acestep.cpp)** for music.
- **[ACE Music](https://acemusic.ai)** v1 Flash for music on AMD and NVIDIA GPUs, run in a container and served through `/v1/music/jobs`.
- **[audio.cpp](https://github.com/0xShug0/audio.cpp)** for sound effects with Stable Audio 3 Small-SFX (Powered by Stability AI) and MOSS-SoundEffect v2, served through `/v1/sound/jobs`.
- **[trellis.cpp](https://github.com/pwilkin/trellis.cpp)** for textured 3D models made from a picture with TRELLIS.2, served through `/v1/3d/jobs`.
- **[skin-tokens.cpp](https://github.com/localai-org/skin-tokens.cpp)** for giving 3D models a skeleton with SkinTokens, so that they can be animated, served through `/v1/3d/rig/jobs`.
- **External endpoints**: any OpenAI-compatible server you run yourself, routed through the same address and API key.

The engines share the GPUs. Toolchest decides what can load, what has to make room, and which card each one runs on.

**Documentation:** https://tmac1973.github.io/llama-toolchest/

**Linux and macOS.** On Linux it supports NVIDIA CUDA, AMD ROCm, Vulkan (host install only) and CPU backends, with Docker and Podman on all major distributions. On Apple Silicon Macs it runs natively with Metal — see [macOS](#macos).

## Features

### Engines

- **llama.cpp builds** — Compile llama.cpp with CUDA / ROCm / Vulkan / Metal / CPU backends. Toggleable build options, real-time SSE log streaming. Keep several builds on disk and switch between them. AMD users can also build [llama.cpp with RDNA boosts](#llamacpp-with-rdna-boosts).
- **Multi-model loading** — Run multiple models simultaneously via llama.cpp's router. Per-model isolated subprocess, eviction by count or by VRAM.
- **Curated llama.cpp forks (experimental)** — Build and run hand-picked forks of llama.cpp for the models each is tuned for, next to the normal router. [Avalon](https://github.com/freriadoc/Avalon) runs Qwen3.8-Flash-Next on a single RDNA3 card, and [llamAmpere](https://github.com/JakeATX/llamAmpere) runs Qwen3.8 27B, Inkling 2 Mini and Qwen4-35B-A3B on RTX 30-series cards. See [llama.cpp forks](#llamacpp-forks-experimental).
- **Radiance (experimental)** — On AMD GPUs, run Radiance instances in their own containers on whole GPUs, with a search of Hugging Face for `.rad` models that opens with those of Radiance's author. On one R9700 it generated text 3 to 8 times faster than llama.cpp on Inkling 2 Mini. See [Radiance](https://tmac1973.github.io/llama-toolchest/guides/radiance/) in the docs.
- **Basalt (experimental)** — On NVIDIA Blackwell GPUs, run Basalt instances in their own containers, with tested models and a Hugging Face search. It runs mixture-of-experts models that are larger than the GPU's memory: on a 16 GB RTX 5080, Qwen4-35B-A3B answers a chat at about 290 tokens per second. See [Basalt](https://tmac1973.github.io/llama-toolchest/guides/basalt/) in the docs.
- **Strata (experimental)** — Run Strata instances in their own containers without internet access, with the GGUF files you already have. Strata itself says which of them it can run. On an RTX 4090 it wrote about 1.5 times as fast as llama.cpp with the same Qwen4-35B-A3B file. See [Strata](https://tmac1973.github.io/llama-toolchest/guides/strata/) in the docs.
- **Image, video, music, sound and 3D generation** — Run stable-diffusion.cpp, acestep.cpp, audio.cpp, trellis.cpp, skin-tokens.cpp and ACE Music next to your LLMs, with one-click model sets from a tested catalog, VRAM reservations measured on your own card, and OpenAI-style image, image edit, video, video upscale, music, sound and 3D endpoints. Every set has a *Details* view that shows its files, each setting with the reason for it, and the exact command it runs. You can copy any set into a custom set to use your own files, quants or fine-tunes. See [Image, video and music](https://tmac1973.github.io/llama-toolchest/guides/generation/) in the docs.
- **External endpoints** — Route chosen model names to another OpenAI-compatible server. Clients keep one address and one API key, and the endpoint's models show in `/v1/models` next to the local ones.
- **Shared GPUs** — LLMs, generation backends, forks, Radiance, Basalt and Strata take turns on the same cards. A per-GPU memory margin, measured reservations and an allocation map show what fits where. See [How toolchest shares a GPU](https://tmac1973.github.io/llama-toolchest/gpu/).

### Models

- **Model management** — Download GGUF models from Hugging Face or ModelScope, upload model files from the browser, scan existing files, configure per-model parameters. Each engine has its own tab on the Models and Server pages.
- **Per-model config** — Context size, KV cache quant, GPU layers, tensor split, flash attention, sampling, a default system prompt, aliases, and speculative-decoding draft model.
- **Autoconfigure and Autotune** — Autoconfigure picks a context, KV cache and layout that fits your GPUs for the context size you ask for. Autotune tries settings on the real hardware and keeps the fastest.
- **Sampling presets** — Fetched automatically at download time from the GGUF file's embedded defaults (`general.sampling.*`), the Unsloth docs (thinking / non-thinking / coding variants), and the base model's `generation_config.json`, and offered as one-click presets in the config UI.
- **Vision / multimodal** — Auto-detect and pair `mmproj` files. Send images via the OpenAI chat API (requires OpenSSL build).
- **Speech** — Text-to-speech models such as Qwen3-TTS and Kokoro, served at `/tts` with a default voice and language per model.
- **Embedding and reranking models** — Curated one-click downloads (nomic-embed, bge, mxbai-embed, snowflake-arctic-embed) with automatic `--embeddings` injection.
- **Speculative decoding** — Pair a small draft model with a large model; draft picker auto-filters by architecture.
- **Capability detection** — Tool calling, vision, audio input, speech output and reasoning-mode detection from GGUF metadata, surfaced as badges and via the `capabilities` block on `/api/service/loaded-models` (single-round-trip auto-discovery).
- **VRAM estimation** — Architecture-aware estimates from GGUF metadata, accounting for KV cache size and quantization.
- **Measured memory** — What llama.cpp really allocated on the last load — weights, KV cache and working buffers, per GPU — read from its own buffer report and shown beside the estimate in the Available Models tooltip. Needs *Model loading detail* 4 in Settings.

### Serving and testing

- **OpenAI-compatible API** — Chat completions (streaming, tool calling, JSON schema), completions, embeddings, reranking, images, video, music, sound effects, 3D models, rigging and speech, model listing. Every engine answers on the same address. Optional Bearer auth.
- **Coding agent configs** — Ready-made config files for opencode, Kilo Code, pi, Goose and Crush, listing the models the server is serving with each one's context and capabilities (Server tab → API Endpoint → *Agent Configs*). See [Coding agents](#coding-agents).
- **Live traffic and performance** — Watch proxied requests and their rendered prompts as they arrive, and see speed and prompt-cache hits for every running engine.
- **Benchmarks** — Batch jobs sweeping models × builds × presets × any model parameter, with results compared across runs and exported to CSV/JSON. Each cell also records the memory its load actually used, so a sweep shows what a setting costs in VRAM as well as what it buys in speed — as a column, a visualization metric, and export columns. Jobs can also measure fork instances, and Radiance, Basalt and Strata models.
- **Built-in chat UI** — llama.cpp's native chat interface with a model-selector dropdown.
- **Phone-friendly UI** — On a phone the app opens to a home screen with status and full-screen sections.
- **Agent CLI** — Lightweight terminal chat client (`cmd/agent`) with optional filesystem tool use.

## Installation

### Quick start

```bash
git clone https://github.com/tmac1973/llama-toolchest.git
cd llama-toolchest
./setup.sh install              # default: container install
# or, for a containerless install on the host:
./setup.sh install --host
```

The setup script detects your GPU and container runtime, installs missing prerequisites, shows a summary, then builds and starts. The management UI is at `http://localhost:3000`.

### macOS

On an Apple Silicon Mac the same `./setup.sh install` runs a macOS setup: it checks for the Xcode Command Line Tools and Homebrew, offers to `brew install cmake ninja`, installs the latest release in `~/.local/bin`, and runs it as a launchd agent that starts at login. There are no containers or install modes on a Mac. `./setup.sh up`, `down`, `restart`, `logs`, `status` and `uninstall` manage it.

Chat, image and music models run on the GPU with Metal; the curated llama.cpp forks, the engines that run in containers (Radiance, Basalt, Strata and ACE Music) and the secure (Caddy) install are Linux only. Working macOS support starts with release 2.63.0. See [macOS](https://tmac1973.github.io/llama-toolchest/macos/) in the docs for details, a manual install and how memory works on a Mac.

### Install modes

| Mode | When to use | What it does |
|------|-------------|--------------|
| `--container` (default) | Most users — keeps GPU SDKs and the build toolchain isolated from the host. | Builds a Docker/Podman image and runs llama-toolchest inside it. The image installs the released `.deb`/`.rpm`, so the binary inside is byte-identical to a host install. |
| `--host` (default: `--from-package`) | You already have a working GPU driver and want a leaner setup, faster startup, or Vulkan support. | Downloads the latest released `.deb`/`.rpm` for your distro from the GitHub release, verifies its checksum, and installs via `dnf`/`apt`. Writes a config, registers a systemd user unit, and (optionally) enables the service. |
| `--host --from-source` | You're testing uncommitted changes from the source tree. | Builds the binary via `go build` and drops it in `~/.local/bin/llama-toolchest`. Otherwise the same flow. |

Host mode is managed via `systemctl --user start|stop|status llama-toolchest` (user install) or `sudo systemctl ...` (system install). `./setup.sh up`, `down` and `logs` work for both modes; `enable`, `disable`, `quick` and `rebuild` are for container installs only.

### Backend SDK selection (host mode)

By default `--host` auto-detects your primary GPU and asks whether to also install the Vulkan SDK as a portable fallback. To pick explicitly — including stacking multiple SDKs in one install — pass any combination of `--cuda`, `--rocm`, `--vulkan`. Each implies `--host`.

The similarly named `--rocm-next` and `--rocm-image` are different: they choose which ROCm *container* to build and do **not** imply `--host`. See [GPU Backend Notes → ROCm](#choosing-a-rocm-version-container-mode).

```bash
./setup.sh install --rocm --vulkan    # AMD GPU + Vulkan as a fallback
./setup.sh install --vulkan           # Vulkan-only (cross-vendor)
./setup.sh install --cuda             # NVIDIA only, skip the Vulkan prompt
```

For multi-GPU SDK installs, prefer the additive flags over `GPU=`.

### Switching modes

`./setup.sh migrate` moves your model registry, per-model configs, benchmarks, and main settings between sides:

```bash
./setup.sh migrate --to-host         # container → host
./setup.sh migrate --to-container    # host → container
```

Migration refuses to run if the destination side is already populated — uninstall the unwanted side first (`./setup.sh uninstall` or `./setup.sh uninstall --host`). An uninstall keeps your settings and models, so what it leaves behind can also stop a migration; the script then names the file or volume to remove. The source's snapshot is kept at `~/llt-migrate-<timestamp>` as a safety net.

Fork, Radiance, Basalt, Strata and generation instances don't move, and neither do the eviction settings or the switches that turn those engines on (except the one for generation backends). Set these up again on the new side.

`builds.json` is wiped during migration: engines built in the container don't run on the host (different glibc/CUDA/ROCm runtime) and vice versa. Open the **Builds** page after migration and rebuild.

### Uninstalling

`./setup.sh uninstall` removes the program and keeps your settings, downloaded models and llama.cpp builds, also with `--yes`. For a container install they stay in the data volume, and the script prints the command that removes it. For a host install (`--host`) the script asks whether to delete the settings and data folders too; the default answer is no, and it then prints the command to delete them by hand. See [Uninstall](https://tmac1973.github.io/llama-toolchest/manual-install/#uninstall) in the docs for where the folders are.

### Setup script reference

```
./setup.sh <command>

Lifecycle:
  install     Detect environment, install prerequisites, build & start
  uninstall   Stop, disable auto-start, remove container + image (or host package).
              Keeps settings, models and builds
  migrate     Move state between container and host installs
              (--to-host or --to-container required)
  quick       Container only: pull the latest released package and reinstall
              it inside the existing image (reuses cached GPU SDK / base layers).
              If the release changes the image itself, offers a full rebuild
  rebuild     Container only: full rebuild with no cache, then start

Runtime:
  up / down / logs           Start, stop, follow logs
  enable / disable           Container only: auto-start on boot

Info:
  status      Show detected environment and planned actions
  deps        Verify prerequisites and print install commands for anything missing
  detect      Print detected GPU backend (cuda/rocm/vulkan/cpu); for AMD also
              prints which ROCm container variant would be used
  help        Show full help
```

Override detection: `GPU=cpu ./setup.sh install`, `RUNTIME=podman ./setup.sh install`.

### Manual install

If you'd rather skip `setup.sh` and install the released `.deb`/`.rpm` packages by hand, see [docs/manual-install.md](docs/manual-install.md).

### Supported GPUs

| GPU | Backend | Build profiles | Notes |
|-----|---------|----------------|-------|
| NVIDIA (Maxwell+) | CUDA 12.8 | cuda, cpu, vulkan† | GTX 900 series and newer. Driver >= 570. |
| AMD | ROCm 7.2 (default), ROCm 10 ‡ | rocm, cpu, vulkan† | RDNA and newer. |
| Other (Intel Arc, etc.) | Vulkan† | vulkan, cpu | Cross-vendor; install with `./setup.sh install --vulkan`. |
| Apple Silicon (M1+) | Metal | metal, cpu | macOS only, native install. See [macOS](#macos). |
| None | CPU-only | cpu | No GPU required. |

† Vulkan is host-install only — see [GPU Backend Notes → Vulkan](#vulkan).

‡ ROCm 10 is available in both modes: container installs build on AMD's ROCm 10 image, host installs use AMD's ROCm 10.1 packages — see [GPU Backend Notes → ROCm](#rocm).

CUDA and ROCm provide native GPU compute for best performance; Vulkan is portable but typically slower than the vendor-specific backend on the same hardware.

### Supported distros

| Distro family | Package manager | Tested |
|---------------|-----------------|--------|
| Debian / Ubuntu | apt | Yes |
| Fedora / RHEL | dnf | Yes |
| Arch / CachyOS | pacman | Yes |
| openSUSE | zypper | Planned |

Both Docker and Podman (including rootless) are supported.

### First run

Open `http://localhost:3000`. On a phone, or in a narrow window, that page is a home screen of large section buttons; a wide window opens Server. [Getting started](https://tmac1973.github.io/llama-toolchest/getting-started/#first-steps) in the docs walks you from the first llama.cpp build to the first API request: build, download a model, enable it, Autoconfigure, start the server, and send a request to `http://localhost:3000/v1`.

## Configuration

The YAML config lives at `/data/config/llama-toolchest.yaml` (container) or `~/.config/llama-toolchest/llama-toolchest.yaml` (host user install). Most settings are also editable from the Settings page.

```yaml
listen_addr: ":3000"        # Management UI listen address
data_dir: "/data"           # Base directory for builds, models, config
models_dir: ""              # Optional override; empty → <data_dir>/models
llama_port: 8080            # Port for llama-server inference
external_url: ""            # Public URL for link generation (e.g. http://myserver:3000)
hf_token: ""                # HuggingFace token for gated downloads
api_key: ""                 # Bearer token for /v1 proxy (empty = no auth)
log_level: "info"           # debug also logs each web request; info logs 4xx, warn 5xx
active_build: ""            # Active llama.cpp build ID
models_max: 1               # Max simultaneously loaded models (0 = unlimited)
eviction: off               # What unloads when a model needs room: off (by count),
                            # llamacpp (the router, by VRAM; b11930+) or toolchest (by VRAM).
                            # llamacpp gives way to toolchest with generation backends, forks,
                            # Radiance, Basalt or Strata on
vram_margin_mib: 1024       # VRAM on each GPU not planned for models, in MiB (0 keeps nothing free)
vram_margin_by_gpu: {}      # Per-GPU margins by GPU index, e.g. {0: 1024} for the desktop GPU
auto_start: false           # Start the inference router when llama-toolchest starts
core_dumps: false           # Let an engine that crashes write a core dump (many GB, never deleted)
```

To persist models on the host filesystem (so they survive `docker volume rm`), set `LLAMA_TOOLCHEST_MODELS_DIR=/path/to/models` in `.env` before running `setup.sh`. Existing models in the volume won't be visible after switching — move them first.

`external_url` and `llama_port` can also be set from the environment (`LLAMA_TOOLCHEST_EXTERNAL_URL`, `LLAMA_TOOLCHEST_LLAMA_PORT`), which overrides the YAML — handy for container deploys that inject values via compose. A value set from the environment is used while the variable is set but never written to the YAML: saving Settings keeps the file's own value, and changing that setting on the Settings page saves the new value to the file, where it applies once the variable is removed. `LLAMA_TOOLCHEST_CHAT_PUBLIC_PORT` sets the port the dashboard's "Open Chat UI" link uses, when the chat UI is reached on another port than `llama_port`; `setup.sh` sets it for container installs.

### Securing with HTTPS + a login

By default the UI, management API, and inference ports are served over plain HTTP with no authentication. For deployments reachable beyond a trusted LAN, `./setup.sh install --secure` puts a [Caddy](https://caddyserver.com) reverse proxy in front for HTTPS (self-signed or Let's Encrypt) and a single admin login. It's interactive, or fully scriptable with flags. See **[docs/secure.md](docs/secure.md)**.

> ⚠️ The bundled Caddy config is a best-effort starting point, provided as-is — you are responsible for auditing it for your own threat model.

## Ports

| Port | Service |
|------|---------|
| 3000 | Management UI + OpenAI proxy (`/v1`) |
| 8080 | llama.cpp router + built-in chat UI |
| 8081–8088 | Generation backends and fork instances, one port each (a larger range is possible) |

In a [secure install](docs/secure.md), Caddy fronts these on `443` (UI/API/`/v1`) and `8080` (chat UI) with `80` redirecting to HTTPS, and the app itself is bound to loopback.

## GPU Backend Notes

### ROCm

`setup.sh` auto-detects the AMD GPU architecture and sets `HSA_OVERRIDE_GFX_VERSION` in `.env` when needed. Only required for older GPUs not natively supported by ROCm 7.2 (RDNA 1 → `10.1.0`, Vega → `9.0.0`).

#### Choosing a ROCm version (container mode)

Container installs offer two ROCm versions. An AMD install asks which, defaulting to whichever is already installed:

```bash
./setup.sh install                              # asks; stable on a fresh machine
./setup.sh install --rocm-next                  # experimental, latest known release
./setup.sh install --rocm-image 10.2.0-full     # experimental, pinned to a tag
```

`ROCM_VARIANT=stable|next` and `ROCM_BASE_IMAGE=<tag>` are the environment equivalents. The choice is stored in `.env`, so `rebuild`, `up` and `down` keep it without re-passing anything, and `./setup.sh detect` prints which one is in use.

| | Stable | Experimental |
|---|---|---|
| ROCm | 7.2.4 | 10.2.0 (any tag you name) |
| Base image | Fedora 45 + RPMs from `repo.radeon.com` | `rocm/dev-ubuntu-24.04` |
| Image size | 14.9 GB | 24.1 GB |
| Dockerfile | `Dockerfile.rocm` | `Dockerfile.rocm-next` |

**Why the experimental one exists.** `repo.radeon.com`'s `el9`, `el10`, `rhel9` and `rhel10` paths all stop at 7.2.4, as does the `amdgpu-install` route, so the Fedora image cannot reach anything newer. AMD now packages ROCm 10 in a separate repository (`stable.repo.amd.com`, used by [host installs](#rocm-on-a-host-install)); the container variant builds on AMD's own ROCm image instead, which also offers the 7.14.x line.

When you choose Experimental, `setup.sh` asks Docker Hub for the `-full` releases of [rocm/dev-ubuntu-24.04](https://hub.docker.com/r/rocm/dev-ubuntu-24.04/tags) and lists them newest first, marking the one your current build is on. Pressing Enter keeps that one. You can also type any other tag or a full image reference, and if Docker Hub can't be reached it simply asks for a tag by name. `10.2.0-full`, `10.1.0-full` and `7.14.1-full` are known to build here. The tag is checked before anything is downloaded, so a typo fails in about a second rather than part-way through a 20 GB pull.

**What it requires.** ROCm 10 supports RDNA 1 and newer plus the CDNA cards — it does **not** need RDNA 4. The host kernel it needs depends on your card, not on ROCm, because the container carries no kernel components: RDNA 4 wants 6.12, RDNA 3 6.0, RDNA 2 5.9, RDNA 1 5.3. `setup.sh` checks your card against both lists and warns without blocking.

**Is it faster?** On an RX 9070 XT, with the same llama.cpp and the same settings:

| workload | ROCm 7.2.4 | ROCm 10.0.0 |
|---|---|---|
| generation, no speculative decoding | 116.3 tok/s | 116.3 tok/s |
| MTP + n-gram assist, warm | 206.9 tok/s | **258.4 tok/s** |

So: nothing measurable for ordinary generation, and about 25% for speculative decoding once the n-gram assist has warmed up. Two caveats. The images use different compilers (gcc 15.3.1 on Fedora, 13.3.0 on Ubuntu), so this compares images rather than purely ROCm versions. And an n-gram assist gets faster the more it has seen of the text it is generating — the same measurement reads 87 tok/s cold and 207 warm — so any figure needs to say which it is.

**Switching means rebuilding llama.cpp.** A build is linked against the libraries of the image it was made in, so a build from one ROCm version may fail to load under the other. Nothing is deleted: the Builds page marks builds that cannot run in the current image and explains why, the Server tab refuses to select them, and switching back makes them work again. This is the same rule as the one under [Switching modes](#switching-modes) above, for the same reason: a `llama-server` is built for the place it will run.

#### ROCm on a host install

A host install on an AMD GPU asks which ROCm to set up, when AMD publishes ROCm 10.1 for your distro and GPU:

```
  1) Distro        Your distro's ROCm (7.1), or the one already installed (default)
  2) ROCm 10.1     AMD's ROCm 10.1 packages
  3) Both          Your distro's ROCm 7.1 and ROCm 10.1, side by side
```

`HOST_ROCM=distro|10|both` answers it for a scripted install. ROCm 10.1 comes from AMD's `stable.repo.amd.com`, installs into `/opt/rocm/core-10.1`, and only the package for your GPU is installed (`amdrocm-core-dev10.1-gfx1100`, say). It is offered on Ubuntu 22.04/24.04/26.04, Debian 12/13, RHEL-family 8–10 and Fedora 44+ (Fedora through AMD's RHEL 10 packages, which AMD does not publish for Fedora but which install and work there). **Both** is only offered when your distro's own ROCm is new enough to build llama.cpp with — Ubuntu 24.04 and Debian 13 ship 5.7, which isn't.

What can sit side by side:

| Combination | |
|---|---|
| Your distro's ROCm (in `/usr`) + ROCm 10.x | Supported. |
| Several ROCm 10.x releases | Supported. |
| AMD's own 7.2.4-or-older packages + ROCm 10.x | **Not supported by AMD.** ROCm 10 installs itself inside the older release and takes over parts of it. `setup.sh` refuses to add 10.1 here and explains how to fix it; a machine already in this state gets a warning. Builds still work (see below). |

#### Several ROCm installs

When a machine has more than one ROCm, the Builds page shows a **ROCm Install** picker on the build form, defaulting to the newest, and each build uses only the install it was given: its compiler, headers, libraries and CMake packages. The preview of effective CMake flags shows the extra flags this adds. Each build records which install it was built against (`rocm 10.1.0 @ /opt/rocm/core-10.1`), and the Builds page flags a build whose install has since been removed or upgraded. The same ref built against two installs gets two builds rather than a replace prompt.

A ROCm 10.x install is always built against this way, even on its own: its packages point `/usr/bin/hipconfig` at themselves, which otherwise sends the build to the wrong place. A single distro or 7.x install builds as it always has.

### CUDA

CUDA 12.8 requires NVIDIA driver >= 570. The CUDA build auto-detects GPU architecture at compile time — no manual target configuration needed.

Podman older than 5.4, such as the one in Ubuntu 24.04, needs an older CDI file format and `podman-compose` for a container install. `setup.sh` takes care of both; see [Podman with an NVIDIA GPU](https://tmac1973.github.io/llama-toolchest/getting-started/#podman-nvidia).

### Vulkan

Vulkan is **host-install only** — container mode would need GPU driver / ICD passthrough that this project doesn't manage. Use it as a portable fallback alongside CUDA or ROCm, or as the sole backend on hardware where the vendor SDK isn't a fit.

`./setup.sh install --vulkan` (or `--rocm --vulkan`) installs:

| Distro | Packages |
|--------|----------|
| Debian / Ubuntu | `glslc libvulkan-dev spirv-headers vulkan-tools` |
| Fedora / RHEL | `glslc vulkan-headers vulkan-loader-devel spirv-headers-devel vulkan-tools` |

`vulkan-tools` provides `vulkaninfo`, which the backend probe uses to enumerate hardware Vulkan devices. Toolchest also uses it to [start Vulkan builds on the right GPU](https://tmac1973.github.io/llama-toolchest/guides/builds/#vulkan-gpus) when there are several. The runtime loader (`libvulkan1` / `vulkan-loader`) is typically already installed by your GPU driver.

### Multi-GPU

Two modes:

- **Layer parallelism (default)** — Layers are split sequentially across GPUs. Best for most cases.
- **Tensor parallelism (experimental)** — Tensors are split across all GPUs simultaneously. More memory-efficient but needs fast interconnect (NVLink / PCIe 4.0+).

GPU selection: pick "All GPUs" (tensor mode), specific GPUs ("GPU 0", "GPUs 0–1"), or a custom tensor-split string like `1,1,0,0`.

**Tensor parallelism on CUDA — NCCL.** llama.cpp's `-sm tensor` path uses NCCL for the AllReduce that fires after attention and the FFN in every transformer block. NCCL is the optimized GPU-to-GPU collective communications library; without it the build silently falls back to a slower generic path. The CUDA container image installs `libnccl-dev` automatically, and `setup.sh install --cuda` does the same on host installs. On ROCm the counterpart is RCCL, off by default upstream — enable the **RCCL Collectives** build toggle (the ROCm image ships `rccl-devel`; host installs offer it as an optional extra, since it only matters for multi-GPU); without it the log shows `falling back to meta-backend butterfly` and every token pays for the slow path. At runtime, pair tensor parallelism with **Flash Attention on** and **KV cache at `f16`** (no quant) — those are hard constraints in the current implementation. Note that the per-tensor split requires the model's attention head count to divide cleanly by the number of GPUs, so 3-way splits crash on many architectures (most pick power-of-2 head counts). 2 or 4 GPUs split far more reliably.

## llama.cpp with RDNA boosts

[llama-cpp-rdna-boosts](https://github.com/stew675/llama-cpp-rdna-boosts) is a set of patches on upstream llama.cpp that speeds up AMD RDNA2, RDNA3 and RDNA4 GPUs across the board, not for one model in particular. It adds faster prefill and decode kernels, a BF16 KV cache with WMMA flash attention, adaptive MTP draft depth and a few other changes. Everything is on by default, so there are no extra launch options to set.

Llama Toolchest builds it as a llama.cpp build, ROCm only. On **Builds**, pick **llama.cpp + RDNA boosts** in the project picker and a ROCm profile, then a release. The release this toolchest version was tested with is marked *(tested)*; the newest release and the ten most recent ones are listed too (after the first build), marked *(untested)*. The build checks out the release's upstream base commit, applies the patches with `git am`, and fails unless the result is exactly the source tree the release publishes. It shows up as something like `rdna-b13383-r578-rocm` with an *RDNA boosts* badge.

From then on it's an ordinary build: choose it as the router's build on the Server tab, and point benchmarks, Autotune and Autoconfigure at it. Switching back is just choosing an upstream build again, and both can stay on disk. *Auto* never picks a patched build while an upstream one can run, so nothing changes until you choose it.

The catch is that the patches sit on an older upstream commit. The project moves to a new base about once a week, so it is usually a few days to a week behind. The toolchest treats the build as that base (`b13383` for r578), so it won't write launch options newer than the base, and new upstream options and model support only arrive when the patch set moves to a newer base.

On a Radeon AI PRO R9700 (gfx1201, ROCm 10.1), r206 against upstream `b11887` built with the same flags:

| Model | Prompt reading | Generation |
| --- | --- | --- |
| gemma-4-12b Q6_K_XL (dense) | +16% to +55% | about the same |
| Qwen3.6-35B-A3B Q4_K_XL (MoE) | +4% to +21% | +20% to +25% |
| Qwen3.6-35B-A3B with MTP drafting | +23% to +56% | +36% to +44% |

The biggest prompt gains are on long prompts (24K tokens). Memory use was within 0.2 GiB of upstream, so Autoconfigure's plans hold for patched builds.

## llama.cpp forks (experimental)

Some llama.cpp forks are much faster than upstream for particular models. Llama Toolchest can build a short, curated list of them and run each as a **fork instance**: its own `llama-server`, serving one of the model sets the fork was made for, on one whole GPU (or two, for forks that can split a model), next to the normal router and any generation backends. The list lives in the source (`internal/forks`). The forks move too fast to pin, so each one builds its newest code (Avalon its latest commit, llamAmpere its newest release); the model files are pinned to a revision of their Hugging Face repo.

There are two forks right now.

[Avalon](https://github.com/freriadoc/Avalon) runs Qwen3.8-Flash-Next (a 125B MoE, about 90 GiB) on one RDNA3 GPU, keeping the dense weights, the KV cache and a cache of the busiest experts in VRAM and the rest of the experts in system RAM. Its author reports around 90 tokens/s on an RX 7900 XT. It wants 32 GB or more of RAM, a CPU with AVX2, and about 98 GB of disk for the model.

[llamAmpere](https://github.com/JakeATX/llamAmpere) is tuned for RTX 30-series cards (Ampere), anywhere from an 8 GB RTX 3060 Ti or 3070 up to a 24 GB 3090 or an RTX A4000. It ships its own compressed builds of Qwen3.8 27B, Inkling 2 Mini (including UkisAI's Swift fine-tune, which thinks in fewer tokens) and Qwen4-35B-A3B, plus a card preset for each memory size that picks the context, KV cache and drafter. On the smaller cards part of the model lives in system RAM, so your PCIe slot and memory speed matter there. The Qwen4 sets all lean on one 22 GB embedding table that llamAmpere streams from disk; toolchest downloads it once and shares it between them. There are also experimental looped Qwen3.8 27B files, which run the middle layers several times per token; they are slower, and nobody has shown them to be smarter yet. On one RTX A4000 it wrote 46 tokens/s on Qwen3.8 27B and 49 on Inkling 2 Mini after a 100K-token prompt, where stock llama.cpp managed 13.6 and 8.3 across two of the same cards. It can also run any chat model you have downloaded for the router, without the presets. Its speed comes partly from approximations (sparse attention over long prompts and a 4-bit KV cache), so treat it as a trade, not a free lunch.

To use it:

1. Turn on **llama.cpp forks (experimental)** in Settings. With eviction set to llama.cpp, toolchest then decides what to unload instead of the router, as it does with generation backends.
2. On **Builds**, pick the fork's project and build it for your GPU (Avalon: ROCm or CUDA; llamAmpere: CUDA). It builds Avalon's latest commit, or llamAmpere's newest release (you can also pick an older release); build again later to pick up new fixes.
3. On **Download Models**, open the *Model sets* tab with the **Forks** badge and download a model set. Downloads resume after a restart. You delete sets later from the fork's tab on **Models**.
4. On **Server**, under *llama.cpp forks*, add an instance: pick the fork, the model (one of its sets, or for llamAmpere a downloaded chat model), the GPU, and optionally extra arguments or environment variables. For sets with card presets, the dialog suggests the one that fits your GPU. It also warns if the machine looks too small; you can still start it.
5. Start it, then send requests to the normal API address with the instance name as `model`.

A few things to know:

- A fork instance takes its **whole GPU** while it runs. A start is refused if anything else is on that GPU, and the router can't load a model there while the fork runs. If you serve other models at the same time, keep them on the other cards with each model's GPU setting.
- Fork instances are not covered by Autotune or Autoconfigure; those drive the router. Benchmarks cover them with the speed presets. The fork's own options come from its recipe, which follows the fork author's recommended command.
- While a fork instance is loading (Avalon can take several minutes), requests for it get HTTP 503 with `Retry-After`. A stopped one gets 503 with a note to start it.
- The fork server's own GET endpoints (`/props`, `/slots`) aren't routed through the toolchest port; call the instance's port directly.
- Avalon is young and moving fast. Two known workarounds go in the instance's *Extra environment*: `GGML_CUDA_MOE_PIN=0` when the machine has less RAM than the model (the load can hang otherwise), and `GGML_CUDA_MOE_CACHE_MODE=off` on gfx1201 cards such as the Radeon AI PRO R9700, where the expert cache can hang on the first request.

## Architecture

A single Go binary serves the web UI and the `/v1` proxy, and supervises the engines: the llama-server router, fork instances, and the sd-server, ace-server and audiocpp_server generation backends run as subprocesses; Radiance, Basalt, Strata and ACE Music instances run in containers that toolchest starts through the container engine. Server-rendered HTML with [htmx](https://htmx.org/) and [Pico CSS](https://picocss.com/) — no JS build step.

```
cmd/
  llama-toolchest/   Server entry point
  agent/             Terminal chat client with tool use
internal/
  api/               HTTP handlers, SSE streaming, /v1 proxy
  autoconfig/        Autoconfigure: fit context, KV cache and layout to the GPUs
  autotune/          Autotune: measure settings, keep the fastest
  basalt/            Basalt instances: settings, container and image
  benchmark/         benchmark jobs, parameter sweeps, comparison
  builder/           build pipeline for llama.cpp, forks and generation backends (git, cmake, ninja)
  config/            YAML configuration
  endpoints/         external OpenAI-compatible endpoints
  forks/             curated llama.cpp forks: recipes, model sets, instances
  generation/        image, video, music, sound and 3D instances and jobs
  huggingface/       HF API client and model downloader
  modelscope/        ModelScope search and downloads
  models/            Registry, GGUF parser, VRAM estimation, preset INI
  monitor/           GPU/CPU/memory metrics (ROCm + NVIDIA)
  process/           llama-server router lifecycle
  radiance/          Radiance instances in their own containers
  strata/            Strata instances: settings, model files, preparation and container
web/                 Templates + static assets (htmx, Pico CSS)
docs/                Documentation site (Zensical, built with `make docs`)
scripts/             API smoke tests (test-api, test-embeddings, test-rerank, test-tools, etc.)
```

Container files: `Dockerfile.{cuda,rocm,rocm-next,cpu}`, `docker-compose.{cuda,rocm,rocm-next,cpu}.yml` plus overlays for secure installs, generation ports and access to the container engine, and `setup.sh`.

## Development

```bash
make dev          # go run with hot reload
make build        # compile bin/llama-toolchest + bin/agent
make run          # build and run
make agent        # compile just the agent CLI
make api-test     # run the Go tests of internal/api in parallel parts
```

### Agent CLI

```bash
agent                                 # connect to localhost:3000
agent -host 192.168.1.50              # remote server
agent -port 8080                      # custom port
agent -url http://gpu-box:3000/v1     # full endpoint URL
agent -model qwen3-32b                # target a specific model
agent -system "You are..."            # set a system prompt
agent -no-tools                       # plain chat (no filesystem tools)
agent -work-dir /path/to/project      # working dir for tools
LLAMA_API_KEY=sk-xxx agent            # authenticate
```

With `-port 443` the agent uses `https://`. It warns when it would send the API key over plain HTTP to another machine. Pass the API key through `LLAMA_API_KEY` rather than `-api-key`: a value on the command line shows in the process list (`ps`) and your shell history.

### Test scripts

All scripts include an interactive model picker; pass a model name to skip selection.

```bash
./scripts/test-api.sh           # API smoke test
./scripts/test-embeddings.sh    # embedding dimensions + cosine similarity
./scripts/test-rerank.sh        # reranker ranks the relevant document first
./scripts/test-info.sh          # /api/models/{id}/info + /api/ps
./scripts/test-structured.sh    # JSON schema + json_object output
./scripts/test-tools.sh         # tool / function calling
./scripts/test-vision.sh        # vision via URL or local image
```

## API

### OpenAI-compatible (`/v1/*`)

Each request goes to the engine that serves its model: the llama.cpp router, a fork, Radiance, Basalt or Strata instance, a generation backend or an external endpoint. The rest of this section is about models on the router. Per-model sampling defaults are injected for requests that don't specify them; user-defined model aliases work in the `model` field. Sampling precedence is: request parameters > per-model config > GGUF-embedded defaults (`general.sampling.*`, applied by llama-server itself) > llama.cpp built-ins.

A model can also have a saved **system prompt**, for fine-tunes whose model card asks for a fixed one. llama-server has no option for this, so the proxy adds it: as the first `system` message on `/v1/chat/completions`, as `system` on `/v1/messages`, and as `instructions` on `/v1/responses`. A request that already has a system (or developer) message keeps its own, and raw `/completion` prompts are never changed.

- `GET /v1/models` — list available models
- `GET /v1/models/{model}` — single model info
- `POST /v1/chat/completions` — streaming, tool calling, JSON schema / `json_object`
- `POST /v1/completions` — text completion
- `POST /v1/embeddings` — vector embeddings (auto-configured for `--embeddings` builds)
- `POST /v1/rerank` — score documents against a query with a reranking model (started with `--reranking`); also at the root, `POST /rerank`
- `GET /v1/realtime` — realtime voice sessions over WebSocket (OpenAI realtime protocol; llama.cpp v0.8.0 or newer). The model is loaded first, and generation jobs wait for an open session instead of unloading its model. Browser clients may send the API key as the `openai-insecure-api-key.<key>` subprotocol.
- `POST /tts` — text to speech with a TTS model (llama.cpp v0.8.0 or newer); JSON, or multipart with a `speaker_ref` file. At the root, as llama-server has it.

The image, video, music, sound and 3D routes are in [Using the API](https://tmac1973.github.io/llama-toolchest/api/) in the docs, and every field is in the API reference at `/docs/api` on your own server.

```bash
curl http://localhost:3000/v1/chat/completions \
  -H "Content-Type: application/json" \
  -d '{"model": "qwen35", "messages": [{"role": "user", "content": "Hello!"}]}'
```

When `api_key` is set, all `/v1/*`, `/tts` and `/rerank` requests, and the ACE-Step routes `/release_task` and `/query_result`, require `Authorization: Bearer <key>`. The management UI is unaffected.

### Coding agents

Terminal coding agents can use these models, but most only find a local server through a hand-edited config file that has to name every model, its context size and what it can do. **Server tab → API Endpoint → Agent Configs** generates those files from what the server is serving right now:

| Agent | File | Where it goes | How it's picked up |
|---|---|---|---|
| [opencode](https://opencode.ai) | `llama-toolchest.opencode.json` | `~/.config/opencode/` | `export OPENCODE_CONFIG=…` layers it over your own config |
| [Kilo Code](https://kilo.ai) | `kilo.json` | `~/.config/kilo/` | read on start (merge the `provider` block if you have a kilo.json) |
| [pi](https://github.com/earendil-works/pi) | `models.json` | `~/.pi/agent/` | read on start (merge the provider if you have a models.json) |
| [Goose](https://github.com/aaif-goose/goose) | `llama_toolchest.json` | `~/.config/goose/custom_providers/` | `goose session --provider llama_toolchest` |
| [Crush](https://github.com/charmbracelet/crush) | `llama-toolchest.crushrc` | `~/.config/crush/` | one `source` line in your `crushrc` |

Each file lists the models in the Available Models card, the loaded one first as the default, with:
- the context **one conversation** gets (a 32K context split across 2 parallel slots is 16K per conversation, which is what an agent has to compact against);
- a max output of a quarter of that, capped at 32K;
- tool, image and reasoning support.

The dialog shows the paths for Linux, macOS and Windows and the exact command for each agent. Its *Server URL* field sets the address the files use: change it if the agent runs on another machine. When an API key is set, the files read it from `LLAMA_TOOLCHEST_API_KEY` instead of containing it, so set that variable wherever the agent runs.

A file is a snapshot: **download it again after changing which models are served or their context size.** Each agent was tested making tool calls against llama-server through these files, with and without an API key (opencode 1.18, Kilo Code 7.8, pi 1.1, Goose 1.54, Crush 0.98).

### Management API

Routes under `/api/` cover builds, models, HuggingFace search & download, the inference service, settings, monitoring, and benchmarks. SSE endpoints stream build / download / log progress. Browse the routes in [`internal/api/server.go`](internal/api/server.go) — that's the source of truth.

A few useful ones:

- `GET /api/ps` — loaded models with status (Ollama-style)
- `GET /api/models/{id}/info` — enriched metadata with capabilities (tools, vision, audio, speech)
- `GET /api/models/{id}/vram-estimate` — VRAM estimate for a given config
- `GET /api/service/loaded-models` — models available to the router, each with a `capabilities` block (see below)
- `GET /api/monitor/stream` — GPU/CPU/memory metrics over SSE

#### Capability discovery (`capabilities`)

`GET /api/service/loaded-models` returns a top-level `schema_version` and folds a
`capabilities` object into every model entry, so a client can auto-configure
itself from a single round-trip — no per-model `/info` fan-out and no model-name
heuristics. The object is a stable contract: keys use explicit `null`/`false`
rather than being omitted, so "known absent" is distinguishable from "server too
old to report". `schema_version` is bumped only on breaking changes.

```jsonc
{
  "schema_version": 1,
  "running": true,
  "models": [
    {
      "id": "Qwen3-32B",
      "status": "loaded",
      "public_name": "unsloth-Qwen3-32B.Q8_K_XL",
      "registry_id": "unsloth--Qwen3-32B-GGUF--...",
      "capabilities": {
        "schema_version": 1,

        // context — compact requests on context_per_request, never context_length
        "context_size": 32768,          // served runtime n_ctx (0 → trained max)
        "context_length": 131072,       // model's trained max (informational)
        "parallel": 4,                  // conversations served at once
        "context_shared": false,        // true: the conversations share one pool of context_size
        "context_per_request": 8192,    // the most one conversation can use

        // modalities / tools
        "vision": false,
        "tools": true,
        "embedding": false,
        "chat": true,                   // false for a text-to-speech-only model
        "audio": false,                 // understands speech: transcription, voice chat
        "speech": false,                // makes speech: /tts, /v1/realtime
        "architecture": {               // as llama-server's /v1/models reports it
          "input_modalities": ["text"],  // plus "image", "audio"
          "output_modalities": ["text"]  // plus "audio"; ["audio"] for text-to-speech only
        },

        // reasoning / thinking — detected from the chat template
        "reasoning": {
          "supported": true,
          "default_enabled": true,
          "toggle": "chat_template_kwargs", // or "reasoning_effort" | "none"
          "kwarg": "enable_thinking",       // key when toggle == chat_template_kwargs, else ""
          "effort_levels": ["low", "medium", "xhigh"] // reasoning_effort values the template accepts, lowest
                                            // first; null until the model has been loaded on llama.cpp
                                            // v0.8.0 or newer, [] when it accepts none
        },

        // recommended sampling — per-model override wins, else the card
        // preset. source is where the card preset came from: "gguf"
        // (defaults embedded in the GGUF header — the common case),
        // "unsloth-docs", "generation_config.json", or "params".
        "sampling": {
          "source": "gguf",
          "source_url": null,
          "default": { "temperature": 0.6, "top_p": 0.95, "top_k": 20,
                       "min_p": null, "presence_penalty": null, "repeat_penalty": null },
          "presets": [ /* SamplingPreset list, verbatim */ ]
        },

        "max_output_tokens": null         // null = no server-imposed cap
      }
    }
  ]
}
```

`context_per_request` depends on how the model is set to serve conversations:

| Parallel Conversations | `parallel` | `context_shared` | `context_per_request` |
|---|---|---|---|
| blank (llama.cpp's default) | 4 | true | `context_size` |
| 1 | 1 | false | `context_size` |
| N ≥ 2 | N | false | `context_size` ÷ N |
| N ≥ 2, Shared Context on | N | true | the Max Context per Conversation, or `context_size` without one |

With a shared pool, `context_per_request` is what one conversation may
reach, not what is guaranteed: when several long conversations run at
once the pool can fill first.

The same `parallel`, `context_shared` and `context_per_request` values are
also added to the `config` map in `GET /api/models/{id}/info` (the
detailed per-model view), together with `context_pool`.
`GET /v1/models` and `GET /v1/models/{model}` report them too, in each
model's `meta` next to `context_size`.

## License

[GNU Affero General Public License v3.0](LICENSE)
