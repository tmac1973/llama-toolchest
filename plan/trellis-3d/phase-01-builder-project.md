# Phase 01 — Builder project

**Depends on:** nothing · **Enables:** Phase 02 (the kind finds its builds) and Phase 03 (an instance needs a build)

## Goal

The Builds page can build trellis.cpp. A build has `trellis-server` and `trellis-cli` in `<data>/builds/<build-id>/`. The project shows only while generation is on, like sd.cpp, acestep.cpp and audio.cpp. Nothing uses the build yet, so the phase is safe to ship alone.

## Files touched

- `internal/builder/project.go` — `ProjectTrellis = "trellis.cpp"`, its `Project` entry, `trellisMapFlags`, and a `minVersion` field on `Project`.
- `internal/builder/builder.go` — refuse a version tag older than the project's `minVersion`.
- `internal/builder/project_test.go`, `internal/api/build_project_test.go` — tests.
- `web/templates/builds.html` — the project tooltip names trellis.cpp (3D models, trellis-server).
- `docs/guides/builds.md` — the project list.

## Steps

1. **Project entry**, next to `audiocpp` in `projects()`:
   - `ID: "trellis.cpp"`, `Kind: "trellis"`, `Repo: "https://github.com/pwilkin/trellis.cpp"`, `CloneDir: "trellis.cpp"`, `Submodules: true`, `IDPrefix: "trellis-"`.
   - `Backends: gpuOnly`.
   - `BaseCMakeArgs: -DGGML_HIP_GRAPHS=OFF`. The hand test used it, and the other backends ignore it.
   - `Required`: `trellis-server`; `Optional`: `trellis-cli`. Candidates: the build root first, then `bin/`, as for `ace-server`.
   - `programsOnly: true`. The two names are also the ninja targets.
   - Release notes: `https://github.com/pwilkin/trellis.cpp/releases/tag/{ref}`; latest: `…/releases`.
2. **Flag map** `trellisMapFlags`:
   - Call `cudaArchsMapFlags`. trellis.cpp reads `CMAKE_CUDA_ARCHITECTURES` and otherwise builds only for 86 and 120.
   - Delete `LLAMA_OPENSSL`, which the project does not have.
   - With `GGML_HIP=ON`, delete `GGML_LTO`, as `sdMapFlags` does: ROCm's linker cannot read GCC's LTO objects.
   - Pass every other `GGML_*` flag as it is. trellis.cpp reads `GGML_HIP`, `GGML_CUDA`, `GGML_VULKAN` and `GGML_METAL` itself.
3. **Oldest version.**
   - Add `minVersion string` to `Project`: "the oldest vX.Y.Z tag the project may be built at; empty for any". For trellis.cpp it is `v0.9.1`.
   - Add `versionTagsFrom(min string)`, which returns a `listRefs` function: `listVersionTags`, without the tags for which `versionLess(tag, min)` is true (`rocminstall.go`; strip the `v` first).
   - Add `latestTagFrom(min string)`, which returns a `latestRef` function: the newest tag from `versionTagsFrom`, else `defaultBranchRef`.
   - Use both for trellis.cpp. Today this builds `main`, with a build ID such as `trellis-main-6b9d57f-rocm`. Once v0.9.1 or newer is tagged, "latest" builds the tag.
   - In `buildProject`, refuse a ref that is a version tag (`IsVersionTag`) older than `minVersion`: "trellis.cpp builds need v0.9.1 or newer: older versions ignore the face limit". The form does not offer such a tag, but the API takes any ref. The check runs before a build record is made, next to the unknown profile check, so the request gets HTTP 400 and no failed build appears in the list.
4. **Tests.**
   - `FindProject`, `ProjectForKind("trellis")` and the backend list.
   - The flag map for each backend: LTO dropped on ROCm only, CUDA architectures set.
   - Tags v0.8.0 and v0.8.1 only: no refs are listed and "latest" is the default branch. With v0.9.1 and v0.10.0 added: both are listed, newest first, and "latest" is v0.10.0.
   - A build request for v0.8.1 gets HTTP 400 and leaves no build record; one for v0.9.1 is accepted.
   - The Builds page shows the project only while generation is on.
5. **Docs.** `docs/guides/builds.md` lists the project, says that it follows `main` until upstream tags v0.9.1 or newer, that the build downloads libwebp, and that Metal builds are not tested.

## Build gate

`gofmt -l .` prints nothing; `go vet ./...`; `go test ./internal/builder/ ./internal/api/`; `make docs`.

## Test plan

- The automated tests above.
- By hand, on asmodean and after asking the user: build `latest` with the ROCm profile in the toolchest container. It took about 3 minutes in the hand test. `trellis-server --help` in the build folder lists `--faces`.
- CUDA is tested in Phase 06.

## Commit

`feat(builder): build trellis.cpp for image to 3D`

## Rollback

Revert the commit. Finished trellis builds stay in `<data>/builds/` as folders that nothing reads; the user can delete them. No other project uses `minVersion`, so the revert changes nothing for them.
