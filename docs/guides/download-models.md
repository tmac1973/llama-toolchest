# Download Models

The page has one tab for each way to get a model. *Search GGUFs* opens first: it searches **HuggingFace** or **ModelScope** for GGUF repos, for llama-server and its forks, and downloads single quants. The other tabs list models that are checked to work: *Recommended LLMs*, *Embedding models*, *Reranking models*, *Speech models*, *Decision models* and, for each other engine that is on, *Model sets* or *Models*. The Basalt and Strata tabs also search Hugging Face for community models, which are not tested. The Radiance tab has no list of its own: it is a search of Hugging Face that opens with the models of Radiance's author, and can show those of every other publisher. A badge on each tab names the engine that runs its models: **llama.cpp**, **Generation** (the image, video, music, sound-effect and 3D backends), **Radiance**, **Basalt**, **Strata** or **Forks** (the curated llama.cpp forks). The same names are on the engine tabs of the Server and Models pages. One tab shows at a time; each loads its list the first time it opens and keeps it, so switching back is quick. *Hide* in a list goes back to the search. The open tab is in the page address (`/models/browse#embedding`), so a reload or a link keeps it. Older links with `?open=embedding` still work. Downloads resume after an interruption. Gated models need a token for that host in Settings (`/settings`). With [Radiance](radiance.md) on, *Models* (Radiance badge) downloads `.rad` files and checkpoint repos for Radiance instances; see [Radiance models](radiance.md#models). With [Basalt](basalt.md) on, *Models* (Basalt badge) downloads `.basalt` packs for Basalt instances; see [Basalt model files](basalt.md#files). With [Strata](strata.md) on, *Models* (Strata badge) downloads the tested builds for Strata instances and searches Hugging Face for others; see [Strata model files](strata.md#files). With [llama.cpp forks](forks.md) on, *Model sets* (Forks badge) downloads the model sets of the curated forks, grouped by fork. A set runs only on its fork. Delete a set on the Models page, on the fork's tab.

## Recommended models { #recommended }

Checks about 40 popular and new models against this machine. It suggests the largest quant that fits at the chosen context size. It plans on the whole GPUs, less what programs outside toolchest use (the desktop, another AI tool). What toolchest's own engines hold now is left out: loaded llama.cpp models, generation reservations, and Radiance, Basalt, Strata and fork instances. So a model can be downloaded for later while they use the GPUs. A line under the header says what they hold; to load the new model, stop or unload what is in its way. The figures are estimates from the same planner as Autoconfigure. A model downloaded from a card starts with the settings of that card.

