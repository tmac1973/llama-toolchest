package huggingface

import (
	"context"
	"crypto/sha256"
	"crypto/tls"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/tmac1973/llama-toolchest/internal/atomicfile"
	"github.com/tmac1973/llama-toolchest/internal/broadcast"
	"github.com/tmac1973/llama-toolchest/internal/filehash"
	"github.com/tmac1973/llama-toolchest/internal/redact"

	"github.com/tmac1973/llama-toolchest/internal/models"
	"github.com/tmac1973/llama-toolchest/internal/modelsource"
)

// DownloadStatus tracks progress of a model download.
type DownloadStatus struct {
	ID              string `json:"id"`
	ModelID         string `json:"model_id"`
	Filename        string `json:"filename"`
	BytesDownloaded int64  `json:"bytes_downloaded"`
	TotalBytes      int64  `json:"total_bytes"`
	SpeedBPS        int64  `json:"speed_bps"`
	Status          string `json:"status"` // "downloading", "complete", "failed", "cancelled"
	Error           string `json:"error,omitempty"`
}

type download struct {
	cancel context.CancelFunc

	// done is closed when the run goroutine has fully exited. Cancel and
	// Start's terminal-entry eviction wait on it (bounded), so nothing
	// races a goroutine that hasn't noticed its cancelled context yet —
	// neither a resume opening the same .part file, nor a test's TempDir
	// cleanup racing run's MkdirAll.
	done chan struct{}

	// Fan-out to multiple subscribers. History size 1 means the current
	// state is retained: replayed to new subscribers (so they see where we
	// are immediately) and queryable via last() for ListActive/PendingBytes.
	bc *broadcast.Broadcaster[DownloadStatus]

	// destRoot replaces the downloader's models dir for this download,
	// and onDone replaces its completion callback (see StartTo). Both are
	// unset for ordinary LLM downloads. onDone holds one callback per
	// StartTo call for the file: two generation sets can share a file, and
	// each must hear when it is done. Guarded by Downloader.mu.
	destRoot string
	onDone   []FileDoneFunc
	// destDir, when set, is the exact folder the file is saved in, in
	// place of <root>/<models.SafeModelID(modelID)> (see StartInto).
	destDir string
	// revision is the repository revision to download from (StartToAt);
	// empty for the default branch.
	revision string

	// parts are set for a file that the repository has in parts, which
	// the download puts together (see StartJoined).
	parts []Part

	// expectedBytes is the size the caller gave to Start, StartTo or
	// StartToAt. For a sharded download it is the size of all shards
	// together.
	expectedBytes int64

	// rec is how to start this download again after a restart, and
	// running is true until run ends. While running, rec is in the
	// list of running downloads on disk (see interrupted.go). Guarded
	// by Downloader.mu.
	rec     Interrupted
	running bool
}

func (dl *download) broadcast(status DownloadStatus) {
	dl.bc.Broadcast(status)
}

func (dl *download) subscribe() chan DownloadStatus {
	return dl.bc.Subscribe()
}

func (dl *download) unsubscribe(ch chan DownloadStatus) {
	dl.bc.Unsubscribe(ch)
}

// last returns the most recent status (zero value before the first broadcast).
func (dl *download) last() DownloadStatus {
	s, _ := dl.bc.Last()
	return s
}

// FileDoneFunc is called when a StartTo download finishes successfully,
// with the downloaded file's path and size.
type FileDoneFunc func(path string, sizeBytes int64)

// CompletionFunc is called when a download finishes successfully.
// filename is the name the file was saved under (see models.LocalGGUFName).
type CompletionFunc func(source, downloadID, modelID, filename string, sizeBytes int64)

// Downloader manages resumable GGUF downloads from HuggingFace.
// Provider supplies the per-source parts of a download: where a file
// lives and how to authenticate for it. The rest of the downloader —
// resume, shard handling, disk accounting, progress — is the same
// whichever host the bytes come from.
type Provider struct {
	// URL returns the download URL for one file in a repository.
	URL func(modelID, filename string) string
	// RevisionURL returns the URL for one file at a given revision (a
	// commit SHA); nil when the source cannot name one.
	RevisionURL func(modelID, revision, filename string) string
	// Token is the bearer token for this source, empty for anonymous.
	Token string
}

