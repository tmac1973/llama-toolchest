package api

import (
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/tmac1973/llama-toolchest/internal/models"
	"github.com/tmac1973/llama-toolchest/internal/monitor"
)

// The sidebar's map shows only what is on the GPUs now: a loaded LLM on
// each card it spans, a running backend, and a stopped backend's
// reservation, but not an enabled LLM that is not loaded. A GPU with
// nothing on it still gets its bar, an empty one.
func TestSidebarMapShowsOnlyWhatIsOnTheGPUs(t *testing.T) {
	gpus := []monitor.GPUInfo{
		{Index: 0, VRAMTotalMiB: 16384},
		{Index: 1, VRAMTotalMiB: 16384},
		{Index: 2, VRAMTotalMiB: 16384},
	}
	allocs := []models.GPUAllocation{
		{ModelID: "qwen", ModelName: "Qwen3-30B", GPUs: []int{0, 1}, PerGPUGB: 8, TotalGB: 16, Color: "#111111"},
		{ModelID: "gemma", ModelName: "gemma-3", GPUs: []int{2}, PerGPUGB: 4, TotalGB: 4, Color: "#222222"},
		{ModelID: "gen:sd", ModelName: "sd (reserved)", GPUs: []int{1}, PerGPUGB: 4, TotalGB: 4, Color: "#333333", Reserved: true},
		{ModelID: "gen:ace", ModelName: "ace (reserved)", GPUs: []int{0}, PerGPUGB: 2, TotalGB: 2, Color: "#444444", Reserved: true},
	}
	got := buildSidebarMap(gpus, allocs, map[string]string{"qwen": "loaded"}, map[string]bool{"gen:sd": true})

	if len(got.GPUs) != 3 || got.GPUs[2].Index != 2 || len(got.GPUs[2].Segments) != 0 {
		t.Fatalf("bars = %+v, want all three GPUs, GPU 2 empty (gemma on it is not loaded)", got.GPUs)
	}
	g0 := got.GPUs[0].Segments
	if len(g0) != 2 || g0[0].Name != "Qwen3-30B" || g0[0].Kind != sidebarLLM || g0[0].WidthPct != 50 ||
		g0[1].Name != "ace" || g0[1].Kind != sidebarStopped {
		t.Errorf("GPU 0 = %+v, want Qwen at 50%% and ace's reservation outlined", g0)
	}
	g1 := got.GPUs[1].Segments
	if len(g1) != 2 || g1[1].Name != "sd" || g1[1].Kind != sidebarGen || g1[1].WidthPct != 25 {
		t.Errorf("GPU 1 = %+v, want Qwen and the running sd at 25%%", g1)
	}
	if !strings.Contains(g1[1].Title, "running") || !strings.Contains(g0[1].Title, "stopped") {
		t.Errorf("tooltips = %q, %q; want each to say whether the backend runs", g1[1].Title, g0[1].Title)
	}
	var names []string
	for _, e := range got.Legend {
		names = append(names, e.Name)
	}
	if strings.Join(names, ",") != "Qwen3-30B,sd,ace" {
		t.Errorf("legend = %v, want the loaded LLM and both backends", names)
	}

	// A model still loading is drawn apart from a loaded one, and its
	// legend entry says so: the card holds its planned size only once the
	// weights are read.
	loading := buildSidebarMap(gpus, allocs[:1], map[string]string{"qwen": "loading"}, nil)
	if seg := loading.GPUs[0].Segments[0]; seg.Kind != sidebarLoading || loading.Legend[0].Name != "Qwen3-30B (loading)" {
		t.Errorf("loading model = %+v, legend %q; want the loading kind and a legend that says so", seg, loading.Legend[0].Name)
	}

	if m := buildSidebarMap(gpus, allocs[:2], nil, nil); len(m.GPUs) != 3 || len(m.Legend) != 0 ||
		len(m.GPUs[0].Segments)+len(m.GPUs[1].Segments)+len(m.GPUs[2].Segments) != 0 {
		t.Errorf("nothing loaded gave %+v, want three empty bars and no legend", m)
	}

	// A custom split that gives a card no share ("1,1,0", as
	// Autoconfigure writes when it is told to use two of three cards)
	// draws nothing on that card.
	split := []models.GPUAllocation{{ModelID: "qwen", ModelName: "Qwen3-30B", GPUs: []int{0, 1, 2},
		GPULoadGB: map[int]float64{0: 8, 1: 8}, TotalGB: 16, Color: "#111111"}}
	if m := buildSidebarMap(gpus, split, map[string]string{"qwen": "loaded"}, nil); len(m.GPUs[2].Segments) != 0 {
		t.Errorf("GPU 2 = %+v, want nothing on a card with no share of the split", m.GPUs[2].Segments)
	}
}

