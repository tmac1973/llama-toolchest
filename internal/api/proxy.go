package api

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"mime"
	"mime/multipart"
	"net/http"
	"net/http/httputil"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/tmac1973/llama-toolchest/internal/models"
	"github.com/tmac1973/llama-toolchest/internal/process"
)

// autoLoadTimeout caps how long an auto-load triggered by /v1/chat/completions
// (or any proxied POST with a `model` field) is allowed to take. Cold loads
// of a 35B model can exceed 30 seconds when reading from disk, so we set
// this generously and let the client wait — the alternative is a 400 from
// the upstream router, which is what bug 2 was about in the first place.
const autoLoadTimeout = 90 * time.Second

// autoLoadPollInterval is how often we re-poll the router for a model's
// load state while waiting for an auto-load to complete.
const autoLoadPollInterval = 250 * time.Millisecond

// newProxyHandler creates a reverse proxy to the llama-server router.
// Injects per-model sampling defaults for chat completion requests.
func (s *Server) newProxyHandler() http.Handler {
	target, _ := url.Parse(s.routerBaseURL()) // always a valid URL

	proxy := httputil.NewSingleHostReverseProxy(target)
	proxy.FlushInterval = 50 * time.Millisecond
	proxy.ErrorHandler = func(w http.ResponseWriter, r *http.Request, err error) {
		writeProxyError(w, http.StatusServiceUnavailable, "service_unavailable",
			"llama-server router is not running")
	}

	// Capture timings from chat completion responses — both JSON and SSE
	// streams — and count every model request's tokens in engine notes.
	proxy.ModifyResponse = func(resp *http.Response) error {
		if resp.StatusCode == http.StatusSwitchingProtocols {
			acceptRealtimeProtocol(resp)
			return nil
		}
		if resp.Request == nil {
			return nil
		}
		usage := s.usageCounter(resp.Request)
		if resp.StatusCode != http.StatusOK {
			if usage != nil {
				usage(0, 0, true)
			}
			explainOutOfMemory(resp)
			return nil
		}
		path := resp.Request.URL.Path
		chat := strings.HasSuffix(path, "/chat/completions")
		if !chat && usage == nil {
			return nil
		}
		if usage == nil {
			usage = func(int, int, bool) {}
		}

		ct := resp.Header.Get("Content-Type")
		if strings.Contains(ct, "text/event-stream") {
			// Wrap the body so we can scan SSE chunks for the final
			// timings event without blocking delivery to the client.
			resp.Body = newSSETimingCapture(resp.Body, func(model string, timings map[string]any) {
				if chat && model != "" {
					s.captureTimings(routerTarget, model, timings)
				}
				prompt, gen := timingTokens(timings)
				usage(prompt, gen, false)
			}, func(sawTimings bool) {
				if !sawTimings {
					usage(0, 0, false)
				}
			})
			return nil
		}

		body, err := io.ReadAll(resp.Body)
		resp.Body.Close()
		if err != nil {
			return nil
		}
		resp.Body = io.NopCloser(bytes.NewReader(body))

		var result struct {
			Model   string         `json:"model"`
			Timings map[string]any `json:"timings"`
			Usage   struct {
				PromptTokens *int `json:"prompt_tokens"`
				TotalTokens  int  `json:"total_tokens"`
			} `json:"usage"`
		}
		parsed := json.Unmarshal(body, &result) == nil
		if chat && parsed && result.Timings != nil && result.Model != "" {
			go s.captureTimings(routerTarget, result.Model, result.Timings)
		}
		switch {
		case !parsed:
			usage(0, 0, false)
		case strings.HasSuffix(path, "/completions"):
			prompt, gen := timingTokens(result.Timings)
			usage(prompt, gen, false)
		case result.Usage.PromptTokens != nil:
			usage(*result.Usage.PromptTokens, 0, false)
		default:
			usage(result.Usage.TotalTokens, 0, false)
		}
		return nil
	}

	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// POSTs can carry a "model" field that would 400 upstream if the
		// named model is enabled in the registry but not currently
		// resident in the router, or that the router would load itself,
		// past the room checks. Find the model, ensure it is loaded, then
		// forward. A JSON body is read whole; a multipart form (a /tts
		// speaker reference, an audio transcription) only up to its
		// "model" field, and the rest streams through.
		if r.Method != http.MethodPost {
			proxy.ServeHTTP(w, r)
			return
		}
		// The live traffic viewer sees what goes on and comes back,
		// errors from here included. Nothing while no viewer is open.
		w, x := s.beginTraffic(w, r)
		defer x.end()
		switch {
		case isJSONContentType(r.Header.Get("Content-Type")):
			body, err := io.ReadAll(r.Body)
			r.Body.Close()
			if err == nil {
				// The virtual model name, or no model, on a chat path
				// becomes the real model before anything reads it.
				var refused *defaultModelError
				if body, refused = s.rewriteDefaultModel(r.URL.Path, body); refused != nil {
					refused.write(w)
					return
				}
				if s.refuseDefaultModelOffChat(w, r.URL.Path, bodyModel(body)) {
					return
				}
			}
			// A fork instance's name goes to that instance, never to the
			// router: none of the router's loading, counting or sampling
			// defaults apply to it.
			if inst, ok := s.forkForModel(bodyModel(body)); err == nil && ok {
				s.serveFork(w, r, inst, body, x)
				return
			}
			// A name routed to an external endpoint, a Radiance or a
			// Basalt instance goes there, past the router, as a fork
			// instance's does.
			if u, ok := s.routeTarget(bodyModel(body)); err == nil && ok {
				s.serveUpstream(w, r, u, body, x)
				return
			}
			if err == nil {
				x.request(routerTarget, body)
				end, ok := s.loadForProxy(w, r, body)
				if !ok {
					return
				}
				defer end()
				if id := s.requestModelID(body); id != "" {
					r = r.WithContext(withProxyModel(r.Context(), id))
				}
				if strings.HasSuffix(r.URL.Path, "/chat/completions") {
					body = s.injectSamplingDefaults(body)
				}
				body = s.injectSystemPrompt(r.URL.Path, body)
				x.request(routerTarget, body)
				r.Body = io.NopCloser(bytes.NewReader(body))
				r.ContentLength = int64(len(body))
			}
		case isMultipartForm(r):
			model := multipartModel(r, multipartModelLimit)
			// A name routed to an external endpoint, a Radiance or a
			// Basalt instance: the form goes there as it came, the part
			// read for the model included.
			if u, ok := s.routeTarget(model); ok {
				s.serveUpstreamStream(w, r, u, model, "multipart form: not shown", x, nil)
				return
			}
			x.requestNote(routerTarget, model, "multipart form: not shown")
			if s.refuseDefaultModelOffChat(w, r.URL.Path, model) {
				return
			}
			if model != "" {
				body, _ := json.Marshal(map[string]string{"model": model})
				end, ok := s.loadForProxy(w, r, body)
				if !ok {
					return
				}
				defer end()
			}
		}
		proxy.ServeHTTP(w, r)
	})
}

