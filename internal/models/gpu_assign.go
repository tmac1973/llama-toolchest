package models

import (
	"fmt"
	"strconv"
	"strings"
)

// GPUOption represents one selectable GPU assignment choice for the dropdown.
type GPUOption struct {
	Value        string // "all", "0", "0-1", "0,2", "tensor-2", "tensor:0,2", "custom"
	Label        string // "All GPUs", "GPU 0", "GPUs 0-1"
	GPUs         []int  // which GPU indices (e.g., [0,1])
	IsTensor     bool   // true for tensor parallelism mode
	IsSpanAll    bool   // the "All (discrete) GPUs" option — the default when nothing is saved
	IncludesIGPU bool   // true when any member GPU is an integrated GPU
	Disabled     bool   // the model cannot use this option
	Note         string // why the option is disabled, shown as its tooltip
	Recommend    bool   // suggested option
	LinkLabel    string // the PCIe lanes of each GPU, such as "x4 shared, x8"
}

// DisableTensorOptions marks the tensor parallelism options unusable for
// a model whose architecture the active build refuses to load with a
// tensor split: llama.cpp stops with "LLAMA_SPLIT_MODE_TENSOR not
// implemented for architecture". The option already chosen (current) is
// left selectable, so saving the form does not drop it; the warning under
// the dropdown says why it will not load.
func DisableTensorOptions(opts []GPUOption, current, arch string) {
	for i := range opts {
		if !opts[i].IsTensor || opts[i].Value == current {
			continue
		}
		opts[i].Disabled = true
		opts[i].Note = TensorSplitRefusedText(arch)
	}
}

// TensorSplitRefusedText explains, in plain language, why a model cannot
// use tensor parallelism.
func TensorSplitRefusedText(arch string) string {
	return fmt.Sprintf("The active llama.cpp build cannot use tensor parallelism for this architecture (%s). The model does not load with it. Use a layer split.", arch)
}

