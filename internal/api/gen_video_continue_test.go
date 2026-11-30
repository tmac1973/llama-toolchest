package api

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/tmac1973/llama-toolchest/internal/generation"
	"github.com/tmac1973/llama-toolchest/internal/process"
	"github.com/tmac1973/llama-toolchest/internal/videofile"
)

// ltxServer is an instanceServer with a running LTX-2.5 instance "ltx"
// whose sd-server is the fake f. The fake "makes" the 8-frame MJPEG
// fixture (64x64, 16 fps, float stereo sound).
func ltxServer(t *testing.T, f *fakeDGL) *Server {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("shell-script fake")
	}
	fastPoll(t)
	s := instanceServer(t)
	if err := s.gen.AddModelSet(generation.ModelSet{ID: "ltx", Name: "LTX-2.5 distilled", Kind: generation.KindVideo, Recipe: "ltx25-dev", Complete: true,
		Capabilities: []string{generation.CapText, generation.CapStartImage, generation.CapEndImage},
		LaunchArgs:   []string{"--steps", "8", "--cfg-scale", "1", "--sampling-method", "euler", "--diffusion-fa"},
		DefaultWidth: 64, DefaultHeight: 64, DefaultFrames: 9, DefaultFPS: 16, MaxFrames: 121, MaxWidth: 1280, MaxHeight: 720,
		Components: []generation.Component{
			{Slot: "diffusion_model", Path: "/m/ltx.gguf"}, {Slot: "llm", Path: "/m/te.safetensors"},
			{Slot: "vae", Path: "/m/vae.safetensors"}, {Slot: "audio_vae", Path: "/m/audio.safetensors"},
		}}); err != nil {
		t.Fatal(err)
	}
	u, _ := url.Parse(f.srv.URL)
	port, _ := strconv.Atoi(u.Port())
	addInstance(t, s, generation.Instance{ID: "ltx", ModelSetID: "ltx", Port: port, Enabled: true, ReservedMiB: 24576,
		MeasuredSuggestedMiB: 24576, MeasuredFrames: 121, MeasuredWidth: 1280, MeasuredHeight: 720})
	f.workDir = generation.InstanceDir(s.cfg.DataDir, "ltx")
	clip, err := os.ReadFile(filepath.Join("..", "videofile", "testdata", "mjpeg-f32-64x64-8f.avi"))
	if err != nil {
		t.Fatal(err)
	}
	f.output = clip
	f.result = `{"type":"dict","outputs":[{"name":"frames","value":8},{"name":"height","value":64},{"name":"width","value":64}],"media":[]}`
	bin := filepath.Join(t.TempDir(), "fake")
	os.WriteFile(bin, []byte("#!/bin/sh\nexec sleep 30\n"), 0o755)
	if err := s.genMgr.Start("ltx", generation.KindVideo, process.SupervisorConfig{
		Name: "ltx", BinaryPath: bin, Env: os.Environ(), HealthURL: f.srv.URL + "/v1/models", HealthInterval: 20 * time.Millisecond,
	}); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.genMgr.Stop("ltx") })
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := s.genMgr.WaitRunning(ctx, "ltx"); err != nil {
		t.Fatal(err)
	}
	return s
}

func probePath(t *testing.T, path string) videofile.Info {
	t.Helper()
	info, err := probeFile(path)
	if err != nil {
		t.Fatalf("%s: %v", filepath.Base(path), err)
	}
	return info
}

