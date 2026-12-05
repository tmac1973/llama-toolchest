package api

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/tmac1973/llama-toolchest/internal/benchmark"
	"github.com/tmac1973/llama-toolchest/internal/generation"
	"github.com/tmac1973/llama-toolchest/internal/testutil"
)

// genSamples waits until model has n samples and returns them.
func genSamples(t *testing.T, s *Server, model string, n int) []benchmark.TimingSample {
	t.Helper()
	var got []benchmark.TimingSample
	testutil.EventuallyMsg(t, func() bool { got = s.bench.Timings(model); return len(got) >= n },
		func() string { return fmt.Sprintf("%s: %d samples, want %d", model, len(got), n) })
	return got
}

// A successful image job is one Live Performance sample on its
// instance's engine; a failed one is none.
func TestImageJobReachesLivePerformance(t *testing.T) {
	s := vramServer(t)
	s.bench = benchmark.NewStore(t.TempDir(), nil)
	fb := newFakeBackend(t, 20*time.Millisecond)
	runFakeInstance(t, s, "ming", "ming-image", 0, fb)

	id := createdID(t, postImageJob(s, `{"model":"ming","prompt":"a red fox"}`))
	waitImageJob(t, s, id, jobSucceeded)
	got := genSamples(t, s, "ming", 1)
	if g := got[0]; g.Engine != "gen:ming" || g.OutputUnit != genUnitImage || g.Outputs != 1 || g.JobSeconds <= 0 || g.GenTokens != 0 {
		t.Errorf("sample = %+v", g)
	}
}

func TestFailedImageJobIsNotRecorded(t *testing.T) {
	s := vramServer(t)
	s.bench = benchmark.NewStore(t.TempDir(), nil)
	fb := &fakeBackend{srv: httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/v1/models" {
			return
		}
		w.WriteHeader(http.StatusBadRequest)
		w.Write([]byte(`{"error":{"message":"invalid size"}}`))
	}))}
	t.Cleanup(fb.srv.Close)
	runFakeInstance(t, s, "ming", "ming-image", 0, fb)

	id := createdID(t, postImageJob(s, `{"model":"ming","prompt":"x","size":"7x7"}`))
	waitImageJob(t, s, id, jobFailed)
	testutil.Eventually(t, func() bool { return s.genQueue.Load(0) == 0 }, "the GPU is still booked")
	if got := s.bench.Timings("ming"); len(got) != 0 {
		t.Errorf("a failed job was recorded: %+v", got)
	}

	// The synchronous route records nothing for an error answer either.
	rec := httptest.NewRecorder()
	s.handleGenImages(rec, imageReq(`{"model":"ming","prompt":"x","size":"7x7"}`))
	if rec.Code != http.StatusBadRequest || len(s.bench.Timings("ming")) != 0 {
		t.Errorf("sync error: %d, %d samples", rec.Code, len(s.bench.Timings("ming")))
	}
}

// A cancelled running job is not recorded, though sd-server finishes it.
func TestCancelledImageJobIsNotRecorded(t *testing.T) {
	s := vramServer(t)
	s.bench = benchmark.NewStore(t.TempDir(), nil)
	fb := newFakeBackend(t, 200*time.Millisecond)
	runFakeInstance(t, s, "ming", "ming-image", 0, fb)

	id := createdID(t, postImageJob(s, `{"model":"ming","prompt":"x"}`))
	waitImageJob(t, s, id, jobRunning)
	rec := httptest.NewRecorder()
	s.handleImageJobDelete(rec, withID(httptest.NewRequest("DELETE", "/", nil), id))
	testutil.Eventually(t, func() bool { return s.genQueue.Load(0) == 0 }, "the GPU is still booked")
	if got := s.bench.Timings("ming"); len(got) != 0 {
		t.Errorf("a cancelled job was recorded: %+v", got)
	}
}

