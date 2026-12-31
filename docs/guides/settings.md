# Settings

The Settings page has one tab for each group of settings:

| Tab | Settings |
|---|---|
| General | [Auto-start](#auto-start), [Server URL](#server-url), [Theme](#theme), [Models directory](#models-directory) |
| Engines | [Generation backends](#generation-backends), [llama.cpp forks](forks.md), [Radiance](#radiance), [Basalt](#basalt), [Strata](#strata), [External endpoints](#external-endpoints), [Crash dumps](#crash-dumps) |
| llama-server | [Runtime environment](#runtime-environment), [Built-in chat](#llama-chat) |
| GPU memory | [Eviction](#eviction), [GPU memory margin](#gpu-memory-margin) |
| API & access | The proxy address, [API Key](#api-key), [Default model](#default-model) |
| Models | [Model sources and tokens](#hf-token), the Autoconfigure helper model |
| Backup | [Backup & Restore](#backup-restore) |

## Find a setting { #find }

Type in *Find a setting*, above the tabs, to see every setting that has all the words you typed, from all tabs at once, each under its tab name. The search also reads the tooltips. Press Esc, clear the box, or choose a tab to go back to the tabs.

A link to a setting, such as `/settings#eviction`, opens the tab that holds it and scrolls to it. A link to a tab, such as `/settings#gpu-memory`, opens that tab.

## Auto-start { #auto-start }

Start llama-server when llama-toolchest starts.

## Built-in chat (Llama Chat) { #llama-chat }

llama-server serves its own chat page, Llama Chat. *Open Chat UI* on the Server page links to it. From llama.cpp v1.1.0 it is a plain chat unless the server offers agent features. On builds from v1.1.0 up to b13109, turn on *Agent mode in the built-in chat* and toolchest starts llama-server with `--ui-agent`. Llama Chat can then use the tools that run in the browser, plus MCP servers the browser can reach on its own, and it shows each step of an answer as an Agent Trace. Nothing runs on the server: llama-server gets no tools and no MCP proxy, so the API and its clients see no change.

From b13110 (v1.2.0), llama-server ignores `--ui-agent`, so toolchest no longer passes it and the switch is greyed out. Llama Chat offers the same browser tools and MCP servers on any server once you turn on *Enable MCP* in its own settings (General). Toolchest keeps your saved choice, so the switch works again if you go back to an older build. Toolchest does not offer llama-server's `--agent`: it runs file and shell tools on the server.

The setting applies the next time the inference server starts. It needs a build from llama.cpp b12724 or newer; an older build is started without it, because it would refuse the option.

## Runtime environment { #runtime-environment }

Environment variables for llama-server and every model, applied at the next restart. The list is short on purpose; most tuning tips have no effect. *Extra environment* takes anything else (`KEY=VALUE` per line, applied last). *Effective environment* shows the result, with values set outside toolchest (systemd, container), which win.

Toolchest also starts llama-server with `LLAMA_SHARE_COMPUTE_BUFFERS=0`, which stops draft models from sharing working memory with their target (llama.cpp v1.2.0 and later). Sharing slowed tensor-split models with a draft to less than half speed; see [Speculative decoding](model-config.md#speculative-decoding). A value set in *Extra environment* or outside toolchest replaces it.

## Backup & Restore { #backup-restore }

One JSON file with settings, environment, flag sets and per-model configs. Configs match by repo and quant, so they restore on another machine. Secrets only if you tick the box. Restore merges and never deletes. Configs for models you do not have wait as *pending* until the download. Benchmark history is not included, and neither are external endpoints or the instances and model sets of the other engines: generation backends, forks, Radiance, Basalt and Strata. Scripts: `GET /api/backup`, `POST /api/restore`.

A backup with secrets holds your Hugging Face and ModelScope tokens and the API key in plain text, so keep the file somewhere private. Without a [secure install](../secure.md), `/api` has no login, which means anyone who can reach port 3000 can download that same file with `GET /api/backup?secrets=1`. On a network you don't fully trust, use the secure install, or publish the ports on this machine only (see [Who can reach the API](../secure.md#who-can-reach-the-api)).

## Eviction { #eviction }

The eviction mode, *Max loaded models*, and the switch that lets LLMs and generation backends take turns on a GPU. See [Eviction modes](../gpu/eviction.md) and [LLMs and generation backends on one GPU](../gpu/taking-turns.md#take-turns).

## GPU memory margin { #gpu-memory-margin }

VRAM on each GPU that toolchest does not plan models into, for llama.cpp's working memory and the driver. Set it for every GPU or for one GPU. See [GPU memory margin](../gpu/memory-margin.md).

## Default model { #default-model }

A model name that clients can send in place of a real one. Point a client at `default` once, and from then on you choose which chat model answers it here, with no change to the client.

- **Answer requests to the default model name** turns it on or off. It is on after an upgrade.
- **Name** is what clients send. Leave it blank for `default`. Letters, digits and `. _ - : /` are allowed. You can't save a name that a model, an alias or a fork instance already has.
- **Pinned model** is the chat model or fork instance that always answers. A pinned model that isn't loaded loads on the next request. A pinned fork instance that is stopped answers 503 until you start it, unless it has an [idle stop](forks.md): then the request starts it.
- **No pin** sends each request to the loaded chat model, or running fork instance, that answered last. With nothing loaded, the chat model you used last loads, even after a restart.

The *Now* line under the form says where requests go at the moment and why. If you delete or disable the pinned model, or remove its fork instance, the pin is cleared. A fork pin stays while forks, or that instance's fork, are switched off. The [API page](../api.md#default-model) covers which routes take the name and what clients see in `/v1/models`.

## Generation backends { #generation-backends }

Turns on image, video, music, sound-effect and 3D generation. See [Image, video and music generation](generation.md).

## External endpoints { #external-endpoints }

Sends requests for some model names to an OpenAI-compatible server that llama-toolchest does not run, such as a Radiance container. Each endpoint has a base URL, an optional API key and its model names. The endpoints are kept in `<data>/config/endpoints.json`, not in the config file, and the backup does not include them yet. See [External endpoints](endpoints.md).

## Crash dumps { #crash-dumps }

When a program crashes, Linux can save a copy of its memory to a file, called a core dump. For an engine with a model loaded that file is often several gigabytes, and it can be more than 20 GB. Toolchest never deletes dumps, so they are off by default. [Engine notes](server.md#engine-notes) record every crash of llama-server and of the generation backends, with its cause and last log lines, whether dumps are on or off. For a fork, Radiance, Basalt or Strata instance, look at its log on the Server page.

Turn on *Let engines write crash dumps* when you want to look at a crash with a debugger, or when an engine's developers ask for a dump. It applies to each engine the next time it starts. Turn it off again afterwards. The config file calls it `core_dumps`.

Your system decides where a dump goes. `cat /proc/sys/kernel/core_pattern` on the host shows how:

- **A plain name, such as `core`** (the Debian default): the dump lands in the folder the engine runs in, as `core.<process ID>`. For a generation instance that is `gen-instances/<instance>` in the data folder, and for a fork instance the folder of its model files. llama-server runs in `/` in a container install, so its dumps are lost when the container is rebuilt.
- **A line that starts with `|`**: a crash handler on the host gets the dump. With systemd (Fedora, Arch), `coredumpctl list` shows them.

A dump needs the exact build that crashed, so read it before you delete that build. To find and delete old dumps in a container install:

```bash
docker exec llama-toolchest find /data/gen-instances -name 'core.[0-9]*' -size +1M
docker exec llama-toolchest find /data/gen-instances -name 'core.[0-9]*' -size +1M -delete
```

Radiance, Basalt, Strata and ACE Music run in containers of their own. A dump they write inside the container goes when toolchest removes the container.

Versions before this setting left the limit to Docker, which has none, so an older install can still hold dumps.

## Radiance { #radiance }

Turns on Radiance, an inference server for AMD GPUs, run in its own containers on whole GPUs. The switch shows only on machines with AMD GPUs, and with eviction set to llama.cpp, toolchest decides what to unload while it is on. See [Radiance](radiance.md).

## Basalt { #basalt }

Turns on Basalt, an inference server for NVIDIA Blackwell GPUs, run in its own containers on one GPU each. You add and start its instances on the **Basalt** tab of the Server page. See [Basalt](basalt.md).

The switch shows on machines with at least one Blackwell GPU, such as a card of the RTX 50 series. Other GPUs in the same machine do not matter. With eviction set to llama.cpp, toolchest decides what to unload while the switch is on.

Basalt runs in containers, so toolchest needs access to the container engine, as for Radiance. The card says so when no engine answered at startup. [Access to the container engine](radiance.md#engine-access) tells you how to allow it.

## Strata { #strata }

Turns on [Strata](https://github.com/Niko1221/Strata), an inference server that reads GGUF files as well as models in its own `.strata` format. It is a good choice for RTX 40 cards such as the RTX 4090, which have no engine of their own in toolchest. You add and start its instances on the **Strata** tab of the Server page. See [Strata](strata.md).

The switch shows on machines with at least one of these GPUs. Others in the same machine do not matter.

| GPU | Notes |
|---|---|
| NVIDIA RTX 20, 30, 40 and 50 series | Needs driver 580 or newer. With an older driver the switch stays hidden. |
| AMD RX 9000 series, Radeon AI PRO R9700 | |
| AMD RX 7000 series | Not tested yet. |

Strata runs in its own containers, each on one GPU or on several, without internet access. That is why toolchest needs access to the container engine, as for Radiance and Basalt. The card says so when no engine answered at startup. [Access to the container engine](radiance.md#engine-access) tells you how to allow it. On a host install, it [does not work with rootless Docker](strata.md#host-install).

With eviction set to llama.cpp, toolchest decides what to unload while the switch is on.

## Server URL { #server-url }

The address for the API and chat links. Change it if you open the UI from another machine.

## API Key { #api-key }

Optional Bearer token for `/v1/*`.

## HuggingFace Token and ModelScope Token { #hf-token }

For gated and private models on each host. Public models download without a token.

A gated model on Hugging Face needs three things:

1. Open the model's page on Hugging Face while signed in, and agree to its access terms. Some models grant access at once; for others the owner must approve the request first.
2. Make a token at [huggingface.co/settings/tokens](https://huggingface.co/settings/tokens). A *Read* token works. A *Fine-grained* token works only with **Read contents of gated repos you can access** turned on, under *Repositories*.
3. Save the token here, then start the download again.

When a download fails, its message says which of these is missing. Without a token, a gated model fails with HTTP 401. With a token that cannot read the model, it fails with HTTP 403.

## Models directory { #models-directory }

Where GGUFs and downloads go (default `<data dir>/models`). Restart after you change it.

## Theme { #theme }

Saved in this browser.
