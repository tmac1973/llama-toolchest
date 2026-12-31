package api

// 3D jobs (/v1/3d/jobs): one picture in, one GLB file out, made by a
// trellis-server instance.

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"maps"
	"math"
	"math/rand/v2"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/tmac1973/llama-toolchest/internal/generation"
	"github.com/tmac1973/llama-toolchest/internal/glb"
)

// 3D job limits.
const (
	// model3DBodyLimit is the largest request: a picture of
	// picture3DMaxBytes as base64, and the other fields.
	model3DBodyLimit  = 48 << 20
	model3DFieldLimit = 1 << 10
	model3DMinFaces   = 1_000
	model3DMaxFaces   = 500_000
	// model3DTimeout caps the work on one model, as Measure is capped, so
	// a server that hangs does not hold the GPU for ever.
	model3DTimeout = measureTrellisTimeout
)

// model3DTextureSizes are the widths of the texture, in pixels.
var model3DTextureSizes = []int{512, 1024, 2048, 4096}

// 3D job phases, in the order a job goes through them.
const (
	phase3DQueued    = "queued"
	phase3DStarting  = "starting"
	phase3DPreparing = "preparing"
	phase3DStructure = "structure"
	phase3DShape     = "shape"
	phase3DTexture   = "texture"
	phase3DFinishing = "finishing"
)

var model3DPhases = []string{phase3DQueued, phase3DStarting, phase3DPreparing, phase3DStructure, phase3DShape, phase3DTexture, phase3DFinishing}

// model3DStages gives the phase that each stage line of trellis-server's
// log starts. The stages before them are phase3DPreparing.
var model3DStages = map[string]string{
	"[3/6]": phase3DStructure,
	"[4/7]": phase3DShape,
	"[5/7]": phase3DShape,
	"[6/7]": phase3DTexture,
	"[7/7]": phase3DFinishing,
}

// model3DJob is one 3D model made from one picture.
type model3DJob struct {
	genJob
	ModelSet      string `json:"model_set"`
	Resolution    int    `json:"resolution"`
	Seed          int    `json:"seed"`
	Faces         int    `json:"faces"`
	TextureSize   int    `json:"texture_size"`
	TextureFormat string `json:"texture_format"`
	NormalMap     bool   `json:"normal_map"`
	BgRemoval     string `json:"bg_removal"`
	UV            string `json:"uv"`
	// These describe the finished model.
	Triangles int    `json:"triangles,omitempty"`
	Vertices  int    `json:"vertices,omitempty"`
	SizeBytes int    `json:"size_bytes,omitempty"`
	ModelURL  string `json:"model_url,omitempty"`

	path string
}

func (j model3DJob) state() jobState {
	var files []string
	if j.path != "" {
		files = []string{j.path}
	}
	return j.jobState(files)
}

// model3DPrivate keeps the model's file path across restarts.
type model3DPrivate struct {
	Path string `json:"path,omitempty"`
}

func (j model3DJob) private() any { return model3DPrivate{Path: j.path} }

func (j model3DJob) restored(raw json.RawMessage, now time.Time) (model3DJob, error) {
	var p model3DPrivate
	if len(raw) > 0 {
		if err := json.Unmarshal(raw, &p); err != nil {
			return j, err
		}
	}
	j.path = p.Path
	j.restore(now)
	return j, nil
}

func (j model3DJob) withPosition(n int) model3DJob {
	j.Position = n
	return j
}

func (s *Server) model3DDir() string {
	return filepath.Join(s.cfg.DataDir, "gen-output", "3d")
}

// model3DParams is a request as it was read. A resolution, a number of
// faces or a texture size of 0 was not given.
type model3DParams struct {
	model         string
	picture       []byte
	resolution    int
	seed          int
	faces         int
	textureSize   int
	textureFormat string
	normalMap     bool
	bgRemoval, uv string
}

// model3DFieldErrors names the values each field takes. A wrong value is
// refused with the code "bad_" and the field's name.
var model3DFieldErrors = map[string]string{
	"resolution":     "resolution must be 512, 1024 or 1536",
	"seed":           fmt.Sprintf("seed must be a whole number from 0 to %d", math.MaxInt32),
	"faces":          fmt.Sprintf("faces must be a whole number from %d to %d", model3DMinFaces, model3DMaxFaces),
	"texture_size":   "texture_size must be 512, 1024, 2048 or 4096",
	"texture_format": "texture_format must be png or webp",
	"normal_map":     "normal_map must be true or false",
	"bg_removal":     "bg_removal must be auto, birefnet or threshold",
	"uv":             "uv must be xatlas or box",
}

