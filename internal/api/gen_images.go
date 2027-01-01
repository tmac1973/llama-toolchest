package api

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"mime/multipart"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/tmac1973/llama-toolchest/internal/generation"
)

// pickInstance chooses the instance of a kind that serves model: of the
// usable ones (usableInstances) the readiest (readiestInstance).
func (s *Server) pickInstance(model string, kind generation.BackendKind) (generation.Instance, *requestError) {
	usable, pe := s.usableInstances(model, kind)
	if pe != nil {
		return generation.Instance{}, pe
	}
	return s.readiestInstance(usable), nil
}

// genUnusable says why inst can take no job now, or "".
func (s *Server) genUnusable(inst generation.Instance) string {
	switch {
	case !inst.Enabled:
		return fmt.Sprintf("backend %s is disabled", inst.ID)
	case s.genMgr.IsMeasuring(inst.ID):
		return fmt.Sprintf("backend %s is being measured", inst.ID)
	case inst.ReservedMiB == 0:
		return fmt.Sprintf("backend %s has no VRAM reservation yet; measure it, or set a reservation, on the toolchest's Server page", inst.ID)
	}
	return ""
}

// usableInstances are the instances of a kind that can serve model: the
// instance with that ID, or the instances of the model set with that ID, or
// with model empty the only one. For a per-job kind, an empty model stands for
// all of them when they have the same model set. Only instances that are
// enabled, not being measured and have a VRAM reservation are usable. There is
// at least one when no error is returned.
func (s *Server) usableInstances(model string, kind generation.BackendKind) ([]generation.Instance, *requestError) {
	if s.gen == nil {
		return nil, &requestError{http.StatusNotFound, "model_not_found", "generation backends are not available"}
	}
	sets := map[string]generation.ModelSet{}
	for _, m := range s.gen.ModelSets() {
		sets[m.ID] = m
	}
	var matches []generation.Instance
	for _, inst := range s.gen.Instances() {
		if sets[inst.ModelSetID].Kind != kind {
			continue
		}
		if model == "" || inst.ID == model {
			matches = append(matches, inst)
		}
	}
	// An instance ID wins over a model set of the same name.
	if model != "" && len(matches) == 0 {
		for _, inst := range s.gen.Instances() {
			if sets[inst.ModelSetID].Kind == kind && inst.ModelSetID == model {
				matches = append(matches, inst)
			}
		}
	}
	if len(matches) == 0 {
		return nil, &requestError{http.StatusNotFound, "model_not_found", "model not found: " + model}
	}
	var eligible []generation.Instance
	var reasons []string
	for _, inst := range matches {
		if reason := s.genUnusable(inst); reason != "" {
			reasons = append(reasons, reason)
		} else {
			eligible = append(eligible, inst)
		}
	}
	if len(eligible) == 0 {
		return nil, &requestError{http.StatusServiceUnavailable, "backend_unavailable", strings.Join(reasons, "; ")}
	}
	several := len(eligible) > 1
	if kind.PerJob() {
		several = slices.ContainsFunc(eligible, func(i generation.Instance) bool { return i.ModelSetID != eligible[0].ModelSetID })
	}
	if model == "" && several {
		ids := make([]string, len(eligible))
		for i, inst := range eligible {
			ids[i] = inst.ID
		}
		return nil, &requestError{http.StatusBadRequest, "model_required",
			"several backends can serve this request; set model to one of: " + strings.Join(ids, ", ")}
	}
	return eligible, nil
}

// readiestInstance is the instance of insts, at least one and all of one
// kind, that a job starts on soonest: a running one before a stopped one,
// which genReady starts on request, then the one whose GPU has the fewest
// jobs, then the lowest ID. A running instance of a per-job kind is a busy
// one, so for those only the GPUs count.
func (s *Server) readiestInstance(insts []generation.Instance) generation.Instance {
	perJob := s.genPerJob(insts[0])
	return slices.MinFunc(insts, func(a, b generation.Instance) int {
		if ra, rb := s.genMgr.IsActive(a.ID), s.genMgr.IsActive(b.ID); ra != rb && !perJob {
			if ra {
				return -1
			}
			return 1
		}
		if la, lb := s.genQueue.Load(a.GPU), s.genQueue.Load(b.GPU); la != lb {
			return la - lb
		}
		return strings.Compare(a.ID, b.ID)
	})
}

