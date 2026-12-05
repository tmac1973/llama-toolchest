// Package endpoints keeps the external OpenAI-compatible servers that
// toolchest routes model names to: a server toolchest does not run, such
// as a Radiance container started by hand, reached at its own URL.
package endpoints

import (
	"errors"
	"fmt"
	"net/url"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"github.com/tmac1973/llama-toolchest/internal/jsonstore"
)

// SchemaVersion is the endpoints.json format this build reads and writes.
const SchemaVersion = 1

// Store errors that callers check for.
var (
	ErrNotFound = errors.New("not found")
	ErrIDTaken  = errors.New("name already in use")
)

// Endpoint is one external server and the model names that go to it.
type Endpoint struct {
	// ID names the endpoint in the UI, the traffic viewer and logs.
	ID string `json:"id"`
	// BaseURL is the server's root, such as http://127.0.0.1:18000. A
	// request keeps its own path (/v1/chat/completions), so a trailing
	// /v1 is removed when the endpoint is saved.
	BaseURL string `json:"base_url"`
	// APIKey, when set, is sent to the server as a bearer token in place
	// of the key the client sent to toolchest.
	APIKey string `json:"api_key,omitempty"`
	// Models are the names a request's "model" field gives, each sent to
	// this server unchanged.
	Models []string `json:"models"`
	// Disabled endpoints keep their settings but route nothing.
	Disabled bool `json:"disabled,omitempty"`
}

func (e Endpoint) clone() Endpoint {
	e.Models = slices.Clone(e.Models)
	return e
}

// Serves reports whether the endpoint takes requests for model.
func (e Endpoint) Serves(model string) bool {
	return !e.Disabled && slices.Contains(e.Models, model)
}

type storeFile struct {
	SchemaVersion int        `json:"schema_version"`
	Endpoints     []Endpoint `json:"endpoints"`
}

// Store persists endpoints to <data>/config/endpoints.json, mode 0600
// because an endpoint can hold an API key. Nothing is written until the
// first change.
type Store struct {
	f *jsonstore.File[storeFile]
}

var endpointList = jsonstore.List[Endpoint]{
	Name: "endpoint", ID: func(e Endpoint) string { return e.ID }, Clone: Endpoint.clone,
	NotFound: ErrNotFound, Taken: ErrIDTaken,
}

// StorePath returns where the store lives under a data directory.
func StorePath(dataDir string) string {
	return filepath.Join(dataDir, "config", "endpoints.json")
}

// Load reads the store under dataDir. A missing file is an empty store;
// a file it cannot use gives a read-only store (ReadOnlyReason).
func Load(dataDir string) *Store {
	return &Store{f: jsonstore.Open(StorePath(dataDir), "endpoint settings", SchemaVersion, storeFile{SchemaVersion: SchemaVersion})}
}

// ReadOnlyReason says why the store does not save: its file could not be
// read or parsed, or a newer version wrote it. "" when it saves.
func (s *Store) ReadOnlyReason() string { return s.f.ReadOnlyReason() }

// List returns a copy of all endpoints.
func (s *Store) List() (out []Endpoint) {
	s.f.View(func(d *storeFile) { out = endpointList.All(d.Endpoints) })
	return out
}

// Get returns the endpoint with the given ID.
func (s *Store) Get(id string) (e Endpoint, err error) {
	s.f.View(func(d *storeFile) { e, err = endpointList.Get(d.Endpoints, id) })
	return e, err
}

// ForModel returns the enabled endpoint that serves model.
func (s *Store) ForModel(model string) (e Endpoint, ok bool) {
	if model == "" {
		return Endpoint{}, false
	}
	s.f.View(func(d *storeFile) {
		if i := slices.IndexFunc(d.Endpoints, func(e Endpoint) bool { return e.Serves(model) }); i >= 0 {
			e, ok = d.Endpoints[i].clone(), true
		}
	})
	return e, ok
}

