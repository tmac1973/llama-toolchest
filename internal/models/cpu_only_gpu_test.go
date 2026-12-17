package models

import (
	"strings"
	"testing"
)

// ptq1Model is a model with PTQ1_0 weights, which llama.cpp runs only on
// the CPU.
func ptq1Model() *Model {
	return &Model{ID: "m", ModelID: "prism-ml/Ternary-Bonsai-2-9B-gguf", Filename: "m.gguf",
		FilePath: "/models/m.gguf", SizeBytes: 2 << 30, NoGPUKernelBytes: 1900 << 20, NLayers: 33}
}

// A PTQ1_0 model on several GPUs runs on the first of them with split
// mode none: on three, llama.cpp reserved 15 GiB of compute buffers.
func TestCPUOnlyModelRunsOnOneGPU(t *testing.T) {
	room := []int{15000, 15000, 15000}
	cases := []struct {
		name, assign, split string
		wantSplit           string
		wantMain            int
		wantFlags           []string
	}{
		{"all GPUs", "", "", "1,0,0", 0, []string{"--tensor-split 1,0,0", "--split-mode none"}},
		{"GPUs 1 and 2", "1,2", "0,1,1", "0,1,0", 1, []string{"--device CUDA1", "--split-mode none"}},
	}
	for _, c := range cases {
		cfg := &ModelConfig{GPULayers: 999, GPUAssign: c.assign, TensorSplit: c.split, SplitMode: "layer"}
		out := MoESplitConfig(cfg, ptq1Model(), room)
		if out == cfg {
			t.Fatalf("%s: config not changed", c.name)
		}
		if out.TensorSplit != c.wantSplit || out.SplitMode != "none" || out.MainGPU != c.wantMain {
			t.Errorf("%s: split %q mode %q main %d", c.name, out.TensorSplit, out.SplitMode, out.MainGPU)
		}
		flags := out.EffectiveFlagsFor(KindChat, Target{Backend: "cuda"})
		for _, f := range c.wantFlags {
			if !strings.Contains(flags, f) {
				t.Errorf("%s: flags %q lack %q", c.name, flags, f)
			}
		}
		if cfg.SplitMode != "layer" || cfg.TensorSplit != c.split {
			t.Errorf("%s: saved config changed", c.name)
		}
	}
}

// Nothing changes on one GPU, with no layers on the GPU, or for a model
// that the GPU runs.
func TestCPUOnlyOneGPULeavesOthers(t *testing.T) {
	cfg := &ModelConfig{GPULayers: 999}
	if out := MoESplitConfig(cfg, ptq1Model(), []int{15000}); out != cfg {
		t.Error("one GPU: config changed")
	}
	cpu := &ModelConfig{GPULayers: 0}
	if out := MoESplitConfig(cpu, ptq1Model(), []int{15000, 15000}); out != cpu {
		t.Error("no GPU layers: config changed")
	}
	q2 := ptq1Model()
	q2.NoGPUKernelBytes = 0
	if out := MoESplitConfig(cfg, q2, []int{15000, 15000}); out != cfg {
		t.Error("model without PTQ1_0 weights: config changed")
	}
	one := &ModelConfig{GPULayers: 999, GPUAssign: "2", TensorSplit: "0,0,1"}
	if out := MoESplitConfig(one, ptq1Model(), []int{15000, 15000, 15000}); out != one {
		t.Error("one assigned GPU: config changed")
	}
}

// The preset carries the one-GPU placement.
func TestCPUOnlyOneGPUPreset(t *testing.T) {
	m := ptq1Model()
	ini := GeneratePresetINI("/models", []*Model{m}, map[string]*ModelConfig{"m": {Enabled: true, GPULayers: 999}},
		Target{Backend: "cuda", GPUMiB: []int{15000, 15000, 15000}})
	if !strings.Contains(ini, "split-mode = none") {
		t.Errorf("preset lacks split-mode none:\n%s", ini)
	}
}
