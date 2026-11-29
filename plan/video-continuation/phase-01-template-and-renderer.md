# Phase 01 — DGL template and renderer

**Depends on:** — · **Enables:** Phase 03

> **Changed while building (see overview, point 9):** the script does not join and does not load the source's video. Continue mode takes `tail_path` (a short AVI of the source's last `overlap_frames` frames, cut by toolchest), the source latent and the source's own frame count; both modes write the job's full clip (AVI with sound, `trim_audio = true`) and its latent, and return the clip's width, height and frames. Joining and the crossfade move to Phase 03 (Go). The text below is kept for the record.

## Goal

An embedded DGL template, `ltx-continue.dgl.tmpl`, and a Go renderer that fills it in for one job. The template has two modes:

- **keep** — a first clip: text to video, or a start image (LTX I2V, as sd-server's `video_ltx.dgl` does it). It saves the video (AVI) and the final packed latent (`.npy`).
- **continue** — loads the source job's latent (`tensor::load`) and the source's video so far (`video::load`), holds the last `overlap_frames` frames and the sound for the same time, samples the rest with the per-step hold, and saves three things: the joined video so far (AVI), the new part alone (AVI) and its own latent (`.npy`).

No toolchest code calls it yet. Golden files and tests pin its text.

## The script

Start from the working prototype (`walk4.dgl` in the #740 comment) and sd-server's `src/api/templates/video_ltx.dgl` (master-1142), and say both in the header, as `relayvsr.dgl.tmpl` does. Keep:

- `pack_av` / `unpack_audio` with the padding value for masks (1) and latents (0).
- Continue, video tail: encode the last `overlap_frames` frames of the source's **saved video** again (`video::load` of its AVI, which the job loads anyway for the join). MJPEG is lossy; the prototype encoded lossless decoded pixels and the held frames differed by 2.7/255. Phase 07 checks the AVI route stays close. Decoding the source latent again would be exact but costs a full decode; keep it as the fallback.
- Continue, sound tail: from the source latent (`tensor::load`), `audio_latents(n) = floor(n × 25 / fps)`.
- `split_step` with `fold` over `tensor::to_list(tensor::arange(0, steps))`; the final blend puts the exact held latents back.
- The 20 ms crossfade, and `video::join_windows` for the frames.
- The audio cut: the source's audio is cut to its own frame count before the join; B's audio from `floor(overlap × rate / fps)`.

Loader options must match what sd-server's own route uses for the set, so weights are shared where possible (Phase 05 checks): `family = "ltxav"` on all four loaders; the DiT `flash_attn_mode = "on"` when the set has `--diffusion-fa`; the text model `tensor_type_rules` from the set's `--tensor-type-rules`, and `backend = "cpu"` when the set has `--backend te=cpu`. The renderer reads these from the set's launch args, not from a copy.

Fixed for now (constants in the template, with a comment): `overlap_frames` default 25, steps/method/scheduler from the set (`--steps`, `--sampling-method`; scheduler `ltx2`), CFG 1 only (the distilled set). A set with CFG > 1 is refused by the renderer until a negative-prompt branch is added and tested.

## Files

- `internal/generation/dgl/ltx-continue.dgl.tmpl` — new.
- `internal/generation/continue.go` — new:
  - `type ContinueJob struct { Mode string; Prompt string; Width, Height, Frames, FPS int; Seed int64; StartImagePath, SourceLatentPath, SourceVideoPath string; Overlap int; OutputPath, SegmentPath, LatentPath string }` — paths relative to the instance folder (`input/…`, `output/…`), as `VUpscaleJob`.
  - `func RenderContinue(set ModelSet, job ContinueJob) (string, error)`.
  - `func ContinueRecipes` / `func SetCanContinue(set ModelSet) bool` — the recipe list (`ltx25-dev`) and the CFG 1 check.
  - `dglText(s string) (string, error)` — a prompt as a JSON string literal (DGL strings are JSON literals, `docs/dgl.md`). `dglString` stays for paths.
- `internal/generation/continue_test.go` — golden files for keep (text), keep (start image) and continue; refusals: unknown recipe, CFG 3, overlap not 1 + 8k, overlap ≥ frames, end image, paths with control characters; a prompt with quotes, backslashes and newlines round-trips through `encoding/json`.
- `internal/generation/testdata/dgl/ltx-continue-*.golden.dgl`.

## Checks

- `go test ./internal/generation/...`
- Run `sd-cli -M dgl --script <golden> --check` against master-1142 on asmodean for all three goldens (paths need not exist for `--check`). Record the result in the PR.

## Done when

Goldens pass, and the three rendered scripts pass `--check` on master-1142.
