package api

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/tmac1973/llama-toolchest/internal/endpoints"
	"github.com/tmac1973/llama-toolchest/internal/process"
)

// mediaRequest is one request the fake media upstream got.
type mediaRequest struct {
	Method, Path, Auth, ContentType, BodyHash string
}

// fakeMedia is an OpenAI-compatible server for the media routes: it
// records each request with a hash of its body, makes video job
// "vid_1", and echoes a realtime session.
type fakeMedia struct {
	srv *httptest.Server
	mu  sync.Mutex
	got []mediaRequest
}

func newFakeMedia(t *testing.T) *fakeMedia {
	t.Helper()
	f := &fakeMedia{}
	f.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/v1/realtime" {
			f.record(r, nil)
			conn, brw, err := http.NewResponseController(w).Hijack()
			if err != nil {
				return
			}
			defer conn.Close()
			brw.WriteString("HTTP/1.1 101 Switching Protocols\r\nUpgrade: websocket\r\nConnection: Upgrade\r\nSec-WebSocket-Accept: x\r\n\r\n")
			brw.Flush()
			io.Copy(conn, brw)
			return
		}
		body, _ := io.ReadAll(r.Body)
		f.record(r, body)
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.Method == http.MethodPost && r.URL.Path == "/v1/videos":
			fmt.Fprint(w, `{"id":"vid_1","status":"queued"}`)
		case r.URL.Path == "/v1/videos/vid_1/content":
			w.Header().Set("Content-Type", "video/mp4")
			fmt.Fprint(w, "MP4DATA")
		case r.URL.Path == "/v1/videos/vid_1":
			fmt.Fprint(w, `{"id":"vid_1","status":"completed"}`)
		default:
			fmt.Fprint(w, `{"ok":true}`)
		}
	}))
	t.Cleanup(f.srv.Close)
	return f
}

func (f *fakeMedia) record(r *http.Request, body []byte) {
	sum := sha256.Sum256(body)
	f.mu.Lock()
	defer f.mu.Unlock()
	f.got = append(f.got, mediaRequest{r.Method, r.URL.Path, r.Header.Get("Authorization"), r.Header.Get("Content-Type"), hex.EncodeToString(sum[:])})
}

func (f *fakeMedia) requests() []mediaRequest {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]mediaRequest(nil), f.got...)
}

// mediaServer is a test server with an endpoint "media" that routes the
// model "painter" to a fake media upstream with the key "media-key".
func mediaServer(t *testing.T) (*Server, *fakeMedia) {
	t.Helper()
	s := newTestServer(t)
	var err error
	if s.endpoints, err = endpoints.Load(s.cfg.DataDir); err != nil {
		t.Fatal(err)
	}
	f := newFakeMedia(t)
	if _, err := s.endpoints.Put(endpoints.Endpoint{ID: "media", BaseURL: f.srv.URL + "/v1", APIKey: "media-key", Models: []string{"painter"}}, false); err != nil {
		t.Fatal(err)
	}
	return s, f
}

func mediaCall(s *Server, method, path, contentType string, body []byte) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, path, bytes.NewReader(body))
	if contentType != "" {
		req.Header.Set("Content-Type", contentType)
	}
	req.Header.Set("Authorization", "Bearer toolchest-key")
	rec := httptest.NewRecorder()
	s.buildRouter().ServeHTTP(rec, req)
	return rec
}

// multipartBody is a form with a file part before the model field, so
// the model is found after the file's bytes.
func multipartBody(t *testing.T, model string, file []byte) (string, []byte) {
	t.Helper()
	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)
	fw, _ := mw.CreateFormFile("file", "clip.wav")
	fw.Write(file)
	mw.WriteField("model", model)
	mw.Close()
	return mw.FormDataContentType(), buf.Bytes()
}

func hashOf(b []byte) string {
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}

