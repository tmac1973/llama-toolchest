# Benchmarks for fork and Radiance models — Project Overview

## Problem

The Benchmarks page measures only models that the llama.cpp router serves. The
job runner sends its requests to the router's own address
(`jobEnv.RouterURL()` → `routerBaseURL()`), loads and unloads models through
`routerclient`, and switches builds and settings with `EnsureBuildActive` and
`ApplyEphemeralConfig`. Fork instances (Avalon, llamAmpere) and Radiance
instances do not go through the router: the `/v1` proxy sends their model names
straight to the instance (`forkForModel` → `serveFork`, `routeTarget` →
`serveUpstream`). So a benchmark job cannot pick them, and a user who wants to
know "is Qwen faster on Avalon, on Radiance or on stock llama.cpp?" has to
measure by hand.

This affects everyone who runs a fork or Radiance instance. These engines exist
because they are faster on some hardware (llamAmpere 3–6× decode on A4000,
Radiance 183–344 tok/s with tensor parallel on R9700), and the toolchest cannot
show that in its own benchmark results.

## Goals

- A benchmark job can measure chat models served by fork instances and by
  Radiance instances, with the existing speed presets (`internal-*` and
  `benchy-*`).
- One job can hold router models and instance models together, so the results
  compare engines side by side in the job's table and in Compare.
- Instance cells send their requests through the toolchest's own `/v1` proxy,
  so they measure what clients get.
- A stopped instance is started for its cells and stopped again afterwards.
- Instance cells claim their instance's GPUs from image and music jobs, as
  router cells do.
- Sampling overrides (temperature, top_p, top_k, min_p, repeat penalty) apply
  to every cell, router or instance.
- A new `benchy-concurrency` preset measures 1, 4 and 8 requests at once, for
  every kind of model.
- Each run records which engine it measured (router, fork, Radiance), the
  instance, and the engine version (fork build, Radiance image).
- The docs and the Help page say what instance cells measure and what they
  cannot do.

## Non-goals

- External endpoints (remote OpenAI-compatible servers) are not benchmark
  targets.
- No build or setting sweeps for instance models, and no fixed server-setting
  overrides (context, batch, GPU layers and the like) for them.
- No capability evaluations (perplexity, KL divergence, HellaSwag, Winogrande)
  for instance models.
- No llama-server-log memory figures for instance cells; GPU memory comes from
  the GPU monitor only.
- No Autotune or Autoconfigure support for forks or Radiance.
- Cells do not stop router models, other instances or other engines running on
  other GPUs.
- No change to how router cells run.

## Users & primary flow

The user is someone who runs the toolchest on their own GPU machine and has at
least one fork or Radiance instance next to the llama.cpp router.

1. The user opens Benchmarks → New job.
2. The model list shows registry models as today, plus a group for fork
   instances and a group for Radiance models (one entry per model name the
   instance serves).
3. The user ticks, for example, Qwen on llama.cpp, the Avalon instance and the
   Radiance Qwen4 model, picks one or more speed presets, and optionally sets
   sampling overrides.
4. While an instance model is ticked, the form turns off sweeps, capability
   presets, saved profiles and server settings, with a note that these need
   router models only. The server refuses such a job if one is sent anyway.
5. The job runs. Router cells run as today, then the instance cells, grouped
   by instance. Before an instance's first cell the job starts it if it is
   stopped; each cell claims the instance's GPUs and sends the preset's
   requests through `/v1`. After the instance's last cell (or when the job is
   cancelled or fails) the job stops the instance again if it started it.
6. The job table and Compare show every run with its engine, instance and
   engine version, so the user reads the speeds side by side.

## Constraints

- Go backend, server-rendered templates in `web/templates/` (htmx); the
  benchmark package (`internal/benchmark`) stays free of imports of `forks`,
  `radiance` and `api` — it reaches them through the `JobEnv` interface.
- Existing jobs and runs on disk must still load and display unchanged; new
  fields are optional in JSON.
- Fork and Radiance both send llama.cpp-style `timings` in their streamed
  chat replies, so the internal runner's speed parsing works on them.
- llama-benchy needs a Hugging Face repo for its tokenizer: the fork's
  `ModelRepo`, and for Radiance the repo named by the model file's
  `<Owner>--<repo>` folder.
- Fork instances and Radiance instances hold whole GPUs.
- Radiance's `/health` answers 503 until a model is ready, so start-up waits
  must use a chat-capable readiness check.
- The Help page stays short and links to the docs site; docs headings the app
  links to get explicit ids (repository CLAUDE.md).
- Work on a feature branch per phase; never commit to `main`.

## Success criteria

- On asmodean, one job with a router model, the Avalon fork instance and
  Radiance Qwen4-35B-A3B finishes with completed runs for all three at
  `internal-standard`, `benchy-standard` and `benchy-concurrency`.
- On compute2, one job with a llamAmpere fork instance and the same model on
  llama.cpp finishes and shows the fork's faster decode.
- A Radiance instance that was stopped before the job is stopped again after
  it; one that was running stays running.
- A job with an instance model and a sweep, a capability preset, a saved
  profile or a server-setting override is refused with a message that says
  why.
- Each instance run shows its engine, instance and engine version in the job
  table and the run detail; Compare labels runs by engine whenever the
  compared runs differ in engine.
- Old jobs and runs load and render as before (existing tests pass).
- The docs Benchmarks page and the Help page describe instance cells.

## Decisions

- **Which non-router models to measure** → Fork instances and Radiance
  instances only; external endpoints are out.
- **Where the user picks them** → In the existing New job form, beside
  registry models.
- **Mixed jobs** → Yes: one job may hold router models and instance models.
- **Sweeps and evals in a job with instance models** → The job is refused.
  The same rule covers saved profiles (they hold server settings).
- **Instance stopped when its cell starts** → The job starts it and stops it
  again afterwards.
- **Other engines during a cell** → The cell claims only its own GPUs from
  image and music jobs; other engines keep running.
- **Overrides for instance cells** → Sampling overrides only; a server-setting
  override with instance models refuses the job.
- **Concurrency** → Add one `benchy-concurrency` preset (2048 prompt / 128 gen
  at concurrency 1, 4 and 8) for every kind of model.
- **Field test** → asmodean (router + Avalon + Radiance Qwen4) and compute2
  (llamAmpere fork vs llama.cpp).
- **How a job stores an instance model** → Prefixed IDs in `ModelIDs`:
  `fork:<instance>` and `radiance:<instance>/<model>`.
- **Router models on a fork's GPUs when the cell must start it** → Unload the
  idle ones, as Radiance start does; a busy one fails the cell.
- **Where concurrency results show** → A "Peak gen t/s" column (value and
  concurrency level) in the job table and Compare; the run detail keeps the
  full table.
