# Phase 02 — Launch: model folders and work folders

**Depends on:** — · **Enables:** Phase 03

## Goal

An instance of a continuable video set starts in a way its DGL jobs can use:

- `--model-dir` for each folder that holds one of the set's model files. sd-server's DGL route refuses to read a model anywhere else ("file model read denied", seen on asmodean). sd-server's own route does not care, so normal jobs are unchanged.
- The instance's `input/` and `output/` folders exist (`DGLWorkDirs`), as for video upscalers.

Only for sets where `SetCanContinue` is true and the build has DGL (`BuildHasDGL`). Other video and image sets start exactly as before.

## Files

- `internal/generation/launch.go`
  - in the `KindSD, KindVideo` case: when `set.Kind == KindVideo && SetCanContinue(set) && BuildHasDGL(build)`, call `DGLWorkDirs` and set `p.ModelDirs = modelDirs(set, <the set's model slots>)`.
  - in `buildArgs` for `KindSD, KindVideo`: add `--model-dir` for each `p.ModelDirs` entry after the component flags.
- `internal/generation/launch_test.go` — a continuable set gets the dirs (each once, sorted, as `modelDirs` already does); a non-continuable LTX-2.3 set and a Wan set do not; a build without DGL does not.
- `internal/generation/details.go` / flag notes — if the Server page lists fixed flags, `--model-dir` needs a short note ("lets continue jobs load the set's files").

## Risk

`--model-dir` on a generation sd-server: check on asmodean that `/v1/models` and normal jobs behave the same with it (Phase 07 repeats this). The prototype server had it and ran a normal job fine.

## Done when

Unit tests pass, and a hand check of the built command line on asmodean shows the dirs.
