package radiance

import "testing"

// The lines of a real failed start: Inkling 2 Mini at 262144 on one
// R9700 with a bf16 cache (#746).
const (
	inklingLoading = "I model inkling2mini: loading on card(s) 0"
	inklingShort   = "W one --max-model-len sequence's cache (54.52 GiB) leaves the experts -31501861128 B, short of the 11.58 GiB the pinned host pool cannot hold: raise --host-pool-mib or lower --max-model-len"
)

func TestFitScannerExpertsShort(t *testing.T) {
	s := newFitScanner([]ModelEntry{{Name: "inkling2mini", MaxModelLen: 262144}, {Name: "other", MaxModelLen: 8192}})
	if _, _, ok := s.line(inklingLoading); ok {
		t.Fatal("the loading line gave a fit")
	}
	name, fit, ok := s.line(inklingShort)
	// (54.52 GiB - 31501861128 B - 11.58 GiB) / 54.52 GiB x 262144.
	if !ok || name != "inkling2mini" || fit < 65000 || fit > 65800 {
		t.Fatalf("got %q %d %v", name, fit, ok)
	}
	if _, _, ok := s.line("I kv: the pool backs 1% of the worst case"); ok {
		t.Error("another line gave a fit")
	}
}

func TestFitScannerKVGroup(t *testing.T) {
	s := newFitScanner([]ModelEntry{{Name: "a", MaxModelLen: 524288}, {Name: "b", MaxModelLen: 8192}})
	// A tag names the model, and the smallest group wins.
	name, fit, ok := s.line("W[a] kv group 'attn' holds 412160 tokens but the context limit is 524288, so a prompt longer than 412160 tokens is refused")
	if !ok || name != "a" || fit != 412160 {
		t.Fatalf("got %q %d %v", name, fit, ok)
	}
	if _, fit, _ := s.line("W[a] kv group 'idx' holds 500000 tokens but the context limit is 524288"); fit != 412160 {
		t.Errorf("larger group won: %d", fit)
	}
	// Untagged, with two models and none announced, the line is nobody's.
	s = newFitScanner([]ModelEntry{{Name: "a"}, {Name: "b"}})
	if _, _, ok := s.line("W kv group 'attn' holds 4096 tokens but the context limit is 8192"); ok {
		t.Error("an unattributed line gave a fit")
	}
}

func TestFitScannerNeedsContext(t *testing.T) {
	// The default context (0) gives nothing to scale by.
	s := newFitScanner([]ModelEntry{{Name: "inkling2mini"}})
	if _, _, ok := s.line(inklingShort); ok {
		t.Error("a fit without a context")
	}
}

func TestParseHumanBytes(t *testing.T) {
	for in, want := range map[string]int64{"1.00 KiB": 1024, "-512 B": -512, "2.00 GiB": 2 << 30} {
		if got, ok := parseHumanBytes(in); !ok || got != want {
			t.Errorf("%q = %d %v", in, got, ok)
		}
	}
	if _, ok := parseHumanBytes("12 parsecs"); ok {
		t.Error("an unknown unit")
	}
}
