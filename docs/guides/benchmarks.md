# Benchmarks

A **job** runs every combination of the chosen models, builds and presets. Each result records the build flags, settings and GPU state, so it stays useful after you change things. A job never changes your saved model settings. A job (or an Autotune run) started while the server is still starting, as just after the app restarts, waits up to two minutes for it to come up instead of failing at once.

## Speed presets { #speed-presets }

| Preset | Prompts (tokens) | Generated | Runs | Time |
| --- | --- | --- | --- | --- |
| `internal-quick` | 256 | 128 | 1 | ~10 s |
| `internal-standard` | 128 / 512 / 2048 | 128 | 3 | ~1 min |
| `internal-echo` | 2048, which the model must repeat word for word | 512 | 3 | ~2 min |
| `internal-thorough` | 128 / 512 / 2048 / 8192 | 256 | 5 | ~5 min |
| `internal-long-ctx` | 32K | 512 | 1 |  |
| `internal-long-ctx-thorough` | 8K / 16K / 32K / 64K | 512 | 3 | ~20 min |
| `benchy-quick`, `benchy-standard` | Run through [llama-benchy](https://github.com/eugr/llama-benchy) |  |  |  |
| `benchy-concurrency` | 2048, with 1, 4 and 8 requests at once | 128 | 3 | ~3 min |

Prompt sizes are approximate; the real count is usually 10–25% lower. Results show **PP t/s** (prompt reading speed), **TG t/s** (generation speed) and **TTFT** (time to first token).

A model that only speaks is not scored in tokens per second. A speed preset checks it with a short speech request and records that it answered. llama-benchy presets are not run for it, because llama-benchy sends chat requests.

`benchy-concurrency` asks how much a server gets done when several people use it at once. Its PP, TG and TTFT figures are for one request at a time, like the other presets. It also fills a **Peak gen t/s** column in the job's table and in *Compare*: the highest total generation speed over all the requests running together, with the number of requests it was reached at. "344 · c8" means 344 tokens per second in total with 8 requests at once. A llama.cpp model with one slot answers the requests one after another, so its peak stays close to its single-request speed. Engines built for many users, such as Radiance, can go far higher. The run's detail lists every level.

## Parameters, sweeps and profiles { #parameters-sweeps-and-profiles }

- Each parameter uses the setting of the model by default. One value applies to the whole job. Several values make a sweep, with one result per value. Parameters marked **↻** reload the model for each value; the preview shows the number of reloads.
- Saved profiles show under each model as start points. Each checked profile is measured on its own, exactly as saved, so the parameters turn off. The job keeps a copy of each profile. ⚠ marks a profile saved on a build that the job does not include.
- **Memory used**: each result records the VRAM that its load used (needs *Model loading detail* 4). It shows the cost of a faster setting, such as a larger micro-batch.
- **Actions**: *Detail*, *Use*, *Compare selected* (pick rows, across jobs), *Visualize selected* (charts of a sweep), *Retry failed*, *Edit & Re-run*, and export as CSV or JSON.
- **Settings that keep failing**: when a sweep value (or a draft file) fails twice with the same error, the job skips the rest of the cells that use it, and each skipped cell says why. It skips only cells like the ones that failed. For example, a draft model that ran out of memory with a tensor split is still measured with a layer split. A model that runs out of memory or stops on a failed `GGML_ASSERT` while it loads is not loaded again for the warm-up retries, because it fails the same way each time.
- Results marked *⚠ unverified* are older than a fix to parameter overrides. Run them again if the settings matter.

## Using a result's settings { #use-a-result }

**Use** on a finished result saves the settings it was measured with as a profile of its model. Each result records the whole config it ran under when it ran. A profile saved from it therefore has the same sampling, chat template and other settings that the cell had, even if you changed the model since then.

The dialog suggests a name from the sweep point or the profile the cell started from; type over it to change it. It warns when the name replaces a saved profile, and lists the settings that differ from the model's current ones.

- **Save** adds the profile only. Apply it later from the model's *Configure* panel.
- **Save and apply** also makes it the model's settings. A loaded model uses them the next time it loads.

The profile is marked *(benchmark)*, with a note naming the job and what the result measured. Results recorded before this feature existed did not keep their whole config, so *Use* is turned off on them. Run the cell again to save it.

## Fork, Radiance, Basalt and Strata models { #fork-and-radiance-models }

A job can also measure [fork instances](forks.md) (Avalon, llamAmpere) and the models of [Radiance](radiance.md), [Basalt](basalt.md) and [Strata](strata.md) instances, next to your llama.cpp models. The New job form lists them in their own groups under *Models*. Benchmarks send chat requests, so a Radiance model that doesn't chat, such as an embedding or image model, is left out. Radiance says so only after it has loaded the model once. Until then the model is listed, and a cell for it fails on its first request, with Radiance's own error. Tick a llama.cpp model and the same model on another engine in one job, and the results sit side by side in the job's table and in *Compare*.

*Quick Benchmark* lists them too, under the llama.cpp models. A quick run of one of these models needs no build and works while the llama.cpp server is stopped. The presets they cannot take are turned off while one is picked.

These cells don't go through the llama.cpp router. The job sends its requests to the toolchest's own `/v1` API, the same way a client does, and that API passes them on to the instance:

```mermaid
flowchart LR
    job[Benchmark job] -->|llama.cpp models| router[llama-server router]
    job -->|other engines| api["toolchest /v1 API"]
    api --> fork[Fork instance]
    api --> rad[Radiance instance]
    api --> bas[Basalt instance]
    api --> str[Strata instance]
```

So the numbers are what a client of this machine gets. One side effect: a fork adds its own sampling defaults to any value the job doesn't set, as it does for every request. llama.cpp cells talk to llama-server directly.

If an instance is stopped when its first cell comes up, the job starts it and stops it again after its last cell, or when the job is cancelled or fails. An instance that was already running stays running, also while llama.cpp cells run: if it holds a GPU that a llama.cpp model needs, that model's cells run out of memory, so stop the instance before the job. Before it starts an instance, the job unloads idle llama.cpp models on the instance's GPUs. A llama.cpp model that is answering a request there makes the cell fail, with the reason. While a cell runs, it keeps image and music jobs off the instance's GPUs.

A Radiance or Basalt instance can serve several models. The job measures them one after another and starts the instance once. Each cell begins with a short warm-up request that is not in the result, so the time to load a model, or to swap it for another one, doesn't count. A Strata instance has one model and loads it while it starts, which can take several minutes. That doesn't count either.

These models run with the settings of their instance, so a job can only send them sampling settings (temperature, top-p, top-k, min-p, repeat penalty). The form turns off everything else while one of them is ticked, and the server refuses a job that has one of them plus any of these:

- builds (these still apply to the llama.cpp models in the same job, and a job without llama.cpp models needs none)
- server settings such as context size, batch size or GPU layers
- sweeps, including sampling sweeps
- saved profiles
- capability tests
- `internal-echo`, which turns the model's thinking off through its chat template, and only a llama.cpp model's template is known

Results show the engine (for example *Avalon · avalon-1* or *Strata · main*) in the job's Engine column, in the run detail and in Compare. A fork run's build is the fork build that answered. A Radiance, Basalt or Strata run shows its image version instead. A Basalt run also shows the context and the KV cache format of its model, if you set them. A Strata run shows the context that it really had, the build of the model in the Quant column, whether the draft model was on, and the KV cache format if you set one. Two things are missing compared with llama.cpp runs. There is no memory breakdown, only the free memory of the instance's GPUs at the end. *Use* is off too, because those settings live on the instance.

Two notes on the llama-benchy presets with Basalt. Basalt sends an empty message before it reads the prompt, and llama-benchy mistakes it for the end of the prompt, so toolchest works out the prompt speed from the first token instead and leaves out TTFR. And Basalt works on one request at a time unless its model has a higher `max-running`. It takes turns between the requests that wait, which costs time, so with the default `benchy-concurrency` shows a lower total speed for 4 or 8 requests than for one.

The speeds are the engine's own, from the `timings` in its answers. If Strata leaves them out of an answer, toolchest measures that request from the text as it arrives, and the run's detail says so.

### Compare two engines fairly { #fair-comparison }

One job can measure the same model on llama.cpp and on Strata, with the same prompts. Before you trust the difference, check that both ran under the same conditions:

- **The same file.** Compare the Quant column. Strata reads some GGUF files that llama.cpp reads too, such as `UD_Q4_K_XL`. Its own builds (Ultra, Balanced, Compact) have no llama.cpp counterpart.
- **llama.cpp completely on the GPU.** This is the easiest one to miss. When a model doesn't quite fit, its settings can leave some of the work to the CPU, and then you measure your CPU. Open the llama.cpp run's detail: *GPU Layers* must cover every layer of the model, and there must be no *CPU expert layers*. On an RTX 4090, some experts in system memory made llama.cpp almost a quarter slower.
- **The same context.** A larger context takes memory that the engine could use for the model.
- **Speculative decoding on both, or on neither.** Strata uses a draft model whenever there is one. In llama.cpp you turn it on for each model.

On a card that is too small for the whole model, both engines keep a part of it in RAM, each in its own way. That comparison is worth making too, but it tells you which engine copes better with a small card, not which one is faster on the GPU.

## Capability benchmarks { #capability-benchmarks }

These score how *good* a model is, not how fast. They load the model directly, so **the server stops while one runs** and starts again after it. Sampling settings have no effect. The KV cache stays at full precision unless the job sets `kv_cache_quant`. Test data downloads at first use.

| Test | Measures | Use it to | Reading the score | Quick / full |
| --- | --- | --- | --- | --- |
| **perplexity** | How well it predicts Wikipedia text | Check a file works, or a setting change | Lower is better. Only comparable within one model. | 2–5 min / 15–40 min |
| **kl-divergence** | How far a smaller quant drifts from a larger one | Choose which size of a model to keep | 0 means identical. Needs two quants of one model; the reference is measured once and stored (can be tens of GB). | 2–5 min / 15–40 min |
| **hellaswag** | Common sense: pick the right sentence ending | Compare different models | % correct. Guessing ~25%, people ~95.6%. | 1–5 min / 1–3 h |
| **winogrande** | What "it" or "they" refers to | A second opinion beside HellaSwag | % correct. Guessing ~50%, people ~94%. | 1–3 min / 5–15 min |

The number after **±** is the margin of error. If the ranges of two results overlap, the test found no real difference. Use `-full` for numbers you keep. *How to read this score* on a finished run shows good and bad values.
