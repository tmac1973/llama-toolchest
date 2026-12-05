# Code Audit Report

**Project**: Go 1.26 web app (chi, html/template + htmx, plain JS in `web/static` with node tests in `web/jstest`), manages llama.cpp / sd.cpp / fork / Radiance engines
**Scope**: full project (base: main 64fccfb); findings already fixed or reasoned in CODE-AUDIT-2026-11-30.md are left out
**Findings**: 61 total (4 high, 23 medium, 34 low)

---

## High Priority

### Standards
- 1. The upload dialog's Discard button swallows every error with `.catch(() => {})` and never checks `r.ok`. A refused discard looks like success. `loadPartials` also returns silently on a failed request. — `web/static/model-upload.js:381` (and `web/static/model-upload.js:358`) *(#857 stage 5: Discard checks the answer, keeps the row and shows the server's message; a failed list load says so. Checked in a browser.)*

### Duplication
- 2. Fork and generation model sets compute download progress with the same code: byte totals, a status switch, GB conversion, percent, `FreeGB` from `AvailableForDownload()`. — `internal/api/fork_models.go:148-208` (and `internal/api/gen_models.go:174-237`) *(#857 stage 3: `downloadState`, `setProgress` and `freeDownloadGB` in `set_downloads.go`. Fork sets still take the larger of disk and download bytes per file group; gen sets add them.)*
- 3. `runInstanceCell` copies the router cell's run lifecycle: build `BenchmarkRun`, `store.Save`, `SaveJob`, `runner.Run`, `store.Get`, the "run ended with status" check, the Cards re-save. One copy uses `fmt.Errorf("%s", …)` (should be `errors.New`). — `internal/benchmark/instance_cell.go:89-143` (and `internal/benchmark/job_runner.go:709-765`, `:822-833`) *(#857 stage 4: `newCellRun` and `executeCellRun` in `job_runner.go`; router and instance cells use both, capability cells use `newCellRun`.)*
- 4. Four TTL caches are written by hand (mutex + map + `time.Since` check + lazy map init). The newest, `radianceSearchCache`, does not use `syncmap.Map` from #796. A small generic TTL cache would cover all four. (Standards + Duplication) — `internal/api/radiance_search.go:96-131` (and `internal/api/gen_set_resolve.go:53-73`, `internal/api/hf.go:662-680`, `internal/api/projector.go:43-67`) *(#857 stage 2: `syncmap.TTL` holds all four; the projector cache picks its age limit per entry with `Lookup`.)*

## Medium Priority

### Standards
- 5. The upload store cache is a package-level mutex + lazy map outside `Server`. #796 replaced this pattern; it also shares state across `Server`s in tests. — `internal/api/model_upload.go:23` (and `:31`) *(#857 stage 2: `Server.uploadStores`, a `syncmap.Map` with the new `GetOrSet`.)*
- 6. The upload plan builds its own "not enough free disk space" message (other wording, status 200 + `error` field) instead of the shared `checkDownloadSpace` from #792. — `internal/api/model_upload.go:101` (and `internal/api/disk_space.go:19`) *(#857 stage 3: the plan uses `checkSpace(need, "upload")`, the same check as `checkDownloadSpace`; it still answers 200 with `error`, because the dialog shows the file list beside the message.)*
- 7. `validateInstanceTargets` returns capitalized errors with a final period. The rest of the path uses the lowercase style from #808. — `internal/api/bench_instances.go:337-354` *(#857 stage 4: fixed.)*
- 8. Engine-target prefixes are raw literals again. `engineLabel` hard-codes `"radiance:"`, `"endpoint:"`, `"gen:"`; `"gen:"` is built in three places; `benchmark` defines its own `"fork:"`/`"radiance:"` copies next to `config.DefaultModelForkPrefix` and `radianceKey`. (Standards + Duplication) — `internal/api/engine_label.go:33-38` (and `internal/benchmark/target.go:21-22`, `internal/config/default_model.go:28`, `internal/api/instance_keys.go:14`, `internal/api/gen_timings.go:19`, `internal/api/sidebar_map.go:78`, `internal/api/gen_vram.go:394`, `internal/api/endpoints.go:271`) *(#857 stage 2: new leaf package `internal/enginekey` holds the four prefixes; `config`, `benchmark` and `api` use it. `upstream.Kind` uses `upstreamEndpoint`/`upstreamRadiance`.)*
- 9. Engine tab IDs, kinds and labels (`"llama"`, `"generation"`, `"radiance"`, `"fork-"+id`, `"endpoints"`) are bare strings across files; `benchmark` has typed `TargetKind` for the same idea. (Standards + Duplication) — `internal/api/engine_tabs.go:96-112,165,197,221,244,311` (and `internal/api/available_models.go:31-35,63,93`, `internal/api/engine_notes.go:250-264`, `internal/api/endpoints.go:117,181,244`, `internal/api/radiance_instances.go:367`) *(#857 stage 2: `tab*` constants, `forkTabID` and `engineTabLabels` in `engine_tabs.go`; kinds stay plain strings because the templates compare them.)*
- 10. `model-upload.js` does not follow the other modules: no IIFE, top-level globals, 2-space indent, async/await, and its own error reading instead of `apiCall`/`errorMessageFrom`. — `web/static/model-upload.js:9` (and `:51`, `:239`, `web/static/errors.js:24`) *(#857 stage 5: wrapped in an IIFE with 4-space indent; `window.modelUpload` and the test exports stay. Kept: `async`/`await`, because the send loop is strictly one request after another, and the dialog's own message line in place of the page notice, as with `data-own-errors`. One `uploadErrorText` helper replaces the four hand-written error reads.)*
- 11. The Download Models page has its own inline WAI-ARIA tab code and keeps the tab in `?open=`. Server, Models and Settings use the shared `engine-tabs.js` (URL hash). (Standards + Duplication) — `web/templates/models_browse.html:164-215` (and `web/static/engine-tabs.js:25-95`) *(#857 stage 5: the tabs run on `engineTabs`; tab IDs are the old `?open=` names, so the hash is `#embedding`. `?open=` links still open their tab and move to the hash; the app's own links use the hash now. Checked in a browser.)*

### Duplication
- 12. `forksEnabled()` / `genEnabled()` exist, but `!s.forksOn() || s.forks == nil` and `!s.generationOn() || s.gen == nil` are inline in about 14 places. — `internal/api/engine_tabs.go:194,239,288` (and `internal/api/available_models.go:64,88`, `internal/api/recommend.go:204,215`, `internal/api/v1models.go:121,277`, `internal/api/service.go:296`, `internal/api/gen_images.go:251`, `internal/api/gen_vram.go:374`, `internal/api/fork_instances.go:461`) *(#857 stage 3: fixed in 10 files.)*
- 13. Fork name from an instance (`Instance` → `findFork`/`forks.Find` → `Name`, fall back to ID) is written four times; `engineLabel` bypasses the swappable `findFork`. — `internal/api/engine_label.go:16-26` (and `internal/api/bench_instances.go:42-49,371-374`, `internal/api/recommend.go:206-210`) *(#857 stage 3: `instanceFork`, which uses the swappable `findFork`, and `forkName`. `forkBenchInfo` keeps its own lookup because it gives a different error for each missing part.)*
- 14. `genStore(w)` and `forkStore(w)` are the same function; `radianceModelsReady` is a third variant with its own message. — `internal/api/fork_models.go:36-46` (and `internal/api/gen_models.go:55-65`, `internal/api/radiance_models.go:329-335`) *(#857 stage 3: generic `featureStore` for gen and fork stores. `radianceModelsReady` stays: Radiance models have no store to check, and its message says "is", not "are".)*
- 15. "Cancel every running download of this set" is the same loop in three places. — `internal/api/fork_models.go:372-380` (and `internal/api/gen_models.go:610-614`, `internal/api/radiance_models.go:620-625`) *(#857 stage 3: `cancelRunning`.)*
- 16. `huggingface.SafeModelID` has no inverse; `modelupload` redoes the forward step and the reverse is written four times. — `internal/modelupload/modelupload.go:155,272` (and `internal/huggingface/names.go:9-11`, `internal/models/registry.go:1478`, `internal/api/bench_instances.go:142-147`, `internal/api/eval_data.go:102`) *(#857 stage 2: the pair moved to `models.SafeModelID`/`models.ModelIDFromSafe`, since `huggingface` imports `models`. `radianceEntryRepo` keeps its own first-`--` cut.)*
- 17. Each Hugging Face call repeats NewRequest/SetAuth/Do/close/status check/decode; `SearchTag` adds another copy, ModelScope does it twice. — `internal/huggingface/tagsearch.go:52-70` (and `internal/huggingface/client.go:62-110`, `internal/huggingface/list.go:145-167`, `internal/modelscope/client.go:125-140,250-262`) *(#857 stage 2: HF uses the `getJSON` that `list.go` had, plus `getModelJSON` for `statusError`; `Search`, `SearchTag`, `GetModel` and `RepoCommit` now also retry a 429 once. The paged `tree` and the HEAD in `FileAccess` stay. ModelScope has `doJSON`.)*
- 18. Copy-to-clipboard is written three ways; the traffic viewer calls `navigator.clipboard` directly and skips the non-secure-context fallback in `copyToClipboard`. — `web/static/traffic.js:264` (and `web/static/log-panel.js:48-61`, `web/templates/server.html:1113-1121`, `web/templates/partials/gen_set_details.html:56`) *(#857 stage 5: `flashCopy(btn, text, what)` in `log-panel.js` does the copy, the flash (text or `data-icon-check`) and the failure notice; the log panel, the copy buttons, the command button and the traffic viewer use it.)*

### Security
- 19. "Read models" sends a saved endpoint's API key to any URL. A blank key field loads the stored key by `id`, and the form gives `base_url`. A caller who reaches `/api` (no login outside `--secure`) can post a saved `id` with their own host and receive the key as a Bearer header. — `internal/api/endpoints_ui.go:211-216` *(2026-12-05: `/api` has no login outside `--secure` by design, so this is not an attack path there; in `--secure` only the admin reaches `/api`. It still applies as a mistake: typing another host in the form sent the stored key there. Fixed: the stored key goes only to the scheme + host it was saved for.)*
- 20. Editing an endpoint keeps the stored API key when the base URL changes to another host. The key then goes to the new host on every probe and proxied request. — `internal/api/endpoints_ui.go:144-148` *(2026-12-05: fixed with 19: saving a blank key on another host is refused with a message.)*
- 21. A fork instance's `ExtraEnv` is shown unmasked in the JSON list and the edit form, while the runtime env is masked with `config.MaskEnvText`. — `internal/api/fork_instances.go:45` (and `internal/api/fork_instances_ui.go:224`) *(2026-12-05: not an access problem under the open-`/api` design, but the runtime env masks the same values. Fixed: masked in the form and JSON list, a masked line keeps the stored value.)*

### Testing
- 22. `TestEngineTabsJS` and `TestInstanceLogsJS` are missing from the Makefile `js-test` `-run` list. Without node, CI silently loses this coverage. — `Makefile:94` (and `internal/api/js_engine_tabs_test.go:13`, `internal/api/js_instance_logs_test.go:14`) *(#857 stage 1: `js-test` now runs `-run 'JS$'`, so every `Test…JS` runs with no list to keep.)*
- 23. The fork side of instance benchmarks has no success-path test (`forkBenchInfo`, `forkInstanceModel`, `forkRunningBuild`); only Radiance is measured end to end. — `internal/api/bench_instances.go:37,68,86` *(#857 stage 4: `bench_fork_info_test.go`. The test found a bug: `forkRunningBuild` searched `builder.List()`, which holds llama.cpp builds only, so it never matched a fork's running binary and always named the newest build. Fixed with `ListProject(forkID)`.)*
- 24. `instanceCellLabels` has no test (deleted instance, `s.forks == nil`). — `internal/api/bench_instances.go:362` *(#857 stage 4: `TestInstanceCellLabels`.)*
- 25. New tests use hand-written deadline/sleep loops instead of `testutil.Eventually`. — `internal/api/endpoints_test.go:129`, `internal/api/model_update_test.go:137,155`, `internal/api/projector_test.go:211`, `internal/api/gen_video_jobs_test.go:297`, `internal/radiance/manager_test.go:326` *(#857 stage 1: fixed, except the loop in `gen_video_jobs_test.go:297`: it runs in a goroutine, where `Eventually` cannot call `t.Fatal`.)*
- 26. `fakeEndpoint` and `fakeFork` are two copies of one fake OpenAI upstream (recorded requests, stream/non-stream chat with `timings`, `/v1/models`). — `internal/api/endpoints_test.go:23` (and `internal/api/fork_proxy_test.go:24`) *(#857 stage 1: both fakes keep their own routes and share `upstreamLog` and `writeChatAnswer` in `fake_upstream_test.go`.)*
- 27. The inline phone-shell JS (summary copy on `htmx:afterSettle`, `status-away` observer, tap to top) has no jstest; `home_page_test.go` only checks markup. — `web/templates/layout.html:1207` *(#857 stage 5: `web/static/phone-shell.js` with `phone_shell_test.js`. Checked at phone width in a browser.)*

## Low Priority

### Standards
- 28. `modelupload.Store` keeps its own mutex-guarded map of per-path locks, the pattern `syncmap` replaced. — `internal/modelupload/modelupload.go:124-136` *(#857 stage 2: fixed with 5.)*
- 29. New `http.Error` messages are full capitalized sentences next to lowercase ones in the same handlers. — `internal/api/fork_models.go:368` (and `internal/api/models.go:478`, `internal/api/disk_space.go:19`) *(#857 stage 6: kept. These messages are shown on the page as they are, so they are full sentences; `writeRadianceError` capitalizes for htmx for the same reason. The lowercase ones are API errors.)*
- 30. New code uses `sort.Slice`/`sort.SliceStable`/`sort.Strings` against the 2026-12-01 `slices` decision. — `internal/modelupload/modelupload.go:502`, `internal/benchmark/job_runner.go:1326,1446`, `internal/benchmark/benchmark.go:1448`, `internal/benchmark/job.go:198` *(#857 stage 4: the benchmark lines listed here use `slices`; `modelupload.go:502` is left for stage 6.)* *(#857 stage 6: `modelupload.go` done; the finding is closed.)*
- 31. The error from `s.radiance.Instance` after a save is dropped, so a failed reread renders an empty instance instead of `writeRadianceError`. — `internal/api/radiance_ui.go:635` *(#857 stage 6: fixed.)*

### Duplication
- 32. Repeated inline predicates: "fork has a complete set" (twice) and "gen instance is served" (`Enabled && ReservedMiB > 0`, four files). — `internal/api/engine_tabs.go:104-109,273-277` (and `internal/api/available_models.go:68`, `internal/api/engine_tabs.go:207`, `internal/api/v1models.go:126`, `internal/api/recommend.go:217`) *(#857 stage 3: `completeForkSets` and `genServed`.)*
- 33. Small text helpers repeated: "Radiance is switched off…" ×5, forks-off ×3, two "N … ago" helpers, three more duration formatters. — `internal/api/radiance_instances.go:222,499`, `internal/api/bench_instances.go:40,101,196,316`, `internal/api/recommend_view.go:303-313`, `internal/api/bench_eval_display.go:183-199`, `internal/api/engine_tabs.go:357`, `internal/api/engine_notes_view.go:330`, `internal/api/gen_instances.go:148` *(#857 stage 2: `radianceOff` constant; one `agoText` (minutes, hours, then days); the KL cache list now says "5 minutes ago" in place of "5 min ago". Kept: the forks-off messages (two different texts), and `shortDuration`, `formatSeconds` and `durationText`, which make three different formats on purpose (tab badge, notes, estimates).)*

### Logging
- 34. "build failed to start" is logged at Error for user validation failures (bad profile/ref) that return 400. — `internal/api/build.go:487` *(#857 stage 6: Warn "build refused"; `StartBuild` has no error type that tells a bad request from a server fault, and the handler answers 400.)*
- 35. Every non-200 from the DGL cancel route is logged at Info as "before master-1132"; only 404 means that. — `internal/api/gen_dgl.go:200` *(#857 stage 6: 404 at Info as before; any other status at Warn.)*
- 36. A failed projector lookup is logged at Debug but cached as failed, so a missing vision flag has no visible reason. — `internal/api/projector.go:100` *(#857 stage 6: Warn; a failed lookup is kept for `projectorRetryTTL`, so at most one line per repo per 10 minutes.)*
- 37. slog message starts with a capital ("MTP drafter head downloaded…"). — `internal/api/hf.go:579` *(#857 stage 6: reworded to start lowercase; "MTP" is an acronym and stays.)*

### Security
- 38. Migration writes the new config (with `hf_token`, `api_key`) with plain `> "$dst"` and no `chmod 600`. — `scripts/lib/migrate.sh:194` *(2026-12-05: fixed: file is made 0600 before the secrets are written; installer test checks the mode.)*
- 39. Migration snapshot `~/llt-migrate-<ts>` holds a full config copy, made with default mode and never removed. — `scripts/lib/migrate.sh:255,331` *(2026-12-05: fixed: snapshot folder is 0700 and the end message says it holds the secrets. It is kept on purpose as the rollback copy.)*
- 40. `GITHUB_TOKEN` goes on the curl command line (visible in `ps`). — `scripts/lib/host.sh:1509` *(2026-12-05: fixed: header goes to curl on stdin with `-H @-`.)*
- 41. setup.sh help example puts the admin password on argv (`caddy hash-password --plaintext s3cret`), against the script's own rule. — `setup.sh:3258` *(2026-12-05: fixed: help uses `--auth-pass-file`; docs/secure.md reads the password from stdin.)*
- 42. `cmd/agent` always builds `http://` URLs, so `LLAMA_API_KEY` goes in clear to a remote `-host` with no warning. — `cmd/agent/main.go:261` *(2026-12-05: fixed: warning on stderr; `-port 443` now uses https, which the help example needed.)*
- 43. The live traffic viewer streams full `/v1` bodies on the `/api` side (no login outside `--secure`), so key-protected traffic is readable while it is open. — `internal/api/traffic.go:20` *(2026-12-05: left as is: same as the open `/api` decision of 2026-12-01; in `--secure` the viewer is behind the admin login.)*

### Testing
- 44. `Probe` tests cover only 200 and 401: not the generic non-200 branch, bad JSON, empty ids, or a transport error. — `internal/endpoints/probe.go:64,76` *(#857 stage 6: `TestProbeErrors`.)*
- 45. `Prober.Last` and `Endpoint.Serves` are not tested directly; nothing checks that `Forget` keeps model details. — `internal/endpoints/probe.go:137`, `internal/endpoints/store.go:51` *(#857 stage 6: `TestProberLastAndForget`, `TestEndpointServes`.)*
- 46. The `ROCrDevices`/`BuildSpec` error for an unknown GPU index is untested. — `internal/radiance/spec.go:232` *(#857 stage 6: no change: `TestBuildSpec` in `manager_test.go` already checks the unknown-GPU error through `BuildSpec`.)*
- 47. `benchUseUnavailable` refusing fork/Radiance runs (`run.Engine != nil`) is untested. — `internal/api/bench_use.go:62` *(#857 stage 4: `TestBenchUseRefusesAnInstanceRun`.)*
- 48. `radianceReadFits` error paths (request fails, non-200) are untested. — `internal/api/radiance_context.go:113` *(#857 stage 6: `TestRadianceReadFitsKeepsFitsOnErrors`.)*
- 49. `TestServerPageForkCard` and `TestServerPageEngineTabs` assert the same fork-tab markup. — `internal/api/fork_instances_ui_test.go:34` (and `internal/api/engine_tabs_ui_test.go:44`) *(#857 stage 1: fixed.)*
- 50. `TestServerPageEngineTabs` asserts whole escaped JS trigger expressions, which breaks on harmless reordering. — `internal/api/engine_tabs_ui_test.go:46` *(#857 stage 1: only the `engineTabs.isOpen(…)` part is checked.)*
- 51. Fork test setup (`ForksEnabled = true; forks.Load; AddInstance`) is repeated instead of one helper. — `internal/api/bench_instances_test.go:146`, `internal/api/fork_models_test.go:65,305`, `internal/api/engine_tabs_test.go:101` *(#857 stage 1: `enableForks(t, s)`; the other `ForksEnabled = true` lines only flip the switch and stay.)*
- 52. `TestMonitorSummaryLine` no-GPU check only rejects "VRAM 0"; it does not check the "CPU" prefix. — `internal/api/sidebar_map_test.go:155` *(#857 stage 1: fixed.)*

### Dependencies
- 53. Deprecated indirect module (module graph only, via go-mp3, not built) — `github.com/hajimehoshi/oto/v2@v2.3.1 (v2.3.1 -> v2.4.3, deprecated)` *(#857: not planned; graph-only, never built.)*
- 54. Graph-only deps behind (not in the build list; govulncheck clean) — `golang.org/x/net@v0.38.0 (-> v0.63.0)`, `golang.org/x/image@v0.23.0 (-> v0.48.0)`, `github.com/jszwec/csvutil@v1.10.0 (-> v1.10.2)` *(#857: not planned; graph-only, never built.)*
- 55. Old pseudo-version indirect deps — `github.com/mewkiz/pkg`, `github.com/lufia/plan9stats`, `github.com/icza/mighty`, `golang.org/x/xerrors` *(#857: not planned; graph-only, never built.)*
- 56. `go.mod` says `go 1.26.0` but CI and the local toolchain use 1.27, so the minimum is never tested — `go.mod go directive (1.26.0 vs CI 1.27)` *(#857 stage 6: new `min-go` job builds and vets with the go.mod version; checked locally with go1.26.0.)*
- 57. — `actions/setup-go@v5 (v5 -> v6)`, 4 uses *(#857 stage 6: all `actions/setup-*` on v7, in ci, docs and release.)*
- 58. — `actions/setup-node@v4 (v4 -> v6)` *(#857 stage 6: v7.)*
- 59. CI installs govulncheck `@latest` (not reproducible) — `.github/workflows/ci.yml` *(#857 stage 6: pinned to v1.10.0.)*
- 60. CUDA base image on 12.x — `nvidia/cuda@12.8.1-devel-ubuntu24.04 (12.8.1 -> 13.x)` *(#857: left for a separate decision: CUDA 13 images change the driver users need.)*
- 61. Docs deps not checked (no venv) — `zensical@0.1.0 (docs/requirements.txt)` *(#857 stage 6: zensical 0.1.5 and its dependencies (pymdown-extensions 13.1.2); `zensical build --strict` passes.)*

Clean: govulncheck reports no vulnerabilities; all direct Go deps are current; go.sum is committed; vendored htmx is 2.0.11 (current).

---

# Implementation Plan

## Quick Wins (< 30 min each)
| # | Finding | File(s) | Fix |
|---|---------|---------|-----|
| 1 | Discard swallows errors (1) | `web/static/model-upload.js:358,381` | Check `r.ok`, show the error with `errorMessageFrom`; show a load failure in the box |
| 2 | JS tests missing from `js-test` (22) | `Makefile:94` | Add `TestEngineTabsJS|TestInstanceLogsJS`; add a test that compares the list with `js_*_test.go` |
| 3 | Read models leaks key (19) | `internal/api/endpoints_ui.go:211` | Use the stored key only when the form's normalized `base_url` equals the stored one |
| 4 | Edit keeps key on new host (20) | `internal/api/endpoints_ui.go:144` | Same check: drop the old key when the host changes; say so in the form |
| 5 | Fork ExtraEnv unmasked (21) | `internal/api/fork_instances.go:45`, `fork_instances_ui.go:224` | Mask with `config.MaskEnvText`; keep masked values on save as the runtime env does |
| 6 | `validateInstanceTargets` error style (7) | `internal/api/bench_instances.go:337-354` | Lowercase, no period |
| 7 | Dropped `s.radiance.Instance` error (31) | `internal/api/radiance_ui.go:635` | Route through `writeRadianceError` |
| 8 | `sort.*` in new code (30) | `modelupload.go:502`, `job_runner.go:1326,1446`, `benchmark.go:1448`, `job.go:198` | `slices.Sort*` |
| 9 | `http.Error` sentence style (29) | `fork_models.go:368`, `models.go:478`, `disk_space.go:19` | Match handler style |
| 10 | Log levels and capital (34-37) | `build.go:487`, `gen_dgl.go:200`, `projector.go:100`, `hf.go:579` | Warn for validation errors; 404 only at Info; Warn on first projector failure; lowercase message |
| 11 | Script secret handling (38-41) | `scripts/lib/migrate.sh:194,255,331`, `host.sh:1509`, `setup.sh:3258` | `umask 077`/`chmod 600`; snapshot `mkdir -m 700`; curl header from `-H @file` or `--config -`; help reads password from stdin |
| 12 | `cmd/agent` plain HTTP (42) | `cmd/agent/main.go:261` | Warn when key + non-local host; allow an `https` flag |
| 13 | Traffic clipboard (18, part) | `web/static/traffic.js:264` | Use `copyToClipboard` |
| 14 | Weak/fragile test asserts (49, 50, 52) | `fork_instances_ui_test.go:34`, `engine_tabs_ui_test.go:46`, `sidebar_map_test.go:155` | Drop the duplicate assert; assert the `isOpen('generation')` call only; check "CPU" prefix |
| 15 | CI tooling (56-59) | `.github/workflows/ci.yml`, `go.mod` | Bump setup-go/setup-node; pin govulncheck; raise go directive to 1.27 or add a 1.26 job |

## Medium Effort (30 min - 2 hours each)
| # | Finding | File(s) | Fix |
|---|---------|---------|-----|
| 1 | Generic TTL cache (4, 5, 28) | `radiance_search.go`, `gen_set_resolve.go`, `hf.go`, `projector.go`, `model_upload.go:23`, `modelupload.go:124` | Add `syncmap.TTL[K,V]`; move upload cache onto `Server`; per-path locks via `syncmap` |
| 2 | Download progress helper (2) | `fork_models.go:148-208`, `gen_models.go:174-237` | One `setDownloadProgress(statuses)` helper used by both |
| 3 | Instance cell lifecycle (3) | `instance_cell.go:89-143`, `job_runner.go:709-833` | Extract `runCell(run, launch)` shared by router and instance cells |
| 4 | Engine keys and tab kinds (8, 9) | `engine_label.go`, `benchmark/target.go`, `instance_keys.go`, `engine_tabs.go`, others | One small package of prefix and kind constants used by `api` and `benchmark` |
| 5 | Feature gates and store helpers (12, 14, 15, 33 off-messages) | `engine_tabs.go`, `fork_models.go`, `gen_models.go`, `radiance_models.go`, others | Use `forksEnabled()`/`genEnabled()`; one `featureStore` helper; one `cancelSetDownloads`; message constants |
| 6 | Fork name lookup and predicates (13, 32) | `engine_label.go`, `bench_instances.go`, `recommend.go`, `engine_tabs.go` | `s.forkName(instID)`, `forkHasCompleteSet`, `genServed` helpers |
| 7 | `SafeModelID` inverse (16) | `huggingface/names.go`, `modelupload.go`, `registry.go`, `bench_instances.go`, `eval_data.go` | Add `huggingface.ModelIDFromSafe`, use it everywhere |
| 8 | HF/ModelScope request helper (17) | `huggingface/*.go`, `modelscope/client.go` | `getJSON(ctx, url, &out)` per client |
| 9 | Upload disk-space check (6) | `model_upload.go:101` | Call `checkDownloadSpace` |
| 10 | Download Models tabs (11) | `models_browse.html:164-215`, `engine-tabs.js` | Use `engineTabs`; keep `?open=` support as a redirect to hash if links rely on it |
| 11 | model-upload.js style (10) | `web/static/model-upload.js` | Wrap in an IIFE, use `apiCall`/`errorMessageFrom`; keep async/await only if accepted as the new style |
| 12 | Clipboard helper (18) | `log-panel.js`, `server.html`, `gen_set_details.html` | One `copyWithFlash(btn, text)` |
| 13 | Missing tests (23, 24, 27, 44-48) | `bench_instances.go`, `layout.html`, `endpoints/probe.go`, `radiance/spec.go`, `bench_use.go`, `radiance_context.go` | Add the listed cases; move phone-shell JS to a static file with a jstest |
| 14 | Test helpers (25, 26, 51) | listed tests | `testutil.Eventually`; one shared fake OpenAI upstream; `enableForks(t, s)` |

## Complex (> 2 hours)
| # | Finding | File(s) | Fix |
|---|---------|---------|-----|
| 1 | Traffic viewer reads key-protected bodies without login (43) | `internal/api/traffic.go:20` | Decide policy: require `api_key` (or admin auth) on the viewer stream when a key is set, or document it as by design |

## Suggested Fix Order
1. Security: endpoint key checks and ExtraEnv masking (Quick Wins 3-5), then the script fixes. These are the only user-facing risks.
2. Shared code: TTL cache, engine key constants, store/gate helpers, `SafeModelID` inverse, HF request helper. Later refactors build on them.
3. Refactors: download progress, instance cell lifecycle, fork name lookup, Download Models tabs, model-upload.js.
4. Tests: Makefile list first, then missing cases and shared test helpers.
5. Cosmetic: error/log wording, `slices`, CI and dependency bumps.

## Verification
- [ ] `go build ./...` and `go vet ./...` report 0 errors
- [ ] `go test ./...` and `make js-test` pass
- [ ] New tests cover the fork benchmark path, `instanceCellLabels`, `Probe` errors and phone-shell JS
- [ ] Docs updated where a fix changes what users see (endpoint key rule, masked fork env)
