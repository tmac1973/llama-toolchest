# Field test of Strata's image

The results of `check/run.sh`, one section for each machine. The decision of Phase 01 needs the RTX 4090. The other machines show that the script and the image work.

| Machine | Card | Result |
| --- | --- | --- |
| asmodean | Radeon AI PRO R9700, 32 GB | All six tested builds pass through toolchest, with a variable against a fault with long prompts. Compact passes on a host install too. Benchmarks against llama.cpp pass. Two models pass on two cards at once |
| compute2 | Three RTX A4000, 16 GB each | Three models pass through toolchest on one card and on two, and one of them on three |
| baphomet | RTX 5080, 16 GB | Compact passes all checks, with the script and through toolchest, on a container install and on a host install |
| Google Colab | RTX PRO 6000 Blackwell, 96 GB (Colab calls it G4) | All checks pass with three builds |
| Rented | RTX 4090, 24 GB | Without toolchest: fast enough by the rule. One check fails with the two GGUF builds |
| Rented | RTX 4090 with 48 GB, limited to 24 GB | The three builds for 24 GB pass through toolchest with a context of 256K |

## asmodean, 2026-12-27

Radeon AI PRO R9700 (32 GB, `gfx1201`), the second of two cards. Fedora, rootless Podman. Image `0.2.44-rocm-gfx120x`, context 131,072. llama.cpp is the official image `server-rocm` (b13728, commit 3aac6b710), without RDNA patches.

```
run.sh --image 0.2.44-rocm-gfx120x --engine podman --gpu 1 --build ud-q4_k_xl
run.sh --image 0.2.44-rocm-gfx120x --engine podman --gpu 1 --build compact --runs 1 --no-llama
```

### Speed

Tokens per second, with one request at a time. The first three rows are the median of three runs, and Compact is one run.

| | Prose | Code | Read 9K | Read 38K | Read 120K | VRAM |
| --- | ---: | ---: | ---: | ---: | ---: | ---: |
| Strata, UD-Q4_K_XL | 122 | 170 | 7,950 | 8,260 | 7,510 | 28.6 GiB |
| llama.cpp, same file, KV `q8_0` | 80 | 129 | 3,440 | 3,290 | 2,880 | 27.2 GiB |
| llama.cpp, same file, KV `f16` | 76 | 128 | 3,360 | 3,240 | 2,860 | 28.3 GiB |
| Strata, Compact | 98 | 178 | 6,590 | 6,970 | Crash | 21.6 GiB |

With the same file, Strata is 1.5 times as fast for prose, 1.3 times for code, and 2.5 times for the 38K prompt. The llama.cpp of `hand-test.md` was faster than this one, because it has patches for this card.

### Checks

- **UD-Q4_K_XL: 21 of 21 pass.** This includes no internet access, a chat with and without thinking, a tool call, an image, two requests at the same time, a fact in a prompt of 102K tokens, and a second prepare while the server runs.
- **The check "no connection to 1.1.1.1" proved nothing on this machine.** It used port 443, and this home network refuses that port of public name servers for every program. The script uses port 80 now. "No address for huggingface.co" is not affected. The live test of Phase 03 shows the same with Podman, with a second container that does reach the internet.
- **Compact: 20 of 22 pass.** The prompt of about 98K tokens and the one of 120K end with "Memory access fault by GPU", in two different starts of the server. The 38K prompt passes. Strata answers with status 503, and starts the engine again at the next request.
- A stop during an answer took 15 to 20 s, because Strata finishes the answer. The exit status was 0.
- After `kill -9` of the script, its container and network were left, and the next run removed them. After a normal stop, nothing was left.
- Prepare without a GPU works on Radeon.

### The crash

