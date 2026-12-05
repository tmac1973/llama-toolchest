# Phase 02 — Generation jobs in Live Performance

**Depends on:** 01 (`TimingSample.Engine`, `engineLabel`, the Engine column) · **Enables:** 08 (field test)

## Goal

Successful generation jobs (image, video, video continuation, music, image upscale, video upscale) add a Live Performance row per instance with the engine "Generation". Their speed is seconds per output: s / image, s / video, s / song, s / upscale. The Requests column shows the job count. Failed and cancelled jobs are not recorded. Text rows are unchanged.

## Files touched

- `internal/benchmark/benchmark.go` — `TimingSample.JobSeconds`, `Outputs`, `OutputUnit`; `TimingModelSummary.JobCount`, `SecondsPerOutput`, `OutputUnit`.
- `internal/benchmark/benchmark_test.go` — summary math for job samples.
- `internal/api/gen_timings.go` (new) — `(s *Server) recordGenTiming(inst generation.Instance, unit string, outputs int, started time.Time)`.
- `internal/api/gen_image_jobs.go` — call at `finish(jobSucceeded, …)` in `runImageJob` (unit `image`, outputs = number of images). Image edit jobs run through this same function (`Request.Edit`) and count as images.
- `internal/api/gen_images.go` — call on success of the synchronous path in `handleGenImages` (same unit and count).
- `internal/api/gen_video_jobs.go` — call at both `finish(jobSucceeded, …)` points in `runVideoJob` (unit `video`, outputs 1).
- `internal/api/gen_music.go` — call on success in `runMusicJob` and the synchronous music path (unit `song`, outputs = songs).
- `internal/api/gen_upscale.go` — call on success in `handleGenUpscale` (unit `upscale`, outputs = images).
- `internal/api/gen_vupscale_jobs.go` — call at `finish(jobSucceeded, …)` in `runVUpscaleJob` (unit `upscale`, outputs 1).
- `web/templates/partials/timings_summary.html` — job rows: Prompt and Cache "—", Output "<n> s / <unit>", Requests "<n> jobs".
- `internal/api/gen_timings_test.go` (new) — recording tests.
- `docs/guides/server.md` (`#live-performance`), `web/templates/help.html` (`#live-performance`) — one sentence on generation rows.

## Steps

1. `TimingSample` gains `JobSeconds float64 \`json:"job_s,omitempty"\``, `Outputs int \`json:"outputs,omitempty"\`` and `OutputUnit string \`json:"unit,omitempty"\``. A sample with `OutputUnit != ""` is a job sample; token fields stay zero.
2. `TimingSummary`: for a group whose samples are job samples, set `JobCount` (number of samples), `OutputUnit` (from the newest sample) and `SecondsPerOutput = sum(JobSeconds) / sum(Outputs)`; token rates, buckets and cache fields stay zero. A group never mixes job and token samples, because the engine `gen:<id>` only carries job samples.
3. `recordGenTiming`: returns at once when `outputs < 1` or `started.IsZero()`. Records `TimingSample{Timestamp: now, Engine: "gen:" + inst.ID, ModelID: inst.Name, JobSeconds: now.Sub(started).Seconds(), Outputs: outputs, OutputUnit: unit}`. `started` is the time the job left the queue, so queue wait is not counted: for async jobs, `*genJob.Started` (set by `genJob.start` when the job begins running); for the synchronous image, music and upscale paths, a `time.Now()` taken right after the handler's ticket is granted (after `ticket.Wait` returns).
4. Add the calls listed under Files touched, each right before or at the success `finish`, using the counts the job already holds. Video continuation jobs go through `runVideoJob` and count as one video.
5. `timings_summary.html` renders job rows as described, using `{{if .OutputUnit}}`.
6. Docs and Help: generation rows show seconds per output and count successful jobs only.

## Build gate

- `go build ./...`, `go vet ./...`
- `go test ./...`
- `make js-test`
- `make docs`

## Test plan

- Unit: three job samples (10 s / 2 images, 6 s / 1 image, 8 s / 1 image) give `SecondsPerOutput == 6` and `JobCount == 3`.
- `gen_timings_test.go`: a fake image job that succeeds records one sample with the right engine, unit and count; a failed job and a cancelled job record none; `outputs == 0` records none.
- Render test: a job row shows "6.0 s / image" and "3 jobs", and "—" for Prompt and Cache.
- Manual on asmodean: one flux3-image-klein image job and one ace-xl song show two Generation rows.

## Commit

`feat(live-perf): add generation jobs to Live Performance as seconds per output`

## Rollback

Revert the commit. Samples are in memory only. Phase 01 stays valid without this phase.