func TestVideoKeepAndContinue(t *testing.T) {
	f := newFakeDGL(t)
	s := ltxServer(t, f)

	// A kept first job: toolchest's script, not sd-server's video route.
	first := createVideoJobID(t, s, videoReq("/v1/videos/jobs", `{"prompt":"a man walks","keep_latent":true,"frames":9}`))
	a := waitVideoJob(t, s, first)
	if a.Status != jobSucceeded {
		t.Fatalf("first job: %s %s", a.Status, a.Error)
	}
	if a.Video == nil || !a.Video.Kept || a.Video.Format != "avi" || a.Video.MimeType != "video/x-msvideo" || a.Video.SegmentURL != "" {
		t.Fatalf("first video = %+v", a.Video)
	}
	if a.Request.Frames != 9 || !a.Request.KeepLatent || a.Request.OutputFormat != "avi" {
		t.Errorf("first request = %+v", a.Request)
	}
	src := f.sources[0]
	for _, want := range []string{`prompt = "a man walks"`, `output_path = "output/` + first + `.avi"`, `latent_path = "output/` + first + `.npy"`} {
		if !strings.Contains(src, want) {
			t.Errorf("first script lacks %s", want)
		}
	}
	if strings.Contains(src, "tail_path = ") {
		t.Error("a first job's script has a tail")
	}
	for _, p := range []string{a.path, a.clip, a.latent} {
		if _, err := os.Stat(p); err != nil {
			t.Errorf("first job file: %v", err)
		}
	}

	// A continuation of it.
	second := createVideoJobID(t, s, videoReq("/v1/videos/jobs", `{"prompt":"he keeps walking","continue_from":"`+first+`","overlap_frames":1,"frames":9}`))
	b := waitVideoJob(t, s, second)
	if b.Status != jobSucceeded {
		t.Fatalf("continuation: %s %s", b.Status, b.Error)
	}
	src = f.sources[1]
	for _, want := range []string{`tail_path = "input/` + second + `.tail.avi"`, `source_latent_path = "input/` + second + `.source.npy"`, "source_frames = 8", "overlap_frames = 1"} {
		if !strings.Contains(src, want) {
			t.Errorf("continuation script lacks %s", want)
		}
	}
	// The tail the script loads: the source clip's last frame, no sound.
	tail := filepath.Join(t.TempDir(), "tail.avi")
	os.WriteFile(tail, f.inputs[len(f.inputs)-1], 0o644)
	if info := probePath(t, tail); info.Frames != 1 || info.HasAudio {
		t.Errorf("tail = %+v", info)
	}
	// Joined: A's 8 frames and B's 7 new ones; the new part alone.
	if info := probePath(t, b.path); info.Frames != 15 || !info.HasAudio {
		t.Errorf("joined = %+v", info)
	}
	if info := probePath(t, b.segment); info.Frames != 7 || !info.HasAudio {
		t.Errorf("segment = %+v", info)
	}
	if b.Video.Frames != 15 || b.Video.SegmentFrames != 7 || b.Video.SegmentURL != "/v1/videos/jobs/"+second+"/segment" || !b.Video.Kept {
		t.Errorf("continuation video = %+v", b.Video)
	}
	rec := serve(s, httptest.NewRequest("GET", "/v1/videos/jobs/"+second+"/segment", nil))
	if rec.Code != http.StatusOK || rec.Header().Get("Content-Type") != "video/x-msvideo" {
		t.Errorf("segment: HTTP %d %s", rec.Code, rec.Header().Get("Content-Type"))
	}
	rec = serve(s, httptest.NewRequest("GET", "/v1/videos/jobs/"+first+"/segment", nil))
	if rec.Code != http.StatusConflict {
		t.Errorf("a first job's segment: HTTP %d, want 409", rec.Code)
	}

	// Nothing left in the work folders, and no source links.
	for _, d := range []string{"input", "output"} {
		if !dirEmpty(t, filepath.Join(f.workDir, d)) {
			t.Errorf("%s folder not empty", d)
		}
	}
	if links, _ := filepath.Glob(filepath.Join(s.videoDir(), second+".src-*")); len(links) != 0 {
		t.Errorf("source links left: %v", links)
	}

	// Deleting the first job does not touch the continuation; it can be
	// continued in turn; deleting it removes all its files.
	rec = serve(s, httptest.NewRequest("DELETE", "/v1/videos/jobs/"+first, nil))
	if rec.Code >= 300 {
		t.Fatalf("delete: HTTP %d", rec.Code)
	}
	third := createVideoJobID(t, s, videoReq("/v1/videos/jobs", `{"prompt":"and on","continue_from":"`+second+`","overlap_frames":1,"frames":9}`))
	if c := waitVideoJob(t, s, third); c.Status != jobSucceeded || c.Video.Frames != 22 {
		t.Fatalf("third: %s %s %+v", c.Status, c.Error, c.Video)
	}
	files := []string{b.path, b.clip, b.latent, b.segment}
	serve(s, httptest.NewRequest("DELETE", "/v1/videos/jobs/"+second, nil))
	for _, p := range files {
		if _, err := os.Stat(p); err == nil {
			t.Errorf("%s left after delete", filepath.Base(p))
		}
	}
}

