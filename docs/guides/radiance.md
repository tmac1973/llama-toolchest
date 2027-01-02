# Radiance (experimental)

[Radiance](https://git.radiance.stilldeadco.de/radiance/radiance-ro) is an inference server for AMD GPUs. It has its own kernels for RDNA4 and RDNA3 cards and its own model format, `.rad`, and one Radiance server can serve several models at once, loading each one when a request names it. On one Radeon AI PRO R9700 it ran Inkling 2 Mini about 3 to 8 times faster at generation, and about 8 times faster at prompt reading, than llama.cpp did (measured on issue #746).

llama-toolchest can run Radiance for you: in containers of its own, on whole GPUs, next to the router and the generation backends. You manage these [instances](#instances) on the Server page, and [download their models](#models) from Hugging Face. You can also run Radiance yourself and route models to it as an [external endpoint](endpoints.md).

## Turn it on { #turn-on }

In Settings (`/settings`), turn on **Radiance (experimental)**. The switch shows only on machines that can run Radiance (see [Supported GPUs](#gpus)).

While the switch is on, toolchest treats Radiance like the generation backends and the llama.cpp forks: it runs servers that hold GPU memory the llama-server router cannot see. So with eviction set to llama.cpp, toolchest decides what to unload instead (see [Eviction](../gpu/eviction.md#modes)). That takes effect at the next server start.

## Give toolchest access to the container engine { #engine-access }

To start Radiance containers, toolchest needs the container engine's API socket: Docker's, or Podman's. [ACE Music](acemusic.md), [Basalt](basalt.md) and [Strata](strata.md) use the same access. On a container install, `setup.sh install` asks once, on machines with AMD or NVIDIA GPUs:

> Let llama-toolchest start Radiance, ACE Music and Strata containers?

On an NVIDIA machine the question names ACE Music, [Basalt](basalt.md) and [Strata](strata.md), since Radiance needs AMD GPUs.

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

### Host installs { #host-install }

A host install (`./setup.sh install --host`) runs toolchest as a systemd service, not in a container, but Radiance (and its `rad-convert` model converter) still runs in containers. On machines with AMD or NVIDIA GPUs, `install --host` asks the same question; if an RDNA4 (such as R9700) or RDNA3 GPU is detected and neither Podman nor Docker is installed yet, it offers (opt-in, default no) to install rootless Podman and enable `podman.socket`. With yes, setup.sh picks Podman when it is installed (else Docker, and also when Podman is older than 5.4 on an NVIDIA machine), starts Podman's socket unit if needed, and writes the socket path into the unit's override (`llama-toolchest.service.d/override.conf`) as `Environment=LLAMA_TOOLCHEST_ENGINE_SOCKET=…`. A later `install --host` keeps the answer as its default.

- **Rootless Podman** is the recommended engine here too: the socket is your own user's.
- **Docker** on a user install: your user must be in the `docker` group to reach the socket, and that group is root access to the machine. setup.sh does not add you. If you are not in it, it prints `sudo usermod -aG docker <you>` and leaves Radiance off; run setup.sh again after you log in again.
- A system install runs as root, so it reaches Docker's or rootful Podman's socket without a group.

A hand-run binary finds the socket on its own, in this order: `LLAMA_TOOLCHEST_ENGINE_SOCKET`, then Podman's user socket, `/run/podman/podman.sock` and `/var/run/docker.sock`.

On a host install, Radiance containers run on the host network. Each instance listens on its own port of `127.0.0.1` (only processes on this machine reach it, and its API key guards it), taken from the generation port range like a generation instance's; the dialog has a **Port** field. The containers bind-mount the models folder and the instance's config folder read-only at their own paths; a models folder that is a symlink is mounted from its target. On a host where SELinux enforces (Fedora, RHEL), the containers run with SELinux labels off (`label=disable`), since the folders they read, usually in your home, are not labelled for containers. They keep the seccomp profile.

## Radiance instances { #instances }

An instance is one Radiance server that toolchest runs in its own container, named `llama-toolchest-radiance-<instance>`, on one or more whole GPUs. It serves the model entries you give it.

With the switch on, the Server page has a **Radiance** tab. It lists each instance with its GPUs, its models (each with its [context](#context) and what fits), its image and its state. Each row has Start or Stop, and a **⋯** menu with Restart, Logs, Lock or Unlock, Edit, Roll back and Delete (each where it applies). The log of one instance shows under the list; choose the instance there, or press Logs in its menu. The copy button next to a model's name copies the name clients send in the `model` field. Under a running instance sits a small table of its models, read from Radiance's `/admin/fleet`: whether each one is resident, parked or cold, the GPU memory it holds, and its requests in flight and waiting. A multi-GPU instance also shows what Radiance says about direct memory access between its GPUs; without it, data between them goes through host memory, which is slower.

If toolchest cannot reach the container engine, the section says why and how to give it access instead.

### The instance dialog { #dialog }

**Add instance** opens the dialog. Point at a field to see what it does.

- **Name**, used for the instance and its container (`llama-toolchest-radiance-<name>`). You can rename an instance later in **Edit**; changing the name of a running instance restarts its container under the new name without affecting API clients, which address model names rather than the instance name. A name may have lowercase letters, digits, `.`, `_` and `-`. The names `.` and `..` are refused, because the name is also the name of the instance's folder under `<data>/radiance/`, and so are `convert` and `seccomp-radiance.json`, which toolchest uses there itself.
- **Image**: a Radiance tag from Docker Hub, newest first, or **Other image** for a local build such as `radiance:2.4.1`, or for the [image a model card names](#card-image). A name can end in a tag or in a digest (`@sha256:…`).
- **GPUs**: Radiance uses each chosen GPU whole. GPUs that something else uses are greyed out, and their tooltip says what. A GPU that only idle router models use stays free to pick; it says "idle models unload", and its tooltip names them. Integrated GPUs are left out when the machine has a discrete one.
- **Start with llama-toolchest**, and [**Idle stop**](#idle-stop) in minutes.
- **Models**: one card per model, with the model file (every `.rad` file and checkpoint folder found under `<models>/rad/`, or **Other** to type a path), the name clients send, `tp` (how many of the instance's GPUs the model is split over), the [context](#context) in K tokens, and **Extra YAML** for the model's entry. An instance can have several; see [Several models in one instance](#several-models). **Add model** adds one. Pick a file you downloaded, and toolchest shows the settings that its publisher wrote in the [model card](#card-settings) below it. **Use these** fills them in, and puts the ones for the whole instance in the Instance YAML. With no model on the disk yet, a link takes you to where you can [get one](#models). You cannot save an instance while one of its files is still downloading.

**Advanced** holds the settings most instances never need. While it is closed, its line names the ones you have set:

- **Plugins**: a [plugin set](#plugins) for models that the image cannot load by itself, or **None**.
- **Port** (host installs only): the port of `127.0.0.1` the instance listens on, in the generation port range. Empty gives the lowest free one.
- **Allow io_uring** turns SELinux labels off for this container, so Radiance can use io_uring, which is faster for some models. Leave it off unless you need it.
- **Instance YAML**, merged into Radiance's config file: `memory`, `scheduler`, `plugin-options`, `defaults` and so on. toolchest writes `cards` and `server` itself. The one key of `server` you can set is `kernels`, the kernel libraries Radiance loads, in order: `server: {kernels: "libr4d,spechub"}`. It wins over `RADIANCE_KERNELS` in the Environment. toolchest leaves 160 MiB free on each GPU (`memory.gpu-headroom-mib`) unless you set another number, or set `memory.gpu-memory-mib`, which Radiance doesn't accept together with a headroom. [Settings from the model card](#card-settings) can fill in some of this for you.
- **Environment**: extra environment variables for the container, one `NAME=value` per line. Some model cards ask for one, such as `RADIANCE_DS41_CHAIN=1` for DeepSeek-V4.1 models. Blank lines and lines starting with `#` are skipped. You cannot set the variables toolchest sets itself (`RADIANCE_API_KEY`) or ones that pick the GPUs (`ROCR_VISIBLE_DEVICES`, `HIP_VISIBLE_DEVICES`, `GPU_DEVICE_ORDINAL`, `CUDA_VISIBLE_DEVICES`): choose the GPUs above instead. The `radiance --check` run on save gets the same variables. A value whose name contains `TOKEN`, `SECRET`, `PASSWORD`, `KEY`, `CREDENTIAL` or `AUTH` shows as `********`, here and in the API. Leave that line as it is to keep the stored value.

Above the save button, the dialog says when a model has no plugin that can load it, which a save refuses (see below). It also warns, without stopping you, when Radiance has no tuned kernels for your GPUs, when the host may be short of RAM (8 GiB that Radiance keeps free, plus each model's `host-pool-mib`), when an instance has several GPUs but every model has `tp: 1`, and when a model's context is more than [what fits](#context).

It checks a kernel order too, once the image is on the disk. Radiance loads only the libraries on the list, and a name it can't find is just a line in its log. So the dialog names each library that neither the image nor the plugin set has, and tells you when the list leaves out all kernel libraries of the plugin set you chose.

When you save, toolchest pulls the image if it does not have it yet (the dialog shows the progress). Then it makes two checks in short-lived containers, without GPUs or a network:

1. **Can Radiance load the models?** Radiance loads a model with a plugin for the model's architecture and quantisation. Toolchest reads both from the header of each `.rad` file, and compares them with the plugins that `rad-info --plugins` lists for the image and the instance's [plugin set](#plugins). A set that Radiance refuses, or that is no longer on the disk, stops the save too.
2. **Does Radiance take the config?** This is `radiance --check` on the new config.

If one of them fails, the dialog stays open with the reason, nothing is saved, and a running instance keeps running. An edit through the API with `PUT` and the **Update** button make the same checks; adding an instance with `POST` as JSON makes neither.

The first check says nothing when it cannot be sure: for a checkpoint folder, a file that is not there yet or has a header toolchest cannot read, an `fp8_e4m3` file (Radiance has more than one way to load those), and an image that does not list its plugins.

### Several models in one instance { #several-models }

One instance can serve several models side by side. Each row's name shows in `/v1/models` and in the Available Models card on the Server page, and the proxy sends a request for that name to the instance. Clients pick a model with the `model` field, as for any other model.

Radiance decides what is on the GPUs, not toolchest. When the instance starts, Radiance warms up: it loads every model in turn, fills free VRAM first and then host RAM. When the next model does not fit next to the ones already loaded, Radiance parks one of them to make room. So two models that cannot share the GPUs both load once at start, and the one loaded last stays resident. The one parked first waits for a request.

Parking is quick. Radiance drops the weights it can read from the `.rad` file again, and copies the rest to host RAM. When a request names a parked model, Radiance parks the resident model and restores the parked one. A restore is faster than a load from cold.

To load a model before anyone asks for it, press its load icon in the Available Models card. The icon shows for a parked or cold model of a running instance. Radiance parks another model of the instance if it needs the room, and the card shows the model as loading until it is ready.

The table under a running instance shows each model as resident, parked or cold. A request for a cold model waits for its load, which can take minutes; it often gets a `503` with `Retry-After` first (see [Idle stop and lock](#idle-stop)).

You can steer this with Radiance's own settings:

| Setting | Where | What it does |
|---|---|---|
| `scheduler.warm-up: false` | Instance YAML | Loads nothing at start. The first request for a model loads it. |
| `priority: N` | the model's Extra YAML | A model with a higher number keeps its VRAM before a model with a lower number. |
| `pin: true` | the model's Extra YAML | The model never leaves VRAM. Do not pin models that cannot share the GPUs. |
| `ttl: 30m` | the model's Extra YAML | Parks the model after this long with no requests. |
| `park: ram`, `disk` or `unload` | the model's Extra YAML | Where a parked model goes. |

These are the names in Radiance 2.14.0. `radiance --help` lists them for your image.

toolchest sets no limit on how many models an instance has. Each model must fit on its own `tp` GPUs. The host RAM warning adds up the `host-pool-mib` of every model, and saving runs `radiance --check` on the whole config.

### Settings from the model card { #card-settings }

A model you download comes with files, but without settings. When you pick its file in a model row, toolchest reads the serve settings its publisher wrote, and shows them under the file. It looks in these places:

1. A YAML block in the model card with a `models:` entry, as in a Radiance config file. When the block has several entries, toolchest takes the one whose `model` is your file.
2. Otherwise, a `radiance --model … --tp …` command line in the card. Its flags have the same names as the config keys, so `--max-model-len 65536` becomes `max-model-len: 65536`.
3. The Radiance config files in the repo, such as `model-tp1.radiance.yaml`.

When there is more than one, toolchest [picks the best fit](#card-configs) and lets you choose another.

This is plain parsing. Nothing is guessed, and no language model reads the card. In a sample of the 300 repos tagged `radiance` in December 2026, about three in four had settings toolchest could read this way.

**Use these** puts the settings in the row: `tp`, the context, and the other model keys as the row's Extra YAML, which it replaces. It fills in the name only when the row has none. Nothing changes until you press it, and saving still runs `radiance --check`.

Some settings belong to the whole instance, so they go into the [Instance YAML](#dialog) instead:

- `memory.gpu-headroom-mib`, the VRAM left free on each GPU;
- the `scheduler` keys, such as `load-timeout`;
- `server.kernels`, the kernel order. A `--kernels` flag counts, and so does `RADIANCE_KERNELS=…` in the card's command;
- the options of each plugin under `plugin-options`.

They're only added. If you already have a different value for one of them, yours stays, and a line under the button shows both: "Your scheduler.load-timeout stays 3600s. The card has 1800s." That also covers two settings that would clash with the card's: `memory.gpu-memory-mib`, which Radiance refuses next to a headroom, and `RADIANCE_KERNELS` in the Environment. Your comments and the order of your keys stay as well. In an instance with several models, remember that these settings apply to all of them.

When the card mentions the [radiance-ktq](#radiance-ktq) plugin set and the file does not say itself that it needs it, a note under the file tells you. It is only a hint: cards also name the set for other files of the repo. Try it when the model does not start.

Some keys are left out. **Details** lists them under **Not used**, with the reason, and shows what the publisher wrote:

- keys toolchest sets itself, such as `model`, `host` and `port` (these are not listed);
- the other `memory` keys, such as `host-mib`, because they depend on the publisher's machine. Add them to the Instance YAML yourself if they suit yours;
- keys whose value is a path, such as `override-chat-template`, because the path is on the publisher's machine. The exception is a path that names a file of the model's repo: see [Files the settings name](#companion-files);
- `prefix-cache-save`, a file Radiance writes, so it is never matched to a file of the repo;
- keys that need another part of the publisher's setup. `prefix-cache-ttl-stop` needs `prefix-cache-save`. `edit-lora`, `max-lora-rank` and `lora-target-modules` need a [LoRA adapter](#companion-files) that `lora` sets up. `prefill-model`, `handoff-…` and `aligner` work with a second model. Radiance refuses most of them, and the whole config with them, when that part is missing. toolchest downloads no files for them either;
- test and debug keys (`diagnose`, `autodiagnose`, `debug-…`, `kld-…`);
- keys that Radiance 2.14.0 does not list. A newer Radiance or a fork may take them. When the card names an image of its own, **Use these** can [add them for you](#card-image); otherwise add them to the Extra YAML yourself if your image has them. When such a key names a file of the repo, the line shows the path of [the downloaded copy](#companion-files), ready to paste.

toolchest knows the keys of Radiance 2.14.0, whatever image the instance runs, so **Use these** can put a key in the Extra YAML that an older image does not have. `prefill-staging`, for example, is in 2.14.0 but not in 2.13.0. Radiance then refuses the config when you save, and the dialog names the key and the image; nothing changes until you remove the key or pick a newer image. It works the other way too: `long-prefill-token-threshold`, `mixed-step-target-ms` and `prefill-room-gate` were in 2.4.1 and are gone from 2.14.0, so toolchest leaves them out. `kv-resident`, the old name of `kv-streaming`, still works and is applied as it stands.

#### Several configs for one model { #card-configs }

Some repos have a config for each kind of machine: one for two GPUs and one for four, or one for 128 GiB of RAM and one for 192. **Publisher's settings** is then a list. Its first entry, **Best fit**, is the config that suits your machine, and the others follow with their `tp` and context. Pick one to see its settings, then press **Use these**.

toolchest compares each config with the GPUs you ticked and with the RAM of the machine:

- **GPUs.** A config that needs more GPUs than you ticked is never the best fit while another one fits. Of those that fit, the one that uses the most GPUs wins. With no GPU ticked, all GPUs of the machine count.
- **GPU memory and RAM.** The same goes for memory. What a config needs comes from its `memory` keys or from its file name, where publishers write `32gb` for the memory of one GPU and `192gib` for the RAM. A config that says neither counts as one that fits.
- **The model card.** Settings in the card itself win over the files, as long as they fit your machine.

An entry that doesn't fit says what is missing, such as "needs more RAM". You can still pick it. If nothing in the repo fits, the best fit is the config that comes closest, with the same remark.

The best fit changes when you tick other GPUs. A config you picked yourself stays until you choose another model file. Either way, the fields of the row change only when you press **Use these**.

The list has only configs for the file you chose. If the repo has none for it, toolchest shows the best one it has for another file, as a starting point.

#### An image of its own { #card-image }

Some publishers run their model on an image other than `stilldeadcode/radiance`: a fork with faster kernels for their cards, or a build with a plugin the stock image doesn't have. When the card names such an image, the dialog shows it under the file as **Publisher's image**, whether or not the card has settings as well.

**Use this image** puts the name in the **Image** field, under **Other image…**. Nothing is downloaded or saved at that point. Saving the instance pulls the image and then makes [the same checks](#dialog) as for any other. Think before you press it: the image is code from a third party, and every model of the instance will run on it. See [Security](#security).

A fork often has settings that stock Radiance refuses, such as `place-shadow-slots`. **Details** lists them as "Only with the publisher's image". **Use these** leaves them out while the instance has another image, and takes them along once the **Image** field has the one from the card, in any version. So choose the image first. If you pressed **Use these** before that, a line reminds you to press it again. Paths on the publisher's machine stay out in both cases, unless they name a [file of the repo](#companion-files).

Sometimes the name belongs to an image that only exists on the publisher's machine, such as `localhost/radiance:dev` or `radiance:latest`. It can't be downloaded, so there is no button, only a note with a link to the card, which may say how to build it. If you do build it, type its name under **Other image…**.

toolchest looks for a name with a tag or a digest in the card's `docker` and `podman` commands and `image:` lines first, then in its text. It reads names, not sentences, so check the card when something looks odd. A name in a card is no promise either: some of these images are private or already deleted. toolchest asks the image's registry, and when it refuses, a red line says that a download will probably fail. The button stays, because your container engine may have a login that toolchest doesn't know about. Without one, the save stops with the registry's error. Registries on your own network aren't asked, since anyone can write a name into a card.

#### Files the settings name { #companion-files }

Some publishers ship files that their settings point to, next to the `.rad` file: a chat template for `override-chat-template`, or an expert profile for `expert-profile`. Their settings give the path the file had on their own machine, often `/models/<file>`. When such a path names a file in the repo, matched by its path in the repo or, failing that, by a unique file name, toolchest treats it as part of the model:

- downloading the `.rad` file downloads those files too, into the same folder;
- the settings point to that copy, so **Use these** puts a path in the Extra YAML that the instance can read;
- **Details** lists them, and a red line says when some are not on the disk yet, for example for a model downloaded before toolchest did this. Its tooltip has their names. **Update** on the model's row of the Models page downloads them, and later checks them for changes like the model itself.

Three cases need more than a matching path:

- **A setting toolchest does not know.** Forks add settings of their own, such as `draft-confidence` for a DeepSeek V4.1 build. The file downloads with the model, but **Use these** leaves the setting out, because the stock image refuses a setting it does not have. **Details** lists it with the path of the copy: add that line to the Extra YAML when your instance runs the fork's image.
- **An expert profile with an old name.** Some cards name an `expert-profile` that the repo does not have, because the publisher renamed it for the upload. toolchest then takes the profile with the model's name: `model.profile.json` for `model.rad`.
- **LoRA adapters.** `lora` holds a name and a path, `turbo=/models/turbo.safetensors`, or a list of them. toolchest changes the path and keeps the name. It takes a list only when the repo has the file of every adapter in it, and otherwise leaves the whole setting out. A value without a name is left out too, because Radiance refuses it. `edit-lora`, the adapter for image edits, comes along when it names one of these adapters. `max-lora-rank` and `lora-target-modules` come along with `lora`, or without it when the publisher sets `max-loras`.

When the repo has [several configs](#card-configs) for the model, the files of all of them download, so you can switch to another config later.

When neither the card nor the repo gives `tp`, toolchest estimates it from the file size: the fewest GPUs on which the model takes at most 80 % of the smallest card. The dialog says when `tp` is an estimate, and warns when the model needs more GPUs than this machine has. It also warns when the publisher's `tp` is more than the GPUs this machine has. **Use these** then sets `tp` to the number of GPUs there are, and the warning says whether the model fits on them by its file size. It may need a shorter context there than on the publisher's machine.

Model cards and repo files are cached for a day. An [Update check](#model-update) of the model reads them again, so the dialog then shows what the publisher has changed since.

### Context { #context }

A model's **Context** is the longest prompt and reply together, entered in K tokens: `256` is 256K, 262,144 tokens. Decimals work, so `195.3125` is 200,000 tokens. Radiance's `max-model-len` gets the number of tokens. Leave it empty for the model's trained context, Radiance's default.

How much context fits depends on the GPU memory left for the KV cache once the weights are loaded: the GPUs, `tp`, `kv-cache-dtype`, `host-pool-mib` and the other YAML. Radiance works it out when it loads a model, and toolchest picks it up in two places, and remembers it until toolchest restarts:

- when a start fails because the context does not fit, from the numbers Radiance writes in its log;
- while the instance runs, from Radiance's metrics for each loaded model.

The **Models** column of the instance table lists each model's name and context, with what Radiance said about it next to it. The Edit dialog has the same in the model's row, with a button that fills in what it suggests:

| The table shows | What it means | The dialog offers |
| --- | --- | --- |
| **fits …K** | The context fits, and this is the most that does. | **Use …K** |
| **…K usable** | The model works, with a cache [a little smaller than the context](#context-gap). | Nothing: leave the context as it is |
| **only …K fits**, in red | The context is too large. The model does not start, or refuses longer prompts. | **Use …K** |
| **needs max-num-seqs …**, in red | The model does not start, because of the memory that [every sequence takes](#sequences). | **Use max-num-seqs …** |
| **does not fit**, in red | The model's experts do not fit on the GPUs, whatever the context. | Nothing: use more GPUs with a higher `tp`, or a larger `host-pool-mib` |

This is only shown while the model's settings and the instance's GPUs and YAML are the same as when Radiance reported it.

To find the most a model can take, set a large context, save, and start the instance (or, when it is running, send the model one request so it loads). If the context was too large, the start fails and the table says what to change; press the button in the dialog and start again. A context from one failed start is an estimate, shown as **about …K**, because part of the cache does not grow with the context. If the model still does not start, the two starts together give a context that fits. Radiance never makes the cache larger than `max-num-seqs` sequences of the context set, so when the cache reached that size the dialog says **At least …K fits**: set a larger context and start again.

What fits can be moved:

- `kv-cache-dtype: i8` in the model's Extra YAML halves what each token costs, so about twice the context fits. Every model takes it; Radiance defaults to bf16 because i8 changes the output slightly.
- A model with experts (MoE) keeps on the card the experts that its pinned host pool cannot hold. A larger `host-pool-mib` moves experts to host memory and leaves the cache more room, but generation is slower, because those experts are read over the PCIe link.
- `max-num-seqs` is how many requests run at the same time, 256 when the YAML does not set it. For some models a lower number frees most of the card: see [below](#sequences).

A dense model whose context does not fit still starts: it refuses a prompt longer than its cache, and stops a reply that grows past it. A model with experts does not start at all.

#### When fewer sequences keep the context { #sequences }

Some models need memory for every sequence that Radiance may run, on top of what each token of context costs: recurrent state, and the windows of sliding-window attention. Radiance sets it aside for all `max-num-seqs` sequences, also when you only ever send one request. With the default of 256, that can fill the card on its own.

Inkling 2 Mini on two R9700 cards is an example. At a context of 1024K, 256 sequences take about 26 GiB on each card, and all of the context only 16 GiB. The model does not start, and at half the context it still does not. With `max-num-seqs: 16` it starts with the whole 1024K.

When this is why a start failed, the table says **needs max-num-seqs …** and the dialog's button puts that number in the model's Extra YAML. The number is the largest power of two that leaves room for the context you set. A much smaller context can work too, if you do need that many requests at the same time.

#### When the cache is a little short { #context-gap }

A model can start with a cache that holds a little less than its context. It works, and refuses only the prompts that are longer than its cache. The table shows **…K usable**, and `/v1/models` lists what the cache holds, not the context you set, so clients never send a prompt that Radiance would refuse.

Leave the context as it is. When an instance has several models, Radiance gives each one a share of the card sized for its context, and that share can come out short by the same amount at every context. On two R9700 cards, Qwen4-35B-A3B at about 1M tokens was short by about 9,200 tokens each time: at 1010K the cache held 1001K, and at 983K it held 974K. Lowering the context to what fits only made the share smaller, and the next load was short again. What is lost is under 1% of the context.

Radiance's log suggests a larger `host-pool-mib` to give the cache that room. That moves experts off the card, which makes generation slower, and it is not tested yet whether it closes the gap.

Saving a running instance applies the change:

- a change to the models, or to most of the instance YAML, is sent to Radiance as a reload, and its other models keep running. Each changed model gets up to 30 seconds to finish its requests, then unloads, and its next request loads it again. The save waits for this;
- a change to the GPUs, to io_uring, to the [environment](#dialog) or to a setting Radiance reads only when it starts needs a restart, and the dialog asks whether to restart now (its models unload) or later. Those settings are `server.kernels`, `scheduler.keepalive`, and `host-mib`, `host-floor-mib`, `card-headroom-mib` and `queue-reserve` under `memory`;
- a new image replaces the container straight away.

The same rules apply to an edit through the [API](#api). You never need a restart just to change a model's context: the reload picks it up, and `/v1/models` lists the new context as soon as Radiance does. Radiance lists a cold or parked model without its context, so toolchest normally fills in the one it saw at the model's last load. After a save that changes a model, or the instance's GPUs or YAML, toolchest forgets that figure, and the model shows no context until it loads again rather than an old one. It keeps the model's vision unless the model now points at another file.

## Radiance models { #models }

Radiance loads its own `.rad` files, and for some models a checkpoint folder: a Hugging Face repo with a `config.json` and `safetensors` files, such as Qwen3-ASR or a reranker. toolchest downloads both into `<models>/rad/<Owner>--<repo>/`. The LLM list never shows them, and they do not run on llama-server.

On the **Download Models** page, the **Models** tab (Radiance badge) opens a card with:

- **Models on Hugging Face**: a search of the repos tagged `radiance`. It opens with the models of StillDeadcode, the author of Radiance, newest first. Their models run on the stock image in most cases. To see everyone's, choose **All publishers** in the first filter. A click on a publisher's name in a result shows only the models of that publisher, and adds them to the filter.

    Type part of a name and press **Search**, or pick a kind (chat, image, video, audio or embedding), a tp or another order. When one publisher has no match, **Search all publishers** repeats the same search for all of them. One search reads 500 repos, and more than that carry the tag, so a search of all publishers without a name does not show the last ones. A search of one publisher shows all of theirs.

    Each result shows its kind, the tp it states, downloads, likes and when it last changed. The Hub has no field for tp, so toolchest reads it from tags such as `tp2` and from file names such as `model-tp2.radiance.yaml`. Most repos state no tp, and the tp filter hides them, so choose **Any tp** to see every repo. **Files** lists its `.rad` files with **Download**, as the box below does. Search results come with files only, not settings. When you pick a downloaded file in the instance dialog, toolchest reads its settings from the model card: see [Settings from the model card](#card-settings). Results are kept for five minutes;
- a box for any Hugging Face repo. **List files** shows its `.rad` files, each with **Download**. One that the repo has [in parts](#model-parts) shows as a single file. A checkpoint repo also gets **The whole repo**, which downloads every file except the README, license, `.gitattributes`, recipes and the `recipes`, `tools` and `data` folders.

!!! note "If you used the curated list"
    Up to version 2.82, toolchest had its own short list of models with their settings. That list is gone, because the search finds the same models and the dialog reads their settings from the model cards. Your models and instances stay as they were. An instance with GLM-5.3-Flash now has its kernel order and `load-timeout` in its Instance YAML, where you can see and change them; before, toolchest wrote them into the config without showing them. Once you change any instance, an older toolchest can still start and stop your Radiance instances, but not edit them.

Some models need [plugins](#plugins) that the Radiance image does not have, and a file can have a format that Radiance does not read. The card says so before you download them:

- **needs radiance-ktq** in a search result is a guess from the repo's name: it has `ktq` or `exl3` in it. A repo can have files in several formats, so look at its files before you decide.
- **needs radiance-ktq** beside a file is certain. Toolchest reads the file's header on Hugging Face, about 32 KB, which names the model's architecture and quantisation. Files in the KTQ and EXL3 formats need the [radiance-ktq](#radiance-ktq) set.
- **needs a plugin for … at …** beside a file means that the newest Radiance image on this machine has no plugin for that architecture and quantisation, and that toolchest knows no set for it. A newer Radiance may have one, or the model card may say where to get one.
- **format 1: Radiance 2 does not load it** beside a file means that the file's header has format version 1. Radiance 2 reads only version 2, whatever the age of the file. Look for a newer file of the same model.

Above the files, one line names the container image when the model card runs the model with [an image of its own](#card-image) instead of the stock one.

A file without a label either needs nothing more, or toolchest could not find out:

- There is no Radiance image with a version on this machine yet, or Hugging Face does not let you read the file, such as in a gated repo without a token. The check at the [save](#dialog) covers both later, when the model and the image are there.
- The file is in the `fp8_e4m3` format. Radiance can also load those in a way that its list of plugins does not show.
- The file does not name its format. A few KTQ and EXL3 files say that they are not quantised, so neither the label nor the check at the save finds them. The repo's name and the [model card](#card-settings) are the only hints then.

Downloads use the same downloader as GGUF files: they resume after an interruption and show in the downloads list. When part of a model is on the disk and nothing downloads the rest, the page shows how much is there, and **Resume** goes on from it. A gated repo needs a Hugging Face token in Settings, as for other models.

The **Models** page has a **Radiance models** section. It lists each `.rad` file and checkpoint folder with its size and the instances that use it. A downloaded model also has a link to its model card on Hugging Face. A model you [converted yourself](radiance-convert.md) has no such link, and no **Update** button, because it is not in a repo. **Delete** removes the file or folder, and the repo folder once it is empty. It is refused while an instance that uses the model is running or starting.

### Models in parts { #model-parts }

Some publishers cut a large `.rad` file into pieces, with names such as `model.rad.part-00`, `model.rad.part-01` and so on, and ask you to put them together with `cat`. Toolchest does that for you. The list shows such a model as one file with its total size and a note such as **8 parts**, and the download ends with one ordinary `model.rad`.

Each part is added straight to the end of the unfinished file, so the model needs its own size in free space and not twice that. Toolchest checks the size of every part, and its SHA-256 when the host gives one, before it goes on to the next. A part that doesn't match is removed and the download fails with the name of that part; **Retry** or **Resume** fetches it again and keeps the ones before it. After a restart, toolchest reads the unfinished file once to see how far it is good, which takes about a minute per 20 GB, and goes on from there. The file gets its final name only when all parts have passed.

A set that can't make a whole model is not downloaded, and toolchest says why:

- **The repo lacks part 03.** A number is missing, or the repo has the same number twice. This shows in the list, in place of the **Download** button.
- **The parts in the repo are … together, but the model is ….** The header in the first part says how large the whole file is, and the parts don't add up to it. Usually the last part is missing, or its upload is not complete. This shows as **the parts are not complete** beside the file, with the reason in its tooltip, and again when you press **Download**.

Only the publisher can repair such a repo, so tell them, or look for the same model elsewhere.

Files named like `model-part-00.rad` are something else: each is a complete container that the Radiance converter can reuse, so toolchest lists them one by one and doesn't join them.

### Update a downloaded model { #model-update }

Publishers often change a Radiance repo after you have downloaded it: a new config preset, a fixed tokenizer, rebuilt weights. **Update** on a row of the **Radiance models** section compares the files on disk with the repo as it is now, and lists what is new or changed. Nothing downloads until you click **Download update**, and then only those files.

For a checkpoint folder, the check covers every file a whole-repo download takes, so a file the repo has added since shows as new. For a `.rad` file it covers that file and the [files its settings name](#companion-files), such as a chat template; one that is not on the disk yet shows as new. Weights and other files kept in Git LFS are compared by SHA-256; a file downloaded before toolchest kept checksums is read once to work one out, about a minute per 20 GB. A model that the repo has [in parts](#model-parts) is compared part by part, which also works for one you put together yourself; if any part changed, the update downloads the whole model again. Small files kept in plain Git, such as YAML configs, are compared by their Git hash, so a config edited without a change in size is still found. Files the repo has removed are named, and the copies on disk stay.

Each changed file downloads beside the old one and takes its place only when it is complete, so a failed download leaves the old file in use. A running instance keeps the files it has open until it starts again.

An update changes files, not an instance's settings. When a publisher changes the settings in a config file, edit the instance and click **Use these** again to take them; see [Settings from the model card](#card-settings).

The JSON API for models:

| Request | What it does |
|---|---|
| `GET /api/radiance/models` | Lists the models on disk and the downloads in progress, with the instances that use each. |
| `POST /api/radiance/models/download` | Starts a download from a JSON body: `{"repo": "<Owner/name>", "file": "<file>"}` or `{"repo": "<Owner/name>", "whole": true}`. Files already in place are kept. For a model [in parts](#model-parts), `file` is the name without the part's ending, such as `model.rad`; the answer is `409` with the reason when the parts are not complete. |
| `GET /api/radiance/models/search?q=<name>&author=<name>&kind=<kind>&tp=<n>&sort=<order>` | Searches Hugging Face for repos tagged `radiance`. All parameters are optional. `author` keeps only the repos of one user or organisation, spelled as on Hugging Face, with the same capital letters; without it, or when it is empty, the search is of all publishers. `kind` is `chat`, `image`, `video`, `audio` or `embedding`; `tp` keeps only repos that state that tp; `sort` is `downloads` (the default), `likes` or `lastModified`. Answers a list of `repo`, `kind`, `downloads`, `likes`, `gated`, `last_modified`, `tp` (the tp values the repo states; empty when none) and `plugins` (`radiance-ktq` when the repo's name points to that [plugin set](#plugins)). |
| `GET /api/radiance/models/needs?repo=<Owner/name>&file=<file>` | What a `.rad` file on Hugging Face needs, read from its header: `arch` and `quant`; `served`, whether the newest stock Radiance image on this machine loads it (`yes`, `no` or `unknown`); and `plugins`, `radiance-ktq` or empty. When the header cannot be read, `arch` and `quant` are empty and `served` is `unknown`. The same goes for a file whose format version Radiance 2 does not read; the answer then also has that version as `format_version`. For a model [in parts](#model-parts) that are not complete, `problem` says why. |
| `GET /api/radiance/models/image?repo=<Owner/name>` | The container image that the repo's model card runs its model with: `image`, its full name, and `local`, true when only the card's author has it. `image` is empty when the card names no image but the stock one, or cannot be read. `problem` says why a download will probably fail, when its registry refuses the image. |
| `GET /api/radiance/models/status?repo=<Owner/name>&file=<file>` | A download's state: `missing`, `downloading` (with `percent`), `unfinished` (part of it is on the disk; with `percent` when the size is known), `failed` (with `error`) or `done`. Leave `file` out for a whole repo. |
| `DELETE /api/radiance/models?path=<path>` | Deletes a model, with the path relative to `<models>/rad/`. |
| `POST /api/radiance/models/update/check?path=<path>` | Starts comparing a model's files with its repo; `path` is relative to `<models>/rad/`. Answers the check's state. |
| `GET /api/radiance/models/update?path=<path>` | The check's state: `checking`, `ready` (with `changed`, each with `path`, `size_bytes` and `new`, and `missing`), `failed` (with `error`) or `started`. |
| `POST /api/radiance/models/update?path=<path>` | Downloads the files the check found new or changed. |
| `DELETE /api/radiance/models/update?path=<path>` | Stops a check, or forgets its result. |

### Plugin sets { #plugins }

Radiance loads model architectures, GPU kernels and quantisation formats from plugins, which are `.so` files. The image brings its own. A plugin set is a folder with more of them, for models the image cannot load. The best known one is radiance-ktq, which toolchest can [download](#radiance-ktq). Any other set works when you [unpack it yourself](#plugins-by-hand).

Pick the set in the [instance dialog](#dialog), under **Advanced**, **Plugins**. An instance uses one set at most. If you need plugins from two sources, put them in one folder. When a set and the image both have a plugin for the same thing, the set's comes first, so a set changes only the instances that use it. Choosing another set restarts a running instance.

- **A set fits one Radiance release.** Radiance refuses plugins built for another one, and then loads none at all. Toolchest checks this when you save, when you update the image and when you roll back, and a refused change leaves the instance as it is. So after Radiance updates, you need the build for the new release before you can move the instance to it. For radiance-ktq, [Update](#updates) takes care of this.
- **A missing set stops the start.** If you delete or rename the folder, the instance doesn't start until you put it back or choose another set. An instance that is running keeps running.
- **A kernel order has to name the set's libraries too.** Radiance loads only the kernel libraries in `server.kernels`, so a list without the set's leaves them out. The dialog tells you when that happens. Add the missing names to the list, or serve the model that needs the list, such as GLM-5.3-Flash, from a second instance.

The **Models** page lists the sets under the Radiance models, with their size and the instances that use them. **Delete** removes a set from the disk. It is refused while an instance uses the set, or needs it for **Roll back**. Toolchest never deletes a set by itself.

!!! warning "Plugins are native code"
    A plugin runs inside the Radiance container, with access to the instance's GPUs, its API key and the models folder (read-only). Use only sets from a source you trust.

#### Download radiance-ktq { #radiance-ktq }

[radiance-ktq](https://git.stilldeadco.de/ktquant/radiance-ktq) is a third-party set, published under the Apache-2.0 licence, for files in the KTQ (also called HEPH) and EXL3 formats. Its builds are for RDNA4 cards (`gfx1200` and `gfx1201`), so on a machine without one the dialog offers nothing.

Under **Advanced**, **Plugins**, the instance dialog shows the newest build for the Radiance release of the chosen image, with a **Download** button. Nothing is downloaded until you press it. Older builds for the same release are in the list **Other builds**. The dialog reads the list of builds from `git.stilldeadco.de` when it opens. While an instance uses radiance-ktq, the Server page reads it too, about every ten minutes, to show [new builds](#updates). When the download ends, toolchest unpacks it, adds it to the **Plugins** list and picks it, so you only have to save.

- **Size.** A build is about 160 MB to download and 480 MB on the disk. The download needs four times its size in free space, for the archive and the unpacked files.
- **Interruptions.** It uses the same downloader as the models: you can pause it on the Models page, and after a restart of toolchest it goes on from where it was.
- **The checksum.** Toolchest compares the file with the SHA-256 that the publisher gives for it. That checksum comes from the same site as the file. It finds a damaged download, not a dishonest publisher.
- **The Radiance release of an image.** Toolchest reads it from the image's label, or from the tag of an image that is not pulled yet. For an image with neither, such as `latest` before the pull, the dialog asks you to pull it first.
- **Without the site.** When the site does not answer, the dialog says so in place of the builds. Everything else works, and sets that are on the disk are not affected.

#### Unpack a set yourself { #plugins-by-hand }

A set is one folder in `<models>/rad-plugins/`, with `architectures`, `kernels` or `quantizers` inside. To add one, unpack it there. Name a radiance-ktq build `radiance-ktq-<Radiance version>-<build>`, and toolchest shows its version and build:

```bash
mkdir -p <models>/rad-plugins/radiance-ktq-2.14.0-r0.7.19
tar -xzf <downloaded file>.tar.gz --strip-components=1 -C <models>/rad-plugins/radiance-ktq-2.14.0-r0.7.19
```

Radiance runs as its own user in the container, so everyone must be able to read the files (`chmod -R a+rX <folder>` if in doubt).

You can also point Radiance at a folder yourself, without the **Plugins** field. Add `RADIANCE_HOME` to the instance's **Environment**, with your folder first and the image's own plugins after it. The container sees only the models folder, so the path has to be in it, written as toolchest sees it (`/data/models` on a container install):

```text
RADIANCE_HOME=/data/models/my-plugins:/opt/radiance/share/radiance
```

An instance can have a plugin set or its own `RADIANCE_HOME`, not both.

### Updates and roll back { #updates }

When Docker Hub has a newer Radiance image than an instance's, its row says **update available** with an **Update** button. Toolchest never updates an instance by itself. Update pulls the new image and checks the instance's config with it, the same as saving the dialog. If Radiance refuses the config, the dialog opens with its message and nothing changes; fix the config there and save. A running instance then restarts on the new image, and its models unload; a stopped one stays stopped. To pick another tag, edit the instance and choose it under **Image**.

An instance with [radiance-ktq](#radiance-ktq) needs the build that fits its Radiance release, so its row looks at both:

- **"update available: 2.15.0 with plugins r0.8.0"**: **Update** gets the image and the plugins, checks the config with them, and moves the instance to both with one restart. Toolchest offers the newest Radiance release that radiance-ktq has a build for.
- **"Radiance 2.16.0 is out. radiance-ktq has no build for it yet."**: there is nothing to do until its publisher has one. Toolchest doesn't offer the image alone, because the instance could not load its models with it.
- **"plugin update: r0.7.20"**: radiance-ktq has a newer build for the release that the instance runs. Its **Update** changes only the plugins.

A download that fails or that you stop ends the update, and the instance stays as it was. If you change the instance's image, plugins, environment or config while the update runs, it ends too, and your change stays. The builds from before stay on the disk until you delete them on the **Models** page.

For a plugin set of your own, toolchest doesn't know which releases it fits. Update then moves the image alone, and the check refuses an image that the set doesn't fit.

#### Images other than the stock one { #image-builds }

An [image of a publisher](#card-image) usually has no version numbers toolchest could compare. Many publishers push each new build under the same tag, such as `latest`, and an engine that has the tag already never looks for a newer one. So for any image other than `stilldeadcode/radiance`, toolchest asks the image's registry which build the tag has now, and compares that with the build on your disk. When they differ, the row says **"new build of latest"** with an **Update** button.

**Update** works as described above: the new build is pulled and checked first, and a [plugin set](#plugins) that doesn't fit it stops the update. If the new build refuses a setting, the dialog opens with the reason. Fix the setting, save, and press **Update** again, because saving alone keeps the build you have. Afterwards the instance stays on exactly that build, named by its digest, until you update it again. Hover over the image in the row to see which one it is. Another instance on the same tag isn't touched and gets its own offer, and **Roll back** returns to the build from before. An edit that leaves the image alone keeps the build too; choosing another image drops it.

There's no offer when toolchest has nothing to compare: for an image you built yourself, a name that ends in a digest, an image that isn't pulled yet, or a registry that wants a login or can't be reached. An answer from a registry is kept for 10 minutes, so a new build can take that long to show up.

Old builds stay on the disk without a tag, and each can take many gigabytes. `docker image prune` and `podman image prune` both keep them, so find them with `docker images --digests` or `podman images --digests`, and remove one by its ID with `docker rmi` or `podman rmi`. toolchest pulls a build again when an instance needs it, and refuses a roll back to one that is gone from the registry as well.

#### What Update and Roll back check { #update-checks }

In every case the image is pulled before the running container is touched, so a failed pull changes nothing. After a change of the image or the [plugin set](#plugins), **Roll back** restores both as they were before it, since a set fits only one Radiance release. Roll back is refused when that set is no longer on the disk, or when Radiance does not accept it.

The check before an update reads the config and the plugins, but it doesn't load a model. A new image or plugin build can reserve more VRAM than the old one, and then a model that used to fit no longer does, and the instance shows `failed` after the update. Hover over the state to see what was too large. You can make room in the model's settings, for example with a smaller `max-num-batched-tokens` in its Extra YAML. Or press **Roll back** and then **Start**: an instance that isn't running stays stopped after a roll back.

### The JSON API { #api }

Scripts can manage instances through a small JSON API:

| Request | What it does |
|---|---|
| `GET /api/radiance/instances` | Lists the instances with their state. API keys are never shown, and secret-looking `env` values show as `********`. |
| `POST /api/radiance/instances` | Adds an instance from a JSON body: `id`, `gpus`, `image`, `models` (each with `name`, `file` relative to `<models>/rad/`, and `tp`), and optionally `plugins`, the name of a [plugin set](#plugins), and `env`, a list of `NAME=value` strings. A random API key is made for it. |
| `PUT /api/radiance/instances/<id>` | Replaces an instance. A body without `api_key` keeps the old key, and an `env` line sent back as `NAME=********` keeps its stored value. Like the dialog, it pulls the image, runs `radiance --check`, and applies the change to a running instance: a reload, or a restart on a new image or plugin set. A body without `plugins` takes the set away. A change that needs a restart is saved but not applied, and `message` in the answer says to restart. |
| `DELETE /api/radiance/instances/<id>` | Removes a stopped instance and its config folder. |
| `POST /api/radiance/instances/<id>/start`, `/stop`, `/restart` | Starts, stops or restarts it. A start answers at once; the image pull and the model load go on in the background. |
| `POST /api/radiance/instances/<id>/lock`, `/unlock` | Turns the [lock](#idle-stop) on or off. Locking a stopped instance is refused while something else holds its GPUs. |
| `POST /api/radiance/instances/<id>/load?model=<name>` | Asks a running instance to load one of its models now. Answers `202` at once; the load goes on in the background, and Radiance parks another model if it needs the room. |
| `POST /api/radiance/instances/<id>/update` | Moves it to the newest Radiance image on Docker Hub: pulls the image, checks the config, saves, and restarts a running instance. An instance with radiance-ktq moves to the newest image that has a build, and to that build. One with [another image](#image-builds) moves to the build that its tag has now, and the answer has `image_digest` and `prev_image_digest`: the builds it runs now and ran before, when toolchest knows them. A request cannot set these two. Answers when the check is done (the pull and the download can take minutes), with the instance and a `message`; `409` when there is nothing to update to, or nothing to compare, as for a local build; and `502` when Docker Hub, the image's registry or the site of radiance-ktq cannot be read. |
| `POST /api/radiance/instances/<id>/update-plugins` | Moves an instance with radiance-ktq to the newest build for the Radiance release that it runs. The image stays. It answers like `update`. |
| `POST /api/radiance/instances/<id>/rollback` | Goes back to the image, its build and the plugin set before the last change. Answers `409` when that set is gone or Radiance refuses it, and `502` when the build is neither on the disk nor in its registry. |
| `GET /api/radiance/plugins` | Lists the [plugin sets](#plugins) on the disk: `name`, `size_bytes`, `used_by` and `rollback_of` (instance names), and `radiance_version` and `build` for a radiance-ktq build. |
| `DELETE /api/radiance/plugins?name=<name>` | Deletes a plugin set. Answers `409` while an instance uses it or needs it for a roll back. |
| `GET /api/radiance/plugins/builds?image=<image>` | Lists the [radiance-ktq](#radiance-ktq) builds for the Radiance release of an image, newest first: `radiance_version`, and `builds` with `tag`, `set` (the name it gets on the disk), `radiance_version`, `build`, `size_bytes`, `published`, `state`, `percent` and `error`. `note` says why the list is empty. Answers `502` when the site cannot be read. |
| `POST /api/radiance/plugins/download` | Downloads and unpacks a build: `{"tag": "ktq-2.14.0-r0.7.19"}`. Answers `202` while it runs and `200` when the set is there already, `404` for an unknown build, `409` when it has no plugins for this machine's GPUs, `502` when the site cannot be read, and `507` when the disk has too little space. |
| `GET /api/radiance/plugins/status?tag=<tag>` | The state of a build: `missing`, `downloading`, `unpacking`, `unfinished`, `failed` (with `error`) or `done`. |

Each request answers `409` with the reason when Radiance is switched off, when no container engine socket answers (see [above](#engine-access)), when a GPU is in use, or when another instance has the name. An instance that does not exist answers `404`, and an update answers `502` when Docker Hub cannot be read. A toolchest container on the host network is refused with a message. On a host install, a body may name a `port`; without one the instance gets the lowest free port of the generation range.

### Whole GPUs { #whole-gpus }

Radiance takes nearly all of a GPU's memory once it loads a model, so a starting or running instance holds each of its GPUs whole, the way a fork instance does. A [locked](#idle-stop) instance holds them while it is stopped too. While it holds them:

- the router does not plan models on those GPUs, and generation instances do not fit there;
- fork instances, Strata instances and other Radiance instances refuse to start on them;
- the instance itself refuses to start while anything else holds one of its GPUs, and says what. Router models that are loaded there but idle are the exception: the start unloads them first. A later request for one of them loads it again where it fits; one whose plan needs that GPU is refused until the instance stops. A model that is answering a request still blocks the start.

An instance without an [idle stop](#idle-stop) is never stopped to make room: stop it yourself to free its GPUs. One with an idle stop can also be stopped early when something else needs its GPUs; see [Stopped to make room](#make-room).

### Idle stop and lock { #idle-stop }

A Radiance instance can hold its GPUs for hours with nobody sending it anything. Set *Idle stop (minutes)* in the instance dialog and toolchest stops the container once that many minutes pass with no request. The GPUs are then free for LLMs, generation backends, and fork and Strata instances. Leave the field empty to keep the instance running. The clock starts when the instance is ready, not when the container starts, so a long load does not count as idle time. A request that is still streaming keeps the instance up however long it takes.

The next request for one of its models starts it again. Toolchest first makes room the way a start does: it unloads idle LLMs on the instance's GPUs. With [taking turns](../gpu/taking-turns.md#take-turns) on, it also stops the generation backends there that are not locked, after any job they are running finishes. If something busy or locked is still in the way, the request gets a `503` that names it. The request waits up to two minutes for the instance. A Radiance load usually takes longer than that, so the client most often gets a `503` with `Retry-After: 30` and "is loading", and the retry goes through once the model is up. Clients that retry on `503` handle this on their own.

An instance you stop with the Stop button stays stopped: requests get the "not running" answer until you start it again, also after you rename it. This is kept in memory only, so after toolchest restarts, a request can wake it.

*Lock* (in the row's menu) keeps an instance from being stopped for idleness or [to make room](#make-room). Its GPUs stay reserved while it is stopped, as a locked [generation instance's](../gpu/taking-turns.md#lock) reservation does, and the GPU map shows them striped. Locking a stopped instance is refused when something else holds one of its GPUs now. *Unlock* frees them again.

Radiance video jobs at `/v1/videos` run inside the container after the request that made them returns. Each poll of the job counts as a use, but a job nobody polls for longer than the idle time is lost when the instance stops. Give instances that make long videos a longer idle time, or lock them.

### Stopped to make room { #make-room }

An instance with an idle stop does not always wait for its full idle time. With eviction set to [llama-toolchest](../gpu/eviction.md#toolchest), an LLM load that is short of room on one of its GPUs can stop it, and with [taking turns](../gpu/taking-turns.md#take-turns) on, so can a generation job for a backend on one of its GPUs. Whole-GPU instances go last: toolchest first unloads idle LLMs and stops the generation backends in the way, and stops an instance only if that is not enough. When several could go, the one idle the longest goes first.

To be stopped this way an instance must have an idle stop set, must not be locked, must have no request in flight, and must have had no request for at least two minutes. A Radiance reload can take half an hour, so an instance that has just answered is left alone, and the load or the job is refused instead. An instance stopped to make room wakes on its next request, like one stopped for idleness.

This only happens when the LLM's plan needs memory on the instance's GPU. On a machine with more GPUs, the planner usually places the model on the free ones instead, and nothing is stopped.

### Requests and model lists { #routing }

A request that names one of an instance's models goes straight to that instance, past the router, with the instance's own API key in place of the client's. Model names are checked when you save: a name that already belongs to a downloaded model, a fork, Strata or generation instance, an external endpoint or another Radiance instance is refused. External endpoints are checked first, then Radiance instances. The same goes for the media routes: image generation and edits, multipart forms such as audio transcription, video jobs at `/v1/videos` and realtime sessions at `/v1/realtime` (see [How requests are routed](endpoints.md#routing)).

While an instance starts, a request for its models waits up to two minutes, then answers `503` with "is loading" and a `Retry-After` header. A stopped instance with [idle stop](#idle-stop) is started by the request; a stopped instance without it answers `503` and says to start it. This holds on every route, media routes included.

The models of starting and running instances show in `/v1/models`, with `owned_by` set to `radiance:<instance>` and `meta.radiance` and `meta.gpus` naming the instance and its GPUs, and in the Server page's model list, with the state Radiance reports (it parks and loads models itself). Their speeds show in Live Performance under the model name, with the engine `Radiance · <instance>`.

Each model also shows how many requests Radiance serves at once: `meta.parallel` in `/v1/models`, and `parallel` in the capabilities in `/api/service/loaded-models`, which Haruspex reads. It is the model's `max-num-seqs`, or Radiance's default of 256 when the model's YAML does not set it. `context_shared` is `true`: all requests share one cache, and each can use the whole context. Clients such as Haruspex use this to send requests at the same time instead of one after another. `meta.capabilities` lists `vision` when Radiance says the model takes images. Radiance leaves this out for a cold model, so for a cold model toolchest shows what it saw last, also after a restart of toolchest. A model that has not loaded once yet shows no vision.

`meta.capabilities` also says which requests a model takes, in the same words as for a llama.cpp model: `chat`, `embedding` (`/v1/embeddings`) or `rerank` (`/v1/rerank`). An embedding model that reads images lists `embedding` and `vision`. In `/api/service/loaded-models` the same words are true or false. An image, video or audio generator lists none of the three. `meta.kind` is `text` for all of them. Toolchest remembers this for cold models too, and shows it while the instance starts. Until a model has loaded once, or when Radiance does not say, it is listed as a chat model.

Thinking works the same way. When Radiance says a model can think, the capabilities in `/api/service/loaded-models` carry a `reasoning` block: `supported` is `true`, `toggle` is `chat_template_kwargs` and `kwarg` is `enable_thinking`, since Radiance turns thinking off for any template that gets `enable_thinking: false`. `effort_levels` lists the `reasoning_effort` values Radiance found in the chat template when it loaded the model, with `none` and `minimal` (thinking off) first; `/v1/models` shows the same list as `meta.reasoning_effort_levels`. A request sends a level as `reasoning_effort`, either at the top level or in `chat_template_kwargs`. Haruspex uses this list to offer its effort picker. `effort_levels` is `null` when the template takes any word, and the whole block is `null` for a model that has not loaded once yet. Radiance does not say which level a request without one gets, so there is no default level in the block.

### When toolchest restarts { #restarts }

Stopping or restarting toolchest leaves Radiance containers running, so their models stay loaded. When toolchest starts again it takes back each running container whose instance, config, image and GPUs are unchanged, and removes the others. It then starts the instances set to start automatically. Switching Radiance off stops and removes every instance's container; while the switch is off, toolchest removes any it finds at startup.

## Convert models to .rad { #convert }

When Radiance is switched on, a **Convert** tab appears right after **Download Models**. Its guided wizard reads a Hugging Face model's `config.json` before downloading weights, checks which quantization recipes fit your target `tp`, VRAM, host RAM and context length, optionally runs Hessian calibration and KLD verification in a single batched GPU swap window, and can publish the resulting `.rad` file to Hugging Face. See [Radiance Model Converter](radiance-convert.md).

## Benchmarks { #benchmarks }

A benchmark job can measure Radiance chat models next to llama.cpp models, with the speed presets. If the instance is stopped, the job starts it and stops it again afterwards. The `benchy-concurrency` preset sends several requests at once, which is where Radiance does best. See [Fork, Radiance, Basalt and Strata models](benchmarks.md#fork-and-radiance-models).

## Security { #security }

- **The socket.** The biggest choice is the one setup.sh asks about: a rootful engine's socket is root access to the machine (see [above](#engine-access)). Rootless Podman keeps it to your own user.
- **Each container** gets only what Radiance reads, read-only: the models folder and its own config folder, never the rest of toolchest's data. On a container install it joins the `llama-toolchest-radiance` network and publishes no port; on a host install it listens on `127.0.0.1` only.
- **Plugin sets** are native code from third parties, which you add or download, and run with everything the container can reach: the GPUs, the instance's API key and the models folder, read-only. See [Plugin sets](#plugins).
- **Other images** are native code from third parties too, with the same reach as plugin sets, and they run every model of the instance. toolchest may point out the image that a [model card](#card-image) names, but it only pulls and runs one after you save an instance with it.
- **API key.** Each instance has a random API key that only toolchest knows. Clients use toolchest's key, and toolchest swaps it for the instance's.
- **Seccomp.** The containers run with Docker's default seccomp profile plus the few calls Radiance needs: io_uring, for reading the n-gram table from the model file, and the NUMA calls the ROCm runtime makes. Docker gets the profile's text with each container. Podman reads the profile from a file, so toolchest writes it to `<data>/radiance/seccomp-radiance.json`.
- **SELinux.** On a container install the Radiance containers keep their labels. **Allow io_uring** turns them off for one instance, since SELinux blocks io_uring in containers. On a host install where SELinux enforces, labels are off for every Radiance container, because the folders they read are not labelled for containers.
- **The SELinux alert.** With labels on, the desktop may show an SELinux alert when an instance loads a model: *SELinux is preventing radiance from create access on the anon_inode labeled io_uring_t*. This is expected and harmless. Radiance checks for io_uring, SELinux refuses, and Radiance reads the model the normal way; its log notes `io_uring refused (Permission denied)`. You can ignore the alert. Turn on **Allow io_uring** only if you want the faster reads. Don't add an `audit2allow` rule for it: that would let every container on the machine use io_uring.

## Supported GPUs { #gpus }

| GPUs | What happens |
|---|---|
| RDNA4 (`gfx1200`, `gfx1201`): Radeon AI PRO R9700, RX 9070, RX 9060 | Supported. Radiance is made for these cards. |
| RDNA3 (`gfx11xx`): RX 7900 XTX and others | Supported, with a note: Radiance's RDNA3 kernels are less tuned upstream. |
| Other AMD GPUs, Strix Halo (`gfx1151`) included | The switch shows, with a note that Radiance has no kernels for them. Instances may fail to start. |
| NVIDIA, Apple, or no GPU | The switch is hidden. Radiance runs only on AMD GPUs. |

An integrated GPU next to a discrete one is not counted: on a desktop with an RDNA4 card and an iGPU, Radiance is supported with no note.

## Troubleshooting { #troubleshooting }

- **"Radiance instances need access to the container engine, and none answered."** Toolchest has no socket, or nothing listens on it. Check that the engine answers: `curl --unix-socket "$XDG_RUNTIME_DIR/podman/podman.sock" http://localhost/_ping` should print `OK`. Stopping `podman.socket` leaves the socket file behind with nothing behind it; start it again with `systemctl --user enable --now podman.socket`. On a container install, run setup.sh again with `--radiance-socket`.
- **"Containers that llama-toolchest starts need Docker 26 or newer, or Podman."** On a container install with Docker, the models and config are mounted from toolchest's volume with a subpath, which older Docker cannot do. Update Docker to version 26 or newer, or use Podman. Podman ignores a volume subpath, so on Podman toolchest bind-mounts those folders from the volume's folder on the host.
- **"Radiance refused the config".** The dialog shows Radiance's own message with the line of the config file it means, for example `models.inkling-2-mini.bogus-key is not a key`. Fix that key in the model's or the instance's YAML. A key that is spelled correctly can still be missing from the instance's image, because releases add and remove keys and forks have their own. That happens with settings from a [model card](#card-settings), and after an update to a new image. Remove the key, or choose an image that has it, such as [the one from the card](#card-image). Radiance does not check that model files exist, so a wrong path shows only when the model loads; the instance's log (**⋯** → Logs) then says which file.
- **"No plugin of … can load …".** The image has no plugin for the model's architecture and quantisation, so Radiance would refuse the model at the start. Choose a newer image or another file of the model. Files in the KTQ and EXL3 formats need the [radiance-ktq](https://git.stilldeadco.de/ktquant/radiance-ktq) plugins. On an RDNA4 card you can [download them](#radiance-ktq) in the instance's dialog, under **Plugins**.
- **"Radiance refused the plugins".** A plugin of the instance's [set](#plugins), or of its `RADIANCE_HOME`, does not fit the image. Radiance then loads none of its plugins, so no model works. A plugin fits only the Radiance release it was built for: use the build for the image's release.
- **"The plugin set … is not in …".** The folder of the instance's [plugin set](#plugins) was deleted, moved or renamed, or has no plugins in it. Put it back under the same name, or choose another set in the instance's dialog.
- **An instance shows `failed`.** Hover over the state to read why. When Radiance stopped during its start, the errors it logged come first, with what did not fit on the GPUs when that is the reason, then the last lines of its log. The whole log is under **⋯** → Logs.
- **An instance stays in `starting`.** Open its log (**⋯** → Logs). Loading the first model can take minutes. Toolchest asks Radiance's `/v1/models` to learn that it is up. It does not use `/health`, which answers `503` while a model it must load is not loaded, or `/ping`, which a server with several models refuses unless the request names one. After 15 minutes without an answer, toolchest stops the container and the instance shows `failed`.
- **The wrong GPU, or "GPU 1 not found".** Toolchest gives Radiance each GPU's unique ID (`ROCR_VISIBLE_DEVICES=GPU-<id>`), not its index, so an instance keeps its card when the device order changes. If a card is replaced or removed, edit the instance and pick its GPUs again.
- **"Port 8082 is already used".** On a host install each instance has a port of the generation range. Pick a free one in the dialog's **Port** field, or widen the range in Settings.
- **Slower after another model ran.** In the release test, Inkling 2 Mini generated about 10–25% slower after an image model had run and parked in the same instance, because its drafter proposed and landed fewer tokens. A restart of the instance brought the speed back. This is Radiance's own behaviour. Give image models their own instance if you need the full speed.

## Radiance and external endpoints { #endpoints }

[External endpoints](endpoints.md) send model names to a server that you start yourself. They keep working with the switch on or off. When an endpoint and a Radiance instance both claim a model name, which the name checks prevent, the endpoint wins.
