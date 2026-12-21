package api

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"html"
	"math"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/tmac1973/llama-toolchest/internal/audiofile"
	"github.com/tmac1973/llama-toolchest/internal/generation"
	"github.com/tmac1973/llama-toolchest/internal/process"
	"github.com/tmac1973/llama-toolchest/internal/testutil"
)

// fakeSound is a fake audiocpp_server. Each take is a tone at amplitude
// 0.25 of the length asked for, at the rate and channels of the model the
// request names.
type fakeSound struct {
	srv *httptest.Server
	mu  sync.Mutex
	// reqs are the /v1/tasks/run bodies, in order.
	reqs []map[string]any
	// failAt fails the take with this seed with an error answer; -1 for
	// none.
	failAt int64
	// hold, when set, makes each take wait for it to close.
	hold chan struct{}
}

func newFakeSound(t *testing.T) *fakeSound {
	f := &fakeSound{failAt: -1}
	f.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/health" {
			w.Write([]byte(`{"status":"ok"}`))
			return
		}
		var body map[string]any
		json.NewDecoder(r.Body).Decode(&body)
		f.mu.Lock()
		f.reqs = append(f.reqs, body)
		hold, failAt := f.hold, f.failAt
		f.mu.Unlock()
		if hold != nil {
			select {
			case <-hold:
			case <-r.Context().Done():
				return
			}
		}
		opts := body["request"].(map[string]any)["options"].(map[string]any)
		seed, _ := strconv.ParseInt(opts["seed"].(string), 10, 64)
		if seed == failAt {
			w.WriteHeader(http.StatusInternalServerError)
			w.Write([]byte(`{"error":{"message":"out of memory","type":"server_error"}}`))
			return
		}
		secs, _ := strconv.ParseFloat(opts["duration_sec"].(string), 64)
		rate, channels := 48000, 1
		if body["model"] == "stable-audio-3-small-sfx" {
			rate, channels = 44100, 2
		}
		n := int(math.Round(secs*float64(rate))) * channels
		samples := make([]int16, n)
		for i := range samples {
			samples[i] = int16(8192 * math.Sin(float64(i/channels)/10))
		}
		json.NewEncoder(w).Encode(map[string]string{"audio": base64.StdEncoding.EncodeToString(audiofile.WriteWAV(samples, rate, channels))})
	}))
	t.Cleanup(f.srv.Close)
	return f
}

func (f *fakeSound) requests() []map[string]any {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]map[string]any(nil), f.reqs...)
}

// soundServer is vramServer with both sound-effect sets and a running
// instance of each, served by one fake.
func soundServer(t *testing.T) (*Server, *fakeSound) {
	t.Helper()
	s := vramServer(t)
	f := newFakeSound(t)
	port := (&fakeBackend{srv: f.srv}).port(t)
	for i, id := range []string{"stable-audio-3-small-sfx", "moss-soundeffect-v2"} {
		e, _ := generation.LookupCatalog(id)
		if err := s.gen.AddModelSet(generation.ModelSet{ID: id, Name: e.Name, Kind: e.Kind, CatalogID: id, Complete: true,
			Components: []generation.Component{{Slot: generation.AudioCppSlot, Path: "/m/" + id + ".gguf"}}}); err != nil {
			t.Fatal(err)
		}
		inst := "sfx" + strconv.Itoa(i)
		addInstance(t, s, generation.Instance{ID: inst, ModelSetID: id, Port: port, Enabled: true, ReservedMiB: 2048})
		bin := filepath.Join(t.TempDir(), "fake")
		os.WriteFile(bin, []byte("#!/bin/sh\nexec sleep 30\n"), 0o755)
		if err := s.genMgr.Start(inst, generation.KindAudioCpp, process.SupervisorConfig{
			Name: inst, BinaryPath: bin, Env: os.Environ(), HealthURL: f.srv.URL + "/health", HealthInterval: 20 * time.Millisecond,
		}); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { s.genMgr.Stop(inst) })
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		if err := s.genMgr.WaitRunning(ctx, inst); err != nil {
			t.Fatal(err)
		}
		cancel()
	}
	return s, f
}

