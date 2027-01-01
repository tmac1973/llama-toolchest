package api

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/tmac1973/llama-toolchest/internal/huggingface"
	"github.com/tmac1973/llama-toolchest/internal/managed"
	"github.com/tmac1973/llama-toolchest/internal/strata"
)

// The Download Models page's Strata tab searches Hugging Face for community
// builds (#1046). Most of them cannot run: Strata starts only the builds that
// it knows, and fine-tunes with exactly their layout. So the installed Strata
// says what a repo has before the download, by the names and sizes of its
// files, and looks at the files themselves after it.

// strataHubTag is the tag of repos with builds for Strata. Not all have it.
const strataHubTag = "strata"

// strataSearchLimit is how many repos one search asks for.
const strataSearchLimit = 200

// strataPreviewWait is how long the list of a repo waits for Strata.
const strataPreviewWait = 20 * time.Second

// strataSearchRow is one search result.
type strataSearchRow struct {
	Repo string `json:"repo"`
	// License is as the repo states it, "" when it states none. "other" is
	// a license of its own.
	License      string    `json:"license,omitempty"`
	Downloads    int       `json:"downloads"`
	Likes        int       `json:"likes"`
	Gated        bool      `json:"gated"`
	LastModified time.Time `json:"last_modified"`
	// Tested is set when a tested build has files of this repo.
	Tested bool `json:"tested"`
	// Typed is set for a repo that the user named and the search did not
	// find. Nothing else is known about it.
	Typed bool `json:"-"`
}

// Updated is the day the repo last changed, for the card.
func (r strataSearchRow) Updated() string { return hubDay(r.LastModified) }

// FilesButton is the button of the i-th result.
func (r strataSearchRow) FilesButton(i int) hubRowFiles {
	return hubRowFiles{Engine: "strata", Index: i, Repo: r.Repo, Label: "Models",
		Tip: "List the models of this repo. Strata says which of them it knows.", ErrorLabel: "Models not listed"}
}

// strataSearchRows makes the rows of a search for query. A query that is the
// full name of a repo gives a row for it in any case.
func strataSearchRows(list []huggingface.TaggedModel, query string) []strataSearchRow {
	rows := []strataSearchRow{}
	for _, m := range list {
		row := strataSearchRow{Repo: m.ID, Downloads: m.Downloads, Likes: m.Likes, Gated: m.Gated, LastModified: m.LastModified, Tested: strataTestedRepo(m.ID)}
		for _, tag := range m.Tags {
			if license, ok := strings.CutPrefix(tag, "license:"); ok {
				row.License = license
			}
		}
		rows = append(rows, row)
	}
	if validHubRepo(query) && !slices.ContainsFunc(rows, func(r strataSearchRow) bool { return strings.EqualFold(r.Repo, query) }) {
		rows = slices.Insert(rows, 0, strataSearchRow{Repo: query, Tested: strataTestedRepo(query), Typed: true})
	}
	return rows
}

func strataTestedRepo(repo string) bool {
	return slices.ContainsFunc(strata.CuratedBuilds(), func(c strata.Curated) bool { return c.Files[0].Repo == repo })
}

// handleStrataModelSearch searches Hugging Face for repos tagged strata: ?q=
// narrows by name or names one repo, sort= is downloads, likes or
// lastModified.
func (s *Server) handleStrataModelSearch(w http.ResponseWriter, r *http.Request) {
	if !s.strataEngine.apiReady(w, r) {
		return
	}
	query := strings.TrimPrefix(strings.TrimSpace(r.URL.Query().Get("q")), "https://huggingface.co/")
	query = strings.TrimSuffix(query, "/")
	list, err := s.hubTagSearch(r.Context(), huggingface.TagSearch{
		Tag: strataHubTag, Query: query, Sort: r.URL.Query().Get("sort"), Limit: strataSearchLimit})
	if err != nil {
		answerError(w, r, http.StatusBadGateway, err)
		return
	}
	rows := strataSearchRows(list, query)
	if !isHTMX(r) {
		respondJSON(w, rows)
		return
	}
	respondHTML(w)
	s.renderPartial(w, "strata_search_results", struct {
		Rows  []strataSearchRow
		Query string
		// Full is set when the Hub has more repos than one search reads.
		Full  bool
		Limit int
	}{rows, query, len(list) >= strataSearchLimit, strataSearchLimit})
}