// set reads one field other than the picture. An empty value counts as not
// given.
func (p *model3DParams) set(name, value string) *requestError {
	value = strings.TrimSpace(value)
	if name == "model" {
		p.model = value
		return nil
	}
	refusal, known := model3DFieldErrors[name]
	if !known {
		return badRequest("bad_request", "unknown field %q", name)
	}
	if value == "" {
		return nil
	}
	ok := false
	number := func(to *int, allowed func(int) bool) {
		if n, err := strconv.Atoi(value); err == nil && allowed(n) {
			*to, ok = n, true
		}
	}
	oneOf := func(to *string, allowed ...string) {
		if slices.Contains(allowed, value) {
			*to, ok = value, true
		}
	}
	switch name {
	case "resolution":
		number(&p.resolution, func(n int) bool { return slices.Contains(generation.TrellisResolutions, n) })
	case "seed":
		// trellis-server reads a signed 32-bit number.
		number(&p.seed, func(n int) bool { return n >= 0 && n <= math.MaxInt32 })
	case "faces":
		number(&p.faces, func(n int) bool { return n >= model3DMinFaces && n <= model3DMaxFaces })
	case "texture_size":
		number(&p.textureSize, func(n int) bool { return slices.Contains(model3DTextureSizes, n) })
	case "texture_format":
		oneOf(&p.textureFormat, "png", "webp")
	case "normal_map":
		if value == "true" || value == "false" {
			p.normalMap, ok = value == "true", true
		}
	case "bg_removal":
		oneOf(&p.bgRemoval, "auto", "birefnet", "threshold")
	case "uv":
		oneOf(&p.uv, "xatlas", "box")
	}
	if !ok {
		return badRequest("bad_"+name, "%s", refusal)
	}
	return nil
}

// read3DRequest reads a job request: a multipart form with the picture as
// the image file, or JSON with it as base64 or a data URL. The picture is
// checked, and ready for trellis-server. A random seed is picked when none
// is given.
func read3DRequest(w http.ResponseWriter, r *http.Request) (model3DParams, *requestError) {
	p := model3DParams{seed: int(rand.Int32()), textureFormat: "png", bgRemoval: "auto", uv: "xatlas"}
	r.Body = http.MaxBytesReader(w, r.Body, model3DBodyLimit)
	read := p.readJSON
	if isMultipartForm(r) {
		read = p.readForm
	}
	pictures, e := read(r)
	switch {
	case e != nil:
		return p, e
	case len(pictures) == 0:
		return p, badRequest("missing_image", "the request has no picture; send one as image")
	case len(pictures) > 1:
		return p, badRequest("too_many_images", "a 3D model is made from one picture; this request has %d", len(pictures))
	case len(pictures[0]) > picture3DMaxBytes:
		return p, &requestError{http.StatusRequestEntityTooLarge, "too_large", fmt.Sprintf("the picture is larger than %d MiB", picture3DMaxBytes>>20)}
	}
	p.picture, e = check3DPicture(pictures[0])
	return p, e
}

// bodyError is the refusal for a body that cannot be read.
func bodyError(what string, err error) *requestError {
	if isTooLarge(err) {
		return tooLargeError(model3DBodyLimit)
	}
	return badRequest("bad_request", "%s: %v", what, err)
}

func (p *model3DParams) readForm(r *http.Request) (pictures [][]byte, e *requestError) {
	const reading = "reading the form"
	form, err := r.MultipartReader()
	if err != nil {
		return nil, bodyError(reading, err)
	}
	for {
		part, err := form.NextPart()
		if errors.Is(err, io.EOF) {
			return pictures, nil
		}
		if err != nil {
			return nil, bodyError(reading, err)
		}
		if part.FormName() == "image" {
			// The body's own limit keeps this small enough for memory.
			data, err := io.ReadAll(part)
			if err != nil {
				return nil, bodyError(reading, err)
			}
			pictures = append(pictures, data)
			continue
		}
		value, err := io.ReadAll(io.LimitReader(part, model3DFieldLimit+1))
		if err != nil {
			return nil, bodyError(reading, err)
		}
		if len(value) > model3DFieldLimit {
			return nil, badRequest("bad_request", "field %q is too long", part.FormName())
		}
		if e := p.set(part.FormName(), string(value)); e != nil {
			return nil, e
		}
	}
}