// Put stores e, normalized. With replacing set it replaces the endpoint
// of that ID (ErrNotFound when there is none); otherwise e is new and its
// ID must be free. A model name another endpoint routes is refused.
func (s *Store) Put(e Endpoint, replacing bool) (Endpoint, error) {
	e, err := Normalize(e)
	if err != nil {
		return Endpoint{}, err
	}
	err = s.f.Update(func(d *storeFile) error {
		switch i := endpointList.Index(d.Endpoints, e.ID); {
		case replacing && i < 0:
			return endpointList.NotFoundErr(e.ID)
		case !replacing && i >= 0:
			return endpointList.TakenErr(e.ID)
		}
		for _, other := range d.Endpoints {
			if other.ID == e.ID {
				continue
			}
			for _, m := range e.Models {
				if slices.Contains(other.Models, m) {
					return fmt.Errorf("model name %q already goes to endpoint %q", m, other.ID)
				}
			}
		}
		endpointList.Put(&d.Endpoints, e)
		return nil
	})
	if err != nil {
		return Endpoint{}, err
	}
	return e, nil
}

// Delete removes an endpoint.
func (s *Store) Delete(id string) error {
	return s.f.Update(func(d *storeFile) error { return endpointList.Delete(&d.Endpoints, id) })
}

var (
	idPattern    = regexp.MustCompile(`^[a-z0-9._-]+$`)
	modelPattern = regexp.MustCompile(`^[^\s,]+$`)
)

// ValidModelName reports whether name can be a routed model name: no
// spaces and no commas, since forms list names separated by them.
// Radiance instances use the same rule.
func ValidModelName(name string) bool { return modelPattern.MatchString(name) }

// Normalize checks an endpoint and returns it in its stored form: the
// base URL without a trailing slash or /v1, model names trimmed, without
// blanks or repeats.
func Normalize(e Endpoint) (Endpoint, error) {
	e.ID = strings.TrimSpace(e.ID)
	if !idPattern.MatchString(e.ID) {
		return Endpoint{}, fmt.Errorf("endpoint name %q may only have lowercase letters, digits, '.', '_' and '-'", e.ID)
	}
	base, err := NormalizeBaseURL(e.BaseURL)
	if err != nil {
		return Endpoint{}, err
	}
	e.BaseURL = base
	e.APIKey = strings.TrimSpace(e.APIKey)
	var models []string
	for _, m := range e.Models {
		m = strings.TrimSpace(m)
		if m == "" || slices.Contains(models, m) {
			continue
		}
		if !ValidModelName(m) {
			return Endpoint{}, fmt.Errorf("model name %q may not have spaces or commas", m)
		}
		models = append(models, m)
	}
	if len(models) == 0 {
		return Endpoint{}, errors.New("give at least one model name to send to this endpoint")
	}
	e.Models = models
	return e, nil
}

// NormalizeBaseURL checks an http or https URL and removes a trailing
// slash and /v1, so request paths can be added to it as they are.
func NormalizeBaseURL(raw string) (string, error) {
	raw = strings.TrimSpace(raw)
	u, err := url.Parse(raw)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return "", fmt.Errorf("base URL %q must be an http:// or https:// address, such as http://127.0.0.1:8000", raw)
	}
	if u.RawQuery != "" || u.Fragment != "" || u.User != nil {
		return "", fmt.Errorf("base URL %q may not have a query, a fragment or a user name", raw)
	}
	p := strings.TrimRight(u.Path, "/")
	p = strings.TrimSuffix(p, "/v1")
	u.Path = strings.TrimRight(p, "/")
	return u.String(), nil
}

// SameOrigin reports whether two base URLs have the same scheme and
// host (with port). A stored API key is sent only to the origin it was
// saved for: a new host, or http in place of https, needs the key typed
// again.
func SameOrigin(a, b string) bool {
	ua, err := url.Parse(strings.TrimSpace(a))
	if err != nil {
		return false
	}
	ub, err := url.Parse(strings.TrimSpace(b))
	if err != nil {
		return false
	}
	return strings.EqualFold(ua.Scheme, ub.Scheme) && strings.EqualFold(ua.Host, ub.Host)
}

// SplitModels reads model names from a form field: one per line, or
// separated by commas or spaces.
func SplitModels(s string) []string {
	return strings.FieldsFunc(s, func(r rune) bool {
		return r == ',' || r == '\n' || r == '\r' || r == ' ' || r == '\t'
	})
}
