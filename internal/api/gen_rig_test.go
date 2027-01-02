package api

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/tmac1973/llama-toolchest/internal/benchmark"
	"github.com/tmac1973/llama-toolchest/internal/generation"
	"github.com/tmac1973/llama-toolchest/internal/glb"
	"github.com/tmac1973/llama-toolchest/internal/testutil"
)

// fakeRigEnv makes this test program act as skintokens-cli, which writes an
// engine file for the mesh that it gets. Its value says which one.
const fakeRigEnv = "LLAMA_TOOLCHEST_FAKE_RIG"

const (
	fakeRigHuman = "human" // a human-like skeleton
	fakeRigPlain = "plain" // one joint
	fakeRigMoved = "moved" // a human-like skeleton, and another mesh
)

func init() {
	if mode := os.Getenv(fakeRigEnv); mode != "" {
		if err := runFakeRig(mode, os.Args[1:]); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		os.Exit(0)
	}
}

// human is a skeleton in which glb.Humanoid finds the body parts.
var human = []fakeBone{
	{-1, [3]float64{0, 1, 0}}, {0, [3]float64{0, 1.2, 0}}, {1, [3]float64{0, 1.4, 0}}, // hips and trunk
	{2, [3]float64{0, 1.5, 0}}, {3, [3]float64{0, 1.7, 0}}, // neck and head
	{2, [3]float64{0.1, 1.4, 0}}, {5, [3]float64{0.2, 1.4, 0}}, {6, [3]float64{0.5, 1.4, 0}}, {7, [3]float64{0.8, 1.4, 0}},
	{2, [3]float64{-0.1, 1.4, 0}}, {9, [3]float64{-0.2, 1.4, 0}}, {10, [3]float64{-0.5, 1.4, 0}}, {11, [3]float64{-0.8, 1.4, 0}},
	{0, [3]float64{0.1, 0.9, 0}}, {13, [3]float64{0.1, 0.5, 0}}, {14, [3]float64{0.1, 0.1, 0}}, {15, [3]float64{0.1, 0, 0.2}},
	{0, [3]float64{-0.1, 0.9, 0}}, {17, [3]float64{-0.1, 0.5, 0}}, {18, [3]float64{-0.1, 0.1, 0}}, {19, [3]float64{-0.1, 0, 0.2}},
}

func runFakeRig(mode string, args []string) error {
	if len(args) < 10 || args[0] != "rig" || args[8] != "--seed" {
		return fmt.Errorf("Usage: skintokens-cli, and not %q", args)
	}
	fmt.Fprintln(os.Stderr, "backend: gpu Fake Radeon")
	in, err := os.ReadFile(args[2])
	if err != nil {
		return err
	}
	bones := slices.Clone(human)
	if mode == fakeRigPlain {
		bones = bones[:1]
	}
	// Another seed gives another rig.
	seed, err := strconv.Atoi(args[9])
	if err != nil {
		return err
	}
	bones[len(bones)-1].at[2] += float64(seed%1000) / 1000
	if mode == fakeRigMoved {
		doc, bin, err := unpackGLB(in)
		if err != nil {
			return err
		}
		binary.LittleEndian.PutUint32(bin, 0x41200000) // 10 as the first vertex's x
		if in, err = packGLB(doc, bin); err != nil {
			return err
		}
	}
	out, err := riggedWith(in, bones)
	if err != nil {
		return err
	}
	return os.WriteFile(args[3], out, 0o644)
}

// fakeRig is the script that runs the fake engine.
func fakeRig(mode string) string {
	return "export " + fakeRigEnv + "=" + mode + "\nexec '" + os.Args[0] + "' \"$@\""
}

