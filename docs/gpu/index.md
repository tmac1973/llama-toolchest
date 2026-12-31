# How toolchest shares a GPU

A GPU has a fixed amount of VRAM. LLMs, generation backends, the desktop and other programs all need part of it. These pages explain how toolchest decides what can load, and what must make room.

## The parts { #parts }

Toolchest starts and stops four kinds of program that use the GPUs.

- **llama-server** runs the LLMs: chat models, embedding models and reranking models. Its router loads a model on the first request for it, and unloads models to make room.
- **Generation backends** make images, videos, music, sound effects and 3D models: `sd-server` of stable-diffusion.cpp, `ace-server` of acestep.cpp, `audiocpp_server` of audio.cpp, `trellis-server` of trellis.cpp, and [ACE Music](../guides/acemusic.md) in a container. Each instance is one backend with one model set, on one GPU.
- **llama.cpp forks** run one model each, on one or two whole GPUs. They are experimental.
- **Radiance, Basalt and Strata** run their models in containers, on whole GPUs. They are experimental too.

The diagram shows the first two, which can share a GPU:

```mermaid
flowchart LR
    TC["llama-toolchest<br/>plans memory, starts and stops"]
    R["llama-server router"]
    L1["LLM A"]
    L2["LLM B"]
    G1["sd-server instance"]
    G2["ace-server instance"]
    GPU0[("GPU 0")]
    GPU1[("GPU 1")]
    TC --> R
    TC --> G1
    TC --> G2
    R --> L1
    R --> L2
    L1 --> GPU0
    L2 --> GPU0
    L2 --> GPU1
    G1 --> GPU1
    G2 --> GPU1
    R -. "sees only its own LLMs" .-> L1
```

The router sees only the memory of its own LLMs. It cannot see the generation backends, the forks, or Radiance, Basalt and Strata instances. Toolchest sees all of them, and the memory that the GPU driver reports. This is why toolchest, not the router, must decide when any of these is on. See [When llama.cpp gives way](eviction.md#gives-way).

## What fills a GPU { #what-fills }

When toolchest plans a load, it counts these parts on each GPU:

- **Desktop and other programs:** the use that the GPU reports, apart from toolchest's own programs.
- **LLMs:** for each loaded model, its weights, its KV cache and its buffers.
- **Generation reservations:** the VRAM that each generation instance needs for a job. Toolchest keeps this room free, also while the backend waits. See [Generation reservations](reservations.md).
- **Whole-GPU instances:** a Radiance, Basalt, Strata or fork instance takes all of each GPU it uses, while it runs or while it is locked.
- **The GPU memory margin:** VRAM that toolchest does not plan models into, because llama.cpp's working memory and the driver use it. See [GPU memory margin](memory-margin.md).

A new model can load when its estimate fits in what is left. When it does not fit, [eviction](eviction.md) decides what makes room.

## Where to go next { #next }

- [Eviction modes](eviction.md): who unloads what, and when.
- [GPU memory margin](memory-margin.md): the free VRAM that toolchest keeps on each GPU.
- [Generation reservations](reservations.md): why generation backends need room that stays free.
- [LLMs and generation backends on one GPU](taking-turns.md): jobs and chat on one GPU, and how they take turns.