It is a known problem of the R9700 in this version, and not of NVIDIA cards: [Strata issue 11524](https://github.com/Niko1221/Strata/issues/11524). The people there found that `STRATA_R9700_Q4_PF_SEL_H16=0` prevents it, with 30 of 30 long prompts. The [correction](https://github.com/Niko1221/Strata/pull/11448) is not in a release yet. The option for it is `--env STRATA_R9700_Q4_PF_SEL_H16=0`. The test of 2026-12-30 below used it, and toolchest sets it by itself now.

## Google Colab G4, 2026-12-29

RTX PRO 6000 Blackwell Server Edition (97,887 MiB, driver 580.82.07), Ubuntu 24.04, 176 GB of RAM. Image `0.2.44-cuda13`, context 131,072. llama.cpp is the official image `server-cuda13` (b13741). This was the first run on an NVIDIA card. We wanted an L4, which is of the same generation as the RTX 40, but none was free for some hours, and neither was an A100.

```
colab.py --build ud-iq3_xxs --build balanced --build ud-iq4_xs
```

### Speed

Tokens per second, the median of three runs, with one request at a time.

| | Prose | Code | Read 9K | Read 38K | Read 120K | VRAM |
| --- | ---: | ---: | ---: | ---: | ---: | ---: |
| Strata, UD-IQ3_XXS | 341 | 481 | 22,060 | 23,890 | 21,730 | 18.9 GiB |
| llama.cpp, same file, KV `q8_0` | 208 | 327 | 10,130 | 10,420 | 9,480 | 20.2 GiB |
| llama.cpp, same file, KV `f16` | 209 | 346 | 10,100 | 10,400 | 9,500 | 21.4 GiB |
| Strata, UD-IQ4_XS | 350 | 487 | 21,500 | 23,530 | 21,560 | 21.9 GiB |
| llama.cpp, same file, KV `q8_0` | 212 | 336 | 10,760 | 11,040 | 9,990 | 23.2 GiB |
| llama.cpp, same file, KV `f16` | 224 | 340 | 10,690 | 11,020 | 10,030 | 24.4 GiB |
| Strata, Balanced | 250 | 366 | 16,280 | 17,660 | 17,090 | 27.4 GiB |

With the same file, Strata is about 1.6 times as fast for prose, 1.4 times for code, and 2.1 to 2.3 times for the 38K prompt.

### Checks

All 65 pass, 20 for each build and 5 for the machine. A stop during an answer took about 5 s. Colab does not allow a process without a network, so the check for internet access did not run there. What prepare does without a GPU was not tested either.

## Rented RTX 4090, 2026-12-29

A virtual machine from Vast.ai: RTX 4090 (24,564 MiB, 450 W, PCIe 4.0 x16, driver 580.95.05), 11 threads of a Threadripper PRO 7965WX, 75 GB of RAM, Ubuntu 22.04, Docker 28.1. Image `0.2.44-cuda13`, context 131,072. llama.cpp is `server-cuda13` (b13741).

```
run.sh --build ud-iq3_xxs
run.sh --build ud-iq4_xs
run.sh --build balanced
```

### Speed

Tokens per second, the median of three runs, with one request at a time.

| | Prose | Code | Read 9K | Read 38K | Read 120K | VRAM |
| --- | ---: | ---: | ---: | ---: | ---: | ---: |
| Strata, UD-IQ4_XS | 255 | 375 | 9,410 | 10,340 | 9,490 | 21.4 GiB |
| llama.cpp, same file, KV `q8_0` | 172 | 252 | 8,250 | 8,800 | 7,870 | 23.1 GiB |
| llama.cpp, same file, KV `f16`, partly on the CPU | 121 | 191 | 4,970 | 5,280 | 4,930 | 22.5 GiB |
| Strata, UD-IQ3_XXS | 240 | 361 | 9,970 | 11,140 | 10,090 | 18.4 GiB |
| llama.cpp, same file, KV `q8_0` | 166 | 259 | 7,890 | 8,320 | 7,530 | 20.0 GiB |
| llama.cpp, same file, KV `f16` | 166 | 270 | 7,700 | 8,200 | 7,440 | 21.2 GiB |
| Strata, Balanced | 174 | 136 | 7,470 | 8,180 | 7,750 | 22.8 GiB |

| Strata against llama.cpp | Prose | Code | Read 38K |
| --- | ---: | ---: | ---: |
| UD-IQ4_XS, the build of the rule | 1.48 | 1.48 | 1.18 |
| UD-IQ3_XXS | 1.44 | 1.39 | 1.34 |

- **llama.cpp needs `--fit off -ngl all` for UD-IQ4_XS.** With its default, it keeps 1 GiB of the card free and moves experts to the CPU. Our first run had that, and llama.cpp wrote only 133 tokens per second for prose. The script now tries the whole model on the card first. With KV `f16` it does not fit.
- **Balanced does not fit on the card at this context.** Strata keeps 8,369 of its 10,240 experts there. For code, 89% of the experts that it needs are on the card, against 99% for prose. UD-IQ4_XS is 1.5 times as fast for prose and 2.8 times for code.
- An earlier run of Strata on the same machine gave numbers within 5% for UD-IQ4_XS, and within 10% for UD-IQ3_XXS.

### Checks

Balanced: 22 of 22 pass. UD-IQ4_XS and UD-IQ3_XXS: 21 of 22 pass, and the same check fails for both.

- **Fails: "the same run config while the card is in use".** Strata's setup plans for the smaller of the total and the free memory (`effective_vram_gb` in `setup.py`). When the old server still has the card, the new run config gets `--kv-resident` 4,096 or 8,192 instead of 32,768. This is the number of tokens of the conversation that stay on the card.
- With one request at a time, the smaller value had no clear effect. UD-IQ3_XXS was as fast as before. UD-IQ4_XS gave 248 for prose and 344 for code, but its three code runs were 329 to 380, against 364 to 377 with the normal value. We did not test long conversations or several requests with it.
- **A correction works.** A script in front of `nvidia-smi`, which answers with the total memory when it is asked for the free memory, gave the same run config as an empty card, for both builds.
- The server has no internet access, by address and by name.
- The process uses the `libcuda` of the host, so the image needs no `LD_LIBRARY_PATH`.
- Prepare without a GPU ends with status 1 and "no NVIDIA GPU found". So prepare needs the card, as the plan says.
- A stop during an answer took 9 to 12 s, because Strata finishes the answer.
- The machine had no NVIDIA Container Toolkit. After its installation, `--gpus device=0` worked.

## What this changes in the plan

1. **Strata's own builds need tokenizer files.** `strata scan` says that nothing is missing, but prepare ends with "the tokenizer files were not found beside the model". The four files are in `tokenizer/` of the repository (13.3 MB). Phase 04 needs a file role for them, with links in a `tokenizer` folder beside the model. Phase 09 must download them, and must not trust the scan alone.
2. **A file can change and keep its size.** Unsloth replaced the first shard of UD-Q4_K_XL on 7 December, with the same number of bytes. The key of the prepared folder (Phase 05) uses names and sizes, so it would use the prepared files of the old model. The key needs the time of the last change of each file too.
3. **Strata's own builds also get prepared files**, 6 GB for Compact, although the scan names none. The disk check of Phases 07 and 09 must count them.
4. **Phase 12** must test the R9700 with long prompts for each tested build, and store the setting above with a build when it still needs it.
5. **Prepare must see the total memory of an NVIDIA card** (Phase 05). An update or an edit prepares while the old server still runs, and Strata then plans for the free memory. The prepare container gets the script in front of `nvidia-smi` that is described above. The other way is to stop the old server first, but then every update has a longer pause.
6. **The model for 24 GB** (Phases 09 and 12). UD-IQ4_XS is faster than Balanced on the RTX 4090, and it fits completely. The list has only Balanced and Glimmer for 24 GB, so it needs UD-IQ4_XS too, as the first choice. We measured speed only, not the quality of the answers.
7. **The benchmark** (Phase 13) must say when llama.cpp has a part of the model on the CPU, else the comparison is not fair.

## asmodean, the Server page, 2026-12-30

The first Strata containers that toolchest itself started for a user: everything through the page, with Strata 0.2.44 on one R9700 (Podman 6.2.1, container install). The model was Qwen4-35B-A3B UD-Q4_K_XL from the library, without a download.

| Step | Result |
| --- | --- |
| Turn Strata on in Settings | **Failed, fixed.** Every page hung until a restart: the scan after the switch waited for the lock that the save of the settings held |
| Get Strata (2.1 GiB) | 39 s |
| Scan of the library | 4 models ready, 28 unknown, each with a reason |
| Add the instance | 62 s, 23.8 GiB of prepared files (Strata had said 22.5) |
| Start | 28 s, 26 s and about 70 s until ready; 28.6 GiB of VRAM |
| Chat, stream, image input, tool call | All work; 122 tokens/s in the stream |
| Internet and local network from the container | Not reachable, by address or by name |
| Edit the context while it runs | The old instance ran on for 28 s while Strata checked the files, then restarted. Nothing was prepared again |
| Idle stop of 1 minute, then a request | Stopped; the request started it and had its answer after 26.6 s |
| Restart of toolchest while the instance runs | The container goes, the instance stays |
| Stop and delete | The container, the folder and the prepared files are gone; disk, RAM and VRAM as before |

Two more faults, both fixed:

- The dialog said that Glimmer has no draft model, although the library had found one with another quantization.
- The image's own health check reads the key from `API_KEY`. Without it, Docker calls the container unhealthy after 2 hours, although it works.

Good to know: the machine used about 36 GiB more RAM while the model ran. The `model` field of an answer has Strata's own name of the build, not the name that the client sent. The guide says both.

## asmodean, model downloads, 2026-12-30

The pages of phase 09 with real files and the real Hugging Face, on the same machine and version of Strata. The model was Muse Glimmer 1.5 30B UD-Q4_K_XL from the library.

| Step | Result |
| --- | --- |
| Turn Strata on in Settings | Works at once. The hang of the test before is gone |
| Tested builds | UD-Q4_K_XL of Qwen4 shows as downloaded: all its files are in the library. UD-IQ4_XS and the Glimmer build need less than their full size, because the image file is there |
| Download the draft model that the scan names (1.5 GiB) | About 190 MB/s, and the SHA-256 is right |
| Restart toolchest in the middle, at 69% | The download went on by itself from there |
| Scan after the download | Glimmer has the new draft model instead of the Q4_K_M one from the library |
| Add and start an instance on it | Saved in 7 s, running after 18 s, 19.2 GiB of VRAM, with the downloaded file as `--draft` |
| Chat, image input, tool call | All work; 81 tokens/s for prose and 62 for code |
| Delete the download and the prepared files while the instance has them | Refused, with the name of the instance |
| Delete the instance, then the download | Only these files and folders are gone |

The repo had changed the draft file on `main` since Strata 0.2.44 was published: another size and another checksum. A search by checksum in the newest files finds nothing then. The download worked because the tested builds name a commit for each file.

The dialog showed no download button for this model, which is right: the Q4_K_M draft model was there, and Strata can use it. So the button was used only with a fake engine; the request that it sends is the one tested here. No whole build was downloaded, and no `.strata` file.

## asmodean, Hugging Face search, 2026-12-30

The pages of phase 10 on the same machine and version of Strata. The model was a community fine-tune in Strata's own format, [SC117/Qwen4-35B-A3B-abliterated-Strata](https://huggingface.co/SC117/Qwen4-35B-A3B-abliterated-Strata) Compact. It was also the first `.strata` model that toolchest itself prepared and started.

| Step | Result |
| --- | --- |
| Search | 200 repos in 0.2 s |
| List the models of a repo | About 3 s, 5.6 s for one with 24 models, 0.7 s the second time. The first one took 13 s, because Strata was looking at the library after the switch |
| Which models Strata knows | **Wrong for one, fixed.** The repo has a v2 and a v3 file of Balanced, and Strata names a build once per folder. So one of them looked unknown. Each model now has a folder of its own in the scan, and all four are known |
| Download model, embeddings table, draft model, image file and tokenizer (22.6 GiB) | 116 s |
| After the download | "Ready", as Compact. **Add an instance** opens the dialog with the model and the context |
| Save the instance | About 100 s, as a custom build; 6.0 GiB of prepared files (Strata had said 4.3) |
| Start | 18 s, 20 GiB of VRAM |
| Chat, image input, tool call | All work; 108 tokens/s for prose and 146 for code |
| Download a file that Strata does not know (1.2 GiB) | "Strata cannot run this build", with Strata's reason. Delete removes it |
| Delete files that the instance uses | Refused, with the name of the instance |
| Delete the instance, then the downloads | Only these files are gone |

The unknown file was `token-embd-bf16.gguf`, a part of a model and not a model. The list leaves such files out now.

A model that Strata does not know gets its companion files selected too. That can be a large download for nothing: this one had a table of 47.7 GiB. The button shows the size of all files together.

Not tested: a repo that asks for its terms, "Files missing" with a real file, and "Get Strata" on this page.

## asmodean, updates, 2026-12-30

The pages of phase 11 on the same machine (Podman 6.2.1), with the real versions 0.2.43, 0.2.44 and 0.2.47. The model was Qwen4-35B-A3B UD-Q4_K_XL from the library, with image input.

| Step | Result |
| --- | --- |
| Add the instance, then change it to 0.2.43 in the dialog while it is stopped | 100 s, and 70 s with the pull. It uses the same prepared files and stays stopped |
| **Change to the tested version** while it runs | 28 s of checks, during which 0.2.43 answers. The model is back 28 s after that |
| **Update to 0.2.47** while it runs | About 50 s for the pull, then 0.2.47 did not accept the prepared files of 0.2.44. It got a folder of its own, and the dialog said so. 0.2.44 answered for all of the 2.5 minutes until the restart |
| Requests during a restart | The one in progress fails, others get `503` for 1 to 2 seconds, and later ones wait until the model is loaded |
| Prepared files | 24 GB for 0.2.44, 1.0 GB for 0.2.47, which reads the model file itself. Its scan still says 22.5 GiB. The old folder went at the end |
| Chat and tool call | The same speed with all three: 128 to 137 tokens/s for prose and 153 to 169 for code. The tool call was not tested with 0.2.47 |
| Image input | Works with 0.2.43 and 0.2.44. **With 0.2.47 each image stops the engine** (`prefill: hc_attn_up.weight is not a resident BF16 tensor`). After the fourth stop Strata refuses all requests for 10 minutes |
| **Remove old images** | 1.6 s. Only 0.2.43 is gone, and 6.4 GB are free again |
| **Roll back** to 0.2.44 | 90 s, since its files had to be made again. Image input works again |
| Delete the instance | The container and the prepared files are gone |

The fault in 0.2.47 is one of Strata, on this card and with this model. No report of it was found in its repo. It shows what the question before an update is for: the save, the start and the chat all worked, so toolchest could not notice it.

Four faults of toolchest, all fixed:

- **The table was slow.** Podman needs 0.6 s each for its version and its info, and 0.7 s for the list of its 91 images. The table asked for all of them every 5 seconds and took 2.6 s; the Radiance table took 1.2 s. Toolchest now keeps these answers for a minute, and reads the images again after a pull or a removal. Both tables take about 5 ms.
- **The dialog did not open once**, although the change ran. A refresh of the table had removed the button before its answer came. A refresh now leaves the rows alone while one of their menus is open or such a button waits.
- **The version could go back to the tested one** when it was chosen while the dialog still loaded the versions for another GPU. The field and the save button are off until then.
- **Strata 0.2.47 writes the API key of the instance into its log** when its engine stops. Toolchest now hides the key in the log that it shows. The log in the container engine still has it. This was tested only with a fake engine.

## baphomet, RTX 5080 with Docker, 2026-12-30

RTX 5080 (16,303 MiB, PCIe 4.0 x16, driver 595.112.07), 62 GB of RAM, Ubuntu 24.04, Docker 29.10.2. A container install of toolchest at `3820b654`, and later with the fixes below. The build was Qwen4-35B-A3B Compact with the values of the dialog: 64K, image input on the GPU, the draft model on. This is the first test of the whole way on NVIDIA and on Docker.

### Through toolchest, 0.2.44

| Step | Result |
| --- | --- |
| **Download** on the Download Models page | 28.1 GB in under 5 minutes, together with the image (4.2 GB). The page marks Compact as the best for this machine |
| **Add instance** | 75 s, with 5.9 GB of prepared files. Basalt ran on the card at the same time and was not disturbed |
| Start while Basalt holds the card | Refused, with its name |
| **Start** | 12 to 14 s until it is ready. 14.7 GiB of VRAM, about 12 GiB of RAM |
| `/v1/models` | Name, 64K, `text` and `image`, `parallel` 1, and `loaded` or `unloaded` |
| Chat, stream, `/v1/messages`, `/v1/completions`, `/v1/responses`, picture, tool call | All correct |
| Speed | Prose 169 to 179 tokens/s, code 237. A prompt of 46,046 tokens in 5.2 s (8,990 tokens/s), and the fact in it was found |
| Thinking levels | `none` and `minimal` do not think. With one question, `low` used 38 tokens to think, and `medium` to `max` all used 115 to 120 |
| Live Performance | The timings of Strata are in the table |
| **While it runs:** Basalt, a llama.cpp model, a generation instance, Measure | All refused, with the name of the instance. Strata was not disturbed |
| **While it is stopped:** the same | All work. An idle llama.cpp model is unloaded for the next start. A generation instance that is stopped keeps its reservation, and the refusal says what to do |
| **Idle stop** at 1 minute | Stopped after 79 s, and the card was empty. The next request had its first token after 12.6 s |
| **Restart of toolchest** with Strata running | 3 s, no container is left, and Strata is ready again after 14 s. When Basalt and Strata both start automatically on this card, Basalt wins, and the log says why Strata did not start |
| **Update to 0.2.47** while it runs | 5.5 minutes with the pull. It makes prepared files of its own. 0.2.44 answers in that time, and the gap for clients is 14 s |
| **0.2.47** | Everything passes, also pictures. Prose 198 tokens/s, code 288, and 10,340 for a long prompt. So its fault with pictures on the R9700 is not a general one |
| **Roll back** | 135 s, with a gap of 14 s. Pictures work after it |
| **256K**, set in the instance | Everything passes, and the fact in a prompt of 189,143 tokens is found after 25 s |
| **The API key in the log** | The engine of 0.2.47 was stopped on purpose. Strata wrote its key into the log, and toolchest's log shows `API_KEY=(hidden)`. Strata started the engine again by itself, and the model answered within a minute |
| Close the connection during a save | The save goes on, and the instance has the new values at the end |

### The check script, 0.2.44

`run.sh --build compact --no-llama` at three contexts. All 22 checks pass at each of them, also the one that fails with the GGUF builds on the RTX 4090 (the same run config while the card is in use).

Tokens per second, the median of three runs, one request at a time:

| Context | Prose | Code | Read 9K | Read 38K | Read 120K | Two requests at once | Longest prompt |
| --- | ---: | ---: | ---: | ---: | ---: | ---: | --- |
| 64K | 164 | 183 | 7,840 | 8,690 | - | 94 + 90 | 50,677 tokens in 6 s |
| 128K | 169 | 178 | 7,840 | 8,670 | 7,750 | 86 + 80 | 102,492 tokens in 12 s |
| 256K | 167 | 167 | 7,600 | 8,580 | 7,730 | 42 + 41 | 205,416 tokens in 28 s |

- With one request at a time, a large context costs almost nothing. With two, each has 256K of its own, and both are half as fast as at 128K.
- By the rule of phase 12, Compact would get a stored context of 256K. It stays at 64K for now: Compact is also the build for Radeon cards with 16 GB, and on the R9700 it crashed at 98K and 120K tokens (Strata issue 11524). The workaround needs a test on asmodean first.
- The script now finds a model file in `--have` by its name in the repo too. Before, it downloaded the 15 GB of Compact again.

### No internet

From inside the container: no name can be looked up, and there is no route to an address on the internet, to the router, to the machine itself or to another machine.

**One way was open.** Toolchest's container is on the same network, and toolchest answered there on port 3000 with its full API. Through it, a container could have asked toolchest for a download, for example. Phase 03 closed the address of the host and missed this one. Toolchest now drops each connection that arrives at its address on this network. After the fix, the container gets no answer there, and requests from the local network work as before.

llama.cpp's server, fork instances and generation backends still answer on that network while they run, because each of them has only one setting for its address. The guide says so.

### Other faults of toolchest, fixed

- The best build for this machine was the last of six in the list. It is now the first.
- The progress of an image showed "Downloading … 100%" for a minute while Docker unpacked a layer. It now says "Extracting".

### Slow preparation next to a running instance

An update prepares the model while the instance still runs. That took very different times: 75 s with no Strata instance, 135 to 333 s in the updates, and more than 7 minutes for one change of the version together with the context (0.2.47 to 0.2.44, 64K to 256K). A change of the context alone takes 20 s, because the version keeps its converted files.

NumPy asks the kernel for huge pages. A running instance has much of the RAM locked, and the kernel then moves memory around for a long time to make them. The largest step of the setup (`qwen4_strata_to_gguf.py`), run by hand with the instance `compact` loaded, in turn with and without them:

| Huge pages for NumPy | Time | Stalls of the kernel (`compact_stall`) |
| --- | ---: | ---: |
| on (NumPy's default) | 328 s | 88,777 |
| off | 112 s | 0 |
| on | 327 s | 91,304 |
| off | 112 s | 0 |

So toolchest sets `NUMPY_MADVISE_HUGEPAGE=0` for the setup (since the test on asmodean below, only while an instance runs). With it, a change of the version through toolchest took 178 s in all, with the instance running.

### Unnamed volumes left behind

After the test, eleven empty volumes without a name were on the machine. Strata's image declares a volume for `/data`, and Docker makes one for a container that has nothing mounted there. Toolchest deleted the container and left the volume. It now deletes the unnamed volumes together with the container (`v=true`), for all engines. Checked by hand with Docker 29 and Podman 6.2: the unnamed volume goes, a named one stays.

Machines that tested an earlier build can have such volumes. `docker volume ls -q -f dangling=true` lists them.

## asmodean, all tested builds, 2026-12-30

R9700 (32 GB, `gfx1201`), the second of two cards, with Podman 6.2.1 (rootless), a container install of toolchest at `1d49fdc7` and later with the fixes below. Strata 0.2.44. Every build was downloaded, prepared, started and called through toolchest, with the image file on the GPU, the draft model on and one request at a time.

| Build | Context | Save | Load | Prose | Code | Read 38K | Read 101K | Read 199K | Long prompts | VRAM | RAM | Prepared |
| --- | ---: | ---: | ---: | ---: | ---: | ---: | ---: | ---: | ---: | ---: | ---: | ---: |
| Ultra | 128K | 142 s | 25 s | 85 | 145 | - | 5,090 | - | 3 of 3 | 31.1 GiB | 19.0 GiB | 10.1 GiB |
| Ultra | 256K | 47 s | 25 s | 85 | 145 | - | - | 4,010 | 3 of 3 | 31.2 GiB | 23.2 GiB | 10.1 GiB |
| UD-Q4_K_XL | 128K | 75 s | 31 s | 132 | 184 | 8,050 | 7,360 | - | 6 of 6 | 28.6 GiB | 48.6 GiB | 23.8 GiB |
| UD-Q4_K_XL | 256K | 31 s | 27 s | 131 | 184 | - | - | 6,370 | 6 of 6 | 27.0 GiB | 54.8 GiB | 23.8 GiB |
| UD-IQ4_XS | 128K | 69 s | 47 s | 139 | 202 | 8,050 | 7,470 | - | 3 of 3 | 23.7 GiB | 42.3 GiB | 19.9 GiB |
| Balanced | 128K | 157 s | 19 s | 98 | 164 | 5,990 | 5,110 | - | 3 of 3 | 29.0 GiB | 16.6 GiB | 5.9 GiB |
| Compact | 128K | 36 s | 17 s | 105 | 176 | - | 6,620 | - | 9 of 9 | 21.7 GiB | 13.8 GiB | 5.9 GiB |
| Compact | 256K | 32 s | 17 s | - | - | - | - | 6,290 | 6 of 6 | 23.4 GiB | 21.8 GiB | 5.9 GiB |
| Muse Glimmer GSQ-RCO-IQ3_S | 128K | 6 s | 21 s | 47 | 138 | - | 850 | - | 3 of 3 | 22.2 GiB | 9.6 GiB | 0 |

Speeds are tokens per second. "Save" is the time until the instance is stored: Strata's check and the prepared files. Times of a first prepare are for files that were just downloaded, and two of them ran next to a download. "RAM" is what the whole machine used. All the Qwen4 numbers here are with the variable of the next section.

- Each build answered a chat, a stream, `/v1/messages`, `/v1/completions`, `/v1/responses`, a question about a picture and a tool call correctly.
- **Contexts.** Ultra, UD-Q4_K_XL and Compact are as fast at 256K as at 128K, and pass prompts of 199K tokens. By the rule of Phase 12, all three get 256K as their stored context. The values for 24 GB cards wait for the RTX 4090.
- **Ultra has almost all of its experts on the card** (99.5% of the requests for one), and is still slower than UD-Q4_K_XL, which is the GGUF format.
- **Muse Glimmer always thinks.** With a limit of 60 tokens, the three answers to a prompt of 27K were empty. With 3,000, the same prompt and two of 103K passed. It reads much slower than Qwen4, and the draft helps with code (591 of 2,039 tokens used) but little with prose (347 of 5,218).
- **Its thinking levels are real.** Three questions, one answer for each level, all correct. Low, medium, high and xhigh gave 113, 489, 543 and 611 thinking tokens for the first question, and more characters of thinking with each level for the two others. None and minimal count as low.
- Not tested here: Muse Glimmer UD-Q4_K_XL from the user's library, step 4 of Phase 12. It is in [the test on two cards](#asmodean-one-model-on-two-cards-2026-12-30).

### Release 2.80.0 after a newer build

Going back to 2.80.0 with files in `models/strata` makes that release list them as llama.cpp models, because it does not know the folder. Nothing breaks. The entries go when the files are deleted.

### Toolchest could not be reached

**A fault of the fix of the day before, fixed.** Toolchest drops connections that arrive at its address on the network of Strata's containers. Rootless Podman passes on the published port from inside toolchest's own container, to one of the container's addresses, which it picks by chance at each start. When that was the closed address, every request from the LAN was dropped after the first start of an instance. Such a connection has the same address at both ends, and toolchest accepts it now. With the port on the closed address, 60 of 60 requests pass, and the Strata container still gets no answer. The test on baphomet could not show this, because Docker does it in another way.

### The memory fault

| Build, context | Prompt | Without the variable | With `STRATA_R9700_Q4_PF_SEL_H16=0` |
| --- | --- | --- | --- |
| Compact, 128K | 101K tokens | 2 of 3 pass | 9 of 9 |
| Compact, 256K | 199K tokens | not tested | 6 of 6 |
| UD-Q4_K_XL, 128K | 101K tokens | 3 of 3 | 6 of 6 |
| UD-Q4_K_XL, 256K | 101K and 199K tokens without it, 199K with it | 4 of 6 pass | 6 of 6 |

- So it is not a fault of Compact alone. In [Strata issue 11524](https://github.com/Niko1221/Strata/issues/11524), it hit Balanced with prompts of 18K tokens: 12 of 30 passed without the variable and 30 of 30 with it. Our own runs are too few to prove it alone, and they agree with theirs. Strata 0.2.45 has a correction, which we did not test.
- Reading is about 9% slower with the variable (6,620 against 7,260 tokens/s for Compact), and writing is the same.
- Toolchest sets it for every Qwen4 instance with an image for RX 9000 cards before 0.2.45, not only for the tested builds. A value that the user sets stays.

### Huge pages

The correction from baphomet, `NUMPY_MADVISE_HUGEPAGE=0`, makes a first prepare slower: 211 s for Compact with it and 124 s without. Toolchest now sets it only while a Strata instance runs.

## baphomet, host install with Docker, 2026-12-30

Phase 14, with the build of its branch. Same machine as above (RTX 5080, Docker 29.10.2, Ubuntu 24.04). The container install was stopped, and a user install had its own settings, data and models folder. `./setup.sh install --host --from-source --radiance-socket --yes` took 5 s and needed no sudo. It passed over Podman 4.9.3, which is too old for NVIDIA, and took Docker. Compact, 64K, image input on the GPU, the draft model on.

| Step | Result |
| --- | --- |
| **Get Strata**, download Compact | Pass |
| **Add** | 85 s, 5.9 GB of prepared files |
| **Start** | 12.3 s until it is ready, 14.7 GiB of VRAM |
| Address | The container's own, `172.20.0.2:8080`. The host listens on no new port, and the dialog has no Port field |
| Chat, stream, `/v1/messages`, `/v1/completions`, `/v1/responses`, picture, tool call | All correct |
| Speed | Prose 180 tokens/s, code 230. A prompt of 37,608 tokens at 8,850 tokens/s. Same as in the container install |
| **Another address after a stop** | Pass. With `.2` taken by another container, Strata got `.3`, and toolchest found it |
| **Idle stop**, then a request | Stopped after 105 s. The request woke it at another address and had its answer after 12.6 s |
| **`systemctl --user stop`** with the model loaded | 2.1 s, no container left, the card empty |
| **`kill -9`** of toolchest with the model loaded | The service starts again by itself, and the left container is gone after 6 s |
| **Delete** | Pass. The instance's folder and 6.4 GB of prepared files are gone |
| **A network of the same name with internet access** | The start is refused, with what to do. After its removal, toolchest made its own and Strata started |

**What the container can reach.** No name can be looked up. There is no route to the internet, the router, the machine's LAN address or Docker's default network. On the network's own address of the host, toolchest closes the connection without an answer, and SSH answers. So the gap that the guide describes is there: programs of the host that listen on every address can be reached.

**Podman 4.9.3** is refused at a save, with the versions that work. **A fault, fixed:** "Get Strata" still downloaded the image of 4 GB for it.

Rootless Podman with an NVIDIA card was not tested, because Ubuntu 24.04 has no Podman 5.4. Rootless Docker and Docker Desktop are covered by tests with a fake engine only.

### The container install again

The guard against calls from Strata's containers now closes the whole network and not only toolchest's address, so the same build ran as a container install too, on the same day.

- Start in 12.3 s, chat, stream and a picture pass. Prose 172 tokens/s, code 233.
- The Strata container gets no answer from toolchest, by its name or by its address. 60 of 60 requests from the LAN and 20 of 20 from the machine itself pass.
- `docker stop` of toolchest with the model loaded takes 2.6 s and leaves no container.
- **Basalt is unchanged.** Its container has the same settings as with the build before. Only the limit for core dumps is new, from another change.
- **A trap, now in the guide:** Docker removes a network while a stopped container is still attached to it, and that container does not start any more. `./setup.sh down` removes the container first, so the steps in the guide are safe.

## asmodean, host install with rootless Podman, 2026-12-30

The same test on the second R9700, with rootless Podman 6.2.1 on Fedora (SELinux on). The installer took 14 s and needed no sudo. Compact, 64K, image input on the GPU, the draft model on.

| Step | Result |
| --- | --- |
| **Add** | 123 s, 5.9 GB of prepared files |
| **Start** | 13 to 16 s until it is ready, 20.8 GiB of VRAM |
| Port | `127.0.0.1:8081`, the first of the generation port range. The LAN cannot reach it. The dialog has the Port field |
| Chat, stream, `/v1/messages`, `/v1/completions`, `/v1/responses`, picture, tool call | All correct |
| Speed | Prose 105 tokens/s, code 177. A prompt of 37,652 tokens at 6,870 tokens/s |
| **Idle stop**, then a request | Stopped after 101 s, and the answer came 15.5 s after the request |
| **`systemctl --user stop`** with the model loaded | 1.7 s, no container left, the card empty |
| **`kill -9`** of toolchest with the model loaded | The service starts again by itself, and the left container is gone after 7 s |
| **Delete** | Pass. No files, containers or volumes are left |

**What the container can reach.** Nothing: no names, no internet, no router, and nothing of the host. There is no gap here, because the host has no address on a network of rootless Podman.

### The container install with the new guard

- **The difficult case passes.** Rootless Podman sends the requests from the LAN to one of the addresses of toolchest's container, by chance. After the eighth restart that was the address on the closed network. 60 of 60 requests from the LAN and 20 of 20 from the machine passed, and the Strata container got no answer from toolchest, by name or by address.
- llama.cpp ran at the time and answered the Strata container on port 8080. That is the gap that the guide describes.
- **Radiance is unchanged.** The same instance ran with release 2.80.0 and with this build. Its container has the same settings, apart from the new limit for core dumps, and it answered a chat both times.

ACE Music on compute2 is not checked with this build.

## asmodean, benchmarks, 2026-12-30

One job measured the same file, Qwen4-35B-A3B UD-Q4_K_XL, on both engines with a context of 128K: llama.cpp v1.1.1 on the first R9700, with MTP and `ngram-map-k`, and Strata 0.2.44 on the second one, with its draft model. No expert layers were on the CPU. The KV cache was `f16` on llama.cpp and Strata's default `int8`.

| Preset | Prompt | llama.cpp reads | Strata reads | llama.cpp writes | Strata writes |
| --- | ---: | ---: | ---: | ---: | ---: |
| `internal-standard` | 140 | 717 | 1,014 | 83 | 149 |
| | 433 | 1,733 | 2,327 | 84 | 141 |
| | 1,619 | 2,834 | 5,714 | 80 | 137 |
| `internal-long-ctx` | 25,159 | 3,420 | 7,668 | 94 | 177 |
| `benchy-quick` | 512 | 1,394 | 2,650 | 69 | 118 |

All speeds are in tokens per second.

**Against the hand test.** In the two internal presets, Strata is 16 to 50% faster than the 118 tokens per second of `hand-test.md`, which is more than the plan allows without a reason. The reason is the text. With a draft model the speed depends on how easy the next words are to guess, and the presets ask for something else than a story. The prompts of the hand test give the old numbers again:

| Prompt, temperature 0.7, three answers each | Strata | Hand test | llama.cpp v1.1.1 | Hand test |
| --- | ---: | ---: | ---: | ---: |
| Prose | 118 | 118 | 69 | about 69 |
| Code | 179 | 163 | 94 | about 94 |

**Several requests at once** (`benchy-concurrency`, prompts of 2,048 tokens). The instance has one slot, so Strata answers one request after the other.

| Requests | llama.cpp writes in all | Strata writes in all |
| ---: | ---: | ---: |
| 1 | 83 | 122 |
| 4 | 131 | 102 |
| 8 | 100 | 103 |

**The job itself**

- A stopped instance starts for the job and stops after it. An instance that was running keeps its container. Quick Benchmark took 26 s with the start and 3 s without it.
- Cancelling while the model loads frees the card, and the instance is stopped 3 s later.
- An unknown instance, an unknown model and the echo preset are refused with a reason.
- The job table, the detail, the comparison, the CSV and JSON files and both forms show the engine, the image and the quant.

**Fixed after the first run.** llama.cpp took the first 13 tokens of most prompts, the start of the chat template, from its cache, and toolchest used the rest as the length of the prompt. So the same prompt had 420 tokens on one engine and 433 on the other, and the comparison said that the runs had measured different prompts. Results are now grouped by the whole prompt.

## asmodean, one model on two cards, 2026-12-30

Phase 15 at `c0249db6`, on two R9700 cards with rootless Podman and Strata 0.2.44. The model was Muse Glimmer 1.5 30B UD-Q4_K_XL from the user's library, with a context of 128K, the draft model and the image file on the GPU.

| Cards | VRAM | Prose | Code | Read 18K | Read 72K | Save | Load |
| --- | ---: | ---: | ---: | ---: | ---: | ---: | ---: |
| Both | 10.5 + 11.2 GiB | 45 | 132 | 1,280 | 1,010 | 4 s | 16 to 22 s, the first time 66 s |
| One | 20.1 GiB | 52 | 146 | 1,250 | 985 | 3 s | 14 s |

Speeds are tokens per second at temperature 0. So one card writes 10 to 15% faster when the model fits, and both read a prompt at the same speed.

- **The Main card is the chosen one.** With card 1 as the Main card, card 0 had 10.5 GiB and card 1 had 11.2 GiB. With card 0 as the Main card, it was the other way round. The run configs had `[0, 1]` and `[1, 0]`, with `"gpu_order": "as_given"`.
- On both cards, the model answered a chat, a stream, `/v1/messages`, `/v1/completions`, `/v1/responses`, a question about a picture, a tool call and two long prompts correctly.
- **Changes on a running instance**: another Main card, from two cards to one, and from one card to two. Each one restarted it with the right cards.
- **Swift Inkling 2 Mini Q4_K_M runs on two cards too**, with 8.4 and 11.7 GiB, at 57 tokens per second without a draft model. Strata puts half of its experts on each card.
- **Qwen4-35B-A3B UD-Q4_K_XL is refused** with "Strata runs this model on one GPU only. Choose one GPU." That took 70 s, next to another preparation. The new files, about 24 GB, were gone afterwards, and nothing was stored.
- Two requests at the same time on two cards are refused before anything is prepared.
- **Holds.** With another instance on card 0, the start is refused with "GPU 0 holds two15 (Strata)", and card 1 stays empty. An idle llama.cpp model on the cards is unloaded.
- With **Start with llama-toolchest**, the instance came back on both cards after a restart of toolchest.
- The row shows both cards and 21.7 GiB of VRAM, which is the sum. Right after the load it can show less for up to 3 seconds, until toolchest reads the cards again.

Two NVIDIA cards are in the next section.

## compute2, one to three NVIDIA cards, 2026-12-30

`main` at `0af30e7f` on three RTX A4000 (16 GB, `sm_86`, driver 595.112.13) with rootful Docker 29.10.2 and Strata `0.2.44-cuda13`. The cards have PCIe 4.0 links with 4, 8 and 8 lanes. All models had a context of 65,536. The Inkling and Qwen3.6 files are the user's own IQ4_NL builds, which Strata runs as custom builds.

| Model | Cards | VRAM | Prose | Code | Read a prompt | Load |
| --- | --- | ---: | ---: | ---: | ---: | ---: |
| Muse Glimmer 1.5 30B UD-Q4_K_XL | 1 | 13.9 GiB and RAM | 15 | 16 | 18K at 129 | 17 s |
| | 1, 2 | 10.7 + 10.0 GiB | 37 | 108 | 18K at 715, 41K at 666 | 11 s |
| Inkling 2 Mini IQ4_NL | 1 | 11.7 GiB and 19 GiB of RAM | 43 | 41 | 20K at 437 | 53 s |
| | 1, 2 | 9.5 + 11.2 GiB | 41 | 41 | 20K at 510 | 15 s |
| | 0, 1, 2 | 7.3 + 8.1 + 6.3 GiB | 40 | 40 | 20K at 504 | 29 s |
| Qwen3.6-35B-A3B UD-IQ4_NL | 1 | 14.1 GiB and 18 GiB of RAM | 75 | 82 | 25K at 337 | 29 s |
| | 1, 2 | 14.1 + 10.6 GiB | 62 | 88 | 25K at 138 | 71 s |

Speeds are tokens per second at temperature 0, one run each.

- **Glimmer gains the most from a second card.** On one, part of it is in RAM, and Strata leaves the draft model off: its rule wants 15 GB, and an A4000 with ECC has 14.99.
- **Qwen3.6 reads a prompt more slowly on two cards.** Strata uses the second one as a helper (`--peer-device 1`) and does not split the model.
- **The Main card is the chosen one.** Another Main card moved the 10.7 GiB of Glimmer to the other card. The run configs had `[0, 1]` and `[1, 0]`, and Qwen3.6 had the Main card first, as its engine wants. The container got the chosen cards and no others.
- The three models answered chats and long prompts correctly on one card and on two, and a tool call on two. Glimmer read a picture on one card and on two. Qwen3.6 read one on one card, with the right image file.
- **Holds.** While Strata had cards 1 and 2, a sound job for card 1 failed with "ink (Strata, whole GPU)", and a small llama.cpp model did not load. While MOSS had card 1, Strata did not start. An idle llama.cpp model was unloaded for it.
- Two requests at the same time on two cards are refused.
- **ACE Music** works with the code that it now shares with Strata: a song of 30 s took 26 s.

**Fixed after the test**, and tried there again:

- Strata takes only its own choice of image file for some models. With another one, setup tried to download it and told the user to check the internet connection of the computer. The message now names the file and says what to do. For Inkling, setup went on without images and toolchest said nothing. Now it does.
- Toolchest said "Strata found no draft model for this file" when the file was there and Strata had left it off.

compute2 has the build, the settings, the models and the running instances from before the test.

## Rented RTX 4090 with toolchest, 2026-12-30

A virtual machine from Vast.ai: 30 threads of an EPYC 7532, 73 GB of RAM, PCIe 4.0 x16, Ubuntu 22.04, Docker 28.1.1, driver 580.95.05. **The card is an RTX 4090 that somebody changed to 48 GB** (49,140 MiB, `sm_89`). So the test has two parts: the whole card, and a card with 24 GB. For the second part, a small program kept half of the memory, so that 24,180 MiB were free, and a test build of toolchest told Strata's setup that the card has 24,564 MiB. The run configs are the same in both parts.

`main` at `94a7b730`, installed with `setup.sh` as a container, Strata `0.2.44-cuda13`, one request at a time, the draft model on, images on the GPU.

| Build, with 24 GB | Context | Save | Load | Prose | Code | Read 104K | Read 230K | VRAM | RAM |
| --- | ---: | ---: | ---: | ---: | ---: | ---: | ---: | ---: | ---: |
| UD-IQ4_XS | 256K | 122 s | 29 s | 286 | 450 | 9,900 | 8,940 | 23.1 GiB | 28 GiB |
| Muse Glimmer GSQ-RCO-IQ3_S | 64K | 8 s | 65 s | 85 | 277 | - | - | 21.5 GiB | 5 GiB |
| Muse Glimmer GSQ-RCO-IQ3_S | 256K | 5 s | 21 s | 85 | 277 | 3,550 | 2,840 | 22.6 GiB | 5 GiB |
| Balanced | 256K | 268 s | 52 s | 22 to 102 | 32 to 60 | 6,500 | 5,000 (240K) | 23.0 GiB | 8 GiB |

- Each build answered a chat, a stream, a question about a picture and a tool call correctly. UD-IQ4_XS and Glimmer also answered `/v1/messages`, `/v1/completions` and `/v1/responses`.
- **Contexts.** All three start with 256K on 24 GB and pass prompts of 230K tokens. With 23,000 MiB free, as with a desktop on the card, UD-IQ4_XS and Glimmer still pass. By the rule of Phase 12, all three get 256K as their stored context.
- **UD-IQ4_XS fits completely**, also at 256K: all 10,240 experts are on the card, and the speed is the same as on the whole 48 GB. Strata keeps 32,768 tokens of the conversation on the card and the rest in RAM.
- **Balanced depends on the processor.** 8,313 of its 10,240 experts are on the card. The first rented machine wrote 174 (prose) and 136 (code) with almost the same number. This virtual machine shows 30 sockets with one core each, and Strata warns about that. It stays on the list, after UD-IQ4_XS.

### Long prompts (Strata issue 11872)

The report is about Windows: with `--prefill` 4,096 or more, prompts of 220K to 248K tokens stall or crash now and then. Toolchest's run configs have `--prefill 4096` and the draft model on. So we sent new random text again and again, with a temperature of 1.0 and an answer of 400 tokens:

| Build | Prompts | Result |
| --- | --- | --- |
| UD-IQ4_XS | 14, of 238K to 254K tokens | All correct, no restart of the engine. Reading 7,830 to 8,730 tokens per second, writing 198 to 221 |
| Balanced | 4, of 239K to 244K tokens | All correct, no restart of the engine. Reading 4,890 to 5,140, writing 18 to 21 |

The fault did not show on Linux, so toolchest offers 256K for `sm_89` too. Strata 0.2.47 has a limit against it on Windows.

### Fixed after the test

- **The installer stopped on Ubuntu 22.04** when the key of the NVIDIA repository was there from an earlier install: `gpg` asks before it replaces a file. It replaces it now.
- **Toolchest's container did not start with Docker 28.1**: "could not select device driver "cdi"". Docker has CDI devices off before 28.3, and the compose file for NVIDIA needs them. `setup.sh` now turns them on, and `setup.sh doctor` shows it. The message for an instance says it too.
- **"Scan again" did not find a GGUF file that was copied into the models folder by hand.** It now looks for new files first.

### Other results

- A download of 37.7 GB through toolchest, next to a second one of 32.9 GB, and both files passed the checksum.
- Deleting a model is refused while an instance uses it. Deleting the instance also freed its 21 GB of prepared files.
