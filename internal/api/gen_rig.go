package api

// Rig jobs (/v1/3d/rig/jobs): a 3D model in, the same model with a skeleton
// and skin weights out. The model is a GLB file, or the one of a finished 3D
// job. gen_rig_run.go has the run of the engine.

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"math"
	"math/rand/v2"
	"mime/multipart"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/tmac1973/llama-toolchest/internal/generation"
	"github.com/tmac1973/llama-toolchest/internal/glb"
)

// Rig job limits.
const (
	rigFileLimit = 256 << 20
	// rigBodyLimit is the largest form: the file, and a little for the other
	// fields.
	rigBodyLimit = rigFileLimit + 64<<10
	// rigJSONLimit is the largest JSON request, which has no file in it.
	rigJSONLimit = 64 << 10
	// rigTimeout caps one run of the engine. The time before it, in which an
	// LLM may have to finish its requests, does not count.
	rigTimeout = 10 * time.Minute
)

// Rig job phases, in the order a job goes through them.
const (
	rigPhaseQueued    = "queued"
	rigPhaseRigging   = "rigging"
	rigPhaseFinishing = "finishing"
)

// What a rig job says about the skeleton that it made.
const (
	rigHumanoid = "humanoid"
	rigOther    = "other"
)

// rigJob is one 3D model that gets a skeleton.
type rigJob struct {
	genJob
	ModelSet string `json:"model_set"`
	// SourceJob is the 3D job that made the model. It is empty for an upload.
	SourceJob string     `json:"source_job,omitempty"`
	Seed      int        `json:"seed"`
	BoneNames glb.Scheme `json:"bone_names"`
	// These describe the finished model.
	Skeleton  string `json:"skeleton,omitempty"`
	Joints    int    `json:"joints,omitempty"`
	Triangles int    `json:"triangles,omitempty"`
	Vertices  int    `json:"vertices,omitempty"`
	SizeBytes int    `json:"size_bytes,omitempty"`
	ModelURL  string `json:"model_url,omitempty"`

	path string
}

func (j rigJob) state() jobState {
	var files []string
	if j.path != "" {
		files = []string{j.path}
	}
	return j.jobState(files)
}

// rigJobPrivate keeps the model's file path across restarts.
type rigJobPrivate struct {
	Path string `json:"path,omitempty"`
}

func (j rigJob) private() any { return rigJobPrivate{Path: j.path} }

func (j rigJob) restored(raw json.RawMessage, now time.Time) (rigJob, error) {
	var p rigJobPrivate
	if len(raw) > 0 {
		if err := json.Unmarshal(raw, &p); err != nil {
			return j, err
		}
	}
	j.path = p.Path
	j.restore(now)
	return j, nil
}

func (j rigJob) withPosition(n int) rigJob {
	j.Position = n
	return j
}

// rigDir holds the finished files, <id>.glb. Every other file in it has a "-"
// in its name and is there only for a while: the input of a job, and a copy
// that is sent to a client.
func (s *Server) rigDir() string {
	return filepath.Join(s.cfg.DataDir, "gen-output", "3d-rig")
}

// rigInputFile is where the model of a job is until the job ends.
func (s *Server) rigInputFile(id string) string {
	return filepath.Join(s.rigDir(), id+"-input.glb")
}

// clearRigFiles removes the files that a stop of llama-toolchest left behind
// in the middle of a job or a download. At start nothing needs them.
func (s *Server) clearRigFiles() {
	entries, err := os.ReadDir(s.rigDir())
	if err != nil {
		return
	}
	for _, e := range entries {
		if !e.IsDir() && strings.Contains(e.Name(), "-") {
			os.Remove(filepath.Join(s.rigDir(), e.Name()))
		}
	}
}

// glbTurn lets one caller at a time read a whole 3D model. Reading one can
// take 0.8 GB of memory for a short time (glb.ParseMesh, and everything in
// that package that changes a file), so everything that reads a model from
// outside goes through it: the check of a request, a job before and after the
// engine, and a download with other bone names. The zero value is ready.
type glbTurn struct {
	once sync.Once
	busy chan struct{}
}

// do runs f once no other f runs. When ctx ends first, it returns the error of
// ctx and does not run f, so a client that went away takes no turn. f must not
// wait for anything slow, such as a GPU or a client.
func (t *glbTurn) do(ctx context.Context, f func() error) error {
	t.once.Do(func() { t.busy = make(chan struct{}, 1) })
	select {
	case t.busy <- struct{}{}:
	case <-ctx.Done():
		return ctx.Err()
	}
	defer func() { <-t.busy }()
	if err := ctx.Err(); err != nil {
		return err // the turn was free, and ctx had ended too
	}
	return f()
}

