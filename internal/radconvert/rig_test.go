package radconvert

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/tmac1973/llama-toolchest/internal/containerapi"
	"github.com/tmac1973/llama-toolchest/internal/monitor"
	"github.com/tmac1973/llama-toolchest/internal/radiance"
	"github.com/tmac1973/llama-toolchest/internal/radiance/radiancetest"
	"github.com/tmac1973/llama-toolchest/internal/testutil"
)

const testImage = "stilldeadcode/radiance:2.13.0"

type fakeGPUCoord struct {
	mu           sync.Mutex
	report       GPUConflictReport
	acquireCalls int
	releaseCalls int
	paused       []string
	restored     []string
	activeJob    string
	activeGPUs   []int
	// acquireErr and releaseErr, when set, fail these calls. acquireErr
	// comes with acquireLeft, the instances that stay down.
	acquireErr  error
	acquireLeft []string
	releaseErr  error
	// onAcquire, when set, runs at the end of a good AcquireGPUs.
	onAcquire func()
}

// setReleaseErr changes releaseErr while the worker runs.
func (f *fakeGPUCoord) setReleaseErr(err error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.releaseErr = err
}

func (f *fakeGPUCoord) CheckConflicts(gpus []int) (GPUConflictReport, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	r := f.report
	r.GPUs = slices.Clone(gpus)
	return r, nil
}

func (f *fakeGPUCoord) AcquireGPUs(_ context.Context, jobID string, gpus []int, pauseRadianceIDs []string) ([]string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.acquireCalls++
	if f.acquireErr != nil {
		return slices.Clone(f.acquireLeft), f.acquireErr
	}
	f.activeJob = jobID
	f.activeGPUs = slices.Clone(gpus)
	f.paused = append(f.paused, pauseRadianceIDs...)
	if f.onAcquire != nil {
		f.onAcquire()
	}
	return slices.Clone(pauseRadianceIDs), nil
}

func (f *fakeGPUCoord) ReleaseGPUs(_ context.Context, jobID string, restoreIDs []string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.releaseCalls++
	if f.activeJob == jobID || jobID == "" {
		f.activeJob = ""
		f.activeGPUs = nil
	}
	if f.releaseErr != nil && len(restoreIDs) > 0 {
		return f.releaseErr
	}
	f.restored = append(f.restored, restoreIDs...)
	return nil
}

func (f *fakeGPUCoord) ActiveJobGPUs() (string, []int) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.activeJob, slices.Clone(f.activeGPUs)
}

func (f *fakeGPUCoord) WaitRadianceReady(context.Context, string) error { return nil }

// runnerRig is a Runner with a fake engine and a fake GPU coordinator. It has
// a checkpoint of two layers at rad/org--m, and each container of a job writes
// what the real one would write, unless onStart says otherwise.
type runnerRig struct {
	*Runner
	t                  *testing.T
	store              *Store
	eng                *radiancetest.FakeEngine
	coord              *fakeGPUCoord
	dataDir, modelsDir string
	// gpus are the readings of the host's GPUs, none by default.
	gpus []monitor.GPUInfo

	mu sync.Mutex
	// onStart decides how a container of a job ends. handled false leaves
	// it running.
	onStart func(spec containerapi.CreateSpec) (handled bool, exitCode int, logs []string)
	ran     []containerapi.CreateSpec
}

func newRunnerRig(t *testing.T) *runnerRig {
	t.Helper()
	base := t.TempDir()
	g := &runnerRig{
		t: t, coord: &fakeGPUCoord{},
		dataDir: filepath.Join(base, "data"), modelsDir: filepath.Join(base, "models"),
	}
	g.onStart = g.writeResults
	g.store = LoadStore(g.dataDir)
	g.eng = radiancetest.NewFakeEngine(g.dataDir)
	g.eng.Images[testImage] = true
	g.eng.OnStart = func(spec containerapi.CreateSpec) (bool, int, []string) {
		g.mu.Lock()
		g.ran = append(g.ran, spec)
		onStart := g.onStart
		g.mu.Unlock()
		return onStart(spec)
	}
	g.checkpoint("org--m", `{"model_type":"gemma4","num_hidden_layers":2,"hidden_size":256}`)
	g.newRunner(g.eng, nil)
	return g
}

// newRunner replaces the runner with a new one on the same store, as a new
// start of toolchest does.
func (g *runnerRig) newRunner(eng radiance.Engine, fetcher CheckpointFetcher) {
	place := func(context.Context) (radiance.Placement, []monitor.GPUInfo, error) {
		return radiance.Placement{Mode: radiance.PlaceHost, DataDir: g.dataDir, ModelsDir: g.modelsDir}, g.gpus, nil
	}
	g.Runner = NewRunner(g.store, eng, place, g.coord, fetcher, g.dataDir, g.modelsDir)
	g.t.Cleanup(g.Runner.Stop)
}

// checkpoint makes a checkpoint folder and returns its path.
func (g *runnerRig) checkpoint(name, config string) string {
	g.t.Helper()
	dir := filepath.Join(g.modelsDir, "rad", name)
	writeFile(g.t, filepath.Join(dir, "config.json"), config)
	return dir
}

func writeFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func (g *runnerRig) setOnStart(fn func(containerapi.CreateSpec) (bool, int, []string)) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.onStart = fn
}

// keepRunning is an onStart of containers that do not end by themselves.
func keepRunning(containerapi.CreateSpec) (bool, int, []string) { return false, 0, nil }

