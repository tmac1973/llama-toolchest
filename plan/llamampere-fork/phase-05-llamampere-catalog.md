# Phase 05 — llamAmpere as a curated fork

**Depends on:** 01 (sets), 02 (CUDA architecture need), 03 (presets), 04 (any chat model) · **Enables:** 06 (field test)

## Goal

Add llamAmpere to the curated forks: built from its default branch for CUDA, up to two GPUs per instance, tuned for sm_86, four curated sets pinned to a Hugging Face revision with their presets, and the option to run any downloaded chat model with base flags. Users see a new project on Builds, four sets on Models and the fork in the instance dialog. Docs and Help describe it.

## Files touched

- `internal/forks/curated.go` — `llamampere()` and its place in `Curated()` (after Avalon).
- `internal/forks/forks_test.go` — catalog tests.
- `internal/builder/fork_project_test.go` — the new project. (No builder source change: `forkProject` already builds every curated fork from its default branch.)
- `docs/guides/forks.md` — section `## llamAmpere { #llamampere }`.
- `web/templates/help.html` — forks section: name both forks, keep the `#forks` anchor.
- `README.md` — the feature line (line 32) and the *llama.cpp forks (experimental)* section: two forks, llamAmpere's paragraph, step 3 "download a model set", step 4 the model and preset choice.

## Steps

1. Fork entry:
   - `ID "llamampere"`, `Name "llamAmpere"`, `Repo "https://github.com/JakeATX/llamAmpere"`, `Backends []string{"cuda"}`, `MaxGPUs 2`.
   - `Needs{AVX2: true, CUDA: true, CUDAArchs: []string{"sm_86"}}`.
   - `AnyModel true`, `AnyModelArgs []string{"--fit", "on", "-fa", "on", "--jinja"}`.
   - `License "MIT (llamAmpere); Apache 2.0 (Qwen3.8 27B Swift 1.5 and Inkling 2 Mini files)"`.
   - `Notes` (the fork's existing field): "Tuned for RTX 30-series (Ampere) cards. Runs its own Qwen3.8 27B and Inkling 2 Mini files with card presets, or a downloaded chat model."
2. Sets (revisions and sizes from the Hugging Face API on 2026-12-04; a test in step 4 checks them):

   | Set ID | Name | Repo @ revision | Files (bytes) | Model / draft / mmproj | Presets (MinVRAMMiB, headless) | MinRAMGiB | MinDiskGiB |
   |---|---|---|---|---|---|---:|---:|
   | `qwen27b-ai3` | Qwen3.8 27B Swift 1.5 ATX-AI3 (12 and 16 GB cards) | `jakeatx/qwen3.8-27b-Swift1.5-Uncensored-ATX-AI3` @ `000dd3cab1af67feb4a39d3f2e1d88f974fb2370` | `qwen3.8-27b-Swift1.5-Uncensored-ATX-AI3.gguf` (11242149920), `lsa-qwen38-27b-d2048.gguf` (8390624) | model only | `16dense` (15000, yes), `12dense` (11000, yes) | 16 | 12 |
   | `qwen27b-ai4` | Qwen3.8 27B Swift 1.5 ATX-AI4 (24 GB cards) | `jakeatx/qwen3.8-27b-Swift1.5-Uncensored-ATX-AI4` @ `30cc4e6a3785e81f9f53861a7b69de2300cdf54b` | `qwen3.8-27b-Swift1.5-Uncensored-ATX-AI4.gguf` (14416419520) | model only | `24dense` (23000, yes) | 16 | 15 |
   | `inkling-12gb` | Inkling 2 Mini ATX 4.1 bpw (12 and 16 GB cards) | `jakeatx/Inkling-2-Mini-ATX-12GB-4.1bpw-GGUF` @ `d367be9f02c62f758421aa1db50fa076550ca8dd` | `Inkling-2-Mini-ATX-12GB-4.1bpw.gguf` (13467311072), `mmproj-Inkling-2-Mini-F16.gguf` (639348192) | model, mmproj | `12ink` (11000, yes) | 32 | 15 |
   | `inkling-24gb` | Inkling 2 Mini ATX 5.4 bpw + drafter (24 GB cards) | `jakeatx/Inkling-2-Mini-ATX-GGUF` @ `de1fb7d0f1365660dfc4b2e90846be8c91893b98` | `Inkling-2-Mini-ATX-NVFP4Q8-5.4bpw.gguf` (17557184320), `Inkling-2-Mini-ATX-Drafter-Q8_0.gguf` (453522464), `mmproj-Inkling-2-Mini-F16.gguf` (639348192) | model, draft, mmproj | `24ink` (23000, yes) | 32 | 20 |

   The LSA map has no launch flag: llamAmpere reads it from the model's folder (seen in the compute2 log: `LLAMA_LSA_MAP=<folder>/lsa-qwen38-27b-d2048.gguf`). `Args` of every set is empty: the preset sets context, KV cache, drafter and sampling. The 12ink set needs RAM for the 11 GiB of page-locked experts plus headroom (compute2 log: "need 17.3 GiB"), so MinRAMGiB 32. Preset labels: "24 GB card", "16 GB card", "12 GB card".
3. Sampling defaults per set: Qwen sets `{"temperature": 1.0, "top_p": 0.95, "top_k": 20, "min_p": 0.0}` (the Qwen3.8 thinking-mode values, as Avalon's); Inkling sets `{"temperature": 1.0}` (`generation_config.json` of thinkingmachines/Inkling-2-Mini).
4. Tests: a table test holds, per set, the revision and every file path and size of step 2 and compares them with the catalog (a later update must change both on purpose); every revision is 40 hex digits; the fork is listed after Avalon; every set's `ModelFileArg`, `DraftFileArg` and `MmprojFileArg` is one of its files; no two sets share a repo (the test from phase 01); every preset name is unique per set; the builder project list has a `llamampere` fork project with backend `cuda` only.
5. Docs `forks.md`, `## llamAmpere { #llamampere }`: what it is for (Ampere cards), the four sets and their presets, the "no display" checkbox, running a downloaded chat model with base flags, two GPUs, the measured compute2 speeds (Qwen3.8 27B 46 vs 13.6 tok/s, Inkling 2 Mini 49 vs 8.3 tok/s at a 100K prompt, one A4000 vs stock on two), and what changes in answers: LSA attention and a 4-bit KV cache are approximations, and the presets close a thinking block 512 tokens before `max_tokens`. Help: the forks paragraph says "each for the models it is tuned for" and names Avalon and llamAmpere.

## Build gate

- `go build ./...`
- `go vet ./...`
- `go test ./...`
- `make js-test`
- `make docs`

## Test plan

- Unit tests of step 4.
- Local: with forks on and a fake NVIDIA monitor reading (the existing test helpers), the dialog lists the four sets plus downloaded chat models, suggests `16dense` for 15,352 MiB, and shows no architecture warning for `sm_86`.
- Real build, downloads and starts are phase 06.

## Commit

`feat(forks): add llamAmpere, with Qwen3.8 27B and Inkling 2 Mini sets`

## Rollback

Revert the commit. Saved llamAmpere instances and sets in forks.json then name an unknown fork: the store keeps them, and instances refuse to start ("uses fork llamampere, which this toolchest does not know"). Downloaded files stay under `fork-models/` until deleted by hand.
