package api

import (
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"

	"github.com/go-chi/chi/v5"
	"github.com/tmac1973/llama-toolchest/internal/atomicfile"
	"github.com/tmac1973/llama-toolchest/internal/forks"
	"github.com/tmac1973/llama-toolchest/internal/huggingface"
	"github.com/tmac1973/llama-toolchest/internal/models"
	"github.com/tmac1973/llama-toolchest/internal/modelsource"
)

// curatedForks is the fork list the API serves; a variable so tests can
// use small forks instead of downloading a real one.
var curatedForks = forks.Curated

// installForkHRX downloads one recorded HRX release into the data folder.
// A model-set download and an HRX start both call it. Tests replace it
// so they stay offline.
var installForkHRX = forks.InstallHRX

// findFork returns the curated fork with the given ID.
func findFork(id string) (forks.Fork, bool) {
	for _, f := range curatedForks() {
		if f.ID == id {
			return f, true
		}
	}
	return forks.Fork{}, false
}

// onForks are the curated forks switched on in Settings, in curated
// order; nil while forks are off.
func (s *Server) onForks() []forks.Fork {
	if !s.forksEnabled() {
		return nil
	}
	var out []forks.Fork
	for _, f := range curatedForks() {
		if s.forkOn(f.ID) {
			out = append(out, f)
		}
	}
	return out
}

// forkInstances are the stored fork instances whose fork is switched on;
// nil while forks are off. An instance of a fork that is off is kept in
// the store but is not shown, started or sent requests.
func (s *Server) forkInstances() []forks.Instance {
	if !s.forksEnabled() {
		return nil
	}
	var out []forks.Instance
	for _, inst := range s.forks.Instances() {
		if s.forkOn(inst.ForkID) {
			out = append(out, inst)
		}
	}
	return out
}

// onForkInstance returns a stored fork instance whose fork is switched
// on. An instance of a fork that is off is not found.
func (s *Server) onForkInstance(id string) (forks.Instance, error) {
	if !s.forksEnabled() {
		return forks.Instance{}, errors.New("llama.cpp forks are off")
	}
	inst, err := s.forks.Instance(id)
	if err != nil {
		return forks.Instance{}, fmt.Errorf("fork instance %q does not exist", id)
	}
	if !s.forkOn(inst.ForkID) {
		return forks.Instance{}, fmt.Errorf("fork instance %q: the %s fork is switched off in Settings", id, forkName(inst.ForkID))
	}
	return inst, nil
}

// forkName is a fork's name for people, or its ID when this toolchest
// does not know it.
func forkName(id string) string {
	if f, ok := findFork(id); ok {
		return f.Name
	}
	return id
}

// instanceFork returns a fork instance and the fork it runs. ok is false
// when forks are not loaded, the instance does not exist, or its fork is
// not known.
func (s *Server) instanceFork(instID string) (forks.Instance, forks.Fork, bool) {
	if s.forks == nil {
		return forks.Instance{}, forks.Fork{}, false
	}
	inst, err := s.onForkInstance(instID)
	if err != nil {
		return forks.Instance{}, forks.Fork{}, false
	}
	f, ok := findFork(inst.ForkID)
	return inst, f, ok
}

// completeForkSets counts the fork's model sets that are fully
// downloaded.
func (s *Server) completeForkSets(f forks.Fork) int {
	n := 0
	for _, set := range f.Sets {
		if ms, err := s.forks.ModelSet(f.ID, set.ID); err == nil && ms.Complete {
			n++
		}
	}
	return n
}

// forkStore returns the fork store, or writes the response and returns
// nil: 404 while forks are off, 500 when forks.json could not be read at
// startup.
func (s *Server) forkStore(w http.ResponseWriter) *forks.Store {
	return featureStore(w, s.forksOn(), s.forks, "Forks", "fork")
}

// forkModelsDir is where the forks' model sets are downloaded: a folder
// of the models directory the LLM scan skips.
func (s *Server) forkModelsDir() string {
	cfg := s.cfgCopy()
	return filepath.Join(cfg.ModelsPath(), models.ForkModelsDirName)
}

// forkSetDir is the folder that holds a set's files, laid out as in its
// Files. It is named after the set's repo, so Avalon's folder is the one
// it had before forks had several sets.
func (s *Server) forkSetDir(set forks.SetSpec) string {
	return huggingface.FilePath(s.forkModelsDir(), set.Repo, "")
}

