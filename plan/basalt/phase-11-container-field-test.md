# Phase 11 — Field test on baphomet and the curated list

**Depends on:** 02 (image on GHCR), 08 (Server page), 09 (downloads), 10 (update) · **Enables:** Phase 12 (benchmark comparison on the same install), Phase 13

## Goal

Toolchest runs in a container on baphomet and serves Basalt models under real conditions. The curated list gets the packs that pass. Problems found here are fixed in this phase.

## Files touched

- `plan/basalt/field-test.md` (new) — what was run, on which versions, with the results.
- `internal/basalt/curated.go`, `internal/basalt/curated_test.go` — the tested packs.
- `docs/guides/basalt.md` — a table with the measured numbers.
- Any file that a problem found here needs.

## Steps

1. Build this branch's CUDA image and install it on baphomet with `setup.sh`, with the models folder at `/data/models` and container access allowed. The user runs the parts that need sudo.
2. The pack from the first hand test is at `/data/models/basalt/`, so the instance dialog must list it without a new download.
3. Use the hand-run container `basalt` once more as an external endpoint: start it, and reach it from the toolchest container through a network that both join. Its model name must differ from the managed one, because a name can belong to one thing only. Compare its row in toolchest's `/v1/models` with Basalt's own list, and record the result. Stop the container before the first managed start, since both need the only GPU and toolchest does not see what a hand-run container holds. Remove it when the user agrees.
4. Run these success criteria from the overview. The criterion for a model larger than memory is in step 7. The benchmark criterion belongs to Phase 12, and the host install and unchanged-engine criteria to Phase 13:
   - Chat through `/v1/chat/completions` and `/v1/messages`, with timings in Live Performance. One request each on `/v1/completions` and `/v1/responses`.
   - `/v1/models` shows the context size, vision and reasoning levels that Basalt's own list gives, for the managed instance. Step 3 did this for the external endpoint.
   - An instance with two models: requests that alternate between them.
   - A llama.cpp model and a generation backend, refused while the instance runs and allowed after it stops.
   - Idle stop at 1 minute, then a request that wakes it. Record the time to the first token.
   - A restart of the toolchest container while a model is loaded: no leftover container, and auto-start brings the instance back.
   - A wrong key in the JSON box.
   - An update and a roll back between two image versions. If only one version is published by then, the owner publishes the release before it with Phase 02's workflow.
5. **Curated candidates.** Download and test each one:

   | Pack | Repository | Size |
   | --- | --- | ---: |
   | Qwen4-35B-A3B NVFP4 (already on the list) | `jesdga/Qwen4-35B-A3B-Basalt` | 34.4 GB |
   | Qwen4-35B-A3B STQ 3.0 bpw, for 16 GB | `florian862-art/Qwen4-35B-A3B-STQ-Basalt` | 28.5 GB |
   | Inkling 2 Mini NVFP4-MX8 | `jesdga/Inkling-2-Mini-Basalt` | 19.6 GB |
   | Gemma 4 26B A4B NVFP4-F8 | `jesdga/Gemma-4-Basalt` | 18.4 GB |
   | Muse Glimmer 1.5 30B STQ 3.0 bpw | `florian862-art/Muse-Glimmer-1.5-30B-STQ-Basalt` | 14.8 GB |
   | Qwen3.8 Flash-Next NVFP4-DQ8, larger than memory | `jesdga/Qwen3.8-Flash-Next-Basalt` (`Qwen3.8-FN-NVFP4-DQ8.basalt`) | 132.4 GB |

   The five new downloads are about 214 GB. `/data` is on an NVMe disk and has 3.6 TB free.
6. A pack goes on the list when all of these pass: it starts with the values we will store, answers a chat request sensibly, makes a correct tool call, describes a test picture if it takes images, reads a prompt of about 24K tokens, and leaves the GPU empty after a stop. Record its load time, VRAM, RAM and tokens per second.
7. **Larger than memory.** Flash-Next tests the overview's criterion for a model that does not fit in VRAM and RAM together. Upstream ran this pack on the same GPU model with 62 GB of RAM: 13 GiB of experts on the disk, 51 to 52 tok/s in chat and 47 to 49 in prose. Check that the Download Models page shows the size note, that `engine.spill` is set and the row shows it, and that the first request waits for the whole load without an error. Record the load time, the speed, the time to read the 24K prompt, and the amount on the disk. It goes on the curated list under the same rules as the others, and its entry says that it needs more memory than baphomet has.
8. The stored context is the largest of 32K, 64K, 128K and 256K that starts and still passes the long prompt. A pack that fails is left off, and `field-test.md` says why.

## Build gate

- `go build ./... && go vet ./...`
- `go test ./internal/basalt/` and `go test ./internal/api/` in parallel parts
- `make docs`

## Test plan

The steps above are the test. Each criterion in steps 4 and 7 has a pass or a fixed problem in `field-test.md`, with the versions of toolchest, Basalt, the driver and Docker.

## Commit

`feat(basalt): add the tested Basalt models and the field test (#1010)`

## Rollback

Revert the commit. The list goes back to one entry. Instances that came from a removed entry keep their own settings.