// GPUAssignOptions generates all GPU assignment options. igpu marks
// which GPU indices are integrated GPUs (nil when none, or unknown).
//
// iGPU guard rails: single-GPU and range options that touch an iGPU
// stay selectable but say so in their label (someone who built with the
// iGPU target included may genuinely want it), MarkRecommended never
// recommends them, and the spanning options — "All GPUs" and the tensor
// parallelism variants — are generated from discrete GPUs only, since
// spreading a model onto the iGPU by default is never what anyone
// wants and hard-fails when the build excludes its kernels.
func GPUAssignOptions(numGPUs int, igpu []bool) []GPUOption {
	if numGPUs <= 0 {
		return nil
	}
	isIGPU := func(i int) bool { return i >= 0 && i < len(igpu) && igpu[i] }

	var dgpus []int
	for i := 0; i < numGPUs; i++ {
		if !isIGPU(i) {
			dgpus = append(dgpus, i)
		}
	}
	// APU-only box: the iGPU is all there is, so it stops being a
	// special case — span options include it and carry no warning label.
	if len(dgpus) == 0 {
		dgpus = make([]int, numGPUs)
		for i := range dgpus {
			dgpus[i] = i
		}
		isIGPU = func(int) bool { return false }
	}

	var opts []GPUOption
	mark := func(o GPUOption, suffix string) GPUOption {
		for _, g := range o.GPUs {
			if isIGPU(g) {
				o.IncludesIGPU = true
				o.Label += suffix
				break
			}
		}
		return o
	}

	// Single GPUs
	for i := 0; i < numGPUs; i++ {
		opts = append(opts, mark(GPUOption{
			Value: fmt.Sprintf("%d", i),
			Label: fmt.Sprintf("GPU %d", i),
			GPUs:  []int{i},
		}, " (iGPU)"))
	}

	// Contiguous pairs
	if numGPUs >= 2 {
		for i := 0; i <= numGPUs-2; i++ {
			opts = append(opts, mark(GPUOption{
				Value: fmt.Sprintf("%d-%d", i, i+1),
				Label: fmt.Sprintf("GPUs %d-%d", i, i+1),
				GPUs:  []int{i, i + 1},
			}, " (includes iGPU)"))
		}
	}

	// Contiguous triples
	if numGPUs >= 4 {
		for i := 0; i <= numGPUs-3; i++ {
			opts = append(opts, mark(GPUOption{
				Value: fmt.Sprintf("%d-%d", i, i+2),
				Label: fmt.Sprintf("GPUs %d-%d", i, i+2),
				GPUs:  []int{i, i + 1, i + 2},
			}, " (includes iGPU)"))
		}
	}

	// "All GPUs" — layer split across every discrete GPU. When an iGPU
	// exists, the option's value is the explicit index set rather than
	// "all", so llama-server placement matches the label exactly.
	if len(dgpus) == numGPUs {
		opts = append(opts, GPUOption{
			Value:     "all",
			Label:     fmt.Sprintf("All GPUs (%d, layer split)", numGPUs),
			GPUs:      append([]int(nil), dgpus...),
			IsSpanAll: true,
		})
	} else {
		opts = append(opts, GPUOption{
			Value:     joinInts(dgpus),
			Label:     fmt.Sprintf("All discrete GPUs (%d, layer split)", len(dgpus)),
			GPUs:      append([]int(nil), dgpus...),
			IsSpanAll: true,
		})
	}

	// Tensor parallelism variants over discrete GPUs — one per count.
	// The legacy "tensor-N" value means "first N GPUs"; when the first N
	// discrete GPUs aren't literally indices 0..N-1 (an iGPU sits among
	// them), the explicit-set form "tensor:i,j" is used instead.
	for n := 2; n <= len(dgpus); n++ {
		tpGPUs := append([]int(nil), dgpus[:n]...)
		value := fmt.Sprintf("tensor-%d", n)
		if tpGPUs[n-1] != n-1 {
			value = "tensor:" + joinInts(tpGPUs)
		}
		label := fmt.Sprintf("Tensor Parallelism (%d GPUs, experimental)", n)
		if n == len(dgpus) {
			label = fmt.Sprintf("Tensor Parallelism (all %d GPUs, experimental)", n)
		}
		opts = append(opts, GPUOption{
			Value:    value,
			Label:    label,
			GPUs:     tpGPUs,
			IsTensor: true,
		})
	}

	// "Custom" is always last
	opts = append(opts, GPUOption{
		Value: "custom",
		Label: "Custom (manual tensor split)",
	})

	return opts
}

// joinInts renders indices as "0,2,3".
func joinInts(xs []int) string {
	parts := make([]string, len(xs))
	for i, x := range xs {
		parts[i] = fmt.Sprintf("%d", x)
	}
	return strings.Join(parts, ",")
}

