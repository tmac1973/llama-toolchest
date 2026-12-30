package api

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/tmac1973/llama-toolchest/internal/generation"
)

// extraArgsPrompt is a prompt with a block of n bytes that holds a start
// image, as for Ming-Image's transparent backgrounds.
func extraArgsPrompt(n int) string {
	const head, tail = `{"strength":0.9,"init_image":"`, `"}`
	return extraArgsOpen + head + strings.Repeat("A", n-len(head)-len(tail)) + tail + extraArgsClose + "a fox"
}

func TestLongestExtraArgs(t *testing.T) {
	const o, c = extraArgsOpen, extraArgsClose
	for name, tc := range map[string]struct {
		prompt string
		want   int
	}{
		"no block":              {strings.Repeat("a", 100), 0},
		"one block":             {"a " + o + "12345" + c + " fox", 5},
		"longest is the second": {o + "1" + c + "a" + o + "1234" + c + "fox", 4},
		"no closing tag":        {"a" + o + "123 fox", 7},
		"second is not closed":  {o + "1" + c + o + "123", 3},
		"closing tag first":     {c + "fox" + o + "12" + c, 2},
		"several lines":         {o + "1\n2" + c, 3},
	} {
		if got := longestExtraArgs(tc.prompt); got != tc.want {
			t.Errorf("%s: %d, want %d", name, got, tc.want)
		}
	}
}

func TestExtraArgsRefusalLimit(t *testing.T) {
	if pe := extraArgsRefusal(extraArgsPrompt(maxExtraArgs)); pe != nil {
		t.Errorf("a block at the limit was refused: %v", pe)
	}
	pe := extraArgsRefusal(extraArgsPrompt(maxExtraArgs + 1))
	if pe == nil || pe.status != http.StatusBadRequest || pe.code != "extra_args_too_long" {
		t.Fatalf("a block over the limit: %+v", pe)
	}
	if !strings.Contains(pe.msg, "32769 bytes") || !strings.Contains(pe.msg, "32768") {
		t.Errorf("the message does not give the size and the limit: %s", pe.msg)
	}
}

// Every image route sends a short block to sd-server unchanged, and
// refuses a long one before the request takes a place in the GPU's queue.
func TestExtraArgsOnImageRoutes(t *testing.T) {
	jsonBody := func(prompt string) (string, []byte) {
		body, _ := json.Marshal(map[string]any{"model": "klein", "prompt": prompt})
		return "application/json", body
	}
	form := func(mask bool) func(string) (string, []byte) {
		return func(prompt string) (string, []byte) { return maskedForm(prompt, []string{"IMG"}, mask) }
	}
	for _, tc := range []struct {
		name, path string
		request    func(prompt string) (contentType string, body []byte)
		sentTo     string // sd-server's route
		rewritten  bool   // the body is not sent as it came
	}{
		{"generation", "/v1/images/generations", jsonBody, "/v1/images/generations", false},
		{"edit", "/v1/images/edits", form(false), "/v1/images/edits", false},
		{"masked edit", "/v1/images/edits", form(true), img2imgPath, true},
		{"generation job", "/v1/images/jobs", jsonBody, "/v1/images/generations", false},
		{"edit job", "/v1/images/jobs", form(false), "/v1/images/edits", false},
		{"masked edit job", "/v1/images/jobs", form(true), img2imgPath, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := vramServer(t)
			fb := newFakeBackend(t, 0)
			runFakeInstance(t, s, "klein", "ming-image", 0, fb)
			set, _ := s.gen.ModelSet("ming-image")
			set.Capabilities = []string{generation.CapEdit}
			s.gen.UpdateModelSet(set)

			job := strings.HasSuffix(tc.path, "/jobs")
			post := func(prompt string) (*httptest.ResponseRecorder, []byte) {
				contentType, body := tc.request(prompt)
				r := httptest.NewRequest("POST", tc.path, bytes.NewReader(body))
				r.Header.Set("Content-Type", contentType)
				rec := httptest.NewRecorder()
				if job {
					s.handleImageJobCreate(rec, r)
				} else {
					s.handleGenImages(rec, r)
				}
				return rec, body
			}

			for name, prompt := range map[string]string{
				"long block":     extraArgsPrompt(60_000),
				"no closing tag": extraArgsOpen + strings.Repeat("A", 60_000),
				"second block":   extraArgsOpen + "{}" + extraArgsClose + extraArgsPrompt(60_000),
			} {
				rec, _ := post(prompt)
				if rec.Code != http.StatusBadRequest || !strings.HasPrefix(errCode(t, rec), "extra_args_too_long: ") {
					t.Errorf("%s: %d %.200s", name, rec.Code, rec.Body.String())
				}
			}
			if len(fb.bodies) != 0 {
				t.Errorf("sd-server got a long block: %.120q", fb.bodies)
			}
			if h := s.genQueue.History(0); len(h) != 0 {
				t.Errorf("a refused request took a place in the queue: %+v", h)
			}

			// The block of a transparent 2048x2048 start image.
			prompt := extraArgsPrompt(22_000)
			rec, body := post(prompt)
			if job {
				waitImageJob(t, s, createdID(t, rec), jobSucceeded)
			} else if rec.Code != http.StatusOK {
				t.Fatalf("short block: %d %.200s", rec.Code, rec.Body.String())
			}
			fb.mu.Lock()
			defer fb.mu.Unlock()
			if len(fb.bodies) != 1 {
				t.Fatalf("sd-server got %d requests, want 1", len(fb.bodies))
			}
			sent, ok := strings.CutPrefix(fb.bodies[0], tc.sentTo+" ")
			if !ok {
				t.Fatalf("sent to %.60q, want %s", fb.bodies[0], tc.sentTo)
			}
			if tc.rewritten {
				var req struct{ Prompt string }
				json.Unmarshal([]byte(sent), &req)
				if req.Prompt != prompt {
					t.Errorf("the prompt was changed: %.120q", req.Prompt)
				}
			} else if sent != string(body) {
				t.Errorf("the body was changed: %.120q", sent)
			}
		})
	}
}

// A field of the wrong type is still left to sd-server, and does not hide
// a long block.
func TestExtraArgsWithFieldOfWrongType(t *testing.T) {
	s := vramServer(t)
	fb := newFakeBackend(t, 0)
	runFakeInstance(t, s, "ming", "ming-image", 0, fb)
	rec := httptest.NewRecorder()
	s.handleGenImages(rec, imageReq(`{"model":"ming","n":1.0,"prompt":["a fox"]}`))
	if rec.Code != http.StatusOK || len(fb.bodies) != 1 {
		t.Errorf("prompt of the wrong type: %d %s, sd-server got %d requests", rec.Code, rec.Body.String(), len(fb.bodies))
	}
	body, _ := json.Marshal(map[string]any{"model": "ming", "n": "1", "edit": "x", "prompt": extraArgsPrompt(60_000)})
	rec = httptest.NewRecorder()
	s.handleGenImages(rec, imageReq(string(body)))
	if rec.Code != http.StatusBadRequest || len(fb.bodies) != 1 {
		t.Errorf("long block: %d, sd-server got %d requests", rec.Code, len(fb.bodies))
	}
}
