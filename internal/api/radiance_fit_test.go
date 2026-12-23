package api

import (
	"strings"
	"testing"

	"github.com/tmac1973/llama-toolchest/internal/radiance"
)

func qwen4At(ctx int) radiance.Instance {
	return radiance.Instance{ID: "radiance-llm", GPUs: []int{0, 1}, Models: []radiance.ModelEntry{
		{Name: "qwen4-35b-a3b", File: "q.rad", TP: 2, MaxModelLen: ctx, ExtraYAML: "max-num-seqs: 16"},
	}}
}

// loadAt feeds the log fits of one load: two KV groups, as Radiance
// reports them for qwen4-35b-a3b.
func loadAt(s *Server, ctx int, holds int64) {
	inst := qwen4At(ctx)
	for range 2 {
		s.radianceFitFromLog(inst, radiance.Fit{Model: "qwen4-35b-a3b", Tokens: holds, Context: int64(ctx), Loaded: true})
	}
}

// A model that loaded a little short of its context works. No load, not
// even the first, and no restart of toolchest suggests a lower context:
// on compute each lower one gave a cache short by the same 9.2K tokens
// (2026-12-16 to 19), and the page asked for a lower one again each time.
func TestRadianceLoadedShortIsUsable(t *testing.T) {
	for _, c := range []struct {
		name  string
		see   func(s *Server)
		short string
		held  int
	}{
		{"from the log", func(s *Server) { loadAt(s, 1034240, 1025076) }, "1001K usable", 1025076},
		{"from /metrics only", func(s *Server) {
			s.radianceReadFitsFrom(qwen4At(1034240), map[string]int64{"qwen4-35b-a3b": 1025076})
		}, "1001K usable", 1025076},
		{"far short", func(s *Server) { loadAt(s, 1034240, 412160) }, "402K usable", 412160},
	} {
		s := &Server{}
		c.see(s)
		inst := qwen4At(1034240)
		m := inst.Models[0]
		n := radianceNote(m, s.radianceFits.get(inst, m))
		if n.Short != c.short || n.Bad || n.UseK != 0 || n.UseSeqs != 0 || !strings.Contains(n.Text, "Leave the context as it is") {
			t.Errorf("%s: %+v", c.name, n)
		}
		if w := s.radianceContextWarnings(inst); len(w) != 0 {
			t.Errorf("%s: warnings %q", c.name, w)
		}
		// Clients see what the cache holds, at the context it was seen at.
		if got := s.radianceHeldContext(inst, m, 1034240); got != c.held {
			t.Errorf("%s: held %d, want %d", c.name, got, c.held)
		}
		if got := s.radianceHeldContext(inst, m, 1048576); got != 1048576 {
			t.Errorf("%s: held at another limit %d", c.name, got)
		}
	}
}

// A context over the one that loaded can be too large to start at all.
func TestRadianceContextOverTheLoadedOne(t *testing.T) {
	s := &Server{}
	loadAt(s, 524288, 600000)
	inst := qwen4At(1048576)
	n := radianceNote(inst.Models[0], s.radianceFits.get(inst, inst.Models[0]))
	if n.Short != "only 585K fits" || !n.Bad || n.UseK != 585 {
		t.Errorf("note %+v", n)
	}
	if w := s.radianceContextWarnings(inst); len(w) != 1 || !strings.Contains(w[0], "Use 585K or less") {
		t.Errorf("warnings %q", w)
	}
	inst = qwen4At(524288)
	if n := radianceNote(inst.Models[0], s.radianceFits.get(inst, inst.Models[0])); n.Short != "fits 585K" || n.Bad {
		t.Errorf("at the loaded context: %+v", n)
	}
}

// A default context (0) is the one the log named.
func TestRadianceNoteDefaultContext(t *testing.T) {
	s := &Server{}
	inst := qwen4At(0)
	m := inst.Models[0]
	s.radianceFitFromLog(inst, radiance.Fit{Model: m.Name, Tokens: 250000, Context: 262144, Loaded: true})
	s.radianceReadFitsFrom(inst, map[string]int64{m.Name: 250000})
	if n := radianceNote(m, s.radianceFits.get(inst, m)); n.Short != "244K usable" {
		t.Errorf("note %+v", n)
	}
	if got := s.radianceHeldContext(inst, m, 262144); got != 250000 {
		t.Errorf("held %d", got)
	}
}

// A model that did not start: advice for its sequences names no context,
// and is for the context it failed at and up.
func TestRadianceNoteNotStarted(t *testing.T) {
	s := &Server{}
	inst := qwen4At(1048576)
	m := inst.Models[0]
	fail := func(fit radiance.Fit) {
		fit.Model, fit.Context = m.Name, 1048576
		s.radianceFitFromLog(inst, fit)
	}
	at := func(ctx int) radianceFitNote {
		i := qwen4At(ctx)
		return radianceNote(i.Models[0], s.radianceFits.get(i, i.Models[0]))
	}

	fail(radiance.Fit{Seqs: 4})
	n := at(1048576)
	if n.Short != "needs max-num-seqs 4" || !n.Bad || n.UseSeqs != 4 || n.UseK != 0 ||
		!strings.Contains(n.Text, "16 of them leave too little for a context of 1024K") {
		t.Errorf("sequences: %+v", n)
	}
	if w := s.radianceContextWarnings(inst); len(w) != 1 || !strings.Contains(w[0], "Set max-num-seqs: 4") {
		t.Errorf("warnings %q", w)
	}
	if n := at(65536); n.Bad || n.Short != "" || n.UseSeqs != 0 {
		t.Errorf("at a smaller context: %+v", n)
	}
	// Clients are not told of a context no cache held.
	if got := s.radianceHeldContext(inst, m, 1048576); got != 1048576 {
		t.Errorf("held %d", got)
	}

	fail(radiance.Fit{})
	for _, ctx := range []int{1048576, 65536} {
		if n := at(ctx); n.Short != "does not fit" || !n.Bad || n.UseK != 0 || n.UseSeqs != 0 {
			t.Errorf("experts at %d: %+v", ctx, n)
		}
	}

	fail(radiance.Fit{Tokens: 800000, Approx: true})
	if n := at(1048576); n.Short != "only about 781K fits" || n.UseK != 781 {
		t.Errorf("context: %+v", n)
	}
}

// The table and the Edit dialog say that the model works, and offer no
// Use button.
func TestRadianceUsableShown(t *testing.T) {
	s, _, _ := radianceUIServer(t)
	inst := qwen4At(1034240)
	inst.Image = "stilldeadcode/radiance:2.5.0"
	if _, err := s.radiance.Add(inst); err != nil {
		t.Fatal(err)
	}
	loadAt(s, 1034240, 1025076)
	body := radianceHTMX(s, "GET", "/api/radiance/instances", nil).Body.String()
	if !strings.Contains(body, ">1001K usable</small>") || !strings.Contains(body, "Leave the context as it is") || strings.Contains(body, "only 1001K fits") {
		t.Errorf("table:\n%s", body)
	}
	form := radianceHTMX(s, "GET", "/api/radiance/instances/form?id="+inst.ID, nil).Body.String()
	if !strings.Contains(form, "The model works, for prompts up to 1001K") || strings.Contains(form, "Use 1001K") {
		t.Errorf("form:\n%s", form)
	}
}
