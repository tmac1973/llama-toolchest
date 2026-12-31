package strata

import (
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/tmac1973/llama-toolchest/internal/containerapi"
	"github.com/tmac1973/llama-toolchest/internal/managed"
	"github.com/tmac1973/llama-toolchest/internal/monitor"
)

// One model on several GPUs. Strata gives each GPU some of the layers. The
// last GPU of its list also has the output layer and the draft model, so the
// speed depends on it most. Strata calls it the Main card. Instance.GPUs is
// in this order too.

// MaxGPUs is the most GPUs of an instance.
const MaxGPUs = 8

// OrderGPUs puts the GPUs in the order of Instance.GPUs: the Main card last,
// and the others by their index.
func OrderGPUs(gpus []int, main int) []int {
	out := slices.DeleteFunc(slices.Clone(gpus), func(gpu int) bool { return gpu == main })
	slices.Sort(out)
	if slices.Contains(gpus, main) {
		out = append(out, main)
	}
	return out
}

// ByMain sorts GPUs by how well each one fits as the Main card: the one with
// the most VRAM first, and of equal ones the one with the highest index, as
// Strata does.
func ByMain(gpus []monitor.GPUInfo) []monitor.GPUInfo {
	return slices.SortedFunc(slices.Values(gpus), func(a, b monitor.GPUInfo) int {
		return cmp.Or(cmp.Compare(b.VRAMTotalMiB, a.VRAMTotalMiB), cmp.Compare(b.Index, a.Index))
	})
}

// byIndex sorts GPUs by their index. This is the order in which a container
// numbers the GPUs that it gets, from 0.
func byIndex(gpus []monitor.GPUInfo) []monitor.GPUInfo {
	return slices.SortedFunc(slices.Values(gpus), func(a, b monitor.GPUInfo) int { return cmp.Compare(a.Index, b.Index) })
}

// numberInContainer is the number that a container with gpus gives to one of
// them.
func numberInContainer(gpus []monitor.GPUInfo, gpu monitor.GPUInfo) int {
	return slices.IndexFunc(byIndex(gpus), func(g monitor.GPUInfo) bool { return g.Index == gpu.Index })
}

// giveGPUs gives a container access to the instance's GPUs. A container gets
// NVIDIA GPUs one by one, but always all Radeon GPUs.
func giveGPUs(spec *containerapi.CreateSpec, place managed.Place, gpus []monitor.GPUInfo) {
	if !isNVIDIA(gpus[0]) {
		place.GPUAccess(spec)
		return
	}
	var devices []string
	for _, gpu := range byIndex(gpus) {
		devices = append(devices, gpu.CDIDevice())
	}
	place.NVIDIAAccess(devices...)(spec)
}

// visibleRadeons is the value of ROCR_VISIBLE_DEVICES that leaves only the
// instance's GPUs, in the order of their indexes.
func visibleRadeons(gpus []monitor.GPUInfo) string {
	var ids []string
	for _, gpu := range byIndex(gpus) {
		ids = append(ids, gpu.ROCrDevice())
	}
	return strings.Join(ids, ",")
}

// mainFirst are the families that Strata runs on two GPUs in another way: the
// second one only has a part of the experts. Strata's setup then takes the
// first GPU of its option as the Main card.
var mainFirst = []string{"qwen36", "ornith"}

// setupGPUs are the numbers that Strata's setup has for the GPUs of a
// prepare. An NVIDIA GPU is there only as a device, so the container gets
// only the chosen ones, and numbers them from 0. All Radeon GPUs are in /sys
// of every container, so Strata has toolchest's numbers: both count them in
// the order of the kernel driver.
func setupGPUs(gpus []monitor.GPUInfo) []int {
	var out []int
	for _, gpu := range gpus {
		number := gpu.Index
		if isNVIDIA(gpu) {
			number = numberInContainer(gpus, gpu)
		}
		out = append(out, number)
	}
	return out
}

// gpuOption is the option of Strata's setup that names the GPUs.
func gpuOption(family string, gpus []monitor.GPUInfo) []string {
	numbers := setupGPUs(gpus)
	if len(numbers) == 1 {
		return []string{"--gpu", strconv.Itoa(numbers[0])}
	}
	if slices.Contains(mainFirst, family) {
		slices.Reverse(numbers)
	}
	var out []string
	for _, n := range numbers {
		out = append(out, strconv.Itoa(n))
	}
	return []string{"--gpus", strings.Join(out, ",")}
}

// setConfigGPUs replaces the numbers in the run config that Strata's setup
// wrote with those of the server's container, which sees only the instance's
// GPUs. It refuses a config with fewer GPUs than the instance has: setup
// itself decides whether it can split a model, and otherwise goes on with one
// GPU.
func setConfigGPUs(config map[string]any, gpus []monitor.GPUInfo) error {
	if len(gpus) == 1 {
		config["gpu"] = 0
		return nil
	}
	wrote, _ := config["gpu"].([]any)
	if len(wrote) < len(gpus) {
		return tooManyGPUs(len(gpus), max(1, len(wrote)))
	}
	asked, numbers := setupGPUs(gpus), make([]int, 0, len(wrote))
	for _, n := range wrote {
		text, _ := n.(json.Number)
		i := slices.IndexFunc(asked, func(number int) bool { return strconv.Itoa(number) == text.String() })
		if i < 0 {
			return fmt.Errorf("Strata's run config has the GPU %v, which the instance does not have", n)
		}
		numbers = append(numbers, numberInContainer(gpus, gpus[i]))
	}
	config["gpu"] = numbers
	// Else the server puts the fastest GPU last.
	config["gpu_order"] = "as_given"
	return nil
}

// tooManyGPUs says that Strata uses fewer GPUs for a model than it was asked
// to use.
func tooManyGPUs(asked, used int) error {
	switch {
	case used > 1:
		return fmt.Errorf("Strata runs this model on %d GPUs at most. Choose %d GPUs.", used, used)
	case asked > 2:
		return fmt.Errorf("Strata does not run this model on %d GPUs. Choose one GPU, or try two.", asked)
	}
	return errors.New("Strata runs this model on one GPU only. Choose one GPU.")
}
