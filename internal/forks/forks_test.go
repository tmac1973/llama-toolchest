package forks

import (
	"errors"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/tmac1973/llama-toolchest/internal/jsonstore"
)

func TestCuratedForksAreComplete(t *testing.T) {
	idOK := regexp.MustCompile(`^[a-z0-9-]+$`)
	shaOK := regexp.MustCompile(`^[0-9a-f]{40}$`)
	seen := map[string]bool{}
	repos := map[string]string{}
	// A shared side file's folder is named after its repo, as a set's
	// folder is, so no set may use that repo for its own files.
	sharedRepos := map[string]string{}
	shared := map[string]SideFile{}
	for _, f := range Curated() {
		if !idOK.MatchString(f.ID) || seen[f.ID] {
			t.Errorf("fork ID %q is not a unique lowercase slug", f.ID)
		}
		seen[f.ID] = true
		if len(f.Backends) == 0 || len(f.Sets) == 0 {
			t.Errorf("%s: needs backends and at least one model set", f.ID)
		}
		setIDs := map[string]bool{}
		for _, set := range f.Sets {
			where := f.ID + "/" + set.ID
			if !idOK.MatchString(set.ID) || setIDs[set.ID] {
				t.Errorf("%s: set ID is not a unique lowercase slug", where)
			}
			setIDs[set.ID] = true
			if set.Name == "" || set.Repo == "" || len(set.Files) == 0 {
				t.Errorf("%s: needs a name, a repo and files", where)
			}
			// A set's folder is named after its repo, so two sets in one
			// repo would share a folder and delete each other's files.
			if other, ok := repos[set.Repo]; ok {
				t.Errorf("%s and %s share the repo %s", where, other, set.Repo)
			}
			repos[set.Repo] = where
			if !shaOK.MatchString(set.Revision) {
				t.Errorf("%s: revision %q is not a full commit SHA", where, set.Revision)
			}
			paths := map[string]bool{}
			for _, m := range set.Files {
				if m.Bytes <= 0 || paths[m.Path] {
					t.Errorf("%s: file %q has no size or is listed twice", where, m.Path)
				}
				paths[m.Path] = true
			}
			for _, side := range set.SideFiles {
				if side.Bytes <= 0 || side.Path == "" || paths[side.Path] {
					t.Errorf("%s: side file %q has no size or is listed twice", where, side.Path)
				}
				if side.Repo == "" || side.Repo == set.Repo || !shaOK.MatchString(side.Revision) {
					t.Errorf("%s: side file %q needs its own repo and a full commit SHA", where, side.Path)
				}
				if side.Shared {
					sharedRepos[side.Repo] = where
					if other, ok := shared[side.Repo+"|"+side.Path]; ok && other != side {
						t.Errorf("%s: shared file %q differs from another set's copy", where, side.Path)
					}
					shared[side.Repo+"|"+side.Path] = side
				}
				paths[side.Path] = true
			}
			if !paths[set.ModelFileArg] {
				t.Errorf("%s: model file %q is not in the files", where, set.ModelFileArg)
			}
			for _, p := range []string{set.DraftFileArg, set.MmprojFileArg, set.PLEFileArg} {
				if p != "" && !paths[p] {
					t.Errorf("%s: file %q is not in the files", where, p)
				}
			}
			if err := CheckExtraArgs(set.Args); err != nil {
				t.Errorf("%s: set sets an option toolchest sets: %v", where, err)
			}
			if err := CheckEnv(set.Env); err != nil {
				t.Errorf("%s: set env: %v", where, err)
			}
		}
	}
	for repo, where := range sharedRepos {
		if other, ok := repos[repo]; ok {
			t.Errorf("%s: shared files of %s would share the folder of set %s", where, repo, other)
		}
	}
}

func avalonSetSpec(t *testing.T) (Fork, SetSpec) {
	t.Helper()
	f, ok := Find("avalon")
	if !ok {
		t.Fatal("avalon not curated")
	}
	set, ok := f.Set("iq3ks")
	if !ok {
		t.Fatal("avalon has no set iq3ks")
	}
	return f, set
}