// An image request for a routed model goes to the upstream with its own
// key and the body unchanged, JSON or multipart; the generation backends
// get nothing (they are off here, which would answer 404).
func TestUpstreamImages(t *testing.T) {
	s, f := mediaServer(t)
	body := []byte(`{"model":"painter","prompt":"a red fox"}`)
	rec := mediaCall(s, "POST", "/v1/images/generations", "application/json", body)
	if rec.Code != http.StatusOK {
		t.Fatalf("generation: %d %s", rec.Code, rec.Body)
	}
	ct, form := multipartBody(t, "painter", bytes.Repeat([]byte("png"), 5000))
	if rec := mediaCall(s, "POST", "/v1/images/edits", ct, form); rec.Code != http.StatusOK {
		t.Fatalf("edit: %d %s", rec.Code, rec.Body)
	}
	got := f.requests()
	if len(got) != 2 || got[0].Path != "/v1/images/generations" || got[0].BodyHash != hashOf(body) ||
		got[1].Path != "/v1/images/edits" || got[1].BodyHash != hashOf(form) || got[1].ContentType != ct {
		t.Fatalf("upstream got %+v", got)
	}
	for _, g := range got {
		if g.Auth != "Bearer media-key" {
			t.Errorf("%s: auth %q", g.Path, g.Auth)
		}
	}
	// Another model still goes to the generation backends.
	if rec := mediaCall(s, "POST", "/v1/images/generations", "application/json", []byte(`{"model":"flux","prompt":"x"}`)); rec.Code == http.StatusOK || len(f.requests()) != 2 {
		t.Errorf("unrouted model: %d, upstream requests %d", rec.Code, len(f.requests()))
	}
}

// A multipart transcription for a routed model reaches the upstream with
// the file's bytes intact, the part read to find the model included.
func TestUpstreamMultipartTranscription(t *testing.T) {
	s, f := mediaServer(t)
	audio := bytes.Repeat([]byte{0, 1, 2, 3, 250}, 40000)
	ct, form := multipartBody(t, "painter", audio)
	req := httptest.NewRequest("POST", "/v1/audio/transcriptions", bytes.NewReader(form))
	req.Header.Set("Content-Type", ct)
	rec := httptest.NewRecorder()
	s.newProxyHandler().ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("transcription: %d %s", rec.Code, rec.Body)
	}
	got := f.requests()
	if len(got) != 1 || got[0].Path != "/v1/audio/transcriptions" || got[0].BodyHash != hashOf(form) || got[0].Auth != "Bearer media-key" {
		t.Fatalf("upstream got %+v", got)
	}
}

