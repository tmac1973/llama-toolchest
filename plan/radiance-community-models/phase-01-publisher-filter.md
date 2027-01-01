# Phase 01 — Publisher filter

**Depends on:** nothing · **Enables:** Phase 03, which needs a good first view before the curated list goes

## Goal

The search on the Radiance models card opens with StillDeadcode's models, newest first. A list beside the other filters switches to all publishers, and a click on a publisher's name in the results shows only that publisher. The note "It may not load", which was wrong for every file that could be checked, goes. A repo's file list instead says when a file has a format that Radiance 2 does not read, from the file's header.

## Files touched

- `internal/huggingface/tagsearch.go` — `SearchTag` takes a struct, with the author.
- `internal/api/repo_files.go` — `hubTagSearch` and its cache key.
- `internal/api/radiance_search.go` — the `author` parameter; the date rule goes.
- `internal/api/basalt_search.go`, `internal/api/strata_search.go`, `internal/api/radconvert.go` — the new call.
- `internal/radiance/radfile.go` — an error that has the version of the header.
- `internal/api/radiance_needs.go` — the format note.
- `web/templates/partials/radiance_models.html` — the filter, the publisher button, the empty result.
- `web/templates/models_browse.html` — the script for the publisher button.
- `internal/huggingface/tagsearch_test.go`, `internal/api/radiance_search_test.go`, `internal/api/basalt_search_test.go`, `internal/api/strata_search_test.go`, `internal/api/radiance_needs_test.go`, `internal/radiance/radfile_test.go`, `web/jstest/radiance_search_test.js` (new) — tests.
- `docs/guides/radiance.md` — "Radiance models" and its API table.

## Steps

1. **The search takes a struct.** In `internal/huggingface`:

   ```go
   type TagSearch struct {
       Tag, Query, Author, Sort string
       Limit                    int
   }
   func (c *Client) SearchTag(ctx context.Context, s TagSearch) ([]TaggedModel, error)
   ```

   `Author` goes to the Hub as `author=`, only when it is set. The other parameters stay as they are. `hubTagSearch(ctx, huggingface.TagSearch)` has all four strings in its cache key. The callers for Basalt, Strata and Convert pass the same values as before, without an author. `tagSearchFake` gets the struct.
2. **The route.** `GET /api/radiance/models/search` takes `author=`. It must match `^[A-Za-z0-9][A-Za-z0-9._-]*$`; anything else answers 400 with "… is not a Hugging Face user or organisation." Without the parameter, or with an empty one as the form sends it for **All publishers**, the route searches all publishers. So API clients get what they get today.
3. **The filter.** A `<select name="author" id="radiance-search-author" aria-label="Publisher">` comes first in the row of filters, with the tooltip "Show only the models of this publisher. StillDeadcode is the author of Radiance, and their models run on the stock image in most cases." Its options:
   - value `StillDeadcode`, text "StillDeadcode (author of Radiance)", selected;
   - value empty, text "All publishers".

   The form's `hx-trigger` also names it. The first load of the results asks for `?sort=lastModified&author=StillDeadcode`. The name of the publisher is one Go constant, `radianceAuthor`, in `radiance_search.go`, and the template gets it as data.
4. **Click a publisher.** A result shows its repo as two parts: the owner as a plain-text button (`class="link-button"`, or the class the page already has for such a button), then `/name` as the link to Hugging Face. The button's tooltip is "Show only the models of this publisher." It empties the name field and calls `radiancePublisher(owner)` in the script of `models_browse.html`, which adds an option for the owner if there is none, selects it, and sends the select's `change` event. The kind, tp and order stay. With that publisher already selected, the owner is plain text.
5. **Messages.**
   - No result with a publisher set: "No repos of StillDeadcode match “…”." and a button **Search all publishers**, which selects the empty option through `radiancePublisher('')`. The name that the user typed stays, so the same search runs over all publishers. The parts about the name and the tp stay as they are.
   - More matches than one search reads: "Hugging Face has more matches than one search reads (500). Type a name, or choose a publisher, to narrow the search."
   - The comment at `radianceSearchLimit` gives the count of 2027-01-01: 546 repos.
6. **The date note goes.** Delete `radiance2Released`, `radianceSearchRow.OldFormat` (`old_format`) and its line in the template. The field leaves the API's answer and the docs. It said nothing true that a client could use.
7. **The format note.** `ReadRadNeed` returns `*RadVersionError{Version uint32}` for a file with the right magic and another version than `radVersion`. Its `Unwrap` gives `ErrRadHeader`, so today's callers see no change. `radianceNeedView` gets `FormatVersion int` (`json:"format_version,omitempty"`), set only for such a file. `Label` then says "format 1: Radiance 2 does not load it", with the tooltip "The header of this file has format version 1. Radiance 2 reads only version 2. Look for a newer file of this model." An answer with a version error is kept in the cache by the file's SHA-256, like a good one.
8. **Docs.** In "Radiance models", **Community models** becomes the description of the search: it opens with StillDeadcode, how to see all publishers, and what a click on a name does. The list of labels gets the format label. The API table gets `author` and `format_version`, and loses `old_format`. The curated list is still there in this phase, so its bullet stays.

## Build gate

`gofmt -l .` prints nothing; `go vet ./...`; `go test ./internal/huggingface/ ./internal/radiance/`; `make api-test`; `make js-test`; `make docs`.

## Test plan

- `SearchTag` sends `author` only when it is set.
- Two searches that differ only in the author do not share a cache entry.
- The route: an author, an empty one, none, and `../x` (400).
- The catalog page has StillDeadcode selected, and its first request names it.
- The results: the owner's button, plain text for the selected publisher, and the empty result with its button.
- A repo last changed in 2025 has no note.
- `ReadRadNeed` on a header with version 1: the error has the version, and `errors.Is(err, ErrRadHeader)` is true. The needs route then gives the label and `format_version`.
- JavaScript: `radiancePublisher` adds an option once, keeps the other filters, and sends one `change` event. A click on a publisher empties the name; **Search all publishers** keeps it.
- By hand, with a preview of the page: the row of filters on a 375 px screen.

## Commit

`feat(radiance): filter the model search by publisher (#1110)`

## Rollback

Revert the commit. Nothing is stored. A client that reads `old_format` finds the field again.
