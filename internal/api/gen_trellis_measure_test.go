package api

import (
	"bytes"
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/tmac1973/llama-toolchest/internal/builder"
	"github.com/tmac1973/llama-toolchest/internal/generation"
	"github.com/tmac1973/llama-toolchest/internal/monitor"
)

// fakeTrellisEnv makes this test program act as trellis-server, in the way
// its value names, so the Measure tests start and stop a real process.
const fakeTrellisEnv = "LLAMA_TOOLCHEST_FAKE_TRELLIS"

func init() {
	if mode := os.Getenv(fakeTrellisEnv); mode != "" {
		runFakeTrellis(mode)
		os.Exit(0)
	}
}

// fakeTrellisForm is the file the fake server writes to its temporary
// folder when a request has come in: the form's fields, one per line.
const fakeTrellisForm = "trellis-req-0.txt"

// fakeTrellisBurst is there while the fake server takes more memory in its
// last stage.
const fakeTrellisBurst = "burst"

func runFakeTrellis(mode string) {
	fs := flag.NewFlagSet("trellis-server", flag.ExitOnError)
	host, port := fs.String("host", "", ""), fs.String("port", "", "")
	fs.String("models", "", "")
	fs.String("gpu", "", "")
	fs.Bool("require-gpu", false, "")
	fs.Parse(os.Args[1:])
	http.HandleFunc("/health", func(w http.ResponseWriter, _ *http.Request) { io.WriteString(w, "ok") })
	http.HandleFunc("/generate", func(w http.ResponseWriter, r *http.Request) {
		os.WriteFile(filepath.Join(os.TempDir(), fakeTrellisForm), []byte(trellisFormText(r)), 0o644)
		switch mode {
		case "jobs":
			fakeTrellisJob(w, r)
		case "ok":
			time.Sleep(time.Second)
			w.Write([]byte("glTF model"))
		case "burst":
			// The last stage takes much memory for a moment.
			fmt.Println("[5/7] FlexiDualGrid shape decode -> mesh @res1024")
			time.Sleep(time.Second)
			fmt.Println("[7/7] write model.glb")
			time.Sleep(500 * time.Millisecond)
			mark := filepath.Join(os.TempDir(), fakeTrellisBurst)
			os.WriteFile(mark, nil, 0o644)
			time.Sleep(time.Second)
			os.Remove(mark)
			w.Write([]byte("glTF model"))
		case "hang":
			select {} // like the real one, it does not notice a dropped request
		case "crash":
			fmt.Fprintln(os.Stderr, "ggml.c:42: GGML_ASSERT(ok) failed")
			time.Sleep(100 * time.Millisecond)
			os.Exit(1)
		case "oom":
			fmt.Fprintln(os.Stderr, "[trellis] scheduler failed to allocate graph (out of memory on ROCm0: a 900-node graph needs a 9000 MiB buffer)")
			time.Sleep(100 * time.Millisecond)
			w.WriteHeader(http.StatusInternalServerError)
			io.WriteString(w, `{"error":"3D reconstruction failed"}`)
		}
	})
	if err := http.ListenAndServe(net.JoinHostPort(*host, *port), nil); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

// trellisFormText is a /generate form as text: its fields in the order of
// trellisRequest.fields, and the picture's size.
func trellisFormText(r *http.Request) string {
	if err := r.ParseMultipartForm(32 << 20); err != nil {
		return err.Error()
	}
	var b strings.Builder
	for _, f := range (trellisRequest{}).fields() {
		fmt.Fprintf(&b, "%s=%s\n", f[0], strings.Join(r.MultipartForm.Value[f[0]], ","))
	}
	fmt.Fprintf(&b, "fields=%d\n", len(r.MultipartForm.Value))
	for _, h := range r.MultipartForm.File["image"] {
		fmt.Fprintf(&b, "image=%d bytes\n", h.Size)
	}
	return b.String()
}

// Every field is sent, the GLB comes back, and an error answer gives the
// server's own text, whichever form it has.
func TestRunTrellis(t *testing.T) {
	var got string
	status, answer := http.StatusOK, "glTF model"
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "POST" || r.URL.Path != "/generate" {
			http.NotFound(w, r)
			return
		}
		got = trellisFormText(r)
		w.WriteHeader(status)
		io.WriteString(w, answer)
	}))
	defer srv.Close()

	req := trellisRequest{Image: []byte("picture"), Resolution: 1536, Seed: 7, Faces: 200000, Atlas: 4096, NormalMap: true, Background: "birefnet", UV: "box"}
	glb, err := runTrellis(context.Background(), srv.URL, req)
	if err != nil || string(glb) != "glTF model" {
		t.Fatalf("model = %q, %v", glb, err)
	}
	want := "resolution=1536\nseed=7\nfaces=200000\natlas=4096\nwebp=off\nnormal_map=on\nbg_removal=birefnet\nuv=box\nfields=8\nimage=7 bytes\n"
	if got != want {
		t.Errorf("form:\n%swant:\n%s", got, want)
	}

	for _, c := range []struct {
		status       int
		answer, want string
	}{
		{400, "faces must be an integer >= 100 (or auto)\n", "trellis-server: faces must be an integer >= 100 (or auto)"},
		{500, `{"error":"3D reconstruction failed"}`, "trellis-server: 3D reconstruction failed"},
		{502, "", "trellis-server: HTTP 502"},
	} {
		status, answer = c.status, c.answer
		if _, err := runTrellis(context.Background(), srv.URL, req); err == nil || err.Error() != c.want {
			t.Errorf("answer %d: %v, want %s", c.status, err, c.want)
		}
	}
}

