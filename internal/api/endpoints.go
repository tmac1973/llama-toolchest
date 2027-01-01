package api

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httputil"
	"net/url"
	"slices"
	"strings"
	"time"

	"github.com/tmac1973/llama-toolchest/internal/endpoints"
	"github.com/tmac1973/llama-toolchest/internal/models"
	"github.com/tmac1973/llama-toolchest/internal/radiance"
)

// External endpoints: OpenAI-compatible servers toolchest does not run,
// such as a Radiance container started by hand. Each one has the model
// names that go to it; a request naming one of them is sent there
// unchanged, past the router.

// endpointForModel returns the enabled endpoint a request's model names.
func (s *Server) endpointForModel(model string) (endpoints.Endpoint, bool) {
	if s.endpoints == nil {
		return endpoints.Endpoint{}, false
	}
	return s.endpoints.ForModel(model)
}

// hasEndpoints reports whether any enabled endpoint exists.
func (s *Server) hasEndpoints() bool {
	if s.endpoints == nil {
		return false
	}
	for _, e := range s.endpoints.List() {
		if !e.Disabled {
			return true
		}
	}
	return false
}

// serveUpstream sends a request to an external endpoint, a Radiance
// instance or a managed instance. The client's key for toolchest is never
// passed on: the upstream gets its own key, or none. Nothing is checked first,
// so a model the upstream keeps unloaded is loaded by it while the request
// waits. An instance that is not running answers 503, as a fork instance does.
// x records the request for the live traffic viewer (nil when none is open).
func (s *Server) serveUpstream(w http.ResponseWriter, r *http.Request, u upstream, body []byte, x *trafficExchange) {
	x.request(u.Target(), body)
	r.Body = io.NopCloser(bytes.NewReader(body))
	r.ContentLength = int64(len(body))
	model := bodyModel(body)
	s.proxyUpstream(w, r, u, func(resp *http.Response) error {
		return s.endpointTimings(resp, u.Target(), model)
	})
}

// serveUpstreamStream is serveUpstream for a body that is not read whole
// (a multipart form, a WebSocket upgrade): r goes on as it is, and the
// traffic viewer shows note instead of the body.
func (s *Server) serveUpstreamStream(w http.ResponseWriter, r *http.Request, u upstream, model, note string, x *trafficExchange, modify func(*http.Response) error) {
	x.requestNote(u.Target(), model, note)
	s.proxyUpstream(w, r, u, modify)
}

// proxyUpstream forwards r to u with u's key in place of the client's,
// after a Radiance or managed instance is ready (readyRadiance and
// readyManaged, which may wake it), and passes each answer through modify (when
// not nil). A WebSocket upgrade passes through too: the reverse proxy joins
// the two connections once the upstream answers 101.
func (s *Server) proxyUpstream(w http.ResponseWriter, r *http.Request, u upstream, modify func(*http.Response) error) {
	switch u.Kind {
	case upstreamEndpoint:
	case upstreamRadiance:
		defer s.readyRadiance(r.Context(), &u)()
	default:
		defer s.readyManaged(r.Context(), &u)()
	}
	if u.NotReady != "" {
		if u.Loading {
			w.Header().Set("Retry-After", "30")
		}
		writeProxyError(w, http.StatusServiceUnavailable, "model_not_ready", u.NotReady)
		return
	}
	what := u.what()
	target, err := url.Parse(u.BaseURL)
	if err != nil {
		writeProxyError(w, http.StatusInternalServerError, "bad_endpoint",
			fmt.Sprintf("%s has a base URL that cannot be read: %v", what, err))
		return
	}
	rp := &httputil.ReverseProxy{
		Rewrite: func(pr *httputil.ProxyRequest) {
			pr.SetURL(target)
			pr.Out.Host = target.Host
			pr.Out.Header.Del("Authorization")
			pr.Out.Header.Del("X-Api-Key")
			if u.APIKey != "" {
				pr.Out.Header.Set("Authorization", "Bearer "+u.APIKey)
			}
		},
		// As the router proxy does, so streamed tokens reach the client
		// as they come.
		FlushInterval: 50 * time.Millisecond,
		ErrorHandler: func(w http.ResponseWriter, r *http.Request, err error) {
			if r.Context().Err() != nil {
				return // the client went away
			}
			writeProxyError(w, http.StatusBadGateway, "endpoint_unreachable",
				fmt.Sprintf("%s (%s) did not answer: %v", what, u.BaseURL, err))
		},
		ModifyResponse: modify,
	}
	rp.ServeHTTP(w, r)
}

