package endpoints

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestNormalizeBaseURL(t *testing.T) {
	for in, want := range map[string]string{
		"http://127.0.0.1:18000":       "http://127.0.0.1:18000",
		"http://127.0.0.1:18000/":      "http://127.0.0.1:18000",
		" http://host:8000/v1/ ":       "http://host:8000",
		"https://example.test/api/v1":  "https://example.test/api",
		"https://example.test/api/v1/": "https://example.test/api",
	} {
		if got, err := NormalizeBaseURL(in); err != nil || got != want {
			t.Errorf("NormalizeBaseURL(%q) = %q, %v; want %q", in, got, err, want)
		}
	}
	for _, bad := range []string{"", "127.0.0.1:8000", "ftp://host", "http://", "http://u:p@host", "http://host?x=1"} {
		if _, err := NormalizeBaseURL(bad); err == nil {
			t.Errorf("NormalizeBaseURL(%q): no error", bad)
		}
	}
}

func TestNormalize(t *testing.T) {
	e, err := Normalize(Endpoint{ID: " radiance ", BaseURL: "http://h:1/v1", APIKey: " k ", Models: []string{" a ", "", "b", "a"}})
	if err != nil {
		t.Fatal(err)
	}
	if e.ID != "radiance" || e.BaseURL != "http://h:1" || e.APIKey != "k" || !slices.Equal(e.Models, []string{"a", "b"}) {
		t.Errorf("normalized = %+v", e)
	}
	for _, bad := range []Endpoint{
		{ID: "Bad Name", BaseURL: "http://h", Models: []string{"a"}},
		{ID: "x", BaseURL: "http://h"},
		{ID: "x", BaseURL: "http://h", Models: []string{"  "}},
		{ID: "x", BaseURL: "nope", Models: []string{"a"}},
	} {
		if _, err := Normalize(bad); err == nil {
			t.Errorf("Normalize(%+v): no error", bad)
		}
	}
}

func TestSplitModels(t *testing.T) {
	got := SplitModels("a\nb, c\r\n  d\te")
	if !slices.Equal(got, []string{"a", "b", "c", "d", "e"}) {
		t.Errorf("SplitModels = %q", got)
	}
}

func TestStorePutGetDelete(t *testing.T) {
	dir := t.TempDir()
	s := Load(dir)
	if _, err := os.Stat(StorePath(dir)); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("an empty store wrote a file")
	}
	if _, err := s.Put(Endpoint{ID: "rad", BaseURL: "http://h:1", APIKey: "secret", Models: []string{"inkling"}}, false); err != nil {
		t.Fatal(err)
	}
	if fi, err := os.Stat(StorePath(dir)); err != nil || fi.Mode().Perm() != 0o600 {
		t.Fatalf("store file: %v, mode %v; want 0600", err, fi.Mode().Perm())
	}
	if _, err := s.Put(Endpoint{ID: "rad", BaseURL: "http://h:2", Models: []string{"x"}}, false); !errors.Is(err, ErrIDTaken) {
		t.Errorf("second add: %v; want ErrIDTaken", err)
	}
	if _, err := s.Put(Endpoint{ID: "missing", BaseURL: "http://h:2", Models: []string{"x"}}, true); !errors.Is(err, ErrNotFound) {
		t.Errorf("replace of a missing endpoint: %v; want ErrNotFound", err)
	}
	// A name another endpoint routes is refused.
	if _, err := s.Put(Endpoint{ID: "other", BaseURL: "http://h:2", Models: []string{"inkling"}}, false); err == nil ||
		!strings.Contains(err.Error(), `already goes to endpoint "rad"`) {
		t.Errorf("clashing name: %v", err)
	}

	// The store is read back from disk.
	s2 := Load(dir)
	got, err := s2.Get("rad")
	if err != nil || got.APIKey != "secret" || !slices.Equal(got.Models, []string{"inkling"}) {
		t.Fatalf("reloaded = %+v, %v", got, err)
	}
	if e, ok := s2.ForModel("inkling"); !ok || e.ID != "rad" {
		t.Errorf("ForModel(inkling) = %+v, %v", e, ok)
	}
	if _, ok := s2.ForModel("other"); ok {
		t.Error("ForModel found a name no endpoint routes")
	}

	// A disabled endpoint routes nothing.
	got.Disabled = true
	if _, err := s2.Put(got, true); err != nil {
		t.Fatal(err)
	}
	if _, ok := s2.ForModel("inkling"); ok {
		t.Error("a disabled endpoint still routes")
	}

	// Copies out of the store do not write into it.
	list := s2.List()
	list[0].Models[0] = "changed"
	if e, _ := s2.Get("rad"); e.Models[0] != "inkling" {
		t.Error("changing a listed endpoint changed the store")
	}

	if err := s2.Delete("rad"); err != nil {
		t.Fatal(err)
	}
	if err := s2.Delete("rad"); !errors.Is(err, ErrNotFound) {
		t.Errorf("second delete: %v", err)
	}
}