// loadForProxy loads and counts the model a proxied request names (see
// loadAndCountRequest). When that fails it answers the request and
// returns false.
func (s *Server) loadForProxy(w http.ResponseWriter, r *http.Request, body []byte) (end func(), ok bool) {
	end, err := s.loadAndCountRequest(r.Context(), r.URL.Path, body)
	if err == nil {
		return end, true
	}
	if r.Context().Err() != nil {
		return end, false // the client went away
	}
	var fitErr *genLLMFitError
	if errors.As(err, &fitErr) {
		writeProxyError(w, http.StatusInsufficientStorage, "insufficient_vram", err.Error())
	} else {
		writeProxyError(w, http.StatusServiceUnavailable, "auto_load_failed", err.Error())
	}
	return end, false
}

// multipartModelLimit caps how much of a multipart form is held in
// memory while looking for its "model" field. Files sent before the field
// count towards it.
const multipartModelLimit = 64 << 20

// multipartModel returns the "model" field of a multipart form request,
// reading the body only as far as that field. What it read is put back in
// front of the rest, so the body is forwarded unchanged. "" when the form
// has no model field before limit bytes, or cannot be read; the router
// then gets the request as it is.
func multipartModel(r *http.Request, limit int64) string {
	_, params, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if err != nil || params["boundary"] == "" {
		return ""
	}
	var read bytes.Buffer
	orig := r.Body
	defer func() {
		r.Body = struct {
			io.Reader
			io.Closer
		}{io.MultiReader(&read, orig), orig}
	}()
	mr := multipart.NewReader(io.TeeReader(io.LimitReader(orig, limit), &read), params["boundary"])
	for {
		part, err := mr.NextPart()
		if err != nil {
			return ""
		}
		if part.FormName() == "model" && part.FileName() == "" {
			value, err := io.ReadAll(io.LimitReader(part, 1024))
			if err != nil {
				return ""
			}
			return strings.TrimSpace(string(value))
		}
		if _, err := io.Copy(io.Discard, part); err != nil {
			return ""
		}
	}
}

