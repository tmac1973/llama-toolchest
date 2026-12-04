# Phase 03 — Card presets per model set

**Depends on:** 01 (presets belong to a `SetSpec`; an instance names its set) · **Enables:** 05 (llamAmpere sets list their presets)

## Goal

A curated set can list the card presets its fork offers (`--preset 16dense` and others), each with the GPU memory it is made for. The instance dialog suggests the preset that fits the chosen GPUs, offers a "No display on this GPU" checkbox for the headless variant, and lets the user pick another preset of the set or none. The instance stores the choice; the launch passes `--preset <name>` or `--preset <name>-headless`. Avalon lists no presets, so its dialog does not change.

## Files touched

- `internal/forks/types.go` — `Preset` type, `SetSpec.Presets`, `Instance.Preset`, `Instance.Headless`.
- `internal/forks/presets.go` (new) — `SuggestPreset`.
- `internal/forks/launch.go` — the `--preset` argument.
- `internal/forks/store.go` — validation of the preset; `deniedArgs` gains `--preset`.
- `internal/forks/forks_test.go` — tests.
- `internal/api/fork_instances.go` — add/edit read `preset` and `headless`.
- `internal/api/fork_instances_ui.go` — form data; `handleForkPreset` (suggestion endpoint).
- `internal/api/server.go` — `GET /api/forks/preset`.
- `internal/api/fork_instances_ui_test.go`, `fork_instances_test.go` — tests.
- `web/templates/partials/fork_instances.html` — preset select and headless checkbox, shown only when the chosen set has presets; the row shows the preset.
- `docs/guides/forks.md` — a "Card presets" section with an explicit id (`## Card presets { #presets }`).
- `web/templates/help.html` — one sentence on presets in the forks section.

## Steps

1. Types:
   ```go
   // Preset is a fork's card preset: one --preset value, made for GPUs
   // with at least MinVRAMMiB of total memory.
   type Preset struct {
       Name       string // "16dense"
       Label      string // "16 GB card"
       MinVRAMMiB int
       Headless   bool   // the fork has a "<name>-headless" variant
   }
   ```
   `SetSpec.Presets []Preset` in the order from the largest card to the smallest. `Instance.Preset string \`json:"preset,omitempty"\`` ("" = no preset) and `Instance.Headless bool \`json:"headless,omitempty"\``. These are new optional fields of schema v2; no version bump.
2. `SuggestPreset(set SetSpec, gpuTotalMiB []int) string`: take the smallest total memory of the chosen GPUs (the fork sizes for the smallest GPU in use); return the first preset (largest card first) whose `MinVRAMMiB` is at most that value; when none fits, return the last (smallest) preset; return "" for a set without presets. Unknown memory (0) returns the last preset.
3. `validateInstance`: a non-empty `Preset` must be one of the set's presets ("%s has no preset %q"); `Headless` with a preset whose `Headless` is false is refused; `Headless` with no preset is refused. `--preset` joins `deniedArgs`, so it cannot also come from the extra arguments.
4. `Args`: after `set.Args` and before `inst.ExtraArgs`, add `--preset <Name>` or `--preset <Name>-headless`.
5. Endpoint `GET /api/forks/preset?fork=&set=&gpu=&second_gpu=` returns the partial `fork_preset_field`: the select with the set's presets plus "None", the suggested one selected, and the headless checkbox (shown when the selected preset has `Headless`). The form re-fetches it with htmx when the fork, set, GPU or second GPU changes. In the Edit form the stored preset is selected instead of the suggestion.
6. When the smallest of the chosen GPUs has less total memory than the selected preset's `MinVRAMMiB`, the field shows a note: `fmt.Sprintf("This GPU has %.1f GiB. The %s preset is made for a %s.", float64(mib)/1024, p.Name, p.Label)` ("a 24 GB card"). The start is not refused.
7. Server row: after the set name, the preset ("16dense", "16dense, no display" or nothing).
8. Docs and Help. Tooltips: preset select "The fork's settings for this card size."; checkbox "Use when no screen is connected to this GPU. The fork then uses more of its memory."

## Build gate

- `go build ./...`
- `go vet ./...`
- `go test ./...`
- `make js-test`
- `make docs`

## Test plan

- Unit: `SuggestPreset` with sets of presets {24 GB: 23000, 16 GB: 15000, 12 GB: 11000}: 15,352 MiB (A4000) → 16 GB preset; 24,576 → 24 GB; two GPUs 24,576 and 15,352 → 16 GB; 8,192 → 12 GB (the smallest); 0 → smallest; no presets → "".
- Unit: validation refuses an unknown preset, headless without a headless variant, headless without a preset, and `--preset` in extra arguments.
- Unit: `Args` places `--preset 16dense-headless` before the extra arguments, and an instance with `Preset` "" gives no `--preset` at all.
- UI test: the preset field is absent for Avalon's set and present for a test fork with presets; the Edit form keeps the stored preset.

## Commit

`feat(forks): card presets per model set, suggested from GPU memory`

## Rollback

Revert the commit. Instances saved with `preset` and `headless` keep those fields in forks.json; a build without this phase ignores them and launches without `--preset`.