func TestProbe(t *testing.T) {
	var gotAuth string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotAuth = r.Header.Get("Authorization")
		if gotAuth != "Bearer k" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		fmt.Fprint(w, `{"data":[{"id":"inkling","state":"cold","max_model_len":65536,"capabilities":{"image":true}},{"id":"other"}]}`)
	}))
	defer srv.Close()

	st := Probe(context.Background(), srv.Client(), Endpoint{ID: "r", BaseURL: srv.URL, APIKey: "k"})
	if !st.Reachable() || gotAuth != "Bearer k" {
		t.Fatalf("probe: %+v, auth %q", st, gotAuth)
	}
	m := st.Models["inkling"]
	if m.State != "cold" || m.MaxModelLen != 65536 || !m.Capabilities.Image || len(st.Models) != 2 {
		t.Errorf("models = %+v", st.Models)
	}

	st = Probe(context.Background(), srv.Client(), Endpoint{ID: "r", BaseURL: srv.URL})
	if st.Reachable() || !strings.Contains(st.Err.Error(), "refused the API key") {
		t.Errorf("without the key: %+v", st)
	}

	// The prober keeps a result, and probes again once the key changes.
	var p Prober
	p.Client = srv.Client()
	ep := Endpoint{ID: "r", BaseURL: srv.URL, APIKey: "k"}
	if !p.Status(context.Background(), ep).Reachable() {
		t.Fatal("prober: not reachable")
	}
	srv.Close()
	if !p.Status(context.Background(), ep).Reachable() {
		t.Error("prober did not keep its last result")
	}
	ep.APIKey = "new"
	if p.Status(context.Background(), ep).Reachable() {
		t.Error("prober kept a result after the key changed")
	}
}

// A model listed with its state only (Radiance, while it is cold) keeps
// the context size and capabilities it was last listed with.
func TestProberKeepsDetailsOfColdModels(t *testing.T) {
	cold := false
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if cold {
			fmt.Fprint(w, `{"data":[{"id":"inkling","state":"cold"},{"id":"never","state":"cold"}]}`)
			return
		}
		fmt.Fprint(w, `{"data":[{"id":"inkling","state":"resident","max_model_len":65536,"capabilities":{"image":true}}]}`)
	}))
	defer srv.Close()
	p := Prober{Client: srv.Client()}
	ep := Endpoint{ID: "r", BaseURL: srv.URL}
	p.Status(context.Background(), ep)
	cold = true
	p.Forget("r") // so the next call probes again
	st := p.Status(context.Background(), ep)
	m := st.Models["inkling"]
	if m.State != "cold" || m.MaxModelLen != 65536 || !m.Capabilities.Image {
		t.Errorf("cold model = %+v", m)
	}
	if n := st.Models["never"]; n.MaxModelLen != 0 {
		t.Errorf("a model never listed in full got details: %+v", n)
	}
}

// Radiance 2.11 lists a cold model with its context but without its
// capabilities. That keeps the vision seen before; it does not turn it
// off. A listing with capabilities replaces them, false too.
func TestProberColdModelWithContextKeepsVision(t *testing.T) {
	answer := `{"data":[{"id":"muse","state":"resident","max_model_len":65536,"capabilities":{"image":true}}]}`
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, answer)
	}))
	defer srv.Close()
	path := filepath.Join(t.TempDir(), "endpoint-models.json")
	p := Prober{Client: srv.Client(), Path: path}
	ep := Endpoint{ID: "r", BaseURL: srv.URL}
	p.Status(context.Background(), ep)

	answer = `{"data":[{"id":"muse","state":"cold","max_model_len":131072}]}`
	p.Forget("r")
	m := p.Status(context.Background(), ep).Models["muse"]
	if m.MaxModelLen != 131072 || !m.Capabilities.Image {
		t.Errorf("cold with context: %+v; want the new context and vision kept", m)
	}
	if m := (&Prober{Client: srv.Client(), Path: path}).Status(context.Background(), ep).Models["muse"]; !m.Capabilities.Image {
		t.Errorf("after a restart: %+v; want vision kept", m)
	}

	answer = `{"data":[{"id":"muse","state":"parked","max_model_len":131072,"capabilities":{"image":false}}]}`
	p.Forget("r")
	if m := p.Status(context.Background(), ep).Models["muse"]; m.Capabilities.Image {
		t.Errorf("listed without vision: %+v", m)
	}
	answer = `{"data":[{"id":"muse","state":"cold","max_model_len":131072}]}`
	p.Forget("r")
	if m := p.Status(context.Background(), ep).Models["muse"]; m.Capabilities.Image {
		t.Errorf("cold after a listing without vision: %+v", m)
	}
}

