package radiance

import (
	"strings"
	"testing"
)

// loadLines are a real load's lines, as Radiance writes them: the
// warning, then the two lines of the budget table that matter, with
// others around them.
func loadLines(warning, elastic, kvCache string) []string {
	return []string{
		"I model inkling2mini: loading on card(s) 0,1",
		warning,
		"I VRAM budget, per card:",
		"  claimable           28.13 GiB",
		"  static weights       1.54 GiB   off the top: every rank's own shard, and not a share of anything",
		"  elastic            " + elastic + "   the experts keep what the host pool cannot hold; the cache takes the rest",
		"    experts                 0 B   0% of it",
		"    kv cache         " + kvCache,
		"  vram_kv             26.59 GiB   the cache's share",
		"I STARTUP REPORT -- STARTUP STOPPED; this is what it had resolved when it did",
		"I                                          elastic             99.00 GiB   the report writes the table again",
		"I                                            kv cache          99.00 GiB   100% of it -- 1% backing of the worst case (256 sequences all at 4096 tokens): 9.9 full-length",
		"E startup stopped: out of memory (the reason is said above the startup report)",
	}
}

func shortLine(cache, left, need string) string {
	return "W one --max-model-len sequence's cache (" + cache + ") leaves the experts " + left + ", short of the " + need +
		" the pinned host pool cannot hold: raise --host-pool-mib or lower --max-model-len"
}

// Real failed starts of Inkling 2 Mini with no max-num-seqs (256): on two
// R9700 with Radiance 2.13.0 (2026-12-23), which writes 0 B for what is
// left, and on one with 2.4.1 (#746).
var (
	inkling1024K = loadLines(shortLine("43.17 GiB", "0 B", "5.87 GiB"), "26.59 GiB",
		"26.59 GiB   100% of it -- 1% backing of the worst case (256 sequences all at 1048576 tokens): 1.6 full-length")
	inkling884K = loadLines(shortLine("40.98 GiB", "0 B", "5.87 GiB"), "26.74 GiB",
		"26.74 GiB   100% of it -- 1% backing of the worst case (256 sequences all at 905216 tokens): 1.8 full-length")
	inkling508K = loadLines(shortLine("34.97 GiB", "0 B", "5.87 GiB"), "27.13 GiB",
		"27.13 GiB   100% of it -- 1% backing of the worst case (256 sequences all at 520192 tokens): 3.2 full-length")
	inklingOneCard256K = loadLines(shortLine("54.52 GiB", "-31501807880 B", "11.58 GiB"), "25.19 GiB",
		"25.19 GiB   100% of it -- 1% backing of the worst case (256 sequences all at 262144 tokens): 2.9 full-length")
	inklingOneCard63K = loadLines(shortLine("14.57 GiB", "10.82 GiB", "11.58 GiB"), "25.39 GiB",
		"14.57 GiB   57% of it -- 2% backing of the worst case (256 sequences all at 64512 tokens): 6.0 full-length")
)

func inklingAt(ctx int) Instance {
	return Instance{ID: "inkling", GPUs: []int{0}, Models: []ModelEntry{{Name: "inkling2mini", File: "i.rad", MaxModelLen: ctx}, {Name: "other", MaxModelLen: 8192}}}
}

// readLoad reads one load's lines and returns its last fit. A load gives
// at most one from its budget table.
func readLoad(t *testing.T, s *fitScanner, lines []string) (last Fit) {
	t.Helper()
	n := 0
	for _, l := range lines {
		if fit, ok := s.line(l); ok {
			last = fit
			n++
		}
	}
	if n != 1 {
		t.Fatalf("%d fits from one load, want 1", n)
	}
	return last
}

// With 256 sequences their state and windows fill the card at a large
// context. The first failed start says which max-num-seqs keeps the
// context: 32 where 16 was tested and 35 is the most by these numbers.
// It does not name a lower context, which would fail again.
func TestFitScannerTooManySequences(t *testing.T) {
	for _, c := range []struct {
		name  string
		ctx   int
		lines []string
		seqs  int
	}{
		{"1024K", 1048576, inkling1024K, 32},
		{"884K", 905216, inkling884K, 32},
		{"508K", 520192, inkling508K, 64},
		{"one card, 256K, 2.4.1", 262144, inklingOneCard256K, 16},
	} {
		fit := readLoad(t, newFitScanner(inklingAt(c.ctx), nil), c.lines)
		want := Fit{Model: "inkling2mini", Context: int64(c.ctx), Seqs: c.seqs}
		if fit != want {
			t.Errorf("%s: %+v, want %+v", c.name, fit, want)
		}
	}
}

// Lowering the context and starting again gives the same advice, not a
// lower and lower context.
func TestFitScannerSequencesAgain(t *testing.T) {
	memo := &fitMemo{}
	for _, c := range []struct {
		ctx   int
		lines []string
	}{{1048576, inkling1024K}, {905216, inkling884K}, {520192, inkling508K}} {
		fit := readLoad(t, newFitScanner(inklingAt(c.ctx), memo), c.lines)
		if fit.Seqs < 32 || fit.Seqs > 128 || fit.Tokens != 0 {
			t.Errorf("at %d: %+v", c.ctx, fit)
		}
	}
}