// --- the request --------------------------------------------------------------

// rigParams is a request as it was read. The model is in a file.
type rigParams struct {
	model     string
	job       string // the 3D job to take the model from
	seed      int
	boneNames glb.Scheme
}

const rigOneInput = "send one model: a GLB file as file, or the ID of a 3D job as job"

// set reads one field other than the file. An empty value counts as not given.
func (p *rigParams) set(name, value string) *requestError {
	value = strings.TrimSpace(value)
	switch name {
	case "model":
		p.model = value
	case "job":
		if value != "" && p.job != "" {
			return badRequest("too_many_inputs", rigOneInput)
		}
		p.job = value
	case "seed":
		if value == "" {
			return nil
		}
		n, err := strconv.Atoi(value)
		if err != nil || n < 0 || n > math.MaxInt32 {
			return badRequest("bad_seed", "seed must be a whole number from 0 to %d", math.MaxInt32)
		}
		p.seed = n
	case "bone_names":
		if value == "" {
			return nil
		}
		names, e := rigBoneNames(value)
		if e != nil {
			return e
		}
		p.boneNames = names
	default:
		return badRequest("bad_request", "unknown field %q", name)
	}
	return nil
}

func rigBoneNames(value string) (glb.Scheme, *requestError) {
	if !slices.Contains(glb.Schemes, glb.Scheme(value)) {
		return "", badRequest("bad_bone_names", "bone_names must be mixamo, godot or none")
	}
	return glb.Scheme(value), nil
}

// readRigRequest reads a job request: a multipart form, whose file it writes
// to input, or JSON with the ID of a 3D job. The caller removes input, also
// when there is an error. A random seed is picked when none is given.
func readRigRequest(w http.ResponseWriter, r *http.Request, input string) (rigParams, *requestError) {
	p := rigParams{seed: int(rand.Int32()), boneNames: glb.Mixamo}
	files := 0
	var e *requestError
	if isMultipartForm(r) {
		if r.ContentLength > rigBodyLimit {
			return p, tooLargeError(rigBodyLimit) // before any of it is written
		}
		r.Body = http.MaxBytesReader(w, r.Body, rigBodyLimit)
		e = readJobForm(r, rigBodyLimit, "file", func(part *multipart.Part) *requestError {
			if files++; files > 1 {
				return badRequest("too_many_inputs", rigOneInput)
			}
			return saveRigInput(input, part)
		}, p.set)
		if e == nil {
			// The server notices that a client went away only after it has read
			// the whole body, and a form can end before the body does.
			io.Copy(io.Discard, r.Body)
		}
	} else {
		r.Body = http.MaxBytesReader(w, r.Body, rigJSONLimit)
		e = readJobJSON(r, rigJSONLimit, "file", func(json.RawMessage) *requestError {
			return badRequest("bad_request", "a file goes into a multipart form, not into JSON")
		}, p.set)
		if e != nil && e.code == "too_large" {
			e.msg += "; send a file in a multipart form, not in JSON"
		}
	}
	switch {
	case e != nil:
		return p, e
	case files == 0 && p.job == "":
		return p, badRequest("missing_input", "the request has no model; "+rigOneInput)
	case files > 0 && p.job != "":
		return p, badRequest("too_many_inputs", rigOneInput)
	}
	return p, nil
}

// saveRigInput writes src to the new file input, up to the size limit.
func saveRigInput(input string, src io.Reader) *requestError {
	failed := func(err error) *requestError {
		return &requestError{http.StatusInternalServerError, "server_error", "saving the model: " + err.Error()}
	}
	if err := os.MkdirAll(filepath.Dir(input), 0o755); err != nil {
		return failed(err)
	}
	f, err := os.OpenFile(input, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644)
	if err != nil {
		return failed(err)
	}
	n, err := io.Copy(f, io.LimitReader(src, rigFileLimit+1))
	if closed := f.Close(); err == nil {
		err = closed
	}
	var disk *fs.PathError
	switch {
	case errors.As(err, &disk):
		return failed(err)
	case err != nil:
		return bodyError("reading the file", rigBodyLimit, err)
	case n > rigFileLimit:
		return &requestError{http.StatusRequestEntityTooLarge, "too_large", fmt.Sprintf("the file is larger than %d MiB", rigFileLimit>>20)}
	}
	return nil
}

