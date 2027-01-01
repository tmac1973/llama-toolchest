package api

import (
	"fmt"
	"net/http"
	"path"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/tmac1973/llama-toolchest/internal/huggingface"
	"github.com/tmac1973/llama-toolchest/internal/radiance"
)

// The Radiance models card can search Hugging Face for repos tagged
// "radiance": the community's .rad conversions beside the curated models.
// Search results have files but no serve settings, so the user sets tp
// and the context when adding one to an instance.

// radianceHubTag is the tag Radiance model repos carry.
const radianceHubTag = "radiance"

// radianceSearchLimit is how many repos one search asks for. 546 repos
// carried the tag on 2027-01-01, so a search of all publishers without a
// name misses some, and the kind and tp filters, which run here, do not see
// those. A search of one publisher reads all of its repos.
const radianceSearchLimit = 500

// radianceAuthor is the publisher whose models the card shows first: the
// author of Radiance.
const radianceAuthor = "StillDeadcode"

// hubAuthorName is the form of a user or organisation name on the Hub.
var hubAuthorName = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]*$`)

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

// radianceTPTag is a repo tag that states a tensor-parallel size: "tp2".
var radianceTPTag = regexp.MustCompile(`^tp(\d+)$`)

// radianceTPName finds a tensor-parallel size in a file name, as in
// "qwen4-35b-iq4r-tp1.radiance.yaml" or "serve-tp2.yaml". "tp" must
// start the name or follow a separator, so "mtp" does not count.
var radianceTPName = regexp.MustCompile(`(?i)(?:^|[-_.])tp(\d+)(?:[-_.]|$)`)

// radianceRepoTPs reads the tensor-parallel sizes a repo states in its
// tags and file names, smallest first. Most repos state none: the Hub
// has no field for it, and model cards give it in prose.
func radianceRepoTPs(m huggingface.TaggedModel, curatedTPs []int) []int {
	var tps []int
	add := func(digits string) {
		if n, err := strconv.Atoi(digits); err == nil && n >= 1 && n <= 64 && !slices.Contains(tps, n) {
			tps = append(tps, n)
		}
	}
	for _, t := range m.Tags {
		if sub := radianceTPTag.FindStringSubmatch(strings.ToLower(t)); sub != nil {
			add(sub[1])
		}
	}
	for _, f := range m.Files {
		for _, sub := range radianceTPName.FindAllStringSubmatch(path.Base(f), -1) {
			add(sub[1])
		}
	}
	for _, n := range curatedTPs {
		add(strconv.Itoa(n))
	}
	slices.Sort(tps)
	return tps
}

// radianceKTQName finds a format of the radiance-ktq plugin set in a repo's
// name, as in "nemochonk-nano-95B-ktq" or "qwen4-exl3-4.0bpw".
var radianceKTQName = regexp.MustCompile(`(?i)(?:^|[-_.])(?:ktq|exl3)(?:[-_.]|$)`)

// radianceRepoPlugins names the plugin set that a repo's models need, going
// by its name without the owner; "" when that says nothing. The header of a
// file has the sure answer (handleRadianceModelNeeds).
func radianceRepoPlugins(repo string) string {
	if radianceKTQName.MatchString(path.Base(repo)) {
		return radiance.KTQName
	}
	return ""
}

// radianceSearchRow is one search result.
type radianceSearchRow struct {
	Repo         string    `json:"repo"`
	Kind         string    `json:"kind"`
	Downloads    int       `json:"downloads"`
	Likes        int       `json:"likes"`
	Gated        bool      `json:"gated"`
	LastModified time.Time `json:"last_modified"`
	// Curated is the ID of the curated model that downloads from this repo.
	Curated string `json:"curated,omitempty"`
	// TP are the tensor-parallel sizes the repo states (tags, file names,
	// curated models); empty when it states none.
	TP []int `json:"tp"`
	// Plugins is the plugin set that the repo's name points to.
	Plugins string `json:"plugins,omitempty"`
}

// TPLabel shows the stated tensor-parallel sizes, for the card.
func (r radianceSearchRow) TPLabel() string {
	if len(r.TP) == 0 {
		return ""
	}
	parts := make([]string, len(r.TP))
	for i, n := range r.TP {
		parts[i] = strconv.Itoa(n)
	}
	return "tp " + strings.Join(parts, ", ")
}

// Owner is who published the repo, "" for a repo without an owner.
func (r radianceSearchRow) Owner() string {
	owner, _, ok := strings.Cut(r.Repo, "/")
	if !ok {
		return ""
	}
	return owner
}

// AfterOwner is the rest of the repo's name, "/name".
func (r radianceSearchRow) AfterOwner() string {
	return strings.TrimPrefix(r.Repo, r.Owner())
}

// Updated is the day the repo last changed, for the card.
func (r radianceSearchRow) Updated() string {
	return hubDay(r.LastModified)
}

// FilesButton is the button of the i-th result.
func (r radianceSearchRow) FilesButton(i int) hubRowFiles {
	return hubRowFiles{Engine: "radiance", Index: i, Repo: r.Repo, Label: "Files",
		Tip: "List the files of this repo that Radiance loads.", ErrorLabel: "Files not listed"}
}

// radianceSearchRows narrows a search to a kind and to a stated
// tensor-parallel size (tp 0 keeps all), and marks curated model repos. A
// repo that states no size is left out when tp is set.
func radianceSearchRows(list []huggingface.TaggedModel, kind string, tp int) []radianceSearchRow {
	curatedIDs := map[string]string{}
	curatedTPs := map[string][]int{}
	for _, st := range radiance.CuratedModels() {
		if _, ok := curatedIDs[st.Repo]; !ok {
			curatedIDs[st.Repo] = st.ID
		}
		curatedTPs[st.Repo] = append(curatedTPs[st.Repo], st.Entry.TP)
	}
	tasks, narrow := radianceKinds[kind]
	rows := []radianceSearchRow{}
	for _, m := range list {
		if narrow && !slices.Contains(tasks, m.PipelineTag) {
			continue
		}
		tps := radianceRepoTPs(m, curatedTPs[m.ID])
		if tp > 0 && !slices.Contains(tps, tp) {
			continue
		}
		rows = append(rows, radianceSearchRow{
			Repo: m.ID, Kind: radianceKindLabel(m.PipelineTag), Downloads: m.Downloads, Likes: m.Likes,
			Gated: m.Gated, LastModified: m.LastModified,
			Curated: curatedIDs[m.ID],
			TP:      tps,
			Plugins: radianceRepoPlugins(m.ID),
		})
	}
	return rows
}

// handleRadianceModelSearch searches Hugging Face for Radiance model
// repos: ?q= narrows by name, author= to one publisher, kind= by task, tp=
// to repos that state that tensor-parallel size, sort= is downloads, likes
// or lastModified.
func (s *Server) handleRadianceModelSearch(w http.ResponseWriter, r *http.Request) {
	if !s.radianceModelsReady(w) {
		return
	}
	query := strings.TrimSpace(r.URL.Query().Get("q"))
	// The form sends an empty author for all publishers.
	author := strings.TrimSpace(r.URL.Query().Get("author"))
	if author != "" && !hubAuthorName.MatchString(author) {
		answerError(w, r, http.StatusBadRequest, fmt.Errorf("%q is not a Hugging Face user or organisation.", author))
		return
	}
	kind := r.URL.Query().Get("kind")
	tp, _ := strconv.Atoi(r.URL.Query().Get("tp"))
	list, err := s.hubTagSearch(r.Context(), huggingface.TagSearch{
		Tag: radianceHubTag, Query: query, Author: author, Sort: r.URL.Query().Get("sort"), Limit: radianceSearchLimit})
	if err != nil {
		answerError(w, r, http.StatusBadGateway, fmt.Errorf("Hugging Face could not be searched: %w", err))
		return
	}
	rows := radianceSearchRows(list, kind, tp)
	if !isHTMX(r) {
		respondJSON(w, rows)
		return
	}
	if _, ok := radianceKinds[kind]; !ok {
		kind = "" // it narrows nothing
	}
	respondHTML(w)
	s.renderPartial(w, "radiance_search_results", struct {
		Rows                []radianceSearchRow
		Query, Author, Kind string
		TP                  int
		// Full is set when the Hub has more repos than one search reads.
		Full  bool
		Limit int
	}{rows, query, author, kind, tp, len(list) >= radianceSearchLimit, radianceSearchLimit})
}
