# ACE Music v1 Flash service for AMD GPUs (ROCm), issue #906.
#
# The image holds the `acemusic` Rust service and its Python environment
# (CPython 3.14, the ROCm vLLM wheel with its ROCm PyTorch). It holds no model
# weights: mount the downloaded model directory (lm/, dit/, decoder/,
# config.json) at /models. No system ROCm is needed; the PyTorch wheel brings
# its own ROCm SDK.
#
# Build:  docker build -t acemusic-rocm:v0.1.2 containers/acemusic
# Run:    see containers/acemusic/README.md

ARG ACEMUSIC_REF=v0.1.2

# --- Stage 1: the Rust service ---------------------------------------------
FROM docker.io/library/rust:1-trixie AS service
ARG ACEMUSIC_REF
RUN git clone --depth 1 --branch "${ACEMUSIC_REF}" \
        https://github.com/ACE-Music/ACE-Music-V1-Flash.git /src
WORKDIR /src
RUN cargo build --release --locked \
 && install -D target/release/acemusic /out/bin/acemusic \
 && rm -rf target .git \
 && mv /src /out/acemusic

# --- Stage 2: the Python environment ----------------------------------------
FROM docker.io/library/debian:trixie-slim AS env
# The vLLM ROCm wheel the release was checked with (docs/INSTALL.md).
ARG VLLM_VERSION=0.34.0rc1.dev1108+gf8b29fab4.rocm100
ARG VLLM_INDEX=https://wheels.vllm.ai/rocm/f8b29fab414884206460fe63b983ca34fc6e3e9b/rocm100/
# GPU types whose device wheels are removed: the datacenter Instinct cards
# (MI200, MI300, MI350), about 5 GB. Set it empty to keep them.
ARG DROP_GFX="gfx90a gfx942 gfx950"

RUN apt-get update \
 && apt-get install -y --no-install-recommends ca-certificates \
 && rm -rf /var/lib/apt/lists/*
# uv 0.14.0 and later refuse AMD's rocm-sdk-core wheel, because one of its
# commands is named amdclang++. Try the build before you raise this version.
COPY --from=ghcr.io/astral-sh/uv:0.13.17 /uv /usr/local/bin/uv
ENV UV_PYTHON_INSTALL_DIR=/opt/python \
    UV_LINK_MODE=copy \
    UV_NO_CACHE=1

COPY --from=service /out/acemusic /opt/acemusic
COPY shared-files.py /opt/acemusic-shared-files.py
WORKDIR /opt/acemusic
RUN uv venv --python 3.14 /opt/acemusic/.venv \
 && export VIRTUAL_ENV=/opt/acemusic/.venv \
 && uv pip install "vllm==${VLLM_VERSION}" --extra-index-url "${VLLM_INDEX}" \
 && uv sync --inexact --frozen \
 && if [ -n "${DROP_GFX}" ]; then \
        drop=""; for g in ${DROP_GFX}; do \
            drop="$drop rocm-sdk-device-${g} amd-torch-device-${g} amd-torchvision-device-${g}"; done; \
        .venv/bin/python /opt/acemusic-shared-files.py save $drop \
        && uv pip uninstall $drop \
        && .venv/bin/python /opt/acemusic-shared-files.py restore; \
    fi

# Split the environment over several layers: a registry layer must stay
# under 10 GB (GHCR's limit), and the whole environment is about 15 GB.
RUN set -e; sp=lib/python3.14/site-packages; \
    cd /opt/acemusic/.venv/$sp; \
    part() { n=$1; shift; d=/parts/$n/opt/acemusic/.venv/$sp; mkdir -p "$d"; mv "$@" "$d/"; }; \
    part 1 _rocm_sdk_libraries; \
    part 2 _rocm_sdk_core torch; \
    part 3 aiter aiter_meta flash_attn_2_cuda.*.so vllm triton

# --- Stage 3: runtime --------------------------------------------------------
FROM docker.io/library/debian:trixie-slim

# gcc + libc headers: Triton builds the language model's kernels at run time.
# socat: the service binds 127.0.0.1 only, so the entrypoint forwards the
# container port to it.
RUN apt-get update \
 && apt-get install -y --no-install-recommends ca-certificates gcc libc6-dev socat \
 && rm -rf /var/lib/apt/lists/*

COPY --from=env /opt/python /opt/python
COPY --from=env /parts/1/ /
COPY --from=env /parts/2/ /
COPY --from=env /parts/3/ /
COPY --from=env /opt/acemusic /opt/acemusic
COPY --from=service /out/bin/acemusic /opt/acemusic/.venv/bin/acemusic
COPY entrypoint.sh /usr/local/bin/acemusic-entrypoint

# HOME holds the Triton, AITER and MIOpen kernel caches: mount /data to keep
# them, or every container start compiles them again.
ENV ACEMUSIC_PYTHON=/opt/acemusic/.venv/bin/python \
    ACEMUSIC_AUTO_CONFIG=0 \
    ACEMUSIC_LOW_VRAM=1 \
    MIOPEN_DEBUG_CONV_GEMM=0 \
    HOME=/data/home \
    PATH=/opt/acemusic/.venv/bin:${PATH}

EXPOSE 8080
ENTRYPOINT ["/usr/local/bin/acemusic-entrypoint"]
