# Phase 04 — Download radiance-ktq

**Depends on:** Phase 03 · **Enables:** Phase 05 (an update downloads the build it needs)

## Goal

The instance dialog offers the radiance-ktq build that fits the chosen Radiance image. One button downloads it, checks its SHA-256, unpacks it into `<models>/rad-plugins/` and selects it. Nothing downloads until the user presses the button.

## Files touched

- `internal/radiance/ktq.go` (new) — the release list, the manifest, the unpacking.
- `internal/containerapi/images.go` — `ImageInspect` gets the image's labels.
- `internal/radiance/radiancetest/fake.go` — `ImageLabels`, which `InspectImage` returns.
- `internal/api/radiance_ktq.go` (new), `internal/api/server.go` — the list of builds, the download, its state, the routes, the download provider.
- `internal/api/download_resume.go` — the owner kind `radiance-plugins`.
- `internal/api/model_download.go`, `web/templates/partials/model_download.html` — a post address for downloads that are not under `/models/download`, and the state `unpacking`.
- `web/templates/partials/radiance_instances.html`, `web/templates/server.html` — the offer in the dialog.
- `internal/radiance/ktq_test.go` (new), `internal/radiance/testdata/ktq-releases.json`, `ktq-manifest.json` (new, copied from [testdata](testdata/) in this plan: a shortened copy of the real release list, and a real manifest), `internal/api/radiance_ktq_test.go` (new), `internal/api/js_radiance_test.go`, `web/jstest/radiance_form_test.js` — tests.
- `docs/guides/radiance.md` — the download, its source and its limits.

## Steps

1. **The builds.** In `ktq.go`:
   - The site is `https://git.stilldeadco.de`, the repo `ktquant/radiance-ktq`. The base address is a field of a small client, so tests use a local server.
   - `type KTQBuild struct{ Tag, RadianceVersion, Build, File string; SizeBytes int64; Published time.Time }`, and `SetName()`, which is `radiance-` + the tag: `radiance-ktq-2.14.0-r0.7.19`.
   - `Builds(ctx)` reads `GET /api/v1/repos/ktquant/radiance-ktq/releases?limit=50`, leaves out drafts and pre-releases, and keeps the tags that match `^ktq-(\d+\.\d+\.\d+)-(r\d+(?:\.\d+)*)$`. Sorted by Radiance version, then by build, newest first; the numbers are compared as numbers, so `r0.7.10` is newer than `r0.7.9`. `File` and `SizeBytes` are the name and the size of the release's one asset that ends in `.tar.gz`; a release without one is left out. `ParseKTQTag(tag)` is the one place that knows the pattern, and every tag from a request goes through it first.
   - `Manifest(ctx, tag)` reads `/ktquant/radiance-ktq/releases/download/<tag>/plugin-manifest.json` and returns the entry of `assets` with `os` = `linux` and `arch` = `x86_64`: its `filename`, `size_bytes`, `sha256` and `gpu_targets`. It is an error when `schema_version` is not 1, when `version` is not the whole tag (`ktq-2.14.0-r0.7.19`), when `radiance_version` is not the tag's, when the SHA-256 is not 64 hex digits, when the file name does not match `^[A-Za-z0-9][A-Za-z0-9._-]*\.tar\.gz$`, when the file name does not contain `<Radiance version>-<build>`, or when the size is 0 or more than 1 GiB. That keeps two builds apart in the downloader, whose download ID comes from the file name.
   - Answers are limited to 4 MiB (the list of 50 releases is about 600 KB, mostly release notes) and 64 KiB for the manifest, with a timeout of 15 seconds.
