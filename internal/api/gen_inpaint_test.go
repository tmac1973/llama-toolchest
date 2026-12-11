package api

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"io"
	"mime"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/tmac1973/llama-toolchest/internal/testutil"
)

// maskedForm is a multipart edit with the given prompt, image[] files and
// (when mask is set) a mask file.
func maskedForm(prompt string, images []string, mask bool) (string, []byte) {
	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)
	mw.WriteField("model", "klein")
	mw.WriteField("prompt", prompt)
	for _, img := range images {
		fw, _ := mw.CreateFormFile("image[]", "in.png")
		fw.Write([]byte(img))
	}
	if mask {
		fw, _ := mw.CreateFormFile("mask", "mask.png")
		fw.Write([]byte("MASK"))
	}
	mw.Close()
	return mw.FormDataContentType(), buf.Bytes()
}

// readFormBack reads a multipart form back: text fields by name, files by
// name as their content.
func readFormBack(t *testing.T, contentType string, body []byte) (map[string]string, map[string][]string) {
	t.Helper()
	_, params, _ := mime.ParseMediaType(contentType)
	mr := multipart.NewReader(bytes.NewReader(body), params["boundary"])
	fields, files := map[string]string{}, map[string][]string{}
	for {
		p, err := mr.NextPart()
		if err == io.EOF {
			return fields, files
		}
		if err != nil {
			t.Fatalf("reading the form back: %v", err)
		}
		data, _ := io.ReadAll(p)
		if p.FileName() != "" {
			files[p.FormName()] = append(files[p.FormName()], string(data))
		} else {
			fields[p.FormName()] = string(data)
		}
	}
}

// extraArgs is the JSON of the prompt's <sd_cpp_extra_args> block.
func extraArgs(t *testing.T, prompt string) map[string]any {
	t.Helper()
	m := extraArgsRE.FindString(prompt)
	if m == "" {
		t.Fatalf("no <sd_cpp_extra_args> block in %q", prompt)
	}
	inner := strings.TrimSuffix(strings.TrimPrefix(m, "<sd_cpp_extra_args>"), "</sd_cpp_extra_args>")
	var out map[string]any
	if err := json.Unmarshal([]byte(inner), &out); err != nil {
		t.Fatalf("block %q: %v", inner, err)
	}
	return out
}

// A masked edit gets its first picture as init_image and full strength;
// the files and other fields are sent as they came.
func TestInpaintAddsInitImage(t *testing.T) {
	ct, body := maskedForm("add a sun", []string{"FIRST", "SECOND"}, true)
	out := withInpaintImage(ct, body)
	fields, files := readFormBack(t, ct, out)
	if !strings.HasPrefix(fields["prompt"], "add a sun<sd_cpp_extra_args>") {
		t.Errorf("prompt %q", fields["prompt"])
	}
	args := extraArgs(t, fields["prompt"])
	if args["init_image"] != base64.StdEncoding.EncodeToString([]byte("FIRST")) || args["strength"] != 1.0 {
		t.Errorf("extra args %v", args)
	}
	if fields["model"] != "klein" || strings.Join(files["image[]"], ",") != "FIRST,SECOND" || strings.Join(files["mask"], ",") != "MASK" {
		t.Errorf("fields %v, files %v", fields, files)
	}
	if strings.Contains(fields["prompt"], "\n") {
		t.Errorf("sd-server reads the block only on one line: %q", fields["prompt"])
	}
}

// Keys the caller's block has are kept; its other keys stay too.
func TestInpaintKeepsCallerArgs(t *testing.T) {
	ct, body := maskedForm(`a sun <sd_cpp_extra_args>{"strength":0.6,"seed":7}</sd_cpp_extra_args> in the sky`, []string{"IMG"}, true)
	fields, _ := readFormBack(t, ct, withInpaintImage(ct, body))
	args := extraArgs(t, fields["prompt"])
	if args["strength"] != 0.6 || args["seed"] != 7.0 || args["init_image"] == nil {
		t.Errorf("extra args %v", args)
	}
	if !strings.HasPrefix(fields["prompt"], "a sun <sd_cpp_extra_args>") || !strings.HasSuffix(fields["prompt"], "</sd_cpp_extra_args> in the sky") {
		t.Errorf("prompt %q", fields["prompt"])
	}

	own := base64.StdEncoding.EncodeToString([]byte("OWN"))
	ct, body = maskedForm(`a sun<sd_cpp_extra_args>{"init_image":"`+own+`"}</sd_cpp_extra_args>`, []string{"IMG"}, true)
	fields, _ = readFormBack(t, ct, withInpaintImage(ct, body))
	if args := extraArgs(t, fields["prompt"]); args["init_image"] != own {
		t.Errorf("the caller's init_image was replaced: %v", args)
	}
}

