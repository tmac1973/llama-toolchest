# Phase 03 — Conversion Job Store, Staging Layout & Disk Preflight

**Depends on:** Phases 01, 02 · **Enables:** Phases 04, 05, 06, 07, 08, 09, 10

## Goal

Create the persistent storage layer, canonical persisted schemas (`Job`, `CalibrationRecord`, `CorpusEntry`, `KLDReport`, `ServeHints`, `PublishRecord`), directory layout, bundled starter calibration corpus, disk-space preflight checks, and container write-mount/UID planning. Finished `.rad` outputs stage on the models filesystem (`<models>/rad/.staging/<job-id>/`) for instant atomic promotion into `<models>/rad/local--<slug>/<name>.rad`, while job state, saved calibration Hessians, KLD references, custom corpora, and logs live cleanly under `<data>/radiance/convert/` and `<data>/config/radiance_convert.json`.

## Files touched

- `internal/radconvert/types.go` (new) — canonical persisted structs (reusing `TargetSpec` and `LayerRange` from Phase 02): `Job`, `JobStage` (`download`, `calibrate`, `kld_record`, `convert`, `promote`, `kld_ref`), `SourceSpec` (`local_checkpoint | hf_repo`), `CalibrationRecord`, `CorpusEntry`, `KLDReport`, `ServeHints`, `PublishRecord`, `JobPatch`.
- `internal/radconvert/store.go` (new) — `Store` backed by `internal/jsonstore` at `<data>/config/radiance_convert.json` (schema v1, mode `0600`), CRUD for jobs, saved calibration records, and custom corpus entries, with read-only degradation (`ReadOnlyReason()`) matching `internal/radiance/store.go`.
- `internal/radconvert/paths.go` (new) — deterministic path builders & sanitization:
  - Staging dir: `<models>/rad/.staging/<job-id>/`
  - Final output dir: `<models>/rad/local--<slug>/<output>.rad` (sanitized slug, collision-safe, atomic `os.Rename` from staging + sibling `<output>.recipe`)
  - Data subdirs: `<data>/radiance/convert/{calib,kld,corpora,logs,recipes}/`
  - `CheckDiskSpace(modelsDir, dataDir string, req DiskRequirement) error` checking free space on both `<models>` and `<data>` volumes (deduplicating when both share one filesystem).
- `internal/radconvert/mounts.go` (new) — container mount & ownership builder wrapping `radiance.Placement.MountAt`:
  - Read-only mounts for source checkpoints / `--reuse` `.rad` / custom corpora / saved calibrations (during convert)
  - Scoped read-write mounts for staging output, active calibration dir, or KLD output dir
  - Container `User` / staging directory permissions handling for rootless Podman vs. rootful Docker / host installs, guaranteeing toolchest owns promoted `.rad` files and can clean up staging without permission errors.
- `internal/radconvert/corpus.go` (new) — `//go:embed corpora/starter.jsonl` bundled multi-domain starter corpus, JSONL parser/validator (`ValidateCorpusJSONL`), custom corpus save/blend/delete helpers.
- `internal/radconvert/corpora/starter.jsonl` (new) — curated, self-contained multi-domain JSONL starter corpus (96 diverse prompts spanning code, reasoning, prose, JSON/tool-calling, math, and multilingual text, valid for both `calib-corpus` and `kld-corpus`).
- `internal/radconvert/store_test.go` (new) — persistence, schema version check, read-only fallback, and CRUD tests.
- `internal/radconvert/paths_test.go` (new) — atomic promotion, path-traversal rejection, same-FS vs. separate-FS disk space checks, and mount/UID planning tests.
- `internal/radconvert/corpus_test.go` (new) — starter corpus validation, malformed JSONL rejection, custom corpus save/blend/delete tests.

## Steps