// copy3DModel copies the model of the 3D job id to input. That job can be
// deleted while the rig job waits. id comes from the request and is only
// looked up; the path is the one that toolchest gave the file.
func (s *Server) copy3DModel(id, input string) *requestError {
	gone := &requestError{http.StatusNotFound, "job_not_found", fmt.Sprintf("no 3D job %q", id)}
	j, ok := s.gen3D.view(id)
	if !ok {
		return gone
	}
	if j.Status != jobSucceeded || j.path == "" {
		return &requestError{http.StatusConflict, "job_not_ready", "the 3D job is " + j.Status}
	}
	f, err := os.Open(j.path)
	if errors.Is(err, fs.ErrNotExist) {
		return gone // it was deleted just now
	}
	if err != nil {
		return &requestError{http.StatusInternalServerError, "server_error", "reading the 3D model: " + err.Error()}
	}
	defer f.Close()
	return saveRigInput(input, f)
}

// checkRigInput refuses a file that cannot get a skeleton.
func (s *Server) checkRigInput(ctx context.Context, input string) *requestError {
	_, err := s.readRigInput(ctx, input)
	var refusal *glb.Refusal
	switch {
	case errors.As(err, &refusal):
		return badRequest(refusal.Code, "%s", refusal.Message)
	case err != nil:
		return &requestError{http.StatusInternalServerError, "server_error", "reading the model: " + err.Error()}
	}
	return nil
}

func (s *Server) readRigInput(ctx context.Context, input string) (mesh *glb.Mesh, err error) {
	err = s.glbTurn.do(ctx, func() error {
		b, err := os.ReadFile(input)
		if err == nil {
			mesh, err = glb.ParseMesh(b)
		}
		return err
	})
	return mesh, err
}

// pickRigInstance chooses the instance for a request.
func (s *Server) pickRigInstance(model string) (generation.Instance, *requestError) {
	inst, pe := s.pickInstance(model, generation.KindSkinTokens)
	return inst, s.otherKindError(pe, model, "not_rig_model", "a rigging model",
		"there is no rigging instance; download SkinTokens and add an instance on the toolchest's Server page")
}

// --- the job ------------------------------------------------------------------

// submitRig queues the job id on the instance's GPU and runs it in the
// background. It fails at once when the GPU's queue is full. The job's model
// is in rigInputFile.
func (s *Server) submitRig(id string, inst generation.Instance, p rigParams) error {
	ticket, err := s.genQueue.Submit(inst.GPU, inst.ID, generation.KindSkinTokens)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithCancel(context.Background())
	job := &rigJob{
		genJob: genJob{
			ID: id, InstanceID: inst.ID, Status: jobQueued, Phase: rigPhaseQueued,
			Submitted: ticket.Info().Submitted, cancel: cancel, ticket: ticket,
		},
		ModelSet: inst.ModelSetID, SourceJob: p.job, Seed: p.seed, BoneNames: p.boneNames,
	}
	if started := ticket.Info().Started; !started.IsZero() {
		job.Status, job.Phase, job.Started = jobRunning, rigPhaseRigging, &started
	}
	s.genRigJobs.add(job)
	go s.runRigJob(ctx, id, inst, p, ticket)
	return nil
}

// runRigJob waits for the GPU, has the engine make the rig, adds it to the
// model and saves that.
func (s *Server) runRigJob(ctx context.Context, id string, inst generation.Instance, p rigParams, ticket *generation.Ticket) {
	defer os.Remove(s.rigInputFile(id))
	// finish ends the job, unless it was cancelled meanwhile, and reports
	// whether it did.
	finish := func(status, errMsg string, result func(*rigJob)) bool {
		now := time.Now()
		done := false
		s.genRigJobs.update(id, func(j *rigJob) {
			if j.Status == jobCancelled {
				return
			}
			j.Status, j.Phase, j.Error, j.Finished = status, "", errMsg, &now
			if result != nil {
				result(j)
			}
			done = true
		})
		return done
	}
	fail := func(err error) {
		if ctx.Err() != nil {
			finish(jobCancelled, "", nil)
		} else if finish(jobFailed, err.Error(), nil) {
			slog.Warn("rig job failed", "job", id, "instance", inst.ID, "error", err)
		}
	}
	if err := ticket.Wait(ctx); err != nil {
		fail(err)
		return
	}
	mesh, out, started, err := s.rigOnGPU(ctx, id, inst, p.seed, ticket)
	if err != nil {
		fail(err)
		return
	}
	if !startJob(&s.genRigJobs, id, rigPhaseFinishing) {
		return // cancelled
	}
	made, err := s.addRig(ctx, id, mesh, out, p.boneNames)
	if err != nil {
		removeFiles(made.path)
		fail(err)
		return
	}
	if !finish(jobSucceeded, "", func(j *rigJob) {
		j.Skeleton, j.Joints, j.Triangles, j.Vertices = made.skeleton, made.joints, made.info.Triangles, made.info.Vertices
		j.SizeBytes, j.path = made.size, made.path
	}) {
		removeFiles(made.path) // the job was cancelled or deleted meanwhile
		return
	}
	s.recordGenTiming(inst, genUnitRig, 1, started)
}

