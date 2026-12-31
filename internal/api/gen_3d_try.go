package api

// The Try it dialog of a 3D instance on the Server page (web/static/
// model3d-try.js). Its routes are under /api and need no API key, like the
// rest of the UI, and run the same jobs as /v1/3d/jobs.

import (
	"encoding/json"
	"net/http"

	"github.com/go-chi/chi/v5"
	"github.com/tmac1973/llama-toolchest/internal/generation"
)

// model3DUIPrefix is where the Try it dialog reads jobs.
const model3DUIPrefix = "/api/gen/3d/jobs/"

// handleGen3DCreate is the dialog's Make 3D model: a 3D job on instance
// {id}.
func (s *Server) handleGen3DCreate(w http.ResponseWriter, r *http.Request) {
	s.create3D(w, r, chi.URLParam(r, "id"))
}

// handleGen3DGet is handle3DGet with the model's URL under /api.
func (s *Server) handleGen3DGet(w http.ResponseWriter, r *http.Request) {
	if j, ok := s.model3DRoutes().jobOr404(w, chi.URLParam(r, "id")); ok {
		respondJSON(w, model3DResponseAt(model3DUIPrefix, j))
	}
}

// handleGen3DModel serves a job's model for the dialog's viewer. It names no
// file, because that name would replace the one of the dialog's download
// link, which comes from the picture.
func (s *Server) handleGen3DModel(w http.ResponseWriter, r *http.Request) {
	s.serve3DModel(w, r, false)
}

// model3DTryInfo is what a 3D row's Try it button gives the dialog.
type model3DTryInfo struct {
	// Limit is the highest resolution the instance takes, and Resolution
	// the one the dialog starts at.
	Limit      int `json:"limit"`
	Resolution int `json:"resolution"`
	// MaxPictureMiB is the largest picture file.
	MaxPictureMiB int `json:"max_picture_mib"`
	// Defaults are what a job gets when the faces and the texture size are
	// left empty, by resolution.
	Defaults map[int]model3DTryDefaults `json:"defaults"`
}

type model3DTryDefaults struct {
	Faces       int `json:"faces"`
	TextureSize int `json:"texture_size"`
}

// model3DTryJSON is the Try it dialog's data for a 3D instance.
func model3DTryJSON(inst generation.Instance) string {
	limit, _ := generation.TrellisLimit(inst)
	info := model3DTryInfo{Limit: limit, Resolution: min(generation.TrellisDefaultResolution, limit),
		MaxPictureMiB: picture3DMaxBytes >> 20, Defaults: map[int]model3DTryDefaults{}}
	for _, resolution := range generation.TrellisResolutions {
		faces, size := generation.TrellisDetail(resolution)
		info.Defaults[resolution] = model3DTryDefaults{Faces: faces, TextureSize: size}
	}
	b, _ := json.Marshal(info) // numbers always encode
	return string(b)
}