func TestSameOrigin(t *testing.T) {
	for _, c := range []struct {
		a, b string
		want bool
	}{
		{"http://10.0.0.5:8000", "http://10.0.0.5:8000/api", true},
		{"https://API.example.com", "https://api.example.com/v1", true},
		{"http://10.0.0.5:8000", "http://10.0.0.5:8001", false},
		{"https://api.example.com", "http://api.example.com", false},
		{"http://10.0.0.5:8000", "http://10.0.0.6:8000", false},
		{"http://10.0.0.5:8000", "::bad", false},
	} {
		if got := SameOrigin(c.a, c.b); got != c.want {
			t.Errorf("SameOrigin(%q, %q) = %v, want %v", c.a, c.b, got, c.want)
		}
	}
}

// A probe that fails says why: another status with the start of the
// body, a body that is not JSON, or no answer at all. Entries without an
// ID are left out.
func TestProbeErrors(t *testing.T) {
	answer := ""
	status := http.StatusOK
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(status)
		fmt.Fprint(w, answer)
	}))
	defer srv.Close()
	probe := func() Status { return Probe(context.Background(), srv.Client(), Endpoint{ID: "r", BaseURL: srv.URL}) }

	status, answer = http.StatusBadGateway, "upstream down "+strings.Repeat("x", 400)
	st := probe()
	if st.Reachable() || !strings.Contains(st.Err.Error(), "HTTP 502 from /v1/models: upstream down") {
		t.Errorf("502: %v", st.Err)
	}
	if len(st.Err.Error()) > 350 {
		t.Errorf("the body is not cut short: %d bytes", len(st.Err.Error()))
	}

	status, answer = http.StatusOK, "<html>not json</html>"
	if st := probe(); st.Reachable() || !strings.Contains(st.Err.Error(), "reading /v1/models") {
		t.Errorf("bad JSON: %v", st.Err)
	}

	answer = `{"data":[{"id":""},{"id":"m"}]}`
	if st := probe(); !st.Reachable() || len(st.Models) != 1 || st.Models["m"].ID != "m" {
		t.Errorf("empty ID kept: %+v", st.Models)
	}

	srv.Close()
	if st := probe(); st.Reachable() || st.Err == nil {
		t.Errorf("closed server: %+v", st)
	}
}

// Last gives the latest result without probing. Forget drops it, but a
// model's details from an earlier listing stay, so a model that is now
// listed cold keeps its context size.
func TestProberLastAndForget(t *testing.T) {
	answer := `{"data":[{"id":"inkling","state":"resident","max_model_len":65536,"capabilities":{"image":true}}]}`
	hits := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits++
		fmt.Fprint(w, answer)
	}))
	defer srv.Close()
	p := Prober{Client: srv.Client()}
	ep := Endpoint{ID: "r", BaseURL: srv.URL}
	if _, ok := p.Last("r"); ok {
		t.Fatal("Last before any probe")
	}
	p.Status(context.Background(), ep)
	if st, ok := p.Last("r"); !ok || !st.Reachable() || hits != 1 {
		t.Errorf("Last after a probe: %+v %v, %d hits", st, ok, hits)
	}

	p.Forget("r")
	if _, ok := p.Last("r"); ok {
		t.Error("Forget kept the status")
	}
	answer = `{"data":[{"id":"inkling","state":"cold"}]}`
	st := p.Status(context.Background(), ep)
	m := st.Models["inkling"]
	if hits != 2 || m.State != "cold" || m.MaxModelLen != 65536 || !m.Capabilities.Image {
		t.Errorf("after Forget: %d hits, %+v; want a new probe with the remembered details", hits, m)
	}
}

func TestEndpointServes(t *testing.T) {
	e := Endpoint{ID: "r", Models: []string{"a", "b"}}
	if !e.Serves("a") || e.Serves("c") {
		t.Error("Serves on an enabled endpoint")
	}
	e.Disabled = true
	if e.Serves("a") {
		t.Error("a disabled endpoint serves")
	}
}

