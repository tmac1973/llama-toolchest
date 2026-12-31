# Manual install (no setup.sh)

These are the Linux packages. On a Mac, see [macOS → Manual install](macos.md#manual-install).

If you'd rather skip `setup.sh` entirely, the released `.deb`/`.rpm` packages are self-contained:

```bash
# Fedora / RHEL
curl -LO https://github.com/tmac1973/llama-toolchest/releases/latest/download/llama-toolchest_<VERSION>_linux_amd64.rpm
sudo dnf install ./llama-toolchest_<VERSION>_linux_amd64.rpm

# Debian / Ubuntu
curl -LO https://github.com/tmac1973/llama-toolchest/releases/latest/download/llama-toolchest_<VERSION>_linux_amd64.deb
sudo apt-get install ./llama-toolchest_<VERSION>_linux_amd64.deb
```

The package installs:

- `/usr/bin/llama-toolchest` — the binary
- `/usr/lib/systemd/{system,user}/llama-toolchest.service` — systemd unit (not enabled by default)
- `/etc/llama-toolchest/llama-toolchest.yaml.example` — example config
- Hard deps on the build toolchain (`cmake`, `ninja-build`, `git`, etc.) so llama.cpp and the other engines that are built from source can compile inside the UI

After install, configure and start the service yourself.

## User-scope (recommended for single-user setups)

```bash
# Create a user config
mkdir -p ~/.config/llama-toolchest
cp /etc/llama-toolchest/llama-toolchest.yaml.example ~/.config/llama-toolchest/llama-toolchest.yaml
$EDITOR ~/.config/llama-toolchest/llama-toolchest.yaml    # set data_dir, optional models_dir, etc.

# Enable + start
systemctl --user enable --now llama-toolchest
loginctl enable-linger $USER    # so the service survives logout
```

## System-scope (multi-user or root-managed)

```bash
sudo cp /etc/llama-toolchest/llama-toolchest.yaml.example /etc/llama-toolchest/llama-toolchest.yaml
sudoedit /etc/llama-toolchest/llama-toolchest.yaml          # set data_dir to /var/lib/llama-toolchest etc.
sudo systemctl enable --now llama-toolchest
```

## Where the config is read from

On startup the binary loads the first config file it finds, in this order:

1. `$LLAMA_TOOLCHEST_CONFIG` — explicit override (set it in a systemd drop-in to force a specific path)
2. `$XDG_CONFIG_HOME/llama-toolchest/llama-toolchest.yaml` (if `XDG_CONFIG_HOME` is set)
3. `~/.config/llama-toolchest/llama-toolchest.yaml` — user-scope
4. `/etc/llama-toolchest/llama-toolchest.yaml` — system-scope

A user config takes precedence over the system one when both exist. If none
exist, built-in defaults are used.

The config can hold your Hugging Face token, ModelScope token and API key.
Settings saves it readable by its owner only (mode 0600). If you write the
file by hand, run `chmod 600` on it; llama-toolchest logs a warning at startup
while a config with secrets is readable by other users. So the system-scope flow above works with
the packaged unit as-is — no `--config` flag or env var needed. To pin a
non-standard location anyway:

```bash
sudo systemctl edit llama-toolchest    # add under [Service]:
# Environment=LLAMA_TOOLCHEST_CONFIG=/path/to/llama-toolchest.yaml
```

## GPU SDKs

The package doesn't pull GPU SDKs — install them yourself for the backend you want to compile against:

- **ROCm** — `rocm-hip-devel rocblas-devel hipblas-devel rocm-cmake` (Fedora) / `rocm-dev` (Debian/Ubuntu)
  - The minimal Debian/Ubuntu set, if `rocm-dev` pulls more than you want:
    `hipcc libamdhip64-dev librocblas-dev libhipblas-dev rocm-cmake`
  - Or AMD's ROCm 10.1, from `stable.repo.amd.com` (see AMD's
    [install guide](https://rocm.docs.amd.com/en/latest/install/rocm.html)):
    `amdrocm-core-dev10.1-<gfx>` (Debian/Ubuntu) / `amdrocm-core-devel10.1-<gfx>`
    (RHEL family), where `<gfx>` is your GPU's target, e.g. `gfx1100`. It can
    sit beside your distro's ROCm but not beside AMD's 7.2.4-or-older packages.
  - `libamdhip64-dev` is the one to check first: it ships the
    `hip-lang-config.cmake` that `enable_language(HIP)` needs, and without it
    the build stops at "does not contain the HIP runtime CMake package" even
    though `hipcc` is on PATH.
- **CUDA** — `cuda-toolkit` (Fedora/Debian via NVIDIA's repo)
- **Vulkan** — see [Vulkan section in README](https://github.com/tmac1973/llama-toolchest/blob/main/README.md#vulkan)

## Generation backends { #image-and-music-generation-backends }

These make images, video, music, sound effects and 3D models, and are optional
(Settings → Generation backends). Four things matter for a host install:

- **Ports.** Each backend instance keeps its own port, from a range that
  starts at 8081 and holds 8 ports by default, up to 64 (`gen_port_start` and
  `gen_port_count` in the config, or Settings). Stopped instances keep their
  ports too, so the number of ports is the most instances you can create. Fork,
  Radiance and Basalt instances take ports from the same range, and so do
  Strata instances with Podman. A
  new instance gets the lowest free port unless you pick one in the range when
  you create or edit it, which lets a re-created instance keep the port its
  clients already use. The range must not include
  the UI port or `llama_port`. Open the range in your firewall if you want
  to reach the backends' own web pages from other machines; the image,
  video, music, sound and 3D APIs go through the UI port and don't need it.
- **The sd-server web UI.** Building stable-diffusion.cpp with its built-in
  web UI needs Node.js 20 or newer and `pnpm` on `PATH`. The package only
  recommends `nodejs`; install pnpm with `sudo npm install -g pnpm@10.34.10`
  (the version the container images use). pnpm 11 and 12 do not work: they
  stop at a build script of one of the web UI's dependencies.
  `./setup.sh install --host` offers to run that command for you when
  Node.js 20+ and npm are already there, and `./setup.sh deps --host` reports
  both. Without pnpm the Builds page leaves the web UI option off, and the
  API still works.
- **audio.cpp and trellis.cpp need hipCUB on a ROCm host.** Both sort on the
  GPU with it, so a ROCm build of audio.cpp (sound effects) or trellis.cpp
  (3D models) stops at "'hipcub/hipcub.hpp' file not found" without the
  headers. On Fedora install `hipcub-devel` and `rocprim-devel`; on other
  distros, the hipCUB and rocPRIM development packages. The ROCm 10
  container image already has them.
- **ffmpeg, for videos with sound.** LTX and Wan2.2 S2V write a WebM with
  sound through `ffmpeg` with the `libvpx-vp9` and `libopus` encoders. The
  package recommends `ffmpeg` (`ffmpeg-free` on Fedora), `./setup.sh install
  --host` offers to install it, and `./setup.sh deps --host` reports it.
  Without it those jobs are refused before they start; see
  [Videos with sound need ffmpeg](guides/generation.md#ffmpeg).

## Engines that run in containers { #radiance-instances }

[Radiance](guides/radiance.md), [Basalt](guides/basalt.md), [Strata](guides/strata.md) and [ACE Music](guides/acemusic.md) instances run in containers even on a host install, so toolchest needs the container engine's socket. Name it in the unit's override (`systemctl --user edit llama-toolchest`, or `sudo systemctl edit llama-toolchest`):

```ini
[Service]
Environment=LLAMA_TOOLCHEST_ENGINE_SOCKET=%t/podman/podman.sock
```

`%t` is your runtime folder (`/run/user/<uid>`); start the socket with `systemctl --user enable --now podman.socket`. Rootless Podman is the safer choice: Docker's socket needs the `docker` group on a user install, and that group is root access to the machine.

On NVIDIA GPUs, Podman must be 5.4 or newer. With an older one, such as Podman 4.9 on Ubuntu 24.04, use Docker 25 or newer:

```ini
[Service]
Environment=LLAMA_TOOLCHEST_ENGINE_SOCKET=/var/run/docker.sock
```

Set the line also when both engines are installed: without it, toolchest looks for Podman's socket first. Each instance listens on `127.0.0.1` at a port of the generation range, apart from Strata's with Docker, which have no port. See the host install sections of [Radiance](guides/radiance.md#host-install), [Basalt](guides/basalt.md#host-install) and [Strata](guides/strata.md#host-install).

Do not share one models folder between two installs that both use Strata. One install can delete [prepared files](guides/strata.md#prepared) that the other one needs.

## Switching to script-managed install later

You can rerun `./setup.sh install --host` later if you'd rather have the script manage the config and service for you — it's safe to run on top of a manual install.

Open `http://localhost:3000` once the service is running.

## Uninstall { #uninstall }

`./setup.sh uninstall --host` stops the service and removes the package (or the binary, for a build from source). It also works on a manual install; run it with `sudo` if that is a system-scope one. To do it without the script, disable the service and remove the package:

```bash
systemctl --user disable --now llama-toolchest    # system-scope: sudo systemctl disable --now llama-toolchest
sudo dnf remove llama-toolchest                   # Debian/Ubuntu: sudo apt-get remove llama-toolchest
```

Either way, your settings, downloaded models and builds stay, and a later install uses them again:

| | User-scope | System-scope |
|---|---|---|
| Config file | `~/.config/llama-toolchest/` | `/etc/llama-toolchest/` |
| Models, builds, model settings | `~/.local/share/llama-toolchest/` | `/var/lib/llama-toolchest/` |

These are the folders the script uses. If the config sets a `data_dir` or `models_dir` outside them, your files are there instead, and the script never deletes them.

The script asks whether to delete the two folders as well. The default answer is no, and `--yes` keeps them too. When they stay, it prints the command that deletes them, so you can do that later.

A container install works the same way: `./setup.sh uninstall` keeps the data volume and prints the command that removes it.
