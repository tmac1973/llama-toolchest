# Phase 03 — Launch and Measure

**Depends on:** Phases 01 and 02 · **Enables:** Phase 04 (jobs need a running instance)

## Goal

An audiocpp instance starts `audiocpp_server` on its GPU and port with its one model. Stop, restart, logs, auto-start, eviction and engine notes work as for ace-server. Measure runs a 30 s clip and sets the reservation.

## Files touched

- `internal/generation/launch.go` — `LaunchSpec` audiocpp branch, `buildArgs` case, `argPaths`.
- `internal/generation/audiocpp.go` (new) — the server config file writer and the request bodies shared with Phase 04.
- `internal/generation/details.go`, `flag_reasons.go` — command preview, toolchest flags and their reasons.
- `internal/generation/manager.go` — log label `audiocpp_server`.
- `internal/api/gen_vram.go` — Measure request, timeout, apply rule.
- `internal/api/gen_audiocpp.go` (new) — `runAudioCppTake`: post one take to `/v1/tasks/run` and return the WAV bytes. Phase 04 uses it too.
- Tests next to each file.

## Steps

1. **Server config.**
   - At start, write `<data>/gen-instances/<id>/server.json`. It holds host `0.0.0.0` (`genListenHost`), the instance port, the backend (`hip`, `cuda`, `vulkan` or `metal` from the build's profile), and one model: id = set ID, the family and task from the catalog, the GGUF path, `"mode": "offline"`.
   - Set `"lazy_load": false`, so the weights load at start and the first job is not slow. Check in this phase that `/health` waits until the model is loaded. If it answers earlier, readiness must also check `/v1/models` `"loaded": true`.
   - Set `"max_loaded_models": 1`.
2. **Command.**
   - `audiocpp_server --config <server.json> --no-ui`, plus the instance's extra args.
   - Device: one visible GPU through `HIP_VISIBLE_DEVICES` / `CUDA_VISIBLE_DEVICES` / `GGML_VK_VISIBLE_DEVICES` (the existing `deviceEnvVar`), so the server's device 0 is the instance's GPU.
   - `HealthURL = base + "/health"`.
   - `ToolchestFlags`: `--config` and `--no-ui`, with reasons ("toolchest writes the model list", "toolchest has its own Try it dialog").
3. **Command preview.** The details page shows the command and the config file's contents.
4. **Take request.** `runAudioCppTake(base, setID, text, opts)` posts:

   ```json
   {"model": "<set id>", "request": {"text": "…", "options": {"duration_sec": "2", "seed": "11", …}}}
   ```

   It decodes `{"audio": "<base64 WAV>"}`, maps `{"error": {...}}` to a job error, and honours the context, so a cancelled job drops the request.
5. **Measure.**
   - Request: one 30 s take with a fixed prompt ("Thunderstorm with heavy rain and distant thunder") and seed 0.
   - It runs on the host process, so per-process VRAM readings apply.
   - `measureTimeout`: 10 minutes.
   - Apply rule as for ace: a first Measure sets the reservation; a re-measure updates it only when the reservation is 0.
6. **Engine notes.** Source `audiocpp`. A start that fails because of a missing ROCm or CUDA library gets the existing hints.
7. **Tests.**
   - `LaunchSpec` for an audiocpp instance: args, env per backend, `server.json` contents.
   - `runAudioCppTake` against a fake server: success, error body, cancel.
   - Measure picks the audiocpp request and timeout.

## Done when

On asmodean, an instance for each set starts, Measure gives a reservation near the #955 numbers (MOSS about 6 GiB, SA3 about 2 GiB with the 10% margin), eviction stops it, and the log shows the server's output.
