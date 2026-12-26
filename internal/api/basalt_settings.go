package api

import (
	"slices"

	"github.com/tmac1973/llama-toolchest/internal/monitor"
)

// Basalt (#1010) is an inference server for NVIDIA Blackwell GPUs with
// its own model format. Toolchest runs it in containers, each on one GPU,
// while the Basalt switch is on.

// basaltArch is the GPU architecture Basalt is made for: Blackwell, as in
// the RTX 50 series.
const basaltArch = "sm_120"

// basaltNoGPUNote is shown when the switch is on and no GPU can run
// Basalt, such as with a config file from another machine.
const basaltNoGPUNote = "This machine has no NVIDIA Blackwell GPU that llama-toolchest can see, so Basalt does not run here. You can turn it off."

// basaltEngineNeeded says that no engine socket answered at startup.
const basaltEngineNeeded = "Basalt runs in a container, and no container engine answered. On a host install, start Docker or Podman, then restart llama-toolchest. On a container install, run setup.sh again and allow llama-toolchest to start containers (--radiance-socket)."

// basaltSupported reports whether this host can run Basalt.
func (s *Server) basaltSupported() bool { return basaltSupportedOn(s.gpuReadings()) }

// basaltSupportedOn is basaltSupported for a given GPU list: one Blackwell
// GPU is enough, because an instance uses one GPU. Other GPUs next to it
// do not matter.
func basaltSupportedOn(gpus []monitor.GPUInfo) bool {
	return slices.ContainsFunc(gpus, func(g monitor.GPUInfo) bool { return g.Arch == basaltArch })
}

// basaltOn reports whether Basalt is switched on in Settings and this host
// can run it.
func (s *Server) basaltOn() bool {
	s.cfgMu.Lock()
	on := s.cfg != nil && s.cfg.BasaltEnabled
	s.cfgMu.Unlock()
	return on && s.basaltSupported()
}

// basaltCard is the Basalt card on the Settings page. It shows on a host
// that can run Basalt, and also where the switch is on without such a GPU:
// the switch changes who decides what to unload, so the user must be able
// to turn it off.
type basaltCard struct {
	Show, Enabled bool
	// Note is what keeps Basalt from running here, or "".
	Note string
}

// basaltCardInfo is the Settings card for the switch's saved state.
func (s *Server) basaltCardInfo(enabled bool) basaltCard {
	supported := s.basaltSupported()
	c := basaltCard{Show: supported || enabled, Enabled: enabled}
	switch {
	case !supported:
		c.Note = basaltNoGPUNote
	case s.engine == nil:
		c.Note = basaltEngineNeeded
	}
	return c
}
