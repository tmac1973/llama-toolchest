package monitor

import (
	"fmt"
	"strconv"
	"time"

	"github.com/tmac1973/llama-toolchest/internal/broadcast"
)

// Metrics holds a snapshot of system resource usage.
type Metrics struct {
	Timestamp time.Time  `json:"timestamp"`
	GPU       []GPUInfo  `json:"gpu,omitempty"`
	CPU       CPUInfo    `json:"cpu"`
	Memory    MemoryInfo `json:"memory"`
}

// GPUInfo holds per-GPU metrics. Memory is in MiB; the JSON names keep
// their older "_mb" spelling so API clients go on working.
type GPUInfo struct {
	Index        int     `json:"index"`
	Name         string  `json:"name"`
	UtilPercent  int     `json:"util_percent"` // 0-100
	VRAMUsedMiB  int     `json:"vram_used_mb"`
	VRAMTotalMiB int     `json:"vram_total_mb"`
	TempC        int     `json:"temp_c"`
	PowerW       float64 `json:"power_w,omitempty"`
	// HasFan says the card reports a fan. FanPercent is its duty, 0-100,
	// and FanRPM its speed, 0 when not reported (NVIDIA reports no RPM).
	// Both are 0 on a card whose fans stop when it is cool; without
	// HasFan that would look the same as a card with no fan.
	HasFan     bool   `json:"has_fan,omitempty"`
	FanPercent int    `json:"fan_percent,omitempty"`
	FanRPM     int    `json:"fan_rpm,omitempty"`
	Arch       string `json:"arch,omitempty"` // gfx target (ROCm) or sm_XY (NVIDIA)
	// Driver is the version of the NVIDIA driver ("595.112.13"); "" when it
	// is not known, and on other vendors.
	Driver string `json:"driver,omitempty"`
	// UniqueID is an AMD GPU's unique ID from the KFD topology, as 16
	// lower-case hex digits ("076bfd618766e98c"); "" when the GPU has
	// none (integrated GPUs) and on other vendors. ROCrDevice uses it.
	UniqueID string `json:"unique_id,omitempty"`
	// PCIAddress is where the card sits on the PCI bus, as sysfs writes it
	// ("0000:03:00.0"); "" when it is not known. It is the one name that
	// the vendor tools and Vulkan share for a card (see VulkanDevices).
	PCIAddress string `json:"pci_address,omitempty"`
	IsIGPU     bool   `json:"is_igpu,omitempty"` // integrated GPU (APU)
	// SharesRAM says the GPU's memory is the machine's RAM (Apple
	// Silicon): what a model keeps on the GPU is not free for the parts
	// it keeps in system memory.
	SharesRAM bool `json:"shares_ram,omitempty"`
	// PCIe is the card's link to the CPU, nil when it is not known or
	// the GPU is integrated.
	PCIe *PCIeLink `json:"pcie,omitempty"`
}

// ROCrDevice names the GPU for ROCR_VISIBLE_DEVICES: "GPU-<unique ID>"
// when it has one, which names the card whatever order ROCr lists the
// GPUs in, otherwise its index.
func (g GPUInfo) ROCrDevice() string {
	if g.UniqueID != "" {
		return "GPU-" + g.UniqueID
	}
	return strconv.Itoa(g.Index)
}

// CDIDevice names an NVIDIA GPU for a container engine: the NVIDIA
// Container Toolkit's CDI name "nvidia.com/gpu=<index>". Its index is
// the driver's (nvidia-smi's), which Index is on NVIDIA machines.
func (g GPUInfo) CDIDevice() string {
	return "nvidia.com/gpu=" + strconv.Itoa(g.Index)
}

// PCIeLink is what a card's connection to the CPU can carry: the
// narrowest and slowest link on the way, which is all the card can use.
// It decides how fast the GPUs exchange data when one model is split
// over several of them.
type PCIeLink struct {
	// Gen is the PCIe generation, 1 to 6, and Lanes the number of lanes
	// the link runs with.
	Gen   int `json:"gen"`
	Lanes int `json:"lanes"`
	// CardLanes is the number of lanes the card supports. More than
	// Lanes means the slot or the board gives it fewer.
	CardLanes int `json:"card_lanes,omitempty"`
	// Shared is set when a link between the card and the CPU also
	// carries other devices: the card is connected through the board's
	// chipset or through a PCIe switch.
	Shared bool `json:"shared,omitempty"`
}

// Label names the link the short way, such as "PCIe 4.0 x8" or
// "PCIe 4.0 x4, shared".
func (l *PCIeLink) Label() string {
	if l == nil {
		return ""
	}
	s := fmt.Sprintf("PCIe %d.0 x%d", l.Gen, l.Lanes)
	if l.Shared {
		s += ", shared"
	}
	return s
}