// findForkSet returns a curated fork and one of its sets.
func findForkSet(forkID, setID string) (forks.Fork, forks.SetSpec, bool) {
	f, ok := findFork(forkID)
	if !ok {
		return forks.Fork{}, forks.SetSpec{}, false
	}
	set, ok := f.Set(setID)
	return f, set, ok
}

// forkDownloadKey keys a set's file group in s.forkDownloads.
func forkDownloadKey(forkID, setID, first string) string {
	return forkID + "/" + setID + "|" + first
}

// forkFileGroup is files one download fetches: all shards of a split
// GGUF (the downloader fetches every shard when given the first), or one
// other file.
type forkFileGroup struct {
	First string // the file the download is started with
	Files []forks.ModelFile
	Bytes int64
	// Repo and Revision, when set, name another repository. The file is
	// saved into the set's folder, or into its shared folder when Shared
	// is true. Empty means the set's own repo.
	Repo     string
	Revision string
	Shared   bool
	// Side is the side file the group fetches, when it is one.
	Side *forks.SideFile
}

// groupDir is the folder a group's files are saved in: the set's folder
// dir, or the shared folder of a shared side file.
func (g forkFileGroup) groupDir(dir, modelsDir string) string {
	if g.Shared {
		return forks.SharedDir(modelsDir, g.Repo)
	}
	return dir
}

// forkFileGroups splits a set's files into download groups. A shard
// must never get a download of its own: each would fetch all the shards,
// several at once, into the same files.
func forkFileGroups(set forks.SetSpec) []forkFileGroup {
	var out []forkFileGroup
	at := map[string]int{}
	for _, m := range set.Files {
		key := m.Path
		if base, _, ok := models.SplitShardName(m.Path); ok {
			key = "shards:" + base
		}
		i, ok := at[key]
		if !ok {
			i = len(out)
			at[key] = i
			out = append(out, forkFileGroup{First: m.Path})
		}
		g := &out[i]
		g.Files = append(g.Files, m)
		g.Bytes += m.Bytes
		if m.Path < g.First {
			g.First = m.Path
		}
	}
	return out
}

// forkDownloadGroups is forkFileGroups plus one group per file published
// in another repository. Those are not shards of the set's own GGUF, so
// each is its own download into the set's folder.
func forkDownloadGroups(set forks.SetSpec) []forkFileGroup {
	out := forkFileGroups(set)
	for _, side := range set.SideFiles {
		out = append(out, forkFileGroup{
			First:    side.Path,
			Files:    []forks.ModelFile{{Path: side.Path, Bytes: side.Bytes}},
			Bytes:    side.Bytes,
			Repo:     side.Repo,
			Revision: side.Revision,
			Shared:   side.Shared,
			Side:     &side,
		})
	}
	return out
}

// forkFileOnDisk reports whether a model file is in place at its listed
// size.
func forkFileOnDisk(dir string, m forks.ModelFile) bool {
	info, err := os.Stat(filepath.Join(dir, filepath.FromSlash(m.Path)))
	return err == nil && info.Mode().IsRegular() && info.Size() == m.Bytes
}

// forkCatalogPresence counts catalog files that are on disk at their
// listed size, and names the first one that is not. dir is the set's
// folder and modelsDir the fork models folder, which holds the shared
// side files.
func forkCatalogPresence(dir, modelsDir string, spec forks.SetSpec) (present int, missing string) {
	check := func(m forks.ModelFile) {
		if forkFileOnDisk(spec.FileDir(m.Path, dir, modelsDir), m) {
			present++
			return
		}
		if missing == "" {
			missing = m.Path
		}
	}
	for _, m := range spec.Files {
		check(m)
	}
	for _, side := range spec.SideFiles {
		check(forks.ModelFile{Path: side.Path, Bytes: side.Bytes})
	}
	return present, missing
}

