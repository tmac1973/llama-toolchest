package endpoints

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"os"
	"slices"
	"sync"
	"time"

	"github.com/tmac1973/llama-toolchest/internal/atomicfile"
)

// RemoteModel is one entry of an endpoint's own /v1/models list. Only
// the fields toolchest reads are kept; servers that do not send one leave
// it empty.
type RemoteModel struct {
	ID string `json:"id"`
	// State is the server's own word for the model's residency, when it
	// has one. Radiance: "resident", "parked", "cold", "loading".
	State string `json:"state,omitempty"`
	// MaxModelLen is the model's context in tokens (Radiance, vLLM).
	MaxModelLen  int                `json:"max_model_len,omitempty"`
	Capabilities RemoteCapabilities `json:"capabilities"`
}

// RemoteCapabilities is what a model's entry says it can do.
type RemoteCapabilities struct {
	Image bool `json:"image"`
	// Reasoning is true when the model has a thinking mode (Radiance).
	Reasoning bool `json:"reasoning"`
	// ReasoningEfforts are the reasoning_effort values a request may
	// send, as Radiance probes them from the chat template at load, "none"
	// and "minimal" (thinking off) first. Empty when the server does not
	// say, or when the template takes any word.
	ReasoningEfforts []string `json:"reasoning_efforts"`
	// Listed is true when the entry had a capabilities object. Radiance
	// leaves it out for a cold model but still gives its context, so an
	// entry without it says nothing about vision.
	Listed bool `json:"-"`
	// ReasoningKnown is true when Reasoning and ReasoningEfforts come from
	// this listing or from the last one that had capabilities.
	ReasoningKnown bool `json:"-"`
}

// UnmarshalJSON marks the capabilities as listed.
func (c *RemoteCapabilities) UnmarshalJSON(data []byte) error {
	type plain RemoteCapabilities
	var v plain
	if err := json.Unmarshal(data, &v); err != nil {
		return err
	}
	*c = RemoteCapabilities(v)
	c.Listed = string(data) != "null"
	return nil
}

// remembered is what the prober keeps of a model between listings: each
// field as last listed. Image and Reasoning are nil until an entry listed
// capabilities.
type remembered struct {
	MaxModelLen      int      `json:"max_model_len,omitempty"`
	Image            *bool    `json:"image,omitempty"`
	Reasoning        *bool    `json:"reasoning,omitempty"`
	ReasoningEfforts []string `json:"reasoning_efforts,omitempty"`
}

// equal reports whether r and o hold the same details.
func (r remembered) equal(o remembered) bool {
	return r.MaxModelLen == o.MaxModelLen && sameBool(r.Image, o.Image) &&
		sameBool(r.Reasoning, o.Reasoning) && slices.Equal(r.ReasoningEfforts, o.ReasoningEfforts)
}

// Status is what a probe of an endpoint found.
type Status struct {
	At time.Time
	// Err is why the endpoint did not answer; nil when it did.
	Err error
	// Models is the endpoint's own list, by ID.
	Models map[string]RemoteModel
}

// Reachable reports whether the endpoint answered.
func (st Status) Reachable() bool { return st.Err == nil && !st.At.IsZero() }

// probeTimeout bounds one /v1/models request, so a stopped endpoint never
// holds up a model list for long.
const probeTimeout = 3 * time.Second

