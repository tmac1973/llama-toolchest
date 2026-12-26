package api

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/tmac1973/llama-toolchest/internal/huggingface"
	"github.com/tmac1973/llama-toolchest/internal/radconvert"
)

// The states of an upload to Hugging Face.
const (
	publishUploading = "uploading"
	publishDone      = "done"
	publishFailed    = "failed"
	publishCanceled  = "canceled"
)

type publishJobState struct {
	mu        sync.Mutex
	Status    string                     `json:"status"` // one of the publish… constants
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
		if st.Status == publishUploading {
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

// begin records a new upload for a job. It returns false while another
// upload of the job runs: two would write the same repo, and the second
// would hide the first from a cancel.
func (t *convertPublishTracker) begin(id string, st *publishJobState) bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	if old := t.jobs[id]; old != nil && old.uploading() {
		return false
	}
	if t.jobs == nil {
		t.jobs = map[string]*publishJobState{}
	}
	t.jobs[id] = st
	return true
}

func (st *publishJobState) uploading() bool {
	st.mu.Lock()
	defer st.mu.Unlock()
	return st.Status == publishUploading
}

func (st *publishJobState) setProgress(p huggingface.UploadProgress) {
	st.mu.Lock()
	defer st.mu.Unlock()
	st.Progress = p
}

func (st *publishJobState) finish(status string, rec *radconvert.PublishRecord, errText string) {
	st.mu.Lock()
	defer st.mu.Unlock()
	st.Status, st.Result, st.Error = status, rec, errText
}

// convertHub returns the Hugging Face client after it checked that the saved
// token can write.
func (s *Server) convertHub(ctx context.Context) (*huggingface.Client, huggingface.AccountInfo, error) {
	if s.hfClient == nil {
		return nil, huggingface.AccountInfo{}, conflictf("Hugging Face client is unavailable")
	}
	acct, err := s.hfClient.WhoAmI(ctx)
	return s.hfClient, acct, hubUnreachable(err)
}

func (s *Server) handleConvertPublishWhoAmI(w http.ResponseWriter, r *http.Request) {
	if !s.requireRadianceConvert(w, r, false) {
		return
	}
	_, acct, err := s.convertHub(r.Context())
	if err != nil {
		writeConvertError(w, r, err, http.StatusBadRequest)
		return
	}
	respondJSON(w, acct)
}

func (s *Server) handleConvertJobReadme(w http.ResponseWriter, r *http.Request) {
	if !s.requireRadianceConvert(w, r, false) {
		return
	}
	job, ok := s.convertJob(w, r)
	if !ok {
		return
	}
	var req struct {
		RepoID         string `json:"repo_id"`
		Polish         bool   `json:"polish"`
		AssistantModel string `json:"assistant_model"`
		Draft          string `json:"draft"`
	}
	// Without a body, the card is the generated one for no repo.
	if err := readConvertBody(w, r, 1<<20, &req); err != nil && !errors.Is(err, io.EOF) {
		writeConvertError(w, r, err, http.StatusBadRequest)
		return
	}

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
	job, ok := s.convertJob(w, r)
	if !ok {
		return
	}
	if job.Status != radconvert.JobStatusCompleted || job.OutputRelPath == "" {
		writeConvertError(w, r, errors.New("only completed conversion jobs can be published"), http.StatusConflict)
		return
	}

	var req struct {
		RepoID        string `json:"repo_id"`
		Private       *bool  `json:"private"` // defaults true
		Readme        string `json:"readme"`
		IncludeRecipe *bool  `json:"include_recipe"`
		IncludeKLD    *bool  `json:"include_kld"`
	}
	if !decodeConvertBody(w, r, 2<<20, &req) {
		return
	}
	repoID := strings.TrimSpace(req.RepoID)
	if err := checkConvertRepo(repoID); err != nil {
		writeConvertError(w, r, err, http.StatusBadRequest)
		return
	}
	readme := req.Readme
	if strings.TrimSpace(readme) == "" {
		readme = radconvert.GenerateModelCard(job, repoID)
	}
	files, err := s.publishFiles(job, readme, req.IncludeRecipe == nil || *req.IncludeRecipe, req.IncludeKLD == nil || *req.IncludeKLD)
	if err != nil {
		writeConvertError(w, r, err, http.StatusBadRequest)
		return
	}
	// Check the token now, so a bad one is refused at once.
	hub, _, err := s.convertHub(r.Context())
	if err != nil {
		writeConvertError(w, r, err, http.StatusBadRequest)
		return
	}

	ctx, cancel := context.WithCancel(context.Background())
	st := &publishJobState{
		Status:    publishUploading,
		RepoID:    repoID,
		StartedAt: time.Now().UTC(),
		cancel:    cancel,
	}
	if !s.radConvertPubs.begin(job.ID, st) {
		cancel()
		writeConvertError(w, r, conflictf("An upload of this job is already running. Wait until it ends, or cancel it first."), http.StatusConflict)
		return
	}
	go s.publishConvertJob(ctx, hub, st, job.ID, req.Private == nil || *req.Private, "Upload "+job.OutputFilename+" via llama-toolchest", files)

	respondJSONStatus(w, http.StatusAccepted, map[string]string{"status": publishUploading, "repo_id": repoID})
}

// publishFiles lists what a publish of a completed job uploads: the .rad
// file, the model card, and the recipe and the KLD report when asked for.
func (s *Server) publishFiles(job radconvert.Job, readme string, recipe, kld bool) ([]huggingface.UploadFile, error) {
	radPath, err := s.radPath(job.OutputRelPath)
	if err == nil {
		_, err = os.Stat(radPath)
	}
	if err != nil {
		return nil, fmt.Errorf("converted .rad file not found on disk: %w", err)
	}
	files := []huggingface.UploadFile{
		{PathInRepo: job.OutputFilename, LocalPath: radPath},
		{PathInRepo: "README.md", Content: []byte(readme)},
	}
	stem := strings.TrimSuffix(job.OutputFilename, ".rad")
	if recipe && strings.TrimSpace(job.RecipeText) != "" {
		text := job.RecipeText
		if job.StripCalib {
			text = radconvert.StripCalibration(text)
		}
		files = append(files, huggingface.UploadFile{PathInRepo: stem + ".recipe", Content: []byte(text)})
	}
	if kld && job.KLD != nil && job.KLD.ReportRelPath != "" {
		var report []byte
		path, err := s.radPath(job.KLD.ReportRelPath)
		if err == nil {
			report, err = os.ReadFile(path)
		}
		if err != nil {
			return nil, fmt.Errorf("The KLD report cannot be read: %w. Publish without the KLD report, or restore the file.", err)
		}
		files = append(files, huggingface.UploadFile{PathInRepo: stem + ".kld.json", Content: report})
	}
	return files, nil
}

// hubPublisher is what a publish needs of the Hugging Face client.
type hubPublisher interface {
	EnsureRepo(ctx context.Context, repoID string, private bool) (huggingface.RepoInfo, error)
	UploadFiles(ctx context.Context, repoID, branch, commitMsg string, files []huggingface.UploadFile, progress func(huggingface.UploadProgress)) (huggingface.CommitResult, error)
}

// publishConvertJob uploads files to Hugging Face and saves the publish
// record of the job. The result is in st, which the page polls.
func (s *Server) publishConvertJob(ctx context.Context, hub hubPublisher, st *publishJobState, jobID string, private bool, commitMsg string, files []huggingface.UploadFile) {
	defer st.cancel()
	var res huggingface.CommitResult
	repo, err := hub.EnsureRepo(ctx, st.RepoID, private)
	if err == nil {
		res, err = hub.UploadFiles(ctx, st.RepoID, "main", commitMsg, files, st.setProgress)
	}
	if err != nil {
		if ctx.Err() != nil {
			slog.Info("upload to Hugging Face canceled", "job", jobID, "repo", st.RepoID)
			st.finish(publishCanceled, nil, "Upload canceled")
			return
		}
		slog.Warn("upload to Hugging Face failed", "job", jobID, "repo", st.RepoID, "error", err)
		st.finish(publishFailed, nil, err.Error())
		return
	}
	rec := &radconvert.PublishRecord{
		RepoID:    res.RepoID,
		RepoURL:   res.RepoURL,
		CommitSHA: res.CommitSHA,
		// A repo that existed keeps its own visibility.
		Private:     repo.Private,
		PublishedAt: time.Now().UTC(),
	}
	for _, f := range files {
		rec.PublishedFiles = append(rec.PublishedFiles, f.PathInRepo)
	}
	saveErr := ""
	if _, err := s.radConvert.UpdateJob(jobID, func(j *radconvert.Job) error {
		j.Publish = rec
		return nil
	}); err != nil {
		slog.Warn("could not save the publish record of a conversion job", "job", jobID, "repo", st.RepoID, "error", err)
		saveErr = "The files are on Hugging Face, but the publish record could not be saved: " + err.Error()
	}
	st.finish(publishDone, rec, saveErr)
}

func (s *Server) handleConvertJobPublishStatus(w http.ResponseWriter, r *http.Request) {
	if !s.requireRadianceConvert(w, r, false) {
		return
	}
	if st := s.radConvertPubs.get(chi.URLParam(r, "id")); st != nil {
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
	job, ok := s.convertJob(w, r)
	if !ok {
		return
	}
	if job.Publish != nil {
		respondJSON(w, map[string]any{"status": publishDone, "result": job.Publish})
		return
	}
	respondJSON(w, map[string]any{"status": "idle"})
}

func (s *Server) handleConvertJobPublishCancel(w http.ResponseWriter, r *http.Request) {
	if !s.requireRadianceConvert(w, r, false) {
		return
	}
	// The upload comes first: it can outlive its job, which was deleted.
	if st := s.radConvertPubs.get(chi.URLParam(r, "id")); st != nil && st.uploading() {
		st.cancel()
		respondJSON(w, map[string]string{"status": publishCanceled})
		return
	}
	if _, ok := s.convertJob(w, r); ok {
		writeConvertError(w, r, conflictf("No upload of this job is running."), http.StatusConflict)
	}
}
