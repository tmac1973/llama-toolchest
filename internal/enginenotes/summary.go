package enginenotes

import (
	"slices"
	"sort"
	"time"
)

// Summary is what happened in one period, for the strip, the Review
// dialog and the JSON endpoint.
type Summary struct {
	// CountingSince is when the saved record begins; From and To are the
	// period, From being no earlier than CountingSince.
	CountingSince time.Time `json:"counting_since"`
	From          time.Time `json:"from"`
	To            time.Time `json:"to"`

	Totals Totals     `json:"totals"`
	Models []ModelRow `json:"models"`
	// Failures are the crashes and failed loads, newest first.
	Failures []Event `json:"failures"`
}

// Totals counts the period's events by kind.
type Totals struct {
	RouterStartsUser int `json:"router_starts_user"`
	RouterStartsJob  int `json:"router_starts_job"`
	RouterStops      int `json:"router_stops"`
	RouterExits      int `json:"router_exits"`
	Loads            int `json:"loads"`
	FailedLoads      int `json:"failed_loads"`
	Crashes          int `json:"crashes"`
	Unloads          int `json:"unloads"`
	// UnloadsForRoom is how many of the unloads toolchest made to free
	// memory for another model or a generation backend.
	UnloadsForRoom int `json:"unloads_for_room"`
	// FailuresInJobs is how many of the crashes and failed loads happened
	// while a job held the router.
	FailuresInJobs int `json:"failures_in_jobs"`
	// ExpectedFailures is how many of those a job is there to find
	// (Expected): a setting that did not fit or was refused.
	ExpectedFailures int `json:"expected_failures"`

	// The crashes and failed loads by cause (CauseOf).
	GPUFaults     int `json:"gpu_faults"`
	OutOfVRAM     int `json:"out_of_vram"`
	OutOfRAM      int `json:"out_of_ram"`
	Unsupported   int `json:"unsupported"`
	OtherFailures int `json:"other_failures"`
}

// countCause adds one failure of cause c.
func (t *Totals) countCause(c Cause) {
	switch c {
	case CauseGPUFault:
		t.GPUFaults++
	case CauseOutOfVRAM:
		t.OutOfVRAM++
	case CauseOutOfRAM:
		t.OutOfRAM++
	case CauseUnsupported:
		t.Unsupported++
	default:
		t.OtherFailures++
	}
}

// ModelRow is one model's figures for the period, or one generation
// instance's.
type ModelRow struct {
	// Source is SourceLlamaServer for a model, or the generation backend
	// for an instance (IsGeneration), whose ModelID is the instance id.
	Source      string `json:"source"`
	ModelID     string `json:"model_id"`
	Name        string `json:"name"`
	Loads       int    `json:"loads"`
	FailedLoads int    `json:"failed_loads"`
	Crashes     int    `json:"crashes"`
	Unloads     int    `json:"unloads"`
	// UnloadsForRoom is as in Totals, for this model.
	UnloadsForRoom int `json:"unloads_for_room"`
	// LoadedSeconds is time loaded: loads that ended in the period count
	// whole, and a model loaded now counts from when it loaded or from
	// the start of the period, whichever is later.
	LoadedSeconds  float64 `json:"loaded_seconds"`
	AvgLoadSeconds float64 `json:"avg_load_seconds"`
	// LastUsed is the later of the latest load and the start of the
	// latest hour with a request. Zero when neither is in the period.
	LastUsed       time.Time `json:"last_used,omitzero"`
	Requests       int       `json:"requests"`
	FailedRequests int       `json:"failed_requests"`
	PromptTokens   int       `json:"prompt_tokens"`
	GenTokens      int       `json:"gen_tokens"`
}

// Resolver names a model from the router's name for it (which is also its
// registry id): its registry id and display name. A model that no longer
// exists may come back as the name it was given.
type Resolver func(routerName string) (id, name string)

