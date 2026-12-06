package api

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/tmac1973/llama-toolchest/internal/generation"
)

// Tests do not depend on ffmpeg on the machine: the check passes unless a
// test says otherwise (noFFmpeg).
func init() { checkWebMSound = func(context.Context) error { return nil } }

// noFFmpeg makes the ffmpeg check fail for one test.
func noFFmpeg(t *testing.T) {
	t.Helper()
	old := checkWebMSound
	t.Cleanup(func() { checkWebMSound = old })
	checkWebMSound = func(context.Context) error {
		return errors.New("a WebM video with sound needs ffmpeg, and it was not found")
	}
}

// soundSet adds an LTX-like set (it has an audio VAE) to the ti2v instance.
func soundSet(t *testing.T, s *Server) {
	t.Helper()
	set, err := s.gen.ModelSet("ti2v")
	if err != nil {
		t.Fatal(err)
	}
	set.Components = append(set.Components, generation.Component{Slot: "audio_vae", Path: "/m/audio.safetensors"})
	if err := s.gen.UpdateModelSet(set); err != nil {
		t.Fatal(err)
	}
}

func TestVideoJobWebMSoundNeedsFFmpeg(t *testing.T) {
	f := newFakeVidServer(t, 2, "completed")
	s := videoServer(t, f)
	soundSet(t, s)
	noFFmpeg(t)

	rec := serve(s, videoReq("/v1/videos/jobs", `{"prompt":"a calm sea"}`))
	if rec.Code != http.StatusServiceUnavailable || !strings.Contains(rec.Body.String(), "ffmpeg_missing") || !strings.Contains(rec.Body.String(), "webp") {
		t.Fatalf("WebM with sound: HTTP %d %s, want 503 ffmpeg_missing naming webp", rec.Code, rec.Body)
	}
	if f.body != nil {
		t.Errorf("sd-server got a request: %v", f.body)
	}
	// A silent WebP needs no ffmpeg.
	id := createVideoJobID(t, s, videoReq("/v1/videos/jobs", `{"prompt":"a calm sea","output_format":"webp"}`))
	if j := waitVideoJob(t, s, id); j.Status != jobSucceeded {
		t.Errorf("WebP job = %+v", j)
	}
}

func TestVideoJobSilentSetNeedsNoFFmpeg(t *testing.T) {
	f := newFakeVidServer(t, 2, "completed")
	s := videoServer(t, f)
	noFFmpeg(t)
	id := createVideoJobID(t, s, videoReq("/v1/videos/jobs", `{"prompt":"a calm sea"}`))
	if j := waitVideoJob(t, s, id); j.Status != jobSucceeded {
		t.Errorf("job = %+v", j)
	}
}

func TestMeasureSoundSetNeedsFFmpeg(t *testing.T) {
	f := newFakeVidServer(t, 2, "completed")
	s := videoServer(t, f)
	soundSet(t, s)
	noFFmpeg(t)
	rec := serve(s, httptest.NewRequest("POST", "/api/gen/instances/ti2v/measure", nil))
	if rec.Code != http.StatusConflict || !strings.Contains(rec.Body.String(), "Cannot measure") || !strings.Contains(rec.Body.String(), "ffmpeg") {
		t.Fatalf("HTTP %d %s, want 409 naming ffmpeg", rec.Code, rec.Body)
	}
	if s.genMgr.IsMeasuring("ti2v") {
		t.Error("the measurement started")
	}
}
