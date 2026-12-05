package api

import (
	"bufio"
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/tmac1973/llama-toolchest/internal/radiance"
)

func TestParseContextK(t *testing.T) {
	for _, c := range []struct {
		in   string
		want int
		err  string
	}{
		{"", 0, ""},
		{"  ", 0, ""},
		{"256", 262144, ""},
		{"256K", 262144, ""},
		{" 64k ", 65536, ""},
		{"195.3125", 200000, ""},
		{"0.5", 512, ""},
		{"abc", 0, "not a number"},
		{"0", 0, "more than 0"},
		{"-4", 0, "more than 0"},
		{"65536", 0, "is in K tokens"},
	} {
		got, err := parseContextK(c.in)
		if c.err != "" {
			if err == nil || !strings.Contains(err.Error(), c.err) {
				t.Errorf("%q: error %v, want %q", c.in, err, c.err)
			}
			continue
		}
		if err != nil || got != c.want {
			t.Errorf("%q = %d, %v; want %d", c.in, got, err, c.want)
		}
	}
}

func TestContextKRoundTrips(t *testing.T) {
	for _, tokens := range []int64{8192, 65536, 131072, 200000, 262144, 1} {
		back, err := parseContextK(contextK(tokens))
		if err != nil || int64(back) != tokens {
			t.Errorf("%d -> %q -> %d, %v", tokens, contextK(tokens), back, err)
		}
	}
	if contextK(0) != "" || contextKShort(412160) != "402K" {
		t.Errorf("contextK(0) %q, contextKShort %q", contextK(0), contextKShort(412160))
	}
}

func TestParseKVMaxTokens(t *testing.T) {
	text := `# HELP radiance:kv_cache_max_tokens Tokens.
# TYPE radiance:kv_cache_max_tokens gauge
radiance:kv_cache_max_tokens{model_name="inkling",engine="0"} 412160
radiance:kv_cache_max_tokens{engine="0",model_name="qwen3.8-27b"} 2.5e+05
radiance:kv_cache_max_tokens{model_name="image",engine="0"} 0
radiance:kv_cache_max_bytes{model_name="inkling",engine="0"} 9e9
`
	got := parseKVMaxTokens(bufio.NewScanner(strings.NewReader(text)))
	if len(got) != 2 || got["inkling"] != 412160 || got["qwen3.8-27b"] != 250000 {
		t.Errorf("got %v", got)
	}
}

func TestRadianceFitCapped(t *testing.T) {
	m := radiance.ModelEntry{MaxModelLen: 65536, ExtraYAML: "max-num-seqs: 8\n"}
	if !radianceFitCapped(m, 8*65536-16) {
		t.Error("a cache at max-num-seqs x context is not capped")
	}
	if radianceFitCapped(m, 400000) {
		t.Error("a cache under its bound is capped")
	}
	if radianceFitCapped(radiance.ModelEntry{MaxModelLen: 65536}, 400000) || radianceFitCapped(radiance.ModelEntry{}, 400000) {
		t.Error("default max-num-seqs or default context capped")
	}
}

// radianceReadFits keeps the fits it has when /metrics does not answer
// with 200, or does not answer at all.
func TestRadianceReadFitsKeepsFitsOnErrors(t *testing.T) {
	s, _, _ := radianceServer(t)
	var status atomic.Int32
	status.Store(http.StatusOK)
	var tokens atomic.Int64
	tokens.Store(412160)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/metrics" {
			http.NotFound(w, r)
			return
		}
		w.WriteHeader(int(status.Load()))
		fmt.Fprintf(w, "radiance:kv_cache_max_tokens{model_name=\"inkling\",engine=\"0\"} %d\n", tokens.Load())
	}))
	defer srv.Close()
	s.radianceMgr.SetTestHooks(srv.URL, time.Hour)

	m := radiance.ModelEntry{Name: "inkling", File: "o--r/inkling.rad", TP: 1}
	inst := radiance.Instance{ID: "main", APIKey: "k", GPUs: []int{0}, Models: []radiance.ModelEntry{m}}
	ctx := context.Background()
	s.radianceReadFits(ctx, inst)
	if got := s.radianceFits.get(inst, m).Tokens; got != 412160 {
		t.Fatalf("fit from /metrics = %d, want 412160", got)
	}

	// A 500 with a different number in its body changes nothing.
	status.Store(http.StatusInternalServerError)
	tokens.Store(999)
	s.radianceReadFits(ctx, inst)
	if got := s.radianceFits.get(inst, m).Tokens; got != 412160 {
		t.Errorf("after a 500: %d, want the fit kept", got)
	}

	// No answer at all changes nothing either.
	srv.Close()
	s.radianceReadFits(ctx, inst)
	if got := s.radianceFits.get(inst, m).Tokens; got != 412160 {
		t.Errorf("after no answer: %d, want the fit kept", got)
	}
}
