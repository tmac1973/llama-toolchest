# Phase 03 — Launch and Measure

**Depends on:** Phases 01 and 02 · **Enables:** Phase 04 (jobs need a running instance and its resolution limit) and Phase 05 (the dialog shows the limit)

## Goal

A trellis instance starts `trellis-server` on its GPU and port with its own model folder and its own temporary folder. Stop, restart, logs, auto-start, eviction and engine notes work as for the other backends. Measure makes one 3D model from a complex test picture at a resolution the user chooses, sets the reservation, and records the resolution as the instance's limit.

## Files touched

- `internal/generation/launch.go` — the `KindTrellis` cases in `LaunchSpec` and `buildArgs`; `argPaths.TrellisModelsDir`; `TMPDIR`.
- `internal/generation/trellis.go` — the resolutions, `TrellisLimit`, the embedded Measure picture.
- `internal/generation/trellis/goblin.png` and `internal/generation/trellis/SOURCE` (new) — the picture from trellis.cpp `assets/goblin.png` at `6b9d57f` (262,708 bytes), and a note with its source and the MIT notice.
- `internal/generation/types.go` — `VideoSize.Resolution` and `Instance.MeasuredResolution`.
- `internal/generation/details.go`, `flag_reasons.go` — the command preview and a reason for each flag toolchest adds.
- `internal/api/gen_trellis.go` (new) — `runTrellis`: post one picture to `/generate` and return the GLB. Phase 04 uses it too.
- `internal/api/gen_vram.go` — the Measure request, its timeout, the early stop and the apply rule.
- `internal/api/gen_instances.go` — the resolution limit in the row; clear `MeasuredResolution` in the instance edit, in the block that sets `MeasuredFrames` to 0.
- `web/templates/partials/gen_instances.html`, `web/templates/server.html` — the Measure and Start buttons, the Measure dialog, the limit text.
- `docs/reference/measured-reservations.md` — the hand-test numbers.
- Tests next to each file.

## Steps

1. **Command.** `trellis-server --host <host> --port <port> --models <dir> --gpu 0 --require-gpu`, then the instance's extra arguments.
   - `<dir>` is `<data>/gen-instances/<id>/models`, made with `linkModelFiles`. The base name of every downloaded file is already the name the server expects.
   - The device variable leaves the server one GPU, so `--gpu 0` is the instance's GPU. `--require-gpu` stops a silent fall back to the CPU.
   - `HealthURL` is `<base>/health`. It does not check the model files, but `LaunchSpec` already refuses an incomplete set, and `linkModelFiles` refuses a missing file.
   - `sdServerEnv` returns nothing for the kind.
2. **Temporary folder.** At each start, empty and recreate `<data>/gen-instances/<id>/tmp`, and set `TMPDIR` to it with `builder.SetEnv`, so a `TMPDIR` around toolchest does not win. Add a comment that says why: two servers with one temporary folder return each other's models. Emptying it also removes the files that a cancelled job leaves.
3. **Flag reasons.** `--models`: "The folder of links to the set's files. The server expects fixed file names." `--gpu`: "The server sees only the instance's GPU, so it is always 0." `--require-gpu`: "Stops the server from using the CPU when the GPU does not work."
4. **`runTrellis(ctx, base, req)`** posts a multipart form to `/generate`:
   - `image` (a PNG or JPEG file), `resolution`, `seed`, `faces`, `atlas`, `webp` (`on`/`off`), `normal_map` (`on`/`off`), `bg_removal`, `uv`. Every field is always sent, so the server's own defaults never apply.
   - It has no time limit of its own; the caller's `ctx` has one (Measure: `measureTimeout`; a job: Phase 04). When `ctx` ends it drops the request.
   - It returns the body of a 200 answer, up to 512 MiB. Any other answer becomes an error with the server's text (`{"error": "…"}`, or plain text for a 400).
5. **Measure at a chosen resolution.**
   - The dialog `gen-measure-trellis-dialog` in `server.html` has one choice: 512, 1024 (selected) or 1536. Under it, one line per choice with the F16 numbers from the R9700: about 1.5, 6.5 and 15 minutes; about 4, 7 and 15 GiB reserved. It says that the Q8 set needs a little less. The text says: "Jobs above this resolution are refused. Very complex objects can need more memory than the test."
   - The dialog opens from **Measure** in the row's menu and, for an instance without a reservation, from **Start**. From Start the button reads "Measure, then start", as for video and video upscale.
   - Measuring again selects the resolution of the last measurement.
   - `handleGenMeasure` reads `resolution` and refuses anything but the three values. It passes `VideoSize{Resolution: n}` on, as a video upscale passes `Window`.
   - `runMeasureGeneration` calls `runTrellis` with the goblin picture, that resolution, seed 42, and the defaults a job gets: 150,000 faces and a 1024 texture at 512; 300,000 faces and a 2048 texture at 1024 and 1536; PNG textures, no normal map, `bg_removal` `auto`, `uv` `xatlas`.
   - `measureTimeout`: 2 hours, as for video. The longest hand-test run took 15 minutes, and a slower card can take several times as long.
   - `videoSizeText` gives "resolution 1536" for the kind.
