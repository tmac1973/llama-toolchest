# Phase 03 — Field test on compute2

**Depends on:** Phases 01–02, and the user's `setup.sh` run on compute2 that gives the toolchest container the Docker socket.

## Machine

compute2: RTX A4000 GPU 2, Docker, container install. Ask first, and check that no other session is testing there.

## Checks

- Download the set (about 10 GB) and add an instance on GPU 2.
- First start: the image pull and the cold start, with times. Only GPU 2 is visible in the container (`nvidia-smi` inside).
- Measure: peak and reservation; set the default reservation for NVIDIA from it if it differs from 11 GiB.
- A 180-second song (batch) and a 600-second song (streaming): times and lengths.
- Score, a cover of a job, a retake at 30 s (compare the audio), the ACE-Step routes.
- Eviction against the other generation instances on GPU 2, both ways; cancel of a long song.
- Stop, delete: no container left, VRAM back.
- The CDI error: on a test only, by naming a GPU index that does not exist.

Write the results to `field-test.md` in this folder, with the numbers, and update the docs' figures.
