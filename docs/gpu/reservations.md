# Generation reservations

## What a reservation is { #what }

A reservation is the VRAM that one generation instance needs for a job. Toolchest measures it once for each instance, on the GPU of that instance.

A generation backend holds almost no VRAM while it waits. It takes its memory, often 10 to 20 GB, only when a job starts. Without a reservation, an LLM could load into that free room, and the next job would run out of memory. The reservation keeps the room free.

With no generation backends, there are no generation reservations. Radiance, Basalt, Strata and fork instances do not need one, because they take whole GPUs.

## How Measure sets it { #measure }

```mermaid
flowchart LR
    A["Measure"] --> B["One test generation<br/>on the instance's GPU"]
    B --> C["Peak VRAM<br/>during the job"]
    C --> D["Peak + 10%, or more for 3D<br/>and rigging, rounded up to 512 MiB"]
    D --> E["Reservation<br/>saved on the instance"]
```

*Start* on an instance that is not measured offers to measure it first.

- **Edits:** sets that edit images also measure an edit, because an edit can need more memory than an image.
- **Video sizes:** choose a size: Short, Medium, Full or custom. The instance then refuses larger videos.
- **Video test:** a video test runs one sampling step (one per expert for Wan2.2 A14B) and the whole decode. The peak is in the decode; the other steps only add time. After the instance makes a real video, its row shows how long it took.
- **Predicted sizes:** after two sizes are measured, the Measure dialog shows for each other size what it should need, and if it fits the card. The prediction is a line through the two measurements: memory grows with frames × width × height. Near the card limit, sd.cpp can decode in parts, which bends the line. So only Measure grants a size.
- **Measure inside a budget:** *Measure inside* sets a budget smaller than the whole room, to leave space for other models. sd.cpp then keeps weights in system RAM and decodes in parts, so videos are slower. The instance keeps that budget after.
- **Space for scratch memory:** a video instance runs sd-server with a `--max-vram` 2 GiB below its room, budget or reservation (at most half of it). ggml takes the scratch memory of single steps from outside `--max-vram`, and when that runs out, sd-server stops at once instead of decoding in parts. The reservation still counts the whole peak.
- **3D models:** choose a resolution: 512, 1024 or 1536. The instance then takes jobs up to that resolution. The reservation is twice the peak, or 1.4 times the peak at 1536, because a solid object needs far more memory than the test character. `trellis-server` has no memory limit, so toolchest watches the test and stops it when it needs more than the card can give. See [3D models](../guides/3d-models.md#measure).
- **Rigging:** Measure rigs a test character that comes with toolchest, and there is nothing to choose. The reservation is the peak plus 1 GiB, because the characters we tried differed by 0.4 GiB, and never less than 5.5 GiB. The engine needs about 5.2 GiB for a few milliseconds at its start, with every model, and Measure cannot see a peak that short. The program runs once for each model and has no memory limit. Measure needs 5.5 GiB of free room to begin. In a container on an NVIDIA card, toolchest sees the memory of the whole GPU only every 3 seconds. When no reading falls into the test, it runs the test a second time.
- **When Measure stops:** when the size needs more than the card has, or when the test stops making progress: the GPU idle and the backend silent for 5 minutes, as a stuck tiled decode on a Radeon card does. It says how far it got.

## Planned, not held { #planned }

A reservation is planned, not held. The backend does not take the memory while it waits. Instead, toolchest's planner keeps the room free when it plans an LLM. It also keeps the [GPU memory margin](memory-margin.md) free.

This bar shows one 32 GB R9700 with two instances. The figures are from the [measured reservations](../reference/measured-reservations.md):

<div class="tc-diagram" markdown>
--8<-- "assets/diagrams/vram-reservations.svg"
</div>

The room for LLMs is the card's memory, less what the desktop and other programs use, less the margin, less the reservations. Toolchest reads the desktop use from the GPU, so the room is different on each machine.

- An LLM load that would crowd out a reservation is refused. The API answers HTTP 507, and *Load* shows an error. Benchmarks and Autotune are refused too.
- An enabled instance keeps its reservation while it is stopped. With [take turns](taking-turns.md#take-turns) on, this is different: then only running and locked instances count.
- A [rigging](../guides/generation.md#rigging) instance runs only while it rigs a model, so it is idle most of the time. With take turns off, its reservation counts all the same. With take turns on, it counts only during a job, and an LLM can use the memory in between; the next job then unloads that LLM first. Lock the instance to keep the room free.
- The reservations of all instances on one GPU add up. With take turns on, that sum can be many times the card: fourteen instances on one 32 GB R9700 reserved 306 GiB in all. Toolchest never counts more than the card has beside the desktop and other programs, so Autoconfigure and the fit labels on Download Models show at most that. Locked instances count first, because a load never stops them.
- Autoconfigure plans an LLM beside the reservations. With take turns on, *Use the whole GPUs, split evenly* plans it on the whole cards instead. Loading it then stops the backends in its way.

## Loads that toolchest cannot check { #unchecked }

The chat page of llama-server (port 8080) loads models without toolchest. So toolchest cannot check them against the reservations. On a GPU with reservations, load models from the Models page or the API.

## Text encoders on the CPU { #te-cpu }

All catalog image and video sets except SDXL run their text encoder on the CPU (`--backend te=cpu`). This makes the reservations smaller: on the R9700 it saved 4–5.5 GiB per image set at no real cost. The [reference page](../reference/measured-reservations.md#notes) has the figures for video sets.

### Text model on the GPU { #te-gpu }

The CPU is a good trade for plain images, where the encoder runs for a second or two. Edits are different: sd.cpp runs the picture reader together with the text model, so every reference image is read on the CPU, and with a CFG scale above 1 it happens twice per edit. A Qwen-Image-Edit 2511 edit with three reference images spent 197 s twice on a Ryzen 9 5950X before diffusion even started. On the R9700 the same step took about 8 s, and the whole edit went from about 890 s to 511 s. The peak went from 16.2 GiB to about 21.7 GiB.

If you have the VRAM to spare, open an instance's *Edit* dialog and set *Text model* to *GPU (faster)*. The choice only shows for sets whose launch arguments put the text model on the CPU. It drops `te=cpu` from the instance's `--backend` flag and leaves the set itself alone, so other instances of the same set keep their own choice. Like any change that alters how the instance runs, it clears the reservation, so measure the instance again before you start it. The instance row then shows *text model on GPU* under its GPU.

## Measure again { #remeasure }

An instance measured before its set settings or files changed shows *Measured with other files or settings*. Measure it again: it can need more or less memory now. Changes made with *Edit*, other than auto-start and the port, clear the reservation. Moving an instance to another GPU of the same model is the exception: the cards have the same name, memory and architecture, so the instance needs the same memory there, and it keeps its measurement. A move to a different card clears it.

## Related { #related }

- [How toolchest shares a GPU](index.md)
- [LLMs and generation backends on one GPU](taking-turns.md)
- [Measured reservations](../reference/measured-reservations.md)
- [Image, video and music generation](../guides/generation.md)