// ResolveGPUAssign converts a GPU assignment string into tensor-split,
// split-mode, and main-gpu values for llama-server.
//
//	"all"        → ("", "layer", 0)          — layer split across all GPUs
//	"tensor-N"   → tensor parallelism: split-mode=tensor; tensor-split="1,...,0"
//	               restricts to first N GPUs when N<numGPUs, else no split
//	"tensor:0,2" → tensor parallelism on an explicit GPU set (skips iGPUs)
//	"0"          → ("1,0,0,0", "layer", 0)   — single GPU
//	"0-1"        → ("1,1,0,0", "layer", 0)   — two GPUs (layer)
//	"2-3"        → ("0,0,1,1", "layer", 2)   — GPUs 2-3 (layer)
//	"0,2"        → ("1,0,1,0", "layer", 0)   — explicit set (skips iGPUs)
//	"custom"     → ("", "", 0)               — caller preserves raw TensorSplit
func ResolveGPUAssign(assign string, numGPUs int) (tensorSplit, splitMode string, mainGPU int) {
	if assign == "" || assign == "custom" || numGPUs <= 0 {
		return "", "", 0
	}

	// "all" — layer split across all GPUs
	if assign == "all" {
		return "", "layer", 0
	}

	// "tensor-N" (first N GPUs) or "tensor:i,j" (explicit set)
	if strings.HasPrefix(assign, "tensor") {
		gpus, ok := tensorAssignGPUs(assign, numGPUs)
		if !ok {
			return "", "", 0
		}
		if len(gpus) >= numGPUs {
			return "", "tensor", 0
		}
		parts := make([]string, numGPUs)
		for i := range parts {
			parts[i] = "0"
		}
		for _, g := range gpus {
			if g >= 0 && g < numGPUs {
				parts[g] = "1"
			}
		}
		return strings.Join(parts, ","), "tensor", 0
	}

	// Parse the assignment to get GPU indices
	gpus := parseGPURange(assign)
	if len(gpus) == 0 {
		return "", "", 0
	}

	// Build tensor-split string: 1 for active GPUs, 0 for inactive
	parts := make([]string, numGPUs)
	for i := range parts {
		parts[i] = "0"
	}
	for _, g := range gpus {
		if g >= 0 && g < numGPUs {
			parts[g] = "1"
		}
	}

	return strings.Join(parts, ","), "layer", gpus[0]
}

// backendDevicePrefix maps a build profile backend to the device-name
// prefix llama.cpp registers for it ("ROCm0", "CUDA0", ...). Backends
// absent here (cpu; metal, which is single-device) have no addressable
// multi-GPU device names, so no device list is emitted and placement
// falls back to the zero-padded tensor-split.
var backendDevicePrefix = map[string]string{
	"rocm":   "ROCm",
	"cuda":   "CUDA",
	"vulkan": "Vulkan",
	"sycl":   "SYCL",
}

// SplitDeviceIndices returns the GPU indices carrying non-zero weight in
// a zero-padded tensor-split string ("1,1,0,0" → [0 1]), or nil when the
// split doesn't restrict anything — empty, or every entry non-zero.
func SplitDeviceIndices(tensorSplit string) []int {
	if tensorSplit == "" {
		return nil
	}
	parts := strings.Split(tensorSplit, ",")
	var active []int
	for i, p := range parts {
		p = strings.TrimSpace(p)
		if p != "" && p != "0" && p != "0.0" {
			active = append(active, i)
		}
	}
	if len(active) == 0 || len(active) == len(parts) {
		return nil
	}
	return active
}

// DeviceList renders GPU indices as llama.cpp device names for a
// backend: ("rocm", [0 1]) → "ROCm0,ROCm1". Empty when the backend has
// no addressable device names.
func DeviceList(backend string, gpus []int) string {
	prefix := backendDevicePrefix[backend]
	if prefix == "" || len(gpus) == 0 {
		return ""
	}
	names := make([]string, len(gpus))
	for i, g := range gpus {
		names[i] = fmt.Sprintf("%s%d", prefix, BackendDeviceIndex(backend, g))
	}
	return strings.Join(names, ",")
}

// BackendDeviceIndex maps a monitor GPU index to the device index a build
// backend uses for the same card. They are the same number: the monitor
// lists GPUs in the order nvidia-smi or rocm-smi reports them, CUDA runs
// with CUDA_DEVICE_ORDER=PCI_BUS_ID to match nvidia-smi, and ROCm
// enumerates in rocm-smi's order. Kept as one function so the router's
// device lists and the generation backends' device variables cannot
// drift apart.
//
// A ROCm process that is limited to particular cards does not use this
// number for HIP_VISIBLE_DEVICES. That process gets ROCR_VISIBLE_DEVICES
// from ROCmDeviceList, and HIP ordinals 0, 1, … of the filtered list.
//
// Vulkan has its own order, and lists cards the monitor does not, such as
// another vendor's. llama.cpp gets the monitor's GPUs in the monitor's
// order (vulkanDevicesEnv in internal/api), so Vulkan<N> is GPU N there. A
// generation backend finds its one card by PCI address (vulkanEnv in
// internal/generation), and uses this number only when that fails.
func BackendDeviceIndex(backend string, gpu int) int {
	return gpu
}

