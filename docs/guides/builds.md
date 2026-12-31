# Builds

The Builds page compiles the engines that toolchest builds from source. llama.cpp is always there. Its [forks](forks.md) and the generation projects (stable-diffusion.cpp, acestep.cpp, audio.cpp and trellis.cpp) show while they are turned on in Settings (`/settings#engines`).

Each build is one version of one project, for one backend, and you can keep several. Choose the llama.cpp build on the Server tab. A generation instance has its own build setting.

[Radiance](radiance.md), [Basalt](basalt.md), [Strata](strata.md) and [ACE Music](acemusic.md) are not on this page. They run from container images, so there is nothing to build.

## Profiles { #profiles }

Only backends found on this system show. **CUDA**: NVIDIA; needs the CUDA toolkit. **ROCm**: AMD; toolchest detects the GPU arch (set `GPU_TARGETS` in Extra CMake Flags to change it). With more than one ROCm, a *ROCm Install* picker shows. **Vulkan**: any vendor; host installs only. **Metal**: Apple Silicon Macs; needs `cmake` and `ninja` from Homebrew (see [macOS](../macos.md)). **CPU**: always available, for llama.cpp only. The page turns off the profiles that the chosen project cannot use.

## Ref { #ref }

For llama.cpp, a release tag (`v*` or `b*`) or `latest`, which is the newest `b*` tag. rocWMMA FlashAttention was removed at `b10332`, but it is still the fastest prompt reading on RDNA4. To use it, pin an older ref.

The forks have their own refs: Avalon builds only its newest commit, and llamAmpere offers its `vX.Y.Z` releases. So do the generation projects. stable-diffusion.cpp offers its `master-N` tags. acestep.cpp builds its default branch. audio.cpp offers its `vX.Y.Z` release tags, and `latest` is the newest of them. Its side-build tags, such as `v0.9.8-mr3-acemusic`, are not offered. trellis.cpp needs v0.9.1 or newer, because older versions ignore the limit on the number of faces. Upstream has not tagged v0.9.1 yet, so for now `latest` builds the `main` branch and the list has no tags. As soon as a new enough version is tagged, `latest` builds that instead.

## Options and Extra CMake Flags { #options-and-extra-cmake-flags }

Each toggle says when to use it. Extra CMake Flags takes anything else that CMake accepts; the preview shows the final flags. Vulkan tuning is in the runtime environment in Settings.

ROCm builds of stable-diffusion.cpp have no *Link-Time Optimization* toggle. Newer stable-diffusion.cpp versions link with ROCm's own compiler, which cannot read the LTO files that GCC makes for ggml, so the build failed with "undefined symbol" errors. ROCm builds of trellis.cpp link the same way, so they have no toggle either.

## trellis.cpp { #trellis }

[trellis.cpp](https://github.com/pwilkin/trellis.cpp) turns a picture into a textured 3D model. The feature is being added in parts. You can build trellis.cpp, download [its models](generation.md#models-3d), and add, measure and start an instance, but there is no way yet to send it your own pictures from toolchest.

The project shows on Builds while generation backends are on. A build makes `trellis-server` and `trellis-cli`, and takes about 3 minutes on a 16-core CPU. While it configures, it downloads the source of libwebp from GitHub, so the machine needs internet access. On a ROCm host install it also needs the hipCUB headers; see [Manual install](../manual-install.md#image-and-music-generation-backends).

We have run it on a Radeon AI PRO R9700 with ROCm. CUDA builds are not tested yet, and Metal builds are offered but nobody has tried one with toolchest.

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
