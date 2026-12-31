package api

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/tmac1973/llama-toolchest/internal/benchmark"
	"github.com/tmac1973/llama-toolchest/internal/builder"
	"github.com/tmac1973/llama-toolchest/internal/generation"
)

// The seeds that make the fake trellis-server do something else than
// answer with a model at once (mode "jobs").
const (
	seedStages  = 101 // log every stage first
	seedHang    = 102 // never answer
	seedFail    = 103 // log a reason and answer with an error
	seedNotGLB  = 104 // answer with something else
	seedExit    = 105 // end the program
	seedNoRoom  = 106 // run out of GPU memory
	fakePicture = "trellis-req-0.png"
)

// fakeTrellisJob is a /generate request to the fake trellis-server.
func fakeTrellisJob(w http.ResponseWriter, r *http.Request) {
	if f, _, err := r.FormFile("image"); err == nil {
		data, _ := io.ReadAll(f)
		os.WriteFile(filepath.Join(os.TempDir(), fakePicture), data, 0o644)
	}
	seed, _ := strconv.Atoi(r.FormValue("seed"))
	fmt.Printf("[trellis-server] generate 1-ec406e16: 1 image(s), seed %d\n", seed)
	switch seed {
	case seedStages:
		// As trellis-server logs them, with other lines between.
		for _, line := range []string{
			"[trellis] generating model with seed 42",
			"[1/6] preprocess trellis-req-0.png (BiRefNet bg removal, 1024 cascade)",
			"[2/6] DINOv3 conditioning",
			"[3/6] sparse-structure flow + decode",
			"      [flow] [####################] 12/12   14.7s  ~0s left",
			"[4/7] shape SLAT flow (LR 512 -> upsample -> HR 1024 cascade, max_tok=49152)",
			"[5/7] FlexiDualGrid shape decode -> mesh @res1024",
			"[2/6] a stage from before",
			"[6/7] texture SLAT flow + PBR decode",
			"[7/7] write trellis-req-0.glb",
			"  QEM simplify: F=18941600 -> target 300000 faces (default)",
		} {
			fmt.Println(line)
			time.Sleep(20 * time.Millisecond)
		}
		time.Sleep(300 * time.Millisecond)
	case seedHang:
		select {}
	case seedNoRoom:
		fmt.Println("[trellis] scheduler failed to allocate graph (out of memory on ROCm0: a 900-node graph needs a 9000 MiB buffer)")
		time.Sleep(100 * time.Millisecond)
		w.WriteHeader(http.StatusInternalServerError)
		io.WriteString(w, `{"error":"3D reconstruction failed"}`)
	case seedFail:
		fmt.Println("[trellis] no foreground in the picture")
		time.Sleep(100 * time.Millisecond)
		w.WriteHeader(http.StatusInternalServerError)
		io.WriteString(w, `{"error":"3D reconstruction failed"}`)
		return
	case seedNotGLB:
		io.WriteString(w, "<html>hello</html>")
		return
	case seedExit:
		os.Exit(3)
	}
	w.Write(smallGLB())
}

// smallGLB is a GLB file with 200 triangles and 100 vertices.
func smallGLB() []byte {
	doc := `{"accessors":[{"count":100},{"count":600}],"meshes":[{"primitives":[{"mode":4,"attributes":{"POSITION":0},"indices":1}]}]}`
	doc += strings.Repeat(" ", (4-len(doc)%4)%4)
	b := binary.LittleEndian.AppendUint32([]byte("glTF"), 2)
	b = binary.LittleEndian.AppendUint32(b, uint32(20+len(doc)))
	b = binary.LittleEndian.AppendUint32(b, uint32(len(doc)))
	return append(append(b, "JSON"...), doc...)
}

// measured3D gives an instance the reservation and the limit that Measure
// at resolution would.
func measured3D(t *testing.T, s *Server, id string, resolution int) {
	t.Helper()
	if err := s.gen.EditInstance(id, func(i *generation.Instance) {
		i.ReservedMiB, i.MeasuredSuggestedMiB, i.MeasuredPeakMiB, i.MeasuredResolution = 6656, 6656, 6000, resolution
	}); err != nil {
		t.Fatal(err)
	}
}

func testPicture(t *testing.T, format string, w, h int) []byte {
	t.Helper()
	img := image.NewNRGBA(image.Rect(0, 0, w, h))
	for i := range img.Pix {
		img.Pix[i] = uint8(i * 7)
	}
	var b bytes.Buffer
	var err error
	if format == "jpeg" {
		err = jpeg.Encode(&b, img, nil)
	} else {
		err = png.Encode(&b, img)
	}
	if err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

func readTestdata(t *testing.T, name string) []byte {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("testdata", name))
	if err != nil {
		t.Fatal(err)
	}
	return b
}

// form3D is a multipart request with the pictures and fields.
func form3D(t *testing.T, fields map[string]string, pictures ...[]byte) *http.Request {
	t.Helper()
	var body bytes.Buffer
	mw := multipart.NewWriter(&body)
	for k, v := range fields {
		mw.WriteField(k, v)
	}
	for _, p := range pictures {
		fw, _ := mw.CreateFormFile("image", "file.txt")
		fw.Write(p)
	}
	mw.Close()
	r := httptest.NewRequest("POST", "/v1/3d/jobs", &body)
	r.Header.Set("Content-Type", mw.FormDataContentType())
	return r
}