func (p *model3DParams) readJSON(r *http.Request) (pictures [][]byte, e *requestError) {
	body, err := io.ReadAll(r.Body)
	if err != nil {
		return nil, bodyError("reading the request", err)
	}
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(body, &fields); err != nil {
		return nil, badRequest("bad_request", "the body is not valid JSON or a multipart form: %v", err)
	}
	for _, name := range slices.Sorted(maps.Keys(fields)) {
		raw := fields[name]
		if string(raw) == "null" {
			continue
		}
		if name == "image" {
			if pictures, e = jsonPictures(raw); e != nil {
				return nil, e
			}
			continue
		}
		// A string is taken without its quotes, and a number or a boolean
		// as it is written; set refuses anything else.
		value := string(raw)
		if raw[0] == '"' {
			if err := json.Unmarshal(raw, &value); err != nil {
				return nil, badRequest("bad_request", "field %q: %v", name, err)
			}
		}
		if e := p.set(name, value); e != nil {
			return nil, e
		}
	}
	return pictures, nil
}

// jsonPictures reads the image field of a JSON request. A list is read
// too, so that several pictures get the right refusal.
func jsonPictures(raw json.RawMessage) ([][]byte, *requestError) {
	var texts []string
	if json.Unmarshal(raw, &texts) != nil {
		texts = make([]string, 1)
		if json.Unmarshal(raw, &texts[0]) != nil {
			return nil, bad3DPicture("image must be the picture as base64 or a data URL")
		}
	}
	var pictures [][]byte
	for _, text := range texts {
		if text == "" {
			continue
		}
		data, err := base64.StdEncoding.DecodeString(stripDataURL(text))
		if err != nil {
			return nil, bad3DPicture("image must be the picture as base64 or a data URL: %v", err)
		}
		pictures = append(pictures, data)
	}
	return pictures, nil
}

// otherKindError makes a model_not_found refusal clearer: for a model of
// another kind it is notCode, "model x is not <what>"; for a request that
// names none, there is no instance of the kind at all, and it is none.
func (s *Server) otherKindError(pe *requestError, model, notCode, what, none string) *requestError {
	if pe == nil || pe.code != "model_not_found" {
		return pe
	}
	if model == "" {
		return &requestError{http.StatusNotFound, "model_not_found", none}
	}
	for _, i := range s.gen.Instances() {
		if i.ID == model || i.ModelSetID == model {
			return badRequest(notCode, "model %s is not %s", model, what)
		}
	}
	return pe
}

// pick3DInstance chooses the instance for a request and settles its
// resolution: the one asked for, or the default, or the highest that a
// usable instance is allowed when that is lower. Two instances of a set
// can have different limits, so only those that allow the resolution are
// in the choice.
func (s *Server) pick3DInstance(model string, resolution int) (generation.Instance, int, *requestError) {
	usable, pe := s.usableInstances(model, generation.KindTrellis)
	if pe != nil {
		return generation.Instance{}, 0, s.otherKindError(pe, model, "not_3d_model", "a 3D model",
			"there is no 3D instance; download a TRELLIS.2 set and add an instance on the toolchest's Server page")
	}
	limit := func(i generation.Instance) int {
		n, _ := generation.TrellisLimit(i)
		return n
	}
	highest := slices.MaxFunc(usable, func(a, b generation.Instance) int { return limit(a) - limit(b) })
	if resolution == 0 {
		resolution = min(generation.TrellisDefaultResolution, limit(highest))
	}
	allowed := slices.DeleteFunc(usable, func(i generation.Instance) bool { return limit(i) < resolution })
	if len(allowed) == 0 {
		return generation.Instance{}, 0, over3DResolution(highest, resolution)
	}
	return s.readiestInstance(allowed), resolution, nil
}

// over3DResolution refuses a resolution above inst's limit.
func over3DResolution(inst generation.Instance, resolution int) *requestError {
	const code = "over_measured_resolution"
	if limit, measured := generation.TrellisLimit(inst); measured {
		return badRequest(code, "%s is measured for resolutions up to %d. This request is %d, which needs more GPU memory than the reservation covers. "+
			"To allow it, measure the instance at %d on the Server page.", inst.ID, limit, resolution, resolution)
	}
	return badRequest(code, "%s is only allowed resolution %d, because it has not been measured at a higher one (or its reservation was set below what that measurement needs). "+
		"To allow %d, measure the instance at %d on the Server page.", inst.ID, generation.TrellisMinResolution, resolution, resolution)
}