func TestVideoContinueRefusals(t *testing.T) {
	f := newFakeDGL(t)
	s := ltxServer(t, f)
	kept := createVideoJobID(t, s, videoReq("/v1/videos/jobs", `{"prompt":"a","keep_latent":true}`))
	waitVideoJob(t, s, kept)

	cases := []struct {
		name, body string
		status     int
		code       string
	}{
		{"webm with keep", `{"prompt":"a","keep_latent":true,"output_format":"webm"}`, 400, "bad_value"},
		{"avi without keep", `{"prompt":"a","output_format":"avi"}`, 400, "bad_value"},
		{"end image", `{"prompt":"a","keep_latent":true,"start_image":"aGk=","end_image":"aGk="}`, 400, "input_not_supported"},
		{"start image on a continuation", `{"prompt":"a","continue_from":"` + kept + `","start_image":"aGk="}`, 400, "bad_value"},
		{"overlap without continue", `{"prompt":"a","keep_latent":true,"overlap_frames":9}`, 400, "bad_value"},
		{"unknown source", `{"prompt":"a","continue_from":"nope"}`, 404, "source_not_found"},
		{"other size", `{"prompt":"a","continue_from":"` + kept + `","size":"128x96"}`, 400, "source_mismatch"},
		{"other fps", `{"prompt":"a","continue_from":"` + kept + `","fps":24}`, 400, "source_mismatch"},
		{"overlap not 1+8k", `{"prompt":"a","continue_from":"` + kept + `","overlap_frames":4,"frames":17}`, 400, "bad_value"},
		{"overlap over the source", `{"prompt":"a","continue_from":"` + kept + `","overlap_frames":9,"frames":17}`, 400, "bad_value"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			rec := serve(s, videoReq("/v1/videos/jobs", c.body))
			var out struct {
				Error struct{ Code string } `json:"error"`
			}
			json.Unmarshal(rec.Body.Bytes(), &out)
			if rec.Code != c.status || out.Error.Code != c.code {
				t.Errorf("HTTP %d %s, want %d %s", rec.Code, rec.Body, c.status, c.code)
			}
		})
	}
	if links, _ := filepath.Glob(filepath.Join(s.videoDir(), "*.src-*")); len(links) != 0 {
		t.Errorf("refused continuations left source links: %v", links)
	}
}

// A job that did not keep its latent cannot be continued, and a set that
// cannot continue refuses keep_latent.
func TestVideoContinueNotKept(t *testing.T) {
	vf := newFakeVidServer(t, 0, "completed")
	s := videoServer(t, vf)
	rec := serve(s, videoReq("/v1/videos/jobs", `{"prompt":"a","keep_latent":true}`))
	if rec.Code != 400 || !strings.Contains(rec.Body.String(), "input_not_supported") {
		t.Errorf("keep on Wan: HTTP %d %s", rec.Code, rec.Body)
	}
	id := createVideoJobID(t, s, videoReq("/v1/videos/jobs", `{"prompt":"a"}`))
	waitVideoJob(t, s, id)
	rec = serve(s, videoReq("/v1/videos/jobs", `{"prompt":"a","continue_from":"`+id+`"}`))
	if rec.Code != 400 || !strings.Contains(rec.Body.String(), "input_not_supported") {
		t.Errorf("continue on Wan: HTTP %d %s", rec.Code, rec.Body)
	}
}

