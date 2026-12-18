# Phase 02 — NVIDIA in toolchest

**Depends on:** Phase 01 · **Enables:** Phase 03

## Goal

An ACE Music instance on an NVIDIA machine runs the CUDA image with its GPU, and everything else works as on AMD.

## Files touched

- `internal/containerapi/containers.go` — CDI device requests in `CreateSpec`.
- `internal/radiance/mounts.go` (`Placement.GPUAccess`) or a small ACE Music helper — NVIDIA devices instead of `/dev/kfd` and `/dev/dri`.
- `internal/generation/acemusic.go` — the image per vendor; the launch environment per vendor.
- `internal/api/gen_instances.go` — `checkImageVendor` takes NVIDIA; a saved instance's image follows the machine's vendor.
- `internal/api/gen_acemusic.go` — start errors for a missing CDI file.
- Docs: `docs/guides/acemusic.md` (requirements, NVIDIA section, figures), `docs/reference/measured-reservations.md`, Help, README.

## Steps

1. **CDI in the container client.** `CreateSpec` gets `CDIDevices []string`, sent as `HostConfig.DeviceRequests: [{"Driver": "cdi", "DeviceIDs": [...]}]`, which Docker 25+ and Podman's Docker API both read. Check Podman's API against the code, since it cannot be tested on a machine.
2. **GPU access per vendor.** AMD keeps the ROCm devices and groups. NVIDIA gets `nvidia.com/gpu=<index>` for the instance's GPU and no device paths.
3. **Image per vendor.** `AceMusicImageFor(vendor)`: `acemusic-rocm` for AMD, `acemusic-cuda` for NVIDIA, both pinned to `v0.1.2`. New instances store it. An existing instance whose image does not match the machine's vendor is corrected at start, with a log line.
4. **Launch.** AMD keeps `ROCR_VISIBLE_DEVICES`. NVIDIA needs no device variable, since the container sees one GPU. The vLLM share in GiB and the 4 GiB audio cap stay as they are; `--gpu-memory-utilization` still comes from the card's size.
5. **Errors.** When the engine answers that the CDI device is unknown, the instance's error says: install the NVIDIA Container Toolkit and run `sudo nvidia-ctk cdi generate --output=/etc/cdi/nvidia.yaml`, then start again.
6. **Refusals.** Apple and unknown vendors are still refused when the instance is saved.
7. **Tests.** The create body for AMD and NVIDIA; the image per vendor and the correction at start; the CDI error text; `checkImageVendor`.
8. **Docs.** NVIDIA requirements and setup, the image name, the untested Podman case; figures marked as not measured until phase 03.
9. **AMD regression.** A short run on asmodean (ask first): start, one song, stop.

## Done when

Unit tests pass, the AMD regression run passes, and the build is ready for compute2.