func postSound(s *Server, body string) *httptest.ResponseRecorder {
	rec := httptest.NewRecorder()
	s.handleSoundCreate(rec, httptest.NewRequest("POST", "/v1/sound/jobs", strings.NewReader(body)))
	return rec
}

func waitSound(t *testing.T, s *Server, id, status string) soundJob {
	t.Helper()
	var j soundJob
	testutil.EventuallyMsg(t, func() bool {
		j, _ = s.genSound.view(id)
		return j.Status == status
	}, func() string { return fmt.Sprintf("job %s is %q (%s), want %q", id, j.Status, j.Error, status) })
	return j
}

func takeAudio(t *testing.T, s *Server, id string, n int) *httptest.ResponseRecorder {
	t.Helper()
	r := httptest.NewRequest("GET", "/", nil)
	rc := chi.NewRouteContext()
	rc.URLParams.Add("id", id)
	rc.URLParams.Add("n", strconv.Itoa(n))
	rec := httptest.NewRecorder()
	s.handleSoundTakeAudio(rec, r.WithContext(context.WithValue(r.Context(), chi.RouteCtxKey, rc)))
	return rec
}

// Three takes with seeds 11, 12 and 13. Stable Audio 3 is asked for whole
// seconds, and each WAV is cut back to 0.5 s and peaks at -1 dBFS.
func TestSoundJobSucceeds(t *testing.T) {
	s, f := soundServer(t)
	id := createdID(t, postSound(s, `{"model":"stable-audio-3-small-sfx","prompt":"sword hit","duration":0.5,"takes":3,"seed":11,"negative_prompt":"music","steps":10,"guidance_scale":1.5}`))
	j := soundResponse(waitSound(t, s, id, jobSucceeded))
	if j.InstanceID != "sfx0" || j.ModelSet != "stable-audio-3-small-sfx" || j.Duration != 0.5 || j.Seed != 11 || !j.Normalize || len(j.Takes) != 3 {
		t.Fatalf("job = %+v", j)
	}
	for n, req := range f.requests() {
		opts := req["request"].(map[string]any)["options"].(map[string]any)
		want := map[string]any{"duration_sec": "1", "seed": strconv.Itoa(11 + n), "negative_prompt": "music",
			"num_inference_steps": "10", "guidance_scale": "1.5"}
		if fmt.Sprint(opts) != fmt.Sprint(want) {
			t.Errorf("take %d options = %v", n, opts)
		}
	}
	for n, take := range j.Takes {
		if take.Status != jobSucceeded || take.Seed != int64(11+n) || take.Seconds != 0.5 || take.PeakDB == nil || *take.PeakDB != -1 ||
			take.AudioURL != fmt.Sprintf("/v1/sound/jobs/%s/takes/%d/audio", id, n) {
			t.Errorf("take %d = %+v", n, take)
		}
		rec := takeAudio(t, s, id, n)
		pcm, err := audiofile.ReadPCM16(rec.Body.Bytes())
		if rec.Code != http.StatusOK || rec.Header().Get("Content-Type") != "audio/wav" || err != nil {
			t.Fatalf("take %d audio: %d %v", n, rec.Code, err)
		}
		if pcm.Frames() != 22050 || pcm.Channels != 2 || math.Abs(pcm.Peak()-audiofile.PeakTarget) > 0.001 {
			t.Errorf("take %d WAV: %d frames, %d channels, peak %.3f", n, pcm.Frames(), pcm.Channels, pcm.Peak())
		}
	}
}