// loadAttempts caps how many times a request loads its model again
// after an unload for a generation backend, or in toolchest memory mode
// for another LLM, got in between the load and the request being
// counted.
const loadAttempts = 4

// loadAndCountRequest makes sure the model a request names is loaded,
// then counts the request (llmUse) until end is called, so an unload for
// a generation backend waits for its reply. The request is counted only
// once the model is loaded: while it waits for the load — which may wait
// for a generation job's turn on the GPU — it holds nothing a job's
// unload waits for, so neither waits on the other. When an unload got in
// between the load and the count, the model is loaded again. A chat
// request (path) to a chat model is noted as its last use, for the
// virtual model name.
func (s *Server) loadAndCountRequest(ctx context.Context, path string, body []byte) (end func(), err error) {
	noop := func() {}
	id := s.requestModelID(body)
	for attempt := 0; ; attempt++ {
		if err := s.ensureModelLoadedForRequest(ctx, body); err != nil {
			return noop, err
		}
		if id == "" {
			return noop, nil
		}
		end, err := s.llmUse.begin(ctx, id)
		if err != nil {
			return noop, err
		}
		loaded := s.modelLoaded(id)
		if !loaded && attempt+1 >= loadAttempts && s.toolchestMemory() {
			// The router would load it again on this request, with no
			// room check: --models-max 0 leaves that to toolchest.
			end()
			name := id
			if m, _ := s.registry.Get(id); m != nil {
				name = m.PublicName()
			}
			return noop, fmt.Errorf("%s was unloaded %d times before the request could start; try again", name, loadAttempts)
		}
		if attempt+1 >= loadAttempts || loaded {
			// After an eviction unloaded it: the conversations' prompt
			// caches, before this request goes on. Restored once counted:
			// a restore is a request to the model, and one reaching the
			// router after an unload loads the model again behind every
			// room check.
			if m, _ := s.registry.Get(id); m != nil {
				s.restorePromptCache(ctx, m, s.registry.RouterName(id))
			}
			if isChatPath(path) {
				if m, cfg := s.modelFromBody(body); m != nil && m.Kind() == models.KindChat && advertisedToClients(m, cfg) {
					s.noteChatUse(m.ID)
				}
			}
			return end, nil
		}
		end()
	}
}

// modelLoaded reports whether the router has model id loaded.
func (s *Server) modelLoaded(id string) bool {
	m, err := s.registry.Get(id)
	if err != nil || m == nil {
		return false
	}
	state, _ := s.lookupRouterState(s.registry.RouterName(id), m)
	return state == "loaded"
}