func TestAvalonModelSet(t *testing.T) {
	f, set := avalonSetSpec(t)
	if len(f.Sets) != 2 || f.Sets[0].ID != "iq3ks" {
		t.Errorf("avalon sets = %d, first %q; want iq3ks then qwen4", len(f.Sets), f.Sets[0].ID)
	}
	var total int64
	shards := 0
	for _, m := range set.Files {
		total += m.Bytes
		if strings.Contains(m.Path, "-IQ3KS-") {
			shards++
		}
	}
	if shards != 33 {
		t.Errorf("%d shards, want 33", shards)
	}
	if gib := float64(total) / (1 << 30); gib < 89 || gib > 90.5 {
		t.Errorf("model set is %.1f GiB, want about 89.7", gib)
	}
	for _, want := range []string{"moe-cache-ranking.bin", set.DraftFileArg} {
		if !slices.ContainsFunc(set.Files, func(m ModelFile) bool { return m.Path == want }) {
			t.Errorf("%s missing from the model files", want)
		}
	}
	if set.Revision != "b0dce3e5f9a6c9f4289a679d63359348d68f5181" || !set.DraftVocab ||
		set.MmprojFileArg != "mmproj-F16.gguf" || len(set.SideFiles) != 1 {
		t.Errorf("iq3ks revision %s, draft vocab %v, projector %q, side files %+v",
			set.Revision, set.DraftVocab, set.MmprojFileArg, set.SideFiles)
	}
	q, ok := f.Set("qwen4")
	if !ok {
		t.Fatal("avalon has no set qwen4")
	}
	if q.Name != "Qwen4-35B-A3B Avalon IQ4_K" || q.Repo != "freriadoc/Qwen4-35B-A3B-Avalon-GGUF" ||
		q.Revision != "dadca510e9868e50db75c1da291661bdf6455313" ||
		q.ModelFileArg != "Qwen4-35B-A3B-Avalon-IQ4K-00001-of-00003.gguf" ||
		q.DraftFileArg != "MTP/mtp-Qwen4-35B-A3B-shared-Q8_0.gguf" || len(q.Files) != 4 ||
		!q.DraftVocab || q.SpecTypes != "draft-mtp" {
		t.Errorf("qwen4 set = %+v", q)
	}
	if !slices.Equal(q.Env, []string{"GGML_CUDA_MOE_CACHE_MIN_EXPERT_KB=256"}) {
		t.Errorf("qwen4 env = %v", q.Env)
	}
	if !slices.Contains(q.Args, "32768") || !slices.Contains(q.Args, "1024") || slices.Contains(q.Args, "--spec-draft-vocab") {
		t.Errorf("qwen4 args = %v", q.Args)
	}
	if len(q.SideFiles) != 1 || q.SideFiles[0].Path != q.MmprojFileArg {
		t.Fatalf("qwen4 side files = %+v, projector %q", q.SideFiles, q.MmprojFileArg)
	}
	var qwen4 int64
	for _, m := range q.Files {
		qwen4 += m.Bytes
	}
	if gib := float64(qwen4) / (1 << 30); gib < 37 || gib > 38 {
		t.Errorf("qwen4 set is %.1f GiB, want about 37.2", gib)
	}
	launched := SetModel(q, "/models/qwen4", "/m")
	if !slices.Equal(launched.Env, q.Env) || !strings.HasSuffix(launched.DraftPath, q.DraftFileArg) ||
		!strings.HasSuffix(launched.Path, q.ModelFileArg) || !slices.Equal(launched.Args, q.Args) {
		t.Errorf("qwen4 launch = %+v", launched)
	}
	if _, ok := Find("nope"); ok {
		t.Error("Find found an unknown fork")
	}
	if _, ok := f.Set("nope"); ok {
		t.Error("Set found an unknown set")
	}
}

func TestStoreRoundTrip(t *testing.T) {
	dir := t.TempDir()
	s := Load(dir)
	if _, err := os.Stat(StorePath(dir)); !os.IsNotExist(err) {
		t.Error("an empty store wrote a file")
	}
	set := ModelSet{ForkID: "avalon", SetID: "iq3ks", Dir: "/models/fork-models/x", Complete: true}
	inst := Instance{ID: "avalon-qwen", ForkID: "avalon", SetID: "iq3ks", GPU: 1, ExtraGPUs: []int{0}, Port: 8082,
		ExtraArgs: []string{"-c", "32768"}, ExtraEnv: []string{"GGML_CUDA_MOE_PIN=0"}, AutoStart: true}
	if err := s.PutModelSet(set); err != nil {
		t.Fatal(err)
	}
	if err := s.AddInstance(inst); err != nil {
		t.Fatal(err)
	}

	s2 := Load(dir)
	if got, err := s2.ModelSet("avalon", "iq3ks"); err != nil || got != set {
		t.Errorf("model set = %+v, %v", got, err)
	}
	got, err := s2.Instance("avalon-qwen")
	if err != nil || !slices.Equal(got.GPUs(), []int{1, 0}) || got.Port != 8082 || !got.AutoStart ||
		!slices.Equal(got.ExtraArgs, inst.ExtraArgs) || !slices.Equal(got.ExtraEnv, inst.ExtraEnv) {
		t.Errorf("instance = %+v, %v", got, err)
	}

	// A copy handed out does not share the store's memory.
	got.ExtraArgs[0] = "changed"
	if again, _ := s2.Instance("avalon-qwen"); again.ExtraArgs[0] != "-c" {
		t.Error("changing a returned instance changed the store")
	}

	inst.Port = 8083
	if err := s2.UpdateInstance(inst); err != nil {
		t.Fatal(err)
	}
	if err := s2.DeleteInstance("avalon-qwen"); err != nil {
		t.Fatal(err)
	}
	if err := s2.DeleteModelSet("avalon", "iq3ks"); err != nil {
		t.Fatal(err)
	}
	if _, err := s2.Instance("avalon-qwen"); !errors.Is(err, ErrNotFound) {
		t.Errorf("deleted instance: %v", err)
	}
	if err := s2.DeleteModelSet("avalon", "iq3ks"); !errors.Is(err, ErrNotFound) {
		t.Errorf("deleting a missing set: %v", err)
	}
}

func TestStoreRefusesBadInstances(t *testing.T) {
	s := Load(t.TempDir())
	ok := Instance{ID: "avalon-qwen", ForkID: "avalon", SetID: "iq3ks"}
	if err := s.AddInstance(ok); err != nil {
		t.Fatal(err)
	}
	if err := s.AddInstance(ok); !errors.Is(err, ErrIDTaken) {
		t.Errorf("duplicate ID: %v", err)
	}
	for name, inst := range map[string]Instance{
		"empty ID":        {ForkID: "avalon", SetID: "iq3ks"},
		"upper case ID":   {ID: "Avalon", ForkID: "avalon", SetID: "iq3ks"},
		"space in ID":     {ID: "a b", ForkID: "avalon", SetID: "iq3ks"},
		"no set":          {ID: "x", ForkID: "avalon"},
		"unknown set":     {ID: "x", ForkID: "avalon", SetID: "nope"},
		"unknown fork":    {ID: "x", ForkID: "nope"},
		"port in args":    {ID: "x", ForkID: "avalon", SetID: "iq3ks", ExtraArgs: []string{"--port=9000"}},
		"model in args":   {ID: "x", ForkID: "avalon", SetID: "iq3ks", ExtraArgs: []string{"-m", "other.gguf"}},
		"env without =":   {ID: "x", ForkID: "avalon", SetID: "iq3ks", ExtraEnv: []string{"FOO"}},
		"lower case env":  {ID: "x", ForkID: "avalon", SetID: "iq3ks", ExtraEnv: []string{"foo=1"}},
		"digit-first env": {ID: "x", ForkID: "avalon", SetID: "iq3ks", ExtraEnv: []string{"1FOO=1"}},
	} {
		if err := s.AddInstance(inst); err == nil {
			t.Errorf("%s: saved", name)
		}
	}
	if err := s.UpdateInstance(Instance{ID: "missing", ForkID: "avalon", SetID: "iq3ks"}); !errors.Is(err, ErrNotFound) {
		t.Errorf("updating a missing instance: %v", err)
	}
}

