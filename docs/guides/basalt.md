# Basalt (experimental)

[Basalt](https://github.com/jesdga95/basalt) is an inference server for NVIDIA Blackwell GPUs, such as the RTX 50 series. It reads its own model format, `.basalt`. It is made for large mixture-of-experts models on small cards: the experts a chat uses most stay on the GPU, and the others wait in RAM. On an RTX 5080 with 16 GB it ran Qwen4-35B-A3B at about 420 tokens per second in a chat, and read a prompt of 64K tokens at about 20,000 tokens per second.

llama-toolchest can run Basalt for you, in containers of its own, next to the router and the generation backends. You manage these [instances](#instances) on the Server page. You can also run Basalt yourself and send requests to it as an [external endpoint](endpoints.md#basalt).

Support for Basalt is still being built ([#1010](https://github.com/tmac1973/llama-toolchest/issues/1010)). Downloads, benchmarks and image updates from the app are not there yet.

## What you need { #needs }

- **An NVIDIA Blackwell GPU.** An instance uses one GPU. Other GPUs in the same machine do not matter.
- **NVIDIA driver 580 or newer**, and the NVIDIA Container Toolkit with its CDI file. `nvidia-ctk cdi list` shows the GPUs that containers can use.
- **Access to a container engine**, Docker or Podman. It is the same access Radiance and ACE Music use. On a container install, allow it when `setup.sh` asks, or run `./setup.sh install --radiance-socket`. On a host install, toolchest finds the engine's socket by itself. [Access to the container engine](radiance.md#engine-access) has the details, and says what this access allows.
- **RAM for the experts.** What does not fit on the GPU goes to RAM: about 16 GB for Qwen4-35B-A3B on a 16 GB card. A model that is larger than both still runs, but slower; see [Models larger than memory](#larger-than-memory).
- **About 6 GB of disk** for the image, and room for the model files.

Then turn on **Basalt (experimental)** in [Settings](settings.md#basalt). The switch shows only on machines with a Blackwell GPU.

## Model files { #files }

Put `.basalt` files in the folder `basalt/` of the models folder, or one folder deeper in `basalt/<Owner>--<repo>/`. Basalt's author publishes packs on Hugging Face, under [jesdga](https://huggingface.co/jesdga). This one is tested with toolchest, and the dialog fills in its settings when you choose it:

| Pack | Size | Tested settings |
| --- | --- | --- |
| `Qwen4-35B-A3B-NVFP4.basalt` from `jesdga/Qwen4-35B-A3B-Basalt` | 34.4 GB | Context 128K, KV cache `int8`, image input on the GPU |

## Instances { #instances }

An instance is one Basalt server in its own container, named `llama-toolchest-basalt-<instance>`, on one whole GPU. With the switch on, the Server page has a **Basalt** tab that lists them. Each row has Start or Stop, and a **⋯** menu with Restart, Logs, Edit, Lock or Unlock, and Delete. The log of one instance shows under the list.

A row shows the state of each model and its context. While a model is loaded, the row also shows where it is: the GPU memory in use, the experts in RAM, and what is [on the disk](#larger-than-memory).

### Add an instance { #add }

**Add instance** opens the dialog. When you press the button at the end of it, toolchest gets the image if it is not there yet, and Basalt checks the settings. The first pull can take several minutes. A setting that Basalt refuses brings the dialog back with its message, and nothing is saved. Then press **Start** in the new row.

- **Name**: the instance's name, with lowercase letters, digits, `.`, `_` and `-`. Clients do not use it.
- **GPU**: the list has the Blackwell GPUs only, and says what uses each one now. You can choose a GPU that is in use, but the instance starts only when it is free.
- **Image**: a new instance gets the image this version of toolchest was made for. You can type another one.
- **Port** (host installs only): the instance's port on `127.0.0.1`, from the generation port range. Empty means automatic.
- **Start with llama-toolchest** and **Idle stop**: see [Sharing the GPU](#sharing).
- **Extra settings for the instance (JSON)**: more settings for all its models, as an object with the sections `server` and `engine`. For example, `{"engine": {"resident-budget-gib": 24}}`.

Each model has these fields:

- **Model file**: one of the `.basalt` files on the disk.
- **Name**: what clients send as `model`. No other model, instance or endpoint may use it.
- **Context (K tokens)**: the longest prompt and reply together. A new row has 32, which is 32,768 tokens. An empty field means Basalt's default of 8,192 tokens, which is short for a chat with tools.
- **KV cache format**: a smaller format such as `int8` leaves more of the GPU for the model. Empty means Basalt's default. A model may not have every format, and the check does not find that. It shows when the model loads: see [Troubleshooting](#troubleshooting).
- **Image input**: *On the GPU* or *On the CPU* lets the model read images, if its pack can. The CPU is slow, but uses no GPU memory.
- **Extra settings (JSON)**: more settings for this model, as an object. For example, `{"max-running": 4}` lets it answer four requests at once.

The link under each JSON box opens Basalt's list of settings. Some settings are toolchest's own, such as the port and the GPU, and it refuses them in the boxes.

You can edit an instance while it runs. The dialog then asks before it saves, because most changes restart the instance.

### Several models in one instance { #several-models }

An instance can have several models, but it has only one loaded at a time. A request that names another one makes Basalt swap: it unloads the first model and loads the second, while the request waits. On an RTX 5080, Qwen4-35B-A3B loaded in about 11 seconds. To load a model before the first request for it, press the load icon next to its name in [Available Models](server.md#available-models).

## Sharing the GPU { #sharing }

A running instance holds its whole GPU, as a [Radiance instance](radiance.md#whole-gpus) does. Nothing else is placed there, and an instance does not start while something else holds the GPU. Idle models of llama-server are the exception: a start unloads them.

With an **idle stop**, toolchest stops the instance after that many minutes without a request, which frees the GPU and the RAM. The next request for one of its models starts it again. An LLM load or a generation job that needs the GPU can stop it sooner, after two idle minutes. An instance that you stop with the Stop button stays stopped: a request does not start it. Toolchest forgets this when it restarts.

**Lock** keeps an instance running, and keeps its GPU reserved while it is stopped. The rules are the same as for Radiance: see [Idle stop and lock](radiance.md#idle-stop) and [LLMs and backends on one GPU](../gpu/taking-turns.md).

When toolchest stops or restarts, it stops its Basalt containers too. It starts the instances with **Start with llama-toolchest** again.

## Models larger than memory { #larger-than-memory }

Basalt fills the GPU with experts first, then RAM. What fits in neither stays in the model file, and Basalt reads it from the disk while it generates. So a model can be larger than the GPU memory and the RAM together. The row of its instance then shows how much is **on disk**.

Basalt makes this split each time it loads the model, from the memory that is free at that moment. If other programs use much RAM then, more of the model stays on the disk. To move it back to RAM, free some memory and load the model again.

The disk makes a large difference:

| Model | On the disk | Speed |
| --- | --- | --- |
| Qwen4-35B-A3B, RTX 5080, NVMe disk | nothing | 296 to 311 tokens per second |
| Qwen4-35B-A3B, RTX 5080, NVMe disk | 4.6 GiB | 274 to 306 tokens per second |
| DeepSeek V4.1 Flash, measured by Basalt's author | 173 GiB | 2.8 tokens per second |

Keep the models folder on an NVMe disk for such a model. To limit the RAM that Basalt takes, set `resident-budget-gib` in the extra settings. More of the model then stays on the disk.

## Troubleshooting { #troubleshooting }

**The tab says that no container engine answered.** See [What you need](#needs). After you allow the access, restart toolchest.

**The instance goes to `failed`.** Point at the state to read the reason. The log, from the row's menu, has the rest.

**A request answers HTTP 503 and names KV cache formats.** The model does not have the format in its **KV cache format** field. The answer lists the formats it has. Choose one of them, or empty the field.

**A model is slow.** Look at the row. A large part on the disk is slow; see [Models larger than memory](#larger-than-memory).

**The model runs out of context early.** Look at the context in the row. An empty field means only 8,192 tokens.

Scripts can manage instances too: see [the Basalt instances API](../api.md#basalt-api).
