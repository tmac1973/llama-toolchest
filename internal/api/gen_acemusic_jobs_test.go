package api

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/tmac1973/llama-toolchest/internal/generation"
	"github.com/tmac1973/llama-toolchest/internal/process"
	"github.com/tmac1973/llama-toolchest/internal/testutil"
)

// fakeAceMusic is a stand-in ACE Music service with the session API:
// POST /api/sessions starts a song, its events end in mode ("complete",
// "failed", or "hold" until it is stopped), and the library deletes it.
type fakeAceMusic struct {
	srv     *httptest.Server
	mu      sync.Mutex
	mode    string
	status  string
	bodies  []map[string]any
	stops   int
	deleted []string
}

const fakeSongID = "71e7e6b03f0445e683e8959004475084"

// fakeScore is the ABC score of every fake song.
const fakeScore = "X:1\nM:4/4\nL:1/8\nK:C\nCDEF GABc|"

func newFakeAceMusic(t *testing.T, mode string) *fakeAceMusic {
	t.Helper()
	f := &fakeAceMusic{mode: mode}
	f.srv = httptest.NewServer(http.HandlerFunc(f.serve))
	t.Cleanup(f.srv.Close)
	old := aceMusicPoll
	aceMusicPoll = 10 * time.Millisecond
	t.Cleanup(func() { aceMusicPoll = old })
	return f
}

func (f *fakeAceMusic) serve(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	song := "/api/sessions/" + fakeSongID
	switch {
	case r.URL.Path == "/api/info":
		w.Write([]byte(`{"readiness":"ready"}`))
	case r.Method == "POST" && r.URL.Path == "/api/sessions":
		var body map[string]any
		json.NewDecoder(r.Body).Decode(&body)
		f.bodies = append(f.bodies, body)
		f.status = "running"
		fmt.Fprintf(w, `{"id":%q,"status":"running"}`, fakeSongID)
	case r.URL.Path == song+"/events":
		events := []string{
			`{"seq":1,"event":"status","status":"running","seed":42}`,
			`{"seq":2,"event":"metadata","metadata":{"bpm":118,"keyscale":"A major","timesignature":4,"duration":30,"language":"en","caption":"bright folk"}}`,
			`{"seq":3,"event":"lm_progress","stage":"music","tokens":100}`,
		}
		switch {
		case f.status == "stopped":
		case f.mode == "complete":
			f.status = "complete"
			events = append(events, `{"seq":4,"event":"status","status":"complete","samples":1440000}`)
		case f.mode == "failed":
			f.status = "failed"
			events = append(events, `{"seq":4,"event":"error","message":"decoder ran out of memory"}`)
		}
		fmt.Fprintf(w, `{"events":[%s],"status":%q}`, strings.Join(events, ","), f.status)
	case r.URL.Path == song:
		fmt.Fprintf(w, `{"id":%q,"status":%q}`, fakeSongID, f.status)
	case r.Method == "POST" && r.URL.Path == song+"/stop":
		f.stops++
		f.status = "stopped"
		w.Write([]byte(`{}`))
	case r.Method == "POST" && r.URL.Path == song+"/score":
		fmt.Fprintf(w, `{"abc":%q,"source":"song","seconds":30.0}`, fakeScore)
	case r.URL.Path == song+"/mp3":
		w.Header().Set("Content-Type", "audio/mpeg")
		w.Write([]byte("MP3DATA"))
	case r.Method == "POST" && r.URL.Path == "/api/library":
		var body struct{ Action, ID string }
		json.NewDecoder(r.Body).Decode(&body)
		if body.Action == "delete_song" {
			f.deleted = append(f.deleted, body.ID)
		}
		w.Write([]byte(`{}`))
	default:
		http.NotFound(w, r)
	}
}

