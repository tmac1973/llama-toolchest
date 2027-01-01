package api

import (
	"encoding/json"
	"fmt"
	"net/http"

	"github.com/tmac1973/llama-toolchest/internal/monitor"
)

func (s *Server) handleMonitorStream(w http.ResponseWriter, r *http.Request) {
	sse, err := NewSSEWriter(w, r.Context())
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}

	ch := s.monitor.Subscribe()
	defer s.monitor.Unsubscribe(ch)

	// Send current state immediately
	data, _ := json.Marshal(s.monitor.Current())
	sse.SendEvent("metrics", string(data))

	for {
		select {
		case m, ok := <-ch:
			if !ok {
				return
			}
			data, _ := json.Marshal(m)
			sse.SendEvent("metrics", string(data))
		case <-r.Context().Done():
			return
		}
	}
}

func (s *Server) handleMonitorStatus(w http.ResponseWriter, r *http.Request) {
	m := s.monitor.Current()

	if isHTMX(r) {
		respondHTML(w)
		data := monitorBarData(m)
		data.Map = s.sidebarMapData(m)
		s.renderPartial(w, "monitor_bar", data)
		return
	}

	respondJSON(w, m)
}

// monitorBarGPU holds precomputed GPU display values for the template.
type monitorBarGPU struct {
	Index       int
	Name        string
	UtilPercent int
	VRAMPercent int
	VRAMGB      string
	Details     string
	Link        *monitor.PCIeLink
}

// monitorBar is the monitor_bar template's data.
type monitorBar struct {
	// Map is what is on the GPUs now, drawn above the meters.
	Map        sidebarMap
	GPUs       []monitorBarGPU
	CPUPercent float64
	RAMPercent int
	RAMGB      string
	// VRAMSum is used/total VRAM of all GPUs together, for the phone's
	// one-line summary. Empty when there is no GPU.
	VRAMSum string
}

// monitorBarData prepares monitor metrics for the monitor_bar template.
func monitorBarData(m monitor.Metrics) monitorBar {
	gpus := make([]monitorBarGPU, len(m.GPU))
	var vramUsed, vramTotal int
	for i, gpu := range m.GPU {
		vramUsed += gpu.VRAMUsedMiB
		vramTotal += gpu.VRAMTotalMiB
		vramPct := 0
		if gpu.VRAMTotalMiB > 0 {
			vramPct = gpu.VRAMUsedMiB * 100 / gpu.VRAMTotalMiB
		}
		details := fmt.Sprintf("%d°C", gpu.TempC)
		if gpu.PowerW > 0 {
			details += fmt.Sprintf(" · %.0fW", gpu.PowerW)
		}
		// Each value is joined to its unit with a non-breaking space, so
		// the narrow sidebar wraps the line between values, never inside
		// one ("1603" on one line and "RPM" on the next).
		switch {
		case !gpu.HasFan:
		case gpu.FanPercent == 0 && gpu.FanRPM == 0:
			// Many cards stop their fans while they are cool.
			details += " · Fan\u00a0stopped"
		default:
			details += fmt.Sprintf(" · Fan\u00a0%d%%", gpu.FanPercent)
			if gpu.FanRPM > 0 {
				details += fmt.Sprintf(" · %d\u00a0RPM", gpu.FanRPM)
			}
		}
		gpus[i] = monitorBarGPU{
			Index:       gpu.Index,
			Name:        gpu.Name,
			UtilPercent: gpu.UtilPercent,
			VRAMPercent: vramPct,
			VRAMGB:      fmt.Sprintf("%.1f/%.1fGiB", float64(gpu.VRAMUsedMiB)/1024, float64(gpu.VRAMTotalMiB)/1024),
			Details:     details,
			Link:        gpu.PCIe,
		}
	}
	ramPct := 0
	if m.Memory.TotalMiB > 0 {
		ramPct = m.Memory.UsedMiB * 100 / m.Memory.TotalMiB
	}
	vramSum := ""
	if vramTotal > 0 {
		vramSum = fmt.Sprintf("%.1f/%.1fGiB", float64(vramUsed)/1024, float64(vramTotal)/1024)
	}
	return monitorBar{
		VRAMSum:    vramSum,
		GPUs:       gpus,
		CPUPercent: m.CPU.UsagePercent,
		RAMPercent: ramPct,
		RAMGB:      fmt.Sprintf("%.1f/%.1fGiB", float64(m.Memory.UsedMiB)/1024, float64(m.Memory.TotalMiB)/1024),
	}
}
