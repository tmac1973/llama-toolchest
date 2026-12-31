package api

import (
	"strings"
	"sync"
	"time"
)

// measureLog follows a backend's log during a measured test run: which
// stage of a video job is running, what the decode did, and when the last
// line came (for the stuck-run check). The lines are sd.cpp master-1015's.
type measureLog struct {
	mu      sync.Mutex
	sampled bool // the last sampling pass has finished
	decoded bool
	// fallback: the decode ran out of memory and sd.cpp retried it
	// tiled (by frames, and maybe within frames too).
	fallback bool
	// trellis is set for a 3D model, and finishing once it is in the last
	// stage of trellis-server.
	trellis, finishing bool
	last               time.Time
}

// add reads one log line, seen at now.
func (l *measureLog) add(line string, now time.Time) {
	line = cleanLogLine(line)
	l.mu.Lock()
	defer l.mu.Unlock()
	l.last = now
	switch {
	// Not "sampling(high noise) completed": a pair's low-noise pass
	// follows it.
	case strings.Contains(line, "sampling completed"):
		l.sampled = true
	case strings.Contains(line, "decode_first_stage completed"):
		l.decoded = true
	case strings.Contains(line, "decode ran out of memory; retrying with"):
		l.fallback = true
	case l.trellis && model3DPhase(line) == phase3DFinishing:
		l.finishing = true
	}
}

// lastStage says a 3D model is in its last stage, which reduces the mesh
// and packs the file. The memory in use then is no part of the peak: on
// ROCm and CUDA the reduction takes up to 13 GiB for up to 3 seconds
// (R9700), and trellis-server does it on the CPU when the card does not
// have that memory. So a reading that happens to fall in those seconds must
// not decide the reservation.
func (l *measureLog) lastStage() bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.finishing
}

// quiet is how long the run has shown no work: no log line since the GPU
// was busy at busyAt, or since start. In the last stage of a 3D model it is
// always 0, because the work there is mostly on the CPU: a Vulkan build
// reduced a mesh of 19 million faces in 185 seconds without a line.
func (l *measureLog) quiet(start, busyAt, now time.Time) time.Duration {
	if l.lastStage() {
		return 0
	}
	return now.Sub(latestTime(busyAt, l.lastLine(), start))
}

// stage names the part of a video job that was running.
func (l *measureLog) stage() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	switch {
	case l.decoded:
		return "after the decode"
	case l.sampled:
		return "during the decode"
	default:
		return "during sampling"
	}
}

// lastLine is when the last log line came; zero before any.
func (l *measureLog) lastLine() time.Time {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.last
}

// decodeFallback says the decode did not fit at once and was retried tiled.
func (l *measureLog) decodeFallback() bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.fallback
}
