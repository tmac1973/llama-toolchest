package api

import (
	"log/slog"
	"os"
	"slices"
	"strings"

	"github.com/tmac1973/llama-toolchest/internal/monitor"
)

// vulkanDevicesEnv returns the KEY=VALUE pair that makes the Vulkan<N> of a
// llama.cpp process toolchest's GPU N, or "" when none is needed.
//
// llama.cpp numbers Vulkan's devices in Vulkan's order, and its list has
// cards that the monitor does not show, such as another vendor's. Without
// this, a model on GPU 0 could load on such a card, and one on all GPUs
// also used it, outside every memory plan. So the process sees the
// monitor's GPUs only, in the monitor's order.
//
// extraEnv is what else the process gets. A value that the user set, in it
// or around toolchest, stays. When a GPU cannot be found in Vulkan's list,
// llama.cpp keeps its own list, with a warning in the log.
func (s *Server) vulkanDevicesEnv(backend string, extraEnv []string) string {
	if backend != "vulkan" || s.monitor == nil {
		return ""
	}
	if _, ok := os.LookupEnv(monitor.VulkanDevicesEnv); ok || vulkanDevicesSet(extraEnv) != "" {
		return ""
	}
	gpus := s.monitor.Current().GPU
	if len(gpus) == 0 {
		return ""
	}
	list := monitor.VulkanDevices
	if s.testVulkanDevices != nil {
		list = s.testVulkanDevices
	}
	// The last value of a name counts, so a variable around toolchest
	// wins over extraEnv, as it does in process.BuildEnv.
	devices, err := list(append(slices.Clone(extraEnv), os.Environ()...))
	var value string
	if err == nil {
		value, err = monitor.VulkanSelection(devices, gpus)
	}
	if err != nil {
		slog.Warn("cannot give llama.cpp toolchest's GPUs in toolchest's order; a model can load on another GPU than the chosen one",
			"error", err)
		return ""
	}
	if value == "" {
		return ""
	}
	return monitor.VulkanDevicesEnv + "=" + value
}

// vulkanDevicesSet returns the pair in env that chooses the Vulkan devices,
// or "".
func vulkanDevicesSet(env []string) string {
	for _, kv := range env {
		if strings.HasPrefix(kv, monitor.VulkanDevicesEnv+"=") {
			return kv
		}
	}
	return ""
}

// EvalEnv implements the JobEnv method. An evaluation does not get the
// runtime environment of Settings, but its --device flags count in the same
// list as the router's, so a Vulkan device list set there applies here too.
func (e *jobEnv) EvalEnv(buildID string) []string {
	backend := e.buildBackend(buildID)
	if backend != "vulkan" {
		return nil
	}
	e.s.cfgMu.Lock()
	kv := vulkanDevicesSet(e.s.cfg.RuntimeEnvPairs())
	e.s.cfgMu.Unlock()
	if kv == "" {
		kv = e.s.vulkanDevicesEnv(backend, nil)
	}
	if kv == "" {
		return nil
	}
	return []string{kv}
}