// reconcileForkSet clears Complete when a set recorded as downloaded is
// missing a file the catalog now lists, and at least one of its files is
// already on disk. Resume then fetches only the missing file. An empty
// folder is left as it is: nothing was downloaded there.
func (s *Server) reconcileForkSet(ms forks.ModelSet, spec forks.SetSpec) forks.ModelSet {
	if !ms.Complete || s.forks == nil {
		return ms
	}
	present, missing := forkCatalogPresence(ms.Dir, s.forkModelsDir(), spec)
	if present == 0 || missing == "" {
		return ms
	}
	s.forkSetMu.Lock()
	defer s.forkSetMu.Unlock()
	cur, err := s.forks.ModelSet(ms.ForkID, ms.SetID)
	if err != nil {
		return ms
	}
	if !cur.Complete {
		return cur
	}
	present, missing = forkCatalogPresence(cur.Dir, s.forkModelsDir(), spec)
	if present == 0 || missing == "" {
		return cur
	}
	cur.Complete = false
	if err := s.forks.PutModelSet(cur); err != nil {
		slog.Error("failed to record a fork model set", "fork", cur.ForkID, "set", cur.SetID, "error", err)
		return ms
	}
	slog.Info("fork model set is missing a file", "fork", cur.ForkID, "set", cur.SetID, "file", missing)
	return cur
}

// forkModelRow is one set's line in the fork model set lists.
type forkModelRow struct {
	Fork   forks.Fork
	Set    forks.SetSpec
	SizeGB float64
	// Stored is true when the store has the set: it is downloaded, being
	// downloaded, or partly downloaded. The Models page lists only these.
	Stored      bool
	Complete    bool
	Downloading bool
	// Started is true when the set exists but is neither complete nor
	// downloading: Resume fetches the files still missing.
	Started     bool
	Percent     int
	DoneGB      float64
	FailedError string
	Instances   int
	// SharedGB is the size of the set's shared side files, which other
	// sets can use too: deleting the set keeps them while one does.
	SharedGB float64
}

// forkModelsData feeds the fork_model_sets partial.
type forkModelsData struct {
	Rows []forkModelRow
	// FreeGB is the space a new download may use, or -1 when unknown.
	FreeGB float64
	// Filter is the ?fork= the list was asked with (fork IDs, comma
	// separated; empty for all). Its buttons send it again, so their
	// answer keeps the same forks.
	Filter string
	// Download is true for ?view=download, the Download Models tab: every
	// set of each fork that is on, with Download and Resume. Otherwise it
	// is the Models page list: the sets in the store, with Delete.
	Download bool
}

// Query is the query string the list's buttons and poller send back, so
// their answer is the same list.
func (d forkModelsData) Query() string {
	q := url.Values{}
	if d.Filter != "" {
		q.Set("fork", d.Filter)
	}
	if d.Download {
		q.Set("view", "download")
	}
	return q.Encode()
}

// forkTableData feeds the fork_model_table partial: some rows of a list.
type forkTableData struct {
	List forkModelsData
	Rows []forkModelRow
}

// Table is the data of a table of some of the list's rows.
func (d forkModelsData) Table(rows []forkModelRow) forkTableData {
	return forkTableData{List: d, Rows: rows}
}

// forkModelGroup is one fork's rows.
type forkModelGroup struct {
	Fork forks.Fork
	Rows []forkModelRow
}

// Groups is Rows by fork, in curated order.
func (d forkModelsData) Groups() []forkModelGroup {
	var out []forkModelGroup
	for _, row := range d.Rows {
		if n := len(out); n > 0 && out[n-1].Fork.ID == row.Fork.ID {
			out[n-1].Rows = append(out[n-1].Rows, row)
			continue
		}
		out = append(out, forkModelGroup{Fork: row.Fork, Rows: []forkModelRow{row}})
	}
	return out
}

func (s *Server) forkModelsView(store *forks.Store) forkModelsData {
	data := forkModelsData{FreeGB: s.freeDownloadGB()}
	instances := map[string]int{}
	for _, inst := range store.Instances() {
		instances[inst.ForkID+"/"+inst.SetID]++
	}
	for _, f := range curatedForks() {
		if !s.forkOn(f.ID) {
			continue
		}
		for _, set := range f.Sets {
			data.Rows = append(data.Rows, s.forkModelRow(store, f, set, instances[f.ID+"/"+set.ID]))
		}
	}
	return data
}

