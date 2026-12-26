package api

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/tmac1973/llama-toolchest/internal/containerapi"
	"github.com/tmac1973/llama-toolchest/internal/process"
	"github.com/tmac1973/llama-toolchest/internal/radconvert"
	"github.com/tmac1973/llama-toolchest/internal/radiance"
	"github.com/tmac1973/llama-toolchest/internal/radiance/radiancetest"
	"github.com/tmac1973/llama-toolchest/internal/testutil"
)

func TestRadConvertGPUHoldAndConflicts(t *testing.T) {
	s, _, _ := radianceServer(t)
	s.initRadConvert(s.cfg.DataDir)
	t.Cleanup(s.radConvertRunner.Stop)

	// Add a locked Radiance instance on GPU 0.
	_, err := s.radiance.Add(radiance.Instance{
		ID: "main", GPUs: []int{0}, Image: "radiance:1", Locked: true,
		Models: []radiance.ModelEntry{{Name: "m", File: "a.rad", TP: 1}},
	})
	if err != nil {
		t.Fatalf("Add instance: %v", err)
	}

	report, err := s.radConvertCoord.CheckConflicts([]int{0})
	if err != nil {
		t.Fatalf("CheckConflicts: %v", err)
	}
	if !report.HasLockedRadiance || report.CanAcquireWithStop {
		t.Errorf("expected locked conflict on GPU 0: %+v", report)
	}

	// Acquire GPU 1 (free) and confirm GPU map & occupants reflect the hold.
	if _, err := s.radConvertCoord.AcquireGPUs(context.Background(), "conv-1", []int{1}, nil); err != nil {
		t.Fatalf("AcquireGPUs: %v", err)
	}
	occ := s.radianceGPUOccupants(1, "")
	if len(occ) == 0 {
		t.Errorf("GPU 1 occupants empty while converter holds GPU 1")
	}
	allocs := s.radianceReservationAllocations(0)
	found := false
	for _, a := range allocs {
		if a.ModelID == "radconvert:conv-1" && slices.Equal(a.GPUs, []int{1}) {
			found = true
		}
	}
	if !found {
		t.Errorf("converter hold missing from radianceReservationAllocations: %+v", allocs)
	}

	if err := s.radConvertCoord.ReleaseGPUs(context.Background(), "conv-1", nil); err != nil {
		t.Fatalf("ReleaseGPUs: %v", err)
	}
	if id, gpus := s.radConvertActiveGPUs(); id != "" || len(gpus) != 0 {
		t.Errorf("active GPUs not cleared: %q %v", id, gpus)
	}
}

// convertCheckpoint puts a small checkpoint folder under the rad folder.
func convertCheckpoint(t *testing.T, s *Server, rel string) string {
	t.Helper()
	dir := filepath.Join(s.radModelsDir(), filepath.FromSlash(rel))
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "config.json"), []byte(`{"model_type":"gemma4","num_hidden_layers":2,"hidden_size":256}`), 0o644); err != nil {
		t.Fatal(err)
	}
	return dir
}

// convertJob is a valid CPU-only job on the checkpoint org--m.
func convertJob() radconvert.Job {
	return radconvert.Job{
		Image:          "radiance:1",
		Source:         radconvert.SourceSpec{Kind: radconvert.SourceLocalCheckpoint, LocalPath: "org--m"},
		RecipeText:     "blk.*.attn_q.weight rtn codes=i4 group=128 scale=f16\n",
		OutputSlug:     "demo",
		OutputFilename: "demo-w4.rad",
	}
}

func waitConvertJob(t *testing.T, s *Server, id, want string) radconvert.Job {
	t.Helper()
	var job radconvert.Job
	testutil.EventuallyMsg(t, func() bool {
		job, _ = s.radConvert.Job(id)
		return job.Status == want
	}, func() string { return fmt.Sprintf("job %s is %q (%s), want %q", id, job.Status, job.Error, want) })
	return job
}

// waitConvertContainer waits until the job's rad-convert container runs.
func waitConvertContainer(t *testing.T, eng *radiancetest.FakeEngine, jobID string) (name string, spec containerapi.CreateSpec) {
	t.Helper()
	name = "llama-toolchest-radconv-" + jobID
	testutil.Eventually(t, func() bool {
		info, err := eng.Inspect(context.Background(), name)
		return err == nil && info.Running
	}, "container %s does not run", name)
	spec, _ = eng.Spec(name)
	return name, spec
}

