package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/tmac1973/llama-toolchest/internal/enginenotes"
)

var viewNow = time.Date(2026, 10, 30, 15, 0, 0, 0, time.UTC)

func crashAt(ago time.Duration, name, job string) enginenotes.Event {
	return enginenotes.Event{Kind: enginenotes.KindCrash, Time: viewNow.Add(-ago),
		ModelName: name, RouterName: name, JobName: job, JobID: job}
}

// withCause marks a failure as the summary does.
func withCause(e enginenotes.Event, c enginenotes.Cause) enginenotes.Event {
	e.Cause = c
	e.Expected = enginenotes.Expected(e, c)
	return e
}

func TestStripText(t *testing.T) {
	cases := []struct {
		name string
		sum  enginenotes.Summary
		want string
		warn bool
	}{
		{"nothing yet", enginenotes.Summary{}, "Engine notes — nothing recorded yet", false},
		{"quiet", enginenotes.Summary{Totals: enginenotes.Totals{Loads: 14, Unloads: 13}},
			"Engine notes — 14 loads in the last 24 h, no crashes", false},
		{"one load", enginenotes.Summary{Totals: enginenotes.Totals{Loads: 1}},
			"Engine notes — 1 load in the last 24 h, no crashes", false},
		{"one crash", enginenotes.Summary{
			Totals:   enginenotes.Totals{Loads: 2, Crashes: 1},
			Failures: []enginenotes.Event{crashAt(time.Hour, "Qwen3.6-35B-A3B", "")},
		}, "Engine notes — 1 crash in the last 24 h — last: Qwen3.6-35B-A3B", true},
		{"crashes in jobs", enginenotes.Summary{
			Totals: enginenotes.Totals{Crashes: 3, FailuresInJobs: 2},
			Failures: []enginenotes.Event{crashAt(time.Hour, "A", "j"), crashAt(2*time.Hour, "B", "j"),
				crashAt(3*time.Hour, "C", "")},
		}, "Engine notes — 3 crashes in the last 24 h (2 in jobs) — last: A", true},
		{"GPU fault", enginenotes.Summary{
			Totals:   enginenotes.Totals{Crashes: 1, GPUFaults: 1},
			Failures: []enginenotes.Event{withCause(crashAt(time.Hour, "A", ""), enginenotes.CauseGPUFault)},
		}, "Engine notes — 1 crash in the last 24 h (1 GPU fault) — last: A (GPU fault)", true},
		// What Autotune finds would not run is counted, not warned about.
		{"only expected failures", enginenotes.Summary{
			Totals: enginenotes.Totals{Loads: 40, Crashes: 2, FailuresInJobs: 2, ExpectedFailures: 2},
			Failures: []enginenotes.Event{withCause(crashAt(time.Hour, "A", "j"), enginenotes.CauseOutOfVRAM),
				withCause(crashAt(2*time.Hour, "A", "j"), enginenotes.CauseUnsupported)},
		}, "Engine notes — 40 loads in the last 24 h, no crashes outside the 2 settings that jobs found would not run", false},
		{"expected and not", enginenotes.Summary{
			Totals: enginenotes.Totals{Crashes: 2, FailuresInJobs: 1, ExpectedFailures: 1},
			Failures: []enginenotes.Event{withCause(crashAt(time.Hour, "A", "j"), enginenotes.CauseOutOfVRAM),
				withCause(crashAt(2*time.Hour, "B", ""), enginenotes.CauseOutOfVRAM)},
		}, "Engine notes — 1 crash in the last 24 h — last: B (out of VRAM)", true},
		{"crash and failed load", enginenotes.Summary{
			Totals: enginenotes.Totals{Crashes: 1, FailedLoads: 1},
			Failures: []enginenotes.Event{
				{Kind: enginenotes.KindLoadFailed, Time: viewNow.Add(-time.Minute), RouterName: "b"},
				crashAt(time.Hour, "A", "")},
		}, "Engine notes — 1 crash and 1 failed load in the last 24 h — last: b", true},
	}
	for _, c := range cases {
		c.sum.To = viewNow
		v := newNotesStripView(c.sum, "Engine notes")
		if v.Text != c.want || v.Warn != c.warn {
			t.Errorf("%s: %q warn=%v, want %q warn=%v", c.name, v.Text, v.Warn, c.want, c.warn)
		}
		if c.warn && (v.LastAt == nil || v.LastAt.Label == "") {
			t.Errorf("%s: no time for the last failure", c.name)
		}
	}
}

