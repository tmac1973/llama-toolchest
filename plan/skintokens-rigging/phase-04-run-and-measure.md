# Phase 04 — One run per job, and Measure

**Depends on:** Phase 01 (a build), Phase 02 (the kind and the set), Phase 03 (`ReadRig` checks Measure's result) · **Enables:** Phase 05 (jobs use the same run)

## Goal

Toolchest can run `skintokens-cli` once on an instance's GPU, follow it in the instance's log, stop it, and know how it ended. Measure uses this to rig a test model and set the reservation. The row reads **ready** between runs. There are no rig jobs for users yet.

## Files touched

- `internal/process/supervisor.go` — `SupervisorConfig.OneShot`, and a fix in `Stop`.
- `internal/generation/launch.go` — the `KindSkinTokens` cases in `LaunchSpec` and `buildArgs`; `LaunchOptions.Rig` and `LaunchOptions.OnExit`.
- `internal/generation/skintokens.go` — the fixed settings, `SuggestSkinTokensReservation`, the embedded test mesh.
- `internal/generation/skintokens/figure.glb` and `internal/generation/skintokens/SOURCE` (new) — the test mesh.
- `internal/generation/details.go`, `flag_reasons.go` — the command preview and a reason for each flag.
- `internal/api/gen_rig_run.go` (new) — `prepareRig`, `runRig`, the lock for a start, the states.
- `internal/api/gen_rig_measure.go` (new), `gen_vram.go` — Measure for a per-job kind.
- `internal/api/gen_instances.go`, `gen_evict.go`, `gen_engine_notes.go`, `gen_images.go`, `engine_tabs.go` — refused actions, the state, the notes, the choice of an instance, the tab's count.
- `internal/api/server.go`, `settings.go`, `gen_jobs.go` — the stop at shutdown and at the switch, and the emptied folders at start.
- `web/templates/partials/gen_instances.html`, `gen_set_details.html`, `web/templates/server.html`, `web/static/instance-logs.js` — the state, the buttons, the Measure text, and texts that told the user to start the instance.
- `docs/gpu/reservations.md`, `docs/reference/measured-reservations.md`, `docs/guides/server.md`, `docs/guides/generation.md`, `docs/guides/builds.md`.
- Tests next to each file.

## Steps

1. **One-shot programs.** `SupervisorConfig.OneShot bool`: "the program does one piece of work and ends; it has no health check, and counts as running from its start".
   - `Start` sets the state to running at once and does not poll an address. `OnReady` is not called.
   - The rest stays: the log, `Stop`, `OnExit`, and the PID that the memory reading uses.
   - `Stop` waits for the program to end and then clears the supervisor's state. With one-shot programs, another one can start in between. So it clears the state only while `s.cmd` is still the program it stopped. That covers a program that ends by itself just before `Stop` takes the lock.
   - After a requested stop, the state stays "running" until `Stop` clears it, and for a one-shot program that is after `OnExit`. The supervisor did not do this before: it told `Stop` that the program had ended, and called `OnExit` after that. For a one-shot program it now calls `OnExit` first, so an `OnExit` of such a program must not call `Stop`. A start in between is refused. `runRig` always calls `genMgr.Stop` before it returns, also when somebody else stops the program, so the state is no longer "running" then.
2. **The command.** `LaunchOptions.Rig` is `{Input, Output string; Seed int}`. `LaunchSpec` refuses the kind without it, and does not ask for a port.

   ```
   skintokens-cli rig <models> <input> <output> --device auto --beams 4 --seed <seed>
   ```

   - `<models>` is `<instance dir>/models`, made with `linkModelFiles`.
   - The environment is the one the other kinds get: `HIP_VISIBLE_DEVICES`, `CUDA_VISIBLE_DEVICES` or the Vulkan variable leaves the program one GPU, and `--device auto` takes the first GPU it sees.
   - `StopTimeout` is 3 seconds. The program has nothing to save, so after that it is killed.
   - The set's details dialog shows the command with `<input>`, `<output>` and `<seed>` as placeholders. Reasons: `--beams`: "How many skeletons the engine compares. More need more memory and time, and were not better in our tests." `--device`: "The program sees only the instance's GPU, so auto takes that one."
3. **A run** has two parts, because jobs and Measure prepare in different ways. The caller holds the GPU's turn for both.
   - `prepareRig(ctx, id string, gpu int) (generation.Instance, generation.ModelSet, error)`, for jobs only. The caller passes the GPU of its ticket.
     1. Read the instance from the store and do the checks that need no memory: generation is switched on, the instance exists and is enabled, still has a model set of a per-job kind, is not being measured, has a reservation, and is still on `gpu`. So a job that is refused unloads nothing.
     2. With eviction on, `makeRoomForGen`.
     3. Read the instance again and repeat the checks of step 1. Making room can wait for minutes for requests to an LLM, and no program runs in that time, so a user can disable, edit or delete the instance.
     4. The reservation must fit (`genFitCheck`).
     5. Return the instance as it was read in step 3. The caller gives it to `runRig`, never the copy from when the job was sent.

     Between the last check and the start of the program, a user can still change the instance. A lock on the server (`genRigMu`) closes that gap. `runRig` holds it while it reads the instance from the store once more, compares it with the one it got, and starts the program. Disable, Edit and Delete hold it while they check and save. Switching generation off and `Shutdown` wait for it before they stop the instances. So a change comes either before the last look, and the run is refused, or after the start, and the handler sees a program that works.

     `startGenInstance` reads the instance itself and has most of these checks. Move them to a function that both use. The messages: "the instance is disabled", "the instance was deleted", "the instance moved to another GPU; send the job again", "the instance now uses another model set; send the job again", "generation is switched off".
   - `runRig(ctx, inst, set, mesh []byte, seed int) (out []byte, err error)`:
     1. Make a new folder `<instance dir>/rig/<random name>` and write the mesh to `in.glb`. The folder is removed when `runRig` returns. So no run can touch the files of another one, and the caller holds the result in memory when the GPU's turn goes back. Toolchest empties `<instance dir>/rig` when it starts, next to `clearVUpscaleWork`.
     2. Read the card's used memory, for step 6.
     3. Under the lock, look at the instance once more and start the program through `launchGenInstance`. An instance that was disabled before (Measure allows that) may run; one that was disabled since may not. `LaunchOptions.OnExit` is a new hook that is called after the one for the engine notes. Its channel has room for one value and is made before the start, so an early end is not missed.
     4. Wait for the end. When `ctx` ends first, call `genMgr.Stop` and wait.
     5. Read `out.glb`. This comes before the next step, because the instance can be deleted once the program has ended, and its folder with it. A run that ends with 0 and leaves no file fails: "the engine reported success but wrote no file".
     6. Wait until the card shows the memory free (`waitGPUFreed`), with the reading of step 2 as the target. Otherwise the next job's fit check counts the memory of the ended program as another program's.
   - **No silent CPU.** Follow the log for the patch's line `backend: gpu …` or `backend: cpu …`. On `cpu`, stop the program and fail: "the engine found no GPU that it can use; the log on the Server page shows what it found". A run on the CPU would take many minutes. A run that ends with 0 and never printed the line fails too: "this skin-tokens.cpp build does not have toolchest's patch; build it again". The engine ignores flags that it does not know, so such a build would also ignore `--seed`.
4. **Errors.** The message of a failed run is the first of these that fits:

   | When | Message |
   |---|---|
   | `ctx` ended | none: `runRig` returns the error of `ctx`, and the caller writes the text. For Measure's time limit: "the test was not ready after 10 minutes" |
   | `runRig` stopped it because of `backend: cpu` | the text of step 3. `ExitInfo.Stopped` is set here too, so this row comes first |
   | Somebody else stopped it, so `ExitInfo.Stopped` is set | the error `errRigStopped`: "the instance was stopped while it worked". Disable does this, and so does switching generation off in Settings |
   | The log has one of `oomMarkers` | "the GPU memory ran out; free memory on this GPU" |
   | A signal ended it | "the engine crashed (<signal>); Engine notes on the Server page have its log" |
   | It ended with 1 | the last line of its own output |
   | It ended with another status | "the engine ended with status <n>: " and the last line |
   | It ended with an error and wrote nothing | "the engine ended with status <n> and did not say why" |

   Lines that start with `==> ` are toolchest's own and are not the engine's output. Each start empties the instance's log, so the log of a failed run can be gone when the user looks. Toolchest's own log therefore gets the last 20 lines of every failed run.
5. **Engine notes.** For a per-job kind, `genNotesHooks` gives no `OnReady`, and its `OnExit` records only a crash: a run that a signal ended, or that ran out of GPU memory, and that nobody stopped. It sets `readyAt` to the start of the program; without it, `recordGenExit` would call every crash a failed start. A load and an unload for every job would fill the notes, and a model that the engine refuses is not a fault of the engine.
6. **State.** The row of a per-job instance shows:

   | When | State |
   |---|---|
   | Disabled, or Measure runs | as for the other kinds |
   | The program runs | rigging |
   | Has a reservation, nothing runs | ready. Tooltip: "The engine runs only while it rigs a model." |
   | No reservation | not measured |

   A failed run does not leave the row on "failed": the next job can work. The log and the job say what happened. The row does not show the last run's error as a tooltip. The Generation tab counts a *ready* instance as running, so a healthy setup does not look half started (`generationTab`).
7. **Buttons.** No Start, Stop, Restart or auto-start. Without a reservation, the first button is **Measure**. While a run is active, the row has no Stop button: a job is cancelled, not the instance. The actions `start`, `stop` and `restart` get HTTP 400: "a rigging instance runs only while it rigs a model; there is nothing to start or stop".
   - Disable while a job runs stops the program, and the job fails. For a per-job kind, save "disabled" before the stop; otherwise the next waiting job can still start. Jobs that wait for the instance fail when their turn comes: "the instance is disabled".
   - Edit and Delete during a run are refused: "the instance is rigging a model; wait for the job or cancel it". The text of the other kinds tells the user to stop the instance, which is not possible here.
   - Lock stays, with eviction on: its tooltip says that it holds the reservation while the instance is idle.
8. **Choice of an instance.** `readiestInstance` takes a running instance first, because a server that runs needs no start. For a per-job kind a running instance is a busy one, so that rule is left out: the GPU with the fewest jobs wins, then the lowest ID.
9. **Measure.**
   - The test mesh is the golem from trellis.cpp's `assets/showcase` (MIT), reduced to 25,000 triangles in Blender, with positions and triangles only: about 550 KB. `SOURCE` names the file, the commit, the reduction and the licence. In the hand test the reduced golem had the highest peak of the four models at 4 beams: 4.3 GiB for the whole card, against 3.9 GiB for the other three.
   - The order, for a per-job kind: `makeRoomForMeasure` as today; the wait for a steady reading of the card (`waitGPUSettled`), which Measure also has today: another backend may have stopped just before, and its memory would lower the peak; the fit check, with 5632 MiB (`SkinTokensNeedMiB`) in place of 1 GiB; the baseline reading; the sampler; then `runRig`. So neither the baseline nor a sample sees an unloaded model. There is no wait for a running server, no Stop at the end, and no start afterwards: `start=1` is ignored.
   - The sampler starts before the instance has a log, and it does not need one for this kind.
   - The run succeeds when `runRig` returns a file that `glb.ReadRig` accepts. Whether a user stopped it comes from `errRigStopped`, not from the state, because the state is *stopped* after a good run too.
   - In a container on NVIDIA, the memory of a single process cannot be read, and the reading of the whole card comes every 3 seconds. A run takes longer than that, and the engine holds its largest buffer for most of it. When no reading fell into the run, run it a second time. A peak below 1 GiB counts as no reading, because the weights alone are 1.2 GiB and another program can change the card's use a little. When that gives nothing either, fail: "could not read the GPU memory during the test; set a reservation of 5.5 GiB by hand".
   - `SuggestSkinTokensReservation(peak)` is the peak plus 1 GiB, rounded up to 512 MiB, and at least 5632 MiB. The margin is larger than the usual 10% because the models differed by 0.4 GiB. The least value comes from the check by hand below: about 1.1 seconds after its start, the engine holds 5.2 GiB for 15 ms (5343 to 5355 MiB for the whole card, 80 MiB of it empty). That was the same for the golem and the knight, at 290,000 and at 25,000 triangles. Neither Measure, which reads every 300 ms, nor the hand test saw it. With the peak of Measure alone, the reservation was 5 GiB, less than the engine needs. `suggestedReservation` gets a case for it. `measureNote` does not know the kind, so the note of this one has its own function, `rigMeasureNote`. The tooltip of *Use suggested* says "plus 1 GiB for rigging, rounded up to 0.5 GiB and at least 5.5 GiB".
   - Every Measure sets the reservation to its suggestion, as for the kinds in the `apply` list: there is nothing to choose between, and the kind has no limit that depends on it.
   - The engine has no memory limit, so the kind is not in `heldToRoom`. The tooltip says: "skintokens-cli has no limit. This is the measured peak plus a margin."
   - The time limit is the default 10 minutes.
   - Take out the "cannot run yet" refusals of Phase 02.
10. **Tests** with a fake `skintokens-cli` (a shell script in the build folder, as the other kinds' tests have fake servers):
    - The arguments, the environment and the three links for a run.
    - `OneShot`: running at once, stopped after exit 0, failed after exit 1, no request to any address. A program that ends by itself at the moment `Stop` is called, and a start right after it: the new program keeps running and its state is right.
    - `runRig`: a good run; a program that ends at once; each row of the error table; `backend: cpu` is stopped; no `backend:` line; a cancelled context ends the program within 5 seconds. The run folder is gone afterwards.
    - Two runs on one instance, one right after the other, each get their own file back.
    - `prepareRig` while `makeRoomForGen` waits: the instance is disabled, moved to another GPU, changed to an image set, and deleted. Each time it returns its message, and nothing starts. Generation switched off while a caller waits: the same.
    - Two callers that wait for the same GPU and call `prepareRig` and `runRig`, and a Disable during the first run: both get their errors, and nothing starts.
    - With eviction on, a run of an instance with no reservation is refused and no LLM is unloaded.
    - Measure sets a reservation from a scripted memory reading, and fails clearly when the output is missing or wrong.
    - The state texts and the tab's count; `start`, `stop` and `restart` are refused; a failed run leaves the row on ready.
    - A good run and a refused mesh leave no engine note; a crash leaves one.
    - Two instances on two GPUs, one busy: the idle one is chosen.
    - With eviction on, an idle instance does not count in the fit check of an LLM; with eviction off, it does.
    - `Shutdown` with an active run ends the program.
11. **Docs.** `reservations.md`: how Measure works for rigging, and when an idle instance holds its memory. `measured-reservations.md`: the hand-test numbers. `server.md`: the state *ready*.

## Build gate

`gofmt -l .` prints nothing; `go vet ./...`; `go test ./...`; `make docs`.

## Test plan

- The automated tests above.
- By hand, on asmodean GPU 1 and after asking the user: add an instance, press Measure. The peak is between 3.7 and 4.3 GiB (the memory of the process, without the 200 MiB that the card shows on top), and the row then reads "ready" with 5.5 GiB reserved. The card shows no memory in use afterwards, and no `skintokens-cli` is left.

## Commit

`feat(generation): run skin-tokens.cpp once per job, with Measure`

## Rollback

Revert the commit. Instances of the kind go back to "cannot run yet". `OneShot` has no other user. The fix in `Supervisor.Stop` can stay.