// rigOnGPU has the engine make the rig for the model of the job id, and returns
// the model, the engine's file and when the engine started. The job has the
// GPU's turn, and gives it back here: the rest needs no GPU.
func (s *Server) rigOnGPU(ctx context.Context, id string, inst generation.Instance, seed int, ticket *generation.Ticket) (mesh *glb.Mesh, out []byte, started time.Time, err error) {
	defer ticket.Done()
	startJob(&s.genRigJobs, id, rigPhaseRigging)
	if mesh, err = s.readRigInput(ctx, s.rigInputFile(id)); err != nil {
		return nil, nil, started, fmt.Errorf("reading the model: %w", err)
	}
	inst, set, err := s.prepareRig(ctx, inst.ID, ticket.Info().GPU)
	if err != nil {
		return nil, nil, started, err
	}
	limit := rigTimeout
	if s.testRigTimeout > 0 {
		limit = s.testRigTimeout
	}
	runCtx, stop := context.WithTimeout(ctx, limit)
	defer stop()
	started = time.Now()
	out, err = s.runRig(runCtx, inst, set, mesh.EngineFile(), seed)
	if errors.Is(err, context.DeadlineExceeded) {
		err = fmt.Errorf("the rig was not ready after %.0f minutes", rigTimeout.Minutes())
	}
	return mesh, out, started, err
}

// riggedModel is the finished file of a job.
type riggedModel struct {
	path     string
	size     int
	info     glb.Info
	skeleton string
	joints   int
}

// addRig adds the rig from the engine's file out to mesh, and saves the result
// as the file of the job id. With an error, the file can be there in part.
func (s *Server) addRig(ctx context.Context, id string, mesh *glb.Mesh, out []byte, names glb.Scheme) (made riggedModel, err error) {
	err = s.glbTurn.do(ctx, func() error {
		rig, err := glb.ReadRig(out, mesh)
		if err != nil {
			return fmt.Errorf("the engine's file is wrong: %w", err)
		}
		b, err := mesh.WithRig(rig, glb.Names(rig, names))
		if err != nil {
			return fmt.Errorf("adding the skeleton: %w", err)
		}
		if made.info, err = glb.Read(b); err != nil {
			return fmt.Errorf("reading the rigged model: %w", err)
		}
		made.size, made.joints, made.skeleton = len(b), len(rig.Joints), rigOther
		if _, ok := glb.Humanoid(rig); ok {
			made.skeleton = rigHumanoid
		}
		made.path = filepath.Join(s.rigDir(), id+".glb")
		if err := os.WriteFile(made.path, b, 0o644); err != nil {
			return fmt.Errorf("saving: %w", err)
		}
		return nil
	})
	return made, err
}

// --- /v1/3d/rig/jobs ----------------------------------------------------------

// rigResponse is a job as the /v1/3d/rig/jobs routes return it.
func rigResponse(j rigJob) rigJob { return rigResponseAt("/v1/3d/rig/jobs/", j) }

// rigResponseAt is a job with a finished model's model_url under prefix.
func rigResponseAt(prefix string, j rigJob) rigJob {
	if j.Status == jobSucceeded {
		j.ModelURL = prefix + j.ID + "/model"
	}
	return j
}

func (s *Server) rigRoutes() jobRoutes[rigJob] {
	return jobRoutes[rigJob]{
		kind: "rig", store: &s.genRigJobs, enabled: s.genEnabled,
		cancel: func(id string) bool { return cancelJob(&s.genRigJobs, id) }, show: rigResponse,
	}
}