// A store of a newer schema version opens read-only and refuses changes,
// so the newer file is not overwritten.
func TestLoadNewerSchemaIsReadOnly(t *testing.T) {
	dir := t.TempDir()
	os.MkdirAll(filepath.Join(dir, "config"), 0o755)
	os.WriteFile(StorePath(dir), []byte(`{"schema_version": 3}`), 0o600)
	s := Load(dir)
	if !strings.Contains(s.ReadOnlyReason(), "newer version") {
		t.Errorf("reason %q", s.ReadOnlyReason())
	}
	if err := s.PutModelSet(ModelSet{ForkID: "avalon"}); !errors.Is(err, jsonstore.ErrReadOnly) {
		t.Errorf("PutModelSet = %v, want a read-only refusal", err)
	}
}

// A version 1 file (one set per fork, no set on instances) loads with
// Avalon's set filled in, is kept as it is on disk until a change, and is
// then written as version 2.
func TestLoadUpgradesV1(t *testing.T) {
	dir := t.TempDir()
	os.MkdirAll(filepath.Join(dir, "config"), 0o755)
	v1 := `{"schema_version": 1,
	  "model_sets": [{"fork_id": "avalon", "dir": "/m/avalon", "complete": true},
	                 {"fork_id": "gone", "dir": "/m/gone", "complete": true}],
	  "instances": [{"id": "a1", "fork_id": "avalon", "gpu": 0, "port": 8082},
	                {"id": "a2", "fork_id": "avalon", "gpu": 1, "port": 8083, "auto_start": true}]}`
	os.WriteFile(StorePath(dir), []byte(v1), 0o600)
	s := Load(dir)
	if r := s.ReadOnlyReason(); r != "" {
		t.Fatalf("read-only: %s", r)
	}
	if set, err := s.ModelSet("avalon", "iq3ks"); err != nil || !set.Complete || set.Dir != "/m/avalon" {
		t.Errorf("avalon set = %+v, %v", set, err)
	}
	if set, err := s.ModelSet("gone", ""); err != nil || set.Dir != "/m/gone" {
		t.Errorf("unknown fork's set = %+v, %v", set, err)
	}
	for _, id := range []string{"a1", "a2"} {
		if inst, err := s.Instance(id); err != nil || inst.SetID != "iq3ks" {
			t.Errorf("%s = %+v, %v", id, inst, err)
		}
	}
	if raw, _ := os.ReadFile(StorePath(dir)); !strings.Contains(string(raw), `"schema_version": 1`) {
		t.Error("the file was written at load")
	}
	inst, _ := s.Instance("a1")
	inst.Port = 8090
	if err := s.UpdateInstance(inst); err != nil {
		t.Fatal(err)
	}
	raw, _ := os.ReadFile(StorePath(dir))
	if !strings.Contains(string(raw), `"schema_version": 2`) || strings.Count(string(raw), `"set_id": "iq3ks"`) != 3 {
		t.Errorf("saved file:\n%s", raw)
	}
}

// The Qwen3.8 set launches as Avalon's installer does.
func TestAvalonLaunch(t *testing.T) {
	_, set := avalonSetSpec(t)
	inst := Instance{ID: "q", ForkID: "avalon", SetID: "iq3ks", Port: 8085, ExtraArgs: []string{"-c", "32768"},
		ExtraEnv: []string{"GGML_CUDA_MOE_PIN=0"}}
	got := Args(SetModel(set, "/m/avalon", "/m"), inst)
	want := []string{
		"--host", "0.0.0.0", "--port", "8085",
		"-m", "/m/avalon/Qwen3.8-Flash-Next-Avalon-IQ3KS-00001-of-00033.gguf",
		"-md", "/m/avalon/MTP/mtp-Qwen3.8-Flash-Next-shared-IQ3K-IQ4NL-nohead.gguf",
		"--mmproj", "/m/avalon/mmproj-F16.gguf",
		"-c", "262144", "-b", "32768", "-ub", "32768",
		"-fa", "on", "-ctk", "q8_0", "-ctv", "q4_0",
		"--jinja", "--parallel", "1",
		"--spec-draft-n-max", "4",
		"-ubd", "256", "-ctkd", "q8_0", "-ctvd", "q8_0",
		"--no-mmproj-offload",
		"--spec-type", "ngram-simple,draft-mtp",
		"-c", "32768",
	}
	if !slices.Equal(got, want) {
		t.Errorf("args =\n%q\nwant\n%q", got, want)
	}
	if env := Env(SetModel(set, "/m/avalon", "/m"), inst, "rocm", []int{1}, nil); !slices.Equal(env,
		[]string{"HIP_VISIBLE_DEVICES=1", "GGML_CUDA_MOE_PIN=0"}) {
		t.Errorf("env = %v", env)
	}
}