// what names the upstream in messages.
func (u upstream) what() string {
	if u.Kind == upstreamRadiance {
		return "Radiance instance " + u.ID
	}
	if info, _, ok := managedInfoOf(u.Target()); ok {
		return info.Name + " instance " + u.ID
	}
	return "External endpoint " + u.ID
}

// chatPath reports whether a request to path is a chat: OpenAI's API, or
// Anthropic's, which agents such as Claude Code use.
func chatPath(path string) bool {
	return strings.HasSuffix(path, "/chat/completions") || strings.HasSuffix(path, "/v1/messages")
}

// endpointTimings records an endpoint's chat speeds in Live Performance
// when its responses carry llama.cpp's timings object (Radiance's and
// Basalt's do, Basalt's also on /v1/messages). The row is the model name
// the client sent, on engine (the upstream's target, such as
// "radiance:<id>").
func (s *Server) endpointTimings(resp *http.Response, engine, model string) error {
	if model == "" || resp.StatusCode != http.StatusOK || resp.Request == nil ||
		!chatPath(resp.Request.URL.Path) {
		return nil
	}
	if strings.Contains(resp.Header.Get("Content-Type"), "text/event-stream") {
		resp.Body = newSSETimingCapture(resp.Body, func(_ string, timings map[string]any) {
			s.captureTimings(engine, model, timings)
		}, nil)
		return nil
	}
	body, err := io.ReadAll(resp.Body)
	resp.Body.Close()
	resp.Body = io.NopCloser(bytes.NewReader(body))
	if err != nil {
		return nil
	}
	var result struct {
		Timings map[string]any `json:"timings"`
	}
	if json.Unmarshal(body, &result) == nil && result.Timings != nil {
		go s.captureTimings(engine, model, result.Timings)
	}
	return nil
}

// endpointModelState maps an endpoint's word for a model's residency to
// toolchest's: "loaded", "loading" or "unloaded". A server without one
// (most OpenAI-compatible servers) has its models loaded.
func endpointModelState(remote string) string {
	switch remote {
	case "loading", "restoring", "starting":
		return "loading"
	case "parked", "cold", "unloaded", "asleep", "failed":
		return "unloaded"
	}
	return "loaded"
}

// endpointModel is one routed model name with what its upstream says
// about it: an endpoint (Kind "endpoint", Endpoint set), a Radiance
// instance (Kind "radiance", Radiance set) or an instance of a managed
// engine (Kind managedInfo.kind, Managed set). Listed is false when the upstream answered but
// does not list the name.
type endpointModel struct {
	Name     string
	Kind     string
	Endpoint endpoints.Endpoint
	Radiance radiance.Instance
	Managed  managedModel
	Remote   endpoints.RemoteModel
	Listed   bool
}

// managedModel is the managed instance that serves a model.
type managedModel struct {
	ID   string
	GPUs []int
	// Parallel is managedServed.Parallel.
	Parallel int
}

// upstreamID is the endpoint's or instance's ID.
func (m endpointModel) upstreamID() string {
	switch m.Kind {
	case upstreamEndpoint:
		return m.Endpoint.ID
	case upstreamRadiance:
		return m.Radiance.ID
	}
	return m.Managed.ID
}

// parallel is how many requests the model serves at once, and whether
// they share one context pool. A Radiance model serves its entry's
// max-num-seqs (Radiance's default when unset) from one shared KV cache
// pool, each up to its whole context. A Basalt model serves its
// max-running, which is one unless the user sets it, and Basalt gives each
// request the whole context. Strata does the same with its own number. An
// endpoint does not say, so it is one: a client then queues its requests,
// which is safe on any server.
func (m endpointModel) parallel() (int, bool) {
	switch m.Kind {
	case upstreamEndpoint:
		return 1, false
	case upstreamRadiance:
		for _, e := range m.Radiance.Models {
			if e.Name == m.Name {
				return radianceSeqs(e), true
			}
		}
		return radianceDefaultSeqs, true
	}
	return m.Managed.Parallel, false
}

