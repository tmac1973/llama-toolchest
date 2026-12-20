package endpoints

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"sync"
	"time"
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
	MaxModelLen  int `json:"max_model_len,omitempty"`
	Capabilities struct {
		Image bool `json:"image"`
	} `json:"capabilities"`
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

	mu   sync.Mutex
	last map[string]Status
	// key is the endpoint as last probed, so a changed URL or key is
	// probed again at once.
	key map[string]string
	// full keeps each model's last entry that had its details, by
	// endpoint ID then model ID. Radiance lists a cold or parked model
	// with its state only, so the context size and capabilities come
	// from when it was last loaded.
	full map[string]map[string]RemoteModel
}

// Status returns the endpoint's status, probing when the last result is
// stale or the endpoint changed since.
func (p *Prober) Status(ctx context.Context, e Endpoint) Status {
	k := e.BaseURL + "\x00" + e.APIKey
	p.mu.Lock()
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
	if p.last == nil {
		p.last, p.key, p.full = map[string]Status{}, map[string]string{}, map[string]map[string]RemoteModel{}
	}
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
// context size the details it had when last listed with one, and keeps
// the details of those that have them.
func (p *Prober) fillDetailsLocked(id string, st Status) {
	known := p.full[id]
	if known == nil {
		known = map[string]RemoteModel{}
		p.full[id] = known
	}
	for name, m := range st.Models {
		if m.MaxModelLen > 0 {
			known[name] = m
			continue
		}
		if old, ok := known[name]; ok {
			m.MaxModelLen, m.Capabilities = old.MaxModelLen, old.Capabilities
			st.Models[name] = m
		}
	}
}

// Forget drops an endpoint's status, after it is changed or deleted, so
// the next request probes it again. The models' remembered details stay.
func (p *Prober) Forget(id string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	delete(p.last, id)
	delete(p.key, id)
}

// ForgetModels is Forget, and it also drops the remembered details of
// the named models. Use it when their config changed: a model listed
// cold after the change then shows no context size, not its old one.
func (p *Prober) ForgetModels(id string, names []string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	delete(p.last, id)
	delete(p.key, id)
	for _, name := range names {
		delete(p.full[id], name)
	}
}
