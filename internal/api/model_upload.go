package api

import (
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"strconv"
	"sync"

	"github.com/tmac1973/llama-toolchest/internal/models"
	"github.com/tmac1973/llama-toolchest/internal/modelupload"
)

// Upload model (#816): the Models page sends GGUF files from the
// browser into a model folder. The dialog asks for a plan, sends each
// file in chunks with PUT, then finishes, which renames the files into
// place and scans. See internal/modelupload for the rules.

// uploadJSONLimit caps the plan, finish and discard request bodies.
const uploadJSONLimit = 1 << 20

var (
	uploadStoreMu sync.Mutex
	uploadStores  = map[string]*modelupload.Store{}
)

// uploads returns the upload store for this server's models directory.
// The models directory only changes with a restart, so one store per
// directory is enough; the map keeps test servers apart.
func (s *Server) uploads() *modelupload.Store {
	dir := s.cfg.ModelsPath()
	uploadStoreMu.Lock()
	defer uploadStoreMu.Unlock()
	st := uploadStores[dir]
	if st == nil {
		st = modelupload.New(dir)
		uploadStores[dir] = st
	}
	return st
}

type uploadRequest struct {
	Folder string             `json:"folder"`
	Files  []modelupload.File `json:"files"`
}

// uploadPlanResponse is the plan with the free space for it.
type uploadPlanResponse struct {
	*modelupload.Plan
	// Available is the free space a new file may use (after the safety
	// margin and running downloads), or -1 when it is not known.
	Available int64 `json:"available"`
	// Error is set when the upload cannot start as a whole.
	Error string `json:"error,omitempty"`
}

// uploadError answers err: 400 for a bad request, 409 for an offset
// that does not match, else 500.
func uploadError(w http.ResponseWriter, err error) {
	var off *modelupload.OffsetError
	switch {
	case errors.As(err, &off):
		respondJSONStatus(w, http.StatusConflict, map[string]any{"error": err.Error(), "offset": off.Have})
	case errors.Is(err, modelupload.ErrBadRequest):
		respondJSONStatus(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
	default:
		slog.Error("model upload failed", "error", err)
		respondJSONStatus(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
	}
}

// uploadRefused answers 409 when uploads cannot be saved at all.
func (s *Server) uploadRefused(w http.ResponseWriter) bool {
	if reason := s.registry.ReadOnlyReason(); reason != "" {
		respondJSONStatus(w, http.StatusConflict, map[string]string{
			"error": "the model list is read-only, so new models cannot be added: " + reason,
		})
		return true
	}
	return false
}

func (s *Server) handleUploadPlan(w http.ResponseWriter, r *http.Request) {
	if s.uploadRefused(w) {
		return
	}
	var req uploadRequest
	r.Body = http.MaxBytesReader(w, r.Body, uploadJSONLimit)
	if !decodeJSONBody(w, r, &req) {
		return
	}
	plan, err := s.uploads().Plan(req.Folder, req.Files)
	if err != nil {
		uploadError(w, err)
		return
	}
	resp := uploadPlanResponse{Plan: plan, Available: -1}
	if s.downloader != nil {
		resp.Available = s.downloader.AvailableForDownload()
	}
	if resp.Available >= 0 && plan.ToSend > resp.Available {
		resp.Error = fmt.Sprintf("not enough free disk space: the upload needs %.1f GiB and %.1f GiB is free",
			models.BytesToGiB(plan.ToSend), models.BytesToGiB(resp.Available))
	}
	respondJSON(w, resp)
}

// handleUploadFile writes one chunk. Query: folder, path, offset, total.
// The body is the chunk's bytes.
func (s *Server) handleUploadFile(w http.ResponseWriter, r *http.Request) {
	if s.uploadRefused(w) {
		return
	}
	q := r.URL.Query()
	offset, err1 := strconv.ParseInt(q.Get("offset"), 10, 64)
	total, err2 := strconv.ParseInt(q.Get("total"), 10, 64)
	if err1 != nil || err2 != nil {
		respondJSONStatus(w, http.StatusBadRequest, map[string]string{"error": "offset and total must be whole numbers"})
		return
	}
	n, err := s.uploads().Write(q.Get("folder"), q.Get("path"), offset, total, r.Body)
	if err != nil {
		uploadError(w, err)
		return
	}
	respondJSON(w, map[string]int64{"offset": n})
}

// handleUploadFinish renames the uploaded files into place and scans.
func (s *Server) handleUploadFinish(w http.ResponseWriter, r *http.Request) {
	if s.uploadRefused(w) {
		return
	}
	var req uploadRequest
	r.Body = http.MaxBytesReader(w, r.Body, uploadJSONLimit)
	if !decodeJSONBody(w, r, &req) {
		return
	}
	folder, err := modelupload.CleanFolder(req.Folder)
	if err != nil {
		uploadError(w, err)
		return
	}
	moved, err := s.uploads().Finish(folder, req.Files)
	if err != nil {
		uploadError(w, err)
		return
	}
	found := s.scanModels()
	slog.Info("model upload finished", "folder", folder, "files", moved, "new_models", found)
	respondJSON(w, map[string]int{"files": moved, "new_models": found})
}

type uploadDiscardRequest struct {
	Folder string   `json:"folder"`
	Paths  []string `json:"paths"`
}

// handleUploadDiscard deletes unfinished upload files.
func (s *Server) handleUploadDiscard(w http.ResponseWriter, r *http.Request) {
	var req uploadDiscardRequest
	r.Body = http.MaxBytesReader(w, r.Body, uploadJSONLimit)
	if !decodeJSONBody(w, r, &req) {
		return
	}
	if err := s.uploads().Discard(req.Folder, req.Paths); err != nil {
		uploadError(w, err)
		return
	}
	respondJSON(w, map[string]bool{"ok": true})
}

// handleUploadPartials lists unfinished upload files.
func (s *Server) handleUploadPartials(w http.ResponseWriter, r *http.Request) {
	parts := s.uploads().Partials()
	if parts == nil {
		parts = []modelupload.Partial{}
	}
	respondJSON(w, parts)
}