// forkModelRow is the Models page line of one set.
func (s *Server) forkModelRow(store *forks.Store, f forks.Fork, set forks.SetSpec, instances int) forkModelRow {
	row := forkModelRow{Fork: f, Set: set, Instances: instances}
	var total, done int64
	dir, modelsDir := s.forkSetDir(set), s.forkModelsDir()
	for _, g := range forkDownloadGroups(set) {
		total += g.Bytes
		gdir := g.groupDir(dir, modelsDir)
		var onDisk int64
		for _, m := range g.Files {
			if forkFileOnDisk(gdir, m) {
				onDisk += m.Bytes
			}
		}
		// A running download's count includes the files it found
		// already in place, so it replaces the group's count from disk
		// when it is larger rather than adding to it.
		dl := s.downloadState(s.forkDownloads.get(forkDownloadKey(f.ID, set.ID, g.First)))
		if dl.Running {
			row.Downloading = true
			onDisk = max(onDisk, dl.Bytes)
		}
		if dl.FailedError != "" {
			row.FailedError = dl.FailedError
		}
		done += min(onDisk, g.Bytes)
	}
	row.DoneGB, row.SizeGB, row.Percent = setProgress(done, total)
	for _, side := range set.SideFiles {
		if side.Shared {
			row.SharedGB += float64(side.Bytes) / 1e9
		}
	}
	if ms, err := store.ModelSet(f.ID, set.ID); err == nil {
		ms = s.reconcileForkSet(ms, set)
		row.Stored = true
		row.Complete = ms.Complete
		row.Started = !ms.Complete && !row.Downloading
	}
	if row.Complete {
		row.Percent = 100
	}
	return row
}

func (s *Server) handleForkModels(w http.ResponseWriter, r *http.Request) {
	store := s.forkStore(w)
	if store == nil {
		return
	}
	data := s.forkModelsView(store)
	data.Download = r.URL.Query().Get("view") == "download"
	// ?fork=a,b keeps those forks' sets: the Models page shows each fork
	// on its own tab.
	filter := r.URL.Query().Get("fork")
	keep := map[string]bool{}
	for _, id := range strings.Split(filter, ",") {
		keep[strings.TrimSpace(id)] = true
	}
	var rows []forkModelRow
	for _, row := range data.Rows {
		if filter != "" && !keep[row.Fork.ID] {
			continue
		}
		// The Models page lists only what is on disk; sets are
		// downloaded on Download Models.
		if !data.Download && !row.Stored {
			continue
		}
		rows = append(rows, row)
	}
	data.Rows, data.Filter = rows, filter
	if !isHTMX(r) {
		respondJSON(w, data)
		return
	}
	respondHTML(w)
	s.renderPartial(w, "fork_model_sets", data)
}

// handleForkModelDownload starts, or resumes, downloading a fork's model
// set from the pinned revision of its repo. A file published in another
// repository is fetched from that file's own pin into the set's folder.
// Files already in place at their size are kept. An Avalon set also
// downloads the HRX release recorded for the newest Avalon build; a
// failure there, or no recorded release, does not stop the set.
func (s *Server) handleForkModelDownload(w http.ResponseWriter, r *http.Request) {
	store := s.forkStore(w)
	if store == nil {
		return
	}
	f, spec, ok := findForkSet(chi.URLParam(r, "fork"), chi.URLParam(r, "set"))
	if !ok {
		http.Error(w, "unknown fork or model set", http.StatusNotFound)
		return
	}
	if !s.forkOn(f.ID) {
		http.Error(w, fmt.Sprintf("the %s fork is switched off in Settings", f.Name), http.StatusConflict)
		return
	}
	if status, err := s.startForkSetDownload(store, f, spec); err != nil {
		http.Error(w, err.Error(), status)
		return
	}
	// The downloads list shows the new files without waiting for its poll.
	w.Header().Set("HX-Trigger", "dlPanelRefresh")
	s.handleForkModels(w, r)
}

