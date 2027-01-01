package endpoints

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// basaltAnswer is a /v1/models answer recorded from Basalt 0.11.0 with
// Qwen4-35B-A3B loaded.
func basaltAnswer(t *testing.T) string {
	t.Helper()
	data, err := os.ReadFile(filepath.Join("testdata", "basalt-models.json"))
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func decodeRow(t *testing.T, row string) RemoteModel {
	t.Helper()
	var m RemoteModel
	if err := json.Unmarshal([]byte(row), &m); err != nil {
		t.Fatalf("%s: %v", row, err)
	}
	return m
}

func TestProbeBasalt(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte(basaltAnswer(t)))
	}))
	defer srv.Close()
	st := Probe(context.Background(), srv.Client(), Endpoint{ID: "b", BaseURL: srv.URL})
	if !st.Reachable() || len(st.Models) != 1 {
		t.Fatalf("probe: %+v", st)
	}
	m := st.Models["qwen4-35b-a3b"]
	c := m.Capabilities
	if m.OwnedBy != "basalt" || m.State != "loaded" || m.MaxModelLen != 131072 {
		t.Errorf("model = %+v", m)
	}
	if !c.ImageKnown || !c.Image {
		t.Errorf("vision = %+v", c)
	}
	// Basalt lists the highest level first; toolchest wants "none" first.
	if want := []string{"none", "low", "high", "xhigh"}; !c.ReasoningKnown || !c.Reasoning ||
		!slices.Equal(c.ReasoningEfforts, want) || c.DefaultEffort != "high" {
		t.Errorf("reasoning = %+v; want %v, high by default", c, want)
	}
}

func TestRemoteModelState(t *testing.T) {
	for row, want := range map[string]string{
		`{"id":"m","status":{"value":"unloaded"}}`:                      "unloaded",
		`{"id":"m","status":{"value":"loading"},"asleep":false}`:        "loading",
		`{"id":"m","status":{"value":"starting"}}`:                      "starting",
		`{"id":"m","status":{"value":"failed","error":"no such file"}}`: "failed",
		`{"id":"m","status":{"value":"loaded"},"asleep":true}`:          "asleep",
		`{"id":"m","status":{"value":"unloaded"},"asleep":true}`:        "unloaded",
		`{"id":"m","state":"parked","status":{"value":"loaded"}}`:       "parked",
		`{"id":"m","state":"resident","asleep":true}`:                   "resident",
		`{"id":"m","status":"ok"}`:                                      "",
		`{"id":"m","status":200}`:                                       "",
		`{"id":"m","status":null}`:                                      "",
		`{"id":"m","status":{"value":7}}`:                               "",
		`{"id":"m","object":"model","created":1,"owned_by":"some-org"}`: "",
	} {
		if got := decodeRow(t, row).State; got != want {
			t.Errorf("%s: state %q, want %q", row, got, want)
		}
	}
}

func TestRemoteModelContext(t *testing.T) {
	for row, want := range map[string]int{
		`{"id":"m","context_length":8192}`:                         8192,
		`{"id":"m","context_length":8192,"meta":{"n_ctx":4096}}`:   8192,
		`{"id":"m","meta":{"n_ctx":4096}}`:                         4096,
		`{"id":"m","max_model_len":65536,"context_length":262144}`: 65536,
		`{"id":"m","context_length":"8192"}`:                       0,
		`{"id":"m","meta":["x"]}`:                                  0,
		`{"id":"m","meta":{"n_ctx_train":32768}}`:                  0,
	} {
		if got := decodeRow(t, row).MaxModelLen; got != want {
			t.Errorf("%s: context %d, want %d", row, got, want)
		}
	}
}