func json3D(t *testing.T, fields map[string]any) *http.Request {
	t.Helper()
	b, err := json.Marshal(fields)
	if err != nil {
		t.Fatal(err)
	}
	r := httptest.NewRequest("POST", "/v1/3d/jobs", bytes.NewReader(b))
	r.Header.Set("Content-Type", "application/json")
	return r
}

func post3D(s *Server, r *http.Request) *httptest.ResponseRecorder {
	rec := httptest.NewRecorder()
	s.handle3DCreate(rec, r)
	return rec
}

// --- the picture ------------------------------------------------------------

func TestCheck3DPictureKeepsPNGAndJPEG(t *testing.T) {
	for _, format := range []string{"png", "jpeg"} {
		in := testPicture(t, format, 80, 64)
		if out, e := check3DPicture(in); e != nil || !bytes.Equal(in, out) {
			t.Errorf("%s: changed, or refused: %v", format, e)
		}
	}
}

// A WebP picture becomes a PNG with the same size, colours and
// transparency. The pictures have eight blocks of 64×64 pixels; the lossy
// ones may be off by the little that WebP itself loses.
func TestCheck3DPictureWebP(t *testing.T) {
	blocks := []color.NRGBA{{0, 0, 0, 255}, {255, 255, 255, 255}, {255, 0, 0, 255}, {0, 255, 0, 255},
		{0, 0, 255, 255}, {128, 128, 128, 255}, {200, 150, 40, 255}, {40, 60, 90, 255}}
	for name, c := range map[string]struct {
		alpha     [2]uint8 // of the first and the second row of blocks
		tolerance int
	}{
		"colours-lossless.webp": {[2]uint8{255, 255}, 0},
		"colours.webp":          {[2]uint8{255, 255}, 3},
		"colours-alpha.webp":    {[2]uint8{65, 193}, 3},
	} {
		out, e := check3DPicture(readTestdata(t, name))
		if e != nil {
			t.Errorf("%s: %v", name, e)
			continue
		}
		img, err := png.Decode(bytes.NewReader(out))
		if err != nil || img.Bounds().Dx() != 256 || img.Bounds().Dy() != 128 {
			t.Errorf("%s: %v, %v", name, img.Bounds(), err)
			continue
		}
		for i, want := range blocks {
			got := color.NRGBAModel.Convert(img.At(i%4*64+32, i/4*64+32)).(color.NRGBA)
			want.A = c.alpha[i/4]
			for _, d := range []int{int(got.R) - int(want.R), int(got.G) - int(want.G), int(got.B) - int(want.B), 0} {
				if max(d, -d) > c.tolerance || got.A != want.A {
					t.Errorf("%s: block %d is %v, want %v", name, i, got, want)
					break
				}
			}
		}
	}
}

// A picture with only a trace of transparency goes to the server opaque and
// on white, so that its background is taken out. A picture that is cut out
// keeps its transparency.
func TestCheck3DPictureHaze(t *testing.T) {
	const w, h = 100, 100
	// The object is a red square of 40×40; around it is the given alpha,
	// and holes pixels of the first row are clear.
	picture := func(paper color.Color, alpha uint8, holes int) []byte {
		img := image.NewNRGBA(image.Rect(0, 0, w, h))
		for y := range h {
			for x := range w {
				c := color.NRGBAModel.Convert(paper).(color.NRGBA)
				c.A = alpha
				if x >= 30 && x < 70 && y >= 30 && y < 70 {
					c = color.NRGBA{200, 0, 0, 255}
				} else if y == 0 && x < holes {
					c.A = 0
				}
				img.SetNRGBA(x, y, c)
			}
		}
		var b bytes.Buffer
		if err := png.Encode(&b, img); err != nil {
			t.Fatal(err)
		}
		return b.Bytes()
	}
	for name, c := range map[string]struct {
		data []byte
		want color.NRGBA // of the background; alpha 0 means the file is not changed
	}{
		"white haze":                {picture(color.White, 230, 0), color.NRGBA{255, 255, 255, 255}},
		"black haze":                {picture(color.Black, 230, 0), color.NRGBA{25, 25, 25, 255}},
		"some clear pixels":         {picture(color.White, 255, 99), color.NRGBA{255, 255, 255, 255}},
		"one percent clear":         {picture(color.White, 255, 100), color.NRGBA{}},
		"cut out":                   {picture(color.White, 0, 0), color.NRGBA{}},
		"cut out with a soft edge":  {picture(color.White, 90, 0), color.NRGBA{}},
		"haze the server never saw": {picture(color.White, 250, 0), color.NRGBA{}},
	} {
		out, e := check3DPicture(c.data)
		if e != nil {
			t.Errorf("%s: %v", name, e)
			continue
		}
		if c.want.A == 0 {
			if !bytes.Equal(out, c.data) {
				t.Errorf("%s: the file changed", name)
			}
			continue
		}
		img, err := png.Decode(bytes.NewReader(out))
		if err != nil {
			t.Errorf("%s: %v", name, err)
			continue
		}
		if o, ok := img.(interface{ Opaque() bool }); !ok || !o.Opaque() {
			t.Errorf("%s: still transparent", name)
		}
		if got := color.NRGBAModel.Convert(img.At(0, 0)); got != c.want {
			t.Errorf("%s: the background is %v, want %v", name, got, c.want)
		}
		if got := color.NRGBAModel.Convert(img.At(50, 50)); got != (color.NRGBA{200, 0, 0, 255}) {
			t.Errorf("%s: the object is %v", name, got)
		}
	}
}

