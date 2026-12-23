package radiance

import (
	"fmt"
	"math"
	"math/bits"
	"regexp"
	"strconv"
	"strings"

	"github.com/tmac1973/llama-toolchest/internal/syncmap"
)

// Radiance says in its log, as it loads a model, when the context set
// does not fit what the card can give the KV cache. A start that fails
// for it never answers /metrics, so the log is the only place that has
// the numbers. fitScanner reads them out of the log lines.
//
// The lines that matter (radiance core/mem/vram_budget.cpp and kv.cpp,
// read at v2.13.0; the same since 2.4.1):
//
//	W one --max-model-len sequence's cache (43.17 GiB) leaves the experts 0 B, short of the 5.87 GiB the pinned host pool cannot hold: raise --host-pool-mib or lower --max-model-len
//	  elastic             26.59 GiB   the experts keep what the host pool cannot hold; ...
//	    kv cache          26.59 GiB   100% of it -- 1% backing of the worst case (256 sequences all at 1048576 tokens): 1.6 full-length
//	W kv group 'attn' holds 412160 tokens but the context limit is 524288, so a prompt longer than ...
//	I kv: the cache can grow to 22.89 GiB a card -- 1378064 tokens of context, 1.3 sessions at 1048576, ...
//
// The first is a model with experts that one sequence at the context
// leaves too little of the card. It most often stops the start. The two
// table lines after it have the rest: elastic is what the cache and the
// experts share. What the first line says is left for the experts is not
// used: Radiance 2.13.0 writes 0 B there when nothing is left, where
// older ones wrote how much was missing.
//
// The last two are a model that starts, and give the tokens outright.
//
// One sequence's cache is not all context. Radiance holds state and
// sliding windows for every one of max-num-seqs sequences (fixed_ and
// window_pool_cap in core/mem/kv.cpp), so one sequence at the context C
// costs perSeq x max-num-seqs + perToken x C. With Radiance's default of
// 256 sequences the first part can be larger than the card, and then no
// large context fits until max-num-seqs is lowered. See solveShort.

var (
	fitExpertsShort = regexp.MustCompile(`one --max-model-len sequence's cache \((-?[0-9.]+ [KMGT]?i?B)\) leaves the experts -?[0-9.]+ [KMGT]?i?B, short of the (-?[0-9.]+ [KMGT]?i?B) the pinned host pool cannot hold`)
	fitElastic      = regexp.MustCompile(`^elastic +([0-9.]+ [KMGT]?i?B) `)
	fitCacheShare   = regexp.MustCompile(`^kv cache +([0-9.]+ [KMGT]?i?B) .*\(([0-9]+) sequences all at ([0-9]+) tokens\): ([0-9.]+) full-length`)
	fitKVGroup      = regexp.MustCompile(`kv group '[^']*' holds ([0-9]+) tokens but the context limit is ([0-9]+)`)
	fitCanGrow      = regexp.MustCompile(`kv: the cache can grow to .* a card -- ([0-9]+) tokens of context, [0-9.]+ sessions at ([0-9]+)`)
	fitLoading      = regexp.MustCompile(`^model (\S+): loading on card`)
)

// Fit is what a run's log says about a model's context, with the
// instance as it ran.
//
// A model that loaded has Loaded set, and Tokens is what its cache
// holds. One that was short of room has one of these:
//
//   - Seqs: the max-num-seqs that lets it start at Context;
//   - Tokens: the context that lets it start;
//   - neither: its experts alone do not fit, whatever the context.
type Fit struct {
	Model  string
	Tokens int64
	// Context is the context limit the model was loaded with.
	Context int64
	// Approx: Tokens is from one start's numbers, so likely a little more
	// than fits.
	Approx bool
	Loaded bool
	Seqs   int
}

// FitKey is what decides how much of the card a model's KV cache gets:
// the GPUs, the instance YAML, and the entry without its context.
// The text fields are quoted, so a "|" in the YAML cannot make two
// settings give the same key.
func FitKey(inst Instance, m ModelEntry) string {
	return fmt.Sprintf("%v|%q|%q|%d|%q", inst.GPUs, inst.ExtraYAML, m.File, m.TP, m.ExtraYAML)
}

// fitShort is a load that left the experts too little room, in bytes a
// card, from an experts-short line and the budget table after it.
type fitShort struct {
	kvOne   int64 // one sequence's cache at ctx
	need    int64 // what the experts need on the card
	elastic int64 // what the cache and the experts share
	kv      int64 // the cache's part of elastic
	seqs    int   // max-num-seqs
	ctx     int64
	// sessions is how many sequences at ctx kv holds, to one decimal.
	sessions float64
}