// submit3D queues a job on the instance's GPU and runs it in the
// background. It fails at once when the GPU's queue is full. The picture
// is kept in memory until the job has run.
func (s *Server) submit3D(inst generation.Instance, p model3DParams) (*model3DJob, error) {
	ticket, err := s.genQueue.Submit(inst.GPU, inst.ID, generation.KindTrellis)
	if err != nil {
		return nil, err
	}
	faces, atlas := generation.TrellisDetail(p.resolution)
	if p.faces > 0 {
		faces = p.faces
	}
	if p.textureSize > 0 {
		atlas = p.textureSize
	}
	ctx, cancel := context.WithCancel(context.Background())
	job := &model3DJob{
		genJob: genJob{
			ID: newGenJobID(), InstanceID: inst.ID, Status: jobQueued, Phase: phase3DQueued,
			Submitted: ticket.Info().Submitted, cancel: cancel, ticket: ticket,
		},
		ModelSet: inst.ModelSetID, Resolution: p.resolution, Seed: p.seed, Faces: faces, TextureSize: atlas,
		TextureFormat: p.textureFormat, NormalMap: p.normalMap, BgRemoval: p.bgRemoval, UV: p.uv,
	}
	if started := ticket.Info().Started; !started.IsZero() {
		job.Status, job.Phase, job.Started = jobRunning, phase3DPreparing, &started
		if !s.genMgr.IsRunning(inst.ID) {
			job.Phase = phase3DStarting
		}
	}
	s.gen3D.add(job)
	go s.run3DJob(ctx, job.ID, inst, trellisRequest{
		Image: p.picture, Resolution: p.resolution, Seed: p.seed, Faces: faces, Atlas: atlas,
		WebP: p.textureFormat == "webp", NormalMap: p.normalMap, Background: p.bgRemoval, UV: p.uv,
	}, ticket)
	return job, nil
}

// run3DJob waits for the GPU, has the instance make the model and saves
// it. When the job is cancelled or runs out of time while the server works,
// the server is restarted before the GPU is given back, because it goes on
// with the model after the request is dropped. A server that keeps memory
// is restarted before its next job.
func (s *Server) run3DJob(ctx context.Context, id string, inst generation.Instance, req trellisRequest, ticket *generation.Ticket) {
	// finish ends the job, unless it was cancelled meanwhile, and reports
	// whether it did.
	finish := func(status, errMsg string, result func(*model3DJob)) bool {
		now := time.Now()
		done := false
		s.gen3D.update(id, func(j *model3DJob) {
			if j.Status == jobCancelled {
				return
			}
			j.Status, j.Phase, j.Error, j.Finished = status, "", errMsg, &now
			if result != nil {
				result(j)
			}
			done = true
		})
		if done && status == jobFailed {
			slog.Warn("3D job failed", "job", id, "instance", inst.ID, "error", errMsg)
		}
		return done
	}
	if err := ticket.Wait(ctx); err != nil {
		finish(jobCancelled, "", nil)
		return
	}
	defer ticket.Done()
	again := s.keeps3DMemory(inst)
	if again || !s.genMgr.IsRunning(inst.ID) {
		startJob(&s.gen3D, id, phase3DStarting)
	}
	if again {
		// genReady starts it again. It stops only now, not after its last
		// model, because a start empties the log.
		slog.Info("restarting a 3D instance to free the GPU memory it kept", "instance", inst.ID)
		share, held := s.genHeldMiB(inst)
		if err := s.stopGenFreed(inst, share, held); err != nil {
			slog.Warn("a 3D instance did not stop before a job", "instance", inst.ID, "error", err)
		}
	}
	if err := s.genReady(ctx, inst); err != nil {
		if ctx.Err() != nil {
			finish(jobCancelled, "", nil)
		} else {
			finish(jobFailed, "starting the backend: "+err.Error(), nil)
		}
		return
	}
	if !startJob(&s.gen3D, id, phase3DPreparing) {
		return // cancelled
	}
	limit := model3DTimeout
	if s.test3DTimeout > 0 {
		limit = s.test3DTimeout
	}
	started := time.Now()
	s.gen3DWorked.Store(inst.ID, s.genMgr.PID(inst.ID))
	runCtx, stop := context.WithTimeout(ctx, limit)
	defer stop()
	unfollow := s.follow3DStages(id, inst.ID)
	model, err := runTrellis(runCtx, s.genBaseURL(inst), req)
	unfollow()
	switch {
	case err == nil:
	case ctx.Err() != nil:
		finish(jobCancelled, "", nil)
		s.restart3DInstance(inst)
		return
	case runCtx.Err() != nil:
		finish(jobFailed, fmt.Sprintf("the model was not ready after %.0f hours", limit.Hours()), nil)
		s.restart3DInstance(inst)
		return
	case trellisGone(err) || !s.genMgr.IsRunning(inst.ID):
		finish(jobFailed, "the backend stopped while making the model; its log on the Server page says why", nil)
		return
	default:
		msg := "making the model: " + err.Error()
		// The server's own answer is only "3D reconstruction failed".
		lines := s.genMgr.RecentLogs(inst.ID)
		if line := generation.LastErrorLine(lines); line != "" {
			msg += ". Last log line: " + line
		}
		if trellisOutOfMemory(lastTrellisRun(lines)) {
			msg = fmt.Sprintf("the GPU memory ran out at resolution %d; %s", req.Resolution, model3DTooBig(req.Resolution))
		}
		finish(jobFailed, msg, nil)
		return
	}

	info, err := glb.Read(model)
	if err != nil {
		finish(jobFailed, "reading the model: "+err.Error(), nil)
		return
	}
	file := filepath.Join(s.model3DDir(), id+".glb")
	if err := os.MkdirAll(s.model3DDir(), 0o755); err != nil {
		finish(jobFailed, "saving: "+err.Error(), nil)
		return
	}
	if err := os.WriteFile(file, model, 0o644); err != nil {
		removeFiles(file)
		finish(jobFailed, "saving: "+err.Error(), nil)
		return
	}
	if !finish(jobSucceeded, "", func(j *model3DJob) {
		j.Triangles, j.Vertices, j.SizeBytes, j.path = info.Triangles, info.Vertices, len(model), file
	}) {
		removeFiles(file) // the job was cancelled or deleted meanwhile
		return
	}
	s.recordGenTiming(inst, genUnit3D, 1, started)
}