func TestCheck3DPictureRefuses(t *testing.T) {
	good := testPicture(t, "png", 80, 64)
	photo := testPicture(t, "jpeg", 80, 64)
	webp := readTestdata(t, "colours.webp")
	for name, c := range map[string]struct {
		data       []byte
		code, want string
	}{
		"text":             {[]byte("a goblin"), "bad_image", "must be a PNG, JPEG or WebP file"},
		"empty":            {nil, "bad_image", "must be a PNG, JPEG or WebP file"},
		"GIF":              {[]byte("GIF89a\x40\x00\x40\x00"), "bad_image", "must be a PNG, JPEG or WebP file"},
		"PNG cut off":      {good[:len(good)/2], "bad_image", "cannot be read"},
		"PNG header only":  {good[:10], "bad_image", "cannot be read"},
		"JPEG cut off":     {photo[:len(photo)/2], "bad_image", "cannot be read"},
		"WebP cut off":     {webp[:len(webp)/2], "bad_image", "cannot be read"},
		"animated WebP":    {readTestdata(t, "animated.webp"), "bad_image", "animated WebP files do not work"},
		"a side too long":  {testPicture(t, "png", 9000, 64), "bad_image_size", "is 9000x64; each side must be from 64 to 8192 pixels"},
		"a side too short": {testPicture(t, "png", 640, 63), "bad_image_size", "is 640x63; each side"},
	} {
		if _, e := check3DPicture(c.data); e == nil || e.status != http.StatusBadRequest || e.code != c.code || !strings.Contains(e.msg, c.want) {
			t.Errorf("%s: %+v, want %s: %s", name, e, c.code, c.want)
		}
	}
	for size, ok := range map[[2]int]bool{{64, 64}: true, {8192, 4882}: true, {8192, 4883}: false, {8192, 8192}: false} {
		if e := check3DPictureSize(size[0], size[1]); (e == nil) != ok {
			t.Errorf("%v: %v", size, e)
		}
	}
}

// --- the request ------------------------------------------------------------

func TestRead3DRequest(t *testing.T) {
	picture := testPicture(t, "png", 80, 64)
	b64 := base64.StdEncoding.EncodeToString(picture)
	want := model3DParams{model: "m", picture: picture, resolution: 512, seed: 7, faces: 25000, textureSize: 4096,
		textureFormat: "webp", normalMap: true, bgRemoval: "threshold", uv: "box"}
	for name, r := range map[string]*http.Request{
		"form": form3D(t, map[string]string{"model": "m", "resolution": "512", "seed": "7", "faces": "25000", "texture_size": "4096",
			"texture_format": "webp", "normal_map": "true", "bg_removal": "threshold", "uv": "box"}, picture),
		"JSON": json3D(t, map[string]any{"model": "m", "resolution": 512, "seed": 7, "faces": 25000, "texture_size": 4096,
			"texture_format": "webp", "normal_map": true, "bg_removal": "threshold", "uv": "box", "image": b64}),
		"JSON with text and a data URL": json3D(t, map[string]any{"model": "m", "resolution": "512", "seed": "7", "faces": "25000", "texture_size": "4096",
			"texture_format": "webp", "normal_map": "true", "bg_removal": "threshold", "uv": "box", "image": "data:image/png;base64," + b64}),
	} {
		got, e := read3DRequest(httptest.NewRecorder(), r)
		if e != nil || fmt.Sprint(got) != fmt.Sprint(want) {
			t.Errorf("%s: %+v, %v", name, got, e)
		}
	}

	// Left out, empty or null is the default.
	seeds := map[int]bool{}
	for _, r := range []*http.Request{
		form3D(t, nil, picture),
		form3D(t, map[string]string{"model": "", "seed": "", "faces": " ", "normal_map": "", "uv": ""}, picture),
		json3D(t, map[string]any{"image": b64, "seed": nil, "faces": nil}),
	} {
		got, e := read3DRequest(httptest.NewRecorder(), r)
		if e != nil || got.resolution != 0 || got.faces != 0 || got.textureSize != 0 || got.textureFormat != "png" || got.normalMap || got.bgRemoval != "auto" || got.uv != "xatlas" || got.seed < 0 {
			t.Errorf("defaults: %+v, %v", got, e)
		}
		seeds[got.seed] = true
	}
	if len(seeds) != 3 {
		t.Errorf("the random seeds repeat: %v", seeds)
	}
}

