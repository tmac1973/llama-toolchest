package benchmark

import (
	"cmp"
	"context"
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/tmac1973/llama-toolchest/internal/monitor"
)

// fakeInstances is the fork, Radiance, Basalt and Strata side of fakeEnv.
type fakeInstances struct {
	proxyURL, proxyKey string
	// running lists the instances (by instanceKey) that were running
	// before the job.
	running map[string]bool
	// startErr fails StartInstance for an instance key; startedThenErr
	// reports it as started anyway.
	startErr       map[string]error
	startedThenErr bool
	// failOnce makes each startErr fail only the first start.
	failOnce bool
	// events records Start/Stop/Claim calls in order, e.g. "start fork:f1".
	events []string
	// gpus are each instance's GPUs.
	gpus map[string][]int
	// speech marks the instance as a model that only speaks.
	speech bool
}

func (f *fakeEnv) ResolveInstance(t Target) (InstanceInfo, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if t.Instance == "gone" {
		return InstanceInfo{}, errors.New("fork instance \"gone\" does not exist")
	}
	info := InstanceInfo{
		Engine:      EngineSnapshot{Kind: string(t.Kind), Instance: t.Instance, Name: "Eng", Model: t.Model, GPUs: f.inst.gpus[instanceKey(t)]},
		DisplayName: "model · " + t.Instance,
		HFRepoID:    "org/repo",
		ServedName:  cmp.Or(t.Model, t.Instance),
		Speech:      f.inst.speech,
	}
	if t.Kind == TargetFork {
		info.Build = BuildSnapshot{ID: "avalon-b1", Profile: "rocm"}
	} else {
		info.Engine.Image = "stilldeadcode/radiance:2.5.0"
	}
	return info, nil
}

func (f *fakeEnv) StartInstance(_ context.Context, t Target) (bool, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	key := instanceKey(t)
	f.inst.events = append(f.inst.events, "start "+key)
	if err := f.inst.startErr[key]; err != nil {
		if f.inst.failOnce {
			delete(f.inst.startErr, key)
		}
		return f.inst.startedThenErr, err
	}
	if f.inst.running == nil {
		f.inst.running = map[string]bool{}
	}
	if f.inst.running[key] {
		return false, nil
	}
	f.inst.running[key] = true
	return true, nil
}

func (f *fakeEnv) StopInstance(_ context.Context, t Target) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.inst.events = append(f.inst.events, "stop "+instanceKey(t))
	delete(f.inst.running, instanceKey(t))
	return nil
}

func (f *fakeEnv) ClaimInstanceGPUs(_ context.Context, gpus []int, _, owner string, _ bool) (func(), error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.inst.events = append(f.inst.events, "claim")
	f.owners = append(f.owners, owner)
	return func() {}, nil
}

func (f *fakeEnv) ProxyURL() string    { return f.inst.proxyURL }
func (f *fakeEnv) ProxyAPIKey() string { return f.inst.proxyKey }
func (f *fakeEnv) InstanceLog(Target) []string {
	return []string{"instance log"}
}

func (f *fakeEnv) instanceEvents() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Clone(f.inst.events)
}

func mixedJob(models, presets []string) BenchmarkJob {
	return BenchmarkJob{
		ID: "job-mixed", Name: "mixed", Kind: JobKindBatch,
		ModelIDs: models, BuildIDs: []string{"b"}, Presets: presets,
		Cells: ExpandCells(models, []string{"b"}, presets),
	}
}

// A mixed job runs router cells as before, then each instance's cells
// through the proxy: the instance is started once, its cells claim its
// GPUs, and an instance the job started is stopped when the job moves on
// and at the end.
func TestMixedJobRunsInstanceCells(t *testing.T) {
	router := newFakeRouter(t)
	proxy := newProxyServer(t)
	env := &fakeEnv{
		routerURL: router.URL,
		saved:     ConfigSnapshot{GPULayers: 999},
		metrics: monitor.Metrics{GPU: []monitor.GPUInfo{
			{Index: 0, VRAMTotalMiB: 32768, VRAMUsedMiB: 1000},
			{Index: 1, VRAMTotalMiB: 32768, VRAMUsedMiB: 30000},
		}},
		inst: fakeInstances{
			proxyURL: proxy.URL, proxyKey: "k",
			running: map[string]bool{"radiance:r1": false},
			gpus:    map[string][]int{"fork:f1": {1}, "radiance:r1": {0, 1}, "basalt:b1": {0}, "strata:s1": {1}},
		},
	}
	job, store := runJob(t, mixedJob([]string{"m", "basalt:b1/a", "fork:f1", "radiance:r1/a", "radiance:r1/b", "strata:s1/a", "basalt:b1/b"}, []string{"internal-quick"}), env)
	if job.Status != JobStatusCompleted {
		t.Fatalf("job = %s", job.Status)
	}
	for _, c := range job.Cells {
		if c.Status != CellStatusCompleted {
			t.Errorf("cell %s = %s %q", c.ModelID, c.Status, c.Error)
		}
	}
	want := []string{
		// Two models of one instance: started once (the second start finds
		// it running), stopped once.
		"start basalt:b1", "claim", "start basalt:b1", "claim", "stop basalt:b1",
		"start fork:f1", "claim", "stop fork:f1",
		"start radiance:r1", "claim", "start radiance:r1", "claim", "stop radiance:r1",
		"start strata:s1", "claim", "stop strata:s1",
	}
	if got := env.instanceEvents(); !slices.Equal(got, want) {
		t.Errorf("events = %v, want %v", got, want)
	}
	// Only the router cell switched builds.
	if len(env.buildSwitches) != 1 {
		t.Errorf("build switches = %v", env.buildSwitches)
	}

	runs := store.List()
	var fork, rad *BenchmarkRun
	for i := range runs {
		switch runs[i].ModelID {
		case "fork:f1":
			fork = &runs[i]
		case "radiance:r1/a":
			rad = &runs[i]
		}
	}
	if fork == nil || rad == nil {
		t.Fatalf("runs = %+v", runs)
	}
	if fork.Engine == nil || fork.Engine.Instance != "f1" || fork.BuildID != "avalon-b1" || fork.ModelName != "model · f1" {
		t.Errorf("fork run = %+v engine %+v", fork, fork.Engine)
	}
	if rad.Engine == nil || rad.Engine.Image == "" || rad.BuildID != "" || rad.Memory != nil {
		t.Errorf("radiance run = %+v engine %+v", rad, rad.Engine)
	}
	if len(fork.Cards) != 1 || fork.Cards[0].Index != 1 {
		t.Errorf("fork cards = %+v, want GPU 1", fork.Cards)
	}
}

