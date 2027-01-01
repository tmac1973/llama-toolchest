# Radiance community models — Project Overview

Issue: [#1110](https://github.com/tmac1973/llama-toolchest/issues/1110)

## Problem

toolchest keeps a hand-written list of 8 curated Radiance models, with their settings. New models come out faster than the list changes. It was last changed on 2026-12-09 and lacks Mistral 5 Nano and `qwen4-35b-a3b-iqr-v4`, two of the most downloaded models of the Radiance author. Its settings have also moved away from the publishers' own: Qwen3.8-27B has `kv-cache-dtype: i8` in the list and `fp8` on its card. Radiance Convert has a second list of this kind, with 10 source models.

Meanwhile most Radiance models come from the community: 546 Hugging Face repos from 136 publishers carry the tag `radiance`. toolchest already searches them and reads their settings from the model card, but it stops short in a few places. So the work goes there, and the lists go away.

### What the survey found

All 546 repos tagged `radiance`, on 2027-01-01, with toolchest's own card parser. 525 cards could be read.

| What | Count |
|---|---|
| Repos of StillDeadcode, the author of Radiance | 58 |
| …whose card gives settings that toolchest can read | 44 of the 46 cards that open without a login |
| Cards with settings toolchest can read, all publishers | 248 |
| …that set something for the whole instance, which **Use these** leaves out | 81 |
| …of these, the GPU headroom / a kernel order | 62 / 21 |
| Community cards that mention `radiance-ktq` or a plugin folder (works since #1076) | about 64 of 478 |
| Community cards that name an image other than the stock one | 33, of which toolchest finds 14 |
| …an image that others can pull / only the author's own build | 21 / 12 |
| Community cards that only point to source code or a patch | about 23 |

[testdata/survey.json](testdata/survey.json) lists each repo with a GPU headroom, a kernel order or an image on its card: the repo's revision, and what toolchest must find there.

- **The search is too small.** One search reads 500 repos. The newest-first view misses the 46 oldest repos, and 26 of those are StillDeadcode's.
- **"It may not load" is wrong.** The search puts this note on every repo last changed before Radiance 2.0 (2026-11-14). That is 49 of the 58 StillDeadcode repos. Radiance decides by the version number in the file's header, and it reads only version 2. The headers of 75 repos with the note could be read, and all 75 have version 2.
- **Only the curated list sets a kernel order for the user.** GLM-5.3-Flash gets `server.kernels` and a longer `load-timeout` from it. The Instance YAML refuses `server`; `RADIANCE_KERNELS` in the Environment works, but nothing on the page says so.
- **Two settings exclude each other.** toolchest writes `memory.gpu-headroom-mib: 160` for every instance. Radiance refuses a config that also has `memory.gpu-memory-mib`, so an Instance YAML cannot use that key at all.

## Goals

- The Radiance models card opens with StillDeadcode's models, all of them, newest first. One click shows all publishers, or only one of them.
- A note about a file's format comes from its header, never from a date.
- **Use these** also applies a card's instance settings: the GPU headroom, the scheduler settings, the kernel order and the plugin options. It never changes a value that the user has set.
- The curated Radiance list is gone. Existing instances keep running, with the same config.
- The list of source models in Radiance Convert is gone. The wizard still recommends the tested recipe for the models it knows.
- The user sees that a model needs its own Radiance image before the download, and can put that image in the dialog with one button.
- With that image in the dialog, **Use these** also applies the settings that only the fork knows, such as `place-shadow-slots`.
- toolchest tells the user when the tag of such an image has a new build, and **Update** and **Roll back** work for it.

## Non-goals

- No building of Radiance from source, and no patches. That runs code from strangers, for about 35 models. The model card stays one click away.
- No list of newer tags for images other than the stock one. Their tags have no common order (`sha-246847f`, `v3.0.0`, `latest`).
- No environment variables from model cards. Apart from `RADIANCE_HOME`, which plugin sets replace, only about 5 cards name one. `RADIANCE_KERNELS` is read, but as the kernel order that it is.
- No choice between several settings blocks in one card. 7 community cards have blocks for different `tp` values; toolchest takes the first that fits the file, as today.
- No change to the curated llama.cpp forks, the Basalt and Strata models, or the sets for image and video.
- No login for private registries.

## Users & primary flow

The user is an admin with one or more AMD GPUs.

1. On **Models → Download Models**, the Radiance card opens with StillDeadcode's newest models. The user downloads one.
2. On the **Server** page, the user adds an instance, presses **Add model** and picks the file. The line under the file shows the publisher's settings. **Use these** fills in the row and adds the missing instance settings to the Instance YAML. A line names each setting where the user's own value differs from the card's.
3. Later the user chooses **All publishers** and finds Pearcenator's DeepSeek model. A click on "Pearcenator" shows only that publisher's repos. **Files** says: "The model card runs this model with the image `ghcr.io/pearcenator/radiance-tp4-lab:latest`."
4. In the instance dialog, **Use this image** puts that name under **Image**. The line beside it says that the image is code from a third party. **Use these** now also applies the fork's own settings. The user saves; toolchest pulls the image and checks the config with it.
5. A week later the row says **new build of latest**. **Update** gets it, checks the config with it, and restarts the instance. **Roll back** returns to the build from before.

## Constraints

- **Existing instances.** `<data>/config/radiance.json` stores the curated model's ID in a model entry (`starter`). A GLM-5.3-Flash instance gets part of its config from the list. After the update its config file must have the same bytes, or toolchest removes the running container at its next start (`adoptMismatch`).
- **Instance YAML is text with the user's comments.** Adding a setting must keep them.
- **Radiance's rules.** `gpu-headroom-mib` and `gpu-memory-mib` exclude each other. `server.kernels` loads only the libraries it names, so a list can leave out those of a plugin set. Radiance does not reload a change of `server` or of `scheduler.keepalive`: these need a restart. `RADIANCE_KERNELS` counts only when the config has no list.
- **Cards come from strangers.** Only keys on a fixed list are copied. An image name from a card is never pulled or stored until the user presses a button and saves.
- **Security.** A third-party image runs native code with access to the GPUs, the instance's API key and the models folder (read-only). The dialog and the docs must say this.
- **Registries.** A public registry gives a token without a login, and may limit requests or be offline. Instances must start, save and stop without it.
- **Engines.** Docker and Podman. Podman refuses a reference with both a tag and a digest, so a build is named as `name@sha256:…`.
- **Shared code.** Basalt and Strata use the same tag search and the same instance store.
- **Repository rules.** Branches off `origin/main`, one pull request per phase, Conventional Commits with no attribution, docs in the same pull request as the change, short text on the Help page.

## Success criteria

- The card's first view lists all 58 StillDeadcode repos. None of them has a format note unless the header of a file has another version than 2.
- A click on a publisher's name lists that publisher's repos, also those that are not among the newest 500.
- On the survey's cards, **Use these** applies the GPU headroom for all 62 cards that set it, and the kernel order for all 21.
- With `load-timeout: 3600s` in the Instance YAML and `1800s` on the card, the Instance YAML keeps `3600s`, and the dialog shows both values.
- An Instance YAML with `memory.gpu-memory-mib` passes `radiance --check`.
- `grep -ri curated internal/radiance` finds nothing but the migration. A GLM-5.3-Flash instance from before the update has the same config file, byte for byte, and its running container is kept.
- Converting `Qwen/Qwen3.5-9B` still recommends `matilda-quokka-1-40b-iq8r.recipe`.
- toolchest finds the image on all 33 cards of the survey that name one. It offers the 21 that can be pulled, and says of the other 12 that the image is the author's own build.
- An instance on a tag that moved shows the new build. After **Update** and **Roll back** it runs the build from before, also when a second instance uses the same tag.
- With every registry out of reach, the Server page loads as fast as before, and no instance changes.
- `go vet`, `go test ./...` and `make js-test` pass in CI.

## Phases

1. [Publisher filter](phase-01-publisher-filter.md): StillDeadcode first, every publisher one click away, and the format note from the header.
2. [Instance settings from the card](phase-02-instance-settings.md): **Use these** fills in the Instance YAML too.
3. [Remove the curated list](phase-03-remove-curated-list.md), with a migration for GLM-5.3-Flash instances.
4. [Remove the Convert list](phase-04-remove-convert-list.md), but keep the recipe names.
5. [Images from the card](phase-05-images-from-cards.md): show them before the download, and **Use this image**.
6. [New builds of other images](phase-06-new-builds.md): find them, Update and Roll back.
7. [Field test](phase-07-field-test.md).

One pull request per phase.

## Decisions

Answered by the user on 2027-01-01:

- **The first view of the Radiance models card** → StillDeadcode's models.
- **The publisher filter** → a list with StillDeadcode and All publishers, and a click on a publisher's name in the results.
- **An image that a card names** → show it before the download, and offer it with its own button in the dialog. It is not part of **Use these**.
- **Settings that only a fork knows** → **Use these** applies them when the instance's image is the one from the card, with any tag. With another image they stay out, as today.
- **Updates of other images** → find a new build of the same tag. No list of newer tags.
- **A card's instance setting that differs from the user's** → keep the user's value and show the difference.
- **Settings that depend on the author's machine** → leave them out and list them with the reason. **Use these** copies the GPU headroom, the scheduler settings, the kernel order and the plugin options.
- **The source models in Radiance Convert** → remove the list, keep the table of models and tested recipes.

Settled by the survey, or by how toolchest and Radiance already work:

- **What replaces the curated settings** → the settings on the model's card. No other source is added.
- **Where a kernel order goes** → `server: kernels:` in the Instance YAML. It is the one key of `server` that the Instance YAML may set. The migration uses it too, so a GLM instance keeps the same config file.
- **The API's `curated` and `starter` fields** → a download request with one of them answers 404 with a text that says to use `repo` and `file`. The fields leave the answers.
- **A build of another image** → the instance stores the digest next to the image name. So an update of one instance does not move the tag under another one, and Roll back can name the old build.
- **The `tp` of a card that is higher than the number of GPUs** → **Use these** already lowers it to the GPUs there are. The line then says whether the file's size fits on them.