// requestModel finds the "model" field of a JSON or multipart body.
func requestModel(contentType string, body []byte) (string, error) {
	if isMultipartType(contentType) {
		f, err := readFormFields(contentType, body, "model")
		return f["model"], err
	}
	var req struct {
		Model string `json:"model"`
	}
	if err := json.Unmarshal(body, &req); err != nil {
		return "", fmt.Errorf("the body is not valid JSON: %w", err)
	}
	return req.Model, nil
}

// readFormFields reads the named text fields of a multipart body, trimmed.
// File parts and other fields are skipped; a field is read up to
// maxFormField bytes.
func readFormFields(contentType string, body []byte, names ...string) (map[string]string, error) {
	out, _, err := readEditForm(contentType, body, names...)
	return out, err
}

// readEditForm is readFormFields that also counts the images an edit
// form sends, as sd-server counts them: every image[] file, or one image
// file when there is no image[].
func readEditForm(contentType string, body []byte, names ...string) (map[string]string, int, error) {
	_, params, _ := mime.ParseMediaType(contentType)
	mr := multipart.NewReader(bytes.NewReader(body), params["boundary"])
	out := map[string]string{}
	images, legacy := 0, false
	for {
		part, err := mr.NextPart()
		if errors.Is(err, io.EOF) {
			if images == 0 && legacy {
				images = 1
			}
			return out, images, nil
		}
		if err != nil {
			return out, 0, fmt.Errorf("reading the form: %w", err)
		}
		if part.FileName() != "" {
			switch part.FormName() {
			case "image[]":
				images++
			case "image":
				legacy = true
			}
		}
		if name := part.FormName(); slices.Contains(names, name) && part.FileName() == "" {
			v, err := io.ReadAll(io.LimitReader(part, maxFormField))
			if err != nil {
				return out, 0, fmt.Errorf("reading the form: %w", err)
			}
			out[name] = strings.TrimSpace(string(v))
		}
	}
}

// maxFormField caps a text field read by readFormFields. A prompt with an
// <sd_cpp_extra_args> block can be long, so this is generous.
const maxFormField = 1 << 20

// editRefusal is the error for an edit with images reference images sent
// to an instance whose model set cannot edit, or that takes fewer images
// (generation.EditImageLimit); nil when it can take it. With no known
// limit, any number is taken.
func (s *Server) editRefusal(inst generation.Instance, images int) *requestError {
	set, _ := s.gen.ModelSet(inst.ModelSetID)
	if !slices.Contains(set.CurrentCapabilities(), generation.CapEdit) {
		return &requestError{http.StatusBadRequest, "edits_not_supported",
			fmt.Sprintf("model %s does not support image edits", inst.ID)}
	}
	limit := generation.EditImageLimit(inst, set)
	if limit == 0 || images <= limit {
		return nil
	}
	msg := fmt.Sprintf("model %s takes at most %d images per edit; this edit has %d", inst.ID, limit, images)
	if model := set.MaxEditImages(); model == 0 || limit < model {
		msg = fmt.Sprintf("model %s was measured for at most %d images per edit; this edit has %d. Measure it again with more images on the toolchest's Server page", inst.ID, limit, images)
	}
	return &requestError{http.StatusBadRequest, "too_many_images", msg}
}

// handleGenImages serves /v1/images/generations and /v1/images/edits: it
// picks the sd-server instance for the request's model, refuses what that
// instance cannot take (editRefusal, extraArgsRefusal), waits its turn in
// that GPU's queue, and forwards the request unchanged.
func (s *Server) handleGenImages(w http.ResponseWriter, r *http.Request) {
	if s.serveImagesUpstream(w, r) {
		return
	}
	edit := strings.HasSuffix(r.URL.Path, "/edits")
	check := func(inst generation.Instance, contentType string, body []byte) *requestError {
		prompt, images, err := imagePrompt(contentType, body)
		if err != nil {
			return badRequest("bad_request", "%v", err)
		}
		if edit {
			if pe := s.editRefusal(inst, images); pe != nil {
				return pe
			}
		}
		return extraArgsRefusal(prompt)
	}
	s.serveGenSync(w, r, generation.KindSD, r.URL.Path, check)
}

