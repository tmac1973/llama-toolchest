# Phase 01 — Builder project

**Depends on:** nothing · **Enables:** Phase 02 (the kind finds its builds) and Phase 04 (an instance needs a build)

## Goal

The Builds page can build skin-tokens.cpp at one pinned commit with toolchest's patch. A build has `skintokens-cli` and its libraries in `<data>/builds/<build-id>/`. The project shows only while generation is on. Nothing uses the build yet, so the phase is safe to ship alone.

## Files touched

- `internal/builder/project.go` — `ProjectSkinTokens = "skin-tokens.cpp"`, its `Project` entry, `skinTokensMapFlags`, and three new `Project` fields: `pinnedRef`, `patch` and `libDirs`.
- `internal/builder/patches/skin-tokens.patch` (new, embedded) — toolchest's patch, a copy of [skin-tokens.patch](skin-tokens.patch) in this folder.
- `internal/builder/projectpatch.go` (new) — applies a project's own patch. `patchset.go` stays for the llama.cpp patch sets; it works with release repositories and `git am`.
- `internal/builder/builder.go` — apply the patch after the checkout; copy libraries from `libDirs` too.
- `internal/builder/skintokens_project_test.go` (new), `internal/api/build_project_test.go` — tests.
- `web/templates/builds.html` — the project tooltip names skin-tokens.cpp (rigging of 3D models).
- `docs/guides/builds.md` — the project.

## Steps

1. **Project entry**, after `trellis` in `projects()`:
   - `ID: "skin-tokens.cpp"`, `Kind: "skintokens"`, `Repo: "https://github.com/localai-org/skin-tokens.cpp"`, `CloneDir: "skin-tokens.cpp"`, `Submodules: true`, `IDPrefix: "skintokens-"`, `Backends: gpuOnly`.
   - `BaseCMakeArgs`: `-DSKINTOKENS_BUILD_TESTS=OFF`, `-DSKINTOKENS_CPU_ALL_VARIANTS=OFF`, `-DGGML_HIP_GRAPHS=OFF`. These are the hand test's.
   - `Required`: `skintokens-cli`, candidate `bin/skintokens-cli`. No optional programs. `programsOnly: true`.
   - Release notes: `https://github.com/localai-org/skin-tokens.cpp/commit/{ref}`; latest: `https://github.com/localai-org/skin-tokens.cpp/commits`.
2. **Pinned commit.** `pinnedRef string`: "the only commit the project is built at, because toolchest's patch belongs to it; empty for any".
   - The value is `43aac7b0fe45f5cd802365e6964c13bfc5e5fb52`.
   - `latestRef` returns it. `listRefs` returns nothing. The build ID is then `skintokens-43aac7b-rocm`.
   - `checkRef` accepts no ref, `latest`, the full commit, or its first 7 or more characters. It runs before an empty ref becomes `latest`, so it must let that through. Every accepted form is turned into the full commit before the build ID is made, because `buildIDRef` shortens only a full commit, and `43aac7b0` would give a second ID for the same code. It refuses anything else with HTTP 400, before a build record is made: "skin-tokens.cpp is built at commit 43aac7b only, because toolchest adds its own patch to it".
3. **The patch.** One file with three changes. Checked on 2027-01-01: the patch applies on the pinned commit, `src/cli.cpp` and `src/backend.cpp` compile with it, and the CMake part was run in a small project of its own. It has not run on a GPU yet.
   - `src/cli.cpp`: `--seed N` sets `generation.seed` (`std::stoull`), next to `--max-tokens`, and is named in the two usage lines.
   - `src/backend.cpp`: when the device is chosen, print `backend: gpu <name>` or `backend: cpu <name>` to stderr. Phase 04 reads the word after the colon. The name alone is not enough: for the CPU it is the product name, such as "AMD Ryzen 9 …".
   - `CMakeLists.txt`: `find_package(nlohmann_json 3.11 QUIET)`; when it is not found, `FetchContent` downloads `https://github.com/nlohmann/json/releases/download/v3.11.3/json.tar.xz` with SHA256 `d6c65aca6b1ed68e7a182f4757257b107ae403032760ed6ef121c9d55e81757d`. The images do not have the package, and a new package would need new images.