// isJSONContentType returns true for application/json content types,
// tolerating optional charset suffixes.
func isJSONContentType(ct string) bool {
	if ct == "" {
		return false
	}
	if i := strings.Index(ct, ";"); i >= 0 {
		ct = ct[:i]
	}
	return strings.EqualFold(strings.TrimSpace(ct), "application/json")
}

// ensureModelLoadedForRequest inspects a proxied request body for a
// "model" field. If the model is one we know but the router does not
// currently have loaded, it triggers a load and waits for the router to
// report the model ready. Errors here surface as 5xx to the client; missing
// "model" or unknown models are ignored so the upstream router can produce
// its own (more specific) error.
func (s *Server) ensureModelLoadedForRequest(ctx context.Context, body []byte) error {
	if len(body) == 0 {
		return nil
	}
	regModel, _ := s.modelFromBody(body)
	if regModel == nil {
		return nil // unknown — let the upstream return its own error
	}

	routerName := s.registry.RouterName(regModel.ID)

	// Checked first: a stopped router knows no models, and the "not in the
	// router preset" error below would send the user looking in the wrong
	// place.
	if !s.process.IsRunning() {
		return errors.New("the router is not running; start it on the Server page")
	}
	state, knownToRouter := s.lookupRouterState(routerName, regModel)
	if state == "loaded" {
		s.noteModelLoaded(regModel)
		return nil
	}
	if !knownToRouter {
		// The router doesn't know this model at all — typically because
		// preset.ini was generated before the model was added or before
		// section-collision was fixed. A restart would pick it up; until
		// then there's nothing /models/load can do for us.
		return fmt.Errorf("model %q is not in the router preset; restart the router to pick it up", regModel.PublicName())
	}
	if state != "loading" && s.toolchestMemory() {
		// Unloads the idle LLMs in the way, least recently used first,
		// then stops generation backends only if that is not enough.
		release, err := s.loadLLMWithRoom(ctx, regModel, routerName)
		if err != nil {
			return err
		}
		defer release()
		slog.Info("auto-loading model for inference request", "model", regModel.PublicName(), "router_name", routerName)
	} else if state != "loading" {
		// With eviction on this stops the generation backends in the way,
		// and keeps their GPUs until the load is done.
		release, err := s.makeRoomForLLM(ctx, regModel)
		if err != nil {
			return err
		}
		defer release()
		s.prepareNgramCacheForLoad(regModel.ID)
		if err := s.process.LoadModel(routerName); err != nil {
			return fmt.Errorf("auto-load %s: %w", regModel.PublicName(), err)
		}
		slog.Info("auto-loading model for inference request", "model", regModel.PublicName(), "router_name", routerName)
	}
	if err := s.waitForModelLoaded(ctx, routerName, regModel); err != nil {
		return err
	}
	s.noteModelLoaded(regModel)
	return nil
}

// lookupRouterState returns the router's current state for a model, plus
// whether the router knows about the model at all. The router may report
// the model under its primary ID, public name, or any alias, so we check
// all three before declaring it unknown.
func (s *Server) lookupRouterState(routerName string, m *models.Model) (string, bool) {
	st, ok := s.lookupRouterStatus(routerName, m)
	return st.Status.Value, ok
}

// lookupRouterStatus is lookupRouterState with the router's whole entry
// for the model, which also says whether its last load failed.
func (s *Server) lookupRouterStatus(routerName string, m *models.Model) (process.ModelStatus, bool) {
	if !s.process.IsRunning() {
		return process.ModelStatus{}, false
	}
	loaded, err := s.process.ListModels()
	if err != nil {
		return process.ModelStatus{}, false
	}
	for _, lm := range loaded {
		if routerEntryIs(lm, routerName, m) {
			return lm, true
		}
	}
	return process.ModelStatus{}, false
}

