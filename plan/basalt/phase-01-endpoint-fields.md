# Phase 01 — Read Basalt's model list

**Depends on:** nothing · **Enables:** Phase 07 (managed instances use the same prober), and a hand-run Basalt as a full external endpoint today

## Goal

Toolchest reads the context size, vision, reasoning levels and load state that Basalt gives in `/v1/models`. After this phase, a Basalt server added as an external endpoint shows the same details as a Radiance one. Nothing changes for servers that send Radiance's or vLLM's fields.

## Files touched

- `internal/endpoints/probe.go` — `RemoteModel.UnmarshalJSON` accepts the second set of field names.
- `internal/endpoints/probe_test.go` (new) — cases for Basalt's rows.
- `internal/endpoints/testdata/basalt-models.json` (new) — a real `/v1/models` answer from Basalt 0.11.0.
- `internal/api/endpoints.go` — `endpointModelState` knows Basalt's words.
- `internal/api/endpoints_test.go` — the state cases, and one `/v1/models` test end to end.
- `docs/guides/endpoints.md` — Basalt as an example of an external endpoint.

## Steps

1. Add `UnmarshalJSON` to `RemoteModel`. It decodes the present fields first, then fills only what they left empty:
   - `State` from `status.value`, when `state` is empty and `status` is an object.
   - `MaxModelLen` from `context_length`, else from `meta.n_ctx`.
   - `Capabilities.Image` is true when `architecture.input_modalities` contains `image`.
   - `Capabilities.Reasoning` is true when `reasoning.supported_efforts` has any value other than `none`.
   - `Capabilities.ReasoningEfforts` is `reasoning.supported_efforts` in reverse. Basalt lists the highest first and `none` last, and `ReasoningEfforts` is documented with `none` first.
2. Set `Capabilities.Listed` for such a row only when it has both `architecture.input_modalities` and `reasoning.supported_efforts`. With `architecture` alone, set `Image` and leave `Listed` false, so the prober does not record "no reasoning" as a fact. A row Basalt has not checked yet has the context only, and the prober then fills the rest from the last full listing (`fillDetailsLocked`), as it does for a cold Radiance model.
3. A row with a `capabilities` object keeps its present meaning. The new fields are not read for it.
4. Accept a `status` that is a string or a number without an error: read it as "no state". One odd row must not make the whole list unreadable.
5. `endpointModelState`: `starting` gives `loading`, and `failed` gives `unloaded`. `loaded`, `loading` and `unloaded` already work.
6. In `docs/guides/endpoints.md`, add a short Basalt example with the URL and the key, and say which details toolchest shows.

## Build gate

- `go build ./... && go vet ./...`
- `go test ./internal/endpoints/ ./internal/api/ -run 'Probe|Endpoint'`
- `make docs`

## Test plan

- The recorded Basalt answer gives: state `loaded`, 131072 tokens, vision on, efforts `none, low, high, xhigh`.
- The same row with `unloaded`, `loading`, `starting` and `failed` gives the right state in `/v1/models` and in the loaded-models list.
- A Radiance row and a plain OpenAI row give the same result as before this phase.
- `status: "ok"` as a string does not break the list.
- Manual: start the hand-run container on baphomet, reach it through an SSH tunnel from the workstation, add it as an endpoint, and compare the Models page with Basalt's own answer.

## Commit

`feat(endpoints): read context, vision and reasoning from Basalt's model list (#1010)`

## Rollback

Revert the commit. Remembered details in `<data>/cache/endpoint-models.json` keep the same shape, so nothing needs cleaning.