// MOSS gets the length as asked, its own steps option, and with
// normalize off the WAV keeps the model's level.
func TestSoundJobMOSSWithoutNormalize(t *testing.T) {
	s, f := soundServer(t)
	id := createdID(t, postSound(s, `{"model":"moss-soundeffect-v2","prompt":"rain","duration":1.25,"normalize":false,"steps":50}`))
	j := waitSound(t, s, id, jobSucceeded)
	opts := f.requests()[0]["request"].(map[string]any)["options"].(map[string]any)
	if opts["duration_sec"] != "1.3" || opts["num_steps"] != "50" || j.Normalize {
		t.Errorf("options %v, job %+v", opts, j)
	}
	if *j.Takes[0].PeakDB != -12 || j.Takes[0].Seconds != 1.3 {
		t.Errorf("take = %+v", j.Takes[0])
	}
}

// A request with no seed gets a random one, which the job reports.
func TestSoundJobDefaults(t *testing.T) {
	s, f := soundServer(t)
	id := createdID(t, postSound(s, `{"model":"sfx0","prompt":"door creak"}`))
	j := waitSound(t, s, id, jobSucceeded)
	opts := f.requests()[0]["request"].(map[string]any)["options"].(map[string]any)
	if j.Duration != soundDefaultSeconds || len(j.Takes) != 1 || opts["seed"] != strconv.FormatInt(j.Seed, 10) {
		t.Errorf("job %+v, options %v", j, opts)
	}
	if _, ok := opts["num_inference_steps"]; ok {
		t.Errorf("default steps were sent: %v", opts)
	}
}

// A failed take fails the job; the takes made before it stay.
func TestSoundJobTakeFails(t *testing.T) {
	s, f := soundServer(t)
	f.failAt = 6
	id := createdID(t, postSound(s, `{"model":"sfx0","prompt":"x","takes":3,"seed":5}`))
	j := waitSound(t, s, id, jobFailed)
	if j.Error != "take 2: audiocpp_server: out of memory" ||
		j.Takes[0].Status != jobSucceeded || j.Takes[1].Status != jobFailed || j.Takes[2].Status != jobFailed {
		t.Errorf("job = %+v", j)
	}
	if rec := takeAudio(t, s, id, 0); rec.Code != http.StatusOK {
		t.Errorf("take 0 of the failed job: %d", rec.Code)
	}
	if rec := takeAudio(t, s, id, 1); rec.Code != http.StatusConflict {
		t.Errorf("take 1 of the failed job: %d", rec.Code)
	}
	if rec := takeAudio(t, s, id, 7); rec.Code != http.StatusNotFound {
		t.Errorf("take 7: %d", rec.Code)
	}
}

// Cancelling mid-job drops the take in progress; the takes made stay.
func TestSoundJobCancel(t *testing.T) {
	s, f := soundServer(t)
	id := createdID(t, postSound(s, `{"model":"sfx0","prompt":"x","takes":3,"seed":1}`))
	waitSound(t, s, id, jobSucceeded)

	f.mu.Lock()
	f.hold = make(chan struct{})
	f.mu.Unlock()
	defer close(f.hold)
	id = createdID(t, postSound(s, `{"model":"sfx0","prompt":"x","takes":3,"seed":1}`))
	testutil.Eventually(t, func() bool {
		j, _ := s.genSound.view(id)
		return j.Takes[0].Status == jobRunning
	}, "the first take never started")
	rec := httptest.NewRecorder()
	s.handleSoundDelete(rec, withID(httptest.NewRequest("DELETE", "/", nil), id))
	if rec.Code != http.StatusNoContent {
		t.Fatalf("delete: %d", rec.Code)
	}
	j := waitSound(t, s, id, jobCancelled)
	testutil.Eventually(t, func() bool {
		j, _ = s.genSound.view(id)
		return j.Takes[0].Status == jobCancelled && j.Takes[2].Status == jobCancelled
	}, "the takes were not cancelled")
	testutil.Eventually(t, func() bool { return s.genQueue.Load(0) == 0 }, "the GPU is still booked after the cancelled job")
	// A second delete removes the finished job.
	rec = httptest.NewRecorder()
	s.handleSoundDelete(rec, withID(httptest.NewRequest("DELETE", "/", nil), id))
	if _, ok := s.genSound.view(id); ok || rec.Code != http.StatusNoContent {
		t.Errorf("delete of the cancelled job: %d", rec.Code)
	}
}

