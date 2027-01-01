# Builds

The Builds page compiles the engines that toolchest builds from source. llama.cpp is always there. Its [forks](forks.md) and the generation projects (stable-diffusion.cpp, acestep.cpp, audio.cpp, trellis.cpp and skin-tokens.cpp) show while they are turned on in Settings (`/settings#engines`).

Each build is one version of one project, for one backend, and you can keep several. Choose the llama.cpp build on the Server tab. A generation instance has its own build setting.

[Radiance](radiance.md), [Basalt](basalt.md), [Strata](strata.md) and [ACE Music](acemusic.md) are not on this page. They run from container images, so there is nothing to build.

## Profiles { #profiles }

Only backends found on this system show. **CUDA**: NVIDIA; needs the CUDA toolkit. **ROCm**: AMD; toolchest detects the GPU arch (set `GPU_TARGETS` in Extra CMake Flags to change it). With more than one ROCm, a *ROCm Install* picker shows. **Vulkan**: any vendor; host installs only (see [Vulkan and several GPUs](#vulkan-gpus)). **Metal**: Apple Silicon Macs; needs `cmake` and `ninja` from Homebrew (see [macOS](../macos.md)). **CPU**: always available, for llama.cpp only. The page turns off the profiles that the chosen project cannot use.

## Ref { #ref }

For llama.cpp, a release tag (`v*` or `b*`) or `latest`, which is the newest `b*` tag. rocWMMA FlashAttention was removed at `b10332`, but it is still the fastest prompt reading on RDNA4. To use it, pin an older ref.

The forks have their own refs: Avalon builds only its newest commit, and llamAmpere offers its `vX.Y.Z` releases. So do the generation projects. stable-diffusion.cpp offers its `master-N` tags. acestep.cpp builds its default branch. audio.cpp offers its `vX.Y.Z` release tags, and `latest` is the newest of them. Its side-build tags, such as `v0.9.8-mr3-acemusic`, are not offered. trellis.cpp needs v0.9.1 or newer, because older versions ignore the limit on the number of faces. Upstream has not tagged v0.9.1 yet, so for now `latest` builds the `main` branch and the list has no tags. As soon as a new enough version is tagged, `latest` builds that instead. skin-tokens.cpp is built at [one commit](#skintokens) only.

## Options and Extra CMake Flags { #options-and-extra-cmake-flags }

Each toggle says when to use it. Extra CMake Flags takes anything else that CMake accepts; the preview shows the final flags. Vulkan tuning is in the runtime environment in Settings.

ROCm builds of stable-diffusion.cpp have no *Link-Time Optimization* toggle. Newer stable-diffusion.cpp versions link with ROCm's own compiler, which cannot read the LTO files that GCC makes for ggml, so the build failed with "undefined symbol" errors. ROCm builds of trellis.cpp link the same way, so they have no toggle either, and neither do those of skin-tokens.cpp, where nobody has tried LTO. skin-tokens.cpp shows *Native CPU Optimizations* only for CUDA, where it picks the GPU architectures: the engine always builds its CPU code without it.

## Vulkan and several GPUs { #vulkan-gpus }

Vulkan numbers the GPUs in its own order. It also lists cards that toolchest does not show: toolchest lists the GPUs of one vendor, so an Intel card beside two Radeons is only in Vulkan's list. To start a Vulkan build on the GPU you chose, toolchest runs `vulkaninfo` and looks for the card at the same PCI address. It passes the result in `GGML_VK_VISIBLE_DEVICES`:

- **llama.cpp** gets the GPUs that toolchest shows, in the same order, so *GPU 0* in the model settings is GPU 0. It does not see other cards, so *All GPUs* means the GPUs on the Server page. Evaluations get the same list.
- **A generation backend** gets the one GPU of its instance.

To choose the list for llama.cpp yourself, for example to split a model over an NVIDIA and an AMD card, set `GGML_VK_VISIBLE_DEVICES` in the [runtime environment](settings.md#runtime-environment). It takes Vulkan's numbers, which `vulkaninfo --summary` shows. Put toolchest's GPUs first and in its order, or the GPU choice in the model settings picks other cards. Toolchest does not count the memory of cards it does not show.

When toolchest cannot find a card, for example because `vulkaninfo` is not installed any more, everything still starts, but may use another GPU. llama-toolchest's log then has a warning with the reason. It starts with *cannot give llama.cpp toolchest's GPUs* or *cannot tell which Vulkan device the instance's GPU is*.

trellis.cpp also has Vulkan steps of its own that ignore `GGML_VK_VISIBLE_DEVICES`. For these, toolchest sets `DRI_PRIME` to the card's PCI address, which hides the other cards from `trellis-server`. This needs Mesa's device-select layer, which `mesa-vulkan-drivers` installs on Ubuntu and Fedora. A machine with only NVIDIA's driver may not have it. Then those steps take the GPU with the most memory, and the log warns that toolchest *cannot hide the other GPUs*. Install that package, or use a CUDA build of trellis.cpp.

## trellis.cpp { #trellis }

[trellis.cpp](https://github.com/pwilkin/trellis.cpp) turns a picture into a textured 3D model. Once it is built, download one of its [model sets](3d-models.md#sets), add an instance and measure it. [3D models](3d-models.md) has the rest.

The project shows on Builds while generation backends are on. A build makes `trellis-server` and `trellis-cli`, and takes about 3 minutes on a 16-core CPU. While it configures, it downloads the source of libwebp from GitHub, so the machine needs internet access. On a ROCm host install it also needs the hipCUB headers; see [Manual install](../manual-install.md#image-and-music-generation-backends).

We have run it on a Radeon AI PRO R9700 with ROCm. CUDA builds are not tested yet, and Metal builds are offered but nobody has tried one with toolchest.

## skin-tokens.cpp { #skintokens }

[skin-tokens.cpp](https://github.com/localai-org/skin-tokens.cpp) rigs a 3D model: it gives a character a skeleton, and skin weights that say how much each point of the surface follows each bone. An animation tool or a game engine needs both to move the character. The engine is a port of [SkinTokens](https://github.com/VAST-AI-Research/SkinTokens) that needs neither Python nor Blender.

!!! note
    This feature is being added in parts. You can build the engine, download [its model](generation.md#rigging), add an instance and press *Measure*, which rigs a test character. Jobs for your own models come in a later version.

The project shows on Builds while generation backends are on. A build makes one program, `skintokens-cli`, which rigs one model and then ends. There is no server. The build takes about 1.5 minutes on a 16-core CPU with ROCm.

**One commit.** Upstream has no releases, so toolchest always builds commit `43aac7b`, the one we tested, and refuses any other ref. It also applies a small patch of its own, which

- adds a `--seed` option, so that you can ask for another skeleton for the same model;
- prints whether the engine runs on the GPU or on the CPU, because it changes to the CPU without a word when it finds no GPU;
- downloads the source of [nlohmann/json](https://github.com/nlohmann/json) from GitHub during the build when the machine does not have version 3.11 or newer. Such a machine needs internet access.

All builds of the project use the same source folder, and the patch is in it. So only one can run at a time. A second one is refused until the first has ended.

**What it needs.** The container images have the tools. A host install needs CMake 3.25 and GCC 13, or newer versions of them. On AMD, Intel and NVIDIA the engine takes dedicated cards only: it does not use the graphics part of a processor.

We have run it on a Radeon AI PRO R9700 with ROCm. CUDA builds are not tested yet. Vulkan and Metal builds are offered, but not tested with toolchest.

## Saved flag sets { #saved-flag-sets }

Enter a *Build Tag* and press *Save Flags* to keep toggles and extra flags under that name, then replay them on any ref.

A flag set belongs to the project and the profile it was saved with. *Saved Flag Sets* lists only the sets of the chosen project and profile, so a llama.cpp set does not show for stable-diffusion.cpp, a fork or a patch set. Two projects can each have a set with the same name. Older sets, saved before sets had a project, become llama.cpp sets: they were all saved with the llama.cpp toggles.

## llama.cpp + RDNA boosts { #patch-sets }

[RDNA boosts](https://github.com/stew675/llama-cpp-rdna-boosts) is a set of patches on upstream llama.cpp. It makes AMD RDNA2, RDNA3 and RDNA4 GPUs faster. The patches apply to an older upstream commit, the *base*. All features are on, with no extra options. ROCm only.

1. **Build it**: on Builds, choose *llama.cpp + RDNA boosts* and a ROCm profile. Then choose a release. The build gets a name like `rdna-b13383-r578-rocm` and an *RDNA boosts* badge.
2. **Use it**: on the Server tab, choose the build as the router's build. To go back, choose an upstream build. *Auto* does not choose a patched build while an upstream build can run.

- **Tested**: the release that this toolchest version was tested with. **Untested**: a newer release. It usually works, but nobody tested it with this toolchest. The list shows the newest release and the ten most recent ones after the first build.
- The build fails if the patched source is not exactly the source of the release.
- The build counts as its base (for example `b13383`). Toolchest does not write launch options that are newer than the base. New upstream options and new model types arrive only when the patch set moves to a newer base.
- Benchmarks, Autotune and Autoconfigure can use a patched build like any build. To compare, run a benchmark on the patched build and on the upstream build of the same base.