// Forms the change is not for come back as they were.
func TestInpaintLeavesOtherFormsAlone(t *testing.T) {
	for name, tc := range map[string]struct {
		prompt string
		images []string
		mask   bool
	}{
		"no mask":             {"add a sun", []string{"IMG"}, false},
		"no image":            {"add a sun", nil, true},
		"block not JSON":      {"add a sun<sd_cpp_extra_args>not json</sd_cpp_extra_args>", []string{"IMG"}, true},
		"block not an object": {`add a sun<sd_cpp_extra_args>[1]</sd_cpp_extra_args>`, []string{"IMG"}, true},
	} {
		ct, body := maskedForm(tc.prompt, tc.images, tc.mask)
		if out := withInpaintImage(ct, body); !bytes.Equal(out, body) {
			t.Errorf("%s: the form was changed", name)
		}
	}
	json := []byte(`{"prompt":"x"}`)
	if out := withInpaintImage("application/json", json); !bytes.Equal(out, json) {
		t.Error("a JSON body was changed")
	}
	if out := withInpaintImage("multipart/form-data; boundary=x", []byte("garbage")); string(out) != "garbage" {
		t.Error("a form that cannot be read was changed")
	}
}

// The legacy image field is the picture when there is no image[].
func TestInpaintLegacyImage(t *testing.T) {
	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)
	mw.WriteField("prompt", "add a sun")
	fw, _ := mw.CreateFormFile("image", "in.png")
	fw.Write([]byte("LEGACY"))
	fw, _ = mw.CreateFormFile("mask", "mask.png")
	fw.Write([]byte("MASK"))
	mw.Close()
	fields, _ := readFormBack(t, mw.FormDataContentType(), withInpaintImage(mw.FormDataContentType(), buf.Bytes()))
	if args := extraArgs(t, fields["prompt"]); args["init_image"] != base64.StdEncoding.EncodeToString([]byte("LEGACY")) {
		t.Errorf("extra args %v", args)
	}
}

// Both the synchronous route and an image job send sd-server the
// init_image with a masked edit.
func TestMaskedEditReachesBackendWithInitImage(t *testing.T) {
	s := vramServer(t)
	fb := newFakeBackend(t, 0)
	runFakeInstance(t, s, "klein", "ming-image", 0, fb)
	set, _ := s.gen.ModelSet("ming-image")
	set.Capabilities = []string{"edit"}
	s.gen.UpdateModelSet(set)

	ct, body := maskedForm("add a sun", []string{"PNGDATA"}, true)
	r := httptest.NewRequest("POST", "/v1/images/edits", bytes.NewReader(body))
	r.Header.Set("Content-Type", ct)
	rec := httptest.NewRecorder()
	s.handleGenImages(rec, r)
	if rec.Code != http.StatusOK {
		t.Fatalf("sync edit: %d %s", rec.Code, rec.Body.String())
	}
	r = httptest.NewRequest("POST", "/v1/images/jobs", bytes.NewReader(body))
	r.Header.Set("Content-Type", ct)
	rec = httptest.NewRecorder()
	s.handleImageJobCreate(rec, r)
	if rec.Code != http.StatusAccepted {
		t.Fatalf("job edit: %d %s", rec.Code, rec.Body.String())
	}
	bodies := func() []string {
		fb.mu.Lock()
		defer fb.mu.Unlock()
		return append([]string(nil), fb.bodies...)
	}
	testutil.Eventually(t, func() bool { return len(bodies()) == 2 }, "the job never reached the backend")
	want := base64.StdEncoding.EncodeToString([]byte("PNGDATA"))
	for i, b := range bodies() {
		path, form, _ := strings.Cut(b, " ")
		fields, _ := readFormBack(t, ct, []byte(form))
		if path != "/v1/images/edits" || extraArgs(t, fields["prompt"])["init_image"] != want {
			t.Errorf("request %d: %s %q", i, path, fields["prompt"])
		}
	}
}
