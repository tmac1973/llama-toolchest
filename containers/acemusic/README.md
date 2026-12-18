# ACE Music service images (ROCm and CUDA)

These images run the [ACE Music](https://acemusic.ai) v1 Flash service
(`acemusic serve`) on a GPU. llama-toolchest uses them as a music generation
backend (issue #906). Each image holds the service and its Python environment,
but no model weights:

- `acemusic-rocm` (`Dockerfile`), for AMD GPUs: CPython 3.14 with the ROCm
  build of vLLM and PyTorch.
- `acemusic-cuda` (`Dockerfile.cuda`), for NVIDIA GPUs: CPython 3.12 with
  vLLM and PyTorch from PyPI (CUDA 13), as the service's lock file has them.
  The host needs an NVIDIA driver for CUDA 13 (580 or later) and the NVIDIA
  Container Toolkit.

The code in the image is Apache-2.0. The model weights use the ACE Music v1 Flash
Community License, so read it before you offer music generation to other people.

## Build

```sh
docker build -t acemusic-rocm:v0.1.2 containers/acemusic
docker build -f containers/acemusic/Dockerfile.cuda -t acemusic-cuda:v0.1.2 containers/acemusic
```

`ACEMUSIC_REF` (build arg) picks the ACE Music git tag. The
`acemusic-image` workflow builds the same images in GitHub Actions and pushes
them to `ghcr.io/tmac1973/acemusic-rocm:<tag>` or
`ghcr.io/tmac1973/acemusic-cuda:<tag>` (its `variant` input).

## Run by hand

```sh
docker run -d --name acemusic \
  --device /dev/kfd --device /dev/dri \
  --group-add keep-groups \
  -e ROCR_VISIBLE_DEVICES=0 \
  -v /path/to/ACE-Music-V1-Flash:/models:ro \
  -v acemusic-data:/data \
  -p 127.0.0.1:23766:8080 \
  acemusic-rocm:v0.1.2 \
  --gpu-memory-utilization 0.3 --kv-cache-memory-bytes 536870912
```

- `/models` holds `lm/`, `dit/`, `decoder/` and `config.json` from the
  Hugging Face repo `ACE-Music/ACE-Music-V1-Flash`.
- `/data` keeps the songs (`/data/out`) and the Triton, AITER and MIOpen kernel
  caches (`/data/home`). Without it, every start compiles the kernels again.
- On Docker, use `--group-add video --group-add render` instead of
  `keep-groups`.
- Arguments after the image name go to `acemusic serve`.

On an NVIDIA GPU, give the container one GPU by its CDI name. The NVIDIA
Container Toolkit writes the CDI file (`sudo nvidia-ctk cdi generate
--output=/etc/cdi/nvidia.yaml`); `nvidia-ctk cdi list` shows the names.

```sh
docker run -d --name acemusic \
  --device nvidia.com/gpu=0 \
  -v /path/to/ACE-Music-V1-Flash:/models:ro \
  -v acemusic-data:/data \
  -p 127.0.0.1:23766:8080 \
  acemusic-cuda:v0.1.2 \
  --gpu-memory-utilization 0.3 --kv-cache-memory-bytes 536870912
```

Checked on an RTX A4000 (16 GB, driver 595.112.13, Docker 29 with the NVIDIA
Container Toolkit 1.20.2), with `--gpu-memory-utilization 0.334`, the
512 MiB KV cache and `ACEMUSIC_AUDIO_VRAM_GIB=4`: the first song was accepted
190 s after the start; a 30-second song then took 26 s; the card held 5.8 GiB
when idle and 8.3 GiB at most. With driver 550 (CUDA 12.4) the language model
does not start ("The NVIDIA driver on your system is too old").

The web page and the `/api/sessions` API are on the published port.
