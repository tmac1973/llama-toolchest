package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"github.com/tmac1973/llama-toolchest/internal/atomicfile"
	"github.com/tmac1973/llama-toolchest/internal/evaluate"
	"github.com/tmac1973/llama-toolchest/internal/models"
	"github.com/tmac1973/llama-toolchest/internal/modelsource"
	"github.com/tmac1973/llama-toolchest/internal/process"
	"github.com/tmac1973/llama-toolchest/internal/radiance"
	"github.com/tmac1973/llama-toolchest/internal/syncmap"
)

// Radiance models (#746) are downloaded from Hugging Face into
// <models>/rad/<Owner>--<repo>/: one .rad file, or every file of a repo
// for a checkpoint folder. The LLM scan skips that folder.

// radModelsDir is where Radiance models are downloaded.
func (s *Server) radModelsDir() string {
	cfg := s.cfgCopy()
	return filepath.Join(cfg.ModelsPath(), models.RadModelsDirName)
}

// radianceTarget is what one download fetches: a file of a repo, or the
// whole repo (File "").
type radianceTarget struct {
	Repo string
	File string
	// Curated is the curated model it was asked for by, if any.
	Curated string
	// Size is the download size when known before the repo is listed: a
	// curated model's, or the one the file list showed.
	Size int64
}

// Whole reports whether the target is a whole repo.
func (t radianceTarget) Whole() bool { return t.File == "" }

// Key is the target's path under the rad folder: the file, or the
// repo's folder. Entries name their model by this path.
func (t radianceTarget) Key() string {
	dir := models.SafeModelID(t.Repo)
	if t.Whole() {
		return dir
	}
	return dir + "/" + t.File
}

// curatedTarget is what a curated model downloads. A curated model of one file has
// it as its Files[0].
func curatedTarget(st radiance.Curated) radianceTarget {
	t := radianceTarget{Repo: st.Repo, Curated: st.ID, Size: int64(st.SizeGiB * (1 << 30))}
	if !st.WholeRepo && len(st.Files) > 0 {
		t.File = st.Files[0]
	}
	return t
}

// radianceDownload is one target's downloads: Files are what it needs,
// IDs the downloader's ID for each ("" for a file that was already in
// place).
type radianceDownload struct {
	Target radianceTarget
	Files  []modelsource.RepoFile
	IDs    []string
}

// radianceDownloads holds the downloads started since toolchest started,
// by target key.
type radianceDownloads struct {
	m syncmap.Map[string, radianceDownload]
}

func (d *radianceDownloads) set(dl radianceDownload) { d.m.Set(dl.Target.Key(), dl) }

func (d *radianceDownloads) get(key string) (radianceDownload, bool) { return d.m.Get(key) }

func (d *radianceDownloads) drop(key string) { d.m.Delete(key) }

func (d *radianceDownloads) all() []radianceDownload { return d.m.Values() }

// radianceRepoFileWanted reports whether a whole-repo download fetches
// a file: not the repo's text files, recipes or tools.
func radianceRepoFileWanted(p string) bool {
	base := path.Base(p)
	switch {
	case base == ".gitattributes", strings.EqualFold(base, "README.md"),
		strings.HasPrefix(strings.ToUpper(base), "LICENSE"), strings.HasSuffix(base, ".recipe"):
		return false
	}
	for _, dir := range strings.Split(path.Dir(p), "/") {
		switch dir {
		case "recipes", "tools", "data":
			return false
		}
	}
	return true
}

// radianceTargetFiles lists the files a target needs from Hugging Face.
func (s *Server) radianceTargetFiles(ctx context.Context, t radianceTarget) ([]modelsource.RepoFile, error) {
	files, err := s.repoFiles(ctx, t.Repo, "main")
	if err != nil {
		return nil, err
	}
	var companions []string
	if !t.Whole() {
		companions = s.radianceCompanions(ctx, t.Repo, t.File)
	}
	var out []modelsource.RepoFile
	for _, f := range files {
		if (t.Whole() && radianceRepoFileWanted(f.Path)) || f.Path == t.File || slices.Contains(companions, f.Path) {
			out = append(out, f)
		}
	}
	if len(out) == 0 {
		if t.Whole() {
			return nil, fmt.Errorf("%s has no model files", t.Repo)
		}
		return nil, fmt.Errorf("%s has no file %s", t.Repo, t.File)
	}
	return out, nil
}

