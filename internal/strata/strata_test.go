package strata

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/tmac1973/llama-toolchest/internal/containerapi"
	"github.com/tmac1973/llama-toolchest/internal/monitor"
)

func testInstance() Instance {
	return Instance{
		ID: "main", GPUs: []int{1}, Image: Image(TestedVersion, FlavorCUDA),
		Model: Model{
			Name: "qwen4", Family: "qwen4-35b-a3b", Build: "UD-Q4_K_XL", Context: 65536, Parallel: 2, Vision: VisionGPU,
			Files: []File{
				{Path: "unsloth/q/UD-Q4_K_XL/m-00001-of-00002.gguf", Size: 10, Role: RoleModel},
				{Path: "unsloth/q/UD-Q4_K_XL/m-00002-of-00002.gguf", Size: 20, Role: RoleTable},
				{Path: "unsloth/q/mmproj-BF16.gguf", Size: 5, Role: RoleImage},
			},
		},
		SetupArgs: "--thinking on",
		Env:       []string{"STRATA_GDN_TC=1"},
	}
}

func TestStore(t *testing.T) {
	data := t.TempDir()
	s := Load(data)
	added, err := s.Add(testInstance())
	if err != nil || added.APIKey == "" {
		t.Fatalf("add: %+v, %v", added, err)
	}
	// The store and its callers share no memory.
	added.GPUs[0], added.Env[0], added.Model.Files[0].Path = 9, "x", "x"
	want := testInstance()
	want.APIKey = added.APIKey
	got, err := Load(data).Instance("main")
	if err != nil || !reflect.DeepEqual(got, want) {
		t.Errorf("stored %+v, %v; want %+v", got, err, want)
	}
	if info, err := os.Stat(StorePath(data)); err != nil || info.Mode().Perm() != 0o600 || !strings.HasSuffix(StorePath(data), "/config/strata.json") {
		t.Errorf("%s: %v, %v", StorePath(data), info, err)
	}
	if got, _ := s.Instance("main"); !reflect.DeepEqual(got, want) {
		t.Errorf("in memory %+v, want %+v", got, want)
	}
	other := testInstance()
	other.ID = "second"
	if _, err := s.Add(other); err == nil || !strings.Contains(err.Error(), `already served by Strata instance "main"`) {
		t.Errorf("a second instance with the same model name: %v", err)
	}
	if _, err := s.Add(testInstance()); !errors.Is(err, ErrIDTaken) {
		t.Errorf("a second instance with the same name: %v", err)
	}
	if err := s.Delete("none"); !errors.Is(err, ErrNotFound) {
		t.Errorf("delete of no instance: %v", err)
	}
}

func TestParallelAndServes(t *testing.T) {
	inst := testInstance()
	if inst.Parallel() != 2 || !inst.Serves("qwen4") || inst.Serves("other") || inst.Serves("") {
		t.Errorf("parallel %d, serves %v %v %v", inst.Parallel(), inst.Serves("qwen4"), inst.Serves("other"), inst.Serves(""))
	}
	inst.Model.Parallel = 0
	if inst.Parallel() != 1 {
		t.Errorf("parallel without a value = %d", inst.Parallel())
	}
}