// aceMusicJobServer is musicServer (an ACE-Step instance "music") with a
// running ACE Music instance "acemusic" on the fake service's port.
func aceMusicJobServer(t *testing.T, mode string) (*Server, *fakeAceMusic) {
	t.Helper()
	s, _ := musicServer(t)
	s.inContainerFn = func() bool { return false }
	if err := s.gen.AddModelSet(generation.ModelSet{ID: "acemusic-v1-flash", Name: "ACE Music v1 Flash", Kind: generation.KindAceMusic, CatalogID: "acemusic-v1-flash", Complete: true}); err != nil {
		t.Fatal(err)
	}
	f := newFakeAceMusic(t, mode)
	addInstance(t, s, generation.Instance{ID: "acemusic", ModelSetID: "acemusic-v1-flash", Image: generation.AceMusicImage,
		Port: (&fakeBackend{srv: f.srv}).port(t), Enabled: true, ReservedMiB: 10240})
	bin := filepath.Join(t.TempDir(), "fake")
	os.WriteFile(bin, []byte("#!/bin/sh\nexec sleep 30\n"), 0o755)
	if err := s.genMgr.Start("acemusic", generation.KindAceMusic, process.SupervisorConfig{
		Name: "acemusic", BinaryPath: bin, Env: os.Environ(), HealthURL: f.srv.URL + "/api/info", HealthInterval: 20 * time.Millisecond,
	}); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.genMgr.Stop("acemusic") })
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := s.genMgr.WaitRunning(ctx, "acemusic"); err != nil {
		t.Fatal(err)
	}
	return s, f
}

