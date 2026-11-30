package api

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"sync"
	"time"

	"github.com/go-chi/chi/v5"
)

// OpenAI-style video jobs at /v1/videos (#746) go to an external endpoint
// or a Radiance instance: the job is made there, and toolchest remembers
// which upstream holds each job ID so the status, content and delete
// requests reach it. The generation backends' own video jobs stay at
// /v1/videos/jobs.

// Limits of the job ID map, which is kept in memory only.
const (
	upstreamVideoJobsMax = 1000
	upstreamVideoJobTTL  = 24 * time.Hour
)

// upstreamVideoJob is where one job ID lives.
type upstreamVideoJob struct {
	model string
	at    time.Time
}

// upstreamVideoJobs maps job IDs to the model they were made for; the
// model names the upstream again at each request.
type upstreamVideoJobs struct {
	mu    sync.Mutex
	jobs  map[string]upstreamVideoJob
	order []string
	now   func() time.Time
}

func (j *upstreamVideoJobs) clock() time.Time {
	if j.now != nil {
		return j.now()
	}
	return time.Now()
}

func (j *upstreamVideoJobs) add(id, model string) {
	j.mu.Lock()
	defer j.mu.Unlock()
	if j.jobs == nil {
		j.jobs = map[string]upstreamVideoJob{}
	}
	if _, ok := j.jobs[id]; !ok {
		j.order = append(j.order, id)
	}
	j.jobs[id] = upstreamVideoJob{model: model, at: j.clock()}
	for len(j.order) > upstreamVideoJobsMax {
		delete(j.jobs, j.order[0])
		j.order = j.order[1:]
	}
}

func (j *upstreamVideoJobs) get(id string) (string, bool) {
	j.mu.Lock()
	defer j.mu.Unlock()
	job, ok := j.jobs[id]
	if !ok || j.clock().Sub(job.at) > upstreamVideoJobTTL {
		return "", false
	}
	return job.model, true
}

// handleUpstreamVideoCreate serves POST /v1/videos: the request goes to
// the upstream its model names, and the job ID of a 2xx answer is noted.
func (s *Server) handleUpstreamVideoCreate(w http.ResponseWriter, r *http.Request) {
	w, x := s.beginTraffic(w, r)
	defer x.end()
	body, rerr := readImageBody(r)
	if rerr != nil {
		writeRequestError(w, rerr)
		return
	}
	model, _ := requestModel(r.Header.Get("Content-Type"), body)
	u, ok := s.routeTarget(model)
	if !ok {
		openAIError(w, http.StatusNotFound, "invalid_request_error", "model_not_found",
			"Video jobs at /v1/videos go to Radiance models and external endpoints, and no model "+
				"named \""+model+"\" is one. For the generation backends, use /v1/videos/jobs.")
		return
	}
	noteID := func(resp *http.Response) error {
		if resp.StatusCode < 200 || resp.StatusCode > 299 {
			return nil
		}
		b, err := io.ReadAll(resp.Body)
		resp.Body.Close()
		resp.Body = io.NopCloser(bytes.NewReader(b))
		if err != nil {
			return nil
		}
		var job struct {
			ID string `json:"id"`
		}
		if json.Unmarshal(b, &job) == nil && job.ID != "" {
			s.upstreamVideos.add(job.ID, model)
		}
		return nil
	}
	r.Body = io.NopCloser(bytes.NewReader(body))
	r.ContentLength = int64(len(body))
	if isMultipartType(r.Header.Get("Content-Type")) {
		s.serveUpstreamStream(w, r, u, model, "multipart form: not shown", x, noteID)
		return
	}
	x.request(u.Target(), body)
	s.proxyUpstream(w, r, u, noteID)
}

// handleUpstreamVideoJob serves GET /v1/videos/{id}, GET
// /v1/videos/{id}/content and DELETE /v1/videos/{id}: the upstream that
// made the job answers.
func (s *Server) handleUpstreamVideoJob(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")
	model, ok := s.upstreamVideos.get(id)
	if !ok {
		openAIError(w, http.StatusNotFound, "invalid_request_error", "job_not_found",
			"No video job "+id+" is known. toolchest forgets the IDs of /v1/videos jobs when it restarts, and after 24 hours.")
		return
	}
	u, ok := s.routeTarget(model)
	if !ok {
		openAIError(w, http.StatusNotFound, "invalid_request_error", "model_not_found",
			"The model "+model+" that made video job "+id+" is no longer routed to an endpoint or a Radiance instance.")
		return
	}
	w, x := s.beginTraffic(w, r)
	defer x.end()
	s.serveUpstreamStream(w, r, u, model, "video job "+id, x, nil)
}
