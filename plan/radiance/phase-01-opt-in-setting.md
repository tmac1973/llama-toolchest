# Phase 01 — Opt-in setting and host check

**Depends on:** nothing · **Enables:** every later phase reads `RadianceEnabled` and `radianceSupported`

## Goal

Add the "Radiance (experimental)" switch to Settings, wire it into `HoldsVRAMOutsideRouter`, and hide it on hosts that cannot run Radiance. Nothing runs yet. This phase lets later phases hide all their UI behind one switch, and makes llama.cpp eviction give way to toolchest's as soon as the switch is on.

## Files touched

- `internal/config/config.go` — new field `RadianceEnabled bool \`yaml:"radiance_enabled,omitempty"\``; `HoldsVRAMOutsideRouter` returns true when it is set; comment updated.
- `internal/config/config_test.go` — `EffectiveEviction` with `RadianceEnabled`.
- `internal/api/radiance_settings.go` (new) — `radianceSupported()` and `radianceOn()`.
- `internal/api/settings.go` — `radiance_touched` / `radiance_enabled` form fields, like `forks_touched`; the view gets `RadianceEnabled`, `RadianceSupported`.
- `internal/api/server.go` — `radianceOn()` next to `forksOn()`.
- `web/templates/settings.html` — new `<article id="radiance">` after the forks card.
- `web/templates/help.html` — short "Radiance (experimental)" section with a `docsURL "guides/radiance"` link, and a nav entry.
- `docs/guides/radiance.md` (new) — first version: what Radiance is, the switch, supported hosts, and how it relates to external endpoints (`guides/endpoints.md`).
- `docs/guides/settings.md` — a `## Radiance { #radiance }` section.
- `zensical.toml` — nav entry after "External endpoints".
- `internal/api/radiance_settings_test.go` (new) — tests below.

## Steps

1. Add `RadianceEnabled` to `config.Config`. Change `HoldsVRAMOutsideRouter` to `c.GenerationEnabled || c.ForksEnabled || c.RadianceEnabled`, and say "Radiance instances" in its comment.
2. In `internal/api/radiance_settings.go`, write `radianceSupported() (ok bool, note string)`:
   - false when the monitor reports no GPU, or any NVIDIA GPU (the monitor's vendor), or the host is macOS (`runtime.GOOS == "darwin"`);
   - true with note "" when every AMD GPU's `Arch` is `gfx1200` or `gfx1201`;
   - true with note "Radiance's RDNA3 kernels are less tuned upstream (radiance#590)." when any GPU is `gfx11xx` other than `gfx1151`;
   - true with note "Radiance has no kernels for <arch>. Instances may fail to start." for every other AMD arch, `gfx1151` included.
   Tests set the GPUs through the existing monitor test hooks.
3. `radianceOn()` is `cfg.RadianceEnabled && radianceSupported().ok`.
4. Settings form: parse `radiance_touched` and `radiance_enabled` as the forks switch does (`settings.go`, the `forks_touched` branch), save, and reload the page at `#radiance`. Saving with the switch off does nothing else in this phase (Phase 07 stops instances).
5. Settings card (`settings.html`), shown only when `RadianceSupported`: the header "Radiance", one paragraph ("Runs Radiance, an inference server for AMD GPUs, in its own container on whole GPUs. Each instance serves several models in Radiance's own format."), the switch "Radiance (experimental)" with a tooltip, and the note from step 2 when it is not empty. Copy the scroll-to-hash script of the forks card.
6. Docs and Help as listed in Files touched. Help stays at a few sentences.

## Build gate

- `go build ./... && go vet ./...`
- `go test ./internal/config/ ./internal/api/`
- `make js-test`
- `make docs` (strict)

## Test plan

- Config: `RadianceEnabled` alone makes `EffectiveEviction()` return `toolchest` when `Eviction` is `llamacpp`.
- `radianceSupported`: RDNA4 only → ok, no note; RDNA3 → ok with the RDNA3 note; `gfx1030` → ok with the "no kernels" note; NVIDIA → not ok; no GPU → not ok.
- Settings render test: the card is absent on an NVIDIA host and present on an RDNA4 host; the switch saves and the page reloads at `#radiance`.
- `TestDocsLinksExist` passes with the new page.

## Commit

`feat(settings): add the Radiance (experimental) switch (#746)`

## Rollback

Revert the commit. The `radiance_enabled` key stays in saved config files and is ignored by older builds (`omitempty`, unknown keys are not an error).