// --- the models of a repo ---

// strataRepoView is the list of the models of a repo.
type strataRepoView struct {
	Repo   string
	Models []strataRepoModel
	// Checked is set when Strata was asked about the files, and Unchecked
	// says why it was not.
	Checked   bool
	Unchecked string
}

// strataRepoModel is a model of a repo on the page.
type strataRepoModel struct {
	strata.RepoModel
	// Checked is from strataRepoView.
	Checked bool
	Choice  strataRepoChoice
}

// Needs are the files that Strata cannot start the model without, and that
// are not among its files. They can be a part of another model of the repo.
func (m strataRepoModel) Needs() (out []strata.MissingFile) {
	if m.Build == nil {
		return nil
	}
	for _, f := range m.Build.Missing {
		if !f.Optional {
			out = append(out, f)
		}
	}
	return out
}

// Kind says what a companion file is for.
func (m strataRepoModel) Kind(role string) string {
	switch role {
	case strata.RoleTable:
		return "Embeddings table"
	case strata.RoleDraft:
		return "Draft model"
	}
	return "Image input"
}

// KindTip explains Kind.
func (m strataRepoModel) KindTip(role string) string {
	switch role {
	case strata.RoleTable:
		return "Some models need this file. Strata cannot start them without it."
	case strata.RoleDraft:
		return "A small model that guesses the next tokens. Strata writes faster with it."
	}
	return "The model can read images with this file."
}

// strataRepoOf reads ?repo= and lists its files at its newest commit. ok is
// false when it answered with an error.
func (s *Server) strataRepoOf(w http.ResponseWriter, r *http.Request) (repo string, files []strata.File, ok bool) {
	repo = r.URL.Query().Get("repo")
	if !validHubRepo(repo) {
		answerError(w, r, http.StatusBadRequest, fmt.Errorf("%q is not a Hugging Face repo (Owner/name)", repo))
		return "", nil, false
	}
	list, err := s.repoFiles(r.Context(), repo, "main")
	if err != nil {
		answerError(w, r, http.StatusBadGateway, err)
		return "", nil, false
	}
	for _, f := range list {
		files = append(files, strata.File{Path: f.Path, Size: f.Size})
	}
	return repo, files, true
}

// strataPreview asks the installed Strata what the files of a repo are. why
// is the reason when there is no answer: the list works without one.
func (s *Server) strataPreview(ctx context.Context, repo string, files []strata.File) (found []strata.Found, why string) {
	groups := strata.RepoGroups(files)
	if len(groups) == 0 {
		return []strata.Found{}, ""
	}
	ctx, cancel := context.WithTimeout(ctx, strataPreviewWait)
	defer cancel()
	image, err := strata.InstalledImage(ctx, s.engine, s.gpuReadings())
	if err == nil && image == "" {
		return nil, "Strata is not on this machine yet, so it cannot say which of these models it knows. Get it on the Strata tab of the Server page."
	}
	key := fmt.Sprint(image, groups)
	if found, ok := s.strataPreviews.Get(key, hfRepoCacheTTL); ok {
		return found, ""
	}
	if err == nil {
		var place managed.Place
		if place, err = s.strataEngine.placement(ctx); err == nil {
			found, err = s.strataLibrary.scanner.Preview(ctx, s.engine, place, image, groups)
		}
	}
	switch {
	case errors.Is(err, context.DeadlineExceeded):
		return nil, "Strata looks at other files now, so it did not check these models. Open the list again later."
	case err != nil:
		slog.Warn("Strata could not check the files of a repo", "repo", repo, "error", err)
		return nil, "Strata could not check these models: " + err.Error()
	}
	s.strataPreviews.Set(key, found)
	return found, ""
}

// handleStrataRepo lists the models of a repo (?repo=Owner/name), with what
// Strata says of each.
func (s *Server) handleStrataRepo(w http.ResponseWriter, r *http.Request) {
	if !s.strataEngine.apiReady(w, r) {
		return
	}
	repo, files, ok := s.strataRepoOf(w, r)
	if !ok {
		return
	}
	found, why := s.strataPreview(r.Context(), repo, files)
	v := strataRepoView{Repo: repo, Checked: found != nil, Unchecked: why}
	have := s.strataHave()
	for _, m := range strata.RepoModels(files, found) {
		choice := strataRepoChoice{Repo: repo, Model: m.Path}
		for _, c := range m.Companions {
			if c.Use {
				choice.With = append(choice.With, c.Path)
			}
		}
		s.fillStrataChoice(&choice, m, have)
		v.Models = append(v.Models, strataRepoModel{RepoModel: m, Checked: v.Checked, Choice: choice})
	}
	if isHTMX(r) {
		respondHTML(w)
		s.renderPartial(w, "strata_repo", v)
		return
	}
	respondJSON(w, v.JSON())
}