// v1VideoModel returns /v1/models' entry for instance id.
func v1VideoModel(t *testing.T, s *Server, id string) (caps []string, video map[string]any) {
	t.Helper()
	rec := serve(s, httptest.NewRequest("GET", "/v1/models", nil))
	var out struct {
		Data []struct {
			ID   string `json:"id"`
			Meta struct {
				Capabilities []string       `json:"capabilities"`
				Video        map[string]any `json:"video"`
			} `json:"meta"`
		} `json:"data"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	for _, m := range out.Data {
		if m.ID == id {
			return m.Meta.Capabilities, m.Meta.Video
		}
	}
	t.Fatalf("no %s in /v1/models", id)
	return nil, nil
}

func TestV1ModelsContinue(t *testing.T) {
	// LTX-2.5 on a build with DGL: the capability and its meta.
	s := ltxServer(t, newFakeDGL(t))
	useSDBuild(t, s, "--steps N\n  --dgl-dir DIR  Web UI script directory\n")
	caps, video := v1VideoModel(t, s, "ltx")
	if !slices.Contains(caps, generation.CapContinue) {
		t.Errorf("capabilities = %v, want continue", caps)
	}
	cont, _ := video["continue"].(map[string]any)
	if cont["overlap_frames"] != float64(25) || cont["overlap_step"] != float64(8) || fmt.Sprint(cont["formats"]) != "[avi]" {
		t.Errorf("meta.video.continue = %v", video["continue"])
	}

	// A Wan set never has it.
	ws := videoServer(t, newFakeVidServer(t, 0, "completed"))
	useSDBuild(t, ws, "--steps N\n  --dgl-dir DIR  Web UI script directory\n")
	caps, video = v1VideoModel(t, ws, "ti2v")
	if slices.Contains(caps, generation.CapContinue) || video["continue"] != nil {
		t.Errorf("Wan: capabilities %v, continue %v", caps, video["continue"])
	}
}

// LTX-2.5 on a build without DGL cannot keep or continue: no capability,
// and keep_latent is refused before anything is queued.
func TestContinueNeedsDGLBuild(t *testing.T) {
	s := ltxServer(t, newFakeDGL(t))
	useSDBuild(t, s, "--steps N\n  --hires-upscalers-dir DIR\n")
	caps, video := v1VideoModel(t, s, "ltx")
	if slices.Contains(caps, generation.CapContinue) || video["continue"] != nil {
		t.Errorf("old build: capabilities %v, continue %v", caps, video["continue"])
	}
	rec := serve(s, videoReq("/v1/videos/jobs", `{"prompt":"a","keep_latent":true}`))
	if rec.Code != http.StatusServiceUnavailable || !strings.Contains(rec.Body.String(), "DGL") {
		t.Errorf("keep on an old build: HTTP %d %s", rec.Code, rec.Body)
	}
	if n := len(s.genVideoJobs.list(nil)); n != 0 {
		t.Errorf("%d jobs queued", n)
	}
}

func TestContinueSteps(t *testing.T) {
	n := func(v int) *int { return &v }
	// Loading counts tensors, not steps.
	kept := &continueSteps{total: 8}
	if p := kept.next(dglProgress{Stage: "loading", Completed: n(1284), Total: n(1284)}); p.Step != 0 || p.TotalSteps != 0 || p.Stage != "loading" {
		t.Errorf("loading = %+v", p)
	}
	if p := kept.next(dglProgress{Stage: "sampling", Completed: n(3), Total: n(8)}); p.Step != 3 || p.TotalSteps != 8 {
		t.Errorf("kept sampling = %+v", p)
	}
	// A continuation: eight one-step calls, numbered as passes. The pass
	// is in every report, also between calls and after sampling.
	cont := &continueSteps{split: true, total: 8}
	if p := cont.next(dglProgress{Stage: "loading", Completed: n(10), Total: n(10)}); p.Step != 0 || p.TotalSteps != 0 {
		t.Errorf("before sampling = %+v", p)
	}
	for pass := 1; pass <= 8; pass++ {
		if p := cont.next(dglProgress{Stage: "preparing", Pass: pass}); p.Step != pass || p.TotalSteps != 8 || p.Stage != "preparing" {
			t.Fatalf("pass %d = %+v", pass, p)
		}
	}
	if p := cont.next(dglProgress{Stage: "vae_decode", Pass: 8}); p.Step != 8 || p.TotalSteps != 8 {
		t.Errorf("after sampling = %+v, want 8/8", p)
	}
}

func TestRoundContinueFrames(t *testing.T) {
	for in, want := range map[int]int{1: 1, 8: 1, 9: 9, 16: 9, 97: 97, 100: 97, 121: 121} {
		if got := roundContinueFrames(in); got != want {
			t.Errorf("roundContinueFrames(%d) = %d, want %d", in, got, want)
		}
	}
}

// A kept job read back after a restart keeps its files, so it can still be
// continued; a continuation that had not finished drops its source links.
func TestVideoContinueRestore(t *testing.T) {
	dir, out := t.TempDir(), t.TempDir()
	file := func(name string) string {
		p := filepath.Join(out, name)
		os.WriteFile(p, []byte("x"), 0o644)
		return p
	}
	now := time.Now()
	kept := &videoJob{genJob: genJob{ID: "kept", Status: jobSucceeded, Submitted: now, Finished: &now},
		Video: &videoJobVideo{Kept: true}, path: file("kept.avi"), clip: file("kept.clip.avi"), latent: file("kept.npy")}
	running := &videoJob{genJob: genJob{ID: "cont", Status: jobRunning, Submitted: now},
		cont: &videoContinue{SourceClip: file("cont.src-clip.avi"), SourceLatent: file("cont.src-latent.npy"), SourceJoined: file("cont.src-joined.avi")}}
	var m jobStore[videoJob]
	if err := m.open(dir, out, now); err != nil {
		t.Fatal(err)
	}
	m.add(kept)
	m.add(running)
	var m2 jobStore[videoJob]
	if err := m2.open(dir, out, time.Now()); err != nil {
		t.Fatal(err)
	}
	j, ok := m2.view("kept")
	if !ok || j.Video == nil || !j.Video.Kept || j.clip != kept.clip || j.latent != kept.latent || j.path != kept.path {
		t.Errorf("restored kept job = %+v (clip %q latent %q)", j, j.clip, j.latent)
	}
	if c, _ := m2.view("cont"); c.Status != jobFailed {
		t.Errorf("restored continuation is %s, want failed", c.Status)
	}
	for _, p := range running.cont.files() {
		if _, err := os.Stat(p); err == nil {
			t.Errorf("%s left after restore", filepath.Base(p))
		}
	}
}
