# Built-in corpora

Texts for the Radiance converter. `internal/radconvert/corpus.go` embeds the `.jsonl` files.
Each line is `{"prompt": <text>, "source": <kind>}`; Radiance reads only `prompt`.

| File | Use |
|---|---|
| `general.jsonl` | The default for calibration. |
| `score.jsonl` | The default text for the KLD score. It must share nothing with `general.jsonl`. |
| `starter.jsonl` | A short text for a quick test. Saved calibrations name it, so do not change it. |

Origin and license: most documents were written for this purpose with an LLM. The ones
with a `source` of `project-docs/` or `project-code/` are excerpts of this repository at commit
f1f5fef4. Everything is under the repository's license, AGPL-3.0. No text comes from a public
dataset or a book, and there is no personal data: people and companies are invented.

When you change `general.jsonl` or `score.jsonl`:

- Keep each document at 8,192 bytes or less, so that it fits in the 8,192 tokens of a pass with
  any tokenizer.
- Keep the mix of kinds, and at least 65,536 tokens in `general.jsonl`.
- Do not use the same text, also not the same excerpt of the docs, in both files.
- KLD scores on a changed `score.jsonl` cannot be compared with earlier ones.

`go test ./internal/radconvert -run Corpor` checks the first three.
