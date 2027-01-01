# Concepts

llama-toolchest started as a front end for llama.cpp, and now runs several engines. They answer on one address and share the GPUs, but they do not all work in the same way. This page explains the differences, and the words that the other pages use.

## Engines { #engines }

An engine is a program that runs models. Apart from llama.cpp, each one is off until you turn it on in Settings (`/settings#engines`) or, for an external endpoint, add it there.

| Engine | Runs | Comes from | Works as |
| --- | --- | --- | --- |
| llama.cpp | Chat, embedding, reranking, speech and decision models, as GGUF files | A build | One server for all its models |
| [llama.cpp forks](guides/forks.md) | The models each fork is made for | A build | Instances |
| [Radiance](guides/radiance.md) | Models in its own `.rad` format | A container image | Instances |
| [Basalt](guides/basalt.md) | Models in its own `.basalt` format | A container image | Instances |
| [Strata](guides/strata.md) | Chosen models, as GGUF files or in its own `.strata` format | A container image | Instances |
| [stable-diffusion.cpp](guides/generation.md) | Images, video and upscaling | A build | Instances |
| [acestep.cpp](guides/generation.md) | Music | A build | Instances |
| [audio.cpp](guides/sound-effects.md) | Sound effects | A build | Instances |
| [trellis.cpp](guides/3d-models.md) | 3D models from a picture | A build | Instances |
| [skin-tokens.cpp](guides/rigging.md) | Skeletons for 3D models | A build | Instances |
| [ACE Music](guides/acemusic.md) | Music | A container image | Instances |
| [External endpoints](guides/endpoints.md) | Whatever the server offers | You | A server that you start yourself |

stable-diffusion.cpp, acestep.cpp, audio.cpp, trellis.cpp, skin-tokens.cpp and ACE Music are the *generation backends*. One switch in Settings turns them all on.

### Builds and container images { #builds-and-images }

A **build** is an engine that toolchest compiled from source on your machine, for your GPU. You make it on the [Builds](guides/builds.md) page, you can keep several, and you make a new one to get a newer version.

A **container image** is a ready-made engine that toolchest downloads. Toolchest starts it with Docker or Podman, so it needs [access to the container engine](guides/radiance.md#engine-access). These engines do not show on the Builds page. The version belongs to the instance, and you change it there.

### The router and instances { #instances }

llama.cpp runs as one server, `llama-server`, which these pages also call the **router**. You turn models on, and the router loads and unloads them as requests come in.

Every other engine that toolchest runs works with **instances**. An instance is one running server with its own settings, its own GPU or GPUs, and the model or models you gave it. You add it once, then start and stop it on the engine's tab of the Server page.

| Instance of | Models | GPUs |
| --- | --- | --- |
| A fork | One | One whole GPU, or two if the fork can use two |
| Radiance | One or more. Radiance decides which are in VRAM | One or more whole GPUs |
| Basalt | One or more, with one loaded at a time | One whole GPU |
| Strata | One | One or more whole GPUs |
| A generation backend | One model set | Part of one GPU |

"Whole" means that nothing else is placed on that GPU while the instance runs. A generation backend shares its GPU instead, and keeps a [reservation](gpu/reservations.md) free on it. [How toolchest shares a GPU](gpu/index.md) has the details.

## llama.cpp models { #llamacpp-models }

These words describe the models of the llama.cpp router. They do not apply to instances.

### Enabled { #enabled }

The model's *On* switch on the Models page is on. The server offers the model in `/v1/models` and can load it on request. An enabled model uses no VRAM until it loads, so enable as many as you like.

### Loaded { #loaded }

The model is in VRAM and ready. The router loads it on the first request, or when you press the load icon in the Server page's Available Models card.

### Max loaded models { #max-loaded-models }

How many models the router can keep loaded at once (Settings → Eviction). `0` means no limit. Instances do not count. See [Eviction](gpu/eviction.md#modes) for what unloads when a new model needs room.

## Instances { #instance-states }

### Running and stopped { #running-and-stopped }

An instance runs or it is stopped, and you change that with *Start* and *Stop*. What a request to a stopped instance does depends on the engine:

- **Generation backends:** the request starts the instance, if it is enabled and has a reservation.
- **Forks, Radiance, Basalt and Strata:** the request starts the instance only if it has an *idle stop*, and you did not stop it yourself. Otherwise the client gets HTTP 503.

### Idle stop { #idle-stop }

A setting of fork, Radiance, Basalt and Strata instances. Toolchest stops the instance after that many minutes without a request, which frees its GPUs, and the next request starts it again. See [Idle stop and lock](guides/radiance.md#idle-stop).

### Lock { #lock }

Toolchest does not stop a locked instance to make room for something else, and keeps its GPU memory reserved while it is stopped. Generation instances have a lock too: see [Lock an instance](gpu/taking-turns.md#lock).

## Model names { #public-name-and-aliases }

Clients choose a model with the `model` field of a request. The name also picks the engine, so clients need only one address. `/v1/models` lists the names. A fork or Radiance instance is in that list only while it starts or runs, even if its idle stop lets a request start it again.

| Engine | Name that clients send |
| --- | --- |
| llama.cpp | The model's *public name*, a short name made from the repo and quant, such as `unsloth-Qwen3.5-4B.Q4_K_M`. The long registry ID and any aliases you add in *Configure → Aliases* work too. |
| Forks | The name of the instance |
| Radiance, Basalt and Strata | The name you gave the model in the instance dialog |
| Generation backends | The ID of the instance or of its model set |
| External endpoints | The model names you listed for the endpoint |

The name `default` goes to whichever chat model you use now: see [Default model name](api.md#default-model).