2. **Cache.** The Server gets `ktqBuilds imageTags[radiance.KTQBuild]`: the same cache as for Docker Hub's tags, so an offline machine does not wait at each page. Manifests are kept in memory by tag. The start of a download reads the manifest again, because a publisher can replace the files of a release.
3. **The Radiance version of an image.** `ImageInspect` gets `Config struct{ Labels map[string]string }`. `func (s *Server) radianceImageVersion(ctx, image string) string` returns the label `org.opencontainers.image.version` when the image is on the disk and the label is a version; else the tag, when the image is `stilldeadcode/radiance` and the tag is a version; else an empty string.
4. **The provider.** `registerKTQSource`, called where the ModelScope provider is registered, adds a downloader provider with the source `radiance-ktq`. Its `RevisionURL` returns `<site>/<repo>/releases/download/<revision>/<file>`; `URL` returns the same without a revision and is not used. The downloader then resumes after an interruption, checks the size and the SHA-256, and shows the download in the downloads panel. The site answers range requests (checked on 2026-12-31).
5. **Download.** `func (s *Server) startKTQDownload(ctx, tag string) error`:
   - One download at a time for each tag. A call returns nil when the set is on the disk, or while `Downloader.Running` is true for it. That stays true until the unpacking has ended, so no second download starts during it. A mutex of the Server, `ktqStartMu`, covers this test and the start, not the reading of the manifest.
   - The download ID (`StartToID`) and the name of a partial archive come from the file name in the manifest, which is in memory from here on.
   - Read the manifest. Refuse when none of the machine's discrete GPUs is in `gpu_targets`: "radiance-ktq has no build for this machine's GPUs."
   - Check the disk space for four times the download's size: the archive, and three times as much for the plugins.
   - Start it with `StartToAt` and the model ID `ktquant/radiance-ktq` into `<models>/rad-plugins/.download`, after `ExpectSHA256` and `ExpectSize`. The owner note is `ownerRadiancePlugins` with the tag, so `resumeInterruptedDownloads` calls `startKTQDownload` again after a restart of toolchest.
   - `ListPluginSets` skips `.download`, because its name starts with a dot.
6. **Unpack.** `func UnpackPlugins(archive, destRoot, name string) error` runs in the download's `onDone`. The archive is a tar file with gzip, which Go's standard library reads:
   - Unpack into `<destRoot>/.<name>.part`, after removing what an earlier try left there. Then rename it to `<name>`, so a set in the list is always whole. Then delete the archive.
   - Take regular files and folders only. Any other entry (links, devices), an absolute path, a `..` or a second top folder is an error. The archive has one top folder, which is left out of the paths.
   - Stop at 4 GiB in total or 10,000 entries.
   - Folders get mode 0755 and files 0644, whatever the archive says: Radiance runs as another user.
   - After the unpacking, the folder must have a `.so` in `kernels/`, `architectures/` or `quantizers/`. On any error, remove the `.part` folder and the archive. The Server keeps the reason by tag in `ktqErrs` until the next download of that tag starts: the downloader itself says "complete" by then.
7. **State.** `func (s *Server) ktqDownloadView(tag string) ktqDLView` gives `missing`, `downloading`, `unpacking`, `unfinished`, `failed` or `done`, like `radianceDownloadView`. The file's name comes from the manifest in memory, else from the release list, so a list that cannot be read does not hide a running download. The function reads `Downloader.Running` and the download's status first. After that:
   - Running with the status `complete` is `unpacking`. Running with any other status is `downloading`.
   - Not running: `done` when the set's folder is there, else `failed` with the reason from `ktqErrs` or from the downloader, else `unfinished` when a part of the archive is there, else `missing`.
   - In the `model_download` partial, `unpacking` shows "Unpacking…" and polls like `downloading`. Radiance models, Basalt and Strata never have this state.
8. **Routes.**
   - `GET /api/radiance/plugins/builds?image=<image>`: the builds for the image's Radiance version, newest first, each with its state. JSON: `radiance_version`, `builds` (`tag`, `set`, `radiance_version`, `build`, `size_bytes`, `published`, `state`, `percent`, `error`) and `note`, which says why there are none; 502 when the site cannot be read. It reads one manifest, that of the newest build, for its `gpu_targets`; the sizes come from the release list. For htmx, the offer of step 9.
   - `POST /api/radiance/plugins/download` with `{"tag": "<tag>"}`: 202 when it runs, 200 when the set is there, 400 for a text that is no tag, 404 for an unknown tag, 409 for the GPUs, 507 for the disk space (as for the model downloads), 502 when the site cannot be read.
   - `GET /api/radiance/plugins/status?tag=<tag>`: the state, for polling. A tag that `ParseKTQTag` refuses answers 400.
   - All of them answer 409 while Radiance is off.