type Downloader struct {
	dataDir    string
	modelsDir  string
	onComplete CompletionFunc

	// providers is keyed by modelsource source id. A download names its
	// source; an unknown or empty one falls back to HuggingFace, which is
	// what every download recorded before this existed came from.
	providers map[string]Provider

	// hashes, when set, receives the SHA-256 of every file the
	// downloader finishes, worked out as the file is written.
	hashes *filehash.Store

	// linger is how long a finished download stays in the active map,
	// so late subscribers can read its last status. Tests shorten it.
	linger time.Duration
	// lingerHook, when set, replaces the linger sleep: it gets the
	// cleanup of a finished download and calls it when it chooses. Only
	// tests set it, to run the cleanup at a known moment.
	lingerHook func(cleanup func())

	mu     sync.Mutex
	active map[string]*download
	// expected maps a file's final path to the SHA-256 the host gave for
	// it. A download that does not match is discarded rather than put in
	// place. Set by ExpectSHA256; only updates use it.
	expected map[string]string
	// sizes maps a file's final path to its size, for files the caller
	// knows one by one. Set by ExpectSize; it is what lets the shards of
	// a split model be checked, since a download only gets their total.
	sizes map[string]int64
	// failed holds the last status of each download that failed, keyed by
	// download ID, until the user dismisses it or the download is started
	// again. The download itself leaves active 30 seconds after it ends;
	// without this its error would go with it.
	failed map[string]DownloadStatus

	// runningPath is the file that lists the running downloads, so that
	// they can start again after a restart (see interrupted.go). Empty
	// keeps no list.
	runningPath string
}

func NewDownloader(dataDir, modelsDir, token string) *Downloader {
	d := &Downloader{
		dataDir:   dataDir,
		modelsDir: modelsDir,
		active:    make(map[string]*download),
		failed:    make(map[string]DownloadStatus),
		providers: make(map[string]Provider),
		expected:  make(map[string]string),
		sizes:     make(map[string]int64),
		linger:    30 * time.Second,
	}
	if dataDir != "" {
		d.runningPath = filepath.Join(dataDir, runningFileName)
	}
	d.providers[modelsource.SourceHuggingFace] = Provider{
		URL:         func(modelID, filename string) string { return hfDownloadURL(modelID, filename) },
		RevisionURL: hfRevisionURL,
		Token:       token,
	}
	return d
}

// SetProviderToken updates one source's credential in place, keeping its
// URL builder. Used when a token is saved in Settings; in-flight
// downloads pick it up on their next file, since the provider is read
// per file rather than captured for the whole job.
func (d *Downloader) SetProviderToken(source, token string) {
	d.mu.Lock()
	defer d.mu.Unlock()
	p, ok := d.providers[source]
	if !ok {
		return
	}
	p.Token = token
	d.providers[source] = p
}

// RegisterProvider adds or replaces the provider for a source.
func (d *Downloader) RegisterProvider(source string, p Provider) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.providers[source] = p
}

// provider returns the provider for a source, falling back to
// HuggingFace so an empty source keeps behaving as it always did.
func (d *Downloader) provider(source string) Provider {
	d.mu.Lock()
	defer d.mu.Unlock()
	if p, ok := d.providers[source]; ok && p.URL != nil {
		return p
	}
	return d.providers[modelsource.SourceHuggingFace]
}

func hfDownloadURL(modelID, filename string) string {
	return (&Client{}).DownloadURL(modelID, filename)
}

func hfRevisionURL(modelID, revision, filename string) string {
	return SiteURL + "/" + modelID + "/resolve/" + revision + "/" + filename
}

// fileURL is where a download of one file comes from: the source's
// default branch, or the download's revision when it names one.
func (p Provider) fileURL(modelID, revision, filename string) string {
	if revision != "" && p.RevisionURL != nil {
		return p.RevisionURL(modelID, revision, filename)
	}
	return p.URL(modelID, filename)
}

// SetHashStore makes the downloader record the SHA-256 of each file it
// finishes.
func (d *Downloader) SetHashStore(s *filehash.Store) {
	d.hashes = s
}

// ExpectSHA256 sets the hash the next download of the file at finalPath
// must have. A file that does not match is deleted and the download
// fails, so a bad transfer never replaces a working file.
func (d *Downloader) ExpectSHA256(finalPath, sha string) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.expected[finalPath] = sha
}