// Summary reports the last window of time, or everything saved when
// window is 0. open is the instances loaded now, whose time so far
// counts too. With sources, only events, instances and usage of those
// sources count (an empty source is llama-server's); without, all do.
func (s *Store) Summary(window time.Duration, open []OpenInstance, resolve Resolver, sources ...string) Summary {
	now := s.now().UTC()
	keep := func(source string) bool {
		if len(sources) == 0 {
			return true
		}
		if source == "" {
			source = SourceLlamaServer
		}
		return slices.Contains(sources, source)
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	from := s.data.CountingSince
	if window > 0 && now.Add(-window).After(from) {
		from = now.Add(-window)
	}
	sum := Summary{CountingSince: s.data.CountingSince, From: from, To: now}

	// Rows are kept by source and id: a generation instance may share
	// its id with a model.
	type rowKey struct{ source, id string }
	rows := map[rowKey]*ModelRow{}
	loadTotals := map[rowKey]float64{}
	row := func(source, id, name string) *ModelRow {
		if source == "" {
			source = SourceLlamaServer
		}
		r := rows[rowKey{source, id}]
		if r == nil {
			r = &ModelRow{Source: source, ModelID: id}
			rows[rowKey{source, id}] = r
		}
		if r.Name == "" && name != "" {
			r.Name = name
		}
		return r
	}

	for _, e := range s.data.Events {
		if e.Time.Before(from) || e.Time.After(now) || !keep(e.Source) {
			continue
		}
		t := &sum.Totals
		switch e.Kind {
		case KindRouterStart:
			if e.StartReason == "job" {
				t.RouterStartsJob++
			} else {
				t.RouterStartsUser++
			}
			continue
		case KindRouterStop:
			t.RouterStops++
			continue
		case KindRouterExit:
			t.RouterExits++
			continue
		}

		id := e.ModelID
		if id == "" {
			id = e.RouterName
		}
		r := row(e.Source, id, e.ModelName)
		switch e.Kind {
		case KindLoad:
			t.Loads++
			r.Loads++
			loadTotals[rowKey{r.Source, id}] += e.LoadSeconds
			if e.Time.After(r.LastUsed) {
				r.LastUsed = e.Time
			}
		case KindLoadFailed:
			t.FailedLoads++
			r.FailedLoads++
		case KindCrash:
			t.Crashes++
			r.Crashes++
		case KindUnload:
			t.Unloads++
			r.Unloads++
			if e.UnloadReason != "" {
				t.UnloadsForRoom++
				r.UnloadsForRoom++
			}
		}
		r.LoadedSeconds += e.LoadedSeconds
		if e.IsFailure() {
			e.Cause = CauseOf(e)
			e.Expected = Expected(e, e.Cause)
			t.countCause(e.Cause)
			if e.JobID != "" {
				t.FailuresInJobs++
			}
			if e.Expected {
				t.ExpectedFailures++
			}
			sum.Failures = append(sum.Failures, e)
		}
	}

	for _, in := range open {
		if !keep(in.Source) {
			continue
		}
		id, name := in.RouterName, in.Name
		if in.Source == "" && resolve != nil {
			id, name = resolve(in.RouterName)
		}
		since := in.ReadySince
		if since.Before(from) {
			since = from
		}
		if now.After(since) {
			row(in.Source, id, name).LoadedSeconds += now.Sub(since).Seconds()
		}
	}

	// Usage is the router's requests and tokens.
	for id, byHour := range s.data.Usage {
		if !keep(SourceLlamaServer) {
			break
		}
		for key, u := range byHour {
			// An hour counts whole when any of it is in the period;
			// usage is not split within an hour. Overlap, not the
			// start: the hour a record began in starts before it.
			hour, err := time.Parse(hourKey, key)
			if err != nil || !hour.Add(time.Hour).After(from) || hour.After(now) {
				continue
			}
			r := row(SourceLlamaServer, id, "")
			r.Requests += u.Requests
			r.FailedRequests += u.Failed
			r.PromptTokens += u.PromptTokens
			r.GenTokens += u.GenTokens
			if hour.After(r.LastUsed) {
				r.LastUsed = hour
			}
		}
	}

	for key, r := range rows {
		if r.Loads > 0 {
			r.AvgLoadSeconds = loadTotals[key] / float64(r.Loads)
		}
		if r.Name == "" {
			r.Name = key.id
			if resolve != nil && r.Source == SourceLlamaServer {
				if _, name := resolve(key.id); name != "" {
					r.Name = name
				}
			}
		}
		sum.Models = append(sum.Models, *r)
	}
	sort.Slice(sum.Models, func(i, j int) bool {
		a, b := sum.Models[i], sum.Models[j]
		if a.Name != b.Name {
			return a.Name < b.Name
		}
		return a.Source < b.Source
	})
	sort.SliceStable(sum.Failures, func(i, j int) bool { return sum.Failures[i].Time.After(sum.Failures[j].Time) })
	return sum
}
