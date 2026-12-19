package api

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/tmac1973/llama-toolchest/internal/builder"
	"github.com/tmac1973/llama-toolchest/internal/enginenotes"
	"github.com/tmac1973/llama-toolchest/internal/generation"
)

// audioCppServer is instanceServer with a complete Stable Audio 3 set and
// a Vulkan build of each of stable-diffusion.cpp and audio.cpp.
func audioCppServer(t *testing.T) *Server {
	t.Helper()
	s := instanceServer(t)
	e, _ := generation.LookupCatalog("stable-audio-3-small-sfx")
	set := generation.ModelSet{ID: e.ID, Name: e.Name, Kind: e.Kind, CatalogID: e.ID, Complete: true}
	for _, c := range e.Components {
		c.Path = filepath.Join("/models/gen-models", filepath.FromSlash(c.File))
		set.Components = append(set.Components, c)
	}
	if err := s.gen.AddModelSet(set); err != nil {
		t.Fatal(err)
	}
	dir := s.cfg.DataDir
	records := `[{"id":"sd-master-1-abc-vulkan","project":"stable-diffusion.cpp","profile":"vulkan","git_ref":"master-1-abc","git_sha":"0123456789abcdef0123456789abcdef01234567","status":"success","binary_path":"/nonexistent/sd-server","commit_count":1},` +
		`{"id":"audiocpp-v0.9.8-vulkan","project":"audio.cpp","profile":"vulkan","git_ref":"v0.9.8","git_sha":"423d43fc58b0ba993bbf23348b1bf2176c6f9c26","status":"success","binary_path":"/nonexistent/audiocpp_server","commit_count":1}]`
	if err := os.WriteFile(filepath.Join(dir, "config", "builds.json"), []byte(records), 0o644); err != nil {
		t.Fatal(err)
	}
	s.builder = builder.NewBuilder(dir)
	return s
}

// An audio.cpp instance saves with an audio.cpp build only, gets no
// reservation, and cannot start until Phase 03.
func TestAudioCppCreateInstance(t *testing.T) {
	s := audioCppServer(t)
	if got := s.genBuildsFor(generation.KindAudioCpp); len(got) != 1 || got[0].ID != "audiocpp-v0.9.8-vulkan" {
		t.Fatalf("audio.cpp builds = %+v", got)
	}
	data := s.genFormChoicesFor(s.genFormChoices(s.gen), mustSet(t, s, "stable-audio-3-small-sfx"))
	if len(data.Builds) != 1 || len(data.Builds[generation.KindAudioCpp]) != 1 || len(data.Missing) != 0 {
		t.Errorf("form for the set: builds %+v, missing %v", data.Builds, data.Missing)
	}

	rec := httptest.NewRecorder()
	s.handleGenCreateInstance(rec, instanceReq("POST", "/", "", "", url.Values{
		"model_set": {"stable-audio-3-small-sfx"}, "gpu": {"0"}, "build": {"sd-master-1-abc-vulkan"}}))
	if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), "not a successful audio.cpp build") {
		t.Errorf("sd build: %d %s", rec.Code, rec.Body.String())
	}

	rec = httptest.NewRecorder()
	s.handleGenCreateInstance(rec, instanceReq("POST", "/", "", "", url.Values{
		"model_set": {"stable-audio-3-small-sfx"}, "gpu": {"0"}, "build": {"audiocpp-v0.9.8-vulkan"}}))
	if rec.Code != http.StatusOK {
		t.Fatalf("create: %d %s", rec.Code, rec.Body.String())
	}
	inst, err := s.gen.Instance("stable-audio-3-small-sfx")
	if err != nil {
		t.Fatal(err)
	}
	if inst.BuildID != "audiocpp-v0.9.8-vulkan" || inst.ReservedMiB != 0 || inst.Image != "" {
		t.Errorf("instance = %+v", inst)
	}
	// The row has no web UI link or note: audiocpp_server runs without one.
	if strings.Contains(rec.Body.String(), "No web UI") {
		t.Errorf("the row offers a web UI:\n%s", rec.Body.String())
	}
	// Like ace, it waits for Measure before it can start.
	if err := s.startGenInstance(inst.ID); err == nil || !strings.Contains(err.Error(), "press Measure") {
		t.Errorf("start = %v", err)
	}
}

// fakeAudioCpp answers /v1/tasks/run with handle, and records each body.
func fakeAudioCpp(t *testing.T, handle func(w http.ResponseWriter, body map[string]any)) (*httptest.Server, *[]map[string]any) {
	t.Helper()
	var bodies []map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/tasks/run" || r.Method != "POST" {
			http.NotFound(w, r)
			return
		}
		var body map[string]any
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Error(err)
		}
		bodies = append(bodies, body)
		handle(w, body)
	}))
	t.Cleanup(srv.Close)
	return srv, &bodies
}

