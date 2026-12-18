# Phase 03 — Field test on compute2 (results)

**Date:** 2026-12-18. **Build:** PR #954 (`2.74.1-acemusicnv-test2`, with the network fix below), swapped into the release container after `setup.sh quick --radiance-socket`.

**Machine:** compute2, RTX A4000 GPU 2 (15,352 MiB), NVIDIA driver 595.112.13, Docker 29.10 (rootful) with NVIDIA Container Toolkit 1.20.2, container install. The other generation instances on GPU 2 (video, video upscale) were stopped; GPUs 0 and 1 were idle.

## Before the test

- **Driver.** compute2 was on Debian's 550 driver (CUDA 12.4), and the CUDA image needs 580+. The user updated it to 595.112.13 from NVIDIA's repository. Two problems on the way:
  - `nvidia-smi` is in `nvidia-driver-cuda`.
  - `/etc/modprobe.d/nvidia.conf` existed only as `.dpkg-new`, so `nouveau` took the cards until the file was moved and the initramfs was rebuilt.
- **Old compat files.** The toolchest container had 14 old `ld.so.conf.d` compat files from the 550 days, which made programs load CUDA 12.8's compat `libcuda` first. They were removed.
- **Engine socket.** `setup.sh` never offered the engine socket on NVIDIA. Fixed in #954, then run with `--radiance-socket`.

## Set, instance, first start

- **Set:** downloaded through `/api/gen/models/catalog/acemusic-v1-flash/download` in 110 s.
- **New instance on GPU 2:** image `ghcr.io/tmac1973/acemusic-cuda:v0.1.2`, reservation 11 GiB.
- **First start:** the image pull took 146 s, and the instance was *running* 334 s after the start (about 188 s after the pull).
- **Container:**
  - `DeviceRequests: [{"Driver":"cdi","DeviceIDs":["nvidia.com/gpu=2"]}]`.
  - It is on the `llama-toolchest-radiance` network with no published port.
  - It has no `ROCR_VISIBLE_DEVICES`.
  - `nvidia-smi -L` inside shows one GPU, with GPU 2's UUID.
- **Memory:** GPU 2 held 5,973 MiB with the service idle.
- **Warm start:** 78 s.

### Found: the first start dropped the request that started it

The start request got no HTTP answer, although toolchest logged a 200.

**Cause:** this was the first time toolchest needed the shared container network.
- It created `llama-toolchest-radiance` and connected its own container to it.
- Docker 28+ then moved the container's default route to the new network (`eth1`), because both networks had gateway priority 0.
- The reply to the open connection took the new route and was lost.
- Every later request arrived through the new network's gateway.

Podman did not show this on asmodean.

**Fix (#954):** `ConnectNetwork` sends `EndpointConfig.GwPriority: -1`.

**Checked live:**
1. I removed the network and deployed the fix.
2. On the next start, the request got its 200.
3. The toolchest container joined with priority -1, and its default route stayed on `eth0`.

Older Docker and Podman ignore the field.

## Measure

Measure made a 3-minute instrumental in batch mode: peak **8,853 MiB**, reservation **10 GiB** (the R9700 measured 10,044 MiB and got 11 GiB). The 11 GiB default stays: it covers both vendors before Measure.

## Songs

| Test | Result |
| --- | --- |
| 600 s instrumental (streaming) | succeeded in 563 s, start of the instance included; file 600.0 s |
| 180 s song with lyrics (batch, WAV) | 120 s; the model wrote 166 s (planned 180) |
| No duration | 158 s; the model chose 181 s |
| Cover source, 60 s with lyrics | 49 s; score 940 bytes |
| Cover of the job | 38 s; same tempo (112) and key |
| Cover of the score edited to 90 BPM | 39 s; result at 90 BPM |
| Retake source, 120 s | 85 s |
| Retake at 30 s | 58 s; 0–29.5 s: 12% of level; 31–119 s: 132% |
| Instance stopped, then a retake at 60 s with no `model` | 120 s with the start; 0–59.5 s: 14%; 61–119 s: 126% |
| Smoke test, 30 s song, warm (by hand, #953) | 26 s; peak 8,491 MiB |

The retakes keep the start and write the rest again, as on AMD. The kept part differs a little more from the source than on the Radeon cards: 12–14% of level here, against 1–6% there. CUDA is the likely cause, because it does not compute exactly the same numbers again when it decodes the kept part. The docs say so.

## ACE-Step routes and the library

- The routes were not run again here; #951 tested them, and this PR does not change them.
- **Library clean-up:**
  - Deleting job X while the instance ran removed its song (11 → 10 songs).
  - Job Y was deleted while the instance was stopped. The next start removed Y's song, and the new song was added (10 songs, as expected).

## Eviction, cancel, stop

- **Eviction, both ways**, against `seedvr2-7b-sharp` (14 GiB reservation) on GPU 2:
  - The upscale job stopped ACE Music. SeedVR2 was running 11 s later, and the upscale succeeded.
  - The next song stopped SeedVR2 and started ACE Music again. It succeeded in 126 s, with the start.
- **Cancel:** a 600 s song cancelled 20 s into synthesis ended `cancelled`. The next 20 s song succeeded in 50 s.
- **Stop:** no ACE Music container was left, and GPU 2 was back to 4 MiB.
- **CDI error:** Docker answers "CDI device injection failed: unresolvable CDI devices nvidia.com/gpu=9". The answer contains "CDI", so `AceMusicCDIHint` adds the `nvidia-ctk cdi generate` advice. A unit test covers the rest of the path.

## Left as it was

- compute2 runs `2.74.1-acemusicnv-test2` (#954 with the network fix). The release binary is kept as `/usr/bin/llama-toolchest.release-2.74.1`.
- ACE Music and SeedVR2 are stopped, and all three GPUs are free.
- The ACE Music instance and its set stay installed. The test jobs are still in the job list; they are pruned in the usual way.
- `~/acemusic-test` (the model copy and the smoke test script from #953) is still on compute2, about 10 GB.
