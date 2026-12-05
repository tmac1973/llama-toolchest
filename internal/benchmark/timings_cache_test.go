package benchmark

import (
	"math"
	"testing"
)

func cached(s TimingSample, n int) TimingSample {
	s.CacheTokens = &n
	return s
}

// The cache share is token-weighted over the requests that report
// cache_n; the hit count says how many reused the cache at all.
func TestTimingSummaryCache(t *testing.T) {
	s := &Store{timings: map[timingKey][]TimingSample{
		{EngineRouter, "m"}: {
			cached(sample("m", 1000, 1, 10, 1), 0),   // a first turn: all processed
			cached(sample("m", 100, 1, 10, 1), 1000), // the next turn: mostly cached
			cached(sample("m", 50, 1, 10, 1), 1100),
			sample("m", 500, 1, 10, 1), // an engine that does not say: left out
		},
		{EngineRouter, "old"}: {sample("old", 100, 1, 10, 1)},
	}}
	got := s.TimingSummary()
	m, old := got[0], got[1]
	if m.CacheCounted != 3 || m.CacheHits != 2 {
		t.Errorf("hits = %d/%d, want 2/3", m.CacheHits, m.CacheCounted)
	}
	want := 2100.0 / (2100 + 1150)
	if math.Abs(m.CacheShare-want) > 1e-9 || math.Abs(m.CachePercent()-want*100) > 1e-9 {
		t.Errorf("share = %v (%v%%), want %v", m.CacheShare, m.CachePercent(), want)
	}
	if old.CacheCounted != 0 || old.CacheShare != 0 {
		t.Errorf("a model with no cache_n = %+v, want nothing counted", old)
	}
}

func TestClearTimingsClearsOneModel(t *testing.T) {
	s := &Store{timings: map[timingKey][]TimingSample{}}
	s.RecordTiming(sample("a", 100, 1, 10, 1))
	s.RecordTiming(sample("b", 100, 1, 10, 1))
	if !s.ClearTimings("", "a") || s.ClearTimings("", "a") {
		t.Error("ClearTimings should report true once, then false")
	}
	got := s.TimingSummary()
	if len(got) != 1 || got[0].ModelID != "b" {
		t.Errorf("after reset = %+v, want only b", got)
	}
	// New requests fill the row again.
	s.RecordTiming(sample("a", 100, 1, 10, 1))
	if len(s.TimingSummary()) != 2 {
		t.Error("a new sample did not bring the row back")
	}
}

// The same model name on two engines is two rows, and a reset clears
// only its own engine's row. Timings(model) still returns both.
func TestTimingsPerEngine(t *testing.T) {
	s := &Store{timings: map[timingKey][]TimingSample{}}
	s.RecordTiming(sample("m", 100, 1, 10, 1)) // no engine: the router
	r := sample("m", 100, 1, 10, 1)
	r.Engine = "radiance:r1"
	s.RecordTiming(r)

	got := s.TimingSummary()
	if len(got) != 2 || got[0].Engine != "radiance:r1" || got[1].Engine != EngineRouter {
		t.Fatalf("summary = %+v, want a radiance:r1 row and a router row", got)
	}
	if n := len(s.Timings("m")); n != 2 {
		t.Errorf("Timings(m) = %d samples, want 2", n)
	}
	if !s.ClearTimings("radiance:r1", "m") {
		t.Error("ClearTimings(radiance:r1, m) found nothing")
	}
	got = s.TimingSummary()
	if len(got) != 1 || got[0].Engine != EngineRouter {
		t.Errorf("after reset = %+v, want only the router row", got)
	}
}

// A row of generation jobs is seconds per output over all its jobs, with
// the job count and the unit; token figures stay zero.
func TestTimingSummaryJobs(t *testing.T) {
	s := &Store{timings: map[timingKey][]TimingSample{}}
	for _, j := range []struct {
		secs    float64
		outputs int
	}{{10, 2}, {6, 1}, {8, 1}} {
		s.RecordTiming(TimingSample{Engine: "gen:flux", ModelID: "flux", JobSeconds: j.secs, Outputs: j.outputs, OutputUnit: "image"})
	}
	got := s.TimingSummary()
	if len(got) != 1 {
		t.Fatalf("summary = %+v, want one row", got)
	}
	m := got[0]
	if m.JobCount != 3 || m.Count != 3 || m.OutputUnit != "image" || math.Abs(m.SecondsPerOutput-6) > 1e-9 {
		t.Errorf("row = %+v, want 3 jobs at 6 s / image", m)
	}
	if m.AvgGenTokPerSec != 0 || m.MaxPromptTokens != 0 || m.Engine != "gen:flux" || m.ModelID != "flux" {
		t.Errorf("row = %+v, want no token figures", m)
	}
}