func (s *Server) handleRigCreate(w http.ResponseWriter, r *http.Request) {
	if !s.genEnabled() {
		writeNotEnabled(w, "rig")
		return
	}
	id := newGenJobID()
	input := s.rigInputFile(id)
	submitted := false
	defer func() {
		if !submitted {
			os.Remove(input)
		}
	}()
	p, pe := readRigRequest(w, r, input)
	if pe == nil && p.job != "" {
		pe = s.copy3DModel(p.job, input)
	}
	if pe == nil {
		pe = s.checkRigInput(r.Context(), input)
	}
	if r.Context().Err() != nil {
		return // the client went away
	}
	// The instance is picked last, when the requests that were checked before
	// this one are in the queue.
	var inst generation.Instance
	if pe == nil {
		inst, pe = s.pickRigInstance(p.model)
	}
	if pe != nil {
		writeRequestError(w, pe)
		return
	}
	if err := s.submitRig(id, inst, p); err != nil {
		writeQueueError(w, err)
		return
	}
	submitted = true // the job removes its input
	view, _ := s.genRigJobs.view(id)
	writeJobAccepted(w, view.ID, view.Status, view.Phase, view.Position)
}

func (s *Server) handleRigGet(w http.ResponseWriter, r *http.Request) {
	if j, ok := s.rigRoutes().jobOr404(w, chi.URLParam(r, "id")); ok {
		respondJSON(w, rigResponse(j))
	}
}

func (s *Server) handleRigList(w http.ResponseWriter, r *http.Request) {
	s.rigRoutes().list(w, r)
}

func (s *Server) handleRigDelete(w http.ResponseWriter, r *http.Request) {
	s.rigRoutes().delete(w, r)
}

func (s *Server) handleRigModel(w http.ResponseWriter, r *http.Request) {
	s.serveRigModel(w, r, true)
}

// finishedRig is the finished job that a request names. Otherwise it answers
// the request and reports false.
func (s *Server) finishedRig(w http.ResponseWriter, r *http.Request) (rigJob, bool) {
	j, ok := s.rigRoutes().jobOr404(w, chi.URLParam(r, "id"))
	if ok && (j.Status != jobSucceeded || j.path == "") {
		writeOpenAIError(w, http.StatusConflict, "not_ready", "the job is "+j.Status)
		return j, false
	}
	return j, ok
}

// serveRigModel answers with a finished job's GLB file, with other bone names
// when ?bone_names= asks for them. With named, the answer is a download with a
// file name.
func (s *Server) serveRigModel(w http.ResponseWriter, r *http.Request, named bool) {
	j, ok := s.finishedRig(w, r)
	if !ok {
		return
	}
	names := j.BoneNames
	if value := r.URL.Query().Get("bone_names"); value != "" {
		var e *requestError
		if names, e = rigBoneNames(value); e != nil {
			writeRequestError(w, e)
			return
		}
	}
	filename := ""
	if named {
		filename = j.ModelSet + "-" + j.ID + ".glb"
	}
	// The joints of a skeleton that is not human-like have the same names in
	// every scheme.
	if names != j.BoneNames && j.Skeleton == rigHumanoid {
		s.serveRigCopy(w, r, j, filename, func(b []byte) ([]byte, error) { return glb.Rename(b, names) })
		return
	}
	setGLBHeaders(w, filename)
	http.ServeFile(w, r, j.path)
}

// setGLBHeaders readies an answer that is a GLB file. With a filename, it is a
// download.
func setGLBHeaders(w http.ResponseWriter, filename string) {
	w.Header().Set("Content-Type", "model/gltf-binary")
	if filename != "" {
		attachment(w, filename)
	}
}

// serveRigCopy answers with a changed copy of a finished job's file. The copy
// goes to a file first, so a slow client holds no memory and no turn.
func (s *Server) serveRigCopy(w http.ResponseWriter, r *http.Request, j rigJob, filename string, change func([]byte) ([]byte, error)) {
	var f *os.File
	err := s.glbTurn.do(r.Context(), func() error {
		b, err := os.ReadFile(j.path)
		if err != nil {
			return err
		}
		if b, err = change(b); err != nil {
			return err
		}
		if f, err = os.CreateTemp(s.rigDir(), j.ID+"-copy-*.glb"); err != nil {
			return err
		}
		_, err = f.Write(b)
		return err
	})
	if f != nil {
		defer os.Remove(f.Name())
		defer f.Close()
	}
	if r.Context().Err() != nil {
		return // the client went away
	}
	if err != nil {
		writeOpenAIError(w, http.StatusInternalServerError, "server_error", "reading the model: "+err.Error())
		return
	}
	setGLBHeaders(w, filename)
	http.ServeContent(w, r, "", *j.Finished, f)
}
