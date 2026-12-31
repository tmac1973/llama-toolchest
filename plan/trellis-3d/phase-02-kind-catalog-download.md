# Phase 02 — Kind, catalog sets and download

**Depends on:** Phase 01 (`ProjectForKind("trellis")` finds the builds) · **Enables:** Phase 03 (launch reads the set), Phase 04 (jobs pick trellis instances)

## Goal

Add the set kind `trellis` and two catalog sets, TRELLIS.2 4B in Q8 and in F16. Users can download them, see them on the Models page, and add an instance on the Server page. The instance cannot start yet: a start or a Measure fails with "3D instances cannot run yet in this version". Phase 03 replaces that message.

## Files touched

- `internal/generation/types.go` — `KindTrellis BackendKind = "trellis"`, with a comment.
- `internal/generation/trellis.go` (new) — the repo, the revision, the slot names, the two catalog entries.
- `internal/generation/catalog.go` — add `trellisEntries()` to the catalog.
- `internal/generation/recipes.go`, `details.go` — `ValidateComponents`, `describeSet`, `KindSlots`, the program name `trellis-server`.
- `internal/generation/launch.go` — the "cannot run yet" case in `LaunchSpec`; no `sdServerEnv` variables for the kind.
- `internal/generation/manager.go` — the log label `trellis-server`.
- `internal/enginenotes/store.go`, `internal/api/gen_engine_notes.go` — the source `trellis-server`.
- `internal/api/gen_models.go` — `catalogTags`.
- `internal/api/gen_instances.go` — builds for the kind; no link to the server's own page.
- `internal/api/gen_set_form.go` — no custom sets of this kind.
- `internal/api/v1models.go` — `genKindLabel` "3d", `genKindText` "3D". The instances stay out of `/v1/models` until Phase 04.
- `web/templates/partials/gen_set_details.html` — "This set comes only from the catalog" for the kind.
- `internal/generation/trellis_test.go` (new), `internal/api/gen_trellis_test.go` (new).
- `docs/guides/generation.md` — the catalog list names both sets.

## Steps

1. **Slots.** Ten slots, named after the file names the server expects, without `.gguf`: `birefnet`, `dinov3`, `ss_flow`, `ss_dec`, `shape_flow_512`, `shape_flow_1024`, `shape_dec`, `tex_flow_512`, `tex_flow_1024`, `tex_dec`. All ten are required. `shape_enc.gguf` (only for refining a mesh) is not downloaded.
2. **Catalog entries.** Repo `ilintar/trellis2-gguf`, revision `b351a711f70feb136c98297c501a69b28586e594` for every file.

   | Slot | F16 file, bytes | Q8 file, bytes |
   |---|---|---|
   | `birefnet` | `birefnet.gguf`, 882749024 | `birefnet.gguf`, 882749024 |
   | `dinov3` | `dinov3.gguf`, 606773440 | `q8/dinov3.gguf`, 323657920 |
   | `ss_flow` | `ss_flow.gguf`, 2586488480 | `q8/ss_flow.gguf`, 1376059040 |
   | `ss_dec` | `ss_dec.gguf`, 147379392 | `ss_dec.gguf`, 147379392 |
   | `shape_flow_512` | `shape_flow_512.gguf`, 2586636032 | `q8/shape_flow_512.gguf`, 1376125952 |
   | `shape_flow_1024` | `shape_flow_1024.gguf`, 2586636032 | `q8/shape_flow_1024.gguf`, 1376125952 |
   | `shape_dec` | `shape_dec.gguf`, 948745344 | `q8/shape_dec.gguf`, 881361568 |
   | `tex_flow_512` | `tex_flow_512.gguf`, 2586734336 | `q8/tex_flow_512.gguf`, 1376178176 |
   | `tex_flow_1024` | `tex_flow_1024.gguf`, 2586734336 | `q8/tex_flow_1024.gguf`, 1376178176 |
   | `tex_dec` | `tex_dec.gguf`, 948713888 | `q8/tex_dec.gguf`, 881344576 |

   The Q8 set takes `birefnet` and `ss_dec` from the root folder. The copies in `q8/` are the same files, so the two sets share these two downloads. The downloader keeps the folders of a repo (`<models>/gen-models/<repo>/q8/dinov3.gguf`), so the other eight files of the two sets do not overwrite each other.
   - `trellis2-4b-q8`: "TRELLIS.2 4B Q8", 9,997,159,776 bytes. First in the list.
   - `trellis2-4b-f16`: "TRELLIS.2 4B F16", 16,467,590,304 bytes.
   - License: `MIT, and the DINOv3 License for its image encoder`. License link: `https://ai.meta.com/resources/models-and-libraries/dinov3-license`.
   - Notes (tooltip): what it makes, the time and peak VRAM at 1024 from the hand test, "Needs a trellis.cpp build", and "The DINOv3 License does not allow some uses, such as weapons".
3. **Tags.** `catalogTags`: "image" ("Makes a 3D model from a picture you send. It takes no prompt.") and "GLB" ("Writes a GLB file with textures.").
4. **Every kind switch.** Go through `grep -rn "KindAudioCpp" internal web` and add an explicit `KindTrellis` case where the code would otherwise treat the set as an image or a music set. The places on 2026-12-31:
   - `internal/generation`: `manager.go:61`, `launch.go:193`, `:269` and `:373`, `recipes.go:309` and `:347`, `details.go:121` and `:212`.
   - `internal/api`: `gen_instances.go:321`, `:514` and `:525`, `gen_engine_notes.go:50`, `gen_set_form.go:226` and `:550`, `gen_models.go:118`, `gen_vram.go:1307`, `v1models.go:170` and `:407`.
   - `internal/enginenotes/store.go:36` and `:43`.
   - `runMeasureGeneration` falls through to the ACE-Step song today. For `KindTrellis` it returns the "cannot run yet" error.
5. **Instances.** Builds come from the `trellis.cpp` project. There is no reservation until the user measures, as for audio.cpp. The row shows no link to the server's own page.
6. **Tests.**
   - Both entries have the ten slots, the pinned revision, and file names whose base name is `<slot>.gguf`.
   - The two sets share exactly two local paths; the other eight differ.
   - The custom set form refuses the kind.
   - An instance lists only trellis.cpp builds.
   - `genKindLabel` gives "3d" and `genKindText` gives "3D".
   - A start gives the "cannot run yet" message.

## Build gate

`gofmt -l .` prints nothing; `go vet ./...`; `go test ./internal/generation/ ./internal/enginenotes/ ./internal/api/`; `make docs`.

## Test plan

- The automated tests above.
- In a local toolchest with an empty data folder: both sets show on Models → Download Models with the licence link. The details dialog shows ten files, and the custom set form has no "3D" kind.
- By hand, on asmodean and after asking the user: download the Q8 set through toolchest. The hand tests of Phases 03 to 05 use it. The F16 download, and the check that it reuses the two shared files, are part of Phase 06.

## Commit

`feat(generation): add TRELLIS.2 image to 3D sets to the catalog`

## Rollback

Revert the commit. A saved set or instance with the kind `trellis` then has an unknown kind: it shows on its page and cannot start. Delete the instance and the set before the revert. Downloaded files stay in the models folder.