// ROCmDeviceList names cards for ROCR_VISIBLE_DEVICES. ids are KFD
// unique ids, 16 lower-case hex digits, in the order the process should
// see the cards. The result is GPU-<id>,GPU-<id>. HIP_VISIBLE_DEVICES
// stays 0, 1, … of that list: once ROCr has filtered the cards, ordinal
// 0 is the first id, and older HIP does not accept a GPU- name. ok is
// false when the list is empty or any id is not 16 lower-case hex
// digits, and the caller keeps the monitor ordinal it already used.
func ROCmDeviceList(ids []string) (string, bool) {
	if len(ids) == 0 {
		return "", false
	}
	names := make([]string, len(ids))
	for i, id := range ids {
		name, ok := rocmIdentity(id)
		if !ok {
			return "", false
		}
		names[i] = name
	}
	return strings.Join(names, ","), true
}

// rocmIdentity is ROCr's name for a KFD unique id.
func rocmIdentity(id string) (string, bool) {
	if len(id) != 16 {
		return "", false
	}
	for _, c := range id {
		if (c < '0' || c > '9') && (c < 'a' || c > 'f') {
			return "", false
		}
	}
	return "GPU-" + id, true
}

// gpuPlacementParams returns the flags that place a model onto its GPUs,
// shared by the preset INI and the EffectiveFlags preview.
//
// When the assignment restricts the model to a subset of GPUs and the
// backend has addressable device names, placement is expressed as a
// "device" list rather than a zero-padded tensor-split. A zero split
// entry only keeps weights off a GPU — llama.cpp still initializes every
// visible device, and under split-mode tensor the excluded GPUs are
// enrolled in the collective ops, spinning at full utilization and
// forcing the slow butterfly all-reduce fallback ("internal AllReduce
// init failed (n_devices != N?)"). A device list keeps them out of the
// instance entirely, which is also what lets another model run on them
// concurrently.
//
// With a device list llama-server renumbers the visible devices 0..N-1,
// so the padded split is trimmed to its active entries and main-gpu —
// always the first active GPU, which becomes index 0 — is omitted.
//
// A "custom" split is written as the user gave it, except that a share of
// nothing ("0,14,32") leaves that card out the same way. Backends without
// device names keep the padded-split emission.
func gpuPlacementParams(c *ModelConfig, backend string) []specParam {
	out := placementParams(c, backend)
	// The loop-core layout's moved blocks (see LoopLayoutApplies).
	if ot := loopOverride(c.LoopBlocks, backend); ot != "" {
		out = append(out, specParam{"override-tensor", ot})
	}
	return out
}

// placementParams is gpuPlacementParams without the loop-core layout's
// tensor overrides.
func placementParams(c *ModelConfig, backend string) []specParam {
	if c.GPUAssign != "" {
		if gpus := SplitDeviceIndices(c.TensorSplit); gpus != nil {
			if devices := DeviceList(backend, gpus); devices != "" {
				out := []specParam{{"device", devices}}
				if ts := trimSplit(c.TensorSplit, gpus); ts != "" {
					out = append(out, specParam{"tensor-split", ts})
				}
				if c.SplitMode != "" {
					out = append(out, specParam{"split-mode", c.SplitMode})
				}
				return out
			}
		}
	}
	var out []specParam
	if c.TensorSplit != "" {
		out = append(out, specParam{"tensor-split", c.TensorSplit})
	}
	if c.SplitMode != "" {
		out = append(out, specParam{"split-mode", c.SplitMode})
	}
	if c.MainGPU > 0 {
		out = append(out, specParam{"main-gpu", strconv.Itoa(c.MainGPU)})
	}
	return out
}

