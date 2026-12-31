# Models

The two buttons at the top add GGUF models to the llama.cpp tab. The GPU Allocation Map and the Downloads card cover every engine. Below them, each engine has a tab.

## Engine tabs { #engine-tabs }

The tabs are the same as on the [Server page](server.md#engine-tabs), and the open tab is in the page address too, for example `/models#generation`. Each tab's count is how many models, model sets or, for Strata, files it holds.

- **llama.cpp** is always there: the downloaded GGUFs, sorted by model name and quant, then the embedding, reranking and helper models. The rest of this page describes this tab.
- **Generation** holds the [generation model sets](generation.md), each with its *New instance* button.
- **Radiance** holds the [Radiance models](radiance.md#models).
- **Basalt** holds the [Basalt models](basalt.md#on-disk).
- **Strata** holds the [files for Strata](strata.md#on-disk) and the files that Strata made from them.
- Each [fork](forks.md) with a model set on disk or an instance has a tab with its downloaded sets and their *Delete* buttons. A part-downloaded set is there too. To download a set, use *Get … models*: it opens the [fork model sets](download-models.md) on Download Models.
- **Endpoints** lists the model names routed to each [external endpoint](endpoints.md).

## Scan for Models { #scan-for-models }

Adds GGUF files that you copied into the models folder yourself. The scan also runs when toolchest starts. See [Copy the files and scan](custom-models.md#scan) for where to put the files and how to name the folders.

## Upload Model { #upload-model }

Sends GGUF files or a whole model folder from the computer your browser runs on to the models folder, then scans. Large files resume after a break. See [Upload Model](custom-models.md#upload).

## Filter { #filter-collapse-expand-all }

Search the chat models by org, name, quant or architecture.

## On switch { #on-switch }

Enable or disable the model.

## default badge { #default-badge }

Marks the model that requests to the default model name go to right now. It moves when you change the pin, or, with no pin, when another loaded model answers a chat request. See [Default model](settings.md#default-model).

## Configure { #configure }

Per-model settings and saved profiles (see [Model config](model-config.md)).

## Autoconfigure, Autotune { #autoconfigure-autotune }

See [Autoconfigure and Autotune](autoconfigure.md).

## ↻ and ⊘ { #restart-markers }

Changes waiting for a server restart. Click to restart; it asks first, since a restart stops running requests.

## VRAM Est. { #vram-est }

The estimated VRAM at the configured context. It includes the full KV cache, because llama.cpp allocates all of it when the model loads.

## Downloads card { #downloads-card }

One row per download: *Pause*, *Resume* or *Discard* (deletes the partial files). A split model is one download: a request for any of its shards downloads every shard, under the ID of the first one. A failed download shows its error until you click *Dismiss*, start it again or discard it. A file that ends at a size other than the one expected is a failure too: toolchest deletes it. The error also goes to the log, and `GET /api/hf/downloads` lists the download with `"status": "failed"` and its `error` until it is dismissed (`DELETE /api/hf/download/{id}`). A restart forgets failed downloads.

### After a restart { #downloads-restart }

A download that was running when toolchest stopped (an update, a container restart, a reboot) starts again by itself a few seconds after toolchest starts, from the data already on disk. This covers every kind of download: models from search and the curated tabs, projectors, model updates, generation sets, fork sets, and the models for Radiance, Basalt and Strata. A set checks which of its files are already in place and downloads only the rest. The log has a line for each download that starts again.

A paused download stays paused. If a download fails when it starts again, for example because the repository is now gated or gone, it shows in the Downloads card with its error, and toolchest does not try it again. The same happens when the feature it belongs to is now off in Settings. Toolchest keeps the list of running downloads in `downloads-running.json` in the data folder.

## `incomplete`, `missing` { #incomplete-orphan }

An unfinished download, or a GGUF missing from disk. Neither can be enabled.

## ↗ and ⤓ { #repo-links }

Next to the name of a chat model, ↗ opens its repository page on HuggingFace or ModelScope. ⤓ opens the Download page with the file list of that repository, so you can get another quant or the mmproj file without a search. Embedding and reranking models, and models found on disk without a repository, do not show ⤓.

## Update { #update }

Compares the model files with its repository on HuggingFace or ModelScope, for a publisher that uploads a fixed version under the same name. It compares SHA-256 checksums and lists the changed files: the model, its shards, and its projector and MTP head when they are in the same repository. Nothing downloads until you confirm, and then only the changed files. A file from before this check has no checksum, so toolchest reads it once: about a minute per 20 GB. A new file replaces the old one only when it is complete and its checksum matches. A loaded model keeps the old files until the server restarts (↻). To continue a paused update, click Update again. Radiance models have their own Update button: see [Update a downloaded model](radiance.md#model-update).

## Remove { #remove }

*Keep Files* or *Delete Files*.
