package api

import (
	"bufio"
	"context"
	"fmt"
	"math"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/tmac1973/llama-toolchest/internal/radiance"
	"github.com/tmac1973/llama-toolchest/internal/syncmap"
)

// A Radiance model entry's context is entered in K tokens (1K = 1024
// tokens), so 256 means 262144. Radiance itself takes tokens.

// radianceMaxContextK bounds the field. A larger number is most likely a
// token count typed into the K field.
const radianceMaxContextK = 10240

// parseContextK reads the dialog's context field: a number of K tokens,
// decimals allowed, with an optional K after it. "" is 0, Radiance's
// default.
func parseContextK(raw string) (int, error) {
	s := strings.TrimSpace(raw)
	s = strings.TrimSpace(strings.TrimSuffix(strings.TrimSuffix(s, "K"), "k"))
	if s == "" {
		return 0, nil
	}
	k, err := strconv.ParseFloat(s, 64)
	if err != nil || math.IsNaN(k) || math.IsInf(k, 0) {
		return 0, fmt.Errorf("context %q is not a number of K tokens", raw)
	}
	if k <= 0 {
		return 0, fmt.Errorf("context %q must be more than 0", raw)
	}
	if k > radianceMaxContextK {
		return 0, fmt.Errorf("context %q is in K tokens: 256 means 262,144 tokens. Type %s for %s tokens",
			raw, contextK(int64(k)), strconv.FormatInt(int64(k), 10))
	}
	return int(math.Round(k * 1024)), nil
}

// contextK writes tokens as K tokens: 262144 is "256", 200000 is
// "195.3125". It is exact, so the field gives back the same tokens.
func contextK(tokens int64) string {
	if tokens <= 0 {
		return ""
	}
	return strconv.FormatFloat(float64(tokens)/1024, 'f', -1, 64)
}

// contextKShort writes tokens as K tokens for reading: "256K", "195K".
func contextKShort(tokens int64) string {
	if tokens <= 0 {
		return ""
	}
	return strconv.FormatInt(tokens/1024, 10) + "K"
}

// radianceFit is the most context a model's KV cache held when it was
// last seen loaded (Radiance's radiance:kv_cache_max_tokens), and the
// settings it was measured with.
type radianceFit struct {
	Tokens int64
	// Key is radianceFitKey of the entry when it was measured. A change
	// to the entry or the instance can change what fits, so the fit is
	// only shown while the key matches.
	Key  string
	Seen time.Time
	// Approx: estimated from one failed start (radiance.Fit), so likely a
	// little more than fits.
	Approx bool
	// Context and LogTokens are the context limit the log last said the
	// cache was short of, and what the cache held then (0: no such line).
	// /metrics readings keep them.
	Context   int64
	LogTokens int64
	// Follows: two loads at different contexts, with the same settings,
	// were both short, and the cache grew or shrank with the context
	// (radianceCacheFollows). A smaller context then gives a smaller
	// cache, not one that fits.
	Follows bool
}

// Gap is how many tokens of the context the cache did not hold at its
// last short load.
func (f radianceFit) Gap() int64 {
	if f.Context <= f.LogTokens {
		return 0
	}
	return f.Context - f.LogTokens
}

// radianceCacheFollows reports whether two short loads, a then b, show
// a cache that Radiance sizes from the context: it moved with the
// context, by at least half as much. Radiance then sizes the model's
// share of the card for the context it is given and comes out short by
// about the same amount each time (seen: 9.2K tokens at every context
// from 1010K down to 983K), so lowering the context never closes it.
func radianceCacheFollows(a, b radianceFit) bool {
	if a.Approx || b.Approx || a.Gap() == 0 || b.Gap() == 0 {
		return false
	}
	dc := b.Context - a.Context
	dt := b.LogTokens - a.LogTokens
	if dc == 0 || dt == 0 || (dc > 0) != (dt > 0) {
		return false
	}
	return 2*absInt64(dt) >= absInt64(dc)
}

