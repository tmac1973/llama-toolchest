package forks

import (
	"fmt"
	"slices"
	"strings"
)

// HostInfo is what CheckNeeds compares a fork's needs with. Zero values
// mean unknown, and an unknown value gives no warning.
type HostInfo struct {
	RAMGiB int
	// AVX2Known reports whether the CPU flags were read; AVX2 is only
	// checked then.
	AVX2Known bool
	AVX2      bool
	// GPUArchs are the chosen GPUs' architectures ("gfx1100"), one per
	// GPU ("" when unknown), and Backend their build profile backend
	// ("rocm", "cuda").
	GPUArchs []string
	Backend  string
	// FreeDiskGiB is the models folder's free space. Callers leave it
	// zero once the set is downloaded, since the space is
	// then already used.
	FreeDiskGiB int
}

// archWarnings is one sentence for each distinct known GPU architecture
// that is not in tuned. An unknown architecture ("") gives none.
func archWarnings(fork string, tuned, gpuArchs []string, effect string) []string {
	var out, seen []string
	for _, arch := range gpuArchs {
		if arch == "" || slices.Contains(tuned, arch) || slices.Contains(seen, arch) {
			continue
		}
		seen = append(seen, arch)
		what := "This GPU is"
		if len(gpuArchs) > 1 {
			what = "A chosen GPU is"
		}
		out = append(out, fmt.Sprintf("%s %s. %s is tuned for %s and %s.",
			what, arch, fork, strings.Join(tuned, ", "), effect))
	}
	return out
}

// CheckNeeds returns one sentence for each need of fork f and its set the
// host does not meet. set may be nil (no set chosen yet, or a model that
// is not a curated set): then only the fork's needs are checked. An empty
// result means all known needs are met.
func CheckNeeds(f Fork, set *SetSpec, host HostInfo) []string {
	var out []string
	n := f.Needs
	if set != nil && set.MinRAMGiB > 0 && host.RAMGiB > 0 && host.RAMGiB < set.MinRAMGiB {
		out = append(out, fmt.Sprintf("This host has %d GiB of RAM. %s needs %d GiB or more.", host.RAMGiB, set.Name, set.MinRAMGiB))
	}
	if n.AVX2 && host.AVX2Known && !host.AVX2 {
		out = append(out, fmt.Sprintf("This CPU does not have AVX2. %s needs it.", f.Name))
	}
	switch host.Backend {
	case "":
	case "rocm":
		if len(n.ROCmArchs) == 0 {
			out = append(out, fmt.Sprintf("%s does not support AMD GPUs.", f.Name))
		} else {
			out = append(out, archWarnings(f.Name, n.ROCmArchs, host.GPUArchs, "may not run on it")...)
		}
	case "cuda":
		switch {
		case !n.CUDA:
			out = append(out, fmt.Sprintf("%s does not support NVIDIA GPUs.", f.Name))
		case len(n.CUDAArchs) > 0:
			out = append(out, archWarnings(f.Name, n.CUDAArchs, host.GPUArchs, "may run slower on it")...)
		}
	default:
		if !slices.Contains(f.Backends, host.Backend) {
			out = append(out, fmt.Sprintf("%s does not support %s GPUs.", f.Name, host.Backend))
		}
	}
	if set != nil && set.MinDiskGiB > 0 && host.FreeDiskGiB > 0 && host.FreeDiskGiB < set.MinDiskGiB {
		out = append(out, fmt.Sprintf("The models folder has %d GiB free. %s needs about %d GiB.", host.FreeDiskGiB, set.Name, set.MinDiskGiB))
	}
	return out
}
