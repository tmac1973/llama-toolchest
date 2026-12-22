# Code Audit Report

**Project**: Go 1.26 web app (chi, html/template + htmx, plain JS in `web/static` with node tests in `web/jstest`), manages llama.cpp / sd.cpp / fork / Radiance engines
**Scope**: full project (base: main db66bbf); findings already fixed or reasoned in CODE-AUDIT-2026-11-30.md and CODE-AUDIT-2026-12-05.md are left out
**Findings**: 62 total (4 high, 22 medium, 36 low), plus 2 found during the fixes (#63, #64)

---

## High Priority

### Duplication
- 1. `handleDownloadDecisionPreset` is a copy of `handleDownloadSpeechPreset`: the same preset lookup, model download, projector download and reply. The only difference is that the decision copy treats the projector as optional. — `internal/api/models.go:260-305` (and `internal/api/models.go:206-241`) *(Fixed: `downloadWithProjector` and `respondDownloadStarted` serve speech and decision presets; routes, replies and error texts unchanged.)*

### Testing
- 2. No handler test covers benchmark delete or compare. Untested: 400 when `ids` is missing, 409 when the store is read-only, 500 when a save fails (`benchErrorStatus`), batch delete skipping runs that are already gone, and the `missing` list in compare. — `internal/api/bench.go:290`, `:305`, `:397` *(Fixed: `bench_delete_handlers_test.go` covers 204/404/409/500, missing `ids`, gone runs and `MissingRunIDs`.)*
- 3. No test covers `handleDeleteJob`. Untested: 409 when the job is running, 400 for the adhoc job, 400 for a bad `runs` value. Only the bulk `/api/benchmark-jobs/delete` path is tested. — `internal/api/bench_jobs.go:1078` *(Fixed: `TestDeleteJobHandler` covers the running job, Ad-Hoc, a bad `runs` value, an unknown job, a read-only store, cascade and orphan.)*
- 4. About 30 inline functions in benchmarks.html have no jstest (`filterBenchmarks`, `updateJobSelection`, `selectFinishedJobs`, `deleteSelectedRuns`, `submitNewJob`, `updateKLReferenceRow`). js_params_test.go pulls out only the parameter controls. — `web/templates/benchmarks.html:208`, `:1069`, `:1144` *(Fixed: the script is `web/static/benchmarks.js` (IIFE; 31 markup handlers on `window`); `benchmarks_page_test.js` tests it, and the parameter tests load the module in place of template extraction. Checked in a browser on a temporary instance (no GPU); the run-list filter is covered by jstests only.)*

## Medium Priority

### Standards
- 5. `sound-try.js` uses raw `fetch` and its own error reader, not `apiCall`. `cancel()` has no rejection handler, so a network failure on Cancel shows nothing and leaves an unhandled rejection. — `web/static/sound-try.js:164` (and `:113`, `:146`, `web/static/errors.js:125`) *(Fixed: Make sounds and Cancel use `apiCall`; `apiCall` takes an optional element so the notice shows inside the open dialog. Visible change: the failure reason shows under the dialog header, not in the status line.)*
- 6. The same file-read failure is a capitalized error string wrapped with `%v`, and it is copied into the Radiance update. — `internal/api/model_update.go:348` (and `internal/api/radiance_update.go:303`) *(Fixed: one `readFileError` helper, lowercase, wraps with `%w`.)*
- 7. `handleRadianceModelCard` parses the form by hand with a bare `err.Error()` body, not the `parseForm` helper. — `internal/api/radiance_card.go:200` (and `internal/api/respond.go:59`) *(Fixed.)*
- 8. The take download builds `Content-Disposition` inline, not with `attachment()`. — `internal/api/gen_sound.go:490` (and `internal/api/respond.go:69`) *(Fixed: same header value.)*
- 9. `AceMusicReady` drops a JSON unmarshal error (`return false, nil`), so a bad `/api/info` body looks like "still starting". — `internal/generation/acemusic.go:305` *(Fixed. Behaviour change: a 200 answer that is not JSON now fails the start at once instead of waiting for the health timeout. Not field-tested on a real ACE Music start.)*

### Duplication
- 10. Four curated-preset list handlers are the same function; only the partial name and element type change. — `internal/api/models.go:243-256` (and `:163-174`, `:176-187`, `:189-201`) *(Fixed: one `listPresets` helper; HTML and JSON output unchanged.)*
- 11. `decision_presets.html` is `speech_presets.html` almost line for line. — `web/templates/partials/decision_presets.html:1-63` (and `web/templates/partials/speech_presets.html:1-61`) *(Fixed: one `partials/preset_card.html` with texts from `preset_card.go`; rendered output byte-identical before and after; `preset_card_test.go` added.)*
- 12. `DecisionModelPreset.VRAMLabel`, `SpeechModelPreset.VRAMLabel` and api's `mibText` have the same MiB-to-GiB label body. — `internal/models/decisions.go:38-40` (and `internal/models/speech.go:33-35`, `internal/api/gen_vram.go:443-445`) *(Fixed: `models.MiBLabel`; the `VRAMLabel` methods and api's `mibText` call it.)*
- 13. The `draftMeta` cache is a hand-written stat-keyed cache of `ParseGGUFMeta`, as `ReadProjectorCaps` is. — `internal/models/vram.go:1424-1450` (and `internal/models/projector.go:117-153`) *(Fixed: `cachedGGUFMeta` in `gguf_cache.go` (path + size + mtime, `sync.Map`) serves the drafter estimate and `ReadProjectorCaps`; a failed parse is cached until the file changes.)*
- 14. The MTP keep-pipeline check is written inline twice, although `drafterKeepsPipeline(cfg)` returns the same value. — `internal/models/vram.go:1373` (and `:955`, helper at `:1070-1072`) *(Fixed.)*
- 15. Spec-type names have no constants: `"draft-mtp"` about 35 times in 14 files; `"draft-dflash"`/`"draft-dspark"` repeat in four packages. — `internal/models/vram.go:888,1405` (and `internal/models/specmodes.go:72-74`, `internal/autotune/plan.go:366,588`, `internal/autoconfig/advice.go:248-265`, `internal/models/specflags.go:95`) *(Fixed: `Spec*` constants and `isDFlashLike` in `specmodes.go`, used in Go code. Templates, JS, tests, prompt text and fork command lines keep their literals; values unchanged.)*
- 16. The best-effort JSON state file save (MarshalIndent, `atomicfile.Write`, `slog.Warn`) and load are copied three times. — `internal/huggingface/interrupted.go:133-166` (and `internal/endpoints/probe.go:165-200`, `internal/api/default_model_state.go:35-77`) *(Fixed: `jsonstore.SaveBestEffort` and `LoadBestEffort`, with tests; formats, modes and messages unchanged. A probe file holding only `null` no longer warns.)*
- 17. The two Radiance edit paths copy `Locked`, `APIKey` and `PrevImage` by hand. — `internal/api/radiance_instances.go:631-640` (and `internal/api/radiance_ui.go:568-574`) *(Fixed: one `carryStoredFields` helper for both edit paths (also carries the masked `Env` values, #19).)*

### Logging
- 18. chi's `middleware.Logger` writes every request (static files, htmx polls, SSE, `/v1`) as one plain Info line through std `log`, with the full URL and no fields. `-log-level` cannot quiet it alone. — `internal/api/server.go:977` *(Fixed: `requestlog.go` logs method, path without query, status, duration and bytes; below 400 at Debug, 4xx Info, 5xx Warn. Passes `Flush`/`Hijack` and has `Unwrap`; tested with SSE and a 101 hijack. Note in README on `log_level`.)*

### Security
- 19. Radiance instance `Env` lines are not masked in the JSON API (`radianceInstanceView` embeds the whole instance) or the edit form. Fork `ExtraEnv` and runtime env use `config.MaskEnvText`; the save path needs a matching unmask. — `internal/api/radiance_instances.go:488` (also `:538`, `:611`, `:670`, `:798`; `internal/api/radiance_ui.go:346`, `:455`, `:675`; `web/templates/partials/radiance_instances.html:192`) *(Fixed: views and the edit form mask with `config.MaskEnvText`; saves unmask with `config.UnmaskEnvText`. `TestRadianceEnvSecretsMasked`; `docs/guides/radiance.md` updated.)*

### Testing
- 20. visualize.html has about 560 lines of inline script; only `pointsWith` is tested. `buildGrid` (keeps the best value on collisions, a past bug) and the Pareto scan are not. — `web/templates/visualize.html:262`, `:419` *(Fixed: the script is `web/static/visualize.js`; the Pareto scan is `paretoFront`; `viz_test.js` tests `buildGrid` (both metric directions, collision count) and the scan. Checked in a browser: all 8 chart types draw.)*
- 21. No test calls `handleBackupExport`: `Cache-Control: no-store` and `secrets=1` are untested at the HTTP layer. — `internal/api/backup.go:24` *(Fixed: `backup_export_test.go` checks the headers and that secrets appear only with `secrets=1`.)*
- 22. The wait for the monitor's first reading has no deadline, so a failure hangs until the 10-minute `go test` timeout. — `internal/api/gen_measure_fresh_test.go:29` *(Fixed: `testutil.Eventually`.)*
- 23. Three api tests build GGUF bytes by hand with `binary.Write`, not `testutil/gguftest.Builder`. — `internal/api/recommend_seed_test.go:24`, `internal/api/bench_fork_info_test.go:22`, `internal/api/speech_caps_test.go:18` *(Fixed: `gguftest.Builder`.)*
- 24. containerrun and process each define `waitFor` and `healthServer`. — `internal/containerrun/runner_test.go:161` (and `internal/process/supervisor_test.go:32`) *(Fixed: `testutil.WaitFor` and `testutil.HealthServer`.)*
- 25. A 100 ms sleep is used to prove the runner is still Starting. — `internal/containerrun/runner_test.go:366` *(Fixed: the fake server reports each answer on a channel; the test checks Starting after the second warming answer.)*
- 26. `TestRunnerStopDuringPull` sleeps 20 ms and assumes the pull has started; it should wait on a signal from `blockingPuller`. — `internal/containerrun/runner_test.go:405` *(Fixed: `blockingPuller` closes a `pulling` channel; the test waits on it.)*

## Low Priority

### Standards
- 27. New code uses `sort.Strings`, against the 2026-12-01 decision for `slices`. — `internal/radiance/cardsettings.go:133` (and `:360`, `:418`) *(Fixed.)*
- 28. New errors wrap with `%v`, not `%w`. — `internal/generation/ffmpeg.go:61` (and `:67`, `internal/api/fork_models.go:565`) *(Fixed.)*
- 29. `fmt.Errorf` with no format verbs; should be `errors.New`. — `internal/generation/acemusic.go:312` *(Fixed.)*
- 30. The projector initialism has two spellings in exported names (`MmprojPath`, `MmprojFilename` next to `IsMMProjFile`, `FindMMProj`). — `internal/models/registry.go:315` (and `:1584`, `:1716`, `internal/models/decisions.go:17`) *(Won't fix (decided 2026-12-21): the `Mmproj*` fields map to stored JSON/YAML keys and template fields; a rename touches config, templates and many callers for no change in behaviour.)*
- 31. The new `process.Runner` interface puts the `GetStatus()` getter into a public contract. — `internal/process/runner.go:11` (and `internal/containerrun/runner.go:386`, `internal/process/supervisor.go:240`) *(Won't fix (decided 2026-12-21): `GetStatus()` comes from the Supervisor, which had it before the interface existed; the name changes nothing in behaviour.)*
- 32. ACE Music warnings mix imperative and gerund wording; the codebase mostly uses "failed to …". — `internal/api/gen_acemusic.go:122` (and `:127`, `:426`, `:610`, `:637`) *(Fixed: all 8 warnings start with "failed to".)*
- 33. `createSound` mixes `openAIError` with a hard-coded type and `writeOpenAIError`. — `internal/api/gen_sound.go:423` (and `:486`, `:436`) *(Fixed: JSON bodies unchanged.)*
- 34. `createSound` reports a body over `soundJSONLimit` as 400 "not valid JSON", not 413. — `internal/api/gen_sound.go:420` (and `internal/api/gen_video_jobs.go:181`, `internal/api/openai_error.go:53`) *(Fixed: 413 `too_large`; `tooLargeError` takes the limit and `isTooLarge` moved to `openai_error.go`; `openapi.yaml` lists the 413.)*
- 35. `decodeDownloadOwner` returns only a bool and drops the unmarshal error. — `internal/api/download_resume.go:52` (and `:101`) *(Fixed: the error goes into the caller's warning.)*
- 36. Radiance update status messages mix sentence case with lowercase `err.Error()` text. — `internal/api/radiance_update.go:175` (and `:233`, `:173`, `:292`) *(Fixed: bare errors go through `failErr`.)*

### Duplication
- 37. `radianceChangedModels` and `radianceReplacedModels` repeat the same loop. — `internal/api/radiance_ui.go:758-771` (and `:773-784`) *(Fixed: one `radianceOldModels` loop.)*
- 38. The GiB divisor is written three ways in about 25 places; there is no `bytesPerGiB` constant. — `internal/models/vram.go:239,861,947,969,977,1204,1393,1421` (and `internal/models/moe_split.go:180-310`, `internal/models/loop_layout.go:92,151`, `internal/recommend/group.go:207`) *(Fixed: `models.BytesPerGiB`; results bit-identical.)*
- 39. `dflashDraftKVGB` hard-codes `ub = 512`; `EffectiveUBatchSize()` gives that value. — `internal/models/vram.go:1412-1415` (and `internal/models/registry.go:436,447-452`) *(Fixed.)*
- 40. `OneBatchDecisionUBatch = 2048` repeats `DefaultBatchSize`. — `internal/models/decisions.go:215` (and `internal/models/registry.go:434`) *(Fixed.)*
- 41. `fileExists` is defined in three packages. — `internal/huggingface/interrupted.go:227-230` (and `internal/api/gen_set_form.go:482-485`, `internal/builder/rocminstall.go:274-277`) *(Fixed: `internal/fsutil` with `IsFile` and `IsNotDir`, so each caller keeps its meaning.)*
- 42. `resumeGenSet` and `resumeForkSet` bring back the inline checks that `genEnabled()`/`forksEnabled()` replaced (2026-12-05 #12). — `internal/api/download_resume.go:183,201` (and `internal/api/gen_jobs.go:536-545`) *(Fixed.)*

### Logging
- 43. A build stopped by the user is logged as `slog.Error("build failed")` with "signal: killed". — `internal/builder/builder.go:992` (callers `:862`, `:873`) *(Fixed: an ended build context logs "build stopped" at Info (user delete or shutdown).)*
- 44. Failures to read reasoning effort levels or speech voices are logged only at Debug. — `internal/api/reasoning_levels.go:75`, `internal/api/tts_voices.go:31` *(Fixed: Warn on the first failure per model, Debug after.)*
- 45. The eval dataset download wraps a raw `*url.Error` without `redact.Error`. — `internal/evaluate/datasets.go:262` *(Fixed.)*
- 46. The preset fetcher keeps a raw `*url.Error` from a request that can carry the HF token, and `debugMiss` logs it. — `internal/presets/fetcher.go:168` (logged at `:246`) *(Fixed: a test checks a redirect's `?sig=` value is not in the error.)*

### Security
- 47. The `-token` flag takes its default from `HF_TOKEN`, so `-h` prints the token. — `scripts/scrape-sampling-presets/main.go:51` *(Fixed.)*
- 48. There is no `.dockerignore`; compose builds with `context: .` send `.env`, `config.yaml`, `Caddyfile`, backups and keys to the builder. — `docker-compose.cpu.yml:4` (and `docker-compose.cuda.yml:4`, `docker-compose.rocm.yml:4`, `docker-compose.rocm-next.yml:11`) *(Fixed: `.dockerignore` keeps out `.git`, `.claude`, `.env*`, `config.yaml`, `Caddyfile`, backups, keys, models and data; `dist/` stays (the builds bind-mount the binary from it). Podman 6.2.1 still shows the whole folder in a RUN bind mount, so the file protects COPY only there; Docker BuildKit not tested.)*
- 49. Some environment variables are read outside `internal/config` (`SD_FFMPEG_PATH`, `ShareComputeBuffersEnv`, `EnvContainerName`, GPU group). None holds a secret. — `internal/generation/ffmpeg.go:43`, `internal/process/manager.go:254`, `internal/containerapi/self.go:43`, `internal/radiance/spec.go:155` *(Partly fixed: the container name and host GPU group IDs are read in `internal/config/host_env.go`. Kept: `SD_FFMPEG_PATH` and `LLAMA_SHARE_COMPUTE_BUFFERS` are the engines' own variables, read only to do the engine's lookup (same reason as `ROCM_PATH` in 2026-11-30).)*

### Testing
- 50. The test sleeps `3 * d.linger` to wait for cleanup. — `internal/huggingface/restart_test.go:69` *(Fixed with a test hook: `Downloader.lingerHook` (nil in production) replaces the linger sleep in the test.)*
- 51. A hand-written 5 s deadline loop, not `testutil.Eventually`. — `internal/api/radiance_ui_test.go:600` *(Fixed: `testutil.Eventually`.)*
- 52. The partial-failure branch of `fetchCandidates` is untested. — `internal/recommend/candidates.go:54` (and `internal/recommend/recommend_test.go:105`) *(Fixed: `TestFetchCandidatesSkipsOneFailedQuery`.)*
- 53. The `threeCards()` fixture is written three times. — `internal/models/embeddings_test.go:268`, `internal/autoconfig/verify_test.go:14`, `internal/api/autoconfig_gpus_test.go:12` *(Fixed: `hwtest.ThreeCards()` in `internal/testutil/hwtest`; `TestEmbeddingGPU` moved to an external test file to avoid a cycle. benchmark's `threeCards(used...)` is a different fixture and stays.)*

### Dependencies
- 54. Minor update for a direct dependency — `golang.org/x/sys@v0.50.0 (v0.50.0 -> v0.51.0)` *(Fixed: v0.51.0.)*
- 55. Old indirect dependency through gopsutil — `github.com/lufia/plan9stats@v0.0.0-20211012122336 (-> v0.0.0-20261101121723)` *(Not done: indirect, comes from gopsutil.)*
- 56. Old indirect dependency through mewkiz/flac — `github.com/mewkiz/pkg@v0.0.0-20250417130911 (-> v0.0.0-20261125230257)` *(Not done: indirect, comes from mewkiz/flac.)*
- 57. Old x/net in the module graph only (not compiled in) — `golang.org/x/net@v0.38.0 (-> v0.65.0)` *(Not done: module graph only, not compiled in; govulncheck is clean.)*
- 58. Old x/image in the module graph only — `golang.org/x/image@v0.23.0 (-> v0.49.0)` *(Not done: module graph only.)*
- 59. Deprecated oto/v2 in the module graph only, from go-mp3 — `github.com/hajimehoshi/oto/v2@v2.3.1 (-> v2.4.3, deprecated)` *(Not done: module graph only, from go-mp3's requirements.)*
- 60. The CUDA base image is on 12.x while the project uses CUDA 13 elsewhere — `Dockerfile.cuda nvidia/cuda:12.8.1-devel-ubuntu24.04` *(Won't fix for now (decided 2026-12-21): CUDA 12.8 still runs on drivers older than 580 and on Pascal/Volta cards, which CUDA 13 drops. Look again when llama.cpp or sd.cpp need CUDA 13.)*
- 61. govulncheck is not installed locally; it ran through `go run …@latest` (v1.11.0): no vulnerabilities — govulncheck tooling *(No change: CI runs govulncheck.)*
- 62. The local toolchain (go1.27.5) is newer than `go 1.26.0` in go.mod — Go toolchain *(No change: CI pins its own Go version.)*

go.sum is present and committed.

## Found during the fixes

- 63. [LOW] Four files on main were not gofmt-formatted; CI does not run gofmt. — `internal/api/radiance_card.go`, `internal/api/radiance_instances.go`, `internal/radiance/cardsettings.go`, `internal/monitor/apple_test.go` *(Fixed: the first three were formatted with their fixes, `apple_test.go` on its own. A gofmt check in CI is not added.)*
- 64. [MEDIUM] The Radiance edit dialog drops form errors: when editing, the instance lookup overwrites the error from `radianceFromForm`, so a bad field such as `idle_stop_min` is not reported. — `internal/api/radiance_ui.go` (`handleRadianceSaveForm`) *(Fixed: the lookup uses its own error variable; `TestRadianceEditReportsFormError` fails without the fix.)*

---

# Implementation Plan

## Quick Wins (< 30 min each)
| # | Finding | File(s) | Fix |
|---|---------|---------|-----|
| 1 | 48: no `.dockerignore` | repo root | Add `.dockerignore` for `.env`, `config.yaml`, `Caddyfile`, backups, `*.pem`, `*.key`, `.git` |
| 2 | 47: `-token` default prints the token | `scripts/scrape-sampling-presets/main.go:51` | Read `HF_TOKEN` after `flag.Parse` when the flag is empty |
| 3 | 45, 46: unredacted URL errors | `internal/evaluate/datasets.go:262`, `internal/presets/fetcher.go:168` | Wrap with `redact.Error` |
| 4 | 43: stopped build logged as Error | `internal/builder/builder.go:992` | Check `ctx.Err()` and log "build stopped" at Info |
| 5 | 9: `AceMusicReady` drops the unmarshal error | `internal/generation/acemusic.go:305` | Return the error |
| 6 | 27, 28, 29: `%v`, `fmt.Errorf` with no verbs, `sort.Strings` | ffmpeg.go, acemusic.go, fork_models.go, cardsettings.go | Use `%w`, `errors.New`, `slices.Sort` |
| 7 | 42: inline gen/fork checks | `internal/api/download_resume.go:183`, `:201` | Use `genEnabled()` and `forksEnabled()` |
| 8 | 14, 39, 40: MTP check inline, ub 512, 2048 | `internal/models/vram.go`, `decisions.go:215` | Use `drafterKeepsPipeline`, `EffectiveUBatchSize`, `DefaultBatchSize` |
| 9 | 7, 8: `parseForm` and `attachment()` not used | `radiance_card.go:200`, `gen_sound.go:490` | Call the shared helpers |
| 10 | 33, 34: createSound error forms and 413 | `internal/api/gen_sound.go:420`, `:423` | Use `writeOpenAIError`; check `*http.MaxBytesError` and return `tooLargeError` |
| 11 | 6, 32, 36: error text mismatch | `model_update.go:348`, `radiance_update.go`, `gen_acemusic.go` | One lowercase `%w` error; "failed to …" wording |
| 12 | 35: `decodeDownloadOwner` drops the error | `internal/api/download_resume.go:52` | Return the error and log it |
| 13 | 44: Debug-only lookup failures | `reasoning_levels.go:75`, `tts_voices.go:31` | Warn once per model, as #857 did |
| 14 | 22, 51: wait loops | `gen_measure_fresh_test.go:29`, `radiance_ui_test.go:600` | Use `testutil.Eventually` |
| 15 | 54: minor dependency update | go.mod | `go get golang.org/x/sys@v0.51.0` |

## Medium Effort (30 min - 2 hours each)
| # | Finding | File(s) | Fix |
|---|---------|---------|-----|
| 1 | 18: chi request logger | `internal/api/server.go:977` | A slog middleware: method, path without query, status, duration; Debug for 2xx, Info or Warn otherwise |
| 2 | 19: Radiance `Env` not masked | `radiance_instances.go`, `radiance_ui.go`, `radiance_instances.html` | `MaskEnvText` on output, `UnmaskEnvText` on save, as for forks; add a test |
| 3 | 1, 10: preset download and list handlers | `internal/api/models.go:163-305` | One "model plus optional projector" download helper and one generic list helper |
| 4 | 11: two preset partials | `decision_presets.html`, `speech_presets.html` | One parameterized card-table partial |
| 5 | 13: GGUF meta caches | `vram.go:1424`, `projector.go:117` | One (path, size, mtime) cache for `ParseGGUFMeta` |
| 6 | 12, 15, 38: constants and GiB helpers | models, autotune, autoconfig | `SpecDraftMTP` and similar constants, `bytesPerGiB`, a `GiBLabel` helper |
| 7 | 16: JSON state file helper | interrupted.go, probe.go, default_model_state.go | `jsonstore.SaveBestEffort` and `LoadBestEffort` |
| 8 | 17: Radiance edit carry-over | `radiance_instances.go:631`, `radiance_ui.go:568` | A `carryStoredFields(old, new)` helper |
| 9 | 37, 41: Radiance model loops, `fileExists` | radiance_ui.go, huggingface, api, builder | Share the helpers |
| 10 | 5: `sound-try.js` fetch | `web/static/sound-try.js` | Move to `apiCall`, handle the cancel rejection, add a jstest |
| 11 | 2, 3: benchmark handler tests | `bench.go`, `bench_jobs.go:1078` | Table tests for delete, compare and job delete |
| 12 | 21: backup export test | `internal/api/backup.go:24` | Test the header and `secrets=1` |
| 13 | 23, 24, 53: shared test helpers | containerrun, process, api, models, autoconfig tests | Move `waitFor`/`healthServer` to testutil, use `gguftest.Builder`, share `threeCards` |
| 14 | 25, 26, 50: timing-based tests | `containerrun/runner_test.go:366`, `:405`, `huggingface/restart_test.go:69` | Replace sleeps with channel signals from the fakes |
| 15 | 52: `fetchCandidates` partial failure | `internal/recommend/recommend_test.go` | Make the fake fail one query only |
| 16 | 49: env reads outside config | ffmpeg.go, manager.go, self.go, spec.go | Move the reads into `internal/config` |

## Complex (> 2 hours)
| # | Finding | File(s) | Fix |
|---|---------|---------|-----|
| 1 | 4: benchmarks.html inline JS untested | `web/templates/benchmarks.html` | Move the script to `web/static/benchmarks.js`; add jstests |
| 2 | 20: visualize.html inline JS untested | `web/templates/visualize.html` | Move the script out; test `buildGrid` and the Pareto scan |
| 3 | 30, 31: Mmproj/MMProj names, `GetStatus` | registry.go, runner.go and callers | Rename across the codebase (optional: touches many callers) |
| 4 | 60: CUDA 12.8 base image | `Dockerfile.cuda` | Move to CUDA 13 after a driver check on compute2 |

## Suggested Fix Order
1. Security and logging: `.dockerignore`, Radiance env masking, redaction, request logger. Most user effect for the least work.
2. Shared helpers: constants, GiB helpers, JSON state helper, GGUF meta cache, `fileExists`. Later refactors use them.
3. Handler and template refactors: preset handlers and partials, Radiance carry-over.
4. Tests: benchmark and backup handler tests, shared test helpers, timing fixes.
5. Extract the JS from benchmarks.html and visualize.html, with jstests.
6. Cosmetic: error wording, `%w`, `slices`, renames, dependency bumps.

## Verification
- [ ] `go build ./...` and `go vet ./...` report 0 errors
- [ ] `go test ./...` passes (includes the JS tests)
- [ ] `make installer-test` passes
- [ ] New tests cover the benchmark handlers, backup export, sound-try.js, benchmarks.js and visualize.js
- [ ] govulncheck is clean in CI
