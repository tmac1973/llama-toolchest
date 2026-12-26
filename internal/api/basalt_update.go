package api

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/tmac1973/llama-toolchest/internal/basalt"
	"github.com/tmac1973/llama-toolchest/internal/containerapi"
)

// Updates of a Basalt instance's image, and the way back. Both are saves
// that change only the image: the image is pulled and Basalt checks the
// config with it, before anything stops.

const (
	// basaltTagsTTL is how long the list of published versions is kept, and
	// basaltTagsRetry how long a failed read of it is.
	basaltTagsTTL   = 10 * time.Minute
	basaltTagsRetry = time.Minute
	// basaltTagsWait is how long the dialog waits for the list, and
	// basaltUpdateWait how long an update does.
	basaltTagsWait   = 3 * time.Second
	basaltUpdateWait = 15 * time.Second
)

var errBasaltTagsUnread = errors.New("no answer yet")

// basaltTagCache keeps the published versions of toolchest's Basalt image.
type basaltTagCache struct {
	mu sync.Mutex
	// list is newest first; err is why the last read failed, and at when it
	// ended.
	list []string
	err  error
	at   time.Time
	// reading is closed when the read in progress ends; nil while none is.
	reading chan struct{}
}

// basaltVersions lists the published versions, newest first. An old list
// is read again in the background, and the call waits at most wait for
// that: with 0 it returns what is known. So a machine that is offline does
// not wait at each refresh of the page.
func (s *Server) basaltVersions(wait time.Duration) ([]string, error) {
	c := &s.basaltTags
	c.mu.Lock()
	defer c.mu.Unlock()
	keep := basaltTagsTTL
	if c.err != nil {
		keep = basaltTagsRetry
	}
	if c.at.IsZero() || time.Since(c.at) >= keep {
		if c.reading == nil {
			c.reading = make(chan struct{})
			go s.readBasaltVersions()
		}
		reading := c.reading
		c.mu.Unlock()
		if wait > 0 {
			select {
			case <-reading:
			case <-time.After(wait):
			}
		}
		c.mu.Lock()
	}
	if c.at.IsZero() {
		return nil, errBasaltTagsUnread
	}
	return slices.Clone(c.list), c.err
}

func (s *Server) readBasaltVersions() {
	read := s.testBasalt.tags
	if read == nil {
		read = containerapi.GHCRTags
	}
	repo := strings.TrimPrefix(basalt.ImageRepo, "ghcr.io/")
	tags, err := read(context.Background(), repo)
	c := &s.basaltTags
	c.mu.Lock()
	defer c.mu.Unlock()
	c.list, c.err, c.at = basalt.Versions(tags), err, time.Now()
	close(c.reading)
	c.reading = nil
}

// changeBasaltImage moves an instance to the newest version of toolchest's
// image, or with rollback to the image it had before. The page follows the
// save in the dialog, which shows a refusal with the settings to change.
// Without htmx it runs to the end, as an edit does.
func (s *Server) changeBasaltImage(w http.ResponseWriter, r *http.Request, old basalt.Instance, rollback bool) {
	image := old.PrevImage
	if rollback && image == "" {
		writeInstanceError(w, r, conflictf("Basalt instance %s has no image to go back to.", old.ID))
		return
	}
	if !rollback {
		if basalt.ImageVersion(old.Image) == "" {
			writeInstanceError(w, r, conflictf("Basalt instance %s uses the image %s, which toolchest cannot update. Edit the instance to choose another image.", old.ID, old.Image))
			return
		}
		versions, err := s.basaltVersions(basaltUpdateWait)
		if err != nil {
			answerError(w, r, http.StatusBadGateway, fmt.Errorf("the published versions of Basalt could not be read: %w", err))
			return
		}
		version := basalt.NewerVersion(old.Image, versions)
		if version == "" {
			writeInstanceError(w, r, conflictf("Basalt instance %s has the newest image already.", old.ID))
			return
		}
		image = basalt.ImageRepo + ":" + version
	}
	asked := old
	asked.Image = image
	if _, err := s.completeBasalt(asked, old); err != nil {
		writeInstanceError(w, r, err)
		return
	}
	job := &basaltSaveJob{Phase: basaltSaveImage, Asked: asked, OriginalID: old.ID, ImageOnly: true}
	if isHTMX(r) {
		s.followBasaltSave(w, job, old)
		return
	}
	s.answerBasaltSave(w, r, job, old)
}