// startForkSetDownload starts the downloads of a fork model set's files
// that are not in place, as handleForkModelDownload does. On an error it
// also gives the HTTP status for it.
func (s *Server) startForkSetDownload(store *forks.Store, f forks.Fork, spec forks.SetSpec) (int, error) {
	dir := s.forkSetDir(spec)

	s.forkSetMu.Lock()
	set, err := store.ModelSet(f.ID, spec.ID)
	switch {
	case err == nil && set.Complete:
		s.forkSetMu.Unlock()
		return http.StatusConflict, fmt.Errorf("%s is already downloaded", spec.Name)
	case errors.Is(err, forks.ErrNotFound):
		if err := store.PutModelSet(forks.ModelSet{ForkID: f.ID, SetID: spec.ID, Dir: dir}); err != nil {
			s.forkSetMu.Unlock()
			return http.StatusInternalServerError, err
		}
	case err != nil:
		s.forkSetMu.Unlock()
		return http.StatusInternalServerError, err
	}
	s.forkSetMu.Unlock()

	modelsDir := s.forkModelsDir()
	var todo []forkFileGroup
	var missing int64
	for _, g := range forkDownloadGroups(spec) {
		need := int64(0)
		for _, m := range g.Files {
			if !forkFileOnDisk(g.groupDir(dir, modelsDir), m) {
				need += m.Bytes
			}
		}
		if need > 0 {
			todo = append(todo, g)
			missing += need
		}
	}
	if err := s.checkDownloadSpace(missing); err != nil {
		return http.StatusInsufficientStorage, err
	}
	for _, g := range todo {
		// A shard group is one download, which only gets the group's
		// total size, so each file's own size is set here. The downloader
		// then fetches again any file of the wrong size (cut short, or
		// from another revision), which would otherwise stop the set from
		// ever completing.
		gdir := g.groupDir(dir, modelsDir)
		for _, m := range g.Files {
			s.downloader.ExpectSize(filepath.Join(gdir, filepath.FromSlash(m.Path)), m.Bytes)
		}
		// A shared file another set is already downloading is one
		// download: the downloader adds this set's callback to it.
		done := func(string, int64) { s.forkFileDone(f.ID, spec.ID) }
		owner := encodeDownloadOwner(downloadOwner{Kind: ownerForkSet, Fork: f.ID, Set: spec.ID})
		var id string
		var err error
		if g.Repo != "" {
			id, err = s.downloader.StartIntoAt(modelsource.SourceHuggingFace, g.Repo, g.Revision, g.First, gdir, g.Bytes, done, owner)
		} else {
			id, err = s.downloader.StartToAt(modelsource.SourceHuggingFace, spec.Repo, spec.Revision, g.First,
				s.forkModelsDir(), g.Bytes, done, owner)
		}
		if err != nil && id == "" {
			return http.StatusInternalServerError, fmt.Errorf("starting %s: %v", g.First, err)
		}
		// "already in progress" still returns the running download's ID.
		s.forkDownloads.set(forkDownloadKey(f.ID, spec.ID, g.First), []string{id})
	}
	if len(todo) == 0 {
		// Every file was already there, for example after a restart.
		s.forkFileDone(f.ID, spec.ID)
	}
	if f.HRX {
		s.downloadForkHRX(f.ID)
	}
	slog.Info("fork model set download started", "fork", f.ID, "set", spec.ID, "downloads", len(todo), "revision", spec.Revision)
	return 0, nil
}

// downloadForkHRX fetches the HRX release recorded for the newest
// successful build of forkID. A missing build or record is logged and
// ignored: the model files are already downloading, and a later start
// reads the release from the build it launches. The record is read here;
// the download itself runs in the background, so the response does not
// wait on it. A failure is only logged.
func (s *Server) downloadForkHRX(forkID string) {
	build := s.resolveForkBuild(forkID, "")
	if build == nil {
		slog.Warn("HRX runtime not downloaded; build Avalon first so the release can be read from its installer", "fork", forkID)
		return
	}
	spec, err := forks.ReadHRXSpec(filepath.Dir(build.BinaryPath))
	if err != nil {
		slog.Warn("HRX runtime not downloaded; this Avalon build has no release from its installer", "fork", forkID, "build", build.ID, "error", err)
		return
	}
	install, dataDir, buildID := installForkHRX, s.cfgCopy().DataDir, build.ID
	go func() {
		if err := install(dataDir, spec); err != nil {
			slog.Warn("HRX runtime not downloaded; the model set download continues", "fork", forkID, "build", buildID, "error", err)
		}
	}()
}

// forkFileDone marks a set complete once every file is in place at its
// listed size.
func (s *Server) forkFileDone(forkID, setID string) {
	_, spec, ok := findForkSet(forkID, setID)
	if !ok || s.forks == nil {
		return
	}
	s.forkSetMu.Lock()
	defer s.forkSetMu.Unlock()
	set, err := s.forks.ModelSet(forkID, setID)
	if err != nil {
		// Deleted while downloading.
		return
	}
	_, missing := forkCatalogPresence(set.Dir, s.forkModelsDir(), spec)
	complete := missing == ""
	if complete == set.Complete {
		return
	}
	set.Complete = complete
	if err := s.forks.PutModelSet(set); err != nil {
		slog.Error("failed to record a fork model set", "fork", forkID, "set", setID, "error", err)
		return
	}
	if complete {
		slog.Info("fork model set complete", "fork", forkID, "set", setID)
	}
}