// ExpectSize sets the size the next download of the file at finalPath
// must have, in the same way as the size given to Start for a single
// file: a finished file of another size is downloaded again, and a
// download of another size is discarded. Use it for the shards of a
// split model, whose own sizes Start does not get.
func (d *Downloader) ExpectSize(finalPath string, size int64) {
	if size <= 0 {
		return
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	d.sizes[finalPath] = size
}

// expectedSize returns the size set by ExpectSize for a file, or
// fallback when there is none.
func (d *Downloader) expectedSize(finalPath string, fallback int64) int64 {
	d.mu.Lock()
	defer d.mu.Unlock()
	if size, ok := d.sizes[finalPath]; ok {
		return size
	}
	return fallback
}

// forgetSize removes the size set by ExpectSize once a file is done.
func (d *Downloader) forgetSize(finalPath string) {
	d.mu.Lock()
	defer d.mu.Unlock()
	delete(d.sizes, finalPath)
}

// SetOnComplete registers a callback invoked when a download finishes.
func (d *Downloader) SetOnComplete(fn CompletionFunc) {
	d.onComplete = fn
}

// Start begins a download in the background. Returns the download ID.
// expectedBytes is a caller-provided size hint (from the HF tree API) so the
// in-flight reservation in AvailableForDownload is accurate from the moment
// Start returns, before the download goroutine has done its own HEAD. Pass 0
// when the size is unknown.
func (d *Downloader) Start(ctx context.Context, source, modelID, filename string, expectedBytes int64) (string, error) {
	return d.startDl(startReq{source: source, modelID: modelID, filename: filename, expectedBytes: expectedBytes})
}

// StartTo downloads one file into <destRoot>/<models.SafeModelID(modelID)>/<filename>
// instead of the models dir, and calls onDone instead of the downloader's
// completion callback, so the file is never registered as a language
// model. Used for the generation backends' model files. The download ID
// starts with "gen--" so it never collides with an LLM download. If the
// file is already downloading, StartTo returns that download's ID with an
// error and adds onDone to it, so it is still called when the file is done.
//
// owner is the caller's note of who gets the file. It is kept with the
// download, and Interrupted gives it back after a restart, so the caller
// can make onDone again (see Resume).
func (d *Downloader) StartTo(source, modelID, filename, destRoot string, expectedBytes int64, onDone FileDoneFunc, owner string) (string, error) {
	return d.StartToAt(source, modelID, "", filename, destRoot, expectedBytes, onDone, owner)
}

// StartToAt is StartTo from one revision of the repository (a commit
// SHA), so a pinned model set downloads the files it was tested with even
// after the repository changes. Sources that cannot name a revision use
// their default branch. A sharded GGUF named by any shard downloads all
// its shards, as with Start.
func (d *Downloader) StartToAt(source, modelID, revision, filename, destRoot string, expectedBytes int64, onDone FileDoneFunc, owner string) (string, error) {
	return d.startDl(startReq{source: source, modelID: modelID, revision: revision, filename: filename, expectedBytes: expectedBytes,
		idPrefix: startToPrefix, destRoot: destRoot, onDone: onDone, owner: owner})
}

// StartInto downloads one file from a repository into destDir itself,
// not into that repository's own folder, and calls onDone instead of the
// downloader's completion callback. It is how a vision projector
// published in another repository is saved beside the model that uses it.
// The download ID starts with "mmproj--".
func (d *Downloader) StartInto(source, modelID, filename, destDir string, expectedBytes int64, onDone FileDoneFunc, owner string) (string, error) {
	return d.StartIntoAt(source, modelID, "", filename, destDir, expectedBytes, onDone, owner)
}

// StartIntoAt is StartInto from one revision of the repository (a commit
// SHA). A pinned draft head published in another repository is saved
// beside the model that uses it, at the commit the set was tested with.
func (d *Downloader) StartIntoAt(source, modelID, revision, filename, destDir string, expectedBytes int64, onDone FileDoneFunc, owner string) (string, error) {
	if destDir == "" {
		return "", errors.New("no destination folder")
	}
	return d.startDl(startReq{source: source, modelID: modelID, revision: revision, filename: filename, expectedBytes: expectedBytes,
		idPrefix: "mmproj--", destDir: destDir, onDone: onDone, owner: owner})
}

// FilePath is where StartTo puts a file.
// A renamed GGUF ("*.gguf_file") is saved as "*.gguf"; see
// models.LocalGGUFName.
func FilePath(destRoot, modelID, filename string) string {
	return filepath.Join(destRoot, models.SafeModelID(modelID), models.LocalGGUFName(filename))
}

// startToPrefix starts the IDs of the downloads of StartTo.
const startToPrefix = "gen--"

// StartToID is the ID that StartTo gives the download of a file. All shards
// of a split GGUF have the ID of the first one.
func StartToID(modelID, filename string) string {
	return startToPrefix + fileID(modelID, models.ExpandShards(filename)[0])
}

// fileID names a file of a repository in a download ID. It has no slashes,
// so it can go into a URL. It uses the local name, so the ID matches the
// model ID that the file is registered under once it is saved.
func fileID(modelID, filename string) string {
	return models.SafeModelID(modelID) + "--" + SafeFileID(models.LocalGGUFName(filename))
}

// Status returns the latest status of a download still held by the
// downloader (in progress, finished within the last 30 seconds, or
// failed and not yet dismissed).
func (d *Downloader) Status(downloadID string) (DownloadStatus, bool) {
	d.mu.Lock()
	defer d.mu.Unlock()
	dl, ok := d.active[downloadID]
	if !ok {
		s, ok := d.failed[downloadID]
		return s, ok
	}
	return dl.last(), true
}

// ListFailed returns the downloads that failed and are not yet
// dismissed, sorted by ID.
func (d *Downloader) ListFailed() []DownloadStatus {
	d.mu.Lock()
	defer d.mu.Unlock()
	out := make([]DownloadStatus, 0, len(d.failed))
	for _, s := range d.failed {
		out = append(out, s)
	}
	slices.SortFunc(out, func(a, b DownloadStatus) int { return strings.Compare(a.ID, b.ID) })
	return out
}

// DismissFailed forgets a failed download. It reports whether there was
// one to forget.
func (d *Downloader) DismissFailed(downloadID string) bool {
	d.mu.Lock()
	defer d.mu.Unlock()
	_, ok := d.failed[downloadID]
	delete(d.failed, downloadID)
	// It can still be in the active map for the linger time (forgetLater).
	if dl := d.active[downloadID]; dl != nil && dl.last().Status == "failed" {
		delete(d.active, downloadID)
	}
	return ok
}

// startReq is what a download is started with. onDone and owner go
// together: owner is the note from which the caller can make onDone
// again after a restart.
type startReq struct {
	source, modelID, revision, filename string
	parts                               []Part
	expectedBytes                       int64
	idPrefix, destRoot, destDir         string
	onDone                              FileDoneFunc
	owner                               string
}

func (d *Downloader) startDl(req startReq) (string, error) {
	source, modelID, revision, expectedBytes := req.source, req.modelID, req.revision, req.expectedBytes
	idPrefix, destRoot, destDir, onDone := req.idPrefix, req.destRoot, req.destDir, req.onDone
	// Any shard of a split GGUF starts the whole set, so every shard maps
	// to the set's first shard: one ID, one download. Without this, two
	// shards of one set start two downloads that write the same files.
	filename := models.ExpandShards(req.filename)[0]
	downloadID := idPrefix + fileID(modelID, filename)

	d.mu.Lock()
	// A new attempt replaces the error of the last one.
	delete(d.failed, downloadID)
	if existing, exists := d.active[downloadID]; exists {
		if s := existing.last(); s.Status == "downloading" {
			if onDone != nil {
				existing.onDone = append(existing.onDone, onDone)
			}
			if req.owner != "" && !slices.Contains(existing.rec.Owners, req.owner) {
				existing.rec.Owners = append(existing.rec.Owners, req.owner)
				d.saveRunningLocked()
			}
			d.mu.Unlock()
			return downloadID, errors.New("download already in progress")
		}
		// Terminal entry still inside its 30s late-subscriber grace window —
		// evict it so a paused/failed download can be resumed immediately.
		delete(d.active, downloadID)
		d.mu.Unlock()
		// Wait (bounded) for the old goroutine to fully exit before
		// spawning a replacement: its terminal status means it's at the
		// end of run(), but until done closes it may still hold the
		// .part file the new goroutine is about to open. (nil guard:
		// entries deserialized or constructed without a goroutine.)
		if existing.done != nil {
			select {
			case <-existing.done:
			case <-time.After(5 * time.Second):
			}
		}
		d.mu.Lock()
	}

	dlCtx, cancel := context.WithCancel(context.Background())
	dl := &download{
		cancel:        cancel,
		done:          make(chan struct{}),
		bc:            broadcast.New[DownloadStatus](1, 16),
		destRoot:      destRoot,
		destDir:       destDir,
		revision:      revision,
		parts:         req.parts,
		expectedBytes: expectedBytes,
	}
	if onDone != nil {
		dl.onDone = []FileDoneFunc{onDone}
	}
	dl.rec = d.interruptedRecord(downloadID, req, filename)
	dl.running = true
	// Seed the status so PendingBytes counts this download immediately,
	// before run() reports its first progress tick.
	dl.broadcast(DownloadStatus{
		ID:         downloadID,
		ModelID:    modelID,
		Filename:   filename,
		TotalBytes: expectedBytes,
		Status:     "downloading",
	})
	d.active[downloadID] = dl
	d.saveRunningLocked()
	d.mu.Unlock()

	go d.run(dlCtx, source, downloadID, modelID, filename, dl)

	return downloadID, nil
}

// Subscribe returns a channel that receives progress updates for a download.
// The current status is sent immediately. Call Unsubscribe when done.
func (d *Downloader) Subscribe(downloadID string) (chan DownloadStatus, bool) {
	d.mu.Lock()
	dl, ok := d.active[downloadID]
	d.mu.Unlock()
	if !ok {
		return nil, false
	}
	return dl.subscribe(), true
}

// Unsubscribe removes a progress subscriber.
func (d *Downloader) Unsubscribe(downloadID string, ch chan DownloadStatus) {
	d.mu.Lock()
	dl, ok := d.active[downloadID]
	d.mu.Unlock()
	if ok {
		dl.unsubscribe(ch)
	}
}

// ListActive returns the latest status of all in-progress downloads.
func (d *Downloader) ListActive() []DownloadStatus {
	d.mu.Lock()
	defer d.mu.Unlock()
	var out []DownloadStatus
	for _, dl := range d.active {
		if s := dl.last(); s.Status == "downloading" {
			out = append(out, s)
		}
	}
	return out
}

// PendingBytes returns the sum of remaining bytes across all active downloads.
// Used by AvailableForDownload to reserve space for in-flight downloads so a
// second download started while a first is still running sees the correct
// post-completion free space, not the current free space.
func (d *Downloader) PendingBytes() int64 {
	d.mu.Lock()
	defer d.mu.Unlock()
	var pending int64
	for _, dl := range d.active {
		s := dl.last()
		if s.Status != "downloading" {
			continue
		}
		remaining := s.TotalBytes - s.BytesDownloaded
		if remaining > 0 {
			pending += remaining
		}
	}
	return pending
}

// FreeBytes returns the free space on the filesystem hosting modelsDir.
func (d *Downloader) FreeBytes() int64 {
	return freeBytesAt(d.modelsDir)
}

// AvailableForDownload returns how many bytes a new download is allowed to
// consume: free disk minus the safety margin minus the bytes already reserved
// by in-flight downloads. Returns -1 when free space can't be determined, so
// callers can distinguish "unknown" from "actually full" — we don't want a
// failed statfs to falsely ghost every download button. A non-negative result
// is clamped to zero (genuinely no room).
func (d *Downloader) AvailableForDownload() int64 {
	free := d.FreeBytes()
	if free < 0 {
		return -1
	}
	avail := free - DiskSafetyMarginBytes - d.PendingBytes()
	if avail < 0 {
		return 0
	}
	return avail
}

// Cancel stops an active download.
func (d *Downloader) Cancel(downloadID string) error {
	d.mu.Lock()
	dl, ok := d.active[downloadID]
	d.mu.Unlock()

	if !ok {
		return fmt.Errorf("no active download: %s", downloadID)
	}

	dl.cancel()
	// Join the goroutine (bounded): when Cancel returns, the download has
	// actually stopped touching the filesystem — not merely been asked
	// to. The chunk loop and the HTTP request both watch the context, so
	// exit is prompt; the timeout only guards a wedged transfer.
	if dl.done != nil {
		select {
		case <-dl.done:
		case <-time.After(5 * time.Second):
		}
	}
	return nil
}

func (d *Downloader) run(ctx context.Context, source, downloadID, modelID, filename string, dl *download) {
	defer close(dl.done)
	// However it ends (complete, paused, cancelled or failed), it is no
	// longer a download to start again after a restart.
	defer d.stopRunning(dl)
	// Cancelled before we ever ran (pause immediately after resume, or a
	// test's admission-only Start): report the terminal status and exit
	// without side effects — in particular before the MkdirAll below,
	// which otherwise races whoever is cleaning the directory up.
	if ctx.Err() != nil {
		dl.broadcast(DownloadStatus{ID: downloadID, ModelID: modelID, Filename: filename, Status: "cancelled"})
		go d.forgetLater(downloadID, dl)
		return
	}
	// Keep in active map briefly so late subscribers can see final status
	defer func() { go d.forgetLater(downloadID, dl) }()

	sendProgress := func(status DownloadStatus) {
		dl.broadcast(status)
	}
	// fail reports a failure, logs it and keeps it in d.failed, so it can
	// still be seen after the download leaves the active map.
	fail := func(file, msg string) {
		status := DownloadStatus{ID: downloadID, ModelID: modelID, Filename: file, Status: "failed", Error: msg}
		slog.Warn("download failed", "model", modelID, "file", file, "error", msg)
		d.mu.Lock()
		d.failed[downloadID] = status
		d.mu.Unlock()
		sendProgress(status)
	}

	// Expand sharded files: "model-00001-of-00005.gguf" → all 5 parts
	filenames := models.ExpandShards(filename)

	// Setup directory under the configured models dir (which may live
	// outside dataDir if ModelsDir is set), or the download's own root.
	modelDir := d.modelDir(modelID, dl.destRoot, dl.destDir)
	if err := os.MkdirAll(modelDir, 0o755); err != nil {
		fail(filename, fmt.Sprintf("creating model directory: %v", err))
		return
	}

	// Get combined total size via HEAD requests for accurate progress
	var combinedTotal int64
	if len(filenames) > 1 {
		combinedTotal = d.fetchCombinedSize(ctx, source, modelID, dl.revision, filenames)
	}

	// The caller's size is the file's own size only when there is one
	// file. For shards it is the total of all of them, which says nothing
	// about any one shard, so shards are checked only against sizes set
	// by ExpectSize.
	var wantSize int64
	if len(filenames) == 1 {
		wantSize = dl.expectedBytes
	}

	// Download each file (single file or all shards sequentially)
	var totalDownloaded int64
	for i, fn := range filenames {
		select {
		case <-ctx.Done():
			sendProgress(DownloadStatus{ID: downloadID, ModelID: modelID, Filename: fn, Status: "cancelled"})
			return
		default:
		}

		label := fn
		if len(filenames) > 1 {
			label = fmt.Sprintf("%s [%d/%d]", fn, i+1, len(filenames))
		}

		var downloaded int64
		var err error
		if len(dl.parts) > 0 {
			downloaded, err = d.downloadJoined(ctx, source, downloadID, modelID, fn, modelDir, dl)
		} else {
			downloaded, err = d.downloadFile(ctx, source, downloadID, modelID, fn, label, modelDir, totalDownloaded, combinedTotal, wantSize, dl)
		}
		if err != nil {
			// A mid-file cancellation surfaces as ctx.Err() from downloadFile —
			// report it as "cancelled" like the between-files check above, not
			// as a failure.
			if errors.Is(err, context.Canceled) {
				sendProgress(DownloadStatus{ID: downloadID, ModelID: modelID, Filename: label, Status: "cancelled"})
				return
			}
			fail(label, err.Error())
			return
		}
		totalDownloaded += downloaded
	}

	sendProgress(DownloadStatus{
		ID:              downloadID,
		ModelID:         modelID,
		Filename:        filename,
		BytesDownloaded: totalDownloaded,
		TotalBytes:      combinedTotal,
		Status:          "complete",
	})

	slog.Info("download complete", "model", modelID, "file", filename, "shards", len(filenames), "size", totalDownloaded)

	d.mu.Lock()
	onDone := slices.Clone(dl.onDone)
	d.mu.Unlock()
	if len(onDone) > 0 {
		for _, f := range onDone {
			f(filepath.Join(modelDir, models.LocalGGUFName(filenames[0])), totalDownloaded)
		}
	} else if d.onComplete != nil {
		d.onComplete(source, downloadID, modelID, models.LocalGGUFName(filenames[0]), totalDownloaded)
	}
}

// forgetLater removes a finished download from the active map after the
// linger time. It removes the entry only if it is still this download: a
// restart of the same file inside the linger time puts a new entry under
// the same ID, and that one must stay.
func (d *Downloader) forgetLater(downloadID string, dl *download) {
	cleanup := func() {
		d.mu.Lock()
		if d.active[downloadID] == dl {
			delete(d.active, downloadID)
		}
		d.mu.Unlock()
	}
	if d.lingerHook != nil {
		d.lingerHook(cleanup)
		return
	}
	time.Sleep(d.linger)
	cleanup()
}

// fetchCombinedSize does HEAD requests to get the total size of all shard files.
func (d *Downloader) fetchCombinedSize(ctx context.Context, source, modelID, revision string, filenames []string) int64 {
	client := &http.Client{Timeout: 30 * time.Second}
	p := d.provider(source)
	var total int64
	for _, fn := range filenames {
		dlURL := p.fileURL(modelID, revision, fn)
		req, err := http.NewRequestWithContext(ctx, "HEAD", dlURL, nil)
		if err != nil {
			continue
		}
		if p.Token != "" {
			req.Header.Set("Authorization", "Bearer "+p.Token)
		}
		resp, err := client.Do(req)
		if err != nil {
			continue
		}
		resp.Body.Close()
		if resp.ContentLength > 0 {
			total += resp.ContentLength
		}
	}
	return total
}

// downloadFile downloads a single file, reporting progress with a base offset for multi-shard tracking.
// wantSize is the file's size when the caller knows it, otherwise 0; a
// size set by ExpectSize takes its place.
// Returns the number of bytes downloaded for this file.
func (d *Downloader) downloadFile(ctx context.Context, source, downloadID, modelID, filename, label, modelDir string,
	baseDownloaded, combinedTotal, wantSize int64, dl *download) (int64, error) {

	sendProgress := func(status DownloadStatus) {
		dl.broadcast(status)
	}

	// A renamed GGUF ("*.gguf_file") is saved as "*.gguf", so llama.cpp
	// and the model scan see it; the URL keeps the repository's name.
	local := models.LocalGGUFName(filename)
	partPath := filepath.Join(modelDir, local+atomicfile.PartSuffix)
	finalPath := filepath.Join(modelDir, local)
	wantSize = d.expectedSize(finalPath, wantSize)

	// Ensure subdirectories exist (for files like "Q8_0/model.gguf")
	if err := os.MkdirAll(filepath.Dir(finalPath), 0o755); err != nil {
		return 0, fmt.Errorf("creating model directory: %w", err)
	}

	// Check for existing partial download
	var existingSize int64
	partInfo, partErr := os.Stat(partPath)
	if partErr == nil {
		existingSize = partInfo.Size()
	}

	// Skip if already downloaded. A .part file beside a finished one is
	// an update of it (see the Models tab's Update): the new version is
	// downloaded into the .part and replaces the old file when complete.
	//
	// A finished file whose size is not the size the caller expects (one
	// copied in by hand, or from an older version of the repository) is
	// downloaded again in the same way. The old file is not removed
	// first: it stays in place until the new one is complete and checked,
	// so a failed or cancelled download leaves the user with what they
	// had. The .part left by such a download makes the next attempt
	// resume it as an update.
	if info, err := os.Stat(finalPath); err == nil && partErr != nil {
		if wantSize <= 0 || info.Size() == wantSize {
			d.forgetSize(finalPath)
			return info.Size(), nil
		}
		slog.Info("downloading a file again: its size on disk is not the expected size",
			"path", finalPath, "size", info.Size(), "expected", wantSize)
	}

	// A .part of the expected size already holds the whole file: an
	// earlier download finished, but the rename did not happen. Asking
	// for the bytes after its end would only get an error. A .part larger
	// than the expected size cannot be the file, so it is started again.
	if wantSize > 0 && existingSize == wantSize {
		return d.finishWholePart(partPath, finalPath, filename, existingSize, wantSize)
	}
	if wantSize > 0 && existingSize > wantSize {
		slog.Info("partial download is larger than the expected size; starting it again",
			"path", partPath, "size", existingSize, "expected", wantSize)
		existingSize = 0
	}

	p := d.provider(source)
	fileURL := p.fileURL(modelID, dl.revision, filename)
	resp, err := openFile(ctx, p, fileURL, existingSize)
	if err != nil {
		return 0, err
	}
	defer resp.Body.Close()

	// With no expected size, a complete .part shows up here instead: the
	// host refuses the range with 416. If the file's size is the size of
	// the .part, the .part is the whole file. Hugging Face gives that
	// size in the 416 answer for small files, but its CDN does not for
	// large ones, so then a HEAD request asks for it.
	if resp.StatusCode == http.StatusRequestedRangeNotSatisfiable && existingSize > 0 {
		total, ok := unsatisfiedRangeTotal(resp)
		if !ok {
			total, ok = d.headSize(ctx, p, fileURL)
		}
		if ok && total == existingSize {
			return d.finishWholePart(partPath, finalPath, filename, existingSize, wantSize)
		}
	}

	if err := fileStatusError(resp, source, modelID, p); err != nil {
		return 0, err
	}

	// Whether the body is the whole file or just the tail we asked for
	// cannot be decided from the status code alone. ModelScope answers a
	// ranged request with 200 plus a Content-Range header rather than the
	// 206 the RFC requires (see modelscope.DownloadURL), and reading that
	// as "the server ignored my Range" would truncate the partial file
	// below and write only the tail into it — a corrupt model that looks
	// complete. A Content-Range header means partial, whatever the status.
	fileTotal := resp.ContentLength
	if modelsource.ResponseIsPartial(resp) {
		fileTotal += existingSize
	} else {
		existingSize = 0
	}

	// Use file-level total if we don't have a combined total
	reportTotal := combinedTotal
	if reportTotal == 0 {
		reportTotal = fileTotal
	}

	flags := os.O_CREATE | os.O_WRONLY
	if existingSize > 0 {
		flags |= os.O_APPEND
	} else {
		flags |= os.O_TRUNC
	}

	f, err := os.OpenFile(partPath, flags, 0o644)
	if err != nil {
		return 0, err
	}
	defer f.Close()

	// The hash covers the whole file, so a resumed download first reads
	// back the part already on disk.
	hasher := sha256.New()
	if existingSize > 0 {
		if err := hashPrefix(hasher, partPath, existingSize); err != nil {
			return 0, err
		}
	}

	copied, err := copyBody(ctx, io.MultiWriter(f, hasher), resp.Body, func(copied, bps int64) {
		sendProgress(DownloadStatus{
			ID:              downloadID,
			ModelID:         modelID,
			Filename:        label,
			BytesDownloaded: baseDownloaded + existingSize + copied,
			TotalBytes:      reportTotal,
			SpeedBPS:        bps,
			Status:          "downloading",
		})
	})
	downloaded := existingSize + copied
	if err != nil {
		return downloaded, err
	}

	f.Close()
	return downloaded, d.finishPart(partPath, finalPath, filename, hex.EncodeToString(hasher.Sum(nil)), downloaded, wantSize)
}

// openFile asks for a file from offset to its end. The caller closes the
// answer's body, and checks its status (fileStatusError).
func openFile(ctx context.Context, p Provider, fileURL string, offset int64) (*http.Response, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, fileURL, nil)
	if err != nil {
		return nil, err
	}
	if p.Token != "" {
		req.Header.Set("Authorization", "Bearer "+p.Token)
	}
	if offset > 0 {
		req.Header.Set("Range", fmt.Sprintf("bytes=%d-", offset))
	}
	resp, err := fileClient.Do(req)
	if err != nil {
		// After a redirect the URL can be a CDN's presigned one, whose
		// signature must not reach the log or the page.
		return nil, redact.Error(err)
	}
	return resp, nil
}

