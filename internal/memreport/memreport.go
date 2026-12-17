// Package memreport parses the per-buffer memory report llama.cpp prints
// while loading a model, which is the only place the split between model
// weights, KV cache, recurrent state and compute buffers is stated.
//
// The report appears at log verbosity 4 and above (LLAMA_ARG_LOG_VERBOSITY,
// a curated runtime-env option). At the default of 3 llama.cpp emits
// warnings from its core library but not these INFO lines, so nothing here
// will match. See plan/ple-vram-findings.md for why the split matters: the
// VRAM estimate is currently accurate on one model only because a large
// over-count of weights cancels a large under-count of everything else,
// and separating the terms is what makes that testable.
package memreport

import (
	"regexp"
	"strconv"
	"strings"
)

// Kind is the sort of allocation a buffer holds.
type Kind string

const (
	KindModel     Kind = "model"     // weights
	KindKV        Kind = "kv"        // attention KV cache
	KindRecurrent Kind = "recurrent" // recurrent/linear-attention state
	KindCompute   Kind = "compute"   // scratch for the graph
	KindOutput    Kind = "output"    // logits
	KindMoECache  Kind = "moe-cache" // GPU cache of experts kept in system memory (--moe-cache-mib)
	// KindHidden is a copy of the target's hidden states that a drafter
	// reads on the GPU: the layer inputs DFlash reads, the h_nextn rows
	// MTP reads. Sized by the batch like compute, but llama.cpp frees and
	// allocates it again whenever the captured layers change, so a later
	// line replaces the earlier one (see Report.add).
	KindHidden Kind = "hidden"
)

// Entry is one "<device> <kind> buffer size = N MiB" observation.
type Entry struct {
	// Instance is the port llama.cpp's router prefixes onto lines from
	// the model instance that is doing the loading — the router logs
	// "[%5d] " with the child's port, not its pid. Empty for lines the
	// router itself emitted. Reports from concurrently loading models
	// interleave in one stream, so this is what separates them. The
	// router states which model holds a port when it spawns the
	// instance; Collector reads both and pairs them up.
	Instance string
	// Category is the llama.cpp function that logged the line
	// (load_tensors, llama_kv_cache, sched_reserve, ...). Kept because
	// the same Kind is reported by more than one of them.
	Category string
	Device   string
	Kind     Kind
	MiB      float64
}

// OnGPU reports whether the device holds accelerator memory.
//
// Host buffers are named for the CPU: "CPU", "CPU_Mapped" (weights left
// in the mmap rather than copied), and the pinned staging buffers each
// backend names "<backend>_Host" — ROCm_Host, CUDA_Host. Everything else
// is a device: ROCm0, CUDA1, Vulkan0, and "Meta()", which is what
// llama.cpp calls the aggregate when one logical device spans several
// cards.
func (e Entry) OnGPU() bool { return !isHostDevice(e.Device) }

// IsAggregate reports whether the device is llama.cpp's stand-in for
// several cards addressed as one, which is what a tensor-parallel split
// produces.
//
// This matters because buffer sizes reported against an aggregate are
// PER UNDERLYING CARD, not totals. A 29.30 GiB model split across four
// cards reports 7041.71 MiB of Meta() weights; multiplying by four and
// adding the host-mapped remainder is what reconciles with the file.
// Reading those figures as totals under-counts a tensor-parallel load by
// the number of cards it spans.
func (e Entry) IsAggregate() bool { return strings.HasPrefix(e.Device, "Meta(") }

func isHostDevice(device string) bool {
	return device == "CPU" ||
		strings.HasPrefix(device, "CPU_") ||
		strings.HasSuffix(device, "_Host")
}

// lineRE matches an optional "[port] " prefix, llama.cpp's timestamp and
// level, the logging function, and then the buffer report itself. The
// device name is deliberately \S+ rather than a list: "Meta()" carries
// parentheses and backend names grow, so an allowlist would silently
// drop the very numbers this exists to collect.
//
// The prefix allows leading spaces because the router writes it with
// "[%5d] ": a port below 10000 arrives padded, and a prefix that failed
// to match would drop the line entirely rather than merely lose its
// instance.
//
// "rotation" is the KV cache's rotation constants (init_rotation), kept
// beside the cache it belongs to; "layer input" and "h_nextn" are the
// hidden-state copies of KindHidden. A name missing from this list drops
// its line, and the report then undercounts the card without saying so.
var lineRE = regexp.MustCompile(
	`^(?:\[\s*(\d+)\] )?[\d.]+ [A-Z] (\w+):\s+(\S+)\s+(model|KV|compute|output|rotation|layer input|h_nextn)\s+buffer size\s*=\s*([\d.]+)\s*MiB`)