// llama-server adds a second --spec-type to the first, so launch passes
// one value: the set's, its two-GPU value, or the instance's own.
func TestSpecTypes(t *testing.T) {
	f, set := avalonSetSpec(t)
	q, _ := f.Set("qwen4")
	specValues := func(set SetSpec, inst Instance) (out []string) {
		args := Args(SetModel(set, "/d", "/m"), inst)
		for i, a := range args {
			if a == "--spec-type" {
				out = append(out, args[i+1])
			}
		}
		return out
	}
	for name, c := range map[string]struct {
		set  SetSpec
		inst Instance
		want []string
	}{
		"one GPU":                {set, Instance{}, []string{"ngram-simple,draft-mtp"}},
		"two GPUs":               {set, Instance{ExtraGPUs: []int{1}}, []string{"draft-mtp"}},
		"two GPUs, no own value": {q, Instance{ExtraGPUs: []int{1}}, []string{"draft-mtp"}},
		"extra arguments":        {set, Instance{ExtraArgs: []string{"--spec-type", "none"}}, []string{"none"}},
		"set without one":        {SetSpec{ModelFileArg: "m.gguf"}, Instance{}, nil},
	} {
		if got := specValues(c.set, c.inst); !slices.Equal(got, c.want) {
			t.Errorf("%s: --spec-type %q, want %q", name, got, c.want)
		}
	}
}

func TestArgs(t *testing.T) {
	m := Model{Path: "/m/x/model.gguf", DraftPath: "/m/x/draft.gguf", MmprojPath: "/m/x/mmproj.gguf",
		Args: []string{"--jinja"}}
	inst := Instance{Port: 8085, ExtraArgs: []string{"-c", "32768"}}
	want := []string{"--host", "0.0.0.0", "--port", "8085", "-m", "/m/x/model.gguf",
		"-md", "/m/x/draft.gguf", "--mmproj", "/m/x/mmproj.gguf", "--jinja", "-c", "32768"}
	if got := Args(m, inst); !slices.Equal(got, want) {
		t.Errorf("args = %q, want %q", got, want)
	}
	m.DraftPath, m.MmprojPath = "", ""
	if got := Args(m, inst); slices.Contains(got, "-md") || slices.Contains(got, "--mmproj") {
		t.Errorf("draft or mmproj given with no file: %q", got)
	}
	// Refusal removal comes after the set's options and before the
	// preset and the instance's own arguments.
	dec := Instance{Port: 8085, Decensor: true, Preset: "16qwen4", ExtraArgs: []string{"-c", "32768"}}
	m.DecensorDir = "/data/cache/fork-decensor"
	want = []string{"--host", "0.0.0.0", "--port", "8085", "-m", "/m/x/model.gguf", "--jinja",
		"--decensor", "--decensor-dir", "/data/cache/fork-decensor", "--preset", "16qwen4", "-c", "32768"}
	if got := Args(m, dec); !slices.Equal(got, want) {
		t.Errorf("decensor args = %q, want %q", got, want)
	}
	m.DecensorDir = ""
	if got := Args(m, dec); !slices.Contains(got, "--decensor") || slices.Contains(got, "--decensor-dir") {
		t.Errorf("decensor with no dir = %q", got)
	}
	if got := Args(m, inst); slices.Contains(got, "--decensor") {
		t.Errorf("decensor off but passed: %q", got)
	}
	set := SetSpec{ModelFileArg: "a/model.gguf", MmprojFileArg: "mmproj.gguf"}
	if got := SetModel(set, "/d", "/m"); got.Path != "/d/a/model.gguf" || got.MmprojPath != "/d/mmproj.gguf" || got.DraftPath != "" {
		t.Errorf("SetModel = %+v", got)
	}
}

func TestEnv(t *testing.T) {
	m := Model{Env: []string{"GGML_CUDA_MOE_PIN=1", "A=1"}}
	inst := Instance{ExtraEnv: []string{"GGML_CUDA_MOE_PIN=0", "B=2"}}
	got := Env(m, inst, "rocm", []int{1}, nil)
	want := []string{"HIP_VISIBLE_DEVICES=1", "GGML_CUDA_MOE_PIN=0", "A=1", "B=2"}
	if !slices.Equal(got, want) {
		t.Errorf("rocm env = %v, want %v", got, want)
	}
	if got := Env(m, Instance{}, "cuda", []int{0}, nil); got[0] != "CUDA_VISIBLE_DEVICES=0" {
		t.Errorf("cuda env = %v", got)
	}
	// Two GPUs: both visible, the first one first.
	if got := Env(m, Instance{}, "rocm", []int{2, 0}, nil); got[0] != "HIP_VISIBLE_DEVICES=2,0" {
		t.Errorf("two-GPU env = %v", got)
	}
	// An instance can also replace the GPU selector.
	if got := Env(m, Instance{ExtraEnv: []string{"HIP_VISIBLE_DEVICES=0"}}, "rocm", []int{1}, nil); got[0] != "HIP_VISIBLE_DEVICES=0" {
		t.Errorf("selector not replaced: %v", got)
	}
}