func TestRead3DRequestRefuses(t *testing.T) {
	picture := testPicture(t, "png", 80, 64)
	b64 := base64.StdEncoding.EncodeToString(picture)
	check := func(name string, r *http.Request, status int, code, want string) {
		t.Helper()
		if _, e := read3DRequest(httptest.NewRecorder(), r); e == nil || e.status != status || e.code != code || !strings.Contains(e.msg, want) {
			t.Errorf("%s: %+v, want %d %s: %s", name, e, status, code, want)
		}
	}
	// Each wrong value, in a form and in JSON.
	for field, values := range map[string][]string{
		"resolution":     {"700", "2048", "0", "big", "1024.5"},
		"seed":           {"-1", "2147483648", "x"},
		"faces":          {"999", "500001", "many"},
		"texture_size":   {"1000", "8192"},
		"texture_format": {"jpeg", "PNG"},
		"normal_map":     {"yes", "1"},
		"bg_removal":     {"none"},
		"uv":             {"smart"},
	} {
		for _, v := range values {
			check(field+"="+v, form3D(t, map[string]string{field: v}, picture), 400, "bad_"+field, model3DFieldErrors[field])
			check("JSON "+field+"="+v, json3D(t, map[string]any{field: v, "image": b64}), 400, "bad_"+field, model3DFieldErrors[field])
		}
		check("JSON list "+field, json3D(t, map[string]any{field: []int{1}, "image": b64}), 400, "bad_"+field, "must be")
	}
	check("no picture", form3D(t, map[string]string{"model": "m"}), 400, "missing_image", "no picture")
	check("no picture in JSON", json3D(t, map[string]any{"model": "m"}), 400, "missing_image", "no picture")
	check("an empty picture in JSON", json3D(t, map[string]any{"image": ""}), 400, "missing_image", "no picture")
	check("an empty file", form3D(t, nil, nil), 400, "bad_image", "must be a PNG")
	check("two pictures", form3D(t, nil, picture, picture), 400, "too_many_images", "this request has 2")
	check("two pictures in JSON", json3D(t, map[string]any{"image": []string{b64, b64}}), 400, "too_many_images", "this request has 2")
	check("an address", json3D(t, map[string]any{"image": "https://example.com/goblin.png"}), 400, "bad_image", "base64 or a data URL")
	check("a number as the picture", json3D(t, map[string]any{"image": 5}), 400, "bad_image", "base64 or a data URL")
	check("an unknown field", form3D(t, map[string]string{"atlas": "2048"}, picture), 400, "bad_request", `unknown field "atlas"`)
	check("an unknown field in JSON", json3D(t, map[string]any{"prompt": "a goblin", "image": b64}), 400, "bad_request", `unknown field "prompt"`)
	check("a long field", form3D(t, map[string]string{"model": strings.Repeat("m", 2000)}, picture), 400, "bad_request", "too long")
	check("not JSON", httptest.NewRequest("POST", "/", bytes.NewReader(picture)), 400, "bad_request", "not valid JSON or a multipart form")
	check("a large picture", form3D(t, nil, make([]byte, picture3DMaxBytes+1)), 413, "too_large", "the picture is larger than 32 MiB")
	check("a large form", form3D(t, nil, make([]byte, model3DBodyLimit)), 413, "too_large", "larger than 48 MiB")
	check("a large JSON body", json3D(t, map[string]any{"image": strings.Repeat("A", model3DBodyLimit)}), 413, "too_large", "larger than 48 MiB")
}

// --- the instance -----------------------------------------------------------

func TestPick3DInstance(t *testing.T) {
	s := trellisServer(t)
	refused := func(model string, resolution, status int, code, want string) {
		t.Helper()
		if _, _, e := s.pick3DInstance(model, resolution); e == nil || e.status != status || e.code != code || !strings.Contains(e.msg, want) {
			t.Errorf("%q at %d: %+v, want %d %s: %s", model, resolution, e, status, code, want)
		}
	}
	picks := func(model string, resolution int, want string, wantResolution int) {
		t.Helper()
		if inst, got, e := s.pick3DInstance(model, resolution); e != nil || inst.ID != want || got != wantResolution {
			t.Errorf("%q at %d: %s at %d, %v; want %s at %d", model, resolution, inst.ID, got, e, want, wantResolution)
		}
	}
	const set = "trellis2-4b-q8"
	refused("", 0, 404, "model_not_found", "there is no 3D instance; download a TRELLIS.2 set")
	refused(set, 0, 404, "model_not_found", "model not found: "+set)
	addInstance(t, s, generation.Instance{ID: "img", ModelSetID: "ming-image", Enabled: true, ReservedMiB: 1024})
	refused("img", 0, 400, "not_3d_model", "model img is not a 3D model")
	refused("nope", 0, 404, "model_not_found", "model not found: nope")

	one, _ := trellisInstance(t, s, 0)
	refused("", 0, 503, "backend_unavailable", "has no VRAM reservation yet")
	// A reservation set by hand allows 512 only, which is then the default.
	if err := s.gen.EditInstance(one.ID, func(i *generation.Instance) { i.ReservedMiB = 8192 }); err != nil {
		t.Fatal(err)
	}
	picks("", 0, one.ID, 512)
	picks(one.ID, 512, one.ID, 512)
	refused("", 1024, 400, "over_measured_resolution", one.ID+" is only allowed resolution 512, because it has not been measured at a higher one (or its reservation was set below what that measurement needs). To allow 1024, measure the instance at 1024 on the Server page.")

	measured3D(t, s, one.ID, 1024)
	picks("", 0, one.ID, 1024)
	refused("", 1536, 400, "over_measured_resolution", one.ID+" is measured for resolutions up to 1024. This request is 1536, which needs more GPU memory than the reservation covers. To allow it, measure the instance at 1536 on the Server page.")

	// Two instances of the set: only the second one takes 1536, though the
	// first one is before it by ID and has the shorter queue.
	addInstance(t, s, generation.Instance{ID: "z-large", ModelSetID: set, GPU: 1, Enabled: true})
	refused(one.ID, 1536, 400, "over_measured_resolution", one.ID+" is measured")
	measured3D(t, s, "z-large", 1536)
	if _, err := s.genQueue.Submit(1, "z-large", generation.KindTrellis); err != nil {
		t.Fatal(err)
	}
	refused("", 1024, 400, "model_required", one.ID+", z-large")
	picks("z-large", 0, "z-large", 1024)
	// The first instance has the set's ID, and an instance ID wins over a
	// set's, so the set is asked for with another first instance.
	if err := s.gen.DeleteInstance(one.ID); err != nil {
		t.Fatal(err)
	}
	addInstance(t, s, generation.Instance{ID: "a-small", ModelSetID: set, Enabled: true})
	measured3D(t, s, "a-small", 1024)
	picks(set, 0, "a-small", 1024)
	picks(set, 1024, "a-small", 1024)
	picks(set, 1536, "z-large", 1536)
}