func TestValidate(t *testing.T) {
	if err := Validate(testInstance()); err != nil {
		t.Fatal(err)
	}
	for name, tc := range map[string]struct {
		change func(*Instance)
		want   string
	}{
		"id":                     {func(i *Instance) { i.ID = "a+b" }, "instance name"},
		"no GPU":                 {func(i *Instance) { i.GPUs = nil }, "choose a GPU"},
		"two GPUs, two requests": {func(i *Instance) { i.GPUs = []int{0, 1} }, "one request at a time"},
		"same GPU twice":         {func(i *Instance) { i.GPUs, i.Model.Parallel = []int{1, 0, 1}, 1 }, "GPU 1 is in the list twice"},
		"nine GPUs":              {func(i *Instance) { i.GPUs = []int{0, 1, 2, 3, 4, 5, 6, 7, 8} }, "8 GPUs at most"},
		"GPU -1":                 {func(i *Instance) { i.GPUs = []int{-1} }, "does not exist"},
		"no image":               {func(i *Instance) { i.Image = "" }, "choose an image"},
		"port":                   {func(i *Instance) { i.Port = 70000 }, "port"},
		"model name":             {func(i *Instance) { i.Model.Name = "a b" }, "model name"},
		"no files":               {func(i *Instance) { i.Model.Files = nil }, "choose a model file"},
		"no model first":         {func(i *Instance) { i.Model.Files[0].Role = RoleImage }, "choose a model file"},
		"role":                   {func(i *Instance) { i.Model.Files[1].Role = "loop" }, "unknown role"},
		"file outside":           {func(i *Instance) { i.Model.Files[0].Path = "../m.gguf" }, "not a path inside"},
		"absolute file":          {func(i *Instance) { i.Model.Files[0].Path = "/m.gguf" }, "not a path inside"},
		"path not clean":         {func(i *Instance) { i.Model.Files[0].Path = "a//m.gguf" }, "not a path inside"},
		"name for setup":         {func(i *Instance) { i.Model.Files[1].Name = "../m.gguf" }, "not a file name"},
		"same name twice":        {func(i *Instance) { i.Model.Files[2].Path = "other/m-00001-of-00002.gguf" }, "same name"},
		"no family":              {func(i *Instance) { i.Model.Family = "" }, "Strata's name"},
		"context":                {func(i *Instance) { i.Model.Context = -1 }, "context"},
		"parallel":               {func(i *Instance) { i.Model.Parallel = 17 }, "1 to 16"},
		"vision":                 {func(i *Instance) { i.Model.Vision = "off" }, "gpu, cpu or no"},
		"kv":                     {func(i *Instance) { i.Model.KV = "--port" }, "one word"},
		"setup options":          {func(i *Instance) { i.SetupArgs = "--port 1" }, "setup options: --port may not be set"},
		"variables":              {func(i *Instance) { i.Env = []string{"PATH=/x"} }, "variables: PATH may not be set"},
	} {
		inst := testInstance()
		tc.change(&inst)
		if err := Validate(inst); err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%s: %v, want %q", name, err, tc.want)
		}
	}
	inst := testInstance()
	inst.GPUs, inst.Model.Parallel = []int{7, 6, 5, 4, 3, 2, 1, 0}, 0
	if err := Validate(inst); err != nil {
		t.Errorf("eight GPUs: %v", err)
	}
	// Strata looks for its tokenizer files in a folder of their own.
	inst = testInstance()
	inst.Model.Files = append(inst.Model.Files, File{Path: "a/tokenizer.json", Role: RoleTokenizer}, File{Path: "b/tokenizer.json", Role: RoleTable})
	if err := Validate(inst); err != nil {
		t.Errorf("a tokenizer file with the name of another file: %v", err)
	}
}

func TestSplitSetupArgs(t *testing.T) {
	for line, want := range map[string][]string{
		"": nil,
		`--thinking on --vram-reserve-mib=1024 --tier "a b"`: {"--thinking", "on", "--vram-reserve-mib=1024", "--tier", "a b"},
		"--vision-tokens 300 --rope-scale -1 --":             {"--vision-tokens", "300", "--rope-scale", "-1", "--"},
	} {
		if got, err := SplitSetupArgs(line); err != nil || !slices.Equal(got, want) {
			t.Errorf("%q: %q, %v; want %q", line, got, err, want)
		}
	}
	for _, o := range reservedOptions {
		for _, line := range []string{o.name, o.name + " x", o.name + "=x", "--thinking on '" + o.name + "'"} {
			if _, err := SplitSetupArgs(line); err == nil || !strings.HasSuffix(err.Error(), o.name+" may not be set: "+o.why) {
				t.Errorf("%q: %v", line, err)
			}
		}
	}
	for line, want := range map[string]string{
		"--kv=int8":           "--kv may not be set: use the KV cache field",
		"--par 4":             "--par may not be set: it can be short for --parallel, and use the field for requests at once",
		"--por=1":             "short for --port",
		"--dat /x":            "short for --data-dir",
		"--imag x":            "short for --image",
		"--images x":          "--images may not be set: llama-toolchest does not allow it",
		"--image-backend cpu": "--image-backend may not be set",
		`--tier "a`:           "unclosed quote",
	} {
		if _, err := SplitSetupArgs(line); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%q: %v, want %q", line, err, want)
		}
	}
}

