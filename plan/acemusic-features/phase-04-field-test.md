# Phase 04 — Field test

**Depends on:** Phases 01–03

## Machines

- asmodean, container install, GPU 1 (ask first).
- Local RX 9070 XT, host install, when it has room (ask first).

## Checks

- Measure: peak and reservation on both cards, against the table in the overview.
- A 600-second song (streaming) and a 180-second song (batch): length, time, both play.
- A song with no duration.
- Score route: an ACE Music job returns ABC; an ACE-Step job answers `no_score`.
- Cover of an earlier job and of a pasted score: both succeed; listen that the tune follows the source.
- Retake at 30 s of a 2-minute song: the first 30 s match the source (compare the audio), the rest differs. Then stop and start the instance and retake again.
- Delete a job, then list the service's library: its song is gone. Prune by waiting is not practical; test the start clean-up by deleting jobs while the instance is stopped.
- Eviction and cancel still work during a long song.

Write the results to `field-test.md` in this folder, with the numbers.