func TestStripSigChangesOnlyWithTheFailures(t *testing.T) {
	a := []enginenotes.Event{crashAt(time.Hour, "A", "")}
	same := []enginenotes.Event{crashAt(time.Hour, "A", "")}
	more := append([]enginenotes.Event{crashAt(time.Minute, "B", "")}, a...)
	if failureSig(a) != failureSig(same) {
		t.Error("the same failures gave a different fingerprint")
	}
	if failureSig(a) == failureSig(more) {
		t.Error("a new failure did not change the fingerprint")
	}
	// Other events do not touch it: the strip only passes failures.
	if failureSig(nil) == failureSig(a) {
		t.Error("no failures and one failure share a fingerprint")
	}
}

func TestFormatSeconds(t *testing.T) {
	for sec, want := range map[float64]string{
		35: "35 s", 59.4: "59 s", 60: "1 m", 42 * 60: "42 m",
		3*3600 + 12*60: "3 h 12 m", 2*86400 + 3*3600 + 59: "2 d 3 h",
	} {
		if got := formatSeconds(sec); got != want {
			t.Errorf("formatSeconds(%v) = %q, want %q", sec, got, want)
		}
	}
}

func TestTimeViewShowsTheDateOnlyForOtherDays(t *testing.T) {
	if got := newTimeView(viewNow.Add(-time.Hour), viewNow).Label; got != "14:00 UTC" {
		t.Errorf("today = %q", got)
	}
	if got := newTimeView(viewNow.Add(-24*time.Hour), viewNow).Label; got != "2026-10-29 15:00 UTC" {
		t.Errorf("yesterday = %q", got)
	}
}

func TestNotesBodyRenders(t *testing.T) {
	s := newTestServer(t)
	crash := crashAt(time.Hour, "Qwen", "night run")
	crash.ExitStatus, crash.Build, crash.GPUs = 1, "b9000", "gpu:1"
	crash.ErrorLines = []string{"CUDA error: an illegal memory access"}
	crash.Tail = []string{"last line written"}
	sum := enginenotes.Summary{
		CountingSince: viewNow.Add(-48 * time.Hour), From: viewNow.Add(-24 * time.Hour), To: viewNow,
		Totals: enginenotes.Totals{Loads: 3, Crashes: 1, FailuresInJobs: 1, Unloads: 4, UnloadsForRoom: 7},
		Models: []enginenotes.ModelRow{{
			ModelID: "q", Name: "Qwen", Loads: 3, Crashes: 1, Unloads: 4, UnloadsForRoom: 6, LoadedSeconds: 3*3600 + 12*60,
			AvgLoadSeconds: 35, LastUsed: viewNow.Add(-time.Hour), Requests: 1200, PromptTokens: 1234567, GenTokens: 89,
		}},
		Failures: []enginenotes.Event{crash},
	}
	rec := httptest.NewRecorder()
	s.renderPartial(rec, "engine_notes_body", newNotesBodyView("7d", sum))
	html := rec.Body.String()
	for _, want := range []string{
		`hx-get="/api/service/notes?period=7d&amp;engine="`, `aria-current="true"`,
		"<td>Qwen</td>", "3 h 12 m", "35 s", "1,234,567", "1,200",
		"CUDA error: an illegal memory access", "last line written", "Build b9000 · gpu:1 · during job “night run”",
		"exit status 1", `<time datetime="2026-10-30T14:00:00Z">14:00 UTC</time>`,
		`name="period" value="7d"`,
		"<dt>To make room</dt><dd>7</dd>", "<td>6</td>",
	} {
		if !strings.Contains(html, want) {
			t.Errorf("body is missing %q", want)
		}
	}
	if strings.Contains(html, "Nothing recorded in this period") {
		t.Error("a period with data says it has none")
	}

	rec = httptest.NewRecorder()
	s.renderPartial(rec, "engine_notes_body", newNotesBodyView("24h", enginenotes.Summary{To: viewNow}))
	if !strings.Contains(rec.Body.String(), "Nothing recorded in this period.") {
		t.Error("an empty period does not say so")
	}
}

