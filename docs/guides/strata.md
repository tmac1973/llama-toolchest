# Strata (experimental)

[Strata](https://github.com/Niko1221/Strata) is an inference server that runs a chosen set of models, from GGUF files or from its own `.strata` format, with code written for each kind of GPU. It is the fast engine for RTX 40 cards, and it runs on other NVIDIA and AMD cards too. On an RTX 4090 it wrote about 1.5 times as fast as llama.cpp with the same Qwen4-35B-A3B file.

llama-toolchest runs Strata's own published images, in containers without internet access, next to the router and the generation backends. You manage these [instances](#instances) on the Server page. They use the [model files](#files) that are already on your disk.

## What you need { #needs }

- **A GPU that Strata's images support.** See [the list below](#gpus).
- **Docker 25 or newer, or Podman 5.4 or newer**, for an NVIDIA GPU. Older versions cannot give one to a container that toolchest starts. The NVIDIA Container Toolkit must be there too, with its CDI file: `nvidia-ctk cdi list` shows the GPUs that containers can use.
- **Docker 26 or newer, if toolchest itself runs in a Docker container.** This holds for AMD and NVIDIA GPUs.
- **Access to that container engine.** It is the same access Radiance, ACE Music and Basalt use. Allow it when `setup.sh` asks, or run `./setup.sh install --radiance-socket`. [Access to the container engine](radiance.md#engine-access) has the details, and says what this access allows.
- **On a host install**, Podman, or Docker Engine on the same machine. Rootless Docker and Docker Desktop do not work. See [Host installs](#host-install).
- **Enough RAM.** Strata keeps the experts of a mixture-of-experts model in RAM as well as on the GPU. On our test machine, Qwen4-35B-A3B with 36 GB of files took about 36 GiB of RAM. Compact with an RTX 5080 took about 12 GiB. Strata also keeps past conversations there, up to 32,000 MiB on that machine, which has 126 GiB.
- **Disk space** for the image and for [prepared files](#prepared). The image is a download of about 4 GB for NVIDIA cards and 2 to 3 GB for AMD cards, and takes more than that on the disk.

Then turn Strata on in [Settings](settings.md#strata). The switch shows only on a machine with a GPU that can run it.

### GPUs { #gpus }

An instance uses one whole GPU, or [several](#several-gpus) for a model that is too large for one. Other GPUs in the same machine do not matter.

| GPU | Tested with toolchest |
| --- | --- |
| NVIDIA RTX 20, 30, 40 and 50 series, with driver 580 or newer | On an RTX 5080, on a rented RTX 4090, and on one to three RTX A4000 |
| AMD RX 9000 series, Radeon AI PRO R9700 | On an R9700 |
| AMD RX 7000 series | Not yet |

Toolchest picks the image for the GPU that you choose. If you run Strata on a card that is not tested, please [tell us](https://github.com/tmac1973/llama-toolchest/issues/1046) how it went.

These are tokens per second for Qwen4-35B-A3B, one request at a time. The first two GPUs ran the same GGUF file on both engines. Compact is a format of Strata's own, which llama.cpp cannot read:

| GPU, build | Engine | Prose | Code | Reading a prompt of 38K |
| --- | --- | --- | --- | --- |
| RTX 4090, UD-IQ4_XS | Strata 0.2.44 | 255 | 375 | 10,340 |
| | llama.cpp | 172 | 252 | 8,800 |
| R9700, UD-Q4_K_XL | Strata 0.2.44 | 122 | 170 | 8,260 |
| | llama.cpp | 80 | 129 | 3,290 |
| RTX 5080, Compact | Strata 0.2.44 | 169 | 178 | 8,670 |

llama.cpp is the standard build here, with its draft model on and the KV cache in `q8_0`.

All the [tested builds](#files) on the R9700, with a context of 128K. The last column is the memory of the card in use:

| Build | Prose | Code | Reading a prompt of 100K | VRAM |
| --- | ---: | ---: | ---: | ---: |
| Qwen4-35B-A3B Ultra | 85 | 145 | 5,090 | 31.1 GiB |
| Qwen4-35B-A3B UD-Q4_K_XL | 132 | 184 | 7,360 | 28.6 GiB |
| Qwen4-35B-A3B UD-IQ4_XS | 139 | 202 | 7,470 | 23.7 GiB |
| Qwen4-35B-A3B Balanced | 98 | 164 | 5,110 | 29.0 GiB |
| Qwen4-35B-A3B Compact | 105 | 176 | 6,620 | 21.7 GiB |
| Muse Glimmer 1.5 30B GSQ-RCO-IQ3_S | 47 | 138 | 850 | 22.2 GiB |

Two of the builds for 24 GB on a rented RTX 4090, with a context of 256K. That card had more memory, and we limited it to 24 GB:

| Build | Prose | Code | Reading a prompt of 100K | Of 230K | VRAM |
| --- | ---: | ---: | ---: | ---: | ---: |
| Qwen4-35B-A3B UD-IQ4_XS | 286 | 450 | 9,900 | 8,940 | 23.1 GiB |
| Muse Glimmer 1.5 30B GSQ-RCO-IQ3_S | 85 | 277 | 3,550 | 2,840 | 22.6 GiB |

On a smaller card, Strata keeps a part of a Qwen4 model in RAM, so these builds also run with less VRAM than here. The processor then counts too. Balanced leaves about a fifth of its experts in RAM on a 24 GB card. For prose, it wrote 174 tokens per second on a rented machine with a recent Threadripper, and between 22 and 102 on one with an older EPYC. UD-IQ4_XS fits on the card completely, so it is the better choice there. Muse Glimmer always thinks before it answers.

On RX 9000 cards, versions of Strata before 0.2.45 have a fault: a long prompt for Qwen4 can stop the engine, which then has to load the model again. Toolchest avoids it by setting `STRATA_R9700_Q4_PF_SEL_H16=0` for these versions. That makes reading a prompt about 9% slower, and writing is as fast as before. If you set the variable yourself, under **More** in the instance's dialog, toolchest leaves yours alone.

### No internet access { #network }

Run by hand, Strata downloads engines, models and updates by itself. Under toolchest it cannot. Its containers are on a network of their own, `llama-toolchest-isolated`, which has no way out. That is true while Strata looks at your files, while it prepares a model and while it serves. Toolchest reaches the containers through that network, and it is toolchest that downloads things:

- the image, from GitHub's registry `ghcr.io`, when you ask for it, update an instance or save one that needs it;
- the list of published versions, from the same place;
- [model files](#files), from Hugging Face, when you ask for them.

Toolchest itself does have internet access, and its container is on the same network. So the connection works in one direction only: toolchest calls the Strata containers, and drops every call that comes from them. They cannot use its pages or its API.

A container also gets no more rights than it needs. It cannot change the image's files or your models: it can read the models folder, but write only to the folders of its own instance.

Two gaps remain. The first is **llama.cpp**: its server runs in toolchest's container and answers on every network there, on port 8080, and so do [fork instances](forks.md) and generation backends on their own ports. While one of them runs, a Strata container could send it a chat, and a model that reads images can be asked to get a picture from a web address. Strata has no reason to do this. If you want to be sure, stop llama.cpp while you use Strata.

The second is **Docker older than 28**. There, the containers can also reach programs on the host that listen on all of its addresses. Docker 28 and newer, and rootless Podman, close this. A network that an older Docker made stays as it was after you update Docker, and toolchest's log then has a warning. Make the network again:

```sh
./setup.sh down
docker network rm llama-toolchest-isolated
./setup.sh up
```

### Host installs { #host-install }

Strata runs in containers also when toolchest itself is [installed on the host](../manual-install.md#radiance-instances). The containers have no internet access there either, and toolchest drops their calls to its own address in the same way. The rest depends on the container engine:

- **Podman** publishes each instance on a port of the generation port range, on `127.0.0.1` only. Other machines cannot reach it. They use toolchest's own address.
- **Docker** does not publish a port of a container without internet access. Toolchest calls the container's own address instead, on a network named `llama-toolchest-isolated-host`, so the instances have no port. For this the host has an address on that network. A Strata container can therefore reach programs of the host that listen on all addresses, such as llama.cpp's server, with any version of Docker. Toolchest itself does not answer it.
- **Rootless Docker and Docker Desktop** do not work, because the host cannot reach the containers of such a network. Toolchest refuses the start. It never uses a network with internet access instead.

When the service stops, it stops its Strata containers too. A user service stops when you log out, unless you allow it to stay: `sudo loginctl enable-linger $USER`.

A host install was tested with Docker 29 on Ubuntu 24.04 with an RTX 5080, and with rootless Podman 6.2 on Fedora with a Radeon AI PRO R9700. Rootless Podman with an NVIDIA card was not tested.

## Instances { #instances }

An instance is one Strata server in its own container, named `llama-toolchest-strata-<instance>`, with **one model** on one whole GPU or on several. With the switch on, the Server page has a **Strata** tab.

The tab starts with one button, **Get Strata**, which downloads the image. Toolchest needs it first, because it is Strata itself that says which of your models it can run. When the image is there, Strata looks at the files, which takes a few seconds for a large library.

### Add an instance { #add }

**Add instance** opens the dialog:

- **Name**: the instance's name, with lowercase letters, digits, `.`, `_` and `-`. Clients do not use it.
- **GPUs**: the list has the GPUs that Strata supports, and says what uses each one now. You can choose a GPU that is in use, but the instance starts only when it is free. If you choose more than one, a second field asks for the **Main card**. See [Several GPUs](#several-gpus).
- **Model**: the models on your disk that Strata knows. *Ready* ones have all their files. Under *Files missing* are models that Strata knows but cannot start yet. The dialog names each file that is not there and offers to [download it](#missing). **Scan again** looks at the files again.
- **Name for clients**: what clients send as `model`. The dialog suggests one. No other model, instance or endpoint may use it.
- **Context**: the longest prompt and reply together. A larger one needs more VRAM, and Strata then keeps more of the model in RAM, which is slower. A tested build fills in the context it is meant for, until you choose one yourself.
- **Requests at the same time**: 1 to 16. Each one has the whole context and needs its own VRAM. With several GPUs, it is always 1.
- **Image input**: on the GPU, on the CPU or off. The model needs its image file (`mmproj`) for it, and Strata does not take every one: see [Troubleshooting](#troubleshooting).
- **Use the draft model**: a small model that guesses the next tokens, which makes Strata write faster. If Strata finds none for your file, or leaves it off because the GPU is too small for it, the dialog says so after the save.
- **Version**: the version of Strata. A new instance gets the one that this version of toolchest was tested with. **Another image…** takes the full name of any image. See [Updates and roll back](#updates).
- **Port** (host installs with Podman only): the instance's port on `127.0.0.1`, from the generation port range. Empty means automatic.
- **Start with llama-toolchest** and **Idle stop**: see [Sharing the GPU](#sharing).

**More** has three fields that you rarely need:

- **KV cache format**: a smaller format leaves more VRAM for the model. The field suggests some; empty means Strata's default.
- **Extra setup options**: options of Strata's own setup, such as `--vram-reserve-mib 1024`. Strata's documentation lists them. Toolchest refuses the ones it sets itself, such as the port, and the ones that download something.
- **Environment variables**: one `STRATA_NAME=value` on each line.

When you save, toolchest gets the image if it is not there, and Strata checks the settings and [prepares the model](#prepared). The first time for a model this can take several minutes. **Show output** has everything that Strata prints meanwhile, and you can close the dialog while it works. If Strata refuses something, the dialog comes back with your input and with Strata's own words, and nothing is saved.

Then press **Start** in the new row. Strata loads the whole model before it answers, which takes between half a minute and a little more than a minute for a model of 36 GB on a fast disk, and about 15 seconds for Compact.

### Several GPUs { #several-gpus }

Several GPUs make room for a larger model, or for a larger context. They do not make a small model faster: when the model fits on one GPU, one is often the better choice. On our test machine, Muse Glimmer UD-Q4_K_XL wrote 45 tokens per second (prose) and 132 (code) on two R9700 cards, and 52 and 146 on one.

It is another matter when the model does not fit. On one RTX A4000 with 16 GB, part of the same Muse Glimmer goes into RAM and Strata leaves the draft model off: it wrote 15 tokens per second (prose) and 16 (code), and read a prompt of 18K at 129. On two A4000 it wrote 37 and 108, and read at 715.

More cards can also be slower, even then. For Qwen3.6-35B-A3B, Strata uses the second card only as a helper. Two A4000 read a prompt of 25K at 138 tokens per second, and one read it at 337. If speed matters to you, try both.

Strata decides itself which part of the model goes on which card. One card is the **Main card**. It holds the last layers and the draft model, so choose your fastest one. Toolchest suggests the card with the most VRAM.

- **Not every model can be split.** Strata says so only after it has prepared the model, which can take several minutes. The save then fails with "Strata runs this model on one GPU only", nothing is saved, and the new files are deleted. With version 0.2.44, Muse Glimmer and Inkling 2 Mini run on two cards of either maker, and Inkling 2 Mini also on three NVIDIA cards. Qwen4-35B-A3B ran only on one R9700.
- **The GPUs must be of one kind**, because an image of Strata has the code for one kind only: NVIDIA cards, RX 9000 cards or RX 7000 cards.
- **The model answers one request at a time.** Others wait.
- **Each GPU is used whole.** The instance starts only when all of them are free.

### The list { #list }

Each row shows the model with its context, whether the draft model is on, the version and the state. While the instance runs, it also shows how much VRAM its GPUs have in use. Point at the GPUs of an instance with several to see which one is the Main card. The row has Start or Stop, and a **⋯** menu with Restart, Logs, Lock or Unlock, Edit, Delete and, after a change of the version, [Roll back](#updates). The log of one instance shows under the list.

You can edit an instance while it runs. The dialog asks before it saves, because most changes restart the instance. The old settings stay in use until Strata has accepted the new ones.

Delete removes the instance, and its prepared files when no other instance uses them. The question says how much disk space that frees. Your model files are never deleted.

### Updates and roll back { #updates }

Each instance stays on its version of Strata until you change it. When Strata has published a newer one, the row shows an **Update to …** button. Toolchest gets the new image, lets it look at your model files, and [prepares the model](#prepared) with it. The old version keeps running all that time. Only then does a running instance restart on the new version, and a stopped one stays stopped.

If the new version refuses something, nothing changes. The dialog opens with Strata's reason, and **Show output** has the rest. Change the settings there and save, or close the dialog to stay on the old version.

Strata publishes often, sometimes several times a week, and toolchest offers every version. It was tested with only one of them, which the dialog marks as *tested*. Before an update to another version, the page tells you so. Toolchest notices when a new version refuses the model, but not when the model starts and then fails at something, such as pictures. So after an update, try what you use. Two items in the **⋯** menu lead back:

- **Roll back** returns to the version before the last change, in the same careful way. It changes only the version, so settings you changed in the meantime stay. Roll back again to go forward.
- **Change to the tested version** is there when your instance is older than the tested version and an even newer one is published.

You can also edit the instance and choose any version under **Version**. An instance with an image from somewhere else gets no Update button. An update does not change the version of new instances, which comes with toolchest.

**Prepared files.** Most versions use the prepared files that are there. A version that needs others makes its own folder next to the old one, so for a while the disk needs room for both. The progress shows about how large the new files will be, as far as Strata says it. The old ones go at the end, when no instance uses them, so a roll back can have to make them again. Without enough space the update stops, and nothing changes.

**Old images.** They stay on the disk, at several GB each. When there are images of Strata that no instance needs, the **⋯** menu of each row has **Remove old images**, with their size. It keeps the image of every instance, and the one that Roll back returns to. It removes nothing but Strata's own published images. Images can share parts, so you may get back less than the size says.

After an update, the new version looks at your model files, because it can know more models than the one before.

## Model files { #files }

Strata runs some models only, such as Qwen4-35B-A3B, Muse Glimmer 1.5 and Inkling 2 Mini. Its [model list](https://github.com/Niko1221/Strata#models) names them all. It knows a build mainly by the exact size of its files, whatever their names are. So a fine-tune with the same layout as a published build can work, and most other quantizations of the same model cannot.

Files come from four places:

- **The tested builds**, on the [Download Models](download-models.md) page. See [below](#tested).
- **Community builds** from Hugging Face, on the same page. See [Community builds](#community).
- **GGUF files** that you have already. llama.cpp and Strata can use the same file. If you gave a model an image file (`mmproj`) on the Models page, Strata gets that one.
- **Files you made yourself**, such as a fine-tune.

If Strata knows the model but does not publish the file, the dialog says **Custom** and names the published build whose settings it uses.

If a model is not in the list, look at the line below it, *Strata cannot use … other models*. Open it to see the reason for each file.

### Tested builds { #tested }

With Strata on, the Download Models page has a **Strata** tab with a short list of builds:

| Build | For a GPU with | Files |
| --- | ---: | ---: |
| Qwen4-35B-A3B Ultra | 32 GB | 38.1 GiB |
| Qwen4-35B-A3B UD-Q4_K_XL (GGUF) | 32 GB | 34.6 GiB |
| Qwen4-35B-A3B UD-IQ4_XS (GGUF) | 24 GB | 30.7 GiB |
| Qwen4-35B-A3B Balanced | 24 GB | 35.1 GiB |
| Muse Glimmer 1.5 30B GSQ-RCO-IQ3_S (GGUF) | 24 GB | 16.0 GiB |
| Qwen4-35B-A3B Compact | 16 GB | 26.1 GiB |

One of them can have the mark **Best for this machine**, and is then at the top: the first one in this table that is meant for a GPU no larger than yours. It is a place to start, not a promise. Nothing was measured on your machine, and a build for a larger GPU can work too, with more of it in RAM.

A download gets everything the build needs: the model, its draft model, the file for images and the tokenizer. Files that you have already are left out, wherever they are in your library. If you run UD-Q4_K_XL with llama.cpp, for example, only the image file can be missing. Ultra, Balanced and Compact share all files but the model, so a second one is a smaller download than the table says.

Each file comes from a fixed version of its repo, and toolchest compares it with the published checksum. A file that does not match is deleted, and the page says so. If toolchest stops during a download, the download goes on after the next start.

### Community builds { #community }

Below the tested builds, the **Strata** tab searches Hugging Face for repos tagged `strata`. It starts with the most downloaded ones, and each result shows the repo's license. Not every repo with files for Strata has the tag. If you know one, type its full name, `Owner/name`, and toolchest lists it anyway.

Community builds are not tested with toolchest, and many of them do not run: Strata starts the builds that it knows, and fine-tunes with exactly the same layout. So toolchest asks Strata before you download anything. **Models** lists the models of a repo, and the ones that Strata knows come first, with the name of the build. This check uses the names and sizes of the files, takes a few seconds, and needs the Strata image on this machine. A model that Strata does not know probably cannot start. You can still download it.

Open a model to see what comes with it:

- **Embeddings table.** Some models cannot start without this file.
- **Draft model.** Strata writes faster with it.
- **Image input.** The model can read images with it.

toolchest chooses the files that Strata names for the build. If Strata names none, it chooses the smallest one of each kind. Clear the ones you do not want. A model in Strata's own format also brings its tokenizer. If Strata needs a file that does not come with this download, the list names it, and you can get it after the download.

After the download Strata looks at the files themselves, and the page shows the result:

| Result | What to do |
| --- | --- |
| **Ready** | Press **Add an instance**. It opens the settings of a new instance with this model. |
| **Files missing** | Download the files that the page lists. See [Missing files](#missing). |
| **Strata cannot run this build** | The page gives Strata's reason, and **Delete** frees the space of the model file. Its other files are on the Models page. |
| **Get Strata to check this build** | There is no Strata image on this machine yet. The button downloads it. |

A repo can ask you to accept its terms before a download. Do that on its Hugging Face page, and set a Hugging Face token in Settings.

### Missing files { #missing }

Strata sometimes knows a model but needs one more file, or can start without it and lose something: the draft model makes it write faster, and the image file lets it read images. The dialog, and the page after the download of a community build, list each of these with a **Download** button. When the download is complete, Strata looks at the files again and the result appears there.

The button is there when toolchest can find the file: in the tested builds, or in the Hugging Face repo that Strata names, by its checksum. If not, the dialog has only the name of the file. Then get it yourself, put it in a folder inside `strata/` in the models folder without changing its name, and press **Scan again**. Look at the size too: when a repo has changed the file since, Strata wants the older version with the size that the dialog shows, which is in the history of the repo.

### Files on the disk { #on-disk }

Downloads go to `strata/<owner>--<repo>/` in the models folder. The **Strata** tab of the Models page lists them with their size and the instances that use them, and can delete them. A file that an instance uses stays: delete the instance first, or give it another model. The same is true for a GGUF model on the llama.cpp tab that a Strata instance uses.

### Prepared files { #prepared }

Before Strata can serve a model, it writes files of its own: a copy of parts of the model in an order that suits the GPU, and tables that it would otherwise compute at each start. The dialog says how large they will be. They can be large: 24 GB for Qwen4-35B-A3B UD-Q4_K_XL, which is 36 GB itself, but only a few MB for Muse Glimmer.

- They are in `strata/prepared/` in the models folder. Do not put files of your own there.
- Strata makes them once for each model. Instances with the same model share them, also with different settings.
- They go when you delete the last instance that uses them. The Strata tab of the Models page lists them too, and can delete the ones that no instance uses, such as those of an install that is gone.
- A save stops when it would leave less than 5 GB free on the disk.

If you run two installs of llama-toolchest that both use Strata, give each its own models folder. One install does not know the instances of the other, so it can delete prepared files that the other one needs.

## Sharing the GPU { #sharing }

A running instance holds each of its GPUs whole, as a [Radiance instance](radiance.md#whole-gpus) does. Nothing else is placed there, and an instance does not start while something else holds the GPU. Idle models of llama-server are the exception: a start unloads them. A generation instance that is stopped can still hold the GPU: with eviction off, its reservation stays. Then disable that instance, or turn on [eviction](../gpu/taking-turns.md).

With an **idle stop**, toolchest stops the instance after that many minutes without a request, or up to a minute later, which frees the GPU and the RAM. The next request for its model starts it again and waits, up to 5 minutes. If the model needs longer than that, the client gets HTTP 503 with a `Retry-After` header while the model goes on loading. An LLM load or a generation job that needs the GPU can stop an idle instance sooner, after two idle minutes. An instance that you stop with the Stop button stays stopped: a request does not start it. Toolchest forgets this when it restarts.

**Lock** keeps an instance running, and keeps its GPU reserved while it is stopped. The rules are the same as for Radiance: see [Idle stop and lock](radiance.md#idle-stop) and [LLMs and backends on one GPU](../gpu/taking-turns.md).

When toolchest stops or restarts, it stops its Strata containers too. It starts the instances with **Start with llama-toolchest** again.

## Benchmarks { #benchmarks }

A benchmark job and *Quick Benchmark* can measure a Strata model, with the speed presets. If the instance is stopped, the job starts it, waits until the model is loaded, and stops it again afterwards. The model runs with the settings of its instance, so a job can only change the sampling. See [Fork, Radiance, Basalt and Strata models](benchmarks.md#fork-and-radiance-models), and read [Compare two engines fairly](benchmarks.md#fair-comparison) before you compare it with llama.cpp.

## Limits { #limits }

- **One model for each instance.** For a second model, add a second instance. Both can use the same GPU in turns, with an idle stop.
- **JSON output is checked, not forced.** With `response_format`, Strata asks the model for JSON and checks the answer when it is complete. An answer that does not match the schema gives HTTP 502, and a streamed answer arrives in one piece. llama.cpp forces the format while the model writes, so use it when every answer must match.
- **No VRAM estimate.** Strata decides itself what goes on the GPU and what stays in RAM. Toolchest cannot say in advance how a model will fit.
- **Replies carry Strata's own model name.** You send the name that you gave the model, such as `qwen4-35b-a3b`, but the `model` field of the answer says `qwen4-35b-a3b-ud-q4_k_xl`.
- **Little tested.** See [the table of GPUs](#gpus).

## Troubleshooting { #troubleshooting }

**The switch is not in Settings.** Toolchest found no GPU that can run Strata. With an NVIDIA card, look at the driver's version with `nvidia-smi`: it must be 580 or newer.

**The tab says that no container engine answered.** Toolchest has no access to Docker or Podman. On a container install, run `./setup.sh install --radiance-socket`. See [What you need](#needs).

**"Docker has CDI devices turned off."** Docker before 28.3 needs a setting before a container can get a GPU by its CDI name. Run `./setup.sh install` again, which turns it on, or [do it yourself](../getting-started.md#docker-nvidia). Then start the instance again.

**"The container engine has no CDI file for the NVIDIA GPUs."** The engine finds the GPU in a file that the NVIDIA Container Toolkit writes. Install the toolkit, then write the file and check it:

```sh
sudo nvidia-ctk cdi generate --output=/etc/cdi/nvidia.yaml
nvidia-ctk cdi list    # shows nvidia.com/gpu=0, ...
```

Then start the instance again.

**"The network llama-toolchest-isolated exists and has internet access."** Something else made a network with that name. Remove it as shown under [No internet access](#network), and toolchest makes its own. With Docker on a host install, the name ends with `-host`.

**Toolchest's container does not start: "network … not found".** Someone removed the network `llama-toolchest-isolated` while toolchest's container was stopped but not removed, as after `docker stop`. Take the container off that network, and it starts again:

```sh
docker network disconnect -f llama-toolchest-isolated llama-toolchest
docker start llama-toolchest
```

**"Strata needs rootful Docker or Podman on a host install", or "This machine has no address on the network llama-toolchest-isolated-host".** Toolchest cannot reach a container without internet access through this container engine. Use Podman, or Docker Engine that runs as root on the same machine. See [Host installs](#host-install).

**My model is not in the list.** Strata does not know it, or the file came after the last scan. Press **Scan again**, which also finds files that you copied into the models folder yourself. Then open the line below the list to read the reason.

**A model needs a file that I do not have.** Press **Download** next to its name in the dialog. If there is no button, see [Missing files](#missing).

**A download fails with "does not match the repository's checksum".** The file arrived damaged, or it was changed at the source. Toolchest deleted it. Press **Retry**. If it happens again, please [tell us](https://github.com/tmac1973/llama-toolchest/issues/1046).

**There is no Update button.** Toolchest offers an update only for Strata's own images, and only when a newer version is published for your kind of GPU. It reads the list from `ghcr.io` every 10 minutes. When it cannot, the **Version** field of the dialog says why.

**An update is refused.** The new version does not accept the model or one of the settings. The instance stays on its old version and keeps running. See [Updates and roll back](#updates).

**"not enough free disk space"** in the output of a save. Strata writes [prepared files](#prepared) for each model, and stops when too little space would be left. Delete models that you do not need, or prepared files that no instance uses, on the Strata tab of the Models page. Then save again.

**"Strata cannot use the image file … for this model."** For some models Strata takes only one image file, the one that it knows. For Qwen3.6-35B-A3B that is `mmproj-F16.gguf` from `unsloth/Qwen3.6-35B-A3B-MTP-GGUF`, and not the `BF16` file of the same repo. Choose the right file for the model on the Models page, then press **Scan again** in the dialog. You can also turn **Image input** off. Inkling 2 Mini does not take an `mmproj` file at all: the save works, and the dialog says that the model does not read images.

**"Strata runs this model on one GPU only."** Strata cannot split this model. Choose one GPU, and a smaller build or context if the model does not fit. See [Several GPUs](#several-gpus).

**A save fails.** Read the message, then open **Show output**: the last lines say what Strata was doing. A message about an option comes from the fields under **More**.

**The instance goes to `failed`.** Point at the state to read the reason. The log, from the row's menu, has the rest. Toolchest writes the reason to its own log too, so it is still there after a restart.

**A model is slow.** Part of it may be in RAM, because it does not fit on the GPU with this context. Choose a smaller context, fewer requests at the same time, or a smaller build of the model. Look also at the row: without a draft model, Strata writes more slowly.

**The page lost its connection when an instance started.** On a container install, the first start connects toolchest's container to the network of its instances. Docker older than version 28 then drops the connections that are open. The start itself goes on: load the page again.

Scripts can manage instances too: see [the Strata instances API](../api.md#strata-api).
