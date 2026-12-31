# Troubleshooting

## "failed to open the port" at startup { #port-in-use }

Another program already uses the port, usually a llama-toolchest that is still running. The new one exits before it touches any files or containers, so the running one carries on undisturbed. If the port belongs to something else, stop that program or set a different `listen_addr` in the config file.

Changing the port is not a way to run two copies of llama-toolchest side by side on one Docker or Podman. At startup, each copy removes the Radiance, Basalt, Strata and ACE Music containers it finds, including those of the other copy.

## Start does nothing, or "no compiled build available" { #start-does-nothing-or-no-compiled-build-available }

There is no successful build. Build llama.cpp on Builds. For a generation or fork instance, build the project that the message names. Radiance, Basalt, Strata and ACE Music need no build: they run from a container image.

## Model will not load, or llama-server crashes { #model-will-not-load-or-llama-server-crashes }

Check Server Logs. (For another engine, open *Logs* in the **⋯** menu of the instance.) The Server Logs start again with each router start, so for an earlier crash use [Engine notes](guides/server.md#engine-notes): it keeps each crash with its error lines. To look at a crash with a debugger, turn on [crash dumps](guides/settings.md#crash-dumps) first; they are off by default. If you use tensor parallelism, try a layer-split GPU Assignment.

## Model missing from `/v1/models` { #model-missing-from-v1models }

For a llama.cpp model, check its *On* switch, then restart the server. For the other engines:

- A generation instance must be enabled and measured.
- A fork or Radiance instance must run. A stopped one is not in the list, even when it has an idle stop and a request would start it.
- A Basalt or Strata instance must run, or have an idle stop that lets a request start it. One that you stopped yourself is not in the list.
- An external endpoint must answer.

## Stuck on "loading" { #stuck-on-loading }

It probably failed to start; check Server Logs.

## "needs ffmpeg" on a video or Measure { #ffmpeg }

A WebM video with sound (LTX, Wan2.2 S2V) needs `ffmpeg` with `libvpx-vp9` and `libopus`. Install it where llama-toolchest runs, or rebuild the container image with `./setup.sh rebuild`. See [Videos with sound need ffmpeg](guides/generation.md#ffmpeg).

## Out of VRAM { #out-of-vram }

Run Autoconfigure, or lower GPU Layers or Context Size, use KV Cache Quant, or lower Max loaded models. If a load that fits by the estimate still runs out of memory, raise the [GPU memory margin](gpu/memory-margin.md#oom) of that GPU.

## A Vulkan build runs on the wrong GPU { #vulkan-wrong-gpu }

Vulkan numbers the GPUs in its own order. See [Vulkan and several GPUs](guides/builds.md#vulkan-gpus) for how toolchest finds the right card, the warnings it logs when it cannot, and how to choose the cards yourself.

## No NVIDIA GPU in a Podman container { #podman-nvidia }

"unresolvable CDI devices nvidia.com/gpu=all" means that Podman found no CDI file it can read. If the container starts but toolchest shows no GPU, an old Podman may have started it through Docker Compose. `./setup.sh deps` checks for both and prints the command that fixes them; then run `./setup.sh rebuild`. See [Podman with an NVIDIA GPU](getting-started.md#podman-nvidia).

## No sampling presets { #no-sampling-presets }

None were found for this model. Try *↻ Refresh presets* later.

## "could not be parsed" or "was written by a newer version" { #store-read-only }

A settings file under `<data>/config` (for example `models.json`, `builds.json`, `benchmarks.json`, `generation.json`, `forks.json`, `endpoints.json`, `radiance.json`, `basalt.json` or `strata.json`) could not be read. The page that uses it shows a warning and stops saving to it, so nothing overwrites the file. What the file held is still shown and still runs when the file came from a newer version; when the file is damaged, that part starts empty. Changes are refused with the same warning. Fix the file, restore it from a backup, or upgrade llama-toolchest if a newer version wrote it. Then restart llama-toolchest.

The generation and fork warnings show on the Server and Models pages, the endpoint warning on the External endpoints card in Settings, and the Radiance, Basalt and Strata warnings on their tabs of the Server page.

llama.cpp: [github.com/ggml-org/llama.cpp](https://github.com/ggml-org/llama.cpp)

## Radiance instance does not start { #radiance }

See [Radiance troubleshooting](guides/radiance.md#troubleshooting): engine socket access, old engines, config refusals, an instance that stays in `starting`, GPU IDs and ports.

## Strata instance does not start { #strata }

See [Strata troubleshooting](guides/strata.md#troubleshooting): engine access, a missing CDI file, an old driver, models that are not in the list, and saves that fail.

## Basalt instance does not start { #basalt }

See [Basalt troubleshooting](guides/basalt.md#troubleshooting): engine access, an engine that is too old, a missing CDI file, an old driver, refused settings, and models that are slow or do not fit.
