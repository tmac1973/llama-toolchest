package radconvert

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/tmac1973/llama-toolchest/internal/containerapi"
	"github.com/tmac1973/llama-toolchest/internal/monitor"
	"github.com/tmac1973/llama-toolchest/internal/radiance"
	"github.com/tmac1973/llama-toolchest/internal/radiance/radiancetest"
)

type fakeGPUCoord struct {
	mu           sync.Mutex
	report       GPUConflictReport
	acquireCalls int
	releaseCalls int
	paused       []string
	restored     []string
	activeJob    string
	activeGPUs   []int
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
	f.activeJob = jobID
	f.activeGPUs = slices.Clone(gpus)
	f.paused = append(f.paused, pauseRadianceIDs...)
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
	f.restored = append(f.restored, restoreIDs...)
	return nil
}

func (f *fakeGPUCoord) ActiveJobGPUs() (string, []int) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.activeJob, slices.Clone(f.activeGPUs)
}

func (f *fakeGPUCoord) WaitRadianceReady(context.Context, string) error { return nil }

func waitForJobStatus(t *testing.T, s *Store, id string, want string) Job {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		j, err := s.Job(id)
		if err == nil && j.Status == want {
			return j
		}
		time.Sleep(15 * time.Millisecond)
	}
	j, _ := s.Job(id)
	t.Fatalf("job %s status = %q (err=%q), want %q", id, j.Status, j.Error, want)
	return j
}

func TestRunnerCPUOnlyZeroSwapAndAtomicPromote(t *testing.T) {
	base := t.TempDir()
	dataDir := filepath.Join(base, "data")
	modelsDir := filepath.Join(base, "models")
	ckptDir := filepath.Join(modelsDir, "rad", "org--m")
	os.MkdirAll(ckptDir, 0o755)
	os.WriteFile(filepath.Join(ckptDir, "config.json"), []byte(`{"num_hidden_layers":2,"hidden_size":256}`), 0o644)

	store := LoadStore(dataDir)
	eng := radiancetest.NewFakeEngine(dataDir)
	eng.Images["stilldeadcode/radiance:2.4.1"] = true
	eng.OnStart = func(spec containerapi.CreateSpec) (bool, int, []string) {
		if spec.Labels[LabelJob] != "" {
			// Verify CPU-only rad-convert passes --cpu and no GPU devices.
			if len(spec.Devices) != 0 {
				t.Errorf("CPU-only rad-convert attached devices %v", spec.Devices)
			}
			// Write fake .rad output to the -o target.
			for i, a := range spec.Cmd {
				if a == "-o" && i+1 < len(spec.Cmd) {
					os.MkdirAll(filepath.Dir(spec.Cmd[i+1]), 0o755)
					os.WriteFile(spec.Cmd[i+1], []byte("RADDATA12345"), 0o644)
				}
			}
			return true, 0, []string{"converting layer 0", "wrote .rad"}
		}
		return false, 0, nil
	}

	coord := &fakeGPUCoord{}
	placementFn := func(context.Context) (radiance.Placement, []monitor.GPUInfo, error) {
		return radiance.Placement{Mode: radiance.PlaceHost, DataDir: dataDir, ModelsDir: modelsDir}, nil, nil
	}
	runner := NewRunner(store, eng, placementFn, coord, nil, dataDir, modelsDir)
	runner.Start()
	defer runner.Stop()

	job, err := runner.Enqueue(Job{
		Image:          "stilldeadcode/radiance:2.4.1",
		Source:         SourceSpec{Kind: SourceLocalCheckpoint, LocalPath: "org--m"},
		RecipeText:     "blk.*.attn_q.weight rtn codes=i4 group=128 scale=f16\n",
		OutputSlug:     "demo",
		OutputFilename: "demo-w4.rad",
	})
	if err != nil {
		t.Fatalf("Enqueue: %v", err)
	}
	done := waitForJobStatus(t, store, job.ID, JobStatusCompleted)
	if done.OutputRelPath != "local--demo/demo-w4.rad" || done.OutputSizeBytes != 12 {
		t.Errorf("done = %+v", done)
	}
	if coord.acquireCalls != 0 || coord.releaseCalls != 0 {
		t.Errorf("CPU-only job triggered GPU swaps: acquire=%d release=%d", coord.acquireCalls, coord.releaseCalls)
	}
	if logs := runner.RecentLogs(job.ID); len(logs) == 0 || !strings.Contains(strings.Join(logs, "\n"), "wrote .rad") {
		t.Errorf("missing job logs: %v", logs)
	}
}

