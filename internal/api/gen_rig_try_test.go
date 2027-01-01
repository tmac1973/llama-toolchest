package api

import (
	"bytes"
	"encoding/json"
	"html"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/tmac1973/llama-toolchest/internal/generation"
	"github.com/tmac1973/llama-toolchest/internal/glb"
)

// animations counts the animations in a GLB file.
func animations(t *testing.T, b []byte) int {
	t.Helper()
	doc, _, err := unpackGLB(b)
	if err != nil {
		t.Fatal(err)
	}
	list, _ := doc["animations"].([]any)
	return len(list)
}

// The rigging dialog's routes run the jobs of /v1/3d/rig/jobs, give addresses
// under /api, and need no API key, like the rest of the UI. Only the preview
// has a motion.
func TestRigTryItRoutes(t *testing.T) {
	s := rigServer(t, fakeRig(fakeRigHuman))
	s.cfg.APIKey = "secret"
	router := s.buildRouter()
	do := func(req *http.Request, path, site string) *httptest.ResponseRecorder {
		rec := httptest.NewRecorder()
		if path != "" {
			req.URL.Path = path
		}
		req.Header.Set("Sec-Fetch-Site", site)
		router.ServeHTTP(rec, req)
		return rec
	}
	get := func(path string) *httptest.ResponseRecorder {
		return do(httptest.NewRequest("GET", path, nil), "", "same-origin")
	}
	const jobs = "/api/gen/3d/rig/jobs"
	in := figure(t, 20)
	if rec := do(formRig(nil, in), jobs, "cross-site"); rec.Code != http.StatusForbidden {
		t.Errorf("another site's page: %d, want 403", rec.Code)
	}
	// What the dialog sends from Try it, with an empty seed left out, and from
	// Rig it.
	add3DJob(t, s, "3f9c", jobSucceeded, in)
	fromFile := createdID(t, do(formRig(map[string]string{"model": "rig", "seed": "7"}, in), jobs, "same-origin"))
	fromJob := createdID(t, do(formRig(map[string]string{"job": "3f9c"}), jobs, "same-origin"))
	waitRigJob(t, s, fromJob, jobSucceeded)
	waitRigJob(t, s, fromFile, jobSucceeded)

	job := jobs + "/" + fromFile
	rec := get(job)
	var got rigJob
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil || rec.Code != http.StatusOK {
		t.Fatalf("get: %d %s", rec.Code, rec.Body)
	}
	if got.ModelURL != job+"/model" || got.Seed != 7 || got.Skeleton != rigHumanoid || got.Joints != len(human) {
		t.Errorf("job = %+v, want its model at %s/model", got, job)
	}
	// The dialog's link names the file, so the answers must not.
	file := func(path string) []byte {
		t.Helper()
		rec := get(path)
		if h := rec.Header(); rec.Code != http.StatusOK || h.Get("Content-Type") != "model/gltf-binary" || h.Get("Content-Disposition") != "" {
			t.Fatalf("%s: %d %v", path, rec.Code, h)
		}
		return rec.Body.Bytes()
	}
	model, preview := file(job+"/model"), file(job+"/preview")
	if animations(t, model) != 0 || animations(t, preview) != 1 {
		t.Errorf("the model has %d animations and the preview %d, want 0 and 1", animations(t, model), animations(t, preview))
	}
	for query, want := range map[string]string{"": "mixamorig:Hips", "?bone_names=mixamo": "mixamorig:Hips", "?bone_names=godot": "Hips", "?bone_names=none": "bone_0"} {
		b := file(job + "/model" + query)
		if got := bones(t, b); got[0] != want || animations(t, b) != 0 {
			t.Errorf("%q: the first bone is %q, want %q", query, got[0], want)
		}
	}
	if !bytes.Equal(model, file(job+"/model?bone_names="+string(glb.Mixamo))) {
		t.Error("the names of the job itself give another file")
	}

	// /v1 has no preview, and still needs the key.
	if rec := get("/v1/3d/rig/jobs/" + fromFile); rec.Code != http.StatusUnauthorized {
		t.Errorf("/v1 without a key: %d, want 401", rec.Code)
	}
	if rec := do(httptest.NewRequest("DELETE", job, nil), "", "same-origin"); rec.Code != http.StatusNoContent {
		t.Errorf("delete: %d %s", rec.Code, rec.Body)
	}
	for _, path := range []string{job, job + "/model", job + "/preview"} {
		if rec := get(path); rec.Code != http.StatusNotFound {
			t.Errorf("%s after the delete: %d, want 404", path, rec.Code)
		}
	}
	nothingLeft(t, s)
}

