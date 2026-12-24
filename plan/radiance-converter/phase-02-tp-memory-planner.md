# Phase 02 — Target TP, Memory & Feasibility Planner

**Depends on:** Phase 01 · **Enables:** Phases 03, 04, 05, 06, 07, 08, 09, 10

## Goal

Build the deterministic model-inspection and hardware-fit engine so users can enter a target `tp`, per-GPU VRAM, host RAM budget, context length, and goal (e.g., `tp=1` on one 32 GB R9700 vs. `tp=2` or `tp=4` on a 4× R9700 host) and immediately see which conversion recipes fit, which require MoE host-RAM offloading, or why a target is not possible — *before* downloading a multi-gigabyte Hugging Face checkpoint. Own the canonical `TargetSpec` and `LayerRange` types and compute automatic `calib-layers` chunking ranges when Hessian calibration RAM exceeds available host memory.

## Files touched

- `internal/huggingface/rawfile.go` (new) — `FetchRawFile(ctx, repo, rev, path, maxBytes)` using the existing `huggingface.Client` (with Bearer token from Settings) to fetch `config.json`, `model.safetensors.index.json`, and `README.md` directly without downloading safetensors.
- `internal/huggingface/rawfile_test.go` (new) — unit tests for `FetchRawFile` (auth header, 404, gated 401/403, byte limit).
- `internal/radconvert/configjson.go` (new) — parses Hugging Face `config.json` (from local checkpoint folder or raw bytes) into `ModelSpec`: `ModelType`, `Architectures`, `NumLayers`, `HiddenSize`, `IntermediateSize`, `NumAttentionHeads`, `NumKVHeads`, `HeadDim`, `VocabSize`, `MaxPositionEmbeddings`, `IsMoE`, `NumExperts`, `NumExpertsPerTok`, `MoEIntermediateSize`, `HasVisionTower`, `HasAudioTower`, `HasMTPDraft`, `HasNGramTable`, `EstimatedTotalParams`, `EstimatedActiveParams`, `EstimatedDenseBytesBF16`, `EstimatedExpertBytesBF16`.
- `internal/radconvert/planner.go` (new) — canonical `TargetSpec`, `LayerRange`, `RecipeFit`, `FitPlan`, `TargetPreset`, hardware preset builder (`TargetPresets(hw monitor.HardwareInfo) []TargetPreset`), deterministic VRAM/KV-cache/host-RAM estimator (`Plan(spec ModelSpec, img ImageInfo, target TargetSpec, customRecipes []StockRecipe) FitPlan`), architecture compatibility check against `img.Architectures`, recipe ranking for `balanced | quality | fast`, infeasible-target explainer (`MinViableTarget` computing the smallest `tp` or offload config that fits), and `PlanCalibLayerChunks(spec ModelSpec, availHostRAMMiB int64, override string) ([]LayerRange, int64)` for automatic `calib-layers: LO:HI` splitting.
- `internal/radconvert/configjson_test.go` (new) — tests with realistic `config.json` fixtures (dense model like Qwen3.8-27B, MoE model like Qwen4-35B-A3B / GLM-5.3-Flash, VLM with vision tower, model with MTP/n-gram table, and unsupported/malformed configs).
- `internal/radconvert/planner_test.go` (new) — tests verifying exact fit math on 1×/2×/4× 32 GB R9700 targets: fits-in-VRAM, fits-with-MoE-offload (with `HostPoolMiB`), not-possible verdict with `MinViableTarget`, custom recipe evaluation, KV-cache `bf16` vs `i8` context impact, architecture mismatch warnings, and `PlanCalibLayerChunks` splitting when host RAM is tight.

## Steps

1. Implement `FetchRawFile` on `*huggingface.Client` in `internal/huggingface/rawfile.go`, reusing `c.DownloadURL(repo, filename)` / `siteBase` and `c.ApplyAuth(req)`, capping response reads with `io.LimitReader`, and returning typed errors for 401/403 (gated repo needing HF token) and 404.
2. Implement `ParseConfigJSON(data []byte) (ModelSpec, error)` and `ReadLocalConfigJSON(checkpointDir string) (ModelSpec, error)` in `internal/radconvert/configjson.go`:
   - Handle both flat top-level configs and nested `text_config` + `vision_config` / `audio_config` VLM configs.
   - Compute exact parameter counts for embeddings, attention projections (Q/K/V/O, including GQA and MLA latent dims when present), dense MLP / shared experts, routed MoE experts, LM head (respecting `tie_word_embeddings`), vision/audio encoders, and MTP heads.
   - Support reading total checkpoint size from `model.safetensors.index.json` (when present) as a cross-check against calculated parameter counts.
