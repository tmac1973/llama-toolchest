//go:build linux

package monitor

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

// vulkanInfoText is the part of vulkaninfo's output that matters, in its
// real layout (vulkaninfo 1.4.363), for a machine with an Intel card before
// two equal Radeons and a software renderer. The layer and surface sections
// before the devices also name GPUs, and the values of other structures
// must not be taken for the PCI address.
const vulkanInfoText = `==========
VULKANINFO
==========

Vulkan Instance Version: 1.4.363

Layers: count = 1
=================
VK_LAYER_MESA_device_select (Linux device selection layer) Vulkan version 1.4.303, layer version 1:
	Layer Extensions: count = 0
	Devices: count = 2
		GPU id = 0 (Intel(R) Arc(tm) A310 Graphics (DG2))
		Layer-Device Extensions: count = 0

Presentable Surfaces:
=====================
GPU id : 0 (Intel(R) Arc(tm) A310 Graphics (DG2)) [VK_KHR_wayland_surface]:
	Surface type = VK_KHR_wayland_surface

Device Properties and Extensions:
=================================
GPU0:
VkPhysicalDeviceProperties:
---------------------------
	apiVersion        = 1.4.363 (4211051)
	vendorID          = 0x8086
	deviceType        = PHYSICAL_DEVICE_TYPE_DISCRETE_GPU
	deviceName        = Intel(R) Arc(tm) A310 Graphics (DG2)

VkPhysicalDevicePCIBusInfoPropertiesEXT:
----------------------------------------
	pciDomain   = 0
	pciBus      = 10
	pciDevice   = 0
	pciFunction = 0

GPU1:
VkPhysicalDeviceProperties:
---------------------------
	deviceType        = PHYSICAL_DEVICE_TYPE_DISCRETE_GPU
	deviceName        = AMD Radeon AI PRO R9700 (RADV GFX1201)

VkPhysicalDeviceDriverPropertiesKHR:
------------------------------------
	driverID   = DRIVER_ID_MESA_RADV
	driverName = radv

VkPhysicalDevicePCIBusInfoPropertiesEXT:
----------------------------------------
	pciDomain   = 0
	pciBus      = 3
	pciDevice   = 0
	pciFunction = 0

GPU2:
VkPhysicalDeviceProperties:
---------------------------
	deviceType        = PHYSICAL_DEVICE_TYPE_DISCRETE_GPU
	deviceName        = AMD Radeon AI PRO R9700 (RADV GFX1201)

VkPhysicalDevicePCIBusInfoPropertiesEXT:
----------------------------------------
	pciDomain   = 1
	pciBus      = 193
	pciDevice   = 31
	pciFunction = 7

GPU3:
VkPhysicalDeviceProperties:
---------------------------
	deviceType        = PHYSICAL_DEVICE_TYPE_CPU
	deviceName        = llvmpipe (LLVM 21.1.8, 256 bits)

`

var vulkanInfoDevices = []VulkanDevice{
	{Index: 0, Name: "Intel(R) Arc(tm) A310 Graphics (DG2)", PCIAddress: "0000:0a:00.0"},
	{Index: 1, Name: "AMD Radeon AI PRO R9700 (RADV GFX1201)", PCIAddress: "0000:03:00.0", Driver: "DRIVER_ID_MESA_RADV"},
	{Index: 2, Name: "AMD Radeon AI PRO R9700 (RADV GFX1201)", PCIAddress: "0001:c1:1f.7"},
	{Index: 3, Name: "llvmpipe (LLVM 21.1.8, 256 bits)", CPU: true},
}

func TestParseVulkanInfo(t *testing.T) {
	if got := parseVulkanInfo([]byte(vulkanInfoText)); !reflect.DeepEqual(got, vulkanInfoDevices) {
		t.Errorf("devices =\n %+v\nwant\n %+v", got, vulkanInfoDevices)
	}
	// An address with a part missing is no address.
	cut := strings.Replace(vulkanInfoText, "\tpciBus      = 10\n", "", 1)
	if got := parseVulkanInfo([]byte(cut)); got[0].PCIAddress != "" || got[1].PCIAddress != "0000:03:00.0" {
		t.Errorf("addresses = %q, %q; want none for the first", got[0].PCIAddress, got[1].PCIAddress)
	}
	if got := parseVulkanInfo([]byte("ERROR: no devices\n")); len(got) != 0 {
		t.Errorf("devices = %+v, want none", got)
	}
}

