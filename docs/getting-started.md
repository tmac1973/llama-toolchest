# Getting started

## Install { #install }

On Linux, clone the repository and run the setup script:

```bash
git clone https://github.com/tmac1973/llama-toolchest.git
cd llama-toolchest
./setup.sh install              # default: container install
# or, for a containerless install on the host:
./setup.sh install --host
```

A container install needs Docker or Podman, with Compose, so install one of them first. The script detects your GPU and the container runtime, shows a summary, installs other missing prerequisites, then builds and starts llama-toolchest. When it finishes, the web UI is at `http://localhost:3000`.

| Mode | When to use it |
|---|---|
| Container (default) | Most users. The GPU SDKs and the build tools stay inside the container, away from your system. |
| Host (`--host`) | You already have a working GPU driver and want a leaner setup, or you need Vulkan. It installs the released `.deb`/`.rpm` and runs it as a systemd service. |

Other ways to install:

- **macOS:** on an Apple Silicon Mac, the same `./setup.sh install` runs a macOS setup with no container. See [macOS](macos.md).
- **By hand:** install the released packages without `setup.sh`. See [Manual install](manual-install.md).
- **HTTPS and a login:** for a server that others can reach, see [Secure install](secure.md).

The [README](https://github.com/tmac1973/llama-toolchest#installation) lists the other `setup.sh` options: SDK flags, switching between container and host, ROCm versions, and the full command list.

### Docker with an NVIDIA GPU { #docker-nvidia }

Toolchest's container gets the GPUs by a CDI name, and so do the containers that toolchest starts for Strata, Basalt and ACE Music. Docker 28.3 and newer accept such names. Docker 25 to 28.2 accept them only after you turn the feature on. `setup.sh` checks this, turns it on if needed, and restarts Docker. To do it yourself:

```sh
sudo nvidia-ctk runtime configure --runtime=docker --cdi.enabled
sudo systemctl restart docker
```

### Podman with an NVIDIA GPU { #podman-nvidia }

Podman finds an NVIDIA GPU through a CDI file, which the NVIDIA Container Toolkit writes. `setup.sh` installs the toolkit and writes the file if Podman has none that it can use.

Podman 5.4 or newer needs nothing more. Older versions, such as Podman 4.9 on Ubuntu 24.04 and 4.3 on Debian 12, have two limits that `setup.sh` works around:

- **The format of the CDI file.** Toolkit 1.19 and newer write a format that Podman before 5.1 cannot read. For such a Podman, `setup.sh` writes the older format to `/etc/cdi/nvidia.yaml`.
- **Docker Compose.** `podman compose` uses Docker Compose when it is installed. Before Podman 5.4, a container started that way has no GPU, and there is no error message. `setup.sh` uses `podman-compose` instead, and offers to install it if it is missing.

The CDI file names the libraries of the NVIDIA driver, so it has to be written again after a driver update. Toolkit 1.18 and newer do that by themselves, but from 1.19 on in the format that Podman before 5.1 cannot read. With such a Podman, run this after each driver update:

```sh
sudo nvidia-ctk cdi generate --output=/etc/cdi/nvidia.yaml --feature-flag=no-additional-gids-for-device-nodes
```

Or tell toolkit 1.19 or newer once to always use the older format:

```sh
echo NVIDIA_CTK_CDI_GENERATE_FEATURE_FLAGS=no-additional-gids-for-device-nodes | sudo tee -a /etc/nvidia-container-toolkit/nvidia-cdi-refresh.env
sudo systemctl restart nvidia-cdi-refresh.service
```

The toolkit then keeps `/var/run/cdi/nvidia.yaml` up to date, and Podman prefers that file to the one in `/etc/cdi`.

Podman 3.4, the version in Ubuntu 22.04, cannot use these files at all. Use Docker there.

### Stopping the container { #stop-container }

`./setup.sh down` stops toolchest and the engines it runs, except [Radiance instances](guides/radiance.md#restarts), which keep running. Most stops are quick, but an engine can be slow to end, so the container gets up to 60 seconds before it is killed.

`docker restart`, `podman restart` and the systemd unit for rootless Podman use the same limit. A container from an older release can still have a limit of 10 seconds. It gets the new one when `setup.sh` creates it again, with `./setup.sh up`, `quick` or `rebuild`. If toolchest starts at login through the systemd unit, write the unit again:

```bash
./setup.sh disable
./setup.sh enable
./setup.sh up
```

If you run `podman-compose` yourself, without `setup.sh`, add `--podman-run-args=--stop-timeout=60`. It uses the limit in the compose file only for its own `down`, `stop` and `restart`.

On a host install, systemd gives toolchest and its engines 90 seconds.

## First steps { #first-steps }

Open `http://localhost:3000`, then:

1. **Build llama.cpp.** On Builds (`/builds`), pick the profile for your hardware (CUDA, ROCm, Vulkan, Metal or CPU) and start a build.
2. **Download a model.** On Download Models (`/models/browse`), *Recommended LLMs* lists models that fit this machine, or *Search GGUFs* finds a GGUF repo where you pick a quant (`Q4_K_M` is a good default).
3. **Enable it.** On Models (`/models`), turn on the model's *On* switch.
4. **Autoconfigure it.** Press *Autoconfigure* on the model and say how long your conversations or documents are. Review the settings and press *Save and apply*. It calculates what fits in VRAM and test-loads it. For the advice of the publisher too, install the helper model on Settings (`/settings`) first.
5. **Start the server.** On Server (`/server`), press *Start*.
6. **Autotune it (optional).** Press *Autotune* on the model to measure faster speed settings. Then press *Use these settings* on the result you want. It takes a while, and the server cannot answer other requests while it runs.
7. **Send a request** to the OpenAI-compatible address in the *API Endpoint* card, with the model's public name in the `model` field.

These steps set up llama.cpp, the default engine. The other engines are optional: turn them on in Settings (`/settings#engines`). [Concepts](concepts.md) says how they differ, and each one's own page has its steps.

## On a phone { #phone }

The web UI works on a phone. On a touch screen 960 pixels wide or less (a phone held either way), or on any window 768 pixels wide or less, `http://<host>:3000` opens a home screen instead of the sidebar. GPU, VRAM, CPU and RAM sit at the top, with a large button for each section below.

A section page uses the whole screen. The status is still at the top, but it scrolls away as you move down the page. Once it has gone, the bar pinned at the top shows a one-line summary, such as `VRAM 10.1/32.0GiB · CPU 6% · RAM 20.4/60.2GiB`, with VRAM added up over all GPUs. Tap the summary to jump back to the full status, or tap **Sections** to go back to the home screen.

On the Server page, the engine tabs list each instance as a block with one value per line instead of a wide table row, so you can read it without scrolling sideways. The lists of Radiance, Basalt, Strata and fork models on the Models page work the same way.

A wider window, such as a desktop browser filling half of a 1920 or 1600 pixel screen, keeps the sidebar and opens Server.