// finishConvertContainer writes the file the container was asked for and
// ends the container.
func finishConvertContainer(t *testing.T, eng *radiancetest.FakeEngine, name string, spec containerapi.CreateSpec) {
	t.Helper()
	i := slices.Index(spec.Cmd, "-o")
	if i < 0 {
		t.Fatalf("no -o in %v", spec.Cmd)
	}
	if err := os.WriteFile(spec.Cmd[i+1], []byte("RADDATA"), 0o644); err != nil {
		t.Fatal(err)
	}
	eng.ExitCtr(name, 0)
}

// A job that was queued before a restart waits for the recovery, which
// removes the containers of the earlier process. A second recovery, when
// the user switches Radiance on again, leaves the running job alone.
func TestRadConvertQueuedJobSurvivesRecovery(t *testing.T) {
	s, eng, _ := radianceServer(t)
	convertCheckpoint(t, s, "org--m")

	// The earlier process: one queued job, one interrupted job with its
	// container.
	before := radconvert.LoadStore(s.cfg.DataDir)
	queued := convertJob()
	queued.ID, queued.Status = "conv-queued", radconvert.JobStatusQueued
	if err := before.AddJob(queued); err != nil {
		t.Fatal(err)
	}
	if err := before.AddJob(radconvert.Job{ID: "conv-old", Status: radconvert.JobStatusRunning}); err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	old, err := eng.Create(ctx, containerapi.CreateSpec{Name: "llama-toolchest-radconv-conv-old", Image: "radiance:1",
		Labels: map[string]string{radconvert.LabelJob: "conv-old"}})
	if err != nil {
		t.Fatal(err)
	}
	if err := eng.Start(ctx, old); err != nil {
		t.Fatal(err)
	}

	s.initRadConvert(s.cfg.DataDir)
	t.Cleanup(s.radConvertRunner.Stop)
	// Time for a worker that starts too early to take the job.
	time.Sleep(100 * time.Millisecond)
	if job, _ := s.radConvert.Job("conv-queued"); job.Status != radconvert.JobStatusQueued {
		t.Fatalf("the queued job is %q before the recovery", job.Status)
	}

	s.startRadiance(false)
	name, spec := waitConvertContainer(t, eng, "conv-queued")
	if job := waitConvertJob(t, s, "conv-old", radconvert.JobStatusFailed); !strings.Contains(job.Error, "restart") {
		t.Errorf("interrupted job says %q", job.Error)
	}
	if _, ok := eng.Spec(old); ok {
		t.Error("the leftover container is still there")
	}

	// The user switches Radiance on again while the job runs.
	s.startRadiance(false)
	if info, err := eng.Inspect(ctx, name); err != nil || !info.Running {
		t.Fatalf("the second start hit the running job: %+v, %v", info, err)
	}
	finishConvertContainer(t, eng, name, spec)
	waitConvertJob(t, s, "conv-queued", radconvert.JobStatusCompleted)
}

// With Radiance off the recovery runs and the queued jobs wait. Switching
// Radiance on starts them.
func TestRadConvertWorkerWaitsForRadianceOn(t *testing.T) {
	s, eng, _ := radianceServer(t)
	s.cfg.RadianceEnabled = false
	convertCheckpoint(t, s, "org--m")
	s.initRadConvert(s.cfg.DataDir)
	t.Cleanup(s.radConvertRunner.Stop)
	if err := s.radConvert.AddJob(radconvert.Job{ID: "conv-old", Status: radconvert.JobStatusRunning}); err != nil {
		t.Fatal(err)
	}

	s.startRadiance(false)
	waitConvertJob(t, s, "conv-old", radconvert.JobStatusFailed)
	job, err := s.radConvertRunner.Enqueue(convertJob())
	if err != nil {
		t.Fatal(err)
	}
	time.Sleep(100 * time.Millisecond)
	if got, _ := s.radConvert.Job(job.ID); got.Status != radconvert.JobStatusQueued {
		t.Fatalf("job is %q while Radiance is off", got.Status)
	}

	s.cfg.RadianceEnabled = true
	s.startRadiance(false)
	name, spec := waitConvertContainer(t, eng, job.ID)
	finishConvertContainer(t, eng, name, spec)
	waitConvertJob(t, s, job.ID, radconvert.JobStatusCompleted)
}

