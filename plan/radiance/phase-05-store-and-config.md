# Phase 05 — Instance store, config writer and starter entries

**Depends on:** nothing · **Enables:** Phase 06 (the manager starts what the store holds), Phase 08 (forms), Phase 09 (starter downloads)

## Goal

The data side of Radiance instances, with no containers involved. This phase adds a store in `<data>/config/radiance.json`, validation, the writer that turns an instance into `radiance.yaml`, and the built-in starter entries. Everything is pure Go and unit-tested, so the later phases build on a settled data model.

## Files touched

- `internal/radiance/types.go` (new) — `Instance`, `ModelEntry`.
- `internal/radiance/store.go` (new) — the JSON store (`jsonstore`, mode 0600), as in `internal/forks/store.go`.
- `internal/radiance/config.go` (new) — `WriteConfig`, YAML merge, path helpers.
- `internal/radiance/starters.go` (new) — the starter list.
- `internal/radiance/*_test.go` (new).

## Steps

1. **Types.**
   All fields carry snake_case JSON tags (`json:"id"`, `json:"gpus"`, `json:"port,omitempty"`, `json:"image"`, `json:"prev_image,omitempty"`, `json:"allow_io_uring,omitempty"`, `json:"auto_start,omitempty"`, `json:"api_key"`, `json:"extra_yaml,omitempty"`, `json:"models"`; and for entries `name`, `file`, `tp`, `max_model_len,omitempty`, `extra_yaml,omitempty`, `starter,omitempty`).
   ```go
   type Instance struct {
       ID          string       // [a-z0-9._-]+, shown in the UI and the container name "llama-toolchest-radiance-<id>"
       GPUs        []int        // toolchest GPU indices, at least one, no repeats
       Port        int          // host install only: a port from the generation range (Phase 11); 0 on a container install, where Radiance always listens on 8000
       Image       string       // "stilldeadcode/radiance:2.4.1", or a local "radiance:<version>"
       PrevImage   string       // the image before the last change, for Roll back; "" when none
       AllowIOURing bool        // adds label=disable (Phase 06)
       AutoStart   bool
       APIKey      string       // random, 32 bytes base64url, made on create; never rendered
       ExtraYAML   string       // top-level YAML merged into the config (memory, scheduler, kernels…)
       Models      []ModelEntry
   }
   type ModelEntry struct {
       Name        string // the model id clients send; same rules as endpoint model names
       File        string // path relative to <models>/rad/, e.g. "StillDeadcode--inkling-2-mini-iq4r-v4/inkling-2-mini-iq4r-v4.rad" (the folder is "<owner>--<repo>" as Phase 09 downloads it), or a checkpoint folder
       TP          int    // 1..len(GPUs)
       MaxModelLen int    // 0 = Radiance's default
       ExtraYAML   string // per-model keys merged into the entry
       Starter     string // the starter entry ID it came from, "" when hand-made
   }
   ```