// --- jobs, with a real process ----------------------------------------------

// phases3D records the phases of each job as they change.
type phases3D struct {
	mu   sync.Mutex
	jobs map[string][]string
}

func (p *phases3D) of(id string) []string {
	p.mu.Lock()
	defer p.mu.Unlock()
	return slices.Clone(p.jobs[id])
}

// jobs3D is a server whose 3D instance, measured at 1024, runs the fake
// trellis-server.
func jobs3D(t *testing.T) (trellisRun, *phases3D) {
	t.Helper()
	r := newTrellisRun(t, "jobs", 0)
	// A CUDA server is not restarted after a model, which would empty the
	// folder that the tests read.
	r.useBuild("cuda")
	measured3D(t, r.Server, r.id, 1024)
	p := &phases3D{jobs: map[string][]string{}}
	r.gen3D.onUpdate = func(j model3DJob) {
		p.mu.Lock()
		defer p.mu.Unlock()
		if seen := p.jobs[j.ID]; len(seen) == 0 || seen[len(seen)-1] != j.Phase {
			p.jobs[j.ID] = append(seen, j.Phase)
		}
	}
	return r, p
}

// useBuild makes the instance's build one for another kind of GPU.
func (r trellisRun) useBuild(profile string) {
	r.t.Helper()
	records := filepath.Join(r.cfg.DataDir, "config", "builds.json")
	data, err := os.ReadFile(records)
	if err != nil {
		r.t.Fatal(err)
	}
	data = regexp.MustCompile(`"profile":\s*"\w+"`).ReplaceAll(data, []byte(`"profile":"`+profile+`"`))
	if err := os.WriteFile(records, data, 0o644); err != nil {
		r.t.Fatal(err)
	}
	r.builder = builder.NewBuilder(r.cfg.DataDir)
}

func (r trellisRun) submit(seed int, fields map[string]string, picture []byte) string {
	r.t.Helper()
	all := map[string]string{"seed": strconv.Itoa(seed)}
	for k, v := range fields {
		all[k] = v
	}
	if picture == nil {
		picture = testPicture(r.t, "png", 80, 64)
	}
	return createdID(r.t, post3D(r.Server, form3D(r.t, all, picture)))
}

func (r trellisRun) waitJob(id, status string) model3DJob {
	r.t.Helper()
	var j model3DJob
	r.eventually(func() bool {
		j, _ = r.gen3D.view(id)
		return j.Status == status
	}, func() string {
		return fmt.Sprintf("job %s is %q (%s), want %q; log:\n%s", id, j.Status, j.Error, status, strings.Join(r.genMgr.RecentLogs(r.id), "\n"))
	})
	return j
}

func (r trellisRun) eventually(done func() bool, otherwise func() string) {
	r.t.Helper()
	for deadline := time.Now().Add(60 * time.Second); !done(); time.Sleep(20 * time.Millisecond) {
		if time.Now().After(deadline) {
			r.t.Fatal(otherwise())
		}
	}
}

// waitWorking waits until the server works on a request.
func (r trellisRun) waitWorking() {
	r.t.Helper()
	r.eventually(r.working, func() string { return "the server got no request" })
}

func (r trellisRun) waitIdle() {
	r.t.Helper()
	r.eventually(func() bool { return r.genQueue.Load(0) == 0 }, func() string { return "the GPU is still booked" })
}

func (r trellisRun) form() string {
	b, _ := os.ReadFile(filepath.Join(r.tmp, fakeTrellisForm))
	return string(b)
}

func delete3D(s *Server, id string) int {
	rec := httptest.NewRecorder()
	s.handle3DDelete(rec, withID(httptest.NewRequest("DELETE", "/", nil), id))
	return rec.Code
}

