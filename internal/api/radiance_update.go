package api

import (
	"context"
	"fmt"
	"io/fs"
	"log/slog"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/tmac1973/llama-toolchest/internal/atomicfile"
	"github.com/tmac1973/llama-toolchest/internal/huggingface"
	"github.com/tmac1973/llama-toolchest/internal/models"
	"github.com/tmac1973/llama-toolchest/internal/modelsource"
	"github.com/tmac1973/llama-toolchest/internal/radiance"
)

// Updating a downloaded Radiance model.
//
// Publishers change Radiance repos in place: a new config file, a fixed
// tokenizer, new weights. The Update button on a row of the Models
// page's Radiance section compares the model's files on disk with the
// repo's current ones and, on confirmation, downloads only the files
// that are new or changed. It works as the GGUF model Update does (see
// model_update.go), with two differences:
//
//   - A whole-repo model (a checkpoint folder) covers every file a
//     whole-repo download fetches, so a file the repo added is new.
//   - Small files kept in plain Git, not in Git LFS, have no SHA-256 on
//     Hugging Face. They are compared by their Git blob SHA-1, so a
//     config file changed without a change in size is found.
//
// The check also drops the cached model card and config files of the
// repo, so the instance dialog shows the publisher's new settings.

// radianceUpdateKey is the key of a Radiance model's update in
// Server.updates, which also holds the GGUF models' by registry id.
func radianceUpdateKey(rel string) string { return "rad:" + rel }

// radianceUpdateTargetOf reads the target of a model row: rel is its
// path in the rad folder, "<Owner>--<repo>" for a checkpoint folder or
// "<Owner>--<repo>/<file>" for one file. ok is false for a path that
// is not in a repo's folder, such as a model converted here: those are
// in local--<name>, which names no repo.
func radianceUpdateTargetOf(rel string) (radianceTarget, bool) {
	if rel == "" || !filepath.IsLocal(filepath.FromSlash(rel)) || path.Clean(rel) != rel {
		return radianceTarget{}, false
	}
	dir, file, _ := strings.Cut(rel, "/")
	repo := models.ModelIDFromSafe(dir)
	if strings.HasPrefix(dir, "local--") || !validHubRepo(repo) || models.SafeModelID(repo) != dir {
		return radianceTarget{}, false
	}
	return radianceTarget{Repo: repo, File: file}, true
}

// radianceUpdateRel reads and checks the ?path= of an update route.
func (s *Server) radianceUpdateRel(w http.ResponseWriter, r *http.Request) (string, radianceTarget, bool) {
	if !s.radianceModelsReady(w) {
		return "", radianceTarget{}, false
	}
	rel := r.URL.Query().Get("path")
	t, ok := radianceUpdateTargetOf(rel)
	if !ok {
		http.Error(w, fmt.Sprintf("%q is not a model downloaded from a Hugging Face repo", rel), http.StatusBadRequest)
		return "", radianceTarget{}, false
	}
	return rel, t, true
}

// handleRadianceUpdateCheck starts comparing a model's files with its
// repo, unless a check is already running, and shows its state.
func (s *Server) handleRadianceUpdateCheck(w http.ResponseWriter, r *http.Request) {
	rel, t, ok := s.radianceUpdateRel(w, r)
	if !ok {
		return
	}
	local := filepath.Join(s.radModelsDir(), filepath.FromSlash(rel))
	if _, err := os.Stat(local); err != nil {
		http.Error(w, fmt.Sprintf("%s is not on the disk", rel), http.StatusNotFound)
		return
	}
	if v := s.radianceDownloadView(t); v.State == downloadRunning {
		http.Error(w, fmt.Sprintf("%s is downloading now. Check for an update when the download is complete.", rel), http.StatusConflict)
		return
	}
	key := radianceUpdateKey(rel)
	s.updatesMu.Lock()
	u := s.updates[key]
	if u == nil || u.snapshotState() != "checking" {
		ctx, cancel := context.WithCancel(context.Background())
		u = &modelUpdate{state: "checking", cancel: cancel}
		s.updates[key] = u
		go s.checkRadianceUpdate(ctx, u, t)
	}
	s.updatesMu.Unlock()
	s.renderRadianceUpdate(w, r, rel, u)
}