2. **Store.** `Load(dataDir)`, `Instances()`, `Instance(id)`, `Add`, `Update`, `Delete`, with deep copies, as in the fork store. `Add` fills `APIKey` with `crypto/rand` when it is empty. `ModelOwner(name) (instanceID string, ok bool)` serves Phase 07's routing and clash checks.
3. **Validation** (`validateInstance`): ID pattern; GPUs non-empty, no repeats, each ≥ 0; at least one model; model names unique within the instance and matching the endpoint name rule (`internal/endpoints` `modelPattern`, exported for reuse); `TP` between 1 and `len(GPUs)`; `File` relative, clean, with no `..`; `MaxModelLen` ≥ 0; each YAML block parses (`gopkg.in/yaml.v3`, already in go.mod) to a mapping or is empty; `ExtraYAML` at the top level may not contain `server` or `cards` ("toolchest sets these"). Name clashes across instances are checked in the store; clashes with other kinds are Phase 07's.
4. **Config writer.** `WriteConfig(inst Instance, bind string, port int, modelsDirInContainer string) ([]byte, error)` builds the YAML document:
   - `server: {host: <bind>, port: <port>, api-key-env: RADIANCE_API_KEY}`, where `bind` and `port` are parameters (Phase 06 passes `0.0.0.0` and 8000 for container installs; Phase 11 passes `127.0.0.1` and the instance's `Port` for host installs);
   - `cards: [0, …, len(GPUs)-1]` (Radiance renumbers the visible cards);
   - defaults `memory.gpu-headroom-mib: 160` and `scheduler.load-timeout: 600s`, which `ExtraYAML` may override;
   - `ExtraYAML` deep-merged at the top level (maps merge key by key, the user's value wins, lists replace);
   - `models.<Name>`: `model: <modelsDirInContainer>/rad/<File>`, `tp`, `max-model-len` when > 0, then the entry's `ExtraYAML` merged in. The user's keys win, except `model`, which toolchest always sets.
   Output is stable: keys sorted, so the same instance always writes the same bytes. Phase 06 hashes it for adoption.
5. **Paths.** `ConfigDir(dataDir, id) = <data>/radiance/<id>` and `ConfigPath = ConfigDir/radiance.yaml`. `SaveConfig` writes atomically with mode 0644 (the file holds no secret: the key goes through the environment).
6. **Starter entries** (`starters.go`): a slice of `Starter{ID, Title, Repo, Files []string, WholeRepo bool, Entry ModelEntry (Name, File, TP, MaxModelLen, ExtraYAML), MinVRAMGiB, Source string}`. Four entries, keys copied from upstream `deploy/compose/tp1.radiance.yaml` and the model cards at radiance `fe12b49` (`Source` notes the commit):
   - `inkling-2-mini` — `StillDeadcode/inkling-2-mini-iq4r-v4`, file `inkling-2-mini-iq4r-v4.rad`, tp 1, max-model-len 65536, extra `kv-cache-dtype: i8`, `num-speculative-tokens: 7`, `draft-window: adaptive`;
   - `qwen3.8-27b` — `StillDeadcode/qwen3.8-27b-iqr-v4`, file `qwen3.8-27b-iq4r-l-v4.rad` (17.4 GiB, upstream tp1's choice), tp 1, max-model-len 200000, `kv-cache-dtype: i8`, `max-num-seqs: 8`;
   - `minicpm5-2b` — `StillDeadcode/minicpm5-2b-iq8r`, file `minicpm5-2b-iq8r.rad` (3.0 GiB), tp 1, max-model-len 131072, `kv-cache-dtype: i8`, `max-num-batched-tokens: 512`, `max-num-seqs: 16`;
   - `qwen-image-turbo` — `StillDeadcode/radiance-qwen-image-2.1-turbo-iq8r`, file `qwen-image-2.1-turbo-iq8r.rad` (16.1 GiB), tp 1, max-model-len 8192.
   Each starter's `Entry.File` is `<Owner>--<repo>/<file>`, matching Phase 09's download folder. The Inkling file is 14.4 GiB. File names and sizes were checked against the Hugging Face file lists on 2026-11-29. `Starters()` returns a copy.

## Build gate

- `go build ./... && go vet ./...`
- `go test ./internal/radiance/ ./internal/endpoints/`

## Test plan

- Store round trip, file mode 0600, deep copies, `APIKey` made once and kept on update, `ModelOwner`.
- Validation table: every rule above, with the message checked.
- `WriteConfig` golden test for a one-model instance and for a two-GPU instance with `tp: 2`: `cards: [0, 1]`, server owned by toolchest, `ExtraYAML` overriding `gpu-headroom-mib`, a model `ExtraYAML` that tries to set `model` (ignored). Write twice and compare: same bytes.
- Starters: every entry passes validation as a one-model instance on one GPU; `Source` is set.

## Commit

`feat(radiance): add the instance store, config writer and starter entries (#746)`

## Rollback

Revert the commit. No caller exists in this phase. Files are written only once instances are added, through Phase 07's JSON API or Phase 08's UI.
