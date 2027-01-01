package api

// The rigging dialog on the Server page (web/static/rig-try.js). Rig it in
// the 3D dialog opens it with a 3D job, and Try it of a rigging instance with
// a GLB file. Its routes are under /api and need no API key, like the rest of
// the UI, and run the same jobs as /v1/3d/rig/jobs.

import (
	"encoding/json"
	"net/http"

	"github.com/go-chi/chi/v5"
	"github.com/tmac1973/llama-toolchest/internal/generation"
	"github.com/tmac1973/llama-toolchest/internal/glb"
)

// rigUIPrefix is where the dialog reads jobs.
const rigUIPrefix = "/api/gen/3d/rig/jobs/"

// handleGenRigGet is handleRigGet with the model's URL under /api.
func (s *Server) handleGenRigGet(w http.ResponseWriter, r *http.Request) {
	if j, ok := s.rigRoutes().jobOr404(w, chi.URLParam(r, "id")); ok {
		respondJSON(w, rigResponseAt(rigUIPrefix, j))
	}
}

// handleGenRigModel serves a job's model for the dialog. It names no file, as
// handleGen3DModel.
func (s *Server) handleGenRigModel(w http.ResponseWriter, r *http.Request) {
	s.serveRigModel(w, r, false)
}

// handleGenRigPreview serves a job's model with a test motion, which only the
// dialog's viewer plays. The model that a user downloads has no animation.
func (s *Server) handleGenRigPreview(w http.ResponseWriter, r *http.Request) {
	if j, ok := s.finishedRig(w, r); ok {
		s.serveRigCopy(w, r, j, "", glb.WithTestMotion)
	}
}

// rigTryInfo is what the rigging dialog and the Rig it button know about the
// instances. It is in the page with the instance rows, and so as new as they
// are.
type rigTryInfo struct {
	// MaxFileMiB is the largest GLB file.
	MaxFileMiB int `json:"max_file_mib"`
	// Instances can take a job now. Any other rigging instances only count in
	// Others.
	Instances []rigTryInstance `json:"instances"`
	Others    int              `json:"others"`
}

type rigTryInstance struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	GPU  int    `json:"gpu"`
	Set  string `json:"set"`
}

// rigTryJSON is the rigging dialog's data, from the instance rows.
func (s *Server) rigTryJSON(rows []genInstanceRow) string {
	info := rigTryInfo{MaxFileMiB: rigFileLimit >> 20, Instances: []rigTryInstance{}}
	for _, row := range rows {
		switch {
		case row.Kind != generation.KindSkinTokens:
		case s.genUnusable(row.Instance) != "":
			info.Others++
		default:
			info.Instances = append(info.Instances, rigTryInstance{ID: row.ID, Name: row.Name, GPU: row.GPU, Set: row.ModelSetID})
		}
	}
	b, _ := json.Marshal(info) // text and numbers always encode
	return string(b)
}