// GPUPlacementFlags returns the GPU placement flags for a model config,
// formatted as CLI flags ("--name value" pairs) ready to append to a
// llama.cpp command line.
//
// It is the exported CLI-formatted view of gpuPlacementParams: one
// placement implementation, three consumers. The preset emitter (INI)
// and the llama-server arg builder keep calling the unexported function
// with their own formatting; this wrapper serves the command-line
// callers (the capability-evaluation flag path, via
// evaluate.SnapshotSubset.PlacementFlags).
//
// Placement is computed from the full ModelConfig, not the benchmark
// ConfigSnapshot: the snapshot carries neither SplitMode nor MainGPU,
// so a swept gpu_assign only becomes a tensor-split through the
// merge-and-resolve the caller performs first.
func GPUPlacementFlags(c *ModelConfig, backend string) []string {
	params := gpuPlacementParams(c, backend)
	if len(params) == 0 {
		return nil
	}
	out := make([]string, 0, len(params)*2)
	for _, p := range params {
		out = append(out, "--"+p.Name, p.Value)
	}
	return out
}

// trimSplit keeps only the split entries at the given indices ("1,1,0,0"
// with [0 1] → "1,1"), matching the renumbering a device list applies.
func trimSplit(tensorSplit string, gpus []int) string {
	parts := strings.Split(tensorSplit, ",")
	out := make([]string, 0, len(gpus))
	for _, g := range gpus {
		if g < len(parts) {
			out = append(out, strings.TrimSpace(parts[g]))
		}
	}
	return strings.Join(out, ",")
}

// parseTensorAssign parses a "tensor-N" GPU assignment, returning N and
// whether the value was a valid tensor assignment (N > 0).
func parseTensorAssign(assign string) (int, bool) {
	var n int
	if _, err := fmt.Sscanf(assign, "tensor-%d", &n); err == nil && n > 0 {
		return n, true
	}
	return 0, false
}

// tensorAssignGPUs resolves either tensor form to GPU indices:
// "tensor-N" → the first N GPUs (legacy), "tensor:i,j" → the explicit
// set (used when an iGPU interrupts the discrete indices).
func tensorAssignGPUs(assign string, numGPUs int) ([]int, bool) {
	if rest, ok := strings.CutPrefix(assign, "tensor:"); ok {
		gpus := parseIntList(rest)
		return gpus, len(gpus) > 0
	}
	if n, ok := parseTensorAssign(assign); ok {
		if n > numGPUs {
			n = numGPUs
		}
		gpus := make([]int, n)
		for i := range gpus {
			gpus[i] = i
		}
		return gpus, true
	}
	return nil, false
}

// DeviceCountForConfig returns how many devices a config actually spreads
// the model over, which the VRAM estimate needs because graph scratch and
// driver overhead are charged per device rather than per model.
//
// numGPUs is what the host has; pass 0 when it is unknown, and an
// assignment that means "all of them" then resolves to one. That
// under-counts rather than over-counts, so a caller without the hardware
// figure gets an estimate that is too low — which is why the callers that
// can supply it do.
func DeviceCountForConfig(cfg *ModelConfig, numGPUs int) int {
	if cfg == nil {
		return max(1, numGPUs)
	}
	// An explicit split names its devices: the entries that get a non-zero
	// share are the ones holding anything.
	if ts := strings.TrimSpace(cfg.TensorSplit); ts != "" {
		n := 0
		for _, part := range strings.Split(ts, ",") {
			if v, err := strconv.ParseFloat(strings.TrimSpace(part), 64); err == nil && v > 0 {
				n++
			}
		}
		if n > 0 {
			return n
		}
	}
	switch {
	case strings.HasPrefix(cfg.GPUAssign, "tensor"):
		if gpus, ok := tensorAssignGPUs(cfg.GPUAssign, max(1, numGPUs)); ok && len(gpus) > 0 {
			return len(gpus)
		}
	case cfg.GPUAssign != "" && cfg.GPUAssign != "all" && cfg.GPUAssign != "custom":
		if gpus := parseIntList(cfg.GPUAssign); len(gpus) > 0 {
			return len(gpus)
		}
	}
	return max(1, numGPUs)
}