// With KFD unique ids, ROCR names those cards and HIP sees them as 0, 1, …
func TestEnvROCmIdentity(t *testing.T) {
	one := []string{"8f420d8c3158e729"}
	both := []string{"8f420d8c3158e729", "944c357c72884a05"}
	m := Model{Env: []string{"A=1"}}
	got := Env(m, Instance{}, "rocm", []int{1}, one)
	want := []string{
		"HIP_VISIBLE_DEVICES=0",
		"ROCR_VISIBLE_DEVICES=GPU-8f420d8c3158e729",
		"A=1",
	}
	if !slices.Equal(got, want) {
		t.Errorf("one GPU = %v, want %v", got, want)
	}
	got = Env(m, Instance{}, "rocm", []int{1, 0}, both)
	if got[0] != "HIP_VISIBLE_DEVICES=0,1" ||
		got[1] != "ROCR_VISIBLE_DEVICES=GPU-8f420d8c3158e729,GPU-944c357c72884a05" {
		t.Errorf("two GPUs = %v", got)
	}
	// A short id is not a ROCr name, so the ordinal stays.
	if got := Env(m, Instance{}, "rocm", []int{1}, []string{"abc"}); got[0] != "HIP_VISIBLE_DEVICES=1" || len(got) != 2 {
		t.Errorf("bad id = %v", got)
	}
	// Extra environment still replaces HIP and leaves the ROCr name.
	over := Instance{ExtraEnv: []string{"HIP_VISIBLE_DEVICES=3"}}
	got = Env(m, over, "rocm", []int{1}, one)
	if got[0] != "HIP_VISIBLE_DEVICES=3" || got[1] != "ROCR_VISIBLE_DEVICES=GPU-8f420d8c3158e729" {
		t.Errorf("override = %v", got)
	}
	// CUDA keeps ordinals. The AMD ids are not CUDA names.
	if got := Env(m, Instance{}, "cuda", []int{1}, one); got[0] != "CUDA_VISIBLE_DEVICES=1" || len(got) != 2 {
		t.Errorf("cuda = %v", got)
	}
	hrx := Model{HRXLib: "/data/hrx/libamdhip64.so.7"}
	got = Env(hrx, Instance{}, "rocm", []int{1}, one)
	want = []string{
		"HIP_VISIBLE_DEVICES=0",
		"ROCR_VISIBLE_DEVICES=GPU-8f420d8c3158e729",
		"LD_PRELOAD=/data/hrx/libamdhip64.so.7",
		"GPU_MAX_HW_QUEUES=" + hrxMaxQueues,
	}
	if !slices.Equal(got, want) {
		t.Errorf("HRX = %v, want %v", got, want)
	}
}

func TestCheckNeeds(t *testing.T) {
	f, set := avalonSetSpec(t)
	good := HostInfo{RAMGiB: 64, AVX2Known: true, AVX2: true, GPUArchs: []string{"gfx1100"}, Backend: "rocm", FreeDiskGiB: 200}
	if got := CheckNeeds(f, &set, good); len(got) != 0 {
		t.Errorf("a host that meets all needs got %v", got)
	}
	if got := CheckNeeds(f, &set, HostInfo{}); len(got) != 0 {
		t.Errorf("an unknown host got %v", got)
	}
	for name, c := range map[string]struct {
		host HostInfo
		word string
	}{
		"little RAM":     {HostInfo{RAMGiB: 24}, "24 GiB of RAM"},
		"no AVX2":        {HostInfo{AVX2Known: true}, "AVX2"},
		"other arch":     {HostInfo{Backend: "rocm", GPUArchs: []string{"gfx1201"}}, "gfx1201"},
		"pair, one off":  {HostInfo{Backend: "rocm", GPUArchs: []string{"gfx1100", "gfx1201"}}, "A chosen GPU is gfx1201"},
		"pair, both off": {HostInfo{Backend: "rocm", GPUArchs: []string{"gfx1201", "gfx1201"}}, "gfx1201"},
		"vulkan":         {HostInfo{Backend: "vulkan"}, "vulkan"},
		"little space":   {HostInfo{FreeDiskGiB: 50}, "50 GiB free"},
	} {
		got := CheckNeeds(f, &set, c.host)
		if len(got) != 1 || !strings.Contains(got[0], c.word) {
			t.Errorf("%s: %v, want one sentence with %q", name, got, c.word)
		}
	}
	if got := CheckNeeds(f, &set, HostInfo{Backend: "rocm", GPUArchs: []string{"gfx1100", "gfx1100"}}); len(got) != 0 {
		t.Errorf("7900 XTX pair: %v", got)
	}
	if got := CheckNeeds(f, &set, HostInfo{Backend: "cuda"}); len(got) != 0 {
		t.Errorf("cuda host: %v", got)
	}
	// Without a set only the fork's needs count.
	if got := CheckNeeds(f, nil, HostInfo{RAMGiB: 8, FreeDiskGiB: 1}); len(got) != 0 {
		t.Errorf("no set: %v", got)
	}
}

// A fork tuned for some NVIDIA architectures warns for others, once per
// architecture; an unknown one, or a fork with no list, never warns.
func TestCheckNeedsCUDAArchs(t *testing.T) {
	f := Fork{Name: "Amp", Backends: []string{"cuda"}, Needs: Needs{CUDA: true, CUDAArchs: []string{"sm_86"}}}
	for name, c := range map[string]struct {
		archs []string
		want  string
	}{
		"tuned":         {[]string{"sm_86"}, ""},
		"unknown":       {[]string{""}, ""},
		"other":         {[]string{"sm_89"}, "This GPU is sm_89. Amp is tuned for sm_86 and may run slower on it."},
		"pair, one off": {[]string{"sm_86", "sm_120"}, "A chosen GPU is sm_120."},
		"pair, same":    {[]string{"sm_89", "sm_89"}, "A chosen GPU is sm_89."},
	} {
		got := CheckNeeds(f, nil, HostInfo{Backend: "cuda", GPUArchs: c.archs})
		switch {
		case c.want == "" && len(got) != 0:
			t.Errorf("%s: %v, want none", name, got)
		case c.want != "" && (len(got) != 1 || !strings.Contains(got[0], c.want)):
			t.Errorf("%s: %v, want one sentence with %q", name, got, c.want)
		}
	}
	f.Needs.CUDAArchs = nil
	if got := CheckNeeds(f, nil, HostInfo{Backend: "cuda", GPUArchs: []string{"sm_75"}}); len(got) != 0 {
		t.Errorf("no list: %v", got)
	}
}

