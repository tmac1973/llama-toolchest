package strata

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/tmac1973/llama-toolchest/internal/monitor"
)

func TestOrderGPUs(t *testing.T) {
	for _, tc := range []struct {
		gpus []int
		main int
		want []int
	}{
		{[]int{0, 1, 2}, 1, []int{0, 2, 1}},
		{[]int{2, 0}, 0, []int{2, 0}},
		{[]int{3}, 3, []int{3}},
		{[]int{2, 0}, 5, []int{0, 2}}, // not one of them
	} {
		asked := slices.Clone(tc.gpus)
		if got := OrderGPUs(asked, tc.main); !slices.Equal(got, tc.want) || !slices.Equal(asked, tc.gpus) {
			t.Errorf("%v with %d as Main: %v, want %v; the list is now %v", tc.gpus, tc.main, got, tc.want, asked)
		}
	}
	var got []int
	for _, g := range ByMain([]monitor.GPUInfo{{Index: 0, VRAMTotalMiB: 24564}, {Index: 1, VRAMTotalMiB: 16376}, {Index: 2, VRAMTotalMiB: 24564}}) {
		got = append(got, g.Index)
	}
	if want := []int{2, 0, 1}; !slices.Equal(got, want) {
		t.Errorf("best as Main %v, want %v", got, want)
	}
}

// runConfig is the run config that the last prepare left.
func (r *prepareRig) runConfig() map[string]any {
	r.Helper()
	config, err := readConfig(filepath.Join(r.folder(), "install", "strata-qwen4.json"))
	if err != nil {
		r.Fatal(err)
	}
	return config
}

// The second and the third GPU of a machine, each one as the Main card.
func TestPrepareAndServeOnTwoGPUs(t *testing.T) {
	radeon2 := monitor.GPUInfo{Index: 2, Arch: "gfx1201", UniqueID: "2222"}
	rtx2 := monitor.GPUInfo{Index: 2, Arch: "sm_89", Driver: "580.95.05"}
	for name, tc := range map[string]struct {
		gpus []monitor.GPUInfo // the last one is the Main card
		// option is what setup gets, config is "gpu" in the run config, and
		// visible or devices is what the server's container gets. Setup gets the
		// same devices.
		option, config, visible string
		devices                 []string
	}{
		"Radeon, 1 is Main": {gpus: []monitor.GPUInfo{radeon2, radeon1}, option: "2,1", config: "[1,0]", visible: "GPU-076bfd618766e98c,GPU-2222"},
		"Radeon, 2 is Main": {gpus: []monitor.GPUInfo{radeon1, radeon2}, option: "1,2", config: "[0,1]", visible: "GPU-076bfd618766e98c,GPU-2222"},
		"NVIDIA, 1 is Main": {gpus: []monitor.GPUInfo{rtx2, rtx1}, option: "1,0", config: "[1,0]", devices: []string{"nvidia.com/gpu=1", "nvidia.com/gpu=2"}},
		"NVIDIA, 2 is Main": {gpus: []monitor.GPUInfo{rtx1, rtx2}, option: "0,1", config: "[0,1]", devices: []string{"nvidia.com/gpu=1", "nvidia.com/gpu=2"}},
	} {
		t.Run(name, func(t *testing.T) {
			r := newPrepareRig(t)
			r.inst.GPUs, r.inst.Model.Parallel, r.inst.Port = []int{tc.gpus[0].Index, tc.gpus[1].Index}, 1, 8095
			r.opts.GPUs = tc.gpus
			r.inst.Model.Prepared = r.mustPrepare()
			setup := r.specs[0]
			if got := option(setup.Cmd, "--gpus"); got != tc.option || slices.Contains(setup.Cmd, "--gpu") {
				t.Errorf("setup got --gpus %q, want %q: %q", got, tc.option, setup.Cmd)
			}
			if !slices.Equal(setup.CDIDevices, tc.devices) {
				t.Errorf("setup got the devices %q, want %q", setup.CDIDevices, tc.devices)
			}
			config := r.runConfig()
			if got, _ := json.Marshal(config["gpu"]); string(got) != tc.config || config["gpu_order"] != "as_given" {
				t.Errorf("run config %s in the order %v, want %s", got, config["gpu_order"], tc.config)
			}
			if err := Commit(r.place.DataDir, "main"); err != nil {
				t.Fatal(err)
			}
			spec, err := Spec(r.inst, r.place, tc.gpus)
			if err != nil {
				t.Fatal(err)
			}
			visible := ""
			for _, e := range spec.Env {
				if v, ok := strings.CutPrefix(e, "ROCR_VISIBLE_DEVICES="); ok {
					visible = v
				}
			}
			if visible != tc.visible || !slices.Equal(spec.CDIDevices, tc.devices) || option(spec.Cmd, "--parallel") != "1" {
				t.Errorf("the server gets %q and %q: %q", visible, spec.CDIDevices, spec.Cmd)
			}
		})
	}
}

