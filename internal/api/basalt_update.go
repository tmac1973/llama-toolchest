package api

import (
	"context"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/tmac1973/llama-toolchest/internal/basalt"
	"github.com/tmac1973/llama-toolchest/internal/containerapi"
)

// Updates of a Basalt instance's image, and the way back. Both are saves
// that change only the image: the image is pulled and Basalt checks the
// config with it, before anything stops.

const (
	// basaltTagsWait is how long the dialog waits for the list of the
	// published versions, and basaltUpdateWait how long an update does.
	basaltTagsWait   = 3 * time.Second
	basaltUpdateWait = 15 * time.Second
)

// basaltVersions lists the published versions, newest first. It waits at
// most wait for a new list, when the one it has is old.
func (s *Server) basaltVersions(wait time.Duration) ([]string, error) {
	return s.basaltTags.get(context.Background(), wait, func(ctx context.Context) ([]string, error) {
		read := s.testBasalt.tags
		if read == nil {
			read = containerapi.GHCRTags
		}
		tags, err := read(ctx, strings.TrimPrefix(basalt.ImageRepo, "ghcr.io/"))
		return basalt.Versions(tags), err
	})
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