- **Sort**: *Best quality* (larger models first; below about 4 bits per weight counts for less), *Fastest* (least data read per token, so mixture-of-experts models do well), *Longest context*, *Newest*.
- **Bits per weight**: about 4.2 (IQ4_XS) or more keeps nearly all quality; below 3 is never suggested.
- **Experts in system memory**: a large MoE model can run with some experts in RAM, more slowly. Dense models that do not fit on the GPU are left out. On a Mac this reads **Experts on the CPU**: the experts stay in the same memory, and the CPU runs them (see [Memory on a Mac](../macos.md#memory)).
- The list is made again when the GPUs or the build change. After six hours, the page says that the list is old. *Refresh* makes it again.

## Vision and audio models { #vision-and-audio-models }

Many vision models need a separate **mmproj** (projector) file from the same repo. Download it from the file list too. For a model you already have, ⤓ next to its name on the Models page opens this file list. When it is in the model folder, Configure finds it. Models with built-in vision show *Vision: Built-in*.

Some publishers put the projector in a different repo. mradermacher's imatrix repos (`X-i1-GGUF`) have none; the static repo (`X-GGUF`) has it. For such a model, Configure finds the projector on Hugging Face and offers to download it into the model's folder. See [Projector (mmproj)](model-config.md#projector-mmproj).

Audio models use a projector file too. Toolchest reads from it what the model can do and shows badges: *vision* reads images, *audio* understands speech (transcription, live voice with `/v1/realtime`; on a decision model, audio in `/v1/systemone` requests), *speech* speaks (`/tts`). A *decision* model answers typed questions at `/v1/systemone`; see [Decision API](../api.md#decision-api). A model that only speaks, such as Qwen3-TTS, cannot chat, so the agent configs leave it out. VoxCPM2 and Fish S2 Pro keep the chat template of the text model they are built on, so llama-server reports them as chat models. Toolchest knows their audio generators and treats them as speech-only too. Autoconfigure checks that a speech-only model loads with a short speech request, not a chat request. The audio routes need llama.cpp v0.8.0 or newer.

## Speech models { #speech-models }

*Speech models* lists text-to-speech models that were checked with llama-server. *Download* gets two files into the same folder: the model and its projector. The projector holds the voice encoder, the audio code predictor and the decoder, so the model cannot speak without it. When both files are there, the model's Configure page shows the projector and the model has the *speech* badge. Its Configure page also has a default voice and language, used when a request doesn't name them; see [Speech](model-config.md#speech-defaults).

| Model | Files | Size | VRAM | Needs |
| --- | --- | --- | --- | --- |
| Qwen3-TTS 1.7B Base | `qwen3-tts-1-7b-Q8_0.gguf` and `mmproj-qwen3-tts-1-7b-F16.gguf` from [moonbox-dev/Qwen3-TTS-12Hz-1.7B-Base-GGUF](https://huggingface.co/moonbox-dev/Qwen3-TTS-12Hz-1.7B-Base-GGUF) | 2.7 GB | 5.1 GiB | llama.cpp b12491 or newer |
| Kokoro 82M | `Kokoro-82M-F32.gguf` and `mmproj-Kokoro-82M-F16.gguf` from [ggml-org/Kokoro-82M-GGUF](https://huggingface.co/ggml-org/Kokoro-82M-GGUF) | 270 MB | 0.7 GiB | llama.cpp b12494 or newer |
| Chatterbox Turbo | `chatterbox-turbo-Q8_0.gguf` and `mmproj-chatterbox-turbo-F16.gguf` from [ggml-org/chatterbox-turbo-GGUF](https://huggingface.co/ggml-org/chatterbox-turbo-GGUF) | 1.0 GB | 2.1 GiB | llama.cpp b12159 or newer |
| ZONOS3 Mini | `ZONOS3-Mini-Q8_0.gguf` and `mmproj-ZONOS3-Mini-F32.gguf` from [ggml-org/ZONOS3-Mini-GGUF](https://huggingface.co/ggml-org/ZONOS3-Mini-GGUF) | 2.0 GB | 2.5 GiB | llama.cpp b12424 or newer |
| VoxCPM2 | `VoxCPM2-Q8_0.gguf` and `mmproj-VoxCPM2-BF16.gguf` from [ggml-org/VoxCPM2-GGUF](https://huggingface.co/ggml-org/VoxCPM2-GGUF) | 3.6 GB | 4.9 GiB | llama.cpp b12531 or newer |
| Fish Audio S2 Pro | `s2-pro-Q8_0.gguf` and `mmproj-s2-pro-BF16.gguf` from [ggml-org/s2-pro-GGUF](https://huggingface.co/ggml-org/s2-pro-GGUF) | 6.3 GB | 8.9 GiB | llama.cpp b12452 or newer |
| Reverb-TTS | `Reverb-TTS-Q8_0.gguf` and `mmproj-Reverb-TTS-F16.gguf` from [ggml-org/Reverb-TTS-GGUF](https://huggingface.co/ggml-org/Reverb-TTS-GGUF) | 1.0 GB | 2.3 GiB | llama.cpp b13289 (v1.2.0) or newer |

The VRAM figures were measured on a Radeon AI PRO R9700 (Reverb-TTS on an RTX A4000) with each model's default settings (8192 context, 4 slots), the model loaded and requests answered. A speech model's audio generator needs more memory than its projector file, so toolchest adds the measured difference to its estimate, and its load checks keep enough room. If the active build is older than the model needs, the card says so; build a newer one on the [Builds](builds.md) page.

The models give a voice in different ways. The fields are in [Using the API](../api.md#speech-api).

- **Qwen3-TTS** copies a voice from a recording that you send with each request (`speaker_ref`). A clean recording of one speaker, without music, works best; about 5 seconds is enough. If you also send what is said in the recording (`speaker_ref_text`), the model continues from the recording, and the copy is closer. The recording must then be 30 seconds or shorter. This needs a projector with the reference encoder. The ggml-org projector (August 2026) does not have one, so the card downloads moonbox-dev's.
- **Kokoro** is small and fast. It has 54 voices of its own (`voice`, `af_heart` by default). The first letter of a voice is its language: `a` American English, `b` British English, `e` Spanish, `f` French, `h` Hindi, `i` Italian, `p` Brazilian Portuguese, `j` Japanese, `z` Mandarin. It turns only English text into sounds itself. For the other languages, send phonemes with `raw_prompt` (see the [llama.cpp notes on Kokoro](https://github.com/ggml-org/llama.cpp/blob/master/docs/multimodal/tts.md#kokoro)). It cannot copy a voice, and it takes `speed`.
- **Chatterbox Turbo** speaks English. It copies a voice from a `speaker_ref` recording, or uses its own voice when there is none.
- **ZONOS3 Mini** has 27 voices of its own (`voice`; llama-server's `GET /props` lists them), or copies one from a `speaker_ref` recording (the first 60 seconds are used). It takes `speed` and `loudness`. It writes out numbers, money and times itself in English, French, German, Spanish, Italian, Portuguese, Japanese and Chinese, when `lang` is set to the language of the text.
- **VoxCPM2** makes a voice from a description in brackets at the start of the text, such as `(A calm male narrator)The ship left at dawn.` It can also copy a voice from a `speaker_ref` recording, without a transcript. It takes `flow_steps` and `cfg_scale`. Very short texts can run long and repeat words; another `seed` helps.
- **Fish Audio S2 Pro** is the most expressive. Tags in brackets change how it speaks, such as `[laughing]`, `[whisper]` or `[pause]`, and speaker tags (`<|speaker:0|>`, `<|speaker:1|>`) give each person in a dialogue a voice. It copies a voice from a `speaker_ref` recording; with `speaker_ref_text` the copy is closer. Its license allows only research and non-commercial use.
- **Reverb-TTS** has 16 voices of its own (`voice`, `en_male_narrator_1` by default; `GET /props` lists them) in English, German, Spanish, French, Italian, Polish and Portuguese; set `lang` to the language of the text. It can also copy a voice from a `speaker_ref` recording of 3 to 10 seconds, but only with its exact transcript in `speaker_ref_text`: without one, llama-server answers with an error. It does not write out numbers or dates, so write them as words. It takes `speed` and `flow_steps`. Its license (CC BY-NC 4.0) allows only non-commercial use.

## Decision models { #decision-models }

*Decision models* lists models that answer choice, yes/no and score questions at `/v1/systemone`; see [Decision API](../api.md#decision-api). Most of them can't chat. Models that read images or audio come with a projector, and *Download* gets it into the same folder as the model. Every file on the list was checked for a decision type that llama.cpp knows, because some conversions on Hugging Face don't have one and load as plain models.

| Model | Files | Size | VRAM | Reads | Needs |
| --- | --- | --- | --- | --- | --- |
| d1-2B | `d1-2B-Q4_K_M.gguf` and `mmproj-d1-2B-Q8_0.gguf` from [LiquidAI/d1-2B-GGUF](https://huggingface.co/LiquidAI/d1-2B-GGUF) | 1.3 GB | 2.8 GiB | text, images | llama.cpp b13376 or newer |
| d1-Omni-2B | `d1-Omni-2B-Q4_K_M.gguf` and `mmproj-d1-Omni-2B-Q8_0.gguf` from [LiquidAI/d1-Omni-2B-GGUF](https://huggingface.co/LiquidAI/d1-Omni-2B-GGUF) | 1.4 GB | 3.0 GiB | text, images, audio | llama.cpp b13376 or newer |
| H2O Lightning 4B | `h2o-lightning-4b-Q4_K_M.gguf` and `mmproj-lightning-f16.gguf` from [h2oai/h2o-lightning-4b-gguf](https://huggingface.co/h2oai/h2o-lightning-4b-gguf) | 3.4 GB | 4.8 GiB | text, images | llama.cpp b11773 or newer |
| pplx-decider-flash v1.3 | `pplx-decider-flash-v1.3-Q4_K_M.gguf` and `mmproj-pplx-decider-flash-v1.3-F16.gguf` from [fxoz/pplx-decider-flash-v1.3-GGUF](https://huggingface.co/fxoz/pplx-decider-flash-v1.3-GGUF) | 4.5 GB | 5.3 GiB | text, images | llama.cpp b11447 or newer |
| Nemotron 3.5 Decision 8B | `NVIDIA-Nemotron-3.5-Decision-8B-Q4_K_M.gguf` from [ggml-org/NVIDIA-Nemotron-3.5-Decision-8B-GGUF](https://huggingface.co/ggml-org/NVIDIA-Nemotron-3.5-Decision-8B-GGUF) | 5.8 GB | 7.1 GiB | text | llama.cpp b13209 or newer |
| Granite Switch 4.1 8B | `granite-switch-4.1-8b-Q4_K_M.gguf` from [ibm-granite/granite-switch-4.1-8b-GGUF](https://huggingface.co/ibm-granite/granite-switch-4.1-8b-GGUF) | 6.4 GB | 8.2 GiB | text | llama.cpp b11700 or newer |
| Clef-Flash | `Clef-Flash-Q4_K_M.gguf` and `mmproj-Clef-Flash-Q8_0.gguf` from [ggml-org/Clef-Flash-GGUF](https://huggingface.co/ggml-org/Clef-Flash-GGUF) | 7.4 GB | 8.7 GiB | text, images | llama.cpp b11371 or newer |
| Clef-2 | `Clef-2-Q4_K_M.gguf` and `mmproj-Clef-2-Q8_0.gguf` from [ggml-org/Clef-2-GGUF](https://huggingface.co/ggml-org/Clef-2-GGUF) | 33.6 GB | 23.0 GiB | text, images | llama.cpp b13298 or newer |

The VRAM figures were measured on two Radeon AI PRO R9700s with llama.cpp b13560, each model split over both cards at the settings it starts with (8192 context, 4 slots), after it answered a text request and, where it reads them, an image or audio request. Each model answered every request, except as noted below. If the active build is older than a model needs, the card says so; build a newer one on the [Builds](builds.md) page.

A few things to know before you pick one:

- **d1-2B and d1-Omni-2B** are small enough to sit next to a chat model on the same GPU. The Omni version also takes audio. Like the Clef models below, they read the whole request in one micro-batch and start with one of 2048. Their license is Liquid AI's LFM 1.0, so read it before commercial use.
- **Granite Switch** is the only one on the list that also chats. It stays with the chat models, and the same loaded model answers both kinds of request.
- **Nemotron 3.5 Decision** keeps a full KV cache, so a long context costs GPU memory the way it does for a chat model.
- **Clef-Flash and Clef-2** keep no KV cache, but they read the whole request in one micro-batch. The state, the files and all the questions must fit in `--ubatch-size`, so they start with a micro-batch of 2048 instead of llama.cpp's 512; see [Decision API](../api.md#decision-api). Clef-2 is a 33 GB file, but its 11.5 GB per-layer table stays in system memory, so it takes about 23 GiB of GPU memory.
- **pplx-decider-flash** is a community conversion. Perplexity's own GGUF (v1.2) has no decision type in its header, so llama.cpp loads it as a plain model and `/v1/systemone` refuses it. With an image, ask one question per request: on llama.cpp b13560, an image with two or more questions trips an assert in llama-server and the model stops. Text requests with several questions work.

## Two layouts in one repo { #mainline-copies }

Some repos hold two versions of each quant. Unsloth does this when its files need its own llama.cpp build. The files in the root need that build. Copies for mainline llama.cpp are in a `Mainline_Support` folder and end in `.gguf_file`, so other tools do not list them next to the root files.

The file list shows both versions. A copy for mainline llama.cpp has the label *mainline llama.cpp*. It downloads as a normal `.gguf` file, and *Update* on the Models page still finds it in the repo. A root file that has such a copy has the label *needs the publisher's llama.cpp*. llama-toolchest cannot build that llama.cpp, so download the mainline copy.

A new model can also need a newer llama.cpp than your build. If it loads but writes nonsense, rebuild llama.cpp on the Builds page and read the repo's model card.

## Ternary files { #ternary-files }

Ternary models such as PrismML's Ternary Bonsai come in several formats. Pick the one your llama.cpp runs on the GPU:

- **Q2_0** runs on upstream llama.cpp b11556 or newer, on every GPU. Older builds load it but write nonsense.
- **PTQ1_0** is the smallest file. Upstream llama.cpp v1.2.0 loads it, but runs it only on the CPU. The model stays in system memory and is slow, whatever the GPU layers setting: about 3.6 tokens per second against 109 for Q2_0, for Ternary-Bonsai-2-9B on an RTX A4000. Toolchest gives such a model a *CPU only* badge and counts its weights in system memory. It also runs the model on one GPU, the first of the ones it is set to use. Spread over several GPUs, llama.cpp reserved far more working memory for the same speed: 15 GiB over three RTX A4000s, against 0.9 GiB on one.
- **PQ2_0** needs PrismML's own llama.cpp fork. Upstream llama.cpp does not load it.
