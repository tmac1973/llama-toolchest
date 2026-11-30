# Phase 02 — GPU unique IDs in the monitor

**Depends on:** nothing · **Enables:** Phase 06 passes GPUs to Radiance by ID instead of by index

## Goal

`ROCR_VISIBLE_DEVICES` takes ROCr's enumeration order, which can differ from the order toolchest's monitor uses (rocm-smi), above all on hosts with an iGPU. It also accepts `GPU-<unique id>`. This phase makes the monitor read each AMD GPU's unique ID, so a Radiance instance can name its GPUs exactly. On asmodean, `rocm-smi --showuniqueid` gives `0x76bfd618766e98c` and `0xa15e10f258889315`, both on the host and in the container.

## Files touched

- `internal/monitor/monitor.go` — `GPUInfo` gets `UniqueID string \`json:"unique_id,omitempty"\``.
- The ROCm reader in `internal/monitor/` (the file that runs rocm-smi) — read the unique IDs once per monitor start and attach them by index.
- `internal/monitor/*_test.go` — parse tests with recorded rocm-smi output.

## Steps

1. Run `rocm-smi --showuniqueid` (with the same timeout and binary lookup as the existing rocm-smi calls) once when the monitor starts on a ROCm host, not on every poll: the IDs do not change while the machine runs.
2. Parse lines of the form `GPU[N]\t\t: Unique ID: 0x<hex>`. Store `<hex>` without the `0x`, in lower case, in a map by index. Ignore lines that do not match, an `N/A` value, or a failed command; the field then stays empty.
3. Fill `GPUInfo.UniqueID` from that map on every poll.
4. Add `func (g GPUInfo) ROCrDevice() string`: `"GPU-" + g.UniqueID` when the ID is set, otherwise the decimal index. Phase 06 uses it for `ROCR_VISIBLE_DEVICES`.
5. NVIDIA, Apple and CPU-only readers are unchanged.

## Build gate

- `go build ./... && go vet ./...`
- `go test ./internal/monitor/`

## Test plan

- Parse test with asmodean's two-card output → both IDs, lower case, no `0x`.
- Parse test with one `N/A` card and garbage lines → only the good card gets an ID.
- `ROCrDevice()` → `GPU-76bfd618766e98c` with an ID, `"1"` without.
- Manual: on asmodean, `GET /api/monitor` shows `unique_id` for both GPUs.

## Commit

`feat(monitor): read AMD GPU unique IDs (#746)`

## Rollback

Revert the commit. The field is only read by later phases; with it gone, Phase 06 would need its index fallback, which `ROCrDevice()` already is.
