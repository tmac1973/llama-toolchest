package endpoints

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"maps"
	"net/http"
	"slices"
	"sync"
	"time"

	"github.com/tmac1973/llama-toolchest/internal/jsonstore"
)

// RemoteModel is one entry of an endpoint's own /v1/models list. Only
// the fields toolchest reads are kept; servers that do not send one leave
// it empty.
type RemoteModel struct {
	ID string `json:"id"`
	// OwnedBy names the server's software or the model's maker. Basalt
	// sends "basalt" in every row.
	OwnedBy string `json:"owned_by,omitempty"`
	// State is the server's own word for the model's residency, when it
	// has one. Radiance: "resident", "parked", "cold", "loading". Basalt:
	// "loaded", "loading", "unloaded", "starting", "failed", "asleep".
	State string `json:"state,omitempty"`
	// MaxModelLen is the model's context in tokens (Radiance, vLLM, and
	// Basalt's context_length).
	MaxModelLen  int                `json:"max_model_len,omitempty"`
	Capabilities RemoteCapabilities `json:"capabilities"`
}

// UnmarshalJSON reads Radiance's and vLLM's fields, then fills what they
// left empty from the names Basalt uses (llama-server shares some). A
// capabilities object is complete, so vision and reasoning are then not
// read from anywhere else.
func (m *RemoteModel) UnmarshalJSON(data []byte) error {
	type plain RemoteModel
	var v plain
	if err := json.Unmarshal(data, &v); err != nil {
		return err
	}
	*m = RemoteModel(v)

	var alt struct {
		Status        json.RawMessage `json:"status"`
		Asleep        json.RawMessage `json:"asleep"`
		ContextLength json.RawMessage `json:"context_length"`
		Meta          json.RawMessage `json:"meta"`
		Architecture  json.RawMessage `json:"architecture"`
		Reasoning     json.RawMessage `json:"reasoning"`
	}
	if err := json.Unmarshal(data, &alt); err != nil {
		return err
	}
	if m.State == "" {
		if status, ok := field[struct{ Value string }](alt.Status); ok {
			m.State = status.Value
		}
		// A sleeping model is listed as loaded, but its VRAM is free.
		if asleep, _ := field[bool](alt.Asleep); asleep && m.State == "loaded" {
			m.State = "asleep"
		}
	}
	if m.MaxModelLen <= 0 {
		m.MaxModelLen, _ = field[int](alt.ContextLength)
	}
	if m.MaxModelLen <= 0 {
		meta, _ := field[struct {
			NCtx int `json:"n_ctx"`
		}](alt.Meta)
		m.MaxModelLen = meta.NCtx
	}
	c := &m.Capabilities
	if c.ImageKnown {
		return nil
	}
	arch, _ := field[struct {
		In []string `json:"input_modalities"`
	}](alt.Architecture)
	if len(arch.In) > 0 {
		c.Image, c.ImageKnown = slices.Contains(arch.In, "image"), true
	}
	reasoning, _ := field[struct {
		Efforts []string `json:"supported_efforts"`
		Default string   `json:"default_effort"`
	}](alt.Reasoning)
	// Basalt lists ["none"] for a model without effort levels, whether it
	// thinks or not, so that says nothing.
	if slices.ContainsFunc(reasoning.Efforts, func(e string) bool { return e != "none" }) {
		c.Reasoning, c.ReasoningKnown = true, true
		c.ReasoningEfforts = reasoning.Efforts // the highest first
		slices.Reverse(c.ReasoningEfforts)
		c.DefaultEffort = reasoning.Default
	}
	return nil
}

// field decodes one optional field. A server may use the same name for
// something of another type: that gives the zero value and false, so one
// odd row does not make the whole list unreadable.
func field[T any](raw json.RawMessage) (T, bool) {
	var v, zero T
	if len(raw) == 0 || string(raw) == "null" || json.Unmarshal(raw, &v) != nil {
		return zero, false
	}
	return v, true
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
	// DefaultEffort is the level a request without one gets (Basalt).
	// "none" means that the model thinks only when asked to. Empty when
	// the server does not say.
	DefaultEffort string `json:"-"`
	// Chat, Embedding and Rerank are the requests the model takes
	// (Radiance). They say something only when ChatKnown is true: most
	// servers do not tell, and CanChat is then true.
	Chat      bool `json:"-"`
	Embedding bool `json:"-"`
	Rerank    bool `json:"-"`
	// ImageKnown, ReasoningKnown and ChatKnown are true when the entry
	// said whether the model takes images, whether it thinks and whether
	// it chats, or when the prober filled that in from the last entry that
	// did. Radiance leaves the capabilities out for a cold model, and
	// Basalt for a model it has not checked yet.
	ImageKnown     bool `json:"-"`
	ReasoningKnown bool `json:"-"`
	ChatKnown      bool `json:"-"`
}

// CanChat reports whether the model is offered for chat: always, unless its
// server says that it does not chat.
func (c RemoteCapabilities) CanChat() bool { return c.Chat || !c.ChatKnown }