// keeps3DMemory says an instance's server still holds GPU memory of a model
// it made, and would need more for the next one than Measure saw. On an
// R9700 a ROCm server kept about 2 GiB after a model at resolution 1024,
// and the next model's memory came on top: 5.8 GiB for the first, 7.8 GiB
// for the second. A Vulkan server did the same with 1 to 2 GiB. On CUDA
// both models need the same.
func (s *Server) keeps3DMemory(inst generation.Instance) bool {
	worked, ok := s.gen3DWorked.Load(inst.ID)
	if !ok || !s.genMgr.IsRunning(inst.ID) || worked != s.genMgr.PID(inst.ID) {
		return false
	}
	build := s.resolveBackendBuild(string(generation.KindTrellis), inst.BuildID)
	if build == nil {
		return false
	}
	backend, err := generation.BuildBackend(*build)
	return err == nil && (backend == "rocm" || backend == "vulkan")
}

// model3DTooBig ends the message about a job that ran out of GPU memory.
func model3DTooBig(resolution int) string {
	if resolution <= generation.TrellisMinResolution {
		return "free memory on this GPU, or use a picture of a less solid object"
	}
	return "use a smaller resolution, or free memory on this GPU"
}

// restart3DInstance stops an instance's server in the middle of a model and
// starts it again. The caller holds the GPU's turn, so the next job finds a
// free GPU and a server that answers. A server that is no longer active is
// left alone: somebody stopped it, or it crashed. When the start fails, the
// instance stays stopped, and the next job starts it.
func (s *Server) restart3DInstance(inst generation.Instance) {
	if !s.genMgr.IsActive(inst.ID) {
		return
	}
	slog.Info("restarting a 3D instance to stop its work on a model", "instance", inst.ID)
	share, held := s.genHeldMiB(inst)
	err := s.stopGenFreed(inst, share, held)
	if err == nil {
		err = s.startGenInstance(inst.ID)
	}
	if err == nil {
		ctx, cancel := context.WithTimeout(context.Background(), genStartTimeout)
		defer cancel()
		err = s.genMgr.WaitRunning(ctx, inst.ID)
	}
	if err != nil {
		slog.Warn("a 3D instance did not restart after a stopped job; the next job starts it", "instance", inst.ID, "error", err)
	}
}

