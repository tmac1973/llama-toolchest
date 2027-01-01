package api

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/tmac1973/llama-toolchest/internal/process"
	"github.com/tmac1973/llama-toolchest/internal/radconvert"
	"github.com/tmac1973/llama-toolchest/internal/radiance"
)

const convertAPI = "/api/radiance/convert"

// convertAnswer checks the status of an answer and that it holds want.
func convertAnswer(t *testing.T, rec *httptest.ResponseRecorder, code int, want string) {
	t.Helper()
	if rec.Code != code || !strings.Contains(rec.Body.String(), want) {
		t.Errorf("got %d %s, want %d with %q", rec.Code, rec.Body, code, want)
	}
}

// addConvertJob adds convertJob with this ID and status, as an earlier run
// left it.
func addConvertJob(t *testing.T, s *Server, id, status string, change func(*radconvert.Job)) {
	t.Helper()
	job := convertJob()
	job.ID, job.Status = id, status
	if change != nil {
		change(&job)
	}
	if err := s.radConvert.AddJob(job); err != nil {
		t.Fatal(err)
	}
}

func writeTestFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func exists(path string) bool {
	_, err := os.Stat(path)
	return err == nil
}

func TestConvertUnknownID(t *testing.T) {
	s := setupConvertTestServer(t)
	for _, req := range [][3]string{
		{"GET", "/jobs/nope", ""},
		{"PATCH", "/jobs/nope", `{}`},
		{"DELETE", "/jobs/nope", ""},
		{"POST", "/jobs/nope/cancel", ""},
		{"POST", "/jobs/nope/resume", ""},
		{"POST", "/jobs/nope/restore-gpus", ""},
		{"GET", "/jobs/nope/logs", ""},
		{"DELETE", "/jobs/nope/source-checkpoint", ""},
		{"DELETE", "/calibrations/nope", ""},
		{"DELETE", "/corpora/nope", ""},
		{"POST", "/assistant/diagnose", `{"job_id":"nope"}`},
	} {
		rec := radianceAPI(s, req[0], convertAPI+req[1], req[2])
		var body struct{ Error string }
		if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil || rec.Code != http.StatusNotFound || body.Error == "" {
			t.Errorf("%s %s: %d %s", req[0], req[1], rec.Code, rec.Body)
		}
	}
	// The page shows the answer as it is.
	rec := radianceHTMX(s, "POST", convertAPI+"/jobs/nope/cancel", nil)
	if ct := rec.Header().Get("Content-Type"); rec.Code != http.StatusNotFound || !strings.HasPrefix(ct, "text/plain") {
		t.Errorf("htmx: %d %s %s", rec.Code, ct, rec.Body)
	}
}

func TestConvertBadBodies(t *testing.T) {
	s := setupConvertTestServer(t)
	for _, tc := range []struct {
		path  string
		limit int
	}{
		{"/probe", 1}, {"/inspect", 2}, {"/jobs", 2}, {"/corpora", 8},
		{"/assistant/advise", 4}, {"/assistant/card", 4}, {"/assistant/diagnose", 1}, {"/assistant/corpus", 4},
	} {
		convertAnswer(t, radianceAPI(s, "POST", convertAPI+tc.path, ""), 400, "no body")
		convertAnswer(t, radianceAPI(s, "POST", convertAPI+tc.path, `{"a":`), 400, "invalid JSON")
		big := `{"a":"` + strings.Repeat("x", tc.limit<<20) + `"}`
		convertAnswer(t, radianceAPI(s, "POST", convertAPI+tc.path, big), 413, fmt.Sprintf("larger than %d MiB", tc.limit))
	}
}