// fakeVulkanInfo puts a vulkaninfo script alone on PATH. It prints the
// text above, exits with code, and records its environment.
func fakeVulkanInfo(t *testing.T, out, exit string) (envFile string) {
	t.Helper()
	dir := t.TempDir()
	envFile = filepath.Join(dir, "env.txt")
	if err := os.WriteFile(filepath.Join(dir, "out.txt"), []byte(out), 0o644); err != nil {
		t.Fatal(err)
	}
	script := "#!/bin/sh\n/usr/bin/env > '" + envFile + "'\n" +
		"while IFS= read -r line; do printf '%s\\n' \"$line\"; done < '" + dir + "/out.txt'\nexit " + exit + "\n"
	if err := os.WriteFile(filepath.Join(dir, "vulkaninfo"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir)
	return envFile
}

// vulkaninfo runs with the backend's environment, except for the display:
// with one, Mesa can put another card first than it does for a backend.
func TestVulkanDevices(t *testing.T) {
	envFile := fakeVulkanInfo(t, vulkanInfoText, "0")
	got, err := VulkanDevices([]string{"DRI_PRIME=pci-0000_03_00_0!", "DISPLAY=:0", "WAYLAND_DISPLAY=wayland-1", "XDG_RUNTIME_DIR=/run/user/1000", "HOME=/h"})
	if err != nil || !reflect.DeepEqual(got, vulkanInfoDevices) {
		t.Fatalf("VulkanDevices = %+v, %v", got, err)
	}
	raw, err := os.ReadFile(envFile)
	if err != nil {
		t.Fatal(err)
	}
	env := string(raw)
	for _, want := range []string{"DRI_PRIME=pci-0000_03_00_0!", "HOME=/h"} {
		if !strings.Contains(env, want+"\n") {
			t.Errorf("vulkaninfo ran without %s:\n%s", want, env)
		}
	}
	for _, not := range []string{"DISPLAY=", "XDG_RUNTIME_DIR="} {
		if strings.Contains(env, not) {
			t.Errorf("vulkaninfo ran with %s:\n%s", not, env)
		}
	}
}

func TestVulkanDevicesErrors(t *testing.T) {
	fakeVulkanInfo(t, vulkanInfoText, "1")
	if got, err := VulkanDevices(nil); err == nil {
		t.Errorf("a failed vulkaninfo gave %+v", got)
	}
	fakeVulkanInfo(t, "no devices here", "0")
	if got, err := VulkanDevices(nil); err == nil {
		t.Errorf("output with no devices gave %+v", got)
	}
	t.Setenv("PATH", t.TempDir())
	if got, err := VulkanDevices(nil); err == nil {
		t.Errorf("no vulkaninfo gave %+v", got)
	}
}

// The value names the monitor's GPUs by Vulkan's numbers, in the monitor's
// order, and is empty when ggml would choose the same list by itself.
func TestVulkanSelection(t *testing.T) {
	const arc, a, b = "0000:0a:00.0", "0000:03:00.0", "0000:15:00.0"
	gpu := func(addresses ...string) (out []GPUInfo) {
		for i, address := range addresses {
			out = append(out, GPUInfo{Index: i, PCIAddress: address})
		}
		return out
	}
	// "cpu" is a software renderer; "amdvlk " before an address is a
	// second driver for that card.
	vulkan := func(list ...string) (out []VulkanDevice) {
		for i, address := range list {
			d := VulkanDevice{Index: i, PCIAddress: address, Driver: "DRIVER_ID_MESA_RADV"}
			if address == "cpu" {
				d = VulkanDevice{Index: i, CPU: true}
			} else if card, ok := strings.CutPrefix(address, "amdvlk "); ok {
				d.PCIAddress, d.Driver = card, "DRIVER_ID_AMD_OPEN_SOURCE"
			}
			out = append(out, d)
		}
		return out
	}
	for _, c := range []struct {
		name    string
		devices []VulkanDevice
		gpus    []GPUInfo
		want    string
		wantErr string
	}{
		{name: "one GPU", devices: vulkan(a, "cpu"), gpus: gpu(a)},
		{name: "software renderer first", devices: vulkan("cpu", a), gpus: gpu(a)},
		{name: "two GPUs, same order", devices: vulkan(a, b), gpus: gpu(a, b)},
		{name: "two GPUs, other order", devices: vulkan(b, a), gpus: gpu(a, b), want: "1,0"},
		{name: "another vendor's GPU first", devices: vulkan(arc, a, b, "cpu"), gpus: gpu(a, b), want: "1,2"},
		{name: "another vendor's GPU last", devices: vulkan(a, b, arc), gpus: gpu(a, b), want: "0,1"},
		{name: "two drivers for one card", devices: vulkan("amdvlk "+a, a), gpus: gpu(a), want: "1"},
		{name: "a GPU Vulkan does not list", devices: vulkan(arc, a), gpus: gpu(a, b), wantErr: "GPU 1: vulkaninfo lists no GPU at PCI address " + b},
		{name: "a GPU with no address", devices: vulkan(a, b), gpus: gpu(a, ""), wantErr: "GPU 1: its PCI address is not known"},
	} {
		got, err := VulkanSelection(c.devices, c.gpus)
		if c.wantErr != "" {
			if err == nil || !strings.Contains(err.Error(), c.wantErr) {
				t.Errorf("%s: %q, %v; want an error with %q", c.name, got, err, c.wantErr)
			}
			continue
		}
		if err != nil || got != c.want {
			t.Errorf("%s: %q, %v; want %q", c.name, got, err, c.want)
		}
	}
}
