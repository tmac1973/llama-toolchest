# llamAmpere Fork and Model Choice for Forks — Project Overview

## Problem

llamAmpere (github.com/JakeATX/llamAmpere, MIT) is a llama.cpp fork tuned for NVIDIA RTX 30-series "Ampere" cards (sm_86). It ships its own quantized files ("ATX") for two model families, Inkling 2 Mini and Qwen3.8 27B, and one `--preset` per card size that sets context, KV cache, drafter and memory use. On compute2 (RTX A4000, 16 GB) on 2026-12-04, llamAmpere v0.8.0.4 on one card decoded 3–6× faster than stock llama.cpp b12974 on two cards: Qwen3.8 27B 46 vs 13.6 tok/s and Inkling 2 Mini 49 vs 8.3 tok/s at a 100K-token prompt. Qwen quality matched stock Swift Q6_K on a needle test at 100K and on GSM8K. Many users of the toolchest have Ampere cards (A4000, 3090), so the fork is useful to them.

The curated-fork feature cannot carry it as it is. A curated fork (`internal/forks`) has exactly one model set and one fixed recipe, and its model set is stored by fork ID. llamAmpere has several model sets, each with its own presets per card size, and it also runs ordinary GGUF files. Users should decide what they run: which set, which preset, or any chat model they already have.

## Goals

- Make model choice a general fork feature: a curated fork lists one or more model sets, and a flag says whether it also runs any downloaded chat GGUF.
- Add llamAmpere as a curated fork (CUDA only), with four curated sets: Qwen3.8 27B ATX-AI3 (presets 16dense, 12dense), Qwen3.8 27B ATX-AI4 (24dense), Inkling 2 Mini ATX 12 GB (12ink) and Inkling 2 Mini ATX 24 GB 5.4 bpw with its drafter (24ink).
- Each curated set lists the presets it supports. The instance dialog suggests the preset that fits the chosen GPU's VRAM and offers a "no display on this GPU" (headless) checkbox; the user can choose another preset or none.
- A fork instance can run any chat model already downloaded for the router (read-only, with its vision projector as the router has it set), launched with the fork's base flags for any GGUF plus the user's extra arguments.
- A llamAmpere instance can use up to two GPUs.
- Add a CUDA-architecture need to forks: a GPU outside the fork's architectures gets a warning in the dialog, and the start is still allowed.
- Avalon keeps working exactly as today, with its one set; existing forks.json files load without user action.
- Docs (`docs/guides/forks.md`) and the Help page describe model choice and llamAmpere.

## Non-goals

- The 8 and 10 GB sets, the looped Qwen 27B files, Inkling 4.4 bpw and Flash-Next sets. They can be added later as catalog entries.
- Any model file path typed by the user, or GGUFs outside the router's chat model list.
- Autotune, Autoconfigure, benchmarks, VRAM estimates or engine notes for fork instances (unchanged from the first fork work).
- Several users at once on a fork instance beyond what the user passes in extra arguments (the 16/12 GB presets serve one request at a time).
- More than two GPUs per instance.
- Running llamAmpere's prebuilt release binaries. The toolchest builds the fork from source, as it does Avalon.
- Windows and macOS.
- Further quality testing. Users decide what to run.

## Users & primary flow

The user runs the toolchest on a Linux host with one or more Ampere NVIDIA cards and serves models to their own clients.

