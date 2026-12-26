# Basalt image

`ghcr.io/tmac1973/basalt:<version>` runs the [Basalt](https://github.com/jesdga95/basalt)
inference server on an NVIDIA Blackwell GPU (issue #1010). Upstream publishes
no image, so the `basalt-image` workflow builds one from upstream's own
`Dockerfile`, unchanged, at a release tag. That is why this folder has no
Dockerfile.

- One image has the engines of all models. For 0.11.0 it takes 6 GB on disk
  and 2.2 GB to download. It holds no model files.
- The host needs a Blackwell GPU (RTX 50-series or a newer workstation card),
  an NVIDIA driver of version 580 or later, and the NVIDIA Container Toolkit.
- The tag is the Basalt release without the `v`. There is no `latest` tag:
  every instance pins a version.
- Basalt is MIT-licensed. The image is based on NVIDIA's CUDA image, which has
  its own license.

## Publish a version

1. Read upstream's release notes for every version since the last one we
   published. Look for settings that were removed or renamed: 0.8.0 removed
   some without a transition.
2. Build the image by hand on a machine with a Blackwell GPU (see below).
   Load a model and send a chat request. The workflow cannot test this,
   because GitHub's runners have no GPU. Do it before you publish: every
   toolchest offers a new version to its users within minutes.
3. Run the `basalt-image` workflow from the Actions tab with the new version.
   It builds the image, checks that it reports that version, checks that it
   accepts a good config and refuses an unknown key, and pushes it. It
   took 27 minutes for 0.11.0. To build without publishing, turn `push` off.
4. Change the version of new instances in toolchest: `DefaultImage` in
   `internal/basalt/image.go`.

The first time, open the new package's settings on GitHub and set its
visibility to public. Without that, nobody else can pull it.

A run for a version that is published already replaces that tag.

## Build it by hand

```sh
git clone --depth 1 --branch v0.11.0 https://github.com/jesdga95/basalt
docker build -t basalt:0.11.0 basalt
```

The [endpoints guide](../../docs/guides/endpoints.md#basalt) shows how to
start it and add it to toolchest.