func TestSoundRefusals(t *testing.T) {
	s, _ := soundServer(t)
	addInstance(t, s, generation.Instance{ID: "img", ModelSetID: "ming-image", Enabled: true, ReservedMiB: 1024})
	for body, want := range map[string]string{
		`{"prompt":"x"}`:                                                "model_required",
		`{"model":"nope","prompt":"x"}`:                                 "model_not_found",
		`{"model":"img","prompt":"x"}`:                                  "not a sound-effect model",
		`{"model":"sfx0","prompt":"  "}`:                                "prompt is required",
		`{"model":"sfx0","prompt":"x","duration":31}`:                   "duration must be from 0.1 to 30",
		`{"model":"sfx0","prompt":"x","duration":0.04}`:                 "duration must be from 0.1 to 30",
		`{"model":"sfx0","prompt":"x","takes":9}`:                       "takes must be from 1 to 8",
		`{"model":"sfx0","prompt":"x","takes":0}`:                       "takes must be from 1 to 8",
		`{"model":"sfx0","prompt":"x","seed":-1}`:                       "seed must be from 0",
		`{"model":"sfx0","prompt":"x","seed":4294967296}`:               "seed must be from 0",
		`{"model":"sfx0","prompt":"x","steps":0}`:                       "steps must be from 1 to 200 (the model's default is 8)",
		`{"model":"sfx1","prompt":"x","guidance_scale":21}`:             "guidance_scale must be from 0 to 20 (the model's default is 4)",
		`{"model":"sfx0","prompt":"x","format":"mp3"}`:                  "unknown field",
		`{"model":"sfx0","prompt":"` + strings.Repeat("a", 2001) + `"}`: "the limit is 2000",
		`not json`: "not valid JSON",
	} {
		if rec := postSound(s, body); rec.Code < 400 || !strings.Contains(rec.Body.String(), want) {
			t.Errorf("%.60s: %d %s, want %q", body, rec.Code, rec.Body.String(), want)
		}
	}
	// A body over soundJSONLimit is 413, not "not valid JSON".
	big := `{"model":"sfx0","prompt":"` + strings.Repeat("a", soundJSONLimit) + `"}`
	if rec := postSound(s, big); rec.Code != http.StatusRequestEntityTooLarge || !strings.Contains(rec.Body.String(), "larger than 64 KiB") {
		t.Errorf("oversize body: %d %s, want 413", rec.Code, rec.Body)
	}
	s.cfg.GenerationEnabled = false
	if rec := postSound(s, `{"model":"sfx0","prompt":"x"}`); rec.Code != http.StatusNotFound {
		t.Errorf("with generation off: %d", rec.Code)
	}
}

// With no sound-effect instance the answer says how to add one.
func TestSoundNoInstance(t *testing.T) {
	s := vramServer(t)
	rec := postSound(s, `{"prompt":"x"}`)
	if rec.Code != http.StatusNotFound || !strings.Contains(rec.Body.String(), "add an instance on the toolchest's Server page") {
		t.Errorf("%d %s", rec.Code, rec.Body.String())
	}
}

func TestTakeSeedWraps(t *testing.T) {
	if takeSeed(math.MaxUint32, 1) != 0 || takeSeed(10, 3) != 13 {
		t.Error("takeSeed")
	}
}

