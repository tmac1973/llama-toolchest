package api

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/tmac1973/llama-toolchest/internal/generation"
	"github.com/tmac1973/llama-toolchest/internal/glb"
	"github.com/tmac1973/llama-toolchest/internal/monitor"
)

// measureRigSeed is the seed of Measure's test model, so that every
// measurement does the same work.
const measureRigSeed = 42

// measureRigSeenMiB is the least memory that a reading from inside a run
// shows: the weights alone are 1.2 GiB. With less, no reading fell into the
// run, and what the card shows is a small change of another program.
const measureRigSeenMiB = 1024

// measureRigRuns is how often Measure rigs its test model when no memory
// reading falls into the run. The monitor reads the card every 3 seconds. A
// run takes longer, and in a container on NVIDIA there is no other reading.
const measureRigRuns = 2

// measureRig is the measured test run of an instance of a per-job kind: it
// rigs the test model with the engine, records the peak, and always sets the
// reservation that the peak suggests. The caller has made room on the GPU.
func (s *Server) measureRig(inst generation.Instance, set generation.ModelSet) error {
	// Another backend may have stopped just before and still give its memory
	// back. In the baseline, that memory would make the peak too low.
	waitGPUSettled(s.gpuReading(inst.GPU), time.Now(), -1, 20*time.Second, 500*time.Millisecond)
	if err := s.genFitCheck(inst, generation.SkinTokensNeedMiB); err != nil {
		return fmt.Errorf("%w; rigging needs about %s", err, mibText(generation.SkinTokensNeedMiB))
	}
	mesh, err := glb.ParseMesh(generation.SkinTokensMeasureMesh)
	if err != nil {
		return fmt.Errorf("reading the test model: %w", err)
	}
	timeLimit := measureTimeout(set.Kind, 0)
	minutes := int(timeLimit.Minutes())
	if s.testMeasureTimeout > 0 {
		timeLimit = s.testMeasureTimeout
	}
	ctx, cancel := context.WithTimeout(context.Background(), timeLimit)
	defer cancel()

	var peak rigPeak
	for range measureRigRuns {
		stop := s.sampleRigPeak(inst)
		out, err := s.runRig(ctx, inst, set, mesh.EngineFile(), measureRigSeed)
		peak = stop()
		switch {
		case errors.Is(err, context.DeadlineExceeded):
			return withPeak(fmt.Errorf("the test was not ready after %d minutes", minutes), peak.mib)
		case errors.Is(err, errRigStopped):
			return withPeak(errors.New("the instance was stopped during the test"), peak.mib)
		case err != nil:
			return withPeak(fmt.Errorf("the test model could not be rigged: %w", err), peak.mib)
		}
		if _, err := glb.ReadRig(out, mesh); err != nil {
			return fmt.Errorf("the engine's file for the test model is wrong: %w", err)
		}
		if peak.mib >= measureRigSeenMiB {
			break
		}
	}
	if peak.mib < measureRigSeenMiB {
		return errors.New("could not read the GPU memory during the test; set a reservation of 5.5 GiB by hand")
	}

	measured, err := s.gen.Instance(inst.ID)
	if err != nil {
		return err
	}
	measured.MeasuredPeakMiB, measured.MeasuredAt, measured.MeasureEstimated = peak.mib, time.Now(), !peak.perProcess
	measured.MeasuredArgs, measured.MeasuredRAMMiB = runArgs(set, measured), peak.ramMiB
	measured.MeasuredFiles = generation.FilesKey(set)
	wasEnabled := measured.Enabled
	measured, fitErr := s.applyMeasurement(measured, set, generation.VideoSize{}, 0, 0, false)
	// Only what was measured: a user can enable or disable the instance just
	// now.
	if err := s.gen.EditInstance(inst.ID, func(i *generation.Instance) {
		i.MeasuredPeakMiB, i.MeasuredAt, i.MeasureEstimated = measured.MeasuredPeakMiB, measured.MeasuredAt, measured.MeasureEstimated
		i.MeasuredArgs, i.MeasuredRAMMiB, i.MeasuredFiles = measured.MeasuredArgs, measured.MeasuredRAMMiB, measured.MeasuredFiles
		i.ReservedMiB = measured.ReservedMiB
		if wasEnabled && !measured.Enabled {
			i.Enabled = false // the reservation does not fit
		}
	}); err != nil {
		return err
	}
	slog.Info("generation instance measured", "instance", inst.ID, "peak_mib", peak.mib, "estimated", !peak.perProcess, "reserved_mib", measured.ReservedMiB)
	if fitErr != nil {
		return measuredNoFit(measured, fitErr)
	}
	return nil
}

// rigPeak is the most memory that a test run of the engine held: mib on the
// GPU, and ramMiB in system RAM. perProcess says that mib was read from the
// program itself, and not from the use of the whole card.
type rigPeak struct {
	mib, ramMiB int
	perProcess  bool
}

// sampleRigPeak reads the memory of inst's program until stop is called, which
// returns the peak. It starts before the program, so that the card's use of
// now is the baseline.
func (s *Server) sampleRigPeak(inst generation.Instance) (stop func() rigPeak) {
	baseline := s.gpuUsedMiB(inst.GPU)
	end, result := make(chan struct{}), make(chan rigPeak, 1)
	go func() {
		tick := time.NewTicker(300 * time.Millisecond)
		defer tick.Stop()
		var card, own, ram int
		for {
			pid := s.genMgr.PID(inst.ID)
			if mib, ok := monitor.ProcessVRAMMiB(pid); ok {
				own = max(own, mib)
			}
			if mib, ok := monitor.ProcessPeakRAMMiB(pid); ok {
				ram = max(ram, mib)
			}
			card = max(card, s.gpuUsedMiB(inst.GPU)-baseline)
			select {
			case <-end:
				if own > 0 {
					result <- rigPeak{mib: own, ramMiB: ram, perProcess: true}
				} else {
					result <- rigPeak{mib: card, ramMiB: ram}
				}
				return
			case <-tick.C:
			}
		}
	}()
	return func() rigPeak {
		close(end)
		return <-result
	}
}

// rigMeasureNote says what a successful measurement of a rigging instance
// found: inst is the instance as saved after it.
func rigMeasureNote(inst generation.Instance) string {
	note := "Peak " + mibText(inst.MeasuredPeakMiB)
	if inst.MeasureEstimated {
		note += " (estimated from the whole GPU's use)"
	}
	return note + ". Reservation set to " + mibText(inst.ReservedMiB) + ", because another model can need more memory than the test model."
}
