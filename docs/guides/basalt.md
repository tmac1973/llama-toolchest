# Basalt (experimental)

[Basalt](https://github.com/jesdga95/basalt) is an inference server for NVIDIA Blackwell GPUs, such as the RTX 50 series. It reads its own model format, `.basalt`. It is made for large mixture-of-experts models on small cards: the experts a chat uses most stay on the GPU, and the others wait in RAM. On an RTX 5080 with 16 GB it ran Qwen4-35B-A3B at about 290 tokens per second in a chat, and read a prompt of 25K tokens in 1.3 seconds.

llama-toolchest can run Basalt for you, in containers of its own, next to the router and the generation backends. You manage these [instances](#instances) on the Server page, and [download their models](#files) from Hugging Face. You can also run Basalt yourself and send requests to it as an [external endpoint](endpoints.md#basalt).

## What you need { #needs }

- **An NVIDIA Blackwell GPU.** An instance uses one GPU. Other GPUs in the same machine do not matter.
- **NVIDIA driver 580 or newer**, and the NVIDIA Container Toolkit with its CDI file. `nvidia-ctk cdi list` shows the GPUs that containers can use.
- **Docker 25 or newer, or Podman 5.4 or newer.** If toolchest itself runs in a Docker container, it needs Docker 26 or newer. Older versions cannot give an NVIDIA GPU to a container that toolchest starts, so an instance does not start there. Ubuntu 24.04 and Debian 12 have an older Podman; use Docker on them.
- **Access to that container engine.** It is the same access Radiance, ACE Music and Strata use. Allow it when `setup.sh` asks, or run `./setup.sh install --radiance-socket`. [Access to the container engine](radiance.md#engine-access) has the details, and says what this access allows. If toolchest is installed on the host, see also [Host installs](#host-install).
- **RAM for the experts.** What does not fit on the GPU goes to RAM: about 17 GiB for Qwen4-35B-A3B on a 16 GB card. A model that is larger than both still runs, but slower; see [Models larger than memory](#larger-than-memory).
- **About 6 GB of disk** for the image, and room for the model files.

Then turn on **Basalt (experimental)** in [Settings](settings.md#basalt). The switch shows only on machines with a Blackwell GPU.

### Host installs { #host-install }

Basalt runs in containers also when toolchest itself is [installed on the host](../manual-install.md#radiance-instances). `./setup.sh install --host` asks about the access to the container engine. With yes, it takes Podman if that is installed and new enough, and Docker if not, and writes the engine's socket into the service's settings.

- **Docker** needs your user in the `docker` group, unless toolchest runs as a system service. That group is root access to the machine.
- **Port.** Each instance listens on a port of the generation port range, on `127.0.0.1` only. Other machines cannot reach it; they use toolchest's own address.
- **Stopping.** When the service stops, it stops its Basalt containers too. If toolchest is killed, a container can keep running and hold the GPU. The next start of toolchest removes it.
- **Logging out.** A user service stops when you log out, and the instances with it, unless you allow it to stay: `sudo loginctl enable-linger $USER`.

A host install was tested with Docker 29 on Ubuntu 24.04. Podman 5.4 was tested as root; rootless Podman 5.4 or newer should work in the same way, but was not tested with a GPU.

## Model files { #files }

A Basalt model is a *pack*: one `.basalt` file that holds everything, or a few files for a very large model (see [Packs in several files](#parts)).

### Download a model { #download }

With Basalt on, the [Download Models](download-models.md) page has a **Models** tab with a Basalt badge. It starts with the packs that are tested with toolchest. The instance dialog fills in the settings of a tested pack when you choose it:

| Pack | Size | Context | KV cache |
| --- | --- | --- | --- |
| `Qwen4-35B-A3B-NVFP4.basalt` from `jesdga/Qwen4-35B-A3B-Basalt` | 34.4 GB | 256K | `int8` |
| `Qwen4-35B-A3B-STQ-3.000bpw-16GB.basalt` from `florian862-art/Qwen4-35B-A3B-STQ-Basalt` | 28.5 GB | 256K | `int8` |
| `Inkling-2-Mini-NVFP4-MX8.basalt` from `jesdga/Inkling-2-Mini-Basalt` | 19.6 GB | 256K | `fp8` |
| `Gemma-4-26B-A4B-it-NVFP4-F8.basalt` from `jesdga/Gemma-4-Basalt` | 18.4 GB | 256K | `fp8` |
| `Muse-Glimmer-1.5-30B-STQ-3.00bpw-Attn3.50.basalt` from `florian862-art/Muse-Glimmer-1.5-30B-STQ-Basalt` | 14.9 GB | 64K | `int8` |
| `Qwen3.8-FN-NVFP4-DQ8.basalt` from `jesdga/Qwen3.8-Flash-Next-Basalt` | 132.4 GB | 256K | `int8` |

All of them read images on the GPU, use tools and think. The context is the largest of 32K, 64K, 128K and 256K that worked on an RTX 5080 (16 GB) with 64 GB of RAM. A card with less memory may need a smaller one. Qwen3.8 Flash-Next has a license of its own, which asks some businesses for a separate license; read it on its page.

On that machine, with Basalt 0.11.0, one request at a time and the settings above, they gave:

| Model | GPU | RAM | Chat | Code | Story | Long prompt | Load and first answer |
| --- | --- | --- | --- | --- | --- | --- | --- |
| Qwen4-35B-A3B NVFP4 | 14.8 GiB | 17.2 GiB | 293 | 472 | 283 | 25K in 1.3 s | 13 s |
| Qwen4-35B-A3B STQ 3.0 bpw | 14.8 GiB | 11.7 GiB | 318 | 578 | 306 | 25K in 2.2 s | 13 s |
| Inkling 2 Mini | 15.2 GiB | 10.3 GiB | 146 | 178 | 151 | 20K in 2.4 s | 13 s |
| Gemma 4 26B A4B | 13.1 GiB | 4.5 GiB | 253 | 330 | 240 | 25K in 3.1 s | 9 s |
| Muse Glimmer 1.5 30B | 13.8 GiB | none | 122 | 238 | 124 | 18K in 6.4 s | 5 s |
| Qwen3.8 Flash-Next | 14.7 GiB | 45.4 GiB, and 10.2 GiB on the disk | 56 | 49 | 64 | 25K in 12.6 s | 27 to 36 s |

*Chat*, *Code* and *Story* are tokens per second for three kinds of answers. Basalt drafts tokens ahead, and that helps most with predictable text such as code. The long prompt is the same text for each model, which counts it in its own tokens.

Below them is a search of Hugging Face for repos tagged `basalt`. It starts with the most downloaded ones. One search reads 100 repos, and Hugging Face has more, so type a name to find the others. These packs come from many publishers and are not tested with toolchest. Each result shows the repo's license. *Own license* means that the repo has terms of its own, so read them there. **Models** lists the packs of a repo with their sizes.

The page also says how much VRAM and RAM this machine has, to compare a pack's size with. It does not say whether a pack fits. Basalt decides what goes where when it loads the model, and a pack that is [larger than both](#larger-than-memory) still runs. Such a pack has a note.

A download goes to `basalt/<Owner>--<repo>/` in the models folder. It is refused when the disk does not have enough free space. You can pause it on the Models page. After a restart of toolchest it goes on by itself, if Basalt is still on.

### Models on the disk { #on-disk }

The **Basalt** tab of the [Models](models.md) page lists the packs, with their repo, their size and the instances that use them.

- **Add to an instance** opens the dialog of a new or an existing instance, with the pack as one more model. Nothing changes until you save. A pack that an instance uses already does not have this menu; choose its file in the dialog instead.
- **Resume** goes on with a download that stopped.
- **Delete** removes the files of the pack, also of an unfinished one. A pack that an instance uses cannot be deleted: remove the model from the instance first.

You can also copy `.basalt` files into the folder `basalt/` yourself, or into any folder in it. They show in the same list. Their repo is not known, unless the folder has the name `<Owner>--<repo>`.

### Packs in several files { #parts }

Hugging Face takes no file larger than 500 GB, so the largest models come in parts: `NAME-01.basalt`, `NAME-02.basalt` and so on. Toolchest shows and handles them as one pack, under the name of the first file. A download gets all parts, and *Delete* removes all of them. If you copy such a pack yourself, keep its parts together in one folder.

## Instances { #instances }

An instance is one Basalt server in its own container, named `llama-toolchest-basalt-<instance>`, on one whole GPU. With the switch on, the Server page has a **Basalt** tab that lists them. Each row has Start or Stop, and a **⋯** menu with Restart, Logs, Edit, Lock or Unlock, [Roll back](#updates) and Delete. The log of one instance shows under the list.

A row shows the state of each model and its context. While a model is loaded, the row also shows where it is: the GPU memory in use, the experts in RAM, and what is [on the disk](#larger-than-memory).

### Add an instance { #add }

**Add instance** opens the dialog. When you press the button at the end of it, toolchest gets the image if it is not there yet, and Basalt checks the settings. The first pull can take several minutes. A setting that Basalt refuses brings the dialog back with its message, and nothing is saved. Then press **Start** in the new row.

- **Name**: the instance's name, with lowercase letters, digits, `.`, `_` and `-`. Clients do not use it.
- **GPU**: the list has the Blackwell GPUs only, and says what uses each one now. You can choose a GPU that is in use, but the instance starts only when it is free.
- **Image**: the version of Basalt. A new instance gets the default one, which this version of toolchest was tested with. **Other image…** takes the full name of any image, such as one you built yourself. See [Updates and roll back](#updates).
- **Port** (host installs only): the instance's port on `127.0.0.1`, from the generation port range. Empty means automatic.
- **Start with llama-toolchest** and **Idle stop**: see [Sharing the GPU](#sharing).
- **Extra settings for the instance (JSON)**: more settings for all its models, as an object with the sections `server` and `engine`. For example, `{"engine": {"resident-budget-gib": 24}}`.

Each model has these fields:

- **Model file**: one of the [packs on the disk](#on-disk).
- **Name**: what clients send as `model`. No other model, instance or endpoint may use it.
- **Context (K tokens)**: the longest prompt and reply together. A new row has 32, which is 32,768 tokens. An empty field means Basalt's default of 8,192 tokens, which is short for a chat with tools.
- **KV cache format**: a smaller format such as `int8` leaves more of the GPU for the model. Empty means Basalt's default. A model may not have every format, and the check does not find that. It shows when the model loads: see [Troubleshooting](#troubleshooting).
- **Image input**: *On the GPU* or *On the CPU* lets the model read images, if its pack can. The CPU is slow, but uses no GPU memory.
- **Extra settings (JSON)**: more settings for this model, as an object. For example, `{"max-running": 4}` lets it answer four requests at once.

The link under each JSON box opens Basalt's list of settings. Some settings are toolchest's own, such as the port and the GPU, and it refuses them in the boxes.

You can edit an instance while it runs. The dialog then asks before it saves, because most changes restart the instance.

### Several models in one instance { #several-models }

An instance can have several models, but it has only one loaded at a time. A request that names another one makes Basalt swap: it unloads the first model and loads the second, while the request waits. On an RTX 5080, a swap to Qwen4-35B-A3B took about 13 seconds, and one to Gemma 4 26B about 10. The lists of models can show the state from before a swap for up to 10 seconds. To load a model before the first request for it, press the load icon next to its name in [Available Models](server.md#available-models).

### Updates and roll back { #updates }

Each instance stays on its version of Basalt until you change it. Toolchest builds and publishes the images itself, as `ghcr.io/tmac1973/basalt:<version>`, so a new Basalt release can take some time to appear.

When a newer version is there, the row of the instance shows an **Update to …** button. Toolchest gets the new image and lets it check the instance's settings while the old version keeps running. Only then does it restart a running instance on the new version. A stopped instance stays stopped.

If the new version refuses the settings, nothing changes and the dialog opens with Basalt's message. Change the settings there and save, or close the dialog to stay on the old version. A Basalt release can remove or rename settings, so this can happen when you use the JSON boxes.

After any change of the image, **Roll back** in the **⋯** menu returns to the one before, with the same check. It changes only the image: settings you changed in the meantime stay. Roll back again to go forward.

You can also pick a version yourself: edit the instance and choose it under **Image**. An instance with an image from somewhere else gets no Update button. The update does not change the default for new instances, which comes with toolchest.

Old images stay on the disk, at about 6 GB each. To free the space, remove one that no instance needs, for example with `docker image rm ghcr.io/tmac1973/basalt:0.11.0`.

## Sharing the GPU { #sharing }

A running instance holds its whole GPU, as a [Radiance instance](radiance.md#whole-gpus) does. Nothing else is placed there, and an instance does not start while something else holds the GPU. Idle models of llama-server are the exception: a start unloads them. A generation instance that is stopped can still hold the GPU: with eviction off, its reservation stays. Then disable that instance, or turn on [eviction](../gpu/taking-turns.md).

With an **idle stop**, toolchest stops the instance after that many minutes without a request, or up to a minute later, which frees the GPU and the RAM. The next request for one of its models starts it again. On an RTX 5080, such a request for Qwen4-35B-A3B got its first token after about 14 seconds. An LLM load or a generation job that needs the GPU can stop it sooner, after two idle minutes. An instance that you stop with the Stop button stays stopped: a request does not start it. Toolchest forgets this when it restarts.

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
| Qwen3.8 Flash-Next (132 GB), RTX 5080, 64 GB of RAM, NVMe disk | 10.2 GiB | 49 to 64 tokens per second |
| DeepSeek V4.1 Flash, measured by Basalt's author | 173 GiB | 2.8 tokens per second |

Keep the models folder on an NVMe disk for such a model. To limit the RAM that Basalt takes, set `resident-budget-gib` in the extra settings. More of the model then stays on the disk.

## Troubleshooting { #troubleshooting }

**The tab says that no container engine answered.** Toolchest has no access to Docker or Podman. On a container install, run `./setup.sh install --radiance-socket`. On a host install, check that the engine runs, and that your user can use it: `docker ps` must work without `sudo`. See [What you need](#needs).

**"… cannot give an NVIDIA GPU to the containers that llama-toolchest starts."** The Docker or Podman that toolchest found is too old. Update it, or use the other one. On a host install with both, name the socket of the one to use in the service's settings; see [Manual install](../manual-install.md#radiance-instances).

**"Docker has CDI devices turned off."** Docker before 28.3 needs a setting before a container can get a GPU by its CDI name. Run `./setup.sh install` again, which turns it on, or [do it yourself](../getting-started.md#docker-nvidia). Then start the instance again.

**"The container engine has no CDI file for the NVIDIA GPUs."** The engine finds the GPU in a file that the NVIDIA Container Toolkit writes. Install the toolkit, then write the file and check it:

```sh
sudo nvidia-ctk cdi generate --output=/etc/cdi/nvidia.yaml
nvidia-ctk cdi list    # shows nvidia.com/gpu=0, ...
```

Then start the instance again. After a driver update, write the file again if the toolkit does not do it at boot.

**The instance goes to `failed`.** Point at the state to read the reason. The log, from the row's menu, has the rest. Toolchest writes the reason to its own log too, so it is still there after a restart.

**The log has a CUDA error at the start.** Look at the driver's version with `nvidia-smi`. Basalt needs 580 or newer. Update the driver on the host, restart the machine, and start the instance again.

**An update is refused with a message about a setting.** The new version of Basalt does not know the setting any more, or wants another value. The instance stays on its old version and keeps running. See [Updates and roll back](#updates).

**There is no Update button.** Toolchest offers an update only for its own image, and only when a newer version is published. It reads the list from GitHub's registry, `ghcr.io`, every 10 minutes. When it cannot, the **Image** field of the dialog says why.

**A request answers that `--max-context` needs more memory than is available.** The context does not fit on the GPU next to the model. The answer says how much is missing. Make the context smaller, or choose a smaller KV cache format. A dense model such as Muse Glimmer has to fit on the GPU whole, so it leaves less room than a mixture-of-experts model.

**The page lost its connection when an instance started.** On a container install, the first start connects toolchest's container to the network of its instances. Docker older than version 28 then drops the connections that are open, so a running download or answer can break. The start itself goes on: load the page again. Docker 28 and newer keep the connections.

**A request answers HTTP 503 and names KV cache formats.** The model does not have the format in its **KV cache format** field. The answer lists the formats it has. Choose one of them, or empty the field.

**A model is slow.** Look at the row. A large part on the disk is slow, and it means that there was too little free RAM when the model loaded. Stop programs that use much RAM, then restart the instance. See [Models larger than memory](#larger-than-memory).

**The model runs out of context early.** Look at the context in the row. An empty field means only 8,192 tokens.

Scripts can manage instances too: see [the Basalt instances API](../api.md#basalt-api).
