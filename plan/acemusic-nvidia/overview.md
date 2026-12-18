# ACE Music on NVIDIA GPUs (issue #906, phase 4) — Project Overview

## Problem

ACE Music instances run only on AMD GPUs. The image (`ghcr.io/tmac1973/acemusic-rocm`) holds the ROCm build of vLLM and PyTorch, the container client passes only the ROCm devices (`/dev/kfd`, `/dev/dri`), and toolchest refuses an ACE Music instance on a machine with NVIDIA GPUs. NVIDIA is the service's main platform upstream, so this is the gap users are most likely to hit.

## Goals

- A CUDA image of the same service release, `ghcr.io/tmac1973/acemusic-cuda:v0.1.2`, built by the existing manual workflow.
- Toolchest picks the image from the machine's GPU vendor, and gives the container only the instance's NVIDIA GPU, through CDI.
- Everything that works on AMD works on NVIDIA: start, stop, Measure, reservation, eviction, cancel, songs up to 10 minutes, scores, covers, retakes and the ACE-Step routes.
- Docs and Help say what NVIDIA needs (the NVIDIA Container Toolkit and its CDI file) and give the measured figures.

## Non-goals

- Apple GPUs: the service uses MLX there, outside a container.
- One image for both vendors (about 25 GB).
- The INT8 or INT4 language models the service picks for small cards. The set downloads only `lm/` (BF16); the service then loads BF16, which fits a 16 GiB card. Smaller cards are out of scope.
- Docker's `--gpus` (the nvidia runtime) as a second way in.
- Podman with NVIDIA is supported by the same CDI request but not tested here (no machine).

## Users & primary flow

1. On a machine with NVIDIA GPUs and the NVIDIA Container Toolkit (with its CDI file), the admin downloads the ACE Music set and adds an instance on a GPU, as on AMD.
2. On the first start toolchest pulls `acemusic-cuda` and starts it with that GPU only.
3. Measure, jobs and everything else behave as on AMD.

## Constraints

- **CDI.** The engine needs the toolkit's CDI file (`/etc/cdi` or `/var/run/cdi`, from `nvidia-ctk cdi generate`). Docker 25 and later read it; compute2 (Docker 29.9, toolkit 1.20.2) has it. Without it the start fails, and the error must say how to make the file.
- **GPU numbers.** Toolchest numbers NVIDIA GPUs in PCI bus order (`CUDA_DEVICE_ORDER=PCI_BUS_ID`), the same as `nvidia-smi` and the CDI names `nvidia.com/gpu=<index>`.
- **Vendor.** Toolchest knows one GPU vendor per machine (`monitor.GPUVendor()`); a machine with both is not handled today and stays so.
- **Image size.** GHCR refuses layers over 10 GB; the CUDA environment is about 10 GB, so it is split over layers as the ROCm one is. The GitHub runner had 87 GB free for the ROCm build.
- **Test machine.** compute2: 3× RTX A4000 (15,352 MiB each), Docker, container install; generation instances live on GPU 2. Its toolchest container has no engine socket yet: the user runs `setup.sh` there and allows it to start containers before phase 03. Ask before every use of compute2; check that no other session is testing there.
- **Repository rules.** Branches off `origin/main`, Conventional Commits with no attribution, docs in the same pull request.

## Success criteria

- `acemusic-cuda:v0.1.2` is on GHCR and runs a song on an A4000 when started by hand with one CDI GPU.
- On compute2, an ACE Music instance on GPU 2 starts from toolchest, passes Measure, and runs a 3-minute and a 10-minute song, a cover and a retake; eviction and cancel work.
- On an AMD machine nothing changes (asmodean regression check).
- A machine without the CDI file gets an error that says how to create it.
- Go build, vet, tests and the strict docs build pass in CI.

## Phases

1. [CUDA image](phase-01-cuda-image.md).
2. [NVIDIA in toolchest](phase-02-toolchest-nvidia.md): image choice, CDI access, launch, docs.
3. [Field test on compute2](phase-03-field-test.md).

One pull request per phase.

## Decisions

- **Image** → a second Dockerfile in `containers/acemusic`, built by the same manual workflow with a choice of ROCm or CUDA, published as `ghcr.io/tmac1973/acemusic-cuda` (2026-12-18, user).
- **GPU access** → CDI device names, `nvidia.com/gpu=<index>`, the instance's GPU only; works on Docker 25+ and Podman with the toolkit's CDI file; tested on Docker (2026-12-18, user).
- **compute2** → the user runs `setup.sh` there to give the toolchest container the Docker socket, when phase 02 is ready (2026-12-18, user).