// radianceCompanions lists the repo files that the publisher's serve
// settings for file name, such as a chat template or an expert profile
// (see radianceCardSettings). A download of the file fetches them too,
// and an Update of it checks them. None when the settings cannot be
// read: the model file still downloads.
func (s *Server) radianceCompanions(ctx context.Context, repo, file string) []string {
	c, found, err := s.radianceCardSettings(ctx, repo, file)
	if err != nil || !found {
		if err != nil {
			slog.Debug("radiance serve settings not read; no companion files", "repo", repo, "error", err)
		}
		return nil
	}
	return slices.DeleteFunc(c.Files, func(f string) bool { return f == file })
}

// startRadianceDownload starts the downloads of a target's missing
// files. A target already downloading keeps its downloads.
func (s *Server) startRadianceDownload(ctx context.Context, t radianceTarget) error {
	if !validHubRepo(t.Repo) {
		return fmt.Errorf("%q is not a Hugging Face repo (Owner/name)", t.Repo)
	}
	if !t.Whole() && !filepath.IsLocal(t.File) {
		return fmt.Errorf("%q is not a file of the repo", t.File)
	}
	if v := s.radianceDownloadView(t); v.State == downloadRunning {
		return nil
	}
	files, err := s.radianceTargetFiles(ctx, t)
	if err != nil {
		return err
	}
	ids, err := s.startRepoFiles(s.radModelsDir(), wantedFiles(t.Repo, files), downloadOwner{Kind: ownerRadiance, Target: &t}, "radiance", nil)
	if err != nil {
		return err
	}
	s.radianceDLs.set(radianceDownload{Target: t, Files: files, IDs: ids})
	slog.Info("radiance model download started", "repo", t.Repo, "file", t.File, "files", len(files))
	return nil
}

// radianceDLView is a target's download state, for the status fragment.
type radianceDLView struct {
	Target radianceTarget
	// State is one of the download states (model_download.go).
	State   string
	Percent int
	Error   string
	// SizeBytes is the download's size, 0 when not known, and OnDisk what
	// is there of an unfinished one.
	SizeBytes, OnDisk int64
}

// StatusURL is where the fragment polls its state.
func (v radianceDLView) StatusURL() string {
	q := []string{"repo=" + url.QueryEscape(v.Target.Repo)}
	if v.Target.File != "" {
		q = append(q, "file="+url.QueryEscape(v.Target.File))
	}
	if v.Target.Curated != "" {
		q = append(q, "curated="+url.QueryEscape(v.Target.Curated))
	}
	if v.SizeBytes > 0 {
		q = append(q, "size="+strconv.FormatInt(v.SizeBytes, 10))
	}
	return "/api/radiance/models/status?" + strings.Join(q, "&")
}

// Download is the state for the model_download partial.
func (v radianceDLView) Download() modelDownload {
	what, pairs := v.Target.File, []any{"repo", v.Target.Repo, "file", v.Target.File, "size", v.SizeBytes}
	if v.Target.Whole() {
		what, pairs = "every model file of "+v.Target.Repo, []any{"repo", v.Target.Repo, "whole", "1", "size", v.SizeBytes}
	}
	if v.Target.Curated != "" {
		pairs = []any{"curated", v.Target.Curated}
	}
	vals, _ := hxVals(pairs...) // fails only for a key without a value
	tip := "Download " + what + " into the rad folder of the models folder."
	if v.SizeBytes > 0 {
		tip += " About " + evaluate.FormatBytes(v.SizeBytes) + "."
	}
	return modelDownload{Engine: "radiance", State: v.State, Percent: v.Percent, Error: v.Error,
		SizeBytes: v.SizeBytes, OnDisk: v.OnDisk, StatusURL: v.StatusURL(), Vals: vals, Tip: tip, ShowSize: true,
		DoneTip: "The files are in the rad folder of the models folder.",
	}
}