// fileStatusError is the error for an answer that has no file in it, nil
// for one that has.
func fileStatusError(resp *http.Response, source, modelID string, p Provider) error {
	if resp.StatusCode == http.StatusOK || resp.StatusCode == http.StatusPartialContent {
		return nil
	}
	if source == "" || source == modelsource.SourceHuggingFace {
		return statusError(resp, modelID, p.Token != "")
	}
	return fmt.Errorf("download server returned HTTP %d", resp.StatusCode)
}

// copyBody copies body to w until body or ctx ends. About twice a second it
// calls report with the bytes copied so far and the speed since the last
// call. It returns how many bytes it copied.
func copyBody(ctx context.Context, w io.Writer, body io.Reader, report func(copied, bps int64)) (int64, error) {
	buf := make([]byte, 256*1024)
	var copied, lastCopied int64
	lastReport := time.Now()
	for {
		if err := ctx.Err(); err != nil {
			return copied, err
		}
		n, readErr := body.Read(buf)
		if n > 0 {
			if _, err := w.Write(buf[:n]); err != nil {
				return copied, err
			}
			copied += int64(n)
		}
		if since := time.Since(lastReport); since >= 500*time.Millisecond {
			report(copied, int64(float64(copied-lastCopied)/since.Seconds()))
			lastReport, lastCopied = time.Now(), copied
		}
		if errors.Is(readErr, io.EOF) {
			return copied, nil
		}
		if readErr != nil {
			return copied, readErr
		}
	}
}

