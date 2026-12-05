package api

import (
	"time"

	"github.com/tmac1973/llama-toolchest/internal/benchmark"
	"github.com/tmac1973/llama-toolchest/internal/generation"
)

// Units of a generation job's outputs in Live Performance.
const (
	genUnitImage   = "image"
	genUnitVideo   = "video"
	genUnitSong    = "song"
	genUnitUpscale = "upscale"
)

// genTarget is a generation instance's engine target: "gen:<id>".
func genTarget(id string) string { return "gen:" + id }

// recordGenTiming adds a successful generation job to Live Performance:
// outputs of unit made by inst, from started (when the backend began the
// work, so queue wait and backend start are left out) until now. Nothing
// is recorded without an output or a start time.
func (s *Server) recordGenTiming(inst generation.Instance, unit string, outputs int, started time.Time) {
	if outputs < 1 || started.IsZero() || s.bench == nil {
		return
	}
	s.bench.RecordTiming(benchmark.TimingSample{
		Timestamp:  time.Now(),
		Engine:     genTarget(inst.ID),
		ModelID:    inst.Name,
		JobSeconds: time.Since(started).Seconds(),
		Outputs:    outputs,
		OutputUnit: unit,
	})
}
