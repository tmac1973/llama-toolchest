# llama-toolchest

llama-toolchest is a web app that runs local AI models on your own GPUs. It builds the inference engines from source, downloads their models, plans what fits in VRAM, and serves all of them behind one OpenAI-compatible API. It runs on Linux, with NVIDIA CUDA, AMD ROCm, Vulkan or the CPU, and on Apple Silicon Macs with Metal (see [macOS](macos.md)).

[llama.cpp](https://github.com/ggml-org/llama.cpp) is the default engine for chat, embedding, reranking and speech models. Next to it, llama-toolchest can run:

- [Curated llama.cpp forks](guides/forks.md), which are much faster than upstream for the models they were made for.
- [Radiance](guides/radiance.md), an inference server for AMD GPUs with its own model format.
- [Basalt](guides/basalt.md), an inference server for NVIDIA Blackwell GPUs with its own model format.
- [Strata](guides/strata.md), an inference server for chosen models on NVIDIA RTX 20 to 50 and AMD RX 7000 and RX 9000 GPUs. It is the fast engine for RTX 40 cards.
- [stable-diffusion.cpp and acestep.cpp](guides/generation.md), for image, video and music generation, and [ACE Music](guides/acemusic.md) on AMD GPUs.
- [External endpoints](guides/endpoints.md): OpenAI-compatible servers that you run yourself, reached through the same address and API key.

The engines share the GPUs. [How toolchest shares a GPU](gpu/index.md) explains what can load and what must make room.

The Help page in the app gives short answers. These pages give the full detail.

- [Getting started](getting-started.md): from a new install to the first chat request.
- [How toolchest shares a GPU](gpu/index.md): eviction, the GPU memory margin, and generation reservations.
- [Using the API](api.md): one address for every engine.
- [Manual install](manual-install.md) and [Secure install](secure.md).

The source code and the issue tracker are on [GitHub](https://github.com/tmac1973/llama-toolchest).