3. Define canonical `TargetSpec` (`TP`, `VRAMPerGPUMiB`, `HostRAMBudgetMiB`, `TargetContextTokens`, `KVCacheDType` defaulting to `"i8"`, `AllowMoEOffload bool`, `Priority` in `{"balanced", "quality", "fast"}`) and `LayerRange` (`Start`, `End int`) in `internal/radconvert/planner.go`, and implement `TargetPresets(hw monitor.HardwareInfo) []TargetPreset`:
   - Inspect discrete AMD GPUs (ignoring integrated GPUs when discrete cards exist, matching `internal/api/radiance_settings.go`).
   - Emit power-of-two presets up to the detected GPU count (e.g., on 4× 32 GB R9700: `tp=1 (32 GB)`, `tp=2 (64 GB)`, `tp=4 (128 GB)`), plus total host RAM less Radiance's 8 GiB floor (`8192 MiB`).
4. Implement `Plan(spec ModelSpec, img ImageInfo, target TargetSpec, customRecipes []StockRecipe) FitPlan`:
   - Check architecture support against `img.Architectures` (producing `ArchSupported bool` and a clear warning if unsupported or unverified).
   - Evaluate every matching stock recipe in `img.Recipes` plus every entry in `customRecipes`:
     - Estimate quantized weight bytes (`DenseBytes` + `ExpertBytes` at the recipe's `EstBPW` plus embedding/vision/head precision floors), per-GPU weight share (`÷ TP`), activation/scratch + `160 MiB` Radiance GPU headroom (`defaultGPUHeadroomMiB`), and KV-cache bytes per GPU at `TargetContextTokens` for `target.KVCacheDType`.
     - Classify each `RecipeFit` as:
       - `fits_vram`: all weights + KV cache fit within `TP × (VRAMPerGPUMiB - headroom)` with positive headroom; compute `EstimatedMaxContextTokens`.
       - `fits_offload`: (MoE models when `AllowMoEOffload` is true) dense + attention + KV cache fit in VRAM, and remaining routed experts fit within `HostRAMBudgetMiB` (emitting recommended `HostPoolMiB` and an explicit PCIe speed trade-off note).
       - `not_possible`: neither fits; populate `Reason` with the exact VRAM/host-RAM shortfall in GiB.
   - Rank feasible recipes by `target.Priority` (`quality`: highest bpw + calibrated first; `fast`: RTN/data-free first; `balanced`: best quality/headroom trade-off with recommended calibration).
   - When zero recipes fit the target, compute `MinViableTarget` (testing `tp=1,2,4,8` and `AllowMoEOffload=true` against the lowest-bpw recipe) so the UI tells the user the smallest hardware target that *would* work.
5. Implement `PlanCalibLayerChunks(spec ModelSpec, availHostRAMMiB int64, override string) ([]LayerRange, int64)`:
   - Estimate per-layer Hessian Gram memory (`O(hidden² + intermediate²)` across attention + MLP/MoE projections) against a budget of 50% of available host RAM above the 8 GiB floor.
   - If all layers fit in one pass, return a single range `{Start: 0, End: spec.NumLayers}`. Otherwise split cleanly into contiguous `LO:HI` chunks.
   - If `override` is non-empty (from Advanced mode, e.g. `"0:16,16:32"` or `"chunk=8"`), parse, validate bounds against `spec.NumLayers`, and return those exact ranges.
6. Write comprehensive unit tests in `rawfile_test.go`, `configjson_test.go`, and `planner_test.go`.

## Build gate

- `go vet ./...`
- `go test -race ./internal/huggingface/... ./internal/radconvert/...`

## Test plan

- Dense 27B model on `tp=1` (32 GB R9700): `iq4r` and `iq6r` fit in VRAM with realistic context estimates; `bf16` (~54 GB) is marked `not_possible` on `tp=1` and `fits_vram` on `tp=2`.
- Large dense 400B model on `tp=1` (32 GB): every recipe marked `not_possible` with a clear reason and `MinViableTarget` pointing to `tp=4` or `tp=8`.
- Large MoE model (e.g., 100B+ total, small active) on `tp=1` (32 GB) with 64 GB host RAM: marked `not_possible` when `AllowMoEOffload=false`, and `fits_offload` with concrete `HostPoolMiB` when `AllowMoEOffload=true`.
- Passing a `customRecipes` slice evaluates the custom recipe alongside stock recipes and returns its `RecipeFit`.
- `PlanCalibLayerChunks` returns a single pass when host RAM is abundant, splits into `0:N`, `N:2N`, ... when host RAM is constrained, and rejects out-of-range manual overrides.
- `FetchRawFile` reads `config.json` with HF Bearer auth and returns actionable errors on 401/403/404.

## Commit

`feat(radconvert): add target TP/VRAM feasibility planner and HF config reader`

## Rollback

Revert the commit. `FetchRawFile` and `internal/radconvert/{configjson,planner}.go` are additive with no schema or UI mutations.
