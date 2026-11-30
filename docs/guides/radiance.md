# Radiance (experimental)

[Radiance](https://codeberg.org/StillDeadcode/radiance) is an inference server for AMD GPUs. It has its own kernels for RDNA4 and RDNA3 cards and its own model format, `.rad`, and one Radiance server can serve several models at once, loading each one when a request names it. On one Radeon AI PRO R9700 it ran Inkling 2 Mini about 3 to 8 times faster at generation, and about 8 times faster at prompt reading, than llama.cpp did (measured on issue #746).

llama-toolchest is learning to run Radiance for you: in its own container, on whole GPUs, next to the router and the generation backends. This work comes in steps. Today the Radiance switch is in place, and later releases add the instances themselves. Until then, you can run Radiance yourself and route models to it as an [external endpoint](endpoints.md).

## Turn it on { #turn-on }

In Settings (`/settings`), turn on **Radiance (experimental)**. The switch shows only on machines that can run Radiance (see [Supported GPUs](#gpus)).

While the switch is on, toolchest treats Radiance like the generation backends and the llama.cpp forks: it runs servers that hold GPU memory the llama-server router cannot see. So with eviction set to llama.cpp, toolchest decides what to unload instead (see [Eviction](../gpu/eviction.md#modes)). That takes effect at the next server start.

## Give toolchest access to the container engine { #engine-access }

To start Radiance containers, toolchest needs the container engine's API socket: Docker's, or Podman's. On a container install, `setup.sh install` asks once, on machines with AMD GPUs:

> Let llama-toolchest start Radiance containers?

The answer is no unless you say yes. With yes, setup.sh finds the socket of the engine it uses, starts Podman's socket unit if it is not running, and adds `docker-compose.radiance.yml` to the compose files (or the same lines to the Quadlet unit). That file mounts the socket into the toolchest container at `/run/llama-toolchest/engine.sock`. The choice and the socket path are saved in `.env` as `LLAMA_TOOLCHEST_RADIANCE_SOCKET=1` and `LLAMA_TOOLCHEST_ENGINE_SOCKET_HOST`, so `rebuild` and `quick` keep it.

!!! warning "What the socket gives toolchest"
    Whoever controls the socket of a **rootful** engine (Docker as usually installed, or Podman run as root) controls the whole machine: they can start a container that mounts `/`. Saying yes there gives llama-toolchest root access to the host. With **rootless Podman**, the socket controls only your own user's containers, which is much safer. setup.sh says which kind your engine is before it asks.

The toolchest container also gets SELinux labels turned off (`label=disable`), because SELinux otherwise stops a container from connecting to the socket. The Radiance containers keep their labels.

| Engine | Socket | Kind |
|---|---|---|
| Podman as your user | `$XDG_RUNTIME_DIR/podman/podman.sock` (`systemctl --user enable --now podman.socket`) | rootless |
| Podman as root | `/run/podman/podman.sock` | rootful |
| Docker | `/var/run/docker.sock` | rootful |
| Rootless Docker | the path in `DOCKER_HOST` | rootless |

To decide without the question, pass `--radiance-socket` or `--no-radiance-socket` to `install`, `rebuild` or `quick`, or set `RADIANCE_SOCKET=1` or `0`. `./setup.sh install --no-radiance-socket` turns the access off again.

If you run compose yourself, add the file and name the socket:

```bash
LLAMA_TOOLCHEST_ENGINE_SOCKET_HOST=$XDG_RUNTIME_DIR/podman/podman.sock \
  docker compose -f docker-compose.rocm.yml -f docker-compose.radiance.yml up -d
```

## Supported GPUs { #gpus }

| GPUs | What happens |
|---|---|
| RDNA4 (`gfx1200`, `gfx1201`): Radeon AI PRO R9700, RX 9070, RX 9060 | Supported. Radiance is made for these cards. |
| RDNA3 (`gfx11xx`): RX 7900 XTX and others | Supported, with a note: Radiance's RDNA3 kernels are less tuned upstream. |
| Other AMD GPUs, Strix Halo (`gfx1151`) included | The switch shows, with a note that Radiance has no kernels for them. Instances may fail to start. |
| NVIDIA, Apple, or no GPU | The switch is hidden. Radiance runs only on AMD GPUs. |

An integrated GPU next to a discrete one is not counted: on a desktop with an RDNA4 card and an iGPU, Radiance is supported with no note.

## Radiance and external endpoints { #endpoints }

[External endpoints](endpoints.md) send model names to a server that you start yourself. They keep working with the switch on or off, and they are the way to use Radiance today. Instances that toolchest runs for you come in later steps of issue #746.