// An instance that was running before the job stays running.
func TestJobLeavesARunningInstanceRunning(t *testing.T) {
	proxy := newProxyServer(t)
	env := &fakeEnv{inst: fakeInstances{proxyURL: proxy.URL, running: map[string]bool{"fork:f1": true}}}
	job, _ := runJob(t, mixedJob([]string{"fork:f1"}, []string{"internal-quick", "internal-quick"}), env)
	if job.Status != JobStatusCompleted {
		t.Fatalf("job = %s", job.Status)
	}
	if got := env.instanceEvents(); !slices.Equal(got, []string{"start fork:f1", "claim", "start fork:f1", "claim"}) {
		t.Errorf("events = %v", got)
	}
}

// A start that fails fails the instance's cell; an instance that was
// started before the failure is still stopped.
func TestFailedStartStillStopsTheInstance(t *testing.T) {
	proxy := newProxyServer(t)
	env := &fakeEnv{inst: fakeInstances{
		proxyURL:       proxy.URL,
		startErr:       map[string]error{"radiance:r1": errors.New("container exited")},
		startedThenErr: true,
	}}
	job, _ := runJob(t, mixedJob([]string{"radiance:r1/a"}, []string{"internal-quick"}), env)
	if job.Status != JobStatusFailed || !strings.Contains(job.Cells[0].Error, "container exited") {
		t.Fatalf("job = %s, cell %q", job.Status, job.Cells[0].Error)
	}
	if got := env.instanceEvents(); !slices.Equal(got, []string{"start radiance:r1", "stop radiance:r1"}) {
		t.Errorf("events = %v", got)
	}
}

// A missing instance fails its cells, not the job's other cells.
func TestMissingInstanceFailsItsCell(t *testing.T) {
	proxy := newProxyServer(t)
	env := &fakeEnv{inst: fakeInstances{proxyURL: proxy.URL}}
	job, _ := runJob(t, mixedJob([]string{"fork:gone", "fork:f1"}, []string{"internal-quick"}), env)
	if job.Cells[0].Status != CellStatusFailed || !strings.Contains(job.Cells[0].Error, "does not exist") {
		t.Errorf("cell 0 = %s %q", job.Cells[0].Status, job.Cells[0].Error)
	}
	if job.Cells[1].Status != CellStatusCompleted {
		t.Errorf("cell 1 = %s %q", job.Cells[1].Status, job.Cells[1].Error)
	}
}

// A start that failed is tried again by the next cell of that instance,
// so that cell measures rather than warming up against nothing.
func TestFailedStartIsTriedAgain(t *testing.T) {
	proxy := newProxyServer(t)
	env := &fakeEnv{inst: fakeInstances{
		proxyURL: proxy.URL,
		startErr: map[string]error{"fork:f1": errors.New("GPU 1 holds m (router)")},
		failOnce: true,
	}}
	job, _ := runJob(t, mixedJob([]string{"fork:f1"}, []string{"internal-quick", "internal-standard"}), env)
	if job.Cells[0].Status != CellStatusFailed || !strings.Contains(job.Cells[0].Error, "GPU 1 holds") {
		t.Errorf("cell 0 = %s %q", job.Cells[0].Status, job.Cells[0].Error)
	}
	if job.Cells[1].Status != CellStatusCompleted {
		t.Errorf("cell 1 = %s %q", job.Cells[1].Status, job.Cells[1].Error)
	}
	if got := env.instanceEvents(); !slices.Equal(got, []string{"start fork:f1", "start fork:f1", "claim", "stop fork:f1"}) {
		t.Errorf("events = %v", got)
	}
}

// The models of one Radiance instance are grouped even when listed apart.
func TestExpandCellsGroupsAnInstancesModels(t *testing.T) {
	cells := ExpandCells([]string{"radiance:r1/a", "fork:x", "radiance:r1/b"}, nil, []string{"internal-quick"})
	var got []string
	for _, c := range cells {
		got = append(got, c.ModelID)
	}
	if want := []string{"radiance:r1/a", "radiance:r1/b", "fork:x"}; !slices.Equal(got, want) {
		t.Errorf("order = %v, want %v", got, want)
	}
}
