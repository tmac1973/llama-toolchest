# Sound effects with audio.cpp (issue #955) — Project Overview

## Problem

llama-toolchest makes music (ACE-Step through acestep.cpp, ACE Music in a container), but nothing makes sound effects. Game makers want short sounds: hits, footsteps, UI clicks, explosions and ambience loops. ACE-Step is a music model and does poorly on these.

Two open-weight sound-effect models run on [audio.cpp](https://github.com/0xShug0/audio.cpp), a C++/ggml engine with an HTTP server (`audiocpp_server`):

| Set | Model | File | License |
|---|---|---|---|
| `moss-soundeffect-v2` | MOSS-SoundEffect v2, Q8_0 | 4.0 GB, one GGUF | Apache-2.0 |
| `stable-audio-3-small-sfx` | Stable Audio 3 Small-SFX, Q8_0 | 1.7 GB, one GGUF | Stability AI Community License |

The tests on issue #955 (2026-12-18, audio.cpp f5e8606) found:

- audio.cpp builds from source on ROCm (host Fedora ROCm 7.2 with `hipcub-devel`, and ROCm 10.2 in the toolchest image) and on CUDA 12.8 in the toolchest image, in 8–9 minutes.
- MOSS: 48 kHz mono. It always denoises its full 30 s window, so every clip takes about 30 s on an R9700 and 37 s on an A4000. Peak about 5.4 GiB.
- Stable Audio 3 (SA3): 44.1 kHz stereo. About 0.2 s per clip once loaded. Peak about 1.5 GiB.
- **SA3 breaks at fractional lengths.** Lengths like 0.5 or 1.5 s give a full-scale buzz on every backend and seed; whole seconds are clean. The cause is the `seconds_total` conditioner, which was trained on whole seconds only. Upstream issue: 0xShug0/audio.cpp#1780.
- **Loudness varies a lot between takes.** For one prompt, MOSS RMS went from 0.003 to 0.24 between seeds. A bad seed is the main cause of a weak take.

## Goals

- A builder project `audio.cpp` that builds `audiocpp_server` from source for ROCm, CUDA, Vulkan and Metal, pinned to release tags.
- A generic generation kind `audiocpp` (`generation.KindAudioCpp`). Its sets name an audio.cpp model family and task. This plan adds only the two sound-effect sets above.
- One set per instance, like every other kind: start, stop, logs, auto-start, Measure, queue and eviction work as for ace-server.
- An async job API, `/v1/sound/jobs`: prompt, length, seed, takes (1–8), negative prompt; one WAV per take.
- Toolchest fixes on every job:
  - SA3 gets a whole-second length and the WAV is cut back to the requested length (the #1780 workaround).
  - Each take is peak-normalized to −1 dBFS, unless the request says `"normalize": false`.
- A **Try it** dialog on each audio.cpp instance row: prompt, length, takes and seed; play each take and download it.
- "Powered by Stability AI" on the SA3 set and in the docs, as its license requires.

## Non-goals

- No other audio.cpp models (TTS, speech-to-text, music, voice). The kind is ready for them; their sets and routes are later work.
- No formats other than WAV. OGG can come later.
- No video-to-audio Foley (HunyuanVideo-Foley, MMAudio).
- No sidebar page; the dialog is the browser UI.
- No several models in one `audiocpp_server`; one set per instance.
- No use of audio.cpp's own web UI (`--ui`): it would skip the toolchest fixes. Instances run with `--no-ui`.

## Users & primary flow

1. The admin builds audio.cpp on the **Builds** page (project `audio.cpp`, latest tag).
2. On **Models → Download Models**, the admin downloads one or both sound-effect sets.
3. On the **Server** page, the admin adds a generation instance for a set on a GPU and presses **Measure**.
4. The admin presses **Try it** on the instance row, types "metal sword hitting a wooden shield", picks 2 s and 4 takes, and plays the takes.
5. A game tool sends `POST /v1/sound/jobs` with `"model": "stable-audio-3-small-sfx"`, polls the job and downloads each take's WAV.

## Constraints

- **Flags.** audio.cpp takes `ENGINE_ENABLE_HIP/CUDA/VULKAN/METAL`, not `GGML_*`. For ROCm it also needs the HIP clang as the C and C++ compiler and `GPU_TARGETS`.
- **Bundled BoringSSL.** By default the build downloads BoringSSL. Use `AUDIOCPP_USE_SYSTEM_OPENSSL=ON` where OpenSSL headers exist (the toolchest image has them), so the build does not need that download.
- **Server config.** `audiocpp_server` reads models from a JSON config (`--config`), not from flags. Toolchest writes that file per instance.
- **Output.** `/v1/tasks/run` answers with one base64 WAV per request (`{"audio": "..."}`), so each take is one request.
- **License.**
  - MOSS: Apache-2.0.
  - SA3: the Stability AI Community License. It is free below USD 1M yearly revenue, commercial users must register with Stability, and "Powered by Stability AI" must show in the UI or docs.
- **Test machines.** asmodean (2× R9700, container install, GPU 1) and compute2 (3× A4000, container install, GPU 1 with amp-qwen4 stopped; never GPUs 0 and 2). Ask before each use.
- **Repository rules.** Branches off `origin/main`, Conventional Commits with no attribution, docs in the same pull request.

## Success criteria

- audio.cpp builds from the Builds page on ROCm (asmodean) and CUDA (compute2).
- Both sets download, start, pass Measure and run jobs on both machines.
- A 0.5 s SA3 job gives a clean 0.5 s WAV (no clipped samples).
- A 4-take job gives 4 takes with different seeds, each peaking at −1 dBFS.
- Eviction stops an audio.cpp instance to make room, and a job for a stopped instance starts it.
- The Try it dialog plays and downloads takes.
- Go build, vet, tests and JS tests pass in CI.

## Phases

1. [Builder project](phase-01-builder-project.md): build `audiocpp_server` from source.
2. [Kind, catalog sets and download](phase-02-kind-catalog-download.md).
3. [Launch and Measure](phase-03-launch-and-measure.md).
4. [Sound jobs API](phase-04-sound-jobs-api.md): `/v1/sound/jobs` with the fixes.
5. [Try it dialog and docs](phase-05-try-it-and-docs.md).
6. [Field test](phase-06-field-test.md): asmodean (ROCm) and compute2 (CUDA).

One pull request per phase. Phases 1 and 2 do not depend on each other.

## Decisions

- **Runtime** → build from source, like acestep.cpp and sd.cpp (not a container image): works on all four GPU vendors and reuses the build page and build pins.
- **Kind** → generic `audiocpp`, named after the engine; sets declare the model family and task, so later TTS or music sets need no new kind.
- **Instances** → one set per instance; the reservation comes from that model's Measure.
- **API** → a new async route family `/v1/sound/jobs`, with `sound.jobs` in `/v1/models` `meta.api`.
- **Loudness** → peak-normalize each take to −1 dBFS, on by default; `"normalize": false` returns the raw take.
- **Takes** → 1–8 per job; take *n* uses seed + *n*; a missing seed is random and reported in the job.
- **Format** → WAV only (16-bit PCM, as audio.cpp writes it).
- **Browser UI** → a Try it dialog on the instance row; no sidebar page.
- **Git refs** → release tags (`v*` without a suffix; "latest" is the newest), plus `main`. Tags like `v0.9.8-mr3-acemusic` are left out.
- **Length limits** → 0.1–30 s for both sets (MOSS's window is 30 s). Measure runs a 30 s clip, so the reservation covers the longest job.