func TestSoundRoutesNeedTheAPIKey(t *testing.T) {
	s, _ := soundServer(t)
	s.cfg.APIKey = "secret"
	router := s.buildRouter()
	for _, path := range []string{"/v1/sound/jobs", "/v1/sound/jobs/0000000000000000", "/v1/sound/jobs/0000000000000000/takes/0/audio"} {
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, httptest.NewRequest("GET", path, nil))
		if rec.Code != http.StatusUnauthorized {
			t.Errorf("%s without a key: %d, want 401", path, rec.Code)
		}
	}
}

// Finished jobs older than a day go, with their WAVs; the store reloads
// a job's takes, with their files, after a restart.
func TestSoundJobsPruneAndRestore(t *testing.T) {
	s, _ := soundServer(t)
	records := filepath.Join(t.TempDir(), "sound")
	if err := s.genSound.open(records, s.soundDir(), time.Now()); err != nil {
		t.Fatal(err)
	}
	id := createdID(t, postSound(s, `{"model":"sfx0","prompt":"x","takes":2,"seed":3}`))
	j := waitSound(t, s, id, jobSucceeded)
	// The status changes in memory before its record is written. The
	// writer takes saveMu before it lets go of mu, so once view saw the
	// new status, taking saveMu waits for the write to finish.
	s.genSound.saveMu.Lock()
	s.genSound.saveMu.Unlock()

	var again jobStore[soundJob]
	if err := again.open(records, s.soundDir(), time.Now()); err != nil {
		t.Fatal(err)
	}
	r, ok := again.view(id)
	if !ok || len(r.Takes) != 2 || r.Takes[1].path != j.Takes[1].path || r.Takes[1].Seed != 4 {
		t.Fatalf("restored = %+v", r)
	}

	s.genSound.prune(time.Now().Add(25 * time.Hour))
	if _, ok := s.genSound.view(id); ok {
		t.Error("a job finished 25 hours ago was kept")
	}
	for _, take := range j.Takes {
		if _, err := os.Stat(take.path); !os.IsNotExist(err) {
			t.Errorf("%s was kept", take.path)
		}
	}
}

// A job that was running at a restart comes back failed, takes included.
func TestSoundJobRestoredUnfinished(t *testing.T) {
	j := soundJob{genJob: genJob{ID: "a", Status: jobRunning}, Takes: []soundTake{{Status: jobSucceeded}, {Status: jobRunning}, {Status: jobQueued}}}
	raw, _ := json.Marshal(soundJobPrivate{Paths: []string{"/x/a-0.wav", "", ""}})
	r, err := j.restored(raw, time.Now())
	if err != nil || r.Status != jobFailed || r.Takes[0].path != "/x/a-0.wav" || r.Takes[0].Status != jobSucceeded ||
		r.Takes[1].Status != jobFailed || r.Takes[2].Error != jobRestartedError {
		t.Errorf("restored = %+v, %v", r, err)
	}
}

func TestSoundV1Models(t *testing.T) {
	s, _ := soundServer(t)
	var meta map[string]any
	for _, m := range s.genV1Models() {
		if m["id"] == "sfx0" {
			meta = m["meta"].(map[string]any)
		}
	}
	if meta == nil {
		t.Fatal("sfx0 is not listed")
	}
	want := map[string]any{"kind": "sound", "api": []string{"sound.jobs"}, "sample_rate": 44100, "channels": 2, "max_takes": soundMaxTakes,
		"duration":    map[string]float64{"min": 0.1, "max": 30},
		"defaults":    map[string]any{"steps": 8, "guidance_scale": 1.0},
		"attribution": &generation.Attribution{Text: "Powered by Stability AI", URL: "https://stability.ai/"}}
	for k, v := range want {
		if fmt.Sprint(meta[k]) != fmt.Sprint(v) {
			t.Errorf("meta[%s] = %v, want %v", k, meta[k], v)
		}
	}
}