// handleRadianceUpdateStatus shows the state of a model's check, which
// the panel asks for every second while the check runs.
func (s *Server) handleRadianceUpdateStatus(w http.ResponseWriter, r *http.Request) {
	rel, _, ok := s.radianceUpdateRel(w, r)
	if !ok {
		return
	}
	u := s.modelUpdateFor(radianceUpdateKey(rel))
	if u == nil && !isHTMX(r) {
		http.Error(w, "no update check for "+rel, http.StatusNotFound)
		return
	}
	s.renderRadianceUpdate(w, r, rel, u)
}

// handleRadianceUpdateDismiss stops a running check and forgets the
// result.
func (s *Server) handleRadianceUpdateDismiss(w http.ResponseWriter, r *http.Request) {
	rel, _, ok := s.radianceUpdateRel(w, r)
	if !ok {
		return
	}
	s.dropRadianceUpdate(rel)
	if !isHTMX(r) {
		w.WriteHeader(http.StatusNoContent)
		return
	}
	respondHTML(w)
	s.renderPartial(w, "radiance_models", s.radianceModelsView())
}

// dropRadianceUpdate stops and forgets the update check of rel.
func (s *Server) dropRadianceUpdate(rel string) {
	key := radianceUpdateKey(rel)
	s.updatesMu.Lock()
	if u := s.updates[key]; u != nil {
		u.cancel()
		delete(s.updates, key)
	}
	s.updatesMu.Unlock()
}

// handleRadianceUpdateApply downloads the files the last check found new
// or changed.
func (s *Server) handleRadianceUpdateApply(w http.ResponseWriter, r *http.Request) {
	rel, t, ok := s.radianceUpdateRel(w, r)
	if !ok {
		return
	}
	u := s.modelUpdateFor(radianceUpdateKey(rel))
	if u == nil {
		http.Error(w, "check for an update first", http.StatusConflict)
		return
	}
	u.mu.Lock()
	if u.state != "ready" || len(u.changed) == 0 {
		u.mu.Unlock()
		http.Error(w, "there is no update to download", http.StatusConflict)
		return
	}
	changed := u.changed
	u.mu.Unlock()

	var need int64
	for _, f := range changed {
		need += f.Size
	}
	// The old files stay until each new one is complete, so the new ones
	// need the room in full.
	if err := s.checkDownloadSpace(need); err != nil {
		u.failErr(err)
	} else if err := s.startRadianceUpdate(t, changed); err != nil {
		u.fail("The update could not start: " + err.Error())
	} else {
		u.mu.Lock()
		u.state = "started"
		u.mu.Unlock()
		// The downloads list shows the new files without waiting for its
		// poll; the row shows their progress.
		w.Header().Set("HX-Trigger", "dlPanelRefresh")
	}
	s.renderRadianceUpdate(w, r, rel, u)
}

// startRadianceUpdate starts the downloads of the new and changed files.
// Each changed file downloads into a .part beside the old one, which
// tells the downloader to replace it once the new one is complete (see
// startModelUpdate); the old file stays usable until then.
func (s *Server) startRadianceUpdate(t radianceTarget, changed []updateFile) error {
	root := s.radModelsDir()
	dl := radianceDownload{Target: t, IDs: make([]string, len(changed))}
	for _, f := range changed {
		file := modelsource.RepoFile{Path: f.Path, Size: f.Size, SHA256: f.SHA256, Parts: f.Parts}
		dl.Files = append(dl.Files, file)
		part := f.Local + atomicfile.PartSuffix
		if _, err := os.Stat(f.Local); err == nil {
			// A .part left by an earlier update is resumed only when a
			// SHA-256 checks the result; any other starts again.
			if _, err := os.Stat(part); err != nil || !hashInRepo(file) {
				if err := os.WriteFile(part, nil, 0o644); err != nil {
					return err
				}
			}
		}
		if f.SHA256 != "" {
			s.downloader.ExpectSHA256(f.Local, f.SHA256)
		}
		s.downloader.ExpectSize(f.Local, f.Size)
	}
	for i, f := range changed {
		// onDone keeps the file out of the LLM registry, as in
		// startRadianceDownload.
		id, err := s.startRepoFile(root, wantedFile{Repo: t.Repo, RepoFile: dl.Files[i]}, radianceUpdated,
			encodeDownloadOwner(downloadOwner{Kind: ownerRadianceUpdate, Target: &t}))
		if err != nil && id == "" {
			return fmt.Errorf("starting %s: %w", f.Path, err)
		}
		dl.IDs[i] = id
	}
	s.radianceDLs.set(dl)
	slog.Info("radiance model update started", "repo", t.Repo, "file", t.File, "files", len(changed))
	return nil
}

