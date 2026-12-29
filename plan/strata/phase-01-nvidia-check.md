# Phase 01 — Check Strata on NVIDIA, with a rented RTX 4090

**Depends on:** nothing · **Enables:** the decision to build the rest, Phase 12 (the same script runs again)

## Goal

A script tests Strata's image without toolchest. It runs on compute2 (RTX A4000), baphomet (RTX 5080) and a rented RTX 4090. The result decides if the other phases are built. No NVIDIA card has run the image until now.

## Files touched

- `plan/strata/check/inside.py` (new) — runs in the Strata container: scan, prepare, serve, checks and speed. Python standard library only.
- `plan/strata/check/run.sh` (new) — starts the containers, for a machine that has Docker or Podman.
- `plan/strata/check/README.md` (new) — how to rent the card and run the script.
- `plan/strata/field-test.md` (new) — the results.

## Steps

1. **Models.** The script downloads each file from Hugging Face with a fixed revision, and compares its size and SHA-256.

   | Card | Comparison with llama.cpp (the same file) | Strata's own build |
   | --- | --- | --- |
   | RTX 4090, 24 GB | `unsloth/Qwen4-35B-A3B-GGUF` UD-IQ4_XS | `strata-engine/Qwen4-35B-A3B-Strata` Balanced |
   | RTX A4000 and RTX 5080, 16 GB | UD-IQ3_XXS of the same repo | Compact |

   `--build` also knows Compact, Balanced and Ultra on every card, UD-Q4_K_XL, and Muse Glimmer GSQ-RCO-IQ3_S from `ISTA-DASLab/Muse-Glimmer-1.5-30B-GSQ-RCO-GGUF` with its draft model and image file. Phase 12 needs them.
   Strata's own builds also need `Qwen4-35B-A3B-PLE-Q4.gguf` (11.5 GB), and use `Qwen4-35B-A3B-MTP.strata` and `Qwen4-35B-A3B-Vision.strata`.
2. **`inside.py`** uses the commands of `hand-test.md`. It prints one line for each check, with `PASS` or `FAIL`, and writes all results to `result.json`. It has no key or host name in its output.
   The context is that of `--context` and not the 65536 of `hand-test.md`. The checks are these:
   - Scan recognises the files, and nothing required is missing.
   - Prepare ends with status 0, and the draft model is on, with the options of Phase 05, step 3. This includes Strata's own build. Record its run config.
   - Prepare gives the same run config while another program uses the card's memory. An update prepares while the old server still runs.
   - What prepare does without a GPU in the container. Record the output.
   - Serve answers `/health`. Record the load time and the VRAM.
   - A wrong key gives 401.
   - A chat answer, thinking on and off, a tool call, an image, `/v1/messages`, and two requests at the same time.
   - A long prompt with a fact in the middle, which the answer must contain. It has 100K tokens, or 75% of `--context` when that is less, or the value of `--long-prompt`.
   - A stop during an answer ends with status 0, and the VRAM is free again.
   - The engine files have the same checksums before and after.
   - The process maps name the `libcuda` that is in use. It must be the host's.
3. **Speed.** Prose, code, and prompts of 9K, 38K and 120K, each three times after one warm-up. The result is the median. A prompt that does not fit in the context is left out, and the output says so without a `FAIL`. Strata and llama.cpp run one after the other, never together. llama.cpp runs from `ghcr.io/ggml-org/llama.cpp:server-cuda13`, with the same file, context and prompts, its draft model on, and flash attention on. The script tries the KV cache types `q8_0` and `f16`, and reports the faster one that fits. It starts llama.cpp with `--fit off -ngl all` first, because its default keeps 1 GiB of the card free and moves a part of the model to the CPU for it. When the model does not fit, it starts again with the default, and the result has `-fit` in its name.
4. **`run.sh`** starts `inside.py` in the image. Its options are `--image` (default `0.2.44-cuda13`), `--engine docker|podman`, `--gpu <n>`, `--build <name>`, `--context <tokens>` (default 131072, for both engines) and `--long-prompt <tokens>`. With a `rocm` image it passes the Radeon devices as `hand-test.md` does. Phase 12 uses all of these options, so this phase tests them: one run on asmodean with Podman and the image `0.2.44-rocm-gfx120x`. The server is on an internal network, with the limits of `hand-test.md`. It gives the container one GPU, and it removes only the containers and the network that it made. It checks that the server cannot open a connection to `1.1.1.1` and cannot look up `huggingface.co`.
5. **compute2 and baphomet.** Ask the user before each run. On compute2, use a card that no job uses. Do not stop a job or an instance that somebody else started. On baphomet, a running instance on the only card must be stopped, so ask for that too.
6. **RTX 4090.** The user rents and pays. `README.md` says what to choose: one RTX 4090 with 24 GB, at least 64 GB of RAM, 150 GB of disk, driver 580 or newer. A virtual machine with Docker is best, because `run.sh` works there. Where only containers are for rent, the user starts one from the Strata image itself and runs `inside.py` in it. The internet check and the llama.cpp comparison need a second container then, and the README has both commands. No API key, token or private file goes to the rented machine. At the end, copy `result.json` and delete the machine.
7. **Decision.** Write the numbers to `field-test.md` and show them to the user. Three numbers count: prose, code, and reading the 38K prompt, all with the same GGUF in both engines on the RTX 4090. Continue with Phase 02 when all checks of step 2 pass there, Strata is at least 1.2 times as fast in one of the three, and it is not slower in any of them. In every other case, stop and ask the user.

   **Result, 2026-12-29:** the speed is good enough, with 1.48, 1.48 and 1.18 times llama.cpp. One check failed: prepare gave another run config while the card was in use. The user decided to continue, with the correction in Phase 05, step 3.

## Build gate

- `python3 -m py_compile plan/strata/check/inside.py`
- `shellcheck plan/strata/check/run.sh`

## Test plan

- Run the script on compute2 first, then on baphomet, then on the RTX 4090. Fix the script before money is spent.
- A second run on the same machine downloads nothing.
- Stop the script in the middle: no container and no network of the script is left after the next run.

## Commit

`test(strata): check the Strata image on NVIDIA cards (#1046)`

## Rollback

Revert the commit. No code of toolchest changes.