// DeviceIndicesForConfig returns the GPUs a config puts the model on, by
// index, following the same rules as DeviceCountForConfig. It returns
// nil when the config uses every GPU the host has (numGPUs of them).
func DeviceIndicesForConfig(cfg *ModelConfig, numGPUs int) []int {
	if cfg == nil {
		return nil
	}
	if ts := strings.TrimSpace(cfg.TensorSplit); ts != "" {
		var out []int
		for i, part := range strings.Split(ts, ",") {
			if v, err := strconv.ParseFloat(strings.TrimSpace(part), 64); err == nil && v > 0 {
				out = append(out, i)
			}
		}
		if len(out) > 0 {
			return out
		}
	}
	switch {
	case strings.HasPrefix(cfg.GPUAssign, "tensor"):
		if gpus, ok := tensorAssignGPUs(cfg.GPUAssign, max(1, numGPUs)); ok && len(gpus) > 0 && len(gpus) < numGPUs {
			return gpus
		}
	case cfg.GPUAssign != "" && cfg.GPUAssign != "all" && cfg.GPUAssign != "custom":
		if gpus := parseIntList(cfg.GPUAssign); len(gpus) > 0 {
			return gpus
		}
	}
	return nil
}

// AssignGPUsOutOfRange reports whether a GPU assignment references GPU
// indices this machine doesn't have. Used by the backup restore engine
// to detect configs imported from a box with more GPUs.
//
// The legacy "tensor-N" form must be checked with the unclamped
// parseTensorAssign — tensorAssignGPUs clamps N to numGPUs and would
// report "tensor-4" on a 2-GPU box as in range. Explicit-set and range
// forms are unclamped already, so their max referenced index is checked
// directly. "all", "custom", "" and unparseable values report false —
// they either adapt to any topology or are the caller's problem to
// warn about separately.
func AssignGPUsOutOfRange(assign string, numGPUs int) bool {
	if numGPUs <= 0 {
		return false
	}
	if n, ok := parseTensorAssign(assign); ok {
		return n > numGPUs
	}
	var gpus []int
	if rest, ok := strings.CutPrefix(assign, "tensor:"); ok {
		gpus = parseIntList(rest)
	} else {
		gpus = parseGPURange(assign)
	}
	for _, g := range gpus {
		if g >= numGPUs {
			return true
		}
	}
	return false
}

// parseIntList parses "0,2,3" into indices; nil on any invalid entry.
func parseIntList(s string) []int {
	var out []int
	for _, p := range strings.Split(s, ",") {
		var n int
		if _, err := fmt.Sscanf(strings.TrimSpace(p), "%d", &n); err != nil || n < 0 {
			return nil
		}
		out = append(out, n)
	}
	return out
}

// parseGPURange parses GPU assignment values like "0", "0-1", "2-3",
// or an explicit set like "0,2" (used when an iGPU interrupts the
// discrete indices) into indices.
func parseGPURange(assign string) []int {
	// Try single GPU: "0", "1", etc.
	if len(assign) == 1 && assign[0] >= '0' && assign[0] <= '9' {
		return []int{int(assign[0] - '0')}
	}

	// Explicit set: "0,2,3"
	if strings.Contains(assign, ",") {
		return parseIntList(assign)
	}

	// Try range: "0-1", "2-3", etc.
	var start, end int
	if n, _ := fmt.Sscanf(assign, "%d-%d", &start, &end); n == 2 && end >= start {
		gpus := make([]int, 0, end-start+1)
		for i := start; i <= end; i++ {
			gpus = append(gpus, i)
		}
		return gpus
	}

	return nil
}

