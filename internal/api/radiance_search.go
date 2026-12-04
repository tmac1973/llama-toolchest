package api

import (
	"context"
	"net/http"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/tmac1973/llama-toolchest/internal/huggingface"
	"github.com/tmac1973/llama-toolchest/internal/radiance"
)

// The Radiance models card can search Hugging Face for repos tagged
// "radiance": the community's .rad conversions beside the starters.
// Search results have files but no serve settings, so the user sets tp
// and the context when adding one to an instance.

// radianceHubTag is the tag Radiance model repos carry.
const radianceHubTag = "radiance"

// radianceSearchLimit is how many repos one search asks for. About 230
// repos carried the tag on 2026-12-04, so one search reads them all and
// the kind filter, which runs here, sees every repo.
const radianceSearchLimit = 500

// radiance2Released is the day Radiance 2.0.0 came out. 2.x refuses some
// 1.x model files, and the Hub does not say which format a repo has, so
// a repo last changed before this day gets a note.
var radiance2Released = time.Date(2026, 11, 14, 0, 0, 0, 0, time.UTC)

// radianceSearchTTL is how long one search's results are kept, so
// opening the card again does not ask the Hub again.
const radianceSearchTTL = 5 * time.Minute

// radianceKinds are the kinds the search can narrow to, each with the
// Hugging Face tasks it covers.
var radianceKinds = map[string][]string{
	"chat":      {"text-generation", "image-text-to-text"},
	"image":     {"text-to-image", "image-to-image"},
	"video":     {"text-to-video", "image-to-video", "image-text-to-video"},
	"audio":     {"text-to-speech", "text-to-audio", "automatic-speech-recognition", "audio-to-audio"},
	"embedding": {"feature-extraction", "sentence-similarity"},
}

// radianceKindLabel names a Hugging Face task in plain words.
func radianceKindLabel(task string) string {
	switch task {
	case "text-generation":
		return "Chat"
	case "image-text-to-text":
		return "Chat, vision"
	case "text-to-image", "image-to-image":
		return "Image"
	case "text-to-video", "image-to-video", "image-text-to-video":
		return "Video"
	case "text-to-speech":
		return "Speech"
	case "automatic-speech-recognition":
		return "Speech to text"
	case "text-to-audio", "audio-to-audio":
		return "Audio"
	case "feature-extraction", "sentence-similarity":
		return "Embedding"
	case "translation":
		return "Translation"
	case "":
		return "Kind not stated"
	}
	return task
}

// radianceSearchRow is one search result.
type radianceSearchRow struct {
	Repo         string    `json:"repo"`
	Kind         string    `json:"kind"`
	Downloads    int       `json:"downloads"`
	Likes        int       `json:"likes"`
	Gated        bool      `json:"gated"`
	LastModified time.Time `json:"last_modified"`
	// OldFormat is true when the repo was last changed before Radiance 2.0.
	OldFormat bool `json:"old_format"`
	// Starter is the ID of the starter that downloads from this repo.
	Starter string `json:"starter,omitempty"`
}

// Updated is the day the repo last changed, for the card.
func (r radianceSearchRow) Updated() string {
	if r.LastModified.IsZero() {
		return ""
	}
	return r.LastModified.Format("2006-01-02")
}

// radianceSearchCache keeps recent search results by query.
type radianceSearchCache struct {
	mu      sync.Mutex
	entries map[string]radianceSearchEntry
}

type radianceSearchEntry struct {
	list []huggingface.TaggedModel
	at   time.Time
}

// radianceHubSearch runs a tag search, from the cache when it is recent.
func (s *Server) radianceHubSearch(ctx context.Context, query, sort string) ([]huggingface.TaggedModel, error) {
	key := sort + "\x00" + query
	c := &s.radianceSearches
	c.mu.Lock()
	if e, ok := c.entries[key]; ok && time.Since(e.at) < radianceSearchTTL {
		c.mu.Unlock()
		return e.list, nil
	}
	c.mu.Unlock()
	search := s.hfClient.SearchTag
	if s.radianceSearchFake != nil {
		search = s.radianceSearchFake
	}
	list, err := search(ctx, radianceHubTag, query, sort, radianceSearchLimit)
	if err != nil {
		return nil, err
	}
	c.mu.Lock()
	if c.entries == nil {
		c.entries = map[string]radianceSearchEntry{}
	}
	c.entries[key] = radianceSearchEntry{list: list, at: time.Now()}
	c.mu.Unlock()
	return list, nil
}

// radianceSearchRows narrows a search to a kind and marks starter repos
// and repos older than Radiance 2.0.
func radianceSearchRows(list []huggingface.TaggedModel, kind string) []radianceSearchRow {
	starters := map[string]string{}
	for _, st := range radiance.Starters() {
		starters[st.Repo] = st.ID
	}
	tasks, narrow := radianceKinds[kind]
	rows := []radianceSearchRow{}
	for _, m := range list {
		if narrow && !slices.Contains(tasks, m.PipelineTag) {
			continue
		}
		rows = append(rows, radianceSearchRow{
			Repo: m.ID, Kind: radianceKindLabel(m.PipelineTag), Downloads: m.Downloads, Likes: m.Likes,
			Gated: m.Gated, LastModified: m.LastModified,
			OldFormat: !m.LastModified.IsZero() && m.LastModified.Before(radiance2Released),
			Starter:   starters[m.ID],
		})
	}
	return rows
}

// handleRadianceModelSearch searches Hugging Face for Radiance model
// repos: ?q= narrows by name, kind= by task, sort= is downloads, likes
// or lastModified.
func (s *Server) handleRadianceModelSearch(w http.ResponseWriter, r *http.Request) {
	if !s.radianceModelsReady(w) {
		return
	}
	query := strings.TrimSpace(r.URL.Query().Get("q"))
	sort := r.URL.Query().Get("sort")
	kind := r.URL.Query().Get("kind")
	list, err := s.radianceHubSearch(r.Context(), query, sort)
	if err != nil {
		msg := "Hugging Face could not be searched: " + err.Error()
		if isHTMX(r) {
			http.Error(w, msg, http.StatusBadGateway)
			return
		}
		respondJSONStatus(w, http.StatusBadGateway, map[string]string{"error": msg})
		return
	}
	rows := radianceSearchRows(list, kind)
	if !isHTMX(r) {
		respondJSON(w, rows)
		return
	}
	respondHTML(w)
	s.renderPartial(w, "radiance_search_results", struct {
		Rows  []radianceSearchRow
		Query string
		Full  bool
		Limit int
	}{rows, query, len(list) >= radianceSearchLimit, radianceSearchLimit})
}
