package api

import (
	"fmt"
	"slices"
	"strings"

	"github.com/tmac1973/llama-toolchest/internal/monitor"
)

// Radiance (#746) is an inference server for AMD GPUs with its own
// kernels for RDNA4 and RDNA3. Toolchest runs it in containers on whole
// GPUs while the Radiance switch is on.

// radianceRDNA4 are the GPU architectures Radiance is made for.
var radianceRDNA4 = []string{"gfx1200", "gfx1201"}

// radianceRDNA3Note is shown on hosts with RDNA3 GPUs, which Radiance
// runs with kernels upstream calls less tuned (radiance#590).
const radianceRDNA3Note = "Radiance's kernels for RDNA3 GPUs are less tuned upstream than its RDNA4 kernels (radiance#590)."

// radianceSupported reports whether this host can run Radiance, and a
// note to show next to the switch when it runs with limits. Radiance
// needs AMD GPUs: a host without GPUs, or with any GPU the monitor reads
// without a gfx architecture (NVIDIA, Apple), is not supported. Only the
// discrete GPUs count when the host has any, so an integrated GPU next
// to them adds no note.
func (s *Server) radianceSupported() (ok bool, note string) {
	return radianceSupportedOn(s.gpuReadings())
}

// radianceSupportedOn is radianceSupported for a given GPU list.
func radianceSupportedOn(gpus []monitor.GPUInfo) (ok bool, note string) {
	if len(gpus) == 0 {
		return false, ""
	}
	for _, g := range gpus {
		if !strings.HasPrefix(g.Arch, "gfx") {
			return false, ""
		}
	}
	discrete := slices.DeleteFunc(slices.Clone(gpus), func(g monitor.GPUInfo) bool { return g.IsIGPU })
	if len(discrete) > 0 {
		gpus = discrete
	}
	var rdna3 bool
	var other []string
	for _, g := range gpus {
		switch {
		case slices.Contains(radianceRDNA4, g.Arch):
		case strings.HasPrefix(g.Arch, "gfx11") && g.Arch != "gfx1151":
			rdna3 = true
		case !slices.Contains(other, g.Arch):
			other = append(other, g.Arch)
		}
	}
	switch {
	case len(other) > 0:
		return true, fmt.Sprintf("Radiance has no kernels for %s. Instances may fail to start.", strings.Join(other, ", "))
	case rdna3:
		return true, radianceRDNA3Note
	}
	return true, ""
}

// radianceGPUChoices are the GPUs an instance may use: the discrete
// GPUs, or all of them on a host with none (an APU).
func radianceGPUChoices(gpus []monitor.GPUInfo) []monitor.GPUInfo {
	discrete := slices.DeleteFunc(slices.Clone(gpus), func(g monitor.GPUInfo) bool { return g.IsIGPU })
	if len(discrete) > 0 {
		return discrete
	}
	return gpus
}

// radianceOn reports whether Radiance is switched on in Settings and
// this host can run it.
func (s *Server) radianceOn() bool {
	s.cfgMu.Lock()
	on := s.cfg != nil && s.cfg.RadianceEnabled
	s.cfgMu.Unlock()
	if !on {
		return false
	}
	ok, _ := s.radianceSupported()
	return ok
}