// Short names the lanes only, such as "x8" or "x4 shared", for a list
// that names several GPUs on one line.
func (l *PCIeLink) Short() string {
	if l == nil {
		return ""
	}
	s := fmt.Sprintf("x%d", l.Lanes)
	if l.Shared {
		s += " shared"
	}
	return s
}

// Title explains the link for a tooltip.
func (l *PCIeLink) Title() string {
	if l == nil {
		return ""
	}
	s := fmt.Sprintf("PCIe %d.0 link to the CPU with %d lanes.", l.Gen, l.Lanes)
	if l.CardLanes > l.Lanes {
		s += fmt.Sprintf(" The card supports %d.", l.CardLanes)
	}
	if l.Shared {
		s += " The link goes through the chipset or a PCIe switch, and other devices use it too."
	}
	return s + " A split model is fastest on GPUs with more lanes and no shared link."
}

// CPUInfo holds CPU usage metrics.
type CPUInfo struct {
	UsagePercent float64 `json:"usage_percent"` // 0-100
	Cores        int     `json:"cores"`
	// PerfCores is the number of performance cores on a CPU that also
	// has efficiency cores (Apple Silicon), 0 when it has one kind.
	PerfCores int `json:"perf_cores,omitempty"`
}

// MemoryInfo holds system memory metrics, in MiB (JSON names as in
// GPUInfo).
type MemoryInfo struct {
	UsedMiB  int `json:"used_mb"`
	TotalMiB int `json:"total_mb"`
}

// GPUBackend provides GPU-specific metric collection.
type GPUBackend interface {
	Name() string
	Collect() ([]GPUInfo, error)
}

// Monitor polls system metrics at a regular interval.
type Monitor struct {
	gpu      GPUBackend
	interval time.Duration

	// metrics holds the latest snapshot (history of one) and fans each new
	// one out to subscribers without blocking the poller.
	metrics *broadcast.Broadcaster[Metrics]

	stop chan struct{}
}

// New creates a Monitor that polls at the given interval.
// It auto-detects the GPU backend.
func New(interval time.Duration) *Monitor {
	return &Monitor{
		gpu:      detectGPUBackend(),
		interval: interval,
		metrics:  broadcast.New[Metrics](1, 4),
		stop:     make(chan struct{}),
	}
}

// NewWithBackend is New with the GPU backend given instead of detected;
// nil means no GPUs. Tests use it to feed the monitor GPU readings.
func NewWithBackend(interval time.Duration, gpu GPUBackend) *Monitor {
	m := New(interval)
	m.gpu = gpu
	return m
}

// Start begins polling in the background.
func (m *Monitor) Start() {
	// Collect once immediately
	m.collect()

	go func() {
		ticker := time.NewTicker(m.interval)
		defer ticker.Stop()
		for {
			select {
			case <-ticker.C:
				m.collect()
			case <-m.stop:
				return
			}
		}
	}()
}

// Stop halts the polling loop.
func (m *Monitor) Stop() {
	close(m.stop)
}

// GPUVendor names the GPU tools the monitor reads: "nvidia", "rocm",
// "metal" (an Apple Silicon Mac), or "" when it found none. The monitor uses one of them per machine, so every
// GPU it lists is from that vendor.
func (m *Monitor) GPUVendor() string {
	if m.gpu == nil {
		return ""
	}
	return m.gpu.Name()
}

// Current returns the latest metrics snapshot, or a zero one before the
// first poll.
func (m *Monitor) Current() Metrics {
	cur, _ := m.metrics.Last()
	return cur
}

// Subscribe returns a channel that receives metrics updates, starting
// with the latest snapshot so a new viewer does not wait for the next
// poll.
func (m *Monitor) Subscribe() chan Metrics {
	return m.metrics.Subscribe()
}

// Unsubscribe removes a subscription channel.
func (m *Monitor) Unsubscribe(ch chan Metrics) {
	m.metrics.Unsubscribe(ch)
}

func (m *Monitor) collect() {
	metrics := Metrics{
		Timestamp: time.Now(),
		CPU:       collectCPU(),
		Memory:    collectMemory(),
	}

	if m.gpu != nil {
		if gpus, err := m.gpu.Collect(); err == nil {
			metrics.GPU = gpus
		}
	}

	// A slow subscriber misses a snapshot rather than stalling the poller.
	m.metrics.Broadcast(metrics)
}

func detectGPUBackend() GPUBackend {
	if b := newNVIDIA(); b != nil {
		return b
	}
	if b := newROCm(); b != nil {
		return b
	}
	if b := newApple(); b != nil {
		return b
	}
	return nil
}
