package generation

import (
	"fmt"
	"log/slog"
	"slices"
	"strconv"
	"strings"

	"github.com/tmac1973/llama-toolchest/internal/builder"
	"github.com/tmac1973/llama-toolchest/internal/models"
	"github.com/tmac1973/llama-toolchest/internal/monitor"
)

// vulkanEnv returns env with the variables that leave a Vulkan backend only
// the instance's GPU.
//
// Vulkan numbers the devices in its own order, so the monitor's number can
// be another card: with an Intel Arc A310 beside two Radeons, the A310 was
// device 0, and the instance on GPU 0 ran on it (2026-12-31). The PCI
// address leads from one to the other. Without it (no address, no
// vulkaninfo, no device there), the monitor's number is used, with a
// warning in the log.
//
// trellis-server also has Vulkan code of its own that does not read
// GGML_VK_VISIBLE_DEVICES (deform_vk, decimate_vk): it takes the largest
// GPU, and the last one of equal ones. DRI_PRIME with a PCI address and
// an exclamation mark hides the other cards from the whole process. It is
// read by Mesa's device-select layer, which covers every vendor's driver
// but is not installed everywhere, so a second look at the list checks that
// it worked.
func vulkanEnv(env []string, kind BackendKind, inst Instance, opts LaunchOptions) []string {
	list := opts.VulkanDevices
	if list == nil {
		list = monitor.VulkanDevices
	}

	dev, err := findVulkanDevice(list, env, inst.GPU, opts.GPUs)
	if err != nil {
		slog.Warn("cannot tell which Vulkan device the instance's GPU is; using the GPU's number, which can be another card in Vulkan",
			"instance", inst.ID, "gpu", inst.GPU, "error", err)
		return builder.SetEnv(env, monitor.VulkanDevicesEnv, strconv.Itoa(models.BackendDeviceIndex("vulkan", inst.GPU)))
	}
	if kind == KindTrellis && !dev.only {
		alone := builder.SetEnv(env, "DRI_PRIME", driPrime(dev.PCIAddress))
		if left, err := findVulkanDevice(list, alone, inst.GPU, opts.GPUs); err == nil && left.only {
			env, dev = alone, left
		} else {
			slog.Warn("cannot hide the other GPUs from trellis-server's own Vulkan steps, so parts of a job can run on another GPU; Mesa's Vulkan device-select layer would do it",
				"instance", inst.ID, "gpu", inst.GPU)
		}
	}
	return builder.SetEnv(env, monitor.VulkanDevicesEnv, strconv.Itoa(dev.Index))
}

// foundVulkanDevice is the Vulkan device of a GPU. only says that the list
// has no other GPU; software renderers do not count.
type foundVulkanDevice struct {
	monitor.VulkanDevice
	only bool
}

// findVulkanDevice returns the device that a Vulkan program started with
// env sees at the PCI address of the monitor's GPU gpu.
func findVulkanDevice(list func([]string) ([]monitor.VulkanDevice, error), env []string, gpu int, gpus []monitor.GPUInfo) (foundVulkanDevice, error) {
	var found foundVulkanDevice
	at := slices.IndexFunc(gpus, func(g monitor.GPUInfo) bool { return g.Index == gpu })
	if at < 0 || gpus[at].PCIAddress == "" {
		return found, fmt.Errorf("the PCI address of GPU %d is not known", gpu)
	}
	address := gpus[at].PCIAddress
	devices, err := list(env)
	if err != nil {
		return found, err
	}
	if found.VulkanDevice, err = monitor.FindVulkanDevice(devices, address); err != nil {
		return found, err
	}
	found.only = !slices.ContainsFunc(devices, func(d monitor.VulkanDevice) bool { return !d.CPU && d.PCIAddress != address })
	return found, nil
}

// driPrime is the DRI_PRIME value that leaves a process only the card at a
// PCI address: "0000:15:00.0" → "pci-0000_15_00_0!".
func driPrime(address string) string {
	return "pci-" + strings.NewReplacer(":", "_", ".", "_").Replace(address) + "!"
}
