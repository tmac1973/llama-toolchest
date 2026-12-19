package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"math"
	"math/rand/v2"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/go-chi/chi/v5"
	"github.com/tmac1973/llama-toolchest/internal/audiofile"
	"github.com/tmac1973/llama-toolchest/internal/generation"
)

// Sound job limits.
const (
	soundMaxTakes       = 8
	soundDefaultSeconds = 3.0
	soundMaxPrompt      = 2000
	soundMaxSteps       = 200
	soundMaxGuidance    = 20.0
	soundJSONLimit      = 64 << 10
)

// Sound job phases.
const (
	soundPhaseQueued     = "queued"
	soundPhaseStarting   = "starting"
	soundPhaseGenerating = "generating"
)

// soundRequest is the body of POST /v1/sound/jobs. Pointers tell a value
// that was left out from a zero.
type soundRequest struct {
	Model          string   `json:"model"`
	Prompt         string   `json:"prompt"`
	NegativePrompt string   `json:"negative_prompt"`
	Duration       *float64 `json:"duration"`
	Takes          *int     `json:"takes"`
	Seed           *int64   `json:"seed"`
	Normalize      *bool    `json:"normalize"`
	Steps          *int     `json:"steps"`
	GuidanceScale  *float64 `json:"guidance_scale"`
}

// soundTake is one take of a sound job.
type soundTake struct {
	Index  int    `json:"index"`
	Seed   int64  `json:"seed"`
	Status string `json:"status"`
	// Seconds and PeakDB describe the saved WAV.
	Seconds  float64  `json:"seconds,omitempty"`
	PeakDB   *float64 `json:"peak_db,omitempty"`
	Error    string   `json:"error,omitempty"`
	AudioURL string   `json:"audio_url,omitempty"`

	path string
}

// soundJob is one sound-effect request: one or more takes of a prompt.
type soundJob struct {
	genJob
	ModelSet       string      `json:"model_set"`
	Prompt         string      `json:"prompt"`
	NegativePrompt string      `json:"negative_prompt,omitempty"`
	Duration       float64     `json:"duration"`
	Seed           int64       `json:"seed"`
	Normalize      bool        `json:"normalize"`
	Steps          int         `json:"steps,omitempty"`
	GuidanceScale  *float64    `json:"guidance_scale,omitempty"`
	Takes          []soundTake `json:"takes"`
}

func (j soundJob) state() jobState {
	var files []string
	for _, t := range j.Takes {
		if t.path != "" {
			files = append(files, t.path)
		}
	}
	return j.jobState(files)
}

// soundJobPrivate keeps each take's file path across restarts.
type soundJobPrivate struct {
	Paths []string `json:"paths,omitempty"`
}

func (j soundJob) private() any {
	p := soundJobPrivate{Paths: make([]string, len(j.Takes))}
	for i, t := range j.Takes {
		p.Paths[i] = t.path
	}
	return p
}

func (j soundJob) restored(raw json.RawMessage, now time.Time) (soundJob, error) {
	var p soundJobPrivate
	if len(raw) > 0 {
		if err := json.Unmarshal(raw, &p); err != nil {
			return j, err
		}
	}
	j.Takes = append([]soundTake(nil), j.Takes...)
	for i := range j.Takes {
		if i < len(p.Paths) {
			j.Takes[i].path = p.Paths[i]
		}
		j.Takes[i].AudioURL = "" // soundResponse sets it
	}
	unfinished := j.Finished == nil
	j.restore(now)
	if unfinished {
		j.finishTakes(jobFailed, jobRestartedError)
	}
	return j, nil
}

func (j soundJob) withPosition(n int) soundJob {
	j.Position = n
	return j
}

// finishTakes gives every take that has not finished the status, and the
// error for a failure.
func (j *soundJob) finishTakes(status, errMsg string) {
	j.Takes = append([]soundTake(nil), j.Takes...)
	for i := range j.Takes {
		if t := &j.Takes[i]; t.Status == jobQueued || t.Status == jobRunning {
			t.Status = status
			if status == jobFailed {
				t.Error = errMsg
			}
		}
	}
}