func absInt64(n int64) int64 {
	if n < 0 {
		return -n
	}
	return n
}

// radianceFits are the fits seen since toolchest started, by instance
// and model name.
type radianceFits struct {
	m syncmap.Map[string, radianceFit]
}

func radianceFitID(instID, model string) string { return instID + "/" + model }

// radianceFitKey is what decides how much of the card the KV cache gets:
// the GPUs, the instance YAML, and the entry without its context. The
// context itself changes little: the pool is what is left after the
// weights, whatever the limit.
func radianceFitKey(inst radiance.Instance, m radiance.ModelEntry) string {
	return radiance.FitKey(inst, m)
}

func (f *radianceFits) put(id string, fit radianceFit) { f.m.Set(id, fit) }

// get is the fit of the model entry m of inst; its Tokens are 0 when
// none was seen with its current settings.
func (f *radianceFits) get(inst radiance.Instance, m radiance.ModelEntry) radianceFit {
	fit, ok := f.m.Get(radianceFitID(inst.ID, m.Name))
	if !ok || fit.Key != radianceFitKey(inst, m) {
		return radianceFit{}
	}
	return fit
}

// radianceReadFits reads a running instance's /metrics and keeps each
// loaded model's KV cache size. Radiance lists only the models it has
// open, so a parked or cold model keeps the size seen last.
func (s *Server) radianceReadFits(ctx context.Context, inst radiance.Instance) {
	ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	resp, err := s.radianceGet(ctx, inst, "/metrics")
	if err != nil {
		return
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return
	}
	s.radianceReadFitsFrom(inst, parseKVMaxTokens(bufio.NewScanner(resp.Body)))
}

// radianceReadFitsFrom keeps the cache sizes got from /metrics, by
// model name. The log's marks for the same settings stay.
func (s *Server) radianceReadFitsFrom(inst radiance.Instance, got map[string]int64) {
	now := time.Now()
	for _, m := range inst.Models {
		if n := got[m.Name]; n > 0 {
			id, key := radianceFitID(inst.ID, m.Name), radianceFitKey(inst, m)
			fit := radianceFit{Tokens: n, Key: key, Seen: now}
			if prev, ok := s.radianceFits.m.Get(id); ok && prev.Key == key {
				fit.Context, fit.LogTokens, fit.Follows = prev.Context, prev.LogTokens, prev.Follows
			}
			s.radianceFits.put(id, fit)
		}
	}
}

// radianceFitFromLog keeps a fit read from an instance's log
// (radiance.Manager's fit hook), for the instance as it ran.
func (s *Server) radianceFitFromLog(inst radiance.Instance, fit radiance.Fit) {
	for _, m := range inst.Models {
		if m.Name != fit.Model {
			continue
		}
		id := radianceFitID(inst.ID, m.Name)
		next := radianceFit{Tokens: fit.Tokens, Key: radianceFitKey(inst, m), Seen: time.Now(), Approx: fit.Approx,
			Context: fit.Context, LogTokens: fit.Tokens}
		if prev, ok := s.radianceFits.m.Get(id); ok && prev.Key == next.Key {
			if prev.Context == next.Context {
				// Another KV group of the same load, or a load at the
				// same context again.
				next.Follows = prev.Follows
			} else {
				next.Follows = radianceCacheFollows(prev, next)
			}
		}
		s.radianceFits.put(id, next)
		return
	}
}

// radianceFollowsAt is fit.Follows for the entry m as it is now: the
// mark is for the context it was seen at.
func radianceFollowsAt(m radiance.ModelEntry, fit radianceFit) bool {
	return fit.Follows && fit.Context == int64(m.MaxModelLen)
}

