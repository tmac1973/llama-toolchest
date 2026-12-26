package radconvert

import (
	"errors"
	"slices"
	"strings"
	"testing"
)

func TestFullCalibAndKLDSingleSwapWindowAndReuse(t *testing.T) {
	g := newRunnerRig(t)
	g.Start()

	// Job 1: calib -> kld_record -> rad-convert -> promote -> kld_ref in ONE swap window.
	job := g.gpuJob()
	job.UseGPUConvert = false
	job.RunCalibration = true
	job.RunKLD = true
	job.RecipeText = calibRecipe
	done := g.waitFor(g.enqueue(job).ID, JobStatusCompleted)
	specs, names := g.specs()
	if !slices.Equal(names, []string{"cal0", "kldrec", "", "kldref"}) {
		t.Fatalf("containers = %q, want [cal0, kldrec, the convert one, kldref]", names)
	}
	convert := specs[2]
	if !slices.ContainsFunc(convert.Env, func(e string) bool { return strings.HasPrefix(e, "CALIB=") }) {
		t.Errorf("rad-convert has no CALIB: %q", convert.Env)
	}
	// It triggers the rejection of recording mode in the declare checks.
	if slices.ContainsFunc(convert.Env, func(e string) bool { return strings.HasPrefix(e, "RADIANCE_CALIB_DIR=") }) {
		t.Errorf("rad-convert must not receive RADIANCE_CALIB_DIR: %q", convert.Env)
	}
	if g.coord.acquireCalls != 1 || g.coord.releaseCalls != 1 || !slices.Equal(g.coord.restored, []string{"main-tp4"}) {
		t.Errorf("expected single swap window: acquire=%d release=%d restored=%v", g.coord.acquireCalls, g.coord.releaseCalls, g.coord.restored)
	}
	if done.KLD == nil || done.KLD.Top1Agreement < 0.96 || done.KLD.ReportRelPath != "local--demo/demo-w4.kld.json" {
		t.Errorf("KLD report = %+v", done.KLD)
	}
	rec, err := g.store.Calibration(done.CalibrationID)
	if err != nil || !rec.Complete || !rec.HasKLDRef || rec.TotalLayers != 2 || rec.SizeBytes == 0 {
		t.Fatalf("calibration record = %+v, %v", rec, err)
	}

	// Job 2: reuse saved calibration -> skips calibration pass entirely!
	reuse := g.job()
	reuse.CalibrationID, reuse.RecipeText = done.CalibrationID, calibRecipe
	g.waitFor(g.enqueue(reuse).ID, JobStatusCompleted)
	if _, names := g.specs(); !slices.Equal(names, []string{""}) {
		t.Errorf("reuse job containers = %q, want only the convert one", names)
	}

	// Delete saved calibration cleans up files.
	if err := g.DeleteCalibration(done.CalibrationID); err != nil {
		t.Fatalf("DeleteCalibration: %v", err)
	}
	if _, err := g.store.Calibration(done.CalibrationID); !errors.Is(err, ErrNotFound) {
		t.Errorf("calibration still in store after delete: %v", err)
	}
	if exists(rec.DirPath) || exists(rec.KLDRefDir) {
		t.Error("the files of a deleted calibration are still there")
	}
}
