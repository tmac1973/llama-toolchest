# Strata by hand on asmodean

Date: 2026-12-27. Machine: asmodean, 2× Radeon AI PRO R9700 (32 GB, `gfx1201`), 125 GB of RAM, Fedora, rootless Podman. Image: `ghcr.io/niko1221/strata:0.2.44-rocm-gfx120x`. The phases of this plan build on these results.

## What the image needs

**Scan.** Says what a folder of files is. It needs no GPU and no network, and writes nothing. It looks at one folder and not at the folders below it.

```
/opt/strata/terminal/bin/strata scan /model --output json
```

35 folders of the model library took 10 s in one container, six at a time. `builds[]` has `family`, `model`, `state`, `can_start`, `custom`, `missing[]` (name, bytes, SHA-256, source, optional) and `prepared[]` (bytes).

**Prepare.** Checks the files, writes the prepared files and writes the run config. It needs no network. On Radeon it needs no GPU device either, because it reads the cards from `/sys`. It plans for GPU 0 unless `--gpu <n>` names another.

```
workdir     /opt/strata/terminal
entrypoint  /opt/strata/terminal/python/bin/python3
command     setup.py --yes --no-start --family qwen4-35b-a3b --model UD-Q4_K_XL
            --gguf-dir /model --data-dir /data/Strata-data --context 65536 --parallel 2
            --vision gpu --mtp on --mtp-sidecar /model/<first shard>
environment STRATA_CONTROL_INSTALL=1 STRATA_NEED_ENGINE=1 STRATA_NO_AUTO_UPDATE=1
            PYTHONNOUSERSITE=1 PYTHONPATH=/opt/strata/terminal
```

The run config is `/data/install/strata-<name>.json`.

**Serve.** Loads the model and answers requests.

```
entrypoint  /usr/bin/tini -- /opt/strata/terminal/bin/strata
command     serve --profile /data/install/strata-<name>.json --host 0.0.0.0 --port 8080
            --offline --parallel 2
environment STRATA_NO_ACQUIRE=1 STRATA_NO_AUTO_UPDATE=1 STRATA_UPDATE_CHECK=0
            STRATA_API_KEY=<key> ROCR_VISIBLE_DEVICES=GPU-<unique id>
```

## Results

| Check | Result |
| --- | --- |
| No internet from the server on an internal network | Pass |
| A second container on that network and on a normal one keeps its internet, and reaches the server by name | Pass |
| A published port on an internal network (rootless Podman) | Pass |
| The container's own address from the host (rootless Podman) | Not reachable, so the published port is needed |
| Engine files have the same checksums after a run | Pass |
| User 1000, read-only root, no capabilities, 2,048 processes, tmpfs on `/tmp` and `/run`, 2 GB of shared memory | Pass |
| Model files read-only, prepared files read-only while the server runs | Pass |
| Model files as **links** in one folder, with the library mounted beside it | Pass for Qwen4, Glimmer and Qwen3.6 |
| Prepare while only `models` and `packs` of the prepared files are read-only, and complete | Pass in 28 s, nothing written |
| The same with prepared files missing | Fails with "Read-only file system", nothing written |
| Prepare with the whole folder read-only | Refused in 1 s |
| Prepare with an unknown value for an option | Refused in 2 s, with the list of values |
| Wrong API key | 401 |
| Chat, thinking, tool call, image, `/v1/responses`, `/v1/messages` | Pass |
| Two requests at the same time | Pass, about 87 tok/s each |
| Stop when idle, and during an answer | 2 s and 5 s, exit status 0. The answer is finished first |
| Run config with `"gpu": 0`, and one card visible with `ROCR_VISIBLE_DEVICES=GPU-<unique id>` | Pass on each of the two cards |
| Prepare with `--gpu 1`, and no variable | The model loads on the second card |
| Prepare with `--gpus 0,1` | Glimmer: the run config has both cards. Qwen4 UD-Q4_K_XL: it has one card |
| Glimmer on both cards, one request at a time | Pass, 10 and 11 GB of VRAM, 52 to 73 tok/s in two short answers |
| Glimmer on both cards with `--parallel 2` | Prepare accepts it. The server then ends: "requires --gpus 1" |
| `timings` in an answer | Pass, with llama.cpp's names, such as `predicted_per_second` and `cache_n` |

**Times.** Prepare for Qwen4-35B-A3B UD-Q4_K_XL took 2 to 3 minutes the first time and 26 to 36 s later. For Qwen3.6-35B-A3B it took more than 100 s, because Strata reads the whole 23 GB file to check it. For Glimmer it took 3 s. Loading took 28 to 72 s for Qwen4 alone, and 96 s while a second model loaded. Glimmer took about 95 s alone, and about two and a half minutes on two cards. `/health` does not answer until the model is loaded.

**Memory.** Qwen4 at 128K used 28.4 GB of VRAM, and 29.3 GB with the draft model. `--vram-reserve-mib` is 512 by default.

**Speed.** One R9700, Qwen4-35B-A3B UD-Q4_K_XL, 128K context, tokens per second:

| | Strata 0.2.44 with draft model | llama.cpp b13383 with RDNA patches r578 | llama.cpp v1.1.1 | Strata, no draft model |
| --- | ---: | ---: | ---: | ---: |
| Prose | 118 | 99 | about 69 | 86 |
| Code | 163 | 136 | about 94 | 88 |
| Read a prompt of 9K | 8,100 | 4,800 | 3,500 | 8,100 |
| Read a prompt of 38K | 8,400 | 4,850 | 2,970 | 8,500 |
| Read a prompt of 120K | 8,100 | 4,500 | not measured | not measured |

The KV cache differs: Strata used its default `int8`, llama.cpp used `f16`.

## Traps

- The image's own entrypoint runs `strata launch`. It can replace engines and download models. `STRATA_NO_AUTO_UPDATE=1` stops only the engine update.
- Without `STRATA_CONTROL_INSTALL=1`, `setup.py` calls `pip`, which the image does not have.
- Without `--mtp-sidecar`, the draft model stays off, and only one line of the output says so. `strata serve` ignores `--mtp`.
- `strata serve` has no option for the GPU. The run config has it.
- `--vision` takes `yes`, `no`, `none`, `gpu` or `cpu`, and not `off`.
- Prepare needs a writable data folder, also when it writes nothing to it. Serve does not: it ran with the whole folder read-only.
- A request with a wrong model name is answered. Strata does not compare the name.

## Not tested

The images for NVIDIA and for RX 7000, Docker, Strata's own `.strata` builds, builds that Strata calls custom, and the quality of the answers.