// radianceDownloadView works out a target's state from its downloads
// and the files on disk.
func (s *Server) radianceDownloadView(t radianceTarget) radianceDLView {
	v := radianceDLView{Target: t, State: downloadMissing, SizeBytes: t.Size}
	root := s.radModelsDir()
	if dl, ok := s.radianceDLs.get(t.Key()); ok {
		st := s.repoFilesState(root, wantedFiles(t.Repo, dl.Files), dl.IDs)
		v.Error, v.SizeBytes, v.Percent = st.Error, st.Total, st.Percent()
		if st.Stopped && v.Error == "" {
			v.Error = "The download was stopped."
		}
		switch {
		case st.Downloading:
			v.State = downloadRunning
			return v
		case v.Error != "":
			v.State = downloadFailed
			return v
		}
	}
	p := filepath.Join(root, filepath.FromSlash(t.Key()))
	if radianceTargetOnDisk(p, t.Whole()) {
		v.State, v.Percent = downloadDone, 100
	} else if n := radiance.UnfinishedBytes(p, t.Whole()); n > 0 {
		v.State, v.OnDisk, v.Percent = downloadUnfinished, n, percentOnDisk(n, v.SizeBytes)
	}
	return v
}

// radianceTargetOnDisk reports whether a download is complete on disk: a
// file with no unfinished part, or a checkpoint folder with no unfinished
// parts in it.
func radianceTargetOnDisk(p string, whole bool) bool {
	if !whole {
		return repoFileInPlace(p, 0)
	}
	return radiance.CheckpointComplete(p)
}

// radianceTargetFromRequest reads a target: a curated model's ID, or repo with
// file (empty for a whole repo). A POST from htmx sends a form and any
// other POST a JSON body, as the instance routes do; a GET has them in
// the query.
func radianceTargetFromRequest(w http.ResponseWriter, r *http.Request) (radianceTarget, bool) {
	var req struct {
		Curated string `json:"curated"`
		// Starter is the old name of curated, still taken.
		Starter string `json:"starter"`
		Repo    string `json:"repo"`
		File    string `json:"file"`
		Whole   bool   `json:"whole"`
		Size    int64  `json:"size"`
	}
	if r.Method != http.MethodGet && !isHTMX(r) {
		if !decodeJSONBody(w, r, &req) {
			return radianceTarget{}, false
		}
	} else {
		if !parseForm(w, r) {
			return radianceTarget{}, false
		}
		req.Curated = r.FormValue("curated")
		req.Starter = r.FormValue("starter")
		req.Repo = strings.TrimSpace(r.FormValue("repo"))
		req.File = r.FormValue("file")
		req.Whole = r.FormValue("whole") == "1" || r.FormValue("whole") == "true"
		req.Size, _ = strconv.ParseInt(r.FormValue("size"), 10, 64)
	}
	if req.Curated == "" {
		req.Curated = req.Starter
	}
	if req.Curated != "" {
		st, ok := radiance.FindCurated(req.Curated)
		if !ok {
			http.Error(w, fmt.Sprintf("unknown curated model %q", req.Curated), http.StatusNotFound)
			return radianceTarget{}, false
		}
		return curatedTarget(st), true
	}
	// A state query names no file for a whole repo (StatusURL); a
	// download must ask for the whole repo in words.
	switch {
	case req.Whole:
		req.File = ""
	case req.File == "" && r.Method != http.MethodGet:
		http.Error(w, "name a file, or ask for the whole repo", http.StatusBadRequest)
		return radianceTarget{}, false
	}
	if !validHubRepo(req.Repo) {
		http.Error(w, fmt.Sprintf("%q is not a Hugging Face repo (Owner/name)", req.Repo), http.StatusBadRequest)
		return radianceTarget{}, false
	}
	return radianceTarget{Repo: req.Repo, File: req.File, Size: req.Size}, true
}

// radianceModelsReady refuses the model routes while Radiance is off.
func (s *Server) radianceModelsReady(w http.ResponseWriter) bool {
	if !s.radianceOn() {
		http.Error(w, radianceOff+".", http.StatusNotFound)
		return false
	}
	return true
}