// A job that is not done has no preview, and a preview waits until nobody else
// reads a model.
func TestRigPreviewWaits(t *testing.T) {
	s := rigServer(t, fakeRig(fakeRigPlain))
	router := s.buildRouter()
	get := func(path string) *httptest.ResponseRecorder {
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, httptest.NewRequest("GET", path, nil))
		return rec
	}
	free := takeGPU(t, s)
	id := createdID(t, postRig(s, formRig(nil, figure(t, 8))))
	preview := rigUIPrefix + id + "/preview"
	if rec := get(preview); rec.Code != http.StatusConflict {
		t.Errorf("a waiting job's preview: %d, want 409", rec.Code)
	}
	free()
	waitRigJob(t, s, id, jobSucceeded)
	end := takeGLBTurn(t, s)
	answer := make(chan *httptest.ResponseRecorder, 1)
	go func() { answer <- get(preview) }()
	time.Sleep(50 * time.Millisecond)
	select {
	case rec := <-answer:
		t.Fatalf("the preview did not wait: %d", rec.Code)
	default:
	}
	end()
	if rec := <-answer; rec.Code != http.StatusOK || animations(t, rec.Body.Bytes()) != 1 {
		t.Errorf("the preview after the wait: %d", rec.Code)
	}
}

// The rows carry what the dialog and Rig it know about the instances. Try it
// shows only for an instance that can take a job now.
func TestRigTryItButton(t *testing.T) {
	s := rigServer(t, rigEcho)
	rows := func() (info string, button bool) {
		rec := httptest.NewRecorder()
		s.handleGenInstances(rec, instanceReq("GET", "/", "", "", nil))
		body := rec.Body.String()
		_, after, _ := strings.Cut(body, `data-rig-try="`)
		info, _, _ = strings.Cut(after, `"`)
		_, after, button = strings.Cut(body, `rigTry.open(this)`)
		if button && !strings.Contains(after[:200], ">Try it</button>") {
			t.Errorf("the button is not Try it: %s", after[:200])
		}
		return html.UnescapeString(info), button
	}
	edit := func(f func(*generation.Instance)) {
		t.Helper()
		if err := s.gen.EditInstance("rig", f); err != nil {
			t.Fatal(err)
		}
	}
	check := func(when, want string, button bool) {
		t.Helper()
		if info, got := rows(); info != want || got != button {
			t.Errorf("%s: %s, Try it %v; want %s, %v", when, info, got, want, button)
		}
	}
	inst, _ := s.gen.Instance("rig")
	const none = `{"max_file_mib":256,"instances":[],"others":1}`
	usable := `{"max_file_mib":256,"instances":[{"id":"rig","name":"` + inst.Name + `","gpu":0,"set":"skintokens-f16"}],"others":0}`
	check("measured", usable, true)
	edit(func(i *generation.Instance) { i.Enabled = false })
	check("disabled", none, false)
	edit(func(i *generation.Instance) { i.Enabled = true })
	check("enabled again", usable, true)
	s.genMgr.SetMeasuring("rig", true)
	check("during Measure", none, false)
	s.genMgr.SetMeasuring("rig", false)
	edit(func(i *generation.Instance) { i.ReservedMiB = 0 })
	check("without a reservation", none, false)

	// An instance of another kind counts for nothing here.
	other := trellisServer(t)
	trellisInstance(t, other, 4096)
	rec := httptest.NewRecorder()
	other.handleGenInstances(rec, instanceReq("GET", "/", "", "", nil))
	if want := `data-rig-try="` + html.EscapeString(`{"max_file_mib":256,"instances":[],"others":0}`) + `"`; !strings.Contains(rec.Body.String(), want) ||
		strings.Contains(rec.Body.String(), "rigTry.open") {
		t.Errorf("a 3D instance only: want %s", want)
	}
}
