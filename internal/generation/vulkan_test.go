package generation

import (
	"bytes"
	"errors"
	"log/slog"
	"strings"
	"testing"

	"github.com/tmac1973/llama-toolchest/internal/builder"
	"github.com/tmac1973/llama-toolchest/internal/monitor"
)

// fakeVulkan is a machine's Vulkan device list, in Vulkan's order. With
// mesa it obeys DRI_PRIME=pci-…! the way Mesa's device-select layer does.
type fakeVulkan struct {
	devices []monitor.VulkanDevice
	err     error
	mesa    bool
	calls   int
}

func (f *fakeVulkan) list(env []string) ([]monitor.VulkanDevice, error) {
	f.calls++
	if f.err != nil {
		return nil, f.err
	}
	if prime, _ := envValue(env, "DRI_PRIME"); f.mesa && prime != "" {
		for _, d := range f.devices {
			if prime == driPrime(d.PCIAddress) {
				d.Index = 0
				return []monitor.VulkanDevice{d}, nil
			}
		}
	}
	return f.devices, nil
}

var (
	r9700A   = monitor.GPUInfo{Index: 0, Name: "AMD Radeon AI PRO R9700", PCIAddress: "0000:15:00.0"}
	r9700B   = monitor.GPUInfo{Index: 1, Name: "AMD Radeon AI PRO R9700", PCIAddress: "0000:03:00.0"}
	llvmpipe = monitor.VulkanDevice{Name: "llvmpipe (LLVM 21.1.8, 256 bits)", CPU: true}
	arcA310  = monitor.VulkanDevice{Name: "Intel(R) Arc(tm) A310 Graphics (DG2)", PCIAddress: "0000:0a:00.0"}
)

func vulkanCard(g monitor.GPUInfo) monitor.VulkanDevice {
	return monitor.VulkanDevice{Name: g.Name + " (RADV GFX1201)", PCIAddress: g.PCIAddress}
}

// inOrder numbers devices the way Vulkan lists them.
func inOrder(devices ...monitor.VulkanDevice) []monitor.VulkanDevice {
	for i := range devices {
		devices[i].Index = i
	}
	return devices
}