func TestCheckEnv(t *testing.T) {
	if err := checkEnv([]string{"STRATA_GDN_TC=1", "STRATA_X=a=b c", "STRATA_EMPTY="}); err != nil {
		t.Error(err)
	}
	for env, want := range map[string]string{
		"STRATA_X":                 "must have the form",
		"=1":                       "must have the form",
		"STRATA_X Y=1":             "must have the form",
		"STRATA_X=1\nSTRATA_Y=2":   "must have the form",
		"LD_PRELOAD=/x":            "only variables that start with STRATA_",
		"strata_x=1":               "only variables that start with STRATA_",
		"STRATA_API_KEY=x":         "llama-toolchest sets it",
		"STRATA_NO_ACQUIRE=0":      "llama-toolchest sets it",
		"STRATA_NO_AUTO_UPDATE=":   "llama-toolchest sets it",
		"STRATA_UPDATE_CHECK=1":    "llama-toolchest sets it",
		"STRATA_CONTROL_INSTALL=0": "llama-toolchest sets it",
		"STRATA_NEED_ENGINE=0":     "llama-toolchest sets it",
		"STRATA_DATA_DIR=/x":       "does not allow it",
		"STRATA_HOME=/x":           "does not allow it",
	} {
		if err := checkEnv([]string{"STRATA_OK=1", env}); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%q: %v, want %q", env, err, want)
		}
	}
}

// One GPU is enough. Else the reason is about the GPU that comes closest.
func TestSupported(t *testing.T) {
	rtx, old := monitor.GPUInfo{Arch: "sm_89", Driver: "580.95.05"}, monitor.GPUInfo{Arch: "sm_89", Driver: "575.51.03"}
	other, inCPU := monitor.GPUInfo{Arch: "gfx1030"}, monitor.GPUInfo{Arch: "gfx1036", IsIGPU: true}
	for want, lists := range map[string][][]monitor.GPUInfo{
		"":                      {{rtx}, {inCPU, old, rtx}, {rtx, other}},
		"driver 580 or newer":   {{old}, {old, other, inCPU}, {inCPU, other, old}},
		"this GPU (gfx1030)":    {{other}, {inCPU, other}, {other, inCPU}},
		"part of the CPU":       {{inCPU}},
		"sees none on this mac": {nil},
	} {
		for _, gpus := range lists {
			if err := Supported(gpus); (err == nil) != (want == "") || err != nil && !strings.Contains(err.Error(), want) {
				t.Errorf("%+v: %v, want %q", gpus, err, want)
			}
		}
	}
}

func TestFlavorFor(t *testing.T) {
	for _, tc := range []struct {
		name   string
		gpu    monitor.GPUInfo
		flavor string
		err    string
	}{
		{"RTX 20", monitor.GPUInfo{Arch: "sm_75", Driver: "580.65.06"}, FlavorCUDA, ""},
		{"RTX 30", monitor.GPUInfo{Arch: "sm_86", Driver: "595.112.13"}, FlavorCUDA, ""},
		{"RTX 4090", monitor.GPUInfo{Arch: "sm_89", Driver: "1000.1"}, FlavorCUDA, ""},
		{"RTX 50, driver not known", monitor.GPUInfo{Arch: "sm_120"}, FlavorCUDA, ""},
		{"RTX 4090, old driver", monitor.GPUInfo{Arch: "sm_89", Driver: "575.57.08"}, "", "Strata needs NVIDIA driver 580 or newer. This machine has 575.57.08."},
		{"GTX 10", monitor.GPUInfo{Arch: "sm_61", Driver: "580.65.06"}, "", "Strata does not support this GPU (sm_61)."},
		{"RX 9060", monitor.GPUInfo{Arch: "gfx1200"}, FlavorRDNA4, ""},
		{"RX 9070", monitor.GPUInfo{Arch: "gfx1201"}, FlavorRDNA4, ""},
		{"RX 7900", monitor.GPUInfo{Arch: "gfx1100"}, FlavorRDNA3, ""},
		{"RX 7800", monitor.GPUInfo{Arch: "gfx1101"}, FlavorRDNA3, ""},
		{"RX 7600", monitor.GPUInfo{Arch: "gfx1102"}, FlavorRDNA3, ""},
		{"RX 6900", monitor.GPUInfo{Arch: "gfx1030"}, "", "does not support this GPU (gfx1030)"},
		{"in a CPU", monitor.GPUInfo{Arch: "gfx1100", IsIGPU: true}, "", "part of the CPU"},
		{"no architecture", monitor.GPUInfo{}, "", "its architecture is not known"},
	} {
		flavor, err := FlavorFor(tc.gpu)
		if flavor != tc.flavor || (err == nil) != (tc.err == "") || err != nil && !strings.Contains(err.Error(), tc.err) {
			t.Errorf("%s: %q, %v; want %q, %q", tc.name, flavor, err, tc.flavor, tc.err)
		}
	}
	if got := Image(TestedVersion, FlavorCUDA); got != "ghcr.io/niko1221/strata:0.2.44-cuda13" || Releases(FlavorCUDA).ImageVersion(got) != "0.2.44-cuda13" {
		t.Errorf("image %s, version %q", got, Releases(FlavorCUDA).ImageVersion(got))
	}
}