func TestRunnerPatchResumeAndRecoverOnStartup(t *testing.T) {
	base := t.TempDir()
	dataDir := filepath.Join(base, "data")
	modelsDir := filepath.Join(base, "models")
	ckptDir := filepath.Join(modelsDir, "rad", "org--m")
	os.MkdirAll(ckptDir, 0o755)
	os.WriteFile(filepath.Join(ckptDir, "config.json"), []byte(`{"num_hidden_layers":2,"hidden_size":256}`), 0o644)

	store := LoadStore(dataDir)
	eng := radiancetest.NewFakeEngine(dataDir)
	eng.Images["stilldeadcode/radiance:2.4.1"] = true

	// Seed an orphaned container and an interrupted job with a suspended Radiance instance.
	_, _ = eng.Create(context.Background(), containerapi.CreateSpec{
		Name: "llama-toolchest-radconv-orphan", Image: "stilldeadcode/radiance:2.4.1",
		Labels: map[string]string{LabelJob: "conv-orphan"},
	})
	_ = store.AddJob(Job{
		ID:                   "conv-orphan",
		Status:               JobStatusRunning,
		Image:                "stilldeadcode/radiance:2.4.1",
		Source:               SourceSpec{Kind: SourceLocalCheckpoint, LocalPath: "org--m"},
		RecipeText:           "blk.*.attn_q.weight gptq codes=i4 calib=$CALIB\n",
		OutputSlug:           "demo",
		OutputFilename:       "demo.rad",
		SuspendedRadianceIDs: []string{"main-tp4"},
		Stages:               []JobStage{{Name: StageConvert, Status: StageRunning}},
	})

	coord := &fakeGPUCoord{}
	placementFn := func(context.Context) (radiance.Placement, []monitor.GPUInfo, error) {
		return radiance.Placement{Mode: radiance.PlaceHost, DataDir: dataDir, ModelsDir: modelsDir}, nil, nil
	}
	runner := NewRunner(store, eng, placementFn, coord, nil, dataDir, modelsDir)
	if err := runner.RecoverOnStartup(context.Background()); err != nil {
		t.Fatalf("RecoverOnStartup: %v", err)
	}
	if eng.Containers() != 0 {
		t.Errorf("orphan container not removed: %d left", eng.Containers())
	}
	recovered, _ := store.Job("conv-orphan")
	if recovered.Status != JobStatusFailed || len(recovered.SuspendedRadianceIDs) != 0 {
		t.Errorf("recovered job = %+v", recovered)
	}
	if !slices.Equal(coord.restored, []string{"main-tp4"}) {
		t.Errorf("restored = %v, want [main-tp4]", coord.restored)
	}

	// Patch to RTN (StripCalib=true) and Resume.
	strip := true
	patched, err := runner.UpdateJobForResume("conv-orphan", JobPatch{StripCalib: &strip})
	if err != nil || !patched.StripCalib {
		t.Fatalf("UpdateJobForResume = %+v, %v", patched, err)
	}

	eng.OnStart = func(spec containerapi.CreateSpec) (bool, int, []string) {
		if spec.Labels[LabelJob] != "" {
			for i, a := range spec.Cmd {
				if a == "-o" && i+1 < len(spec.Cmd) {
					os.MkdirAll(filepath.Dir(spec.Cmd[i+1]), 0o755)
					os.WriteFile(spec.Cmd[i+1], []byte("RESUMED"), 0o644)
				}
			}
			return true, 0, []string{"resumed ok"}
		}
		return false, 0, nil
	}
	runner.Start()
	defer runner.Stop()
	if _, err := runner.Resume("conv-orphan"); err != nil {
		t.Fatalf("Resume: %v", err)
	}
	done := waitForJobStatus(t, store, "conv-orphan", JobStatusCompleted)
	if done.OutputSizeBytes != 7 {
		t.Errorf("resumed output size = %d, want 7", done.OutputSizeBytes)
	}
}

