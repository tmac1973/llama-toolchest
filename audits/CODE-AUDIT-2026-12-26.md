# Code Audit Report

**Project**: Go 1.26 web app (chi, html/template + htmx, plain JS with node tests), manages llama.cpp / sd.cpp / fork / Radiance / Basalt engines
**Scope**: full project at `ca0463a7`, with most effort on the code added since the last audit (`f8ebf54`). Findings that past audits closed are left out.
**Findings**: 78 total (8 high, 46 medium, 24 low), plus 5 found during the fixes (#79 to #83)
**State on 2026-12-26**: 77 fixed, 1 not taken (72). The fixes are in the pull requests #1030 to #1035 and in the final pass, the pull request that adds this report.

**How far I checked**
- I read the code for all 8 high findings.
- I reproduced 1, 2, 4 and 9 with throwaway tests outside the repo.
- I did not check these myself: 25, 29–31, 34, 47, 50, 51, 59, 65, and most version numbers in 52–54 and 70–77.
- `go vet` and govulncheck are clean. I did not run the full test suite.

---

## High Priority

### Standards
- 1. Shutdown with a queued conversion job does not stop. The worker cancels the active job, starts the next one, and `Stop()` waits for it. The router stop comes after this call, so it never runs. *(Reproduced.)* — `internal/radconvert/runner.go:106`, `:568` (and `internal/api/server.go:576`) *(Fixed in #1030: queued jobs stay queued; the interrupted one can be resumed.)*
- 2. Startup recovery runs after the worker has started. A job that was queued before a restart starts, then recovery removes its container and the job fails. The recovery test uses the opposite order, so it does not see this. *(Reproduced.)* — `internal/api/radconvert_gpu.go:282` (and `internal/api/radiance_instances.go:306`, `:313`, `internal/radconvert/runner.go:142`) *(Fixed in #1031: the recovery runs once, before the worker starts. In the final pass, the worker also starts after the auto-start instances.)*
- 3. Paused Radiance instances can stay down with no record. The list of paused instances is cleared or deleted even when the restart fails, so the "Restore GPUs" button disappears. — `internal/radconvert/swap.go:109`, `:137` (and `internal/radconvert/runner.go:176`, `:180`, `:413`, `internal/api/radconvert_gpu.go:129`) *(Fixed in #1030 and #1031: instances stay on record until they run again, and a job with such a record cannot be deleted.)*

### Security
- 4. The job `id` from the client is not validated, but it builds folder paths. With the ID `..`, a failed job deleted the whole `rad` models folder. The web page never sends an ID, so this needs a direct API request. *(Reproduced in a temp folder.)* — `internal/radconvert/runner.go:199`, `:774` *(Fixed in #1030: the server always makes the ID.)*
- 5. A "private" publish into an existing public Hugging Face repo uploads publicly. `EnsureRepo` returns the requested visibility, so the app also records it as private. No test covers this branch. — `internal/huggingface/upload.go:190` *(Fixed in #1033: the real visibility is read first, and a private publish to a public repository is refused.)*

### Testing
- 6. The Hugging Face publish handlers have no test: start, status, cancel and whoami, including the `private` default. — `internal/api/radconvert_publish.go:81`, `:133`, `:267`, `:293` *(Fixed in #1031: tests against a fake Hugging Face server.)*
- 7. Job and corpus deletion have no test, and neither do the "in use" refusals. — `internal/radconvert/runner.go:404`, `:446` (and `internal/api/radconvert.go:465`, `:613`, `:664`) *(Fixed in #1030 and #1031.)*
- 8. The single-part upload, the LFS verify step and the "already on the server" branch have no test. — `internal/huggingface/upload.go:797`, `:821` *(Fixed in #1033. The tests found that a refused file counted as already uploaded; this is fixed too.)*

## Medium Priority

### Standards
- 9. If saving the "running" state fails, the job shows "running" but never runs, and you cannot cancel or delete it. If the store is read-only, the worker loops on a queued job and uses a full CPU core. *(Loop reproduced.)* — `internal/radconvert/runner.go:568`, `:639`, `:654` *(Fixed in #1030: a job that cannot be saved fails visibly, and a read-only store runs no jobs.)*
- 10. The assistant drops restore and start errors and always answers "restoring". The page polls 90 times, then shows only "Timed out". — `internal/api/radconvert_llm.go:213` *(Fixed in #1031: the status is `failed`, with the reason.)*
- 11. Calibration problems are hidden: a bad layer override is ignored, calibration save errors are dropped, and a failed lookup converts without `CALIB`. — `internal/radconvert/planner.go:714`, `internal/radconvert/calib.go:78`, `:82`, `:200`, `:204`, `:246`, `internal/radconvert/runner.go:1026` *(Fixed in #1030: a bad layer range or an unknown calibration is refused, and save errors fail the job.)*
- 12. Some calibration errors return without marking the stage failed, so a failed job still shows a running stage. — `internal/radconvert/calib.go:148`, `:220` *(Fixed in #1030.)*
- 13. A job stopped by shutdown, or by switching Radiance off, says "Canceled by user". — `internal/radconvert/runner.go:668` (and `internal/api/radiance_instances.go:356`) *(Fixed: #1030 records the cause, and the final pass gives the text for the switch-off and cancels the queued jobs too.)*
- 14. Renaming a Radiance instance forgets that the user stopped it, so a request can wake it. Deleting one keeps the mark, so a new instance with the same ID inherits it. Basalt does both correctly. — `internal/api/radiance_ui.go:826`, `internal/api/radiance_instances.go:787` *(Fixed in #1034, also for forks on delete.)*
- 15. Radiance save errors become plain text, so conflicts and a read-only store answer 400. Basalt answers 409. — `internal/api/radiance_instances.go:759`, `internal/api/radiance_ui.go:740` *(Fixed in #1034: 409 or 404.)*
- 16. Converter status codes differ from the rest of the API: an unknown ID answers 409 on some routes and 404 on others, and a network failure to Hugging Face answers 400. — `internal/api/radconvert.go:384`, `:432`, `:459`, `:470`, `:618`, `:669`, `internal/api/radconvert_publish.go:91` *(Fixed in #1031: 404 for an unknown ID, 409 for a conflict, 502 when Hugging Face does not answer.)*
- 17. Converter handlers cut large bodies with `io.LimitReader` and report "invalid JSON". The readme handler ignores a decode error. — `internal/api/radconvert.go:133`, `:204`, `:366`, `:411`, `:645`, `internal/api/radconvert_publish.go:116` *(Fixed in #1031: 413 for a body that is too large.)*
- 18. GPU conflict checks hide failures. If the request count cannot be read, a busy Radiance instance looks idle and can be paused. — `internal/api/radconvert_gpu.go:194`, `internal/api/radconvert.go:320` *(Fixed in #1031: an instance whose requests cannot be counted blocks the job.)*
- 19. The convert page uses raw `fetch`, not `apiCall`. Failed lookups look like empty lists, `probe_warning` is never shown, and a network error leaves the cancel button busy. — `web/static/radiance-convert.js:270`, `:1316`, `:1396`, `:1481` *(Fixed in #1032.)*
- 20. Publish reports errors unevenly: a cancel during repo creation says "failed", the publish record can be lost, and an unreadable KLD report is left out silently. — `internal/api/radconvert_publish.go:204`, `:220`, `:258`, `:297` *(Fixed in #1031: a cancel is a cancel, the record is kept, and an unreadable KLD report stops the publish.)*

### Duplication
- 21. The "run a throwaway container" sequence exists four times. Only the Basalt copy cleans up when Create is cancelled. — `internal/basalt/check.go:149` (and `internal/radiance/check.go:58`, `internal/radconvert/probe.go:105`, `internal/radconvert/runner.go:1124`) *(Fixed: #1034 adds `containerrun.RunToEnd` for Basalt and Radiance, and the image probe uses it since the final pass. The job runner keeps its own code, because it streams the log while the container runs.)*
- 22. The Basalt instance store is a near copy of the Radiance store. — `internal/basalt/store.go:16-214` (and `internal/radiance/store.go:17-256`) *(Fixed in #1034: `internal/instancestore`, same file formats.)*
- 23. The calibration, KLD-record and KLD-ref passes repeat one sequence. — `internal/radconvert/calib.go:142`, `:214` (and `internal/radconvert/kld.go:46`) *(Fixed in #1030.)*
- 24. The converter store writes list, get, add and delete by hand, not with `jsonstore.List`. — `internal/radconvert/store.go:64-254` *(Fixed in #1030: same file format.)*
- 25. `loadBasaltModel` copies `loadRadianceModel`. — `internal/api/basalt_instances.go:416` (and `internal/api/radiance_instances.go:899`) *(Fixed in #1034.)*
- 26. Converter handlers repeat the job lookup, body decode and image probe blocks. — `internal/api/radconvert.go:133`, `:159`, `:267`, `:394`, `:536`, `:777` *(Fixed in #1031.)*
- 27. The converter log stream is written by hand, not with `StreamLines` and `LiveStream` (also Standards). — `internal/api/radconvert.go:489`, `web/static/radiance-convert.js:1242` *(Fixed in #1031 (server) and #1032 (page).)*
- 28. The converter has its own free-space check, with a 1 GiB margin where the shared one uses 2 GiB. — `internal/radconvert/paths.go:164` (and `internal/huggingface/disk.go:7`) *(Fixed in #1030: 2 GiB stays free, as for downloads.)*
- 29. The instance table row is copied across three engine templates. — `web/templates/partials/basalt_instances.html:28`, `radiance_instances.html:36`, `fork_instances.html:21` *(Fixed in #1034: the rendered rows are the same byte for byte.)*
- 30. The download-state and search-result partials are copied. Only Basalt has the Resume state. — `web/templates/partials/basalt_models.html:7`, `:76` (and `radiance_models.html:7`, `:91`) *(Fixed in #1034: Radiance downloads have Resume too.)*
- 31. Image tag lists have three hand-written caches with different retry times. — `internal/api/basalt_update.go:21`, `internal/api/radiance_ui.go:191`, `internal/containerapi/hub.go:24` *(Fixed in #1034: one cache.)*
- 32. Radiance constants are defined twice (160 MiB, 8 GiB), and the `"rad"` folder name is a literal. — `internal/radconvert/planner.go:14`, `internal/radiance/config.go:28`, `internal/api/radiance_ui.go:36`, `internal/radconvert/paths.go:65` *(Fixed: one constant each. The two sizes are part of the final pass.)*
- 33. The ROCr device list and seccomp option are built twice in the converter. — `internal/radconvert/runner.go:1060`, `internal/radconvert/calib.go:301` *(Fixed in #1030.)*
- 34. `setup.sh` repeats the package install case, the `podman.socket` start and the gfx target lists. — `setup.sh:814`, `:1109`, `:1159`, `:2183` *(Fixed in #1035: same output.)*

### Logging
- 35. Failed conversions and uploads never reach the server log. — `internal/radconvert/runner.go:671`, `internal/api/radconvert_publish.go:223`, `:240` *(Fixed in #1030 and #1031.)*
- 36. Basalt starts without `OnExit`, so a failed pull, crash or health timeout is not in the server log. — `internal/api/basalt_instances.go:299` *(Fixed in #1034.)*
- 37. Errors from stopping or removing converter containers are dropped, so a leftover container can hold a GPU unseen. — `internal/radconvert/runner.go:143`, `:394`, `:1139` *(Fixed in #1030.)*
- 38. File removal errors are dropped while the record is deleted, so large folders can stay on disk. — `internal/radconvert/runner.go:416`, `:436`, `:463` *(Fixed in #1030.)*
- 39. Upload errors skip `redact.Error`, so signed upload URLs can reach the page. Raw output from the Xet process, which holds the token, is shown too (also Security). — `internal/huggingface/upload.go:609`, `:810`, `:846`, `:900`, `:925`, `internal/huggingface/rawfile.go:37` *(Fixed in #1033.)*

### Security
- 40. Local checkpoint and reuse paths are not checked to stay inside `rad/`. — `internal/radconvert/runner.go:849`, `:1032`, `internal/api/radconvert.go:217` *(Fixed in #1030 and #1031.)*
- 41. A client can set `kld.report_rel_path` at job creation. Publish then uploads that file to Hugging Face. — `internal/api/radconvert_publish.go:203` *(Fixed in #1030 and #1031: fields of the server are cleared at creation, and the path is checked at publish.)*
- 42. Large uploads run an unpinned `huggingface_hub` with the write token in its environment. — `internal/huggingface/upload.go:510`, `:513`, `:525` *(Fixed in #1033: `huggingface_hub` 2.8.0 with `hf_xet` 1.8.2.)*
- 43. The source-checkpoint delete accepts the path `.`, which is the whole `rad` folder. — `internal/api/radconvert.go:549` *(Fixed in #1031.)*

### Testing
- 44. The refusals of the source-checkpoint delete are untested. — `internal/api/radconvert.go:549`, `:556`, `:571` *(Fixed in #1031.)*
- 45. Cancel, resume and restore-GPUs are untested. — `internal/radconvert/runner.go:367`, `internal/api/radconvert.go:427`, `:438`, `:454` *(Fixed in #1030 and #1031.)*
- 46. No runner test has a container that exits with an error. — `internal/radconvert/runner.go:772`, `:970`, `:1195` *(Fixed in #1030.)*
- 47. No test pauses a running Radiance instance through the real GPU coordinator. — `internal/api/radconvert_gpu.go:122`, `:184` *(Fixed in #1031, with a fake container engine.)*
- 48. The Hugging Face checkpoint download path is untested. — `internal/api/radconvert_gpu.go:211`, `internal/radconvert/runner.go:874` *(Fixed in #1030 and #1031. A download that can never complete no longer keeps the job waiting.)*
- 49. Upload failures are untested: a failed part, a refused commit, an Xet error, a 401. — `internal/huggingface/upload.go:136`, `:605`, `:904` *(Fixed in #1033.)*
- 50. The rollback of a failed Basalt rename is untested. — `internal/api/basalt_save.go:263` *(Fixed in #1034. The test found that the rename stayed in memory; this is fixed too.)*
- 51. The convert page tests cover only the pure helpers. — `web/static/radiance-convert.js:1219`, `:1316`, `:1418`, `:1481` *(Fixed in #1032: the tests drive the page with a fake DOM and server.)*

### Dependencies
- 52. The Fedora 43 base image is end-of-life since 2026-12-02 — `Dockerfile.rocm:22 fedora (43 -> 45)` *(Fixed in #1035: Fedora 45. The image could not be built from scratch before; this is fixed too.)*
- 53. pnpm has known advisories, 12 of them high. It only builds the sd-server web UI. — `pnpm@9.15.4 (-> 12.31.0; no known advisories in 10.34.10)` *(Fixed in #1035: 10.34.10, because 11 and 12 stop with an error on the sd-server web UI. The final pass keeps host installs from downloading the old version.)*
- 54. Node is behind three security releases, build time only — `Dockerfile.cuda:76`, `Dockerfile.rocm-next:130 node@22.23.3 (-> 22.24.0)` *(Fixed in #1035.)*

## Low Priority

### Standards
- 55. Ten files are not gofmt-formatted, and CI does not check this. — `internal/radconvert/runner.go`, `planner.go`, `assist.go`, `configjson.go`, `discover.go`, `calib_test.go`, `store_test.go`, `internal/api/radconvert.go`, `radiance_ui.go`, `internal/huggingface/upload.go` *(Fixed in #1030, #1031, #1033 and #1034. The final pass adds `make fmt-check` to CI.)*
- 56. `fmt.Errorf` without verbs, and `sort` where the project uses `slices`. — `internal/radconvert/swap.go:84`, `probe.go:90`, `:257`, `planner.go:508`, `:768`, `internal/api/basalt_ui.go:461` *(Fixed in #1030, #1033 and #1034.)*
- 57. Data race: after a 2 s wait, the error text reads slices that the log reader can still change. — `internal/radconvert/runner.go:1185` *(Fixed in #1030.)*
- 58. A second publish request for one job starts a second upload, and the first can no longer be cancelled. — `internal/api/radconvert_publish.go:209` *(Fixed in #1031: 409 while an upload runs.)*

### Duplication
- 59. Radiance handlers repeat what `answerError`, `gpuUsedMiB` and `basaltPort` do. — `internal/api/radiance_instances.go:148`, `:463`, `:567` *(Fixed in #1034.)*

### Logging
- 60. There is no message when the job log file cannot be opened or the container log cannot be read. — `internal/radconvert/runner.go:598`, `:1179` *(Fixed in #1030.)*

### Security
- 61. "Apply fix & Resume" can set a container image that the LLM suggested, and the dialog does not show the image. — `web/static/radiance-convert.js:1298`, `internal/radconvert/assist.go:308` *(Fixed in #1032: each change is listed, with the full image name.)*
- 62. The job ID is inside a script attribute without JavaScript escaping. Finding 4 is the cause. — `web/templates/partials/convert_jobs.html:64` *(Fixed in #1032: the ID is in a data attribute.)*
- 63. The write token goes to URLs from the LFS reply with no host check. — `internal/huggingface/upload.go:807`, `:922` *(Fixed in #1033: the token goes only to the Hugging Face site, over HTTPS.)*
- 64. The assistant list puts external endpoints before the local helper, so job logs can go to a remote server by default. — `internal/api/radconvert_llm.go:128` *(Fixed in #1031: local models are first.)*
- 65. Repo names for raw file requests skip `validHubRepo`. — `internal/api/radconvert.go:237`, `:248`, `:753` *(Fixed in #1031 and #1033.)*
- 66. Job logs and pasted corpora are readable by all local users (0644). — `internal/radconvert/runner.go:599`, `internal/radconvert/corpus.go:100` *(Fixed in #1030: 0600.)*

### Testing
- 67. Five runner tests repeat the same setup and use a 5 s limit. — `internal/radconvert/runner_test.go:68`, `:83`, `:142`, `:220`, `:288` *(Fixed in #1030: one test rig.)*
- 68. `TestBasaltHostInstall` assumes that a closed port stays free, so it can fail by chance. — `internal/api/basalt_instances_test.go:744` *(Fixed in #1034: 320 of 320 runs pass.)*

### Dependencies
- 69. The release action uses the old Node 20 runtime. GitHub forces it onto Node 24, and v2.79.0 released correctly. — `goreleaser-action@v6 (-> v7.3.0)` *(Fixed in #1035. The next release is its first real run.)*
- 70. Plotly is one major version behind — `plotly.js@3.7.0 (-> 4.4.0)` *(Fixed in #1035. Its button that uploads chart data to a cloud service is off, and a test keeps it off.)*
- 71. Scalar — `@scalar/api-reference@1.73.1 (-> 1.89.0)` *(Fixed in #1035.)*
- 72. ACE Music — `ACE-Music-V1-Flash@v0.1.2 (-> v0.4.1)` *(Not taken: from 0.2.0 on, ACE Music answers 403 when the request names the container as host. It needs `ACEMUSIC_ALLOWED_HOSTS` in the container spec and new images first.)*
- 73. ROCm test base image — `rocm/dev-ubuntu-24.04@10.1.0-full (-> 10.2.0-full)` *(Fixed in #1035.)*
- 74. govulncheck in CI — `golang.org/x/vuln@v1.10.0 (-> v1.11.0)` *(Fixed in #1035.)*
- 75. Two third-party actions with write access are pinned by tag, not by commit. — `.github/workflows/release.yml:41`, `:75` *(Fixed in #1035.)*
- 76. uv is not pinned in the images. — `Dockerfile.cpu:51`, `Dockerfile.cuda:68`, `Dockerfile.rocm:76`, `Dockerfile.rocm-next:122` *(Fixed in #1035.)*
- 77. Docs tools — `pymdown-extensions@13.1.2 (-> 14.0.1)`, `zensical@0.1.5 (-> 0.1.8)` and small patches *(Fixed in #1035.)*
- 78. The IBM Plex fonts have no recorded version. — `web/static/VENDORED.md` *(Fixed in #1035.)*

## Found during the fixes

- 79. [HIGH] The conversion wizard forgot the recipe picked on step 3: each step checked the model again and selected the first recipe, with its default options. A job could run with another recipe than the one picked. — `web/static/radiance-convert.js` *(Fixed in the final pass: `testRecipeChoice`.)*
- 80. [MEDIUM] After Radiance was switched off, the end of the cancelled job started the instance again that the job had paused. — `internal/api/radconvert_gpu.go` (`ReleaseGPUs`) *(Fixed in the final pass: `TestRadianceSwitchOffCancelsConversions`.)*
- 81. [MEDIUM] At toolchest's start, a queued conversion job could take the GPUs of the auto-start instances. — `internal/api/radiance_instances.go` (`startRadiance`) *(Fixed in the final pass: `TestRadConvertStartsAfterAutoStart`.)*
- 82. [LOW] `TestVUpscaleJobCancelKeepsInstance` and `TestGenInstanceStopAndFailedStart` could fail by chance on a loaded machine. — `internal/api/gen_vupscale_jobs_test.go`, `internal/api/gen_engine_notes_test.go` *(Fixed in the final pass.)*
- 83. [LOW] `TestAvalonDownloadSkipsHRXWithoutBuild` had a data race with its own cleanup. — `internal/api/fork_models_test.go` *(Fixed in #1034.)*

## Known and not fixed

The fixes turned up these smaller points. None of them loses a model or publishes a file.

- Converter: **Restore GPUs** is not refused while the job runs, and `RestoreInstance` updates only the first job that lists an instance.
- Converter: a temporary BF16 `.rad` that a crash left half written is used again.
- Converter: a calibration of only some layers counts as complete.
- Converter: stages can stay "pending" when a calibration and a KLD reference are both reused.
- Converter: deleting a job leaves its files in `recipes/`, `configs/` and `kld/`, and an error from writing the local `README.md` is dropped.
- Converter: a job holds its GPUs only after all conflicting instances have stopped.
- Converter: `/inspect` answers 502, not 400, for a repository name that is not valid.
- Instances: a Radiance rename that fails after the stop does not start the instance again.
- Instances: an instance that is added or deleted while the file cannot be saved stays that way in memory.
- Instances: a new instance with the name of a deleted, failed one may show the old state. This comes from reading the code; it is not tested.
- Models page: an unfinished Radiance download shows on Download Models only.
- Benchmarks: the 3D surface chart is empty for some data.
- Host installs still use AMD's ROCm 10.1 packages.

---

# Implementation Plan

The time classes are for a person. I estimate 1–2 hours of my own time for everything, mostly test runs. CI and your review are extra.

## Quick Wins (< 30 min each)
| # | Finding | File(s) | Fix |
|---|---------|---------|-----|
| 1 | 4, 62: job ID | `internal/radconvert/runner.go:199` | Always make the ID on the server |
| 2 | 1: shutdown | `internal/radconvert/runner.go:568` | Check `stopCh` before the next job |
| 3 | 2: recovery order | `internal/api/radconvert_gpu.go:282` | Start the worker after recovery |
| 4 | 5: public repo | `internal/huggingface/upload.go:190` | On 409, read the real visibility; refuse if it is public and private was asked |
| 5 | 41, 43: KLD path, delete guard | `radconvert_publish.go:203`, `radconvert.go:549` | Clear server-owned fields at creation; use a containment check |
| 6 | 13, 14: cancel text, stopped mark | `runner.go:668`, `radiance_ui.go:826` | Record the cancel cause; copy the Basalt behaviour |
| 7 | 36, 39: Basalt log, redaction | `basalt_instances.go:299`, `upload.go` | Set `OnExit`; use `redact.Error` and mask the token |
| 8 | 12, 32, 57, 60: small converter fixes | `internal/radconvert/` | Mark stages, share constants, wait for the log reader, log the error |
| 9 | 58, 61, 63–66: small security fixes | converter and upload code | Refuse a second upload, show the image, check hosts and names, local helper first, mode 0600 |
| 10 | 55, 56: format | 10 files, `ci.yml` | Run gofmt and add a gofmt check to CI |
| 11 | 42, 54, 69, 71, 73–78: versions | Dockerfiles, workflows, docs | Pin or update |

## Medium Effort (30 min - 2 hours each)
| # | Finding | File(s) | Fix |
|---|---------|---------|-----|
| 1 | 3, 9: lost state | `swap.go`, `runner.go` | Clear the paused list only after a good restart; fail the job when a save fails |
| 2 | 10, 11, 18, 20, 35, 37, 38: hidden errors | converter code | Return or log each error |
| 3 | 40: path containment | `runner.go:849`, `radconvert.go:217` | One helper that keeps paths inside `rad/` |
| 4 | 15, 16, 17, 26: handlers | `radconvert.go`, `radiance_ui.go` | `writeConvertError`, a job lookup helper, `http.MaxBytesReader` |
| 5 | 21, 23, 33: container runs | basalt, radiance, radconvert | Share Basalt's `runToEnd`, one stage helper, one GPU spec builder |
| 6 | 24, 25, 28, 31, 59: shared helpers | several | Use `jsonstore.List`, the shared disk check and `syncmap.TTL` |
| 7 | 27: log stream | `radconvert.go:489`, `radiance-convert.js:1242` | Use `StreamLines` and `LiveStream` |
| 8 | 6, 7, 8, 44, 45, 49: converter and upload tests | `internal/api`, `internal/huggingface` | Handler tests with a fake Hugging Face server |
| 9 | 46, 47, 48, 50, 67, 68: runner and Basalt tests | `internal/radconvert`, `internal/api` | One test rig; failure, pause and rollback cases |
| 10 | 34: `setup.sh` | `setup.sh` | Shared functions for install, socket and gfx lists |
| 11 | 52, 53, 72: base image, pnpm, ACE Music | Dockerfiles, `host.sh` | Fedora 44 or 45, pnpm 10.34.10 or later; build and test each image |

## Complex (> 2 hours)
| # | Finding | File(s) | Fix |
|---|---------|---------|-----|
| 1 | 19, 51: convert page | `web/static/radiance-convert.js` | Move to `apiCall`, show warnings, test with `dom.js` |
| 2 | 22: instance stores | `internal/basalt/store.go`, `internal/radiance/store.go` | One generic instance store |
| 3 | 29, 30: engine templates | `web/templates/partials/` | Shared row, download and search partials |
| 4 | 70: Plotly 4 | `web/static/plotly.min.js` | Update and check all 8 chart types |

## Suggested Fix Order
1. Data loss, privacy and job control (1–5, 9, 40, 41, 43), each with its test: these can delete models, publish data or block shutdown.
2. Hidden errors and logging (10–14, 18, 20, 35–39): later problems become visible.
3. Shared helpers and handlers (15–17, 21, 23–28, 31–33, 59): the later tests then cover the final code.
4. Remaining tests (6–8, 44–51, 67, 68).
5. Images and dependencies (42, 52–54, 69–78): these need image builds and a check on your machines.
6. Large refactors and cosmetic work (19, 22, 29, 30, 34, 55, 56).

## Verification
- [x] `go build ./...`, `go vet ./...` and `gofmt -l` report nothing
- [x] `go test ./...` and `make api-test` pass with the race detector (JS tests included)
- [x] `make installer-test` passes
- [x] New tests cover shutdown with a queued job, recovery with a queued job, job IDs, publish, and delete
- [x] A publish to an existing public repo with "private" set is refused (fake Hugging Face server)
- [ ] The new images run on an AMD and an NVIDIA machine. All of them build; none has run on a GPU yet.
- [ ] One real conversion, with a pause of a running Radiance instance
- [ ] One real private and one real public upload to Hugging Face