// ForgetModels drops the status. Of the models in contextOf it drops the
// remembered context only, so a changed model listed cold shows no
// context, not its old one, but keeps its vision. Of the models in allOf
// it drops everything. The others keep theirs.
func TestProberForgetModels(t *testing.T) {
	answer := `{"data":[{"id":"a","state":"resident","max_model_len":65536,"capabilities":{"image":true}},` +
		`{"id":"b","state":"resident","max_model_len":32768},` +
		`{"id":"c","state":"resident","max_model_len":8192,"capabilities":{"image":true}}]}`
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, answer)
	}))
	defer srv.Close()
	p := Prober{Client: srv.Client()}
	ep := Endpoint{ID: "r", BaseURL: srv.URL}
	p.Status(context.Background(), ep)

	p.ForgetModels("r", []string{"a"}, []string{"c"})
	if _, ok := p.Last("r"); ok {
		t.Error("ForgetModels kept the status")
	}
	answer = `{"data":[{"id":"a","state":"cold"},{"id":"b","state":"cold"},{"id":"c","state":"cold"}]}`
	st := p.Status(context.Background(), ep)
	if a := st.Models["a"]; a.MaxModelLen != 0 || !a.Capabilities.Image {
		t.Errorf("changed model: %+v; want no context and vision kept", a)
	}
	if b := st.Models["b"]; b.MaxModelLen != 32768 {
		t.Errorf("unchanged model lost its context: %+v", b)
	}
	if c := st.Models["c"]; c.MaxModelLen != 0 || c.Capabilities.Image {
		t.Errorf("replaced model kept details: %+v", c)
	}
}

// With Path set, the remembered details outlive the prober: a new one
// (a restart) lists a cold model with the vision and context it had when
// last loaded. The state is not saved. ForgetEndpoint drops them all.
func TestProberSavesDetails(t *testing.T) {
	answer := `{"data":[{"id":"muse","state":"resident","max_model_len":65536,"capabilities":{"image":true}}]}`
	hits := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits++
		fmt.Fprint(w, answer)
	}))
	defer srv.Close()
	path := filepath.Join(t.TempDir(), "cache", "endpoint-models.json")
	ep := Endpoint{ID: "radiance:n", BaseURL: srv.URL}

	first := Prober{Client: srv.Client(), Path: path}
	first.Status(context.Background(), ep)
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(data), "resident") {
		t.Errorf("the saved file holds the state: %s", data)
	}
	info, _ := os.Stat(path)

	// The same details again do not write the file again.
	first.Forget("radiance:n")
	first.Status(context.Background(), ep)
	if again, _ := os.Stat(path); !again.ModTime().Equal(info.ModTime()) || hits != 2 {
		t.Errorf("unchanged details written again (%d hits)", hits)
	}

	answer = `{"data":[{"id":"muse","state":"cold"}]}`
	second := Prober{Client: srv.Client(), Path: path}
	m := second.Status(context.Background(), ep).Models["muse"]
	if m.State != "cold" || m.MaxModelLen != 65536 || !m.Capabilities.Image {
		t.Errorf("after a restart: %+v; want the saved details", m)
	}

	second.ForgetEndpoint("radiance:n")
	third := Prober{Client: srv.Client(), Path: path}
	if m := third.Status(context.Background(), ep).Models["muse"]; m.Capabilities.Image || m.MaxModelLen != 0 {
		t.Errorf("after ForgetEndpoint: %+v", m)
	}
}

// A file that is not JSON gives no details and does not stop the prober.
func TestProberBadFile(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, `{"data":[{"id":"m","state":"resident","max_model_len":4096}]}`)
	}))
	defer srv.Close()
	path := filepath.Join(t.TempDir(), "endpoint-models.json")
	if err := os.WriteFile(path, []byte("not json"), 0o644); err != nil {
		t.Fatal(err)
	}
	p := Prober{Client: srv.Client(), Path: path}
	if m := p.Status(context.Background(), Endpoint{ID: "r", BaseURL: srv.URL}).Models["m"]; m.MaxModelLen != 4096 {
		t.Errorf("model = %+v", m)
	}
	data, _ := os.ReadFile(path)
	if !strings.Contains(string(data), `"max_model_len": 4096`) {
		t.Errorf("file not rewritten: %s", data)
	}
}

