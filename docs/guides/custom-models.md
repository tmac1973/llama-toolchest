# Add your own models

The Download Models page is the easy way to get a model, but you can also bring your own GGUF files: a model you converted or quantized yourself, a fine-tune from a friend, or files you already downloaded with another tool. Put them in the models folder in the layout below, then click **Scan for Models** at the top of the Models page. Toolchest also scans the folder each time it starts.

The scan only adds files it has not seen before. It never moves, renames or deletes anything.

## Where the models folder is { #models-folder }

It depends on how you installed toolchest.

- **Container, with a host models folder.** If you gave `setup.sh` a host path for model storage, that folder is the models folder. Its path is `LLAMA_TOOLCHEST_MODELS_DIR` in the `.env` file next to the compose files. Inside the container it is mounted at `/data/models`. Copy files into the host folder.
- **Container, without a host models folder.** The models live in the `llama-toolchest-data` volume, at `/data/models` inside the container. Copy files in with `docker cp` (or `podman cp`):

    ```bash
    docker cp ./my-org--My-Model-GGUF llama-toolchest:/data/models/
    ```

    To make this easier later, run `setup.sh` again and give it a host path for model storage.

- **Host install.** The folder set under [Settings → Models directory](settings.md#models-directory). The default is `<data dir>/models`.

A container can only see folders that are mounted into it. A symbolic link that points outside the models folder does not work there, so copy or move the files instead.

## Folder layout { #folder-layout }

Give each model its own folder directly inside the models folder. Name the folder after the model's repository, with `--` in place of the `/`:

```text
models/
├── unsloth--Qwen3.5-27B-GGUF/
│   ├── Qwen3.5-27B-Q4_K_M.gguf
│   ├── Qwen3.5-27B-Q6_K.gguf
│   └── mmproj-F16.gguf
├── my-lab--Llama-Finetune-GGUF/
│   └── Llama-Finetune-Q5_K_M.gguf
└── my-merge/
    └── my-merge-Q8_0.gguf
```

Toolchest turns the folder name back into a repository name: `unsloth--Qwen3.5-27B-GGUF` becomes `unsloth/Qwen3.5-27B-GGUF`. The Models page groups models by this name, with the part before the `/` as the publisher. This is also the layout that Download Models uses, so downloaded and hand-copied models sit side by side.

If the folder name matches a real repository on Hugging Face, the model gets the same links as a downloaded one: ↗ opens the repository page, ⤓ lists its other files, and *Update* can compare your files with it. A folder name without `--`, such as `my-merge` above, works too. The model then has no publisher and no repository links.

Each quant file in the folder becomes its own entry on the Models page. Do not put GGUF files loose in the models folder itself. Toolchest finds them, but uses the file name as the repository name, which gives them odd names.

### Quant subfolders { #quant-subfolders }

Some repositories keep each quant in a subfolder. That works:

```text
models/
└── unsloth--Big-Model-GGUF/
    ├── mmproj-F16.gguf
    ├── Q4_K_M/
    │   ├── Big-Model-Q4_K_M-00001-of-00003.gguf
    │   ├── Big-Model-Q4_K_M-00002-of-00003.gguf
    │   └── Big-Model-Q4_K_M-00003-of-00003.gguf
    └── MTP/
        └── Big-Model-MTP-Q8_0.gguf
```

The repository name still comes from the top folder only.

### Split models { #split-models }

A model split into several files must keep llama.cpp's shard names, ending in `-00001-of-00003.gguf`, `-00002-of-00003.gguf` and so on. Keep all the parts in one folder. Toolchest adds the model once, from the first part, and counts the size of all parts. Do not join or rename the parts.

### Projectors and draft heads { #projectors-and-draft-heads }

A vision or audio projector is a GGUF with `mmproj` in its name. The scan does not list it as a model. Instead it sets it as the projector of the models in the same folder, or in the folder one level up (as in the quant subfolder example). If there are several projector files, it takes the first one it finds. You can choose another one in [Configure](model-config.md#projector-mmproj).

A separate MTP drafter head, such as the ones Unsloth ships, is not a model either. Toolchest reads the file to tell, and attaches the head to the models in the same folder, an `MTP/` subfolder, or the folder one level up.

The scan only fills these in for a model that has no projector or head set yet. It does not change one you set yourself.

### Embedding and reranking models { #embedding-and-reranking }

Put these in the same layout. Toolchest reads the GGUF to find out whether it is a chat, embedding or reranking model, and lists it in the right section of the Models page.

## Folders the scan skips { #skipped-folders }

Three folders directly inside the models folder belong to other parts of toolchest, and the scan does not look in them:

| Folder | Holds |
|---|---|
| `gen-models/` | Image, video and music model files ([Image, video and music](generation.md)) |
| `fork-models/` | Model sets for the [llama.cpp forks](forks.md) |
| `rad/` | [Radiance](radiance.md) models |

Do not put chat models there, and do not copy files into them by hand unless the matching page tells you to.

The scan also skips files that end in `.part`, which are downloads that are not finished.

## After the scan { #after-the-scan }

New models appear on the Models page, already turned on, just like a finished download. Use [Autoconfigure](autoconfigure.md) or [Configure](model-config.md) to set them up. A converted draft head (EAGLE-3 or DFlash) is the exception: it starts off, because it only runs as the draft of another model.

If you delete or move a file by hand later, its entry stays and is marked *orphan*. Use *Remove* → *Keep Files* to clear the entry. If you moved the file, scan again to add it from its new place.
