# GPU memory margin

## What it is { #what }

The margin is VRAM on each GPU that toolchest does not plan models or generation backends into. It is not empty space: llama.cpp uses it for working memory in real chats, and the driver uses some of it too. The estimate of a model does not count that use, so the margin holds room for it.

Set it in Settings → GPU memory margin (`/settings#vram-margin`), in GiB. The default is 1 GiB. You can set any value from 0 up; 0 keeps nothing free.

## Why the default is 1 GiB { #at-least-1-gib }

The estimate of a model and a test load do not show all the memory that llama.cpp uses. Real chats process a prompt in parts, and llama.cpp then needs more working memory. Settings that passed a test load with about 500 MiB free ran out of memory on the first real chat. The 1 GiB also leaves room for the driver.

## A margin below 1 GiB { #below-1-gib }

A smaller margin lets Autoconfigure plan a larger context or more GPU layers, and lets more models load at once. The risk is the crash above: a model can load, pass the test load, and then run out of memory in its first long chat. The card shows a warning while any margin is below 1 GiB.

If you use a small margin, test the model with a long prompt before you rely on it. If it runs out of memory, raise the margin.

With eviction by llama.cpp, the router always gets at least 1 MiB, because a margin of 0 turns off its memory checks.

This bar shows what toolchest counts on one GPU when it plans a load:

<div class="tc-diagram" markdown>
--8<-- "assets/diagrams/vram-margin.svg"
</div>

- **Desktop and other programs** are counted apart, from what the GPU reports. Toolchest reads this with none of its own programs loaded.
- **The LLM** is its weights, its KV cache and its buffers, from the estimate.
- **The margin** is room for llama.cpp's working memory and the driver. A new model fits only in the room above it.

## One value or one per GPU { #per-gpu }

- **Every GPU:** one value for all cards.
- **One GPU:** a row for each detected GPU. A value there replaces the value for every GPU. Use it, for example, for a larger margin on the GPU that runs the desktop, where use can go up while a model runs. Leave the row blank to use the value for every GPU. Leave the value for every GPU blank to go back to the default.

## What uses the margin { #users }

- Autoconfigure, when it plans a model.
- The fit labels on Download Models.
- The warning in a model's Configure panel, when its settings plan more on a GPU than the card has left after the margin.
- Measure, for generation backends.
- The start check of a generation backend.
- Eviction by llama-toolchest, when it decides what must unload.
- Eviction by llama.cpp, with one value for all GPUs. See the next section.

## With eviction by llama.cpp { #router }

The llama-server router takes one margin for all GPUs. Toolchest gives it the largest margin of any GPU. So a larger margin on one GPU makes the router leave that much room on every GPU.

<div class="tc-diagram" markdown>
--8<-- "assets/diagrams/vram-margin-router.svg"
</div>

To leave more room on one GPU only, use eviction by llama-toolchest. It uses the margin of each GPU.

## When a change applies { #applies }

- For Autoconfigure, Measure, the fit labels and eviction by llama-toolchest: at the next plan, load or backend start.
- For eviction by llama.cpp: at the next router start, because the router reads the margin only when it starts.

A loaded model keeps its settings. Run Autoconfigure again to plan the model for a new margin.

## If a load fails out of memory { #oom }

Raise the margin of that GPU by 0.5 to 1 GiB, or give the model a smaller context.

A model can also load and then fail on its first request. llama.cpp sizes some of its working memory again when the first request arrives, and on ROCm the last few hundred MiB that a card reports free cannot always be allocated. Qwen4-35B-A3B with an f16 cache at 160K loaded on a 32 GB R9700 with 0.4 GiB free, then failed on the first chat. On ROCm the backend also takes memory during the first requests that a load does not show, and keeps it: about 0.2 GiB a GPU for a model with sparse attention such as Qwen4-35B-A3B, and about 0.15 GiB more with an MTP draft context. The estimate counts this on ROCm builds. Chat clients then get the error "The model ran out of GPU memory on this request" with what to change, in place of llama.cpp's own "failed to allocate compute pp buffers". Before you load, the Configure panel warns about settings like these: it shows a warning when the plan for a GPU is more than the card has after the margin. Toolchest still loads the model, because the plan is an estimate.

## Related { #related }

- [How toolchest shares a GPU](index.md)
- [Eviction modes](eviction.md)
- [Generation reservations](reservations.md)
- [Settings](../guides/settings.md)