// routerEntryIs reports whether the router's entry lm is model m, which
// the router knows as routerName.
func routerEntryIs(lm process.ModelStatus, routerName string, m *models.Model) bool {
	if lm.ID == routerName || lm.Model == routerName {
		return true
	}
	for _, a := range lm.Aliases {
		if a == routerName || a == m.ID || a == m.PublicName() {
			return true
		}
	}
	return false
}

// waitForModelLoaded polls the router until the named model reports
// "loaded", its load fails, the request context is cancelled, or
// autoLoadTimeout elapses. The router marks the model "loading" before
// it answers the load request, so a failed status seen here is this
// load's: before, a load that failed (out of memory, say) kept the
// request waiting the whole 90 seconds.
func (s *Server) waitForModelLoaded(ctx context.Context, routerName string, m *models.Model) error {
	deadline := time.Now().Add(autoLoadTimeout)
	for {
		st, _ := s.lookupRouterStatus(routerName, m)
		switch {
		case st.Status.Value == "loaded":
			return nil
		case st.Status.Value == "":
			return fmt.Errorf("model %q disappeared from router during load", m.PublicName())
		case st.Status.Failed:
			return fmt.Errorf("model %q failed to load (llama-server exit status %d); see the service log for the reason", m.PublicName(), st.Status.ExitCode)
		}
		if time.Now().After(deadline) {
			return fmt.Errorf("timed out after %s waiting for model %q to load", autoLoadTimeout, m.PublicName())
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(autoLoadPollInterval):
		}
	}
}

// writeProxyError writes an OpenAI-shaped error object with the given code.
func writeProxyError(w http.ResponseWriter, status int, code, message string) {
	openAIError(w, status, "server_error", code, message)
}

// sseTimingCapture wraps a streaming SSE response body, passing bytes
// through to the client while scanning for the final chunk that carries
// llama.cpp's `timings` field. When seen, capture is invoked once, with
// the model the stream named ("" if none). onEnd is invoked once when
// the stream ends or is closed, saying whether timings were seen.
type sseTimingCapture struct {
	orig     io.ReadCloser
	capture  func(modelID string, timings map[string]any)
	onEnd    func(sawTimings bool)
	ended    sync.Once
	buf      bytes.Buffer
	model    string
	captured bool
}

func newSSETimingCapture(orig io.ReadCloser, capture func(string, map[string]any), onEnd func(bool)) *sseTimingCapture {
	return &sseTimingCapture{orig: orig, capture: capture, onEnd: onEnd}
}

func (s *sseTimingCapture) Read(p []byte) (int, error) {
	n, err := s.orig.Read(p)
	if n > 0 && !s.captured {
		s.buf.Write(p[:n])
		s.scan()
	}
	if err != nil {
		s.end()
	}
	return n, err
}

func (s *sseTimingCapture) end() {
	if s.onEnd != nil {
		s.ended.Do(func() { s.onEnd(s.captured) })
	}
}

func (s *sseTimingCapture) scan() {
	// SSE events are separated by a blank line ("\n\n").
	for {
		data := s.buf.Bytes()
		idx := bytes.Index(data, []byte("\n\n"))
		if idx < 0 {
			return
		}
		event := string(data[:idx])
		s.buf.Next(idx + 2)

		for _, line := range strings.Split(event, "\n") {
			line = strings.TrimPrefix(line, "data: ")
			line = strings.TrimPrefix(line, "data:") // tolerate no-space form
			line = strings.TrimSpace(line)
			if line == "" || line == "[DONE]" {
				continue
			}
			var chunk struct {
				Model   string         `json:"model"`
				Timings map[string]any `json:"timings"`
			}
			if json.Unmarshal([]byte(line), &chunk) != nil {
				continue
			}
			if s.model == "" && chunk.Model != "" {
				s.model = chunk.Model
			}
			if chunk.Timings != nil {
				go s.capture(s.model, chunk.Timings)
				s.captured = true
				return
			}
		}
	}
}

