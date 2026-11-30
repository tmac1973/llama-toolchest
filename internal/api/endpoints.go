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
	"strings"
	"time"

	"github.com/tmac1973/llama-toolchest/internal/endpoints"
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

// serveEndpoint sends a request to an external endpoint. The client's
// key for toolchest is never passed on: the endpoint gets its own key, or
// none. Nothing is checked first, so a model the endpoint keeps unloaded
// is loaded by the endpoint itself while the request waits.
// x records the request for the live traffic viewer (nil when none is
// open).
func (s *Server) serveEndpoint(w http.ResponseWriter, r *http.Request, ep endpoints.Endpoint, body []byte, x *trafficExchange) {
	target, err := url.Parse(ep.BaseURL)
	if err != nil {
		writeProxyError(w, http.StatusInternalServerError, "bad_endpoint",
			fmt.Sprintf("endpoint %s has a base URL that cannot be read: %v", ep.ID, err))
		return
	}
	x.request("endpoint:"+ep.ID, body)
	model := bodyModel(body)
	rp := &httputil.ReverseProxy{
		Rewrite: func(pr *httputil.ProxyRequest) {
			pr.SetURL(target)
			pr.Out.Host = target.Host
			pr.Out.Header.Del("Authorization")
			pr.Out.Header.Del("X-Api-Key")
			if ep.APIKey != "" {
				pr.Out.Header.Set("Authorization", "Bearer "+ep.APIKey)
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
				fmt.Sprintf("External endpoint %s (%s) did not answer: %v", ep.ID, ep.BaseURL, err))
		},
		ModifyResponse: func(resp *http.Response) error {
			return s.endpointTimings(resp, model)
		},
	}
	r.Body = io.NopCloser(bytes.NewReader(body))
	r.ContentLength = int64(len(body))
	rp.ServeHTTP(w, r)
}

// endpointTimings records an endpoint's chat speeds in Live Performance
// when its responses carry llama.cpp's timings object (Radiance's do).
// The row is the model name the client sent.
func (s *Server) endpointTimings(resp *http.Response, model string) error {
	if model == "" || resp.StatusCode != http.StatusOK || resp.Request == nil ||
		!strings.HasSuffix(resp.Request.URL.Path, "/chat/completions") {
		return nil
	}
	if strings.Contains(resp.Header.Get("Content-Type"), "text/event-stream") {
		resp.Body = newSSETimingCapture(resp.Body, func(_ string, timings map[string]any) {
			s.captureTimings(model, timings)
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
		go s.captureTimings(model, result.Timings)
	}
	return nil
}

// endpointModelState maps an endpoint's word for a model's residency to
// toolchest's: "loaded", "loading" or "unloaded". A server without one
// (most OpenAI-compatible servers) has its models loaded.
func endpointModelState(remote string) string {
	switch remote {
	case "loading", "restoring":
		return "loading"
	case "parked", "cold", "unloaded":
		return "unloaded"
	}
	return "loaded"
}

// endpointModel is one routed model name with what its endpoint says
// about it. Listed is false when the endpoint answered but does not list
// the name.
type endpointModel struct {
	Name     string
	Endpoint endpoints.Endpoint
	Remote   endpoints.RemoteModel
	Listed   bool
}

// endpointModels lists the routed model names of every enabled endpoint
// that answers. An endpoint that does not answer is left out, so clients
// do not offer a model that cannot take requests.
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
			out = append(out, endpointModel{Name: name, Endpoint: ep, Remote: rm, Listed: listed})
		}
	}
	return out
}

// endpointV1Model is a routed model as a /v1/models entry, with
// meta.kind "text", meta.endpoint naming the endpoint, and meta.state
// "loaded", "loading" or "unloaded".
func endpointV1Model(m endpointModel) map[string]any {
	meta := map[string]any{
		"kind":     "text",
		"endpoint": m.Endpoint.ID,
		"state":    endpointModelState(m.Remote.State),
	}
	if m.Remote.MaxModelLen > 0 {
		meta["context_size"] = m.Remote.MaxModelLen
		meta["context_per_request"] = m.Remote.MaxModelLen
	}
	return map[string]any{
		"id":       m.Name,
		"object":   "model",
		"created":  time.Now().Unix(),
		"owned_by": "endpoint:" + m.Endpoint.ID,
		"meta":     meta,
	}
}

// endpointCapabilities is a routed model's capabilities, in the shape of
// buildCapabilities, from what the endpoint lists. nil when the endpoint
// gives no context size; the client then uses its own defaults.
func endpointCapabilities(m endpointModel) map[string]any {
	if m.Remote.MaxModelLen <= 0 {
		return nil
	}
	return map[string]any{
		"schema_version":      CapabilitiesSchemaVersion,
		"context_size":        m.Remote.MaxModelLen,
		"parallel":            1,
		"context_shared":      false,
		"context_per_request": m.Remote.MaxModelLen,
		"vision":              m.Remote.Capabilities.Image,
		"chat":                true,
	}
}

// endpointNameClash says what else a model name already belongs to: a
// router model, the virtual default model, a fork instance or a
// generation instance. "" when it is free.
func (s *Server) endpointNameClash(name string) string {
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
	return ""
}