// The Try it dialog's routes run a job on the instance in the path,
// whatever model the body names, and give audio URLs under /api. They
// need no API key, like the rest of the UI.
func TestSoundTryItRoutes(t *testing.T) {
	s, f := soundServer(t)
	s.cfg.APIKey = "secret"
	router := s.buildRouter()
	do := func(method, path, body string) *httptest.ResponseRecorder {
		rec := httptest.NewRecorder()
		req := httptest.NewRequest(method, path, strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Sec-Fetch-Site", "same-origin")
		router.ServeHTTP(rec, req)
		return rec
	}
	rec := do("POST", "/api/gen/instances/sfx1/sound", `{"model":"sfx0","prompt":"door creak","duration":1,"takes":2,"seed":5}`)
	if rec.Code != http.StatusAccepted {
		t.Fatalf("create: %d %s", rec.Code, rec.Body)
	}
	var acc struct{ ID string }
	json.Unmarshal(rec.Body.Bytes(), &acc)
	j := waitSound(t, s, acc.ID, jobSucceeded)
	if j.ModelSet != "moss-soundeffect-v2" {
		t.Errorf("job ran on %s, want the path's instance sfx1 (MOSS)", j.ModelSet)
	}
	if reqs := f.requests(); len(reqs) != 2 || reqs[0]["model"] != "moss-soundeffect-v2" {
		t.Errorf("audio.cpp requests %v", reqs)
	}
	rec = do("GET", "/api/gen/sound/jobs/"+acc.ID, "")
	var got soundJob
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil || rec.Code != 200 {
		t.Fatalf("get: %d %s", rec.Code, rec.Body)
	}
	want := "/api/gen/sound/jobs/" + acc.ID + "/takes/1/audio"
	if len(got.Takes) != 2 || got.Takes[1].AudioURL != want {
		t.Fatalf("takes %+v, want take 1 at %s", got.Takes, want)
	}
	if rec = do("GET", want, ""); rec.Code != 200 || rec.Header().Get("Content-Type") != "audio/wav" {
		t.Errorf("take audio: %d %s", rec.Code, rec.Header().Get("Content-Type"))
	}
	if rec = do("DELETE", "/api/gen/sound/jobs/"+acc.ID, ""); rec.Code != http.StatusNoContent {
		t.Errorf("delete: %d %s", rec.Code, rec.Body)
	}
	if rec = do("GET", "/api/gen/sound/jobs/"+acc.ID, ""); rec.Code != http.StatusNotFound {
		t.Errorf("deleted job: %d, want 404", rec.Code)
	}
	// Another site's page cannot start a job through the UI route.
	rec = httptest.NewRecorder()
	req := httptest.NewRequest("POST", "/api/gen/instances/sfx0/sound", strings.NewReader(`{"prompt":"x"}`))
	req.Header.Set("Sec-Fetch-Site", "cross-site")
	router.ServeHTTP(rec, req)
	if rec.Code != http.StatusForbidden {
		t.Errorf("cross-site create: %d, want 403", rec.Code)
	}
}

// A measured sound instance's row has Try it, with the model's limits,
// note and credit for the dialog; other rows have none.
func TestSoundTryItButton(t *testing.T) {
	s, _ := soundServer(t)
	rec := httptest.NewRecorder()
	s.handleGenInstances(rec, instanceReq("GET", "/", "", "", nil))
	out := html.UnescapeString(rec.Body.String())
	if n := strings.Count(out, `onclick="soundTry.open(this)"`); n != 2 {
		t.Fatalf("%d Try it buttons, want 2:\n%s", n, out)
	}
	for _, want := range []string{
		`data-id="sfx0"`, `"max_takes":8`, `"text":"Powered by Stability AI"`,
		`"note":"Each take takes about 30–40 s, whatever its length."`,
	} {
		if !strings.Contains(out, want) {
			t.Errorf("rows lack %s", want)
		}
	}
	if strings.Count(out, `"note"`) != 1 {
		t.Errorf("only MOSS has the speed note")
	}
}
