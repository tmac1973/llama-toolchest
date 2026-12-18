# Phase 02 — Kind, catalog sets and download

**Depends on:** nothing · **Enables:** Phase 03 (launch reads the set), Phase 04 (jobs pick audiocpp instances)

## Goal

Add the set kind `audiocpp` and two catalog sets. Users can download them, see them on the Models page and add an instance on the Server page. The instance cannot start yet: a start fails with "audio.cpp instances are not supported yet" (Phase 03 replaces this).

## Files touched

- `internal/generation/types.go` — `KindAudioCpp BackendKind = "audiocpp"`, with a comment; a `ModelSet` field for the audio.cpp family and task (step 2).
- `internal/generation/catalog.go` — the two entries.
- `internal/generation/recipes.go`, `details.go` — `ValidateComponents`, `KindSlots`, `describeSet`, the program name (`audiocpp_server`).
- `internal/generation/launch.go` — `LaunchSpec`: the "not supported yet" case.
- `internal/builder/project.go` — `ProjectForKind("audiocpp")` → `audio.cpp` (if Phase 01 is not merged yet, add the mapping with the project).
- `internal/api/gen_models.go` — `catalogTags` ("Makes sound effects from a prompt"), download through the normal component path.
- `internal/api/gen_instances.go` — builds for this kind come from the `audio.cpp` project.
- `internal/api/gen_set_form.go` — custom audiocpp sets are not offered in this plan; a form post with the kind is refused.
- `internal/api/v1models.go` — `genKindLabel` → "sound"; `v1ModelKinds` and its error text get "sound"; leave the instances out of `/v1/models` until Phase 04.
- `internal/api/gen_engine_notes.go`, `internal/enginenotes/store.go` — a source `audiocpp`.
- Templates — the catalog card and set details show the license and, for SA3, "Powered by Stability AI".
- `docs/` — the generation guide's catalog list names both sets.

## Steps

1. **Every kind switch.** Go through each place in the code map (`grep -rn "KindAce\b\|KindAceMusic" internal web`) and add an explicit `KindAudioCpp` case. These are the places where a `default` would do the wrong thing:
   - `genKindLabel` → "image"
   - the `Manager.Start` log label
   - the `gen_set_form` kind reset to sd
   - `runMeasureGeneration` falls through to the ACE-Step song
   - `measureTimeout`
   - `buildArgs` "unknown kind"

   List them in the PR description.
2. **Set fields.**
   - One slot, `model`, holds the GGUF.
   - The set also records the audio.cpp `family` (`moss_soundeffect` or `stable_audio`) and the `task` (`sfx`). Phase 03 writes them into the server config.
   - Prefer catalog-only fields that `RunArgs`-style lookups read from the catalog, as `StemTasks` does, over new stored fields. Decide in code review.
3. **Catalog entries.**
   - Repo `audio-cpp/audio.cpp-gguf`, revision pinned to `6cfb9fb92f11caa4c99665eff95f9ed44daad818` (2026-12-16).
   - `moss-soundeffect-v2`: "MOSS-SoundEffect v2". File `MOSS-SoundEffect-v2-GGUF/moss-soundeffect-v2-q8_0.gguf`, 4,001,175,520 bytes. Apache-2.0, link to the OpenMOSS model card. Tags: "48 kHz mono", "slow: about 30–40 s per take".
   - `stable-audio-3-small-sfx`: "Stable Audio 3 Small-SFX". File `Stable-Audio-3-Small-SFX-GGUF/stable-audio-3-small-sfx-q8_0.gguf`, 1,683,576,512 bytes. Stability AI Community License, with a link. Attribution "Powered by Stability AI". Tags: "44.1 kHz stereo", "fast".
   - A note on the SA3 set: free below USD 1M yearly revenue; commercial users register with Stability.
4. **File check.** `CheckSetFile` runs the normal GGUF check on the file.
5. **Instances.**
   - Builds are chosen from the `audio.cpp` project, as ace instances choose acestep.cpp builds (`gen_instances.go` build lists cover only `{KindSD, KindAce}` today).
   - No default reservation (`ReservedMiB = 0`, Measure needed), as for ace. If Measure is a problem in the field test, set estimates from the #955 numbers: MOSS 6 GiB, SA3 2 GiB.
6. **Tests.**
   - Both catalog entries are valid and pinned.
   - The form refuses the kind.
   - An instance lists only audio.cpp builds.
   - `genKindLabel` gives "sound".
   - Every switch case.

## Done when

Both sets download on a real machine and show their license notes. An instance can be saved with an audio.cpp build. Starting it gives the "not supported yet" message.
