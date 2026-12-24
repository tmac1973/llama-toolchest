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

// radianceFit is what Radiance last said about a model's context
// (radiance.Fit), from its log or, while it runs, its /metrics
// (radiance:kv_cache_max_tokens), and the settings it was seen with.
type radianceFit struct {
	radiance.Fit
	// Key is radianceFitKey of the entry when it was seen. A change to
	// the entry or the instance can change what fits, so the fit is only
	// shown while the key matches.
	Key  string
	Seen time.Time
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

// rename moves cached context fits when an instance changes its ID so the
// Server page keeps the last reported fits under the new name.
func (f *radianceFits) rename(oldID, newID string, inst radiance.Instance) {
	if oldID == newID {
		return
	}
	for _, m := range inst.Models {
		oldKey := radianceFitID(oldID, m.Name)
		if fit, ok := f.m.Get(oldKey); ok {
			f.m.Set(radianceFitID(newID, m.Name), fit)
			f.m.Delete(oldKey)
		}
	}
}

// get is the fit of the model entry m of inst; its Seen is zero when none
// was seen with its current settings.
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
// model name. A model with no context set keeps the one its log named.
func (s *Server) radianceReadFitsFrom(inst radiance.Instance, got map[string]int64) {
	for _, m := range inst.Models {
		n := got[m.Name]
		if n <= 0 {
			continue
		}
		fit := radiance.Fit{Model: m.Name, Tokens: n, Context: int64(m.MaxModelLen), Loaded: true}
		if fit.Context == 0 {
			fit.Context = s.radianceFits.get(inst, m).Context
		}
		s.radianceKeepFit(inst, m, fit)
	}
}

// radianceFitFromLog keeps a fit read from an instance's log
// (radiance.Manager's fit hook), for the instance as it ran.
func (s *Server) radianceFitFromLog(inst radiance.Instance, fit radiance.Fit) {
	for _, m := range inst.Models {
		if m.Name == fit.Model {
			s.radianceKeepFit(inst, m, fit)
			return
		}
	}
}

func (s *Server) radianceKeepFit(inst radiance.Instance, m radiance.ModelEntry, fit radiance.Fit) {
	s.radianceFits.put(radianceFitID(inst.ID, m.Name), radianceFit{Fit: fit, Key: radianceFitKey(inst, m), Seen: time.Now()})
}

// radianceHeldContext is the context a running model's cache holds,
// for clients: Radiance lists max-model-len even when its cache holds
// less, and refuses the longer prompts. limit is what Radiance lists.
// It is limit unless the last load of the entry, with its current
// settings and at this limit, said the cache was short.
func (s *Server) radianceHeldContext(inst radiance.Instance, m radiance.ModelEntry, limit int) int {
	fit := s.radianceFits.get(inst, m)
	if !fit.Loaded || limit <= 0 || fit.Context != int64(limit) || fit.Tokens >= int64(limit) {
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

// radianceFitNote is what the instance table and the Edit dialog say
// about a model's context, from its last fit.
type radianceFitNote struct {
	// Short is the table's text next to the context, Tip its tooltip.
	// Bad: the model does not start, or refuses prompts, at this context.
	Short string
	Tip   string
	Bad   bool
	// Text is the dialog's text under the context field.
	Text string
	// UseK and UseSeqs are what the dialog offers to fill in: a context
	// in K tokens, or a max-num-seqs (0: nothing).
	UseK    int64
	UseSeqs int
	// Warning is the dialog's note when the entry is as Bad says.
	Warning string
}

// radianceNote is the note for the entry m, whose last fit is fit.
//
// A model that loaded with a cache a little short of its context gets no
// advice to lower it. It works as it is, clients see what the cache
// holds, and in a fleet Radiance sizes a model's share of the card from
// its context: each lower context gave a smaller cache, short again by
// the same 4K to 9K tokens.
func radianceNote(m radiance.ModelEntry, fit radianceFit) radianceFitNote {
	if fit.Seen.IsZero() {
		return radianceFitNote{Text: "Start the instance to see the most that fits."}
	}
	limit := int64(m.MaxModelLen)
	if limit == 0 {
		limit = fit.Context
	}
	wanted, fits := contextK(limit)+"K", contextKShort(fit.Tokens)
	switch {
	case fit.Seqs > 0 && limit < fit.Context:
		// The advice was for a larger context.
		return radianceFitNote{Text: "Start the instance to see whether this context fits."}
	case fit.Seqs > 0:
		seqs := radianceSeqs(m)
		why := fmt.Sprintf("Radiance keeps memory for each of max-num-seqs sequences, and %d of them leave too little for a context of %s.", seqs, wanted)
		return radianceFitNote{
			Short: fmt.Sprintf("needs max-num-seqs %d", fit.Seqs), Bad: true,
			Tip:     "The model does not start. " + why + fmt.Sprintf(" Edit the instance and press Use max-num-seqs %d in the model's row. max-num-seqs is how many requests run at the same time.", fit.Seqs),
			Text:    fmt.Sprintf("The model does not start: %s With max-num-seqs %d this context fits. max-num-seqs is how many requests run at the same time.", why, fit.Seqs),
			UseSeqs: fit.Seqs,
			Warning: fmt.Sprintf("a context of %s does not fit with max-num-seqs %d, so the model does not start. Set max-num-seqs: %d in its Extra YAML, or a much smaller context.", wanted, seqs, fit.Seqs),
		}
	case !fit.Loaded && fit.Tokens == 0:
		const why = "The model's experts do not fit on the GPUs, so it does not start at any context. Use more GPUs with a higher tp, or set a larger host-pool-mib to keep experts in host memory."
		return radianceFitNote{Short: "does not fit", Bad: true, Tip: why, Text: why,
			Warning: "its experts do not fit on the GPUs, so it does not start at any context. Use more GPUs with a higher tp, or a larger host-pool-mib."}
	case fit.Loaded && limit > fit.Tokens && limit <= fit.Context:
		return radianceFitNote{
			Short: fits + " usable",
			Tip:   fmt.Sprintf("The model works, for prompts up to %s: its cache came out a little smaller than the context. Leave the context as it is. A smaller one can make the cache smaller too. Clients see %s in /v1/models.", fits, fits),
			Text:  fmt.Sprintf("The model works, for prompts up to %s. Leave the context as it is: a smaller one can make the cache smaller too. Clients see %s in /v1/models.", fits, fits),
		}
	}
	about := ""
	if fit.Approx {
		about = "about "
	}
	n := radianceFitNote{UseK: fit.Tokens / 1024}
	atLeast := radianceFitCapped(m, fit.Tokens)
	switch {
	case atLeast:
		n.Text = fmt.Sprintf("At least %s fits, as Radiance last reported it. The cache stopped at max-num-seqs sequences of this context: set a larger context and load the model again to see the most.", fits)
	case fit.Approx:
		n.Text = fmt.Sprintf("About %s fits, as Radiance last reported it. That is an estimate from one failed start: if the model still does not start, that start gives the exact figure.", fits)
	default:
		n.Text = fmt.Sprintf("Fits up to %s, as Radiance last reported it.", fits)
	}
	if limit <= fit.Tokens {
		if atLeast {
			about = "at least "
		}
		n.Short = "fits " + about + fits
		n.Tip = "The most context the model's KV cache can hold with these settings, as Radiance last reported it."
		return n
	}
	n.Short, n.Bad = "only "+about+fits+" fits", true
	n.Tip = "Radiance cannot give the cache this much context with these settings: the model does not start, or refuses longer prompts. Edit the instance and press Use in the model's row."
	if fit.Approx {
		n.Tip += " An estimate from one failed start: if the model still does not start, that start gives the exact figure."
	}
	n.Warning = fmt.Sprintf("a context of %s is more than the %s%s that fits, as Radiance last reported it: the model does not start, or refuses longer prompts. Use %s or less, or give the cache more room (kv-cache-dtype: i8, or more GPUs with tp).",
		wanted, about, fits, fits)
	return n
}

// radianceContextWarnings are the dialog's notes about contexts that do
// not fit, by what Radiance said at the last load.
func (s *Server) radianceContextWarnings(inst radiance.Instance) []string {
	var out []string
	for _, m := range inst.Models {
		if n := radianceNote(m, s.radianceFits.get(inst, m)); n.Warning != "" {
			out = append(out, "Model "+m.Name+": "+n.Warning)
		}
	}
	return out
}