func TestInstanceGPUs(t *testing.T) {
	s := Load(t.TempDir())
	for name, gpus := range map[string][]int{
		"three GPUs": {1, 2},
		"same GPU":   {0},
		"negative":   {-1},
	} {
		inst := Instance{ID: "x", ForkID: "avalon", SetID: "iq3ks", GPU: 0, ExtraGPUs: gpus}
		if err := s.AddInstance(inst); err == nil {
			t.Errorf("%s: added", name)
		}
	}
	if err := s.AddInstance(Instance{ID: "pair", ForkID: "avalon", SetID: "iq3ks", GPU: 1, ExtraGPUs: []int{0}}); err != nil {
		t.Errorf("a two-GPU Avalon instance: %v", err)
	}
	f, _ := Find("avalon")
	f.MaxGPUs = 0
	if err := checkGPUs(f, []int{0, 1}); err == nil {
		t.Error("a one-GPU fork took two GPUs")
	}
}

func presetSet() SetSpec {
	return SetSpec{ID: "s", Name: "Set", Presets: []Preset{
		{Name: "24dense", Label: "24 GB card", MinVRAMMiB: 23000, Headless: true},
		{Name: "16dense", Label: "16 GB card", MinVRAMMiB: 15000, Headless: true},
		{Name: "12dense", Label: "12 GB card", MinVRAMMiB: 11000},
	}}
}

func TestSuggestPreset(t *testing.T) {
	set := presetSet()
	for name, c := range map[string]struct {
		gpus []int
		want string
	}{
		"A4000":         {[]int{15352}, "16dense"},
		"3090":          {[]int{24576}, "24dense"},
		"3090 + A4000":  {[]int{24576, 15352}, "16dense"},
		"8 GB card":     {[]int{8192}, "12dense"},
		"unknown":       {[]int{0}, "12dense"},
		"no GPU given":  {nil, "12dense"},
		"exactly 11000": {[]int{11000}, "12dense"},
	} {
		if got := SuggestPreset(set, c.gpus); got != c.want {
			t.Errorf("%s: %q, want %q", name, got, c.want)
		}
	}
	if got := SuggestPreset(SetSpec{}, []int{24576}); got != "" {
		t.Errorf("no presets: %q", got)
	}
}

func TestCheckPresetAndArgs(t *testing.T) {
	set := presetSet()
	for name, c := range map[string]struct {
		inst Instance
		ok   bool
	}{
		"none":                     {Instance{}, true},
		"known":                    {Instance{Preset: "16dense"}, true},
		"headless":                 {Instance{Preset: "16dense", Headless: true}, true},
		"unknown":                  {Instance{Preset: "8dense"}, false},
		"headless without variant": {Instance{Preset: "12dense", Headless: true}, false},
		"headless without preset":  {Instance{Headless: true}, false},
	} {
		if err := checkPreset(set, c.inst); (err == nil) != c.ok {
			t.Errorf("%s: %v", name, err)
		}
	}
	if err := CheckExtraArgs([]string{"--preset", "24dense"}); err == nil {
		t.Error("--preset accepted in extra arguments")
	}

	m := Model{Path: "/m.gguf", Args: []string{"--jinja"}}
	got := Args(m, Instance{Port: 1, Preset: "16dense", Headless: true, ExtraArgs: []string{"-c", "1"}})
	if !slices.Equal(got[len(got)-5:], []string{"--jinja", "--preset", "16dense-headless", "-c", "1"}) {
		t.Errorf("preset not between the model's options and the extra arguments: %q", got)
	}
	if got := Args(m, Instance{Port: 1}); slices.Contains(got, "--preset") {
		t.Errorf("no preset chosen, but --preset given: %q", got)
	}
}

// An instance runs a set or a router model, never both or neither; a
// router model only on a fork that allows one, and with no preset.
func TestInstanceSetOrModel(t *testing.T) {
	f, _ := Find("avalon")
	any := f
	any.AnyModel = true
	for name, c := range map[string]struct {
		f    Fork
		inst Instance
		ok   bool
	}{
		"set":                {f, Instance{ID: "x", SetID: "iq3ks"}, true},
		"neither":            {f, Instance{ID: "x"}, false},
		"both":               {any, Instance{ID: "x", SetID: "iq3ks", ModelID: "m"}, false},
		"model, not allowed": {f, Instance{ID: "x", ModelID: "m"}, false},
		"model":              {any, Instance{ID: "x", ModelID: "m"}, true},
		"model with preset":  {any, Instance{ID: "x", ModelID: "m", Preset: "16dense"}, false},
		"model, headless":    {any, Instance{ID: "x", ModelID: "m", Headless: true}, false},
	} {
		err := validateInstanceOf(c.f, c.inst)
		if (err == nil) != c.ok {
			t.Errorf("%s: %v", name, err)
		}
	}
}