// strataRepoJSON is a repo in the API.
type strataRepoJSON struct {
	Repo string `json:"repo"`
	// Checked is false when Strata was not asked, and Note says why.
	Checked bool                  `json:"checked"`
	Note    string                `json:"note,omitempty"`
	Models  []strataRepoModelJSON `json:"models"`
}

type strataRepoModelJSON struct {
	// Files are what a download of the model needs: its own files, and the
	// companion files with "use". State is of these files.
	Files     []string `json:"files"`
	SizeBytes int64    `json:"size_bytes"`
	State     string   `json:"state"`
	// Known is the build that Strata takes the model for, null when it does
	// not know it, or was not asked. Missing are files that it needs and that
	// are not here.
	Known      *strataKnownJSON      `json:"known"`
	Missing    []string              `json:"missing"`
	Companions []strataCompanionJSON `json:"companions"`
}

type strataKnownJSON struct {
	Family string `json:"family"`
	Build  string `json:"build"`
	Custom bool   `json:"custom"`
}

type strataCompanionJSON struct {
	Path      string `json:"path"`
	Role      string `json:"role"`
	SizeBytes int64  `json:"size_bytes"`
	Use       bool   `json:"use"`
}

func (v strataRepoView) JSON() strataRepoJSON {
	out := strataRepoJSON{Repo: v.Repo, Checked: v.Checked, Note: v.Unchecked, Models: []strataRepoModelJSON{}}
	for _, m := range v.Models {
		j := strataRepoModelJSON{Files: m.Choice.Get.Target.Files, SizeBytes: m.Size(), State: m.Choice.Get.State, Missing: []string{}, Companions: []strataCompanionJSON{}}
		if b := m.Build; b != nil {
			j.Known = &strataKnownJSON{Family: b.Family, Build: b.Build, Custom: b.Custom}
		}
		for _, f := range m.Needs() {
			j.Missing = append(j.Missing, f.Name)
		}
		for _, c := range m.Companions {
			j.Companions = append(j.Companions, strataCompanionJSON{Path: c.Path, Role: c.Role, SizeBytes: c.Size, Use: c.Use})
		}
		out.Models = append(out.Models, j)
	}
	return out
}

// --- the chosen files ---

// strataRepoChoice is a model of a repo with the companion files that the
// user wants: its download, and then what Strata says of the files.
type strataRepoChoice struct {
	Repo, Model string
	With        []string
	Get         strataDownloadView
	// Check is set once all files are on this machine.
	Check *strataCheck
}

// URL is where the page asks for the state again.
func (c strataRepoChoice) URL() string {
	return "/api/strata/models/choice?" + url.Values{"repo": {c.Repo}, "model": {c.Model}, "with": c.With}.Encode()
}

// strataCheck is what Strata says of files on this machine. One field is set,
// apart from Path.
type strataCheck struct {
	// Looking is set while Strata looks at the files.
	Looking bool
	// Image is set while no image of Strata is here.
	Image *strataImageJSON
	// Error is why Strata could not look, and Refused why it cannot start
	// the model.
	Error, Refused string
	// Build is one that Strata can start, or that needs more files, which
	// are in Needs.
	Build *strata.Build
	Needs []strataMissing
	// Path is the model's file below the models folder, and Delete is the
	// download of it, "" for a file of the llama.cpp library.
	Path, Delete string
}

// AddURL opens the dialog on the Server page with the model.
func (c strataCheck) AddURL() string {
	return "/server?" + url.Values{"strata_file": {c.Path}}.Encode() + "#strata"
}