// Without a container engine startRadiance does nothing, and an
// interrupted job must still not stay "running".
func TestRadConvertRecoversWithoutAnEngine(t *testing.T) {
	s, _, _ := radianceServer(t)
	s.engine = nil
	if err := radconvert.LoadStore(s.cfg.DataDir).AddJob(radconvert.Job{ID: "conv-old", Status: radconvert.JobStatusRunning}); err != nil {
		t.Fatal(err)
	}
	s.initRadConvert(s.cfg.DataDir)
	if job, _ := s.radConvert.Job("conv-old"); job.Status != radconvert.JobStatusFailed {
		t.Errorf("interrupted job is %q", job.Status)
	}
}

// startTwoRadiance runs "main" on GPU 0 and "second" on GPU 1.
func startTwoRadiance(t *testing.T, s *Server) {
	t.Helper()
	addAndStartRadiance(t, s)
	second := strings.NewReplacer(`"main"`, `"second"`, `"gpus":[0]`, `"gpus":[1]`, `"inkling"`, `"i2"`, `"minicpm"`, `"m2"`).Replace(radianceMainJSON)
	if rec := radianceAPI(s, "POST", "/api/radiance/instances", second); rec.Code != http.StatusCreated {
		t.Fatalf("add second: %d %s", rec.Code, rec.Body)
	}
	if rec := radianceAPI(s, "POST", "/api/radiance/instances/second/start", ""); rec.Code != http.StatusAccepted {
		t.Fatalf("start second: %d %s", rec.Code, rec.Body)
	}
	waitRadianceState(t, s, "second", process.StateRunning)
}

// A job on the GPU of a running Radiance instance stops the instance,
// runs, and starts it again.
func TestRadConvertJobPausesAndRestoresRadiance(t *testing.T) {
	s, eng, _ := radianceServer(t)
	convertCheckpoint(t, s, "org--m")
	addAndStartRadiance(t, s)
	s.initRadConvert(s.cfg.DataDir)
	t.Cleanup(s.radConvertRunner.Stop)
	s.startRadConvertWorker()

	job := convertJob()
	job.UseGPUConvert, job.GPUs, job.PauseConflictingRadiance = true, []int{0}, true
	job, err := s.radConvertRunner.Enqueue(job)
	if err != nil {
		t.Fatal(err)
	}
	name, spec := waitConvertContainer(t, eng, job.ID)
	if st := s.radianceStatus("main").State; st != process.StateStopped {
		t.Errorf("main is %q while the job runs", st)
	}
	if id, gpus := s.radConvertActiveGPUs(); id != job.ID || !slices.Equal(gpus, []int{0}) {
		t.Errorf("GPU hold = %q %v", id, gpus)
	}
	if got, _ := s.radConvert.Job(job.ID); !slices.Equal(got.SuspendedRadianceIDs, []string{"main"}) {
		t.Errorf("paused instances on the job = %v", got.SuspendedRadianceIDs)
	}
	finishConvertContainer(t, eng, name, spec)
	waitConvertJob(t, s, job.ID, radconvert.JobStatusCompleted)
	waitRadianceState(t, s, "main", process.StateRunning)
	if id, _ := s.radConvertActiveGPUs(); id != "" {
		t.Errorf("GPUs still held by %q", id)
	}
}