func TestAceMusicJobSucceeds(t *testing.T) {
	s, f := aceMusicJobServer(t, "complete")
	id := createdID(t, postMusic(s, `{"model":"acemusic","caption":"bright folk","lyrics":"la la","duration":30,"seed":7,"timesignature":"3/4","vocal_language":"fr","inference_steps":8}`))
	j := waitMusic(t, s, id, musicSucceeded)
	if b, err := os.ReadFile(j.audioPath); err != nil || string(b) != "MP3DATA" {
		t.Errorf("audio = %q, %v", b, err)
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if len(f.bodies) != 1 {
		t.Fatalf("service got %d songs", len(f.bodies))
	}
	want := map[string]any{"caption": "bright folk", "lyrics": "la la", "duration": 30.0, "seed": 7.0, "timesignature": 3.0, "streaming": false}
	got := f.bodies[0]
	if len(got) != len(want) {
		t.Errorf("body = %v, want %v", got, want)
	}
	for k, v := range want {
		if got[k] != v {
			t.Errorf("body[%s] = %v, want %v", k, got[k], v)
		}
	}
	// The plan the service made is the result, under toolchest's names.
	if j.Result["bpm"] != 118.0 || j.Result["keyscale"] != "A major" || j.Result["vocal_language"] != "en" || j.Result["seed"] != int64(42) || j.Result["lyrics"] != "la la" {
		t.Errorf("result = %v", j.Result)
	}
	if len(f.deleted) != 1 || f.deleted[0] != fakeSongID {
		t.Errorf("deleted from the library: %v", f.deleted)
	}
}

func TestAceMusicJobFails(t *testing.T) {
	s, f := aceMusicJobServer(t, "failed")
	id := createdID(t, postMusic(s, `{"model":"acemusic","caption":"x"}`))
	j := waitMusic(t, s, id, musicFailed)
	if !strings.Contains(j.Error, "decoder ran out of memory") {
		t.Errorf("error = %q", j.Error)
	}
	testutil.Eventually(t, func() bool {
		f.mu.Lock()
		defer f.mu.Unlock()
		return len(f.deleted) == 1
	}, "the failed song was not deleted from the library")
}

func TestAceMusicJobCancel(t *testing.T) {
	s, f := aceMusicJobServer(t, "hold")
	id := createdID(t, postMusic(s, `{"model":"acemusic","caption":"x"}`))
	// Cancel once the song is planned and synthesizing.
	testutil.Eventually(t, func() bool {
		j, _ := s.genMusic.view(id)
		return j.Phase == musicPhaseSynthesizing
	}, "the job never reached the music stage")
	s.cancelMusic(id)
	waitMusic(t, s, id, musicCancelled)
	testutil.Eventually(t, func() bool {
		f.mu.Lock()
		defer f.mu.Unlock()
		return f.stops == 1 && len(f.deleted) == 1
	}, "the song was not stopped and deleted on the service")
	testutil.Eventually(t, func() bool { return s.genQueue.Load(0) == 0 },
		"the GPU is still booked after the cancelled job")
}

// The model id picks the kind. A request with no model keeps ACE-Step,
// and the ACE-Step routes never reach ACE Music.
func TestAceMusicPick(t *testing.T) {
	s, _ := aceMusicJobServer(t, "complete")
	for model, want := range map[string]string{"": "music", "music": "music", "acemusic": "acemusic", "acemusic-v1-flash": "acemusic"} {
		inst, pe := s.pickMusicInstance(model)
		if pe != nil || inst.ID != want {
			t.Errorf("pickMusicInstance(%q) = %s, %v; want %s", model, inst.ID, pe, want)
		}
	}
	if _, pe := s.pickMusicInstance("nope"); pe == nil || pe.code != "model_not_found" {
		t.Errorf("unknown model: %v", pe)
	}
	if inst, status, _ := s.pickAceStepInstance("acemusic"); status != 0 || inst.ID != "music" {
		t.Errorf("pickAceStepInstance(acemusic) = %s, %d; want the ACE-Step instance", inst.ID, status)
	}
}

func TestAceMusicRefusals(t *testing.T) {
	s, _ := aceMusicJobServer(t, "complete")
	for body, want := range map[string]string{
		`{"model":"acemusic","caption":"x","task_type":"repaint"}`:                                        "does not support repaint",
		`{"model":"acemusic","caption":"x","task_type":"cover"}`:                                          "one of source_job",
		`{"model":"acemusic","caption":"x","score":"X:1"}`:                                                "used by task_type cover",
		`{"model":"acemusic","caption":"x","task_type":"cover","source_job":"nope"}`:                      "not a music job here",
		`{"model":"acemusic","caption":"x","task_type":"cover","score":"X:1","source_job":"a"}`:           "not both",
		`{"model":"acemusic","caption":"x","task_type":"cover","score":"X:1","audio_cover_strength":0.5}`: "for ACE-Step covers",
		`{"model":"music","caption":"x","score":"X:1"}`:                                                   "for ACE Music models",
		`{"model":"acemusic","caption":"x","track":"drums"}`:                                              "single stems",
		`{"model":"acemusic","caption":"x","timesignature":"waltz"}`:                                      "not a time signature",
		`{"model":"acemusic","caption":" "}`:                                                              "caption is required",
		`{"model":"acemusic","caption":"x","output_format":"flac"}`:                                       "output_format",
	} {
		rec := postMusic(s, body)
		if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), want) {
			t.Errorf("%s: %d %s, want %q", body, rec.Code, rec.Body.String(), want)
		}
	}
}

// Songs up to aceMusicBatchMaxSeconds go in batch mode; longer ones, and
// ones whose length the model picks, stream. More than 600 s is refused.
func TestAceMusicBodyMode(t *testing.T) {
	for dur, stream := range map[float64]bool{30: false, 180: false, 180.5: true, 600: true, 0: true} {
		body, err := aceMusicBody(musicRequest{Caption: "x", Duration: dur})
		if err != nil {
			t.Fatalf("duration %g: %v", dur, err)
		}
		if body["streaming"] != stream {
			t.Errorf("duration %g: streaming = %v, want %v", dur, body["streaming"], stream)
		}
	}
	if _, err := aceMusicBody(musicRequest{Caption: "x", Duration: 601}); err == nil || !strings.Contains(err.Error(), "600 seconds") {
		t.Errorf("601 s: %v", err)
	}
}