// Radiance lists a model's thinking mode and the reasoning_effort levels
// its template takes. A cold listing without capabilities keeps them, also
// after a restart; a later listing replaces them.
func TestProberKeepsReasoningOfColdModels(t *testing.T) {
	answer := `{"data":[{"id":"nemo","state":"resident","max_model_len":262144,` +
		`"capabilities":{"image":true,"reasoning":true,"reasoning_efforts":["none","minimal","low","high","max"]}}]}`
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, answer)
	}))
	defer srv.Close()
	path := filepath.Join(t.TempDir(), "endpoint-models.json")
	p := Prober{Client: srv.Client(), Path: path}
	ep := Endpoint{ID: "r", BaseURL: srv.URL}
	want := []string{"none", "minimal", "low", "high", "max"}
	if m := p.Status(context.Background(), ep).Models["nemo"]; !m.Capabilities.Reasoning || !slices.Equal(m.Capabilities.ReasoningEfforts, want) {
		t.Fatalf("listed: %+v", m.Capabilities)
	}

	answer = `{"data":[{"id":"nemo","state":"cold","max_model_len":262144}]}`
	p.Forget("r")
	if m := p.Status(context.Background(), ep).Models["nemo"]; !m.Capabilities.ReasoningKnown || !m.Capabilities.Reasoning || !slices.Equal(m.Capabilities.ReasoningEfforts, want) {
		t.Errorf("cold: %+v; want the reasoning kept", m.Capabilities)
	}
	if m := (&Prober{Client: srv.Client(), Path: path}).Status(context.Background(), ep).Models["nemo"]; !m.Capabilities.Reasoning || !slices.Equal(m.Capabilities.ReasoningEfforts, want) {
		t.Errorf("after a restart: %+v; want the reasoning kept", m.Capabilities)
	}

	answer = `{"data":[{"id":"nemo","state":"parked","max_model_len":262144,"capabilities":{"image":true,"reasoning":false,"reasoning_efforts":null}}]}`
	p.Forget("r")
	if m := p.Status(context.Background(), ep).Models["nemo"]; m.Capabilities.Reasoning || m.Capabilities.ReasoningEfforts != nil {
		t.Errorf("listed without reasoning: %+v", m.Capabilities)
	}
	answer = `{"data":[{"id":"nemo","state":"cold","max_model_len":262144}]}`
	p.Forget("r")
	if m := p.Status(context.Background(), ep).Models["nemo"]; m.Capabilities.Reasoning || len(m.Capabilities.ReasoningEfforts) != 0 {
		t.Errorf("cold after a listing without reasoning: %+v", m.Capabilities)
	}
}

// Radiance says that a model embeds and does not chat. A cold listing
// without capabilities keeps that, also after a restart. A later listing
// replaces all of it: a model that was a reranker is not one any more. A
// model of which nothing is known can chat.
func TestProberKeepsEmbeddingOfColdModels(t *testing.T) {
	const cold = `{"data":[{"id":"embed","state":"cold","max_model_len":8192},{"id":"never","state":"cold"}]}`
	answer := ""
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, answer)
	}))
	defer srv.Close()
	path := filepath.Join(t.TempDir(), "endpoint-models.json")
	p := &Prober{Client: srv.Client(), Path: path}
	ep := Endpoint{ID: "r", BaseURL: srv.URL}

	for _, c := range []struct {
		name, caps              string
		chat, embedding, rerank bool
	}{
		{"reranker", `{"chat":false,"embedding":false,"rerank":true}`, false, false, true},
		{"embedding model", `{"chat":false,"embedding":true,"image":true}`, false, true, false},
		{"chat model", `{"chat":true,"embedding":false}`, true, false, false},
		{"image model", `{"chat":false,"embedding":false,"image_generation":true}`, false, false, false},
	} {
		check := func(when string, m RemoteModel) {
			t.Helper()
			got := m.Capabilities
			if !got.ChatKnown || got.CanChat() != c.chat || got.Embedding != c.embedding || got.Rerank != c.rerank {
				t.Errorf("%s, %s: %+v", c.name, when, got)
			}
		}
		answer = `{"data":[{"id":"embed","state":"resident","max_model_len":8192,"capabilities":` + c.caps + `}]}`
		p.Forget("r")
		check("loaded", p.Status(context.Background(), ep).Models["embed"])

		answer = cold
		p.Forget("r")
		st := p.Status(context.Background(), ep)
		check("cold", st.Models["embed"])
		if n := st.Models["never"].Capabilities; n.ChatKnown || !n.CanChat() {
			t.Errorf("a model never listed in full: %+v", n)
		}
		restarted := &Prober{Client: srv.Client(), Path: path}
		check("after a restart", restarted.Status(context.Background(), ep).Models["embed"])
		check("not asked", p.Remembered("r", "embed"))
	}
}
