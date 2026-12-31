package monitor

import (
	"fmt"
	"os/exec"
	"strconv"
	"strings"
	"sync/atomic"
)

// nvidiaQuery is the field list Collect asks for and reads by position;
// compute_cap comes last, so the query without it reads the same.
const (
	nvidiaQuery      = "index,name,utilization.gpu,memory.used,memory.total,temperature.gpu,power.draw,fan.speed,pci.bus_id,driver_version"
	nvidiaQueryWithC = nvidiaQuery + ",compute_cap"
)

type nvidiaBacked struct {
	// noComputeCap is set once nvidia-smi refused compute_cap (a driver
	// older than the field); Collect then asks without it.
	noComputeCap atomic.Bool
}

func newNVIDIA() GPUBackend {
	if _, err := exec.LookPath("nvidia-smi"); err != nil {
		return nil
	}
	// Verify it can actually query a GPU
	if err := exec.Command("nvidia-smi", "--query-gpu=name", "--format=csv,noheader").Run(); err != nil {
		return nil
	}
	return &nvidiaBacked{}
}

func (n *nvidiaBacked) Name() string { return "nvidia" }

func (n *nvidiaBacked) Collect() ([]GPUInfo, error) {
	// Query all metrics in one call. A driver that does not know
	// compute_cap fails the whole query, so it is asked again without it,
	// and from then on always without it.
	query := func(fields string) ([]byte, error) {
		return exec.Command("nvidia-smi", "--query-gpu="+fields, "--format=csv,noheader,nounits").Output()
	}
	var out []byte
	var err error
	if !n.noComputeCap.Load() {
		out, err = query(nvidiaQueryWithC)
		if err != nil {
			if plain, err2 := query(nvidiaQuery); err2 == nil {
				n.noComputeCap.Store(true)
				out, err = plain, nil
			}
		}
	} else {
		out, err = query(nvidiaQuery)
	}
	if err != nil {
		return nil, fmt.Errorf("nvidia-smi: %w", err)
	}

	var gpus []GPUInfo
	for _, line := range strings.Split(strings.TrimSpace(string(out)), "\n") {
		fields := strings.Split(line, ", ")
		if len(fields) < 7 {
			continue
		}

		idx, _ := strconv.Atoi(strings.TrimSpace(fields[0]))
		util, _ := strconv.Atoi(strings.TrimSpace(fields[2]))
		vramUsed, _ := strconv.Atoi(strings.TrimSpace(fields[3]))
		vramTotal, _ := strconv.Atoi(strings.TrimSpace(fields[4]))
		temp, _ := strconv.Atoi(strings.TrimSpace(fields[5]))
		power, _ := strconv.ParseFloat(strings.TrimSpace(fields[6]), 64)
		// fan.speed is a percentage, or "[N/A]" on a passively cooled
		// card, which leaves it at 0. nvidia-smi reports no RPM.
		fan, hasFan := 0, false
		if len(fields) > 7 {
			if v, err := strconv.Atoi(strings.TrimSpace(fields[7])); err == nil {
				fan, hasFan = v, true
			}
		}

		var pcie *PCIeLink
		address := ""
		if len(fields) > 8 {
			if bdf, ok := nvidiaBDF(fields[8]); ok {
				address, pcie = bdf, readPCIeLink(bdf)
			}
		}

		driver, arch := "", ""
		if len(fields) > 9 {
			driver = nvidiaDriver(fields[9])
		}
		if len(fields) > 10 {
			arch = nvidiaArch(fields[10])
		}

		gpus = append(gpus, GPUInfo{
			Index:        idx,
			Name:         strings.TrimSpace(fields[1]),
			UtilPercent:  util,
			VRAMUsedMiB:  vramUsed,
			VRAMTotalMiB: vramTotal,
			TempC:        temp,
			PowerW:       power,
			HasFan:       hasFan,
			FanPercent:   fan,
			PCIAddress:   address,
			PCIe:         pcie,
			Arch:         arch,
			Driver:       driver,
		})
	}
	return gpus, nil
}

// nvidiaDriver reads the driver version ("595.112.13"); "" for "[N/A]" or
// anything else.
func nvidiaDriver(version string) string {
	version = strings.TrimSpace(version)
	if version == "" || strings.Trim(version, "0123456789.") != "" {
		return ""
	}
	return version
}

// nvidiaArch turns nvidia-smi's compute capability ("8.6") into the
// CUDA architecture name ("sm_86"); "" for "[N/A]" or anything else.
func nvidiaArch(cc string) string {
	major, minor, ok := strings.Cut(strings.TrimSpace(cc), ".")
	if !ok {
		return ""
	}
	if _, err := strconv.Atoi(major); err != nil {
		return ""
	}
	if _, err := strconv.Atoi(minor); err != nil {
		return ""
	}
	return "sm_" + major + minor
}

// nvidiaBDF turns nvidia-smi's bus id ("00000000:03:00.0", an 8-digit
// domain) into the address sysfs uses ("0000:03:00.0").
func nvidiaBDF(id string) (string, bool) {
	domain, rest, ok := strings.Cut(strings.ToLower(strings.TrimSpace(id)), ":")
	if !ok {
		return "", false
	}
	d, err := strconv.ParseUint(domain, 16, 32)
	if err != nil {
		return "", false
	}
	return fmt.Sprintf("%04x:%s", d, rest), true
}
