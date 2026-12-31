# Radiance plugin sets (issue #1076) — Project Overview

## Problem

Radiance loads architectures, kernels and quantizers from `.so` plugins. More and more models need plugins that the stock image does not have. In a survey of the 300 most downloaded Hugging Face repos tagged `radiance` (2026-12-31), 23 had files in the KTQ or EXL3 formats, which the stock image cannot load. Most of them need [radiance-ktq](https://git.stilldeadco.de/ktquant/radiance-ktq), a set of 24 plugins for RDNA4 cards.

llama-toolchest knows nothing about plugins. It downloads such a model and offers the publisher's settings, and then the model does not start. The status shows "startup stopped: not found"; the line that names the missing plugin is only in the log. A user who gets past that by hand meets the next problem at the next image update, because a plugin set fits exactly one Radiance release.

### What the hand test found

asmodean, two R9700s, toolchest 2.80.0, 2026-12-31. Model: NemoChonk Nano 95B, KTQ `m357` (51.5 GB), `tp: 2`, 1M context. Plugin set: `radiance-ktq-2.14.0-r0.7.19`, unpacked by hand under the models folder, with `RADIANCE_HOME` in the instance's Environment.

| Case | Result |
|---|---|
| Radiance 2.14.0 with the set | Works: loaded in 26 s; chat, tool call, picture and a 55,602-token prompt were correct through toolchest's API. |
| Image changed to 2.13.0, model entry has `plugin-options` | The save is refused with the reason, and the running instance stays up. |
| Image changed to 2.13.0, no `plugin-options` | `radiance --check` passes, the instance restarts and fails. |
| 2.14.0 without the set | The start fails. |

- **`radiance --check` is not enough.** It opens the plugins only when a model entry has `plugin-options`.
- **`rad-info --plugins` is exact.** It loads the plugins as the engine does. It prints which (architecture, quantization) pairs they serve, or refuses with the plugin's name and exit code 1. It needs no GPU and takes about half a second.
- **A `.rad` file says what it needs.** Its header names the architecture and the quantization, for example `mistrallarge5` at `ktq`. Radiance picks the plugin from that pair. Two small range requests read it from Hugging Face before a download.
- **A set can hide a stock plugin.** radiance-ktq brings its own `hyv4flash.so`, which takes the place of the stock one, and its kernel libraries come before `libr4d`. So a set belongs to an instance, never to all of them.
- **The image knows its version.** The label `org.opencontainers.image.version` says `2.14.0`, whatever the tag is.
- **Two small bugs in toolchest.** The failure message keeps only the last 20 log lines, which are Radiance's hardware report, so the reason is lost. Deleting an instance that failed leaves its stopped container behind.

## Goals

- A failed start shows Radiance's own error lines, and deleting an instance always removes its container.
- toolchest refuses a save when no plugin in the image, or in the instance's plugin set, can load one of the models. The message names the model and what it needs. A running instance keeps running.
- Each instance can use one plugin set, chosen in its dialog.
- toolchest downloads radiance-ktq on request: the build that fits the instance's Radiance version, with its SHA-256 checked.
- **Update** moves the image and the set together. **Roll back** restores both.
- A newer radiance-ktq build for the same Radiance version shows on the instance's row, with its own **Update** button.
- The user sees that a model needs plugins before downloading it.
- Any other plugin set works when the user unpacks it by hand into `<models>/rad-plugins/<name>/`.

## Non-goals

- No automatic downloads, updates or deletions of plugin sets.
- No more than one set per instance. Two plugins that must work together go into one folder.
- No downloads of plugin sets other than radiance-ktq.
- No plugin sets in Radiance Convert, so no conversion to KTQ. That is a separate issue.
- No kernel order field, which the issue proposed as item 4. The hand test worked without one, and `RADIANCE_KERNELS` in the instance's Environment already does the job.
- No building of plugins from source, and no extra programs that a set ships.
- No settings from radiance-ktq's own model catalogue. toolchest already reads the same settings from the model cards.

## Users & primary flow

The user is an admin with one or more RDNA4 cards who finds a KTQ model on Hugging Face.

1. On **Models → Download Models**, the search result for the model says **needs radiance-ktq**. The user downloads one of its files.
2. On the **Server** page, the user adds a Radiance instance and picks the file. The dialog says that the image has no plugin for `mistrallarge5` at `ktq`, and that radiance-ktq has one for Radiance 2.14.0.
3. The user presses **Download**. The dialog shows the progress, then selects the set.
4. The user presses **Use these** for the publisher's settings, and saves. toolchest checks the plugins and the config, and the instance starts.
5. Some days later the row says **plugin update: r0.7.20**. The user presses **Update**. toolchest downloads the build, checks it, and restarts the instance on it.
6. When Radiance 2.15.0 comes out, the row offers it once radiance-ktq has a build for it. **Update** then moves both. **Roll back** returns to 2.14.0 with the old set.

## Constraints

- **One set, one release.** Radiance compares the plugin interface version and the struct layout, and refuses a plugin when either differs. 2.13.0 has version 53, 2.14.0 has version 54.
- **Cards.** radiance-ktq is built for `gfx1201`, `gfx1200` and `gfx12-generic`. RDNA3 machines get no offer.
- **Publisher's site.** Releases come from a Forgejo server, `git.stilldeadco.de`. Each release has a `plugin-manifest.json` (Radiance version, GPU targets, file name, size, SHA-256). The API has no key and may be offline; toolchest must work without it.
- **Size.** A build is about 156 MB to download and 460 MB on disk.
- **Container.** The Radiance image runs as user 65532, so the plugin files must be readable by everyone. The models folder is already mounted read-only at the same path in every Radiance container, so a set in it needs no new mount.
- **Existing workaround.** An instance that sets `RADIANCE_HOME` in its Environment must keep working.
- **Curated models with a kernel list.** GLM-5.3-Flash sets `server.kernels`. Radiance then loads only the kernel libraries on that list, and a set's kernels are not on it.
- **Security.** Plugins are native code from third parties. They run in the Radiance container, with access to the GPUs, the instance's API key and the models folder (read-only). The checksum comes from the same site as the file, so it finds a damaged download, not a dishonest publisher. The dialog and the docs must say this.
- **Repository rules.** Branches off `origin/main`, Conventional Commits with no attribution, docs in the same pull request as the change.

## Success criteria

- A start that fails because no plugin fits shows "no architecture plugin claims 'mistrallarge5' at quantisation 'ktq'" in the instance's status.
- After an instance that failed is deleted, `podman ps -a` lists no container for it.
- Saving a KTQ model on a stock image is refused, and the message names the model, the pair it needs and radiance-ktq.
- Saving an instance with a set built for another Radiance release is refused, with or without `plugin-options`, and a running instance stays up.
- From an empty machine, a KTQ model runs with no terminal: download the model, add an instance, press **Download** for the set, save, start.
- **Update** from Radiance 2.13.0 to 2.14.0 on an instance with radiance-ktq moves both and the model answers. **Roll back** returns to 2.13.0 with the old set, and the model answers.
- A download with a wrong SHA-256 leaves no plugin set behind.
- A set that an instance uses, now or for **Roll back**, cannot be deleted.
- An instance without a set and without `RADIANCE_HOME` gets the same container as before, so a toolchest update restarts nothing.
- With `git.stilldeadco.de` out of reach, instances start, save and stop as usual.
- `go vet`, `go test ./...` and `make js-test` pass in CI.

## Phases

1. [Failure reason and clean-up](phase-01-failure-reason-and-cleanup.md): two small bugs from the hand test.
2. [Plugin check](phase-02-plugin-check.md): a save is refused when no plugin can load a model.
3. [Sets per instance](phase-03-sets-per-instance.md): choose a set, Roll back, the list on the Models page.
4. [Download radiance-ktq](phase-04-download-radiance-ktq.md) from the dialog.
5. [Updates](phase-05-updates.md): the image and the set together, and new builds.
6. [Say what a model needs](phase-06-say-what-a-model-needs.md) before its download.
7. [Field test](phase-07-field-test.md): asmodean and the local workstation.

One pull request per phase.

## Decisions

Answered by the user on 2026-12-31:

- **Download** → the first version downloads radiance-ktq, on a button.
- **Sets per instance** → one.
- **Update with a set** → image and set move together. Without a build for the new release there is no update, and the row says why. Roll back restores both.
- **New builds for the same Radiance release** → the row shows them. Nothing changes until the user presses **Update**.
- **A model that no plugin can load** → the save is refused.
- **Old builds** → the user deletes them on the Models page. toolchest never deletes a set by itself.
- **Radiance Convert** → not part of this plan.

Settled by the hand test, or by how toolchest already works:

- **Folder** → `<models>/rad-plugins/<name>/`, with `kernels/`, `architectures/` or `quantizers/` inside, as the issue proposes. A downloaded build is named `radiance-ktq-<Radiance version>-<build>`, for example `radiance-ktq-2.14.0-r0.7.19`. The name is the only record of the version, so a build that the user unpacks under that name counts as radiance-ktq too.
- **Search path** → toolchest sets `RADIANCE_HOME` to the set first and the image's own folder after it. A save with both a set and a hand-written `RADIANCE_HOME` is refused.
- **Check** → `rad-info --plugins` in the instance's image with the instance's search path, compared with the pair in each `.rad` header. Radiance matches the pair exactly for a `.rad` file, with one exception: `fp8_e4m3` can also go to another plugin of the same architecture, and the table does not show that. So the check leaves out `fp8_e4m3` files, checkpoint folders and files whose header it cannot read. It never guesses.
- **A model that only its card links to plugins** → a note, never a refusal. Some files carry a pair that the stock image claims although they need the set.
- **A set together with a curated kernel list** → the save is refused, with the advice to use two instances.
- **Which release to offer** → the newest Radiance release that radiance-ktq has a build for. The row also names a newer release that has no build yet.
- **Labels in the search list** → from the repo's name (`ktq`, `exl3`), which matched all 23 such repos in the survey. The file list of a repo uses the exact header.