func TestConvertReadOnlyStore(t *testing.T) {
	s, _, _ := radianceServer(t)
	convertCheckpoint(t, s, "org--m")
	writeTestFile(t, radconvert.StorePath(s.cfg.DataDir), `{"schema_version":99}`)
	s.initRadConvert(s.cfg.DataDir)
	t.Cleanup(s.radConvertRunner.Stop)
	job, _ := json.Marshal(convertJob())
	convertAnswer(t, radianceAPI(s, "POST", convertAPI+"/jobs", string(job)), 409, "")
	convertAnswer(t, radianceAPI(s, "POST", convertAPI+"/corpora", `{"name":"c","jsonl":"{\"prompt\":\"Hi\"}\n"}`), 409, "")
}

func TestConvertInspectSources(t *testing.T) {
	s := setupConvertTestServer(t)
	config := `{"model_type":"gemma4","num_hidden_layers":2,"hidden_size":256}`
	convertCheckpoint(t, s, "org--m")
	writeTestFile(t, filepath.Join(s.radModelsDir(), "org--m", "README.md"), "# On disk")
	writeTestFile(t, filepath.Join(s.cfg.DataDir, "private", "config.json"), config)
	hub := startHub(t, s)
	hub.set(func(h *hubSite) {
		h.files = map[string]string{"org/m/config.json": config, "org/m/README.md": "# On the Hub"}
	})
	inspect := func(source string) *httptest.ResponseRecorder {
		return radianceAPI(s, "POST", convertAPI+"/inspect", `{"source":`+source+`}`)
	}
	local := func(rel string) string { return `{"kind":"local_checkpoint","local_path":"` + rel + `"}` }
	repo := func(name string) string { return `{"kind":"hf_repo","repo":"` + name + `"}` }

	convertAnswer(t, inspect(local("org--m")), 200, "# On disk")
	convertAnswer(t, inspect(repo("org/m")), 200, "# On the Hub")
	outside := "not a path in the Radiance models folder"
	for _, rel := range []string{"../../private", "org--m/../../../private", filepath.Join(s.cfg.DataDir, "private"), ".", ""} {
		convertAnswer(t, inspect(local(rel)), 400, outside)
	}
	convertAnswer(t, inspect(local("org--gone")), 400, "")
	for _, name := range []string{"org", "org/..", "org/m/x", "org/m?a=b", "org/m#a", "../m"} {
		convertAnswer(t, inspect(repo(name)), 400, "Owner/name")
	}
	convertAnswer(t, inspect(repo("")), 400, "required")
	convertAnswer(t, inspect(`{"kind":"gguf"}`), 400, "source.kind")
	convertAnswer(t, inspect(repo("org/gone")), 502, "")
	card := func(repo string) *httptest.ResponseRecorder {
		return radianceAPI(s, "POST", convertAPI+"/assistant/card", `{"repo":"`+repo+`"}`)
	}
	convertAnswer(t, card("../m"), 400, "Owner/name")
	convertAnswer(t, card("org/gone"), 502, "")
	hub.down.Store(true)
	convertAnswer(t, inspect(repo("org/m")), 502, "does not answer")
}