// fileClient fetches file contents. It has no timeout, because a large
// file can take hours.
//
// It uses HTTP/1.1 only. Over HTTP/2, Go puts all downloads from one
// host on a single connection, and from Hugging Face's CDN that is slow
// and uneven: one file at a time got 3 to 80 MB/s, and of two files at
// once, one often got about 1 MB/s. With HTTP/1.1 each file has its own
// connection, and each got 90 to 180 MB/s on the same link.
var fileClient = &http.Client{Transport: http1Transport()}

// http1Transport returns a copy of http.DefaultTransport (proxy settings
// and timeouts included) that does not use HTTP/2.
//
// Setting Protocols alone is not enough: Clone first sets up HTTP/2 on
// the default transport, so the copy's TLS config still offers "h2" to
// the server. The server then answers in HTTP/2, which this transport
// cannot read. So the TLS config offers only HTTP/1.1.
func http1Transport() *http.Transport {
	t := http.DefaultTransport.(*http.Transport).Clone()
	var protos http.Protocols
	protos.SetHTTP1(true)
	t.Protocols = &protos
	if t.TLSClientConfig == nil {
		t.TLSClientConfig = &tls.Config{}
	}
	t.TLSClientConfig.NextProtos = []string{"http/1.1"}
	t.TLSNextProto = map[string]func(string, *tls.Conn) http.RoundTripper{}
	return t
}