func TestBeatsPerBar(t *testing.T) {
	for in, want := range map[string]int{"4": 4, "3/4": 3, " 6/8 ": 6, "12": 12} {
		if got, err := beatsPerBar(in); err != nil || got != want {
			t.Errorf("beatsPerBar(%q) = %d, %v; want %d", in, got, err, want)
		}
	}
	for _, in := range []string{"", "x", "0", "/4", "40"} {
		if _, err := beatsPerBar(in); err == nil {
			t.Errorf("beatsPerBar(%q) accepted", in)
		}
	}
}

// /v1/models lists an ACE Music instance as music that takes only
// /v1/music/jobs with text2music.
func TestAceMusicV1Model(t *testing.T) {
	s, _ := aceMusicJobServer(t, "complete")
	inst, err := s.gen.Instance("acemusic")
	if err != nil {
		t.Fatal(err)
	}
	obj := s.genV1Model(inst)
	if obj == nil {
		t.Fatal("ACE Music instance not listed")
	}
	meta := obj["meta"].(map[string]any)
	if meta["kind"] != "music" || fmt.Sprint(meta["api"]) != "[music.jobs]" || fmt.Sprint(meta["tasks"]) != "[text2music cover]" {
		t.Errorf("meta = %v", meta)
	}
	// The credit the license asks for, so a client can show it.
	if a, ok := meta["attribution"].(*generation.Attribution); !ok || a.Text != "ACE Music" || a.URL != "https://acemusic.ai" {
		t.Errorf("attribution = %#v", meta["attribution"])
	}
	// An ACE-Step instance has none.
	ace, _ := s.gen.Instance("music")
	if a, ok := s.genV1Model(ace)["meta"].(map[string]any)["attribution"]; ok {
		t.Errorf("ACE-Step attribution = %v", a)
	}
}