// The synchronous image route counts the images the request asked for.
func TestSyncImagesReachLivePerformance(t *testing.T) {
	s := vramServer(t)
	s.bench = benchmark.NewStore(t.TempDir(), nil)
	fb := newFakeBackend(t, 0)
	runFakeInstance(t, s, "ming", "ming-image", 0, fb)

	rec := httptest.NewRecorder()
	s.handleGenImages(rec, imageReq(`{"model":"ming","prompt":"a fox","n":2}`))
	if rec.Code != http.StatusOK {
		t.Fatalf("response %d %s", rec.Code, rec.Body)
	}
	got := s.bench.Timings("ming")
	if len(got) != 1 || got[0].Outputs != 2 || got[0].OutputUnit != genUnitImage || got[0].Engine != "gen:ming" {
		t.Errorf("samples = %+v", got)
	}
}

func TestSyncGenOutputs(t *testing.T) {
	for _, c := range []struct {
		kind        generation.BackendKind
		body        string
		unit        string
		n           int
		contentType string
	}{
		{generation.KindSD, `{"prompt":"x"}`, genUnitImage, 1, "application/json"},
		{generation.KindSD, `{"prompt":"x","n":3}`, genUnitImage, 3, "application/json"},
		{generation.KindSD, `not json`, genUnitImage, 1, "application/json"},
		{generation.KindUpscale, `{"image":"x"}`, genUnitUpscale, 1, "application/json"},
	} {
		if unit, n := syncGenOutputs(c.kind, c.contentType, []byte(c.body)); unit != c.unit || n != c.n {
			t.Errorf("%s %s: %s × %d, want %s × %d", c.kind, c.body, unit, n, c.unit, c.n)
		}
	}
}

func TestRecordGenTimingNeedsOutputs(t *testing.T) {
	s := newTestServer(t)
	s.bench = benchmark.NewStore(t.TempDir(), nil)
	inst := generation.Instance{ID: "flux", Name: "flux"}
	s.recordGenTiming(inst, genUnitImage, 0, time.Now())
	s.recordGenTiming(inst, genUnitImage, 1, time.Time{})
	if got := s.bench.Timings("flux"); len(got) != 0 {
		t.Errorf("recorded without an output or a start: %+v", got)
	}
}

// A row of jobs shows seconds per output and the job count, and "—"
// where token figures go.
func TestTimingsTableJobRow(t *testing.T) {
	s := newTestServer(t)
	s.bench = benchmark.NewStore(t.TempDir(), nil)
	for _, j := range []struct {
		secs float64
		n    int
	}{{10, 2}, {6, 1}, {8, 1}} {
		s.bench.RecordTiming(benchmark.TimingSample{Engine: "gen:flux", ModelID: "flux", JobSeconds: j.secs, Outputs: j.n, OutputUnit: genUnitImage})
	}
	rec := httptest.NewRecorder()
	req := httptest.NewRequest("GET", "/api/timings", nil)
	req.Header.Set("HX-Request", "true")
	s.handleTimings(rec, req)
	body := rec.Body.String()
	for _, want := range []string{"Generation · flux", "<strong>6.0 s</strong> <small>/ image</small>", "3 jobs", `name="engine" value="gen:flux"`} {
		if !strings.Contains(body, want) {
			t.Errorf("table lacks %q:\n%s", want, body)
		}
	}
}

// A finished song is one sample in songs.
func TestMusicJobReachesLivePerformance(t *testing.T) {
	s, _ := musicServer(t)
	s.bench = benchmark.NewStore(t.TempDir(), nil)
	id := createdID(t, postMusic(s, `{"model":"music","caption":"bright folk","lyrics":"la la","duration":30}`))
	waitMusic(t, s, id, musicSucceeded)
	got := genSamples(t, s, "music", 1)
	if g := got[0]; g.Engine != "gen:music" || g.OutputUnit != genUnitSong || g.Outputs != 1 {
		t.Errorf("sample = %+v", g)
	}
}