func TestRunTrellisCancel(t *testing.T) {
	release := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		io.Copy(io.Discard, r.Body)
		<-release
	}))
	defer srv.Close()
	defer close(release)
	ctx, cancel := context.WithCancel(context.Background())
	time.AfterFunc(50*time.Millisecond, cancel)
	if _, err := runTrellis(ctx, srv.URL, trellisRequest{}); !errors.Is(err, context.Canceled) {
		t.Errorf("err = %v, want the context's", err)
	}
}

func TestTrellisMeasureSize(t *testing.T) {
	for text, want := range map[string]int{"512": 512, " 1024 ": 1024, "1536": 1536, "": 1024, "768": 0, "2048": 0, "big": 0, "-512": 0} {
		got, err := trellisMeasureSize(htmxReq("POST", "/", url.Values{"resolution": {text}}))
		if (err == nil) != (want > 0) || got.Resolution != want {
			t.Errorf("%q: %+v, %v", text, got, err)
		}
	}
}

// The test model is the one a job gets at that resolution, from the
// complex picture.
func TestMeasureTrellisRequest(t *testing.T) {
	r := measureTrellisRequest(1024)
	if r.Resolution != 1024 || r.Seed != 42 || r.Faces != 300000 || r.Atlas != 2048 || r.WebP || r.NormalMap || r.Background != "auto" || r.UV != "xatlas" {
		t.Errorf("request = %+v", r.fields())
	}
	if !bytes.HasPrefix(r.Image, []byte("\x89PNG")) {
		t.Error("the test picture is not a PNG file")
	}
	if got := measureTimeout(generation.KindTrellis, 0); got != 2*time.Hour {
		t.Errorf("time limit = %v", got)
	}
}

// trellisRun is a server with one 3D instance that runs the fake program in
// the given mode, on a card that shows peak MiB more while the program
// works on a request.
type trellisRun struct {
	*Server
	t   *testing.T
	id  string
	tmp string
}

