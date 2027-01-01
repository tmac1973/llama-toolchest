# Add your own models

The Download Models page is the easy way to get a model, but you can also bring your own GGUF files: a model you converted or quantized yourself, a fine-tune from a friend, or files you already downloaded with another tool. There are two ways to add them, and both end up with the same files in the same place:

- **Upload Model** on the Models page sends the files from the computer your browser runs on. This is the simplest way when toolchest runs on another machine, or in a container.
- **Copy the files and scan.** Put the files in the models folder yourself, then click **Scan for Models**. On the machine that runs toolchest, this is faster than an upload.

Either way, each model needs its own folder with the right name. See [Folder layout](#folder-layout).

## Upload Model { #upload }

Click **Upload Model** at the top of the Models page.

1. Pick the files. **Choose files** takes one or more `.gguf` files. **Choose folder** takes a whole folder, such as a repository you downloaded with another tool, with its subfolders. You can also drop files or a folder on the dialog. Only `.gguf` files are sent; the dialog lists the other files it leaves out (README, config files and so on).
2. Check the **Model folder** name. When you pick or drop a folder, its name is filled in. If it does not have the `publisher--Model-Name` form, change it here; you can also type `publisher/Model-Name`. The line below the field shows the name the model will have on the Models page.
3. Check the file list. Each file shows what toolchest takes it for (model, projector or MTP head), its size and anything that stops it from being sent:
    - *skipped: part 2 of 3 is missing*: one part of a split model is neither in the upload nor on the server. The other parts of that model are not sent either.
    - *name in use*: the folder already has a different file with this name. Rename your file or pick another model folder.
    - *already there*: the same file is on the server already, so it is not sent again.
    - *continues*: an earlier upload of this file stopped part way. It goes on from where it stopped.
4. Click **Upload**. The bar shows how much is sent and how fast. Keep the page open until it says the model was added.

When every file is in, toolchest puts them in place and scans, the same as **Scan for Models**. The new model appears in the list, with its projector and MTP head already attached.

### Large models, and stopping { #upload-resume }

Files go to the server in pieces of 64 MiB. A short network error is retried. **Stop** ends the upload but keeps what has arrived. To continue later, open the dialog and pick the same files or folder again: the browser does not let a page open your files by itself, so it needs you to pick them. The dialog then shows *continues* and sends only the rest. Nothing appears in the model list until every file of the upload is complete, so the scan never sees half of a split model.

While an upload is unfinished, the dialog lists it under *Unfinished uploads*. **Discard** deletes what was sent. On disk, an unfinished file has `.upload` at the end of its name.

Before the upload starts, toolchest checks that the server has room for it. It keeps the same 2 GiB free that downloads keep, and counts the downloads that are running.

On a 1 Gbit/s network an upload runs at about 110 MB/s, so a 100 GB model takes about 15 minutes. With the [secure install](../secure.md), uploads go through the same login as the rest of the app.

## Copy the files and scan { #scan }

Put the files in the models folder in the [layout below](#folder-layout), then click **Scan for Models** at the top of the Models page. Toolchest also scans the folder each time it starts.

The scan only adds files it has not seen before. It never moves, renames or deletes anything.

### Where the models folder is { #models-folder }

It depends on how you installed toolchest.

- **Container, with a host models folder.** If you gave `setup.sh` a host path for model storage, that folder is the models folder. Its path is `LLAMA_TOOLCHEST_MODELS_DIR` in the `.env` file next to the compose files. Inside the container it is mounted at `/data/models`. Copy files into the host folder.
- **Container, without a host models folder.** The models live in the `llama-toolchest-data` volume, at `/data/models` inside the container. Use [Upload Model](#upload), or copy files in with `docker cp` (or `podman cp`):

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

Toolchest turns the folder name back into a repository name: `unsloth--Qwen3.5-27B-GGUF` becomes `unsloth/Qwen3.5-27B-GGUF`. The Models page shows the model under this name, with the part before the `/` as the publisher. This is also the layout that Download Models uses, so downloaded, uploaded and hand-copied models sit side by side.

If the folder name matches a real repository on Hugging Face, the model gets the same links as a downloaded one: ↗ opens the repository page, ⤓ lists its other files, and *Update* can compare your files with it. A folder name without `--`, such as `my-merge` above, works too. The model then has no publisher and no repository links. A folder name can have letters, digits, `.`, `_` and `-`.

Each quant file in the folder becomes its own entry on the Models page. Do not put GGUF files loose in the models folder itself. Toolchest finds them, but uses the file name as the repository name, which gives them odd names. Upload Model always uses a folder.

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

The repository name still comes from the top folder only. When you upload a folder, its subfolders are kept as they are.

### Split models { #split-models }

A model split into several files must keep llama.cpp's shard names, ending in `-00001-of-00003.gguf`, `-00002-of-00003.gguf` and so on. Keep all the parts in one folder. Toolchest adds the model once, from the first part, and counts the size of all parts. Do not join or rename the parts.

### Projectors and draft heads { #projectors-and-draft-heads }

A vision or audio projector is a GGUF with `mmproj` in its name. The scan does not list it as a model. Instead it sets it as the projector of the models in the same folder, or in the folder one level up (as in the quant subfolder example). If there are several projector files, it takes the first one it finds. You can choose another one in [Configure](model-config.md#projector-mmproj).

A separate MTP drafter head, such as the ones Unsloth ships, is not a model either. Toolchest reads the file to tell, and attaches the head to the models in the same folder, an `MTP/` subfolder, or the folder one level up.

The scan only fills these in for a model that has no projector or head set yet. It does not change one you set yourself.

### Embedding and reranking models { #embedding-and-reranking }

Put these in the same layout. Toolchest reads the GGUF to find out whether it is a chat, embedding or reranking model, and lists it in the right section of the Models page.

## Folders the scan skips { #skipped-folders }

Six folders directly inside the models folder belong to other parts of toolchest. The scan does not look in them, and Upload Model does not accept them as a model folder:

| Folder | Holds |
|---|---|
| `gen-models/` | Image, video, music, sound-effect and 3D model files ([Image, video and music](generation.md)) |
| `fork-models/` | Model sets for the [llama.cpp forks](forks.md) |
| `rad/` | [Radiance](radiance.md) models |
| `rad-plugins/` | [Plugin sets](radiance.md#plugins) for Radiance |
| `basalt/` | [Basalt](basalt.md#files) models |
| `strata/` | Strata models |

Do not put chat models there, and do not copy files into them by hand unless the matching page tells you to.

The scan also skips files that are not finished: downloads (`.part`) and uploads (`.upload`).

## After the scan { #after-the-scan }

New models appear on the Models page, already turned on, just like a finished download. Use [Autoconfigure](autoconfigure.md) or [Configure](model-config.md) to set them up. A converted draft head (EAGLE-3 or DFlash) is the exception: it starts off, because it only runs as the draft of another model.

If you delete or move a file by hand later, its entry stays and is marked *missing*. Click *Remove* to clear the entry. If you moved the file, scan again to add it from its new place.