// Fork and Radiance instances are on the map only while they run, so
// the map draws them as running backends, not as stopped ones that
// eviction would leave out.
func TestSidebarMapShowsWholeGPUInstancesRunning(t *testing.T) {
	gpus := []monitor.GPUInfo{{Index: 0, VRAMTotalMiB: 32768}, {Index: 1, VRAMTotalMiB: 32768}}
	allocs := []models.GPUAllocation{
		{ModelID: "gen:sd", ModelName: "sd (reserved)", GPUs: []int{0}, PerGPUGB: 4, TotalGB: 4, Reserved: true},
		{ModelID: "fork:avalon", ModelName: "avalon (fork, whole GPU)", GPUs: []int{0}, GPULoadGB: map[int]float64{0: 32}, TotalGB: 32, Reserved: true},
		{ModelID: "radiance:qwen4", ModelName: "qwen4 (Radiance, whole GPU)", GPUs: []int{1}, GPULoadGB: map[int]float64{1: 32}, TotalGB: 32, Reserved: true},
	}
	running := map[string]bool{"gen:sd": false}
	markWholeGPURunning(allocs, running)
	if running["gen:sd"] || !running["fork:avalon"] || !running["radiance:qwen4"] {
		t.Fatalf("running = %v, want the fork and Radiance instances only", running)
	}
	got := buildSidebarMap(gpus, allocs, nil, running)
	g0, g1 := got.GPUs[0].Segments, got.GPUs[1].Segments
	if len(g0) != 2 || g0[0].Kind != sidebarStopped || g0[1].Kind != sidebarGen || !strings.Contains(g0[1].Title, "fork instance, running") {
		t.Errorf("GPU 0 = %+v, want the stopped sd and the running fork", g0)
	}
	if len(g1) != 1 || g1[0].Kind != sidebarGen || g1[0].WidthPct != 100 || !strings.Contains(g1[0].Title, "Radiance instance, running") {
		t.Errorf("GPU 1 = %+v, want the running Radiance instance on the whole card", g1)
	}
}

// While a benchmark or Autoconfigure test load runs a model under its own
// config, the map places the model by that config, not the saved one.
func TestSidebarMapUsesJobConfig(t *testing.T) {
	s := batchMatrixServer(t, models.ModelConfig{GPUAssign: "all"})
	s.env = newJobEnv(s)
	s.env.jobConfigs = map[string]*models.ModelConfig{"m": {Enabled: true, GPUAssign: "0,1"}}

	saved := s.gpuMapAllocations(3, nil)
	job := s.gpuMapAllocations(3, s.env.jobRouterOptions().overrides)
	if len(saved) != 1 || len(saved[0].GPUs) != 3 {
		t.Fatalf("saved = %+v, want the model on all three GPUs", saved)
	}
	if len(job) != 1 || len(job[0].GPUs) != 2 || job[0].GPUs[1] != 1 {
		t.Errorf("under the job = %+v, want the model on GPU 0 and 1", job)
	}
}

// The template draws each kind with its own class and keeps the color in
// the style, so the outline of a stopped backend has its color too.
func TestSidebarMapRenders(t *testing.T) {
	s := newTestServer(t)
	data := monitorBar{Map: buildSidebarMap(
		[]monitor.GPUInfo{{Index: 0, VRAMTotalMiB: 16384}},
		[]models.GPUAllocation{
			{ModelID: "qwen", ModelName: "Qwen3-30B", GPUs: []int{0}, PerGPUGB: 8, TotalGB: 8, Color: "#4e79a7"},
			{ModelID: "gen:ace", ModelName: "ace (reserved)", GPUs: []int{0}, PerGPUGB: 2, TotalGB: 2, Color: "#f28e2b", Reserved: true},
		},
		map[string]string{"qwen": "loading"}, nil)}
	rec := httptest.NewRecorder()
	s.renderPartial(rec, "monitor_bar", data)
	out := rec.Body.String()
	for _, want := range []string{
		"On the GPUs",
		`style="width:50.0%;background-color:#4e79a7;--side-map-color:#4e79a7;"`,
		`class="side-map-stopped"`,
		`class="side-map-loading"`,
		`side-map-key side-map-loading`,
		"Qwen3-30B (loading)",
		"Qwen3-30B: about 8.0 GiB on GPU 0 (LLM, loading: the planned size; the VRAM bars below fill up as it loads)",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("output lacks %q:\n%s", want, out)
		}
	}

	rec = httptest.NewRecorder()
	s.renderPartial(rec, "monitor_bar", monitorBar{})
	if strings.Contains(rec.Body.String(), "On the GPUs") {
		t.Error("a map with no GPUs still drew its heading")
	}

	rec = httptest.NewRecorder()
	s.renderPartial(rec, "monitor_bar", monitorBar{Map: buildSidebarMap(
		[]monitor.GPUInfo{{Index: 0, VRAMTotalMiB: 16384}}, nil, nil, nil)})
	if out := rec.Body.String(); !strings.Contains(out, "On the GPUs") || !strings.Contains(out, `title="Nothing on GPU0"`) ||
		strings.Contains(out, "side-map-legend") {
		t.Errorf("an empty GPU should draw an empty bar and no legend:\n%s", out)
	}
}

func TestMonitorSummaryLine(t *testing.T) {
	s := newTestServer(t)
	data := monitorBarData(monitor.Metrics{
		GPU: []monitor.GPUInfo{
			{Index: 0, VRAMUsedMiB: 4096, VRAMTotalMiB: 16384},
			{Index: 1, VRAMUsedMiB: 1024, VRAMTotalMiB: 16384},
		},
		CPU:    monitor.CPUInfo{UsagePercent: 6.4},
		Memory: monitor.MemoryInfo{UsedMiB: 20480, TotalMiB: 65536},
	})
	rec := httptest.NewRecorder()
	s.renderPartial(rec, "monitor_bar", data)
	want := "VRAM 5.0/32.0GiB · CPU 6% · RAM 20.0/64.0GiB"
	if !strings.Contains(rec.Body.String(), want) {
		t.Errorf("summary line lacks %q:\n%s", want, rec.Body.String())
	}

	rec = httptest.NewRecorder()
	s.renderPartial(rec, "monitor_bar", monitorBarData(monitor.Metrics{}))
	if !strings.Contains(rec.Body.String(), `<p class="monitor-summary" hidden>CPU 0% · RAM `) {
		t.Errorf("summary on a machine with no GPU does not start with CPU:\n%s", rec.Body.String())
	}
}
