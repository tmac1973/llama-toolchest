# Phase 04 — `/v1/models` and the capability

**Depends on:** 03 · **Enables:** 06

## Goal

Clients can see which video models can keep and continue, and with what limits.

- A new capability `continue` in `capabilities` for instances whose set passes `SetCanContinue` and whose build has DGL.
- `meta.video.continue`: `{"overlap_frames": 25, "overlap_step": 8, "formats": ["avi"]}`.
- The model card on the Generation page shows "Can continue videos" with a tooltip (short, ASD-STE100).

## Files

- `internal/generation/recipes.go` — `CapContinue = "continue"`.
- `internal/generation/catalog.go` — `CurrentCapabilities` adds it when the set can continue. The build check is per instance, so `/v1/models` decides with the instance's build.
- `internal/api/` — the `/v1/models` builder (where `meta.video.fixed_fps` is set) adds the meta block.
- Tests beside the existing capability and `/v1/models` tests.

## Done when

`/v1/models` on asmodean lists `continue` for `ltx25-distilled` only.
