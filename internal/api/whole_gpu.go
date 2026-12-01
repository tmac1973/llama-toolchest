package api

import "github.com/tmac1973/llama-toolchest/internal/models"

// Fork and Radiance instances hold each of their GPUs whole. These
// helpers give both the same reservation and the same GPU map entry.

// wholeGPUName is how a whole-GPU instance is named in reservations and
// on the GPU map: "main (Radiance, whole GPU)".
func wholeGPUName(id, kind string) string {
	return id + " (" + kind + ", whole GPU)"
}

// reserveWholeGPU adds an instance that holds gpu whole to the per-GPU
// reservations: it reserves all of the GPU's memory, or what it uses
// when that is more.
func (s *Server) reserveWholeGPU(out map[int]*genVRAM, gpu, using int, name string) {
	v := out[gpu]
	if v == nil {
		v = &genVRAM{}
		out[gpu] = v
	}
	v.Using += using
	v.Reserved += max(s.gpuTotalMiB(gpu), using)
	v.Names = append(v.Names, name)
}

// wholeGPUAllocation is the GPU map entry of an instance that holds gpus
// whole, striped as reserved. GPUs of unknown size are left out; ok is
// false when none is left.
func (s *Server) wholeGPUAllocation(modelID, name string, gpus []int, color int) (a models.GPUAllocation, ok bool) {
	a = models.GPUAllocation{
		ModelID: modelID, ModelName: name,
		Color: models.AllocationColor(color), Reserved: true,
		GPULoadGB: map[int]float64{},
	}
	for _, g := range gpus {
		gb := float64(s.gpuTotalMiB(g)) / 1024
		if gb == 0 {
			continue
		}
		a.GPUs = append(a.GPUs, g)
		a.GPULoadGB[g] = gb
		a.TotalGB += gb
	}
	if len(a.GPUs) == 0 {
		return a, false
	}
	a.PerGPUGB = a.TotalGB / float64(len(a.GPUs))
	return a, true
}
