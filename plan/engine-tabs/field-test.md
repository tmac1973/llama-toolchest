# Engine tabs — field test

Build: `2.71.0-main-4110c13`, which is main with phases 01–07 (#836–#843). Tested 2026-12-05 by binary swap on both machines. The build they ran before, `2.71.0-apibench-test3` from the API benchmark work, is kept in each container as `/usr/bin/llama-toolchest.2.71.0-apibench-test3`. Main already includes that work (#839).

## asmodean (2× R9700, Radiance, 15 generation instances, router)

State before the test: router running with nothing loaded, Radiance `qwen4` (both GPUs) running, `inkling` stopped, all generation instances stopped. The Avalon fork has a downloaded set and no instance.

| Check | Result |
| --- | --- |
| Server page: shared row, Live Performance, tab bar; no engine section below the tabs | Passed. Tabs: llama.cpp, Generation (0 / 15), Radiance (1 / 2), Avalon (0 / 0), + Fork. |
| Engines card | Passed. llama.cpp "Running 21s, 12 models"; Generation "0 of 15 running, 15 models"; Radiance "1 of 2 running, 1 model"; Avalon "0 of 0 running". |
| Available Models lists the Radiance model | Passed (`qwen4-35b-a3b` under Radiance; 28 names in all). |
| Live Performance: one row per engine with its label | Passed. A chat to `qwen4-35b-a3b` (Radiance), a chat to `ccore-Qwen3.5-4B-3D-Coder.Q8_0` (router), one 512×512 image on `flux3-image-klein` and one 10 s song on `ace-xl` gave: Radiance · qwen4 (290 t/s), llama.cpp (79 t/s), Generation · flux3-image-klein (10.5 s / image, 1 job), Generation · ace-xl (86.6 s / song, 1 job). Radiance had to be stopped for the router and generation steps: it holds both GPUs whole. |
| Generation tab notes line | Passed: "Generation — 2 loads in the last 24 h, no crashes". The llama.cpp line shows only llama-server events (15 failed loads from the API benchmark tests earlier that night). |
| Generation rows: one button and ⋯ | Passed. Running `ace-xl`: Stop, menu Restart / Logs / Measure / Lock / Disable. Stopped instances: Start. |
| Logs in the menu | Passed. Logs on `ace-xl` closed the menu, picked `ace-xl` in the tab's log panel, and streamed its log (183 lines). |
| `/server#radiance` from Help | Passed. The Help link opened the Radiance tab, its list (inkling, qwen4) and its log panel. |
| Models page `#generation` | Passed. Tabs: llama.cpp (22 models), Generation (17 sets), Radiance (4 models), Avalon (1 set), More forks. |

Restored afterwards: the router model unloaded, `ace-xl` stopped, `qwen4` started again (running).

## compute2 (3× RTX A4000, llamAmpere, 11 generation instances, router)

State before the test: router running with nothing loaded, llamAmpere instances `amp-qwen` and `amp-ink` stopped, Avalon not in use.

| Check | Result |
| --- | --- |
| Tabs | Passed. llama.cpp, Generation (0 / 11), llamAmpere (0 / 2), + Fork. |
| Fork requests in Live Performance under the fork's name | Passed. A chat to `amp-ink` gave the row "llamAmpere · amp-ink" (46 t/s). |
| Fork tab rows and log | Passed. `amp-qwen` Start, `amp-ink` Stop; the log panel picked the running `amp-ink` and streamed its log. |
| + Fork adds a second fork and its tab | Passed. A new Avalon instance (`tabs-field-test`) reloaded the page onto `#fork-avalon`, with the instance listed; "+ Fork" was gone (every curated fork had a tab). |
| A fork losing its tab | Passed. After the test instance was deleted, the tab bar's next poll reloaded the page without the Avalon tab, and "+ Fork" came back. |

Restored afterwards: the test instance deleted, `amp-ink` stopped.

## Not tested here

- Step 4 of the phase: turning Generation, forks and Radiance off on a machine to see the llama.cpp-only page. This changes settings on a shared machine. The render tests cover a llama.cpp-only page.
- The network check (only the open tab polls) was done on the local test builds in phases 04 and 06, not again here.

## Findings

1. **The router's Live Performance row uses the router's model name**, not the public name: `ccore--Qwen3.5-4B-3D-Coder--Qwen3.5-4B-3D-Coder-Q8_0`, where Available Models says `ccore-Qwen3.5-4B-3D-Coder.Q8_0`. The row takes the `model` of llama-server's answer. This was so before the engine tabs; it shows more now that other engines' rows use their public names. Small follow-up: map the router name to the public name in `timingsView`.
2. **A stale hash after a tab goes away.** When a reload drops the open tab, the page opens llama.cpp but the address keeps the old hash (`#fork-avalon`). This is harmless. A small fix would be to replace the hash when `init` falls back to the first tab.
3. A 10 s song took 86.6 s from the start of the job: ace-server loads its models for each job in its default mode. This is not a bug in the tabs; it is what Live Performance is for.
