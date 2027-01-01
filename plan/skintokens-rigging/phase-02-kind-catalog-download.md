# Phase 02 — Kind, catalog set and download

**Depends on:** Phase 01 (`ProjectForKind("skintokens")` finds the builds) · **Enables:** Phase 04 (a run reads the set)

## Goal

Add the set kind `skintokens` and one catalog set, SkinTokens F16. Users can download it, see it on the Models page, and add an instance on the Server page. The instance cannot rig or be measured yet: Measure is refused with "Rigging instances cannot run yet in this version". Phase 04 takes that refusal out.

## Files touched

- `internal/generation/types.go` — `KindSkinTokens BackendKind = "skintokens"`, with a comment.
- `internal/generation/skintokens.go` (new) — the repository, the revision, the slots, the catalog entry, and `func (k BackendKind) PerJob() bool`.
- `internal/generation/catalog.go` — add the entry to the catalog, after the TRELLIS.2 sets.
- `internal/generation/recipes.go`, `details.go`, `launch.go`, `manager.go` — the kind's cases.
- `internal/enginenotes/store.go`, `internal/api/gen_engine_notes.go`, `engine_notes.go` — the source `skintokens-cli`.
- `internal/api/gen_models.go`, `gen_instances.go`, `gen_set_form.go`, `gen_vram.go`, `v1models.go`, `available_models.go` — the kind's cases.
- `web/templates/partials/gen_instances.html`, `gen_set_details.html` — the form and the details text.
- `internal/generation/skintokens_test.go`, `internal/api/gen_skintokens_test.go` (new).
- `docs/guides/generation.md` — the catalog list names the set.

## Steps

1. **Slots.** Three, all required, named after the file names the engine expects, without `.gguf`: `mesh-encoder`, `skin-vae`, `tokenrig`. The three files check each other when they are loaded, so they must come from one revision.
2. **Catalog entry** `skintokens-f16`, "SkinTokens F16", 1,250,390,624 bytes. Repository `LocalAI-io/SkinTokens-GGUF`, revision `2c55d38ffe01871c6956103926cc4a40bd7acc8a`.

   | Slot | File | Bytes |
   |---|---|---|
   | `mesh-encoder` | `F16/mesh-encoder.gguf` | 57813184 |
   | `skin-vae` | `F16/skin-vae.gguf` | 244014784 |
   | `tokenrig` | `F16/tokenrig.gguf` | 948562656 |

   - License `MIT`, link `https://huggingface.co/LocalAI-io/SkinTokens-GGUF`.
   - Notes (tooltip): "Adds a skeleton and skin weights to a 3D model, so that it can be animated. It takes a GLB file, or a model that TRELLIS.2 made. A character took 15 to 33 seconds on a Radeon AI PRO R9700, with a peak of 3.9 to 4.3 GiB of VRAM. A skeleton with many joints takes longer. Needs a skin-tokens.cpp build."
3. **Tags.** `catalogTags`: "GLB in" ("Takes a GLB file without a skeleton.") and "GLB out" ("Writes the same model with a skeleton and skin weights.").
4. **Per-job kinds.** `PerJob()` is true for `KindSkinTokens` only: "the backend is a program that runs once per job, not a server. An instance of such a kind has no port and is never started by itself."
5. **Every kind switch.** Go through `git grep -n "KindTrellis" -- '*.go'` and add a `KindSkinTokens` case where the code would otherwise treat the set as an image or a music set. On 2027-01-01 the places that matter here are:
   - `internal/generation`: `recipes.go:323` and `:363`, `details.go:130` and `:219`, `launch.go:199`, `:292` and `:405`, `manager.go:63`.
   - `internal/api`: `gen_engine_notes.go:52`, `gen_instances.go:336`, `:530` and `:950`, `gen_models.go:120`, `gen_set_form.go:226` and `:555`, `gen_vram.go:1408` (`runMeasureGeneration`, which otherwise falls through to a song), `v1models.go:404` and `:423`.
   - `gen_instances.go:543`: the text that names the builds a machine is missing.
   - `internal/enginenotes/store.go`, and `internal/api/engine_notes.go:253` (`notesEngines`), so that the Generation tab shows the kind's notes.
   - `canMeasure` refuses the kind with the "cannot run yet" error, so nothing is stopped or unloaded first. `LaunchSpec` returns the same error, before it looks at the port.
6. **Labels.** `genKindLabel` gives "rig" and `genKindText` gives "rigging". `/v1/models` (`v1models.go:126` and `:319`) and Available Models (`available_models.go:115`) leave out instances of a per-job kind, even when a user sets a reservation by hand. Phase 05 takes that out. The check is a new helper `genListed(inst)`, which looks up the kind of the set and then asks `genServed`. `genServed` itself stays as it is, because `recommend.go:224` uses it to count the instances that hold memory, and a rigging instance does.
7. **Instance form**, for a per-job kind:
   - Hide the port, the extra launch arguments and the auto-start switch, and set `disabled` on their inputs, because a browser also sends hidden fields. The server sets port 0 and takes none from the range, clears stored launch arguments, and sets auto-start to off. It refuses launch arguments that a request sends: "a rigging instance takes no launch arguments".
   - With the set list in the edit dialog, the fields follow the chosen set, as the text model field does (`data-text-cpu`). A change from another kind to this one gives the port back. A change to another kind takes one: the form shows an empty port field for port 0, and `pickPort` treats "0" like an empty value.
   - The table shows "–" for the port.
8. **Tests.**
   - The entry has the three slots, the pinned revision, and file names whose base name is `<slot>.gguf`.
   - The custom set form refuses the kind.
   - An instance lists only skin-tokens.cpp builds, has port 0, and two of them can exist.
   - Launch arguments are refused; auto-start is saved as off.
   - A change of the set to this kind and back: the port and the launch arguments are cleared, then a port is picked again.
   - Measure gives the "cannot run yet" message, and with eviction on it stops and unloads nothing.
   - An instance with a reservation set by hand is not in `/v1/models` and not in Available Models.

## Build gate

`gofmt -l .` prints nothing; `go vet ./...`; `go test ./internal/generation/ ./internal/enginenotes/ ./internal/api/`; `make docs`.

## Test plan

- The automated tests above.
- In a local toolchest with an empty data folder: the set shows on Models → Download Models, its details show three files, and the custom set form does not offer the kind.
- By hand, on asmodean and after asking the user: download the set through toolchest and compare the SHA256 of the three files with the hand test: `53271080…214527`, `dcd5859a…07455e`, `933529dc…1ed82`.

## Commit

`feat(generation): add SkinTokens rigging to the catalog`

## Rollback

Revert the commit. A saved set or instance with the kind `skintokens` then has an unknown kind: it shows on its page and cannot start. Delete the instance and the set before the revert. Downloaded files stay in the models folder.
