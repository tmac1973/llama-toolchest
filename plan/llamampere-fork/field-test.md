# llamAmpere fork — field test results

Date: 2026-12-04 and 2026-12-05 (UTC). Machine: compute2 (3× RTX A4000, sm_86, 16 GB each; Ryzen 9 3950X; 62 GiB RAM; container install). Host-mode check: the local workstation (RX 9070 XT, no NVIDIA GPU; user host install).

Toolchest builds under test: `2.71.0-llamampere-test` (phases 01–05) and then `2.71.0-llamampere-test4` (with the three fixes below). compute2 stays on `2.71.0-llamampere-test4`; the 2.71.0 release binary is kept as `/usr/bin/llama-toolchest.2.71.0`.

## Fixes the test found

The plan's tests used the fork's release binary; the first build from source failed. Three changes on the branch, each its own commit:

1. **cmake: "CUDA_ARCHITECTURES is empty".** llamAmpere has CUDA tools outside ggml (`tools/aif25v3`, `tools/ai4-v3-encode`, `tools/ai65nl`). ggml sets the architecture list only in its own directory. Fork builds now set `CMAKE_CUDA_ARCHITECTURES` at the top level (`native` with native CPU optimizations, else the same list as acestep.cpp).
2. **ninja: `bench-aif25v3` does not compile** (it compiles a CUDA header with the C++ compiler; a fork bug). Fork builds now run ninja for `llama-server` and `llama-bench` only.
3. **The default branch is older than the releases.** llamAmpere tags its releases on release branches: v0.8.0.5 is 2,539 commits ahead of `main`. A `main` build ran, but its 12ink preset was older (no host page-lock, no GPU expert cache). Decision (user, 2026-12-05): llamAmpere builds its newest `vX.Y.Z` tag as "latest", and the ref picker lists its release tags. A new fork field, `ReleaseTags`, sets this; Avalon keeps its default branch.

## Steps

| # | Step | Result |
|---|---|---|
| 1 | v1 forks.json on 2.71.0 (Avalon instance `avalon-mig`, Avalon download started and cancelled) | Done; kept as `/data/config/forks.json.v1-backup` |
| 2 | Deploy the branch build with `docker cp` | Done |
| 3 | Migration | **Pass.** Avalon's set shows as started (*Resume*); `avalon-mig` shows the set; after one save the file has `schema_version` 2 and `set_id` `iq3ks` on both entries. Instance and set deleted afterwards. |
| 4 | Build llamAmpere (CUDA) and check `--preset` | **Pass after fixes 1–3.** `main` (6ab8ccb) built in 33 min; `--help` lists `--preset 24dense\|16dense\|12dense\|10dense\|8dense\|24ink\|12ink\|10ink\|8ink` and the `-headless` variants. v0.8.0.5 (the "latest" after fix 3) built as `llamampere-v0.8.0.5-cuda`; the ref picker lists v0.8.0.5 down to the oldest release. |
| 5 | Monitor and needs | **Pass.** All three GPUs read `sm_86`; `/api/forks/needs?fork=llamampere&set=qwen27b-ai3&gpu=1` returns no warnings; the preset field suggests `16dense`. |
| 6 | Downloads and *Resume* | **Pass.** All four sets complete. The `qwen27b-ai4` download was deleted and restarted, the container restarted at 2.8 GB; the `.part` file stayed, the row showed *Resume*, and the download went on from 3.0 GB to exactly 14,416,419,520 bytes. |
| 7 | Qwen AI3, GPU 1, `16dense` + no display | **Pass.** Launch: `-m …ATX-AI3.gguf --preset 16dense-headless`. Log: `card preset 16dense: chosen context 262144, ubatch 512; fit margin 500 MiB`. Chat through port 3000 by instance name; decode 59.9 and 57.6 tok/s at a 3,649-token prompt (target ≥ 40). |
| 8 | Inkling 12 GB, GPU 1, `12ink` + no display (`main` build) | **Speed passes:** launch has `--mmproj … --preset 12ink-headless`; decode 53.9 tok/s at a 4,194-token prompt (target ≥ 45). The `main` build's 12ink preset (v2026-11-25.1) has no `[PINHOST]` line and no GPU expert cache, which led to fix 3. |
| 8b | Inkling 12 GB and Qwen AI3 on v0.8.0.5 | **Pass.** 12ink preset v2026-12-01.1; log: `[PINHOST] on: 11.01 GiB of host experts`, `11.01 GiB of host experts page-locked (arena) in 355 ms`, no memlock error inside the container. Decode 56.1 tok/s, prompt 613 tok/s at 4,194 tokens (`main`: 341). An image request (red/blue PNG as an `image_url` part) is described correctly, so the mmproj works. The fork still warns "expert cache has no allocated GPU pool"; that comes from the fork's own preset. Qwen AI3 `16dense-headless` on v0.8.0.5: margin 500 MiB, decode 56.3 tok/s at 3,649 tokens. |
| 9 | Router chat model `Qwen3.8-27B-Uncensored-Q4_K_M` on GPUs 1+2 | **Pass.** Launch: `-m … --mmproj mmproj-…-f16.gguf --fit on -fa on --jinja`, no `--preset` (the form's preset is ignored for a chat model). Both GPUs hold the model (13.5 and 14.0 GiB). Chat answers, decode 45.1 tok/s at 3,649 tokens. This model has no router sampling overrides, so the request reaches the fork unchanged, as with the router (the override case is a unit test). Deleting the model on Models returns 409 "Fork instance amp-any runs this model…"; files untouched. |
| 10 | AI3 on GPUs 1+2 with a preset, then none | **Pass.** With a second GPU the field still suggests `16dense`; the launch has `--preset 16dense-headless`, the model splits (7.1 and 8.4 GiB), decode 59.3 tok/s; the proxied request carries the set's sampling defaults (temperature 1, top_p 0.95, top_k 20, min_p 0). With preset *None*: no `--preset` and no headless flag; starts and answers (79.3 tok/s at 584 tokens). |
| 11 | Host mode (workstation, user install) | **Pass.** v1 forks.json with Avalon's set and one instance, Avalon's 35 files made sparse at their listed sizes: Models shows Avalon's set complete and llamAmpere's four sets; the instance has `set_id` `iq3ks`; the file stays v1 until a change. The AI3 set downloaded into `<data>/models/fork-models/jakeatx--qwen3.8-27b-Swift1.5-Uncensored-ATX-AI3/`, owned by the user. The user unit has no `ProtectHome` (that is the root system unit); a root system install was not tested. Set deleted, forks.json removed, the old binary and config restored. |
| 12 | Wrap-up | Done. Instances stopped; `amp-qwen` (AI3, 16dense, no display) and `amp-ink` (Inkling 12ink, no display) kept on GPU 1 with the v0.8.0.5 build; the router-model test instance deleted; the two 24 GB sets deleted; the first failed build deleted. compute2 stays on `2.71.0-llamampere-test4`. |

The 24 GB sets (`qwen27b-ai4`, `inkling-24gb`) were only downloaded: there is no 24 GB Ampere card to run them.
