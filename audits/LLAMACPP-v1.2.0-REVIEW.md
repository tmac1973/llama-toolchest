# llama.cpp v1.2.0: what it means for llama-toolchest

Date: 2026-12-16
Release: https://github.com/ggml-org/llama.cpp/releases/tag/v1.2.0 (nightly b13368, ggml v1.3.0)
Compared against: v1.1.0 (b12774), the last review ([LLAMACPP-v1.1.0-REVIEW.md](LLAMACPP-v1.1.0-REVIEW.md)). 594 commits, v1.1.1 (b12977) included.
Code checked: `claude/llama-cpp-1-2-compat-36cf14` at e09c67d

## Summary

**Nothing has to change for toolchest to build and run v1.2.0.** No
command-line option was removed, no CMake option toolchest sets was
removed, every draft method name toolchest writes still exists, and the
log lines it parses are unchanged. This review reads the source. No v1.2.0
build was made or run.

Two things are now wrong:

- The VRAM estimate counts the draft context's compute buffer on top of the
  model's. From b13338 the two contexts share one set of compute buffers.
- The *Agent mode in the built-in chat* switch does nothing. From b13110
  llama-server ignores `--ui-agent`.

Priorities: **P1** worth doing soon, **P2** useful, **P3** small or optional.

| Section | Item | Priority | Issue |
|---|---|---|---|
| 3.1 | VRAM estimate adds the draft compute buffer; v1.2.0 shares it with the model's | P1 | #913 |
| 3.2 | Agent mode switch: `--ui-agent` is ignored from b13110 | P2 | #914 |
| 3.3 | RDNA patch set: move the pin past v1.2.0 | P2 | #753 |
| 3.4 | Reverb-TTS speech card | P3 | #915 |
| 3.5 | Decision models (clef-2, Nemotron 3.5 Decision) show as chat models | P3 | #916 |
| 3.6 | `/models/unload?wait=1` can replace the unload polling | P3 | #917 |
| 3.7 | `PTQ1_0` file names are read as `TQ1_0` | P3 | #918 |
| 3.8 | Vision: images are capped at a smaller default size | P3 | #919 |

---

## 1. Checks: nothing breaks