// fitObs is one short load: the context, one sequence's cache at it,
// and the settings it was seen with (FitKey).
type fitObs struct {
	key   string
	ctx   int64
	kvOne int64
}

// fitMemo keeps each model's last fitObs, by instance and model, so the
// next start's line can be read with it.
type fitMemo struct {
	m syncmap.Map[string, fitObs]
}

// swap stores obs under id and returns what was there.
func (f *fitMemo) swap(id string, obs fitObs) (fitObs, bool) { return f.m.Swap(id, obs) }

// fitScanner follows one run's log. models are the run's entries, for
// their context and to name the model a line is about.
type fitScanner struct {
	inst   Instance
	memo   *fitMemo
	models []ModelEntry
	// cur is the model Radiance said it was loading last.
	cur string
	// found is what this load of each model gave, so that several kv
	// groups keep the smallest.
	found map[string]int64
	// short is the experts-short line whose budget table has not ended
	// yet, and shortOf the model it is about.
	short   *fitShort
	shortOf string
}

// newFitScanner reads the log of a run of inst. memo carries the
// experts-short lines from one run to the next (nil: none).
func newFitScanner(inst Instance, memo *fitMemo) *fitScanner {
	if memo == nil {
		memo = &fitMemo{}
	}
	return &fitScanner{inst: inst, memo: memo, models: inst.Models, found: map[string]int64{}}
}

// use makes inst the instance the next lines are read with: a reload
// changes the models and their settings without a new run.
func (s *fitScanner) use(inst Instance) {
	s.inst = inst
	s.models = inst.Models
}

// line reads one log line. When it gives a model's fit, it returns it.
func (s *fitScanner) line(l string) (Fit, bool) {
	tag, text := splitLogLine(l)
	if m := fitLoading.FindStringSubmatch(text); m != nil {
		s.cur = m[1]
		s.short = nil
		delete(s.found, m[1])
		return Fit{}, false
	}
	if s.short != nil {
		if fit, ok, done := s.budgetLine(text); done {
			return fit, ok
		}
	}
	entry, ok := s.entry(tag)
	if !ok {
		return Fit{}, false
	}
	if m := fitExpertsShort.FindStringSubmatch(text); m != nil {
		kvOne, ok1 := parseHumanBytes(m[1])
		need, ok2 := parseHumanBytes(m[2])
		if ok1 && ok2 && kvOne > 0 {
			s.short, s.shortOf = &fitShort{kvOne: kvOne, need: need}, entry.Name
		}
		return Fit{}, false
	}
	m := fitKVGroup.FindStringSubmatch(text)
	if m == nil {
		m = fitCanGrow.FindStringSubmatch(text)
	}
	if m == nil {
		return Fit{}, false
	}
	tokens, err1 := strconv.ParseInt(m[1], 10, 64)
	limit, err2 := strconv.ParseInt(m[2], 10, 64)
	if err1 != nil || err2 != nil {
		return Fit{}, false
	}
	// At least 1: a cache that holds nothing still says so.
	tokens = max(tokens, 1)
	if prev, seen := s.found[entry.Name]; seen && prev < tokens {
		tokens = prev
	}
	s.found[entry.Name] = tokens
	return Fit{Model: entry.Name, Tokens: tokens, Context: limit, Loaded: true}, true
}

// budgetLine reads a line of the budget table that follows an
// experts-short line. done: the line was one of the table's two, so
// nothing else reads it. The second one gives the fit.
func (s *fitScanner) budgetLine(text string) (fit Fit, ok, done bool) {
	if m := fitElastic.FindStringSubmatch(text); m != nil {
		s.short.elastic, _ = parseHumanBytes(m[1])
		return Fit{}, false, true
	}
	m := fitCacheShare.FindStringSubmatch(text)
	if m == nil {
		return Fit{}, false, false
	}
	short := *s.short
	s.short = nil
	short.kv, _ = parseHumanBytes(m[1])
	short.seqs, _ = strconv.Atoi(m[2])
	short.ctx, _ = strconv.ParseInt(m[3], 10, 64)
	short.sessions, _ = strconv.ParseFloat(m[4], 64)
	entry, found := s.entry(s.shortOf)
	if !found || short.elastic <= 0 || short.ctx <= 0 || short.seqs <= 0 {
		return Fit{}, false, true
	}
	obs := fitObs{key: FitKey(s.inst, entry), ctx: short.ctx, kvOne: short.kvOne}
	prev, seen := s.memo.swap(s.inst.ID+"/"+entry.Name, obs)
	if !seen || prev.key != obs.key {
		prev = fitObs{}
	}
	fit = solveShort(short, prev)
	fit.Model = entry.Name
	return fit, true, true
}