func TestRemoteModelCapabilities(t *testing.T) {
	const efforts = `"reasoning":{"supported_efforts":["high","none"],"default_effort":"none"}`
	for _, c := range []struct {
		name, row string
		want      RemoteCapabilities
	}{
		{"text only", `{"id":"m","architecture":{"input_modalities":["text"]},` + efforts + `}`,
			RemoteCapabilities{ImageKnown: true, Reasoning: true, ReasoningKnown: true, ReasoningEfforts: []string{"none", "high"}, DefaultEffort: "none"}},
		// Basalt lists this for a model without levels, thinking or not.
		{"no levels", `{"id":"m","architecture":{"input_modalities":["text","image"]},"reasoning":{"supported_efforts":["none"],"default_effort":null}}`,
			RemoteCapabilities{Image: true, ImageKnown: true}},
		{"modalities only", `{"id":"m","architecture":{"input_modalities":["text","image"]}}`,
			RemoteCapabilities{Image: true, ImageKnown: true}},
		// A capabilities object is complete: the other names add nothing.
		{"capabilities win", `{"id":"m","capabilities":{"image":false},"architecture":{"input_modalities":["image"]},` + efforts + `}`,
			RemoteCapabilities{ImageKnown: true, ReasoningKnown: true}},
		{"null capabilities", `{"id":"m","capabilities":null,"architecture":{"input_modalities":["image"]}}`,
			RemoteCapabilities{Image: true, ImageKnown: true}},
		{"other types", `{"id":"m","architecture":"qwen4","reasoning":true}`, RemoteCapabilities{}},
		// Radiance 2.14: a chat model, an embedding model, a reranker, and a
		// model that takes none of the three (image generation).
		{"chat", `{"id":"m","capabilities":{"chat":true,"reasoning":true,"embedding":false,"image":false,"decision":null}}`,
			RemoteCapabilities{ImageKnown: true, ReasoningKnown: true, Reasoning: true, ChatKnown: true, Chat: true}},
		{"embedding", `{"id":"m","capabilities":{"chat":false,"tools":false,"reasoning":false,"embedding":true,"image":true,"decision":null}}`,
			RemoteCapabilities{ImageKnown: true, ReasoningKnown: true, Image: true, ChatKnown: true, Embedding: true}},
		{"rerank", `{"id":"m","capabilities":{"chat":false,"embedding":false,"rerank":true}}`,
			RemoteCapabilities{ImageKnown: true, ReasoningKnown: true, ChatKnown: true, Rerank: true}},
		{"image generation", `{"id":"m","capabilities":{"chat":false,"embedding":false,"image_generation":true}}`,
			RemoteCapabilities{ImageKnown: true, ReasoningKnown: true, ChatKnown: true}},
		// Only what the model's config says, before its first load.
		{"embedding without chat", `{"id":"m","capabilities":{"embedding":true}}`,
			RemoteCapabilities{ImageKnown: true, ReasoningKnown: true, ChatKnown: true, Embedding: true}},
		{"no embedding, chat not said", `{"id":"m","capabilities":{"embedding":false}}`,
			RemoteCapabilities{ImageKnown: true, ReasoningKnown: true}},
		// Another server's use of the same names says nothing.
		{"not booleans", `{"id":"m","capabilities":{"chat":{"supported":false},"embedding":"no","rerank":1}}`,
			RemoteCapabilities{ImageKnown: true, ReasoningKnown: true}},
		{"plain OpenAI row", `{"id":"m","object":"model","created":1,"owned_by":"some-org"}`, RemoteCapabilities{}},
	} {
		got := decodeRow(t, c.row).Capabilities
		if got.Image != c.want.Image || got.ImageKnown != c.want.ImageKnown || got.Reasoning != c.want.Reasoning ||
			got.ReasoningKnown != c.want.ReasoningKnown || got.DefaultEffort != c.want.DefaultEffort ||
			got.Chat != c.want.Chat || got.ChatKnown != c.want.ChatKnown || got.Embedding != c.want.Embedding || got.Rerank != c.want.Rerank ||
			!slices.Equal(got.ReasoningEfforts, c.want.ReasoningEfforts) {
			t.Errorf("%s: %+v, want %+v", c.name, got, c.want)
		}
	}
}