// upstreamModels lists the routed model names of every enabled endpoint
// that answers, then those of the Radiance instances (radianceModels) and
// of the managed instances (managedModels). An upstream that does not answer is
// left out, so clients do not offer a model that cannot take requests.
func (s *Server) upstreamModels(ctx context.Context) []endpointModel {
	return slices.Concat(s.endpointModels(ctx), s.radianceModels(ctx), s.managedModels(ctx))
}

// endpointModels lists the routed model names of every enabled endpoint
// that answers.
func (s *Server) endpointModels(ctx context.Context) []endpointModel {
	if s.endpoints == nil {
		return nil
	}
	var out []endpointModel
	for _, ep := range s.endpoints.List() {
		if ep.Disabled {
			continue
		}
		st := s.endpointProber.Status(ctx, ep)
		if !st.Reachable() {
			continue
		}
		for _, name := range ep.Models {
			rm, listed := st.Models[name]
			out = append(out, endpointModel{Name: name, Kind: upstreamEndpoint, Endpoint: ep, Remote: rm, Listed: listed})
		}
	}
	return out
}

// endpointV1Model is a routed model as a /v1/models entry, with
// meta.kind "text", meta.endpoint naming the endpoint (or meta.radiance,
// meta.basalt or meta.strata the instance, with meta.gpus), and meta.state "loaded",
// "loading" or "unloaded". An embedding or reranking model has the kind
// "text" too, as a local one does; meta.capabilities tells them apart.
func endpointV1Model(m endpointModel) map[string]any {
	meta := map[string]any{
		"kind":  "text",
		"state": endpointModelState(m.Remote.State),
	}
	switch m.Kind {
	case upstreamRadiance:
		meta["radiance"] = m.Radiance.ID
		meta["gpus"] = m.Radiance.GPUs
	case upstreamEndpoint:
		meta["endpoint"] = m.Endpoint.ID
	default:
		meta[m.Kind] = m.Managed.ID
		meta["gpus"] = m.Managed.GPUs
	}
	if m.Remote.MaxModelLen > 0 {
		meta["context_size"] = m.Remote.MaxModelLen
		meta["context_per_request"] = m.Remote.MaxModelLen
	}
	// The same parallel and vision fields as the capabilities object, so
	// a client that reads only /v1/models sees them too.
	parallel, shared := m.parallel()
	meta["parallel"] = parallel
	meta["context_shared"] = shared
	caps := endpointRequests(m.Remote.Capabilities)
	in := []string{"text"}
	if m.Remote.Capabilities.Image {
		caps = append(caps, "vision")
		in = append(in, "image")
	}
	meta["capabilities"] = caps
	meta["architecture"] = map[string]any{"input_modalities": in, "output_modalities": []string{"text"}}
	// The reasoning_effort values the model takes, as for a local model;
	// only Radiance, Basalt and the tested builds of Strata have them.
	if r := endpointReasoning(m); r != nil {
		meta["reasoning_effort_levels"] = r.EffortLevels
	}
	return map[string]any{
		"id":       m.Name,
		"object":   "model",
		"created":  time.Now().Unix(),
		"owned_by": m.Kind + ":" + m.upstreamID(),
		"meta":     meta,
	}
}

// endpointRequests is the requests a routed model takes, in the words of
// models.Model.Capabilities: "chat" unless the upstream says that the model
// does not chat, "embedding" and "rerank". It is empty, not nil, for a model
// that takes none of them, such as an image model of Radiance.
func endpointRequests(c endpoints.RemoteCapabilities) []string {
	words := []string{}
	if c.CanChat() {
		words = append(words, "chat")
	}
	if c.Embedding {
		words = append(words, "embedding")
	}
	if c.Rerank {
		words = append(words, "rerank")
	}
	return words
}

// upstreamChats reports whether a model of an endpoint or an instance is
// offered where toolchest itself sends chat requests. It is, unless the
// server said that the model does not chat, now or when it was last asked.
// id is the prober's: an endpoint's ID, or a key such as "radiance:<id>".
func (s *Server) upstreamChats(id, model string) bool {
	return s.endpointProber.Remembered(id, model).Capabilities.CanChat()
}

