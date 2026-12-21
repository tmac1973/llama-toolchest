package api

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"

	"github.com/go-chi/chi/v5"
	"github.com/tmac1973/llama-toolchest/internal/endpoints"
)

// endpointsView is the Settings page's External endpoints card.
type endpointsView struct {
	// ReadOnly says why endpoints.json is not saved (it could not be read
	// or parsed, or a newer version wrote it); changes are refused then.
	ReadOnly string
	Rows     []endpointRow
	// Message and Error report the last change.
	Message, Error string
	// Open names the endpoint whose form stays open after a failed save;
	// "+" is the new-endpoint form.
	Open string
	// New is the form that adds an endpoint.
	New endpointForm
}

// endpointForm is one endpoint's form: an endpoint's settings, or what
// the form held when a save failed.
type endpointForm struct {
	Editing             bool
	ID, BaseURL, Models string
	Disabled, HasKey    bool
	// Field is the id of the model names field, for "Read models".
	Field string
}

// ModelsField is the form's model names field.
func (f endpointForm) ModelsField() endpointReadModelsView {
	return endpointReadModelsView{Field: f.Field, Models: f.Models}
}

// endpointRow is one endpoint with what a probe of it found.
type endpointRow struct {
	endpoints.Endpoint
	Form      endpointForm
	Reachable bool
	Problem   string
	States    []endpointModelRow
}

// endpointModelRow is one routed name and its state at the endpoint.
type endpointModelRow struct {
	Name, State string
	// Listed is false when the endpoint answers but does not list the
	// name, so requests for it will fail there.
	Listed bool
}

func (s *Server) endpointsView(ctx context.Context) endpointsView {
	var v endpointsView
	if s.endpoints == nil {
		return v
	}
	v.ReadOnly = s.endpoints.ReadOnlyReason()
	for _, ep := range s.endpoints.List() {
		row := endpointRow{Endpoint: ep, Form: endpointForm{
			Editing: true, ID: ep.ID, BaseURL: ep.BaseURL, Models: strings.Join(ep.Models, "\n"),
			Disabled: ep.Disabled, HasKey: ep.APIKey != "", Field: "endpoint-models-" + ep.ID,
		}}
		row.Endpoint.APIKey = "" // never rendered
		if !ep.Disabled {
			st := s.endpointProber.Status(ctx, ep)
			row.Reachable = st.Reachable()
			if st.Err != nil {
				row.Problem = st.Err.Error()
			}
			for _, name := range ep.Models {
				rm, listed := st.Models[name]
				state := ""
				if row.Reachable {
					state = endpointModelState(rm.State)
				}
				row.States = append(row.States, endpointModelRow{Name: name, State: state, Listed: listed || !row.Reachable})
			}
		}
		v.Rows = append(v.Rows, row)
	}
	v.New = endpointForm{Field: "endpoint-models-new"}
	return v
}

func (s *Server) renderEndpointsCard(w http.ResponseWriter, r *http.Request, v endpointsView) {
	respondHTML(w)
	s.renderPartial(w, "endpoints_card", v)
}

// handleEndpointsCard renders the External endpoints card.
func (s *Server) handleEndpointsCard(w http.ResponseWriter, r *http.Request) {
	s.renderEndpointsCard(w, r, s.endpointsView(r.Context()))
}

// handleEndpointSave adds an endpoint, or replaces one when the form says
// it edits one. A blank API key field keeps the stored key unless
// clear_key is set, or the base URL moved to another host.
func (s *Server) handleEndpointSave(w http.ResponseWriter, r *http.Request) {
	if !parseForm(w, r) {
		return
	}
	editing := r.FormValue("editing") == "1"
	ep := endpoints.Endpoint{
		ID:       strings.TrimSpace(r.FormValue("id")),
		BaseURL:  r.FormValue("base_url"),
		APIKey:   strings.TrimSpace(r.FormValue("api_key")),
		Models:   endpoints.SplitModels(r.FormValue("models")),
		Disabled: r.FormValue("enabled") != "on",
	}
	fail := func(msg string) {
		v := s.endpointsView(r.Context())
		v.Error = msg
		v.Open = "+"
		if editing {
			v.Open = ep.ID
		}
		draft := endpointForm{ID: ep.ID, BaseURL: r.FormValue("base_url"), Models: r.FormValue("models"), Disabled: ep.Disabled}
		if !editing {
			draft.Field = v.New.Field
			v.New = draft
		}
		for i := range v.Rows {
			if editing && v.Rows[i].ID == ep.ID {
				draft.Editing, draft.HasKey, draft.Field = true, v.Rows[i].Form.HasKey, v.Rows[i].Form.Field
				v.Rows[i].Form = draft
			}
		}
		s.renderEndpointsCard(w, r, v)
	}
	if s.endpoints == nil {
		fail("Endpoints cannot be saved: the endpoint store is not loaded.")
		return
	}
	if editing && ep.APIKey == "" && r.FormValue("clear_key") != "on" {
		if old, err := s.endpoints.Get(ep.ID); err == nil && old.APIKey != "" {
			if !endpoints.SameOrigin(old.BaseURL, ep.BaseURL) {
				fail(storedKeyOtherHost(old.BaseURL))
				return
			}
			ep.APIKey = old.APIKey
		}
	}
	for _, m := range ep.Models {
		if what := s.endpointNameClash(m); what != "" {
			fail(fmt.Sprintf("The model name %q is already %s. Requests for it would not reach this endpoint. Use another name.", m, what))
			return
		}
	}
	saved, err := s.endpoints.Put(ep, editing)
	if err != nil {
		if errors.Is(err, endpoints.ErrIDTaken) {
			fail(fmt.Sprintf("An endpoint named %q exists already.", ep.ID))
			return
		}
		fail(capitalize(err.Error()) + ".")
		return
	}
	s.endpointProber.Forget(saved.ID)
	v := s.endpointsView(r.Context())
	v.Message = fmt.Sprintf("Endpoint %s saved.", saved.ID)
	s.renderEndpointsCard(w, r, v)
}

