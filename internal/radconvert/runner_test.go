package radconvert

import (
	"context"
	"slices"
	"strings"
	"testing"

	"github.com/tmac1973/llama-toolchest/internal/containerapi"
)

func TestRunnerCPUOnlyZeroSwapAndAtomicPromote(t *testing.T) {
	g := newRunnerRig(t)
	g.Start()
	job := g.enqueue(g.job())
	done := g.waitFor(job.ID, JobStatusCompleted)
	if done.OutputRelPath != "local--demo/demo-w4.rad" || done.OutputSizeBytes != 12 {
		t.Errorf("done = %+v", done)
	}
	specs, _ := g.specs()
	if len(specs) != 1 || len(specs[0].Devices) != 0 || !slices.Contains(specs[0].Cmd, "--cpu") {
		t.Errorf("containers = %+v, want one with --cpu and no devices", specs)
	}
	if g.coord.acquireCalls != 0 || g.coord.releaseCalls != 0 {
		t.Errorf("CPU-only job triggered GPU swaps: acquire=%d release=%d", g.coord.acquireCalls, g.coord.releaseCalls)
	}
	if logs := g.RecentLogs(job.ID); !strings.Contains(strings.Join(logs, "\n"), "wrote .rad") {
		t.Errorf("missing job logs: %v", logs)
	}
}

func TestRunnerPatchResumeAndRecoverOnStartup(t *testing.T) {
	g := newRunnerRig(t)
	// Seed an orphaned container and an interrupted job with a suspended Radiance instance.
	_, _ = g.eng.Create(context.Background(), containerapi.CreateSpec{
		Name: "llama-toolchest-radconv-orphan", Image: testImage,
		Labels: map[string]string{LabelJob: "conv-orphan"},
	})
	job := g.job()
	job.ID = "conv-orphan"
	job.Status = JobStatusRunning
	job.SuspendedRadianceIDs = []string{"main-tp4"}
	job.Stages = []JobStage{{Name: StageConvert, Status: StageRunning}}
	if err := g.store.AddJob(job); err != nil {
		t.Fatal(err)
	}

	if err := g.RecoverOnStartup(context.Background()); err != nil {
		t.Fatalf("RecoverOnStartup: %v", err)
	}
	if g.eng.Containers() != 0 {
		t.Errorf("orphan container not removed: %d left", g.eng.Containers())
	}
	recovered := g.saved("conv-orphan")
	if recovered.Status != JobStatusFailed || recovered.Error != interruptedError || len(recovered.SuspendedRadianceIDs) != 0 {
		t.Errorf("recovered job = %+v", recovered)
	}
	if st := stage(t, recovered, StageConvert); st.Status != StageFailed || st.Message != interruptedStage {
		t.Errorf("recovered stage = %+v", st)
	}
	if !slices.Equal(g.coord.restored, []string{"main-tp4"}) {
		t.Errorf("restored = %v, want [main-tp4]", g.coord.restored)
	}

	// Patch to RTN (StripCalib=true) and Resume.
	strip := true
	patched, err := g.UpdateJobForResume("conv-orphan", JobPatch{StripCalib: &strip})
	if err != nil || !patched.StripCalib {
		t.Fatalf("UpdateJobForResume = %+v, %v", patched, err)
	}
	g.Start()
	if _, err := g.Resume("conv-orphan"); err != nil {
		t.Fatalf("Resume: %v", err)
	}
	if done := g.waitFor("conv-orphan", JobStatusCompleted); done.OutputSizeBytes != 12 || done.Error != "" {
		t.Errorf("resumed job = %+v", done)
	}
	if _, err := g.Resume("conv-orphan"); err == nil {
		t.Error("a completed job was resumed")
	}
}

func TestRunnerGPUAcceleratedConvertUsesGPUsFlagAndSingleSwap(t *testing.T) {
	g := newRunnerRig(t)
	g.Start()
	job := g.gpuJob()
	job.GPUs = []int{2, 3}
	g.waitFor(g.enqueue(job).ID, JobStatusCompleted)

	specs, _ := g.specs()
	if len(specs) != 1 {
		t.Fatalf("%d containers, want 1", len(specs))
	}
	spec := specs[0]
	cmd := strings.Join(spec.Cmd, " ")
	if !strings.Contains(cmd, "--gpus 0,1") || strings.Contains(cmd, "--cpu") {
		t.Errorf("expected --gpus 0,1 without --cpu, got cmd: %q", cmd)
	}
	if !slices.Contains(spec.Env, "ROCR_VISIBLE_DEVICES=2,3") {
		t.Errorf("expected ROCR_VISIBLE_DEVICES=2,3 in env, got %v", spec.Env)
	}
	if !spec.MemlockUnlimited || len(spec.Devices) == 0 || !slices.ContainsFunc(spec.SecurityOpt, func(o string) bool {
		return strings.HasPrefix(o, "seccomp=")
	}) {
		t.Errorf("the container does not have the GPU access of a Radiance instance: %+v", spec)
	}
	if g.coord.acquireCalls != 1 || g.coord.releaseCalls != 1 {
		t.Errorf("expected 1 GPU swap window, got acquire=%d release=%d", g.coord.acquireCalls, g.coord.releaseCalls)
	}
}

func TestRunnerDraftModelAndExtraSetFlags(t *testing.T) {
	g := newRunnerRig(t)
	draftDir := g.checkpoint("org--m-dflash2", `{"num_hidden_layers":1,"hidden_size":256}`)
	g.Start()
	job := g.job()
	job.DraftSource = &SourceSpec{Kind: SourceLocalCheckpoint, LocalPath: "org--m-dflash2"}
	job.ExtraSetFlags = []string{"quantization_config.quant_method=compressed-tensors"}
	g.waitFor(g.enqueue(job).ID, JobStatusCompleted)

	specs, _ := g.specs()
	if len(specs) != 1 {
		t.Fatalf("%d containers, want 1", len(specs))
	}
	cmd := strings.Join(specs[0].Cmd, " ")
	if !strings.Contains(cmd, "--draft-model "+draftDir) {
		t.Errorf("expected --draft-model %s in cmd: %q", draftDir, cmd)
	}
	if !strings.Contains(cmd, "--set quantization_config.quant_method=compressed-tensors") {
		t.Errorf("expected --set flag in cmd: %q", cmd)
	}
	if !slices.ContainsFunc(specs[0].Mounts, func(m containerapi.Mount) bool { return m.Target == draftDir && m.ReadOnly }) {
		t.Errorf("expected draft dir %s mounted RO, got mounts %+v", draftDir, specs[0].Mounts)
	}
}
