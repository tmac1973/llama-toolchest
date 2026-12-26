package api

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/tmac1973/llama-toolchest/internal/huggingface"
	"github.com/tmac1973/llama-toolchest/internal/radconvert"
)

type publishJobState struct {
	mu        sync.Mutex
	Status    string                     `json:"status"` // uploading | done | failed | canceled
	RepoID    string                     `json:"repo_id,omitempty"`
	StartedAt time.Time                  `json:"started_at,omitempty"`
	Progress  huggingface.UploadProgress `json:"progress"`
	Result    *radconvert.PublishRecord  `json:"result,omitempty"`
	Error     string                     `json:"error,omitempty"`
	cancel    context.CancelFunc
}

type publishJobSnapshot struct {
	Status    string
	RepoID    string
	StartedAt time.Time
	Progress  huggingface.UploadProgress
}

type convertPublishTracker struct {
	mu   sync.Mutex
	jobs map[string]*publishJobState
}

func (t *convertPublishTracker) activeSnapshots() map[string]publishJobSnapshot {
	t.mu.Lock()
	defer t.mu.Unlock()
	out := make(map[string]publishJobSnapshot)
	for id, st := range t.jobs {
		st.mu.Lock()
		if st.Status == "uploading" {
			out[id] = publishJobSnapshot{
				Status:    st.Status,
				RepoID:    st.RepoID,
				StartedAt: st.StartedAt,
				Progress:  st.Progress,
			}
		}
		st.mu.Unlock()
	}
	return out
}

func (t *convertPublishTracker) get(id string) *publishJobState {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.jobs == nil {
		return nil
	}
	return t.jobs[id]
}

func (t *convertPublishTracker) set(id string, st *publishJobState) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.jobs == nil {
		t.jobs = map[string]*publishJobState{}
	}
	t.jobs[id] = st
}

