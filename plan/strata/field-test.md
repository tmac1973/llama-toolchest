# Field test of Strata's image

The results of `check/run.sh`, one section for each machine. The decision of Phase 01 needs the RTX 4090. The other machines show that the script and the image work.

| Machine | Card | Result |
| --- | --- | --- |
| asmodean | Radeon AI PRO R9700, 32 GB | UD-Q4_K_XL passes all checks. Compact crashes with long prompts |
| compute2 | RTX A4000, 16 GB | Not run yet |
| baphomet | RTX 5080, 16 GB | Not run yet |
| Google Colab | RTX PRO 6000 Blackwell, 96 GB (Colab calls it G4) | All checks pass with three builds |
| Rented | RTX 4090, 24 GB | Not run yet |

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
- **Compact: 20 of 22 pass.** The prompt of about 98K tokens and the one of 120K end with "Memory access fault by GPU", in two different starts of the server. The 38K prompt passes. Strata answers with status 503, and starts the engine again at the next request.
- A stop during an answer took 15 to 20 s, because Strata finishes the answer. The exit status was 0.
- After `kill -9` of the script, its container and network were left, and the next run removed them. After a normal stop, nothing was left.
- Prepare without a GPU works on Radeon.

### The crash

It is a known problem of the R9700 in this version, and not of NVIDIA cards: [Strata issue 11524](https://github.com/Niko1221/Strata/issues/11524). The people there found that `STRATA_R9700_Q4_PF_SEL_H16=0` prevents it, with 30 of 30 long prompts. The [correction](https://github.com/Niko1221/Strata/pull/11448) is not in a release yet. We have not tested the setting. The option for it is `--env STRATA_R9700_Q4_PF_SEL_H16=0`.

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

## What this changes in the plan

1. **Strata's own builds need tokenizer files.** `strata scan` says that nothing is missing, but prepare ends with "the tokenizer files were not found beside the model". The four files are in `tokenizer/` of the repository (13.3 MB). Phase 04 needs a file role for them, with links in a `tokenizer` folder beside the model. Phase 09 must download them, and must not trust the scan alone.
2. **A file can change and keep its size.** Unsloth replaced the first shard of UD-Q4_K_XL on 7 December, with the same number of bytes. The key of the prepared folder (Phase 05) uses names and sizes, so it would use the prepared files of the old model. The key needs the time of the last change of each file too.
3. **Strata's own builds also get prepared files**, 6 GB for Compact, although the scan names none. The disk check of Phases 07 and 09 must count them.
4. **Phase 12** must test the R9700 with long prompts for each tested build, and store the setting above with a build when it still needs it.