// solveShort works out what lets a model start after a short load. prev
// is the short load before it with the same settings, at another context
// (zero: none).
//
// One sequence's cache is allSeqs + perToken x context, and may be at
// most room, what elastic leaves beside the experts. Two loads give both
// terms. The line through them is never under the real cost at a smaller
// context (windows only fill up as the context grows), so the context it
// gives fits. One load gives them too, a few percent off, from how many
// sequences at the context the cache holds; when that says nothing, all
// of the cache is priced as context, which is more than fits.
//
// A lower context is the answer when it keeps at least half of what was
// asked for. Otherwise the all-sequences part is what fills the card,
// and fewer sequences keep the whole context.
func solveShort(l fitShort, prev fitObs) Fit {
	room := float64(l.elastic - l.need)
	if room <= 0 {
		return Fit{Context: l.ctx}
	}
	kvOne, ctx := float64(l.kvOne), float64(l.ctx)
	context := func(tokens float64, approx bool) Fit {
		// The load was short, so less than its context fits, whatever the
		// rounding of the log's sizes gives.
		return Fit{Context: l.ctx, Tokens: min(max(int64(tokens), 1), l.ctx-1), Approx: approx}
	}
	upper := context(room/kvOne*ctx, true)

	var allSeqs float64
	approx := true
	if prev.ctx > 0 && prev.ctx != l.ctx {
		allSeqs = kvOne - float64(l.kvOne-prev.kvOne)/float64(l.ctx-prev.ctx)*ctx
		approx = false
	} else if l.seqs > 1 && l.sessions >= 0.1 {
		// kv holds this many sequences, or up to 0.05 fewer by the log's
		// rounding, so one costs at most this much.
		perSession := float64(l.kv) / (l.sessions - 0.05)
		n := float64(l.seqs)
		allSeqs = (kvOne - perSession) * n / (n - 1)
	}
	if allSeqs <= 0 || allSeqs >= kvOne {
		return upper
	}
	tokens := (room - allSeqs) / (kvOne - allSeqs) * ctx
	if tokens >= ctx/2 {
		return context(tokens, approx)
	}
	// Fewer sequences shrink the all-sequences part in proportion.
	if n := float64(l.seqs) * (1 - (kvOne-room)/allSeqs); n >= 1 {
		return Fit{Context: l.ctx, Seqs: powerOfTwoUnder(int(n), l.seqs)}
	}
	if tokens >= 1 {
		return context(tokens, approx)
	}
	return upper
}

// powerOfTwoUnder is the largest power of two that is at most n and
// under limit, at least 1. Rounding down also leaves a margin for the
// log's rounding.
func powerOfTwoUnder(n, limit int) int {
	return 1 << (bits.Len(uint(max(min(n, limit-1), 1))) - 1)
}

// entry is the model a line is about: the one its tag names, else the
// one being loaded, else the only one.
func (s *fitScanner) entry(tag string) (ModelEntry, bool) {
	for _, name := range []string{tag, s.cur} {
		if name == "" {
			continue
		}
		for _, m := range s.models {
			if m.Name == name {
				return m, true
			}
		}
	}
	if len(s.models) == 1 {
		return s.models[0], true
	}
	return ModelEntry{}, false
}

// splitLogLine splits a Radiance log line into the model its level tag
// names ("W[inkling] ..." gives "inkling"; "" when untagged) and the
// text after the tag.
func splitLogLine(l string) (tag, text string) {
	l = strings.TrimSpace(l)
	first, rest, ok := strings.Cut(l, " ")
	if !ok || !logLevelTag.MatchString(first) {
		return "", l
	}
	if i := strings.IndexByte(first, '['); i >= 0 {
		tag = strings.TrimSuffix(first[i+1:], "]")
	}
	return tag, strings.TrimSpace(rest)
}

// parseHumanBytes reads Radiance's sizes: "54.52 GiB", "-31501861128 B".
func parseHumanBytes(s string) (int64, bool) {
	num, unit, ok := strings.Cut(strings.TrimSpace(s), " ")
	if !ok {
		return 0, false
	}
	v, err := strconv.ParseFloat(num, 64)
	if err != nil || math.IsNaN(v) || math.IsInf(v, 0) {
		return 0, false
	}
	mult := map[string]float64{"B": 1, "KiB": 1 << 10, "MiB": 1 << 20, "GiB": 1 << 30, "TiB": 1 << 40}[unit]
	if mult == 0 {
		return 0, false
	}
	return int64(v * mult), true
}
