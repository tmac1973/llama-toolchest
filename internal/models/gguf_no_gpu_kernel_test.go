package models

import (
	"path/filepath"
	"testing"

	"github.com/tmac1973/llama-toolchest/internal/testutil/gguftest"
)

// The scan sums the tensors of a type no GPU backend runs (PTQ1_0), by
// the gaps between offsets like every other size.
func TestScanNoGPUKernelBytes(t *testing.T) {
	var b gguftest.Builder
	b.String("general.architecture", "qwen35")
	b.Tensor("token_embd.weight", []uint64{8, 16}, gguftest.F32, 0)
	b.Tensor("blk.0.attn_q.weight", []uint64{128, 16}, ggmlTypePTQ1_0, 1024)
	b.Tensor("blk.0.attn_norm.weight", []uint64{16}, gguftest.F32, 3072)
	b.Tensor("blk.0.ffn_up.weight", []uint64{128, 16}, ggmlTypePTQ1_0, 4096)
	b.Data(8192)
	path := b.WriteFile(t, filepath.Join(t.TempDir(), "model-PTQ1_0.gguf"))

	meta, err := ParseGGUFMeta(path)
	if err != nil {
		t.Fatal(err)
	}
	if meta.NoGPUKernelBytes != 2048+4096 {
		t.Errorf("NoGPUKernelBytes = %d, want %d", meta.NoGPUKernelBytes, 2048+4096)
	}
	m := &Model{}
	meta.ApplyTo(m)
	if !m.RunsOnCPUOnly() {
		t.Error("after ApplyTo the model is not flagged CPU only")
	}
}

// PTQ1_0 weights stay in system memory with every layer on the GPU. The
// file's other weights keep their place, and a layer already left on the
// CPU is not counted twice.
func TestCPUWeightBytesNoGPUKernel(t *testing.T) {
	m := &Model{NLayers: 10, SizeBytes: 1000, NoGPUKernelBytes: 800}
	if got := CPUWeightBytes(m, &ModelConfig{GPULayers: 999}); got != 800 {
		t.Errorf("all layers on the GPU: %d bytes on the CPU, want 800", got)
	}
	// Half the layers on the CPU take 500 bytes; of the 500 left, 80% are
	// PTQ1_0.
	if got := CPUWeightBytes(m, &ModelConfig{GPULayers: 5}); got != 900 {
		t.Errorf("5 of 10 layers: %d bytes on the CPU, want 900", got)
	}
	m.NoGPUKernelBytes = 0
	if got := CPUWeightBytes(m, &ModelConfig{GPULayers: 999}); got != 0 {
		t.Errorf("without PTQ1_0: %d bytes on the CPU, want 0", got)
	}
}
