package radiance

import "testing"

// The lines of two real failed starts: Inkling 2 Mini on one R9700 with
// a bf16 cache (#746), at 262144 and then at 64512 (63K, the first
// start's estimate).
const (
	inklingLoading = "I model inkling2mini: loading on card(s) 0"
	inklingShort   = "W one --max-model-len sequence's cache (54.52 GiB) leaves the experts -31501861128 B, short of the 11.58 GiB the pinned host pool cannot hold: raise --host-pool-mib or lower --max-model-len"
	inklingShort63 = "W one --max-model-len sequence's cache (14.57 GiB) leaves the experts 10.82 GiB, short of the 11.58 GiB the pinned host pool cannot hold: raise --host-pool-mib or lower --max-model-len"
)

func inklingAt(ctx int) Instance {
	return Instance{ID: "inkling", GPUs: []int{0}, Models: []ModelEntry{{Name: "inkling2mini", File: "i.rad", MaxModelLen: ctx}, {Name: "other", MaxModelLen: 8192}}}
}

func TestFitScannerExpertsShort(t *testing.T) {
	s := newFitScanner(inklingAt(262144), nil)
	if _, ok := s.line(inklingLoading); ok {
		t.Fatal("the loading line gave a fit")
	}
	fit, ok := s.line(inklingShort)
	// (54.52 GiB - 31501861128 B - 11.58 GiB) / 54.52 GiB x 262144: one
	// line prices all of the cache as context, so it is an estimate.
	if !ok || fit.Model != "inkling2mini" || !fit.Approx || fit.Tokens < 65000 || fit.Tokens > 65800 {
		t.Fatalf("got %+v %v", fit, ok)
	}
	if _, ok := s.line("I kv: the pool backs 1% of the worst case"); ok {
		t.Error("another line gave a fit")
	}
}

// A second start at another context separates the cache's fixed part
// from its cost per token, and gives the context that fits.
func TestFitScannerTwoStarts(t *testing.T) {
	memo := &fitMemo{}
	s := newFitScanner(inklingAt(262144), memo)
	s.line(inklingLoading)
	s.line(inklingShort)

	s = newFitScanner(inklingAt(64512), memo)
	s.line(inklingLoading)
	fit, ok := s.line(inklingShort63)
	// About 217 KB a token over 1.6 GB fixed: about 60,700 tokens, so
	// 59K (60416) fits and 63K did not.
	if !ok || fit.Approx || fit.Tokens < 60416 || fit.Tokens >= 61440 {
		t.Fatalf("got %+v %v", fit, ok)
	}

	// Other settings: the earlier start says nothing about them.
	inst := inklingAt(32768)
	inst.Models[0].ExtraYAML = "kv-cache-dtype: i8"
	s = newFitScanner(inst, memo)
	s.line(inklingLoading)
	if fit, _ := s.line(inklingShort63); !fit.Approx {
		t.Errorf("solved across settings: %+v", fit)
	}
}

func TestFitScannerKVGroup(t *testing.T) {
	s := newFitScanner(Instance{Models: []ModelEntry{{Name: "a", MaxModelLen: 524288}, {Name: "b", MaxModelLen: 8192}}}, nil)
	// A tag names the model, and the smallest group wins.
	fit, ok := s.line("W[a] kv group 'attn' holds 412160 tokens but the context limit is 524288, so a prompt longer than 412160 tokens is refused")
	if !ok || fit.Model != "a" || fit.Tokens != 412160 || fit.Context != 524288 || fit.Approx {
		t.Fatalf("got %+v %v", fit, ok)
	}
	if fit, _ := s.line("W[a] kv group 'idx' holds 500000 tokens but the context limit is 524288"); fit.Tokens != 412160 {
		t.Errorf("larger group won: %d", fit.Tokens)
	}
	// Untagged, with two models and none announced, the line is nobody's.
	s = newFitScanner(Instance{Models: []ModelEntry{{Name: "a"}, {Name: "b"}}}, nil)
	if _, ok := s.line("W kv group 'attn' holds 4096 tokens but the context limit is 8192"); ok {
		t.Error("an unattributed line gave a fit")
	}
}

// A reload changes the models without a new run: use makes the lines
// name the models of the config Radiance read last.
func TestFitScannerUse(t *testing.T) {
	s := newFitScanner(Instance{Models: []ModelEntry{{Name: "a"}, {Name: "b"}}}, nil)
	line := "W[c] kv group 'attn' holds 4096 tokens but the context limit is 8192"
	if _, ok := s.line(line); ok {
		t.Fatal("a model the run does not have gave a fit")
	}
	s.use(Instance{Models: []ModelEntry{{Name: "a"}, {Name: "c", MaxModelLen: 8192}}})
	if fit, ok := s.line(line); !ok || fit.Model != "c" || fit.Tokens != 4096 || fit.Context != 8192 {
		t.Errorf("got %+v %v", fit, ok)
	}
}

func TestFitScannerNeedsContext(t *testing.T) {
	// The default context (0) gives nothing to scale by.
	s := newFitScanner(Instance{Models: []ModelEntry{{Name: "inkling2mini"}}}, nil)
	if _, ok := s.line(inklingShort); ok {
		t.Error("a fit without a context")
	}
}

func TestParseHumanBytes(t *testing.T) {
	for in, want := range map[string]int64{"1.00 KiB": 1024, "-512 B": -512, "2.00 GiB": 2 << 30} {
		if got, ok := parseHumanBytes(in); !ok || got != want {
			t.Errorf("%q = %d %v", in, got, ok)
		}
	}
	for _, bad := range []string{"12 parsecs", "", "1.00", "GiB", "x GiB", "1.00 gib", "NaN GiB", "Inf MiB", "-Inf B"} {
		if got, ok := parseHumanBytes(bad); ok {
			t.Errorf("%q = %d, want refused", bad, got)
		}
	}
}

// Settings that differ only in where a "|" falls give different keys.
func TestFitKeyIsUnambiguous(t *testing.T) {
	a := FitKey(Instance{GPUs: []int{0}, ExtraYAML: "x|y"}, ModelEntry{File: "f", TP: 1})
	b := FitKey(Instance{GPUs: []int{0}, ExtraYAML: "x"}, ModelEntry{File: "y|f", TP: 1})
	if a == b {
		t.Errorf("two settings share the key %q", a)
	}
	same := FitKey(Instance{GPUs: []int{0}, ExtraYAML: "x|y"}, ModelEntry{File: "f", TP: 1})
	if a != same {
		t.Error("the same settings give two keys")
	}
}
