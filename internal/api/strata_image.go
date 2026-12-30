package api

import (
	"context"
	"log/slog"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/tmac1973/llama-toolchest/internal/containerapi"
	"github.com/tmac1973/llama-toolchest/internal/strata"
)

// The first image of Strata. Strata itself says which model files it can
// start, so the image has to be on this machine before the first instance.
// The Strata tab gets it with a button. A later version comes with the save
// that chooses it (strata_update.go).

// strataSizeWait is how long a page waits for the size of the image.
const strataSizeWait = 2 * time.Second

// strataImagePull is the pull of the first image.
type strataImagePull struct {
	mu      sync.Mutex
	pulling bool
	// line is the last line of the pull, and err why it failed.
	line string
	err  error
	// size keeps what the pull downloads, in bytes.
	size imageTags[int64]
}

// strataImageJSON is the image as the API shows it.
type strataImageJSON struct {
	// Image is the one to get, "" when no GPU here can run Strata.
	Image string `json:"image"`
	// Installed is the one that is on this machine, "" when there is none.
	Installed string `json:"installed"`
	// DownloadBytes is the size of the download, 0 when it is not known.
	DownloadBytes int64  `json:"download_bytes,omitempty"`
	Pulling       bool   `json:"pulling"`
	Line          string `json:"line,omitempty"`
	Error         string `json:"error,omitempty"`
	// Old are the images that no instance uses. Only the API shows them here.
	Old *strataOldImages `json:"old,omitempty"`
}

// Version is the version of the image to get.
func (v strataImageJSON) Version() string { return strata.TestedVersion }

// strataFirstImage is the image to get: the tested version for the first GPU
// that Strata runs on, which is the one that scans the library.
func (s *Server) strataFirstImage() string {
	for _, gpu := range s.gpuReadings() {
		if flavor, err := strata.FlavorFor(gpu); err == nil {
			return strata.Image(strata.TestedVersion, flavor)
		}
	}
	return ""
}

// strataImageStatus says which image is here, and what the pull does.
func (s *Server) strataImageStatus(ctx context.Context) (strataImageJSON, error) {
	v := strataImageJSON{Image: s.strataFirstImage()}
	var err error
	if v.Installed, err = strata.InstalledImage(ctx, s.engine, s.gpuReadings()); err != nil {
		return v, err
	}
	p := &s.strataImage
	p.mu.Lock()
	v.Pulling, v.Line = p.pulling, p.line
	if p.err != nil && v.Installed == "" {
		v.Error = p.err.Error()
	}
	p.mu.Unlock()
	if v.Installed == "" && v.Image != "" {
		v.DownloadBytes = s.strataImageSize(v.Image)
	}
	return v, nil
}

// strataImageSize is how much the pull of an image downloads, 0 when the
// registry does not answer.
func (s *Server) strataImageSize(image string) int64 {
	size, _ := s.strataImage.size.get(context.Background(), strataSizeWait, func(ctx context.Context) ([]int64, error) {
		read := s.testStrata.imageSize
		if read == nil {
			read = containerapi.GHCRImageSize
		}
		repo, tag, _ := strings.Cut(strings.TrimPrefix(image, "ghcr.io/"), ":")
		n, err := read(ctx, repo, tag)
		return []int64{n}, err
	})
	if len(size) == 0 {
		return 0
	}
	return size[0]
}

// pullStrataImage starts the pull, unless it runs already. Then the library
// is scanned.
func (s *Server) pullStrataImage(image string) {
	p := &s.strataImage
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.pulling {
		return
	}
	p.pulling, p.line, p.err = true, "", nil
	go func() {
		err := containerapi.EnsureImage(context.Background(), s.engine, image, func(line string) {
			p.mu.Lock()
			defer p.mu.Unlock()
			p.line = line
		})
		if err != nil {
			slog.Warn("could not get the Strata image", "image", image, "error", err)
		} else {
			s.scanStrataLibrary()
		}
		p.mu.Lock()
		defer p.mu.Unlock()
		p.pulling, p.err = false, err
	}()
}

// handleStrataImage answers with the image that is here, and the progress of
// the pull.
func (s *Server) handleStrataImage(w http.ResponseWriter, r *http.Request) {
	if !s.strataEngine.apiReady(w, r) {
		return
	}
	if _, err := s.strataEngine.placement(r.Context()); err != nil {
		writeInstanceError(w, r, err)
		return
	}
	v, err := s.strataImageStatus(r.Context())
	var old strataOldImages
	if err == nil {
		old, err = s.strataOldImages(r.Context())
	}
	if err != nil {
		answerError(w, r, http.StatusBadGateway, err)
		return
	}
	v.Old = &old
	respondJSON(w, v)
}

// handleStrataImagePull gets the image in the background. The page gets its
// tab, which shows the progress.
func (s *Server) handleStrataImagePull(w http.ResponseWriter, r *http.Request) {
	e := s.strataEngine
	if !e.apiReady(w, r) {
		return
	}
	if _, err := e.placement(r.Context()); err != nil {
		writeInstanceError(w, r, err)
		return
	}
	image := s.strataFirstImage()
	if image == "" {
		writeInstanceError(w, r, conflictf("%v", s.strataSupported()))
		return
	}
	s.pullStrataImage(image)
	if e.forPage(r) {
		e.renderSection(w, r)
		return
	}
	v, err := s.strataImageStatus(r.Context())
	if err != nil {
		answerError(w, r, http.StatusBadGateway, err)
		return
	}
	respondJSONStatus(w, http.StatusAccepted, v)
}