// llamAmpere's sets, as pinned on 2026-12-04 and 2026-12-06 (the small
// cards and the looped files). A later update must change
// the catalog and this table together, on purpose.
func TestLlamampereCatalog(t *testing.T) {
	forkIDs := []string{}
	for _, f := range Curated() {
		forkIDs = append(forkIDs, f.ID)
	}
	if !slices.Equal(forkIDs, []string{"avalon", "llamampere"}) {
		t.Errorf("forks = %v, want avalon then llamampere", forkIDs)
	}
	f, ok := Find("llamampere")
	if !ok {
		t.Fatal("llamampere not curated")
	}
	if !slices.Equal(f.Backends, []string{"cuda"}) || f.GPULimit() != 2 || !f.AnyModel || !f.Decensor ||
		!slices.Equal(f.Needs.CUDAArchs, []string{"sm_86"}) || len(f.Needs.ROCmArchs) != 0 {
		t.Errorf("fork = %+v", f)
	}
	type file = ModelFile
	want := []struct {
		id, revision string
		files        []file
		presets      []string
		args         []string
	}{
		{"qwen27b-ai3", "000dd3cab1af67feb4a39d3f2e1d88f974fb2370",
			[]file{{"qwen3.8-27b-Swift1.5-Uncensored-ATX-AI3.gguf", 11242149920}, {"lsa-qwen38-27b-d2048.gguf", 8390624}},
			[]string{"16dense", "12dense"}, nil},
		{"qwen27b-ai4", "30cc4e6a3785e81f9f53861a7b69de2300cdf54b",
			[]file{{"qwen3.8-27b-Swift1.5-Uncensored-ATX-AI4.gguf", 14416419520}},
			[]string{"24dense"}, nil},
		{"qwen27b-ai5", "484ac8c6c399a793e1e6b9b5538b7bb046e22eb5",
			[]file{{"qwen3.8-27b-Swift1.5-Uncensored-ATX-AI5.gguf", 19993690944}},
			nil, []string{"-c", "32768", "-fa", "on", "-ctk", "sjkvarn4", "-ctv", "sjkvarn4"}},
		{"qwen27b-ai2", "0ea1f9fe964e325a8ef6db0f7a3d9022a891ea80",
			[]file{{"qwen3.8-27b-Swift1.5-Uncensored-ATX-AI2.gguf", 9138303264}},
			[]string{"10dense"}, nil},
		{"qwen27b-ai2-8gb", "c24833e64ff8e45ebf2a4711a2d27412597fc7f6",
			[]file{{"qwen3.8-27b-Swift1.5-Uncensored-ATX-AI2-8GB.gguf", 8393828704}, {"mtp-dm.gguf", 127489024},
				{"lsa-qwen38-27b-d2048.gguf", 8390624}},
			[]string{"8dense"}, nil},
		{"qwen27b-ai4-looped", "4f204675afa3f1a98950274a6e40b2d1add58475",
			[]file{{"qwen3.8-27b-Swift1.5-Uncensored-ATX-AI4-Looped.gguf", 14556747712}},
			[]string{"24dense"}, []string{"-c", "131072"}},
		{"qwen27b-12gb-looped", "9ff5e97af6bedadd1cebe6a31ae700faa2501e92",
			[]file{{"qwen3.8-27b-Swift1.5-Uncensored-ATX-12GB-3.0bpw-Looped.gguf", 11382478112}, {"lsa-qwen38-27b-d2048.gguf", 8390624}},
			[]string{"12dense"}, []string{"-c", "180224"}},
		{"inkling-12gb", "d367be9f02c62f758421aa1db50fa076550ca8dd",
			[]file{{"Inkling-2-Mini-ATX-12GB-4.1bpw.gguf", 13467311072}, {"mmproj-Inkling-2-Mini-F16.gguf", 639348192}},
			[]string{"12ink"}, nil},
		{"inkling-24gb", "de1fb7d0f1365660dfc4b2e90846be8c91893b98",
			[]file{{"Inkling-2-Mini-ATX-NVFP4Q8-5.4bpw.gguf", 17557184320}, {"Inkling-2-Mini-ATX-Drafter-Q8_0.gguf", 453522464},
				{"mmproj-Inkling-2-Mini-F16.gguf", 639348192}},
			[]string{"24ink"}, nil},
		{"inkling-24gb-44", "30101dc1776a2e29c87aae14e47d56e4a8ee2246",
			[]file{{"Inkling-2-Mini-ATX-24GB-4.4bpw.gguf", 14327273920}, {"Inkling-2-Mini-ATX-Drafter-Q8_0.gguf", 453522464},
				{"mmproj-Inkling-2-Mini-F16.gguf", 639348192}},
			[]string{"24ink"}, nil},
		{"swift-inkling-24gb", "88b6695c7b9945177e5d25977a5796c0dfcd079e",
			[]file{{"Swift-Inkling-2-Mini-ATX-NVFP4Q8-5.4bpw.gguf", 17557184320}, {"Swift-Inkling-2-Mini-ATX-Drafter-Q8_0.gguf", 453522464},
				{"mmproj-Inkling-2-Mini-F16.gguf", 639348192}},
			[]string{"24ink"}, nil},
		{"inkling-small", "a639e9a6250b5331f07e19c08b62029f633fd330",
			[]file{{"Inkling-2-Mini-ATX-8GB-10GB-3.7bpw.gguf", 12206278464}, {"mmproj-Inkling-2-Mini-F16.gguf", 639348192}},
			[]string{"10ink", "8ink"}, nil},
		{"qwen4-24gb", "2d760a80bc47e4dbbd47936dc268722a4a4fc822",
			[]file{{"Qwen4-35B-A3B-ATX-24GB-4.6bpw.gguf", 20468150688}, {"Qwen4-35B-A3B-Dflash2-Q5_K_M.gguf", 346120864}},
			nil, []string{"-c", "500224", "-np", "1", "-fa", "on", "-ctk", "sjkvarn4", "-ctv", "sjkvarn4"}},
		{"qwen4-24gb-1m", "73a26a49064e98a283a6f2d1835cb5eb24511a2d",
			[]file{{"Qwen4-35B-A3B-ATX-24GB-1M-3.7bpw.gguf", 16628003232}, {"Qwen4-35B-A3B-Dflash2-Q5_K_M.gguf", 346120864}},
			nil, []string{"-c", "1048576", "-np", "1", "-fa", "on", "-ctk", "sjkvarn4", "-ctv", "sjkvarn4"}},
		{"qwen4-24gb-swift", "f500829b7f666b8db3d103e6f7431176d52deec9",
			[]file{{"Swift-Qwen4-35B-A3B-Uncensored-Heretic-ATX-AI4.6-24GB.gguf", 20443275872}},
			nil, []string{"-c", "500224", "-np", "1", "-fa", "on", "-ctk", "sjkvarn4", "-ctv", "sjkvarn4"}},
		{"qwen4-24gb-swift-std", "b1682b96f7394c88ada7da4272651be2b1e6a60f",
			[]file{{"Swift-Qwen4-35B-A3B-ATX-24GB-4.6bpw.gguf", 20443275872}},
			nil, []string{"-c", "500224", "-np", "1", "-fa", "on", "-ctk", "sjkvarn4", "-ctv", "sjkvarn4"}},
		{"qwen4-12gb", "8960b5f36aa6a343f532f024b5d5b75c76b3332e",
			[]file{{"Qwen4-35B-A3B-ATX-12GB-3.5bpw.gguf", 15506420096}},
			[]string{"16qwen4", "12qwen4"}, nil},
		{"qwen4-10gb", "9dda0e180642a64cfb2a031b6b45457553376de9",
			[]file{{"Qwen4-35B-A3B-ATX-10GB-3.1bpw.gguf", 13949677952}},
			[]string{"10qwen4"}, nil},
		{"qwen4-8gb", "a10ca27a85278a4b9becd448bbaffc7120e76a70",
			[]file{{"Qwen4-35B-A3B-ATX-8GB-2.9bpw.gguf", 12926726496}},
			[]string{"8qwen4"}, nil},
	}
	if len(f.Sets) != len(want) {
		t.Fatalf("%d sets, want %d", len(f.Sets), len(want))
	}
	for i, w := range want {
		set := f.Sets[i]
		var presets []string
		for _, p := range set.Presets {
			presets = append(presets, p.Name)
		}
		if set.ID != w.id || set.Revision != w.revision || !slices.Equal(set.Files, w.files) || !slices.Equal(presets, w.presets) {
			t.Errorf("set %d = %s %s %v %v, want %+v", i, set.ID, set.Revision, set.Files, presets, w)
		}
		if len(set.SamplingDefaults) == 0 || !slices.Equal(set.Args, w.args) {
			t.Errorf("%s: sampling %v, args %v", set.ID, set.SamplingDefaults, set.Args)
		}
	}
	// The Inkling sets take images; the 24 GB ones also have a drafter.
	for _, id := range []string{"inkling-24gb", "inkling-24gb-44", "swift-inkling-24gb"} {
		if s, _ := f.Set(id); s.DraftFileArg == "" || s.MmprojFileArg == "" {
			t.Errorf("%s = %+v", id, s)
		}
	}
	if s, _ := f.Set("qwen27b-ai5"); len(s.Presets) != 0 || SuggestPreset(s, []int{24576}) != "" {
		t.Errorf("qwen27b-ai5 = %+v", s)
	}
	// 10dense reads the LSA map of the AI3 repo, at the AI3 pin.
	ai2, _ := f.Set("qwen27b-ai2")
	ai3, _ := f.Set("qwen27b-ai3")
	if len(ai2.SideFiles) != 1 || ai2.SideFiles[0].Repo != ai3.Repo || ai2.SideFiles[0].Revision != ai3.Revision ||
		ai2.SideFiles[0].Path != "lsa-qwen38-27b-d2048.gguf" || ai2.SideFiles[0].Bytes != 8390624 {
		t.Errorf("qwen27b-ai2 side files = %+v", ai2.SideFiles)
	}
	// 8dense is always headless, so it offers no no-display choice.
	if s, _ := f.Set("qwen27b-ai2-8gb"); s.Presets[0].Headless {
		t.Error("8dense offers a headless variant")
	}
	// Cards get their own preset: an RTX 3080 (10,240 MiB) 10ink, an
	// RTX 3070 (8,192 MiB) 8ink.
	if s, _ := f.Set("inkling-small"); SuggestPreset(s, []int{10240}) != "10ink" || SuggestPreset(s, []int{8192}) != "8ink" {
		t.Error("small Inkling presets are not picked by card size")
	}
	// Every Qwen4 set takes the shared 8-bit N-gram table as --ple and
	// the shared vision file, from one folder for all of them.
	for _, id := range []string{"qwen4-24gb", "qwen4-24gb-1m", "qwen4-24gb-swift", "qwen4-24gb-swift-std", "qwen4-12gb", "qwen4-10gb", "qwen4-8gb"} {
		set, _ := f.Set(id)
		m := SetModel(set, "/m/"+id, "/m")
		if m.PLEPath != "/m/jakeatx--Qwen4-35B-A3B-ATX-Companions-GGUF/qwen4_ple_q8_0.gguf" ||
			m.MmprojPath != "/m/jakeatx--Qwen4-35B-A3B-ATX-Companions-GGUF/mmproj-Qwen4-35B-A3B-BF16.gguf" {
			t.Errorf("%s: ple %q, mmproj %q", id, m.PLEPath, m.MmprojPath)
		}
		if args := Args(m, Instance{Port: 9000}); !slices.Contains(args, "--ple") {
			t.Errorf("%s: args %v have no --ple", id, args)
		}
		for _, side := range set.SideFiles {
			if !side.Shared {
				t.Errorf("%s: %s is not shared", id, side.Path)
			}
		}
	}
	// An A4000 (15,352 MiB) gets 16qwen4, an RTX 3060 (12,288 MiB) 12qwen4.
	if s, _ := f.Set("qwen4-12gb"); SuggestPreset(s, []int{15352}) != "16qwen4" || SuggestPreset(s, []int{12288}) != "12qwen4" {
		t.Error("Qwen4 12 GB presets are not picked by card size")
	}
	// An A4000 (15,352 MiB) gets the 16 GB preset.
	if s, _ := f.Set("qwen27b-ai3"); SuggestPreset(s, []int{15352}) != "16dense" {
		t.Error("A4000 does not get 16dense")
	}
}