// recurrentRE is separate because llama.cpp spells recurrent state "RS"
// in the buffer line while naming the function llama_memory_recurrent.
var recurrentRE = regexp.MustCompile(
	`^(?:\[\s*(\d+)\] )?[\d.]+ [A-Z] (\w+):\s+(\S+)\s+RS\s+buffer size\s*=\s*([\d.]+)\s*MiB`)

// moeCacheRE matches the line llama.cpp writes for each device's MoE
// cache, which is not a buffer line:
//
//	0.14.275.900 I impl:      CUDA0 MoE cache size =  2048.00 MiB for 46000.00 MiB of host experts
//
// The function name is whatever the cache's constructor is called, so it
// is matched as any word, as in lineRE.
var moeCacheRE = regexp.MustCompile(
	`^(?:\[\s*(\d+)\] )?[\d.]+ [A-Z] (\w+):\s+(\S+)\s+MoE cache size\s*=\s*([\d.]+)\s*MiB`)

// Marker is a line that tells which allocation the compute lines after
// it belong to.
type Marker int

const (
	MarkerNone Marker = iota
	// MarkerContext is a llama.cpp context starting: the model's own,
	// then the draft context's when speculative decoding is on. Each
	// context has compute buffers of its own.
	MarkerContext
	// MarkerReserve is a context reserving its compute buffers, which
	// it does once while loading and again whenever a setting changes the
	// graph's shape, even while serving (a request's sampler, the MTP
	// drafter's embeddings). A later reservation replaces the earlier
	// buffers rather than adding to them.
	MarkerReserve
	// MarkerShared is a draft context taking its target's compute
	// buffers (llama.cpp b13338, #34202). Its compute lines then report
	// the shared buffers, which hold the larger of the two graphs: what
	// the draft adds is only its excess over the target's.
	MarkerShared
)

// markerRE matches the marker lines, with the same prefix as lineRE.
var markerRE = regexp.MustCompile(
	`^(?:\[\s*(\d+)\] )?[\d.]+ [A-Z] \w+:\s+(constructing llama_context|reserving \.\.\.|sharing the compute buffers of the parent context)`)

// ParseMarker reports whether a line is a Marker, and the instance that
// logged it.
func ParseMarker(line string) (instance string, mk Marker) {
	line = strings.TrimPrefix(line, "data: ")
	if !strings.Contains(line, "constructing llama_context") && !strings.Contains(line, "reserving ...") &&
		!strings.Contains(line, "sharing the compute buffers") {
		return "", MarkerNone
	}
	m := markerRE.FindStringSubmatch(line)
	if m == nil {
		return "", MarkerNone
	}
	switch m[2] {
	case "reserving ...":
		return m[1], MarkerReserve
	case "constructing llama_context":
		return m[1], MarkerContext
	}
	return m[1], MarkerShared
}

// ParseLine extracts one entry, reporting false for any line that is not
// a buffer report — which is the overwhelming majority of the stream.
func ParseLine(line string) (Entry, bool) {
	line = strings.TrimPrefix(line, "data: ")
	if strings.Contains(line, "MoE cache size") {
		m := moeCacheRE.FindStringSubmatch(line)
		if m == nil {
			return Entry{}, false
		}
		mib, err := strconv.ParseFloat(m[4], 64)
		if err != nil {
			return Entry{}, false
		}
		return Entry{Instance: m[1], Category: m[2], Device: m[3], Kind: KindMoECache, MiB: mib}, true
	}
	if !strings.Contains(line, "buffer size") {
		return Entry{}, false
	}
	if m := lineRE.FindStringSubmatch(line); m != nil {
		mib, err := strconv.ParseFloat(m[5], 64)
		if err != nil {
			return Entry{}, false
		}
		kind := KindModel
		switch m[4] {
		case "KV", "rotation":
			kind = KindKV
		case "compute":
			kind = KindCompute
		case "output":
			kind = KindOutput
		case "layer input", "h_nextn":
			kind = KindHidden
		}
		return Entry{Instance: m[1], Category: m[2], Device: m[3], Kind: kind, MiB: mib}, true
	}
	if m := recurrentRE.FindStringSubmatch(line); m != nil {
		mib, err := strconv.ParseFloat(m[4], 64)
		if err != nil {
			return Entry{}, false
		}
		return Entry{Instance: m[1], Category: m[2], Device: m[3], Kind: KindRecurrent, MiB: mib}, true
	}
	return Entry{}, false
}

// ScaleAggregates returns a copy with every aggregate-device entry
// multiplied by cards, turning per-card figures into totals.
//
// The log never states how many cards an aggregate spans, so the caller
// supplies it from the model's GPU assignment. Passing 1, or calling
// nothing at all, leaves a tensor-parallel report under-counted; passing
// a count for a report that has no aggregate entries is harmless.
func (r Report) ScaleAggregates(cards int) Report {
	if cards <= 1 {
		return r
	}
	out := Report{Entries: make([]Entry, len(r.Entries))}
	copy(out.Entries, r.Entries)
	for i := range out.Entries {
		if out.Entries[i].IsAggregate() {
			out.Entries[i].MiB *= float64(cards)
		}
	}
	return out
}