// Switching Radiance off cancels the running job and the queued ones, with
// the reason. The instance that the job paused stays stopped, as all others.
func TestRadianceSwitchOffCancelsConversions(t *testing.T) {
	s, eng, _ := radianceServer(t)
	addAndStartRadiance(t, s)
	convertCheckpoint(t, s, "org--m")
	s.initRadConvert(s.cfg.DataDir)
	t.Cleanup(s.radConvertRunner.Stop)
	s.radConvertRunner.Start()
	first := convertJob()
	first.UseGPUConvert, first.GPUs, first.PauseConflictingRadiance = true, []int{0}, true
	active, err := s.radConvertRunner.Enqueue(first)
	if err != nil {
		t.Fatal(err)
	}
	queued, err := s.radConvertRunner.Enqueue(convertJob())
	if err != nil {
		t.Fatal(err)
	}
	waitConvertContainer(t, eng, active.ID)
	creates := eng.Called("create ")

	s.cfgMu.Lock()
	s.cfg.RadianceEnabled = false
	s.cfgMu.Unlock()
	s.radianceSwitched(true, false)
	for _, id := range []string{active.ID, queued.ID} {
		if job := waitConvertJob(t, s, id, radconvert.JobStatusCanceled); !strings.Contains(job.Error, "Radiance was switched off") {
			t.Errorf("job %s says %q", id, job.Error)
		}
	}
	testutil.Eventually(t, func() bool {
		id, _ := s.radConvertRunner.Status()
		return id == "" && eng.Containers() == 0
	}, "a container is left")
	if job, _ := s.radConvert.Job(active.ID); len(job.SuspendedRadianceIDs) != 0 {
		t.Errorf("still on record as paused: %v", job.SuspendedRadianceIDs)
	}
	if got := eng.Called("create "); got != creates {
		t.Errorf("%d containers created after switching off", got-creates)
	}
}

// At toolchest's start, a queued job waits until the auto-start instances
// have their GPUs.
func TestRadConvertStartsAfterAutoStart(t *testing.T) {
	s, eng, _ := radianceServer(t)
	convertCheckpoint(t, s, "org--m")
	auto := strings.Replace(radianceMainJSON, `"gpus":[0]`, `"gpus":[0],"auto_start":true`, 1)
	if rec := radianceAPI(s, "POST", "/api/radiance/instances", auto); rec.Code != http.StatusCreated {
		t.Fatal(rec.Body)
	}
	s.initRadConvert(s.cfg.DataDir)
	t.Cleanup(s.radConvertRunner.Stop)
	job, err := s.radConvertRunner.Enqueue(convertJob())
	if err != nil {
		t.Fatal(err)
	}
	status := make(chan string, 1)
	eng.OnCall = func(_ context.Context, call string) error {
		if call == "create "+radiance.ContainerName("main") {
			// Time for a worker that starts too early to take the job.
			time.Sleep(100 * time.Millisecond)
			got, _ := s.radConvert.Job(job.ID)
			status <- got.Status
		}
		return nil
	}
	s.startRadiance(false)
	select {
	case got := <-status:
		if got != radconvert.JobStatusQueued {
			t.Errorf("the job is %q while the auto-start instance starts", got)
		}
	default:
		t.Error("the auto-start instance did not start")
	}
	name, spec := waitConvertContainer(t, eng, job.ID)
	finishConvertContainer(t, eng, name, spec)
	waitConvertJob(t, s, job.ID, radconvert.JobStatusCompleted)
	waitRadianceState(t, s, "main", process.StateRunning)
}

// failCalls makes each engine call that starts with one of prefixes fail.
func failCalls(eng *radiancetest.FakeEngine, prefixes ...string) {
	eng.OnCall = func(_ context.Context, call string) error {
		for _, p := range prefixes {
			if strings.HasPrefix(call, p) {
				return errors.New("engine refused " + p)
			}
		}
		return nil
	}
}

// When the second instance does not stop, the first one starts again.
func TestRadConvertAcquireRollsBack(t *testing.T) {
	s, eng, _ := radianceServer(t)
	startTwoRadiance(t, s)
	s.initRadConvert(s.cfg.DataDir)
	failCalls(eng, "stop "+s.radianceStatus("second").ContainerID)

	down, err := s.radConvertCoord.AcquireGPUs(context.Background(), "conv-1", []int{0, 1}, []string{"main", "second"})
	if err == nil || !strings.Contains(err.Error(), "pause Radiance instance second") {
		t.Fatalf("err = %v", err)
	}
	if len(down) != 0 {
		t.Errorf("reported as down: %v", down)
	}
	waitRadianceState(t, s, "main", process.StateRunning)
	waitRadianceState(t, s, "second", process.StateRunning)
	if id, _ := s.radConvertActiveGPUs(); id != "" {
		t.Errorf("GPUs held by %q after the refusal", id)
	}
}

