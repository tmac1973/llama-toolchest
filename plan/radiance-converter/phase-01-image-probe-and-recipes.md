# Phase 01 — CLI Contract, Image Probe & Recipe Discovery

**Depends on:** nothing · **Enables:** Phases 02, 03, 04, 05, 06, 07, 08, 10

## Goal

Establish the `internal/radconvert` package and lock down the exact `rad-convert` CLI contract, `--kld-out` report schema fixture, runtime image recipe discovery, and dot-folder staging exclusion. This phase captures `rad-convert --help`, sample stock recipes, and a `--kld-out` JSON sample from a live `stilldeadcode/radiance` image (matching `internal/radiance/radiance-help.txt`), adds `InspectImage` to `containerapi` so probes can be cached by image digest, builds the throwaway container prober and recipe parser/mutator, and updates `radiance.ListModelFiles` to ignore dot-prefixed staging directories under `<models>/rad/`.

## Files touched

- `internal/containerapi/images.go` — add `ImageInspect` struct (`ID`, `RepoDigests`) and `InspectImage(ctx, ref) (ImageInspect, error)` calling `GET /images/<ref>/json`.
- `internal/containerapi/client_test.go` — unit tests for `InspectImage` (200 JSON decode, 404 handling).
- `internal/radiance/engine.go` — add `InspectImage(ctx context.Context, ref string) (containerapi.ImageInspect, error)` to the `Engine` interface.
- `internal/radiance/radiancetest/fake.go` — implement `InspectImage` on the test fake.
- `internal/radiance/files.go` — skip dot-prefixed entries (`strings.HasPrefix(e.Name(), ".")`) in `ListModelFiles` so `<models>/rad/.staging/` never appears in the Radiance Models list or instance picker.
- `internal/radiance/files_test.go` — test verifying `.staging/` and hidden `.rad` files are excluded by `ListModelFiles`.
- `internal/radconvert/rad-convert-help.txt` (new) — captured `rad-convert --help` output from a live `stilldeadcode/radiance` image, used as the baseline CLI contract and unit-test fixture.
- `internal/radconvert/testdata/` (new) — captured sample stock `.recipe` files and `kld-out-sample.json` fixture (captured from a live `stilldeadcode/radiance` image in Step 1) for deterministic parser tests.
- `internal/radconvert/probe.go` (new) — `ImageInfo`, `StockRecipe`, and `ProbeImage(ctx, eng, p, cacheDir, imageRef)` running a single throwaway no-GPU, no-network container with `Entrypoint: ["/bin/sh", "-c"]` to read `rad-convert --help`, enumerate and read `/opt/radiance/share/radiance/recipes/*.recipe`, and list architecture plugin files in `/opt/radiance/share/radiance/architectures/`.
- `internal/radconvert/probe_cache.go` (new) — in-memory + on-disk cache (`<data>/radiance/convert/image-cache/<image-id>.json`) keyed by `ImageInspect.ID` (the OCI image config SHA-256, always present for both pulled Docker Hub images and locally built images) so repeated probes do not re-spawn containers.
- `internal/radconvert/recipe.go` (new) — recipe parser & mutator: extracts quant scheme family (`iq2r`, `iq3r`, `iq4r`, `iq6r`, `iq8r`, `mxfp4`, `bf16`, `fp8`, `gptq`), estimates average bits-per-weight (`EstBPW`), detects `calib=` / `$CALIB` references (`NeedsCalib`), strips `calib=...` cleanly for RTN/uncalibrated fallback (`StripCalibration`), and validates recipe syntax (`ValidateRecipe`).
- `internal/radconvert/probe_test.go` (new) — fake `radiance.Engine` tests for probing, digest cache hits/misses, missing recipe dir handling, and error reporting.
- `internal/radconvert/recipe_test.go` (new) — table-driven tests for stock recipe parsing, bpw estimation, `calib=$CALIB` detection, `StripCalibration`, and `ValidateRecipe`.

## Steps

