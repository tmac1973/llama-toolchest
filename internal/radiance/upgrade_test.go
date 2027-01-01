package radiance

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/tmac1973/llama-toolchest/internal/process"
)

// loadStoreFile loads a store with text as its file.
func loadStoreFile(t *testing.T, text string) (s *Store, dir string) {
	t.Helper()
	dir = t.TempDir()
	if err := os.MkdirAll(filepath.Dir(StorePath(dir)), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(StorePath(dir), []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
	return Load(dir), dir
}

func readUpgrade(t *testing.T, name string) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("testdata", "upgrade", name))
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func mustConfig(t *testing.T, inst Instance) string {
	t.Helper()
	got, err := WriteConfig(inst, "0.0.0.0", 8000, "/data/models")
	if err != nil {
		t.Fatal(err)
	}
	return string(got)
}

// The files in testdata/upgrade are a version 1 store and the config files
// that the last version with the curated list wrote for it. The upgraded
// instances have the same ones, byte for byte.
func TestUpgradeKeepsConfigs(t *testing.T) {
	s, dir := loadStoreFile(t, readUpgrade(t, "radiance-v1.json"))
	if why := s.ReadOnlyReason(); why != "" {
		t.Fatal(why)
	}
	const settings = "scheduler:\n  load-timeout: 1800s\nserver:\n  kernels: glm,libr4d,libavx,libref\n"
	wantYAML := map[string]string{
		"from-list": settings,
		"by-hand":   settings,
		"own-timeout": "# the disk is slow\nscheduler:\n  load-timeout: 3600s # an hour\nmemory: {host-mib: 90000}\n" +
			"server:\n  kernels: glm,libr4d,libavx,libref\n",
		"kernels-env": settings,
		"no-glm":      "memory:\n  gpu-headroom-mib: 300",
	}
	insts := s.Instances()
	if len(insts) != len(wantYAML) {
		t.Fatalf("%d instances, want %d", len(insts), len(wantYAML))
	}
	for _, inst := range insts {
		if got, want := mustConfig(t, inst), readUpgrade(t, inst.ID+".yaml"); got != want {
			t.Errorf("%s: config\n%s\nwant\n%s", inst.ID, got, want)
		}
		if inst.ExtraYAML != wantYAML[inst.ID] {
			t.Errorf("%s: instance YAML\n%s\nwant\n%s", inst.ID, inst.ExtraYAML, wantYAML[inst.ID])
		}
		if err := Validate(inst); err != nil {
			t.Errorf("%s: %v", inst.ID, err)
		}
	}

	// The first change writes version 2, without the old key. What the user
	// then removes does not come back.
	edited := insts[0]
	edited.ExtraYAML = ""
	if _, err := s.Update(edited); err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(StorePath(dir))
	if err != nil || !bytes.Contains(raw, []byte(`"schema_version": 2`)) || bytes.Contains(raw, []byte("starter")) {
		t.Errorf("saved file: %v\n%s", err, raw)
	}
	for i, inst := range Load(dir).Instances() {
		want := insts[i].ExtraYAML
		if i == 0 {
			want = ""
		}
		if inst.ExtraYAML != want {
			t.Errorf("%s: loaded again, instance YAML\n%s\nwant\n%s", inst.ID, inst.ExtraYAML, want)
		}
	}
}

func TestUpgradeOtherFiles(t *testing.T) {
	glm := func(yaml string) string {
		return `{"schema_version": 1, "instances": [{"id": "a", "gpus": [0], "image": "x", "api_key": "k", "extra_yaml": "` + yaml + `",
			"models": [{"name": "m", "file": "other.rad", "tp": 1, "starter": "glm-5.3-flash"}]}]}`
	}
	for name, tc := range map[string]struct {
		file, readOnly string
		yaml           string
		instances      int
	}{
		"no instances":   {file: `{"schema_version": 1, "instances": []}`},
		"another file":   {file: glm(""), yaml: curatedGLMYAML, instances: 1},
		"broken YAML":    {file: glm("memory: ["), yaml: "memory: [", instances: 1},
		"not a mapping":  {file: glm("- a"), yaml: "- a", instances: 1},
		"a newer file":   {file: `{"schema_version": 3, "instances": []}`, readOnly: "(schema 3; this version reads up to 2)"},
		"no version":     {file: `{"instances": []}`, readOnly: "unknown schema version 0"},
		"current format": {file: strings.Replace(glm(""), `"schema_version": 1`, `"schema_version": 2`, 1), instances: 1},
	} {
		t.Run(name, func(t *testing.T) {
			s, _ := loadStoreFile(t, tc.file)
			if why := s.ReadOnlyReason(); (why == "") != (tc.readOnly == "") || !strings.Contains(why, tc.readOnly) {
				t.Errorf("read-only reason %q, want %q", why, tc.readOnly)
			}
			insts := s.Instances()
			if len(insts) != tc.instances {
				t.Fatalf("%d instances, want %d", len(insts), tc.instances)
			}
			if len(insts) > 0 && insts[0].ExtraYAML != tc.yaml {
				t.Errorf("instance YAML %q, want %q", insts[0].ExtraYAML, tc.yaml)
			}
		})
	}
}

// A container that runs with the config file of the version before keeps
// running: toolchest takes it back, and does not stop it.
func TestUpgradeAdopts(t *testing.T) {
	s, _ := loadStoreFile(t, readUpgrade(t, "radiance-v1.json"))
	inst, err := s.Instance("from-list")
	if err != nil {
		t.Fatal(err)
	}
	inst.GPUs, inst.Models[0].TP = []int{0}, 1 // the rig has two GPUs

	r := newRig(t)
	r.up.Store(true)
	old := strings.NewReplacer("/data/models", r.p.ModelsDir, "  - 1\n  - 2\n  - 3\n", "", "tp: 4", "tp: 1").Replace(readUpgrade(t, "from-list.yaml"))
	r.start(inst)
	r.waitState(inst.ID, process.StateRunning)
	if got, err := os.ReadFile(ConfigPath(r.p.DataDir, inst.ID)); err != nil || string(got) != old {
		t.Fatalf("%v, config\n%s\nwant the old version's\n%s", err, got, old)
	}
	m2 := NewManager(r.eng)
	m2.baseURL, m2.pollInterval = r.m.baseURL, r.m.pollInterval
	creates := r.eng.Called("create ")
	if err := m2.Adopt(context.Background(), []Instance{inst}, r.p, r.gpus); err != nil {
		t.Fatal(err)
	}
	r.m = m2
	r.waitState(inst.ID, process.StateRunning)
	if r.eng.Called("create ") != creates || r.eng.Called("remove ") != 0 || r.eng.Called("stop ") != 0 {
		t.Errorf("not adopted: %v", r.eng.Calls)
	}
}