func (s *Server) soundDir() string {
	return filepath.Join(s.cfg.DataDir, "gen-output", "sound")
}

// soundParams is a checked request, with the defaults filled in.
type soundParams struct {
	prompt, negative string
	seconds          float64
	takes            int
	seed             int64
	normalize        bool
	steps            int
	guidance         *float64
}

// checkSoundRequest checks a request against the set's model and fills in
// the defaults. A random seed is picked when none is given.
func checkSoundRequest(m generation.AudioCppModel, q soundRequest) (soundParams, *requestError) {
	p := soundParams{prompt: strings.TrimSpace(q.Prompt), negative: strings.TrimSpace(q.NegativePrompt),
		seconds: soundDefaultSeconds, takes: 1, normalize: true, guidance: q.GuidanceScale}
	switch n := utf8.RuneCountInString(p.prompt); {
	case n == 0:
		return p, badRequest("missing_prompt", "prompt is required: describe the sound")
	case n > soundMaxPrompt:
		return p, badRequest("prompt_too_long", "prompt is %d characters; the limit is %d", n, soundMaxPrompt)
	}
	if utf8.RuneCountInString(p.negative) > soundMaxPrompt {
		return p, badRequest("prompt_too_long", "negative_prompt is longer than %d characters", soundMaxPrompt)
	}
	if q.Duration != nil {
		// Rounded to 0.1 s.
		p.seconds = math.Round(*q.Duration*10) / 10
		if p.seconds < m.MinSeconds || p.seconds > m.MaxSeconds {
			return p, badRequest("bad_duration", "duration must be from %g to %g seconds", m.MinSeconds, m.MaxSeconds)
		}
	}
	if q.Takes != nil {
		p.takes = *q.Takes
		if p.takes < 1 || p.takes > soundMaxTakes {
			return p, badRequest("bad_takes", "takes must be from 1 to %d", soundMaxTakes)
		}
	}
	if q.Seed != nil {
		p.seed = *q.Seed
		if p.seed < 0 || p.seed > math.MaxUint32 {
			return p, badRequest("bad_seed", "seed must be from 0 to %d", uint32(math.MaxUint32))
		}
	} else {
		p.seed = int64(rand.Uint32())
	}
	if q.Normalize != nil {
		p.normalize = *q.Normalize
	}
	if q.Steps != nil {
		p.steps = *q.Steps
		if p.steps < 1 || p.steps > soundMaxSteps {
			return p, badRequest("bad_steps", "steps must be from 1 to %d (the model's default is %d)", soundMaxSteps, m.DefaultSteps)
		}
	}
	if g := q.GuidanceScale; g != nil && (*g < 0 || *g > soundMaxGuidance || math.IsNaN(*g)) {
		return p, badRequest("bad_guidance_scale", "guidance_scale must be from 0 to %g (the model's default is %g)", soundMaxGuidance, m.DefaultGuidance)
	}
	return p, nil
}

// takeSeed is the seed of take n: the job's seed plus n, wrapping at 2³²
// as audio.cpp's seeds are 32-bit.
func takeSeed(seed int64, n int) int64 {
	return int64(uint32(seed + int64(n)))
}

// pickSoundInstance is pickInstance for sound effects, with clearer
// answers when there is no sound-effect instance or the model names
// another kind of instance.
func (s *Server) pickSoundInstance(model string) (generation.Instance, *requestError) {
	inst, pe := s.pickInstance(model, generation.KindAudioCpp)
	if pe == nil || pe.code != "model_not_found" {
		return inst, pe
	}
	if model != "" {
		for _, i := range s.gen.Instances() {
			if i.ID == model || i.ModelSetID == model {
				return inst, &requestError{http.StatusBadRequest, "not_sound_model", "model " + model + " is not a sound-effect model"}
			}
		}
		return inst, pe
	}
	return inst, &requestError{http.StatusNotFound, "model_not_found", "there is no sound-effect instance; download a sound-effect set and add an instance on the toolchest's Server page"}
}