// The HTMX delete answers with the dialog body and its result line, and
// tells the strip to update.
func TestNotesDeleteHTMX(t *testing.T) {
	path := filepath.Join(t.TempDir(), "engine-notes.json")
	since := time.Now().Add(-60 * 24 * time.Hour).UTC().Format(time.RFC3339)
	if err := os.WriteFile(path, []byte(`{"version":1,"counting_since":"`+since+`","events":[]}`), 0o644); err != nil {
		t.Fatal(err)
	}
	st, err := enginenotes.Open(path, time.Now)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	s := newTestServer(t)
	s.notes = st
	s.notes.Record(enginenotes.Event{Kind: enginenotes.KindLoad, ModelID: "m", Time: time.Now().Add(-10 * 24 * time.Hour)})

	req := httptest.NewRequest(http.MethodPost, "/api/service/notes/delete",
		strings.NewReader(url.Values{"older_than": {"7d"}, "period": {"30d"}}.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("HX-Request", "true")
	rec := httptest.NewRecorder()
	s.handleEngineNotesDelete(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status %d: %s", rec.Code, rec.Body.String())
	}
	if got := rec.Header().Get("HX-Trigger"); got != "engineNotesChanged" {
		t.Errorf("HX-Trigger = %q", got)
	}
	body := rec.Body.String()
	if !strings.Contains(body, "Deleted 1 event and 0 hours of usage.") {
		t.Errorf("no result line in %s", body)
	}
	if !strings.Contains(body, `name="period" value="30d"`) {
		t.Error("the body after a delete lost the period it showed")
	}
}

func TestNotesStripEndpoint(t *testing.T) {
	s := newTestServer(t)
	openTestNotes(t, s)
	s.notes.Record(enginenotes.Event{Kind: enginenotes.KindCrash, ModelName: "Qwen", RouterName: "q"})
	rec := httptest.NewRecorder()
	s.handleEngineNotesStrip(rec, httptest.NewRequest(http.MethodGet, "/api/service/notes/strip", nil))
	html := rec.Body.String()
	if !strings.Contains(html, `data-level="warning"`) || !strings.Contains(html, "Engine notes — 1 crash in the last 24 h — last: Qwen at <time") {
		t.Errorf("strip = %s", html)
	}
}

// A tab's strip counts only its engine, names it, and opens the Review
// dialog kept to it; an engine the notes do not know is refused.
func TestNotesStripPerEngine(t *testing.T) {
	s := newTestServer(t)
	openTestNotes(t, s)
	s.notes.Record(enginenotes.Event{Kind: enginenotes.KindCrash, Source: enginenotes.SourceSDServer, ModelID: "flux", ModelName: "flux"})
	s.notes.Record(enginenotes.Event{Kind: enginenotes.KindLoad, ModelName: "Qwen", RouterName: "q"})
	strip := func(engine string) *httptest.ResponseRecorder {
		rec := httptest.NewRecorder()
		s.handleEngineNotesStrip(rec, httptest.NewRequest(http.MethodGet, "/api/service/notes/strip?engine="+engine, nil))
		return rec
	}
	if html := strip("llama").Body.String(); !strings.Contains(html, "llama.cpp — 1 load in the last 24 h, no crashes") ||
		!strings.Contains(html, `data-level="quiet"`) || !strings.Contains(html, `openEngineNotes('llama')`) {
		t.Errorf("llama.cpp strip = %s", html)
	}
	if html := strip("generation").Body.String(); !strings.Contains(html, "Generation — 1 crash in the last 24 h") ||
		!strings.Contains(html, `data-level="warning"`) || !strings.Contains(html, `openEngineNotes('generation')`) {
		t.Errorf("generation strip = %s", html)
	}
	if rec := strip("radiance"); rec.Code != http.StatusBadRequest {
		t.Errorf("unknown engine: %d", rec.Code)
	}
}

// The Review dialog keeps to its engine, its period buttons keep the
// engine, and the engine select shows only while generation is on.
func TestNotesBodyPerEngine(t *testing.T) {
	s := newTestServer(t)
	openTestNotes(t, s)
	s.notes.Record(enginenotes.Event{Kind: enginenotes.KindCrash, Source: enginenotes.SourceSDServer, ModelID: "flux", ModelName: "flux"})
	body := func(q string) string {
		rec := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodGet, "/api/service/notes?"+q, nil)
		req.Header.Set("HX-Request", "true")
		s.handleEngineNotes(rec, req)
		return rec.Body.String()
	}
	if html := body("period=24h&engine=llama"); !strings.Contains(html, "Nothing recorded in this period.") ||
		!strings.Contains(html, `period=7d&amp;engine=llama`) || strings.Contains(html, `name="engine" class="engine-notes-engine"`) {
		t.Errorf("llama.cpp body with generation off:\n%s", html)
	}
	s.cfg.GenerationEnabled = true
	html := body("period=24h&engine=generation")
	for _, want := range []string{"flux", `<option value="generation" selected>Generation</option>`, `<option value="">All engines</option>`, `name="engine" value="generation"`} {
		if !strings.Contains(html, want) {
			t.Errorf("generation body lacks %q", want)
		}
	}
}

// The download is the whole file, as an attachment, including events not
// saved yet.
func TestNotesDownload(t *testing.T) {
	s := newTestServer(t)
	openTestNotes(t, s)
	s.notes.Record(enginenotes.Event{Kind: enginenotes.KindCrash, ModelName: "Qwen", RouterName: "q",
		ErrorLines: []string{"CUDA error: out of memory"}})
	rec := httptest.NewRecorder()
	s.handleEngineNotesDownload(rec, httptest.NewRequest(http.MethodGet, "/api/service/notes/download", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("status %d", rec.Code)
	}
	if cd := rec.Header().Get("Content-Disposition"); !strings.HasPrefix(cd, `attachment; filename="engine-notes-`) {
		t.Errorf("Content-Disposition = %q", cd)
	}
	var got struct {
		Version int                 `json:"version"`
		Events  []enginenotes.Event `json:"events"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatalf("not JSON: %v", err)
	}
	if got.Version != 1 || len(got.Events) != 1 || got.Events[0].ModelName != "Qwen" {
		t.Errorf("download = %+v", got)
	}
}

// Repeats of one failure show once, with a count and the time range; a
// different failure starts a new entry.
func TestNotesBodyGroupsRepeats(t *testing.T) {
	oom := func(ago time.Duration) enginenotes.Event {
		e := withCause(crashAt(ago, "A", "j"), enginenotes.CauseOutOfVRAM)
		e.ErrorLines = []string{"CUDA error: out of memory"}
		return e
	}
	fault := withCause(crashAt(30*time.Minute, "A", ""), enginenotes.CauseGPUFault)
	fault.ErrorLines = []string{"CUDA error: an illegal memory access was encountered"}
	sum := enginenotes.Summary{To: viewNow, Totals: enginenotes.Totals{Crashes: 4},
		Failures: []enginenotes.Event{fault, oom(time.Hour), oom(time.Hour + time.Minute), oom(time.Hour + 2*time.Minute)}}
	v := newNotesBodyView("24h", sum)
	if len(v.Failures) != 2 {
		t.Fatalf("entries = %d, want 2", len(v.Failures))
	}
	if g := v.Failures[1]; g.Count != 3 || g.FirstAt == nil || g.FirstAt.Label != "13:58 UTC" || !g.Expected {
		t.Errorf("group = %+v", g)
	}
	s := newTestServer(t)
	rec := httptest.NewRecorder()
	s.renderPartial(rec, "engine_notes_body", v)
	html := rec.Body.String()
	for _, want := range []string{"3 times", "GPU fault", "out of VRAM", "expected in a job", `data-cause="gpu_fault"`,
		`href="/api/service/notes/download"`} {
		if !strings.Contains(html, want) {
			t.Errorf("body is missing %q", want)
		}
	}
}