// imagePrompt is the prompt of an image request and, for a form, how many
// images it sends (readEditForm). A JSON field of the wrong type is no
// error here: sd-server answers for it.
func imagePrompt(contentType string, body []byte) (string, int, error) {
	if isMultipartType(contentType) {
		f, images, err := readEditForm(contentType, body, "prompt")
		return f["prompt"], images, err
	}
	var req struct {
		Prompt string `json:"prompt"`
	}
	_ = json.Unmarshal(body, &req) // requestModel has refused a body that is not JSON
	return req.Prompt, 0, nil
}

// serveImagesUpstream sends an image request whose model is routed to an
// external endpoint, a Radiance or a managed instance there, with the body
// unchanged, and reports whether it did. Otherwise the body is put back
// for the generation backends.
func (s *Server) serveImagesUpstream(w http.ResponseWriter, r *http.Request) bool {
	if !s.hasEndpoints() && !s.radianceEnabled() && !s.managedEnabled() {
		return false
	}
	body, rerr := readImageBody(r)
	if rerr != nil {
		writeRequestError(w, rerr)
		return true
	}
	r.Body = io.NopCloser(bytes.NewReader(body))
	model, err := requestModel(r.Header.Get("Content-Type"), body)
	if err != nil {
		return false // the generation path gives the error
	}
	u, ok := s.routeTarget(model)
	if !ok {
		return false
	}
	w, x := s.beginTraffic(w, r)
	defer x.end()
	if isMultipartType(r.Header.Get("Content-Type")) {
		r.ContentLength = int64(len(body))
		s.serveUpstreamStream(w, r, u, model, "multipart form: not shown", x, nil)
		return true
	}
	s.serveUpstream(w, r, u, body, x)
	return true
}

// serveGenSync is a synchronous sd-server route: it picks the instance of
// kind for the request's model, refuses the request if check (when not
// nil) says so, waits for the GPU and forwards the body unchanged to path.
// check gets the request's content type and body.
func (s *Server) serveGenSync(w http.ResponseWriter, r *http.Request, kind generation.BackendKind, path string, check func(generation.Instance, string, []byte) *requestError) {
	s.serveGenSyncWith(w, r, kind, check, func(w http.ResponseWriter, r *http.Request, inst generation.Instance, body []byte) {
		s.forwardToInstance(w, r, inst, path, body)
	})
}

// serveGenSyncWith is serveGenSync with its own last step: serve answers
// the request once the instance is ready and holds the GPU.
func (s *Server) serveGenSyncWith(w http.ResponseWriter, r *http.Request, kind generation.BackendKind, check func(generation.Instance, string, []byte) *requestError,
	serve func(http.ResponseWriter, *http.Request, generation.Instance, []byte)) {
	if !s.genEnabled() {
		writeNotEnabled(w, "image")
		return
	}
	body, rerr := readImageBody(r)
	if rerr != nil {
		writeRequestError(w, rerr)
		return
	}
	model, err := requestModel(r.Header.Get("Content-Type"), body)
	if err != nil {
		openAIError(w, http.StatusBadRequest, "invalid_request_error", "bad_request", err.Error())
		return
	}
	inst, pe := s.pickInstance(model, kind)
	if pe == nil && check != nil {
		pe = check(inst, r.Header.Get("Content-Type"), body)
	}
	if pe != nil {
		writeRequestError(w, pe)
		return
	}

	ticket, err := s.genQueue.Submit(inst.GPU, inst.ID, kind)
	if err != nil {
		writeQueueError(w, err)
		return
	}
	if err := ticket.Wait(r.Context()); err != nil {
		return // the client went away while waiting
	}
	defer ticket.Done()
	if err := s.genReady(r.Context(), inst); err != nil {
		openAIError(w, http.StatusServiceUnavailable, "server_error", "backend_unavailable", err.Error())
		return
	}
	started := time.Now()
	sw := &statusWriter{ResponseWriter: w}
	serve(sw, r, inst, body)
	if sw.status() == http.StatusOK {
		unit, outputs := syncGenOutputs(kind, r.Header.Get("Content-Type"), body)
		s.recordGenTiming(inst, unit, outputs, started)
	}
}

// syncGenOutputs says what a successful synchronous generation request
// made: n images (1 when the request does not say) for sd-server, one
// upscaled image for an upscale.
func syncGenOutputs(kind generation.BackendKind, contentType string, body []byte) (string, int) {
	if kind == generation.KindUpscale {
		return genUnitUpscale, 1
	}
	n := 1
	if req, err := imageJobRequestOf(contentType, body); err == nil && req.N > 0 {
		n = req.N
	}
	return genUnitImage, n
}

