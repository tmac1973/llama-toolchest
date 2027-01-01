package huggingface

import (
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/tmac1973/llama-toolchest/internal/atomicfile"
	"github.com/tmac1973/llama-toolchest/internal/fsutil"
	"github.com/tmac1973/llama-toolchest/internal/jsonstore"
	"github.com/tmac1973/llama-toolchest/internal/models"
)

// runningFileName is the file in the data dir that lists the downloads
// that are running. A download is in it from its start until it ends in
// any way: complete, paused, cancelled or failed. What is still in it
// when toolchest starts was stopped by a restart, and Interrupted gives
// it back so it can start again. A paused download is not in it, so it
// stays paused.
const runningFileName = "downloads-running.json"

// runningVersion is the version of the file's format.
const runningVersion = 1

// Interrupted is one download as it was started, so it can be started
// again after a restart.
type Interrupted struct {
	ID            string `json:"id"`
	Source        string `json:"source,omitempty"`
	ModelID       string `json:"model_id"`
	Revision      string `json:"revision,omitempty"`
	Filename      string `json:"filename"`
	ExpectedBytes int64  `json:"expected_bytes,omitempty"`
	IDPrefix      string `json:"id_prefix,omitempty"`
	DestRoot      string `json:"dest_root,omitempty"`
	DestDir       string `json:"dest_dir,omitempty"`
	// Owners are the callers' notes of who gets the file (see StartTo).
	// None for a download that goes to the downloader's completion
	// callback (Start).
	Owners []string `json:"owners,omitempty"`
	// Parts are the parts of a file that the repository has in parts (see
	// StartJoined).
	Parts []Part `json:"parts,omitempty"`
	// Files are the sizes and SHA-256 sums the caller set with ExpectSize
	// and ExpectSHA256 for the download's files, by final path.
	Files []InterruptedFile `json:"files,omitempty"`
}

// InterruptedFile is what a file of an interrupted download is checked
// against.
type InterruptedFile struct {
	Path   string `json:"path"`
	Size   int64  `json:"size,omitempty"`
	SHA256 string `json:"sha256,omitempty"`
}

type runningList struct {
	Version   int           `json:"version"`
	Downloads []Interrupted `json:"downloads"`
}

// modelDir is the folder a download saves its files in.
func (d *Downloader) modelDir(modelID, destRoot, destDir string) string {
	if destDir != "" {
		return destDir
	}
	root := d.modelsDir
	if destRoot != "" {
		root = destRoot
	}
	return filepath.Join(root, models.SafeModelID(modelID))
}

// interruptedRecord is how to start req again. filename is the name
// after shard expansion. Called with d.mu held.
func (d *Downloader) interruptedRecord(downloadID string, req startReq, filename string) Interrupted {
	rec := Interrupted{
		ID:            downloadID,
		Source:        req.source,
		ModelID:       req.modelID,
		Revision:      req.revision,
		Filename:      filename,
		Parts:         req.parts,
		ExpectedBytes: req.expectedBytes,
		IDPrefix:      req.idPrefix,
		DestRoot:      req.destRoot,
		DestDir:       req.destDir,
	}
	if req.owner != "" {
		rec.Owners = []string{req.owner}
	}
	dir := d.modelDir(req.modelID, req.destRoot, req.destDir)
	for _, fn := range models.ExpandShards(filename) {
		p := filepath.Join(dir, models.LocalGGUFName(fn))
		size, sha := d.sizes[p], d.expected[p]
		if size > 0 || sha != "" {
			rec.Files = append(rec.Files, InterruptedFile{Path: p, Size: size, SHA256: sha})
		}
	}
	return rec
}

// stopRunning takes a download that has ended off the running list.
func (d *Downloader) stopRunning(dl *download) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if dl.running {
		dl.running = false
		d.saveRunningLocked()
	}
}

// Running reports whether a download still runs. It stays true after the
// status "complete" until the FileDoneFuncs have run, so what they save is
// there once it is false.
func (d *Downloader) Running(downloadID string) bool {
	d.mu.Lock()
	defer d.mu.Unlock()
	dl := d.active[downloadID]
	return dl != nil && dl.running
}