| Area | Result |
|---|---|
| Flags | `git diff v1.1.0 v1.2.0 -- common/arg.cpp` adds `--service-sock` and `--chat-input-special` / `--no-chat-input-special`, and removes none. `--ui-agent` is still accepted but ignored (3.2). |
| CMake options | Every `GGML_*` / `LLAMA_*` option in `internal/builder/profiles.go` and `project.go` is still defined (`GGML_HIP_ROCWMMA_FATTN` was already gone, as `project.go` notes). New options: `GGML_HRX`, `GGML_VULKAN_SHADERC_SHARED`, `GGML_SYCL_XMX_EMULATION`, `GGML_HEXAGON_STUB`. None matter to toolchest's profiles. |
| Server build | `tools/server/CMakeLists.txt` only adds `server-service.cpp`. `LLAMA_BUILD_UI` is unchanged. |
| Draft methods | The `--spec-type` names in `common/speculative.cpp` are the same as in v1.1.0. |
| Replay architectures | The `rs_replay` list in `src/llama-context.cpp` is unchanged, so `replayArchs` in `internal/models/vram.go` still matches. |
| Log lines we parse | `constructing llama_context`, `reserving ...`, `MoE cache size`, the `… buffer size = … MiB` lines, `spawning server instance`, `cmd_child_to_router:state:` and `model loaded` are all still there. A shared draft compute buffer is now logged at debug level only (3.1). |
| Router API | `/models`, `/models/load` and `/models/unload` keep their routes and bodies. New: `/models/unload?wait=1` (3.6), `/service/*` on the service socket, `/tools/tasks`. |
| GGUF reading | ggml adds type `PTQ1_0` (id 143). `scanTensorBlock` sizes tensors from the gaps between data offsets, so it needs no type table. Tensors still have at most 4 dimensions after #31845. |
| Architecture rename | Kolibri is now Bienenelfe (#34301, b13172). Toolchest has no hard-coded Kolibri name; `ParseArchNames` reads names from source. |
| Removed server event | The legacy `mmproj_model` loading event is gone (#33676). Toolchest does not read it. |
| Rerankers | `/embeddings` and `/v1/embeddings` now refuse rank pooling (#30068). Toolchest serves rerankers with `--reranking` on `/rerank`. |
| Chat input | `--chat-input-special` defaults to on, which is the old behaviour. |

## 2. Fixes in this release that help toolchest directly

- **MoE cache is faster during generation** (#33963, b13146; #33473, b13353). Small micro-batches look up and fill the cache inside the graph, and during decode llama.cpp uses the large prefill scratch as extra cache space. `--moe-cache-mib` still allocates what it asks for, so the estimate does not change. Each case where the scratch is not used is logged (`the MoE cache does not use the compute buffer: …`).
- **A stop request made while a model loads is kept** (#33901, b13091), and the signal handler is now async-signal-safe (#33481). This helps toolchest stop or unload a model that is still loading.
- **A batch larger than `n_batch` or `n_ubatch` returns an error** instead of aborting the child (#30523).
- **Slots aborted by a failed decode have their prompt cleared** (#33777), so the next request does not reuse a broken cache.
- **Router clients get download progress** (#33835, b13084). Toolchest downloads models itself, so this only matters for `-hf` loads typed in Extra Flags.
- **Image decoding moved from stb to Wuffs** (#34268), and short audio or bad preprocessing tiles return an error instead of aborting (#34578).
- **CUDA: wider MoE MMQ tiles on Blackwell** (#34769), contiguous MUL_MAT_ID tiles per expert (#34805) and BF16 fusions. **Vulkan:** native FP8 matmul (#33830).

## 3. New features and what toolchest should do

### 3.1 Draft compute buffers are shared with the model's (P1, #913)

From b13338 (#34202), a draft context (MTP, DFlash, Eagle3 or a draft
model) allocates its graphs in the target context's compute buffers. The
buffers grow to the larger of the two graphs. They are not added. Sharing
applies when both contexts use the same devices and buffer types and
neither uses pipeline parallelism. `LLAMA_SHARE_COMPUTE_BUFFERS=0` turns it
off.

`vramBreakdownOn` in `internal/models/vram.go` adds `specCompute` to
`b.Compute` in every case. On one card and on a tensor split this now
counts the draft scratch twice, so autoconfig plans a shorter context than
fits for every model with MTP or a draft head. A layer split over several
GPUs runs with pipeline parallelism and does not share, so the old sum
still holds there.

The memory report changes too. The draft context's compute line is now
`… compute buffer size is … MiB, shared with the parent or child contexts`
at debug level, so memreport sees only the target's line. Because the
shared buffers grow in place, that line may show a size from before the
draft graph was reserved. The docs also describe the MTP re-reserve at the
first request (`docs/guides/model-config.md`), which this change may alter.

**Do:** add `versionSharedDraftCompute = 13338`. From that build, on one
card or a tensor split, count `max(model compute, draft compute)` instead of
the sum. Then measure on compute2 (CUDA) and asmodean (ROCm, build on
ROCm 10) with an MTP model (for example Qwen3.6-35B-A3B MTP), at load and
after the first request, with `nvidia-smi` / `amd-smi` as well as the log.
Update the model-config docs page with the result.

### 3.2 Agent mode switch does nothing (P2, #914)

Toolchest's Settings switch *Agent mode in the built-in chat* (#756) starts
llama-server with `--ui-agent`. In v1.2.0:

- b13110 (#34107): `--ui-agent` is ignored with a `DEPRECATED` warning.
  Llama Chat offers the browser's tools on any llama-server, and
  `--agent` now means the server's own tools.
- b13135 (#34188): MCP is off by default in Llama Chat.
- b13226 (#34475): the browser's tools appear only when the user turns on
  *Enable MCP* in Llama Chat, or when the server runs `--agent` / `--tools`.

So on v1.2.0 the switch only adds a warning to the log. A user who wants
the browser tools turns on *Enable MCP* in Llama Chat's own settings.
`--agent` is not a replacement: it turns on file and shell tools that run
on the server, which toolchest should not offer as a switch.

**Do:** from b13110, stop passing `--ui-agent` and show a note under the
switch, as the old-build note does today: "llama.cpp b13110 and later
ignore this setting. Turn on Enable MCP in Llama Chat's settings instead."
Update `docs/guides/settings.md`. Decide whether to keep the switch for
older builds or remove it when the active build is new enough.

### 3.3 RDNA patch set: move the pin (P2, #753)

#753 is still waiting for a patch set release on a base at or past v1.1.0.
A base at v1.2.0 would bring GDN replay, the shared draft compute buffers
and the MoE cache work to RDNA users. The same steps apply: move the pin,
build on asmodean with ROCm 10 and repeat the llama-bench comparison from
PR #723.

### 3.4 Reverb-TTS speech card (P3, #915)

New text-to-speech models: Reverb-TTS (#34638, b13289) and Phonon
(#34439, b13241). Reverb-TTS has an official GGUF,
`ggml-org/Reverb-TTS-GGUF`. It has 16 preset voices (`--tts-voice`), seven
languages (`--tts-lang`) and voice cloning with `--tts-speaker-file` and
`--tts-speaker-text`, which toolchest's speech settings already write (#755).
The weights are CC BY-NC 4.0, so the card must say they are for
non-commercial use. Phonon has no ggml-org GGUF yet; it needs a conversion.

**Do:** add a Reverb-TTS card with `MinBuild: 13289` and the license note.
Leave Phonon until a GGUF for llama.cpp is published.

### 3.5 Decision models (P3, #916)

v1.2.0 adds clef-2 (#34533, b13276) and NVIDIA Nemotron 3.5 Decision 8B
(#33620, b13205). Decision models already existed in v1.1.0. They answer
choice, yes/no and ordinal questions on `POST /v1/systemone`, and
`/v1/models` reports them with `output_modalities: ["decisions"]`. A clef
model serves only that endpoint: a chat request gets "This model is a
decision model without text generation, use /v1/systemone".

Toolchest has no idea of decision models. It lists them as chat models,
and Llama Chat or a chat benchmark fails on them. The catch-all proxy
should route `/v1/systemone` by the `model` field, but this was not tested.

**Do:** read `output_modalities` from `/v1/models` after a load, as the
`/props` reads do. Label a decision-only model, keep it out of chat
benchmarks, and say in the Help page that it is served on `/v1/systemone`.
Note that a clef prompt must fit in one micro-batch.

### 3.6 `/models/unload?wait=1` (P3, #917)

From b13188 (#34351), `POST /models/unload?wait=1` answers only after the
child process has exited. Toolchest now asks for an unload and polls the
model state (`unloadLLMEvicting` in `internal/api/gen_evict.go`, and
`unloadAllModels` in `internal/benchmark/runner.go`, which polls for 30 s).

**Do:** optional. From b13188, add `?wait=1` in `routerclient.Unload` and
keep the polling as a fallback for older builds. Keep `waitGPUFreed`: the
driver can still show the memory as used after the process exits.

### 3.7 `PTQ1_0` file names (P3, #918)

ggml v1.3.0 adds the ternary type `PTQ1_0`. `quantRe` in
`internal/models/registry.go` has no anchor before `TQ[1-4]_[01]`, so a
file named `…-PTQ1_0.gguf` is labelled `TQ1_0`.

**Do:** add `PTQ1_0` before `TQ…` in `quantRe`, with a test.

### 3.8 Vision: smaller default image size (P3, #919)

From b13013 (#33377), mtmd reserves its largest graph at warmup and does
not grow it later. To keep that graph small, most vision projectors now cap
an image at a default token count (for example 46×46 patches), below what
the model supports. llama-server logs a warning when the default is below
the model's maximum. Large images are scaled down more than before.
`--image-max-tokens` raises the cap, at the cost of a larger reserve.

Toolchest has no field for it, so users set it in Extra Flags. Because the
projector's buffer is now fixed at load, a load shows its full size.

**Do:** nothing now. If users ask about detail in large images, add an
*Image size limit* field to the vision settings and check that the
projector's compute buffer is in the estimate.

## 4. Not relevant to toolchest

- **Service mode** (#31489, b13177): `llama service` keeps a router running in the background and adds a UNIX socket with `/service/spawn`, `/service/logs` and `/service/stop`. Toolchest starts and watches its own router, so it does not need this.
- **Cohere Transcribe 2.0** (#34034, b13189) and Fish Audio Realtime 1 Mini (#34738): audio in, text out. Toolchest marks them as audio models from `clip.has_audio_encoder`. Not tested; check the label when one is first loaded.
- **DSpark drafts for Spark 2.5** (#34316): DSpark heads are still detected by `markov_w1.weight`, and toolchest writes `draft-dspark` for them.
- `-hf` default quant preference now includes Q4_K (#33686). Toolchest does not load with `-hf`.
- Public API: `llama_model_n_layer_swa()`, `llama_detokenize()` overflow value, `MTMD_GEN_AUDIO_TYPE_REVERB`. Toolchest does not link against llama.cpp.
- Server API details: `/v1/responses` incomplete stops, Anthropic named tools, named `tool_choice`. The proxy passes request bodies through.
- Llama Chat redesign (sidebar, settings, tool permission modes, auto-compaction, Hugging Face sign-in, MCP as an extension).
- ggml v1.3.0 backend work: RPC protocol 12, Metal and Vulkan FP8, on-demand Vulkan shaders, PowerVR, SYCL, OpenCL, Hexagon and OpenVINO.

## 5. Not checked

- No v1.2.0 build was made. The CMake check reads option names from the source only.
- The VRAM numbers in 3.1 are not measured.
- `/v1/systemone` through toolchest's proxy (3.5) is not tested.
