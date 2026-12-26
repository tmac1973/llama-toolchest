package api

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"path/filepath"
	"strings"

	"github.com/go-chi/chi/v5"

	"github.com/tmac1973/llama-toolchest/internal/jsonstore"
	"github.com/tmac1973/llama-toolchest/internal/models"
	"github.com/tmac1973/llama-toolchest/internal/radconvert"
)

// What the handlers of the Radiance converter share: the error answers,
// the job lookup, the request body, the image probe, and the check of
// paths and repo names that a client or a job file gives.

// writeConvertError answers a refused converter request: 404 for an
// unknown job, calibration or corpus, 409 for a conflict, an ID in use or a
// read-only store, and a requestError's own status. other is the status of
// every other error. The page gets the text alone.
func writeConvertError(w http.ResponseWriter, r *http.Request, err error, other int) {
	var conflict *radianceConflict
	var refused *requestError
	code := other
	switch {
	case errors.As(err, &refused):
		code = refused.status
	case errors.Is(err, radconvert.ErrNotFound):
		code = http.StatusNotFound
	case errors.As(err, &conflict), errors.Is(err, radconvert.ErrIDTaken), errors.Is(err, jsonstore.ErrReadOnly):
		code = http.StatusConflict
	}
	answerError(w, r, code, err)
}

// hubError is a failed request to Hugging Face, which answers 502.
func hubError(err error) error {
	return &requestError{http.StatusBadGateway, "hugging_face", err.Error()}
}

// hubUnreachable is hubError for an error where Hugging Face did not
// answer. Another error, such as a refused token, stays as it is.
func hubUnreachable(err error) error {
	var noAnswer *url.Error
	if errors.As(err, &noAnswer) {
		return hubError(err)
	}
	return err
}

// readConvertBody decodes the JSON body of a request, at most limit bytes,
// into v. An empty body is io.EOF.
func readConvertBody(w http.ResponseWriter, r *http.Request, limit int64, v any) error {
	err := json.NewDecoder(http.MaxBytesReader(w, r.Body, limit)).Decode(v)
	switch {
	case err == nil, errors.Is(err, io.EOF):
		return err
	case isTooLarge(err):
		return tooLargeError(limit)
	}
	return badRequest("invalid_json", "invalid JSON: %v", err)
}

// decodeConvertBody is readConvertBody that answers a failure: 413 for a
// body over limit, else 400. The handler should return when it is false.
func decodeConvertBody(w http.ResponseWriter, r *http.Request, limit int64, v any) bool {
	err := readConvertBody(w, r, limit, v)
	if errors.Is(err, io.EOF) {
		err = errors.New("the request has no body")
	}
	if err != nil {
		writeConvertError(w, r, err, http.StatusBadRequest)
		return false
	}
	return true
}

// convertJob returns the job that the route's {id} names. When there is
// none it answers 404 and returns false.
func (s *Server) convertJob(w http.ResponseWriter, r *http.Request) (radconvert.Job, bool) {
	return s.convertJobByID(w, r, chi.URLParam(r, "id"))
}

func (s *Server) convertJobByID(w http.ResponseWriter, r *http.Request, id string) (radconvert.Job, bool) {
	job, err := s.radConvert.Job(id)
	if err != nil {
		writeConvertError(w, r, err, http.StatusInternalServerError)
		return radconvert.Job{}, false
	}
	return job, true
}

// probeConvertImage reads what the converter in a Radiance image can do.
func (s *Server) probeConvertImage(ctx context.Context, ref string) (radconvert.ImageInfo, error) {
	p, err := s.radiancePlacement(ctx)
	if err != nil {
		return radconvert.ImageInfo{}, err
	}
	return radconvert.ProbeImage(ctx, s.engine, p, radconvert.ImageCacheDir(s.cfgCopy().DataDir), ref, nil)
}

// tryProbeConvertImage is probeConvertImage for an answer that can do
// without the image: warning says why there is no information. No image and
// no container engine give no warning; the page shows a missing engine
// itself.
func (s *Server) tryProbeConvertImage(ctx context.Context, ref string) (info radconvert.ImageInfo, warning string) {
	if ref == "" || s.engine == nil {
		return info, ""
	}
	info, err := s.probeConvertImage(ctx, ref)
	if err != nil {
		return radconvert.ImageInfo{}, err.Error()
	}
	return info, ""
}