1. Forks are on in Settings ("llama.cpp forks (experimental)").
2. On Builds, the user builds the project "llamAmpere" with the CUDA profile. It builds the fork's newest release tag.
3. On Models, under *Fork model sets*, llamAmpere shows four sets. The user downloads one or more, for example "Qwen3.8 27B ATX-AI3 (12/16 GB cards)".
4. On Server, under *llama.cpp forks*, the user adds an instance: fork llamAmpere, then a model (one of the downloaded curated sets, or "Any chat model" and a model from the router's list), the GPU, an optional second GPU, the port and extra arguments and environment lines.
5. For a curated set, the dialog suggests a preset from the GPU's VRAM (16dense on an A4000), with the headless checkbox. The user keeps it, picks another of the set's presets, or picks none. For any chat model there is no preset; the fork's base flags apply.
6. On a non-Ampere card the dialog warns that llamAmpere is tuned for sm_86. The user can still save and start.
7. The user starts the instance. It holds its GPUs whole, as fork instances do today, and serves `/v1/chat/completions` under the instance name through the toolchest port.

## Constraints

- Go backend in `internal/`, HTML templates with inline scripts in `web/templates/`, htmx; follow the existing fork code (`internal/forks`, `internal/api/fork_*.go`, `internal/builder/project.go`).
- `forks.json` has `schema_version` 1 with model sets keyed by fork ID. Old files must load, and Avalon's existing download must stay complete without a new download.
- Curated set files are pinned to a Hugging Face revision with their sizes, as Avalon's are; a later upload cannot change a set.
- llamAmpere builds its newest release tag (the fork moves fast: five releases on 2026-12-03/04, made on release branches that its default branch lacks; changed from "default branch" during the field test). The ATX 12 GB Inkling file needs v0.8 or newer.
- llamAmpere's presets size context and memory from the GPU's free memory at start; a desktop on the card lowers what fits. The headless variants leave a 500 MiB margin instead of 1,024 MiB.
- The small-card Inkling presets page-lock the experts in system RAM (11 GiB for the 12 GB file); this worked on compute2 with an 8 MB memlock limit.
- Container and host installs both work; host mode needs a test before release (phase 06 tests host mode without an NVIDIA GPU: migration, the Models page and one download).
- All UI text, tooltips and Help follow the project's writing rules (short, ASD-STE100 style, no slang).

## Success criteria

- An existing forks.json with Avalon's set loads; Avalon's set keeps its state, its instance shows the set, and Avalon's launch arguments are the same as before the change.
- llamAmpere builds on compute2 with the CUDA profile.
- Each of the four llamAmpere sets downloads and shows complete only when every file is present at its listed size; a set download resumes after an interruption.
- On compute2 (A4000), an instance with the AI3 set and the suggested 16dense preset (headless) starts, and the log shows `card preset 16dense`; an instance with the Inkling 12 GB set and 12ink starts. Both serve chat through the toolchest port.
- An instance with "Any chat model" runs a router chat model (for example Qwen3.8-27B-Uncensored Q4_K_M on two A4000s) and serves chat.
- The dialog suggests 16dense for a 16 GB GPU and 24dense for a 24 GB GPU, adds the headless variant when the box is ticked, and passes no preset when the user picks none.
- A non-sm_86 NVIDIA GPU gets the architecture warning; the start still works.
- `go build`, `go vet`, `go test ./...` and the JS tests pass in CI.
- `docs/guides/forks.md` and the Help page describe model choice and llamAmpere.

## Decisions

- **Model source for llamAmpere** → both: a curated list of ATX sets with presets, and any GGUF with plain flags. (llamAmpere runs ordinary GGUFs; presets and the large gains apply only to its tuned files.)
- **Scope of the model-choice change** → a general fork feature, not llamAmpere-only; Avalon keeps its one set.
- **First curated sets** → the 16 and 24 GB sets: Qwen 27B AI3 and AI4, Inkling 12 GB and Inkling 24 GB 5.4 bpw with drafter.
- **Preset choice** → each set lists its presets; the dialog suggests one from GPU VRAM with a headless checkbox; the user can change it or pick none.
- **Any-GGUF files and flags** → the router's downloaded chat models (read-only), with the fork's base flags for any GGUF plus extra arguments.
- **GPUs per instance** → up to two.
- **Non-Ampere NVIDIA GPUs** → a new CUDA-architecture need; warn and allow start.
- **Quality testing** → none beyond the 2026-12-04 compute2 test; users decide what to run.
- **Storing sets and the instance's model (plan)** → forks.json schema v2 with an in-memory upgrade of v1 files; sets keyed by fork and set ID; an instance names a set or a router model, plus a preset.
- **What a router-model instance takes from the router's settings (plan)** → only the files (model and vision projector); context, KV cache, draft and sampling flags come from the fork's base flags and the extra arguments.
- **Sampling defaults for fork instances (plan)** → per curated set; a router-model instance uses that model's router sampling defaults.
- **What llamAmpere builds (field test, 2026-12-05)** → its newest `vX.Y.Z` release tag, with older releases in the ref picker; its default branch was 2,539 commits behind v0.8.0.5. Avalon keeps its default branch.