// endpointCapabilities is a routed model's capabilities, in the shape of
// buildCapabilities, from what the endpoint lists. nil when the endpoint
// gives no context size; the client then uses its own defaults.
func endpointCapabilities(m endpointModel) map[string]any {
	if m.Remote.MaxModelLen <= 0 {
		return nil
	}
	parallel, shared := m.parallel()
	return map[string]any{
		"schema_version":      CapabilitiesSchemaVersion,
		"context_size":        m.Remote.MaxModelLen,
		"parallel":            parallel,
		"context_shared":      shared,
		"context_per_request": m.Remote.MaxModelLen,
		"vision":              m.Remote.Capabilities.Image,
		"embedding":           m.Remote.Capabilities.Embedding,
		"rerank":              m.Remote.Capabilities.Rerank,
		"chat":                m.Remote.Capabilities.CanChat(),
		"reasoning":           endpointReasoning(m),
	}
}

// endpointReasoning is a routed model's reasoning block, in the shape of
// models.ReasoningCapability, from what the endpoint lists. Only a managed
// Radiance instance and a Basalt server (managed, or an endpoint) say: both read
// chat_template_kwargs.enable_thinking (false turns thinking off for any
// template) and take reasoning_effort, at the top level or in
// chat_template_kwargs, from the levels they list. Strata reads both too, but
// it does not list the levels: a tested build has them (strata.Curated). nil
// when the endpoint does not say, when it is another server, whose switch is
// not known, or when a model was never listed in full.
func endpointReasoning(m endpointModel) *models.ReasoningCapability {
	c := m.Remote.Capabilities
	says := m.Kind == upstreamRadiance || m.Kind == upstreamBasalt || m.Kind == upstreamStrata || m.Remote.OwnedBy == "basalt"
	if !says || !c.ReasoningKnown {
		return nil
	}
	if !c.Reasoning {
		return &models.ReasoningCapability{Toggle: models.ReasoningToggleNone}
	}
	r := &models.ReasoningCapability{
		Supported:      true,
		DefaultEnabled: c.DefaultEffort != "none",
		Toggle:         models.ReasoningToggleChatTemplateKwargs,
		Kwarg:          "enable_thinking",
	}
	// null, as for a local model whose levels are not known: a template
	// that takes any word publishes no set, and a client must not guess.
	if len(c.ReasoningEfforts) > 0 {
		r.EffortLevels = slices.Clone(c.ReasoningEfforts)
	}
	return r
}

// endpointNameClash says what else a model name already belongs to, for
// an endpoint save: anything modelNameOwner names except endpoints,
// which the endpoint store checks itself. "" when it is free.
func (s *Server) endpointNameClash(name string) string {
	return s.modelNameOwner(name, "endpoint")
}

// modelNameOwner says what a model name already belongs to: a router
// model, the virtual default model, a fork instance, a generation
// instance, an endpoint, a Radiance instance or a managed instance. "" when
// it is free. self is what is being saved and is not counted: "endpoint"
// (all endpoints), an instance's key such as "radiance:<id>", or ""
// (nothing, for a new fork instance).
func (s *Server) modelNameOwner(name, self string) string {
	cfg := s.cfgCopy()
	if name == cfg.DefaultModelName() {
		return "the default model name"
	}
	if m, _ := s.findModelByAny(name); m != nil {
		return "the downloaded model " + m.PublicName()
	}
	if s.forks != nil {
		if _, err := s.forks.Instance(name); err == nil {
			return "a fork instance"
		}
	}
	if s.gen != nil {
		if _, err := s.gen.Instance(name); err == nil {
			return "a generation instance"
		}
	}
	if self != "endpoint" && s.endpoints != nil {
		for _, ep := range s.endpoints.List() {
			if slices.Contains(ep.Models, name) {
				return "routed to the endpoint " + ep.ID
			}
		}
	}
	if s.radiance != nil {
		if inst, ok := s.radiance.ModelOwner(name); ok && self != radianceKey(inst.ID) {
			return "a model of the Radiance instance " + inst.ID
		}
	}
	if owner := s.managedNameOwner(name, self); owner != "" {
		return "a model of the " + owner
	}
	return ""
}