// finishPart checks a complete .part file against the expected hash and
// size, and puts it in place of the final file. A .part that fails a
// check is removed.
func (d *Downloader) finishPart(partPath, finalPath, filename, sha string, size, wantSize int64) error {
	d.mu.Lock()
	want, checked := d.expected[finalPath]
	delete(d.expected, finalPath)
	delete(d.sizes, finalPath)
	d.mu.Unlock()
	if checked && want != sha {
		os.Remove(partPath)
		if _, err := os.Stat(finalPath); err != nil {
			return fmt.Errorf("%s does not match the repository's checksum; the download was deleted", filename)
		}
		return fmt.Errorf("%s does not match the repository's checksum; the old file was kept", filename)
	}
	if wantSize > 0 && size != wantSize {
		os.Remove(partPath)
		return fmt.Errorf("%s is %d bytes, but %d bytes were expected; the download was discarded", filename, size, wantSize)
	}
	if err := os.Rename(partPath, finalPath); err != nil {
		return err
	}
	if d.hashes != nil {
		if err := d.hashes.Record(finalPath, sha); err != nil {
			slog.Warn("file hash not saved", "path", finalPath, "error", err)
		}
	}
	return nil
}

// finishWholePart puts in place a .part that already holds the whole
// file, for example when the rename after a complete download failed.
// It hashes the file and runs the same checks as a download.
func (d *Downloader) finishWholePart(partPath, finalPath, filename string, size, wantSize int64) (int64, error) {
	slog.Info("partial download is already complete; checking it", "path", partPath, "size", size)
	hasher := sha256.New()
	if err := hashPrefix(hasher, partPath, size); err != nil {
		return 0, err
	}
	return size, d.finishPart(partPath, finalPath, filename, hex.EncodeToString(hasher.Sum(nil)), size, wantSize)
}