// handleForkModelDelete stops a set's downloads and deletes its files.
// Refused while a fork instance is set up to use it.
func (s *Server) handleForkModelDelete(w http.ResponseWriter, r *http.Request) {
	store := s.forkStore(w)
	if store == nil {
		return
	}
	f, spec, ok := findForkSet(chi.URLParam(r, "fork"), chi.URLParam(r, "set"))
	if !ok {
		http.Error(w, "unknown fork or model set", http.StatusNotFound)
		return
	}
	for _, inst := range store.Instances() {
		if inst.ForkID == f.ID && inst.SetID == spec.ID {
			http.Error(w, "Delete the fork instances that use this model set first.", http.StatusConflict)
			return
		}
	}
	for _, g := range forkDownloadGroups(spec) {
		key := forkDownloadKey(f.ID, spec.ID, g.First)
		// A shared file another stored set lists is that set's download
		// too, so it keeps running.
		if g.Side == nil || !s.sharedFileUsedElsewhere(store, f.ID, spec.ID, *g.Side) {
			s.cancelRunning(s.forkDownloads.get(key))
		}
		s.forkDownloads.drop(key)
	}

	if status, err := s.deleteForkSet(store, f.ID, spec.ID); err != nil {
		http.Error(w, err.Error(), status)
		return
	}
	slog.Info("fork model set deleted", "fork", f.ID, "set", spec.ID)
	s.handleForkModels(w, r)
}

// deleteForkSet removes a set's folder and store entry, and returns the
// HTTP status for an error.
func (s *Server) deleteForkSet(store *forks.Store, forkID, setID string) (int, error) {
	s.forkSetMu.Lock()
	defer s.forkSetMu.Unlock()
	set, err := store.ModelSet(forkID, setID)
	if errors.Is(err, forks.ErrNotFound) {
		return http.StatusNotFound, errors.New("nothing to delete")
	}
	if err != nil {
		return http.StatusInternalServerError, err
	}
	// Only a folder inside the fork models folder: a stored path is never
	// trusted to delete anything else.
	rel, err := filepath.Rel(s.forkModelsDir(), set.Dir)
	if err != nil || rel == "." || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) || filepath.IsAbs(rel) {
		return http.StatusInternalServerError, errors.New("the model set's folder is not in the fork models folder; delete it by hand")
	}
	if err := os.RemoveAll(set.Dir); err != nil {
		return http.StatusInternalServerError, err
	}
	if err := store.DeleteModelSet(forkID, setID); err != nil {
		return http.StatusInternalServerError, err
	}
	s.deleteUnusedSharedFiles(store, forkID, setID)
	return 0, nil
}

// sharedFileUsedElsewhere reports whether a stored set other than
// forkID/setID lists the shared side file. A set is stored from the start
// of its download, so this includes sets still downloading.
func (s *Server) sharedFileUsedElsewhere(store *forks.Store, forkID, setID string, side forks.SideFile) bool {
	if !side.Shared {
		return false
	}
	for _, f := range curatedForks() {
		for _, spec := range f.Sets {
			if f.ID == forkID && spec.ID == setID {
				continue
			}
			if _, err := store.ModelSet(f.ID, spec.ID); err != nil {
				continue
			}
			for _, other := range spec.SideFiles {
				if side.SameFile(other) {
					return true
				}
			}
		}
	}
	return false
}

// deleteUnusedSharedFiles removes the shared side files of a deleted set
// that no stored set lists any more, and their folder once it is empty.
// The caller holds forkSetMu.
func (s *Server) deleteUnusedSharedFiles(store *forks.Store, forkID, setID string) {
	_, spec, ok := findForkSet(forkID, setID)
	if !ok {
		return
	}
	modelsDir := s.forkModelsDir()
	for _, side := range spec.SideFiles {
		if !side.Shared || s.sharedFileUsedElsewhere(store, forkID, setID, side) {
			continue
		}
		dir := forks.SharedDir(modelsDir, side.Repo)
		path := filepath.Join(dir, filepath.FromSlash(side.Path))
		for _, p := range []string{path, path + atomicfile.PartSuffix} {
			if err := os.Remove(p); err != nil && !errors.Is(err, os.ErrNotExist) {
				slog.Warn("failed to delete a shared fork model file", "path", p, "error", err)
			}
		}
		// Only an empty folder goes: Remove fails on one that is not.
		_ = os.Remove(dir)
		slog.Info("shared fork model file deleted", "fork", forkID, "set", setID, "file", side.Path)
	}
}
