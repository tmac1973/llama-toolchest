# Radiance Model Converter

The **Convert** tab (`/convert`) turns Hugging Face checkpoints (`safetensors` + `config.json`) into Radiance `.rad` model files using the `rad-convert` tool shipped inside the Radiance container image. It plans which recipes fit your target tensor-parallelism (`tp`), VRAM, host RAM and context length before downloading large weights, runs optional Hessian calibration and KLD verification in a single batched GPU swap window, and can publish the finished `.rad` model back to Hugging Face.

## Turn it on { #turn-on }

The **Convert** tab appears in the navigation bar right after **Download Models** whenever **Radiance (experimental)** is turned on in [Settings](settings.md). Conversions run in containers, so toolchest also needs [access to the container engine](radiance.md#engine-access). Without it the page says what is missing, and **New conversion** stays off. When Radiance is switched off, the `/convert` page returns `404` and `/api/radiance/convert/*` answers `409`.

Switching Radiance off cancels every conversion job, the running one and those in the queue. A Radiance instance that a job had paused stays stopped, like all the others. After you switch Radiance on again, press **Resume** on the jobs you still want.

When toolchest itself starts, it first takes back the Radiance instances that are still running and starts the ones set to start automatically. The queued conversion jobs come after them, so a job does not take the GPUs that these instances need. It pauses one of them only if you allowed that for the job.

## Guided Conversion Wizard { #wizard }

Press **New conversion** on the Convert page to open the 4-step wizard:

1. **Source & Image** — Pick the Radiance container image (`rad-convert` capabilities and stock recipes are probed automatically from the image) and choose either a Hugging Face repo ID (or click **Browse compatible models**) or a local checkpoint folder already downloaded under `<models>/rad/`. You can optionally point to an existing `.rad` file to reuse unchanged tensors (`--reuse`).
2. **Target Hardware & Feasibility** — Enter your target `tp`, VRAM per GPU, host RAM budget, context length, KV cache dtype (`i8` or `bf16`), whether MoE expert offloading (`host-pool-mib`) is allowed, and your priority (**Balanced**, **Max quality** or **Fastest (RTN)**). Toolchest pre-fills your detected AMD GPUs and host RAM, fetches only `config.json` and `README.md` (not the weights), and ranks every recipe by fit.
3. **Recipe, Draft Model, Calibration & Verification** — Pick a recommended recipe (or toggle **Advanced** to edit raw `.recipe` lines directly; your text is used only while **Advanced** is on), optionally pair a DFlash / DFlash2 speculative draft model (`--draft-model`, auto-filled when a `-df` / `-df2` recipe names one for this model, and downloaded automatically from Hugging Face or selected from `<models>/rad/`; without one, the recipe still works and the `.rad` file has no drafter), choose whether to run Hessian calibration or reuse a saved calibration, toggle GPU-accelerated quantization (`rad-convert --gpus`), optionally enable KLD quality verification, and confirm which AMD GPUs GPU stages may use (all detected local AMD GPUs are checked by default; the passes that load the original model use only as many of them as it needs).
4. **Review & Start** — Confirm the planned stages, disk-space pre-check, output folder (`<models>/rad/local--<slug>/<name>.rad`), and (only when GPU stages conflict with a running unlocked Radiance server) the single-swap pause/restore confirmation. If something else uses the selected GPUs, such as an image model, the step lists it. The folder and file name are suggested from the model and the recipe, and they follow both until you type your own. A finished conversion replaces a file that already has the same name.

**Browse compatible models** lists the models that the conversion recipes of the chosen image name, each with the recipe for it. A newer image can name more models. Recipes for images and video, and recipes for a [prepared checkpoint](#recipe-choice), are left out. **Fast (RTN)** and **Calibrated (GPTQ)** narrow the list. To find any other model, search Hugging Face in the same place: the results are safetensors repos, and the ones that the image has an architecture plugin for come first.

The wizard checks the model again when you change the target or move between steps. Your recipe and the options on step 3 stay as you set them. If the chosen recipe is no longer available, for example after a change of image, the wizard selects the best match and tells you so. Picking another model starts again with the best match for that model.

When a list or a check fails, the wizard shows the server's message at the top of the dialog, and the affected list says that it did not load. If toolchest cannot probe the Radiance image, the wizard warns you that the supported models and recipes are unknown. It then plans with generic recipes only, so fix the image problem before you trust the plan.

## Target TP, VRAM and feasibility planner { #planner }

Before any multi-gigabyte download starts, toolchest reads the model's `config.json` (handling nested configs such as multimodal text towers, GQA/MLA KV dimensions, and MoE active vs. total experts) and scores every compatible stock or custom recipe against your target hardware:

| Verdict | Meaning |
|---|---|
| **Fits in VRAM** | Weights, KV cache at your target context, and Radiance runtime overhead fit cleanly inside `tp × VRAM`. |
| **Fits with host RAM offload** | MoE routed experts exceed VRAM but fit within your host RAM budget via `host-pool-mib`. Toolchest records the planned `host-pool-mib` and pre-fills it when you add the model to a Radiance instance. |
| **Not possible** | Even the smallest viable quant cannot fit your target `tp`, VRAM, context, and offload settings. The planner explains the exact shortfall (weights + KV + headroom vs. available VRAM) and offers a one-click **Switch to tp=N** button with the smallest target that works (for example, from `tp=1` to `tp=2` or `tp=4`; it also turns on MoE offload when the target needs it). |

The size of the `.rad` file is worked out from the rules of the recipe: weights without a rule, such as embeddings and vision towers, stay at 16 bit. An n-gram table, as in Qwen4, counts for the file but not for VRAM, because Radiance can read it from host RAM or from the file. Custom `.recipe` text edited in Advanced mode goes through the same math.

### How the recipe is chosen { #recipe-choice }

Recipes that target a different architecture plugin than the source model are filtered out automatically. The version counts too, so a Qwen3.5 model is not offered a Qwen4 recipe, and a dense model is not offered one for mixture-of-experts models. Of the rest, recipes written for exactly this model come first, then those for its close relatives. For a few models, such as Qwen3.5 9B, toolchest knows a recipe that was checked with the published checkpoint, and puts that one first.

Some recipes stay in the list, but toolchest puts them behind the others:

- **Recipes for a prepared checkpoint** are never recommended. They expect weights that a tool in the Radiance sources has padded or rewritten first, not the checkpoint that is published on Hugging Face. The converter cannot do that step. The recipe card names the tool.
- **Recipes that name single layers of a different model.** Layers that the recipe does not name would stay unquantized.

If Radiance does not read the format the weights are stored in, as with the MXFP4 weights of `gpt-oss`, the wizard warns you before anything is downloaded.

## Calibration and KLD verification { #calibration }

Quantizers such as `gptq` and `m2xfp4` use Hessian statistics (`calib=$CALIB`) recorded on a GPU before `rad-convert` quantizes the weights. A recipe without `calib=` has no use for them, so the job leaves the calibration out.

- **Un-calibrated conversion (zero GPU swaps):** Uncheck **Run Hessian calibration** (or check **Strip `calib=$CALIB` (fast RTN fallback)**), leave **Accelerate quantization on AMD GPUs** unchecked, and leave KLD off. Toolchest runs `rad-convert --cpu` directly on the CPU while your running Radiance inference server stays hot.
- **GPU-accelerated quantization (`rad-convert --gpus`):** Enabled automatically for trellis GPTQ recipes (and toggleable in Step 3). Runs heavy quantizers across your selected AMD GPUs inside the same single swap window as calibration and KLD — writing bit-identical `.rad` files dramatically faster than CPU quantization.
- **What a calibration run does:** Radiance first loads only the tokenizer and counts the tokens of the corpus. Toolchest stops it there and starts it again with that number, because several architectures save their statistics only once they have seen exactly that many tokens. The log shows both starts. When the pass is over, the stage reports how many weights have data and how large it is.
- **As few GPUs as possible:** Calibration and KLD passes load the original, unquantized model. They start on the smallest number of the selected GPUs that has room for it. If the memory runs out all the same, the pass starts again with twice as many.
- **Models that cannot be calibrated:** Radiance cannot record statistics for every architecture. If a pass saves nothing, the job fails and says so, instead of making a file that only looks calibrated. Turn on **Strip `calib=$CALIB`** and resume, or pick a recipe that needs no calibration. If some weights have no data, the conversion still finishes, and the stage tells you how many were quantized without it.
- **Bundled and custom corpora:** Calibration runs against a JSONL prompt corpus (`calib-corpus`). Toolchest has three [built-in ones](#corpora). You can also upload custom JSONL, format pasted text, or blend domain prompts with the general corpus.
- **How much text a calibration needs:** Plan for 65,000 tokens or more (roughly 260 KB), taken from the kind of text you will use the model for. The built-in general corpus has that much, and is the default. With much less, the model gets better on that text, and much less on any other. In a test with Qwen3.5-0.8B and a 4-bit recipe, the mean KLD on the built-in score text was 0.075 without calibration, 0.052 with the 1,200 tokens of the starter corpus, and 0.019 with the general corpus. On manual pages and Go code from outside toolchest it was 0.062, 0.046 and 0.018. The wizard, the job log and the list of saved calibrations warn you when a corpus is too small.
- **Auto-chunked `calib-layers`:** Hessian buffers can exceed host RAM on large MoE or wide dense models. Toolchest estimates per-layer Hessian memory against half of free host RAM and automatically splits calibration into sequential `calib-layers` ranges (such as `0:16`, `16:32`, …, where the last number is not included) unless you supply an explicit override in Advanced mode. An override that is not a valid list of layers is refused.
- **Reusable Hessians:** Completed calibration folders are saved under `<data>/radiance/convert/calib/`, each in a folder of its own, and the Convert page lists them with their source and corpus. Converting the same model again with a different recipe lets you pick the saved calibration and skip the GPU pass altogether.
- **KLD verification:** Turning on **Verify output quality with KLD** records FP16/BF16 reference logits (`kld-record` with `kld-top: 64`), then loads the promoted `.rad` file right afterward with `kld-ref` to measure mean/max KL divergence, top-1 agreement, and top-k overlap. The score depends on the text, so compare two files only on the same one, and look at the median as well.
- **The KLD score text:** A model does best on the text it was calibrated with. The wizard therefore has a second choice, **KLD score text**, and its default is a built-in text that shares nothing with the general corpus. Radiance runs one text per pass, so the original model loads one more time when calibration and KLD are both on. To save that load, choose the same corpus for both: toolchest then records both in one pass, and the job and the model card say that the score is on the calibration text. A saved calibration that already has a KLD reference keeps the text it was recorded with, and the job log names it.

### Built-in corpora { #corpora }

| Corpus | ID | Size | Use |
|---|---|---|---|
| **Built-in general corpus** | `general` | about 140,000 tokens | The default for calibration. Chat, code, maths, JSON and tool calls, shell, prose, and 17 languages besides English. |
| **Built-in score text** | `score` | about 20,000 tokens | The default for the KLD score. The same kinds of text, on other subjects. |
| **Built-in multi-domain starter corpus** | `starter` | about 1,200 tokens | A quick test that a conversion works. It is too small to calibrate with. |

Most of the text was written with an LLM for this purpose, and about a quarter of the general corpus comes from toolchest's own documentation and code. It has the license of toolchest and contains no personal data. Jobs and calibrations from an older toolchest that used the starter corpus still use it.

## Single-swap GPU coordination { #gpu-swap }

If you run a multi-GPU Radiance server (for example a `tp=4` server across four R9700 cards), reloading it takes minutes. The converter minimizes swaps so your main server stays up for as long as possible:

- **Zero swaps** during wizard inspection, LLM advisor calls, Hugging Face downloads, and CPU-only RTN conversions.
- **At most one batched swap window** when calibration and/or KLD are enabled on GPUs held by an unlocked Radiance instance: the download finishes while Radiance is still running, then toolchest pauses the conflicting instance **once**, runs all GPU stages (`calib-dir`, `kld-record`, conversion, atomic promote, and `kld-ref`) back-to-back, and restores the instance **once** automatically.
- **Locked instances are never paused.** Unlock a locked Radiance instance on the [Server](radiance.md#idle-stop) page first, or pick non-overlapping GPUs.
- **Safe failure recovery:** A failed or cancelled job immediately restores every paused Radiance instance so your chat server comes right back online. If an instance does not start again, it stays on record and the job card shows a **Restore GPUs** button, so that you can try again. With **Keep GPUs free on failure for quick retry** checked, a failed job leaves the instances paused until you press the same button; a cancelled job always restores them. Deleting the job tries to start the instance as well, and is refused while that fails.
- **Restarts:** When toolchest stops, the running job is interrupted and queued jobs stay in the queue. At the next start, leftover converter containers are removed, paused instances are started again, and the queue goes on. Press **Resume** on the interrupted job to continue from the stage it was in.

```mermaid
sequenceDiagram
    participant U as User / Wizard
    participant TC as llama-toolchest
    participant R as Radiance server (e.g. tp=4)
    participant C as Converter container

    U->>TC: Inspect repo + Target TP/VRAM
    TC-->>U: config.json fit plan (0 swaps)
    U->>TC: Optional LLM advisor / model card check
    TC->>R: Chat request (server stays hot)
    R-->>TC: Advice / ServeHints

    U->>TC: Start job (with Calibration + KLD)
    TC->>TC: Download HF checkpoint (R stays hot)

    Note over TC,R: Single batched GPU swap window begins
    TC->>R: Pause unlocked conflicting instance (once)
    TC->>C: calib-dir (GPU pass on the calibration corpus)
    C-->>TC: Hessians
    TC->>C: kld-record (GPU pass on the score text)
    C-->>TC: kld-ref.bin
    TC->>C: rad-convert --cpu -> staging .rad
    TC->>TC: Atomic rename to <models>/rad/local--<slug>/
    TC->>C: kld-ref score promoted .rad
    C-->>TC: kld-out.json (mean/max KLD, top-1)
    TC->>R: Auto-restore instance (once)
    Note over TC,R: Swap window ends — server is hot again
```

## LLM assistant { #assistant }

Every assistant action in the converter is strictly on-demand and can use any of these chat models: the built-in 4B helper (`default`), a llama.cpp model, a model of a Radiance instance, or a model of an external endpoint. A model that is not loaded yet loads when you use it. Models of fork and Strata instances are not in the list, nor are models that don't chat, such as embedding models. The list shows the models on your own server first; text leaves the server only when you pick an external endpoint.

- **Ask Assistant to explain & recommend / Draft custom recipe** (Wizard Step 3): Explains the deterministic fit table in plain language or drafts a custom `.recipe` block, which toolchest immediately re-checks with the deterministic planner before applying. Includes a one-click **Apply recommended settings** button that populates the recommended recipe, calibration/KLD toggles, context length, KV cache dtype, and calibration GPU count.
- **Read HF model card** (Wizard Step 3): Extracts Radiance serve hints (`kv-cache-dtype`, `max-model-len`, `extra_env`, sampling notes) from the source repo's `README.md`.
- **Generate / Format calibration corpus** (Wizard Step 3): Generates domain-specific JSONL prompts (blended with the general corpus) or formats pasted prose into valid JSONL.
- **Diagnose failure** (Job card on failed jobs): Reads the failing stage's log tail and recipe, explains the root cause, and offers one-click **Apply fix & Resume** patches (`PATCH` + `Resume`) for common issues such as `calib-layers` OOM or invalid recipe lines. Each fix lists what it changes in the job, including the full recipe text and the full container image name. Read the image name before you apply a fix that changes it: the assistant wrote it from log text, and toolchest runs that image on your server.

If you ask a Radiance model that was just paused for a conversion job to diagnose a failure or polish a README while its instance is still warming back up, the API returns HTTP `202` (`status: "restoring"`). The UI polls `/api/radiance/convert/assistant/readiness` and retries automatically as soon as the instance is ready. If the instance cannot start, the status is `failed` and the page shows the reason. While a conversion job holds the GPUs that the model needs, the request answers `409`.

## Live job log { #log }

A job's **Logs** button streams its log into the card below the job list. The log connects again by itself after a lost connection, and it closes when the job ends. A hidden browser tab holds no connection; the log loads again when you go back to the tab.

The log files and the calibration corpora on disk can be read only by the user that toolchest runs as.

## Handoff, cleanup and Hugging Face publishing { #publish }

Once a job promotes `<models>/rad/local--<slug>/<name>.rad`:

- **Add to Radiance:** Lets you either append the new `.rad` model to an existing Radiance instance (live-reloading a running instance without restarting it) or create a new Radiance instance, pre-filling the planned `tp`, `host-pool-mib`, `kv-cache-dtype`, context length, and extracted model-card hints before running `radiance --check`.
- **Clean checkpoint:** Removes the downloaded safetensors folder once you no longer need it. It is refused while a queued or running conversion job reads the folder, or a running Radiance instance serves it.
- **Publish to Hugging Face:** Opens the Publish dialog, checks your [Settings](settings.md) Hugging Face token via `WhoAmI` (verifying write permission), defaults to a **Private** repository, and generates a Radiance-compatible `README.md` with serve YAML that toolchest's own [card parser](radiance.md#card-settings) reads cleanly (with an optional **Polish with LLM** button). Uploads stream directly from disk using Hugging Face Git LFS multipart uploads (and automatically switch to Hugging Face Xet via `hf_xet` for single `.rad` files over Hugging Face's 50 GB Git LFS ceiling, supporting up to 500 GB) with live progress and cancel support, including the `.rad` file, `.recipe`, optional `.kld.json`, and `README.md`.
    - A private upload into a repository that already exists and is public is refused, because the files would be public. Pick another name, or make the repository private on Hugging Face first. An existing repository keeps its own visibility.
    - Each job uploads once at a time. While an upload runs, a second publish of the same job is refused; cancel the first one or wait for it.
    - If you ask for the KLD report and toolchest cannot read it, nothing is uploaded. Publish without the report, or restore the file.

## JSON API { #api }

All converter routes sit under `/api/radiance/convert`. Errors use the same status codes on every route:

| Status | Meaning |
|---|---|
| `400` | The request is not valid: bad JSON, an unknown calibration or corpus, a bad recipe or layer range, or a path outside `<models>/rad/`. |
| `404` | There is no job, calibration or corpus with this ID. |
| `409` | The request is in conflict with the current state: Radiance is switched off, the GPUs or the model are in use, an upload already runs, or the job list is read-only. |
| `413` | The body is too large. |
| `502` | Hugging Face or the assistant's model did not answer, or the Radiance image could not be read. |

The server makes the job ID. An `id` in the request is ignored.

| Request | What it does |
|---|---|
| `GET /api/radiance/convert/images` | Lists the Radiance image tags on Docker Hub. |
| `GET /api/radiance/convert/sources` | Lists local checkpoints and existing `.rad` files under `<models>/rad/`. |
| `GET /api/radiance/convert/discover` | Lists the models that the recipes of an image name (`recipe_models`). With `?q=` it narrows them and adds the results of a Hugging Face search for safetensors repos (`hf_results`), each marked with whether the image has an architecture plugin for it. |
| `POST /api/radiance/convert/probe` | Probes `rad-convert --help`, `rad-info --plugins`, stock recipes, and architecture plugins in an image (cached by image digest). |
| `POST /api/radiance/convert/inspect` | Reads `config.json` (and `README.md`), runs the deterministic TP/VRAM planner, checks disk headroom, and reports GPU conflicts. |
| `GET /api/radiance/convert/jobs` | Lists conversion jobs (returns HTML partial for HTMX or JSON with `Accept: application/json`). |
| `POST /api/radiance/convert/jobs` | Creates and starts a conversion job (`409` when a locked Radiance instance holds one of its GPUs; without the confirmation to pause a running instance, the job fails when its GPU stage starts). `corpus_id` is the calibration corpus (default `general`) and `kld_corpus_id` the KLD score text (default `score`). |
| `GET /api/radiance/convert/jobs/{id}` | Returns one job's full state, stages, KLD metrics, and artifacts. |
| `PATCH /api/radiance/convert/jobs/{id}` | Updates recipe, `calib_layers_override`, GPUs, or options on a failed or cancelled job before you resume it. |
| `POST /api/radiance/convert/jobs/{id}/cancel` | Cancels a running job and restores any paused Radiance instances. |
| `POST /api/radiance/convert/jobs/{id}/resume` | Resumes a failed or cancelled job from its last incomplete stage. |
| `POST /api/radiance/convert/jobs/{id}/restore-gpus` | Releases held GPUs and restores paused Radiance instances immediately. |
| `DELETE /api/radiance/convert/jobs/{id}` | Deletes a finished job record and its staging directory (keeps promoted `.rad`). |
| `GET /api/radiance/convert/jobs/{id}/logs` | Streams live job logs over Server-Sent Events (SSE). |
| `DELETE /api/radiance/convert/jobs/{id}/source-checkpoint` | Deletes the job's source checkpoint directory if unused by any active job. |
| `GET /api/radiance/convert/calibrations` | Lists saved reusable Hessian calibrations and corpora. |
| `DELETE /api/radiance/convert/calibrations/{id}` | Deletes a saved calibration (refused with `409` while referenced by an active job). |
| `GET /api/radiance/convert/corpora` | Lists built-in and custom calibration corpora. |
| `POST /api/radiance/convert/corpora` | Creates a custom JSONL corpus (optionally blended with the corpus in `blend_base_id`, such as `general`). |
| `DELETE /api/radiance/convert/corpora/{id}` | Deletes a custom corpus (the built-in ones cannot be deleted). |
| `GET /api/radiance/convert/assistant/models` | Lists available chat models across helper, llama.cpp, Radiance, and external endpoints. |
| `GET /api/radiance/convert/assistant/readiness?model=<ref>` | Reports `ready`, `restoring`, `busy`, `missing_helper`, or `failed` for a model reference, with the reason. |
| `POST /api/radiance/convert/assistant/advise` | Runs the recipe/hardware advisor (`explain` or `draft_recipe`, returning `202` if the chosen Radiance instance is restoring). |
| `POST /api/radiance/convert/assistant/card` | Extracts Radiance `ServeHints` from a model card (`202` if restoring). |
| `POST /api/radiance/convert/assistant/diagnose` | Diagnoses a failed job and suggests `PATCH` fixes (`202` if restoring). |
| `POST /api/radiance/convert/assistant/corpus` | Generates or formats JSONL calibration prompts (`202` if restoring). |
| `GET /api/radiance/convert/publish/whoami` | Checks the configured Hugging Face token and write scope. |
| `POST /api/radiance/convert/jobs/{id}/readme` | Generates a Radiance model card `README.md`, or polishes an edited draft with an LLM (`polish: true`). |
| `POST /api/radiance/convert/jobs/{id}/publish` | Starts a background Hugging Face repo creation and LFS multipart upload (`Private` by default; `409` while an upload of the same job runs). |
| `GET /api/radiance/convert/jobs/{id}/publish/status` | Reports upload stage, active file, percent complete, and final repo URL. |
| `POST /api/radiance/convert/jobs/{id}/publish/cancel` | Cancels an in-progress Hugging Face upload (`409` when none runs). |

## Troubleshooting { #troubleshooting }

- **"Could not check this Radiance image."** Toolchest could not pull or start the image to read its plugins and recipes. The text after it is the reason from the container engine. Check the image name and that the server can reach the registry, then press **Inspect model** again.
- **"The server no longer knows this upload."** Toolchest restarted while it uploaded. Press **Publish to Hugging Face** again.
- **"A locked Radiance instance holds one of the selected GPUs."** Unlock the instance in the Server page's Radiance tab, pick free GPUs, or run a CPU-only conversion without calibration or KLD.
- **"Not enough free space on the models volume."** (Or "on the disk with the models and the data".) Conversion stages `.rad` files under `<models>/rad/.staging/` for atomic same-filesystem promotion, and 2 GiB of the disk must stay free, as for downloads. Free space on the models volume or delete unused source checkpoints.
- **"Radiance saved no calibration data."** This Radiance image cannot calibrate the architecture of your model. Turn on **Strip `calib=$CALIB`** under **Advanced** and resume the job, or choose a recipe that needs no calibration.
- **A saved calibration shows "No data".** Toolchest up to 2.79 could report a calibration as complete although Radiance had saved nothing. Delete the entry and run the calibration again. Models that were converted with it work, but they were quantized without calibration.
- **Calibration runs out of host RAM.** Open **Diagnose with LLM** on the failed job or edit the job with a smaller `calib-layers` chunk (for example `chunk=8` or explicit ranges like `0:8,8:16`).
- **"The Hugging Face token in Settings is read-only."** Create a fine-grained or write-scoped token on Hugging Face and save it in **Settings → Hugging Face token**.
- **"Converter store is read-only."** Toolchest cannot read its job list (`<data>/config/radiance_convert.json`), or a newer version of toolchest wrote it. The page shows the reason. Toolchest does not change the file until you fix it.