// storedKeyOtherHost is the refusal when the form's base URL is on
// another host than the one the stored API key was saved for.
func storedKeyOtherHost(oldBase string) string {
	return fmt.Sprintf("The stored API key is for %s. It is not sent to another host. Type the API key for the new address, or tick \"Remove the stored API key\".", oldBase)
}

// handleEndpointDelete removes an endpoint. Requests for its model names
// go to the router again.
func (s *Server) handleEndpointDelete(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")
	var v endpointsView
	if s.endpoints == nil {
		v = s.endpointsView(r.Context())
		v.Error = "Endpoints cannot be changed: the endpoint store is not loaded."
	} else if err := s.endpoints.Delete(id); err != nil {
		v = s.endpointsView(r.Context())
		v.Error = capitalize(err.Error()) + "."
	} else {
		s.endpointProber.ForgetEndpoint(id)
		v = s.endpointsView(r.Context())
		v.Message = fmt.Sprintf("Endpoint %s deleted.", id)
	}
	s.renderEndpointsCard(w, r, v)
}

// endpointReadModelsView is the model names field after "Read models".
type endpointReadModelsView struct {
	Field  string // the textarea's id
	Models string
	Found  []string
	Error  string
}

// handleEndpointReadModels asks the URL in the form for its /v1/models
// and fills the model names field with what it lists. A blank key uses
// the stored endpoint's key, but only for the host it was saved for.
func (s *Server) handleEndpointReadModels(w http.ResponseWriter, r *http.Request) {
	if !parseForm(w, r) {
		return
	}
	v := endpointReadModelsView{Field: r.FormValue("field"), Models: r.FormValue("models")}
	base, err := endpoints.NormalizeBaseURL(r.FormValue("base_url"))
	if err != nil {
		v.Error = capitalize(err.Error()) + "."
		s.renderEndpointModelsField(w, v)
		return
	}
	ep := endpoints.Endpoint{ID: r.FormValue("id"), BaseURL: base, APIKey: strings.TrimSpace(r.FormValue("api_key"))}
	if ep.APIKey == "" && s.endpoints != nil && r.FormValue("clear_key") != "on" {
		if old, err := s.endpoints.Get(ep.ID); err == nil && old.APIKey != "" {
			if !endpoints.SameOrigin(old.BaseURL, base) {
				v.Error = storedKeyOtherHost(old.BaseURL)
				s.renderEndpointModelsField(w, v)
				return
			}
			ep.APIKey = old.APIKey
		}
	}
	st := endpoints.Probe(r.Context(), http.DefaultClient, ep)
	if st.Err != nil {
		v.Error = fmt.Sprintf("%s did not list its models: %v.", base, st.Err)
		s.renderEndpointModelsField(w, v)
		return
	}
	for id := range st.Models {
		v.Found = append(v.Found, id)
	}
	slices.Sort(v.Found)
	if len(v.Found) == 0 {
		v.Error = base + " lists no models."
	} else {
		v.Models = strings.Join(v.Found, "\n")
	}
	s.renderEndpointModelsField(w, v)
}

func (s *Server) renderEndpointModelsField(w http.ResponseWriter, v endpointReadModelsView) {
	respondHTML(w)
	s.renderPartial(w, "endpoint_models_field", v)
}

// capitalize upper-cases the first letter of an error message shown as a
// sentence.
func capitalize(s string) string {
	if s == "" {
		return s
	}
	return strings.ToUpper(s[:1]) + s[1:]
}
