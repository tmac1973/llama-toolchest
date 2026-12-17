# Field test — ACE Music backend (issue #906)

Run on 2026-12-17 with main 94b8aaf (phases 01–04 merged) and the image
`ghcr.io/tmac1973/acemusic-rocm:v0.1.2`.

| | Local workstation | asmodean |
| --- | --- | --- |
| GPU | RX 9070 XT, 16 GiB (shares the desktop) | Radeon AI PRO R9700, 32 GiB (GPU 1, models only) |
| Install | Host install (scratch toolchest, rootless Podman) | Container install (rootless Podman, `llama-toolchest` container) |
| Builds tested | 8ffb25e (phase 03), d6a565e (phase 04) | 2.74.0-main-94b8aaf (binary swap) |

## Results

| Check | Local (16 GiB) | asmodean (32 GiB) |
| --- | --- | --- |
| Set download (18 files, 10,066 MiB) | Done in phase 02 | 54 s; set complete |
| First start: image pull | Pulled from GHCR; progress in the instance log | 90 s |
| Cold start (kernels built) | — | 217 s after the pull (310 s from Start in total) |
| Warm start (state *starting* until `ready`) | 65 s, then *running* within 4 s of `ready` | 89 s |
| Idle VRAM after warm-up | 6.6 GiB | 6.5 GiB |
| Measure: peak, reservation | 9,151 MiB → 10,240 MiB (100 s) | 9,158 MiB → 10,240 MiB (137 s) |
| 30 s song, MP3 | — | 46 s; 30.0 s, MP3 48 kHz |
| 45 s song with lyrics, MP3 | 90 s including the start from *stopped*; 44.0 s, 320 kbps | — |
| 3-minute song with lyrics, WAV | — | 86 s; 179.5 s, 24-bit stereo 48 kHz |
| A request with no `model` | — | Went to ACE-Step (`ace-xl`), as before |
| Cancel a running song | Song stopped on the service; library empty | Same; the next queued song started 1.5 s after the cancel and finished |
| Service library after each song | Empty | Empty |
| Eviction: other set needs the GPU | — | A `flux3-image-klein` image stopped ACE Music ("stopped generation backend to make room"); VRAM came back |
| Eviction: ACE Music job after that | — | Stopped klein, started ACE Music, song done in 130 s (96 s of it the start) |
| Stop | Container gone in 6 s; VRAM free | 9 s; VRAM free |
| Toolchest restart while running | `kill -9`: the next start removed the leftover container | `podman restart`: container stopped with toolchest; none left |
| Delete | — | Container and `acemusic/` data folder gone; the empty instance folder stayed (fixed in this PR) |
| No container engine | Start refused with the engine message | — |

The Measure peaks agree within 7 MiB on the two cards. That confirms the
fixed LM share: vLLM gets 5 GiB whatever the card's size, not a fraction
of it. On both cards the suggested reservation (peak × 1.1, rounded up to
512 MiB) is exactly the 10 GiB default.

## Notes

- **Container install.** The ACE Music container joined the
  `llama-toolchest-radiance` network, and toolchest reached it by name.
  Its mounts were translated to host paths correctly: the set from
  `/home/tim/llm/gen-models/…` read-only, and the data folder from the
  `llama-toolchest-data` volume.
- **Result caption.** `result.caption` is the service's own description
  of the song, which can be long and odd (one described an "electronic
  error sound" at the end). ACE-Step jobs report their rewritten caption
  the same way, so this is left as it is.
- **`vocal_language`** comes back as `unknown` for instrumentals, and is
  left out when the service's plan has no language.
- **asmodean after a reboot.** The toolchest container did not start
  again: its device list named `/dev/dri/card3`, which no longer existed,
  and `podman-restart.service` was inactive. `./setup.sh down` and
  `./setup.sh up --container` recreated it. This is the same problem as on
  2026-12-04 and is not caused by ACE Music.
- **Local GPU during the last check.** Another program held about 8 GiB
  of the local card, so the no-engine check ran with the scratch
  instance's reservation lowered to 2 GiB for that one request.

## Not tested

- NVIDIA and Apple machines: ACE Music is refused there by design.
- Docker (only Podman was used).
