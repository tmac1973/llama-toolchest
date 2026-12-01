package api

import (
	"bufio"
	"context"
	"fmt"
	"math"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/tmac1973/llama-toolchest/internal/radiance"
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
}

// radianceFits are the fits seen since toolchest started, by instance
// and model name.
type radianceFits struct {
	mu sync.Mutex
	m  map[string]radianceFit
}

func radianceFitID(instID, model string) string { return instID + "/" + model }

// radianceFitKey is what decides how much of the card the KV cache gets:
// the GPUs, the instance YAML, and the entry without its context. The
// context itself changes little: the pool is what is left after the
// weights, whatever the limit.
func radianceFitKey(inst radiance.Instance, m radiance.ModelEntry) string {
	return radiance.FitKey(inst, m)
}

func (f *radianceFits) put(id string, fit radianceFit) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.m == nil {
		f.m = map[string]radianceFit{}
	}
	f.m[id] = fit
}

// get is the fit of the model entry m of inst; its Tokens are 0 when
// none was seen with its current settings.
func (f *radianceFits) get(inst radiance.Instance, m radiance.ModelEntry) radianceFit {
	f.mu.Lock()
	defer f.mu.Unlock()
	fit, ok := f.m[radianceFitID(inst.ID, m.Name)]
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
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, s.radianceBaseURL(inst)+"/metrics", nil)
	if err != nil {
		return
	}
	req.Header.Set("Authorization", "Bearer "+inst.APIKey)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return
	}
	got := parseKVMaxTokens(bufio.NewScanner(resp.Body))
	now := time.Now()
	for _, m := range inst.Models {
		if n := got[m.Name]; n > 0 {
			s.radianceFits.put(radianceFitID(inst.ID, m.Name), radianceFit{Tokens: n, Key: radianceFitKey(inst, m), Seen: now})
		}
	}
}

// radianceFitFromLog keeps a fit read from an instance's log
// (radiance.Manager's fit hook), for the instance as it ran.
func (s *Server) radianceFitFromLog(inst radiance.Instance, fit radiance.Fit) {
	for _, m := range inst.Models {
		if m.Name == fit.Model {
			s.radianceFits.put(radianceFitID(inst.ID, m.Name), radianceFit{Tokens: fit.Tokens, Key: radianceFitKey(inst, m), Seen: time.Now(), Approx: fit.Approx})
			return
		}
	}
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

// radianceFitCapped reports whether fit may be less than what the card
// could give: Radiance never makes the cache larger than max-num-seqs
// sequences at the context, so a cache that reached that size says only
// that at least that much fits.
func radianceFitCapped(m radiance.ModelEntry, fit int64) bool {
	if fit == 0 || m.MaxModelLen == 0 {
		return false
	}
	seqs := yamlInt(m.ExtraYAML, "max-num-seqs")
	if seqs <= 0 {
		seqs = radianceDefaultSeqs
	}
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
		about := ""
		if fit.Approx {
			about = "about "
		}
		out = append(out, fmt.Sprintf("Model %s: a context of %sK is more than the %s%s that fits, as Radiance last reported it: the model does not start, or refuses longer prompts. Use %s or less, or give the cache more room (kv-cache-dtype: i8, or more GPUs with tp).",
			m.Name, contextK(int64(m.MaxModelLen)), about, contextKShort(fit.Tokens), contextKShort(fit.Tokens)))
	}
	return out
}