// checkRadianceUpdate compares a model's files with its repo.
func (s *Server) checkRadianceUpdate(ctx context.Context, u *modelUpdate, t radianceTarget) {
	listCtx, cancel := context.WithTimeout(ctx, time.Minute)
	repo, err := s.hfRepos().RepoFilesAt(listCtx, t.Repo, "main")
	cancel()
	if err != nil {
		if ctx.Err() == nil {
			u.fail("Could not read the repo's file list: " + err.Error())
		}
		return
	}
	// Later reads of the list (the instance dialog, a download) get
	// this one, and the card settings are read again.
	s.hfRepoCache.Set(t.Repo+"@main", repo)
	s.forgetRadianceCard(t.Repo, repo)

	// A file's check covers the files its serve settings name too, read
	// from the card just dropped from the cache.
	var companions []string
	if !t.Whole() {
		var problems map[string]string
		repo, problems = radiance.JoinParts(repo)
		if p := problems[t.File]; p != "" {
			u.fail(p + " The copy on disk stays.")
			return
		}
		companions = s.radianceCompanions(ctx, t.Repo, t.File)
	}

	root := s.radModelsDir()
	var changed, toHash, toGit []updateFile
	var total int64
	inRepo := make(map[string]bool, len(repo))
	for _, f := range repo {
		inRepo[f.Path] = true
		wanted := f.Path == t.File || slices.Contains(companions, f.Path)
		if t.Whole() {
			wanted = radianceRepoFileWanted(f.Path)
		}
		if !wanted {
			continue
		}
		if err := s.radianceCheckParts(ctx, t.Repo, f); err != nil {
			if ctx.Err() == nil {
				u.fail(capitalize(err.Error()) + " The copy on disk stays.")
			}
			return
		}
		local := huggingface.FilePath(root, t.Repo, f.Path)
		rf := updateFile{updateTarget: updateTarget{Path: f.Path, Local: local, Role: "changed"}, Size: f.Size, SHA256: f.SHA256, Parts: f.Parts}
		info, err := os.Stat(local)
		switch {
		case err != nil:
			rf.Role = "new"
			changed = append(changed, rf)
		case info.Size() != f.Size:
			changed = append(changed, rf)
		case hashInRepo(f):
			toHash = append(toHash, rf)
			if !s.hashKnown(rf) {
				total += info.Size()
			}
		case f.GitOID != "":
			rf.SHA256 = f.GitOID // compared below, not passed to the download
			toGit = append(toGit, rf)
		}
	}
	if !t.Whole() && !inRepo[t.File] {
		u.fail(fmt.Sprintf("%s has no file %s any more. The copy on disk stays.", t.Repo, t.File))
		return
	}

	u.mu.Lock()
	u.total = total
	u.mu.Unlock()
	differ, err := s.changedByHash(ctx, u, toHash)
	if err != nil {
		if ctx.Err() == nil {
			u.failErr(err)
		}
		return
	}
	changed = append(changed, differ...)
	for _, f := range toGit {
		if ctx.Err() != nil {
			return
		}
		sum, err := modelsource.GitBlobSHA1(f.Local)
		if err != nil {
			u.failErr(readFileError(f.Path, err))
			return
		}
		if !strings.EqualFold(sum, f.SHA256) {
			f.SHA256 = ""
			changed = append(changed, f)
		}
	}
	slices.SortFunc(changed, func(a, b updateFile) int { return strings.Compare(a.Path, b.Path) })

	var missing []string
	if t.Whole() {
		missing = radianceFilesGone(filepath.Join(root, models.SafeModelID(t.Repo)), inRepo)
	}
	u.mu.Lock()
	u.state = "ready"
	u.changed = changed
	u.missing = missing
	u.mu.Unlock()
	slog.Info("radiance model update check", "repo", t.Repo, "file", t.File, "changed", len(changed), "missing", len(missing))
}