// submitSound queues a sound job on the instance's GPU and runs it in the
// background. It fails at once when the GPU's queue is full.
func (s *Server) submitSound(inst generation.Instance, set generation.ModelSet, m generation.AudioCppModel, p soundParams) (*soundJob, error) {
	ticket, err := s.genQueue.Submit(inst.GPU, inst.ID, generation.KindAudioCpp)
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithCancel(context.Background())
	job := &soundJob{
		genJob: genJob{
			ID: newGenJobID(), InstanceID: inst.ID, Status: jobQueued, Phase: soundPhaseQueued,
			Submitted: ticket.Info().Submitted, cancel: cancel, ticket: ticket,
		},
		ModelSet: set.ID, Prompt: p.prompt, NegativePrompt: p.negative, Duration: p.seconds, Seed: p.seed,
		Normalize: p.normalize, Steps: p.steps, GuidanceScale: p.guidance,
	}
	for n := range p.takes {
		job.Takes = append(job.Takes, soundTake{Index: n, Seed: takeSeed(p.seed, n), Status: jobQueued})
	}
	if started := ticket.Info().Started; !started.IsZero() {
		job.Status, job.Phase, job.Started = jobRunning, soundPhaseGenerating, &started
		if !s.genMgr.IsRunning(inst.ID) {
			job.Phase = soundPhaseStarting
		}
	}
	s.genSound.add(job)
	go s.runSoundJob(ctx, job.ID, inst, set, m, ticket)
	return job, nil
}

// runSoundJob waits for the GPU, then makes the takes one after another
// on the loaded model. Each take's status is set as it finishes, so a
// client sees the takes arrive. A failed take fails the job; the takes
// made before it stay.
func (s *Server) runSoundJob(ctx context.Context, id string, inst generation.Instance, set generation.ModelSet, m generation.AudioCppModel, ticket *generation.Ticket) {
	finish := func(status, errMsg string) {
		now := time.Now()
		s.genSound.update(id, func(j *soundJob) {
			if j.Status == jobCancelled {
				j.finishTakes(jobCancelled, "")
				return
			}
			j.Status, j.Phase, j.Error, j.Finished = status, "", errMsg, &now
			j.finishTakes(status, errMsg)
		})
		if status == jobFailed {
			slog.Warn("sound job failed", "job", id, "instance", inst.ID, "error", errMsg)
		}
	}
	if err := ticket.Wait(ctx); err != nil {
		finish(jobCancelled, "")
		return
	}
	defer ticket.Done()
	if !s.genMgr.IsRunning(inst.ID) {
		startJob(&s.genSound, id, soundPhaseStarting)
	}
	if err := s.genReady(ctx, inst); err != nil {
		if errors.Is(err, context.Canceled) {
			finish(jobCancelled, "")
		} else {
			finish(jobFailed, "starting the backend: "+err.Error())
		}
		return
	}
	if !startJob(&s.genSound, id, soundPhaseGenerating) {
		finish(jobCancelled, "")
		return
	}
	started := time.Now()
	view, _ := s.genSound.view(id)
	base := s.genBaseURL(inst)
	if err := os.MkdirAll(s.soundDir(), 0o755); err != nil {
		finish(jobFailed, "saving: "+err.Error())
		return
	}
	for n := range view.Takes {
		setTake := func(fn func(t *soundTake)) bool {
			return s.genSound.update(id, func(j *soundJob) {
				j.Takes = append([]soundTake(nil), j.Takes...)
				fn(&j.Takes[n])
			})
		}
		setTake(func(t *soundTake) { t.Status = jobRunning })
		take, err := s.makeSoundTake(ctx, base, set.ID, m, view, n)
		if err == nil {
			file := filepath.Join(s.soundDir(), fmt.Sprintf("%s-%d.wav", id, n))
			if err = os.WriteFile(file, take.Bytes(), 0o644); err == nil {
				peak := math.Round(take.PeakDB()*10) / 10
				if math.IsInf(peak, -1) {
					peak = -120 // silence; JSON has no -Inf
				}
				if !setTake(func(t *soundTake) {
					t.Status, t.path, t.Seconds, t.PeakDB = jobSucceeded, file, math.Round(take.Seconds()*1000)/1000, &peak
				}) {
					os.Remove(file) // the job was deleted meanwhile
					return
				}
				continue
			}
			err = fmt.Errorf("saving: %w", err)
		}
		switch {
		case errors.Is(err, context.Canceled):
			finish(jobCancelled, "")
		case !s.genMgr.IsRunning(inst.ID):
			finish(jobFailed, fmt.Sprintf("take %d: backend stopped", n+1))
		default:
			finish(jobFailed, fmt.Sprintf("take %d: %v", n+1, err))
		}
		return
	}
	finish(jobSucceeded, "")
	if v, _ := s.genSound.view(id); v.Status == jobSucceeded {
		s.recordGenTiming(inst, genUnitSound, len(v.Takes), started)
	}
}

