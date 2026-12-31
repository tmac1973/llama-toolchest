package monitor

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os/exec"
	"slices"
	"strconv"
	"strings"
	"time"
)

// VulkanDevice is one entry of Vulkan's device list.
type VulkanDevice struct {
	// Index is the device's place in the list, the number that
	// GGML_VK_VISIBLE_DEVICES takes. Vulkan has its own order: it can put
	// another vendor's card, which the monitor does not list, first.
	Index int
	Name  string
	// CPU says the device is a software renderer (llvmpipe), not a GPU.
	CPU bool
	// PCIAddress is written as in GPUInfo; "" when the driver gives none,
	// as for a software renderer.
	PCIAddress string
	// Driver is Vulkan's name of the driver, such as DRIVER_ID_MESA_RADV.
	Driver string
}

// VulkanDevicesEnv is the variable that chooses ggml's Vulkan devices, by
// Vulkan's numbers: the first one named becomes Vulkan0, and so on.
const VulkanDevicesEnv = "GGML_VK_VISIBLE_DEVICES"

// vulkanDisplayVars are left out of vulkaninfo's environment. Mesa's
// device-select layer puts the card that drives the display first, but
// only in a program that opens windows, as vulkaninfo can and the backends
// cannot. With these set, vulkaninfo could show an order that no backend
// sees.
var vulkanDisplayVars = []string{"DISPLAY", "WAYLAND_DISPLAY", "WAYLAND_SOCKET", "XDG_RUNTIME_DIR"}

// VulkanDevices returns the devices that a Vulkan program started with env
// sees, in Vulkan's order. It runs vulkaninfo, which a Vulkan build needs
// anyway (builder.DetectBackends). Variables in env that change Vulkan's
// list, such as DRI_PRIME, change the result the same way.
func VulkanDevices(env []string) ([]VulkanDevice, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	// Not --summary, which leaves the PCI address out.
	cmd := exec.CommandContext(ctx, "vulkaninfo")
	cmd.Env = make([]string, 0, len(env))
	for _, kv := range env {
		name, _, _ := strings.Cut(kv, "=")
		if !slices.Contains(vulkanDisplayVars, name) {
			cmd.Env = append(cmd.Env, kv)
		}
	}
	// A child of vulkaninfo that keeps the output open must not hold the
	// start of a backend up.
	cmd.WaitDelay = time.Second
	out, err := cmd.Output()
	if err != nil {
		return nil, fmt.Errorf("vulkaninfo: %w", err)
	}
	devices := parseVulkanInfo(out)
	if len(devices) == 0 {
		return nil, errors.New("vulkaninfo: no devices in its output")
	}
	return devices, nil
}

// FindVulkanDevice returns the GPU at a PCI address. Two drivers for one
// card list it twice; Mesa's RADV then wins, as it does when ggml chooses.
func FindVulkanDevice(devices []VulkanDevice, address string) (VulkanDevice, error) {
	if address == "" {
		return VulkanDevice{}, errors.New("its PCI address is not known")
	}
	var found []VulkanDevice
	for _, d := range devices {
		if !d.CPU && d.PCIAddress == address {
			found = append(found, d)
		}
	}
	if len(found) == 0 {
		return VulkanDevice{}, fmt.Errorf("vulkaninfo lists no GPU at PCI address %s", address)
	}
	if i := slices.IndexFunc(found, func(d VulkanDevice) bool { return d.Driver == "DRIVER_ID_MESA_RADV" }); i >= 0 {
		return found[i], nil
	}
	return found[0], nil
}

// VulkanSelection returns the VulkanDevicesEnv value that makes a program's
// Vulkan<N> the monitor's GPU N, and hides every other device. It is ""
// when ggml's own choice, every GPU in Vulkan's order, is the same list.
func VulkanSelection(devices []VulkanDevice, gpus []GPUInfo) (string, error) {
	var all, chosen []string
	for _, d := range devices {
		if !d.CPU {
			all = append(all, strconv.Itoa(d.Index))
		}
	}
	for _, g := range gpus {
		d, err := FindVulkanDevice(devices, g.PCIAddress)
		if err != nil {
			return "", fmt.Errorf("GPU %d: %w", g.Index, err)
		}
		chosen = append(chosen, strconv.Itoa(d.Index))
	}
	if slices.Equal(all, chosen) {
		return "", nil
	}
	return strings.Join(chosen, ","), nil
}

// parseVulkanInfo reads the devices from vulkaninfo's full text output.
// Each one has a "GPU<n>:" line with no indent, then its properties by
// structure:
//
//	GPU0:
//	VkPhysicalDeviceProperties:
//	---------------------------
//		deviceType        = PHYSICAL_DEVICE_TYPE_DISCRETE_GPU
//		deviceName        = AMD Radeon RX 9070 XT (RADV GFX1201)
//	...
//	VkPhysicalDevicePCIBusInfoPropertiesEXT:
//	----------------------------------------
//		pciDomain   = 0
//		pciBus      = 3
//		pciDevice   = 0
//		pciFunction = 0
func parseVulkanInfo(out []byte) []VulkanDevice {
	var devices []VulkanDevice
	var pci map[string]uint64
	// addPCI finishes the last device once its PCI fields are read.
	addPCI := func() {
		if len(devices) == 0 || len(pci) != 4 {
			return
		}
		devices[len(devices)-1].PCIAddress = fmt.Sprintf("%04x:%02x:%02x.%x",
			pci["pciDomain"], pci["pciBus"], pci["pciDevice"], pci["pciFunction"])
	}
	for _, raw := range bytes.Split(out, []byte("\n")) {
		line := strings.TrimRight(string(raw), "\r ")
		if num, ok := strings.CutPrefix(line, "GPU"); ok {
			if num, ok = strings.CutSuffix(num, ":"); ok {
				if idx, err := strconv.Atoi(num); err == nil {
					addPCI()
					devices = append(devices, VulkanDevice{Index: idx})
					pci = map[string]uint64{}
				}
			}
			continue
		}
		if len(devices) == 0 {
			continue
		}
		key, value, ok := strings.Cut(line, "=")
		if !ok {
			continue
		}
		key, value = strings.TrimSpace(key), strings.TrimSpace(value)
		d := &devices[len(devices)-1]
		switch key {
		case "deviceName":
			d.Name = value
		case "driverID":
			d.Driver = value
		case "deviceType":
			d.CPU = strings.HasSuffix(value, "_TYPE_CPU")
		case "pciDomain", "pciBus", "pciDevice", "pciFunction":
			// Base 0 takes decimal, which vulkaninfo prints, and 0x too.
			if n, err := strconv.ParseUint(value, 0, 32); err == nil {
				pci[key] = n
			}
		}
	}
	addPCI()
	return devices
}
