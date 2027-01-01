package radiance

import (
	"os"
	"path/filepath"
	"testing"
)

// Instances without kernels or gpu-memory-mib in their YAML keep the config
// file they had before those keys had a meaning to toolchest: other bytes
// would reload or restart each running instance after an update. The files
// in testdata/config are the output of the version before that.
func TestWriteConfigGolden(t *testing.T) {
	glm, ok := FindCurated("glm-5.3-flash")
	if !ok {
		t.Fatal("no glm-5.3-flash")
	}
	for name, inst := range map[string]Instance{
		"plain": inkling(),
		"instance-yaml": {ID: "rad01", GPUs: []int{2, 3}, Image: "x", Env: []string{"RADIANCE_KERNELS=libr4d"},
			ExtraYAML: "memory:\n  gpu-headroom-mib: 300\n  host-mib: 49152\nscheduler:\n  swap-hold: 60s\n" +
				"plugin-options:\n  ds41: {tail-min: 512}\ndefaults:\n  ttl: 15m\n",
			Models: []ModelEntry{
				{Name: "big", File: "a/big.rad", TP: 2, MaxModelLen: 200000, ExtraYAML: "priority: 10\n"},
				{Name: "small", File: "b/small.rad", TP: 1},
			}},
		"curated-kernels": {ID: "glm", GPUs: []int{0, 1, 2, 3}, Image: "x", Models: []ModelEntry{glm.Entry}},
	} {
		got, err := WriteConfig(inst, "0.0.0.0", 8000, "/data/models")
		if err != nil {
			t.Fatal(err)
		}
		file := filepath.Join("testdata", "config", name+".yaml")
		want, err := os.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		if string(got) != string(want) {
			t.Errorf("%s: config\n%s\nwant\n%s", name, got, want)
		}
	}
}