// Idle reports whether no download is running. It turns true only after
// the last download has ended and the running list has been written, so
// nothing more is written to the data folder until the next start.
func (d *Downloader) Idle() bool {
	d.mu.Lock()
	defer d.mu.Unlock()
	for _, dl := range d.active {
		if dl.running {
			return false
		}
	}
	return true
}

// saveRunningLocked writes the running list: every download that is
// running now. Called with d.mu held, after each change to it. A write
// that fails is logged; the downloads go on.
func (d *Downloader) saveRunningLocked() {
	if d.runningPath == "" {
		return
	}
	var list runningList
	list.Version = runningVersion
	for _, dl := range d.active {
		if dl.running {
			list.Downloads = append(list.Downloads, dl.rec)
		}
	}
	if len(list.Downloads) == 0 {
		if err := os.Remove(d.runningPath); err != nil && !errors.Is(err, os.ErrNotExist) {
			slog.Warn("removing the running downloads list", "path", d.runningPath, "error", err)
		}
		return
	}
	slices.SortFunc(list.Downloads, func(a, b Interrupted) int { return strings.Compare(a.ID, b.ID) })
	jsonstore.SaveBestEffort(d.runningPath, list, 0o644, "saving the running downloads list")
}

// Interrupted reads the downloads that were running when toolchest
// stopped. Call it once at start, before any download starts: the first
// start writes the list again with only the downloads running then. A
// list that cannot be read is logged and gives none.
func (d *Downloader) Interrupted() []Interrupted {
	if d.runningPath == "" {
		return nil
	}
	const msg = "the running downloads list cannot be read; no download starts again"
	var list runningList
	if !jsonstore.LoadBestEffort(d.runningPath, &list, msg) {
		return nil
	}
	if list.Version != runningVersion {
		slog.Warn(msg, "path", d.runningPath, "error", fmt.Errorf("version %d, want %d", list.Version, runningVersion))
		return nil
	}
	return list.Downloads
}

// Resume starts an interrupted download again, from the data in its
// .part files, with the sizes and SHA-256 sums it was started with.
// onDone are the callbacks of its owners, made again by the caller, in
// the order of rec.Owners; a download with no owners goes to the
// completion callback.
//
// A .part beside a finished file is an update of that file. Such a .part
// is resumed only when a SHA-256 checks the result, as Update does (see
// startModelUpdate), or one checks each part of a file in parts; without
// that it is started again.
func (d *Downloader) Resume(rec Interrupted, onDone []FileDoneFunc) (string, error) {
	if len(rec.Owners) != len(onDone) {
		return "", fmt.Errorf("download %s has %d owners but %d callbacks", rec.ID, len(rec.Owners), len(onDone))
	}
	for _, f := range rec.Files {
		if f.Size > 0 {
			d.ExpectSize(f.Path, f.Size)
		}
		if f.SHA256 != "" {
			d.ExpectSHA256(f.Path, f.SHA256)
		}
	}
	dir := d.modelDir(rec.ModelID, rec.DestRoot, rec.DestDir)
	for _, fn := range models.ExpandShards(rec.Filename) {
		final := filepath.Join(dir, models.LocalGGUFName(fn))
		part := final + atomicfile.PartSuffix
		if !fsutil.IsFile(final) || !fsutil.IsFile(part) || d.expectedSHA(final) != "" || PartsChecked(rec.Parts) {
			continue
		}
		if err := os.Truncate(part, 0); err != nil {
			return "", fmt.Errorf("starting the update of %s again: %w", final, err)
		}
	}
	req := startReq{
		source: rec.Source, modelID: rec.ModelID, revision: rec.Revision, filename: rec.Filename, parts: rec.Parts,
		expectedBytes: rec.ExpectedBytes, idPrefix: rec.IDPrefix, destRoot: rec.DestRoot, destDir: rec.DestDir,
	}
	if len(onDone) == 0 {
		return d.startDl(req)
	}
	var id string
	for i, fn := range onDone {
		req.onDone, req.owner = fn, rec.Owners[i]
		got, err := d.startDl(req)
		// The second owner joins the download the first one started.
		if err != nil && (i == 0 || got == "") {
			return got, err
		}
		id = got
	}
	return id, nil
}

// expectedSHA is the SHA-256 set by ExpectSHA256 for a final path.
func (d *Downloader) expectedSHA(finalPath string) string {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.expected[finalPath]
}
