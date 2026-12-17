package routerclient

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
	"unicode/utf8"
)

// The router wraps the list in {"data": [...]}, as server-models.cpp does.
// A bare-array decoder silently read this as "nothing loaded".
func TestListDecodesRouterEnvelope(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		io.WriteString(w, `{"data":[
			{"id":"a","status":{"value":"loaded"}},
			{"id":"b","status":{"value":"unloaded"}},
			{"id":"c","status":{"value":"loading"}}
		],"object":"list"}`)
	}))
	defer srv.Close()

	list, err := List(context.Background(), srv.URL)
	if err != nil {
		t.Fatalf("List: %v", err)
	}
	var loaded []string
	for _, m := range list {
		if m.IsLoaded() {
			loaded = append(loaded, m.ID)
		}
	}
	if len(list) != 3 || len(loaded) != 2 || loaded[0] != "a" || loaded[1] != "c" {
		t.Fatalf("got list %+v, loaded %v; want 3 models with a and c loaded", list, loaded)
	}
}

func TestLoadTreatsAlreadyRunningAsSuccess(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, `{"error":{"message":"model is already running"}}`, http.StatusBadRequest)
	}))
	defer srv.Close()

	if err := Load(context.Background(), srv.URL, "m"); err != nil {
		t.Fatalf("Load: %v, want nil for an already running model", err)
	}
}

func TestLoadAndUnloadReportOtherFailures(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "model not found", http.StatusBadRequest)
	}))
	defer srv.Close()

	if err := Load(context.Background(), srv.URL, "m"); err == nil {
		t.Fatal("Load: got nil, want an error")
	}
	if err := Unload(context.Background(), srv.URL, "m"); err == nil {
		t.Fatal("Unload: got nil, want an error")
	}
}

// Error messages are logged and shown in the UI, so a large error page is
// cut, on a character boundary, with a note of how much was left out.
func TestErrorSnippet(t *testing.T) {
	if got := ErrorSnippet([]byte("short")); got != "short" {
		t.Errorf("short body changed: %q", got)
	}
	long := []byte(strings.Repeat("a", maxErrorBody-1) + "é" + strings.Repeat("b", 100))
	got := ErrorSnippet(long)
	if !utf8.ValidString(got) {
		t.Errorf("snippet split a character: %q", got[len(got)-30:])
	}
	if !strings.HasSuffix(got, "… (102 more bytes)") {
		t.Errorf("snippet ends %q", got[len(got)-30:])
	}
}

// Slots are listed by model, and a save sends the model and file name to
// the slot's action URL.
func TestSlotCalls(t *testing.T) {
	var got []string
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		got = append(got, r.Method+" "+r.URL.String()+" "+string(body))
		if r.Method == http.MethodGet {
			io.WriteString(w, `[{"id":0,"n_ctx":8192,"is_processing":false,"n_prompt_tokens":26633},{"id":1,"n_ctx":8192,"is_processing":false}]`)
			return
		}
		io.WriteString(w, `{"id_slot":0,"filename":"a.bin","n_saved":26633,"n_written":609154572,"timings":{"save_ms":472.9}}`)
	}))
	defer ts.Close()

	slots, err := Slots(context.Background(), ts.URL, "qwen 3.6")
	if err != nil || len(slots) != 2 || slots[0].PromptTokens != 26633 || slots[1].PromptTokens != 0 {
		t.Fatalf("slots = %+v, %v", slots, err)
	}
	res, err := SaveSlot(context.Background(), ts.URL, "qwen 3.6", 0, "a.bin")
	if err != nil || res.Tokens != 26633 || res.Bytes != 609154572 {
		t.Fatalf("save = %+v, %v", res, err)
	}
	want := []string{"GET /slots?model=qwen+3.6 ", `POST /slots/0?action=save {"filename":"a.bin","model":"qwen 3.6"}`}
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Errorf("requests\n%s\nwant\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
}

// Unload asks the router to answer once the process has exited
// (?wait=1, llama.cpp b13188). A router that takes longer than
// UnloadWait still has the request, so that is not an error; a caller
// that gives up is.
func TestUnloadWaitsForExit(t *testing.T) {
	release := make(chan struct{})
	queries := make(chan string, 2)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		queries <- r.URL.RawQuery
		if r.URL.Path != "/models/unload" {
			t.Errorf("path %s", r.URL.Path)
		}
		select {
		case <-release:
		case <-r.Context().Done():
		}
		io.WriteString(w, `{"success":true}`)
	}))
	defer srv.Close()
	defer close(release)

	old := UnloadWait
	UnloadWait = 50 * time.Millisecond
	defer func() { UnloadWait = old }()

	if err := Unload(context.Background(), srv.URL, "m"); err != nil {
		t.Errorf("router still waiting after UnloadWait: err = %v, want nil", err)
	}
	if q := <-queries; q != "wait=1" {
		t.Errorf("query = %q, want wait=1", q)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Millisecond)
	defer cancel()
	if err := Unload(ctx, srv.URL, "m"); err == nil {
		t.Error("a caller's own deadline was not reported")
	}
}