// follow3DStages sets a job's phase from the stage lines the instance's
// server logs, until the returned function is called. A phase never moves
// back, and other lines change nothing.
func (s *Server) follow3DStages(id, instID string) (stop func()) {
	lines := s.genMgr.Subscribe(instID)
	if lines == nil {
		return func() {}
	}
	// A new subscriber first gets the log so far, with the stages of the
	// jobs before this one.
	for range len(lines) {
		<-lines
	}
	done := make(chan struct{})
	go func() {
		for {
			select {
			case line, ok := <-lines:
				if !ok {
					return
				}
				phase := model3DPhase(line)
				if phase == "" {
					continue
				}
				s.gen3D.update(id, func(j *model3DJob) {
					if j.Status == jobRunning && slices.Index(model3DPhases, phase) > slices.Index(model3DPhases, j.Phase) {
						j.Phase = phase
					}
				})
			case <-done:
				return
			}
		}
	}()
	return func() {
		close(done)
		s.genMgr.Unsubscribe(instID, lines)
	}
}

// model3DPhase is the phase a log line of trellis-server starts, or "".
func model3DPhase(line string) string {
	const length = len("[3/6]")
	line = generation.CleanLogLine(line)
	return model3DStages[line[:min(length, len(line))]]
}

// model3DResponse is a job as the /v1/3d/jobs routes return it.
func model3DResponse(j model3DJob) model3DJob { return model3DResponseAt("/v1/3d/jobs/", j) }

// model3DResponseAt is a job with a finished model's model_url under
// prefix.
func model3DResponseAt(prefix string, j model3DJob) model3DJob {
	if j.Status == jobSucceeded {
		j.ModelURL = prefix + j.ID + "/model"
	}
	return j
}

func (s *Server) model3DRoutes() jobRoutes[model3DJob] {
	return jobRoutes[model3DJob]{
		kind: "3D", store: &s.gen3D, enabled: s.genEnabled,
		cancel: func(id string) bool { return cancelJob(&s.gen3D, id) }, show: model3DResponse,
	}
}

// --- /v1/3d/jobs ------------------------------------------------------------

func (s *Server) handle3DCreate(w http.ResponseWriter, r *http.Request) {
	s.create3D(w, r, "")
}

// create3D submits a 3D job. A non-empty instID (the Try it dialog's route)
// replaces the request's model.
func (s *Server) create3D(w http.ResponseWriter, r *http.Request, instID string) {
	if !s.genEnabled() {
		writeNotEnabled(w, "3D")
		return
	}
	p, pe := read3DRequest(w, r)
	if pe != nil {
		writeRequestError(w, pe)
		return
	}
	if instID != "" {
		p.model = instID
	}
	inst, resolution, pe := s.pick3DInstance(p.model, p.resolution)
	if pe != nil {
		writeRequestError(w, pe)
		return
	}
	p.resolution = resolution
	job, err := s.submit3D(inst, p)
	if err != nil {
		writeQueueError(w, err)
		return
	}
	view, _ := s.gen3D.view(job.ID)
	writeJobAccepted(w, view.ID, view.Status, view.Phase, view.Position)
}

func (s *Server) handle3DGet(w http.ResponseWriter, r *http.Request) {
	if j, ok := s.model3DRoutes().jobOr404(w, chi.URLParam(r, "id")); ok {
		respondJSON(w, model3DResponse(j))
	}
}

func (s *Server) handle3DList(w http.ResponseWriter, r *http.Request) {
	s.model3DRoutes().list(w, r)
}

func (s *Server) handle3DDelete(w http.ResponseWriter, r *http.Request) {
	s.model3DRoutes().delete(w, r)
}

func (s *Server) handle3DModel(w http.ResponseWriter, r *http.Request) {
	s.serve3DModel(w, r, true)
}

// serve3DModel answers with a finished job's GLB file. With named, the
// answer is a download with a file name.
func (s *Server) serve3DModel(w http.ResponseWriter, r *http.Request, named bool) {
	j, ok := s.model3DRoutes().jobOr404(w, chi.URLParam(r, "id"))
	if !ok {
		return
	}
	if j.Status != jobSucceeded || j.path == "" {
		writeOpenAIError(w, http.StatusConflict, "not_ready", "the job is "+j.Status)
		return
	}
	w.Header().Set("Content-Type", "model/gltf-binary")
	if named {
		attachment(w, j.ModelSet+"-"+j.ID+".glb")
	}
	http.ServeFile(w, r, j.path)
}