// radianceFilesGone lists the files in a checkpoint folder that the
// repo no longer has, by their path in the repo. Unfinished downloads
// are left out.
func radianceFilesGone(dir string, inRepo map[string]bool) []string {
	var gone []string
	filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || !d.Type().IsRegular() || strings.HasSuffix(p, atomicfile.PartSuffix) {
			return nil
		}
		rel, err := filepath.Rel(dir, p)
		if err != nil {
			return nil
		}
		rel = filepath.ToSlash(rel)
		if !inRepo[rel] {
			gone = append(gone, rel)
		}
		return nil
	})
	return gone
}

// forgetRadianceCard drops the cached model card and config files of a
// repo, which the instance dialog reads its settings from.
func (s *Server) forgetRadianceCard(repo string, files []modelsource.RepoFile) {
	if s.presets == nil {
		return
	}
	base := strings.TrimRight(s.hfSiteBase(), "/") + "/" + repo + "/raw/main/"
	s.presets.Forget(base + "README.md")
	for _, f := range files {
		if radianceConfigFileName(f.Path) {
			s.presets.Forget(base + f.Path)
		}
	}
}

// radianceUpdateView is what the radiance_update partial renders.
type radianceUpdateView struct {
	Rel     string
	Repo    string
	State   string
	Hashing string
	Pct     float64
	Changed []updateFile
	Missing []string
	Bytes   int64
	Err     string
	// Running are the instances that run the model now: they keep the
	// old files until they start again.
	Running []string
	// Configs is set when a changed file is a config file that the
	// instance dialog may read settings from.
	Configs bool
}

// radianceUpdateViewOf is the state of rel's check. running are the
// instances that run the model now.
func radianceUpdateViewOf(rel string, u *modelUpdate, running []string) radianceUpdateView {
	u.mu.Lock()
	v := radianceUpdateView{Rel: rel, State: u.state, Hashing: u.hashing, Changed: u.changed, Missing: u.missing, Err: u.err, Running: running}
	if u.total > 0 {
		v.Pct = float64(u.done) / float64(u.total) * 100
	}
	u.mu.Unlock()
	if t, ok := radianceUpdateTargetOf(rel); ok {
		v.Repo = t.Repo
	}
	for _, f := range v.Changed {
		v.Bytes += f.Size
		if radianceConfigFileName(f.Path) {
			v.Configs = true
		}
	}
	return v
}

// radianceUpdateJSON is a check's state in the API.
type radianceUpdateJSON struct {
	Path    string                   `json:"path"`
	Repo    string                   `json:"repo"`
	State   string                   `json:"state"`
	Changed []radianceUpdateFileJSON `json:"changed"`
	Missing []string                 `json:"missing"`
	Error   string                   `json:"error,omitempty"`
}

type radianceUpdateFileJSON struct {
	Path      string `json:"path"`
	SizeBytes int64  `json:"size_bytes"`
	New       bool   `json:"new"`
}

// renderRadianceUpdate answers an update route: for htmx the whole
// Radiance models section, whose row shows the check (radiance_models),
// and otherwise the check's state.
func (s *Server) renderRadianceUpdate(w http.ResponseWriter, r *http.Request, rel string, u *modelUpdate) {
	if isHTMX(r) {
		respondHTML(w)
		s.renderPartial(w, "radiance_models", s.radianceModelsView())
		return
	}
	v := radianceUpdateViewOf(rel, u, nil)
	out := radianceUpdateJSON{Path: v.Rel, Repo: v.Repo, State: v.State, Missing: append([]string{}, v.Missing...),
		Changed: []radianceUpdateFileJSON{}, Error: v.Err}
	for _, f := range v.Changed {
		out.Changed = append(out.Changed, radianceUpdateFileJSON{Path: f.Path, SizeBytes: f.Size, New: f.Role == "new"})
	}
	respondJSON(w, out)
}