func newTrellisRun(t *testing.T, mode string, peak int) trellisRun {
	t.Helper()
	s := trellisServer(t)
	hw := vramServer(t)
	s.testHardware, s.cfg.VRAMMarginMiB = hw.testHardware, hw.cfg.VRAMMarginMiB

	bin := filepath.Join(t.TempDir(), "trellis-server")
	script := "#!/bin/sh\nexport " + fakeTrellisEnv + "=" + mode + "\nexec '" + os.Args[0] + "' \"$@\"\n"
	if err := os.WriteFile(bin, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	records := `[{"id":"` + trellisBuildID + `","project":"trellis.cpp","profile":"vulkan","git_ref":"main","git_sha":"6b9d57f000000000000000000000000000000000","status":"success","binary_path":"` + bin + `","commit_count":1}]`
	if err := os.WriteFile(filepath.Join(s.cfg.DataDir, "config", "builds.json"), []byte(records), 0o644); err != nil {
		t.Fatal(err)
	}
	s.builder = builder.NewBuilder(s.cfg.DataDir)

	inst, _ := trellisInstance(t, s, 0)
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	inst.Port = l.Addr().(*net.TCPAddr).Port
	l.Close()
	if err := s.gen.UpdateInstance(inst); err != nil {
		t.Fatal(err)
	}
	r := trellisRun{Server: s, t: t, id: inst.ID, tmp: filepath.Join(generation.InstanceDir(s.cfg.DataDir, inst.ID), "tmp")}
	s.testGPUReadings = func() []monitor.GPUInfo {
		used := 1300
		if r.working() && s.genMgr.IsActive(inst.ID) {
			used += peak
			if _, err := os.Stat(filepath.Join(r.tmp, fakeTrellisBurst)); err == nil {
				used += 26000
			}
		}
		return []monitor.GPUInfo{{Index: 0, VRAMTotalMiB: 32624, VRAMUsedMiB: used}}
	}
	t.Cleanup(func() { s.genMgr.Stop(inst.ID) })
	return r
}

// working says the fake program has got the request.
func (r trellisRun) working() bool {
	_, err := os.Stat(filepath.Join(r.tmp, fakeTrellisForm))
	return err == nil
}

// measure presses Measure and waits for the end, and returns the instance
// and what the row says. during runs once the program works on the request.
func (r trellisRun) measure(form url.Values, during func()) (generation.Instance, measureOutcome) {
	r.t.Helper()
	rec := httptest.NewRecorder()
	r.handleGenMeasure(rec, instanceReq("POST", "/", r.id, "", form))
	if rec.Code != http.StatusOK {
		r.t.Fatalf("measure: %d %s", rec.Code, rec.Body.String())
	}
	deadline := time.Now().Add(60 * time.Second)
	wait := func(what string, done func() bool) {
		for !done() {
			if time.Now().After(deadline) {
				r.t.Fatalf("%s did not happen; log:\n%s", what, strings.Join(r.genMgr.RecentLogs(r.id), "\n"))
			}
			time.Sleep(20 * time.Millisecond)
		}
	}
	if during != nil {
		wait("the test model", r.working)
		during()
	}
	// The mark is cleared before the start that may follow, and the outcome
	// is written after it.
	wait("the end of the measurement", func() bool {
		return !r.genMeasure.get(r.id).At.IsZero() && !r.genMgr.IsMeasuring(r.id)
	})
	inst, err := r.gen.Instance(r.id)
	if err != nil {
		r.t.Fatal(err)
	}
	return inst, r.genMeasure.get(r.id)
}

// mustBeStopped fails unless the program has ended: trellis-server goes on
// with a model after its request is dropped, so Measure must stop it.
func (r trellisRun) mustBeStopped(inst generation.Instance) {
	r.t.Helper()
	if r.genMgr.IsActive(r.id) {
		r.t.Error("the server still runs after the measurement")
	}
	if c, err := net.DialTimeout("tcp", fmt.Sprintf("127.0.0.1:%d", inst.Port), time.Second); err == nil {
		c.Close()
		r.t.Error("the server still answers after the measurement")
	}
}

// Measure from the button to the row, with a real process.
func TestTrellisMeasure(t *testing.T) {
	t.Run("sets the reservation and the limit", func(t *testing.T) {
		t.Parallel()
		r := newTrellisRun(t, "ok", 6000)
		form := ""
		inst, got := r.measure(url.Values{"resolution": {"1024"}, "start": {"1"}}, func() {
			b, _ := os.ReadFile(filepath.Join(r.tmp, fakeTrellisForm))
			form = string(b)
		})
		if got.Err != "" || got.Note != "Measured for resolution 1024: Peak 5.9 GiB (estimated from the whole GPU's use). Reservation set to 12.0 GiB. It is above the peak because a solid object needs more memory than the test character. Started." {
			t.Errorf("outcome = %+v", got)
		}
		if inst.ReservedMiB != 12288 || inst.MeasuredSuggestedMiB != 12288 || inst.MeasuredPeakMiB != 6000 || inst.MeasuredResolution != 1024 {
			t.Errorf("instance = %+v", inst)
		}
		want := fmt.Sprintf("resolution=1024\nseed=42\nfaces=300000\natlas=2048\nwebp=off\nnormal_map=off\nbg_removal=auto\nuv=xatlas\nfields=8\nimage=%d bytes\n", len(generation.TrellisMeasureImage))
		if form != want {
			t.Errorf("form:\n%swant:\n%s", form, want)
		}
		// Start asked for the measurement, so the instance runs now, and
		// the start has emptied its temporary folder.
		if !r.genMgr.IsActive(r.id) || r.working() {
			t.Errorf("active = %v, old files = %v", r.genMgr.IsActive(r.id), r.working())
		}
		// A second start must not take the folder from under the server.
		keep := filepath.Join(r.tmp, "job.png")
		if err := os.WriteFile(keep, nil, 0o644); err != nil {
			t.Fatal(err)
		}
		if err := r.startGenInstance(r.id); err == nil || !strings.Contains(err.Error(), "is already") {
			t.Errorf("second start = %v", err)
		}
		if _, err := os.Stat(keep); err != nil {
			t.Errorf("a second start emptied the folder of a running server: %v", err)
		}
	})

	t.Run("does not count the last stage", func(t *testing.T) {
		t.Parallel()
		r := newTrellisRun(t, "burst", 6000)
		burst := make(chan bool, 1)
		inst, got := r.measure(url.Values{"resolution": {"1536"}}, func() {
			for deadline := time.Now().Add(20 * time.Second); time.Now().Before(deadline); time.Sleep(20 * time.Millisecond) {
				if s := r.testGPUReadings(); s[0].VRAMUsedMiB > 30000 {
					burst <- true
					return
				}
			}
			burst <- false
		})
		if !<-burst {
			t.Fatal("the test server did not take more memory")
		}
		if got.Err != "" || inst.MeasuredPeakMiB != 6000 || inst.ReservedMiB != 8704 || inst.MeasuredResolution != 1536 {
			t.Errorf("outcome = %+v, instance = %+v", got, inst)
		}
	})

	t.Run("stops a model that needs too much", func(t *testing.T) {
		t.Parallel()
		r := newTrellisRun(t, "hang", 31000)
		inst, got := r.measure(url.Values{"resolution": {"1536"}}, nil)
		if got.Err != "resolution 1536 needed more than 30.3 GiB, more than the 28.1 GiB this card can give the instance; measure a smaller resolution" {
			t.Errorf("outcome = %+v", got)
		}
		if inst.ReservedMiB != 0 || inst.MeasuredResolution != 0 || len(inst.MeasurePoints) != 0 {
			t.Errorf("instance = %+v", inst)
		}
		r.mustBeStopped(inst)
	})

	t.Run("stops at the time limit", func(t *testing.T) {
		t.Parallel()
		r := newTrellisRun(t, "hang", 6000)
		r.testMeasureTimeout = 6 * time.Second
		inst, got := r.measure(nil, nil)
		if got.Err != "the test model was not finished after 0 minutes (it reached 5.9 GiB before it stopped)" {
			t.Errorf("outcome = %+v", got)
		}
		r.mustBeStopped(inst)
	})

	t.Run("says when the user stopped it", func(t *testing.T) {
		t.Parallel()
		r := newTrellisRun(t, "hang", 0)
		inst, got := r.measure(nil, func() { r.genMgr.Stop(r.id) })
		if got.Err != "the instance was stopped during the test model" {
			t.Errorf("outcome = %+v", got)
		}
		r.mustBeStopped(inst)
	})

	t.Run("says when the server crashed", func(t *testing.T) {
		t.Parallel()
		r := newTrellisRun(t, "crash", 0)
		inst, got := r.measure(nil, nil)
		if got.Err != "trellis-server crashed during the test model (ggml.c:42: GGML_ASSERT(ok) failed); its log on the Server page says more" {
			t.Errorf("outcome = %+v", got)
		}
		r.mustBeStopped(inst)
	})

	t.Run("says when the memory ran out", func(t *testing.T) {
		t.Parallel()
		r := newTrellisRun(t, "oom", 0)
		inst, got := r.measure(url.Values{"resolution": {"512"}}, nil)
		if got.Err != "the GPU memory ran out at resolution 512; free memory on this GPU, or move the instance to a larger one" {
			t.Errorf("outcome = %+v", got)
		}
		r.mustBeStopped(inst)
	})
}

func TestTrellisMeasureRefusesOtherResolutions(t *testing.T) {
	s := trellisServer(t)
	inst, _ := trellisInstance(t, s, 0)
	rec := httptest.NewRecorder()
	s.handleGenMeasure(rec, instanceReq("POST", "/", inst.ID, "", url.Values{"resolution": {"768"}}))
	if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), "must be 512, 1024 or 1536") || s.genMgr.IsMeasuring(inst.ID) {
		t.Errorf("measure at 768: %d %s", rec.Code, rec.Body.String())
	}
}

