package radiance

import (
	"regexp"
	"strconv"
	"strings"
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

var (
	fitExpertsShort = regexp.MustCompile(`one --max-model-len sequence's cache \((-?[0-9.]+ [KMGT]?i?B)\) leaves the experts (-?[0-9.]+ [KMGT]?i?B), short of the (-?[0-9.]+ [KMGT]?i?B) the pinned host pool cannot hold`)
	fitKVGroup      = regexp.MustCompile(`kv group '[^']*' holds ([0-9]+) tokens but the context limit is ([0-9]+)`)
	fitLoading      = regexp.MustCompile(`^model (\S+): loading on card`)
)

// fitScanner follows one run's log. models are the run's entries, for
// their context and to name the model a line is about.
type fitScanner struct {
	models []ModelEntry
	// cur is the model Radiance said it was loading last.
	cur string
	// found is what this load of each model gave, so that several kv
	// groups keep the smallest.
	found map[string]int64
}

func newFitScanner(models []ModelEntry) *fitScanner {
	return &fitScanner{models: models, found: map[string]int64{}}
}

// line reads one log line. When it gives a model's fit, it returns the
// model's name and the tokens that fit (at least 1: a cache that cannot
// hold even a short context still says so).
func (s *fitScanner) line(l string) (string, int64, bool) {
	tag, text := splitLogLine(l)
	if m := fitLoading.FindStringSubmatch(text); m != nil {
		s.cur = m[1]
		delete(s.found, m[1])
		return "", 0, false
	}
	var fit int64
	if m := fitExpertsShort.FindStringSubmatch(text); m != nil {
		entry, ok := s.entry(tag)
		if !ok || entry.MaxModelLen <= 0 {
			return "", 0, false
		}
		kvOne, ok1 := parseHumanBytes(m[1])
		left, ok2 := parseHumanBytes(m[2])
		need, ok3 := parseHumanBytes(m[3])
		if !ok1 || !ok2 || !ok3 || kvOne <= 0 {
			return "", 0, false
		}
		usable := kvOne + left - need
		fit = int64(float64(usable) / float64(kvOne) * float64(entry.MaxModelLen))
	} else if m := fitKVGroup.FindStringSubmatch(text); m != nil {
		n, err := strconv.ParseInt(m[1], 10, 64)
		if err != nil {
			return "", 0, false
		}
		fit = n
	} else {
		return "", 0, false
	}
	entry, ok := s.entry(tag)
	if !ok {
		return "", 0, false
	}
	fit = max(fit, 1)
	if prev, seen := s.found[entry.Name]; seen && prev < fit {
		fit = prev
	}
	s.found[entry.Name] = fit
	return entry.Name, fit, true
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
	if err != nil {
		return 0, false
	}
	mult := map[string]float64{"B": 1, "KiB": 1 << 10, "MiB": 1 << 20, "GiB": 1 << 30, "TiB": 1 << 40}[unit]
	if mult == 0 {
		return 0, false
	}
	return int64(v * mult), true
}