func TestRunnerGPUAcceleratedConvertUsesGPUsFlagAndSingleSwap(t *testing.T) {
	base := t.TempDir()
	dataDir := filepath.Join(base, "data")
	modelsDir := filepath.Join(base, "models")
	ckptDir := filepath.Join(modelsDir, "rad", "org--m")
	os.MkdirAll(ckptDir, 0o755)
	os.WriteFile(filepath.Join(ckptDir, "config.json"), []byte(`{"num_hidden_layers":2,"hidden_size":256}`), 0o644)

	store := LoadStore(dataDir)
	eng := radiancetest.NewFakeEngine(dataDir)
	eng.Images["stilldeadcode/radiance:2.13.0"] = true
	var gotCmd []string
	var gotEnv []string
	eng.OnStart = func(spec containerapi.CreateSpec) (bool, int, []string) {
		if spec.Labels[LabelJob] != "" {
			gotCmd = slices.Clone(spec.Cmd)
			gotEnv = slices.Clone(spec.Env)
			for i, a := range spec.Cmd {
				if a == "-o" && i+1 < len(spec.Cmd) {
					os.MkdirAll(filepath.Dir(spec.Cmd[i+1]), 0o755)
					os.WriteFile(spec.Cmd[i+1], []byte("RADGPU12345"), 0o644)
				}
			}
			return true, 0, []string{"gpu rad-convert ok"}
		}
		return false, 0, nil
	}

	coord := &fakeGPUCoord{
		report: GPUConflictReport{
			RadianceInstances:  []RadianceConflictInfo{{ID: "main-tp4", GPUs: []int{0, 1}}},
			CanAcquireWithStop: true,
		},
	}
	placementFn := func(context.Context) (radiance.Placement, []monitor.GPUInfo, error) {
		return radiance.Placement{Mode: radiance.PlaceHost, DataDir: dataDir, ModelsDir: modelsDir}, nil, nil
	}
	runner := NewRunner(store, eng, placementFn, coord, nil, dataDir, modelsDir)
	runner.Start()
	defer runner.Stop()

	job, err := runner.Enqueue(Job{
		Image:                    "stilldeadcode/radiance:2.13.0",
		Source:                   SourceSpec{Kind: SourceLocalCheckpoint, LocalPath: "org--m"},
		RecipeText:               "blk.*.attn_q.weight gptq codes=u4 tcq=16 calib=$CALIB\n",
		OutputSlug:               "demo",
		OutputFilename:           "demo-gpu.rad",
		UseGPUConvert:            true,
		GPUs:                     []int{2, 3},
		PauseConflictingRadiance: true,
	})
	if err != nil {
		t.Fatalf("Enqueue: %v", err)
	}
	waitForJobStatus(t, store, job.ID, JobStatusCompleted)

	cmdStr := strings.Join(gotCmd, " ")
	if !strings.Contains(cmdStr, "--gpus 0,1") || strings.Contains(cmdStr, "--cpu") {
		t.Errorf("expected --gpus 0,1 without --cpu, got cmd: %q", cmdStr)
	}
	if !slices.Contains(gotEnv, "ROCR_VISIBLE_DEVICES=2,3") {
		t.Errorf("expected ROCR_VISIBLE_DEVICES=2,3 in env, got %v", gotEnv)
	}
	if coord.acquireCalls != 1 || coord.releaseCalls != 1 {
		t.Errorf("expected 1 GPU swap window, got acquire=%d release=%d", coord.acquireCalls, coord.releaseCalls)
	}
}

