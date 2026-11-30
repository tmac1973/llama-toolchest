# llama.cpp v1.1.0: what it means for llama-toolchest

Date: 2026-11-29
Release: https://github.com/ggml-org/llama.cpp/releases/tag/v1.1.0 (nightly b12774, ggml v1.1.1)
Compared against: v1.0.0 (b12359), the last review ([LLAMACPP-v1.0.0-REVIEW.md](LLAMACPP-v1.0.0-REVIEW.md)). 415 commits.
Code checked: `claude/llama-cpp-v1-1-0-b7f4ee` at 7423612 (v2.69.0)

## Summary

**Nothing has to change for toolchest to build and run v1.1.0.** No
command-line option was removed, every draft method name toolchest writes
still exists, and the log lines it parses are unchanged.

A good part of the release is already field-tested: the RDNA patch set's
r360 base (b12597) contains the web UI move, the DFlash split and the
slot-scheduling refactor, and that build ran and was benchmarked on
asmodean (PR #723).

One estimate is now too high: GDN replay (b12676) removed the per-draft-token
copies of the recurrent state, and the VRAM planner still counts them.

Priorities: **P1** worth doing soon, **P2** useful, **P3** small or optional.

| Section | Item | Priority | Issue |
|---|---|---|---|
| 3.1 | VRAM estimate counts a recurrent state per draft token; GDN replay keeps one | P1 | #752 |
| 3.2 | RDNA patch set: move the pin past v1.1.0 (Inkling 2 Mini, replay) | P2 | #753 |
| 3.3 | DFlash2 heads are labelled "DFlash" | P3 | #754 |
| 3.4 | Default voice settings for speech models | P3 | #755 |
| 3.5 | Built-in Llama Chat is a plain chat unless agent mode is on | P3 | #756 |
| 3.6 | `reasoning_effort` levels the model rejects now return 400 | P3 | none |

---

## 1. Checks: nothing breaks

| Area | Result |
|---|---|
| Flags | `git diff v1.0.0 v1.1.0 -- common/arg.cpp` adds three options (`--ui-agent`, `--ui-mcp-proxy-allow-private-urls`, `--tts-speaker-text`) and removes none. `--tts-lang` and `--tts-voice` were already in v1.0.0. |
| Draft methods (#32016) | The `--spec-type` table now has `draft-simple`, `draft-eagle3`, `draft-mtp`, `draft-dflash`, `draft-dspark`, `draft-dflash2`, `draft-lilicorr`. All names toolchest writes are still there (`draft` → `draft-simple` in `internal/models/specflags.go`). `draft-dflash` runs every head of the DFlash family; the three new names must match the head or the load fails (`common/speculative.cpp:3378`). Toolchest writes `draft-dflash` for DFlash and LiliCorr heads and `draft-dspark` for DSpark heads, which matches. |
| Head detection | All four heads still have architecture `dflash`. llama.cpp picks the variant from `markov_w1.weight` (DSpark), `selector_hidden.weight` (DFlash2) and `lilicorr.hidden_size` (LiliCorr). `DraftHeadKind` uses the same tests except DFlash2 (3.3). |
| Log lines we parse | `spawning server instance`, `cmd_child_to_router:state:`, `model loaded`, `MoE cache size` and the `… buffer size = … MiB` lines are unchanged. No new buffer names. The recurrent `size =` line now ends in ` replay` when replay is on; memreport reads the `RS buffer size` line instead, which did not change. |
| Build | `LLAMA_BUILD_UI` is still OFF by default (renamed in its help text only), and `tools/server/CMakeLists.txt` still links `llama-ui` and depends on `llama-ui-assets`. The UI move to `ui/apps/chat` (#32032) is in b12597, which builds on asmodean. |
| Slot scheduling (#32154) | Refactored into `server_slot_sched`. In b12597, so already run with toolchest's router setup. |
| `--tensor-split` / `--fit-target` (#31435) | Now accept up to `llama_max_devices()` entries. Toolchest writes at most one per GPU, so the old limit never applied. |

## 2. Fixes in this release that help toolchest directly

- **GDN replay** (#31669, b12676): besides the memory saving (3.1), batched verify steps are up to 35 % faster with many sequences (upstream numbers). This helps router children with several slots and MTP.
- **Cached prompt restore is retried** after idle slots are cleared, and the entries are kept until a restore succeeds (#30997, #32828, #28992).
- **Per-sequence state restore with ON_DEVICE KV caches** is fixed (#30318).
- **HTTP connections are reused after streamed responses** (#30492). Not checked whether toolchest's proxy gains from it.
- **Empty stop strings are ignored** (#32093) instead of stopping at once.
- **CUDA: int overflow in the MMF matrix offsets** fixed (#33044); FlashAttention data loading refactored (#32901).
- **Buffered I/O fallback on EIO** (#32545) when a model loads from a flaky disk.

## 3. New features and what toolchest should do

### 3.1 VRAM estimate: one recurrent state, not one per draft token (P1, #752)

Before b12676, hybrid models kept one recurrent state snapshot per drafted
token so a rejected draft could be rolled back. Now they keep one state plus
the inputs of the last micro-batch and replay the accepted tokens. Upstream
measured, for Qwen3.8-27B Q8_0:

| `n_rs_seq` | Snapshots | Replay |
|---|---|---|
| 3 | 598.5 MiB | 163.2 MiB |
| 7 | 1197.0 MiB | 176.8 MiB |
| 15 | 2394.0 MiB | 203.9 MiB |

Replay is on when `n_rs_seq > 0` and the architecture is `qwen35`,
`qwen35moe`, `qwen4exp`, `clover_moe`, `kimi_k3`, `kimi_k31`, `glm5_next`,
`bailingmoe3` or `raon1` (`src/llama-context.cpp:194`).

`recurrentPerDraftToken` in `internal/models/vram.go:737` still multiplies
the state by (draft tokens + 1). On v1.1.0 builds this overestimates, so
autoconfig plans a smaller context than fits for Qwen3.5/3.6 with MTP.

**Do:** gate the multiplier at b12676 for those architectures. The estimator
does not take a `Target` today, so the build has to be passed in. Confirm the
size from a real `RS buffer size` line on compute2 or asmodean.

### 3.2 RDNA patch set: move the pin past v1.1.0 (P2, #753)

r360's base (b12597) is 177 commits behind v1.1.0. It is three commits
before Inkling 2 Mini (#32694) and does not have GDN replay. The patch set's
maintainer rebases about weekly.

**Do:** when a release based on v1.1.0 or later appears, move the pin,
build on asmodean (ROCm 10) and repeat the llama-bench comparison from PR #723.

### 3.3 DFlash2 heads (P3, #754)

`DraftHeadKind` (`internal/models/registry.go`) returns `"dflash"` for a
DFlash2 head (one with `selector_hidden.weight`, such as Ripple-65B). It
loads and runs, because `draft-dflash` accepts it. Only the label in the
draft picker and in Autotune's text is wrong.

**Do:** detect the selector tensor, label the head "DFlash2", and keep
writing `draft-dflash` so older builds still load it.

### 3.4 Default voice for speech models (P3, #755)

`--tts-voice`, `--tts-lang` and the new `--tts-speaker-text` (#32586, with
`--tts-speaker-file`) set a model's default voice, language and cloning
reference. Toolchest's speech cards (Kokoro, Chatterbox, ZONOS3, VoxCPM2,
S2 Pro) can set them only through Extra Flags.

**Do:** add the fields to a speech model's settings and gate
`tts-speaker-text` on its build.

### 3.5 Llama Chat agent mode (P3, #756)

The built-in UI is now Llama Chat (#32032). It is a plain chat unless the
server offers agent features (#32949). `--ui-agent` (#33004) turns on agent
mode with the loop in the browser, without server tools or the MCP proxy.
Toolchest turns on none of these, so users who open the UI from toolchest
see a plain chat.

**Do:** decide whether toolchest should offer a router switch for it.

### 3.6 Rejected `reasoning_effort` returns 400 (P3)

The server now returns 400 when a request asks for a `reasoning_effort`
level the model does not accept (#32332), and passes `reasoning_effort=none`
to templates that support it (#32763). Toolchest reads the levels from
`/props` (#431), so its defaults are valid. A saved default could go stale
only if a model's template changes after it was read.

**Do:** nothing now. If such a 400 shows up, re-read `/props` after a
template change.

## 4. Not relevant to toolchest

- Public API: `llama_batch` deprecated for `llama_batch_ext` / `llama_process`, new DFlash variant and GGUF array functions, quantize parameters. Toolchest does not link against llama.cpp.
- `--target-bpw` / `--target-size` quantization (#15550). Toolchest does not quantize.
- Named OpenAI `tool_choice` (#31564): the proxy passes request bodies through.
- `GET /models/sse` (#32398): single-model mode only; toolchest runs the router.
- New architectures (Hy4 flash, Zaya1, RAON-1-mini, Domyn Edge, Moshi, Zonos3, Kokoro, tiny-voca, Inkling 2): `ParseArchNames` reads them from source. Hy4 flash uses the sparse-attention (DSA) iSWA cache; check its VRAM estimate when one is first loaded.
- Web UI work (SvelteKit 3, voice messages, Agent Trace, standalone `npx @ggml-org/llama-chat`).
- SYCL, Hexagon 2.0, OpenCL, OpenVINO and WebGPU work.

## 5. Upstream to watch

From the v1.0.0 review: #27210 (draft-mtp-adaptive), #26283 (suffix
decoding), #28391 (ngram-mod on by default). Not checked again in this review.