func (s *Server) handleConvertPublishWhoAmI(w http.ResponseWriter, r *http.Request) {
	if !s.requireRadianceConvert(w, r, false) {
		return
	}
	if s.hfClient == nil {
		respondJSONStatus(w, http.StatusConflict, map[string]string{"error": "Hugging Face client is unavailable"})
		return
	}
	acct, err := s.hfClient.WhoAmI(r.Context())
	if err != nil {
		respondJSONStatus(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	respondJSON(w, acct)
}

func (s *Server) handleConvertJobReadme(w http.ResponseWriter, r *http.Request) {
	if !s.requireRadianceConvert(w, r, false) {
		return
	}
	job, err := s.radConvert.Job(chi.URLParam(r, "id"))
	if errors.Is(err, radconvert.ErrNotFound) {
		respondJSONStatus(w, http.StatusNotFound, map[string]string{"error": "job not found"})
		return
	}
	if err != nil {
		respondJSONStatus(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	var req struct {
		RepoID         string `json:"repo_id"`
		Polish         bool   `json:"polish"`
		AssistantModel string `json:"assistant_model"`
		Draft          string `json:"draft"`
	}
	_ = json.NewDecoder(io.LimitReader(r.Body, 1<<20)).Decode(&req)

	md := req.Draft
	if strings.TrimSpace(md) == "" {
		md = radconvert.GenerateModelCard(job, req.RepoID)
	}
	if req.Polish {
		polished, perr := radconvert.PolishModelCard(r.Context(), s.convertLLMClient(), req.AssistantModel, md)
		if perr != nil {
			writeAssistantError(w, r, perr)
			return
		}
		md = polished
	}
	respondJSON(w, map[string]string{"markdown": md})
}

func (s *Server) handleConvertJobPublishStart(w http.ResponseWriter, r *http.Request) {
	if !s.requireRadianceConvert(w, r, false) {
		return
	}
	if s.hfClient == nil {
		respondJSONStatus(w, http.StatusConflict, map[string]string{"error": "Hugging Face client is unavailable"})
		return
	}
	jobID := chi.URLParam(r, "id")
	job, err := s.radConvert.Job(jobID)
	if errors.Is(err, radconvert.ErrNotFound) {
		respondJSONStatus(w, http.StatusNotFound, map[string]string{"error": "job not found"})
		return
	}
	if err != nil {
		respondJSONStatus(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	if job.Status != radconvert.JobStatusCompleted || job.OutputRelPath == "" {
		respondJSONStatus(w, http.StatusConflict, map[string]string{"error": "only completed conversion jobs can be published"})
		return
	}

	var req struct {
		RepoID        string `json:"repo_id"`
		Private       *bool  `json:"private"` // defaults true
		Readme        string `json:"readme"`
		IncludeRecipe *bool  `json:"include_recipe"`
		IncludeKLD    *bool  `json:"include_kld"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 2<<20)).Decode(&req); err != nil {
		respondJSONStatus(w, http.StatusBadRequest, map[string]string{"error": "invalid JSON: " + err.Error()})
		return
	}
	private := true
	if req.Private != nil {
		private = *req.Private
	}
	includeRecipe := req.IncludeRecipe == nil || *req.IncludeRecipe
	includeKLD := req.IncludeKLD == nil || *req.IncludeKLD

	// Pre-verify write scope synchronously so bad tokens fail immediately.
	if _, err := s.hfClient.WhoAmI(r.Context()); err != nil {
		respondJSONStatus(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}

	radPath := filepath.Join(s.radModelsDir(), job.OutputRelPath)
	if _, err := os.Stat(radPath); err != nil {
		respondJSONStatus(w, http.StatusBadRequest, map[string]string{"error": "converted .rad file not found on disk: " + err.Error()})
		return
	}

	readmeText := req.Readme
	if strings.TrimSpace(readmeText) == "" {
		readmeText = radconvert.GenerateModelCard(job, req.RepoID)
	}
	files := []huggingface.UploadFile{
		{PathInRepo: job.OutputFilename, LocalPath: radPath},
		{PathInRepo: "README.md", Content: []byte(readmeText)},
	}
	stem := strings.TrimSuffix(job.OutputFilename, ".rad")
	if includeRecipe && strings.TrimSpace(job.RecipeText) != "" {
		eff := job.RecipeText
		if job.StripCalib {
			eff = radconvert.StripCalibration(eff)
		}
		files = append(files, huggingface.UploadFile{PathInRepo: stem + ".recipe", Content: []byte(eff)})
	}
	if includeKLD && job.KLD != nil && job.KLD.ReportRelPath != "" {
		kldPath := filepath.Join(s.radModelsDir(), job.KLD.ReportRelPath)
		if raw, kerr := os.ReadFile(kldPath); kerr == nil {
			files = append(files, huggingface.UploadFile{PathInRepo: stem + ".kld.json", Content: raw})
		}
	}

	ctx, cancel := context.WithCancel(context.Background())
	st := &publishJobState{
		Status:    "uploading",
		RepoID:    req.RepoID,
		StartedAt: time.Now().UTC(),
		cancel:    cancel,
	}
	s.radConvertPubs.set(jobID, st)

	go func() {
		defer cancel()
		if _, err := s.hfClient.EnsureRepo(ctx, req.RepoID, private); err != nil {
			st.mu.Lock()
			st.Status = "failed"
			st.Error = err.Error()
			st.mu.Unlock()
			return
		}
		res, err := s.hfClient.UploadFiles(ctx, req.RepoID, "main", "Upload "+job.OutputFilename+" via llama-toolchest", files, func(p huggingface.UploadProgress) {
			st.mu.Lock()
			st.Progress = p
			st.mu.Unlock()
		})
		st.mu.Lock()
		defer st.mu.Unlock()
		if err != nil {
			if errors.Is(err, context.Canceled) {
				st.Status = "canceled"
				st.Error = "Upload canceled"
			} else {
				st.Status = "failed"
				st.Error = err.Error()
			}
			return
		}
		var names []string
		for _, f := range files {
			names = append(names, f.PathInRepo)
		}
		rec := &radconvert.PublishRecord{
			RepoID:         res.RepoID,
			RepoURL:        res.RepoURL,
			CommitSHA:      res.CommitSHA,
			Private:        private,
			PublishedFiles: names,
			PublishedAt:    time.Now().UTC(),
		}
		st.Status = "done"
		st.Result = rec
		_, _ = s.radConvert.UpdateJob(jobID, func(j *radconvert.Job) error {
			j.Publish = rec
			return nil
		})
	}()

	respondJSONStatus(w, http.StatusAccepted, map[string]string{"status": "uploading", "repo_id": req.RepoID})
}

func (s *Server) handleConvertJobPublishStatus(w http.ResponseWriter, r *http.Request) {
	if !s.requireRadianceConvert(w, r, false) {
		return
	}
	jobID := chi.URLParam(r, "id")
	if st := s.radConvertPubs.get(jobID); st != nil {
		st.mu.Lock()
		snap := map[string]any{
			"status":     st.Status,
			"repo_id":    st.RepoID,
			"started_at": st.StartedAt,
			"progress":   st.Progress,
			"result":     st.Result,
			"error":      st.Error,
		}
		st.mu.Unlock()
		respondJSON(w, snap)
		return
	}
	if job, err := s.radConvert.Job(jobID); err == nil && job.Publish != nil {
		respondJSON(w, map[string]any{"status": "done", "result": job.Publish})
		return
	}
	respondJSON(w, map[string]any{"status": "idle"})
}

func (s *Server) handleConvertJobPublishCancel(w http.ResponseWriter, r *http.Request) {
	if !s.requireRadianceConvert(w, r, false) {
		return
	}
	if st := s.radConvertPubs.get(chi.URLParam(r, "id")); st != nil && st.cancel != nil {
		st.cancel()
	}
	respondJSON(w, map[string]string{"status": "canceled"})
}