// figure is a GLB file with a material, a texture and the given number of
// triangles in a row.
func figure(t *testing.T, triangles int) []byte {
	t.Helper()
	var positions, uvs, corners []byte
	put := func(to *[]byte, v any) { *to, _ = binary.Append(*to, binary.LittleEndian, v) }
	vertices := triangles + 2
	for v := range vertices {
		put(&positions, [3]float32{float32(v), float32(v % 2), 0})
		put(&uvs, [2]float32{float32(v) / float32(vertices), 0.5})
	}
	for i := range triangles {
		put(&corners, [3]uint32{uint32(i), uint32(i + 1), uint32(i + 2)})
	}
	picture := testPicture(t, "png", 16, 16)
	for len(picture)%4 != 0 {
		picture = append(picture, 0)
	}
	var bin []byte
	var views []any
	for _, data := range [][]byte{positions, uvs, corners, picture} {
		views = append(views, map[string]any{"buffer": 0, "byteOffset": len(bin), "byteLength": len(data)})
		bin = append(bin, data...)
	}
	b, err := packGLB(map[string]any{
		"asset": map[string]any{"version": "2.0"}, "scene": 0,
		"scenes": []any{map[string]any{"nodes": []int{0}}},
		"nodes":  []any{map[string]any{"mesh": 0, "name": "figure"}},
		"meshes": []any{map[string]any{"primitives": []any{map[string]any{
			"attributes": map[string]any{"POSITION": 0, "TEXCOORD_0": 1}, "indices": 2, "material": 0}}}},
		"accessors": []any{
			map[string]any{"bufferView": 0, "componentType": 5126, "count": vertices, "type": "VEC3"},
			map[string]any{"bufferView": 1, "componentType": 5126, "count": vertices, "type": "VEC2"},
			map[string]any{"bufferView": 2, "componentType": 5125, "count": 3 * triangles, "type": "SCALAR"},
		},
		"bufferViews": views,
		"materials":   []any{map[string]any{"name": "skin", "pbrMetallicRoughness": map[string]any{"baseColorTexture": map[string]any{"index": 0}}}},
		"textures":    []any{map[string]any{"source": 0}},
		"images":      []any{map[string]any{"bufferView": 3, "mimeType": "image/png"}},
	}, bin)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

// edited is a GLB file with a change in its JSON part.
func edited(t *testing.T, b []byte, change func(doc map[string]any)) []byte {
	t.Helper()
	doc, bin, err := unpackGLB(b)
	if err != nil {
		t.Fatal(err)
	}
	change(doc)
	if b, err = packGLB(doc, bin); err != nil {
		t.Fatal(err)
	}
	return b
}

// bones are the names of the joints of a rigged file.
func bones(t *testing.T, b []byte) (names []string) {
	t.Helper()
	doc, _, err := unpackGLB(b)
	if err != nil {
		t.Fatal(err)
	}
	skins, _ := doc["skins"].([]any)
	if len(skins) != 1 {
		t.Fatalf("the file has %d skins", len(skins))
	}
	for _, n := range skins[0].(map[string]any)["joints"].([]any) {
		names = append(names, doc["nodes"].([]any)[int(n.(float64))].(map[string]any)["name"].(string))
	}
	return names
}

// formRig is a multipart request with the files and fields.
func formRig(fields map[string]string, files ...[]byte) *http.Request {
	var body bytes.Buffer
	mw := multipart.NewWriter(&body)
	for k, v := range fields {
		mw.WriteField(k, v)
	}
	for _, f := range files {
		fw, _ := mw.CreateFormFile("file", "../../etc/passwd")
		fw.Write(f)
	}
	mw.Close()
	r := httptest.NewRequest("POST", "/v1/3d/rig/jobs", &body)
	r.Header.Set("Content-Type", mw.FormDataContentType())
	return r
}

func jsonRig(body string) *http.Request {
	r := httptest.NewRequest("POST", "/v1/3d/rig/jobs", strings.NewReader(body))
	r.Header.Set("Content-Type", "application/json")
	return r
}

func postRig(s *Server, r *http.Request) *httptest.ResponseRecorder {
	rec := httptest.NewRecorder()
	s.handleRigCreate(rec, r)
	return rec
}

func deleteRig(s *Server, id string) int {
	rec := httptest.NewRecorder()
	s.handleRigDelete(rec, withID(httptest.NewRequest("DELETE", "/", nil), id))
	return rec.Code
}

func rigModel(s *Server, id, query string) *httptest.ResponseRecorder {
	rec := httptest.NewRecorder()
	s.handleRigModel(rec, withID(httptest.NewRequest("GET", "/"+query, nil), id))
	return rec
}

// waitRigJob waits until a job has the status, and its input is gone when it
// has ended.
func waitRigJob(t *testing.T, s *Server, id, status string) rigJob {
	t.Helper()
	var j rigJob
	for deadline := time.Now().Add(60 * time.Second); ; time.Sleep(10 * time.Millisecond) {
		j, _ = s.genRigJobs.view(id)
		_, err := os.Stat(s.rigInputFile(id))
		if j.Status == status && (j.Finished == nil || os.IsNotExist(err)) {
			return j
		}
		if time.Now().After(deadline) {
			t.Fatalf("job %s is %q (%s), want %q; input: %v; log:\n%s", id, j.Status, j.Error, status, err, strings.Join(s.genMgr.RecentLogs("rig"), "\n"))
		}
	}
}

// rigFiles are the names of the files in the folder of the rig jobs.
func rigFiles(s *Server) (names []string) {
	entries, _ := os.ReadDir(s.rigDir())
	for _, e := range entries {
		names = append(names, e.Name())
	}
	return names
}

// add3DJob adds a 3D job of this server, with the model b when it succeeded.
func add3DJob(t *testing.T, s *Server, id, status string, b []byte) {
	t.Helper()
	now := time.Now()
	j := &model3DJob{genJob: genJob{ID: id, InstanceID: "3d", Status: status, Submitted: now}}
	if status != jobRunning {
		j.Finished = &now
	}
	if b != nil {
		if err := os.MkdirAll(s.model3DDir(), 0o755); err != nil {
			t.Fatal(err)
		}
		j.path = filepath.Join(s.model3DDir(), id+".glb")
		if err := os.WriteFile(j.path, b, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	s.gen3D.add(j)
}

// takeGPU books GPU 0, so that the next jobs wait until free is called.
func takeGPU(t *testing.T, s *Server) (free func()) {
	t.Helper()
	ticket, err := s.genQueue.Submit(0, "other", generation.KindSD)
	if err != nil {
		t.Fatal(err)
	}
	return ticket.Done
}

// takeGLBTurn is somebody who reads a 3D model until end is called.
func takeGLBTurn(t *testing.T, s *Server) (end func()) {
	t.Helper()
	took, free, done := make(chan struct{}), make(chan struct{}), make(chan struct{})
	go func() {
		defer close(done)
		s.glbTurn.do(context.Background(), func() error {
			close(took)
			<-free
			return nil
		})
	}()
	<-took
	end = sync.OnceFunc(func() {
		close(free)
		<-done
	})
	t.Cleanup(end)
	return end
}

func TestRigJobs(t *testing.T) {
	s := rigServer(t, fakeRig(fakeRigHuman))
	s.bench = benchmark.NewStore(t.TempDir(), nil)
	var mu sync.Mutex
	phases := map[string][]string{}
	s.genRigJobs.onUpdate = func(j rigJob) {
		mu.Lock()
		defer mu.Unlock()
		if seen := phases[j.ID]; len(seen) == 0 || seen[len(seen)-1] != j.Phase {
			phases[j.ID] = append(seen, j.Phase)
		}
	}
	in := figure(t, 40)
	add3DJob(t, s, "3f9c0a12b4d5e6f7", jobSucceeded, in)
	for name, tc := range map[string]struct {
		request *http.Request
		source  string
		names   glb.Scheme
		seed    int
	}{
		"an upload":        {formRig(map[string]string{"model": "rig", "seed": "42"}, in), "", glb.Mixamo, 42},
		"a 3D job":         {jsonRig(`{"job": "3f9c0a12b4d5e6f7", "bone_names": "godot", "seed": 7}`), "3f9c0a12b4d5e6f7", glb.Godot, 7},
		"a 3D job, a form": {formRig(map[string]string{"job": "3f9c0a12b4d5e6f7", "bone_names": "none", "model": "skintokens-f16", "seed": "0"}), "3f9c0a12b4d5e6f7", glb.NoNames, 0},
	} {
		id := createdID(t, postRig(s, tc.request))
		j := rigResponse(waitRigJob(t, s, id, jobSucceeded))
		file := rigModel(s, id, "")
		out := file.Body.Bytes()
		if j.InstanceID != "rig" || j.ModelSet != "skintokens-f16" || j.SourceJob != tc.source || j.Seed != tc.seed || j.BoneNames != tc.names ||
			j.Skeleton != "humanoid" || j.Joints != len(human) || j.Triangles != 40 || j.Vertices != 42 || j.SizeBytes != len(out) ||
			j.ModelURL != "/v1/3d/rig/jobs/"+id+"/model" || j.Phase != "" || j.Started == nil || j.Finished == nil {
			t.Errorf("%s: job = %+v", name, j)
		}
		if file.Code != http.StatusOK || file.Header().Get("Content-Type") != "model/gltf-binary" ||
			file.Header().Get("Content-Disposition") != `attachment; filename="skintokens-f16-`+id+`.glb"` {
			t.Errorf("%s: the download is %d, %v", name, file.Code, file.Header())
		}
		// Everything that the input had is still there.
		before, binBefore, _ := unpackGLB(in)
		after, binAfter, err := unpackGLB(out)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		for _, key := range []string{"materials", "textures", "images"} {
			if !reflect.DeepEqual(before[key], after[key]) {
				t.Errorf("%s: %s = %v, they were %v", name, key, after[key], before[key])
			}
		}
		if !bytes.HasPrefix(binAfter, binBefore) {
			t.Errorf("%s: the vertices, the triangles or the picture changed", name)
		}
		want := map[glb.Scheme]string{glb.Mixamo: "mixamorig:Hips", glb.Godot: "Hips", glb.NoNames: "bone_0"}[tc.names]
		if got := bones(t, out); len(got) != len(human) || got[0] != want {
			t.Errorf("%s: the bones are %q", name, got)
		}
		mu.Lock()
		if got := phases[id]; !slices.Equal(got, []string{rigPhaseRigging, rigPhaseFinishing, ""}) {
			t.Errorf("%s: phases = %q", name, got)
		}
		mu.Unlock()
	}
	nothingLeft(t, s)
	testutil.WaitFor(t, "the jobs in Live Performance", func() bool { return len(s.bench.Timings("")) == 3 })
	if got := s.bench.Timings("")[0]; got.OutputUnit != "rig" || got.Outputs != 1 || got.Engine != genTarget("rig") {
		t.Errorf("timing = %+v", got)
	}

	// The same seed gives the same file, and another one another file. Without
	// a seed, the job says which one it got.
	file := func(seed string) []byte {
		id := createdID(t, postRig(s, formRig(map[string]string{"seed": seed}, in)))
		waitRigJob(t, s, id, jobSucceeded)
		return rigModel(s, id, "").Body.Bytes()
	}
	if one, two := file("1"), file("2"); bytes.Equal(one, two) || !bytes.Equal(two, file("2")) {
		t.Error("the seeds 1 and 2 gave the same file, or seed 2 gave two files")
	}
	random := map[int]bool{}
	for range 3 {
		p, e := readRigRequest(httptest.NewRecorder(), jsonRig(`{"job": "3f9c0a12b4d5e6f7", "seed": null, "bone_names": ""}`), "")
		if e != nil || p.seed < 0 || p.boneNames != glb.Mixamo {
			t.Errorf("defaults = %+v, %v", p, e)
		}
		random[p.seed] = true
	}
	if len(random) != 3 {
		t.Errorf("the random seeds repeat: %v", random)
	}
}

// A 3D job can be deleted as soon as the rig job is made.
func TestRigJobAfterIts3DJobIsGone(t *testing.T) {
	s := rigServer(t, fakeRig(fakeRigHuman))
	free := takeGPU(t, s)
	add3DJob(t, s, "3f9c", jobSucceeded, figure(t, 12))
	id := createdID(t, postRig(s, jsonRig(`{"job": "3f9c"}`)))
	if j, _ := s.genRigJobs.view(id); j.Status != jobQueued || j.Phase != rigPhaseQueued || j.Position != 1 {
		t.Errorf("the waiting job = %+v", j)
	}
	if delete3D(s, "3f9c") != http.StatusNoContent {
		t.Fatal("the 3D job was not deleted")
	}
	free()
	if j := waitRigJob(t, s, id, jobSucceeded); j.Triangles != 12 || j.SourceJob != "3f9c" {
		t.Errorf("job = %+v", j)
	}
}

// unread fails the test when a request's body is read.
type unread struct{ t *testing.T }

func (u unread) Read([]byte) (int, error) {
	u.t.Error("the body was read")
	return 0, io.EOF
}

// zeros is a file of any size.
type zeros struct{}

func (zeros) Read(b []byte) (int, error) {
	clear(b)
	return len(b), nil
}

// largeUpload is a form with a file of size bytes. Nothing says so before the
// body is read.
func largeUpload(size int64) *http.Request {
	r := formRig(nil, []byte("here"))
	form, _ := io.ReadAll(r.Body)
	head, tail, _ := bytes.Cut(form, []byte("here"))
	large := httptest.NewRequest("POST", "/v1/3d/rig/jobs", io.MultiReader(bytes.NewReader(head), io.LimitReader(zeros{}, size), bytes.NewReader(tail)))
	large.Header = r.Header
	return large
}

// Every refusal, and that it leaves no file and no job.
func TestRigRequestRefused(t *testing.T) {
	s := rigServer(t, rigEcho)
	addInstance(t, s, generation.Instance{ID: "img", ModelSetID: "ming-image", Port: 8081, Enabled: true, ReservedMiB: 1024})
	good := figure(t, 4)
	add3DJob(t, s, "done", jobSucceeded, good)
	add3DJob(t, s, "busy", jobRunning, nil)
	add3DJob(t, s, "bad", jobFailed, nil)
	add3DJob(t, s, "lost", jobSucceeded, good)
	if err := os.Remove(filepath.Join(s.model3DDir(), "lost.glb")); err != nil {
		t.Fatal(err)
	}
	change := func(key, value string) []byte {
		return edited(t, good, func(doc map[string]any) {
			var v any
			if err := json.Unmarshal([]byte(value), &v); err != nil {
				t.Fatal(err)
			}
			doc[key] = v
		})
	}
	form := func(field, value string) *http.Request { return formRig(map[string]string{field: value}, good) }
	tooLarge := formRig(nil, good)
	tooLarge.ContentLength, tooLarge.Body = rigBodyLimit+1, io.NopCloser(unread{t})
	for name, tc := range map[string]struct {
		request    *http.Request
		status     int
		code, want string
	}{
		"nothing":               {formRig(nil), 400, "missing_input", "the request has no model; send one model: a GLB file as file, or the ID of a 3D job as job"},
		"nothing in JSON":       {jsonRig(`{"job": ""}`), 400, "missing_input", "has no model"},
		"both":                  {form("job", "done"), 400, "too_many_inputs", "send one model"},
		"two files":             {formRig(nil, good, good), 400, "too_many_inputs", "send one model"},
		"a file in JSON":        {jsonRig(`{"file": "Z2xURg=="}`), 400, "bad_request", "a file goes into a multipart form"},
		"too large":             {largeUpload(rigFileLimit + 1), 413, "too_large", "the file is larger than 256 MiB"},
		"too large, it says so": {tooLarge, 413, "too_large", "the request is larger than 256 MiB"},
		"too large for JSON":    {jsonRig(`{"file": "` + strings.Repeat("A", rigJSONLimit) + `"}`), 413, "too_large", "larger than 64 KiB; send a file in a multipart form"},
		"a text":                {formRig(nil, []byte("a golem")), 400, "bad_glb", "not a GLB file"},
		"an empty file":         {formRig(nil, nil), 400, "bad_glb", "not a GLB file"},
		"cut off":               {formRig(nil, good[:len(good)/2]), 400, "bad_glb", "its header says"},
		"a skeleton":            {formRig(nil, change("skins", `[{"joints": [0]}]`)), 400, "already_rigged", "the model already has a skeleton; send it without one"},
		"an animation":          {formRig(nil, change("animations", `[{}]`)), 400, "has_animation", "has an animation"},
		"Draco":                 {formRig(nil, change("extensionsRequired", `["KHR_draco_mesh_compression"]`)), 400, "unsupported_glb", "the file is compressed with KHR_draco_mesh_compression; save it without compression"},
		"KTX2":                  {formRig(nil, change("extensionsUsed", `["KHR_texture_basisu"]`)), 400, "unsupported_glb", "KTX2 textures (KHR_texture_basisu); save it with PNG, JPEG or WebP textures"},
		"no triangles":          {formRig(nil, change("nodes", `[{}]`)), 400, "no_triangles", "no triangles"},
		"an unknown 3D job":     {jsonRig(`{"job": "nope"}`), 404, "job_not_found", `no 3D job "nope"`},
		"a path as a 3D job":    {jsonRig(`{"job": "../3d/done"}`), 404, "job_not_found", "no 3D job"},
		"a 3D job without file": {jsonRig(`{"job": "lost"}`), 404, "job_not_found", "no 3D job"},
		"a running 3D job":      {jsonRig(`{"job": "busy"}`), 409, "job_not_ready", "the 3D job is running"},
		"a failed 3D job":       {jsonRig(`{"job": "bad"}`), 409, "job_not_ready", "the 3D job is failed"},
		"a negative seed":       {form("seed", "-1"), 400, "bad_seed", "seed must be a whole number from 0 to 2147483647"},
		"a large seed":          {form("seed", "2147483648"), 400, "bad_seed", "whole number"},
		"a list as the seed":    {jsonRig(`{"job": "done", "seed": [1]}`), 400, "bad_seed", "whole number"},
		"unknown bone names":    {form("bone_names", "Mixamo"), 400, "bad_bone_names", "bone_names must be mixamo, godot or none"},
		"an unknown field":      {form("beams", "4"), 400, "bad_request", `unknown field "beams"`},
		"a long field":          {form("model", strings.Repeat("m", 2000)), 400, "bad_request", "too long"},
		"a long field in JSON":  {jsonRig(`{"job": "` + strings.Repeat("j", 2000) + `"}`), 400, "bad_request", "too long"},
		"not JSON":              {jsonRig("golem"), 400, "bad_request", "not valid JSON or a multipart form"},
		"an unknown model":      {form("model", "nope"), 404, "model_not_found", "model not found: nope"},
		"another kind":          {form("model", "img"), 400, "not_rig_model", "model img is not a rigging model"},
	} {
		rec := postRig(s, tc.request)
		var answer struct {
			Error struct{ Code, Message string }
		}
		json.Unmarshal(rec.Body.Bytes(), &answer)
		if rec.Code != tc.status || answer.Error.Code != tc.code || !strings.Contains(answer.Error.Message, tc.want) {
			t.Errorf("%s: %d %s, want %d %s: %s", name, rec.Code, rec.Body, tc.status, tc.code, tc.want)
		}
		if left := rigFiles(s); len(left) != 0 {
			t.Fatalf("%s: left %q", name, left)
		}
	}

	// About the instance.
	refused := func(name string, status int, code, want string) {
		t.Helper()
		rec := postRig(s, formRig(nil, good))
		if rec.Code != status || !strings.Contains(rec.Body.String(), `"`+code+`"`) || !strings.Contains(rec.Body.String(), want) {
			t.Errorf("%s: %d %s, want %d %s: %s", name, rec.Code, rec.Body, status, code, want)
		}
		if left := rigFiles(s); len(left) != 0 {
			t.Errorf("%s: left %q", name, left)
		}
	}
	free := takeGPU(t, s)
	for range generation.MaxWaitingPerGPU {
		if _, err := s.genQueue.Submit(0, "other", generation.KindSD); err != nil {
			t.Fatal(err)
		}
	}
	refused("a full queue", 429, "queue_full", "too many generation jobs are waiting")
	if rec := postRig(s, formRig(nil, good)); rec.Header().Get("Retry-After") == "" {
		t.Error("a full queue: no Retry-After")
	}
	free()
	rigAction(s, "rig", "disable")
	refused("disabled", 503, "backend_unavailable", "backend rig is disabled")
	if err := s.gen.EditInstance("rig", func(i *generation.Instance) { i.Enabled, i.ReservedMiB = true, 0 }); err != nil {
		t.Fatal(err)
	}
	refused("not measured", 503, "backend_unavailable", "has no VRAM reservation yet")
	if err := s.gen.DeleteInstance("rig"); err != nil {
		t.Fatal(err)
	}
	refused("no instance", 404, "model_not_found", "there is no rigging instance; download SkinTokens and add an instance on the toolchest's Server page")
	s.cfg.GenerationEnabled = false
	refused("generation off", 404, "not_found", "rig generation is not enabled")
	if got := s.genRigJobs.list(nil); len(got) != 0 {
		t.Errorf("jobs = %+v", got)
	}
}

// Without a model, the instance on the GPU with the fewest jobs is taken, as
// long as all usable ones have the same model set.
func TestRigJobPicksTheInstance(t *testing.T) {
	s := rigServer(t, rigHang)
	for id, gpu := range map[string]int{"rig-2": 1, "skintokens-f16": 2} {
		addInstance(t, s, generation.Instance{ID: id, ModelSetID: "skintokens-f16", GPU: gpu, Enabled: id == "rig-2", ReservedMiB: 5632})
	}
	free := takeGPU(t, s)
	defer free()
	if inst, pe := s.pickRigInstance(""); pe != nil || inst.ID != "rig-2" {
		t.Errorf("rig is busy: %q, %+v", inst.ID, pe)
	}
	for range 2 {
		if _, err := s.genQueue.Submit(1, "other", generation.KindSD); err != nil {
			t.Fatal(err)
		}
	}
	if inst, pe := s.pickRigInstance(""); pe != nil || inst.ID != "rig" {
		t.Errorf("rig-2 has more jobs: %q, %+v", inst.ID, pe)
	}

	set := mustSet(t, s, "skintokens-f16")
	set.ID, set.CatalogID = "skintokens-other", ""
	if err := s.gen.AddModelSet(set); err != nil {
		t.Fatal(err)
	}
	addInstance(t, s, generation.Instance{ID: "other-rig", ModelSetID: set.ID, GPU: 1, Enabled: true, ReservedMiB: 5632})
	if _, pe := s.pickRigInstance(""); pe == nil || pe.status != 400 || pe.code != "model_required" || !strings.Contains(pe.msg, "set model to one of: rig, rig-2, other-rig") {
		t.Errorf("two sets: %+v", pe)
	}
	if inst, pe := s.pickRigInstance("skintokens-other"); pe != nil || inst.ID != "other-rig" {
		t.Errorf("one of two sets: %q, %+v", inst.ID, pe)
	}
	// An instance that cannot be used does not count.
	if err := s.gen.EditInstance("other-rig", func(i *generation.Instance) { i.Enabled = false }); err != nil {
		t.Fatal(err)
	}
	if inst, pe := s.pickRigInstance(""); pe != nil || inst.ID != "rig" {
		t.Errorf("the other set is disabled: %q, %+v", inst.ID, pe)
	}
}

// The download can have other bone names than the job.
func TestRigBoneNames(t *testing.T) {
	s := rigServer(t, fakeRig(fakeRigHuman))
	first := map[string]string{"mixamo": "mixamorig:Hips", "godot": "Hips", "none": "bone_0"}
	id := createdID(t, postRig(s, formRig(map[string]string{"bone_names": "godot"}, figure(t, 30))))
	waitRigJob(t, s, id, jobSucceeded)
	own := rigModel(s, id, "").Body.Bytes()
	for names, want := range first {
		rec := rigModel(s, id, "?bone_names="+names)
		if got := bones(t, rec.Body.Bytes()); rec.Code != http.StatusOK || got[0] != want || len(got) != len(human) {
			t.Errorf("%s: %d, %q", names, rec.Code, got)
		}
		if rec.Header().Get("Content-Type") != "model/gltf-binary" || !strings.Contains(rec.Header().Get("Content-Disposition"), id+".glb") {
			t.Errorf("%s: %v", names, rec.Header())
		}
		if same := bytes.Equal(rec.Body.Bytes(), own); same != (names == "godot") {
			t.Errorf("%s: the same file as the job's: %v", names, same)
		}
	}
	// A part of a file with other names, as a download that goes on asks for.
	r := withID(httptest.NewRequest("GET", "/?bone_names=mixamo", nil), id)
	r.Header.Set("Range", "bytes=0-3")
	rec := httptest.NewRecorder()
	s.handleRigModel(rec, r)
	if rec.Code != http.StatusPartialContent || rec.Body.String() != "glTF" {
		t.Errorf("a part: %d %q", rec.Code, rec.Body)
	}
	if rec := rigModel(s, id, "?bone_names=unity"); rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), "bad_bone_names") {
		t.Errorf("unknown names: %d %s", rec.Code, rec.Body)
	}
	if got := rigFiles(s); !slices.Equal(got, []string{id + ".glb"}) {
		t.Errorf("files = %q", got)
	}

	// The names of a skeleton that is not human-like are always bone_N.
	useRigEngine(t, s, fakeRig(fakeRigPlain))
	id = createdID(t, postRig(s, formRig(nil, figure(t, 30))))
	if j := waitRigJob(t, s, id, jobSucceeded); j.Skeleton != "other" || j.Joints != 1 || j.BoneNames != glb.Mixamo {
		t.Errorf("job = %+v", j)
	}
	if got := bones(t, rigModel(s, id, "?bone_names=godot").Body.Bytes()); !slices.Equal(got, []string{"bone_0"}) {
		t.Errorf("the bones of another skeleton are %q", got)
	}
}

// Jobs that are sent at the same time get their own models back.
func TestRigJobsTogether(t *testing.T) {
	s := rigServer(t, fakeRig(fakeRigHuman))
	var wg sync.WaitGroup
	for n := range 4 {
		wg.Go(func() {
			rec := postRig(s, formRig(map[string]string{"seed": strconv.Itoa(n)}, figure(t, 10+n)))
			var out struct{ ID string }
			if json.Unmarshal(rec.Body.Bytes(), &out); rec.Code != http.StatusAccepted {
				t.Errorf("job %d: %d %s", n, rec.Code, rec.Body)
				return
			}
			testutil.Eventually(t, func() bool { j, _ := s.genRigJobs.view(out.ID); return j.Finished != nil }, "waiting for job %d", n)
			j, _ := s.genRigJobs.view(out.ID)
			info, err := glb.Read(rigModel(s, out.ID, "").Body.Bytes())
			if j.Status != jobSucceeded || j.Seed != n || j.Triangles != 10+n || err != nil || info.Triangles != 10+n {
				t.Errorf("job %d = %+v; its file has %+v, %v", n, j, info, err)
			}
		})
	}
	wg.Wait()
	nothingLeft(t, s)
}

// The instance is disabled while one job runs and one waits.
func TestRigJobsAndDisable(t *testing.T) {
	s := rigServer(t, rigHang)
	running := createdID(t, postRig(s, formRig(nil, figure(t, 4))))
	testutil.WaitFor(t, "the run", func() bool { return s.genMgr.IsRunning("rig") })
	waiting := createdID(t, postRig(s, formRig(nil, figure(t, 4))))
	if rec := rigAction(s, "rig", "disable"); rec.Code != http.StatusOK {
		t.Fatalf("disable: %d %s", rec.Code, rec.Body)
	}
	for id, want := range map[string]string{running: "the instance was stopped while it worked", waiting: "the instance is disabled"} {
		if j := waitRigJob(t, s, id, jobFailed); j.Error != want || j.Phase != "" || rigResponse(j).ModelURL != "" {
			t.Errorf("job = %+v, want %q", j, want)
		}
		if rec := rigModel(s, id, ""); rec.Code != http.StatusConflict || !strings.Contains(rec.Body.String(), "the job is failed") {
			t.Errorf("model of a failed job: %d %s", rec.Code, rec.Body)
		}
	}
	nothingLeft(t, s)
}

func TestRigJobCancel(t *testing.T) {
	s := rigServer(t, rigHang)
	running := createdID(t, postRig(s, formRig(nil, figure(t, 4))))
	testutil.WaitFor(t, "the run", func() bool { return s.genMgr.IsRunning("rig") })
	waiting, next := createdID(t, postRig(s, formRig(nil, figure(t, 4)))), createdID(t, postRig(s, formRig(nil, figure(t, 4))))
	pid := s.genMgr.PID("rig")
	if code := deleteRig(s, waiting); code != http.StatusNoContent {
		t.Fatalf("delete: %d", code)
	}
	waitRigJob(t, s, waiting, jobCancelled)
	if j, _ := s.genRigJobs.view(next); j.Position != 1 || s.genMgr.PID("rig") != pid {
		t.Errorf("after the waiting job went: %+v", j)
	}
	useRigEngine(t, s, fakeRig(fakeRigHuman)) // for the next job
	start := time.Now()
	deleteRig(s, running)
	if j, _ := s.genRigJobs.view(running); j.Status != jobCancelled || j.Finished == nil || j.Error != "" {
		t.Errorf("the cancelled job = %+v", j)
	}
	testutil.WaitFor(t, "the end of the program", func() bool { return s.genMgr.PID("rig") != pid })
	if took := time.Since(start); took > 5*time.Second {
		t.Errorf("the program ended after %v", took)
	}
	waitRigJob(t, s, next, jobSucceeded)
	waitRigJob(t, s, running, jobCancelled)
	// A second DELETE removes the job, and the DELETE of a finished one its
	// file too.
	for _, id := range []string{running, next} {
		deleteRig(s, id)
		if _, ok := s.genRigJobs.view(id); ok {
			t.Errorf("job %s is still there", id)
		}
	}
	if left := rigFiles(s); len(left) != 0 {
		t.Errorf("files = %q", left)
	}
	nothingLeft(t, s)
}

// Every way a job can fail after it was made. The next job works.
func TestRigJobErrors(t *testing.T) {
	s := rigServer(t, "")
	for name, tc := range map[string]struct {
		script, want string
		limit        time.Duration
	}{
		"too long":         {script: rigHang, limit: 300 * time.Millisecond, want: "the rig was not ready after 10 minutes"},
		"a crash":          {script: rigOnGPU + "exit 134", want: "the engine crashed (aborted); Engine notes on the Server page have its log"},
		"a moved vertex":   {script: fakeRig(fakeRigMoved), want: "the engine's file is wrong: the engine changed the mesh: vertex 0 is at another place"},
		"no skeleton":      {script: rigEcho, want: "the engine's file is wrong: the GLB file has no skeleton"},
		"not a file":       {script: rigOnGPU + `echo golem > "$4"`, want: "the engine's file is wrong: not a GLB file"},
		"the engine's own": {script: rigOnGPU + "echo 'mesh has no volume' >&2\nexit 1", want: "mesh has no volume"},
	} {
		useRigEngine(t, s, tc.script)
		s.testRigTimeout = tc.limit
		id := createdID(t, postRig(s, formRig(nil, figure(t, 4))))
		if j := waitRigJob(t, s, id, jobFailed); j.Error != tc.want {
			t.Errorf("%s: %q, want %q", name, j.Error, tc.want)
		}
		if left := rigFiles(s); len(left) != 0 {
			t.Errorf("%s: left %q", name, left)
		}
		// Clients know that a stopped instance takes jobs.
		if got := s.genV1Model(mustInstance(t, s, "rig"))["meta"].(map[string]any)["state"]; got != "stopped" {
			t.Errorf("%s: the state in /v1/models is %q", name, got)
		}
		nothingLeft(t, s)
	}
	s.testRigTimeout = 0
	useRigEngine(t, s, fakeRig(fakeRigHuman))
	waitRigJob(t, s, createdID(t, postRig(s, formRig(nil, figure(t, 4)))), jobSucceeded)
}

// A shutdown with one job running and one waiting, and the start after it.
func TestRigJobsAfterARestart(t *testing.T) {
	s := rigServer(t, fakeRig(fakeRigHuman))
	s.openGenJobs()
	done := createdID(t, postRig(s, formRig(nil, figure(t, 4))))
	file := waitRigJob(t, s, done, jobSucceeded).path
	useRigEngine(t, s, rigHang)
	running := createdID(t, postRig(s, formRig(nil, figure(t, 4))))
	testutil.WaitFor(t, "the run", func() bool { return s.genMgr.IsRunning("rig") })
	waiting := createdID(t, postRig(s, formRig(nil, figure(t, 4))))
	s.Shutdown()
	if s.genMgr.IsActive("rig") {
		t.Error("the program still runs")
	}
	waitRigJob(t, s, waiting, jobFailed)
	nothingLeft(t, s)

	// What stays when toolchest is killed.
	for _, name := range []string{"0123456789abcdef-input.glb", done + "-copy-1.glb"} {
		if err := os.WriteFile(filepath.Join(s.rigDir(), name), []byte("glTF"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	again := &Server{cfg: s.cfg, gen: s.gen}
	again.openGenJobs()
	if got := rigFiles(s); !slices.Equal(got, []string{done + ".glb"}) {
		t.Errorf("files = %q", got)
	}
	if j, _ := again.genRigJobs.view(done); j.Status != jobSucceeded || j.path != file || j.Joints != len(human) || j.BoneNames != glb.Mixamo {
		t.Errorf("the finished job = %+v", j)
	}
	if rec := rigModel(again, done, ""); rec.Code != http.StatusOK || len(bones(t, rec.Body.Bytes())) != len(human) {
		t.Errorf("its model: %d", rec.Code)
	}
	for _, id := range []string{running, waiting} {
		if j, _ := again.genRigJobs.view(id); j.Status != jobFailed || j.Error != jobRestartedError || j.Finished == nil {
			t.Errorf("a job that had not finished = %+v", j)
		}
	}
	again.genRigJobs.prune(time.Now().Add(25 * time.Hour))
	if got := again.genRigJobs.list(nil); len(got) != 0 || len(rigFiles(s)) != 0 {
		t.Errorf("after 25 hours: %+v, %q", got, rigFiles(s))
	}
}

// Only one caller reads a model at a time, and one whose context ends while it
// waits leaves without a turn.
func TestGLBTurn(t *testing.T) {
	var turn glbTurn
	var inside, most, ran atomic.Int32
	var wg sync.WaitGroup
	for range 20 {
		wg.Go(func() {
			err := turn.do(context.Background(), func() error {
				now := inside.Add(1)
				if now > most.Load() {
					most.Store(now)
				}
				time.Sleep(time.Millisecond)
				inside.Add(-1)
				ran.Add(1)
				return nil
			})
			if err != nil {
				t.Error(err)
			}
		})
	}
	wg.Wait()
	if most.Load() != 1 || ran.Load() != 20 {
		t.Errorf("%d at a time, %d ran", most.Load(), ran.Load())
	}

	failed := errors.New("failed")
	if err := turn.do(context.Background(), func() error { return failed }); err != failed {
		t.Errorf("error = %v", err)
	}
	func() {
		defer func() { recover() }()
		turn.do(context.Background(), func() error { panic("a bad file") })
	}()
	ctx, cancel := context.WithCancel(context.Background())
	never := func() error { t.Error("it ran for a client that went away"); return nil }
	err := turn.do(context.Background(), func() error {
		time.AfterFunc(20*time.Millisecond, cancel)
		if err := turn.do(ctx, never); !errors.Is(err, context.Canceled) {
			t.Errorf("waiting: %v", err)
		}
		return nil
	})
	if err != nil {
		t.Errorf("after a panic: %v", err)
	}
	if err := turn.do(ctx, never); !errors.Is(err, context.Canceled) {
		t.Errorf("with a free turn: %v", err)
	}
}

// A client that goes away while its request waits for the turn gives up its
// place at once: the answer ends, its file goes, and no job is made.
func TestRigClientGoesAway(t *testing.T) {
	s := rigServer(t, fakeRig(fakeRigHuman))
	id := createdID(t, postRig(s, formRig(nil, figure(t, 30))))
	waitRigJob(t, s, id, jobSucceeded)
	router := s.buildRouter()
	var open atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		open.Add(1)
		defer open.Add(-1)
		router.ServeHTTP(w, r)
	}))
	defer srv.Close()
	end := takeGLBTurn(t, s)

	upload := formRig(nil, figure(t, 30))
	form, _ := io.ReadAll(upload.Body)
	for name, tc := range map[string]struct {
		method, path string
		body         io.Reader
		waits        func() bool
	}{
		"an upload": {"POST", "", bytes.NewReader(form), nil},
		// Its length is not known before, and something comes after the form.
		"an upload in chunks": {"POST", "", io.MultiReader(bytes.NewReader(form), strings.NewReader("the end\r\n")), nil},
		"a download":          {"GET", "/" + id + "/model?bone_names=godot", nil, nil},
	} {
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		r, err := http.NewRequestWithContext(ctx, tc.method, srv.URL+"/v1/3d/rig/jobs"+tc.path, tc.body)
		if err != nil {
			t.Fatal(err)
		}
		if tc.body != nil {
			r.Header = upload.Header.Clone()
		}
		gone := make(chan error, 1)
		go func() {
			resp, err := srv.Client().Do(r)
			if err == nil {
				resp.Body.Close()
				err = errors.New(resp.Status)
			}
			gone <- err
		}()
		testutil.WaitFor(t, name, func() bool { return open.Load() == 1 && (tc.body == nil || len(rigFiles(s)) == 2) })
		time.Sleep(50 * time.Millisecond) // until it waits for the turn
		if open.Load() != 1 {
			t.Fatalf("%s: it did not wait: %v", name, <-gone)
		}
		cancel()
		if err := <-gone; !errors.Is(err, context.Canceled) {
			t.Errorf("%s: %v", name, err)
		}
		testutil.WaitFor(t, "the end of "+name, func() bool { return open.Load() == 0 })
		if got := rigFiles(s); !slices.Equal(got, []string{id + ".glb"}) {
			t.Errorf("%s: files = %q", name, got)
		}
	}
	if got := s.genRigJobs.list(nil); len(got) != 1 {
		t.Errorf("jobs = %+v", got)
	}
	end()
	if rec := rigModel(s, id, "?bone_names=none"); rec.Code != http.StatusOK {
		t.Errorf("the next download: %d %s", rec.Code, rec.Body)
	}
}

// A job takes the turn too, before the engine and after it. After the engine it
// has no GPU, so another reader never holds one back. A cancelled job leaves.
func TestRigJobWaitsForItsTurn(t *testing.T) {
	s := rigServer(t, fakeRig(fakeRigHuman))
	free := takeGPU(t, s)
	before := createdID(t, postRig(s, formRig(nil, figure(t, 4))))
	end := takeGLBTurn(t, s)
	free()
	testutil.WaitFor(t, "the job to begin", func() bool { j, _ := s.genRigJobs.view(before); return j.Phase == rigPhaseRigging })
	time.Sleep(50 * time.Millisecond)
	if logs := s.genMgr.RecentLogs("rig"); len(logs) != 0 {
		t.Errorf("the engine started without the model: %q", logs)
	}
	deleteRig(s, before)
	waitRigJob(t, s, before, jobCancelled)
	testutil.WaitFor(t, "the GPU", func() bool { return s.genQueue.Load(0) == 0 })
	end()

	// The cancelled job may still do its last update.
	s.genRigJobs.mu.Lock()
	s.genRigJobs.onUpdate = func(j rigJob) {
		if j.Phase == rigPhaseFinishing {
			end = takeGLBTurn(t, s)
		}
	}
	s.genRigJobs.mu.Unlock()
	after := createdID(t, postRig(s, formRig(nil, figure(t, 4))))
	testutil.Eventually(t, func() bool { j, _ := s.genRigJobs.view(after); return j.Phase == rigPhaseFinishing }, "waiting for the engine")
	time.Sleep(50 * time.Millisecond)
	if j, _ := s.genRigJobs.view(after); j.Phase != rigPhaseFinishing || s.genQueue.Load(0) != 0 {
		t.Errorf("job = %+v, and the GPU has %d jobs", j, s.genQueue.Load(0))
	}
	deleteRig(s, after)
	waitRigJob(t, s, after, jobCancelled)
	end()
	if left := rigFiles(s); len(left) != 0 {
		t.Errorf("files = %q", left)
	}
}

func TestRigRoutes(t *testing.T) {
	s := rigServer(t, rigEcho)
	s.cfg.APIKey = "secret"
	router := s.buildRouter()
	do := func(method, path, key string) *httptest.ResponseRecorder {
		rec := httptest.NewRecorder()
		req := httptest.NewRequest(method, path, nil)
		if key != "" {
			req.Header.Set("Authorization", "Bearer "+key)
		}
		router.ServeHTTP(rec, req)
		return rec
	}
	const jobs = "/v1/3d/rig/jobs"
	const id = jobs + "/0000000000000000"
	for path, methods := range map[string][]string{jobs: {"GET", "POST"}, id: {"GET", "DELETE"}, id + "/model": {"GET"}} {
		for _, m := range methods {
			if rec := do(m, path, ""); rec.Code != http.StatusUnauthorized {
				t.Errorf("%s %s without a key: %d, want 401", m, path, rec.Code)
			}
			if rec := do(m, path, "secret"); path != jobs && (rec.Code != http.StatusNotFound || !strings.Contains(rec.Body.String(), "no rig job 0000000000000000")) {
				t.Errorf("%s %s: %d %s", m, path, rec.Code, rec.Body)
			}
		}
	}
	if rec := do("GET", jobs+"?status=done", "secret"); rec.Code != http.StatusBadRequest {
		t.Errorf("unknown status: %d", rec.Code)
	}
	if rec := do("GET", jobs, "secret"); rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"data":[]`) {
		t.Errorf("list: %d %s", rec.Code, rec.Body)
	}
	now := time.Now()
	s.genRigJobs.add(&rigJob{genJob: genJob{ID: "9a41", Status: jobSucceeded, Submitted: now, Finished: &now}})
	for _, path := range []string{jobs + "?status=succeeded", jobs + "/9a41"} {
		if rec := do("GET", path, "secret"); rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"model_url":"/v1/3d/rig/jobs/9a41/model"`) {
			t.Errorf("%s: %d %s", path, rec.Code, rec.Body)
		}
	}
	s.cfg.GenerationEnabled = false
	for path, m := range map[string]string{jobs: "POST", jobs + "/9a41": "GET", jobs + "/9a41/model": "GET"} {
		if rec := do(m, path, "secret"); rec.Code != http.StatusNotFound || !strings.Contains(rec.Body.String(), "rig generation is not enabled") {
			t.Errorf("%s %s with generation off: %d %s", m, path, rec.Code, rec.Body)
		}
	}
}