// handleRadianceModelDownload starts a download: a curated model's file, a
// file of a repo, or a whole repo. Files already in place are kept.
func (s *Server) handleRadianceModelDownload(w http.ResponseWriter, r *http.Request) {
	if !s.radianceModelsReady(w) {
		return
	}
	t, ok := radianceTargetFromRequest(w, r)
	if !ok {
		return
	}
	if err := s.startRadianceDownload(r.Context(), t); err != nil {
		code := http.StatusBadGateway
		if errors.As(err, new(noSpaceError)) {
			code = http.StatusInsufficientStorage
		}
		answerError(w, r, code, err)
		return
	}
	// The downloads list shows the new files without waiting for its poll.
	w.Header().Set("HX-Trigger", "dlPanelRefresh")
	s.writeRadianceDownloadView(w, r, s.radianceDownloadView(t))
}

// handleRadianceModelStatus is a target's download state.
func (s *Server) handleRadianceModelStatus(w http.ResponseWriter, r *http.Request) {
	if !s.radianceModelsReady(w) {
		return
	}
	t, ok := radianceTargetFromRequest(w, r)
	if !ok {
		return
	}
	s.writeRadianceDownloadView(w, r, s.radianceDownloadView(t))
}

// radianceDownloadJSON is a download's state in the API.
type radianceDownloadJSON struct {
	Repo      string `json:"repo"`
	File      string `json:"file,omitempty"`
	Path      string `json:"path"`
	State     string `json:"state"`
	Percent   int    `json:"percent"`
	SizeBytes int64  `json:"size_bytes,omitempty"`
	Error     string `json:"error,omitempty"`
}

// JSON is the download's state in the API.
func (v radianceDLView) JSON() radianceDownloadJSON {
	return radianceDownloadJSON{Repo: v.Target.Repo, File: v.Target.File, Path: v.Target.Key(),
		State: v.State, Percent: v.Percent, SizeBytes: v.SizeBytes, Error: v.Error}
}

func (s *Server) writeRadianceDownloadView(w http.ResponseWriter, r *http.Request, v radianceDLView) {
	if !isHTMX(r) {
		respondJSON(w, v.JSON())
		return
	}
	if v.State == downloadDone {
		// The instance dialog's curated model row picks the file it was
		// waiting for (server.html).
		ev, _ := json.Marshal(map[string]any{"radianceFileReady": map[string]string{
			"file": v.Target.Key(), "label": fmt.Sprintf("%s (%s)", v.Target.Key(), evaluate.FormatBytes(v.SizeBytes)),
		}})
		w.Header().Set("HX-Trigger", string(ev))
	}
	respondHTML(w)
	s.renderPartial(w, "model_download", v.Download())
}

// radianceRepoView feeds the radiance_repo_files partial: a repo's .rad
// files, and the whole repo when it is a checkpoint.
type radianceRepoView struct {
	Repo  string
	Files []radianceDLView
	// Whole is the whole-repo download, nil when the repo is not a
	// checkpoint (no config.json with safetensors beside it).
	Whole *radianceDLView
}

// handleRadianceRepoFiles lists what a repo offers Radiance.
func (s *Server) handleRadianceRepoFiles(w http.ResponseWriter, r *http.Request) {
	if !s.radianceModelsReady(w) {
		return
	}
	repo := strings.Trim(strings.TrimSpace(r.URL.Query().Get("repo")), "/")
	repo = strings.TrimPrefix(repo, "https://huggingface.co/")
	if !validHubRepo(repo) {
		http.Error(w, fmt.Sprintf("%q is not a Hugging Face repo. Type it as Owner/name.", repo), http.StatusBadRequest)
		return
	}
	files, err := s.repoFiles(r.Context(), repo, "main")
	if err != nil {
		http.Error(w, capitalize(err.Error()), http.StatusBadGateway)
		return
	}
	view := radianceRepoView{Repo: repo}
	var config, safetensors bool
	var whole int64
	for _, f := range files {
		switch {
		case strings.HasSuffix(f.Path, ".rad"):
			view.Files = append(view.Files, s.radianceDownloadView(radianceTarget{Repo: repo, File: f.Path, Size: f.Size}))
		case f.Path == "config.json":
			config = true
		case strings.HasSuffix(f.Path, ".safetensors"):
			safetensors = true
		}
		if radianceRepoFileWanted(f.Path) {
			whole += f.Size
		}
	}
	if config && safetensors {
		v := s.radianceDownloadView(radianceTarget{Repo: repo, Size: whole})
		view.Whole = &v
	}
	if !isHTMX(r) {
		out := struct {
			Repo  string                 `json:"repo"`
			Files []radianceDownloadJSON `json:"files"`
			Whole *radianceDownloadJSON  `json:"whole,omitempty"`
		}{Repo: view.Repo, Files: []radianceDownloadJSON{}}
		for _, f := range view.Files {
			out.Files = append(out.Files, f.JSON())
		}
		if view.Whole != nil {
			j := view.Whole.JSON()
			out.Whole = &j
		}
		respondJSON(w, out)
		return
	}
	respondHTML(w)
	s.renderPartial(w, "radiance_repo_files", view)
}

