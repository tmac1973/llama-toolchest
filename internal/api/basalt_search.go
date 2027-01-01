package api

import (
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/tmac1973/llama-toolchest/internal/basalt"
	"github.com/tmac1973/llama-toolchest/internal/huggingface"
)

// The Download Models page's Basalt tab searches Hugging Face for repos
// tagged "basalt".

// basaltHubTag is the tag that repos with Basalt packs carry.
const basaltHubTag = "basalt"

// basaltSearchLimit is how many repos one search asks for. More than 500
// carried the tag on 2026-12-26, so a name finds the others.
const basaltSearchLimit = 100

// basaltSearchRow is one search result.
type basaltSearchRow struct {
	Repo string `json:"repo"`
	// License is as the repo states it, "" when it states none. "other" is
	// a license of its own.
	License      string    `json:"license,omitempty"`
	Downloads    int       `json:"downloads"`
	Likes        int       `json:"likes"`
	Gated        bool      `json:"gated"`
	LastModified time.Time `json:"last_modified"`
	// Packs is how many packs the repo has.
	Packs int `json:"packs"`
	// Tested is set when a curated pack is from this repo.
	Tested bool `json:"tested"`
}

// Updated is the day the repo last changed, for the card.
func (r basaltSearchRow) Updated() string {
	return hubDay(r.LastModified)
}

// FilesButton is the button of the i-th result.
func (r basaltSearchRow) FilesButton(i int) hubRowFiles {
	return hubRowFiles{Engine: "basalt", Index: i, Repo: r.Repo, Label: "Models",
		Tip: "List the models of this repo, with their sizes.", ErrorLabel: "Models not listed"}
}

// basaltSearchRows makes the rows of a search. A repo with the tag but
// without a pack is left out: some publishers tag the source of a pack too.
func basaltSearchRows(list []huggingface.TaggedModel) []basaltSearchRow {
	rows := []basaltSearchRow{}
	for _, m := range list {
		packs := basalt.Packs(slices.DeleteFunc(slices.Clone(m.Files), func(f string) bool { return !strings.HasSuffix(f, basalt.FileSuffix) }))
		if len(packs) == 0 {
			continue
		}
		row := basaltSearchRow{Repo: m.ID, Downloads: m.Downloads, Likes: m.Likes, Gated: m.Gated, LastModified: m.LastModified, Packs: len(packs),
			Tested: slices.ContainsFunc(basalt.CuratedModels(), func(c basalt.Curated) bool { return c.Repo == m.ID })}
		for _, tag := range m.Tags {
			if license, ok := strings.CutPrefix(tag, "license:"); ok {
				row.License = license
			}
		}
		rows = append(rows, row)
	}
	return rows
}

// handleBasaltModelSearch searches Hugging Face for repos with Basalt
// packs: ?q= narrows by name, sort= is downloads, likes or lastModified.
func (s *Server) handleBasaltModelSearch(w http.ResponseWriter, r *http.Request) {
	if !s.basaltAPIReady(w, r) {
		return
	}
	query := strings.TrimSpace(r.URL.Query().Get("q"))
	list, err := s.hubTagSearch(r.Context(), huggingface.TagSearch{
		Tag: basaltHubTag, Query: query, Sort: r.URL.Query().Get("sort"), Limit: basaltSearchLimit})
	if err != nil {
		answerError(w, r, http.StatusBadGateway, err)
		return
	}
	rows := basaltSearchRows(list)
	if !isHTMX(r) {
		respondJSON(w, rows)
		return
	}
	respondHTML(w)
	s.renderPartial(w, "basalt_search_results", struct {
		Rows  []basaltSearchRow
		Query string
		// Full is set when the Hub has more repos than one search reads.
		Full  bool
		Limit int
	}{rows, query, len(list) >= basaltSearchLimit, basaltSearchLimit})
}
