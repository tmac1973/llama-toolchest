package api

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"math"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strconv"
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
// POST /api/sessions (or a song's retake route) starts a song, its events
// end in mode ("complete", "failed", or "hold" until it is stopped), the
// library lists the songs and deletes them.
type fakeAceMusic struct {
	srv     *httptest.Server
	mu      sync.Mutex
	mode    string
	songs   map[string]*fakeSong
	order   []string // oldest first
	next    int
	bodies  []map[string]any
	retakes []map[string]any // each retake body, with the source as "source"
	stops   int
	deleted []string
}

type fakeSong struct {
	status string
	// cut is a retake's real cut, in seconds; nil for a new song.
	cut *float64
}

// fakeSongID is the first song's ID; later ones count up.
const fakeSongID = "71e7e6b03f0445e683e8959004475084"

// fakeScore is the ABC score of every fake song.
const fakeScore = "X:1\nM:4/4\nL:1/8\nK:C\nCDEF GABc|"

func newFakeAceMusic(t *testing.T, mode string) *fakeAceMusic {
	t.Helper()
	f := &fakeAceMusic{mode: mode, songs: map[string]*fakeSong{}}
	f.srv = httptest.NewServer(http.HandlerFunc(f.serve))
	t.Cleanup(f.srv.Close)
	old := aceMusicPoll
	aceMusicPoll = 10 * time.Millisecond
	t.Cleanup(func() { aceMusicPoll = old })
	return f
}

// addSongLocked puts a song in the library and returns its ID.
func (f *fakeAceMusic) addSongLocked(status string, cut *float64) string {
	id := fakeSongID
	if f.next > 0 {
		id = fmt.Sprintf("%032d", f.next)
	}
	f.next++
	f.songs[id] = &fakeSong{status: status, cut: cut}
	f.order = append(f.order, id)
	return id
}

// library returns the IDs of the songs in the library.
func (f *fakeAceMusic) library() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Clone(f.order)
}