// headSize returns a file's size from a HEAD request. Only a 200 answer
// counts: the length of an error page is not the file's size.
func (d *Downloader) headSize(ctx context.Context, p Provider, url string) (int64, bool) {
	req, err := http.NewRequestWithContext(ctx, "HEAD", url, nil)
	if err != nil {
		return 0, false
	}
	if p.Token != "" {
		req.Header.Set("Authorization", "Bearer "+p.Token)
	}
	resp, err := (&http.Client{Timeout: 30 * time.Second}).Do(req)
	if err != nil {
		return 0, false
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK || resp.ContentLength <= 0 {
		return 0, false
	}
	return resp.ContentLength, true
}

// unsatisfiedRangeTotal returns the file size a 416 answer gives in its
// "Content-Range: bytes */N" header.
func unsatisfiedRangeTotal(resp *http.Response) (int64, bool) {
	rest, ok := strings.CutPrefix(resp.Header.Get("Content-Range"), "bytes */")
	if !ok {
		return 0, false
	}
	n, err := strconv.ParseInt(rest, 10, 64)
	return n, err == nil
}

// hashPrefix adds the first n bytes of the file at path to h.
func hashPrefix(h io.Writer, path string, n int64) error {
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()
	_, err = io.CopyN(h, f, n)
	return err
}
