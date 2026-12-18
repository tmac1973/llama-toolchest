# Phase 05 — Try it dialog and docs

**Depends on:** Phase 04 · **Enables:** Phase 06

## Goal

Each audiocpp instance row on the Server page has a **Try it** button. It opens a dialog to make takes with that instance's model, play them and download them. The docs and Help describe sound effects.

## Files touched

- `web/templates/partials/gen_instances.html` — the button on audiocpp rows.
- `web/templates/partials/sound_try.html` (new) — the dialog.
- `web/static/sound-try.js` (new) — submit, poll, players; JS tests in `web/jstest/`.
- `internal/api/gen_sound.go` — UI routes under `/api/gen/instances/{id}/sound/…` that call the same submit and job code as `/v1/sound/jobs`. They are not behind the API key, like the rest of `/api`.
- `internal/api/server.go` — the UI routes.
- `web/templates/help.html` — a short "Sound effects" section (`id="sound-effects"`) with a "More in the docs" link.
- `docs/guides/sound-effects.md` (new), `zensical.toml` nav, `docs/guides/generation.md` (link), `docs/api.md` (already updated in Phase 04), `README.md` (supported models, "Powered by Stability AI").

## Dialog

- **Fields:**
  - prompt (text area)
  - length (seconds, 0.1–30, default 2)
  - takes (1–8, default 4)
  - seed (empty = random)
  - "Normalize loudness" (checked)
- **Make sounds** submits a job. The dialog shows the queue state and then one row per take as it arrives.
- **Each take row:**
  - an `<audio>` player at half volume
  - the take's seed
  - a **Download WAV** link (file name from the prompt and seed, for example `metal-sword-swing-s12.wav`)
- **Keep seed** copies a take's seed into the seed field, so the user can vary the prompt and keep the sound.
- Closing the dialog does not cancel the job; **Cancel** does.
- Under the fields there is one line per model:
  - MOSS: "Each take takes about 30–40 s."
  - SA3: "Powered by Stability AI."
- Tooltips follow the UI conventions: short and plain.

## Docs page (`docs/guides/sound-effects.md`)

- What the two models are good at, with the #955 speed and VRAM numbers.
- Setup:
  - Build audio.cpp. A host ROCm install on Fedora needs `hipcub-devel` and `rocprim-devel`.
  - Download a set.
  - Add an instance and Measure it.
- The Try it dialog.
- The API, with a `curl` example.
- Tips for prompts and takes. A weak take is usually a bad seed: make more takes.
- The length rule: toolchest rounds SA3 lengths up to whole seconds and cuts the result, because of audio.cpp#1780.
- Licenses:
  - MOSS Apache-2.0.
  - SA3 Stability AI Community License: free below USD 1M yearly revenue, register for commercial use, "Powered by Stability AI".
- Headings that the app links to get explicit ids.

## Steps

1. UI routes and the dialog; JS tests for take rows, polling and the seed copy.
2. Help section and docs page; check the docs build (`make docs`).
3. Browser test on asmodean or the local scratch toolchest.

## Done when

The dialog makes, plays and downloads 4 takes with each set, and the docs build cleanly with the new page in the nav.