// A 3D measurement always applies, inside the room of the card.
func TestApplyMeasurementTrellis(t *testing.T) {
	s := vramServer(t)
	set := generation.ModelSet{Kind: generation.KindTrellis}
	at := func(n int) generation.VideoSize { return generation.VideoSize{Resolution: n} }

	inst := generation.Instance{ID: "g", GPU: 0, Enabled: true, ReservedMiB: 6656, MeasuredSuggestedMiB: 6656, MeasuredResolution: 1024, MeasuredPeakMiB: 13700}
	got, err := s.applyMeasurement(inst, set, at(1536), 0, 28000, true)
	if res, ok := generation.TrellisLimit(got); err != nil || got.ReservedMiB != 19456 || got.MeasuredSuggestedMiB != 19456 || res != 1536 || !ok {
		t.Errorf("measured again: %+v, %v", got, err)
	}

	// Near the room: the reservation is capped at it.
	got, err = s.applyMeasurement(inst, set, at(1536), 0, 13500, true)
	if err != nil || got.ReservedMiB != 13500 || got.MeasuredResolution != 1536 {
		t.Errorf("capped: %+v, %v", got, err)
	}
	want := "Peak 13.4 GiB. Reservation capped at 13.2 GiB, all this card can give the instance. The peak is 0.2 GiB above it, within the 1.0 GiB that Measure allows. A solid object can need more than that, and its job then fails."
	if note := measureNote(6656, got, false, false); note != want {
		t.Errorf("note = %q, want %q", note, want)
	}

	// Above it: refused, and the last measurement stays.
	got, err = s.applyMeasurement(inst, set, at(1536), 0, 10240, true)
	if err == nil || err.Error() != "resolution 1536 needs about 13.4 GiB, but this card can give the instance 10.0 GiB; measure a smaller resolution" {
		t.Errorf("over the room: %v", err)
	}
	if got.ReservedMiB != 6656 || got.MeasuredResolution != 1024 || !got.Enabled {
		t.Errorf("over the room: %+v", got)
	}
	inst.ReservedMiB = 0
	got, err = s.applyMeasurement(inst, set, at(512), 0, 10240, true)
	if err == nil || !strings.HasSuffix(err.Error(), "; free memory on this GPU, or move the instance to a larger one") || got.Enabled {
		t.Errorf("over the room at 512: %+v, %v", got, err)
	}
}