func TestRunnerDraftModelAndExtraSetFlags(t *testing.T) {
	base := t.TempDir()
	dataDir := filepath.Join(base, "data")
	modelsDir := filepath.Join(base, "models")
	ckptDir := filepath.Join(modelsDir, "rad", "org--base")
	draftDir := filepath.Join(modelsDir, "rad", "org--base-dflash2")
	os.MkdirAll(ckptDir, 0o755)
	os.MkdirAll(draftDir, 0o755)
	os.WriteFile(filepath.Join(ckptDir, "config.json"), []byte(`{"num_hidden_layers":2,"hidden_size":256}`), 0o644)
	os.WriteFile(filepath.Join(draftDir, "config.json"), []byte(`{"num_hidden_layers":1,"hidden_size":256}`), 0o644)

	store := LoadStore(dataDir)
	eng := radiancetest.NewFakeEngine(dataDir)
	eng.Images["stilldeadcode/radiance:2.13.0"] = true
	var gotCmd []string
	var gotMounts []containerapi.Mount
	eng.OnStart = func(spec containerapi.CreateSpec) (bool, int, []string) {
		if spec.Labels[LabelJob] != "" {
			gotCmd = slices.Clone(spec.Cmd)
			gotMounts = slices.Clone(spec.Mounts)
			for i, a := range spec.Cmd {
				if a == "-o" && i+1 < len(spec.Cmd) {
					os.MkdirAll(filepath.Dir(spec.Cmd[i+1]), 0o755)
					os.WriteFile(spec.Cmd[i+1], []byte("RADDRAFT123"), 0o644)
				}
			}
			return true, 0, []string{"rad-convert with draft ok"}
		}
		return false, 0, nil
	}

	coord := &fakeGPUCoord{}
	placementFn := func(context.Context) (radiance.Placement, []monitor.GPUInfo, error) {
		return radiance.Placement{Mode: radiance.PlaceHost, DataDir: dataDir, ModelsDir: modelsDir}, nil, nil
	}
	runner := NewRunner(store, eng, placementFn, coord, nil, dataDir, modelsDir)
	runner.Start()
	defer runner.Stop()

	job, err := runner.Enqueue(Job{
		Image:          "stilldeadcode/radiance:2.13.0",
		Source:         SourceSpec{Kind: SourceLocalCheckpoint, LocalPath: "org--base"},
		DraftSource:    &SourceSpec{Kind: SourceLocalCheckpoint, LocalPath: "org--base-dflash2"},
		ExtraSetFlags:  []string{"quantization_config.quant_method=compressed-tensors"},
		RecipeText:     "dflash.fc.weight rtn codes=i8 group=128 scale=f16\nblk.*.attn_q.weight rtn codes=i4 group=128 scale=f16\n",
		OutputSlug:     "demo-df2",
		OutputFilename: "demo-df2.rad",
	})
	if err != nil {
		t.Fatalf("Enqueue: %v", err)
	}
	waitForJobStatus(t, store, job.ID, JobStatusCompleted)

	cmdStr := strings.Join(gotCmd, " ")
	if !strings.Contains(cmdStr, "--draft-model "+draftDir) {
		t.Errorf("expected --draft-model %s in cmd: %q", draftDir, cmdStr)
	}
	if !strings.Contains(cmdStr, "--set quantization_config.quant_method=compressed-tensors") {
		t.Errorf("expected --set flag in cmd: %q", cmdStr)
	}
	mountedDraft := false
	for _, m := range gotMounts {
		if m.Target == draftDir && m.ReadOnly {
			mountedDraft = true
		}
	}
	if !mountedDraft {
		t.Errorf("expected draft dir %s mounted RO, got mounts %+v", draftDir, gotMounts)
	}
}
