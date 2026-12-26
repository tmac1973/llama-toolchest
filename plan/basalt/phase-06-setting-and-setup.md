# Phase 06 — Settings switch and setup

**Depends on:** nothing · **Enables:** Phase 07 (API), Phase 09 (downloads)

## Goal

Settings has a "Basalt (experimental)" switch, off by default, that shows only on a machine with a Blackwell GPU. setup.sh and its docs say that the container socket is also for Basalt.

## Files touched

- `internal/config/config.go` — `BasaltEnabled` (`basalt_enabled`), and `HoldsVRAMOutsideRouter` includes it.
- `internal/config/config_test.go`, `internal/config/eviction_test.go`, `internal/api/basalt_settings_test.go` (new) — cases for the switch.
- `internal/api/basalt_settings.go` (new) — `basaltSupported`, `basaltOn` and the card's data.
- `internal/api/settings.go`, `internal/api/server.go` — the JSON field, the form field and the page data.
- `internal/api/eviction.go` — name Basalt among the features that take over eviction.
- `web/templates/settings.html` — the card, with the anchor `#basalt`.
- `setup.sh`, `scripts/test-lib.sh`, `docker-compose.radiance.yml` — text only.
- `web/templates/help.html`, `docs/guides/settings.md`, `docs/gpu/eviction.md`, `docs/manual-install.md`. The API reference does not cover `/api/settings`, so it does not change.

## Steps

1. `basaltSupportedOn(gpus)` is true when at least one GPU has `Arch` `sm_120`. The monitor already reads this from `nvidia-smi` (`nvidiaArch`), and baphomet's RTX 5080 reports 12.0. Other NVIDIA GPUs beside it are allowed.
2. `basaltOn()` is the switch and the support check together, so a config copied to another machine starts nothing there. The switch still changes who decides what to unload, because the config does not know the GPUs. So the card also shows on a machine without a Blackwell GPU while the switch is on. It says that Basalt does not run there, and the user can turn it off.
3. The Settings card follows Radiance's: one sentence, a docs link and the switch. The link goes to a new section, `## Basalt { #basalt }`, in `docs/guides/settings.md`. Phase 08 adds a link from there to the Basalt guide. When no container engine answers, the card says so and how to allow it (`--radiance-socket`).
4. The switch takes effect at once. Phase 07 adds what it starts and stops. In this phase it only changes the config and the eviction mode in effect. The card and the docs say that this version has only the switch, and Phase 08 removes those sentences.
5. In setup.sh, `prompt_radiance_socket` names "ACE Music and Basalt" on CUDA installs, and says in one line that Basalt needs an RTX 50-series or other Blackwell GPU. Option names, `.env` keys and defaults stay the same, so existing installs are not asked again.

## Build gate

- `go build ./... && go vet ./...`
- `go test ./internal/config/ ./internal/api/ -run 'Settings|Eviction|Basalt'`
- `make js-test`
- `make installer-test`, and shellcheck on `setup.sh`
- `make docs`

## Test plan

- The card shows for a list with one `sm_120` GPU, and is absent for AMD, `sm_89` only, Apple and no GPU.
- Turning the switch on with eviction set to llama.cpp makes toolchest decide, and the Eviction card names Basalt.
- A config without the key loads as off. Saving other settings does not add the key.
- The question for ROCm installs is unchanged.
- "Find a setting" is checked in the browser. The JS test uses its own cards, so a Basalt card there would prove nothing.

## Result

Checked on baphomet on 2026-12-25 with the built app in a temporary folder:

- The card shows with the RTX 5080. Turning the switch on reloads the page on that card, `eviction_effective` changes from `llamacpp` to `toolchest`, and the Eviction card says "Not with Basalt on".
- "Find a setting" finds the card with "basalt" and with "blackwell".
- With the switch on and no GPU visible, the card shows its note. Turning the switch off removes the card, and llama.cpp decides again.

## Commit

`feat(settings): add the Basalt switch (#1010)`

## Rollback

Revert the commit. An older version ignores `basalt_enabled` in the config file.