9. **The offer in the dialog.** Below the **Plugins** field, an element that loads `builds` when the dialog opens and when the image changes:
   - With a build for this version that is not on the disk: "radiance-ktq r0.7.19 for Radiance 2.14.0 (156 MB)" and **Download**, through the `model_download` partial. Its tooltip: "Plugins for models in the KTQ (also HEPH) and EXL3 formats, from git.stilldeadco.de/ktquant/radiance-ktq." Below it, a small text: "Plugins are native code from a third party. They can use your GPUs, this instance's API key and your models (read-only). The checksum finds a damaged download, not a dishonest publisher."
   - When the newest build is on the disk already, there is no offer for it.
   - A closed **Other builds** list has the older builds of the same Radiance version that are not on the disk, each with its own button. It shows in both cases, and not at all when it is empty.
   - No build for this version: "radiance-ktq has no build for Radiance 2.15.0. The newest one is for 2.14.0."
   - The version is not known: "llama-toolchest does not know the Radiance version of this image. Pull it first, or unpack a plugin set by hand."
   - The machine has no GPU that the builds support: nothing shows.
   - The site cannot be read: a small line with the reason, only on a machine with an RDNA4 card. Everything else in the dialog works.
   - When a download is done, the answer sends the event `radiancePluginsReady` with the set's name. The script adds the option to the **Plugins** select, selects it and fires `change`, so the warnings refresh. It works as `radianceFileReady` does for model files.
10. **The refusal points to it.** The last sentence of the refusal from Phase 02 becomes: "The radiance-ktq plugin set has plugins for this format. Choose or download it under Plugins."
11. **Tests.**
    - The build list from the test data: order, a pre-release left out, a tag with another form left out.
    - Manifest: the good one; each refusal of step 1.
    - Unpack: a good archive; `../x`; `/etc/x`; a symlink; two top folders; too many entries; an archive without `.so` files; a truncated archive. After each error no folder and no archive is left.
    - Download through a local server: the set appears; with a wrong SHA-256 nothing appears and the state is `failed` with the checksum message.
    - An archive that cannot be unpacked: the state is `failed` with the reason, also after the downloader forgot the download. The next download clears it.
    - A second `startKTQDownload` while the first one unpacks (the test holds `onDone`): one unpacking, state `unpacking`.
    - A restart during the download: it starts again and is unpacked at the end.
    - The release list cannot be read during a download: the state stays `downloading`.
    - The newest build is on the disk: only **Other builds** shows.
    - An RDNA3 machine gets no offer, and the `POST` answers 409.
    - `radianceImageVersion`: from the label, from the tag, `latest` on the disk, and not known.
    - JavaScript: `radiancePluginsReady` adds and selects the option once.
12. **Docs.** "Plugin sets" gets: where radiance-ktq comes from, its licence (Apache-2.0), which cards it supports, how to download it, and that the checksum comes from the same site as the file, so it finds a damaged download and not a dishonest publisher. The API table gets the new routes.

## Build gate

`gofmt -l .` prints nothing; `go vet ./...`; `go test ./internal/radiance/ ./internal/containerapi/`; `make api-test`; `make js-test`; `make docs`.

## Test plan

- The automated tests above.
- By hand in Phase 07: a download on asmodean from the dialog, and the same with the network cut in the middle.

## Commit

`feat(radiance): download the radiance-ktq plugin set (#1076)`

## Rollback

Revert the commit. Sets that were downloaded stay in `<models>/rad-plugins/` and work as sets unpacked by hand (Phase 03). A download that was in progress leaves files in `rad-plugins/.download`, which nothing reads; delete the folder by hand.