// Strata's setup goes on with fewer GPUs when it cannot split the model.
func TestPrepareOnFewerGPUs(t *testing.T) {
	r := newPrepareRig(t)
	r.inst.GPUs, r.inst.Model.Parallel = []int{0, 1}, 1
	r.opts.GPUs = []monitor.GPUInfo{{Index: 0, Arch: "gfx1201"}, radeon1}
	r.maxGPUs = 1
	if _, err := r.prepare(); err == nil || err.Error() != "Strata runs this model on one GPU only. Choose one GPU." {
		t.Errorf("one of two: %v", err)
	}
	r.clean()
	r.inst.GPUs = []int{0, 1, 2}
	r.opts.GPUs = append(r.opts.GPUs, monitor.GPUInfo{Index: 2, Arch: "gfx1201"})
	if _, err := r.prepare(); err == nil || err.Error() != "Strata does not run this model on 3 GPUs. Choose one GPU, or try two." {
		t.Errorf("one of three: %v", err)
	}
	r.maxGPUs = 2
	if _, err := r.prepare(); err == nil || err.Error() != "Strata runs this model on 2 GPUs at most. Choose 2 GPUs." {
		t.Errorf("two of three: %v", err)
	}
	r.clean()
	r.maxGPUs = 0
	r.mustPrepare()
	if got, _ := json.Marshal(r.runConfig()["gpu"]); string(got) != "[0,1,2]" {
		t.Errorf("three of three: %s", got)
	}
}

func TestSetConfigGPUs(t *testing.T) {
	gpus := []monitor.GPUInfo{{Index: 4, Arch: "gfx1201"}, radeon1}
	config := func(text string) map[string]any {
		t.Helper()
		file := filepath.Join(t.TempDir(), "strata-x.json")
		if err := os.WriteFile(file, []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
		c, err := readConfig(file)
		if err != nil {
			t.Fatal(err)
		}
		return c
	}
	// Some models have the Main card first in the config, whatever the
	// option says. Strata's order stays.
	c := config(`{"gpu": [1, 4], "args": ["--peer-device", "1"]}`)
	if err := setConfigGPUs(c, gpus); err != nil || !reflect.DeepEqual(c["gpu"], []int{0, 1}) {
		t.Errorf("Strata's order: %v, %v", c, err)
	}
	for text, want := range map[string]string{
		`{"gpu": 4}`:           "one GPU only",
		`{}`:                   "one GPU only",
		`{"gpu": [4]}`:         "one GPU only",
		`{"gpu": [4, 0]}`:      "has the GPU 0, which the instance does not have",
		`{"gpu": ["a", "b"]}`:  "has the GPU a,",
		`{"gpu": [4, 1, "x"]}`: "has the GPU x,",
	} {
		if err := setConfigGPUs(config(text), gpus); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: %v, want %q", text, err, want)
		}
	}
	// One GPU: whatever Strata wrote, the container has only number 0.
	for _, text := range []string{`{"gpu": 1}`, `{}`} {
		c := config(text)
		if err := setConfigGPUs(c, []monitor.GPUInfo{radeon1}); err != nil || c["gpu"] != 0 || c["gpu_order"] != nil {
			t.Errorf("one GPU: %v, %v", c, err)
		}
	}
}

func TestGPUOption(t *testing.T) {
	two := []monitor.GPUInfo{{Index: 3, Arch: "sm_86"}, rtx1} // 1 is the Main card
	for family, want := range map[string]string{"glimmer": "--gpus 1,0", "qwen36": "--gpus 0,1", "ornith": "--gpus 0,1"} {
		if got := strings.Join(gpuOption(family, two), " "); got != want {
			t.Errorf("%s: %s, want %s", family, got, want)
		}
	}
	if got := strings.Join(gpuOption("qwen36", []monitor.GPUInfo{radeon1}), " "); got != "--gpu 1" {
		t.Errorf("one GPU: %s", got)
	}
}

// An instance that was stored before there were several GPUs has the same
// hash, so it needs no new preparation. Another Main card needs one.
func TestSettingsHashOfGPUs(t *testing.T) {
	const before = "520f6f9a31b7c8bad3610badf24b171d3c7aeddcb83b36c4934a5cd90717a75a"
	old := testInstance()
	old.Image = "strata:1"
	if got := settingsHash(old); got != before {
		t.Errorf("the hash of a stored instance is now %s, and was %s", got, before)
	}
	a, b := testInstance(), testInstance()
	a.GPUs, b.GPUs = []int{0, 1}, []int{1, 0}
	if !NeedsPrepare(a, b) || !NeedsPrepare(testInstance(), a) || NeedsPrepare(a, a) {
		t.Error("a change of the GPUs or of the Main card needs a new preparation, and nothing else does")
	}
}