func TestRunAudioCppTake(t *testing.T) {
	sa3, _ := generation.LookupCatalog("stable-audio-3-small-sfx")
	wav := []byte("RIFF....WAVEfmt ")
	srv, bodies := fakeAudioCpp(t, func(w http.ResponseWriter, body map[string]any) {
		if body["request"].(map[string]any)["text"] == "bad" {
			w.WriteHeader(http.StatusBadRequest)
			w.Write([]byte(`{"error":{"message":"duration_sec must be positive","type":"invalid_request"}}`))
			return
		}
		json.NewEncoder(w).Encode(map[string]string{"audio": base64.StdEncoding.EncodeToString(wav)})
	})
	got, err := runAudioCppTake(context.Background(), srv.URL, sa3.ID, *sa3.AudioCpp, audioCppTake{Text: "sword hit", Seconds: 1.5, Seed: 7})
	if err != nil || string(got) != string(wav) {
		t.Fatalf("take = %q, %v", got, err)
	}
	// Stable Audio 3 is asked for whole seconds; options are strings.
	want := map[string]any{"model": sa3.ID, "request": map[string]any{"text": "sword hit",
		"options": map[string]any{"duration_sec": "2", "seed": "7"}}}
	if !reflect.DeepEqual((*bodies)[0], want) {
		t.Errorf("body = %v", (*bodies)[0])
	}
	if _, err := runAudioCppTake(context.Background(), srv.URL, sa3.ID, *sa3.AudioCpp, audioCppTake{Text: "bad", Seconds: 1}); err == nil ||
		err.Error() != "audiocpp_server: duration_sec must be positive" {
		t.Errorf("error answer: %v", err)
	}
}

// A cancelled take returns the context's error without waiting for the
// server.
func TestRunAudioCppTakeCancel(t *testing.T) {
	release := make(chan struct{})
	srv, _ := fakeAudioCpp(t, func(w http.ResponseWriter, _ map[string]any) { <-release })
	defer close(release)
	ctx, cancel := context.WithCancel(context.Background())
	go func() { time.Sleep(50 * time.Millisecond); cancel() }()
	_, err := runAudioCppTake(ctx, srv.URL, "x", generation.AudioCppModel{}, audioCppTake{Text: "t", Seconds: 1})
	if !errors.Is(err, context.Canceled) {
		t.Errorf("err = %v", err)
	}
}

// Measure makes one take of the model's longest length.
func TestAudioCppMeasureTake(t *testing.T) {
	s := audioCppServer(t)
	srv, bodies := fakeAudioCpp(t, func(w http.ResponseWriter, _ map[string]any) {
		w.Write([]byte(`{"audio":"UklGRg=="}`))
	})
	port, _ := strconv.Atoi(srv.URL[strings.LastIndex(srv.URL, ":")+1:])
	inst := generation.Instance{ID: "sfx", ModelSetID: "stable-audio-3-small-sfx", Port: port}
	if err := s.runMeasureGeneration(context.Background(), inst, mustSet(t, s, "stable-audio-3-small-sfx"), generation.VideoSize{}, 0); err != nil {
		t.Fatal(err)
	}
	opts := (*bodies)[0]["request"].(map[string]any)["options"].(map[string]any)
	if len(*bodies) != 1 || opts["duration_sec"] != "30" || opts["seed"] != "0" {
		t.Errorf("measure bodies = %v", *bodies)
	}
	if got := measureTimeout(generation.KindAudioCpp, 0); got != 10*time.Minute {
		t.Errorf("timeout = %v", got)
	}
}

// The custom set form cannot make an audio.cpp set, and does not offer one.
func TestAudioCppCustomSetRefused(t *testing.T) {
	s := audioCppServer(t)
	rec := httptest.NewRecorder()
	s.handleGenCreateSet(rec, htmxReq("POST", "/", url.Values{"name": {"My sounds"}, "kind": {"audiocpp"}}))
	if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), "only from the catalog") {
		t.Errorf("custom audio.cpp set: %d %s", rec.Code, rec.Body.String())
	}
	if body := setFormFields(t, s, "kind=audiocpp"); strings.Contains(body, `name="slot_model"`) {
		t.Errorf("the form offers an audio.cpp set:\n%s", body)
	}
}

func TestAudioCppKindLabels(t *testing.T) {
	if genKindLabel(generation.KindAudioCpp) != "sound" || genKindText(generation.KindAudioCpp) != "sound" {
		t.Error("kind label")
	}
	if genNotesSource(generation.KindAudioCpp) != enginenotes.SourceAudioCpp || !enginenotes.IsGeneration(enginenotes.SourceAudioCpp) {
		t.Error("engine notes source")
	}
	tags := catalogTags(generation.KindAudioCpp, nil)
	if len(tags) != 1 || tags[0].Label != "text" {
		t.Errorf("catalog tags = %+v", tags)
	}
	for id, want := range map[string][]string{
		"moss-soundeffect-v2":      {"48 kHz mono", "slow"},
		"stable-audio-3-small-sfx": {"44.1 kHz stereo", "fast"},
	} {
		e, _ := generation.LookupCatalog(id)
		var got []string
		for _, tag := range audioCppTags(e.AudioCpp) {
			got = append(got, tag.Label)
		}
		if strings.Join(got, ",") != strings.Join(want, ",") {
			t.Errorf("%s tags = %v", id, got)
		}
	}
	if audioCppTags(nil) != nil {
		t.Error("tags for a set that is not audio.cpp")
	}
}

// Sound instances stay out of /v1/models until /v1/sound/jobs exists.
func TestAudioCppNotInV1Models(t *testing.T) {
	s := audioCppServer(t)
	inst := generation.Instance{ID: "sfx", Name: "sfx", ModelSetID: "stable-audio-3-small-sfx", BuildID: "audiocpp-v0.9.8-vulkan",
		Enabled: true, ReservedMiB: 2048, Port: 8090}
	if err := s.gen.AddInstance(inst); err != nil {
		t.Fatal(err)
	}
	for _, m := range s.genV1Models() {
		if m["id"] == "sfx" {
			t.Errorf("listed: %+v", m)
		}
	}
}
