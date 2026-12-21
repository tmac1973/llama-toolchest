# Code Audit Report

**Project**: Go 1.26 web app (chi, html/template + htmx, plain JS in `web/static` with node tests in `web/jstest`), manages llama.cpp / sd.cpp / fork / Radiance engines
**Scope**: full project (base: main db66bbf); findings already fixed or reasoned in CODE-AUDIT-2026-11-30.md and CODE-AUDIT-2026-12-05.md are left out
**Findings**: 62 total (4 high, 22 medium, 36 low)

---

## High Priority

### Duplication
- 1. `handleDownloadDecisionPreset` is a copy of `handleDownloadSpeechPreset`: the same preset lookup, model download, projector download and reply. The only difference is that the decision copy treats the projector as optional. — `internal/api/models.go:260-305` (and `internal/api/models.go:206-241`)

### Testing
- 2. No handler test covers benchmark delete or compare. Untested: 400 when `ids` is missing, 409 when the store is read-only, 500 when a save fails (`benchErrorStatus`), batch delete skipping runs that are already gone, and the `missing` list in compare. — `internal/api/bench.go:290`, `:305`, `:397`
- 3. No test covers `handleDeleteJob`. Untested: 409 when the job is running, 400 for the adhoc job, 400 for a bad `runs` value. Only the bulk `/api/benchmark-jobs/delete` path is tested. — `internal/api/bench_jobs.go:1078`
- 4. About 30 inline functions in benchmarks.html have no jstest (`filterBenchmarks`, `updateJobSelection`, `selectFinishedJobs`, `deleteSelectedRuns`, `submitNewJob`, `updateKLReferenceRow`). js_params_test.go pulls out only the parameter controls. — `web/templates/benchmarks.html:208`, `:1069`, `:1144`

## Medium Priority

### Standards
- 5. `sound-try.js` uses raw `fetch` and its own error reader, not `apiCall`. `cancel()` has no rejection handler, so a network failure on Cancel shows nothing and leaves an unhandled rejection. — `web/static/sound-try.js:164` (and `:113`, `:146`, `web/static/errors.js:125`)
- 6. The same file-read failure is a capitalized error string wrapped with `%v`, and it is copied into the Radiance update. — `internal/api/model_update.go:348` (and `internal/api/radiance_update.go:303`)
- 7. `handleRadianceModelCard` parses the form by hand with a bare `err.Error()` body, not the `parseForm` helper. — `internal/api/radiance_card.go:200` (and `internal/api/respond.go:59`)
- 8. The take download builds `Content-Disposition` inline, not with `attachment()`. — `internal/api/gen_sound.go:490` (and `internal/api/respond.go:69`)
- 9. `AceMusicReady` drops a JSON unmarshal error (`return false, nil`), so a bad `/api/info` body looks like "still starting". — `internal/generation/acemusic.go:305`

### Duplication
- 10. Four curated-preset list handlers are the same function; only the partial name and element type change. — `internal/api/models.go:243-256` (and `:163-174`, `:176-187`, `:189-201`)
- 11. `decision_presets.html` is `speech_presets.html` almost line for line. — `web/templates/partials/decision_presets.html:1-63` (and `web/templates/partials/speech_presets.html:1-61`)
- 12. `DecisionModelPreset.VRAMLabel`, `SpeechModelPreset.VRAMLabel` and api's `mibText` have the same MiB-to-GiB label body. — `internal/models/decisions.go:38-40` (and `internal/models/speech.go:33-35`, `internal/api/gen_vram.go:443-445`)
- 13. The `draftMeta` cache is a hand-written stat-keyed cache of `ParseGGUFMeta`, as `ReadProjectorCaps` is. — `internal/models/vram.go:1424-1450` (and `internal/models/projector.go:117-153`)
- 14. The MTP keep-pipeline check is written inline twice, although `drafterKeepsPipeline(cfg)` returns the same value. — `internal/models/vram.go:1373` (and `:955`, helper at `:1070-1072`)
- 15. Spec-type names have no constants: `"draft-mtp"` about 35 times in 14 files; `"draft-dflash"`/`"draft-dspark"` repeat in four packages. — `internal/models/vram.go:888,1405` (and `internal/models/specmodes.go:72-74`, `internal/autotune/plan.go:366,588`, `internal/autoconfig/advice.go:248-265`, `internal/models/specflags.go:95`)
- 16. The best-effort JSON state file save (MarshalIndent, `atomicfile.Write`, `slog.Warn`) and load are copied three times. — `internal/huggingface/interrupted.go:133-166` (and `internal/endpoints/probe.go:165-200`, `internal/api/default_model_state.go:35-77`)
- 17. The two Radiance edit paths copy `Locked`, `APIKey` and `PrevImage` by hand. — `internal/api/radiance_instances.go:631-640` (and `internal/api/radiance_ui.go:568-574`)

