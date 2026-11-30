# Phase 13 — Release tests and docs

**Depends on:** 01–12 · **Enables:** closing #746

## Goal

Run the tests the overview names as "done", which no earlier phase covers in full: one media route on asmodean, and a host-mode user install on the local workstation. Finish the docs, so `docs/guides/radiance.md` describes the whole feature, and close the issue.

## Files touched

- `plan/radiance/field-test.md` — a "Release test" section.
- `docs/guides/radiance.md` — final pass: the whole flow, the security choices, troubleshooting.
- `docs/troubleshooting.md` — Radiance entries.
- `web/templates/help.html` — a final check that the Radiance section is short and its anchors are linked.
- Fix PRs for anything found, each separate.

## Steps

1. **asmodean, media route** (ask first):
   - With the Phase 13 build, add the `qwen-image-turbo` starter to `rad0` (download through the dialog). Send `POST /v1/images/generations` with `model: qwen-image-turbo` through `:3000`. A PNG comes back, and the traffic viewer shows target `radiance:rad0`.
   - Then confirm that `/v1/images/generations` for a generation instance's model still goes to sd-server.
2. **asmodean, regression pass:** steps 2, 6 and 7 of Phase 10 again on the final build (one-GPU serve, tag change and roll back, adoption).
3. **Host install, local workstation** (ask first: it runs the desktop and ComfyUI on the same GPU):
   - a sandboxed user install with `setup.sh install --host` and the socket question answered yes;
   - one MiniCPM5-2B instance on the RX 9070 XT: start, one chat request through toolchest, stop;
   - check that `podman ps -a` shows nothing left, and that the unit's sandboxing did not block the socket.
4. **Unsupported host:** on compute2 (NVIDIA), the Radiance switch is absent from Settings and no Radiance section shows.
5. **Docs final pass:**
   - `radiance.md` covers the switch, socket access and its risk, instances, model entries and starters, downloads, updates and roll back, GPU holds, adoption, security options (io_uring), the media routes, host vs container install, RDNA3 notes and troubleshooting (`/health` vs `/ping`, SELinux, old engines without subpath, GPU IDs).
   - The endpoints guide links to it for the managed case.
   - Help sections stay a few sentences each, with `docsURL` links.
6. **Close out:** write the release test into `field-test.md`, and comment on #746 with a summary and the field-test link. The issue closes when the last PR merges (the user decides).

## Build gate

- `go build ./... && go vet ./... && go test ./...`
- `make js-test`, `make installer-test`
- `make docs` (strict)

## Test plan

Steps 1–4 above, each recorded in `field-test.md` as pass or fail, with a fix PR for every fail and a re-run.

## Commit

`docs: finish the Radiance guide and record the release test (#746)`

## Rollback

Docs only. Revert the commit to restore the earlier docs text. Test machines are restored as written in `field-test.md`.