// UnmarshalJSON marks the capabilities as known.
func (c *RemoteCapabilities) UnmarshalJSON(data []byte) error {
	type plain RemoteCapabilities
	var v plain
	if err := json.Unmarshal(data, &v); err != nil {
		return err
	}
	*c = RemoteCapabilities(v)
	c.ImageKnown = string(data) != "null"
	c.ReasoningKnown = c.ImageKnown

	// Read one by one: another server may use these names for something
	// that is not a boolean, which then says nothing.
	var takes struct {
		Chat      json.RawMessage `json:"chat"`
		Embedding json.RawMessage `json:"embedding"`
		Rerank    json.RawMessage `json:"rerank"`
	}
	if err := json.Unmarshal(data, &takes); err != nil {
		return err
	}
	c.Chat, c.ChatKnown = field[bool](takes.Chat)
	c.Embedding, _ = field[bool](takes.Embedding)
	c.Rerank, _ = field[bool](takes.Rerank)
	// An entry can have a part of the fields only (Radiance, from the
	// capabilities in a model's config). One that embeds or reranks and
	// does not mention chat does not chat.
	c.ChatKnown = c.ChatKnown || c.Embedding || c.Rerank
	return nil
}

// remembered is what the prober keeps of a model between listings: each
// field as last listed. Image, Reasoning and Chat are nil until an entry
// said them. Embedding and Rerank belong to Chat.
type remembered struct {
	MaxModelLen      int      `json:"max_model_len,omitempty"`
	Image            *bool    `json:"image,omitempty"`
	Reasoning        *bool    `json:"reasoning,omitempty"`
	ReasoningEfforts []string `json:"reasoning_efforts,omitempty"`
	DefaultEffort    string   `json:"default_effort,omitempty"`
	Chat             *bool    `json:"chat,omitempty"`
	Embedding        bool     `json:"embedding,omitempty"`
	Rerank           bool     `json:"rerank,omitempty"`
}

// fill gives m what it does not say itself.
func (r remembered) fill(m *RemoteModel) {
	if m.MaxModelLen <= 0 {
		m.MaxModelLen = r.MaxModelLen
	}
	c := &m.Capabilities
	if !c.ImageKnown && r.Image != nil {
		c.Image, c.ImageKnown = *r.Image, true
	}
	if !c.ReasoningKnown && r.Reasoning != nil {
		c.Reasoning, c.ReasoningEfforts, c.DefaultEffort = *r.Reasoning, slices.Clone(r.ReasoningEfforts), r.DefaultEffort
		c.ReasoningKnown = true
	}
	if !c.ChatKnown && r.Chat != nil {
		c.Chat, c.Embedding, c.Rerank, c.ChatKnown = *r.Chat, r.Embedding, r.Rerank, true
	}
}

// equal reports whether r and o hold the same details.
func (r remembered) equal(o remembered) bool {
	return r.MaxModelLen == o.MaxModelLen && sameBool(r.Image, o.Image) &&
		sameBool(r.Reasoning, o.Reasoning) && slices.Equal(r.ReasoningEfforts, o.ReasoningEfforts) &&
		r.DefaultEffort == o.DefaultEffort && sameBool(r.Chat, o.Chat) &&
		r.Embedding == o.Embedding && r.Rerank == o.Rerank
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

// OnlyModel is the model of a server that has one, under whatever name the
// server lists it. ok is false when the server lists none.
func (st Status) OnlyModel() (m RemoteModel, ok bool) {
	name, ok := onlyName(st.Models, func(m RemoteModel) int { return m.MaxModelLen })
	return st.Models[name], ok
}

// onlyName picks the name of a server's one model. The server can also list
// aliases of the model, which have the same context, and things that are not
// text models, which have none.
func onlyName[M any](models map[string]M, context func(M) int) (name string, ok bool) {
	for _, n := range slices.Sorted(maps.Keys(models)) {
		if !ok || context(models[name]) <= 0 && context(models[n]) > 0 {
			name, ok = n, true
		}
	}
	return name, ok
}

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
	// A file of "null" loads as a nil map.
	if jsonstore.LoadBestEffort(p.Path, &p.full, "remembered model details unreadable, starting empty") && p.full == nil {
		p.full = map[string]map[string]remembered{}
	}
}

// saveLocked writes the remembered details to Path, when it is set.
func (p *Prober) saveLocked() {
	if p.Path == "" {
		return
	}
	jsonstore.SaveBestEffort(p.Path, p.full, 0o644, "cannot save the remembered model details")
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
// context size, vision, reasoning or chat the ones it was last listed with,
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
		}
		if c := m.Capabilities; c.ImageKnown {
			img := c.Image
			r.Image = &img
		}
		if c := m.Capabilities; c.ReasoningKnown {
			reasons := c.Reasoning
			r.Reasoning, r.ReasoningEfforts, r.DefaultEffort = &reasons, slices.Clone(c.ReasoningEfforts), c.DefaultEffort
		}
		if c := m.Capabilities; c.ChatKnown {
			chats := c.Chat
			r.Chat, r.Embedding, r.Rerank = &chats, c.Embedding, c.Rerank
		}
		r.fill(&m)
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

// Remembered is an endpoint's model as it was last listed, without a
// state, for a server that is not asked now because it does not run. A
// model that was never listed has only its name.
func (p *Prober) Remembered(id, model string) RemoteModel {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.initLocked()
	m := RemoteModel{ID: model}
	p.full[id][model].fill(&m)
	return m
}

// RememberedOnly is Remembered for the model of a server that has one, under
// whatever name the server lists it (Status.OnlyModel).
func (p *Prober) RememberedOnly(id string) RemoteModel {
	p.mu.Lock()
	p.initLocked()
	name, _ := onlyName(p.full[id], func(r remembered) int { return r.MaxModelLen })
	p.mu.Unlock()
	return p.Remembered(id, name)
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
