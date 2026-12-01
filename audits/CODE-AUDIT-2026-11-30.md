# Code Audit Report

**Project**: Go 1.26 control plane (chi, slog, `go test -race`) with htmx templates and plain JS; Go `testing` tests next to the source, node tests in `web/jstest`
**Scope**: full project (minus site/, docs/, plan/, audits/, bin/ and vendored minified JS)
**Findings**: 63 total (5 high, 24 medium, 34 low)

govulncheck found no vulnerabilities. go.sum is committed. Two findings were checked by hand:
the backup-secrets finding was moved from high to medium, because an `/api` with no login is
the intended design outside `--secure` mode (see the comment in `internal/api/backup.go` and
the Help page); the Radiance `Emit` race was confirmed (`Emit` returns when the line is on the
channel, not when `followLogs` has handled it).

---

## High Priority

### Duplication
- `forkReservationAllocations` and `radianceReservationAllocations` are near-identical: the same whole-GPU striped allocation, the same per-GPU loop and math — `internal/api/fork_instances_ui.go:227` and `internal/api/radiance_ui.go:789`
- `forkVRAM` and `radianceVRAM` repeat the same whole-GPU reservation block (init, `Using`, `Reserved`, `Names`) — `internal/api/fork_instances.go:566` and `internal/api/radiance_instances.go:123`
- Four JSON stores repeat the same code: Load/save, clone getters, lookup by ID, Add/Update/Delete with `indexLocked`, the same sentinel errors — `internal/radiance/store.go:43`, `internal/forks/store.go:42`, `internal/generation/store.go:44`, `internal/endpoints/store.go:72`
- Four places send an authenticated request to a Radiance instance with the same steps (request, Bearer header, Do, close, check 200); two use `http.DefaultClient` — `internal/radiance/manager.go:401`, `internal/radiance/manager.go:519`, `internal/api/radiance_context.go:120`, `internal/api/radiance_ui.go:211`

### Testing
- Radiance tests can fail at random: they call `Emit`, sleep 20 ms, then `ExitCtr`, but `Emit` returns before `followLogs` handles the line, so under `-race` the exit can arrive first — `internal/radiance/manager_test.go:290`, `internal/radiance/manager_test.go:303`, `internal/api/radiance_ui_test.go:347`, `internal/api/radiance_ui_test.go:374`

## Medium Priority

