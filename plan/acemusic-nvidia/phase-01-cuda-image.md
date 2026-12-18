# Phase 01 — CUDA image

**Depends on:** nothing · **Enables:** Phases 02–03

## Goal

`ghcr.io/tmac1973/acemusic-cuda:v0.1.2`: the same service release as the ROCm image, with the CUDA builds of vLLM and PyTorch.

## Files touched

- `containers/acemusic/Dockerfile.cuda` — new.
- `.github/workflows/acemusic-image.yml` — a `variant` input (`rocm` or `cuda`).
- `containers/acemusic/README.md` — how to build and run each.
- `containers/acemusic/entrypoint.sh` — only if the CUDA image needs another start.

## Steps

1. **Dockerfile.cuda.** The same three stages as the ROCm Dockerfile: the Rust service from tag `v0.1.2`; the Python environment with `uv sync --frozen --extra pytorch --extra vllm` (the service's own Linux NVIDIA recipe, at the Python version its lock file wants); a `debian:trixie-slim` runtime with gcc, libc headers and socat. No system CUDA: the wheels bring their own CUDA libraries, and the host driver (595, CUDA 13.2 on compute2) is newer than they need.
2. **Layers.** Split the environment so each layer stays under GHCR's 10 GB limit (the NVIDIA libraries, torch, the rest).
3. **Workflow.** A `variant` input picks the Dockerfile and the image name; ROCm stays the default, so the existing runs do not change.
4. **Build and push** from the workflow. Record the size and the build time.
5. **Smoke test on compute2** (ask first): `docker run` the image by hand with `--device nvidia.com/gpu=2`, the model folder mounted, and make one 30-second song through the session API. Record the idle and peak memory with `nvidia-smi`, the cold and warm start times, and the song time.

## Done when

The image is on GHCR, and the smoke test made a song on GPU 2 of compute2 with only that GPU visible in the container.