// statusWriter remembers the status a handler sent, so the caller can
// tell success from an error answer. It passes Flush on.
type statusWriter struct {
	http.ResponseWriter
	code int
}

func (w *statusWriter) WriteHeader(code int) {
	if w.code == 0 {
		w.code = code
	}
	w.ResponseWriter.WriteHeader(code)
}

func (w *statusWriter) Write(p []byte) (int, error) {
	if w.code == 0 {
		w.code = http.StatusOK
	}
	return w.ResponseWriter.Write(p)
}

func (w *statusWriter) Flush() {
	if f, ok := w.ResponseWriter.(http.Flusher); ok {
		f.Flush()
	}
}

// Unwrap lets http.ResponseController reach the writer underneath.
func (w *statusWriter) Unwrap() http.ResponseWriter { return w.ResponseWriter }

// status is the status sent, 0 when nothing was.
func (w *statusWriter) status() int { return w.code }

// forwardToInstance sends a request to an instance at path and copies the
// answer back. The upstream request is not tied to the client: if the client
// goes away mid-generation the backend still finishes (sd-server cannot be
// cancelled on its OpenAI route), so the GPU's queue slot is held until
// the GPU is really free.
func (s *Server) forwardToInstance(w http.ResponseWriter, r *http.Request, inst generation.Instance, path string, body []byte) {
	resp, err := forwardImage(context.WithoutCancel(r.Context()), inst, path, r.Header.Get("Content-Type"), r.Header.Get("Accept"), body)
	if err != nil {
		openAIError(w, http.StatusBadGateway, "server_error", "backend_error", err.Error())
		return
	}
	defer resp.Body.Close()
	for _, h := range []string{"Content-Type", "Content-Length"} {
		if v := resp.Header.Get(h); v != "" {
			w.Header().Set(h, v)
		}
	}
	w.WriteHeader(resp.StatusCode)
	// Errors here are the client having gone; the body is read to the end
	// either way, so the backend's answer is complete before the GPU's
	// next job starts.
	if _, err := io.Copy(w, resp.Body); err != nil {
		io.Copy(io.Discard, resp.Body)
	}
}

// forwardImage sends an image request to an sd-server instance at path.
// The synchronous routes and image jobs share it; the caller closes the
// response body. An edit with a mask goes to sd-server's img2img route
// instead, and its answer comes back in the edit route's shape
// (img2imgRequest, forwardImg2Img).
func forwardImage(ctx context.Context, inst generation.Instance, path, contentType, accept string, body []byte) (*http.Response, error) {
	if path == "/v1/images/edits" {
		if js, ok := img2imgRequest(contentType, body); ok {
			return forwardImg2Img(ctx, inst, js)
		}
	}
	url := inst.BaseURL() + path
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, url, bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", contentType)
	req.Header.Set("Accept", accept)
	resp, err := genHTTPClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("backend %s: %w", inst.ID, err)
	}
	return resp, nil
}

// genHTTPClient has no overall timeout: a generation takes as long as it
// takes, like the LLM proxy.
var genHTTPClient = &http.Client{}

// handleGenQueueHistory returns a GPU's finished generation jobs with
// their timestamps, for checking that jobs on one GPU never overlap.
func (s *Server) handleGenQueueHistory(w http.ResponseWriter, r *http.Request) {
	if s.genStore(w) == nil {
		return
	}
	gpu, err := strconv.Atoi(r.URL.Query().Get("gpu"))
	if err != nil {
		http.Error(w, "gpu must be a GPU index", http.StatusBadRequest)
		return
	}
	type entry struct {
		generation.TicketInfo
		Submitted string `json:"submitted"`
		Started   string `json:"started"`
		Finished  string `json:"finished"`
	}
	const ms = "2006-01-02T15:04:05.000Z07:00"
	out := []entry{}
	for _, t := range s.genQueue.History(gpu) {
		out = append(out, entry{TicketInfo: t, Submitted: t.Submitted.Format(ms), Started: t.Started.Format(ms), Finished: t.Finished.Format(ms)})
	}
	respondJSON(w, map[string]any{"gpu": gpu, "jobs": out, "snapshot": s.genQueue.Snapshot(gpu), "now": time.Now().Format(ms)})
}
