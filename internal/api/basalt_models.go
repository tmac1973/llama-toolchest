package api

import (
	"context"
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
	"github.com/tmac1973/llama-toolchest/internal/basalt"
	"github.com/tmac1973/llama-toolchest/internal/models"
	"github.com/tmac1973/llama-toolchest/internal/modelsource"
)

// Basalt models (#1010) are packs: one .basalt file, or a few for a very
// large model (see basalt.ModelFile). They are downloaded from Hugging Face
// into <models>/basalt/<Owner>--<repo>/. The LLM scan skips that folder.

// basaltTarget names a pack of a Hugging Face repo by its first file.
type basaltTarget struct {
	Repo string `json:"repo"`
	File string `json:"file"`
}

// Path is where the pack is in the basalt folder, as a model entry's File.
func (t basaltTarget) Path() string { return models.SafeModelID(t.Repo) + "/" + t.File }

func (t basaltTarget) check() error {
	if !validHubRepo(t.Repo) {
		return fmt.Errorf("%q is not a Hugging Face repo (Owner/name)", t.Repo)
	}
	if !filepath.IsLocal(t.File) || path.Clean(t.File) != t.File || strings.Contains(t.File, `\`) || !strings.HasSuffix(t.File, basalt.FileSuffix) {
		return fmt.Errorf("%q is not a %s file of a repo", t.File, basalt.FileSuffix)
	}
	return nil
}

// basaltTargetOf is the target of a pack on disk. ok is false for a pack
// that is not in the folder of a repo, such as one copied by hand.
func basaltTargetOf(file string) (t basaltTarget, ok bool) {
	dir, name, _ := strings.Cut(file, "/")
	t = basaltTarget{Repo: models.ModelIDFromSafe(dir), File: name}
	return t, t.check() == nil && t.Path() == file
}

// basaltDownload is a download started since toolchest started: the pack's
// files in the repo, and the downloader's ID for each ("" for a file that
// was already in place).
type basaltDownload struct {
	Target basaltTarget
	Files  []modelsource.RepoFile
	IDs    []string
}

func (s *Server) basaltModelsDir() string {
	cfg := s.cfgCopy()
	return basalt.ModelsDir(cfg.ModelsPath())
}

func (s *Server) basaltFilesOnDisk() []basalt.ModelFile {
	cfg := s.cfgCopy()
	return basalt.ListModelFiles(cfg.ModelsPath())
}

// basaltRepoPacks lists the packs of a Hugging Face repo, each with its
// files.
func (s *Server) basaltRepoPacks(ctx context.Context, repo string) ([]basaltDownload, error) {
	files, err := s.repoFiles(ctx, repo, "main")
	if err != nil {
		return nil, err
	}
	byName := map[string]modelsource.RepoFile{}
	var names []string
	for _, f := range files {
		if strings.HasSuffix(f.Path, basalt.FileSuffix) {
			byName[f.Path] = f
			names = append(names, f.Path)
		}
	}
	var out []basaltDownload
	for _, pack := range basalt.Packs(names) {
		d := basaltDownload{Target: basaltTarget{Repo: repo, File: pack[0]}}
		for _, name := range pack {
			d.Files = append(d.Files, byName[name])
		}
		out = append(out, d)
	}
	return out, nil
}

// startBasaltDownload starts the downloads of a pack's missing files. A
// pack that is downloading already keeps its downloads.
func (s *Server) startBasaltDownload(ctx context.Context, t basaltTarget) error {
	if err := t.check(); err != nil {
		return err
	}
	if s.basaltPackView(basaltPack{basaltTarget: t}).State == downloadRunning {
		return nil
	}
	packs, err := s.basaltRepoPacks(ctx, t.Repo)
	if err != nil {
		return err
	}
	i := slices.IndexFunc(packs, func(d basaltDownload) bool { return d.Target == t })
	if i < 0 {
		return fmt.Errorf("%s has no pack %s", t.Repo, t.File)
	}
	d := packs[i]
	d.IDs, err = s.startRepoFiles(s.basaltModelsDir(), wantedFiles(t.Repo, d.Files), downloadOwner{Kind: ownerBasalt, Basalt: &t}, "Basalt", nil)
	if err != nil {
		return err
	}
	s.basaltDLs.Set(t.Path(), d)
	slog.Info("Basalt model download started", "repo", t.Repo, "file", t.File, "files", len(d.Files))
	return nil
}

// basaltPack is a pack that can be downloaded.
type basaltPack struct {
	basaltTarget
	// SizeBytes and Parts are the size and the number of its files, 0 when
	// not known.
	SizeBytes int64
	Parts     int
}

// basaltPackView is a pack with its download state, for the page and the
// API.
type basaltPackView struct {
	basaltPack
	State   string
	Percent int
	Error   string
	// OnDisk is what is there of an unfinished pack, in bytes.
	OnDisk int64
	// Disk is the pack on the disk, empty when nothing of it is there.
	Disk basalt.ModelFile
	// Larger is set when the pack is larger than this machine's VRAM and
	// RAM together.
	Larger bool
}

// StatusURL is where the partial polls its state.
func (v basaltPackView) StatusURL() string {
	return "/api/basalt/models/status?" + url.Values{"repo": {v.Repo}, "file": {v.File}}.Encode()
}

// Download is the state for the model_download partial.
func (v basaltPackView) Download() modelDownload {
	vals, _ := hxVals("repo", v.Repo, "file", v.File) // fails only for a key without a value
	parts := ""
	if v.Parts > 1 {
		parts = " and its other parts"
	}
	return modelDownload{Engine: "basalt", State: v.State, Percent: v.Percent, Error: v.Error,
		SizeBytes: v.SizeBytes, OnDisk: v.OnDisk, StatusURL: v.StatusURL(), Vals: vals,
		Tip:     "Download " + v.File + parts + " into the folder basalt of the models folder.",
		DoneTip: "Opens the Basalt tab of the Models page, where you can add the model to an instance.",
		DoneURL: "/models#basalt",
	}
}

// basaltPackJSON is a pack's download state in the API.
type basaltPackJSON struct {
	basaltTarget
	// Path is what a model of an instance has as its file.
	Path      string `json:"path"`
	State     string `json:"state"`
	Percent   int    `json:"percent"`
	SizeBytes int64  `json:"size_bytes,omitempty"`
	Error     string `json:"error,omitempty"`
}

// JSON is the pack in the API.
func (v basaltPackView) JSON() basaltPackJSON {
	return basaltPackJSON{basaltTarget: v.basaltTarget, Path: v.Path(), State: v.State, Percent: v.Percent, SizeBytes: v.SizeBytes, Error: v.Error}
}

func (s *Server) basaltPackView(p basaltPack) basaltPackView {
	return s.basaltPackViews([]basaltPack{p})[0]
}

// basaltPackViews works out each pack's state, from its downloads and the
// files on disk.
func (s *Server) basaltPackViews(packs []basaltPack) []basaltPackView {
	root, machine := s.basaltModelsDir(), s.basaltMachine()
	out := make([]basaltPackView, len(packs))
	states := make([]repoFilesState, len(packs))
	for i, p := range packs {
		out[i] = basaltPackView{basaltPack: p, State: downloadMissing}
		if d, ok := s.basaltDLs.Get(p.Path()); ok {
			states[i] = s.repoFilesState(root, wantedFiles(p.Repo, d.Files), d.IDs)
			out[i].SizeBytes, out[i].Parts = states[i].Total, len(d.Files)
		}
	}
	disk := map[string]basalt.ModelFile{} // after repoFilesState, which says why
	for _, f := range s.basaltFilesOnDisk() {
		disk[f.Path] = f
	}
	for i := range out {
		v, st := &out[i], states[i]
		f, there := disk[v.Path()]
		v.Disk = f
		switch {
		case st.Downloading:
			v.State, v.Percent = downloadRunning, st.Percent()
		case st.Error != "":
			v.State, v.Error = downloadFailed, st.Error
		case there && (f.Unfinished || len(f.Files) < v.Parts):
			v.State, v.OnDisk, v.Percent = downloadUnfinished, f.SizeBytes, percentOnDisk(f.SizeBytes, v.SizeBytes)
		case there:
			v.State, v.Percent = downloadDone, 100
		}
		v.Larger = machine.TooSmall(v.SizeBytes)
	}
	return out
}

// basaltMachine is the memory that a pack is compared with: the largest
// Blackwell GPU, since an instance uses one, and the RAM. A size that is
// not known is 0.
type basaltMachine struct{ VRAMBytes, RAMBytes int64 }

func (s *Server) basaltMachine() basaltMachine {
	m := basaltMachine{RAMBytes: int64(s.hostRAMMiB()) << 20}
	for _, g := range s.gpuReadings() {
		if g.Arch == basaltArch {
			m.VRAMBytes = max(m.VRAMBytes, int64(g.VRAMTotalMiB)<<20)
		}
	}
	return m
}

// Known reports whether both sizes are known.
func (m basaltMachine) Known() bool { return m.VRAMBytes > 0 && m.RAMBytes > 0 }

// TooSmall reports whether a pack of this size is larger than the VRAM and
// the RAM together.
func (m basaltMachine) TooSmall(size int64) bool {
	return m.Known() && size > m.VRAMBytes+m.RAMBytes
}

// --- the Download Models page ---

// handleBasaltModelCatalog is the Download Models page's Basalt tab: the
// tested packs, and the search of Hugging Face.
func (s *Server) handleBasaltModelCatalog(w http.ResponseWriter, r *http.Request) {
	if !s.basaltAPIReady(w, r) {
		return
	}
	curated := basalt.CuratedModels()
	packs := make([]basaltPack, len(curated))
	for i, c := range curated {
		packs[i] = basaltPack{basaltTarget: basaltTarget{Repo: c.Repo, File: c.File}, SizeBytes: c.SizeBytes}
	}
	type row struct {
		Tested basaltFileChoice
		Pack   basaltPackView
	}
	// A tested pack may also be somewhere else in the folder, copied there
	// by hand.
	there := map[string]bool{}
	for _, f := range s.basaltFilesOnDisk() {
		if c, ok := basalt.FindCurated(f.Path, f.SizeBytes); ok && !f.Unfinished {
			there[c.ID] = true
		}
	}
	var rows []row
	for i, v := range s.basaltPackViews(packs) {
		if v.State == downloadMissing && there[curated[i].ID] {
			v.State = downloadDone
		}
		rows = append(rows, row{Tested: basaltFileChoice{Curated: curated[i]}, Pack: v})
	}
	respondHTML(w)
	s.renderPartial(w, "basalt_catalog", struct {
		Rows    []row
		Machine basaltMachine
	}{rows, s.basaltMachine()})
}

// handleBasaltRepo lists the packs of a repo (?repo=Owner/name).
func (s *Server) handleBasaltRepo(w http.ResponseWriter, r *http.Request) {
	if !s.basaltAPIReady(w, r) {
		return
	}
	repo := r.URL.Query().Get("repo")
	if !validHubRepo(repo) {
		answerError(w, r, http.StatusBadRequest, fmt.Errorf("%q is not a Hugging Face repo (Owner/name)", repo))
		return
	}
	found, err := s.basaltRepoPacks(r.Context(), repo)
	if err != nil {
		answerError(w, r, http.StatusBadGateway, err)
		return
	}
	var packs []basaltPack
	for _, d := range found {
		p := basaltPack{basaltTarget: d.Target, Parts: len(d.Files)}
		for _, f := range d.Files {
			p.SizeBytes += f.Size
		}
		packs = append(packs, p)
	}
	views := s.basaltPackViews(packs)
	if !isHTMX(r) {
		out := []basaltPackJSON{}
		for _, v := range views {
			out = append(out, v.JSON())
		}
		respondJSON(w, out)
		return
	}
	respondHTML(w)
	s.renderPartial(w, "basalt_repo", struct {
		Repo    string
		Packs   []basaltPackView
		Machine basaltMachine
	}{repo, views, s.basaltMachine()})
}

// handleBasaltModelDownload starts the download of a pack, or resumes it.
// Files already in place are kept.
func (s *Server) handleBasaltModelDownload(w http.ResponseWriter, r *http.Request) {
	if !s.basaltAPIReady(w, r) {
		return
	}
	var t basaltTarget
	if isHTMX(r) {
		if !parseForm(w, r) {
			return
		}
		t = basaltTarget{Repo: r.FormValue("repo"), File: r.FormValue("file")}
	} else if !decodeJSONBody(w, r, &t) {
		return
	}
	if err := t.check(); err != nil {
		answerError(w, r, http.StatusBadRequest, err)
		return
	}
	if err := s.startBasaltDownload(r.Context(), t); err != nil {
		code := http.StatusBadGateway
		if errors.As(err, new(noSpaceError)) {
			code = http.StatusInsufficientStorage
		}
		answerError(w, r, code, err)
		return
	}
	// The downloads list shows the new files without waiting for its poll.
	w.Header().Set("HX-Trigger", "dlPanelRefresh")
	s.writeBasaltPack(w, r, t)
}

// handleBasaltModelStatus is the download state of a pack (?repo=, file=).
func (s *Server) handleBasaltModelStatus(w http.ResponseWriter, r *http.Request) {
	if isHTMX(r) && !s.basaltEnabled() {
		// Switched off while the page polls: the state goes, with its poll.
		respondHTML(w)
		return
	}
	if !s.basaltAPIReady(w, r) {
		return
	}
	t := basaltTarget{Repo: r.URL.Query().Get("repo"), File: r.URL.Query().Get("file")}
	if err := t.check(); err != nil {
		answerError(w, r, http.StatusBadRequest, err)
		return
	}
	s.writeBasaltPack(w, r, t)
}

func (s *Server) writeBasaltPack(w http.ResponseWriter, r *http.Request, t basaltTarget) {
	v := s.basaltPackView(basaltPack{basaltTarget: t})
	if !isHTMX(r) {
		respondJSON(w, v.JSON())
		return
	}
	respondHTML(w)
	s.renderPartial(w, "model_download", v.Download())
}

// --- the Models page ---

// basaltFileRow is one pack in the Models page's Basalt tab.
type basaltFileRow struct {
	basalt.ModelFile
	// Repo is the Hugging Face repo it is from, "" when that is not known,
	// and Name its file there.
	Repo, Name string
	// UsedBy are the instances with a model that loads it.
	UsedBy []string
	// Download is set while the pack is not there in full.
	Download *basaltPackView
	// AddTo are the instances that the menu offers.
	AddTo []string
}

// AddURL opens the dialog on the Server page with the pack as one more
// model of an instance, or of a new one when instance is "".
func (row basaltFileRow) AddURL(instance string) string {
	q := url.Values{"basalt_file": {row.Path}}
	if instance != "" {
		q.Set("basalt_instance", instance)
	}
	return "/server?" + q.Encode() + "#basalt"
}

// basaltFileUsers names the instances with a model that loads file.
func (s *Server) basaltFileUsers(file string) []string {
	var out []string
	for _, inst := range s.basalt.Instances() {
		if slices.ContainsFunc(inst.Models, func(m basalt.ModelEntry) bool { return m.File == file }) {
			out = append(out, inst.ID)
		}
	}
	return out
}

// basaltFileRows lists the packs on disk, and those whose download has no
// file there yet.
func (s *Server) basaltFileRows() []basaltFileRow {
	files := s.basaltFilesOnDisk()
	for _, d := range s.basaltDLs.Values() {
		p := d.Target.Path()
		if slices.ContainsFunc(files, func(f basalt.ModelFile) bool { return f.Path == p }) {
			continue
		}
		switch v := s.basaltPackView(basaltPack{basaltTarget: d.Target}); v.State {
		case downloadRunning, downloadFailed:
			files = append(files, basalt.ModelFile{Path: p, Unfinished: true})
		case downloadDone: // it arrived after files was read
			files = append(files, v.Disk)
		}
	}
	slices.SortFunc(files, func(a, b basalt.ModelFile) int { return strings.Compare(a.Path, b.Path) })
	var ids []string
	for _, inst := range s.basalt.Instances() {
		ids = append(ids, inst.ID)
	}
	rows := make([]basaltFileRow, len(files))
	var packs []basaltPack
	var packRows []*basaltFileRow
	for i, f := range files {
		rows[i] = basaltFileRow{ModelFile: f, Name: f.Path, UsedBy: s.basaltFileUsers(f.Path), AddTo: ids}
		if t, ok := basaltTargetOf(f.Path); ok {
			rows[i].Repo, rows[i].Name = t.Repo, t.File
			packs, packRows = append(packs, basaltPack{basaltTarget: t}), append(packRows, &rows[i])
		}
	}
	for i, v := range s.basaltPackViews(packs) {
		if v.State != downloadDone {
			packRows[i].Download = &v
			continue
		}
		packRows[i].ModelFile = v.Disk // it may be complete only since files was read
	}
	return rows
}

// handleBasaltModels lists the Basalt models; for htmx, the Models page's
// tab.
func (s *Server) handleBasaltModels(w http.ResponseWriter, r *http.Request) {
	if isHTMX(r) {
		respondHTML(w)
		if s.basaltOn() && s.basaltEnabled() {
			s.renderPartial(w, "basalt_models", s.basaltFileRows())
		}
		return
	}
	if !s.basaltAPIReady(w, r) {
		return
	}
	type modelJSON struct {
		Path      string   `json:"path"`
		Repo      string   `json:"repo,omitempty"`
		SizeBytes int64    `json:"size_bytes"`
		UsedBy    []string `json:"used_by"`
		// State is "done", or the state of its download.
		State string `json:"state"`
	}
	out := []modelJSON{}
	for _, row := range s.basaltFileRows() {
		m := modelJSON{Path: row.Path, Repo: row.Repo, SizeBytes: row.SizeBytes, UsedBy: append([]string{}, row.UsedBy...), State: downloadDone}
		if row.Download != nil {
			m.State = row.Download.State
		} else if row.Unfinished {
			m.State = downloadUnfinished
		}
		out = append(out, m)
	}
	respondJSON(w, out)
}

// handleBasaltModelDelete deletes the files of a pack (?path=, as the list
// has it) and stops its download. It is refused while an instance has a
// model that loads the pack.
func (s *Server) handleBasaltModelDelete(w http.ResponseWriter, r *http.Request) {
	if !s.basaltAPIReady(w, r) {
		return
	}
	if err := s.deleteBasaltModel(r.URL.Query().Get("path")); err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			answerError(w, r, http.StatusNotFound, err)
			return
		}
		writeInstanceError(w, r, err)
		return
	}
	if !isHTMX(r) {
		w.WriteHeader(http.StatusNoContent)
		return
	}
	w.Header().Set("HX-Trigger", "dlPanelRefresh")
	s.handleBasaltModels(w, r)
}

func (s *Server) deleteBasaltModel(file string) error {
	// No instance is saved or started in the meantime.
	s.basaltEngine.mu.Lock()
	defer s.basaltEngine.mu.Unlock()
	if users := s.basaltFileUsers(file); len(users) > 0 {
		return conflictf("%s is used by the Basalt instance %s. Remove the model there first.", file, strings.Join(users, ", "))
	}
	// Only a pack of the list is deleted, so file cannot lead elsewhere.
	names := map[string]bool{}
	for _, f := range s.basaltFilesOnDisk() {
		if f.Path == file {
			for _, name := range f.Files {
				names[name] = true
			}
		}
	}
	if d, ok := s.basaltDLs.Get(file); ok {
		s.cancelRunning(d.IDs)
		for _, id := range d.IDs {
			s.downloader.DismissFailed(id)
		}
		for _, f := range d.Files {
			names[basaltTarget{Repo: d.Target.Repo, File: f.Path}.Path()] = true
		}
	}
	if len(names) == 0 {
		return fmt.Errorf("no Basalt model %q: %w", file, fs.ErrNotExist)
	}
	root := s.basaltModelsDir()
	for name := range names {
		p := filepath.Join(root, filepath.FromSlash(name))
		for _, p := range []string{p, p + atomicfile.PartSuffix} {
			if err := os.Remove(p); err != nil && !errors.Is(err, fs.ErrNotExist) {
				return conflictf("could not delete %s: %v", name, err)
			}
		}
	}
	s.basaltDLs.Delete(file)
	// The folders of the repo go once nothing is left in them.
	for dir := path.Dir(file); dir != "."; dir = path.Dir(dir) {
		if os.Remove(filepath.Join(root, filepath.FromSlash(dir))) != nil {
			break
		}
	}
	slog.Info("Basalt model deleted", "file", file)
	return nil
}