// Report collects the entries seen for one model load.
type Report struct {
	Entries []Entry
}

// Add parses a log line and keeps it when it is a buffer report.
func (r *Report) Add(line string) bool {
	e, ok := ParseLine(line)
	if ok {
		r.add(e)
	}
	return ok
}

// add keeps an entry. A hidden-state buffer replaces the one the same
// instance last logged under the same function and device: llama.cpp
// frees the old buffer before allocating the new one, once for every
// layer DFlash starts capturing, so summing them would count the buffer
// once per layer.
func (r *Report) add(e Entry) {
	if e.Kind == KindHidden {
		for i := len(r.Entries) - 1; i >= 0; i-- {
			p := r.Entries[i]
			if p.Kind == KindHidden && p.Instance == e.Instance && p.Category == e.Category && p.Device == e.Device {
				// A fresh slice, not a write in place: Collector.Latest
				// hands out copies that share this one's array.
				entries := append([]Entry(nil), r.Entries...)
				entries[i] = e
				r.Entries = entries
				return
			}
		}
	}
	r.Entries = append(r.Entries, e)
}

// ForInstance returns the entries a single model instance logged, keyed
// by the port in Entry.Instance. The router interleaves output from every
// child, so totals taken without this are the sum of whatever happened to
// be loading.
func (r Report) ForInstance(port string) Report {
	var out Report
	for _, e := range r.Entries {
		if e.Instance == port {
			out.Entries = append(out.Entries, e)
		}
	}
	return out
}

// Instances lists the instance ports present, in first-seen order.
func (r Report) Instances() []string {
	seen := map[string]bool{}
	var out []string
	for _, e := range r.Entries {
		if !seen[e.Instance] {
			seen[e.Instance] = true
			out = append(out, e.Instance)
		}
	}
	return out
}

// SumMiB totals every entry matching the filter.
//
// Summing is right for weights, KV and recurrent state: each line is a
// distinct allocation on a distinct device. For compute buffers it is
// right across contexts (the model's and a draft context's are separate
// allocations) but not across one context's reservations, where a later
// one replaces the earlier buffers. The Collector keeps only each
// context's first reservation, so its reports can be summed; a Report
// filled with Add keeps every compute line, and MaxComputeMiB is the other
// reading of it.
func (r Report) SumMiB(match func(Entry) bool) float64 {
	var total float64
	for _, e := range r.Entries {
		if match == nil || match(e) {
			total += e.MiB
		}
	}
	return total
}

// ByKind totals each kind, summing.
func (r Report) ByKind() map[Kind]float64 {
	out := map[Kind]float64{}
	for _, e := range r.Entries {
		out[e.Kind] += e.MiB
	}
	return out
}

// ByDevice totals each device, summing.
func (r Report) ByDevice() map[string]float64 {
	out := map[string]float64{}
	for _, e := range r.Entries {
		out[e.Device] += e.MiB
	}
	return out
}

// MaxComputeMiB totals the largest compute reservation seen per device,
// the reading in which repeated reserves share one buffer rather than
// each adding to the footprint. See SumMiB for why both exist.
func (r Report) MaxComputeMiB(onGPU bool) float64 {
	peak := map[string]float64{}
	for _, e := range r.Entries {
		if e.Kind != KindCompute || e.OnGPU() != onGPU {
			continue
		}
		if e.MiB > peak[e.Device] {
			peak[e.Device] = e.MiB
		}
	}
	var total float64
	for _, v := range peak {
		total += v
	}
	return total
}

// GPUMiB is everything allocated on an accelerator, the figure a VRAM
// estimate is trying to predict. compute uses whichever aggregation the
// caller asks for, since that is the open question.
func (r Report) GPUMiB(sumCompute bool) float64 {
	var total float64
	for _, e := range r.Entries {
		if !e.OnGPU() || (e.Kind == KindCompute && !sumCompute) {
			continue
		}
		total += e.MiB
	}
	if !sumCompute {
		total += r.MaxComputeMiB(true)
	}
	return total
}

// HostMiB is everything allocated in system memory: weights left mapped,
// pinned staging buffers, and any layer that did not fit a device.
func (r Report) HostMiB(sumCompute bool) float64 {
	var total float64
	for _, e := range r.Entries {
		if e.OnGPU() || (e.Kind == KindCompute && !sumCompute) {
			continue
		}
		total += e.MiB
	}
	if !sumCompute {
		total += r.MaxComputeMiB(false)
	}
	return total
}