1. Run a one-off probe against a live `stilldeadcode/radiance` image to capture `rad-convert --help` into `internal/radconvert/rad-convert-help.txt`, sample `.recipe` files into `internal/radconvert/testdata/`, and the exact `--kld-out` JSON structure into `internal/radconvert/testdata/kld-out-sample.json`.
2. Add `InspectImage(ctx, ref) (ImageInspect, error)` to `internal/containerapi/images.go`, add it to `radiance.Engine` (`internal/radiance/engine.go`), and implement it on `internal/radiance/radiancetest/fake.go`. Add unit tests in `internal/containerapi/client_test.go`.
3. Update `internal/radiance/files.go` so `walk` skips any entry whose name starts with `.` (both files and directories). Add a regression test in `internal/radiance/files_test.go`.
4. Define `ImageInfo` and `StockRecipe` in `internal/radconvert/probe.go`:
   - `ImageInfo`: `ImageRef`, `Digest`, `ConvertHelp`, `SupportsReuse` (parsed from `--reuse` in help), `SupportsCalib` (parsed from `calib` / recipe refs), `Architectures []string`, `Recipes []StockRecipe`, `ProbedAt`.
   - `StockRecipe`: `Name`, `Path` (inside container), `Content`, `ArchHints []string`, `QuantFamily`, `EstBPW float64`, `NeedsCalib bool`, `Description`.
5. Implement `ProbeImage(ctx, eng, p, cacheDir, imageRef)`:
   - Ensure the image exists via `radiance.EnsureImage`.
   - Call `eng.InspectImage(ctx, imageRef)` and use `ImageInspect.ID` (stripped of `sha256:` prefix) as the canonical cache key (always present for both pulled and locally built images).
   - Implement the memory and disk cache in `internal/radconvert/probe_cache.go` under `<data>/radiance/convert/image-cache/<image-id>.json`, returning immediately on hit.
   - On cache miss, launch a throwaway container (`NetworkMode: "none"`, no GPUs, no model mounts, label `llama-toolchest.radconvert-probe=1`, 60 s timeout, `Entrypoint: ["/bin/sh", "-c"]`) whose script prints delimiter-framed sections for: (a) `rad-convert --help`, (b) filenames in `/opt/radiance/share/radiance/architectures/`, and (c) each file in `/opt/radiance/share/radiance/recipes/*.recipe`. Parse stdout into `ImageInfo`, cache atomically, and remove the container in `defer`.
6. Implement `internal/radconvert/recipe.go`:
   - Parse stock and user-edited `.recipe` text to extract quantization encodings per tensor pattern, compute weighted `EstBPW` (accounting for higher-precision attention/embeddings vs. lower-precision FFN/expert tensors), detect `calib=` / `$CALIB` usage (`NeedsCalib`), and extract architecture filename/header hints.
   - Implement `StripCalibration(recipeText string) string` to remove `calib=$CALIB` / `calib=...` tokens for data-free RTN fallback without corrupting surrounding lines.
   - Implement `ValidateRecipe(recipeText string) error` to catch empty recipes, unmatched quotes/directives, or path-traversal references before container launch.
7. Write full unit tests in `probe_test.go`, `recipe_test.go`, `files_test.go`, and `client_test.go`.

## Build gate

- `go vet ./...`
- `go test -race ./internal/containerapi/... ./internal/radiance/... ./internal/radconvert/...`

## Test plan

- `InspectImage` decodes `ID` and `RepoDigests` from Docker/Podman JSON and propagates 404 via `containerapi.IsNotFound`.
- `ListModelFiles` ignores `.staging/job-123/out.rad` and `.hidden.rad` while continuing to return normal `<Owner>--<repo>/model.rad` and `local--name/model.rad` files.
- `ProbeImage` against a fake container engine parses `rad-convert --help`, architecture plugin list, and multiple stock recipes, caches by image digest, and skips spawning a second container on repeat calls for the same digest.
- `ProbeImage` cleanly removes the throwaway container on timeout or non-zero exit and returns the last 20 lines of container output.
- Recipe parser correctly classifies `iq2r`–`iq8r`, `mxfp4`, `fp8`, `bf16` recipes, detects `NeedsCalib`, and `StripCalibration` leaves valid RTN recipes intact.

## Commit

`feat(radconvert): add image probe, recipe parser, and dot-dir exclusion`

## Rollback

Revert the commit. No persisted user config changes; `internal/radconvert/` is self-contained and the dot-directory skip in `files.go` has no effect on existing downloaded models.
