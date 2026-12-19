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
		s.radianceFitFromLog(inst, radiance.Fit{Model: "qwen4-35b-a3b", Tokens: holds, Context: int64(ctx)})
	}
}

// The loads on compute (2026-12-19): each lower context gave a cache
// short by the same 9.2K tokens, so lowering it never helps.
func TestRadianceCacheFollowsContext(t *testing.T) {
	s := &Server{}
	loadAt(s, 1034240, 1025076)
	inst := qwen4At(1025024)
	m := inst.Models[0]
	if fit := s.radianceFits.get(inst, m); fit.Follows {
		t.Fatalf("one load marked: %+v", fit)
	}
	loadAt(s, 1025024, 1015856)
	fit := s.radianceFits.get(inst, m)
	if !fit.Follows || fit.Gap() != 9168 {
		t.Fatalf("two loads: %+v", fit)
	}
	w := s.radianceContextWarnings(inst)
	if len(w) != 1 || !strings.Contains(w[0], "does not make it fit") || strings.Contains(w[0], "Use ") {
		t.Errorf("warnings %q", w)
	}

	// A /metrics reading of the same load keeps the mark.
	s.radianceReadFitsFrom(inst, map[string]int64{m.Name: 1015856})
	if fit := s.radianceFits.get(inst, m); !fit.Follows || fit.Context != 1025024 {
		t.Errorf("after /metrics: %+v", fit)
	}

	// Clients see what the cache holds, at the context it was seen at.
	if got := s.radianceHeldContext(inst, m, 1025024); got != 1015856 {
		t.Errorf("held %d", got)
	}
	if got := s.radianceHeldContext(inst, m, 1048576); got != 1048576 {
		t.Errorf("held at another limit %d", got)
	}
	// The mark is for the context it was seen at.
	other := qwen4At(1048576)
	if radianceFollowsAt(other.Models[0], s.radianceFits.get(other, other.Models[0])) {
		t.Error("marked at another context")
	}
}

// A cache that stays the same size when the context is lowered is
// short of the room on the card: a smaller context fits.
func TestRadianceCacheShortOfRoom(t *testing.T) {
	s := &Server{}
	loadAt(s, 524288, 412160)
	loadAt(s, 458752, 412160)
	inst := qwen4At(458752)
	fit := s.radianceFits.get(inst, inst.Models[0])
	if fit.Follows {
		t.Fatalf("marked: %+v", fit)
	}
	if w := s.radianceContextWarnings(inst); len(w) != 1 || !strings.Contains(w[0], "Use 402K or less") {
		t.Errorf("warnings %q", w)
	}
	// A cache that holds the whole context is not capped.
	loadAt(s, 393216, 393216)
	inst = qwen4At(393216)
	if got := s.radianceHeldContext(inst, inst.Models[0], 393216); got != 393216 {
		t.Errorf("held %d", got)
	}
}

func TestRadianceCacheFollows(t *testing.T) {
	f := func(ctx, held int64) radianceFit { return radianceFit{Context: ctx, LogTokens: held} }
	for _, c := range []struct {
		name string
		a, b radianceFit
		want bool
	}{
		{"same gap lower", f(1034240, 1025076), f(1025024, 1015856), true},
		{"same gap higher", f(1025024, 1015856), f(1034240, 1025076), true},
		{"cache stays", f(524288, 412160), f(458752, 412160), false},
		{"moved a little", f(524288, 412160), f(458752, 402000), false},
		{"second fits", f(524288, 412160), f(400000, 400000), false},
		{"same context", f(524288, 412160), f(524288, 400000), false},
		{"estimate", radianceFit{Context: 1034240, LogTokens: 1025076, Approx: true}, f(1025024, 1015856), false},
	} {
		if got := radianceCacheFollows(c.a, c.b); got != c.want {
			t.Errorf("%s: %v", c.name, got)
		}
	}
}

// The table and the Edit dialog say that a smaller context does not
// help, and offer no Use button.
func TestRadianceFollowsShown(t *testing.T) {
	s, _, _ := radianceUIServer(t)
	inst := qwen4At(1025024)
	inst.Image = "stilldeadcode/radiance:2.5.0"
	if _, err := s.radiance.Add(inst); err != nil {
		t.Fatal(err)
	}
	loadAt(s, 1034240, 1025076)
	loadAt(s, 1025024, 1015856)
	body := radianceHTMX(s, "GET", "/api/radiance/instances", nil).Body.String()
	if !strings.Contains(body, "992K usable") || !strings.Contains(body, "about 9168 fewer tokens") || strings.Contains(body, "only 992K fits") {
		t.Errorf("table:\n%s", body)
	}
	form := radianceHTMX(s, "GET", "/api/radiance/instances/form?id="+inst.ID, nil).Body.String()
	if !strings.Contains(form, "a smaller context does not help") || strings.Contains(form, "Use 992K") {
		t.Errorf("form:\n%s", form)
	}
}
