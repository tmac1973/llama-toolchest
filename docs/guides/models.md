# Models

Downloaded GGUFs, grouped by publisher and base model.

## Scan for Models { #scan-for-models }

Adds GGUF files that you copied into the models folder yourself. The scan also runs when toolchest starts. See [Copy the files and scan](custom-models.md#scan) for where to put the files and how to name the folders.

## Upload Model { #upload-model }

Sends GGUF files or a whole model folder from the computer your browser runs on to the models folder, then scans. Large files resume after a break. See [Upload Model](custom-models.md#upload).

## Filter, Collapse / Expand All { #filter-collapse-expand-all }

Search by org, name, quant or architecture.

## On switch { #on-switch }

Enable or disable the model.

## default badge { #default-badge }

Marks the model that requests to the default model name go to right now. It moves when you change the pin, or, with no pin, when another loaded model answers a chat request. See [Default model](settings.md#default-model).

## Configure { #configure }

Per-model settings and saved profiles (see [Model config](model-config.md)).

## Autoconfigure, Autotune { #autoconfigure-autotune }

See [below](autoconfigure.md).

## ↻ and ⊘ { #restart-markers }

Changes waiting for a server restart. Click to restart; it asks first, since a restart stops running requests.

## VRAM Est. { #vram-est }

*Base* is the weights; *peak* adds the full KV cache at the configured context.

## Downloads card { #downloads-card }

One row per download: *Pause*, *Resume* or *Discard* (deletes the partial files). Interrupted downloads come back paused after a restart. A failed download shows its error until you click *Dismiss*, start it again or discard it. A file that ends at a size other than the one expected is a failure too: toolchest deletes it. The error also goes to the log, and `GET /api/hf/downloads` lists the download with `"status": "failed"` and its `error` until it is dismissed (`DELETE /api/hf/download/{id}`). A restart forgets failed downloads.

## `incomplete`, orphan { #incomplete-orphan }

An unfinished download, or a GGUF missing from disk. Neither can be enabled.

## ↗ and ⤓ { #repo-links }

Next to the name of a chat model, ↗ opens its repository page on HuggingFace or ModelScope. ⤓ opens the Download page with the file list of that repository, so you can get another quant or the mmproj file without a search. Embedding and reranking models, and models found on disk without a repository, do not show ⤓.

## Update { #update }

Compares the model files with its repository on HuggingFace or ModelScope, for a publisher that uploads a fixed version under the same name. It compares SHA-256 checksums and lists the changed files: the model, its shards, and its projector and MTP head when they are in the same repository. Nothing downloads until you confirm, and then only the changed files. A file from before this check has no checksum, so toolchest reads it once: about a minute per 20 GB. A new file replaces the old one only when it is complete and its checksum matches. A loaded model keeps the old files until the server restarts (↻). To continue a paused update, click Update again.

## Remove { #remove }

*Keep Files* or *Delete Files*.