func Test3DJobs(t *testing.T) {
	t.Run("a picture becomes a model", func(t *testing.T) {
		t.Parallel()
		r, phases := jobs3D(t)
		r.bench = benchmark.NewStore(t.TempDir(), nil)
		id := r.submit(seedStages, nil, nil)
		j := model3DResponse(r.waitJob(id, jobSucceeded))
		if j.InstanceID != r.id || j.ModelSet != "trellis2-4b-q8" || j.Resolution != 1024 || j.Seed != seedStages || j.Faces != 300000 || j.TextureSize != 2048 ||
			j.TextureFormat != "png" || j.NormalMap || j.BgRemoval != "auto" || j.UV != "xatlas" ||
			j.Triangles != 200 || j.Vertices != 100 || j.SizeBytes != len(smallGLB()) || j.ModelURL != "/v1/3d/jobs/"+id+"/model" || j.Started == nil || j.Finished == nil {
			t.Errorf("job = %+v", j)
		}
		want := fmt.Sprintf("resolution=1024\nseed=%d\nfaces=300000\natlas=2048\nwebp=off\nnormal_map=off\nbg_removal=auto\nuv=xatlas\nfields=8\n", seedStages)
		if got := r.form(); !strings.HasPrefix(got, want) {
			t.Errorf("form:\n%swant:\n%s", got, want)
		}
		rec := httptest.NewRecorder()
		r.handle3DModel(rec, withID(httptest.NewRequest("GET", "/", nil), id))
		if rec.Code != http.StatusOK || rec.Header().Get("Content-Type") != "model/gltf-binary" || !bytes.Equal(rec.Body.Bytes(), smallGLB()) ||
			rec.Header().Get("Content-Disposition") != `attachment; filename="trellis2-4b-q8-`+id+`.glb"` {
			t.Errorf("model: %d %v, %d bytes", rec.Code, rec.Header(), rec.Body.Len())
		}
		stages := []string{phase3DPreparing, phase3DStructure, phase3DShape, phase3DTexture, phase3DFinishing, ""}
		if got := phases.of(id); fmt.Sprint(got) != fmt.Sprint(append([]string{phase3DStarting}, stages...)) {
			t.Errorf("phases = %q", got)
		}
		// The next job on the same server does not see this one's stages.
		again := r.submit(seedStages, nil, nil)
		r.waitJob(again, jobSucceeded)
		if got := phases.of(again); fmt.Sprint(got) != fmt.Sprint(stages) {
			t.Errorf("phases of the second job = %q", got)
		}
		// It shows in Live Performance.
		r.waitIdle()
		if got := r.bench.Timings(""); len(got) != 2 || got[0].OutputUnit != genUnit3D || got[0].Outputs != 1 {
			t.Errorf("timings = %+v", got)
		}
	})

	t.Run("every field, and the pictures, reach the server", func(t *testing.T) {
		t.Parallel()
		r, _ := jobs3D(t)
		r.waitJob(r.submit(7, map[string]string{"resolution": "512"}, testPicture(t, "jpeg", 80, 64)), jobSucceeded)
		if got := r.form(); !strings.HasPrefix(got, "resolution=512\nseed=7\nfaces=150000\natlas=1024\nwebp=off\n") {
			t.Errorf("defaults at 512:\n%s", got)
		}
		if got, _ := os.ReadFile(filepath.Join(r.tmp, fakePicture)); http.DetectContentType(got) != "image/jpeg" {
			t.Errorf("the JPEG picture arrived as %s", http.DetectContentType(got))
		}
		r.waitJob(r.submit(8, map[string]string{"model": r.id, "faces": "25000", "texture_size": "4096", "texture_format": "webp", "normal_map": "true", "bg_removal": "birefnet", "uv": "box"},
			readTestdata(t, "colours-alpha.webp")), jobSucceeded)
		if got := r.form(); !strings.HasPrefix(got, "resolution=1024\nseed=8\nfaces=25000\natlas=4096\nwebp=on\nnormal_map=on\nbg_removal=birefnet\nuv=box\nfields=8\n") {
			t.Errorf("every field:\n%s", got)
		}
		got, _ := os.ReadFile(filepath.Join(r.tmp, fakePicture))
		img, err := png.Decode(bytes.NewReader(got))
		if err != nil {
			t.Fatalf("the WebP picture did not arrive as PNG: %v", err)
		}
		if _, _, _, a := img.At(32, 32).RGBA(); img.Bounds().Dx() != 256 || img.Bounds().Dy() != 128 || a>>8 != 65 {
			t.Errorf("the WebP picture arrived as %v with alpha %d", img.Bounds(), a>>8)
		}
	})

	t.Run("errors", func(t *testing.T) {
		t.Parallel()
		r, _ := jobs3D(t)
		for seed, want := range map[int]string{
			seedFail:   "making the model: trellis-server: 3D reconstruction failed. Last log line: [trellis] no foreground in the picture",
			seedNotGLB: "reading the model: not a GLB file",
		} {
			id := r.submit(seed, nil, nil)
			if j := r.waitJob(id, jobFailed); j.Error != want || j.Phase != "" || model3DResponse(j).ModelURL != "" {
				t.Errorf("seed %d: %+v", seed, j)
			}
			rec := httptest.NewRecorder()
			r.handle3DModel(rec, withID(httptest.NewRequest("GET", "/", nil), id))
			if rec.Code != http.StatusConflict || !strings.Contains(rec.Body.String(), "the job is failed") {
				t.Errorf("model of a failed job: %d %s", rec.Code, rec.Body)
			}
		}
		// The memory that ran out is told, and not of the job after it.
		noRoom := "the GPU memory ran out at resolution 1024; use a smaller resolution, or free memory on this GPU"
		if j := r.waitJob(r.submit(seedNoRoom, nil, nil), jobFailed); j.Error != noRoom {
			t.Errorf("without memory: %+v", j)
		}
		if j := r.waitJob(r.submit(seedFail, nil, nil), jobFailed); !strings.HasPrefix(j.Error, "making the model: ") {
			t.Errorf("after a job without memory: %+v", j)
		}
		// A server that ends by itself is not started again by the job.
		if j := r.waitJob(r.submit(seedExit, nil, nil), jobFailed); j.Error != "the backend stopped while making the model; its log on the Server page says why" {
			t.Errorf("after a crash: %+v", j)
		}
		r.waitIdle()
		time.Sleep(200 * time.Millisecond)
		if r.genMgr.IsActive(r.id) {
			t.Error("the job started a server that had ended by itself")
		}
		// The next job does.
		r.waitJob(r.submit(1, nil, nil), jobSucceeded)
	})

	t.Run("a user's stop fails the job", func(t *testing.T) {
		t.Parallel()
		r, _ := jobs3D(t)
		id := r.submit(seedHang, nil, nil)
		r.waitWorking()
		r.genMgr.Stop(r.id)
		if j := r.waitJob(id, jobFailed); !strings.Contains(j.Error, "the backend stopped") {
			t.Errorf("job = %+v", j)
		}
		r.waitIdle()
		if r.genMgr.IsActive(r.id) {
			t.Error("the job started the server that the user stopped")
		}
	})

	t.Run("cancel", func(t *testing.T) {
		t.Parallel()
		r, _ := jobs3D(t)
		running := r.submit(seedHang, nil, nil)
		r.waitWorking()
		pid := r.genMgr.PID(r.id)
		waiting, next := r.submit(1, nil, nil), r.submit(2, nil, nil)
		if j, _ := r.gen3D.view(next); j.Status != jobQueued || j.Phase != phase3DQueued || j.Position != 2 {
			t.Errorf("the last job = %+v", j)
		}
		// A waiting job leaves the queue; the server is not touched.
		if code := delete3D(r.Server, waiting); code != http.StatusNoContent {
			t.Fatalf("delete: %d", code)
		}
		r.waitJob(waiting, jobCancelled)
		r.eventually(func() bool { j, _ := r.gen3D.view(next); return j.Position == 1 }, func() string { return "the cancelled job is still in the queue" })
		if r.genMgr.PID(r.id) != pid {
			t.Error("cancelling a waiting job restarted the server")
		}
		// For a running job the server is stopped and started again, and
		// the job after it works.
		delete3D(r.Server, running)
		if j, _ := r.gen3D.view(running); j.Status != jobCancelled || j.Finished == nil {
			t.Errorf("the cancelled job = %+v", j)
		}
		if j := r.waitJob(next, jobSucceeded); j.Started.Before(*r.waitJob(running, jobCancelled).Finished) {
			t.Errorf("the next job started before the cancel: %+v", j)
		}
		if got := r.genMgr.PID(r.id); got == pid || got == 0 {
			t.Errorf("the server's process is %d, before the cancel it was %d", got, pid)
		}
		// A second delete removes the job.
		delete3D(r.Server, running)
		if _, ok := r.gen3D.view(running); ok {
			t.Error("the cancelled job was not deleted")
		}
	})

	t.Run("a server that keeps memory starts again before the next model", func(t *testing.T) {
		t.Parallel()
		for profile, restarts := range map[string]bool{"rocm": true, "vulkan": true, "cuda": false} {
			r, phases := jobs3D(t)
			r.useBuild(profile)
			// Not before the first model, and it keeps running after one.
			if err := r.startGenInstance(r.id); err != nil {
				t.Fatal(err)
			}
			if err := r.genMgr.WaitRunning(context.Background(), r.id); err != nil {
				t.Fatal(err)
			}
			pid := r.genMgr.PID(r.id)
			for i, seed := range []int{1, 2, seedFail, 3} {
				id := r.submit(seed, nil, nil)
				want := jobSucceeded
				if seed == seedFail {
					want = jobFailed
				}
				r.waitJob(id, want)
				r.waitIdle()
				got := r.genMgr.PID(r.id)
				if again := got != pid; again != (restarts && i > 0) || !r.genMgr.IsRunning(r.id) {
					t.Errorf("%s: before job %d the server was %d, after it %d", profile, i, pid, got)
				}
				if starting := slices.Contains(phases.of(id), phase3DStarting); starting != (restarts && i > 0) {
					t.Errorf("%s: phases of job %d = %q", profile, i, phases.of(id))
				}
				// The log says what went wrong until the next job.
				if log := strings.Join(r.genMgr.RecentLogs(r.id), "\n"); seed == seedFail && !strings.Contains(log, "no foreground in the picture") {
					t.Errorf("%s: the log lost the error:\n%s", profile, log)
				}
				pid = got
			}
		}
	})

	t.Run("the time limit", func(t *testing.T) {
		t.Parallel()
		r, _ := jobs3D(t)
		r.test3DTimeout = time.Second
		id := r.submit(seedHang, nil, nil)
		r.waitWorking()
		pid := r.genMgr.PID(r.id)
		if j := r.waitJob(id, jobFailed); j.Error != "the model was not ready after 0 hours" {
			t.Errorf("job = %+v", j)
		}
		r.waitIdle()
		if got := r.genMgr.PID(r.id); got == pid || !r.genMgr.IsRunning(r.id) {
			t.Errorf("the server still runs as %d (running: %v)", got, r.genMgr.IsRunning(r.id))
		}
	})

	t.Run("a shutdown starts no server", func(t *testing.T) {
		t.Parallel()
		r, _ := jobs3D(t)
		records := filepath.Join(t.TempDir(), "3d")
		if err := r.gen3D.open(records, r.model3DDir(), time.Now()); err != nil {
			t.Fatal(err)
		}
		done := r.submit(1, nil, nil)
		r.waitJob(done, jobSucceeded)
		os.Remove(filepath.Join(r.tmp, fakeTrellisForm))
		running := r.submit(seedHang, nil, nil)
		r.waitWorking()
		waiting := r.submit(2, nil, nil)
		r.Shutdown()
		r.waitJob(waiting, jobFailed)
		r.waitIdle()
		if r.genMgr.IsActive(r.id) {
			t.Error("a job started the server after the shutdown")
		}
		// After a restart the finished job has its file, and the others
		// say why they failed.
		var again jobStore[model3DJob]
		if err := again.open(records, r.model3DDir(), time.Now()); err != nil {
			t.Fatal(err)
		}
		j, _ := again.view(done)
		if data, err := os.ReadFile(j.path); err != nil || !bytes.Equal(data, smallGLB()) || j.Triangles != 200 {
			t.Errorf("restored = %+v, %v", j, err)
		}
		for _, id := range []string{running, waiting} {
			if j, _ := again.view(id); j.Status != jobFailed || j.Error != jobRestartedError {
				t.Errorf("restored = %+v", j)
			}
		}
		again.prune(time.Now().Add(25 * time.Hour))
		if _, err := os.Stat(j.path); !os.IsNotExist(err) {
			t.Errorf("the file of a pruned job is still there: %v", err)
		}
	})
}

