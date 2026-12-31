package api

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"net/http"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"

	"github.com/tmac1973/llama-toolchest/internal/atomicfile"
	"github.com/tmac1973/llama-toolchest/internal/evaluate"
	"github.com/tmac1973/llama-toolchest/internal/huggingface"
	"github.com/tmac1973/llama-toolchest/internal/models"
	"github.com/tmac1973/llama-toolchest/internal/modelsource"
	"github.com/tmac1973/llama-toolchest/internal/strata"
)

// Downloads for Strata (#1046): the tested builds, and single files that a
// model on this machine needs. Strata itself downloads nothing. The files go
// to <models>/strata/<Owner>--<repo>/, which the LLM scan skips.

// strataTarget is what a download gets: a tested build by its ID, or files
// of a Hugging Face repo.
type strataTarget struct {
	Build string   `json:"build,omitempty"`
	Repo  string   `json:"repo,omitempty"`
	Files []string `json:"files,omitempty"`
}

// Key names the target.
func (t strataTarget) Key() string {
	if t.Build != "" {
		return t.Build
	}
	return t.Repo + ":" + strings.Join(t.Files, "\n")
}

func (t strataTarget) check() error {
	if t.Build != "" {
		if _, ok := strata.CuratedByID(t.Build); !ok || t.Repo != "" || len(t.Files) > 0 {
			return fmt.Errorf("%q is not one of the tested builds", t.Build)
		}
		return nil
	}
	if !validHubRepo(t.Repo) {
		return fmt.Errorf("%q is not a Hugging Face repo (Owner/name)", t.Repo)
	}
	if len(t.Files) == 0 {
		return errors.New("name a tested build, or the files of a repo")
	}
	for _, f := range t.Files {
		if !filepath.IsLocal(f) || path.Clean(f) != f || strings.Contains(f, `\`) || !strata.IsModelFile(f) {
			return fmt.Errorf("%q is not a model file of a repo", f)
		}
	}
	return nil
}

// values are the target as a form or a query has it.
func (t strataTarget) values() url.Values {
	if t.Build != "" {
		return url.Values{"build": {t.Build}}
	}
	return url.Values{"repo": {t.Repo}, "file": t.Files}
}

// strataTargetOf reads the target from a form or a query.
func strataTargetOf(v url.Values) strataTarget {
	return strataTarget{Build: v.Get("build"), Repo: v.Get("repo"), Files: v["file"]}
}

// strataDownload is a download started since toolchest started: the files
// that were not on the machine then, and the downloader's ID for each.
type strataDownload struct {
	Target strataTarget
	Files  []wantedFile
	IDs    []string
}

// strataModelsDir is where the downloads go.
func (s *Server) strataModelsDir() string {
	cfg := s.cfgCopy()
	return strata.ModelsDir(cfg.ModelsPath())
}

// strataHave are the files on this machine that a model can use.
func (s *Server) strataHave() []strata.File {
	cfg := s.cfgCopy()
	return strata.Have(cfg.ModelsPath(), s.registry)
}

// pinnedFile is a file of a tested build as a download.
func pinnedFile(f strata.HubFile) wantedFile {
	return wantedFile{Repo: f.Repo, Revision: f.Revision, RepoFile: modelsource.RepoFile{Path: f.Path, Size: f.Size, SHA256: f.SHA256}}
}

// strataTargetFiles are the files of a target, with each shard of a split
// GGUF. list gives the files of a repo that no tested build uses. A file
// that it does not have is refused.
func strataTargetFiles(t strataTarget, list func(repo string) ([]modelsource.RepoFile, error)) ([]wantedFile, error) {
	var out []wantedFile
	if c, ok := strata.CuratedByID(t.Build); ok {
		for _, f := range c.Files {
			out = append(out, pinnedFile(f))
		}
		return out, nil
	}
	for _, file := range t.Files {
		for _, name := range models.ExpandShards(file) {
			if slices.ContainsFunc(out, func(f wantedFile) bool { return f.Path == name }) {
				continue
			}
			if f, ok := strata.CuratedFile(t.Repo, name); ok {
				out = append(out, pinnedFile(f))
				continue
			}
			files, err := list(t.Repo)
			if err != nil {
				return nil, err
			}
			i := slices.IndexFunc(files, func(f modelsource.RepoFile) bool { return f.Path == name })
			if i < 0 {
				return nil, fmt.Errorf("%s has no file %s", t.Repo, name)
			}
			out = append(out, wantedFile{Repo: t.Repo, RepoFile: files[i]})
		}
	}
	return out, nil
}

// strataNeeded are those files that are not on the machine: not at their
// place, and not somewhere else with the same name and size. For a model of a
// repo that was not tested, another place is only the one of an ordinary
// download of that repo: a fine-tune often has the name and the size of the
// model that it was made from.
func strataNeeded(root string, files []wantedFile, have []strata.File) []wantedFile {
	sets := map[string][]strata.HubFile{}
	for _, f := range files {
		sets[f.id()] = append(sets[f.id()], strata.HubFile{Repo: f.Repo, Path: f.Path, Size: f.Size})
	}
	return slices.DeleteFunc(slices.Clone(files), func(f wantedFile) bool {
		has := strata.Has
		if f.Revision == "" && strata.KindOf(f.Path) == strata.RoleModel {
			has = strata.HasFrom
		}
		return repoFileInPlace(f.dest(root), f.Size) || has(have, sets[f.id()])
	})
}

// startStrataDownload starts the downloads of the files that a target still
// needs. One that is downloading already keeps its downloads.
func (s *Server) startStrataDownload(ctx context.Context, t strataTarget) error {
	if err := t.check(); err != nil {
		return err
	}
	have := s.strataHave()
	if s.strataDownloadView(t, have).State == downloadRunning {
		return nil
	}
	files, err := strataTargetFiles(t, func(repo string) ([]modelsource.RepoFile, error) { return s.repoFiles(ctx, repo, "main") })
	if err != nil {
		return err
	}
	root := s.strataModelsDir()
	d := strataDownload{Target: t, Files: strataNeeded(root, files, have)}
	d.IDs, err = s.startRepoFiles(root, d.Files, downloadOwner{Kind: ownerStrata, Strata: &t}, "Strata",
		func() { s.scanStrataLibrary() })
	if err != nil {
		return err
	}
	s.strataDLs.Set(t.Key(), d)
	slog.Info("Strata download started", "target", t.Key(), "files", len(d.Files))
	return nil
}

// strataDownloadView is the state of a target, for the pages and the API.
type strataDownloadView struct {
	Target strataTarget
	// State is one of the download states (model_download.go).
	State   string
	Percent int
	Error   string
	// SizeBytes is what the machine does not have, or what the download
	// gets. It is 0 when it is not known. OnDisk is what is there of it when
	// the download stopped.
	SizeBytes, OnDisk int64
	// Doing says what the button downloads, DoneTip that it is there, and
	// DoneURL where that text leads.
	Doing, DoneTip, DoneURL string
}

// StatusURL is where the partial polls the state.
func (v strataDownloadView) StatusURL() string {
	return "/api/strata/models/status?" + v.Target.values().Encode()
}

// Download is the state for the model_download partial.
func (v strataDownloadView) Download() modelDownload {
	vals, _ := json.Marshal(v.Target.values()) // lists of strings always encode
	tip := cmp.Or(v.Doing, "Downloads the file") + " to the folder strata of the models folder."
	return modelDownload{Engine: "strata", State: v.State, Percent: v.Percent, Error: v.Error, SizeBytes: v.SizeBytes, OnDisk: v.OnDisk,
		StatusURL: v.StatusURL(), Vals: string(vals), Tip: tip, ShowSize: true, DoneTip: v.DoneTip, DoneURL: v.DoneURL}
}

// strataDownloadJSON is the state in the API.
type strataDownloadJSON struct {
	strataTarget
	State     string `json:"state"`
	Percent   int    `json:"percent"`
	SizeBytes int64  `json:"size_bytes,omitempty"`
	Error     string `json:"error,omitempty"`
}

func (v strataDownloadView) JSON() strataDownloadJSON {
	return strataDownloadJSON{strataTarget: v.Target, State: v.State, Percent: v.Percent, SizeBytes: v.SizeBytes, Error: v.Error}
}

// strataDownloadView works out the state of a target from its downloads and
// the files on the machine. It asks no server. have is strataHave.
func (s *Server) strataDownloadView(t strataTarget, have []strata.File) strataDownloadView {
	v := strataDownloadView{Target: t, State: downloadMissing, DoneTip: "The files are on this machine."}
	if t.Build != "" {
		v.Doing = "Downloads the files of this build that are not on this machine"
		v.DoneTip, v.DoneURL = "All files are on this machine. Add an instance with this model on the Strata tab of the Server page.", "/server#strata"
	} else if len(t.Files) > 1 {
		v.Doing = "Downloads these files"
	}
	root := s.strataModelsDir()
	d, started := s.strataDLs.Get(t.Key())
	files, err := strataTargetFiles(t, func(repo string) ([]modelsource.RepoFile, error) {
		if list, ok := s.hfRepoCache.Get(repo+"@main", hfRepoCacheTTL); ok {
			return list, nil
		}
		return nil, errors.New("not known now")
	})
	switch {
	case err == nil:
	case started:
		files = d.Files
	default: // the sizes are not known, only what is on the disk
		for _, f := range t.Files {
			for _, name := range models.ExpandShards(f) {
				files = append(files, wantedFile{Repo: t.Repo, RepoFile: modelsource.RepoFile{Path: name}})
			}
		}
	}

	// Builds share files, so a build is in progress only when it was
	// started itself. For files of a repo, any download of them counts, but
	// all of them must have one: models of a repo share files too.
	if t.Build == "" {
		d = strataDownload{Files: files}
		for _, f := range files {
			d.IDs = append(d.IDs, f.id())
		}
	}
	st := s.repoFilesState(root, d.Files, d.IDs)
	needed := strataNeeded(root, files, have) // after repoFilesState, which says why
	waits := t.Build == "" && slices.ContainsFunc(needed, func(f wantedFile) bool {
		now := st.Status[f.id()]
		return now != "downloading" && now != "failed"
	})
	switch {
	case st.Downloading && !waits:
		v.State, v.Percent, v.SizeBytes = downloadRunning, st.Percent(), st.Total
		return v
	case st.Error != "":
		v.State, v.Error, v.SizeBytes = downloadFailed, st.Error, st.Total
		return v
	case len(needed) == 0:
		v.State, v.Percent = downloadDone, 100
		return v
	}
	for _, f := range needed {
		v.SizeBytes += f.Size
		// A part that another download writes now is not left from an
		// earlier one.
		if now, ok := s.downloader.Status(f.id()); !ok || now.Status != "downloading" {
			v.OnDisk += partBytes(root, f)
		}
	}
	if v.OnDisk > 0 {
		v.State, v.Percent = downloadUnfinished, percentOnDisk(v.OnDisk, v.SizeBytes)
	}
	return v
}

// --- the Download Models page ---

// strataMachineGB is the memory of the largest GPU here that Strata runs on,
// in whole GB: a GPU of 24 GB reports a little less. 0 when there is none.
func (s *Server) strataMachineGB() int {
	mib := 0
	for _, g := range s.gpuReadings() {
		if _, err := strata.FlavorFor(g); err == nil {
			mib = max(mib, g.VRAMTotalMiB)
		}
	}
	return (mib + 1023) / 1024
}

// strataCatalogRow is a tested build on the page.
type strataCatalogRow struct {
	strata.Curated
	Get strataDownloadView
	// Best marks the first build for the largest GPU of this machine. It is
	// the first row.
	Best bool
}

// Repo is where the model is from.
func (r strataCatalogRow) Repo() string { return r.Files[0].Repo }

// ContextShort is Context as "64K".
func (r strataCatalogRow) ContextShort() string { return contextKShort(int64(r.Context)) }

// strataCatalogView feeds the strata_catalog partial.
type strataCatalogView struct {
	Rows []strataCatalogRow
	// VRAMGB is strataMachineGB.
	VRAMGB int
}

func (s *Server) strataCatalog() strataCatalogView {
	v := strataCatalogView{VRAMGB: s.strataMachineGB()}
	best, _ := strata.BestCurated(v.VRAMGB)
	have := s.strataHave()
	for _, c := range strata.CuratedBuilds() {
		v.Rows = append(v.Rows, strataCatalogRow{Curated: c, Get: s.strataDownloadView(strataTarget{Build: c.ID}, have), Best: c.ID == best.ID})
	}
	// The best one first: on a small GPU it is the last of the others.
	slices.SortStableFunc(v.Rows, func(a, b strataCatalogRow) int {
		switch {
		case a.Best == b.Best:
			return 0
		case a.Best:
			return -1
		}
		return 1
	})
	return v
}

// handleStrataModelCatalog is the Strata tab of the Download Models page;
// without htmx, the tested builds as JSON. ?part=tested is the list of the
// tested builds alone.
func (s *Server) handleStrataModelCatalog(w http.ResponseWriter, r *http.Request) {
	if !s.strataEngine.apiReady(w, r) {
		return
	}
	v := s.strataCatalog()
	if isHTMX(r) {
		respondHTML(w)
		partial := "strata_catalog"
		if r.URL.Query().Get("part") == "tested" {
			partial = "strata_tested" // a refresh leaves the search as it is
		}
		s.renderPartial(w, partial, v)
		return
	}
	type buildJSON struct {
		strataDownloadJSON
		Title      string `json:"title"`
		VRAMGB     int    `json:"vram_gb"`
		Context    int    `json:"context"`
		TotalBytes int64  `json:"total_bytes"`
		Best       bool   `json:"best"`
	}
	out := []buildJSON{}
	for _, row := range v.Rows {
		out = append(out, buildJSON{row.Get.JSON(), row.Title, row.VRAMGB, row.Context, row.Size(), row.Best})
	}
	respondJSON(w, out)
}

// handleStrataModelDownload starts the download of a target, or resumes it.
// Files that are on the machine are not downloaded again.
func (s *Server) handleStrataModelDownload(w http.ResponseWriter, r *http.Request) {
	if !s.strataEngine.apiReady(w, r) {
		return
	}
	var t strataTarget
	if isHTMX(r) {
		if !parseForm(w, r) {
			return
		}
		t = strataTargetOf(r.PostForm)
	} else if !decodeJSONBody(w, r, &t) {
		return
	}
	if err := t.check(); err != nil {
		answerError(w, r, http.StatusBadRequest, err)
		return
	}
	if err := s.startStrataDownload(r.Context(), t); err != nil {
		code := http.StatusBadGateway
		if errors.As(err, new(noSpaceError)) {
			code = http.StatusInsufficientStorage
		}
		answerError(w, r, code, err)
		return
	}
	// The downloads list shows the new files without waiting for its poll.
	s.writeStrataDownload(w, r, t, "dlPanelRefresh")
}

// handleStrataModelStatus is the state of a target (?build=, or ?repo= and
// file=).
func (s *Server) handleStrataModelStatus(w http.ResponseWriter, r *http.Request) {
	if isHTMX(r) && !s.strataEngine.enabled() {
		// Switched off while the page polls: the state goes, with its poll.
		respondHTML(w)
		return
	}
	if !s.strataEngine.apiReady(w, r) {
		return
	}
	t := strataTargetOf(r.URL.Query())
	if err := t.check(); err != nil {
		answerError(w, r, http.StatusBadRequest, err)
		return
	}
	s.writeStrataDownload(w, r, t)
}

// writeStrataDownload answers with the state of a target. The page gets the
// events too, and strataFilesChanged when the files are there: the dialog of
// an instance then scans the models again.
func (s *Server) writeStrataDownload(w http.ResponseWriter, r *http.Request, t strataTarget, events ...string) {
	v := s.strataDownloadView(t, s.strataHave())
	if !isHTMX(r) {
		respondJSON(w, v.JSON())
		return
	}
	if v.State == downloadDone {
		events = append(events, "strataFilesChanged")
	}
	if len(events) > 0 {
		w.Header().Set("HX-Trigger", strings.Join(events, ", "))
	}
	respondHTML(w)
	s.renderPartial(w, "model_download", v.Download())
}

// --- the files that a model on this machine needs ---

// strataFind is where to look for a missing file: a repo, and the file's
// SHA-256.
type strataFind struct{ Repo, SHA256 string }

// strataMissing is a row of the dialog: a file that a model needs, or the
// files of a tokenizer.
type strataMissing struct {
	Text string
	// Get is its download, and Find where the dialog asks for one. Both are
	// unset when no source is known.
	Get  *strataDownloadView
	Find string
}

// strataMissingRows are the files that are not there. Strata's scan also
// names a file as missing when the build has another one for the same use,
// such as a draft model with another quantization: that one needs none.
func strataMissingRows(b strata.Build) []strataMissing {
	var out []strataMissing
	var tokenizer []strata.MissingFile
	add := func(name string, files ...strata.MissingFile) {
		f := files[0]
		var size int64
		for _, f := range files {
			size += f.Size
		}
		if size > 0 {
			name += " (" + evaluate.FormatBytes(size) + ")"
		}
		if f.Source != "" {
			name += " from " + f.Source
		}
		row := strataMissing{}
		switch {
		case !f.Optional:
			row.Text = "Missing: " + name + ". Strata cannot start the model without it."
		case f.Role == strata.RoleDraft:
			row.Text = "No draft model: " + name + " is not there. Strata writes more slowly without it."
		case f.Role == strata.RoleImage:
			row.Text = "No image input: " + name + " is not there."
		default:
			row.Text = "Not there: " + name + ". Strata can start without it."
		}
		if t, ok := strataPinned(files); ok {
			row.Get = &strataDownloadView{Target: t}
		} else if find, ok := strataFindOf(f); ok {
			row.Find = find.URL()
		}
		out = append(out, row)
	}
	for _, f := range b.Missing {
		_, tested := strata.CuratedFileWith(f.SHA256)
		switch {
		case f.Optional && slices.ContainsFunc(b.Files, func(o strata.File) bool { return o.Role == f.Role }):
		case f.Role == strata.RoleTokenizer && tested:
			tokenizer = append(tokenizer, f)
		default:
			add(f.Name, f)
		}
	}
	if len(tokenizer) > 0 {
		add("the tokenizer", tokenizer...)
	}
	return out
}

// strataFindOf says where a missing file can be, when Strata names a Hugging
// Face repo as its source.
func strataFindOf(m strata.MissingFile) (strataFind, bool) {
	repo, ok := strings.CutPrefix(m.Source, strata.HubSource)
	return strataFind{Repo: repo, SHA256: m.SHA256}, ok && validHubRepo(repo) && m.SHA256 != ""
}

// URL is what the dialog asks for the button.
func (f strataFind) URL() string {
	return "/api/strata/models/find?" + url.Values{"repo": {f.Repo}, "sha256": {f.SHA256}}.Encode()
}

// strataPinned is the target of missing files that tested builds use too. ok
// is false when one of them is not in a tested build, or in another repo.
func strataPinned(missing []strata.MissingFile) (t strataTarget, ok bool) {
	for _, m := range missing {
		f, ok := strata.CuratedFileWith(m.SHA256)
		if !ok || t.Repo != "" && t.Repo != f.Repo {
			return strataTarget{}, false
		}
		t.Repo, t.Files = f.Repo, append(t.Files, f.Path)
	}
	return t, len(missing) > 0
}

// handleStrataModelFind looks for a missing file in a repo (?repo=&sha256=)
// and answers with its download. The dialog gets nothing when the repo does
// not have the file.
func (s *Server) handleStrataModelFind(w http.ResponseWriter, r *http.Request) {
	if !s.strataEngine.apiReady(w, r) {
		return
	}
	find := strataFind{Repo: r.URL.Query().Get("repo"), SHA256: r.URL.Query().Get("sha256")}
	if !validHubRepo(find.Repo) || find.SHA256 == "" {
		answerError(w, r, http.StatusBadRequest, errors.New("name a Hugging Face repo (Owner/name) and the SHA-256 of a file"))
		return
	}
	files, err := s.repoFiles(r.Context(), find.Repo, "main")
	if err != nil {
		if isHTMX(r) { // the dialog asked by itself, so it says this in its row
			respondHTML(w)
			s.renderPartial(w, "strata_not_found", capitalize(err.Error()))
			return
		}
		answerError(w, r, http.StatusBadGateway, err)
		return
	}
	i := slices.IndexFunc(files, func(f modelsource.RepoFile) bool { return strings.EqualFold(f.SHA256, find.SHA256) })
	if i < 0 || !strata.IsModelFile(files[i].Path) {
		if isHTMX(r) {
			respondHTML(w)
			return
		}
		answerError(w, r, http.StatusNotFound, fmt.Errorf("%s has no file with this SHA-256", find.Repo))
		return
	}
	s.writeStrataDownload(w, r, strataTarget{Repo: find.Repo, Files: []string{files[i].Path}})
}

// --- the Models page ---

// strataModelsView is the Strata tab of the Models page.
type strataModelsView struct {
	Files    []strataFileRow
	Prepared []strataPreparedRow
}

// Downloading reports whether a file downloads now, so that the page asks
// again.
func (v strataModelsView) Downloading() bool {
	return slices.ContainsFunc(v.Files, func(r strataFileRow) bool { return r.Get != nil && r.Get.State == downloadRunning })
}

// strataFileRow is a downloaded file, or the files that go together.
type strataFileRow struct {
	strata.Download
	// Repo is the Hugging Face repo it is from, "" when that is not known,
	// and Name its path there.
	Repo, Name string
	// UsedBy are the instances whose model has a file of it.
	UsedBy []string
	// Get is set while it is not there in full.
	Get *strataDownloadView
}

// InUse says why the files cannot be deleted, "" when they can.
func (r strataFileRow) InUse() string {
	if len(r.UsedBy) == 0 {
		return ""
	}
	return "In use by the Strata instance " + joinAnd(r.UsedBy) + ". Delete the instance on the Server page, or give it another model."
}

// strataPreparedRow is a folder of files that Strata made from a model.
type strataPreparedRow struct {
	Name string
	Size int64
	// UsedBy are the instances that use it. Saving is set while a change of
	// an instance uses it.
	UsedBy []string
	Saving bool
}

// InUse says why the files cannot be deleted, "" when they can.
func (r strataPreparedRow) InUse() string {
	switch {
	case len(r.UsedBy) > 0:
		return "In use by the Strata instance " + joinAnd(r.UsedBy) + ". When you delete the last instance that uses them, they go too."
	case r.Saving:
		return "A change of a Strata instance uses these files now."
	}
	return ""
}

// strataFileUsers names the instances whose model has one of the files, and
// those that a save gives one of them.
func (s *Server) strataFileUsers(files []string) []string {
	s.strataFiles.mu.Lock()
	defer s.strataFiles.mu.Unlock()
	return s.strataFileUsersLocked(files)
}

// strataModelUsers names the instances that use a file of a model of the
// library, also while Strata is off.
func (s *Server) strataModelUsers(id string) []string {
	m, err := s.registry.Get(id)
	if err != nil || m.FilePath == "" || s.strata == nil {
		return nil
	}
	cfg := s.cfgCopy()
	return s.strataFileUsers(strata.LibraryFiles(cfg.ModelsPath(), m.FilePath))
}

// strataFileUsersLocked is strataFileUsers for a caller with the lock of
// strataFiles.
func (s *Server) strataFileUsersLocked(files []string) []string {
	used := func(m []strata.File) bool {
		return slices.ContainsFunc(m, func(f strata.File) bool { return slices.Contains(files, f.Path) })
	}
	var out []string
	for _, inst := range s.strata.Instances() {
		if used(inst.Model.Files) {
			out = append(out, inst.ID)
		}
	}
	for w, m := range s.strataFiles.models {
		if used(m) && !slices.Contains(out, w.id) {
			out = append(out, w.id)
		}
	}
	slices.Sort(out)
	return out
}

// strataFileRows lists the downloads on the disk, and those that have no file
// there yet.
func (s *Server) strataFileRows() []strataFileRow {
	cfg := s.cfgCopy()
	list := strata.Downloads(cfg.ModelsPath())
	for _, d := range s.strataDLs.Values() {
		for _, f := range d.Files {
			st, ok := s.downloader.Status(f.id())
			if !ok || st.Status != "downloading" && st.Status != "failed" {
				continue
			}
			file := strata.HubPath(f.Repo, f.Path)
			i := slices.IndexFunc(list, func(o strata.Download) bool { return o.Path == strata.DownloadPath(file) })
			if i < 0 {
				i = len(list)
				list = append(list, strata.Download{Path: strata.DownloadPath(file)})
			}
			if !slices.Contains(list[i].Files, file) {
				list[i].Files, list[i].Unfinished = append(list[i].Files, file), true
			}
		}
	}
	slices.SortFunc(list, func(a, b strata.Download) int { return strings.Compare(a.Path, b.Path) })
	rows := make([]strataFileRow, len(list))
	for i, d := range list {
		rows[i] = strataFileRow{Download: d, Name: strings.TrimPrefix(d.Path, models.StrataModelsDirName+"/"), UsedBy: s.strataFileUsers(d.Files)}
		t, ok := strataTargetAt(d)
		if !ok {
			continue
		}
		rows[i].Repo, rows[i].Name = t.Repo, strings.TrimPrefix(d.Path, strata.HubPath(t.Repo, "")+"/")
		if d.Unfinished {
			v := s.strataDownloadView(t, nil)
			rows[i].Get = &v
		}
	}
	return rows
}

// strataTargetAt is the target that a download on the disk is from. ok is
// false for files that are not in the folder of a repo, such as those that
// the user copied there.
func strataTargetAt(d strata.Download) (t strataTarget, ok bool) {
	dir, _, _ := strings.Cut(strings.TrimPrefix(d.Path, models.StrataModelsDirName+"/"), "/")
	t.Repo = models.ModelIDFromSafe(dir)
	for _, f := range d.Files {
		name, inside := strings.CutPrefix(f, strata.HubPath(t.Repo, "")+"/")
		if !inside {
			return strataTarget{}, false
		}
		t.Files = append(t.Files, name)
	}
	return t, t.check() == nil
}

// strataPreparedRows lists the prepared folders with who uses them.
func (s *Server) strataPreparedRows() []strataPreparedRow {
	cfg := s.cfgCopy()
	var rows []strataPreparedRow
	for _, name := range strata.PreparedNames(cfg.ModelsPath()) {
		row := strataPreparedRow{Name: name, Size: strata.PreparedBytes(cfg.ModelsPath(), name)}
		row.UsedBy, row.Saving = s.strataPreparedUsers(name)
		rows = append(rows, row)
	}
	return rows
}

// strataPreparedUsers names the instances that use a prepared folder. saving
// is set while a change of an instance uses it.
func (s *Server) strataPreparedUsers(name string) (ids []string, saving bool) {
	s.strataFiles.mu.Lock()
	defer s.strataFiles.mu.Unlock()
	return s.strataPreparedUsersLocked(name)
}

func (s *Server) strataPreparedUsersLocked(name string) (ids []string, saving bool) {
	for _, inst := range s.strata.Instances() {
		if inst.Model.Prepared == name {
			ids = append(ids, inst.ID)
		}
	}
	return ids, s.strataFiles.claims[name] > 0
}

// handleStrataModels lists the files of Strata; for htmx, the tab of the
// Models page.
func (s *Server) handleStrataModels(w http.ResponseWriter, r *http.Request) {
	if isHTMX(r) && !(s.strataOn() && s.strataEngine.enabled()) {
		respondHTML(w)
		return
	}
	if !s.strataEngine.apiReady(w, r) {
		return
	}
	v := strataModelsView{Files: s.strataFileRows(), Prepared: s.strataPreparedRows()}
	if isHTMX(r) {
		respondHTML(w)
		s.renderPartial(w, "strata_models", v)
		return
	}
	type fileJSON struct {
		Path      string   `json:"path"`
		Repo      string   `json:"repo,omitempty"`
		Files     []string `json:"files"`
		SizeBytes int64    `json:"size_bytes"`
		UsedBy    []string `json:"used_by"`
		// State is "done", or the state of its download.
		State string `json:"state"`
	}
	type preparedJSON struct {
		Name      string   `json:"name"`
		SizeBytes int64    `json:"size_bytes"`
		UsedBy    []string `json:"used_by"`
	}
	files, prepared := []fileJSON{}, []preparedJSON{}
	for _, row := range v.Files {
		f := fileJSON{Path: row.Path, Repo: row.Repo, Files: row.Files, SizeBytes: row.Size, UsedBy: append([]string{}, row.UsedBy...), State: downloadDone}
		if row.Get != nil {
			f.State = row.Get.State
		} else if row.Unfinished {
			f.State = downloadUnfinished
		}
		files = append(files, f)
	}
	for _, row := range v.Prepared {
		prepared = append(prepared, preparedJSON{Name: row.Name, SizeBytes: row.Size, UsedBy: append([]string{}, row.UsedBy...)})
	}
	respondJSON(w, map[string]any{"files": files, "prepared": prepared})
}

// answerStrataDelete answers a delete of files.
func (s *Server) answerStrataDelete(w http.ResponseWriter, r *http.Request, err error) {
	switch {
	case errors.Is(err, fs.ErrNotExist):
		answerError(w, r, http.StatusNotFound, err)
	case err != nil:
		writeInstanceError(w, r, err)
	case !isHTMX(r):
		w.WriteHeader(http.StatusNoContent)
	default:
		w.Header().Set("HX-Trigger", "dlPanelRefresh, strataFilesChanged")
		s.handleStrataModels(w, r)
	}
}

// handleStrataModelDelete deletes a download (?path=, as the list has it) and
// stops it. It is refused while an instance uses a file of it.
func (s *Server) handleStrataModelDelete(w http.ResponseWriter, r *http.Request) {
	if !s.strataEngine.apiReady(w, r) {
		return
	}
	s.answerStrataDelete(w, r, s.deleteStrataFiles(r.URL.Query().Get("path")))
}

func (s *Server) deleteStrataFiles(name string) error {
	// Only what the list has is deleted, so name cannot lead elsewhere.
	rows := s.strataFileRows()
	i := slices.IndexFunc(rows, func(r strataFileRow) bool { return r.Path == name })
	if i < 0 {
		return fmt.Errorf("no Strata file %q: %w", name, fs.ErrNotExist)
	}
	row := rows[i]
	// No instance is saved with the files in the meantime.
	s.strataFiles.mu.Lock()
	defer s.strataFiles.mu.Unlock()
	row.UsedBy = s.strataFileUsersLocked(row.Files)
	if in := row.InUse(); in != "" {
		return conflictf("%s", in)
	}
	if row.Repo != "" {
		var ids []string
		for _, f := range row.Files {
			ids = append(ids, huggingface.StartToID(row.Repo, strings.TrimPrefix(f, strata.HubPath(row.Repo, "")+"/")))
		}
		s.cancelRunning(ids)
		for _, id := range ids {
			s.downloader.DismissFailed(id)
		}
	}
	cfg := s.cfgCopy()
	for _, f := range row.Files {
		p := filepath.Join(cfg.ModelsPath(), filepath.FromSlash(f))
		for _, p := range []string{p, p + atomicfile.PartSuffix} {
			if err := os.Remove(p); err != nil && !errors.Is(err, fs.ErrNotExist) {
				return conflictf("could not delete %s: %v", f, err)
			}
		}
	}
	// The folders of the repo go once nothing is left in them.
	models.RemoveEmptyDirs(filepath.Join(cfg.ModelsPath(), filepath.FromSlash(path.Dir(row.Files[0]))), strata.ModelsDir(cfg.ModelsPath()))
	slog.Info("Strata files deleted", "path", row.Path)
	s.scanStrataLibrary()
	return nil
}

// handleStrataPreparedDelete deletes prepared files that no instance uses
// (?name=).
func (s *Server) handleStrataPreparedDelete(w http.ResponseWriter, r *http.Request) {
	if !s.strataEngine.apiReady(w, r) {
		return
	}
	s.answerStrataDelete(w, r, s.deleteStrataPrepared(r.URL.Query().Get("name")))
}

func (s *Server) deleteStrataPrepared(name string) error {
	cfg := s.cfgCopy()
	if !slices.Contains(strata.PreparedNames(cfg.ModelsPath()), name) {
		return fmt.Errorf("no prepared files %q: %w", name, fs.ErrNotExist)
	}
	s.strataFiles.mu.Lock()
	defer s.strataFiles.mu.Unlock()
	row := strataPreparedRow{}
	row.UsedBy, row.Saving = s.strataPreparedUsersLocked(name)
	if in := row.InUse(); in != "" {
		return conflictf("%s", in)
	}
	freed, err := strata.RemovePrepared(cfg.ModelsPath(), name, nil)
	if err != nil {
		return conflictf("could not delete the prepared files: %v", err)
	}
	slog.Info("deleted prepared files of Strata", "folder", name, "bytes", freed)
	return nil
}