// handleRadianceModelCatalog is the Download Models page's Radiance card:
// the curated models and a box for any repo.
func (s *Server) handleRadianceModelCatalog(w http.ResponseWriter, r *http.Request) {
	if !s.radianceModelsReady(w) {
		return
	}
	type curatedRow struct {
		radiance.Curated
		Download radianceDLView
	}
	var rows []curatedRow
	for _, st := range radiance.CuratedModels() {
		rows = append(rows, curatedRow{Curated: st, Download: s.radianceDownloadView(curatedTarget(st))})
	}
	respondHTML(w)
	s.renderPartial(w, "radiance_catalog", struct {
		Curated []curatedRow
		// Author is the publisher that the search opens with.
		Author string
	}{rows, radianceAuthor})
}

// radianceModelRow is one model in the Models page's Radiance section.
type radianceModelRow struct {
	radiance.ModelFile
	// UsedBy are the instances whose entries load it; Running those of
	// them that run or start.
	UsedBy  []string
	Running []string
	// Downloading is a download of it that is not done.
	Downloading *radianceDLView
	// Repo is the Hugging Face repo it is from, "" for a model with none,
	// such as one converted here. With a repo, the row links to its model
	// card and offers Update (radiance_update.go).
	Repo string
	// Update is its update check, nil when there is none.
	Update *radianceUpdateView
}

// radianceModelsView lists the models on disk and the downloads not yet
// there.
func (s *Server) radianceModelsView() []radianceModelRow {
	var rows []radianceModelRow
	at := map[string]int{}
	cfg := s.cfgCopy()
	for _, f := range radiance.ListModelFiles(cfg.ModelsPath()) {
		at[f.Path] = len(rows)
		rows = append(rows, radianceModelRow{ModelFile: f})
	}
	for _, dl := range s.radianceDLs.all() {
		v := s.radianceDownloadView(dl.Target)
		if v.State != downloadRunning && v.State != downloadFailed && v.State != downloadUnfinished {
			continue
		}
		key := dl.Target.Key()
		i, ok := at[key]
		if !ok {
			i = len(rows)
			at[key] = i
			rows = append(rows, radianceModelRow{ModelFile: radiance.ModelFile{Path: key, IsDir: dl.Target.Whole()}})
		}
		rows[i].Downloading = &v
	}
	if s.radiance != nil {
		for _, inst := range s.radiance.Instances() {
			state := s.radianceStatus(inst.ID).State
			for i := range rows {
				if !radianceInstanceUses(inst, rows[i].Path) || slices.Contains(rows[i].UsedBy, inst.ID) {
					continue
				}
				rows[i].UsedBy = append(rows[i].UsedBy, inst.ID)
				if state == process.StateRunning || state == process.StateStarting {
					rows[i].Running = append(rows[i].Running, inst.ID)
				}
			}
		}
	}
	for i := range rows {
		if t, ok := radianceUpdateTargetOf(rows[i].Path); ok {
			rows[i].Repo = t.Repo
		}
		if u := s.modelUpdateFor(radianceUpdateKey(rows[i].Path)); u != nil {
			v := radianceUpdateViewOf(rows[i].Path, u, rows[i].Running)
			if v.State == "started" && rows[i].Downloading == nil {
				// Neither running nor failed: the new files are in place.
				v.State = "done"
			}
			rows[i].Update = &v
		}
	}
	slices.SortFunc(rows, func(a, b radianceModelRow) int { return strings.Compare(a.Path, b.Path) })
	return rows
}