func (s *sseTimingCapture) Close() error {
	s.end()
	return s.orig.Close()
}

// injectSamplingDefaults reads the model field from the request body,
// looks up per-model sampling config, and merges defaults for any
// parameters the client didn't specify.
func (s *Server) injectSamplingDefaults(body []byte) []byte {
	// Clients name a model by its registry ID, public name (what
	// /v1/models lists) or an alias; all three find its config.
	_, cfg := s.modelFromBody(body)
	return samplingDefaultsFor(cfg, body)
}

// samplingDefaultsFor merges a model config's sampling defaults into a
// request body for any parameters the client didn't specify. A nil
// config leaves the body as it is.
func samplingDefaultsFor(cfg *models.ModelConfig, body []byte) []byte {
	if cfg == nil {
		return body
	}

	overrides := cfg.SamplingOverrides()
	if len(overrides) == 0 {
		return body
	}

	var reqMap map[string]any
	if json.Unmarshal(body, &reqMap) != nil {
		return body
	}

	// The default effort is left out when the client chose its own
	// thinking switch: a chat_template_kwargs that turns thinking off and
	// an added effort level can contradict each other.
	if _, ok := reqMap["chat_template_kwargs"]; ok {
		delete(overrides, "reasoning_effort")
	}
	for k, v := range overrides {
		if _, exists := reqMap[k]; !exists {
			reqMap[k] = v
		}
	}

	modified, err := json.Marshal(reqMap)
	if err != nil {
		return body
	}
	return modified
}

// injectSystemPrompt adds the model's saved system prompt to a request
// that has no system message of its own. A client that sends one keeps
// it: the saved prompt is a default, like the sampling settings. Each API
// carries the system message in its own place:
//
//   - /chat/completions: a "system" (or "developer") entry in messages
//   - /messages (Anthropic): the top-level "system" field
//   - /responses: the top-level "instructions" field, or a "system" or
//     "developer" entry in an input list
//
// Other paths, such as a raw /completion prompt, have no roles, so they
// go upstream unchanged.
func (s *Server) injectSystemPrompt(path string, body []byte) []byte {
	var add func(req map[string]any, prompt string) bool
	switch {
	case strings.HasSuffix(path, "/chat/completions"):
		add = func(req map[string]any, prompt string) bool {
			msgs, ok := req["messages"].([]any)
			if !ok || hasSystemMessage(msgs) {
				return false
			}
			req["messages"] = append([]any{map[string]any{"role": "system", "content": prompt}}, msgs...)
			return true
		}
	case strings.HasSuffix(path, "/messages"):
		add = func(req map[string]any, prompt string) bool {
			if _, ok := req["system"]; ok {
				return false
			}
			req["system"] = prompt
			return true
		}
	case strings.HasSuffix(path, "/responses"):
		add = func(req map[string]any, prompt string) bool {
			if _, ok := req["instructions"]; ok {
				return false
			}
			if input, ok := req["input"].([]any); ok && hasSystemMessage(input) {
				return false
			}
			req["instructions"] = prompt
			return true
		}
	default:
		return body
	}

	_, cfg := s.modelFromBody(body)
	if cfg == nil || cfg.SystemPrompt == "" {
		return body
	}
	var req map[string]any
	if json.Unmarshal(body, &req) != nil {
		return body
	}
	if !add(req, cfg.SystemPrompt) {
		return body
	}
	modified, err := json.Marshal(req)
	if err != nil {
		return body
	}
	return modified
}

// hasSystemMessage reports whether a message list already has a system
// or developer entry.
func hasSystemMessage(msgs []any) bool {
	for _, m := range msgs {
		if msg, ok := m.(map[string]any); ok {
			if role, _ := msg["role"].(string); role == "system" || role == "developer" {
				return true
			}
		}
	}
	return false
}