// makeSoundTake makes take n of the job and applies toolchest's fixes:
// the cut to the length asked for, and the optional peak normalize.
func (s *Server) makeSoundTake(ctx context.Context, base, setID string, m generation.AudioCppModel, j soundJob, n int) (audiofile.PCM16, error) {
	wav, err := runAudioCppTake(ctx, base, setID, m, audioCppTake{
		Text: j.Prompt, Negative: j.NegativePrompt, Seconds: j.Duration, Seed: j.Takes[n].Seed,
		Steps: j.Steps, Guidance: j.GuidanceScale,
	})
	if err != nil {
		return audiofile.PCM16{}, err
	}
	pcm, err := audiofile.ReadPCM16(wav)
	if err != nil {
		return pcm, fmt.Errorf("reading the take: %w", err)
	}
	// Stable Audio 3 was asked for whole seconds (RequestSeconds); every
	// model is cut to the length asked for.
	pcm.Trim(int(math.Round(j.Duration * float64(pcm.Rate))))
	if j.Normalize {
		pcm.PeakNormalize()
	}
	return pcm, nil
}

func (s *Server) cancelSound(id string) bool {
	return cancelJob(&s.genSound, id)
}

// soundResponse is a job as the /v1/sound/jobs routes return it.
func soundResponse(j soundJob) soundJob { return soundResponseAt("/v1/sound/jobs/", j) }

// soundUIPrefix is where the Server page's Try it dialog reads jobs.
const soundUIPrefix = "/api/gen/sound/jobs/"

// soundResponseAt is a job with each made take's audio_url under prefix.
func soundResponseAt(prefix string, j soundJob) soundJob {
	j.Takes = append([]soundTake(nil), j.Takes...)
	for i := range j.Takes {
		if t := &j.Takes[i]; t.Status == jobSucceeded {
			t.AudioURL = prefix + j.ID + "/takes/" + strconv.Itoa(t.Index) + "/audio"
		}
	}
	return j
}

func (s *Server) soundJobRoutes() jobRoutes[soundJob] {
	return jobRoutes[soundJob]{
		kind: "sound", store: &s.genSound, enabled: s.genEnabled,
		cancel: s.cancelSound, show: soundResponse,
	}
}

// --- /v1/sound/jobs ---------------------------------------------------------

func (s *Server) handleSoundCreate(w http.ResponseWriter, r *http.Request) {
	s.createSound(w, r, "")
}

// createSound submits a sound job. A non-empty instID (the Try it dialog's
// route) replaces the request's model.
func (s *Server) createSound(w http.ResponseWriter, r *http.Request, instID string) {
	if !s.genEnabled() {
		writeNotEnabled(w, "sound")
		return
	}
	var req soundRequest
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, soundJSONLimit))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&req); err != nil {
		openAIError(w, http.StatusBadRequest, "invalid_request_error", "bad_request", "the body is not valid JSON: "+err.Error())
		return
	}
	if instID != "" {
		req.Model = instID
	}
	inst, pe := s.pickSoundInstance(req.Model)
	if pe != nil {
		writeRequestError(w, pe)
		return
	}
	set, err := s.gen.ModelSet(inst.ModelSetID)
	if err != nil {
		writeOpenAIError(w, http.StatusNotFound, "model_not_found", err.Error())
		return
	}
	m, ok := generation.AudioCppModelFor(set)
	if !ok {
		writeOpenAIError(w, http.StatusBadRequest, "not_sound_model", "model set "+set.ID+" is not a sound-effect set from the catalog")
		return
	}
	p, pe := checkSoundRequest(m, req)
	if pe != nil {
		writeRequestError(w, pe)
		return
	}
	job, err := s.submitSound(inst, set, m, p)
	if err != nil {
		writeQueueError(w, err)
		return
	}
	view, _ := s.genSound.view(job.ID)
	writeJobAccepted(w, view.ID, view.Status, view.Phase, view.Position)
}