func TestModel3DPhase(t *testing.T) {
	for line, want := range map[string]string{
		"[3/6] sparse-structure flow + decode":         phase3DStructure,
		"  [flow] 3/12\r\x1b[K[6/7] texture SLAT flow": phase3DTexture,
		"[1/6] preprocess":                             "",
		"decimate [7/7]":                               "",
		"[3/7] something new":                          "",
		"":                                             "",
		"[4/":                                          "",
	} {
		if got := model3DPhase(line); got != want {
			t.Errorf("%q: %q, want %q", line, got, want)
		}
	}
}

func Test3DRoutes(t *testing.T) {
	s := trellisServer(t)
	s.cfg.APIKey = "secret"
	router := s.buildRouter()
	do := func(method, path, key string) *httptest.ResponseRecorder {
		rec := httptest.NewRecorder()
		req := httptest.NewRequestWithContext(context.Background(), method, path, nil)
		if key != "" {
			req.Header.Set("Authorization", "Bearer "+key)
		}
		router.ServeHTTP(rec, req)
		return rec
	}
	const id = "/v1/3d/jobs/0000000000000000"
	for path, methods := range map[string][]string{"/v1/3d/jobs": {"GET", "POST"}, id: {"GET", "DELETE"}, id + "/model": {"GET"}} {
		for _, m := range methods {
			if rec := do(m, path, ""); rec.Code != http.StatusUnauthorized {
				t.Errorf("%s %s without a key: %d, want 401", m, path, rec.Code)
			}
			if rec := do(m, path, "secret"); path != "/v1/3d/jobs" && (rec.Code != http.StatusNotFound || !strings.Contains(rec.Body.String(), "job_not_found")) {
				t.Errorf("%s %s: %d %s", m, path, rec.Code, rec.Body)
			}
		}
	}
	if rec := do("GET", "/v1/3d/jobs?status=done", "secret"); rec.Code != http.StatusBadRequest {
		t.Errorf("unknown status: %d", rec.Code)
	}
	if rec := do("GET", "/v1/3d/jobs", "secret"); rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"data":[]`) {
		t.Errorf("list: %d %s", rec.Code, rec.Body)
	}

	// The queue takes 16 waiting jobs.
	inst, _ := trellisInstance(t, s, 6656)
	for range generation.MaxWaitingPerGPU + 1 {
		if _, err := s.genQueue.Submit(inst.GPU, "x", generation.KindSD); err != nil {
			t.Fatal(err)
		}
	}
	if rec := post3D(s, form3D(t, nil, testPicture(t, "png", 80, 64))); rec.Code != http.StatusTooManyRequests || rec.Header().Get("Retry-After") == "" {
		t.Errorf("full queue: %d %s", rec.Code, rec.Body)
	}
	s.cfg.GenerationEnabled = false
	if rec := post3D(s, form3D(t, nil, nil)); rec.Code != http.StatusNotFound || !strings.Contains(rec.Body.String(), "3D generation is not enabled") {
		t.Errorf("with generation off: %d %s", rec.Code, rec.Body)
	}
}
