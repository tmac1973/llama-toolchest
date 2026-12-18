# Phase 01 — Builder project

**Depends on:** nothing · **Enables:** Phase 03 (an instance needs a build)

## Goal

The Builds page can build audio.cpp. A build has `audiocpp_server` in `<data>/builds/<build-id>/`. The project shows only while generation is on, like sd.cpp and acestep.cpp. Nothing uses the build yet, so the phase is safe to ship alone.

## Files touched

- `internal/builder/project.go` — `ProjectAudioCpp = "audio.cpp"`, its `Project` entry, flag map, refs.
- `internal/builder/builder.go` — the per-project result switch if needed; Ninja targets (step 4).
- `internal/builder/project_test.go`, `internal/api/build_project_test.go` — tests.
- `web/templates/builds.html` — the project tooltip names audio.cpp.
- `docs/` — the builds page in the docs lists the project.

## Steps

1. **Project entry.**
   - ID `audio.cpp`, `Kind: "audiocpp"`, repo `https://github.com/0xShug0/audio.cpp`, clone dir `audio.cpp`, `Submodules: true` (ggml and the server front ends are submodules), ID prefix `audiocpp-`.
   - Backends: `gpuOnly` (rocm, cuda, vulkan, metal).
   - Required binary `audiocpp_server` (`bin/audiocpp_server`). Optional: `audiocpp_cli` (useful for tests by hand).
2. **Flag map** (`mapFlags`), from the profile's ggml flags to audio.cpp's options:
   - `GGML_HIP=ON` → `ENGINE_ENABLE_HIP=ON`. Also set `CMAKE_C_COMPILER`/`CMAKE_CXX_COMPILER` to the ROCm clang (`<ROCM_PATH>/llvm/bin/clang(++)`, the same lookup the llama.cpp ROCm build uses) and keep `GPU_TARGETS`.
   - `GGML_CUDA=ON` → `ENGINE_ENABLE_CUDA=ON`. CUDA archs as for acestep.cpp (`cudaArchsMapFlags`: `native` when `GGML_NATIVE=ON`, else the safe list).
   - `GGML_VULKAN=ON` → `ENGINE_ENABLE_VULKAN=ON`. `GGML_METAL=ON` → `ENGINE_ENABLE_METAL=ON`.
   - Keep `CMAKE_BUILD_TYPE=Release`.
   - Base args: `AUDIOCPP_USE_SYSTEM_OPENSSL=ON`, `AUDIOCPP_BUILD_NATIVE_MODEL_MANAGER=OFF`, `ENGINE_BUILD_EXAMPLES=OFF`.
   - Build the full model set (`AUDIOCPP_MODEL_SET=full`), so later audio.cpp sets need no rebuild.
   - Read `CMakeLists.txt` at the pinned tag first and check each option name.
3. **Refs.**
   - `listRefs` lists the repo's `v*` tags without a suffix, newest first; "latest" is the newest of them.
   - `main` stays selectable.
   - Build IDs: `audiocpp-v0.9.8-rocm`, `audiocpp-main-<sha7>-cuda`.
4. **Ninja targets.** Build only `audiocpp_server` and `audiocpp_cli` if the builder can pass targets for this project (today targets are nil except for forks). This saves the time spent on tests and tools. If it needs a bigger builder change, build everything and note the cost.
5. **Host ROCm note.** A host build on Fedora fails without `hipcub-devel` and `rocprim-devel`. Add the packages to the host-install notes and docs (the toolchest image already has them).
6. **Tests.**
   - `TestFindProject` and `TestProjectBackends` include the project.
   - The flag map for each backend.
   - Tag filter: suffixed tags are left out and the newest plain tag wins.
   - `ProjectForKind("audiocpp")` returns the project.
   - The builds page shows the project only while generation is on.

## Done when

On asmodean (container install, ROCm 10.2), the Builds page builds `audiocpp-<tag>-rocm`, and `audiocpp_server --version` in the build folder prints the tag. CUDA on compute2 is tested in Phase 06.
