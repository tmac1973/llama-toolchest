# Radiance field test: container install on asmodean (#746, Phase 10)

Run on 2026-11-30 on asmodean: Fedora 44, rootless Podman 6.2, 2× AMD Radeon AI PRO R9700 (gfx1201, 32 GiB), Ryzen 9 5950X. GPU 0 also drives the desktop.

- toolchest: `main` at 73dc2bd (after Phase 09), swapped into the container as 2.69.0-main-73dc2bd. From step 5 on, the build of the fix branch for finding 1 (2.69.0-readyprobe-test).
- Radiance image: `stilldeadcode/radiance:2.4.1` (newest Hub tag), and 2.4.0 for step 6.
- Models: Inkling 2 Mini IQ4R-V4 (moved by hand into `rad/StillDeadcode--inkling-2-mini-iq4r-v4/`), MiniCPM5-2B IQ8R (downloaded with the starter's Download button).

## Results

| Step | What | Result |
|---|---|---|
| 1 | Prepare: `radiance-test` already gone, `radiance` endpoint deleted, checkout on `main`, `setup.sh down` / `up --container`, binary swapped, Radiance switched on | Pass. toolchest joined `llama-toolchest-radiance` when the switch went on. |
| 2 | `rad0` on GPU 0 with the Inkling starter, next to `ltx25-distilled` on GPU 1 | Pass (see below) |
| 3 | `setup.sh down` / `up --container` while `rad0` runs | Pass |
| 4 | GPU holds | Pass. Finding 2 (wording). |
| 5 | `rad01` on GPUs 0+1: Inkling at tp 2 and MiniCPM5-2B | Failed at first (finding 1), passes with the fix |
| 6 | Image change, roll back, a tag that does not exist | Pass |
| 7 | Adoption | Pass |
| 8 | Config check and reload | Pass |
| 9 | Switch off | Pass |
| 10 | Restore | Done: `ltx25-distilled` runs on GPU 1, the Radiance switch is off. |

### Step 2: one GPU next to a generation instance

- The dialog listed the Hub tags (2.4.1 newest) and greyed out GPU 1, with "In use by ming-image (generation)." The image was already on the machine, so the save went straight to the check, which passed.
- Start to `running`: 13 s.
- `rocm-smi`: 31.4 GiB used on GPU 0, 0.06 GiB on GPU 1. Radiance takes nearly the whole card; the plan's "~21 GB" was the first manual test's number.
- `podman inspect`: `ROCR_VISIBLE_DEVICES=GPU-076bfd618766e98c` (GPU 0's KFD unique ID), only on the `llama-toolchest-radiance` network, no published ports.
- Server page: `running`, and the fleet row `inkling-2-mini resident 30.3 GiB 0 0`.
- `/v1/models`: `inkling-2-mini`, owned by `radiance:rad0`.
- `bench.py` through `:3000` (temperature 0, 400 tokens), against the #746 manual run:

| Test | #746 (direct) | Now (through toolchest) |
|---|---|---|
| essay, tg tok/s | 118–130 | 118.0 / 128.9 |
| code, tg tok/s | 200–228 | 202.8 / 208.9 |
| math, tg tok/s | 291 | 292.1 / 291.5 |
| 7.5K prompt, pp tok/s | 6465 | 6522 |
| 22K prompt, pp tok/s | 5971 | 6031 |

  All within 2 %.
- `ltx25-distilled` started on GPU 1, and a 49-frame 768×512 video job succeeded in 56 s.

### Step 3: re-creation

`setup.sh down` left `rad0` running. After `up --container` and the binary swap, the new toolchest container was on `llama-toolchest-radiance` and `llama-toolchest_default`, and `rad0` was `running` with the same container ID and start time. The fleet still showed `inkling-2-mini resident`.

### Step 4: GPU holds

- `ming02` (generation, pinned to GPU 0): refused at start with "only 0.0 GiB is left after … rad0 (Radiance, whole GPU), the GPU memory margin 1.0 GiB".
- MiMo-V2.6-Distill-Qwen-9B, whose config pins it to GPU 0 (`tensor_split 1,0`): refused with `insufficient_vram`, naming `rad0 (Radiance, whole GPU)`. The message said the memory was "reserved for generation backends that are kept running or are forks" (finding 2).
- After `rad0` stopped, both started.

### Step 5: tp 2

- MiniCPM5-2B, 3.27 GB, downloaded from the starter row's Download button in about a minute. When it finished, the row picked the file by itself.
- GPU 0 was greyed out in the dialog while MiMo was loaded but idle there (finding 6). A router restart unloaded it.
- The check passed. Radiance loaded MiniCPM5-2B in 1.8 s and Inkling at tp 2 in 9.5 s (14.06 GiB per card), and said the two cards reach each other's memory directly. toolchest still showed `starting` (finding 1).
- With the fix: `running`, and the peer-to-peer line shows (with Radiance's log prefix, finding 3). Chat answered on both models (Inkling tp 2: 273 tok/s; MiniCPM5-2B: 510 tok/s on a short answer).
- `POST /admin/models/minicpm5-2b/park`: the fleet table showed `parked 5.8 GiB`, and `/v1/models` showed `unloaded`. The context size (131072) stayed, once toolchest had seen the model loaded (finding 5).

### Step 6: image change and roll back

- Edit `rad0` to 2.4.0: the dialog showed the pull layer by layer, then the check. The container was replaced and runs 2.4.0, with `prev_image` 2.4.1.
- Roll back: 2.4.1 runs again, `prev_image` 2.4.0.
- Other image `stilldeadcode/radiance:9.9.9`: the dialog shows "manifest unknown (HTTP 404)" and stays open. The running container is untouched.

### Step 7: adoption

- With `inkling-2-mini` resident and `loads` 1: `podman restart llama-toolchest`. Afterwards `rad0` is `running`, same container, `loads` still 1, still resident.
- toolchest stopped, `rad0`'s Inkling `max_model_len` changed to 32768 in `config/radiance.json` by hand, toolchest started: the log says `Removing Radiance container … reason="config changed"`, then `auto-started Radiance instance`. New container, `max_model_len` 32768.

### Step 8: config check and reload

- `bogus-key: 1` in the entry's YAML: the save is refused with Radiance's message, "radiance.check.yaml:9: models.inkling-2-mini.bogus-key is not a key".
- `max_model_len` 32768 → 65536 on the running instance: Radiance's log says `reload: … applied, 1 model(s)`, and the container ID is the same. The model reloads on the next request with 65536.

### Step 9: switch off

Radiance off: the `rad0` container is removed, GPU 0 drops to 0.4 GiB used, and the GPU map shows no Radiance.

## Findings

1. **An instance with several models never became `running`.** Radiance's front passes `/ping` on to one model, and refuses it with 400 when the request names no model and there are several. The manager waited for a 200 on `/ping`, and would have stopped the instance after 15 minutes. Fixed in #773: the manager asks `/v1/models`, which the front answers itself without loading anything.
2. **The refusal of a router model called the Radiance instance a generation backend or fork.** Fixed in #774: the message says "generation backends …, forks and Radiance instances", and the names in brackets say which.
3. **The peer-to-peer line kept Radiance's log prefix** ("I[inkling-tp2] device: the 2 cards …"). Fixed in #774.
4. **`GET /api/radiance/models` and `/repo` answered with Go field names** (`Path`, `SizeBytes`, `UsedBy`) instead of snake_case. Fixed in #774.
5. A parked or cold model shows no context size in `/v1/models` until toolchest has seen it loaded once. It could fall back to the entry's `max_model_len`. Left as it is.
6. An idle router model on a GPU greys that GPU out in the Radiance dialog, and a Radiance start would be refused. Fork instances behave the same. Left for the user to decide.
7. The download state of a finished starter reports the starter's listed size (14.4 GiB for Inkling), not the file's size on disk. Cosmetic; left as it is.

## Left for later phases

- RDNA3 GPUs (not on hand).
- The host install (Phase 11) and its sandbox test.
- The media routes (Phase 12).

## Release test (Phase 13)

Run on 2026-11-30 with `main` at a901e19 (all of Phases 01–12 and the fixes #773–#778), swapped in as 2.69.0-main-a901e19.

| Test | Where | Result |
|---|---|---|
| Image generation through a Radiance instance | asmodean | Pass |
| A generation instance's model on the same route | asmodean | Pass |
| Regression: one-GPU serve, tag change and roll back, adoption | asmodean | Pass (one upstream observation) |
| Host install with the socket question, one instance, chat | workstation | Pass after a fix (#779) |
| No Radiance on NVIDIA | compute2 | Pass |
| Engine path on Docker (no GPU) | compute2 | Pass |

### asmodean

- The Qwen-Image 2.1 Turbo starter (17.3 GB) downloaded at about 150 MB/s. Adding it to `rad0` in the Edit dialog passed the check and reloaded Radiance with the same container.
- `POST /v1/images/generations` with `model: qwen-image-turbo` through `:3000`: a 1024×1024 PNG of the prompt in 20 s. The traffic viewer showed target `radiance:rad0`.
- The same route with `model: ming-image` went to sd-server, in GPU 1's queue (512×512 in 50 s), and nothing reached Radiance.
- Regression:
  - `ROCR_VISIBLE_DEVICES` is GPU 0's ID.
  - On a fresh `rad0`, `bench.py` matched Phase 10: code 199–225, math 290, essay 118–129 tok/s; prompt 6461 (8K) and 5986 (24K) tok/s.
  - Edit to 2.4.0: pulled, checked, replaced, `prev_image` 2.4.1. Roll back to 2.4.1. `9.9.9`: "manifest unknown (HTTP 404)" in the dialog, container untouched.
  - `podman restart llama-toolchest`: same container, `loads` unchanged, model still resident.
- **Observation (Radiance, not toolchest):** right after the image model had run and parked in `rad0`, Inkling's generation was slower: code 179 and math 223 tok/s instead of about 205 and 290, with fewer drafted and accepted tokens. Prompt speed was unchanged. A restart of `rad0` brought the speed back. The Radiance guide's troubleshooting mentions it.
- Restored: Radiance off, no Radiance containers, `ltx25-distilled` running on GPU 1.

### Workstation (host install)

- `./setup.sh install --host --from-source --radiance-socket -y` upgraded the user install (dev-cadd4bf → main) and wrote `Environment=LLAMA_TOOLCHEST_ENGINE_SOCKET=/run/user/1000/podman/podman.sock` into the unit override.
- **Finding:** `podman.socket` had been stopped earlier, which leaves its socket file behind. setup.sh checked only that the file is a socket, took it as working, and did not start the unit. Fixed in #779: setup.sh now asks the engine's `/_ping`. With that build, the same command started and enabled `podman.socket`.
- A MiniCPM5-2B instance on the RX 9070 XT got port 8082 (8081 belongs to a generation instance). It started on the host network, listening on `127.0.0.1:8082`, and answered a chat through toolchest ("5", 482 tok/s). Stop and Delete left nothing in `podman ps -a`.
- Left as is: the user install runs the #779 build, the Radiance switch is off, `podman.socket` is enabled, and MiniCPM5-2B (3.3 GB) is in `~/.local/share/llama-toolchest/models/rad/`.

### compute2 (NVIDIA, Docker 29.9.3)

- Settings has no Radiance switch and the Server page no Radiance section. With `radiance_enabled` forced on through the API, the instance routes still answer that Radiance is switched off.
- setup.sh gives the socket only on ROCm installs, so its Docker path cannot run here. Instead, `TestLiveNoGPU` (new, build tag `live`) ran in a throwaway container with the Docker socket and a `/data` volume. It passed:
  - placement from the container's own inspect (rootful Docker, GPU groups by GID);
  - `llama-toolchest-radiance` created and joined;
  - models and config mounted from the volume with subpaths;
  - image pulled; `--check` passed, and a bad key was refused with Radiance's message;
  - the server container created from the real spec.
- Cleaned up: the network, the volume and the 1.34 GB image were removed. compute2 runs 2.69.0-main-a901e19 (the earlier build is kept in the container as `/usr/bin/llama-toolchest.2.69.0-main-a697ca2`).

## Not covered

- RDNA3 GPUs (none on hand).
- A system (root) host install, and SELinux on a host install (unit tests only).
- A Radiance instance actually serving through Docker (no AMD GPU on a Docker host).
