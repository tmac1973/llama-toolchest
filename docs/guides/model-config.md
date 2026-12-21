# Model config (Configure)

## GPU Assignment { #gpu-assignment }

### GPU *N* / GPUs *i-j* / All GPUs { #gpu-n-gpus-i-j-all-gpus }

One GPU, or layers split across a range or all of them.

When the settings plan more memory on a GPU than it has left after the [GPU memory margin](../gpu/memory-margin.md), the panel shows a warning under the GPU fields. The model still loads, but it may run out of memory on its first request. See [If a load fails out of memory](../gpu/memory-margin.md#oom).

### Tensor Parallelism { #tensor-parallelism }

Experimental: splits each tensor over N GPUs. Needs a fast link between GPUs (and NCCL at build time on CUDA), flash attention on, and an `f16` KV cache. N must divide the attention head count of the model.

### Custom { #custom }

Your own `--tensor-split` string, passed through unchanged. A GPU with a share of 0 is left out with `--device`, as with the other assignments: `0,14,32` runs the model on GPUs 1 and 2 only.

GPUs that are left out are hidden from the model with `--device`, so they stay free. Integrated GPUs show *(iGPU)*, and toolchest never chooses them for you. They need the *Include iGPU Build Target* build option.

### Loop core on one GPU { #loop-core }

Shown for looped models, such as Inkling 2, on a machine with two or more GPUs. A looped model runs a group of its layers, the *loop core*, several times for each token. llama.cpp keeps the cache of each extra pass with the last layers, so with the usual layer split those passes read their weights on one GPU and their cache on another. Each token then moves between the GPUs hundreds of times.

With the switch on, toolchest keeps the loop core and the cache of all its passes on one GPU. The layers before the loop core go to the GPUs before it. The weights of the layers after it move to the other GPUs with `--override-tensor`; you can see the flags in Effective Flags. On three RTX A4000s, Inkling 2 Mini generated 29 tokens per second this way, against 16 with the usual split. The GPU with the loop core holds the most, so less context fits: 96K against 128K on the same cards.

The switch does nothing with experts in system memory, fewer GPU layers than the model has, a Custom split, Tensor Parallelism or an `--override-tensor` in Extra Flags; the form says so. [Autoconfigure](autoconfigure.md) asks which you prefer.

## Key settings { #key-settings }

### GPU Layers { #gpu-layers }

Layers on the GPU; 999 means all.

### CPU Expert Layers and the MoE cache { #moe-cache }

Mixture-of-experts models only. **CPU Expert Layers** (`--n-cpu-moe`) keeps the expert weights of that many layers in system memory, so a model larger than VRAM can run. Each token uses only a few experts, so this costs less speed than putting fewer layers on the GPU.

**MoE Cache (MiB)** (`--moe-cache-mib`) is a GPU cache for the experts kept in system memory: the experts tokens use most often are read from the GPU instead. It uses GPU memory left over after the model, so Autoconfigure leaves it off and [Autotune](autoconfigure.md#picking) measures which size helps. It needs CPU Expert Layers and llama.cpp b11507 or newer.

**MoE Cache CPU Share** (`--moe-cache-cpu-share`) appears once the cache is on. When the cache is full, an expert that is not in it is normally copied to the GPU. The share, from 0 to 1, is the part of those misses that the CPU computes from system memory instead. 0 (the default) copies them all. A high share such as 0.9 helps most with a small cache, where copying is the bottleneck; with a large cache it gains little or loses speed. It uses no extra memory. It needs llama.cpp b12191 or newer; an older build leaves it out. With such a build, Autotune measures its smallest cache size with a share of 0.9 instead of without one, so the run takes no longer; when that cell wins, its profile keeps the share.

### Context Size { #context-size }

Larger needs more memory for the KV cache. The list has sizes from 2K to 1M; sizes above the model's own limit are greyed out. Choose *Custom…* for any other number, such as the 96K that Autoconfigure may suggest. For an embedding model, Context Size is the longest input of one request; for a reranking model, the longest query plus document. Most embedding models, and all reranking models, read an input in one micro-batch, so toolchest raises the micro-batch to the same size. VRAM use grows fast: about 1 GiB at 8K and 7 GiB at 32K for EmbeddingGemma 2. The default is 8192, or the model's limit if it is lower.

### Embedding models and GPUs { #embedding-models-and-gpus }

At download, toolchest puts an embedding or reranking model on the one GPU with the most room, if it fits. Spread over several GPUs, each GPU needs its own working memory for the model. That can be many times the model's size.

### Reranking models { #reranking-models }

!!! note "Since v2.50.0"
    Toolchest can serve reranking models.

A reranker scores how well each document answers a query, for the reranking step of a RAG pipeline. Toolchest recognises one from its file or its name (*rerank*), lists it under *Reranking Models*, and starts it with `--reranking`. Clients send `POST /v1/rerank` (or `/rerank` at the root) with `model`, `query` and `documents`; the answer has one `relevance_score` per document. A reranker marked *check file* has no classification head in its file: llama.cpp serves it but its scores mean nothing, so use another conversion.

### Parallel Conversations and Shared Context { #parallel-conversations-and-shared-context }

With Shared Context on, all conversations use one context pool. A long conversation can use more than its part. If the pool fills, llama.cpp clears waiting conversations, and they read their prompt again. If that is not enough, a request fails. A per-conversation limit stops one conversation from taking the whole pool.

### Flash Attention { #flash-attention }

Usually on: faster, less memory.

### KV Cache Quant { #kv-cache-quant }

`q8_0` about halves KV memory at almost no quality cost; `q4_0` saves more, with some loss.

`f8_e4m3` is an 8-bit floating-point cache, added in llama.cpp b12274. It takes one byte per element, slightly less than `q8_0`, which also stores a scale for every block of 32. A model can carry fixed scales for it in the GGUF; NVIDIA's NVFP4 checkpoints do. Cards without FP8 hardware, such as the RTX A4000, decode it in software in the flash attention kernels. The choice appears only when the active build is b12274 or newer; a model saved with it on an older build gets an `f16` cache and a note under the field. The same choice is in Draft KV Cache Quant and in benchmark sweeps.

toolchest never picks `f8_e4m3` itself: the fitter, Autoconfig and the recommendations use `q8_0` when the cache has to shrink, until `f8_e4m3` has been measured against it.

### Micro-batch (`-ub`) and Batch (`-b`) { #micro-batch-ub-and-batch-b }

Micro-batch usually has the largest effect on prompt speed; measure it with Autotune or a benchmark sweep. Batch must be ≥ micro-batch. Defaults: 512 and 2048.

A larger micro-batch also takes more GPU memory, mostly for the attention mask, which grows with micro-batch × context. Large dense models such as Muse Glimmer also need more working memory per micro-batch token, because their feed-forward layers are wide, and the estimate counts it from the model file. With separate conversation slots, each mask covers only one slot's share of the context, so it is a lot smaller than with a shared pool (the default). On a layer split over several GPUs, llama.cpp keeps four copies of the mask so the GPUs can work on different micro-batches at the same time. It drops to one copy when four do not fit, and always runs one when experts stay in system memory (CPU MoE), when the MoE cache is on, or when some layers stay on the CPU, whether that is set in the profile or in Extra Flags. The memory estimate follows all of this on CUDA builds, and on ROCm builds when the model is split by layer, so a large micro-batch at a long context is planned at what it really uses. Models with sparse attention, such as Qwen4-35B-A3B, also need room to rank the whole context for every micro-batch. On recent builds (llama.cpp b12606 and later) that takes far less memory than it used to, and the estimate counts it at the smaller size. Inkling 2 adds a relative-position bias to its attention. Up to llama.cpp v1.1.0 (b12774) that kept a score matrix per head, which grows with micro-batch × context and can be tens of GiB at a large micro-batch. CUDA and ROCm builds from b12801 on, such as v1.1.1, need only a small part of that, and the estimate counts what the build in use needs. With MTP drafting, llama.cpp reserves the model's buffers a second time when the first request arrives, now with the drafter already in place. If the new buffers don't fit next to the old ones on the drafter's GPU, it falls back to one copy, so a long context can use several GiB less while it serves than it did while loading. The estimate, and the GPU map in the sidebar, show the amount at load, because that is the amount that has to fit. With an 8-bit or 4-bit KV cache, llama.cpp makes an f16 copy of one full-attention layer's cache while it reads a prompt. ROCm builds skip that copy on layers with heads larger than 256 values, such as Gemma 4's, and the estimate follows. On ROCm builds the estimate also adds what the backend takes during the first requests for sparse attention and for an MTP draft context, which a load does not show yet.

### Direct I/O { #direct-io }

Loads weights without the OS page cache. Use it when VRAM is larger than system RAM.

### Per-Layer Embeddings { #per-layer-embeddings }

Only for models with such a table (Gemma-3N, Gemma-4 E-series, Qwen4-Exp). *Auto* reads tables over 4 GiB from the file as needed. Has no effect with Direct I/O.

### Projector (mmproj) { #projector-mmproj }

Lets the model read images or audio, or speak. Toolchest finds it when it is in the model's folder, or in the folder above it.

Every chat model without built-in vision has this field. To use a projector from another folder, pick one of the projector files on disk from the field's list, or type its path. *Load Projector* off keeps the path but starts the model without it, to save VRAM.

When a model has no projector, Configure asks Hugging Face where one is. It looks in the model's own repository, then in the publisher's sibling repository (mradermacher's `X-i1-GGUF` keeps its projector in `X-GGUF`), then in other quantizations of the same base model, the same publisher's first. If it finds one, Configure shows *Download projector from* that repository, with a button for each file (Q8_0 first, then F16) and its size. The file is saved in the model's own folder and set as the projector when it is done; restart the model to load it. The answer is kept for a day. When Hugging Face cannot be reached, Configure shows nothing and asks again later.

*Load Projector* off starts the model without it and keeps the path. *Projector in RAM* keeps it in system memory instead of on the GPU (`--no-mmproj-offload`). Its VRAM then goes to the model, for more context or more layers on the GPU, but images and audio are read on the CPU, more slowly. The memory estimate counts it as system memory. On a Mac the option is called *Projector on CPU*: the memory is the same, but the projector's share of the GPU's memory goes to the model.

*Image token limit* sets the most tokens one image can take (`--image-max-tokens`). It shows when the projector reads images. From llama.cpp b13013, llama.cpp sets the projector's memory for the largest image when the model loads, and to keep that small it caps images below what many models can take. A Qwen-VL projector, for example, takes up to 2116 tokens by default where the model takes 4096. The server log says so when the model loads. A larger image is made smaller until it fits, so fine print in a large screenshot can get lost. A higher limit keeps more detail and costs projector memory on the GPU: on Qwen3.5-4B, about 0.1 GiB for each 1000 tokens above the default (+0.65 GiB at 8464). Toolchest adds that to the memory estimate. Leave the field empty for llama.cpp's default. Older builds ignore it.

### Speculative Decoding { #speculative-decoding }

Predicts several tokens per step, with no change to the answer. A draft model gives the biggest gain; n-gram modes need no extra model. The **?** button explains each mode.

Selecting MTP sets the draft length to 2 tokens. An MTP head guesses the next token or two well and gets worse quickly after that, so longer drafts waste work on tokens that are thrown away. On Qwen4-35B-A3B, three draft tokens were no faster than no drafting at all once 128K of context was filled, and one token was the fastest. Try 1 if you mostly work with long chats. Autotune measures 1, 2 and 3.

Toolchest reads which kind of trained head a file is from the file itself: EAGLE-3, DSpark, or one of the DFlash family (DFlash, DFlash2 and LiliCorr). All three DFlash kinds run under the *DFlash* mode, which works on every build that supports them. llama.cpp v1.1.0 also gives DFlash2 and LiliCorr their own `--spec-type` names; toolchest does not write them, because older builds do not know them.

On hybrid models such as Qwen3.5, Qwen3.6 and NemoChonk, the draft methods that run inside the model (MTP, EAGLE-3 and the DFlash family) also need memory to undo a draft that is partly rejected. Builds before llama.cpp b12676 keep a full copy of each conversation's recurrent state for every draft token, so a long draft costs a lot: about 600 MiB a conversation on a 27B model with three draft tokens. From b12676, llama.cpp keeps one copy and replays the accepted tokens instead, which takes about 160 MiB for the same case. The memory estimate follows the active build, so Autoconfigure can give these models more context on a newer build. A separate draft model needs none of this memory.

Every draft method except the n-gram modes runs a second, smaller context next to the model, and that context needs working memory of its own. From b13338 (v1.2.0), llama.cpp can let the two contexts share one set of buffers. Toolchest turns that off (`LLAMA_SHARE_COMPUTE_BUFFERS=0`) for every model. On two RTX A4000s, sharing saved only about 28 MiB a card for Qwen3.6-35B-A3B with MTP, but on a tensor split it cut generation speed by more than half (66 against 150 tokens per second). To turn sharing back on, add `LLAMA_SHARE_COMPUTE_BUFFERS=1` to *Extra environment* in [Settings](settings.md#runtime-environment). The memory estimate then counts the shared buffers once. It does not do this for a model split by layer that llama.cpp runs as a pipeline over several GPUs, or for a model with the MoE cache on, because llama.cpp does not share in those cases.

### N-gram Cache file { #n-gram-cache-file }

With llama.cpp b11758 or newer, toolchest keeps what N-gram Cache learns in `/data/cache/ngram/<model id>.bin`. llama-server reads the file at load and writes it at unload. Benchmarks and Autotune do not use it. A broken file makes llama-server stop at load, so toolchest deletes a broken file before a load. *Clear learned n-grams* deletes the file; a loaded model writes it again at unload.

### Sampling { #sampling }

Applies per request, with no restart. The *Preset* list shows defaults from the GGUF, the Unsloth docs and the `generation_config.json` of the base model. Empty fields still use the GGUF defaults. *↻ Refresh presets* looks again.

### System Prompt { #system-prompt }

!!! note "Since v2.50.0"
    A model can have a default system prompt.

Some fine-tuned models need a fixed system prompt. The model card then shows it. Paste it here. The server adds it to each chat request that has no system message. A request with its own system message keeps it. Applies per request, with no restart.

### Speech { #speech-defaults }

A model that speaks has two more fields: *Default voice* and *Default language*. They're used when a `/tts` or `/v1/audio/speech` request leaves out `voice` or `lang`; a request that sets its own still wins. What the values mean depends on the model. Kokoro, ZONOS3 and Pocket TTS ship named voices, LFM3-Audio takes `female` or `male`, and Chatterbox has only `default`. Some models use the language to pick how they speak, ZONOS3 uses it only to spell out numbers, and Fish S2 Pro ignores it. llama.cpp's [TTS notes](https://github.com/ggml-org/llama.cpp/blob/master/docs/multimodal/tts.md) list each model's values.

Once the model has loaded, toolchest asks llama-server for the model's predefined voices and offers them in the voice field. Toolchest writes the fields as `--tts-voice` and `--tts-lang`, which llama-server accepts from b12260. On an older build they are saved but not used. A voice to copy from a recording can't be a default: send it with each request as `speaker_ref`.

### Extra Flags { #extra-flags }

Any other llama-server flags, added as written.

!!! note

    Most changes need a **server restart**: press *Restart required* in the panel. Sampling changes do not.
