# llama-toolchest

llama-toolchest is a web app that runs local AI models on your own GPUs. It sets up the inference engines, downloads their models, shares the GPUs between them, and serves all of them behind one OpenAI-compatible API. It runs on Linux, with NVIDIA CUDA, AMD ROCm, Vulkan or the CPU, and on Apple Silicon Macs with Metal (see [macOS](macos.md)).

[llama.cpp](https://github.com/ggml-org/llama.cpp) is the default engine, for chat, embedding, reranking, speech and decision models. The others are optional, and run next to it. Where an engine comes from depends on the engine.

**Built from source.** Toolchest compiles these on your machine, for your GPU, on the [Builds](guides/builds.md) page:

- llama.cpp itself.
- [Curated llama.cpp forks](guides/forks.md), which are much faster than upstream for the models they were made for.
- [stable-diffusion.cpp and acestep.cpp](guides/generation.md), for images, video and music.
- [audio.cpp](guides/sound-effects.md), for sound effects.
- [trellis.cpp](guides/3d-models.md), for 3D models made from a picture.
- [skin-tokens.cpp](guides/rigging.md), which gives a 3D model a skeleton, so that it can be animated.

**Downloaded as a container.** Toolchest pulls a ready-made image and runs it with Docker or Podman, so there is nothing to build:

- [Radiance](guides/radiance.md), an inference server for AMD GPUs with its own model format.
- [Basalt](guides/basalt.md), an inference server for NVIDIA Blackwell GPUs with its own model format.
- [Strata](guides/strata.md), an inference server for chosen models on NVIDIA RTX 20 to 50 and AMD RX 7000 and RX 9000 GPUs. It is the fast engine for RTX 40 cards.
- [ACE Music](guides/acemusic.md), a second music model, for AMD and NVIDIA GPUs.

**Run by you.** [External endpoints](guides/endpoints.md) are OpenAI-compatible servers that you start yourself. Toolchest reaches them through the same address and API key.

The engines share the GPUs. [How toolchest shares a GPU](gpu/index.md) explains what can load and what must make room.

The Help page in the app gives short answers. These pages give the full detail.

- [Getting started](getting-started.md): from a new install to the first chat request.
- [Concepts](concepts.md): how the engines differ, and the words these pages use.
- [How toolchest shares a GPU](gpu/index.md): eviction, the GPU memory margin, and generation reservations.
- [Using the API](api.md): one address for every engine.
- [Manual install](manual-install.md) and [Secure install](secure.md).

The source code and the issue tracker are on [GitHub](https://github.com/tmac1973/llama-toolchest).
