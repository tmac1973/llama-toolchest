package api

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/tmac1973/llama-toolchest/internal/testutil"
)

// maskedForm is a multipart edit with the given prompt, image[] files and
// (when mask is set) a mask file.
func maskedForm(prompt string, images []string, mask bool, fields ...string) (string, []byte) {
	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)
	mw.WriteField("model", "klein")
	mw.WriteField("prompt", prompt)
	for i := 0; i+1 < len(fields); i += 2 {
		mw.WriteField(fields[i], fields[i+1])
	}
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

// img2img is the img2img JSON for a form, failing the test when the form
// is not turned into one.
func img2img(t *testing.T, contentType string, body []byte) map[string]any {
	t.Helper()
	js, ok := img2imgRequest(contentType, body)
	if !ok {
		t.Fatal("the masked edit was not turned into an img2img request")
	}
	var out map[string]any
	if err := json.Unmarshal(js, &out); err != nil {
		t.Fatal(err)
	}
	return out
}

func b64(s string) string { return base64.StdEncoding.EncodeToString([]byte(s)) }

// A masked edit becomes an img2img request: the first picture as
// init_images, all pictures as extra_images, the mask, full strength.
// The prompt stays as it came, without the picture in it.
func TestImg2ImgRequestFromMaskedEdit(t *testing.T) {
	ct, body := maskedForm("add a sun", []string{"FIRST", "SECOND"}, true, "n", "2", "size", "512x384")
	req := img2img(t, ct, body)
	if req["prompt"] != "add a sun" {
		t.Errorf("prompt %q", req["prompt"])
	}
	if got, _ := json.Marshal(req["init_images"]); string(got) != `["`+b64("FIRST")+`"]` {
		t.Errorf("init_images %s", got)
	}
	if got, _ := json.Marshal(req["extra_images"]); string(got) != `["`+b64("FIRST")+`","`+b64("SECOND")+`"]` {
		t.Errorf("extra_images %s", got)
	}
	if req["mask"] != b64("MASK") || req["denoising_strength"] != 1.0 {
		t.Errorf("mask %v, strength %v", req["mask"], req["denoising_strength"])
	}
	if req["batch_size"] != 2.0 || req["width"] != 512.0 || req["height"] != 384.0 {
		t.Errorf("batch_size %v, size %vx%v", req["batch_size"], req["width"], req["height"])
	}
}

// A strength or init_image in the caller's <sd_cpp_extra_args> block is
// used, and the block stays in the prompt for sd-server to read.
func TestImg2ImgRequestKeepsCallerArgs(t *testing.T) {
	prompt := `a sun <sd_cpp_extra_args>{"strength":0.6,"seed":7}</sd_cpp_extra_args> in the sky`
	ct, body := maskedForm(prompt, []string{"IMG"}, true)
	req := img2img(t, ct, body)
	if req["denoising_strength"] != 0.6 || req["prompt"] != prompt || req["init_images"] == nil {
		t.Errorf("request %v", req)
	}

	ct, body = maskedForm(`a sun<sd_cpp_extra_args>{"init_image":"`+b64("OWN")+`"}</sd_cpp_extra_args>`, []string{"IMG"}, true)
	if req := img2img(t, ct, body); req["init_images"] != nil {
		t.Errorf("init_images sent over the caller's init_image: %v", req["init_images"])
	}
}

// Forms that are not masked edits stay on the edit route.
func TestImg2ImgRequestLeavesOtherFormsAlone(t *testing.T) {
	for name, tc := range map[string]struct {
		prompt string
		images []string
		mask   bool
	}{
		"no mask":   {"add a sun", []string{"IMG"}, false},
		"no image":  {"add a sun", nil, true},
		"no prompt": {"", []string{"IMG"}, true},
	} {
		ct, body := maskedForm(tc.prompt, tc.images, tc.mask)
		if _, ok := img2imgRequest(ct, body); ok {
			t.Errorf("%s: sent to img2img", name)
		}
	}
	if _, ok := img2imgRequest("application/json", []byte(`{"prompt":"x"}`)); ok {
		t.Error("a JSON body was sent to img2img")
	}
	if _, ok := img2imgRequest("multipart/form-data; boundary=x", []byte("garbage")); ok {
		t.Error("a form that cannot be read was sent to img2img")
	}
}

// The legacy image field is the picture when there is no image[].
func TestImg2ImgRequestLegacyImage(t *testing.T) {
	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)
	mw.WriteField("prompt", "add a sun")
	fw, _ := mw.CreateFormFile("image", "in.png")
	fw.Write([]byte("LEGACY"))
	fw, _ = mw.CreateFormFile("mask", "mask.png")
	fw.Write([]byte("MASK"))
	mw.Close()
	req := img2img(t, mw.FormDataContentType(), buf.Bytes())
	if got, _ := json.Marshal(req["init_images"]); string(got) != `["`+b64("LEGACY")+`"]` {
		t.Errorf("init_images %s", got)
	}
}

// The img2img answer is given back in the edit route's shape.
func TestOpenAIFromImg2Img(t *testing.T) {
	out, err := openAIFromImg2Img([]byte(`{"images":["QQ==","Qg=="],"parameters":{},"info":"{}"}`))
	if err != nil {
		t.Fatal(err)
	}
	var got struct {
		Data []struct {
			B64JSON string `json:"b64_json"`
		} `json:"data"`
		OutputFormat string `json:"output_format"`
	}
	json.Unmarshal(out, &got)
	if len(got.Data) != 2 || got.Data[0].B64JSON != "QQ==" || got.Data[1].B64JSON != "Qg==" || got.OutputFormat != "png" {
		t.Errorf("answer %s", out)
	}
	if _, err := openAIFromImg2Img([]byte(`{"images":[]}`)); err == nil {
		t.Error("an answer with no images was accepted")
	}
}

// Both the synchronous route and an image job send a masked edit to
// sd-server's img2img route, with no picture in the prompt, and get
// the image back.
func TestMaskedEditReachesBackendAsImg2Img(t *testing.T) {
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
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"b64_json":"aW1n"`) {
		t.Fatalf("sync edit: %d %s", rec.Code, rec.Body.String())
	}
	r = httptest.NewRequest("POST", "/v1/images/jobs", bytes.NewReader(body))
	r.Header.Set("Content-Type", ct)
	rec = httptest.NewRecorder()
	s.handleImageJobCreate(rec, r)
	if rec.Code != http.StatusAccepted {
		t.Fatalf("job edit: %d %s", rec.Code, rec.Body.String())
	}
	var job struct {
		ID string `json:"id"`
	}
	json.Unmarshal(rec.Body.Bytes(), &job)
	bodies := func() []string {
		fb.mu.Lock()
		defer fb.mu.Unlock()
		return append([]string(nil), fb.bodies...)
	}
	testutil.Eventually(t, func() bool { return len(bodies()) == 2 }, "the job never reached the backend")
	for i, b := range bodies() {
		path, js, _ := strings.Cut(b, " ")
		var req map[string]any
		json.Unmarshal([]byte(js), &req)
		if path != img2imgPath || req["prompt"] != "add a sun" || req["mask"] == nil {
			t.Errorf("request %d: %s %.200s", i, path, js)
		}
	}
	testutil.Eventually(t, func() bool {
		v, _ := s.genImageJobs.view(job.ID)
		return v.Status == jobSucceeded
	}, "the job did not succeed")
}