// GPUAllocation describes one model's footprint per GPU.
type GPUAllocation struct {
	ModelID   string
	ModelName string
	GPUs      []int
	PerGPUGB  float64
	TotalGB   float64
	Color     string
	// Reserved marks memory held for a generation backend rather than an
	// LLM; the map draws it striped.
	Reserved bool
	// GPULoadGB is what each GPU holds, by index, when the model is split
	// unevenly (see CardLoadsMiB); nil means PerGPUGB on each of GPUs.
	GPULoadGB map[int]float64
}

// LoadOn is what the allocation puts on GPU g, in GiB.
func (a GPUAllocation) LoadOn(g int) float64 {
	if a.GPULoadGB != nil {
		return a.GPULoadGB[g]
	}
	return a.PerGPUGB
}

// allocationColors are the colors assigned to models in the GPU map.
var allocationColors = []string{
	"#4e79a7", "#f28e2b", "#e15759", "#76b7b2",
	"#59a14f", "#edc948", "#b07aa1", "#ff9da7",
	"#9c755f", "#bab0ac",
}

// AllocationColor is the GPU map's i-th color, repeating after the last.
// Entries numbered on from the LLMs' (len of ComputeAllocations' result)
// get colors of their own.
func AllocationColor(i int) string {
	return allocationColors[i%len(allocationColors)]
}

// ComputeAllocations builds the GPU allocation list from enabled models.
// Uses peak VRAM (weights + KV cache at the configured context size and KV
// quantization) so the map reflects actual fit when a model is loaded.
// Each model is spread evenly over its GPUs; ComputeAllocationsOn follows
// the split a launch writes.
func ComputeAllocations(modelList []*Model, configs map[string]*ModelConfig, numGPUs int) []GPUAllocation {
	return ComputeAllocationsOn(modelList, configs, CardRoom{Shared: make([]int, max(numGPUs, 0))})
}

// ComputeAllocationsOn is ComputeAllocations on cards with room budgets
// (GPUMiB): a model the launch splits by the cards' room (CardLoadsMiB) is
// shown with each card's own share.
func ComputeAllocationsOn(modelList []*Model, configs map[string]*ModelConfig, room CardRoom) []GPUAllocation {
	numGPUs := len(room.Shared)
	if numGPUs <= 0 {
		return nil
	}

	var allocs []GPUAllocation
	colorIdx := 0

	for _, m := range modelList {
		cfg, ok := configs[m.ID]
		if !ok || !cfg.Enabled || m.IsDraftHead() {
			continue
		}

		totalGB := VRAMEstimateForConfig(m, cfg)
		gpus := resolveModelGPUs(cfg, numGPUs)
		perGPU := totalGB
		if len(gpus) > 0 {
			perGPU = totalGB / float64(len(gpus))
		}

		a := GPUAllocation{
			ModelID:   m.ID,
			ModelName: ShortModelName(m.ModelID),
			GPUs:      gpus,
			PerGPUGB:  perGPU,
			TotalGB:   totalGB,
			Color:     allocationColors[colorIdx%len(allocationColors)],
		}
		gpuMiB := room.For(m, cfg)
		if MoESplitConfig(cfg, m, gpuMiB) != cfg || splitWeights(cfg.TensorSplit, numGPUs) != nil {
			// The shares count a compute buffer and overhead on every card
			// the model spans, so they add up to more than the one-card
			// estimate; the total shown is what the cards hold.
			a.GPULoadGB, a.TotalGB = map[int]float64{}, 0
			for g, mib := range CardLoadsMiB(m, cfg, gpuMiB) {
				a.GPULoadGB[g] = float64(mib) / 1024
				a.TotalGB += float64(mib) / 1024
			}
		}
		allocs = append(allocs, a)
		colorIdx++
	}

	return allocs
}