// writeResults writes the -o file of rad-convert, and the files that a
// calibration or KLD pass leaves in its folders.
func (g *runnerRig) writeResults(spec containerapi.CreateSpec) (bool, int, []string) {
	if i := slices.Index(spec.Cmd, "-o"); i >= 0 {
		writeFile(g.t, spec.Cmd[i+1], "RADDATA12345")
		return true, 0, []string{"converting layer 0", "wrote .rad"}
	}
	for _, m := range spec.Mounts {
		if m.ReadOnly {
			continue
		}
		if strings.HasSuffix(spec.Name, "-kldref") {
			sample, err := os.ReadFile(filepath.Join("testdata", "kld-out-sample.json"))
			if err != nil {
				g.t.Error(err)
			}
			writeFile(g.t, filepath.Join(m.Target, "kld.json"), string(sample))
		} else {
			writeFile(g.t, gramPath(m.Target, "blk.0.attn_q"), "HESSIAN")
		}
	}
	return true, 0, []string{"recorded"}
}

// specs returns the containers that started since the last call, without the
// "llama-toolchest-radconv-<job>" part of their names in names.
func (g *runnerRig) specs() (specs []containerapi.CreateSpec, names []string) {
	g.mu.Lock()
	defer g.mu.Unlock()
	specs, g.ran = g.ran, nil
	for _, spec := range specs {
		name := strings.TrimPrefix(spec.Name, "llama-toolchest-radconv-"+spec.Labels[LabelJob])
		names = append(names, strings.TrimPrefix(name, "-"))
	}
	return specs, names
}

// calibRecipe is a recipe that reads calibration data.
const calibRecipe = "blk.*.attn_q.weight gptq codes=i4 calib=$CALIB\n"

// job is a conversion of org--m that Enqueue accepts, on the CPU.
func (g *runnerRig) job() Job {
	return Job{
		Image:          testImage,
		Source:         SourceSpec{Kind: SourceLocalCheckpoint, LocalPath: "org--m"},
		RecipeText:     "blk.*.attn_q.weight rtn codes=i4 group=128 scale=f16\n",
		OutputSlug:     "demo",
		OutputFilename: "demo-w4.rad",
	}
}

// gpuJob is job on GPUs that the Radiance instance main-tp4 has, which the
// job may pause.
func (g *runnerRig) gpuJob() Job {
	g.coord.report = GPUConflictReport{
		RadianceInstances:  []RadianceConflictInfo{{ID: "main-tp4", GPUs: []int{0, 1}}},
		CanAcquireWithStop: true,
	}
	job := g.job()
	job.UseGPUConvert = true
	job.GPUs = []int{0, 1}
	job.PauseConflictingRadiance = true
	return job
}

func (g *runnerRig) enqueue(job Job) Job {
	g.t.Helper()
	created, err := g.Enqueue(job)
	if err != nil {
		g.t.Fatalf("Enqueue: %v", err)
	}
	return created
}

// waitFor waits until a job is in a state, and fails when it ends in another
// one.
func (g *runnerRig) waitFor(id, status string) Job {
	g.t.Helper()
	var job Job
	testutil.EventuallyMsg(g.t, func() bool {
		var err error
		if job, err = g.store.Job(id); err != nil {
			g.t.Fatal(err)
		}
		ended := job.Status != JobStatusQueued && job.Status != JobStatusRunning
		if ended && job.Status != status {
			g.t.Fatalf("job %s ended as %s (%s), want %s", id, job.Status, job.Error, status)
		}
		return job.Status == status
	}, func() string { return "job " + id + " is " + job.Status + ", want " + status })
	return job
}

// waitIdle waits until the worker is done with its job, the cleanup included.
func (g *runnerRig) waitIdle() {
	g.t.Helper()
	testutil.WaitFor(g.t, "the worker to be idle", func() bool {
		active, queued := g.Status()
		return active == "" && queued == 0
	})
}

// waitContainer waits until a container of the job runs.
func (g *runnerRig) waitContainer(id string) {
	g.t.Helper()
	name := "llama-toolchest-radconv-" + id
	testutil.WaitFor(g.t, "container "+name, func() bool {
		info, err := g.eng.Inspect(context.Background(), name)
		return err == nil && info.Running
	})
}

func (g *runnerRig) saved(id string) Job {
	g.t.Helper()
	job, err := g.store.Job(id)
	if err != nil {
		g.t.Fatal(err)
	}
	return job
}

// stage returns a stage of a job.
func stage(t *testing.T, job Job, name string) JobStage {
	t.Helper()
	i := slices.IndexFunc(job.Stages, func(s JobStage) bool { return s.Name == name })
	if i < 0 {
		t.Fatalf("job %s has no stage %s: %+v", job.ID, name, job.Stages)
	}
	return job.Stages[i]
}

func exists(path string) bool {
	_, err := os.Lstat(path)
	return err == nil
}

// breakSaves makes each save of the store fail until the returned function
// runs.
func (g *runnerRig) breakSaves() (repair func()) {
	g.t.Helper()
	dir := filepath.Dir(StorePath(g.dataDir))
	if err := os.Rename(dir, dir+".away"); err != nil {
		g.t.Fatal(err)
	}
	writeFile(g.t, dir, "not a folder")
	return func() {
		g.t.Helper()
		if err := os.Remove(dir); err != nil {
			g.t.Fatal(err)
		}
		if err := os.Rename(dir+".away", dir); err != nil {
			g.t.Fatal(err)
		}
	}
}