// Probe reads an endpoint's /v1/models.
func Probe(ctx context.Context, client *http.Client, e Endpoint) Status {
	st := Status{At: time.Now()}
	ctx, cancel := context.WithTimeout(ctx, probeTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, e.BaseURL+"/v1/models", nil)
	if err != nil {
		st.Err = err
		return st
	}
	if e.APIKey != "" {
		req.Header.Set("Authorization", "Bearer "+e.APIKey)
	}
	resp, err := client.Do(req)
	if err != nil {
		st.Err = err
		return st
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		msg, _ := io.ReadAll(io.LimitReader(resp.Body, 300))
		switch resp.StatusCode {
		case http.StatusUnauthorized, http.StatusForbidden:
			st.Err = fmt.Errorf("the endpoint refused the API key (HTTP %d)", resp.StatusCode)
		default:
			st.Err = fmt.Errorf("HTTP %d from /v1/models: %s", resp.StatusCode, msg)
		}
		return st
	}
	var list struct {
		Data []RemoteModel `json:"data"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 4<<20)).Decode(&list); err != nil {
		st.Err = fmt.Errorf("reading /v1/models: %w", err)
		return st
	}
	st.Models = make(map[string]RemoteModel, len(list.Data))
	for _, m := range list.Data {
		if m.ID != "" {
			st.Models[m.ID] = m
		}
	}
	return st
}

// statusTTL is how long a probe result is used before the next request
// that needs it probes again.
const statusTTL = 10 * time.Second

// Prober keeps each endpoint's latest status, probing again when it is
// older than statusTTL.
type Prober struct {
	Client *http.Client
	// Path, when set, is the file that keeps the models' remembered
	// details across restarts, such as <data>/cache/endpoint-models.json.
	// Radiance lists a cold model without its capabilities, so without
	// the file a model not loaded since the start shows no vision.
	Path string

	mu   sync.Mutex
	last map[string]Status
	// key is the endpoint as last probed, so a changed URL or key is
	// probed again at once.
	key map[string]string
	// full keeps each model's context size and capabilities as last
	// listed, by endpoint ID then model ID. Radiance lists a cold model
	// without its capabilities (and older versions without its context
	// too), so those come from the last listing that had them.
	full map[string]map[string]remembered
}

// initLocked makes the maps and reads the remembered details from Path
// on first use. A missing or unreadable file gives none: each model's
// details come back the next time it is loaded.
func (p *Prober) initLocked() {
	if p.last != nil {
		return
	}
	p.last, p.key, p.full = map[string]Status{}, map[string]string{}, map[string]map[string]remembered{}
	if p.Path == "" {
		return
	}
	data, err := os.ReadFile(p.Path)
	if err != nil {
		if !os.IsNotExist(err) {
			slog.Warn("cannot read the remembered model details", "path", p.Path, "error", err)
		}
		return
	}
	if err := json.Unmarshal(data, &p.full); err != nil || p.full == nil {
		slog.Warn("remembered model details unreadable, starting empty", "path", p.Path, "error", err)
		p.full = map[string]map[string]remembered{}
	}
}

// saveLocked writes the remembered details to Path, when it is set.
func (p *Prober) saveLocked() {
	if p.Path == "" {
		return
	}
	data, err := json.MarshalIndent(p.full, "", "  ")
	if err == nil {
		err = atomicfile.Write(p.Path, data)
	}
	if err != nil {
		slog.Warn("cannot save the remembered model details", "path", p.Path, "error", err)
	}
}

// Status returns the endpoint's status, probing when the last result is
// stale or the endpoint changed since.
func (p *Prober) Status(ctx context.Context, e Endpoint) Status {
	k := e.BaseURL + "\x00" + e.APIKey
	p.mu.Lock()
	p.initLocked()
	st, ok := p.last[e.ID]
	fresh := ok && p.key[e.ID] == k && time.Since(st.At) < statusTTL
	p.mu.Unlock()
	if fresh {
		return st
	}
	client := p.Client
	if client == nil {
		client = http.DefaultClient
	}
	st = Probe(ctx, client, e)
	p.mu.Lock()
	p.fillDetailsLocked(e.ID, st)
	p.last[e.ID], p.key[e.ID] = st, k
	p.mu.Unlock()
	return st
}

// Last returns the endpoint's latest status without probing; ok is
// false when it has not been probed yet.
func (p *Prober) Last(id string) (st Status, ok bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	st, ok = p.last[id]
	return st, ok
}

// fillDetailsLocked gives each model of st that is listed without a
// context size or without capabilities the ones it was last listed with,
// and keeps those it is listed with. It saves them when they changed.
func (p *Prober) fillDetailsLocked(id string, st Status) {
	known := p.full[id]
	if known == nil {
		known = map[string]remembered{}
		p.full[id] = known
	}
	changed := false
	for name, m := range st.Models {
		r, had := known[name]
		old := r
		if m.MaxModelLen > 0 {
			r.MaxModelLen = m.MaxModelLen
		} else {
			m.MaxModelLen = r.MaxModelLen
		}
		if m.Capabilities.Listed {
			img, reasons := m.Capabilities.Image, m.Capabilities.Reasoning
			r.Image, r.Reasoning = &img, &reasons
			r.ReasoningEfforts = slices.Clone(m.Capabilities.ReasoningEfforts)
			m.Capabilities.ReasoningKnown = true
		} else {
			if r.Image != nil {
				m.Capabilities.Image = *r.Image
			}
			if r.Reasoning != nil {
				m.Capabilities.Reasoning = *r.Reasoning
				m.Capabilities.ReasoningEfforts = slices.Clone(r.ReasoningEfforts)
				m.Capabilities.ReasoningKnown = true
			}
		}
		st.Models[name] = m
		if r.equal(remembered{}) {
			continue
		}
		if !had || !r.equal(old) {
			known[name], changed = r, true
		}
	}
	if changed {
		p.saveLocked()
	}
}

func sameBool(a, b *bool) bool {
	return (a == nil) == (b == nil) && (a == nil || *a == *b)
}

// Forget drops an endpoint's status, after it is changed or deleted, so
// the next request probes it again. The models' remembered details stay.
func (p *Prober) Forget(id string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	delete(p.last, id)
	delete(p.key, id)
}

// ForgetEndpoint is Forget, and it also drops the remembered details of
// all the endpoint's models. Use it when the endpoint is deleted.
func (p *Prober) ForgetEndpoint(id string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.initLocked()
	delete(p.last, id)
	delete(p.key, id)
	if _, ok := p.full[id]; ok {
		delete(p.full, id)
		p.saveLocked()
	}
}

// ForgetModels is Forget, and it also drops remembered details of named
// models. Use it when their config changed. Of the models in contextOf
// it drops the context size only: a model listed cold after the change
// then shows no context size, not its old one, but keeps its
// capabilities, which a new context does not change. Of the models in
// allOf (a new file, or no longer in the config) it drops everything.
func (p *Prober) ForgetModels(id string, contextOf, allOf []string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.initLocked()
	delete(p.last, id)
	delete(p.key, id)
	known := p.full[id]
	changed := false
	for _, name := range contextOf {
		if m, ok := known[name]; ok && m.MaxModelLen != 0 {
			m.MaxModelLen = 0
			known[name], changed = m, true
		}
	}
	for _, name := range allOf {
		if _, ok := known[name]; ok {
			delete(known, name)
			changed = true
		}
	}
	if changed {
		p.saveLocked()
	}
}