// AssignedModelGPUs returns the GPU indices a model config places the
// model on — the exported face of resolveModelGPUs for callers outside
// the package (e.g. the iGPU assignment warning).
func AssignedModelGPUs(cfg *ModelConfig, numGPUs int) []int {
	return resolveModelGPUs(cfg, numGPUs)
}

// resolveModelGPUs determines which GPUs a model is assigned to.
func resolveModelGPUs(cfg *ModelConfig, numGPUs int) []int {
	if strings.HasPrefix(cfg.GPUAssign, "tensor") && cfg.GPUAssign != "tensor" {
		if gpus, ok := tensorAssignGPUs(cfg.GPUAssign, numGPUs); ok {
			return gpus
		}
	}

	if cfg.GPUAssign != "" && cfg.GPUAssign != "all" && cfg.GPUAssign != "custom" {
		if gpus := parseGPURange(cfg.GPUAssign); len(gpus) > 0 {
			return gpus
		}
	}

	// A custom split with a share of nothing leaves that card out.
	if cfg.GPUAssign == "custom" {
		if gpus := SplitDeviceIndices(cfg.TensorSplit); gpus != nil {
			return gpus
		}
	}

	// "all", "custom" over every card, or default: assume all GPUs
	all := make([]int, numGPUs)
	for i := range all {
		all[i] = i
	}
	return all
}

// ShortModelName extracts a short display name from a model ID like
// "org/repo-GGUF": the base name OrgAndBase gives, without the org.
func ShortModelName(modelID string) string {
	_, base := (&Model{ModelID: modelID}).OrgAndBase()
	return base
}

// GPUAssignLabel returns a short human-readable label for a GPU assignment.
func GPUAssignLabel(assign string) string {
	switch {
	case assign == "" || assign == "all":
		return "all gpus"
	case assign == "custom":
		return "custom"
	case strings.HasPrefix(assign, "tensor-"):
		return "tp:" + strings.TrimPrefix(assign, "tensor-")
	case strings.HasPrefix(assign, "tensor:"):
		return "tp:" + strings.TrimPrefix(assign, "tensor:")
	default:
		return "gpu:" + assign
	}
}

// MarkRecommended marks the best GPU option: fewest GPUs where the model
// weights fit, preferring least-allocated GPUs. Does not disable any options
// since the router dynamically loads/unloads models — all enabled models
// won't be loaded simultaneously.
func MarkRecommended(options []GPUOption, modelVRAMGB float64, perGPUGB float64, existing []GPUAllocation) {
	if len(options) == 0 || perGPUGB <= 0 {
		return
	}

	// Calculate current weights usage per GPU
	gpuUsed := make(map[int]float64)
	for _, a := range existing {
		for _, g := range a.GPUs {
			gpuUsed[g] += a.LoadOn(g)
		}
	}

	bestIdx := -1
	bestScore := -1.0

	for i := range options {
		opt := &options[i]
		if opt.Value == "custom" || opt.Disabled {
			continue
		}
		// Never recommend a placement touching an iGPU: it shares system
		// RAM, and the default build excludes its kernels entirely.
		if opt.IncludesIGPU {
			continue
		}

		gpuCount := len(opt.GPUs)
		if gpuCount == 0 {
			continue
		}

		perGPUNeed := modelVRAMGB / float64(gpuCount)

		// Check if model weights fit on these GPUs
		fits := true
		totalFree := 0.0
		for _, g := range opt.GPUs {
			free := perGPUGB - gpuUsed[g]
			if free < perGPUNeed {
				fits = false
			}
			totalFree += free
		}

		if !fits {
			continue
		}

		// Score: prefer fewer GPUs, then more free space
		score := totalFree - float64(gpuCount)*100 // heavily penalize more GPUs
		if bestIdx == -1 || score > bestScore {
			bestScore = score
			bestIdx = i
		}
	}

	if bestIdx >= 0 {
		options[bestIdx].Recommend = true
	}
}
