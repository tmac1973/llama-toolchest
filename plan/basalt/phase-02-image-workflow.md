# Phase 02 — Publish the Basalt image

**Depends on:** nothing · **Enables:** Phase 05 (the default image), Phase 10 (image update), Phase 11 (container field test)

## Goal

A manual GitHub Actions workflow builds upstream's own Dockerfile at a release tag and pushes `ghcr.io/tmac1973/basalt:<version>`. One image holds every model engine. Measured on baphomet for 0.11.0: 6.02 GB on disk, 2.19 GB compressed, and only about 50 MB more than an image with the Qwen4 engine alone.

## Files touched

- `.github/workflows/basalt-image.yml` (new) — modelled on `acemusic-image.yml`.
- `containers/basalt/README.md` (new) — what the image is, how to publish a version, and what to check first.

## Steps

1. Inputs: `basalt_version` (default `0.11.0`, no `v`) and `push` (boolean, default true). Permissions: `contents: read`, `packages: write`. `timeout-minutes: 180`, because a standard runner has 4 cores and baphomet needed 8 minutes with 16 threads.
2. Refuse a version that does not match `^[0-9]+\.[0-9]+\.[0-9]+$`, before anything uses it. Pass it to the shell through `env`, not inside `${{ }}` in a script.
3. Free the runner's disk with the same step as `acemusic-image.yml`.
4. Check out `jesdga95/basalt` at `v<version>` with `actions/checkout`, `persist-credentials: false`. Use upstream's `Dockerfile` unchanged, with `BASALT_MODELS=all`.
5. Build with labels: `org.opencontainers.image.source` (this repository, so GHCR links the package here), `.description`, `.licenses=MIT`, `.version`, and `.revision` with upstream's commit.
6. Test the image before the push, without a GPU: `basalt --version` prints the version, and `basalt config check --json` accepts a small config written by the workflow and refuses the same config with an unknown key. The check needs no GPU and no model file. Both run with `--read-only --cap-drop ALL --network none --user 1234:1234`.
7. Push `ghcr.io/<owner>/basalt:<version>`. There is no `latest` tag: instances pin versions.
8. The README lists the steps for a new version: read upstream's release notes for removed settings, run the workflow, and start the image once on baphomet before toolchest's default changes.

**Two steps only the repository owner can do:** run the workflow from the Actions tab after the merge (GitHub offers a manual workflow only once it is on `main`), and set the new package to public in its GitHub settings the first time.

## Build gate

- `actionlint .github/workflows/basalt-image.yml` through its container image
- The CI workflow passes on the pull request

## Test plan

- Before the merge, run the workflow's build and test commands by hand on baphomet at `v0.11.0`. They must pass there with the same arguments. Done on 2026-12-25: 458 s with 16 threads, 4,735 core-seconds and at most 9 GB of RAM in use, so a runner with 4 cores and 16 GB is enough.
- After the merge, the owner runs the workflow with `push` on. `docker pull ghcr.io/tmac1973/basalt:0.11.0` then works on baphomet without a login.
- A version such as `0.11.0; id` is refused at step 2.

## Commit

`ci(basalt): build and publish the Basalt image (#1010)`

## Rollback

Revert the commit. A published tag can stay: nothing uses it until Phase 04 names it as the default, and instances can name any other image.
