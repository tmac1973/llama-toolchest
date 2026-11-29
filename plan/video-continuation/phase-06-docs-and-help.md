# Phase 06 — Docs and Help

**Depends on:** 03, 04

## Goal

The docs site explains continuing videos; the Help page has a short section that links to it.

## Content (docs site, `docs/` — natural voice, not STE)

New section on the video generation page, `## Continuing a video { #continue }`:

- What it does and why (motion and sound carry over; last-frame chaining loses them), with a small diagram of A → held second → B.
- The request: `keep_latent` on the first job, `continue_from` on the next, `overlap_frames`. The results: the joined video, `segment_url`, AVI only for now.
- **The prompt rule**, prominently: describe the held second too, and start a spoken line with the words the last clip ends on. Give the walking example. Keep B's new speech short enough for its length (one seed felt rushed).
- Limits: which models (`continue` capability), same size and fps along a chain, no end image, a continue job's latent is deleted with its job, the source must still exist.
- The `/v1/models` fields.

API reference page: the new fields, errors (`source_not_found`, `source_not_ready`, `source_not_kept`, `source_mismatch`) and the segment route.

Help page (`web/templates/help.html`): two or three sentences under the video section and a "More in the docs" link with `docsURL` to `#continue`. Keep existing anchors.

## Done when

`make docs` builds; the Help link opens the right heading.