// radianceInstanceUses reports whether an instance loads the model at
// p (relative to the rad folder): an entry names it, a file in it, or
// the folder it is in.
func radianceInstanceUses(inst radiance.Instance, p string) bool {
	for _, m := range inst.Models {
		if m.File == p || strings.HasPrefix(m.File, p+"/") || strings.HasPrefix(p, m.File+"/") {
			return true
		}
	}
	return false
}

// handleRadianceModels lists the Radiance models; for htmx, the Models
// page section.
func (s *Server) handleRadianceModels(w http.ResponseWriter, r *http.Request) {
	if !s.radianceModelsReady(w) {
		return
	}
	rows := s.radianceModelsView()
	if !isHTMX(r) {
		type modelJSON struct {
			Path        string                `json:"path"`
			SizeBytes   int64                 `json:"size_bytes"`
			IsDir       bool                  `json:"is_dir"`
			UsedBy      []string              `json:"used_by"`
			Running     []string              `json:"running"`
			Downloading *radianceDownloadJSON `json:"downloading,omitempty"`
		}
		out := []modelJSON{}
		for _, row := range rows {
			m := modelJSON{Path: row.Path, SizeBytes: row.SizeBytes, IsDir: row.IsDir,
				UsedBy: append([]string{}, row.UsedBy...), Running: append([]string{}, row.Running...)}
			if row.Downloading != nil {
				j := row.Downloading.JSON()
				m.Downloading = &j
			}
			out = append(out, m)
		}
		respondJSON(w, out)
		return
	}
	respondHTML(w)
	s.renderPartial(w, "radiance_models", rows)
}

// handleRadianceModelDelete deletes a model file or folder (?path=,
// relative to the rad folder), stops its downloads, and removes the
// repo folder once it is empty. Refused while a running instance uses
// it.
func (s *Server) handleRadianceModelDelete(w http.ResponseWriter, r *http.Request) {
	if !s.radianceModelsReady(w) {
		return
	}
	rel := r.URL.Query().Get("path")
	if rel == "" || !filepath.IsLocal(filepath.FromSlash(rel)) || path.Clean(rel) != rel {
		http.Error(w, fmt.Sprintf("%q is not a path in the rad folder", rel), http.StatusBadRequest)
		return
	}
	if s.radiance != nil {
		for _, inst := range s.radiance.Instances() {
			state := s.radianceStatus(inst.ID).State
			if radianceInstanceUses(inst, rel) && (state == process.StateRunning || state == process.StateStarting) {
				http.Error(w, fmt.Sprintf("Instance %s uses %s. Stop it first.", inst.ID, rel), http.StatusConflict)
				return
			}
		}
	}
	for _, dl := range s.radianceDLs.all() {
		key := dl.Target.Key()
		if key != rel && !strings.HasPrefix(key, rel+"/") && !strings.HasPrefix(rel, key+"/") {
			continue
		}
		s.cancelRunning(dl.IDs)
		s.radianceDLs.drop(key)
	}
	root := s.radModelsDir()
	p := filepath.Join(root, filepath.FromSlash(rel))
	if err := os.RemoveAll(p); err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	os.Remove(p + atomicfile.PartSuffix)
	// The repo folder goes once nothing is left in it.
	if dir := filepath.Dir(p); dir != root {
		os.Remove(dir)
	}
	s.dropRadianceUpdate(rel)
	slog.Info("radiance model deleted", "path", rel)
	if !isHTMX(r) {
		w.WriteHeader(http.StatusNoContent)
		return
	}
	s.handleRadianceModels(w, r)
}

// radianceStillDownloading names the first entry file of an instance
// that a download is still fetching, or "".
func (s *Server) radianceStillDownloading(inst radiance.Instance) string {
	for _, dl := range s.radianceDLs.all() {
		if s.radianceDownloadView(dl.Target).State != downloadRunning {
			continue
		}
		for _, m := range inst.Models {
			if radianceInstanceUses(radiance.Instance{Models: []radiance.ModelEntry{m}}, dl.Target.Key()) {
				return m.File
			}
		}
	}
	return ""
}