// radianceHeldContext is the context a running model's cache holds,
// for clients: Radiance lists max-model-len even when its cache holds
// less, and refuses the longer prompts. limit is what Radiance lists.
// It is limit unless the last load of the entry, with its current
// settings and at this limit, said the cache was short.
func (s *Server) radianceHeldContext(inst radiance.Instance, m radiance.ModelEntry, limit int) int {
	fit := s.radianceFits.get(inst, m)
	if limit <= 0 || fit.Approx || fit.Context != int64(limit) || fit.Tokens <= 0 || fit.Tokens >= int64(limit) {
		return limit
	}
	return int(fit.Tokens)
}

// parseKVMaxTokens picks radiance:kv_cache_max_tokens out of Prometheus
// text, by the model_name label:
//
//	radiance:kv_cache_max_tokens{model_name="inkling",engine="0"} 412160
func parseKVMaxTokens(sc *bufio.Scanner) map[string]int64 {
	const metric = "radiance:kv_cache_max_tokens{"
	out := map[string]int64{}
	for sc.Scan() {
		line := sc.Text()
		if !strings.HasPrefix(line, metric) {
			continue
		}
		end := strings.LastIndex(line, "}")
		if end < 0 {
			continue
		}
		name, ok := promLabel(line[len(metric):end], "model_name")
		if !ok {
			continue
		}
		v, err := strconv.ParseFloat(strings.TrimSpace(line[end+1:]), 64)
		if err != nil || v <= 0 {
			continue
		}
		out[name] = int64(v)
	}
	return out
}

// promLabel finds label's value in a Prometheus label list. Model names
// hold no quotes or backslashes, so escapes are not undone.
func promLabel(labels, label string) (string, bool) {
	for _, part := range strings.Split(labels, ",") {
		k, v, ok := strings.Cut(part, "=")
		if ok && strings.TrimSpace(k) == label {
			return strings.Trim(strings.TrimSpace(v), `"`), true
		}
	}
	return "", false
}

// radianceDefaultSeqs is Radiance's max-num-seqs when the entry does
// not set it.
const radianceDefaultSeqs = 256

// radianceSeqs is the most sequences Radiance runs at once for a model:
// its entry's max-num-seqs, else Radiance's default.
func radianceSeqs(m radiance.ModelEntry) int {
	if seqs := yamlInt(m.ExtraYAML, "max-num-seqs"); seqs > 0 {
		return seqs
	}
	return radianceDefaultSeqs
}

// radianceFitCapped reports whether fit may be less than what the card
// could give: Radiance never makes the cache larger than max-num-seqs
// sequences at the context, so a cache that reached that size says only
// that at least that much fits.
func radianceFitCapped(m radiance.ModelEntry, fit int64) bool {
	if fit == 0 || m.MaxModelLen == 0 {
		return false
	}
	seqs := radianceSeqs(m)
	// Blocks round the cache down a little.
	return fit*100 >= int64(seqs)*int64(m.MaxModelLen)*99
}

// radianceContextWarnings are the dialog's notes about contexts larger
// than what the model's cache held at its last load.
func (s *Server) radianceContextWarnings(inst radiance.Instance) []string {
	var out []string
	for _, m := range inst.Models {
		fit := s.radianceFits.get(inst, m)
		if fit.Tokens == 0 || m.MaxModelLen == 0 || int64(m.MaxModelLen) <= fit.Tokens {
			continue
		}
		if radianceFollowsAt(m, fit) {
			out = append(out, fmt.Sprintf("Model %s: the cache holds about %d fewer tokens than the context at every context tried, so a smaller context does not make it fit. Prompts up to %s work, and clients see that limit in /v1/models.",
				m.Name, fit.Gap(), contextKShort(fit.Tokens)))
			continue
		}
		about := ""
		if fit.Approx {
			about = "about "
		}
		out = append(out, fmt.Sprintf("Model %s: a context of %sK is more than the %s%s that fits, as Radiance last reported it: the model does not start, or refuses longer prompts. Use %s or less, or give the cache more room (kv-cache-dtype: i8, or more GPUs with tp).",
			m.Name, contextK(int64(m.MaxModelLen)), about, contextKShort(fit.Tokens), contextKShort(fit.Tokens)))
	}
	return out
}