func (s *Server) handleSoundGet(w http.ResponseWriter, r *http.Request) {
	if j, ok := s.soundJobRoutes().jobOr404(w, chi.URLParam(r, "id")); ok {
		respondJSON(w, soundResponse(j))
	}
}

func (s *Server) handleSoundList(w http.ResponseWriter, r *http.Request) {
	s.soundJobRoutes().list(w, r)
}

func (s *Server) handleSoundDelete(w http.ResponseWriter, r *http.Request) {
	s.soundJobRoutes().delete(w, r)
}

// handleSoundTakeAudio serves one take's WAV. A take that was made stays
// downloadable when a later take fails or the job is cancelled.
func (s *Server) handleSoundTakeAudio(w http.ResponseWriter, r *http.Request) {
	j, ok := s.soundJobRoutes().jobOr404(w, chi.URLParam(r, "id"))
	if !ok {
		return
	}
	n, err := strconv.Atoi(chi.URLParam(r, "n"))
	if err != nil || n < 0 || n >= len(j.Takes) {
		writeOpenAIError(w, http.StatusNotFound, "take_not_found", fmt.Sprintf("job %s has takes 0 to %d", j.ID, len(j.Takes)-1))
		return
	}
	t := j.Takes[n]
	if t.Status != jobSucceeded || t.path == "" {
		openAIError(w, http.StatusConflict, "invalid_request_error", "not_ready", "take "+strconv.Itoa(n)+" is "+t.Status)
		return
	}
	w.Header().Set("Content-Type", "audio/wav")
	w.Header().Set("Content-Disposition", fmt.Sprintf("attachment; filename=%q", fmt.Sprintf("%s-%s-%d.wav", j.ModelSet, j.ID, n)))
	http.ServeFile(w, r, t.path)
}

// --- Try it dialog (/api, no API key, like the rest of the UI) --------------

// handleGenSoundCreate is the Try it dialog's Make sounds: a sound job on
// instance {id}.
func (s *Server) handleGenSoundCreate(w http.ResponseWriter, r *http.Request) {
	s.createSound(w, r, chi.URLParam(r, "id"))
}

// handleGenSoundGet is handleSoundGet with the audio URLs under /api.
func (s *Server) handleGenSoundGet(w http.ResponseWriter, r *http.Request) {
	if j, ok := s.soundJobRoutes().jobOr404(w, chi.URLParam(r, "id")); ok {
		respondJSON(w, soundResponseAt(soundUIPrefix, j))
	}
}

// soundTryInfo is what an audio.cpp row's Try it button gives the dialog.
type soundTryInfo struct {
	MinSeconds  float64                 `json:"min_seconds"`
	MaxSeconds  float64                 `json:"max_seconds"`
	MaxTakes    int                     `json:"max_takes"`
	Note        string                  `json:"note,omitempty"`
	Attribution *generation.Attribution `json:"attribution,omitempty"`
}

// soundTryJSON is the Try it dialog's data for an audio.cpp set, or ""
// for a set that is not a sound-effect set from the catalog.
func soundTryJSON(set generation.ModelSet) string {
	m, ok := generation.AudioCppModelFor(set)
	if !ok {
		return ""
	}
	info := soundTryInfo{MinSeconds: m.MinSeconds, MaxSeconds: m.MaxSeconds, MaxTakes: soundMaxTakes,
		Attribution: generation.SetAttribution(set)}
	if m.FullWindow {
		info.Note = "Each take takes about 30–40 s, whatever its length."
	}
	b, _ := json.Marshal(info)
	return string(b)
}
