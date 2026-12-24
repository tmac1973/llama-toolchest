package radconvert

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/tmac1973/llama-toolchest/internal/containerapi"
	"github.com/tmac1973/llama-toolchest/internal/monitor"
	"github.com/tmac1973/llama-toolchest/internal/radiance"
	"github.com/tmac1973/llama-toolchest/internal/radiance/radiancetest"
)

func TestFullCalibAndKLDSingleSwapWindowAndReuse(t *testing.T) {
	base := t.TempDir()
	dataDir := filepath.Join(base, "data")
	modelsDir := filepath.Join(base, "models")
	ckptDir := filepath.Join(modelsDir, "rad", "org--m")
	os.MkdirAll(ckptDir, 0o755)
	os.WriteFile(filepath.Join(ckptDir, "config.json"), []byte(`{"model_type":"gemma4","num_hidden_layers":4,"hidden_size":256,"intermediate_size":512}`), 0o644)

	store := LoadStore(dataDir)
	eng := radiancetest.NewFakeEngine(dataDir)
	eng.Images["stilldeadcode/radiance:2.4.1"] = true

	sampleKLD, err := os.ReadFile(filepath.Join("testdata", "kld-out-sample.json"))
	if err != nil {
		t.Fatal(err)
	}

	var stagesRan []string
	eng.OnStart = func(spec containerapi.CreateSpec) (bool, int, []string) {
		if spec.Labels[LabelJob] == "" {
			return false, 0, nil
		}
		switch {
		case strings.Contains(spec.Name, "-cal"):
			stagesRan = append(stagesRan, "calib+kldrec")
			// Write dummy Hessian file inside RW mount.
			for _, m := range spec.Mounts {
				if !m.ReadOnly {
					os.WriteFile(filepath.Join(m.Target, "blk.0.gram"), []byte("HESSIAN"), 0o644)
				}
			}
			return true, 0, []string{"calibration recorded"}
		case strings.Contains(spec.Name, "-kldref"):
			stagesRan = append(stagesRan, "kldref")
			for _, m := range spec.Mounts {
				if !m.ReadOnly {
					os.WriteFile(filepath.Join(m.Target, "kld.json"), sampleKLD, 0o644)
				}
			}
			return true, 0, []string{"kld scored"}
		default:
			stagesRan = append(stagesRan, "convert")
			for _, e := range spec.Env {
				if strings.HasPrefix(e, "RADIANCE_CALIB_DIR=") {
					t.Errorf("rad-convert must not receive RADIANCE_CALIB_DIR (triggers recording-mode declare rejection): %q", e)
				}
			}
			for i, a := range spec.Cmd {
				if a == "-o" && i+1 < len(spec.Cmd) {
					os.MkdirAll(filepath.Dir(spec.Cmd[i+1]), 0o755)
					os.WriteFile(spec.Cmd[i+1], []byte("RADCALIBRATED"), 0o644)
				}
			}
			return true, 0, []string{"rad-convert ok"}
		}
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

	// Job 1: combined calib + kld_record -> rad-convert -> promote -> kld_ref in ONE swap window.
	j1, err := runner.Enqueue(Job{
		Image:                    "stilldeadcode/radiance:2.4.1",
		Source:                   SourceSpec{Kind: SourceLocalCheckpoint, LocalPath: "org--m"},
		Target:                   TargetSpec{TP: 2, VRAMPerGPUMiB: 32768, HostRAMBudgetMiB: 64 * 1024},
		RecipeText:               "blk.*.attn_q.weight gptq codes=i4 calib=$CALIB\n",
		OutputSlug:               "gemma4",
		OutputFilename:           "gemma4-iq4r.rad",
		RunCalibration:           true,
		RunKLD:                   true,
		GPUs:                     []int{0, 1},
		PauseConflictingRadiance: true,
	})
	if err != nil {
		t.Fatalf("Enqueue j1: %v", err)
	}
	done1 := waitForJobStatus(t, store, j1.ID, JobStatusCompleted)
	if !slices.Equal(stagesRan, []string{"calib+kldrec", "convert", "kldref"}) {
		t.Errorf("stagesRan = %v, want [calib+kldrec convert kldref]", stagesRan)
	}
	if coord.acquireCalls != 1 || coord.releaseCalls != 1 || !slices.Equal(coord.restored, []string{"main-tp4"}) {
		t.Errorf("expected single swap window: acquire=%d release=%d restored=%v", coord.acquireCalls, coord.releaseCalls, coord.restored)
	}
	if done1.KLD == nil || done1.KLD.Top1Agreement < 0.96 || done1.KLD.ReportRelPath != "local--gemma4/gemma4-iq4r.kld.json" {
		t.Errorf("KLD report = %+v", done1.KLD)
	}
	if done1.CalibrationID == "" {
		t.Fatalf("CalibrationID empty")
	}

	// Job 2: reuse saved calibration -> skips calibration pass entirely!
	stagesRan = nil
	j2, err := runner.Enqueue(Job{
		Image:                    "stilldeadcode/radiance:2.4.1",
		Source:                   SourceSpec{Kind: SourceLocalCheckpoint, LocalPath: "org--m"},
		RecipeText:               "blk.*.attn_q.weight gptq codes=i6 calib=$CALIB\n",
		OutputSlug:               "gemma4",
		OutputFilename:           "gemma4-iq6r.rad",
		CalibrationID:            done1.CalibrationID,
		RunCalibration:           false,
		RunKLD:                   false,
	})
	if err != nil {
		t.Fatalf("Enqueue j2: %v", err)
	}
	waitForJobStatus(t, store, j2.ID, JobStatusCompleted)
	if !slices.Equal(stagesRan, []string{"convert"}) {
		t.Errorf("reuse job stagesRan = %v, want [convert]", stagesRan)
	}

	// Delete saved calibration cleans up files.
	if err := runner.DeleteCalibration(done1.CalibrationID); err != nil {
		t.Fatalf("DeleteCalibration: %v", err)
	}
	if _, err := store.Calibration(done1.CalibrationID); err != ErrNotFound {
		t.Errorf("calibration still in store after delete")
	}
}
