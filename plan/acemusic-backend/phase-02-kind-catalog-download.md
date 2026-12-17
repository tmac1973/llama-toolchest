# Phase 02 — Kind, catalog set and download

**Depends on:** nothing · **Enables:** Phase 03 (launch reads the set), Phase 04 (jobs pick acemusic instances)

## Goal

Add the set kind `acemusic` and one catalog set, ACE Music v1 Flash. Users can download it, see it on the Models page and add an instance on the Server page. The instance cannot start yet: a start fails with "ACE Music instances are not supported yet" (Phase 03 replaces this). The phase is shippable because the set only downloads files.

## Files touched

- `internal/generation/types.go` — `KindAceMusic BackendKind = "acemusic"`, with a comment; a `ModelSet.Repo`/`Revision`/`Folders` description of a repo-tree set (see step 3) if `Component` cannot express it; `Instance.Image string`.
- `internal/generation/catalog.go` — the catalog entry.
- `internal/generation/recipes.go`, `details.go` — `ValidateComponents`, `KindSlots`, `describeSet`, the program name ("ACE Music service").
- `internal/generation/launch.go` — `LaunchSpec`: the "not supported yet" case.
- `internal/builder/project.go` — `ProjectForKind("acemusic")` returns no project, on purpose.
- `internal/api/gen_models.go` — download (step 3), `catalogTags` (the "music" tag).
- `internal/api/gen_instances.go` — no build for this kind (step 5); AMD GPUs only.
- `internal/api/gen_set_form.go` — custom sets cannot use the kind: it is not offered, and a form post with it is refused.
- `internal/api/v1models.go` — `genKindLabel` → "music"; leave the instances out of `/v1/models` until Phase 04.
- `internal/api/gen_engine_notes.go`, `internal/enginenotes/store.go` — a source `acemusic`.
- Templates: the catalog card and set details show the attribution link; the instance form shows the image in place of the build select.
- `docs/` — the generation guide's catalog list names the set, with the attribution link; `README.md` gets the link under supported models.

## Steps

1. **Every kind switch.** `grep -rn "KindAce\b\|\"ace\"" internal web`. Each switch gets an explicit `KindAceMusic` case. The ★ places in the code map are the ones whose `default` would do the wrong thing (`genKindLabel` → "image", `Manager.Start` label, `gen_set_form` kind reset, `pickMusicInstance`, `runMeasureGeneration`). List them in the PR description.
2. **Catalog entry.** ID `acemusic-v1-flash`, name "ACE Music v1 Flash", `Kind: KindAceMusic`, the license name and a link to the license, a note on section 4.3 (music services for others need a separate license), the attribution link, and the size.
3. **Repo-tree download.** The set is a folder of the repo, not a list of single files:
   - Repo `ACE-Music/ACE-Music-V1-Flash`, revision pinned to the commit tested (`24af681c6be59f85cca8213a898de2e0b854ea04`), folders `lm/`, `dit/`, `decoder/` and the file `config.json`.
   - List the repo's files at that revision (`huggingface.Client.RepoFilesAt`), keep those under the folders, and download each to `huggingface.FilePath(<gen-models>, repo, path)`, as `startRadianceDownload` does (expected size, `checkDownloadSpace`, keep them out of the LLM registry).
   - Skip `CheckFileFormat` for this kind: the folders hold JSON, tokenizer and config files.
   - The set is `Complete` when every listed file is in place at its size. The set records the folder `<gen-models>/ACE-Music--ACE-Music-V1-Flash`, which Phase 03 mounts at `/models`.
   - Decide in code review whether this fits `Component` (one component per file, all in one slot) or needs set-level fields; prefer what keeps the download progress and delete code shared.
4. **Delete.** Deleting the set deletes the downloaded folder, as for other sets.
5. **Instances.**
   - No build: `genInstanceFromForm`, `genFormChoices` and the rows skip the build for this kind. `Instance.Image` is set to the app's pinned image when the instance is created.
   - The GPU must be AMD; otherwise "ACE Music runs on AMD GPUs only".
   - Default reservation 10 GiB (`ReservedMiB = 10240`) until Measure.
6. **Tests.** Catalog entry valid; the file filter and the `Complete` rule; the form refuses the kind; an instance gets no build, gets the image, and is refused on a non-AMD GPU; every switch case.

## Done when

The set downloads on a real machine, shows the attribution link, and an instance can be saved on an AMD GPU; starting it gives the "not supported yet" message.
