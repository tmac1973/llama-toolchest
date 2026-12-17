# ACE Music service image (ROCm)

This image runs the [ACE Music](https://acemusic.ai) v1 Flash service
(`acemusic serve`) on an AMD GPU. llama-toolchest uses it as a music generation
backend (issue #906). The image holds the service and its Python environment
(CPython 3.14 with the ROCm build of vLLM and PyTorch), but no model weights.

The code in the image is Apache-2.0. The model weights use the ACE Music v1 Flash
Community License, so read it before you offer music generation to other people.

## Build

```sh
docker build -t acemusic-rocm:v0.1.2 containers/acemusic
```

`ACEMUSIC_REF` (build arg) picks the ACE Music git tag. The
`acemusic-image` workflow builds the same image in GitHub Actions and pushes
it to `ghcr.io/tmac1973/acemusic-rocm:<tag>`.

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

The web page and the `/api/sessions` API are on the published port.
