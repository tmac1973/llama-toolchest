# Phase 08 — Field test on asmodean and compute2

**Depends on:** 01–07 (all merged to `main`) · **Enables:** the release that ships engine tabs

## Goal

Check the whole feature on real machines with several engines: asmodean (Radiance, six generation instances, router) and compute2 (a llamAmpere fork instance, generation instances on GPU 2, router). Record the results in `plan/engine-tabs/field-test.md` and fix what fails in follow-up PRs before the release.

## Files touched

- `plan/engine-tabs/field-test.md` (new) — results, one section per machine.

## Steps

1. Build `main` and install it on asmodean by swapping the binary in the container, as for earlier test builds (keep the current binary as `/usr/bin/llama-toolchest.<version>`).
2. On asmodean, check each success criterion from `overview.md`:
   - The Server page shows the shared row, Live Performance and the tab bar; Generation, Radiance and llama.cpp tabs are present; no engine section sits below the tabs.
   - Available Models lists the running Radiance models under Radiance.
   - One chat to a router model, one to a Radiance model, one image job and one song produce four Live Performance rows with labels llama.cpp, Radiance, Generation, Generation.
   - `/server#radiance` from the Help page opens the Radiance tab; reload keeps it; `/models#generation` opens that tab.
   - The browser's network panel shows only the open tab's list polling and only its log stream open.
   - Generation and Radiance rows show one primary button and the ⋯ menu; Logs in the menu shows that instance's log inline.
   - The Generation tab's notes strip shows a start of a gen instance; the llama.cpp strip does not.
3. Repeat on compute2 with a fork instance: the fork has its own tab, its requests show in Live Performance under the fork's name, and "+ Fork" adds an instance of a second curated fork (if one exists) and its tab.
4. Turn Generation, forks and Radiance off in Settings on one machine that has no endpoints set up (or note the Endpoints tab when it has some) and check that the Server page shows only the llama.cpp tab and works as before.
5. Restore each machine to the build it ran before, unless the user asks to keep the test build.

## Build gate

- `go test ./...`, `make js-test`, `make docs` on the tested commit.

## Test plan

The steps above are the test plan. Each check is recorded as passed or failed with a short note in `field-test.md`.

## Commit

`docs(plan): field test results for engine tabs`

## Rollback

Nothing to roll back in code. A failed check becomes a fix PR; the release waits for it.
