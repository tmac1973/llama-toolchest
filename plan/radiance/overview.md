# Managed Radiance Instances — Project Overview

## Problem

[Radiance](https://codeberg.org/StillDeadcode/radiance) is a C++/HIP inference server for AMD GPUs. It reads its own `.rad` model files, not GGUF, and it serves many models from one process in "fleet mode". On one R9700, Inkling 2 Mini runs 3–8× faster at generation and about 8× faster at prompt reading than llama.cpp (field test on asmodean, recorded on issue #746). Step 1 of #746 (PR #758, merged) lets toolchest route model names to an *external endpoint*. So Radiance can be used today, but the user must start and update the container by hand, and must download `.rad` files by hand. Toolchest also does not know which GPUs the container holds, so the router and the generation backends can still put work on those GPUs and run out of memory there.

This affects anyone with an RDNA4 or RDNA3 card who wants Radiance's speed next to toolchest's other engines: the reference box is asmodean (2× R9700), and a friend runs 2× 7900 XTX (growing to four). Upstream is two months old and changes fast: 15 image tags since 2026-10-23, regressions in some releases, and config keys renamed between versions. Any integration has to tolerate that pace.

Tracked in issue #746.

## Goals

- Run Radiance as **managed instances**. Toolchest pulls the image, writes the config, and starts and stops the container through the Docker Engine API on a unix socket (Docker or Podman). There is no SDK dependency and no docker CLI.
- Allow **several instances**. Each one holds one or more **whole AMD GPUs** and runs in its own container. The router, the generation instances and the fork instances respect that hold, as they do for a fork instance today.
- **Pin an image tag per instance**, list the available tags from Docker Hub, keep the previous tag so a rollback is one click, and pull the new image before the running container stops. A locally built image can be used too.
- **Route requests by model name** to the right instance, for chat and all JSON paths, and later for the media routes: `/v1/images/*`, multipart forms, `/v1/videos` jobs and `/v1/realtime`. The names show in `/v1/models` and `loaded-models` with their per-model state. Their chat timings show in Live Performance.
- Show each instance on the **Server page**: GPUs, image tag, state, per-model residency from `/admin/fleet`, logs, the peer-to-peer line on multi-GPU instances, and start, stop and restart.
- **Adopt a running container** after a toolchest restart when it matches its instance, so Radiance's models stay loaded. Otherwise remove the container, so nothing is left holding the GPUs.
- **Models and config:** download `.rad` files and whole checkpoint folders from Hugging Face. Edit each model entry with a short form (name, file, `tp`, `max-model-len`) and a free YAML block for the other keys. Check the config with `radiance --check` before saving. Apply model changes with a hot reload. Offer a small built-in list of known-good starter entries.
- Support the **container install first**, because asmodean and compute2 run toolchest in a container. Support the **host install** too.
- Hide everything behind a **"Radiance (experimental)"** switch in Settings, which also makes llama.cpp eviction give way to toolchest's (`HoldsVRAMOutsideRouter`).

## Non-goals

- NVIDIA, Apple or CPU-only hosts. The feature is hidden there. Radiance's CPU backend is not used.
- Mixed NVIDIA + AMD hosts (the monitor reads one GPU vendor per machine).
- Proper Strix Halo support (shared iGPU memory in the reservation). Strix Halo and other AMD GPUs may start an instance, with a warning only.
- A form field for every Radiance config key. Only name, file, `tp` and `max-model-len` get fields. Everything else goes in the free YAML block.
- Scraping upstream's README model table. Starter entries are a hand-kept list.
- Building Radiance images. A locally built image can be named, but toolchest does not build it.
- Sharing a GPU between a Radiance instance and anything else.
- Autotune, Autoconfigure, benchmarks or engine notes for Radiance instances.
- Opening Radiance's own web dashboard from outside the toolchest network.
- Removing the external endpoints from step 1. They stay as the way to use a Radiance (or any other server) that toolchest does not manage.

## Users & primary flow

The user runs toolchest in a container on a Linux host with RDNA4 or RDNA3 cards, and serves models to their own clients (Haruspex, coding tools).

1. The user runs `setup.sh install` (or `setup.sh up`), and answers yes to "Let llama-toolchest start Radiance containers?". setup.sh explains that this gives toolchest root-equivalent access to the host, recommends rootless Podman, and adds the compose override that mounts the socket.
2. In Settings, the user turns on **Radiance (experimental)**. Without socket access, the switch area says how to grant it, and external endpoints still work.
3. On the Models page, the user downloads a `.rad` file (for example Inkling 2 Mini IQ4R-V4) or picks a starter entry, which downloads its files.
4. On the Server page, under **Radiance**, the user adds an instance: a name, one or more free GPUs, an image tag from the Docker Hub list, and an *Allow io_uring* choice (off by default). Then the model entries: a starter entry, or a model file with `tp`, `max-model-len` and extra YAML. Toolchest checks the config with `radiance --check` and saves it.
5. The user starts the instance. Toolchest pulls the image if needed, and starts the container with the instance's GPUs, a random API key, the toolchest network and the models folder. Its GPUs are held at once. The Server page shows the log and each model's residency.
6. Clients send requests with a model's name to toolchest's usual API. Toolchest sends them to the instance with the instance's key. A cold model loads on its first request.
7. To update Radiance, the user picks a newer tag. Toolchest pulls it, then replaces the container. If the new version is worse, *Roll back* returns to the previous tag.
8. After a toolchest restart, a matching container is adopted with its models still loaded.

## Constraints

- **Go, no new dependencies.** The Engine API client is plain `net/http` over a unix socket. It works with Docker and with Podman's compat API, rootful or rootless.
- **Container install networking.** Toolchest creates one bridge network of its own, `llama-toolchest-radiance`, with name lookup on (a user-defined network has it on in Docker and in Podman). At startup it connects its own container to that network, and every Radiance container joins it. Each Radiance container listens on port 8000 in its own namespace, and toolchest reaches it by container name, `http://llama-toolchest-radiance-<id>:8000`. Nothing is published on the host. This works the same for compose, Quadlet and hand-run containers. A restart or re-creation of the toolchest container does not touch the Radiance containers, so they can be adopted. `setup.sh down` is not affected, because the network is not compose's. A toolchest container that runs with `--network host` cannot start instances (a clear refusal). Radiance's own dashboard is not reachable from outside.
- **Host paths.** Bind mounts are host paths, not container paths. The models live in the named volume `llama-toolchest-data` or in `LLAMA_TOOLCHEST_MODELS_DIR`. Toolchest finds the real source by inspecting its own container through the Engine API, and does not guess.
- **Rootless Podman:** devices need `--group-add keep-groups` (through the API: the annotation `run.oci.keep_original_groups=1`). Numeric host GIDs do not map there.
- **SELinux:** io_uring is blocked unless labels are off (`label=disable`). Radiance containers keep labels on by default. The toolchest container itself needs `label=disable` once the engine socket is mounted, because SELinux otherwise stops a container from connecting to the socket. Phase 04 sets this only when the user answers yes. The seccomp profile is sent as JSON text in the API call, not as a file path.
- **Radiance's health:** `/health` returns 503 while a model is not loaded. The supervisor uses `/ping`. A cold model is not an error: requests are forwarded, and Radiance loads the model while the request waits (up to `scheduler.load-timeout`).
- **VRAM:** parking or unloading a model does not free Radiance's VRAM. The whole-GPU hold lasts for as long as the container runs.
- **GPU numbering:** `ROCR_VISIBLE_DEVICES` uses ROCr's order. On asmodean it matched toolchest's numbering. Hosts with an iGPU may differ, so GPUs are passed by UUID when the monitor has one.
- **Upstream pace:** the image tag is pinned per instance, and config keys outside the short form are passed through untouched.
- **Host RAM:** Radiance keeps 8 GiB of host RAM free beside its pinned pools (`host-pool-mib`). That competes with the generation backends and with llama.cpp's CPU offload.
- **Docs rule (CLAUDE.md):** every user-visible change updates the docs page in the same PR, and the Help text stays short with a `docsURL` link.

## Success criteria

- On asmodean (container install, rootless Podman): a 1-GPU Radiance instance on GPU 0 serves Inkling 2 Mini through toolchest's `/v1/chat/completions` while a generation instance runs on GPU 1. The model is in `/v1/models` and Live Performance.
- Router, generation and fork loads are refused on the GPUs a Radiance instance holds, and allowed again once it stops.
- A `tp: 2` instance runs on both R9700s, and the Server page shows the peer-to-peer line from Radiance's log.
- The image tag can be changed and rolled back from the UI without editing files. The new image is pulled before the old container stops.
- After a toolchest restart, a matching container is adopted with its models still loaded. A container that does not match is removed.
- A `.rad` file and a checkpoint folder download from Hugging Face. A starter entry can be added in two clicks. A bad config is refused with `--check`'s message. A model entry change is applied without a container restart.
- At least one media route (image generation or audio transcription) reaches a Radiance model through toolchest.
- On a host install (user install on the local workstation), an instance starts, serves a chat request and stops cleanly.
- On a host with no supported AMD GPU, the Radiance switch and sections are hidden. On RDNA3, instances run with a "less tuned upstream" note.

## Decisions

- **Scope** → All of the remaining #746 work: managed instances (host and container installs), models and config, and media routes.
- **Socket access** → Opt-in. setup.sh asks once, says that it is root-equivalent, recommends rootless Podman, and adds a compose override that mounts the socket.
- **Install-mode order** → Container install first, field-tested on asmodean. Host install in a later phase, tested before release.
- **Supported hosts** → RDNA4 fully. RDNA3 with a "less tuned" note. Strix Halo and other AMD GPUs start with a warning only. NVIDIA, Apple and CPU-only hide the feature.
- **Number of instances** → Several per host, each on its own whole GPUs, with model names unique across them.
- **Ports** → From the generation port range (first answer). Replaced by the network decision below for container installs. Host installs still take a port from the generation range.
- **Container networking** → Radiance is reached by container name on port 8000, on a shared bridge network. This replaces `container:llama-toolchest` networking, which a toolchest restart would break (no adoption) and which would block `setup.sh down`. The dashboard is not published. The user chose "join the compose network". Review then showed that Quadlet installs and the default networks have no name lookup, so the plan uses a dedicated network, `llama-toolchest-radiance`, that toolchest creates and joins itself. This gives the same behavior on every install type.
- **Orphaned containers at startup** → Adopt when the container matches its instance (image tag, GPUs, config). Otherwise stop and remove it.
- **Container security defaults** → Upstream's seccomp profile and normal SELinux labels by default. A per-instance *Allow io_uring* choice adds `label=disable`, with a note on what that turns off.
- **Done when** → asmodean field tests (1-GPU next to a gen instance, `tp: 2` with the P2P line, tag change and rollback, adoption after restart, one media route) plus a host-mode user install on the local workstation. RDNA3 is a later test, not a gate.