// Right after its start, Basalt lists a model from its config alone: the
// state and the context. The rest then comes from the last full listing,
// also after a restart of toolchest.
func TestProberKeepsDetailsOfUncheckedBasaltModels(t *testing.T) {
	answer := strings.ReplaceAll(basaltAnswer(t), `"default_effort": "high"`, `"default_effort": "none"`)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte(answer))
	}))
	defer srv.Close()
	path := filepath.Join(t.TempDir(), "endpoint-models.json")
	p := &Prober{Client: srv.Client(), Path: path}
	ep := Endpoint{ID: "b", BaseURL: srv.URL}
	p.Status(context.Background(), ep)

	answer = `{"data":[{"id":"qwen4-35b-a3b","owned_by":"basalt","status":{"value":"starting"},"meta":{"n_ctx":65536},"context_length":65536}]}`
	p.Forget("b")
	for name, prober := range map[string]*Prober{"same prober": p, "after a restart": {Client: srv.Client(), Path: path}} {
		m := prober.Status(context.Background(), ep).Models["qwen4-35b-a3b"]
		c := m.Capabilities
		if m.State != "starting" || m.MaxModelLen != 65536 || !c.Image || !c.Reasoning || !c.ReasoningKnown ||
			c.DefaultEffort != "none" || !slices.Equal(c.ReasoningEfforts, []string{"none", "low", "high", "xhigh"}) {
			t.Errorf("%s: %+v", name, m)
		}
	}

	// The same without a request, for a server that does not run.
	srv.Close()
	m := p.Remembered("b", "qwen4-35b-a3b")
	if m.ID != "qwen4-35b-a3b" || m.State != "" || m.MaxModelLen != 65536 || !m.Capabilities.Image || m.Capabilities.DefaultEffort != "none" {
		t.Errorf("remembered %+v", m)
	}
	if m := p.Remembered("b", "other"); m.ID != "other" || m.MaxModelLen != 0 || m.Capabilities.ReasoningKnown {
		t.Errorf("a model that was never listed: %+v", m)
	}
}

// strataAnswer is the answer of Strata 0.2.44, after its code: its one model
// under Strata's own name, an alias, and an image model without a context.
const strataAnswer = `{"object":"list","data":[
	{"id":"an-image-model","object":"model","owned_by":"strata","architecture":{"output_modalities":["image"]}},
	{"id":"qwen4-35b-a3b","object":"model","created":1,"owned_by":"strata","status":{"value":"loaded"},
	 "max_model_len":65536,"context_length":65536,"max_context_length":65536,"limit":{"context":65536,"output":65472},
	 "meta":{"n_ctx":65536,"llamaswap":{"max_output_tokens":65472}},
	 "architecture":{"input_modalities":["text","image"],"output_modalities":["text"]}},
	{"id":"strata","object":"model","owned_by":"strata","alias_of":"qwen4-35b-a3b","max_model_len":65536,"context_length":65536}]}`

// A Strata server has one model, and lists it under a name of its own.
func TestStrataOnlyModel(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte(strataAnswer))
	}))
	defer srv.Close()
	path := filepath.Join(t.TempDir(), "endpoint-models.json")
	p := &Prober{Client: srv.Client(), Path: path}
	st := p.Status(context.Background(), Endpoint{ID: "s", BaseURL: srv.URL})
	m, ok := st.OnlyModel()
	if !ok || m.ID != "qwen4-35b-a3b" || m.State != "loaded" || m.MaxModelLen != 65536 || !m.Capabilities.ImageKnown || !m.Capabilities.Image {
		t.Errorf("model %+v, %v", m, ok)
	}
	if _, ok := (Status{}).OnlyModel(); ok {
		t.Error("a server that does not answer has a model")
	}
	for name, prober := range map[string]*Prober{"same prober": p, "after a restart": {Client: srv.Client(), Path: path}} {
		if m := prober.RememberedOnly("s"); m.MaxModelLen != 65536 || !m.Capabilities.Image || m.State != "" {
			t.Errorf("%s: remembered %+v", name, m)
		}
		if m := prober.RememberedOnly("other"); m.MaxModelLen != 0 || m.Capabilities.ImageKnown {
			t.Errorf("%s: a server that was never asked: %+v", name, m)
		}
	}
}