1. Define all canonical persisted data types in `internal/radconvert/types.go` (referencing `TargetSpec` and `LayerRange` from Phase 02's `planner.go`):
   - `KLDReport`: `MeanKLD float64`, `MedianKLD float64`, `P99KLD float64`, `P999KLD float64`, `P9999KLD float64`, `Top1Agreement float64`, `ScoredPositions int64`, `CorpusName string`, `ReportRelPath string` (relative to `<models>/rad/`, e.g. `local--<slug>/<name>.kld.json`).
   - `ServeHints`: `ChatTemplatePath string`, `DraftMethod string`, `DraftRepo string`, `HasVisionTower bool`, `HasAudioTower bool`, `RecommendedContext int64`, `Temperature *float64`, `TopP *float64`, `TopK *int`, `MinP *float64`, `ExtraYAML string`, `Notes []string`, `Quotes map[string]string`.
   - `PublishRecord`: `RepoID string`, `RepoURL string`, `CommitSHA string`, `Private bool`, `PublishedFiles []string`, `PublishedAt time.Time`.
   - `JobPatch`: nullable override fields (`RecipeText *string`, `StripCalib *bool`, `CalibLayersOverride *string`, `Image *string`, `Target *TargetSpec`, `PlannedHostPoolMiB *int64`, `KeepGPUsOnFailure *bool`, `ServeHints *ServeHints`) used when mutating a failed job before resume.
   - `Job`: `ID`, `Name`, `Image`, `Source SourceSpec` (`Kind: "local_checkpoint" | "hf_repo"`, `Repo`, `LocalPath`), `Target TargetSpec`, `PlannedHostPoolMiB int64` (copied from the chosen recipe's `FitPlan` entry on creation), `RecipeName`, `RecipeText`, `StripCalib bool`, `ReuseRADPath string` (optional path relative to `<models>/rad/` passed as `--reuse` for incremental tensor reuse alongside `Source`), `OutputSlug`, `OutputFilename`, `OutputRelPath` (relative to `<models>/rad/`), `OutputSizeBytes`, `CalibrationID`, `CorpusID`, `CalibLayersOverride`, `RunCalibration bool`, `RunKLD bool`, `GPUs []int`, `PauseConflictingRadiance bool`, `KeepGPUsOnFailure bool`, `SuspendedRadianceIDs []string`, `Status` (`queued|running|completed|failed|canceled`), `CurrentStage`, `Stages []JobStage`, `KLD *KLDReport`, `ServeHints *ServeHints`, `Error`, `CreatedAt`, `StartedAt`, `FinishedAt`, `Publish *PublishRecord`.
   - `CalibrationRecord`: `ID`, `Name`, `SourceKey`, `ModelType`, `CorpusID`, `LayersCompleted []LayerRange`, `DirPath`, `SizeBytes`, `HasKLDRef bool`, `KLDRefDir`, `CreatedAt`.
   - `CorpusEntry`: `ID`, `Name`, `Kind` (`bundled | custom | blended`), `Lines int`, `Bytes int64`, `Path`, `CreatedAt`.
2. Implement `Store` in `internal/radconvert/store.go` using `jsonstore.Open(StorePath(dataDir), "Radiance converter", SchemaVersion, ...)` with thread-safe `View` / `Update` helpers for jobs, calibrations, and corpora.
3. Implement `paths.go`:
   - Enforce strict filename/slug validation (no `..`, no leading `.`, `.rad` suffix enforced).
   - Implement `PromoteStagedOutput(modelsDir, jobID, slug, filename, recipeText string) (relPath string, size int64, err error)` that verifies the staged `.rad` exists and is non-empty, `MkdirAll(<models>/rad/local--<slug>)`, atomically renames the `.rad` file into place, and atomically writes the sibling `<stem>.recipe` copy for provenance.
   - Implement `CheckDiskSpace` using `syscall.Statfs` (matching `internal/huggingface/disk.go`), checking `modelsDir` (source download + staging + final output) and `dataDir` (calibration Hessians + KLD ref + logs), combining the two requirements when both paths share the same device ID (`Stat_t.Dev`).
4. Implement `mounts.go` using `radiance.Placement.MountAt`:
   - Build separate mount planners for `ConvertMounts` (source RO, recipe dir RO, optional calib dir RO, optional reuse `.rad` RO, staging dir RW) and `CalibKLDMounts` (source/target model RO, config dir RO, corpus file RO, calib/KLD output dir RW).
   - Set `CreateSpec.User` to `<toolchest-uid>:<toolchest-gid>` when running on Docker or rootful Podman (omitting `User` on rootless Podman where container UID 0 maps directly to the host user), and ensure writable dirs exist before container creation.
5. Create `internal/radconvert/corpora/starter.jsonl` and `corpus.go`:
   - Embed `starter.jsonl` with `//go:embed`.
   - Implement `ValidateCorpusJSONL(r io.Reader)` verifying each non-empty line is valid JSON with a non-empty string `"prompt"` field (and optional `"score_from"` / `"source"`), returning line count and line-numbered syntax errors.
   - Implement `SaveCustomCorpus` and `BlendCorpora(baseID, extraJSONL, name)` storing validated JSONL files under `<data>/radiance/convert/corpora/`.
6. Write unit tests in `internal/radconvert/store_test.go`, `internal/radconvert/paths_test.go`, and `internal/radconvert/corpus_test.go` covering store persistence, atomic promotion, disk space checks, mount specs, and corpus validation.

## Build gate

- `go vet ./...`
- `go test -race ./internal/radconvert/...`

## Test plan

- `Store` round-trips jobs (including `Target`, `PlannedHostPoolMiB`, `SuspendedRadianceIDs`, `ServeHints`, `KLDReport`, and `PublishRecord`), calibrations, and corpora across reloads, and enters read-only mode cleanly on corrupt or newer-schema JSON.
- `PromoteStagedOutput` atomically moves `<models>/rad/.staging/<id>/out.rad` to `<models>/rad/local--<slug>/out.rad`, writes the sibling `.recipe`, and rejects path traversal (`../evil.rad`).
- `CheckDiskSpace` catches insufficient space on `<models>` or `<data>` separately and avoids double-counting when they are on the same filesystem.
- `starter.jsonl` passes `ValidateCorpusJSONL` with zero errors; invalid JSON lines or missing `"prompt"` keys return line-numbered errors.
- Container mount specs mark source/config/corpus mounts `ReadOnly: true` and only staging/output mounts `ReadOnly: false`.

## Commit

`feat(radconvert): add job store, staging layout, starter corpus, and disk preflight`

## Rollback

Revert the commit. If `<data>/config/radiance_convert.json` or `<data>/radiance/convert/` were created during testing, removing them cleanly resets state without touching Radiance instances or existing models.
