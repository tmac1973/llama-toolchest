package api

import (
	"strings"
	"testing"

	"github.com/tmac1973/llama-toolchest/internal/generation"
)

// Recommendations plan on the cards without what toolchest's own engines
// reserve: a model can be downloaded for later while they hold the GPUs.
// The note says what they hold.
func TestRecommendProfileLeavesOutOwnEngines(t *testing.T) {
	s := vramServer(t)
	addInstance(t, s, generation.Instance{ID: "flux", GPU: 0, Port: 1, Enabled: true, ReservedMiB: 40000})
	if hw := s.hardware(); hw.GPUs[0].ReservedMiB == 0 {
		t.Fatal("the test reservation does not count for loads; the test checks nothing")
	}
	p := s.recommendProfile()
	if g := p.Hardware.GPUs[0]; g.ReservedMiB != 0 || g.EvictableMiB != 0 {
		t.Errorf("recommendation card = %+v, want no reservations", g)
	}
	note := s.recommendEnginesNote()
	if !strings.Contains(note, "1 generation instance reserves memory") || !strings.Contains(note, "downloaded for later") {
		t.Errorf("note = %q", note)
	}
	line, _ := profileLine(p)
	if strings.Contains(line, "reserved") {
		t.Errorf("profile line still counts reservations: %q", line)
	}
}

func TestRecommendEnginesNoteEmpty(t *testing.T) {
	if note := newTestServer(t).recommendEnginesNote(); note != "" {
		t.Errorf("note with nothing running = %q", note)
	}
}

func TestGPUListText(t *testing.T) {
	for want, gpus := range map[string][]int{"GPU 1": {1}, "GPUs 0 and 1": {0, 1}, "GPUs 0, 1 and 2": {0, 1, 2}} {
		if got := gpuListText(gpus); got != want {
			t.Errorf("gpuListText(%v) = %q, want %q", gpus, got, want)
		}
	}
}
