#!/bin/sh
# Start the ACE Music service in the container.
#
# The service listens on 127.0.0.1 only. socat forwards ACEMUSIC_LISTEN_PORT
# (default 8080, on all interfaces) to it, so a published container port works.
#
# Fixed choices (see issue #906):
#   - No staged mode: --backend pytorch --lm-backend vllm with
#     ACEMUSIC_AUTO_CONFIG=0. Staged mode leaves vLLM EngineCore processes behind.
#   - MIOPEN_DEBUG_CONV_GEMM=0 (set in the image): on gfx1201 the decoder's
#     output conv asks MIOpen's GEMM solver for a 12.25 GiB workspace.
# Extra arguments go to `acemusic serve`, e.g. --gpu-memory-utilization 0.3.
set -eu

listen_port="${ACEMUSIC_LISTEN_PORT:-8080}"
service_port=23765

mkdir -p "$HOME" /data/out

socat "TCP-LISTEN:${listen_port},fork,reuseaddr" "TCP:127.0.0.1:${service_port}" &

exec acemusic serve \
    --models /models \
    --out /data/out \
    --port "$service_port" \
    --backend pytorch \
    --lm-backend vllm \
    "$@"