// cleanRadPath cleans rel, a path under the rad folder that a client or a
// job file gives. It refuses a path that is not under the folder, and the
// folder itself.
func cleanRadPath(rel string) (string, error) {
	rel = strings.TrimSpace(rel)
	if !filepath.IsLocal(rel) || filepath.Clean(rel) == "." {
		return "", badRequest("bad_path", "%q is not a path in the Radiance models folder", rel)
	}
	return filepath.Clean(rel), nil
}

// radPath is the full path of rel, which cleanRadPath checks.
func (s *Server) radPath(rel string) (string, error) {
	clean, err := cleanRadPath(rel)
	if err != nil {
		return "", err
	}
	return filepath.Join(s.radModelsDir(), clean), nil
}

// checkConvertRepo refuses a repo name that is not Owner/name in the
// characters Hugging Face allows: the name goes into URLs.
func checkConvertRepo(repo string) error {
	notAllowed := func(c rune) bool {
		return !strings.ContainsRune("/-_.", c) && (c < '0' || c > '9') && (c < 'a' || c > 'z') && (c < 'A' || c > 'Z')
	}
	if !validHubRepo(repo) || strings.ContainsFunc(repo, notAllowed) {
		return badRequest("bad_repo", "%q is not a Hugging Face repo. Type it as Owner/name.", repo)
	}
	return nil
}

// convertOff is why the converter refuses a request now, or nil.
func (s *Server) convertOff(needEngine bool) error {
	switch {
	case !s.radianceOn():
		return conflictf("Radiance support is turned off in Settings.")
	case s.radConvert == nil || s.radConvertRunner == nil:
		return conflictf("Radiance converter is not initialized.")
	case needEngine && s.engine == nil:
		return conflictf("%s", radianceEngineNeeded)
	}
	return nil
}

// requireRadianceConvert answers 409 and returns false when the converter
// cannot take a request: Radiance is off, or needEngine is set and there is
// no container engine.
func (s *Server) requireRadianceConvert(w http.ResponseWriter, r *http.Request, needEngine bool) bool {
	if err := s.convertOff(needEngine); err != nil {
		writeConvertError(w, r, err, http.StatusConflict)
		return false
	}
	return true
}

// jobRadPaths are the clean paths under the rad folder that a job reads.
func jobRadPaths(job radconvert.Job) []string {
	raw := []string{job.ReuseRADPath}
	add := func(src radconvert.SourceSpec) {
		raw = append(raw, src.LocalPath)
		if src.Repo != "" {
			raw = append(raw, models.SafeModelID(src.Repo))
		}
	}
	add(job.Source)
	if job.DraftSource != nil {
		add(*job.DraftSource)
	}
	var out []string
	for _, rel := range raw {
		if clean, err := cleanRadPath(rel); err == nil {
			out = append(out, clean)
		}
	}
	return out
}

// radPathsOverlap reports whether one of two clean paths is the other, or
// is in it.
func radPathsOverlap(a, b string) bool {
	return a == b || strings.HasPrefix(a, b+"/") || strings.HasPrefix(b, a+"/")
}

// checkpointInUse is why the checkpoint rel cannot be deleted now: a
// Radiance instance serves it, or a queued or running job reads it. It is
// nil when nothing uses it.
func (s *Server) checkpointInUse(rel string) error {
	if s.radiance != nil {
		for _, inst := range s.radiance.Instances() {
			if !s.radianceActive(inst.ID) {
				continue
			}
			for _, m := range inst.Models {
				if radPathsOverlap(filepath.Clean(m.File), rel) {
					return conflictf("Cannot delete source checkpoint %s: Radiance instance %s is currently serving it.", rel, inst.ID)
				}
			}
		}
	}
	for _, j := range s.radConvert.Jobs() {
		if j.Status != radconvert.JobStatusQueued && j.Status != radconvert.JobStatusRunning {
			continue
		}
		for _, p := range jobRadPaths(j) {
			if radPathsOverlap(p, rel) {
				return conflictf("Cannot delete source checkpoint %s: job %s is currently using it.", rel, j.ID)
			}
		}
	}
	return nil
}
