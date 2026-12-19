package radiance

import (
	"fmt"
	"math"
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
// Two lines matter (radiance core/mem/vram_budget.cpp and
// core/engine_bringup.cpp, at fe12b49):
//
//	W one --max-model-len sequence's cache (54.52 GiB) leaves the experts -31501861128 B, short of the 11.58 GiB the pinned host pool cannot hold: raise --host-pool-mib or lower --max-model-len
//	W kv group 'attn' holds 412160 tokens but the context limit is 524288, so a prompt longer than ...
//
// The first stops the start (a model with experts, when one sequence at
// the context leaves the experts less than they need on the card). The
// cache and the experts share what Radiance calls elastic, which is the
// cache's size plus what it left the experts, so the context that fits
// is the one whose cache is elastic less what the experts need. The
// second (a dense model, or one that started anyway) gives the tokens
// outright.
//
// One sequence's cache is not all context: it also holds state no
// context uses (recurrent and conv slots, sliding-window rings, for every
// sequence; KVManager::pool_mib_for_tokens in core/mem/kv.cpp), so it
// costs fixed + perToken x context. One line gives one point of that, and
// treating it all as context overstates what fits (inkling2mini: about
// 63K from a start at 256K, where 59K is the most). Two lines at
// different contexts give both terms, so fitMemo keeps each model's last
// line across runs, and a fit from one line is marked Approx.

var (
	fitExpertsShort = regexp.MustCompile(`one --max-model-len sequence's cache \((-?[0-9.]+ [KMGT]?i?B)\) leaves the experts (-?[0-9.]+ [KMGT]?i?B), short of the (-?[0-9.]+ [KMGT]?i?B) the pinned host pool cannot hold`)
	fitKVGroup      = regexp.MustCompile(`kv group '[^']*' holds ([0-9]+) tokens but the context limit is ([0-9]+)`)
	fitLoading      = regexp.MustCompile(`^model (\S+): loading on card`)
)

// Fit is a model's fit read from a run's log: the most context its KV
// cache can hold with the instance as it ran. Context is the context
// limit it was short of. Approx: from one start's numbers, so likely a
// little more than fits.
type Fit struct {
	Model   string
	Tokens  int64
	Context int64
	Approx  bool
}

// FitKey is what decides how much of the card a model's KV cache gets:
// the GPUs, the instance YAML, and the entry without its context.
// The text fields are quoted, so a "|" in the YAML cannot make two
// settings give the same key.
func FitKey(inst Instance, m ModelEntry) string {
	return fmt.Sprintf("%v|%q|%q|%d|%q", inst.GPUs, inst.ExtraYAML, m.File, m.TP, m.ExtraYAML)
}

// fitObs is one experts-short line: the context, one sequence's cache
// at it, and the settings it was seen with (FitKey).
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

// line reads one log line. When it gives a model's fit, it returns it
// (at least 1 token: a cache that cannot hold even a short context still
// says so).
func (s *fitScanner) line(l string) (Fit, bool) {
	tag, text := splitLogLine(l)
	if m := fitLoading.FindStringSubmatch(text); m != nil {
		s.cur = m[1]
		delete(s.found, m[1])
		return Fit{}, false
	}
	entry, ok := s.entry(tag)
	if !ok {
		return Fit{}, false
	}
	var fit Fit
	if m := fitExpertsShort.FindStringSubmatch(text); m != nil {
		var ok bool
		if fit, ok = s.expertsShort(entry, m); !ok {
			return Fit{}, false
		}
	} else if m := fitKVGroup.FindStringSubmatch(text); m != nil {
		n, err := strconv.ParseInt(m[1], 10, 64)
		if err != nil {
			return Fit{}, false
		}
		limit, err := strconv.ParseInt(m[2], 10, 64)
		if err != nil {
			return Fit{}, false
		}
		fit.Tokens, fit.Context = n, limit
	} else {
		return Fit{}, false
	}
	fit.Model = entry.Name
	fit.Tokens = max(fit.Tokens, 1)
	if prev, seen := s.found[entry.Name]; seen && prev < fit.Tokens {
		fit.Tokens = prev
	}
	s.found[entry.Name] = fit.Tokens
	return fit, true
}

// expertsShort reads an experts-short line's sizes (m: fitExpertsShort's
// groups) into the context that fits: elastic less what the experts need,
// in tokens, by the cache's cost per token.
func (s *fitScanner) expertsShort(entry ModelEntry, m []string) (Fit, bool) {
	ctx := int64(entry.MaxModelLen)
	kvOne, ok1 := parseHumanBytes(m[1])
	left, ok2 := parseHumanBytes(m[2])
	need, ok3 := parseHumanBytes(m[3])
	if ctx <= 0 || !ok1 || !ok2 || !ok3 || kvOne <= 0 {
		return Fit{}, false
	}
	room := float64(kvOne + left - need) // the most one sequence's cache can be
	// All of the cache priced as context: more than fits, since part of
	// it is fixed.
	fit := Fit{Tokens: int64(room / float64(kvOne) * float64(ctx)), Context: ctx, Approx: true}
	obs := fitObs{key: FitKey(s.inst, entry), ctx: ctx, kvOne: kvOne}
	prev, ok := s.memo.swap(s.inst.ID+"/"+entry.Name, obs)
	if ok && prev.key == obs.key && prev.ctx != ctx && prev.kvOne != kvOne {
		perToken := float64(kvOne-prev.kvOne) / float64(ctx-prev.ctx)
		fixed := float64(kvOne) - perToken*float64(ctx)
		if perToken > 0 && fixed >= 0 {
			fit = Fit{Tokens: int64((room - fixed) / perToken), Context: ctx}
		}
	}
	return fit, true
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
