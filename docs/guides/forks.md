# llama.cpp forks (experimental)

Some forks of llama.cpp are much faster for one model. llama-toolchest can build a short list of curated forks. Each fork comes with one or more *model sets*: the model files it is made for, pinned to one version. Each one runs as a *fork instance*: its own llama-server, for one of those model sets, on one whole GPU (or two, when the fork can use two). It runs next to the router and the generation backends. Now the list has two forks:

- **Avalon** runs Qwen3.8-Flash-Next or Qwen4-35B-A3B on RDNA3. Qwen3.8-Flash-Next keeps most experts in system RAM on one GPU, or runs on two GPUs (see [Avalon](#avalon)).
- **llamAmpere** runs Qwen3.8 27B, Inkling 2 Mini and Qwen4-35B-A3B on RTX 30-series (Ampere) GPUs, with card presets. It can also run a chat model you downloaded for the router (see [llamAmpere](#llamampere)).

Forks need ROCm or CUDA, so they are not offered on a Mac.

1. **Turn on** *llama.cpp forks (experimental)* in Settings (`/settings`). With eviction set to llama.cpp, toolchest then decides what to unload (see [Eviction](../gpu/eviction.md#modes)). Under that switch, each fork has a switch of its own. Turn off the forks your GPUs can't use, and they disappear from the Server, Models and Builds pages. Turning a fork off stops its running instances but keeps them, and its downloaded model sets, for when you turn it back on.
2. **Build** the fork on Builds (`/builds`). It builds the newest code of the fork: Avalon's newest commit, and llamAmpere's newest release. llamAmpere makes its releases on separate branches, so its main branch is older than its releases. You can also pick an older llamAmpere release. Some llamAmpere model sets need a recent release (see [llamAmpere](#llamampere)). The forks change fast, so toolchest does not pin one version. Build again to get the newest fixes.
3. **Download a model set** on Download Models (`/models/browse#forks`), on the *Model sets* tab with the **Forks** badge. It lists the sets of every fork that is switched on, grouped by fork. Each set has its own row and its own Download button. Once a set is downloaded, or partly downloaded, the fork has its own tab on Models (`/models`). Delete a set there. Avalon has two sets: Qwen3.8-Flash-Next (about 90 GiB) and Qwen4-35B-A3B Avalon IQ4_K (about 38 GiB). Downloading an Avalon set also downloads the HRX runtime its newest build's installer names (see [Avalon](#avalon)). llamAmpere has nineteen, from 8.5 to 44 GB, for 8 to 24 GB cards.
4. **Add an instance** on Server (`/server`). For a fork's first instance, press **+ Fork** at the end of the tab bar; once the fork has an instance or a downloaded model set, it has its own tab with an *Add instance* button. Choose the fork, the *Model* (one of the fork's model sets), the GPU, and a *Second GPU* if you want the fork to use two. Avalon also has an *HRX runtime* switch (see [Avalon](#avalon)). The dialog warns when the machine has too little RAM, no AVX2, or another GPU type. You can still start it.
5. **Start it**. Then send API requests with the instance name as `model`. Because of that, the name can't be one that something else already answers to: a downloaded model, the default model name, a generation instance, a model routed to an endpoint, or a model of a Radiance, Basalt or Strata instance.

- A fork instance uses its **whole GPU**, or both whole GPUs on two. It does not start while a router model, a generation instance, or another fork, Radiance, Basalt or Strata instance is on one of its GPUs, and the router cannot load a model there while it runs.
- Autotune and Autoconfigure do not cover fork instances. Benchmarks do, with speed tests: see [Fork, Radiance, Basalt and Strata models](benchmarks.md#fork-and-radiance-models).
- While the instance loads, a request waits up to two minutes, then gets HTTP 503 with `Retry-After`. A large model can take several minutes.
- *Idle stop (minutes)* in the instance dialog stops the instance after that many minutes with no request, and the next request starts it again. *Lock* keeps it running and its GPUs reserved, also while it is stopped. Both work the same as for Radiance, and so does being [stopped to make room](radiance.md#make-room) for an LLM or a generation job: see [Idle stop and lock](radiance.md#idle-stop).
- `/props` and `/slots` of a fork instance are on its own port, not on the toolchest port.
- While the instance runs, its row on the Server page has an **Open web UI** link: llama-server's own chat page, on the instance's port. Chats there go straight to the fork, so toolchest does not add the fork's sampling defaults. The link needs the Server URL in Settings. In a container, it also needs the generation ports published (setup.sh asks about this), the same as for the [generation backends](../api.md).
- A fork instance can be the [default model](settings.md#default-model). Pin it in Settings, or leave no pin and use it last. The Server page then marks its row with a *default* badge.

The instance's *Extra environment* takes `NAME=value` lines for this instance only. A value whose name contains `TOKEN`, `SECRET`, `PASSWORD`, `KEY`, `CREDENTIAL` or `AUTH` shows as `********`, as in the runtime environment. Leave that line as it is to keep the stored value.

Known Avalon problems. Put the line in the instance's *Extra environment*:

- `GGML_CUDA_MOE_PIN=0`: the machine has less RAM than the model. Without it, the load can stop and not finish.
- `GGML_CUDA_MOE_CACHE_MODE=off`: gfx1201 GPUs, for example the Radeon AI PRO R9700. Without it, the first request can stop and not finish.

## Card presets { #presets }

Some forks have *card presets*: one set of launch options for each card size. A preset sets the context size, the KV cache, the draft model and how much GPU memory the fork leaves free. A model set lists the presets it supports.

- When you choose a model set with presets, the instance dialog shows **Card preset**. It selects the preset for the chosen GPU. With a second GPU, it uses the smaller of the two, because the fork sizes everything for the smallest GPU in use.
- **No display on this GPU** uses the preset's variant for a GPU with no screen connected. The fork then leaves less memory free and fits more context. Leave it off when the GPU also drives your desktop.
- You can choose another preset, or **None** to use the fork's own defaults. The dialog warns when the GPU is smaller than the preset's card size. You can still use it.
- *Extra arguments* come after the preset, so an option there changes the preset's value. `--preset` itself cannot be an extra argument.

## Run a downloaded chat model { #any-model }

Some forks also run ordinary GGUF files. For those forks, the *Model* list in the instance dialog also shows the chat models you downloaded for the router, as *Chat model: name*.

- The instance runs the model's file, and its vision projector when the router uses one. The router keeps the model too, under its own name. The fork instance serves it under the instance name.
- The router's settings for the model do not apply: context size, KV cache, draft model and the other launch options are written for upstream llama.cpp. The fork starts the model with its own base options, and you add more in *Extra arguments*.
- Requests get the model's sampling defaults, as they do from the router.
- Card presets are only for the fork's own model sets.
- While a fork instance uses a model, you can't delete that model on the Models page. Change or delete the instance first.

## llamAmpere { #llamampere }

llamAmpere is tuned for NVIDIA RTX 30-series GPUs (Ampere, `sm_86`): RTX 3060 to 3090 Ti, and the RTX A4000 to A6000. It builds for CUDA only. On another NVIDIA GPU the dialog warns that it may run slower. You can still start it.

It has nineteen model sets. Each set lists the card presets it supports:

| Model set | Size | Card presets |
|---|---:|---|
| Qwen3.8 27B Swift 1.5 ATX-AI3 (12 and 16 GB cards) | 11.3 GB | `16dense`, `12dense` |
| Qwen3.8 27B Swift 1.5 ATX-AI4 (24 GB cards) | 14.4 GB | `24dense` |
| Qwen3.8 27B Swift 1.5 ATX-AI5 (two 24 GB cards) | 20.0 GB | none |
| Qwen3.8 27B Swift 1.5 ATX-AI2 (10 GB cards) | 9.1 GB | `10dense` |
| Qwen3.8 27B Swift 1.5 ATX-AI2-8GB (8 GB cards) | 8.5 GB | `8dense` |
| Qwen3.8 27B Swift 1.5 ATX-AI4 Looped (24 GB cards) | 14.6 GB | `24dense` |
| Qwen3.8 27B Swift 1.5 ATX 3.0 bpw Looped (12 and 16 GB cards) | 11.4 GB | `12dense` |
| Inkling 2 Mini ATX 4.1 bpw (12 and 16 GB cards) | 14.1 GB | `12ink` |
| Inkling 2 Mini ATX 5.4 bpw + drafter (24 GB cards) | 18.7 GB | `24ink` |
| Inkling 2 Mini ATX 4.4 bpw + drafter (24 GB cards) | 15.4 GB | `24ink` |
| Swift Inkling 2 Mini ATX 5.4 bpw + drafter (24 GB cards) | 18.7 GB | `24ink` |
| Inkling 2 Mini ATX 3.7 bpw (8 and 10 GB cards) | 12.8 GB | `10ink`, `8ink` |
| Qwen4-35B-A3B ATX 4.6 bpw (24 GB cards) | 20.8 GB + 22.7 GB shared | none |
| Qwen4-35B-A3B ATX 3.7 bpw 1M context (24 GB cards) | 17.0 GB + 22.7 GB shared | none |
| Swift Qwen4-35B-A3B Uncensored ATX 4.6 bpw (24 GB cards) | 20.4 GB + 22.7 GB shared | none |
| Swift Qwen4-35B-A3B ATX 4.6 bpw (24 GB cards) | 20.4 GB + 22.7 GB shared | none |
| Qwen4-35B-A3B ATX 3.5 bpw (12 and 16 GB cards) | 15.5 GB + 22.7 GB shared | `16qwen4`, `12qwen4` |
| Qwen4-35B-A3B ATX 3.1 bpw (10 GB cards) | 13.9 GB + 22.7 GB shared | `10qwen4` |
| Qwen4-35B-A3B ATX 2.9 bpw (8 GB cards) | 12.9 GB + 22.7 GB shared | `8qwen4` |

- Newer sets need a newer llamAmpere build. The Qwen4-35B-A3B sets need v0.8.2.2 or newer, the ATX-AI5 set needs v0.9.0.2 or newer, and the Inkling 4.4 bpw and Swift Inkling sets need v0.8 or newer. If you built llamAmpere before these sets were added, build it again on Builds, and choose the new build in the instance dialog. An older build may not load the file.
- The model files only run on llamAmpere. The Qwen3.8 27B files are the *Swift 1.5 Uncensored* fine-tune, not the base model.
- The ATX-AI5 set is the closest to the full Qwen3.8 27B model, and it is made for two 24 GB cards. It has no card preset. It starts with the options from its model card: the 4-bit KV cache and 32,768 tokens of context, which is what fits on one 24 GB card. On two cards, add `--split-mode tensor` and a larger `-c` in *Extra arguments*. It needs llamAmpere v0.9.0.2 or newer.
- The Inkling sets take images. On a 24 GB card, the 4.4 bpw set leaves more free memory than the 5.4 bpw set. *Swift Inkling 2 Mini* is UkisAI's fine-tune of Inkling 2 Mini that thinks in fewer tokens. Its set has its own drafter. The 8, 10 and 12 GB Inkling presets keep most experts in system RAM: the machine needs 32 GB of RAM or more.
- On 8, 10 and 12 GB cards part of the work runs from system RAM, so the speed depends on the PCIe slot and the RAM. `8dense` always uses the no-display memory margin; close other programs that use the card.
- Every Qwen4-35B-A3B set uses two shared files from llamAmpere's companion repository: an N-gram embedding table (`qwen4_ple_q8_0.gguf`, 21.8 GB), which toolchest passes as `--ple`, and the vision file (0.9 GB). The first Qwen4 set you download fetches them into a folder of their own. The other Qwen4 sets use the same copy. When you delete a Qwen4 set, the shared files stay while another Qwen4 set is still downloaded. llamAmpere reads the table from the disk as needed, so put the models folder on an SSD.
- The 24 GB Qwen4 sets have no card preset. They start with the options from their model card: one slot, the 4-bit KV cache, and the context the file is sized for on one 24 GB card (500,224 tokens, or 1,048,576 for the 1M set). The 4.6 and 1M sets also download the DFlash 2 drafter. llamAmpere uses it for long chats and the file's built-in MTP head below 163,840 tokens. The two Swift sets have no drafter. *Swift Qwen4-35B-A3B* is UkisAI's fine-tune that thinks in fewer tokens; the *Uncensored* set is the same fine-tune with refusals removed.
- The 8, 10, 12 and 16 GB Qwen4 presets keep the experts in system RAM: the machine needs 32 GB of RAM or more.
- The 10 GB Qwen set also downloads the LSA map from the 12 and 16 GB set's repository, because its own repository does not have one.
- The *Looped* sets run the middle layers (24 to 39) three times for every token. llamAmpere's authors call this a capability, not an upgrade: it is about 40% slower, and they have not measured a quality gain yet. Put `LLAMA_LOOP_PASSES=1` or `2` in *Extra environment* for more speed. The sets start with the context llamAmpere's setup guide uses (131,072 and 180,224 tokens). On a 12 GB card, choose *No display* for the 3.0 bpw looped set: its context is sized for that.
- A preset serves one request at a time. On a 24 GB card, add `-np 2` to `-np 4` in *Extra arguments* to serve more at once.
- An instance can use two GPUs. For Qwen3.8 27B, `--split-mode tensor` in *Extra arguments* splits each layer between them.
- To run a [downloaded chat model](#any-model), llamAmpere starts it with `--fit on -fa on --jinja`.
- *Remove refusals* in the instance dialog starts llamAmpere with `--decensor`. llamAmpere then removes the model's refusals while it runs, and the model files do not change. On the first start it makes a small map for the model (under 2 MB). llamAmpere's authors measured 6 to 22 seconds on 24 GB cards. On a card that keeps the experts in system RAM it takes longer: the Qwen4-35B-A3B 12 GB set took about 3 minutes on a 16 GB RTX A4000. toolchest keeps the maps in `cache/fork-decensor` in the data folder, so later starts reuse them, also in a container. It works with every llamAmpere set and with a downloaded chat model, and it needs llamAmpere v0.9.1 or newer. llamAmpere's authors measured a prose quality change of under 1%.

Measured on one RTX A4000 with llamAmpere v0.8.0.4, after a 100K-token prompt: Qwen3.8 27B (ATX-AI3, `16dense`) writes 38 to 46 tokens/s, and Inkling 2 Mini (`12ink`) writes 49 tokens/s. Stock llama.cpp on two A4000 cards wrote 13.6 and 8.3 tokens/s with similar files.

What changes in the answers:

- The presets use *LSA*, a sparse attention: on long prompts the model reads only the parts of the context that look most useful. They also store the KV cache in 4 bits. Both are approximations. In our test, Qwen3.8 27B on llamAmpere found 30 of 30 facts in a 100K-token prompt, the same as stock llama.cpp.
- The presets end a thinking block 512 tokens before `max_tokens`, so the model always has room to answer.

## Avalon { #avalon }

Avalon has two model sets. Download the one you want on the Models page, then choose it as *Model* when you add the instance.

| Model set | Size | What an instance runs |
|---|---:|---|
| Qwen3.8-Flash-Next Avalon IQ3_KS | about 90 GiB | Qwen3.8-Flash-Next, experts in system RAM, 256k context, with its MTP head and Unsloth's vision projector |
| Qwen4-35B-A3B Avalon IQ4_K | about 38 GiB | Avalon's IQ4_K Qwen4-35B-A3B, 256k context, with its shared Q8_0 MTP head and ggml-org's vision projector |

Both sets launch the way Avalon's installer does. They need an Avalon build from 8 December 2026 or later, so build Avalon again if yours is older.

- **Prompt batch.** The batch is 32768 tokens. This is a maximum: Avalon uses a smaller one when the GPU has less memory to spare.
- **Drafting.** The MTP head drafts up to 4 tokens, and Avalon chooses the number for each step. Qwen3.8-Flash-Next also drafts from text that repeats (`ngram-simple`), which makes code edits faster. Two GPUs use the MTP head only (see [Avalon on two GPUs](#two-gpus)). To choose the draft types yourself, put `--spec-type` in *Extra arguments*. It replaces the set's value.
- **Images.** Both sets take images. The image encoder runs on the CPU, so its memory stays free for the expert cache. An image takes a few seconds before its prompt starts. `--mmproj-offload` in *Extra arguments* moves the encoder to the GPU.
- **Expert cache.** The Qwen4-35B-A3B set also sets `GGML_CUDA_MOE_CACHE_MIN_EXPERT_KB=256`, so the GPU expert cache takes experts of 256 KiB and up.

An API request that adds an Avalon instance without a `set` gets the first set, Qwen3.8-Flash-Next.

### Draft vocabulary { #draft-vocabulary }

The MTP heads of both sets have no LM head of their own. Avalon builds it at load from the main model and a vocabulary list. At start, toolchest passes `--spec-draft-vocab` with a list from that Avalon build. A new build keeps the lists in `draft-vocab` next to `llama-server`. A build from 8 December 2026 or later that does not have them yet uses `data/draft-vocab` in the Avalon checkout. The list is `AVALON_DRAFT_VOCAB` in *Extra environment*. Leave it unset for `auto`, which follows this computer's language: English, French, or no language uses `en-fr` (English, code, and French). The other lists are `en-fr`, `cjk`, `latin`, `fr`, `cyrillic`, `arabic`, and `en`. `full` drafts every token and is slower. A `--spec-draft-vocab` path in *Extra arguments* replaces the list.

### Memory { #avalon-memory }

Qwen4-35B-A3B was measured with 64 GB of RAM: the experts and the embedding table stay in RAM. The dialog warns below 56 GiB. For Qwen3.8-Flash-Next it warns below 28 GiB. The instance still starts.

### When a set changes { #avalon-set-update }

A toolchest update can change the files of a set. A set you downloaded before then shows as not complete, and its instances do not start until you press *Resume* on Download Models. Files that are still correct stay. The update of December 2026 downloads:

- Qwen3.8-Flash-Next: about 2.2 GB, a new MTP head and the vision projector.
- Qwen4-35B-A3B: about 24 GB, two of the three model files and the vision projector. A set from before 9 December also gets the shared MTP head.

An old MTP head stays in the set's folder. Nothing uses it, so you can delete it.

### HRX runtime { #hrx }

Each Avalon build reads `install.sh` in the source it compiles and records the HRX release that installer downloads: the tag, its SHA-256, and the file URL. The record is `hrx.json` next to that build's `llama-server`. The next build reads the installer again, so a newer Avalon that changes the release is what toolchest downloads after that. If toolchest cannot read the release from the installer, the build still succeeds and its log shows a warning. HRX then does not start on that build.

Downloading an Avalon model set also downloads the release recorded for the newest successful Avalon build, into `hrx/<tag>/` in the data folder. The file is about 3 MiB. A copy whose SHA-256 already matches is kept. The library downloads in the background. If there is no Avalon build yet, that build recorded no release, or the download fails, the model set download continues. Starting an instance with *HRX runtime* on reads the release from the build it launches and downloads it then. A build from before this record exists needs to be built again.

*HRX runtime* in the instance dialog preloads that library (`LD_PRELOAD`) and sets `GPU_MAX_HW_QUEUES=6`. The queue cap keeps an idle gfx1100 from sitting at full shader clock. Avalon's own launcher leaves the cap at 7, and that cap still pegs the card under HRX (Avalon issues 13, 67 and 167). A line of the same name in *Extra environment* replaces either value. If you set `LD_PRELOAD` yourself, that value is used instead of the HRX library, so include the library path in it when you also need another preload. The switch applies on the next start. Saving it does not change a server that is already running.

HRX needs a ROCm build of Avalon that contains `hipHRXSetDeviceEventSink` in `llama-server` or in a shared library next to it, and one GPU. A CUDA build, a second GPU, or an older Avalon build refuses to start and says why. HRX is measured on one gfx1100. It is not used with two GPUs. Leave `GGML_CUDA_HRX_ALL_QUEUES` unset.

## Avalon on two GPUs { #two-gpus }

Avalon can run Qwen3.8-Flash-Next on two GPUs. This section is about that set. Qwen4-35B-A3B on two GPUs is not tested. The HRX runtime switch is for one GPU. An instance with a second GPU does not start while HRX is on. Choose a *Second GPU* in the instance dialog. The Second GPU field shows only when the machine has two or more GPUs. Avalon then runs the model as a two-stage pipeline:

- Each GPU gets about half of the 48 layers, with its own part of the KV cache and its own expert cache.
- While the second GPU finishes one part of the prompt, the first GPU starts the next one. Each GPU copies the experts it needs over its own PCIe link. This makes long prompts much faster.
- Generation speed stays about the same as on one GPU.
- Drafting uses the MTP head only. With `ngram-simple` too, two NVIDIA GPUs can stop in the middle of an answer that repeats itself, and only a restart helps ([Avalon issue 81](https://github.com/freriadoc/Avalon/issues/81)).

The fork sees only the GPUs of the instance, in the order you chose them. On ROCm those cards are named by their unique id (`ROCR_VISIBLE_DEVICES` set to `GPU-` plus that id) and `HIP_VISIBLE_DEVICES` is `0`, `1`, … in that same order, because HIP's own device numbers are not the numbers in the GPU list. The first GPU gets the first layers. Both GPUs must be empty when the instance starts, and both stay reserved while it runs.

Tested on two RX 7900 XTX cards (ROCm) and on NVIDIA pairs. To change the pipeline, use these settings:

- `-ts 23,25` in *Extra arguments* moves the layer split between the GPUs.
- `LLAMA_STAGES=0` in *Extra environment* turns the pipeline off and uses a plain layer split.
