package api

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"

	"github.com/tmac1973/llama-toolchest/internal/strata"
)

// Updates of Strata's image. The shared code moves an instance to the newest
// version and back (managedEngine.changeImage), and the save prepares the
// model with that version before anything stops (strata_save.go). Here is
// what only Strata has: the way to the tested version, because Strata
// publishes more versions than toolchest tests, and the removal of old
// images, which take several GB each.

// strataTested is the image of the tested version for an instance.
func (s *Server) strataTested(inst strata.Instance) string {
	return strata.Image(strata.TestedVersion, s.strataFlavor(inst))
}

// handleStrataTested moves an instance to the version that toolchest was
// tested with.
func (s *Server) handleStrataTested(w http.ResponseWriter, r *http.Request) {
	e := s.strataEngine
	inst, ok := e.requested(w, r)
	if !ok {
		return
	}
	image, err := s.strataTested(inst), e.hasReleases(inst)
	if err == nil && image == inst.Image {
		err = conflictf("%s has the tested version already.", e.name(inst.ID))
	}
	if err != nil {
		writeInstanceError(w, r, err)
		return
	}
	e.moveTo(w, r, inst, image)
}

// offerVersions fills in what the row offers beside the newest version, and
// what it asks before each change.
func (s *Server) offerVersions(row *strataRow) {
	inst, releases := row.Instance, s.strataEngine.kind.Releases(row.Instance)
	// An instance that moved to a GPU of another kind has an image before
	// that does not run there.
	if gpu, ok := s.strataGPU(inst); ok && strata.CheckImage(inst.PrevImage, gpu) != nil {
		row.PrevLabel = ""
	}
	tested := releases.ImageVersion(s.strataTested(inst))
	if releases.NewerVersion(inst.Image, []string{tested}) != "" && row.Update != strata.TestedVersion {
		row.Tested = strata.TestedVersion
	}
	if row.Update != "" {
		row.UpdateAsk = row.changeAsk("Update "+inst.ID+" to Strata "+row.Update+"?", row.Update != strata.TestedVersion)
	}
	if row.Tested != "" {
		row.TestedAsk = row.changeAsk("Change "+inst.ID+" to Strata "+row.Tested+"?", false)
	}
	if row.PrevLabel != "" {
		row.RollBackAsk = row.changeAsk("Go back to "+row.PrevLabel+"?", false)
	}
}

// changeAsk is the question before the instance gets another version. It is
// "" when there is nothing to think about: a tested version, and nothing
// runs.
func (r strataRow) changeAsk(question string, untested bool) string {
	if !untested && !r.Active() {
		return ""
	}
	if untested {
		question += " llama-toolchest was tested with " + strata.TestedVersion + ", not with this version. Roll back, in the menu, returns to " + r.ImageLabel + "."
	}
	if r.Active() {
		question += " Strata prepares the model first. Then the instance restarts: its model unloads, and requests in progress stop."
	}
	return question
}

// --- the old images ---

// strataOldImages are the images of Strata that no instance uses.
type strataOldImages struct {
	// Images are their names.
	Images []string `json:"images"`
	// Bytes is what the engine says that they take. Images can share parts,
	// so a removal can free less.
	Bytes int64 `json:"size_bytes"`
}

// Versions names the images without the part that all have.
func (v strataOldImages) Versions() string {
	var out []string
	for _, image := range v.Images {
		out = append(out, strings.TrimPrefix(image, strata.ImageRepo+":"))
	}
	return joinAnd(out)
}

func (s *Server) strataOldImages(ctx context.Context) (strataOldImages, error) {
	out := strataOldImages{Images: []string{}}
	images, err := strata.OldImages(ctx, s.engine, s.strata.Instances())
	for _, img := range images {
		out.Bytes += img.Size
		for _, tag := range img.Tags {
			out.Images = append(out.Images, strata.ImageRepo+":"+tag)
		}
	}
	return out, err
}

// removeStrataOldImages deletes the images that no instance uses, and returns
// them. With an error, some can be gone already.
func (s *Server) removeStrataOldImages(ctx context.Context) (strataOldImages, error) {
	// A save has an image for minutes before its instance names it, and no
	// save begins while the lock is held.
	f := &s.strataFiles
	f.mu.Lock()
	defer f.mu.Unlock()
	if len(f.saving) > 0 {
		return strataOldImages{}, conflictf("A Strata instance is being saved now, and it can need one of the images. Try again when that is done.")
	}
	old, err := s.strataOldImages(ctx)
	if err != nil {
		return old, err
	}
	var failed []error
	for _, image := range old.Images {
		if err := s.engine.RemoveImage(ctx, image); err != nil {
			failed = append(failed, fmt.Errorf("the image %s could not be removed: %w", image, err))
		}
	}
	return old, errors.Join(failed...)
}

// handleStrataOldImagesDelete removes the old images. The page gets its tab.
func (s *Server) handleStrataOldImagesDelete(w http.ResponseWriter, r *http.Request) {
	e := s.strataEngine
	if !e.apiReady(w, r) {
		return
	}
	if _, err := e.placement(r.Context()); err != nil {
		writeInstanceError(w, r, err)
		return
	}
	// A client that goes away does not leave half of the work.
	old, err := s.removeStrataOldImages(context.WithoutCancel(r.Context()))
	if len(old.Images) > 0 {
		s.scanStrataLibrary() // the image that scanned it can be gone
	}
	var conflict *radianceConflict
	switch {
	case errors.As(err, &conflict):
		writeInstanceError(w, r, err)
	case err != nil:
		answerError(w, r, http.StatusBadGateway, err)
	case e.forPage(r):
		e.changed(w, r)
	default:
		respondJSON(w, old)
	}
}
