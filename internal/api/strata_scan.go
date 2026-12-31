package api

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"sync"
	"time"

	"github.com/tmac1973/llama-toolchest/internal/strata"
)

// The scan of the library: Strata says which model files on the disk it can
// start. It needs an image of Strata on this machine. The answers for files
// that did not change come from a cache, so a scan is cheap after the first
// one.

// errNoStrataImage is the result of a scan before the first image is there.
var errNoStrataImage = errors.New("No Strata image is on this machine yet. Get it on the Strata tab of the Server page.")

// strataLibrary is what the last scan found.
type strataLibrary struct {
	scanner *strata.Scanner

	mu  sync.Mutex
	lib strata.Library
	// at is when the last scan ended, the zero time before the first one, and
	// err is why it failed. lib is then from the scan before it.
	at  time.Time
	err error
	// running is closed when the scan in progress ends; nil when none runs.
	// again asks that scan to look once more, because files changed since it
	// began.
	running chan struct{}
	again   bool
}

// scanStrataLibrary starts a scan in the background, while Strata is on. One
// that runs already looks once more. done is closed at the end.
func (s *Server) scanStrataLibrary() (done <-chan struct{}) {
	on := s.engine != nil && s.strataEngine.enabled()
	l := &s.strataLibrary
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.running != nil {
		l.again = true
		return l.running
	}
	end := make(chan struct{})
	if !on {
		close(end)
		return end
	}
	l.running = end
	go func() {
		defer close(end)
		for more := true; more; {
			lib, err := s.readStrataLibrary(context.Background())
			if err != nil && !errors.Is(err, errNoStrataImage) {
				slog.Warn("Strata could not look at the model library", "error", err)
			}
			l.mu.Lock()
			if l.at, l.err = time.Now(), err; err == nil {
				l.lib = lib
			}
			more, l.again = l.again, false
			if !more {
				l.running = nil
			}
			l.mu.Unlock()
		}
	}()
	return end
}

// readStrataLibrary is one scan.
func (s *Server) readStrataLibrary(ctx context.Context) (strata.Library, error) {
	image, err := strata.InstalledImage(ctx, s.engine, s.gpuReadings())
	if err != nil {
		return strata.Library{}, err
	}
	if image == "" {
		return strata.Library{}, errNoStrataImage
	}
	p, err := s.strataEngine.placement(ctx)
	if err != nil {
		return strata.Library{}, err
	}
	return s.strataLibrary.scanner.Library(ctx, s.engine, p, image, s.registry)
}

// strataLibraryJSON is the library as the API shows it.
type strataLibraryJSON struct {
	strata.Library
	Scanning bool `json:"scanning"`
	// ScannedAt is when the last scan ended, and Error why it failed.
	ScannedAt *time.Time `json:"scanned_at,omitempty"`
	Error     string     `json:"error,omitempty"`
}

// neverSeen reports whether Strata has not looked at the files yet. err is
// from the last scan.
func (v strataLibraryJSON) neverSeen(err error) bool {
	return v.ScannedAt == nil || errors.Is(err, errNoStrataImage)
}

func (l *strataLibrary) json() (out strataLibraryJSON, err error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	out = strataLibraryJSON{Library: l.lib, Scanning: l.running != nil}
	if out.Builds == nil {
		out.Builds, out.Unknown = []strata.Build{}, []strata.UnknownModel{}
	}
	if at := l.at; !at.IsZero() {
		out.ScannedAt = &at
	}
	if l.err != nil {
		out.Error = l.err.Error()
	}
	return out, l.err
}

// handleStrataLibrary answers with what the last scan found; for htmx, the
// model field of the dialog.
func (s *Server) handleStrataLibrary(w http.ResponseWriter, r *http.Request) {
	if !s.strataEngine.apiReady(w, r) {
		return
	}
	if s.strataEngine.forPage(r) {
		s.renderStrataModels(w, r)
		return
	}
	out, _ := s.strataLibrary.json()
	respondJSON(w, out)
}

// handleStrataLibraryScan scans now, and answers at the end.
func (s *Server) handleStrataLibraryScan(w http.ResponseWriter, r *http.Request) {
	if !s.strataEngine.apiReady(w, r) {
		return
	}
	s.scanModels() // a GGUF file that the user copied here is not in the registry yet
	select {
	case <-s.scanStrataLibrary():
	case <-r.Context().Done(): // the scan goes on
		return
	}
	out, err := s.strataLibrary.json()
	if err != nil {
		writeInstanceError(w, r, conflictf("%s", capitalize(err.Error())))
		return
	}
	if s.strataEngine.forPage(r) {
		s.renderStrataModels(w, r)
		return
	}
	respondJSON(w, out)
}
