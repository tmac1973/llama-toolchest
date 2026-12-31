package api

import (
	"bytes"
	"encoding/json"
	"html"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/tmac1973/llama-toolchest/internal/generation"
)

// The Try it dialog's routes run a job on the instance of the path, whatever
// model the form names, and give the model's address under /api. They need
// no API key, like the rest of the UI.
func Test3DTryItRoutes(t *testing.T) {
	r, _ := jobs3D(t)
	r.cfg.APIKey = "secret"
	router := r.buildRouter()
	do := func(req *http.Request, site string) *httptest.ResponseRecorder {
		rec := httptest.NewRecorder()
		req.Header.Set("Sec-Fetch-Site", site)
		router.ServeHTTP(rec, req)
		return rec
	}
	get := func(path string) *httptest.ResponseRecorder {
		return do(httptest.NewRequest("GET", path, nil), "same-origin")
	}
	create := func() *http.Request {
		req := form3D(t, map[string]string{"model": "another", "seed": "7"}, testPicture(t, "png", 80, 64))
		req.URL = &url.URL{Path: "/api/gen/instances/" + r.id + "/3d"}
		return req
	}
	if rec := do(create(), "cross-site"); rec.Code != http.StatusForbidden {
		t.Errorf("another site's page: %d, want 403", rec.Code)
	}
	id := createdID(t, do(create(), "same-origin"))
	r.waitJob(id, jobSucceeded)

	job, model := "/api/gen/3d/jobs/"+id, "/api/gen/3d/jobs/"+id+"/model"
	rec := get(job)
	var got model3DJob
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil || rec.Code != http.StatusOK {
		t.Fatalf("get: %d %s", rec.Code, rec.Body)
	}
	if got.ModelURL != model || got.Seed != 7 || got.Triangles != 200 {
		t.Errorf("job = %+v, want its model at %s", got, model)
	}
	// The dialog's link names the file, so the answer must not.
	rec = get(model)
	if h := rec.Header(); rec.Code != http.StatusOK || h.Get("Content-Type") != "model/gltf-binary" ||
		h.Get("Content-Disposition") != "" || !bytes.Equal(rec.Body.Bytes(), smallGLB()) {
		t.Errorf("model: %d %v, %d bytes", rec.Code, h, rec.Body.Len())
	}
	// /v1 gives its own address, and a name for the file.
	req := httptest.NewRequest("GET", "/v1/3d/jobs/"+id+"/model", nil)
	req.Header.Set("Authorization", "Bearer secret")
	if rec = do(req, "same-origin"); !strings.Contains(rec.Header().Get("Content-Disposition"), id+".glb") {
		t.Errorf("/v1 model: %d %v", rec.Code, rec.Header())
	}
	if rec = do(httptest.NewRequest("DELETE", job, nil), "same-origin"); rec.Code != http.StatusNoContent {
		t.Errorf("delete: %d %s", rec.Code, rec.Body)
	}
	for _, path := range []string{job, model} {
		if rec = get(path); rec.Code != http.StatusNotFound {
			t.Errorf("%s after the delete: %d, want 404", path, rec.Code)
		}
	}
}

// Only an enabled 3D instance with a reservation has Try it. Its data has
// the instance's limit, and the defaults of a job.
func Test3DTryItButton(t *testing.T) {
	s := trellisServer(t)
	inst, _ := trellisInstance(t, s, 0)
	button := func() string {
		rec := httptest.NewRecorder()
		s.handleGenInstances(rec, instanceReq("GET", "/", "", "", nil))
		_, after, found := strings.Cut(rec.Body.String(), `data-try3d="`)
		if !found {
			return ""
		}
		data, rest, _ := strings.Cut(after, `"`)
		if !strings.Contains(rest[:40], `model3dTry.open(this)`) {
			t.Errorf("the button does not open the dialog: %s", rest[:80])
		}
		return html.UnescapeString(data)
	}
	if got := button(); got != "" {
		t.Errorf("without a reservation: %s", got)
	}
	const defaults = `"max_picture_mib":32,"defaults":{"1024":{"faces":300000,"texture_size":2048},` +
		`"1536":{"faces":300000,"texture_size":2048},"512":{"faces":150000,"texture_size":1024}}}`
	for measured, want := range map[int]string{
		0:    `{"limit":512,"resolution":512,` + defaults, // reservation set by hand
		512:  `{"limit":512,"resolution":512,` + defaults,
		1024: `{"limit":1024,"resolution":1024,` + defaults,
		1536: `{"limit":1536,"resolution":1024,` + defaults,
	} {
		measured3D(t, s, inst.ID, measured)
		if got := button(); got != want {
			t.Errorf("measured at %d: %s, want %s", measured, got, want)
		}
	}
	if err := s.gen.EditInstance(inst.ID, func(i *generation.Instance) { i.Enabled = false }); err != nil {
		t.Fatal(err)
	}
	if got := button(); got != "" {
		t.Errorf("disabled: %s", got)
	}
}
