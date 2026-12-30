# Phase 06 — Settings switch and setup

**Depends on:** 02 (settings card), 04 (`FlavorFor`) · **Enables:** Phase 07 (API), Phase 08 (Server page)

## Goal

Settings has a "Strata (experimental)" switch. It is off by default, and it shows only on a machine with a GPU that Strata supports. setup.sh and its docs say that the container socket is also for Strata.

## Files touched

- `internal/config/config.go`, `internal/config/config_test.go`, `internal/config/eviction_test.go` — `StrataEnabled` (`strata_enabled`), also in `HoldsVRAMOutsideRouter`.
- `internal/api/strata_settings.go`, `internal/api/strata_settings_test.go` (new).
- `internal/strata/image.go` — `Supported`.
- `internal/api/settings.go`, `internal/api/server.go`, `internal/api/eviction.go`.
- `web/templates/settings.html` — the card, with the anchor `#strata`.
- `setup.sh`, `scripts/test-lib.sh`, `docker-compose.radiance.yml` — text only.
- `web/templates/help.html`, `docs/guides/settings.md`, `docs/gpu/eviction.md`, `docs/manual-install.md`, `docs/guides/radiance.md` (the text of the question), `docs/guides/basalt.md`.

## Steps

1. `strataSupported()` returns nil when `FlavorFor` gives a flavor for at least one GPU. Else it returns the reason for the GPU that comes closest: an old driver first, then another kind of GPU, then a GPU inside a CPU (`strata.Supported`). `strataOn()` is the switch and the support together, as for Basalt.
2. The card has one sentence, a link and the switch. The link goes to a new section, `## Strata { #strata }`, in `docs/guides/settings.md`. Phase 08 changes it to the Strata guide. The text is: "Runs Strata, an inference server for NVIDIA RTX 20 to 50 and AMD RX 7000 and RX 9000 GPUs, in its own containers without internet access. It is a good choice for RTX 40 cards, such as the RTX 4090."
3. When the switch is on and no GPU is supported, the card stays and gives the reason from `FlavorFor`, such as the driver version. When no container engine answers, the card says how to allow it.
4. On a machine whose only supported GPUs are RX 7000, the card adds: "Not tested on RX 7000 yet." Phase 12 or a user with such a card removes this.
5. Turning Strata on makes toolchest decide what to unload, as with Basalt. The Eviction card names Strata. `llamaCppBlocked` has a line for it, because Strata comes into `managedInfos` only with its engine, in Phase 07.
6. In this phase the switch only changes the config. The card says that this version has only the switch. Phase 08 removes that sentence, and the same one in `docs/guides/settings.md`.
7. In setup.sh, `prompt_radiance_socket` names Strata for CUDA and for ROCm. The names of options, the keys in `.env` and the defaults stay the same, so an existing install is not asked again.

## Build gate

- `go build ./... && go vet ./...`
- `go test ./internal/config/` and `go test ./internal/api/ -run 'Settings|Eviction|Strata|Basalt'`
- `make js-test`
- `make installer-test`, and shellcheck on `setup.sh`
- `make docs`

## Test plan

- The card shows for `sm_89`, `sm_120`, `gfx1201` and `gfx1100`. It is absent for `gfx1151`, a GPU inside a CPU, Apple, and no GPU.
- An RTX 4090 with driver 575: absent while the switch is off, and with the driver's note while it is on.
- A config without the key loads as off. Saving other settings does not add the key.
- "Find a setting" finds the card with "strata" and "4090".

## Commit

`feat(settings): add the Strata switch (#1046)`

## Rollback

Revert the commit. An older version ignores `strata_enabled`.