// A Vulkan backend gets the Vulkan number of the card at the instance's PCI
// address, whatever order Vulkan has. trellis-server also gets DRI_PRIME
// when there are other GPUs, and only when it works. With no mapping, the
// monitor's number stays, and the log says so.
func TestLaunchSpecVulkanDevice(t *testing.T) {
	// Around toolchest; no launch may keep them.
	t.Setenv("GGML_VK_VISIBLE_DEVICES", "7")
	t.Setenv("DRI_PRIME", "")

	noAddress := r9700B
	noAddress.PCIAddress = ""
	twoRadeons := []monitor.GPUInfo{r9700A, r9700B}

	type want struct{ sd, trellis, prime string }
	cases := []struct {
		name   string
		gpus   []monitor.GPUInfo
		gpu    int
		vulkan fakeVulkan
		want   want
		// warnSD and warnTrellis are parts of the log's warning; "" for
		// no warning.
		warnSD, warnTrellis string
	}{
		{
			name:   "one GPU",
			gpus:   []monitor.GPUInfo{r9700A},
			vulkan: fakeVulkan{mesa: true, devices: inOrder(vulkanCard(r9700A), llvmpipe)},
			want:   want{sd: "0", trellis: "0"},
		},
		{
			name:   "two equal GPUs in the other order, GPU 0",
			gpus:   twoRadeons,
			vulkan: fakeVulkan{mesa: true, devices: inOrder(vulkanCard(r9700B), vulkanCard(r9700A))},
			want:   want{sd: "1", trellis: "0", prime: "pci-0000_15_00_0!"},
		},
		{
			name:   "two equal GPUs in the other order, GPU 1",
			gpus:   twoRadeons,
			gpu:    1,
			vulkan: fakeVulkan{mesa: true, devices: inOrder(vulkanCard(r9700B), vulkanCard(r9700A))},
			want:   want{sd: "0", trellis: "0", prime: "pci-0000_03_00_0!"},
		},
		{
			name:   "another vendor's GPU first",
			gpus:   twoRadeons,
			vulkan: fakeVulkan{mesa: true, devices: inOrder(arcA310, vulkanCard(r9700A), vulkanCard(r9700B), llvmpipe)},
			want:   want{sd: "1", trellis: "0", prime: "pci-0000_15_00_0!"},
		},
		{
			name:        "no device-select layer",
			gpus:        twoRadeons,
			gpu:         1,
			vulkan:      fakeVulkan{devices: inOrder(arcA310, vulkanCard(r9700A), vulkanCard(r9700B))},
			want:        want{sd: "2", trellis: "2"},
			warnTrellis: "cannot hide the other GPUs",
		},
		{
			name:   "one card with two drivers",
			gpus:   []monitor.GPUInfo{r9700A},
			vulkan: fakeVulkan{devices: inOrder(vulkanCard(r9700A), vulkanCard(r9700A))},
			want:   want{sd: "0", trellis: "0"},
		},
		{
			name:        "no vulkaninfo",
			gpus:        twoRadeons,
			gpu:         1,
			vulkan:      fakeVulkan{err: errors.New("vulkaninfo: not found")},
			want:        want{sd: "1", trellis: "1"},
			warnSD:      "vulkaninfo: not found",
			warnTrellis: "vulkaninfo: not found",
		},
		{
			name:        "the card is not in Vulkan's list",
			gpus:        twoRadeons,
			gpu:         1,
			vulkan:      fakeVulkan{mesa: true, devices: inOrder(arcA310, vulkanCard(r9700A))},
			want:        want{sd: "1", trellis: "1"},
			warnSD:      "no GPU at PCI address 0000:03:00.0",
			warnTrellis: "no GPU at PCI address 0000:03:00.0",
		},
		{
			name:        "no PCI address",
			gpus:        []monitor.GPUInfo{r9700A, noAddress},
			gpu:         1,
			vulkan:      fakeVulkan{mesa: true, devices: inOrder(arcA310, vulkanCard(r9700A), vulkanCard(r9700B))},
			want:        want{sd: "1", trellis: "1"},
			warnSD:      "PCI address of GPU 1 is not known",
			warnTrellis: "PCI address of GPU 1 is not known",
		},
		{
			name:        "no GPUs in the monitor",
			vulkan:      fakeVulkan{devices: inOrder(arcA310)},
			want:        want{sd: "0", trellis: "0"},
			warnSD:      "PCI address of GPU 0 is not known",
			warnTrellis: "PCI address of GPU 0 is not known",
		},
	}
	for _, c := range cases {
		for _, kind := range []string{"sd", "trellis"} {
			t.Run(c.name+"/"+kind, func(t *testing.T) {
				var log bytes.Buffer
				old := slog.Default()
				slog.SetDefault(slog.New(slog.NewTextHandler(&log, nil)))
				defer slog.SetDefault(old)

				set, device, prime, warn := mingSet(), c.want.sd, "", c.warnSD
				if kind == "trellis" {
					set, device, prime, warn = trellisSet(t, "trellis2-4b-q8"), c.want.trellis, c.want.prime, c.warnTrellis
				}
				vulkan := c.vulkan
				cfg, err := LaunchSpec(Instance{ID: "x", Port: 8082, GPU: c.gpu}, set,
					builder.BuildResult{ID: "b", Profile: "vulkan", BinaryPath: "/b/server"}, "", t.TempDir(),
					LaunchOptions{GPUs: c.gpus, VulkanDevices: vulkan.list})
				if err != nil {
					t.Fatal(err)
				}
				if v, n := envValue(cfg.Env, "GGML_VK_VISIBLE_DEVICES"); v != device || n != 1 {
					t.Errorf("GGML_VK_VISIBLE_DEVICES = %q (%d entries), want %q", v, n, device)
				}
				if v, n := envValue(cfg.Env, "DRI_PRIME"); v != prime || n != 1 {
					t.Errorf("DRI_PRIME = %q (%d entries), want %q", v, n, prime)
				}
				if warn == "" && log.Len() > 0 {
					t.Errorf("unexpected log: %s", log.String())
				}
				if warn != "" && (!strings.Contains(log.String(), "level=WARN") || !strings.Contains(log.String(), warn)) {
					t.Errorf("log %q has no warning with %q", log.String(), warn)
				}
			})
		}
	}
}

// Only a Vulkan launch asks for Vulkan's list.
func TestLaunchSpecAsksVulkanOnlyForVulkan(t *testing.T) {
	for profile, want := range map[string]int{"rocm": 0, "cuda": 0, "metal": 0, "vulkan": 1} {
		vulkan := fakeVulkan{devices: inOrder(vulkanCard(r9700A))}
		_, err := LaunchSpec(Instance{ID: "x", Port: 8082}, mingSet(),
			builder.BuildResult{ID: "b", Profile: profile, BinaryPath: "/b/sd-server"}, "", t.TempDir(),
			LaunchOptions{GPUs: []monitor.GPUInfo{r9700A}, VulkanDevices: vulkan.list})
		if err != nil {
			t.Fatal(err)
		}
		if vulkan.calls != want {
			t.Errorf("%s: asked for the Vulkan devices %d times, want %d", profile, vulkan.calls, want)
		}
	}
}
