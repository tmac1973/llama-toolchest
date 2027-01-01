# Phase 04 — Remove the Convert list

**Depends on:** Phase 01 (both change `internal/api/radconvert.go`) · **Enables:** nothing; only the field test comes after it

## Goal

**Browse compatible models** in Radiance Convert no longer shows toolchest's own list of 10 source models. It shows the models that the recipes of the chosen Radiance image name, and the search of Hugging Face. The recipe that toolchest has tested for each of the 10 models stays as a small table, so the wizard recommends the same recipe as before.

## Files touched

- `internal/radconvert/discover.go` — the list goes; the browse function gets a new name.
- `internal/radconvert/recipes_tested.go` (new) — the table of models and tested recipes.
- `internal/radconvert/planner.go` — the new name of the lookup.
- `internal/api/radconvert.go` — the answer's field.
- `web/static/radiance-convert.js`, `web/templates/partials/convert_wizard.html` — the list and its filters.
- `internal/radconvert/discover_test.go`, `recommend_test.go`, `internal/api/radconvert_test.go`, `web/jstest/radiance_convert_test.js` — tests.
- `docs/guides/radiance-convert.md` — the step "Source & Image" and the API table.

## Steps

1. **The table.** `testedRecipes` is a `map[string]string` from the repo to the recipe's name, with the 10 pairs that `curatedSeeds` has today. `testedRecipe(repo)` replaces `curatedRecipe`, with the same rules for the name (`repoKey`, upper and lower case the same). Its comment says: these are recipes that `rad-convert --plan-only` accepts for the published checkpoint. A pair is added when a conversion was tested and the planner would pick another recipe. A new model needs no entry.
2. **The planner** calls `testedRecipe`. Nothing else in it changes.
3. **The browse list.** `curatedSeeds` and `curatedSeed` go. `imageHasArchToken` stays, because the labels of the Hugging Face search use it. `CuratedCompatibleModels` becomes `RecipeModels(img, query)` and keeps only its second part: the repos that the image's recipes name. `SuggestedRecipe` is the tested recipe of the repo when the image has it, else the recipe that names the repo; `NeedsCalib` comes from the same recipe. `DiscoverModel` loses `ParamsLabel` and `MinTP`, which only the list filled. `Source` is `image_recipe` or `huggingface`.
4. **The answer.** `GET /api/radiance/convert/discover` has `recipe_models` in place of `curated`. The page is its only known user, and the docs say so in the change.
5. **The page.** `renderDiscoverList` reads `recipe_models`, and loses the badges for size and tp. The filter buttons **1× GPU** and **2+ GPUs** go, because nothing states a tp for a source model. **All**, **Fast (RTN)** and **Calibrated (GPTQ)** stay. With an image whose recipes name no repo and without a search, the list says: "The recipes of this image name no models. Search Hugging Face above."
6. **Docs.** "Source & Image" and the API table say where the models come from.

## Build gate

`gofmt -l .` prints nothing; `go vet ./...`; `go test ./internal/radconvert/`; `make api-test`; `make js-test`; `make docs`.

## Test plan

- For each of the 10 repos, a plan with an image that has the recipe puts the tested one first. This test is written before the change, against `curatedRecipe`, and passes after it without an edit but for the name. `Qwen/Qwen3.5-9B` gives `matilda-quokka-1-40b-iq8r.recipe`.
- `RecipeModels` on a sample image: a repo that two recipes name shows once; a search narrows; recipes for images and video, and recipes that need a prepared checkpoint, give none.
- `gpt-oss` is still not in the list (`recommend_test.go`).
- JavaScript: the list with recipe models and search results together, no double entry, the three filters, and the text for an empty list.

## Commit

`refactor(convert): remove the hand-kept list of source models (#1110)`

## Rollback

Revert the commit. Nothing is stored.
