# Phase 01 — Read Basalt's model list

**Depends on:** nothing · **Enables:** Phase 07 (managed instances use the same prober), and a hand-run Basalt as a full external endpoint today

## Goal

Toolchest reads the context size, vision, reasoning levels and load state that Basalt gives in `/v1/models`. After this phase, a Basalt server added as an external endpoint shows the same details as a Radiance one. Nothing changes for servers that send Radiance's or vLLM's fields.

## Files touched

- `internal/endpoints/probe.go` — `RemoteModel.UnmarshalJSON` accepts the second set of field names.
- `internal/endpoints/probe_test.go` (new) — cases for Basalt's rows.
- `internal/endpoints/testdata/basalt-models.json` (new) — a real `/v1/models` answer from Basalt 0.11.0.
- `internal/api/endpoints.go` — `endpointModelState` knows Basalt's words, and `endpointReasoning` covers a Basalt endpoint.
- `internal/api/endpoints_test.go` — the state cases, and one `/v1/models` test end to end.
- `docs/guides/endpoints.md` — Basalt as an example of an external endpoint.
- `web/apidocs/openapi.yaml` — `none` as a reasoning level.

## Steps

1. Add `UnmarshalJSON` to `RemoteModel`. It decodes the present fields first, then fills only what they left empty:
   - `State` from `status.value`, when `state` is empty and `status` is an object.
   - `MaxModelLen` from `context_length`, else from `meta.n_ctx`.
   - `Capabilities.Image` is true when `architecture.input_modalities` contains `image`.
   - `Capabilities.Reasoning` is true when `reasoning.supported_efforts` has any value other than `none`.
   - `Capabilities.ReasoningEfforts` is `reasoning.supported_efforts` in reverse. Basalt lists the highest first and `none` last, and `ReasoningEfforts` is documented with `none` first.
   - `Capabilities.DefaultEffort` from `reasoning.default_effort`. `none` means that the model thinks only when asked to.
   - `OwnedBy` from `owned_by`, which is `basalt` in every row.
2. `Capabilities.Listed` becomes two marks, `ImageKnown` and `ReasoningKnown`, because a row can say one without the other. A model without effort levels lists `["none"]`, whether it thinks or not, so that says nothing about reasoning. A row Basalt has not checked yet has the state and the context only, and the prober then fills the rest from the last full listing (`fillDetailsLocked`), as it does for a cold Radiance model.
3. A row with a `capabilities` object keeps its present meaning. The new fields are not read for it.
4. Accept a `status` that is a string or a number without an error: read it as "no state". One odd row must not make the whole list unreadable.
5. `endpointModelState`: `starting` gives `loading`, and `failed` gives `unloaded`. `loaded`, `loading` and `unloaded` already work. A sleeping model is listed as `loaded` with `asleep: true`, but its VRAM is free, so it gives `unloaded`.
6. `endpointReasoning` gives the reasoning block for an endpoint whose `OwnedBy` is `basalt`, not only for a Radiance instance. Basalt reads `chat_template_kwargs.enable_thinking` and `reasoning_effort`, as Radiance does. Other endpoints still give none, because their switch is not known.
7. In `docs/guides/endpoints.md`, add a short Basalt example with the URL and the key, and say which details toolchest shows.

## Build gate

- `go build ./... && go vet ./...`
- `go test ./internal/endpoints/ ./internal/api/ -run 'Probe|Endpoint'`
- `make docs`

## Test plan

- The recorded Basalt answer gives: state `loaded`, 131072 tokens, vision on, efforts `none, low, high, xhigh`.
- The same row with `unloaded`, `loading`, `starting`, `failed` and `asleep` gives the right state in `/v1/models` and in the loaded-models list.
- A Radiance row and a plain OpenAI row give the same result as before this phase.
- `status: "ok"` as a string does not break the list.
- Manual, on baphomet: run a temporary toolchest beside a Basalt container, add it as an endpoint, and compare `/v1/models` with Basalt's own answer while the model is starting, loading, loaded and asleep. Done on 2026-12-25 with Basalt 0.11.0.

## Commit

`feat(endpoints): read context, vision and reasoning from Basalt's model list (#1010)`

## Rollback

Revert the commit. Remembered details in `<data>/cache/endpoint-models.json` keep the same shape, so nothing needs cleaning.
