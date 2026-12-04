# Phase 02 — NVIDIA compute capability and a CUDA architecture need

**Depends on:** 01 (it edits `Needs`, which 01 reshapes) · **Enables:** 05 (llamAmpere declares sm_86)

## Goal

The toolchest reads each NVIDIA GPU's compute capability into the GPU's architecture field (`sm_86`), as it already reads `gfx1201` for AMD. A curated fork can list the CUDA architectures it is tuned for; a GPU outside that list gets a warning in the instance dialog and in the start notes, and the start is still allowed. No fork uses it yet, and no page shows the field, so users see no change.

## Files touched

- `internal/monitor/nvidia.go` — add `compute_cap` to the `nvidia-smi` query and fill `GPU.Arch`.
- `internal/monitor/nvidia_test.go` — expected query and parsing.
- `internal/monitor/monitor.go` — `Arch` comment: gfx target (ROCm) or `sm_XY` (NVIDIA).
- `internal/forks/types.go` — `Needs.CUDAArchs []string`.
- `internal/forks/needs.go` — the CUDA architecture check.
- `internal/forks/forks_test.go` — tests for the check.
- `internal/api/radiance_settings_test.go`, `internal/api/gen_instances_test.go` — tests that NVIDIA `Arch` values change nothing there.

## Steps

1. In `nvidia.go`, append `compute_cap` as the last field of `--query-gpu` (after `pci.bus_id`). Parse it as `major.minor` and set `GPU.Arch = "sm_" + major + minor` (`8.6` → `sm_86`). A value of `[N/A]`, an empty field or an older driver that rejects the field must not break monitoring: if `nvidia-smi` fails with the new field, run the old query once and remember (for the process lifetime) that the field is not supported; `Arch` stays "".
2. Add `CUDAArchs []string` to `Needs` with the comment "the NVIDIA architectures (sm_XY) the fork is tuned for; empty means any".
3. In `CheckNeeds`, `case "cuda"`: keep the "does not support NVIDIA GPUs" message when `!n.CUDA`. Else, when `len(n.CUDAArchs) > 0`, for each distinct known arch not in the list add `fmt.Sprintf("%s %s. %s is tuned for %s and may run slower on it.", what, arch, f.Name, strings.Join(n.CUDAArchs, ", "))` (for example "This GPU is sm_89. llamAmpere is tuned for sm_86 and may run slower on it.") ("A chosen GPU is" when there are two GPUs), the same pattern as the ROCm message. Unknown arch ("") gives no warning.
4. Check the other readers of `GPUInfo.Arch`; none needs a change, and the tests below pin that: `radianceSupportedOn` (`internal/api/radiance_settings.go`) still returns "not supported" for NVIDIA, because it requires the `gfx` prefix; `sameGPUModel` (`internal/api/gen_instances.go`) compares two live GPUs, so both sides get `sm_XY`; `gpu_view.go` reads `Arch` only for iGPUs. No template shows `Arch`, so the UI does not change.

## Build gate

- `go build ./...`
- `go vet ./...`
- `go test ./...`

## Test plan

- Unit (monitor): a sample `nvidia-smi` line with `8.6` gives `sm_86`; `[N/A]` gives ""; a failing call with the new field falls back to the old query.
- Unit (forks): CUDA needs with `sm_86` warn for `sm_89`, not for `sm_86`, not for "", and name "A chosen GPU" for two GPUs; a fork with empty `CUDAArchs` never warns.
- API test: a test fork with `CUDAArchs: {"sm_86"}` and `testForkHostInfo` with an `sm_89` GPU: the instance starts (fake binary), and its start notes hold the architecture warning.
- Unit (api): `radianceSupportedOn` with two `sm_86` GPUs returns false and no note; `sameGPUModel` is true for two A4000 readings with `sm_86`.
- Manual on compute2 in phase 06 step 5: no architecture warning on an A4000.

## Commit

`feat(monitor): read NVIDIA compute capability; forks can list CUDA architectures`

## Rollback

Revert the commit. Nothing is stored; the field only exists in memory and in API output.