// The tags of the registry on 2026-12-30: each card gets the versions of its
// own images only.
func TestVersionsOfRealTags(t *testing.T) {
	data, err := os.ReadFile("testdata/tags.json")
	if err != nil {
		t.Fatal(err)
	}
	var tags []string
	if err := json.Unmarshal(data, &tags); err != nil {
		t.Fatal(err)
	}
	for _, flavor := range []string{FlavorCUDA, FlavorRDNA4, FlavorRDNA3} {
		got := Releases(flavor).Versions(tags)
		if len(got) < 20 || got[0] != "0.2.46-"+flavor || !slices.Contains(got, TestedVersion+"-"+flavor) {
			t.Errorf("%s: %d versions: %v", flavor, len(got), got)
		}
		for _, tag := range got {
			if strings.Count(tag, ".") != 2 || !strings.HasSuffix(tag, "-"+flavor) || strings.Contains(tag, "inkling") {
				t.Errorf("%s has the version %s", flavor, tag)
			}
		}
	}
}

type imageList []containerapi.LocalImage

func (l imageList) ListImages(_ context.Context, repo string) ([]containerapi.LocalImage, error) {
	if repo != ImageRepo {
		return nil, errors.New("asked for " + repo)
	}
	return l, nil
}

// InspectImage finds an image by one of its tags, or by its ID as the digest.
func (l imageList) InspectImage(_ context.Context, ref string) (containerapi.ImageInspect, error) {
	for _, img := range l {
		if ref == ImageRepo+"@"+img.ID || ref == "mine:"+strings.TrimPrefix(img.ID, "sha256:") {
			return containerapi.ImageInspect{ID: img.ID}, nil
		}
	}
	if ref == "broken" {
		return containerapi.ImageInspect{}, errors.New("the engine is gone")
	}
	return containerapi.ImageInspect{}, &containerapi.APIError{Status: http.StatusNotFound}
}

func TestOldImages(t *testing.T) {
	images := imageList{
		{ID: "sha256:a", Tags: []string{"latest-cuda13", "0.2.44-cuda13"}},
		{ID: "sha256:b", Tags: []string{"0.2.43-cuda13"}},
		{ID: "sha256:c", Tags: []string{"0.2.42-cuda13"}},
		{ID: "sha256:d", Tags: []string{"0.2.41-cuda13"}},
	}
	for _, tc := range []struct {
		name  string
		insts []Instance
		want  string
	}{
		{"no instance", nil, "abcd"},
		{"an image and the one before", []Instance{{Image: Image("0.2.44", FlavorCUDA), PrevImage: Image("0.2.42", FlavorCUDA)}}, "bd"},
		{"two instances", []Instance{{Image: Image("0.2.44", FlavorCUDA)}, {Image: Image("0.2.43", FlavorCUDA)}}, "cd"},
		{"another tag of the image", []Instance{{Image: ImageRepo + ":latest-cuda13"}}, "bcd"},
		{"by digest", []Instance{{Image: ImageRepo + "@sha256:c", PrevImage: "gone:1"}}, "abd"},
		{"under a name of the user", []Instance{{Image: "mine:d"}}, "abc"},
	} {
		got, err := OldImages(context.Background(), slices.Clone(images), tc.insts)
		ids := ""
		for _, img := range got {
			ids += strings.TrimPrefix(img.ID, "sha256:")
		}
		if err != nil || ids != tc.want {
			t.Errorf("%s: %s, %v; want %s", tc.name, ids, err, tc.want)
		}
	}
	// What cannot be read is not old.
	if got, err := OldImages(context.Background(), slices.Clone(images), []Instance{{Image: "broken"}}); err == nil || len(got) != 0 {
		t.Errorf("without an answer: %v, %v", got, err)
	}
}