func TestMeasureAbortTrellis(t *testing.T) {
	st := measureRunState{peak: 14541, room: 13312, sawBusy: true, quiet: time.Minute, size: videoSizeText(generation.VideoSize{Resolution: 1536}, generation.ModelSet{}), stage: "during sampling", resolution: 1536}
	if err := measureAbort(st); err == nil || err.Error() != "resolution 1536 needed more than 14.2 GiB, more than the 13.0 GiB this card can give the instance; measure a smaller resolution" {
		t.Errorf("over the room: %v", err)
	}
	st.size, st.resolution = "resolution 512", 512
	if err := measureAbort(st); err == nil || !strings.HasSuffix(err.Error(), "; free memory on this GPU, or move the instance to a larger one") {
		t.Errorf("over the room at 512: %v", err)
	}
	st.peak, st.quiet = 6000, measureStuckAfter+time.Second
	if err := measureAbort(st); err == nil || err.Error() != "the test model stopped making progress: the GPU was idle and the server wrote nothing for 5 minutes; its log on the Server page says more" {
		t.Errorf("stuck: %v", err)
	}
	st.quiet = time.Minute
	if err := measureAbort(st); err != nil {
		t.Errorf("a run within its room was stopped: %v", err)
	}
}

// The row shows the limit in its three states, and its buttons open the
// dialog at the last measured resolution.
func TestTrellisRowLimit(t *testing.T) {
	s := trellisServer(t)
	inst, _ := trellisInstance(t, s, 0)
	row := func(edit func(*generation.Instance)) string {
		t.Helper()
		if err := s.gen.EditInstance(inst.ID, edit); err != nil {
			t.Fatal(err)
		}
		rec := httptest.NewRecorder()
		s.genInstancesChanged(rec, instanceReq("GET", "/", "", "", nil))
		return rec.Body.String()
	}
	const tooltip = "The highest resolution of this instance's jobs."

	out := row(func(*generation.Instance) {})
	if strings.Contains(out, tooltip) || strings.Count(out, `data-resolution="1024"`) != 2 || strings.Count(out, "openGenMeasureTrellis(this)") != 2 || !strings.Contains(out, `data-start="1"`) {
		t.Errorf("new instance:\n%s", out)
	}
	out = row(func(i *generation.Instance) { i.ReservedMiB = 8192 })
	if !strings.Contains(out, tooltip) || !strings.Contains(out, ">512 only<") || strings.Contains(out, `data-start="1"`) || strings.Contains(out, "sd-server stays within") {
		t.Errorf("reservation set by hand:\n%s", out)
	}
	out = row(func(i *generation.Instance) {
		i.ReservedMiB, i.MeasuredSuggestedMiB, i.MeasuredPeakMiB, i.MeasuredResolution = 15360, 15360, 13700, 1536
	})
	if !strings.Contains(out, ">measured for up to 1536<") || !strings.Contains(out, `data-resolution="1536"`) || !strings.Contains(out, "trellis-server has no limit.") {
		t.Errorf("measured:\n%s", out)
	}
}

// Another set makes the measured resolution void.
func TestEditClearsMeasuredResolution(t *testing.T) {
	s := trellisServer(t)
	inst, _ := trellisInstance(t, s, 0)
	inst.ReservedMiB, inst.MeasuredSuggestedMiB, inst.MeasuredPeakMiB, inst.MeasuredResolution = 6656, 6656, 6000, 1024
	if err := s.gen.UpdateInstance(inst); err != nil {
		t.Fatal(err)
	}
	rec := httptest.NewRecorder()
	s.handleGenEditInstance(rec, instanceReq("PUT", "/", inst.ID, "", url.Values{
		"model_set": {inst.ModelSetID}, "gpu": {"0"}, "build": {trellisBuildID}, "extra_args": {"--verbose"}}))
	got, _ := s.gen.Instance(inst.ID)
	if rec.Code != http.StatusOK || got.MeasuredResolution != 0 || got.ReservedMiB != 0 {
		t.Errorf("after the edit: %d %s %+v", rec.Code, rec.Body.String(), got)
	}
}