// A second start at another context separates what every sequence costs
// from the cost per token, and gives the context that fits.
func TestFitScannerTwoStarts(t *testing.T) {
	memo := &fitMemo{}
	readLoad(t, newFitScanner(inklingAt(262144), memo), inklingOneCard256K)
	fit := readLoad(t, newFitScanner(inklingAt(64512), memo), inklingOneCard63K)
	// About 217 KB a token over 1.6 GB: about 60,700 tokens. 59K (60416)
	// did start, and 63K did not.
	if fit.Approx || fit.Seqs != 0 || fit.Tokens < 60416 || fit.Tokens >= 61440 {
		t.Fatalf("got %+v", fit)
	}

	// Other settings: the earlier start says nothing about them.
	inst := inklingAt(64512)
	inst.Models[0].ExtraYAML = "kv-cache-dtype: i8"
	if fit := readLoad(t, newFitScanner(inst, memo), inklingOneCard63K); !fit.Approx {
		t.Errorf("solved across settings: %+v", fit)
	}
}

// The first start's estimate is under the context that failed, and does
// not promise more than fits: 59K did.
func TestFitScannerOneStart(t *testing.T) {
	fit := readLoad(t, newFitScanner(inklingAt(64512), nil), inklingOneCard63K)
	if !fit.Approx || fit.Seqs != 0 || fit.Tokens < 40000 || fit.Tokens > 60416 {
		t.Errorf("got %+v", fit)
	}
}

// Experts that do not fit beside any cache: no context and no number of
// sequences helps (mistral-5-nano on one R9700, 2026-12-19).
func TestFitScannerExpertsDoNotFit(t *testing.T) {
	lines := loadLines(shortLine("6.74 GiB", "17.96 GiB", "40.33 GiB"), "24.70 GiB",
		" 6.74 GiB   27% of it -- 13% backing of the worst case (8 sequences all at 1048576 tokens): 1.0 full-length")
	fit := readLoad(t, newFitScanner(inklingAt(1048576), nil), lines)
	if want := (Fit{Model: "inkling2mini", Context: 1048576}); fit != want {
		t.Errorf("got %+v, want %+v", fit, want)
	}
}

// Radiance can start a model it warned about: a short expert plane in a
// fleet (qwen4-35b-a3b on two R9700, 2026-12-15). What the cache holds
// then replaces the advice.
func TestFitScannerWarnedButLoaded(t *testing.T) {
	s := newFitScanner(Instance{ID: "main", GPUs: []int{0, 1}, Models: []ModelEntry{{Name: "qwen4-35b-a3b", MaxModelLen: 1034240}}}, nil)
	var fits []Fit
	for _, l := range []string{
		"I model qwen4-35b-a3b: loading on card(s) 0,1",
		"W[qwen4-35b-a3b] " + strings.TrimPrefix(shortLine("6.65 GiB", "15.24 GiB", "15.28 GiB"), "W "),
		"  fleet claim         27.53 GiB   (of 31.86 GiB card total; flex grows into free VRAM)",
		"  elastic             21.89 GiB   the experts keep what the host pool cannot hold; the cache takes the rest",
		"    kv cache           6.65 GiB   30% of it -- 6% backing of the worst case (16 sequences all at 1034240 tokens): 1.0 full-length",
		"I[qwen4-35b-a3b] kv: the cache can grow to 6.65 GiB a card -- 1034296 tokens of context, 1.0 sessions at 1034240, 5.66 KiB a token at kv-cache-dtype i8 -- with every block it lends the experts taken back",
	} {
		if fit, ok := s.line(l); ok {
			fits = append(fits, fit)
		}
	}
	if len(fits) != 2 {
		t.Fatalf("got %+v", fits)
	}
	// 40 MiB short of 6.65 GiB.
	if f := fits[0]; f.Loaded || f.Seqs != 0 || f.Tokens < 1020000 || f.Tokens >= 1034240 {
		t.Errorf("warned: %+v", f)
	}
	if want := (Fit{Model: "qwen4-35b-a3b", Tokens: 1034296, Context: 1034240, Loaded: true}); fits[1] != want {
		t.Errorf("loaded: %+v, want %+v", fits[1], want)
	}
}

// Sizes that round to "it fits" still give less than what failed, and a
// smaller number of sequences than the one that failed.
func TestSolveShortStaysUnderTheFailure(t *testing.T) {
	const gib = 1 << 30
	if fit := solveShort(fitShort{kvOne: 5 * gib, need: 5 * gib, elastic: 10 * gib, kv: 5 * gib, seqs: 1, ctx: 65536, sessions: 1}, fitObs{}); fit.Tokens != 65535 {
		t.Errorf("tokens %+v", fit)
	}
	for _, c := range []struct{ n, limit, want int }{{27, 256, 16}, {256, 256, 128}, {16, 16, 8}, {1, 16, 1}, {0, 1, 1}, {32, 256, 32}} {
		if got := powerOfTwoUnder(c.n, c.limit); got != c.want {
			t.Errorf("powerOfTwoUnder(%d, %d) = %d, want %d", c.n, c.limit, got, c.want)
		}
	}
}

func TestFitScannerKVGroup(t *testing.T) {
	s := newFitScanner(Instance{Models: []ModelEntry{{Name: "a", MaxModelLen: 524288}, {Name: "b", MaxModelLen: 8192}}}, nil)
	// A tag names the model, and the smallest group wins.
	fit, ok := s.line("W[a] kv group 'attn' holds 412160 tokens but the context limit is 524288, so a prompt longer than 412160 tokens is refused")
	if !ok || fit.Model != "a" || fit.Tokens != 412160 || fit.Context != 524288 || !fit.Loaded {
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