// Clients see the instance, and what a request may send.
func TestRigListed(t *testing.T) {
	s := rigServer(t, rigHang)
	addInstance(t, s, generation.Instance{ID: "ming", ModelSetID: "ming-image", Port: 8081, Enabled: true, ReservedMiB: 12000})
	list := func(query string) (ids []string, rig map[string]any) {
		t.Helper()
		rec := httptest.NewRecorder()
		s.handleV1Models(rec, httptest.NewRequest("GET", "/v1/models"+query, nil))
		var out struct {
			Data []struct {
				ID   string
				Meta map[string]any
			}
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil || rec.Code != http.StatusOK {
			t.Fatalf("%s: %d %s", query, rec.Code, rec.Body)
		}
		for _, m := range out.Data {
			ids = append(ids, m.ID)
			if m.ID == "rig" {
				rig = m.Meta
			}
		}
		return ids, rig
	}
	if ids, _ := list(""); len(ids) != 2 || !slices.Contains(ids, "ming") || !slices.Contains(ids, "rig") {
		t.Errorf("models = %q", ids)
	}
	ids, meta := list("?kind=rig")
	if !slices.Equal(ids, []string{"rig"}) {
		t.Fatalf("?kind=rig = %q", ids)
	}
	for key, want := range map[string]any{
		"kind": "rig", "api": []any{"3d.rig.jobs"}, "model_set": "skintokens-f16", "state": "stopped", "reserved_mib": 5632.0,
		"input_formats": []any{"glb"}, "bone_names": []any{"mixamo", "godot", "none"}, "max_file_bytes": 268435456.0, "max_vertices": 4194304.0,
	} {
		if !reflect.DeepEqual(meta[key], want) {
			t.Errorf("meta.%s = %v, want %v", key, meta[key], want)
		}
	}
	rec := httptest.NewRecorder()
	s.handleV1Model(rec, withChiParam(httptest.NewRequest("GET", "/v1/models/rig", nil), "model", "rig"))
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"3d.rig.jobs"`) {
		t.Errorf("/v1/models/rig: %d %s", rec.Code, rec.Body)
	}

	row := func() availableModelRow {
		for _, r := range s.genModelGroup().Rows {
			if r.ID == "rig" {
				return r
			}
		}
		t.Fatal("Available Models does not list the instance")
		return availableModelRow{}
	}
	if r := row(); r.Kind != "rig" || r.State != "" || !r.NoLoad || r.Tooltip != "rig · rig. It loads for each job, and unloads when the job is done." {
		t.Errorf("row = %+v", r)
	}
	id := createdID(t, postRig(s, formRig(nil, figure(t, 4))))
	testutil.WaitFor(t, "the run", func() bool { return s.genMgr.IsRunning("rig") })
	if _, meta := list("?kind=rig"); meta["state"] != "running" {
		t.Errorf("the state during a job is %v", meta["state"])
	}
	if r := row(); r.State != "loaded" {
		t.Errorf("the row during a job = %+v", r)
	}
	deleteRig(s, id)
	waitRigJob(t, s, id, jobCancelled)

	// Not when it cannot take a job.
	rigAction(s, "rig", "disable")
	if ids, _ := list("?kind=rig"); len(ids) != 0 {
		t.Errorf("disabled: %q", ids)
	}
}