### Security
- Outside `--secure`, `GET /api/backup?secrets=1` returns the HF token, the ModelScope token and the API key with no login, and compose publishes port 3000 on all interfaces by default. By design, but it is the easiest way for the secrets to leak — `internal/api/backup.go:23`, `docker-compose.cuda.yml:27` *(decided 2026-12-01, left as is: the open `/api` is the documented default. Documented in #800: `docs/secure.md#who-can-reach-the-api` says who can download it and how `LLAMA_TOOLCHEST_BIND=127.0.0.1:` or `--secure` closes it.)*
- The API key is on the llama-benchy command line, visible in `ps` and `/proc/<pid>/cmdline` — `internal/benchmark/benchy.go:104` *(checked 2026-12-01, no change: toolchest always passes the key `EMPTY`, because benchy talks to the router on 127.0.0.1 directly (`internal/benchmark/runner.go:229`). llama-benchy reads the key only from `--api-key`, so a real key could not move to the environment anyway.)*
- `cmd/agent` still accepts `-api-key`, which puts the key in argv and shell history — `cmd/agent/main.go:245` *(decided 2026-12-01, left as is: `LLAMA_API_KEY` is already preferred and the flag's help warns about `ps` and shell history; the flag stays so old scripts keep working.)*

### Standards
- The `r.ParseForm()` error is ignored — `internal/api/gen_set_browse.go:187`
- Handlers parse the form by hand instead of with the `parseForm` helper — `internal/api/endpoints_ui.go:113`, `internal/api/endpoints_ui.go:206`, `internal/api/radiance_models.go:332`
- Errors wrapped with `%v`, not `%w`, so `errors.Is` stops working — `internal/api/gen_models.go:479`, `internal/evaluate/evaluate.go:414`
- The stores do not agree on what to do when a file fails to load or is corrupt: some use the `readonly` guard, others keep a nil store plus an `xErr` field, filehash starts empty, enginenotes moves the file aside — `internal/api/server.go:555`, `internal/filehash/store.go:41`, `internal/enginenotes/store.go:152`
- Inline scripts call raw `fetch` instead of `apiCall`/`errorMessageFrom` — `web/templates/benchmarks.html:1005`, `web/templates/models.html:224`, `web/templates/server.html:1138`, `web/static/traffic.js:311`
- The JS mixes `async`/`await` with `.then()` chains — `web/templates/models.html:215`, `web/templates/server.html:1126` *(decided 2026-12-01, left as is: only these two restart helpers use `async`, where it makes a sequence of requests read top to bottom; both styles are correct, and rewriting either changes no behaviour.)*
- Empty `.catch(function(){})` handlers hide errors — `web/templates/benchmarks.html:367`, `web/templates/benchmarks.html:384`, `web/static/log-panel.js:77`

### Duplication
- `forkNameTaken` does not use `modelNameOwner`, so the two checks can give different answers — `internal/api/fork_instances.go:118` and `internal/api/endpoints.go:275`
- The free-disk-space check is copied with different units (GiB/GB) and status codes (409/507) — `internal/api/radiance_models.go:195`, `internal/api/fork_models.go:248`, `internal/api/model_update.go:186`, `internal/api/helper_model.go:429`, `internal/api/projector.go:178`
- Random IDs and tokens are built five ways — `internal/api/radiance_ui.go:498`, `internal/radiance/types.go:78`, `internal/api/gen_jobs.go:637`, `internal/api/gen_upscale.go:191`, `internal/api/bench_jobs.go:1266`
- `".part"` is a magic string in many places — `internal/api/radiance_models.go:167`, `internal/api/hf.go:533`, `internal/models/registry.go:861`, `internal/huggingface/downloader.go:694`, `internal/atomicfile/atomicfile.go:57`
- The `"radiance:"+id` and `"fork:"` keys are literals in many places — `internal/api/radiance_instances.go:453`, `internal/api/fork_proxy.go:81`, `internal/api/traffic.go:375`
- The display label `inst.ID+" (Radiance)"` is also an identity key — `internal/api/fork_instances.go:152` and `internal/api/radiance_instances.go:111,409,549`
- Mutex-guarded maps made on first use are written out by hand each time — `internal/api/radiance_models.go:84`, `internal/api/radiance_ui.go:492`, `internal/api/radiance_context.go:96`, `internal/api/fork_instances_ui.go:18`, `internal/radiance/fitlog.go:76`

### Testing
- Tests use their own 3–10 s wait loops instead of `testutil.Eventually` — `internal/radiance/manager_test.go:76`, `internal/api/radiance_instances_test.go:77`, `internal/api/radiance_ui_test.go:128`, `internal/api/fork_instances_test.go:295`
- "Did not happen" checks sleep a fixed time, then look, so they can pass without proving anything — `internal/radiance/manager_test.go:259`, `internal/api/live_perf_cache_test.go:51`, `internal/api/gen_dgl_test.go:252`
- DGL cancel tests assume the job reaches its poll loop within 30 ms — `internal/api/gen_dgl_test.go:238`, `internal/api/gen_dgl_test.go:273`, `internal/api/gen_dgl_test.go:312`
- The fake llama router is copied into several packages — `internal/benchmark/job_runner_test.go:416`, `internal/autotune/runner_test.go:159`, `internal/llmcall/client_test.go:29`
- Most inline JS in `server.html` has no tests (fork second GPU, `radianceLimitTP`, add/remove entry, engine-notes marks) — `web/templates/server.html:442`–`:1025`
- The compare-table sort, the settings filter and the builds patch note have no tests — `web/templates/partials/benchmark_compare.html:310`, `web/templates/settings.html:62`, `web/templates/builds.html:152`
- Radiance error paths have no tests: a failed `ImageExists`, a relative or missing models folder in `PlanHostMounts` — `internal/radiance/check.go:21`, `internal/radiance/mounts.go:85`

## Low Priority

### Security
- Child processes inherit the whole parent environment, so secrets set for the service reach every child (note: #393 meant the service environment to reach llama-server) — `internal/process/supervisor.go:109`, `internal/api/jobs_env.go:99`, `internal/builder/builder.go:746` *(decided 2026-12-01, left as is: already decided in #393 (closed, won't fix). The service environment configures llama-server on purpose, and stripping secret-looking names would break downloads and build scripts that need them.)*
- The Radiance API key is a container environment variable, visible to `docker inspect` — `internal/radiance/spec.go:265` *(decided 2026-12-01, left as is: whoever can run `docker inspect` controls the container engine, so they can also mount the data folder and read the key from `config/radiance.json`. The variable exposes nothing new. The instance's Radiance config holds only the variable's name.)*
- Some environment variables are read directly instead of through the config layer (`LLAMA_API_KEY`, `ROCM_PATH`, socket path, `XDG_RUNTIME_DIR`) — `cmd/agent/main.go:268`, `internal/builder/detect.go:24`, `internal/containerapi/client.go:92` *(checked 2026-12-01, no change: `LLAMA_API_KEY` belongs to the separate `cmd/agent` program, which has no config layer; `ROCM_PATH`, the socket variable and `XDG_RUNTIME_DIR` describe the host and are read only to find ROCm and the container engine, the same way the tools themselves find them.)*
- `.gitignore` ignores `/data/` and `/models/` only at the repo root — `.gitignore:46` *(checked 2026-12-01, no change: root-only is needed, since `models/` at any depth would also ignore the source package `internal/models`.)*

### Standards
- The benchmark validation uses `alert()` — `web/templates/benchmarks.html:147`, `web/templates/benchmarks.html:1107`
- `gen-set-browse.js` does not match the other scripts (`const`, 2-space indentation, no IIFE) — `web/static/gen-set-browse.js:5` *(decided 2026-12-01, left as is: it is one global function that the page calls from an `onclick` and its jstest loads with `require`; an IIFE would only add a `window` assignment, and restyling it changes no behaviour.)*
- Error strings are capitalized inconsistently; some end with a period — `internal/api/gen_set_resolve.go:178`, `internal/api/gen_vram.go:1371`, `internal/api/autoconfig.go:440`, `internal/api/llm_room.go:263`
- Radiance slog messages start with a capital letter — `internal/api/radiance_instances.go:46`, `internal/radiance/manager.go:431`, `internal/radiance/manager.go:577`
- The `Content-Disposition` filename is quoted three ways — `internal/api/backup.go:39`, `internal/api/engine_notes.go:294`, `internal/api/bench_export.go:117`
- `fmt.Errorf` with no format verbs — `internal/api/respond.go:112`, `internal/api/gen_music.go:320`, `internal/generation/continue.go:102`
- `sort.Slice` mixed with `slices.Sort*`; jstest file names use snake_case while static file names use kebab-case — `internal/benchmark/benchmark.go`, `web/jstest/gen_set_browse_test.js` *(decided 2026-12-01, left as is: 64 `sort` calls in 38 files against 44 `slices.Sort*`; rewriting them all changes no behaviour, so new code uses `slices` and old code changes when it is touched. The jstest files follow the Go test file names (`*_test`), on purpose.)*

### Logging
- The full sd-server response body (up to 1 MiB) is logged at Error — `internal/api/gen_dgl.go:246`
- An unredacted `*url.Error` from a request with a token can carry a presigned URL (the caller drops it today) — `internal/modelsource/remote.go:106`
- git clone output for project and patch-set repos reaches the build log without redaction — `internal/builder/builder.go:1135`, `internal/builder/patchset.go:170` *(checked 2026-12-01, no change: every repo toolchest clones is a URL fixed in the code (llama.cpp, stable-diffusion.cpp, acestep.cpp, the curated forks and patch sets), so the output cannot hold a token.)*
- The router start failure is logged at Info; it should be Warn — `internal/api/jobs_env.go:265`
- `ListModels` failures are logged at Debug, so a blank models panel shows no cause — `internal/api/service.go:269`, `internal/api/service.go:326` *(checked 2026-12-01, left at Debug with a comment: the Server page polls this every 5 s and it fails for a while on every router start, so Warn would fill the log with each start.)*
- A failed autotune job cancel is logged at Debug — `internal/autotune/runner.go:231`

### Duplication
- The Radiance log stream does not use `streamInstanceLogs` — `internal/api/radiance_ui.go:773`
- The Radiance checkpoint check and WalkDir scan are written twice — `internal/radiance/files.go:58` and `internal/api/radiance_models.go:301`
- `1<<30` inline instead of `models.BytesToGiB` — `internal/api/radiance_ui.go:105`
- The "testHardware, else monitor" lookup is repeated in each accessor — `internal/api/radiance_ui.go:753`, `internal/api/fork_instances.go:598`, `internal/api/autoconfig.go:87` *(2026-12-01: `gpuTotalMiB` and `hostRAMMiB` now read one `machine()`. `sharedMemory` and `readHardware` keep their own branch: they go through the planner's card choice and the reservations, which need the full reading.)*

### Testing
- 2 ms sleeps to make two timestamps differ — `internal/api/gen_evict_test.go:547`
- Long fixed sleeps (700 ms, 300 ms) — `internal/process/wait_test.go:24`, `internal/benchmark/runner_stream_test.go:227`
- Tests with no assertions that mean something only under `-race`; one is in the wrong package — `internal/broadcast/broadcast_test.go:87`, `internal/api/ms_token_test.go:318`
- A test compares the whole generated YAML exactly — `internal/radiance/radiance_test.go:163` *(decided 2026-12-01, left as is: the file is written for people to read, so its header comment and key order are part of what it must produce; a golden comparison is the right test.)*
- Tests match exact markup strings — `internal/api/job_form_render_test.go:93`, `internal/api/gen_copy_test.go:254`, `internal/api/hf_handlers_test.go:498` *(decided 2026-12-01, left as is: the strings are htmx attributes (`hx-get`, `hx-target`) and ids that scripts look up, which are the contract between page and server; a change there should fail a test.)*
- `ParseHumanBytes` has no bad-input tests; `FitKey` can give the same key for two different settings — `internal/radiance/fitlog_test.go:86`, `internal/radiance/fitlog.go:57`
- `cmd/llama-toolchest` has no tests; some `agentconfig` helpers are not named in any test — `cmd/llama-toolchest`, `internal/agentconfig/agents.go:59` *(decided 2026-12-01, left as is: `cmd/llama-toolchest` reads two flags, creates the data folders (`initDataDir`) and sets the log level, all of which run on every start, so a break shows at once; the `agentconfig` helpers run through that package's per-agent tests (`TestOpenCode` to `TestCrush`) and `handleAgentConfigs`'s test.)*

### Dependencies
- `go` directive 1.26.0, toolchain 1.27.4; the 4 direct dependencies are current — `go.mod`
- Deprecated upstream (indirect) — `github.com/hajimehoshi/oto/v2@v2.3.1 (v2.3.1 -> v2.4.3)` *(checked 2026-12-01, no change: `go mod why` says the build does not need it; it is only in `go-mp3`'s go.mod.)*
- Patch updates (indirect) — `github.com/shirou/gopsutil/v4@v4.26.10 (-> v4.26.11)`, `golang.org/x/sys@v0.49.0 (-> v0.50.0)`
- Old versions in the module graph, not used by the build — `golang.org/x/net@v0.38.0`, `golang.org/x/image@v0.23.0` *(checked 2026-12-01, no change: not built, so nothing to bump.)*
- pnpm pinned to 9.x (build time only) — `pnpm@9.15.4 (-> 10.x)`
- CUDA base image on 12.8 (not EOL) — `nvidia/cuda:12.8.1-devel-ubuntu24.04 (-> 13.x)`

---

# Implementation Plan

## Quick Wins (< 30 min each)
| # | Finding | File(s) | Fix |
|---|---------|---------|-----|
| 1 | `ParseForm` error ignored | `internal/api/gen_set_browse.go:187` | Use `parseForm` |
| 2 | Forms parsed by hand | `internal/api/endpoints_ui.go:113,206`, `internal/api/radiance_models.go:332` | Use `parseForm` |
| 3 | `%v` wraps | `internal/api/gen_models.go:479`, `internal/evaluate/evaluate.go:414` | Change to `%w` |
| 4 | Capitalized errors and slog messages | `gen_vram.go`, `radiance_*`, `radiance/manager.go` | Lowercase, no trailing periods |
| 5 | `fmt.Errorf` with no verbs | `internal/api/respond.go:112`, … | `errors.New` |
| 6 | Wrong log levels | `jobs_env.go:265`, `service.go:269,326`, `autotune/runner.go:231` | Info/Debug → Warn |
| 7 | Full response body logged | `internal/api/gen_dgl.go:246` | `%.200s` |
| 8 | Unredacted url.Error | `internal/modelsource/remote.go:106` | Wrap with `redact.Error` |
| 9 | `1<<30` inline | `internal/api/radiance_ui.go:105` | `models.BytesToGiB` |
| 10 | `.part` and `radiance:` literals | many | Exported constants |
| 11 | Content-Disposition quoting | `backup.go`, `engine_notes.go`, `bench_export.go` | `%q` everywhere |
| 12 | Indirect patch bumps, deprecated oto | `go.mod` | `go get -u` patch versions, `go mod tidy` |
| 13 | `.gitignore` root-only paths | `.gitignore:46` | Decide whether `data/` and `models/` match at any depth |

## Medium Effort (30 min - 2 hours each)
| # | Finding | File(s) | Fix |
|---|---------|---------|-----|
| 1 | Fork/Radiance reservation duplicates | `fork_instances*.go`, `radiance_*.go` | One whole-GPU reservation helper for allocations and VRAM |
| 2 | Radiance auth request ×4 | `radiance/manager.go`, `radiance_context.go`, `radiance_ui.go` | One `radiance` client method using the manager's `http` |
| 3 | `forkNameTaken` vs `modelNameOwner` | `internal/api/fork_instances.go:118` | Call `modelNameOwner` |
| 4 | Disk-space check ×5 | `radiance_models.go`, `fork_models.go`, … | One helper, one unit, one status code |
| 5 | Random IDs ×5 | `radiance_ui.go`, `radiance/types.go`, `gen_jobs.go`, … | One `randomHex(n)` helper |
| 6 | Label used as identity key | `internal/api/fork_instances.go:152` | Key by ID; label for display only |
| 7 | Lazy maps, log stream, checkpoint scan | `radiance_*`, `fork_instances_ui.go` | Small generic map, `streamInstanceLogs`, reuse `radiance/files.go` |
| 8 | Radiance Emit race | `internal/radiance/radiancetest/fake.go:168`, tests | `Emit` waits until the line is handled, or wait on `RecentLogs` |
| 9 | Hand-written waits, negative sleeps | many tests | `testutil.Eventually`; wait for the goroutine to finish |
| 10 | DGL cancel timing | `internal/api/gen_dgl_test.go:238…` | Wait for the fake server's first poll |
| 11 | Fake llama router copied | `benchmark`, `autotune`, `llmcall` tests | Move to `internal/testutil` |
| 12 | Radiance error paths, ParseHumanBytes, FitKey | `radiance/check.go`, `mounts.go`, `fitlog.go` | Add tests; unambiguous FitKey separator |
| 13 | API key in argv | `benchmark/benchy.go:104`, `cmd/agent/main.go:245` | Pass via environment; deprecate the flag |
| 14 | Raw fetch, empty catch, `alert()` | `benchmarks.html`, `models.html`, `server.html`, `traffic.js`, `log-panel.js` | `apiCall`/`showError` |
| 15 | Fragile exact YAML and markup tests | `radiance_test.go:163`, `job_form_render_test.go`, … | Check keys and attributes, not whole strings |

## Complex (> 2 hours)
| # | Finding | File(s) | Fix |
|---|---------|---------|-----|
| 1 | Four JSON stores with the same code | radiance/forks/generation/endpoints stores | Generic `jsonstore` collection type |
| 2 | Different store load-failure policies | `internal/api/server.go:555`, `filehash`, `enginenotes` | One policy (the `readonly` guard) everywhere |
| 3 | Secrets on the open `/api` | `internal/api/backup.go`, compose files | Decide: 127.0.0.1 bind by default, or a confirm step / API key for `secrets=1` |
| 4 | Untested inline JS | `server.html`, `benchmark_compare.html`, `settings.html`, `builds.html` | Move logic into `web/static` modules and add jstests |
| 5 | Child-process environment inheritance | `process/supervisor.go`, `api/jobs_env.go`, `builder/builder.go`, … | Remove known secret variables from the child environment (with care: #393) |

## Suggested Fix Order
1. Test stability: the Emit race, DGL waits and `Eventually` first, so CI can be trusted during the refactors.
2. Shared helpers: reservation helper, Radiance client, IDs, disk check, constants, generic store.
3. Store policy: one load-failure behaviour, built on the generic store.
4. Security decisions: backup exposure, argv keys, child environment.
5. JS: extract inline logic, add jstests, move to `apiCall`.
6. Cosmetic: error and slog case, sort style, file names, dependency bumps.

## Verification
- [ ] `go vet ./...` reports no errors
- [ ] `go test -race ./...` passes, with `-count=5` for the radiance and DGL packages
- [ ] `make js-test` passes
- [ ] New tests cover the Radiance error paths and the extracted JS
- [ ] govulncheck stays clean after the dependency bumps