func (f *fakeAceMusic) serve(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	switch {
	case r.URL.Path == "/api/info":
		w.Write([]byte(`{"readiness":"ready"}`))
		return
	case r.Method == "POST" && r.URL.Path == "/api/sessions":
		var body map[string]any
		json.NewDecoder(r.Body).Decode(&body)
		f.bodies = append(f.bodies, body)
		fmt.Fprintf(w, `{"id":%q,"status":"running"}`, f.addSongLocked("running", nil))
		return
	case r.Method == "GET" && r.URL.Path == "/api/sessions":
		// 20 songs a page, as the service lists them.
		offset, _ := strconv.Atoi(r.URL.Query().Get("offset"))
		var page []string
		for i := offset; i < len(f.order) && i < offset+20; i++ {
			page = append(page, fmt.Sprintf(`{"id":%q,"status":%q}`, f.order[i], f.songs[f.order[i]].status))
		}
		fmt.Fprintf(w, `{"sessions":[%s],"more":%t}`, strings.Join(page, ","), offset+20 < len(f.order))
		return
	case r.Method == "POST" && r.URL.Path == "/api/library":
		var body struct{ Action, ID string }
		json.NewDecoder(r.Body).Decode(&body)
		if body.Action == "delete_song" {
			f.deleted = append(f.deleted, body.ID)
			delete(f.songs, body.ID)
			f.order = slices.DeleteFunc(f.order, func(o string) bool { return o == body.ID })
		}
		w.Write([]byte(`{}`))
		return
	}
	id, action, _ := strings.Cut(strings.TrimPrefix(r.URL.Path, "/api/sessions/"), "/")
	song, ok := f.songs[id]
	if !strings.HasPrefix(r.URL.Path, "/api/sessions/") || !ok {
		http.Error(w, `{"error":"Not found"}`, http.StatusNotFound)
		return
	}
	switch action {
	case "events":
		events := []string{
			`{"seq":1,"event":"status","status":"running","seed":42}`,
			`{"seq":2,"event":"metadata","metadata":{"bpm":118,"keyscale":"A major","timesignature":4,"duration":30,"language":"en","caption":"bright folk"}}`,
			`{"seq":3,"event":"lm_progress","stage":"music","tokens":100}`,
		}
		if song.cut != nil {
			events = append(events, fmt.Sprintf(`{"seq":3,"event":"fork","source":"x","seconds":%g}`, *song.cut))
		}
		switch {
		case song.status == "stopped":
		case f.mode == "complete":
			song.status = "complete"
			events = append(events, `{"seq":4,"event":"status","status":"complete","samples":1440000}`)
		case f.mode == "failed":
			song.status = "failed"
			events = append(events, `{"seq":4,"event":"error","message":"decoder ran out of memory"}`)
		}
		fmt.Fprintf(w, `{"events":[%s],"status":%q}`, strings.Join(events, ","), song.status)
	case "":
		fmt.Fprintf(w, `{"id":%q,"status":%q}`, id, song.status)
	case "stop":
		f.stops++
		song.status = "stopped"
		w.Write([]byte(`{}`))
	case "score":
		fmt.Fprintf(w, `{"abc":%q,"source":"song","seconds":30.0}`, fakeScore)
	case "mp3":
		w.Header().Set("Content-Type", "audio/mpeg")
		w.Write([]byte("MP3DATA"))
	case "wav":
		w.Header().Set("Content-Type", "audio/wav")
		w.Write([]byte("WAVDATA"))
	case "retake":
		var body map[string]any
		json.NewDecoder(r.Body).Decode(&body)
		body["source"] = id
		f.retakes = append(f.retakes, body)
		secs, _ := body["seconds"].(float64)
		cut := math.Floor(secs/0.08) * 0.08 // whole 80 ms music tokens
		fmt.Fprintf(w, `{"id":%q,"status":"queued"}`, f.addSongLocked("running", &cut))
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
	s.genMusic.onRemove = s.dropAceMusicSong
	if err := s.gen.AddModelSet(generation.ModelSet{ID: "acemusic-v1-flash", Name: "ACE Music v1 Flash", Kind: generation.KindAceMusic, CatalogID: "acemusic-v1-flash", Complete: true}); err != nil {
		t.Fatal(err)
	}
	f := newFakeAceMusic(t, mode)
	addInstance(t, s, generation.Instance{ID: "acemusic", ModelSetID: "acemusic-v1-flash", Image: generation.AceMusicImageROCm,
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
	// The song stays in the library for retakes while the job exists.
	if len(f.deleted) != 0 || j.serviceSong != fakeSongID {
		t.Errorf("deleted from the library: %v; job's song %q", f.deleted, j.serviceSong)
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
	// The ACE-Step routes: a name picks its kind; any other name, or none,
	// goes to the ACE-Step instance while there is one.
	for model, want := range map[string]string{"acemusic": "acemusic", "acemusic-v1-flash": "acemusic", "music": "music", "acestep-v15-turbo": "music", "": "music"} {
		if inst, status, msg := s.pickAceStepInstance(model); status != 0 || inst.ID != want {
			t.Errorf("pickAceStepInstance(%q) = %s, %d %s; want %s", model, inst.ID, status, msg, want)
		}
	}
	if err := s.gen.DeleteInstance("music"); err != nil {
		t.Fatal(err)
	}
	for _, model := range []string{"acestep-v15-turbo", ""} {
		if inst, status, msg := s.pickAceStepInstance(model); status != 0 || inst.ID != "acemusic" {
			t.Errorf("no ACE-Step instance: pickAceStepInstance(%q) = %s, %d %s; want acemusic", model, inst.ID, status, msg)
		}
	}
}

// An official ACE-Step client reaches ACE Music through /release_task,
// /query_result and /v1/audio when it names the instance.
func TestAceMusicAceStepRoutes(t *testing.T) {
	s, f := aceMusicJobServer(t, "complete")
	post := func(h http.HandlerFunc, body string) (int, map[string]any) {
		r := httptest.NewRequest("POST", "/", strings.NewReader(body))
		r.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()
		h(rec, r)
		var out map[string]any
		json.Unmarshal(rec.Body.Bytes(), &out)
		return rec.Code, out
	}
	code, out := post(s.handleReleaseTask, `{"prompt":"bright folk","lyrics":"la la","audio_duration":30,"time_signature":"3","seed":7,"use_random_seed":false,"thinking":true,"inference_steps":8,"audio_format":"flac","model":"acemusic-v1-flash"}`)
	if code != http.StatusOK || out["code"] != float64(200) {
		t.Fatalf("release_task: %d %v", code, out)
	}
	task := out["data"].(map[string]any)["task_id"].(string)
	j := waitMusic(t, s, task, musicSucceeded)
	if j.InstanceID != "acemusic" {
		t.Fatalf("ran on %s", j.InstanceID)
	}
	f.mu.Lock()
	body := f.bodies[0]
	f.mu.Unlock()
	want := map[string]any{"caption": "bright folk", "lyrics": "la la", "duration": 30.0, "seed": 7.0, "timesignature": 3.0, "streaming": false}
	if len(body) != len(want) {
		t.Errorf("body = %v, want %v", body, want)
	}
	for k, v := range want {
		if body[k] != v {
			t.Errorf("body[%s] = %v, want %v", k, body[k], v)
		}
	}

	_, out = post(s.handleQueryResult, `{"task_id_list":["`+task+`"]}`)
	entry := out["data"].([]any)[0].(map[string]any)
	var items []map[string]any
	json.Unmarshal([]byte(entry["result"].(string)), &items)
	if entry["status"] != float64(1) || len(items) != 1 {
		t.Fatalf("query_result = %v", entry)
	}
	it := items[0]
	// flac becomes wav, as for ACE-Step.
	if it["file"] != "/v1/audio?path="+task+".wav" || it["dit_model"] != "acemusic-v1-flash" || it["lm_model"] != "acemusic-v1-flash" ||
		it["seed_value"] != "42" || it["metas"].(map[string]any)["keyscale"] != "A major" {
		t.Errorf("result item = %v", it)
	}

	// Uploaded audio is refused with the ACE Music reason.
	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)
	mw.WriteField("prompt", "x")
	mw.WriteField("task_type", "cover")
	mw.WriteField("model", "acemusic")
	part, _ := mw.CreateFormFile("src_audio", "song.mp3")
	part.Write([]byte("MP3"))
	mw.Close()
	r := httptest.NewRequest("POST", "/release_task", &buf)
	r.Header.Set("Content-Type", mw.FormDataContentType())
	rec := httptest.NewRecorder()
	s.handleReleaseTask(rec, r)
	if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), "use an ACE-Step model") {
		t.Errorf("cover with src_audio: %d %s", rec.Code, rec.Body.String())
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
	if meta["kind"] != "music" || fmt.Sprint(meta["api"]) != "[music.jobs music.ace_step]" || fmt.Sprint(meta["tasks"]) != "[text2music cover retake]" {
		t.Errorf("meta = %v", meta)
	}
	// What a client needs to pick between music models: no uploads, a
	// score, the longest song and the largest body.
	for field, want := range map[string]any{"uploads": false, "score": true, "max_duration": aceMusicMaxSeconds, "max_request_bytes": aceMusicBodyLimit} {
		if meta[field] != want {
			t.Errorf("meta.%s = %v, want %v", field, meta[field], want)
		}
	}
	if v, ok := meta["min_duration"]; ok {
		t.Errorf("meta.min_duration = %v, want none", v)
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
	// Measure keeps nothing in the library.
	if len(f.deleted) != 1 || len(f.order) != 0 {
		t.Errorf("measure song left in the library: deleted %v, library %v", f.deleted, f.order)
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

// A retake starts from the source job's song on its instance (no model
// needed), keeps its lyrics, and reports the service's real cut.
func TestAceMusicRetake(t *testing.T) {
	s, f := aceMusicJobServer(t, "complete")
	src := createdID(t, postMusic(s, `{"model":"acemusic","caption":"bright folk","lyrics":"la la"}`))
	waitMusic(t, s, src, musicSucceeded)
	id := createdID(t, postMusic(s, `{"task_type":"retake","source_job":"`+src+`","retake_from":10.03,"seed":5}`))
	j := waitMusic(t, s, id, musicSucceeded)
	f.mu.Lock()
	retakes, bodies := slices.Clone(f.retakes), len(f.bodies)
	f.mu.Unlock()
	if len(retakes) != 1 || retakes[0]["source"] != fakeSongID || retakes[0]["seconds"] != 10.03 || retakes[0]["seed"] != 5.0 || len(retakes[0]) != 3 {
		t.Errorf("retake bodies = %v", retakes)
	}
	if bodies != 1 {
		t.Errorf("the retake also started %d new songs", bodies-1)
	}
	if cut, _ := j.Result["retake_from"].(float64); math.Abs(cut-10.0) > 1e-9 {
		t.Errorf("result retake_from = %v, want the cut, 10.0", j.Result["retake_from"])
	}
	if j.InstanceID != "acemusic" || j.Request.Lyrics != "la la" || j.serviceSong == "" || j.serviceSong == fakeSongID {
		t.Errorf("job = %s, lyrics %q, song %q", j.InstanceID, j.Request.Lyrics, j.serviceSong)
	}
	// Past the end of the source, and a source ACE-Step made.
	if rec := postMusic(s, `{"task_type":"retake","source_job":"`+src+`","retake_from":30}`); rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), "30.00 seconds") {
		t.Errorf("retake_from at the end: %d %s", rec.Code, rec.Body.String())
	}
	ace := createdID(t, postMusic(s, `{"model":"music","caption":"x"}`))
	waitMusic(t, s, ace, musicSucceeded)
	if rec := postMusic(s, `{"model":"acemusic","task_type":"retake","source_job":"`+ace+`","retake_from":3}`); rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), "cannot be retaken") {
		t.Errorf("retake of an ACE-Step job: %d %s", rec.Code, rec.Body.String())
	}
}

// A retake whose source left the library fails with a clear message.
func TestAceMusicRetakeGone(t *testing.T) {
	s, f := aceMusicJobServer(t, "complete")
	src := createdID(t, postMusic(s, `{"model":"acemusic","caption":"x"}`))
	waitMusic(t, s, src, musicSucceeded)
	f.mu.Lock()
	delete(f.songs, fakeSongID)
	f.mu.Unlock()
	id := createdID(t, postMusic(s, `{"task_type":"retake","source_job":"`+src+`","retake_from":5}`))
	if j := waitMusic(t, s, id, musicFailed); !strings.Contains(j.Error, "no longer on this instance") {
		t.Errorf("error = %q", j.Error)
	}
}

// Deleting a job deletes its song from the running instance's library.
func TestAceMusicSongDroppedWithJob(t *testing.T) {
	s, f := aceMusicJobServer(t, "complete")
	id := createdID(t, postMusic(s, `{"model":"acemusic","caption":"x"}`))
	waitMusic(t, s, id, musicSucceeded)
	if !s.genMusic.remove(id) {
		t.Fatal("job not removed")
	}
	testutil.Eventually(t, func() bool { return len(f.library()) == 0 }, "the deleted job's song is still in the library")
}

// Before an instance's first job, its library loses every finished song
// that no job holds, over several pages; songs being made, and songs of
// live jobs, stay. It runs once per run of the instance.
func TestAceMusicLibraryCleanup(t *testing.T) {
	s, f := aceMusicJobServer(t, "complete")
	f.mu.Lock()
	busy := f.addSongLocked("running", nil)
	for range 25 {
		f.addSongLocked("complete", nil)
	}
	f.addSongLocked("failed", nil)
	f.mu.Unlock()
	first := createdID(t, postMusic(s, `{"model":"acemusic","caption":"x"}`))
	j := waitMusic(t, s, first, musicSucceeded)
	if lib := f.library(); len(lib) != 2 || lib[0] != busy || lib[1] != j.serviceSong {
		t.Fatalf("library after the first job = %v, want %s and %s", lib, busy, j.serviceSong)
	}
	// Later jobs of the same run leave the library alone.
	f.mu.Lock()
	orphan := f.addSongLocked("complete", nil)
	f.mu.Unlock()
	waitMusic(t, s, createdID(t, postMusic(s, `{"model":"acemusic","caption":"x"}`)), musicSucceeded)
	if !slices.Contains(f.library(), orphan) {
		t.Error("the library was cleaned again in the same run")
	}
	// A new run cleans it again, and keeps both jobs' songs.
	s.aceMusicCleanedMu.Lock()
	delete(s.aceMusicCleaned, "acemusic")
	s.aceMusicCleanedMu.Unlock()
	third := createdID(t, postMusic(s, `{"model":"acemusic","caption":"x"}`))
	waitMusic(t, s, third, musicSucceeded)
	lib := f.library()
	if slices.Contains(lib, orphan) || !slices.Contains(lib, j.serviceSong) || !slices.Contains(lib, busy) || len(lib) != 4 {
		t.Errorf("library after a new run = %v", lib)
	}
}