// POST /v1/videos makes the job upstream and notes its ID; the status,
// content and delete requests then reach the same upstream. An unknown ID
// and an unrouted model are 404, and /v1/videos/jobs is still the
// generation backends'.
func TestUpstreamVideos(t *testing.T) {
	s, f := mediaServer(t)
	rec := mediaCall(s, "POST", "/v1/videos", "application/json", []byte(`{"model":"painter","prompt":"waves"}`))
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"vid_1"`) {
		t.Fatalf("create: %d %s", rec.Code, rec.Body)
	}
	if rec := mediaCall(s, "GET", "/v1/videos/vid_1", "", nil); rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "completed") {
		t.Errorf("status: %d %s", rec.Code, rec.Body)
	}
	if rec := mediaCall(s, "GET", "/v1/videos/vid_1/content", "", nil); rec.Code != http.StatusOK || rec.Body.String() != "MP4DATA" {
		t.Errorf("content: %d %s", rec.Code, rec.Body)
	}
	if rec := mediaCall(s, "DELETE", "/v1/videos/vid_1", "", nil); rec.Code != http.StatusOK {
		t.Errorf("delete: %d %s", rec.Code, rec.Body)
	}
	var paths []string
	for _, g := range f.requests() {
		paths = append(paths, g.Method+" "+g.Path)
		if g.Auth != "Bearer media-key" {
			t.Errorf("%s: auth %q", g.Path, g.Auth)
		}
	}
	if want := "POST /v1/videos,GET /v1/videos/vid_1,GET /v1/videos/vid_1/content,DELETE /v1/videos/vid_1"; strings.Join(paths, ",") != want {
		t.Errorf("upstream got %v", paths)
	}

	if rec := mediaCall(s, "GET", "/v1/videos/nope", "", nil); rec.Code != http.StatusNotFound || !strings.Contains(rec.Body.String(), "restarts") {
		t.Errorf("unknown id: %d %s", rec.Code, rec.Body)
	}
	if rec := mediaCall(s, "POST", "/v1/videos", "application/json", []byte(`{"model":"ltx","prompt":"x"}`)); rec.Code != http.StatusNotFound || !strings.Contains(rec.Body.String(), "/v1/videos/jobs") {
		t.Errorf("unrouted model: %d %s", rec.Code, rec.Body)
	}
	// The generation backends' route is not taken by {id}: with
	// generation off it answers its own 404, not the job-ID one.
	if rec := mediaCall(s, "GET", "/v1/videos/jobs", "", nil); strings.Contains(rec.Body.String(), "No video job") {
		t.Errorf("/v1/videos/jobs went to the upstream route: %d %s", rec.Code, rec.Body)
	}
	if n := len(f.requests()); n != 4 {
		t.Errorf("upstream requests %d, want 4", n)
	}
}

// The job ID map drops the oldest past its limit and forgets IDs after
// 24 hours.
func TestUpstreamVideoJobsLimits(t *testing.T) {
	now := time.Now()
	j := upstreamVideoJobs{now: func() time.Time { return now }}
	for i := range upstreamVideoJobsMax + 1 {
		j.add(fmt.Sprint(i), "m")
	}
	if _, ok := j.get("0"); ok {
		t.Error("the oldest ID was kept past the limit")
	}
	if m, ok := j.get("1"); !ok || m != "m" {
		t.Error("an ID within the limit was dropped")
	}
	now = now.Add(upstreamVideoJobTTL + time.Minute)
	if _, ok := j.get("1"); ok {
		t.Error("an ID was kept past 24 hours")
	}
}

// A realtime session for a routed model goes to the upstream with its
// key, and data passes both ways.
func TestUpstreamRealtime(t *testing.T) {
	s, f := mediaServer(t)
	srv := httptest.NewServer(s.buildRouter())
	t.Cleanup(srv.Close)
	conn, br, resp := dialRealtime(t, srv, realtimePath+"?model=painter", "realtime", "Bearer toolchest-key")
	if resp.StatusCode != http.StatusSwitchingProtocols {
		t.Fatalf("status %d, want 101", resp.StatusCode)
	}
	if got := resp.Header.Get("Sec-WebSocket-Protocol"); got != realtimeProtocol {
		t.Errorf("answer subprotocol %q", got)
	}
	io.WriteString(conn, "ping")
	buf := make([]byte, 4)
	if _, err := io.ReadFull(br, buf); err != nil || string(buf) != "ping" {
		t.Fatalf("echo = %q, %v", buf, err)
	}
	got := f.requests()
	if len(got) != 1 || got[0].Path != "/v1/realtime" || got[0].Auth != "Bearer media-key" {
		t.Errorf("upstream got %+v", got)
	}
}

// A Radiance instance that is not running answers 503 on each media
// route, as on chat.
func TestUpstreamMediaRadianceStopped(t *testing.T) {
	s, _, _ := radianceServer(t)
	if rec := radianceAPI(s, "POST", "/api/radiance/instances", radianceMainJSON); rec.Code != http.StatusCreated {
		t.Fatal(rec.Body)
	}
	if st := s.radianceStatus("main").State; st != process.StateStopped {
		t.Fatalf("state %s", st)
	}
	ct, form := multipartBody(t, "inkling", []byte("audio"))
	for name, rec := range map[string]*httptest.ResponseRecorder{
		"image": mediaCall(s, "POST", "/v1/images/generations", "application/json", []byte(`{"model":"inkling","prompt":"x"}`)),
		"edit":  mediaCall(s, "POST", "/v1/images/edits", ct, form),
		"audio": mediaCall(s, "POST", "/v1/audio/transcriptions", ct, form),
		"video": mediaCall(s, "POST", "/v1/videos", "application/json", []byte(`{"model":"inkling","prompt":"x"}`)),
		"realtime": func() *httptest.ResponseRecorder {
			return mediaCall(s, "GET", realtimePath+"?model=inkling", "", nil)
		}(),
	} {
		if rec.Code != http.StatusServiceUnavailable || !strings.Contains(rec.Body.String(), "Radiance instance main is not running") {
			t.Errorf("%s: %d %s", name, rec.Code, rec.Body)
		}
	}
}