func TestInstalledImage(t *testing.T) {
	images := imageList{
		{Tags: []string{"latest-cuda13", "0.2.9-cuda13"}},
		{Tags: []string{"0.2.44-cuda13"}},
		{Tags: []string{"0.2.45-rocm-gfx120x"}},
		{Tags: nil},
	}
	old := monitor.GPUInfo{Arch: "sm_89", Driver: "550.1"}
	rtx, rx9000, rx7000 := monitor.GPUInfo{Arch: "sm_89"}, monitor.GPUInfo{Arch: "gfx1201"}, monitor.GPUInfo{Arch: "gfx1100"}
	for _, tc := range []struct {
		name string
		gpus []monitor.GPUInfo
		want string
	}{
		{"NVIDIA", []monitor.GPUInfo{rtx}, "0.2.44-cuda13"},
		{"both vendors", []monitor.GPUInfo{rx9000, rtx}, "0.2.45-rocm-gfx120x"},
		{"a card that is not supported first", []monitor.GPUInfo{old, rx9000}, "0.2.45-rocm-gfx120x"},
		{"no image for the first card", []monitor.GPUInfo{rx7000, rtx}, "0.2.44-cuda13"},
		{"no image", []monitor.GPUInfo{rx7000}, ""},
		{"no GPU", nil, ""},
	} {
		want := tc.want
		if want != "" {
			want = ImageRepo + ":" + want
		}
		if got, err := InstalledImage(context.Background(), images, tc.gpus); err != nil || got != want {
			t.Errorf("%s: %q, %v; want %q", tc.name, got, err, want)
		}
	}
}

func TestCheckImage(t *testing.T) {
	rtx, radeon := monitor.GPUInfo{Index: 1, Arch: "sm_89", Driver: "580.95.05"}, monitor.GPUInfo{Index: 0, Arch: "gfx1201"}
	cuda, rdna3 := Image(TestedVersion, FlavorCUDA), Image(TestedVersion, FlavorRDNA3)
	for image, flavor := range map[string]string{cuda: FlavorCUDA, rdna3: FlavorRDNA3, cuda + "@sha256:0": FlavorCUDA,
		ImageRepo: "", ImageRepo + ":latest": "", "localhost/strata:1-" + FlavorCUDA: ""} {
		if got := ImageFlavor(image); got != flavor {
			t.Errorf("the flavor of %s = %q, want %q", image, got, flavor)
		}
	}
	for _, c := range []struct {
		image string
		gpus  []monitor.GPUInfo
		words string
	}{
		{cuda, []monitor.GPUInfo{rtx}, ""},
		{cuda, []monitor.GPUInfo{rtx, {Index: 2, Arch: "sm_86"}}, ""},
		{"localhost/strata:mine", []monitor.GPUInfo{radeon}, ""},
		{ImageRepo + ":latest", []monitor.GPUInfo{rtx}, ""},
		{cuda, []monitor.GPUInfo{radeon}, "GPU 0 needs an image for the Radeon RX 9000 series, whose name ends in -" + FlavorRDNA4 + "."},
		{rdna3, []monitor.GPUInfo{rtx}, "is for the Radeon RX 7000 series. GPU 1 needs an image for NVIDIA GPUs"},
		{cuda, []monitor.GPUInfo{{Arch: "gfx1030"}}, "does not support this GPU"},
		{cuda, []monitor.GPUInfo{rtx, {Arch: "gfx1030"}}, "does not support this GPU"},
		// Also with an image that says nothing.
		{"localhost/strata:mine", []monitor.GPUInfo{rtx, radeon}, "One instance cannot use GPU 1 and GPU 0. GPU 1 needs an image for NVIDIA GPUs, and GPU 0 one for the Radeon RX 9000 series."},
		{rdna3, []monitor.GPUInfo{{Index: 1, Arch: "gfx1101"}, radeon}, "One instance cannot use GPU 1 and GPU 0."},
	} {
		err := CheckImage(c.image, c.gpus)
		if c.words == "" && err != nil || c.words != "" && (err == nil || !strings.Contains(err.Error(), c.words)) {
			t.Errorf("%s on %+v: %v; want %q", c.image, c.gpus, err, c.words)
		}
	}
}