// An instance that does not start again is returned and named, so the job
// can keep it for Restore GPUs.
func TestRadConvertAcquireReportsInstancesLeftDown(t *testing.T) {
	s, eng, _ := radianceServer(t)
	startTwoRadiance(t, s)
	s.initRadConvert(s.cfg.DataDir)
	failCalls(eng, "stop "+s.radianceStatus("second").ContainerID, "create "+radiance.ContainerName("main"))

	down, err := s.radConvertCoord.AcquireGPUs(context.Background(), "conv-1", []int{0, 1}, []string{"main", "second"})
	if !slices.Equal(down, []string{"main"}) {
		t.Errorf("down = %v, want main", down)
	}
	if err == nil || !strings.Contains(err.Error(), "could not start again: main") {
		t.Errorf("err = %v, want main named", err)
	}
	waitRadianceState(t, s, "second", process.StateRunning)
}

// radianceWithFleet answers /v1/models, and /admin/fleet with status and
// body.
func radianceWithFleet(t *testing.T, status int, body string) string {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/admin/fleet" {
			w.WriteHeader(status)
			fmt.Fprint(w, body)
			return
		}
		fmt.Fprint(w, `{"data":[]}`)
	}))
	t.Cleanup(srv.Close)
	return srv.URL
}

func TestRadConvertConflictsCountRequests(t *testing.T) {
	for name, tc := range map[string]struct {
		status  int
		fleet   string
		held    bool // toolchest holds a request for the instance
		can     bool
		busy    bool
		blocked string
	}{
		"idle":             {status: 200, fleet: `{"models":[{"id":"inkling"}]}`, can: true},
		"busy":             {status: 200, fleet: `{"models":[{"id":"inkling","in_flight":1,"waiting":2}]}`, busy: true},
		"no answer":        {status: 500, blocked: "cannot see if it is busy"},
		"not JSON":         {status: 200, fleet: `<html>`, blocked: "cannot see if it is busy"},
		"held, no answer":  {status: 500, held: true, busy: true},
		"held, fleet idle": {status: 200, fleet: `{"models":[]}`, held: true, busy: true},
	} {
		t.Run(name, func(t *testing.T) {
			s, _, _ := radianceServer(t)
			s.radianceMgr.SetTestHooks(radianceWithFleet(t, tc.status, tc.fleet), 10*time.Millisecond)
			s.initRadConvert(s.cfg.DataDir)
			addAndStartRadiance(t, s)
			if tc.held {
				defer s.wholeUse.begin(radianceKey("main"))()
			}
			rep, err := s.radConvertCoord.CheckConflicts([]int{0})
			if err != nil {
				t.Fatal(err)
			}
			if rep.CanAcquireWithStop != tc.can || rep.HasActiveInFlight != tc.busy {
				t.Errorf("can stop %v, busy %v; want %v, %v", rep.CanAcquireWithStop, rep.HasActiveInFlight, tc.can, tc.busy)
			}
			if got := strings.Join(rep.BlockingOccupants, "\n"); (tc.blocked == "") != (got == "") || !strings.Contains(got, tc.blocked) {
				t.Errorf("blocking = %q, want %q", got, tc.blocked)
			}
		})
	}
}

// An instance that still starts answers nothing, and can be paused.
func TestRadConvertConflictsWithAStartingInstance(t *testing.T) {
	s, _, _ := radianceServer(t)
	srv := httptest.NewServer(http.NotFoundHandler())
	t.Cleanup(srv.Close)
	s.radianceMgr.SetTestHooks(srv.URL, 10*time.Millisecond)
	s.initRadConvert(s.cfg.DataDir)
	if rec := radianceAPI(s, "POST", "/api/radiance/instances", radianceMainJSON); rec.Code != http.StatusCreated {
		t.Fatalf("add: %d %s", rec.Code, rec.Body)
	}
	if rec := radianceAPI(s, "POST", "/api/radiance/instances/main/start", ""); rec.Code != http.StatusAccepted {
		t.Fatalf("start: %d %s", rec.Code, rec.Body)
	}
	waitRadianceContainer(t, s, "main")
	rep, err := s.radConvertCoord.CheckConflicts([]int{0})
	if err != nil {
		t.Fatal(err)
	}
	if !rep.CanAcquireWithStop || len(rep.RadianceInstances) != 1 {
		t.Errorf("report = %+v", rep)
	}
}