// The review says why the GPUs cannot be used, also when toolchest could
// not find out.
func TestConvertInspectTellsConflictErrors(t *testing.T) {
	s := setupConvertTestServer(t)
	convertCheckpoint(t, s, "org--m")
	rec := radianceAPI(s, "POST", convertAPI+"/inspect", `{"source":{"kind":"local_checkpoint","local_path":"org--m"},"gpus":[9]}`)
	var out struct {
		Conflicts radconvert.GPUConflictReport `json:"gpu_conflicts"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil || rec.Code != http.StatusOK {
		t.Fatalf("%d %s", rec.Code, rec.Body)
	}
	if c := out.Conflicts; c.CanAcquireWithStop || len(c.BlockingOccupants) != 1 || !strings.Contains(c.BlockingOccupants[0], "9") {
		t.Errorf("conflicts = %+v", c)
	}
}

func TestConvertJobRoutes(t *testing.T) {
	s := setupConvertTestServer(t)
	convertCheckpoint(t, s, "org--m")
	call := func(method, path, body string) *httptest.ResponseRecorder {
		return radianceAPI(s, method, convertAPI+"/jobs"+path, body)
	}
	status := func(id string) string {
		job, _ := s.radConvert.Job(id)
		return job.Status
	}

	raw, _ := json.Marshal(convertJob())
	rec := call("POST", "", string(raw))
	var created radconvert.Job
	if err := json.Unmarshal(rec.Body.Bytes(), &created); err != nil || rec.Code != http.StatusCreated {
		t.Fatalf("create: %d %s", rec.Code, rec.Body)
	}
	convertAnswer(t, call("GET", "/"+created.ID, ""), 200, created.ID)
	convertAnswer(t, call("POST", "", `{"image":"radiance:1"}`), 400, "source kind")

	// Queued: it can be canceled, and nothing else.
	convertAnswer(t, call("DELETE", "/"+created.ID, ""), 409, "cancel it first")
	convertAnswer(t, call("POST", "/"+created.ID+"/resume", ""), 409, "cannot be resumed")
	convertAnswer(t, call("PATCH", "/"+created.ID, `{"strip_calib":true}`), 409, "cannot edit")
	convertAnswer(t, call("POST", "/"+created.ID+"/cancel", ""), 200, "")
	if got := status(created.ID); got != radconvert.JobStatusCanceled {
		t.Errorf("after the cancel: %s", got)
	}

	// Canceled: it can change and run again.
	convertAnswer(t, call("POST", "/"+created.ID+"/cancel", ""), 409, "not active or queued")
	convertAnswer(t, call("PATCH", "/"+created.ID, `{"recipe_text":"nonsense"}`), 400, "recipe")
	convertAnswer(t, call("PATCH", "/"+created.ID, `{"strip_calib":true}`), 200, `"strip_calib":true`)
	convertAnswer(t, call("POST", "/"+created.ID+"/resume", ""), 200, `"queued"`)
	if got := status(created.ID); got != radconvert.JobStatusQueued {
		t.Errorf("after the resume: %s", got)
	}

	// Finished: it can be deleted, with its log.
	addConvertJob(t, s, "old", radconvert.JobStatusCompleted, nil)
	log := radconvert.JobLogPath(s.cfg.DataDir, "old")
	writeTestFile(t, log, "a line\n")
	convertAnswer(t, call("POST", "/old/resume", ""), 409, "cannot be resumed")
	convertAnswer(t, call("DELETE", "/old", ""), 200, "deleted")
	if _, err := s.radConvert.Job("old"); err == nil || exists(log) {
		t.Errorf("the job or its log is still there: %v", err)
	}
}

func TestConvertJobCreateOnALockedGPU(t *testing.T) {
	s := setupConvertTestServer(t)
	if _, err := s.radiance.Add(radiance.Instance{
		ID: "main", GPUs: []int{0}, Image: "radiance:1", Locked: true,
		Models: []radiance.ModelEntry{{Name: "m", File: "a.rad", TP: 1}},
	}); err != nil {
		t.Fatal(err)
	}
	job := convertJob()
	job.UseGPUConvert, job.GPUs = true, []int{0}
	raw, _ := json.Marshal(job)
	convertAnswer(t, radianceAPI(s, "POST", convertAPI+"/jobs", string(raw)), 409, "locked Radiance instance")
}

func TestConvertRestoreGPUs(t *testing.T) {
	s := setupConvertTestServer(t)
	addAndStartRadiance(t, s)
	convertAnswer(t, radianceAPI(s, "POST", "/api/radiance/instances/main/stop", ""), 200, "")
	waitRadianceState(t, s, "main", process.StateStopped)
	addConvertJob(t, s, "failed", radconvert.JobStatusFailed, func(j *radconvert.Job) { j.SuspendedRadianceIDs = []string{"main"} })

	convertAnswer(t, radianceAPI(s, "POST", convertAPI+"/jobs/failed/restore-gpus", ""), 200, "restoring")
	waitRadianceState(t, s, "main", process.StateRunning)
	if job, _ := s.radConvert.Job("failed"); len(job.SuspendedRadianceIDs) != 0 {
		t.Errorf("still listed as paused: %v", job.SuspendedRadianceIDs)
	}
}

// The htmx answers of the deletes are the two list partials.
func TestConvertDeletesAndLists(t *testing.T) {
	s := setupConvertTestServer(t)
	dirs := map[string]string{}
	for _, id := range []string{"used", "free"} {
		dirs[id] = filepath.Join(s.cfg.DataDir, "calib", id)
		writeTestFile(t, filepath.Join(dirs[id], "h.bin"), "x")
		if err := s.radConvert.UpsertCalibration(radconvert.CalibrationRecord{ID: id, Name: "Cal " + id, DirPath: dirs[id], HasKLDRef: true}); err != nil {
			t.Fatal(err)
		}
		if _, err := radconvert.SaveCustomCorpus(s.cfg.DataDir, s.radConvert, "corpus-"+id, "Corpus "+id, radconvert.CorpusCustom, []byte("{\"prompt\":\"Hi\"}\n")); err != nil {
			t.Fatal(err)
		}
	}
	addConvertJob(t, s, "queued", radconvert.JobStatusQueued, func(j *radconvert.Job) { j.CalibrationID, j.CorpusID = "used", "corpus-used" })
	addConvertJob(t, s, "failed", radconvert.JobStatusFailed, func(j *radconvert.Job) {
		j.Error, j.SuspendedRadianceIDs = "out of memory", []string{"main"}
		j.DraftSource = &radconvert.SourceSpec{Kind: radconvert.SourceHFRepo, Repo: "org/draft"}
	})
	addConvertJob(t, s, "done", radconvert.JobStatusCompleted, func(j *radconvert.Job) {
		j.KLD = &radconvert.KLDReport{MeanKLD: 0.01}
		j.Publish = &radconvert.PublishRecord{RepoID: "a/b", RepoURL: "https://example.com/a/b"}
	})
	s.radConvertPubs.jobs = map[string]*publishJobState{"done": {Status: "uploading", RepoID: "a/b"}}

	convertAnswer(t, radianceAPI(s, "DELETE", convertAPI+"/calibrations/used", ""), 409, "in use")
	convertAnswer(t, radianceAPI(s, "DELETE", convertAPI+"/corpora/corpus-used", ""), 409, "in use")
	convertAnswer(t, radianceAPI(s, "DELETE", convertAPI+"/corpora/"+radconvert.StarterCorpusID, ""), 409, "cannot be deleted")
	corpus, _ := s.radConvert.Corpus("corpus-free")
	html := radianceHTMX(s, "DELETE", convertAPI+"/calibrations/free", nil)
	convertAnswer(t, html, 200, "Corpus free")
	html = radianceHTMX(s, "DELETE", convertAPI+"/corpora/corpus-free", nil)
	convertAnswer(t, html, 200, "Cal used")
	if strings.Contains(html.Body.String(), "Cal free") || strings.Contains(html.Body.String(), "Corpus free") {
		t.Error("a deleted entry is still in the list")
	}
	if exists(dirs["free"]) || exists(corpus.Path) || !exists(dirs["used"]) {
		t.Error("the wrong files were deleted")
	}
	convertAnswer(t, radianceAPI(s, "GET", convertAPI+"/corpora", ""), 200, "corpus-used")

	html = radianceHTMX(s, "DELETE", convertAPI+"/jobs/failed", nil)
	convertAnswer(t, html, 200, `data-job-id="queued"`)
	if strings.Contains(html.Body.String(), `data-job-id="failed"`) {
		t.Error("the deleted job is still in the list")
	}
	addConvertJob(t, s, "failed", radconvert.JobStatusFailed, func(j *radconvert.Job) {
		j.Error, j.SuspendedRadianceIDs = "out of memory", []string{"main"}
	})
	html = radianceHTMX(s, "GET", convertAPI+"/jobs", nil)
	for _, want := range []string{"out of memory", "example.com/a/b", "Uploading", "</table>"} {
		convertAnswer(t, html, 200, want)
	}
	convertAnswer(t, radianceAPI(s, "GET", convertAPI+"/jobs", ""), 200, `"queued"`)
}

func TestConvertListsSayWhatIsCalibrated(t *testing.T) {
	s := setupConvertTestServer(t)
	const calib = "blk.*.attn_q.weight gptq codes=i4 calib=$CALIB\n"
	for id, change := range map[string]func(*radconvert.Job){
		"calibrated": func(j *radconvert.Job) {
			j.RecipeText, j.KLD = calib, &radconvert.KLDReport{MeanKLD: 0.01, CalibrationText: true}
		},
		"stripped":  func(j *radconvert.Job) { j.RecipeText, j.StripCalib, j.RunCalibration = calib, true, true },
		"data-free": func(j *radconvert.Job) { j.RecipeText, j.RunCalibration = "blk.*.attn_q.weight rtn codes=i8\n", true },
	} {
		addConvertJob(t, s, id, radconvert.JobStatusCompleted, change)
		row := radianceHTMX(s, "GET", convertAPI+"/jobs", nil).Body.String()
		if got := strings.Contains(row, "Calibrated"); got != (id == "calibrated") {
			t.Errorf("%s: the job is shown as calibrated = %v", id, got)
		}
		if got := strings.Contains(row, "on the calibration text"); got != (id == "calibrated") {
			t.Errorf("%s: the KLD is shown as measured on the calibration text = %v", id, got)
		}
		if err := s.radConvert.DeleteJob(id); err != nil {
			t.Fatal(err)
		}
	}
	for _, c := range []radconvert.CalibrationRecord{
		{ID: "a", Complete: true, HasKLDRef: true},
		{ID: "b", LayersCompleted: []radconvert.LayerRange{{Start: 0, End: 4}}},
		{ID: "c", HasKLDRef: true},
		{ID: "d"},
		{ID: "e", Complete: true, CorpusTokens: 1218},
	} {
		if err := s.radConvert.UpsertCalibration(c); err != nil {
			t.Fatal(err)
		}
	}
	html := radianceHTMX(s, "GET", convertAPI+"/calibrations", nil)
	for _, want := range []string{
		"<td>Complete · KLD reference</td>", "<td>Partial (layer ranges done: 1)</td>",
		"<td>No calibration · KLD reference</td>", "<td>No data</td>",
		"little text: 1218 tokens",
	} {
		convertAnswer(t, html, 200, want)
	}
}

func TestConvertPageStartsWithThisHost(t *testing.T) {
	preset := func(vram, ram int64) []radconvert.TargetPreset {
		return []radconvert.TargetPreset{{Target: radconvert.TargetSpec{VRAMPerGPUMiB: vram, HostRAMBudgetMiB: ram}}}
	}
	for _, tt := range []struct {
		presets   []radconvert.TargetPreset
		vram, ram int64
	}{
		{preset(16304, 57000), 16, 56},
		{preset(32624, 0), 32, 64},
		{nil, 32, 64},
	} {
		d := convertPageData{Presets: tt.presets}
		if v, r := d.DefaultVRAMGiB(), d.DefaultHostRAMGiB(); v != tt.vram || r != tt.ram {
			t.Errorf("%+v: %d GiB VRAM and %d GiB RAM, want %d and %d", tt.presets, v, r, tt.vram, tt.ram)
		}
	}
}

func TestConvertDeleteSourceCheckpoint(t *testing.T) {
	const route = convertAPI + "/jobs/j/source-checkpoint"
	onDisk := func(rel string) func(*radconvert.Job) {
		return func(j *radconvert.Job) { j.Source.LocalPath = rel }
	}
	fromHub := func(j *radconvert.Job) {
		j.Source = radconvert.SourceSpec{Kind: radconvert.SourceHFRepo, Repo: "org/m"}
	}
	s := setupConvertTestServer(t)
	root := s.radModelsDir()
	keep := []string{
		filepath.Join(root, "local--demo", "demo.rad"),
		filepath.Join(root, ".staging", "j", "demo.rad"),
		filepath.Join(s.cfg.DataDir, "private", "secret"),
	}
	for _, f := range keep {
		writeTestFile(t, f, "x")
	}
	refused := func(t *testing.T, code int, want string) {
		t.Helper()
		convertAnswer(t, radianceAPI(s, "DELETE", route, ""), code, want)
		for _, f := range append(slices.Clone(keep), filepath.Join(root, "org--m", "config.json")) {
			if !exists(f) {
				t.Errorf("%s is gone", f)
			}
		}
	}
	reset := func(t *testing.T) {
		convertCheckpoint(t, s, "org--m")
		t.Cleanup(func() {
			for _, j := range s.radConvert.Jobs() {
				s.radConvert.DeleteJob(j.ID)
			}
		})
	}

	for _, rel := range []string{
		"", " ", ".", "./", "org--m/..", "..", "../..", "../../private", "org--m/../../../private", "/etc",
		filepath.Join(s.cfg.DataDir, "private"), "local--demo", "./local--demo", "org--m/../local--demo",
		"local--demo/demo.rad", ".staging", ".staging/j",
	} {
		t.Run("path "+rel, func(t *testing.T) {
			reset(t)
			addConvertJob(t, s, "j", radconvert.JobStatusCompleted, onDisk(rel))
			refused(t, 400, "no source checkpoint that can be deleted")
		})
	}
	for _, status := range []string{radconvert.JobStatusQueued, radconvert.JobStatusRunning} {
		t.Run("the job is "+status, func(t *testing.T) {
			reset(t)
			addConvertJob(t, s, "j", status, nil)
			refused(t, 409, "job j is currently using it")
		})
	}
	for name, other := range map[string]func(*radconvert.Job){
		"source":      onDisk("./org--m"),
		"source repo": fromHub,
		"draft": func(j *radconvert.Job) {
			onDisk("org--x")(j)
			j.DraftSource = &radconvert.SourceSpec{LocalPath: "org--m"}
		},
		"draft repo":   func(j *radconvert.Job) { onDisk("org--x")(j); j.DraftSource = &radconvert.SourceSpec{Repo: "org/m"} },
		"file in it":   func(j *radconvert.Job) { onDisk("org--x")(j); j.ReuseRADPath = "org--m/a.rad" },
		"folder below": onDisk("org--m/sub"),
	} {
		t.Run("another job uses it: "+name, func(t *testing.T) {
			reset(t)
			addConvertJob(t, s, "j", radconvert.JobStatusCompleted, nil)
			addConvertJob(t, s, "other", radconvert.JobStatusQueued, other)
			refused(t, 409, "job other is currently using it")
		})
	}
	for name, source := range map[string]func(*radconvert.Job){"on disk": nil, "from the Hub": fromHub} {
		t.Run("deleted: "+name, func(t *testing.T) {
			reset(t)
			addConvertJob(t, s, "j", radconvert.JobStatusCompleted, source)
			// A finished job and a similar name do not hold it.
			addConvertJob(t, s, "old", radconvert.JobStatusFailed, nil)
			addConvertJob(t, s, "other", radconvert.JobStatusQueued, onDisk("org--m2"))
			convertAnswer(t, radianceAPI(s, "DELETE", route, ""), 200, `"path":"org--m"`)
			if exists(filepath.Join(root, "org--m")) {
				t.Error("the checkpoint is still there")
			}
		})
	}
	t.Run("an instance serves it", func(t *testing.T) {
		reset(t)
		body := strings.NewReplacer("o--r/inkling.rad", "org--m").Replace(radianceMainJSON)
		if rec := radianceAPI(s, "POST", "/api/radiance/instances", body); rec.Code != http.StatusCreated {
			t.Fatalf("add: %d %s", rec.Code, rec.Body)
		}
		if rec := radianceAPI(s, "POST", "/api/radiance/instances/main/start", ""); rec.Code != http.StatusAccepted {
			t.Fatalf("start: %d %s", rec.Code, rec.Body)
		}
		waitRadianceState(t, s, "main", process.StateRunning)
		addConvertJob(t, s, "j", radconvert.JobStatusCompleted, nil)
		refused(t, 409, "main is currently serving it")
	})
}

func TestConvertLogsOfAFinishedJob(t *testing.T) {
	s := setupConvertTestServer(t)
	addConvertJob(t, s, "old", radconvert.JobStatusFailed, nil)
	writeTestFile(t, radconvert.JobLogPath(s.cfg.DataDir, "old"), "one\ntwo\n")
	rec := radianceAPI(s, "GET", convertAPI+"/jobs/old/logs", "")
	if want := "data: one\n\ndata: two\n\nevent: done\ndata: failed\n\n"; rec.Body.String() != want {
		t.Errorf("stream = %q, want %q", rec.Body, want)
	}
	if ct := rec.Header().Get("Content-Type"); ct != "text/event-stream" {
		t.Errorf("content type %q", ct)
	}
}

// A stream opened while the job runs gets its lines, and ends with the job.
func TestConvertLogsFollowARunningJob(t *testing.T) {
	s, eng, _ := radianceServer(t)
	convertCheckpoint(t, s, "org--m")
	s.initRadConvert(s.cfg.DataDir)
	t.Cleanup(s.radConvertRunner.Stop)
	s.startRadConvertWorker()
	job, err := s.radConvertRunner.Enqueue(convertJob())
	if err != nil {
		t.Fatal(err)
	}
	name, spec := waitConvertContainer(t, eng, job.ID)

	srv := httptest.NewServer(s.buildRouter())
	defer srv.Close()
	resp, err := http.Get(srv.URL + convertAPI + "/jobs/" + job.ID + "/logs")
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	var got []string
	lines := bufio.NewScanner(resp.Body)
	for lines.Scan() {
		if lines.Text() == "" {
			continue
		}
		if got = append(got, lines.Text()); len(got) == 1 {
			finishConvertContainer(t, eng, name, spec)
		}
	}
	if n := len(got); n < 3 || got[n-2] != "event: done" || got[n-1] != "data: "+radconvert.JobStatusCompleted {
		t.Errorf("stream = %q", got)
	}
}

// A channel that closes early does not end the stream: only the job does.
func TestConvertLogsOfAClosedChannel(t *testing.T) {
	for name, tc := range map[string]struct {
		end  func(*Server)
		want string
	}{
		"job ends": {func(s *Server) {
			s.radConvert.UpdateJob("j", func(j *radconvert.Job) error { j.Status = radconvert.JobStatusCanceled; return nil })
		}, radconvert.JobStatusCanceled},
		"job deleted": {func(s *Server) { s.radConvert.DeleteJob("j") }, "deleted"},
	} {
		t.Run(name, func(t *testing.T) {
			s := setupConvertTestServer(t)
			addConvertJob(t, s, "j", radconvert.JobStatusRunning, nil)
			ch := make(chan string, 1)
			ch <- "two\nparts"
			close(ch)
			rec := httptest.NewRecorder()
			sse, err := NewSSEWriter(rec, context.Background())
			if err != nil {
				t.Fatal(err)
			}
			time.AfterFunc(convertLogPoll/2, func() { tc.end(s) })
			s.streamConvertLogs(context.Background(), sse, "j", ch)
			if want := "data: two parts\n\nevent: done\ndata: " + tc.want + "\n\n"; rec.Body.String() != want {
				t.Errorf("stream = %q, want %q", rec.Body, want)
			}
		})
	}
}