4. **Apply it.** `patch string` on `Project` is the patch's text. After `checkoutRef`, write the text to a temporary file and run `git apply --whitespace=nowarn <file>` in the checkout (`runCmd` has no stdin). Write "==> Applying toolchest's patch" to the log. When it fails, the build does not start, and the error names the patch. The next build's `git checkout --force` removes the change, so the shared checkout needs no clean-up. `GitSHA` stays the upstream commit.
   - Two builds of one project share the checkout, and the second one's `git checkout --force` takes the patch away while the first may still compile. So a project with a patch builds one at a time. The builder keeps a set of such projects, under `b.mu`: the project goes in before `ensureRepo`, and comes out when the build ends or its preparation fails. `RunningBuilds` is not enough, because it does not know a build before its checkout has ended. A second build is refused with HTTP 409, before a build record is made: "skin-tokens.cpp is being built; wait for that build to end".
5. **Libraries.** The build puts `libggml.so` and `libggml-base.so` in `ggml/src/`, where the builder does not look: it copies from `lib/`, from the program's folder and from the build folder.
   - `libDirs []string` on `Project` lists more folders relative to the build folder; for this project `ggml/src`.
   - The other libraries are found already: `libskintokens.so*` in the build folder, `libggml-hip.so` and `libggml-cpu.so` in `bin/`.
   - The engine loads `libggml-hip.so` from the folder of the program, and `process.BuildEnv` puts that folder on the library path.
6. **Flag map** `skinTokensMapFlags`:
   - Call `cudaArchsMapFlags`.
   - Set `SKINTOKENS_ENABLE_VULKAN` to `ON` when `GGML_VULKAN` is `ON`, else to `OFF`. Its default is on, and its CMake file overwrites `GGML_VULKAN` with it.
   - Delete `LLAMA_OPENSSL`. With `GGML_HIP=ON`, delete `GGML_LTO`, and hide the LTO option for ROCm in `ProjectOptions`, as for trellis.cpp. The hand test built without LTO. Hide the `GGML_NATIVE` option too for the non-CUDA profiles: the engine's CMake file always turns it off.
7. **Tests.**
   - `FindProject`, `ProjectForKind("skintokens")`, the backend list, the ninja target `skintokens-cli`.
   - The flag map for each backend: Vulkan on only for Vulkan, LTO dropped only for ROCm, CUDA architectures set.
   - No ref, `latest`, `43aac7b`, `43aac7b0` and the full commit all give the build ID `skintokens-43aac7b-<profile>`. `main`, a tag and another commit get HTTP 400 and leave no build record.
   - With a small local repository as the project: the patch is applied, a second build on the same checkout applies it again, and a patch that does not fit stops the build with its name in the error.
   - A second build while one runs, or while one is still at its checkout, is refused. After the first has ended, or has failed at its checkout, it works.
   - A library in `ggml/src` is copied, and its symlinks stay symlinks.
   - The Builds page shows the project only while generation is on.
8. **Docs.** `docs/guides/builds.md` gets a section `## skin-tokens.cpp { #skintokens }`: what it is for, the pinned commit and the patch, the download of nlohmann/json during the build, CMake 3.25 and GCC 13 or newer for a host install, that the engine does not use the graphics part of an AMD or Intel processor, and that Metal and Vulkan builds are not tested in toolchest. Phase 07 tests Vulkan and changes that line.

## Build gate

`gofmt -l .` prints nothing; `go vet ./...`; `go test ./internal/builder/ ./internal/api/`; `make docs`.

## Test plan

- The automated tests above.
- By hand, on asmodean and after asking the user: build `latest` with the ROCm profile in the toolchest container. It took 101 s in the hand test. In the build folder, `LD_LIBRARY_PATH=. ./skintokens-cli` without arguments prints the usage with `--seed`, and `ldd` finds every library.
- In the same session, also after asking: download the three files of the folder `F16/` of `LocalAI-io/SkinTokens-GGUF` at revision `2c55d38ffe01871c6956103926cc4a40bd7acc8a` (1.25 GB) to a scratch folder with `curl`, and take the golem from `assets/showcase` of trellis.cpp. Run the built program by hand on the free GPU, as in the hand test, with `--beams 4` and the seeds 0, 1 and 1. The log says `backend: gpu`. The two runs with seed 1 give identical files, and seed 0 gives a different skeleton. The whole plan offers a new seed as the way to a better rig, so find this out first. When all seeds give the same rig, stop and ask the user before Phase 02.
- CUDA is tested in Phase 07.

## Commit

`feat(builder): build skin-tokens.cpp for rigging 3D models`

## Rollback

Revert the commit. Finished builds stay in `<data>/builds/` as folders that nothing reads; the user can delete them. No other project uses the three new fields, so the revert changes nothing for them.