### Logging
- 18. chi's `middleware.Logger` writes every request (static files, htmx polls, SSE, `/v1`) as one plain Info line through std `log`, with the full URL and no fields. `-log-level` cannot quiet it alone. — `internal/api/server.go:977`

### Security
- 19. Radiance instance `Env` lines are not masked in the JSON API (`radianceInstanceView` embeds the whole instance) or the edit form. Fork `ExtraEnv` and runtime env use `config.MaskEnvText`; the save path needs a matching unmask. — `internal/api/radiance_instances.go:488` (also `:538`, `:611`, `:670`, `:798`; `internal/api/radiance_ui.go:346`, `:455`, `:675`; `web/templates/partials/radiance_instances.html:192`)

### Testing
- 20. visualize.html has about 560 lines of inline script; only `pointsWith` is tested. `buildGrid` (keeps the best value on collisions, a past bug) and the Pareto scan are not. — `web/templates/visualize.html:262`, `:419`
- 21. No test calls `handleBackupExport`: `Cache-Control: no-store` and `secrets=1` are untested at the HTTP layer. — `internal/api/backup.go:24`
- 22. The wait for the monitor's first reading has no deadline, so a failure hangs until the 10-minute `go test` timeout. — `internal/api/gen_measure_fresh_test.go:29`
- 23. Three api tests build GGUF bytes by hand with `binary.Write`, not `testutil/gguftest.Builder`. — `internal/api/recommend_seed_test.go:24`, `internal/api/bench_fork_info_test.go:22`, `internal/api/speech_caps_test.go:18`
- 24. containerrun and process each define `waitFor` and `healthServer`. — `internal/containerrun/runner_test.go:161` (and `internal/process/supervisor_test.go:32`)
- 25. A 100 ms sleep is used to prove the runner is still Starting. — `internal/containerrun/runner_test.go:366`
- 26. `TestRunnerStopDuringPull` sleeps 20 ms and assumes the pull has started; it should wait on a signal from `blockingPuller`. — `internal/containerrun/runner_test.go:405`

## Low Priority

### Standards
- 27. New code uses `sort.Strings`, against the 2026-12-01 decision for `slices`. — `internal/radiance/cardsettings.go:133` (and `:360`, `:418`)
- 28. New errors wrap with `%v`, not `%w`. — `internal/generation/ffmpeg.go:61` (and `:67`, `internal/api/fork_models.go:565`)
- 29. `fmt.Errorf` with no format verbs; should be `errors.New`. — `internal/generation/acemusic.go:312`
- 30. The projector initialism has two spellings in exported names (`MmprojPath`, `MmprojFilename` next to `IsMMProjFile`, `FindMMProj`). — `internal/models/registry.go:315` (and `:1584`, `:1716`, `internal/models/decisions.go:17`)
- 31. The new `process.Runner` interface puts the `GetStatus()` getter into a public contract. — `internal/process/runner.go:11` (and `internal/containerrun/runner.go:386`, `internal/process/supervisor.go:240`)
- 32. ACE Music warnings mix imperative and gerund wording; the codebase mostly uses "failed to …". — `internal/api/gen_acemusic.go:122` (and `:127`, `:426`, `:610`, `:637`)
- 33. `createSound` mixes `openAIError` with a hard-coded type and `writeOpenAIError`. — `internal/api/gen_sound.go:423` (and `:486`, `:436`)
- 34. `createSound` reports a body over `soundJSONLimit` as 400 "not valid JSON", not 413. — `internal/api/gen_sound.go:420` (and `internal/api/gen_video_jobs.go:181`, `internal/api/openai_error.go:53`)
- 35. `decodeDownloadOwner` returns only a bool and drops the unmarshal error. — `internal/api/download_resume.go:52` (and `:101`)
- 36. Radiance update status messages mix sentence case with lowercase `err.Error()` text. — `internal/api/radiance_update.go:175` (and `:233`, `:173`, `:292`)