6. **Room on the card.** `trellis-server` has no memory limit, so:
   - `measureInstance` works out the card's room for the kind, as it does for `sdKind`, but passes no `MaxVRAMMiB`.
   - The kind is `abortable`, with the rules that `measureAbort` has today. A run is stopped when its peak goes past the room plus `measureOverheadMiB`. It is stuck when the GPU is below 10% use and the log is silent for 5 minutes, after the GPU was seen busy. In the hand-test logs at 1024 the longest silence was 28 seconds on ROCm and 173 seconds on Vulkan (the mesh reduction). There are no logs from 1536, so Phase 06 checks both backends there.
   - The messages of `measureAbort` name videos and sd.cpp. The kind gets its own. Too little room: "resolution 1536 needed more than 14.2 GiB, more than the 13.0 GiB this card can give the instance; measure a smaller resolution". At 512, the smallest, the end is "free memory on this GPU, or move the instance to a larger one". Stuck: "the test model stopped making progress: the GPU was idle and the server wrote nothing for 5 minutes; its log on the Server page says more".
   - `applyMeasurement` always applies, as for video. It refuses a peak above the room with the same two endings, caps the suggestion with `capReservation`, and sets `ReservedMiB`, `MeasuredSuggestedMiB` and `MeasuredResolution`.
   - `measureNote` starts with "Measured for resolution 1024: ".
   - `trellis-server` goes on with its work after a request is dropped, so every end of Measure must stop the server. `measureInstance` already does this: on an abort, after an error, at the time limit and at the end. Keep it so for the kind, with a test.
7. **The limit.** `TrellisLimit(inst) (resolution int, measured bool)` follows `VideoLimit`: it returns `MeasuredResolution` and true when `MeasuredResolution > 0`, `MeasuredSuggestedMiB > 0` and `ReservedMiB >= MeasuredSuggestedMiB`; otherwise 512 and false. An instance has one of three states:

   | State | Start | Row text | Jobs |
   |---|---|---|---|
   | No reservation (new, or changed since) | opens the Measure dialog | "none", as for every kind | refused by `pickInstance`: 503 `backend_unavailable`, "has no VRAM reservation yet; measure it…" |
   | Reservation set by hand and never measured, or lowered below what the measurement needs | starts | "512 only" | up to 512 |
   | Measured | starts | "measured for up to 1024" | up to the measured resolution |

   The tooltip on the row text says: "The highest resolution of this instance's jobs. Higher ones are refused. Measure at a higher resolution to allow more."
8. **Engine notes.** Source `trellis-server`. A start that fails because of a missing ROCm or CUDA library gets the existing hints.
9. **Tests.**
   - `LaunchSpec`: arguments, the ten links, the device variable for each backend, `TMPDIR` inside the instance folder even when it is set around toolchest, and an old file in it removed.
   - Two instances get different `TMPDIR` values.
   - `runTrellis` against a fake server: every field sent, a GLB returned, a 400 with plain text, a 500 with JSON, a cancel.
   - Measure: the resolution is read and checked; the reservation and the limit are set; a peak above the room is refused; a change of the set or the GPU clears the limit.
   - `TrellisLimit` and the row text in all three states.
   - The abort messages, also at 512, and that a video's messages stay as they are.
   - After an abort and after the time limit, the fake server has been stopped.
   - A JS test for the dialog in `web/jstest/`, like `vupscale_measure_test.js`.

## Build gate

`gofmt -l .` prints nothing; `go vet ./...`; `go test ./...`; `make js-test`; `make docs`.

## Test plan

- The automated tests above.
- By hand, on asmodean and after asking the user, with a Phase 01 build and the Q8 set from Phase 02:
  - Measure at 1024 gives a reservation near 6.5 GiB (7 GiB with F16), and the row shows "measured for up to 1024".
  - The instance starts, stops and restarts; the log shows the server's lines. With auto-start on, it starts again with toolchest.
  - `<data>/gen-instances/<id>/tmp` is used during the Measure run.
  - An LLM load that needs the room stops the instance (eviction on).

## Commit

`feat(generation): run trellis-server and measure it at a chosen resolution`

## Rollback

Revert the commit. Instances of the kind go back to "cannot run yet". `measured_resolution` in a saved instance is ignored by older code and does no harm. The `tmp` and `models` folders in the instance folder hold only links and temporary files.
