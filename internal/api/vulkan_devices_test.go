package api

import (
	"bytes"
	"errors"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/tmac1973/llama-toolchest/internal/builder"
	"github.com/tmac1973/llama-toolchest/internal/monitor"
	"github.com/tmac1973/llama-toolchest/internal/testutil"
)

// twoRadeons is asmodean's monitor: two equal cards, while Vulkan has an
// Intel card first.
type twoRadeons struct{}

func (twoRadeons) Name() string { return "rocm" }
func (twoRadeons) Collect() ([]monitor.GPUInfo, error) {
	return []monitor.GPUInfo{
		{Index: 0, Name: "AMD Radeon AI PRO R9700", PCIAddress: "0000:15:00.0"},
		{Index: 1, Name: "AMD Radeon AI PRO R9700", PCIAddress: "0000:03:00.0"},
	}, nil
}

func asmodeanVulkan([]string) ([]monitor.VulkanDevice, error) {
	return []monitor.VulkanDevice{
		{Index: 0, Name: "Intel(R) Arc(tm) A310 Graphics (DG2)", PCIAddress: "0000:0a:00.0"},
		{Index: 1, Name: "AMD Radeon AI PRO R9700 (RADV GFX1201)", PCIAddress: "0000:03:00.0"},
		{Index: 2, Name: "AMD Radeon AI PRO R9700 (RADV GFX1201)", PCIAddress: "0000:15:00.0"},
	}, nil
}

// useTwoRadeons gives s that machine. The variable must not be set around
// the tests, where it would win.
func useTwoRadeons(t *testing.T, s *Server) {
	t.Helper()
	t.Setenv(monitor.VulkanDevicesEnv, "")
	os.Unsetenv(monitor.VulkanDevicesEnv)
	s.monitor = monitor.NewWithBackend(time.Hour, twoRadeons{})
	s.monitor.Start()
	t.Cleanup(s.monitor.Stop)
	s.testVulkanDevices = asmodeanVulkan
}

func TestVulkanDevicesEnv(t *testing.T) {
	s := newTestServer(t)
	useTwoRadeons(t, s)
	var log bytes.Buffer
	old := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&log, nil)))
	defer slog.SetDefault(old)

	if got := s.vulkanDevicesEnv("vulkan", nil); got != "GGML_VK_VISIBLE_DEVICES=2,1" {
		t.Errorf("vulkan: %q, want the two Radeons in toolchest's order", got)
	}
	for _, backend := range []string{"rocm", "cuda", "cpu", ""} {
		if got := s.vulkanDevicesEnv(backend, nil); got != "" {
			t.Errorf("%q: %q, want nothing", backend, got)
		}
	}
	if got := s.vulkanDevicesEnv("vulkan", []string{"GGML_VK_VISIBLE_DEVICES=0,1,2"}); got != "" {
		t.Errorf("set in Settings: %q, want nothing", got)
	}
	if log.Len() > 0 {
		t.Errorf("unexpected log: %s", log.String())
	}

	// Vulkan's list follows variables from Settings.
	s.testVulkanDevices = func(env []string) ([]monitor.VulkanDevice, error) {
		if !slices.Contains(env, "DRI_PRIME=1") {
			t.Error("vulkaninfo ran without the router's environment")
		}
		return asmodeanVulkan(env)
	}
	s.vulkanDevicesEnv("vulkan", []string{"DRI_PRIME=1"})

	// No mapping: llama.cpp keeps its own list, and the log says so.
	s.testVulkanDevices = func([]string) ([]monitor.VulkanDevice, error) { return nil, errors.New("vulkaninfo: not found") }
	if got := s.vulkanDevicesEnv("vulkan", nil); got != "" {
		t.Errorf("no vulkaninfo: %q, want nothing", got)
	}
	if !strings.Contains(log.String(), "level=WARN") || !strings.Contains(log.String(), "vulkaninfo: not found") {
		t.Errorf("no warning in %q", log.String())
	}

	s.testVulkanDevices = asmodeanVulkan
	t.Setenv("GGML_VK_VISIBLE_DEVICES", "0")
	if got := s.vulkanDevicesEnv("vulkan", nil); got != "" {
		t.Errorf("set around toolchest: %q, want nothing", got)
	}

	// A machine whose GPUs the monitor cannot list, such as one with only
	// Intel cards, keeps llama.cpp's own list, with no warning.
	log.Reset()
	os.Unsetenv("GGML_VK_VISIBLE_DEVICES")
	s.monitor = monitor.New(time.Hour)
	if got := s.vulkanDevicesEnv("vulkan", nil); got != "" || log.Len() > 0 {
		t.Errorf("no GPUs: %q, log %q; want nothing", got, log.String())
	}
}

// The router process itself gets the variable, and a value in Settings
// replaces toolchest's.
func TestRouterGetsVulkanDevices(t *testing.T) {
	s, proc := evalStopServer(t)
	useTwoRadeons(t, s)
	dir := t.TempDir()
	envFile := filepath.Join(dir, "env.txt")
	script := "#!/bin/sh\nenv > '" + envFile + ".new'\nmv '" + envFile + ".new' '" + envFile + "'\n" +
		"while kill -0 $PPID 2>/dev/null; do sleep 1; done\n"
	if err := os.WriteFile(filepath.Join(dir, "llama-server"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	build := testBuild("b1", dir)
	build.Profile = "vulkan"
	s.builder = testBuilder(t, build)

	start := func() []string {
		t.Helper()
		os.Remove(envFile)
		if err := s.startRouterWith(routerOptions{}); err != nil {
			t.Fatal(err)
		}
		var raw []byte
		testutil.Eventually(t, func() bool {
			var err error
			raw, err = os.ReadFile(envFile)
			return err == nil
		}, "the router wrote no environment")
		if err := proc.Stop(); err != nil {
			t.Fatal(err)
		}
		return strings.Split(string(raw), "\n")
	}
	if env := start(); !slices.Contains(env, "GGML_VK_VISIBLE_DEVICES=2,1") {
		t.Errorf("the router has %q, want 2,1", vulkanDevicesSet(env))
	}
	s.cfg.RuntimeEnvExtra = "GGML_VK_VISIBLE_DEVICES=2,1,0"
	if env := start(); !slices.Contains(env, "GGML_VK_VISIBLE_DEVICES=2,1,0") {
		t.Errorf("the router has %q, want the value from Settings", vulkanDevicesSet(env))
	}
}

// Evaluations use the same --device names as the router, so they get the
// same list, also when it is the one from Settings.
func TestEvalEnv(t *testing.T) {
	s := newTestServer(t)
	useTwoRadeons(t, s)
	vulkan, rocm := testBuild("vk", t.TempDir()), testBuild("rocm", t.TempDir())
	vulkan.Profile, rocm.Profile = "vulkan", "rocm"
	s.builder = testBuilder(t, []builder.BuildResult{vulkan, rocm}...)
	env := newJobEnv(s)

	if got := env.EvalEnv("vk"); !slices.Equal(got, []string{"GGML_VK_VISIBLE_DEVICES=2,1"}) {
		t.Errorf("vulkan: %q", got)
	}
	s.cfg.RuntimeEnvExtra = "GGML_VK_VISIBLE_DEVICES=1,2"
	if got := env.EvalEnv("vk"); !slices.Equal(got, []string{"GGML_VK_VISIBLE_DEVICES=1,2"}) {
		t.Errorf("vulkan with a value in Settings: %q", got)
	}
	for _, id := range []string{"rocm", "gone"} {
		if got := env.EvalEnv(id); len(got) != 0 {
			t.Errorf("%s: %q, want nothing", id, got)
		}
	}
}