### Duplication
- 37. `radianceChangedModels` and `radianceReplacedModels` repeat the same loop. — `internal/api/radiance_ui.go:758-771` (and `:773-784`)
- 38. The GiB divisor is written three ways in about 25 places; there is no `bytesPerGiB` constant. — `internal/models/vram.go:239,861,947,969,977,1204,1393,1421` (and `internal/models/moe_split.go:180-310`, `internal/models/loop_layout.go:92,151`, `internal/recommend/group.go:207`)
- 39. `dflashDraftKVGB` hard-codes `ub = 512`; `EffectiveUBatchSize()` gives that value. — `internal/models/vram.go:1412-1415` (and `internal/models/registry.go:436,447-452`)
- 40. `OneBatchDecisionUBatch = 2048` repeats `DefaultBatchSize`. — `internal/models/decisions.go:215` (and `internal/models/registry.go:434`)
- 41. `fileExists` is defined in three packages. — `internal/huggingface/interrupted.go:227-230` (and `internal/api/gen_set_form.go:482-485`, `internal/builder/rocminstall.go:274-277`)
- 42. `resumeGenSet` and `resumeForkSet` bring back the inline checks that `genEnabled()`/`forksEnabled()` replaced (2026-12-05 #12). — `internal/api/download_resume.go:183,201` (and `internal/api/gen_jobs.go:536-545`)

### Logging
- 43. A build stopped by the user is logged as `slog.Error("build failed")` with "signal: killed". — `internal/builder/builder.go:992` (callers `:862`, `:873`)
- 44. Failures to read reasoning effort levels or speech voices are logged only at Debug. — `internal/api/reasoning_levels.go:75`, `internal/api/tts_voices.go:31`
- 45. The eval dataset download wraps a raw `*url.Error` without `redact.Error`. — `internal/evaluate/datasets.go:262`
- 46. The preset fetcher keeps a raw `*url.Error` from a request that can carry the HF token, and `debugMiss` logs it. — `internal/presets/fetcher.go:168` (logged at `:246`)

### Security
- 47. The `-token` flag takes its default from `HF_TOKEN`, so `-h` prints the token. — `scripts/scrape-sampling-presets/main.go:51`
- 48. There is no `.dockerignore`; compose builds with `context: .` send `.env`, `config.yaml`, `Caddyfile`, backups and keys to the builder. — `docker-compose.cpu.yml:4` (and `docker-compose.cuda.yml:4`, `docker-compose.rocm.yml:4`, `docker-compose.rocm-next.yml:11`)
- 49. Some environment variables are read outside `internal/config` (`SD_FFMPEG_PATH`, `ShareComputeBuffersEnv`, `EnvContainerName`, GPU group). None holds a secret. — `internal/generation/ffmpeg.go:43`, `internal/process/manager.go:254`, `internal/containerapi/self.go:43`, `internal/radiance/spec.go:155`

### Testing
- 50. The test sleeps `3 * d.linger` to wait for cleanup. — `internal/huggingface/restart_test.go:69`
- 51. A hand-written 5 s deadline loop, not `testutil.Eventually`. — `internal/api/radiance_ui_test.go:600`
- 52. The partial-failure branch of `fetchCandidates` is untested. — `internal/recommend/candidates.go:54` (and `internal/recommend/recommend_test.go:105`)
- 53. The `threeCards()` fixture is written three times. — `internal/models/embeddings_test.go:268`, `internal/autoconfig/verify_test.go:14`, `internal/api/autoconfig_gpus_test.go:12`

### Dependencies
- 54. Minor update for a direct dependency — `golang.org/x/sys@v0.50.0 (v0.50.0 -> v0.51.0)`
- 55. Old indirect dependency through gopsutil — `github.com/lufia/plan9stats@v0.0.0-20211012122336 (-> v0.0.0-20261101121723)`
- 56. Old indirect dependency through mewkiz/flac — `github.com/mewkiz/pkg@v0.0.0-20250417130911 (-> v0.0.0-20261125230257)`
- 57. Old x/net in the module graph only (not compiled in) — `golang.org/x/net@v0.38.0 (-> v0.65.0)`
- 58. Old x/image in the module graph only — `golang.org/x/image@v0.23.0 (-> v0.49.0)`
- 59. Deprecated oto/v2 in the module graph only, from go-mp3 — `github.com/hajimehoshi/oto/v2@v2.3.1 (-> v2.4.3, deprecated)`
- 60. The CUDA base image is on 12.x while the project uses CUDA 13 elsewhere — `Dockerfile.cuda nvidia/cuda:12.8.1-devel-ubuntu24.04`
- 61. govulncheck is not installed locally; it ran through `go run …@latest` (v1.11.0): no vulnerabilities — govulncheck tooling
- 62. The local toolchain (go1.27.5) is newer than `go 1.26.0` in go.mod — Go toolchain

go.sum is present and committed.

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