// fillStrataChoice works out the state of the choice. m is its model, and
// have is strataHave.
func (s *Server) fillStrataChoice(c *strataRepoChoice, m strata.RepoModel, have []strata.File) {
	t := strataTarget{Repo: c.Repo, Files: append([]string{m.Path}, c.With...)}
	for _, f := range m.Tokenizer {
		t.Files = append(t.Files, f.Path)
	}
	if c.Get = s.strataDownloadView(t, have); c.Get.State == downloadDone {
		c.Check = s.strataCheckOf(c.Repo, m, have)
	}
}

// strataCheckOf is what Strata says of a model of a repo that is on this
// machine.
func (s *Server) strataCheckOf(repo string, m strata.RepoModel, have []strata.File) *strataCheck {
	cfg := s.cfgCopy()
	c := &strataCheck{Path: strata.HubPath(repo, m.Path)}
	c.Delete = c.Path
	if !slices.ContainsFunc(have, func(f strata.File) bool { return f.Path == c.Path }) {
		c.Path, c.Delete = strata.LibraryPath(repo, m.Path), ""
	}
	lib, err := s.strataLibrary.json()
	if !lib.Scanning && !errors.Is(err, errNoStrataImage) {
		info, statErr := os.Stat(filepath.Join(cfg.ModelsPath(), filepath.FromSlash(c.Path)))
		// The clock of file times can be a little late. A time in the future
		// would ask for scans without end.
		newer := statErr == nil && info.ModTime().Before(time.Now()) && info.ModTime().Add(time.Second).After(*cmp.Or(lib.ScannedAt, &time.Time{}))
		if lib.ScannedAt == nil || newer {
			s.scanStrataLibrary() // the last scan may not have seen the file
			lib.Scanning = true
		}
	}
	b, found := s.strataBuildAt(c.Path)
	switch {
	case lib.Scanning:
		c.Looking = true
	case errors.Is(err, errNoStrataImage):
		image, err := s.strataImageStatus(context.Background())
		switch {
		case err != nil:
			c.Error = err.Error()
		case image.Installed != "" && !image.Pulling:
			s.scanStrataLibrary() // the image came another way
			c.Looking = true
		default:
			c.Image = &image
		}
	case err != nil:
		c.Error = err.Error()
	case found && (b.CanStart || needsFiles(b)):
		c.Build, c.Needs = &b, s.strataNeeds(b)
	default:
		c.Refused = "Strata found no model in these files."
		if found {
			c.Refused = cmp.Or(b.Reason, "Strata does not say why.")
		}
		for _, u := range lib.Unknown {
			if u.Path == c.Path {
				c.Refused = u.Reason
			}
		}
	}
	return c
}

// strataBuildAt is the build of the library whose model is a file below the
// models folder. One that Strata can start comes first.
func (s *Server) strataBuildAt(file string) (b strata.Build, ok bool) {
	lib, _ := s.strataLibrary.json()
	for _, o := range lib.Builds {
		if len(o.Files) > 0 && o.Files[0].Path == file && (!ok || o.CanStart && !b.CanStart) {
			b, ok = o, true
		}
	}
	return b, ok
}

// handleStrataModelChoice is the state of a model of a repo with some of its
// companion files (?repo=&model=&with=), for the page.
func (s *Server) handleStrataModelChoice(w http.ResponseWriter, r *http.Request) {
	if isHTMX(r) && !s.strataEngine.enabled() {
		// Switched off while the page polls: the state goes, with its poll.
		respondHTML(w)
		return
	}
	if !s.strataEngine.apiReady(w, r) {
		return
	}
	repo, files, ok := s.strataRepoOf(w, r)
	if !ok {
		return
	}
	c := strataRepoChoice{Repo: repo, Model: r.URL.Query().Get("model"), With: r.URL.Query()["with"]}
	list := strata.RepoModels(files, nil)
	i := slices.IndexFunc(list, func(m strata.RepoModel) bool { return m.Path == c.Model })
	if i < 0 {
		answerError(w, r, http.StatusNotFound, fmt.Errorf("%s has no model %q", c.Repo, c.Model))
		return
	}
	for _, f := range c.With {
		if !slices.ContainsFunc(list[i].Companions, func(o strata.Companion) bool { return o.Path == f }) {
			answerError(w, r, http.StatusBadRequest, fmt.Errorf("%q does not go with %s", f, c.Model))
			return
		}
	}
	s.fillStrataChoice(&c, list[i], s.strataHave())
	respondHTML(w)
	s.renderPartial(w, "strata_choice", c)
}
