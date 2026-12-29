# Phase 15 — One model on several GPUs

**Depends on:** 02 (GPU lists in the shared code), 05 (prepare), 07 (API), 08 (dialog), 12 (field test on one GPU) · **Enables:** nothing that a later phase needs

## Goal

An instance can use two or more GPUs for one model, so a larger model fits. Strata splits the layers itself.

## Files touched

- `internal/strata/types.go`, `store.go`, `prepare.go`, `spec.go` and their tests.
- `internal/api/strata_instances.go`, `strata_save.go`, `strata_ui.go` and their tests.
- `web/templates/partials/strata_instances.html`, `web/static/strata-form.js`, `web/jstest/strata_form_test.js`.
- `docs/guides/strata.md`, `docs/api.md`, `web/apidocs/openapi.yaml`, `plan/strata/field-test.md`.

## Steps

1. `Validate` accepts 1 to 8 different GPUs. All of them must have the same flavor, because one image has the code for one make. With more than one GPU, `parallel` must be 1: Strata 0.2.44 ends at the start of Glimmer with more, and its prepare step does not say so.
2. **Main card.** Strata puts the last layers and the draft model on the last card of its list, and calls it Main. The instance stores its cards in this order: the other cards by index, then the Main card. The proposal is the card with the most VRAM, and the highest index when they are equal.
   **Numbers.** In the container of the server, the cards are numbered from 0 by their index on the host. For cards 1 and 2 with card 1 as Main, the run config gets `"gpu": [1, 0]`. Prepare gets `--gpus` with the host's indexes on Radeon and with the container's numbers on NVIDIA, as Phase 05 does for one card, and with Strata's default split (`auto`). Toolchest then writes the container's numbers into `gpu`.
3. **Strata decides if a model can be split.** For a model that runs on one GPU only, it says so and uses one card. The run config then has one number in `gpu`, and not the list. After the prepare, toolchest compares the number of cards. When it is lower, the save is refused: "Strata runs this model on one GPU only. Choose one GPU." Qwen4-35B-A3B UD-Q4_K_XL is such a model on Radeon with 0.2.44.
4. **The server's container** gets all chosen GPUs, by index: the CDI devices, or the IDs in `ROCR_VISIBLE_DEVICES`.
5. **Holds.** The instance holds each of its GPUs whole. A start is refused when one of them is held, and the message names the GPU and what holds it.
6. **Dialog.** The GPU field becomes a list with check boxes. With more than one card, there is a second field, "Main card", with the tooltip: "It holds the last layers and the draft model. Choose the fastest card." With more than one card, "Requests at the same time" is 1 and cannot be changed, and the dialog says: "Several GPUs make room for a larger model. One GPU is often faster when the model fits."
7. The row and the GPU map show the instance on each of its cards.
8. **Tests on machines**, with the user's agreement: Muse Glimmer UD-Q4_K_XL on both cards of asmodean, and on two A4000 of compute2, where it does not fit on one card. Record the speed next to one R9700.

## Build gate

- `go build ./... && go vet ./...`
- `go test ./internal/strata/`
- `make api-test`
- `make js-test`
- `make docs`

## Test plan

- Validation: two GPUs with two requests at the same time, no GPU, the same GPU two times, an A4000 with an R9700, and nine GPUs.
- The prepare command, the run config and the container specification for cards 1 and 2 of each make, with each one as the Main card.
- A run config with one number after a request for two cards: refused, and nothing is stored.
- A stored instance from before this phase loads unchanged.
- A start with one free and one held card is refused, and the free card stays free.
- A change from one card to two, and back, on a running instance.

## Commit

`feat(strata): run one model on several GPUs (#1046)`

## Rollback

First set each instance to one GPU, then revert. An older version refuses to start an instance with more than one GPU, and says so.