// Measure's test song goes through the session API.
func TestAceMusicMeasureSong(t *testing.T) {
	s, f := aceMusicJobServer(t, "complete")
	inst, _ := s.gen.Instance("acemusic")
	set, _ := s.gen.ModelSet(inst.ModelSetID)
	if err := s.runMeasureGeneration(context.Background(), inst, set, generation.VideoSize{}, 0); err != nil {
		t.Fatal(err)
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if len(f.bodies) != 1 || f.bodies[0]["duration"] != 180.0 || f.bodies[0]["streaming"] != false {
		t.Errorf("measure song = %v", f.bodies)
	}
	if d := measureTimeout(generation.KindAceMusic, 0); d < 15*time.Minute {
		t.Errorf("measure timeout = %s", d)
	}
}

func getMusicScore(s *Server, id string) *httptest.ResponseRecorder {
	r := httptest.NewRequest("GET", "/v1/music/jobs/"+id+"/score", nil)
	rc := chi.NewRouteContext()
	rc.URLParams.Add("id", id)
	r = r.WithContext(context.WithValue(r.Context(), chi.RouteCtxKey, rc))
	rec := httptest.NewRecorder()
	s.handleMusicScore(rec, r)
	return rec
}

// A finished ACE Music song keeps its score next to the audio; the job
// shows score_url and the score route serves it. Pruning deletes it.
func TestAceMusicScore(t *testing.T) {
	s, _ := aceMusicJobServer(t, "complete")
	id := createdID(t, postMusic(s, `{"model":"acemusic","caption":"bright folk"}`))
	j := waitMusic(t, s, id, musicSucceeded)
	if b, err := os.ReadFile(j.scorePath); err != nil || string(b) != fakeScore {
		t.Fatalf("score file = %q, %v", b, err)
	}
	if got := musicResponse(j).ScoreURL; got != "/v1/music/jobs/"+id+"/score" {
		t.Errorf("score_url = %q", got)
	}
	if files := j.state().files; len(files) != 2 || files[1] != j.scorePath {
		t.Errorf("files pruned with the job = %v", files)
	}
	rec := getMusicScore(s, id)
	if rec.Code != http.StatusOK || rec.Body.String() != fakeScore || !strings.HasPrefix(rec.Header().Get("Content-Type"), "text/vnd.abc") {
		t.Errorf("score route: %d %q %s", rec.Code, rec.Body.String(), rec.Header().Get("Content-Type"))
	}
	// An ACE-Step song has no score.
	ace := createdID(t, postMusic(s, `{"model":"music","caption":"x"}`))
	aj := waitMusic(t, s, ace, musicSucceeded)
	if musicResponse(aj).ScoreURL != "" {
		t.Error("an ACE-Step job has a score_url")
	}
	if rec := getMusicScore(s, ace); rec.Code != http.StatusNotFound || !strings.Contains(rec.Body.String(), "no_score") {
		t.Errorf("ACE-Step score: %d %s", rec.Code, rec.Body.String())
	}
	if rec := getMusicScore(s, "nope"); rec.Code != http.StatusNotFound {
		t.Errorf("unknown job: %d", rec.Code)
	}
}

// A cover of an earlier job follows its score, and takes its length and
// lyrics when the request has none; a cover of an ACE-Step job is refused.
func TestAceMusicCoverFromJob(t *testing.T) {
	s, f := aceMusicJobServer(t, "complete")
	src := createdID(t, postMusic(s, `{"model":"acemusic","caption":"bright folk","lyrics":"la la"}`))
	waitMusic(t, s, src, musicSucceeded)
	id := createdID(t, postMusic(s, `{"model":"acemusic","caption":"smoky jazz","task_type":"cover","source_job":"`+src+`","seed":3}`))
	j := waitMusic(t, s, id, musicSucceeded)
	f.mu.Lock()
	body := f.bodies[len(f.bodies)-1]
	f.mu.Unlock()
	want := map[string]any{"caption": "smoky jazz", "lyrics": "la la", "duration": 30.0, "seed": 3.0, "score": fakeScore, "streaming": false}
	if len(body) != len(want) {
		t.Errorf("body = %v, want %v", body, want)
	}
	for k, v := range want {
		if body[k] != v {
			t.Errorf("body[%s] = %v, want %v", k, body[k], v)
		}
	}
	// The job shows what it was made from.
	if j.Request.SourceJob != src || j.Request.Lyrics != "la la" || j.Request.Duration != 30 {
		t.Errorf("request = %+v", j.Request)
	}

	ace := createdID(t, postMusic(s, `{"model":"music","caption":"x"}`))
	waitMusic(t, s, ace, musicSucceeded)
	rec := postMusic(s, `{"model":"acemusic","caption":"x","task_type":"cover","source_job":"`+ace+`"}`)
	if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), "has no score") {
		t.Errorf("cover of an ACE-Step job: %d %s", rec.Code, rec.Body.String())
	}
}

// A cover of a pasted score sends it as it is; a score past the service's
// body limit is refused before it reaches the service.
func TestAceMusicCoverFromScore(t *testing.T) {
	s, f := aceMusicJobServer(t, "complete")
	id := createdID(t, postMusic(s, `{"model":"acemusic","caption":"folk","task_type":"cover","score":"X:1\nK:G\nGABc|","duration":40}`))
	waitMusic(t, s, id, musicSucceeded)
	f.mu.Lock()
	body := f.bodies[len(f.bodies)-1]
	f.mu.Unlock()
	if body["score"] != "X:1\nK:G\nGABc|" || body["duration"] != 40.0 || body["lyrics"] != nil {
		t.Errorf("body = %v", body)
	}
	big, _ := json.Marshal(map[string]any{"model": "acemusic", "caption": "x", "task_type": "cover", "score": strings.Repeat("CDEF|", 14000)})
	if rec := postMusic(s, string(big)); rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), "at most 64000") {
		t.Errorf("long score: %d %s", rec.Code, rec.Body.String())
	}
}
