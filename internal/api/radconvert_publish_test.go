package api

import (
	"context"
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/tmac1973/llama-toolchest/internal/huggingface"
	"github.com/tmac1973/llama-toolchest/internal/radconvert"
	"github.com/tmac1973/llama-toolchest/internal/testutil"
)

// addPublishable adds the completed job "done" with its .rad file, a recipe
// and a KLD report on disk.
func addPublishable(t *testing.T, s *Server, change func(*radconvert.Job)) {
	t.Helper()
	dir := filepath.Join(s.radModelsDir(), "local--demo")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	for name, content := range map[string]string{"demo-w4.rad": "RADDATA", "demo-w4.kld.json": `{"mean_kld":0.01}`} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	job := convertJob()
	job.ID, job.Status = "done", radconvert.JobStatusCompleted
	job.OutputRelPath = "local--demo/demo-w4.rad"
	job.KLD = &radconvert.KLDReport{MeanKLD: 0.01, ReportRelPath: "local--demo/demo-w4.kld.json"}
	if change != nil {
		change(&job)
	}
	if err := s.radConvert.AddJob(job); err != nil {
		t.Fatal(err)
	}
}

type publishStatus struct {
	Status string
	RepoID string `json:"repo_id"`
	Error  string
	Result *radconvert.PublishRecord
}

func getPublishStatus(t *testing.T, s *Server, id string) publishStatus {
	t.Helper()
	rec := radianceAPI(s, "GET", convertAPI+"/jobs/"+id+"/publish/status", "")
	var st publishStatus
	if err := json.Unmarshal(rec.Body.Bytes(), &st); err != nil || rec.Code != http.StatusOK {
		t.Fatalf("publish status: %d %s", rec.Code, rec.Body)
	}
	return st
}

// waitPublish waits until the upload has ended, and checks how.
func waitPublish(t *testing.T, s *Server, want string) publishStatus {
	t.Helper()
	var st publishStatus
	testutil.Eventually(t, func() bool {
		st = getPublishStatus(t, s, "done")
		return st.Status != "uploading"
	}, "the upload does not end")
	if st.Status != want {
		t.Fatalf("publish is %+v, want %s", st, want)
	}
	return st
}

func startPublish(t *testing.T, s *Server, body string) {
	t.Helper()
	if rec := radianceAPI(s, "POST", convertAPI+"/jobs/done/publish", body); rec.Code != http.StatusAccepted {
		t.Fatalf("publish: %d %s", rec.Code, rec.Body)
	}
}

func TestConvertPublish(t *testing.T) {
	rad := hubFile{Path: "demo-w4.rad"}
	card := hubFile{"README.md", "# My card"}
	recipe := hubFile{"demo-w4.recipe", convertJob().RecipeText}
	report := hubFile{"demo-w4.kld.json", `{"mean_kld":0.01}`}
	for name, tc := range map[string]struct {
		body    string
		create  string
		private bool
		files   []hubFile
	}{
		"private by default, all files": {
			`{"repo_id":" alice/demo ","readme":"# My card"}`,
			"alice/demo private", true, []hubFile{rad, card, recipe, report},
		},
		"public, only the model": {
			`{"repo_id":"alice/demo","readme":"# My card","private":false,"include_recipe":false,"include_kld":false}`,
			"alice/demo public", false, []hubFile{rad, card},
		},
	} {
		t.Run(name, func(t *testing.T) {
			s := setupConvertTestServer(t)
			hub := startHub(t, s)
			addPublishable(t, s, nil)
			if st := getPublishStatus(t, s, "done"); st.Status != "idle" {
				t.Errorf("before the publish: %+v", st)
			}
			startPublish(t, s, tc.body)
			st := waitPublish(t, s, "done")

			creates, commits := hub.uploads()
			if !slices.Equal(creates, []string{tc.create}) {
				t.Errorf("repos created: %v", creates)
			}
			if len(commits) != 1 || !slices.Equal(commits[0], tc.files) {
				t.Errorf("commits = %q, want one of %q", commits, tc.files)
			}
			job, _ := s.radConvert.Job("done")
			if job.Publish == nil || st.Result == nil || st.Error != "" {
				t.Fatalf("status %+v, record in the job %+v", st, job.Publish)
			}
			var names []string
			for _, f := range tc.files {
				names = append(names, f.Path)
			}
			if p := job.Publish; p.RepoID != "alice/demo" || p.Private != tc.private || p.CommitSHA != "abc123" || !slices.Equal(p.PublishedFiles, names) {
				t.Errorf("record = %+v", p)
			}

			// After a restart the record of the job answers.
			s.radConvertPubs = convertPublishTracker{}
			if st := getPublishStatus(t, s, "done"); st.Status != "done" || st.Result == nil {
				t.Errorf("status from the record: %+v", st)
			}
		})
	}
}

func TestConvertPublishRefusals(t *testing.T) {
	const good = `{"repo_id":"alice/demo"}`
	s := setupConvertTestServer(t)
	// The target of the bad paths exists, so only the check refuses them.
	if err := os.WriteFile(filepath.Join(s.cfg.DataDir, "secret"), []byte("secret"), 0o644); err != nil {
		t.Fatal(err)
	}
	for name, tc := range map[string]struct {
		job   func(*radconvert.Job)
		setup func(*Server, *hubSite)
		id    string
		body  string
		code  int
		want  string
	}{
		"unknown job":          {id: "nope", body: good, code: 404},
		"not finished":         {job: func(j *radconvert.Job) { j.Status = radconvert.JobStatusFailed }, body: good, code: 409, want: "only completed"},
		"no body":              {code: 400, want: "no body"},
		"not JSON":             {body: `{`, code: 400, want: "invalid JSON"},
		"body too large":       {body: `{"readme":"` + strings.Repeat("x", 2<<20) + `"}`, code: 413, want: "2 MiB"},
		"no repo":              {body: `{}`, code: 400, want: "Owner/name"},
		"bad repo":             {body: `{"repo_id":"alice/../bob"}`, code: 400, want: "Owner/name"},
		"repo with a query":    {body: `{"repo_id":"alice/demo?x=1"}`, code: 400, want: "Owner/name"},
		"refused token":        {setup: func(_ *Server, h *hubSite) { h.set(func(h *hubSite) { h.role = "" }) }, body: good, code: 400, want: "rejected"},
		"read-only token":      {setup: func(_ *Server, h *hubSite) { h.set(func(h *hubSite) { h.role = "read" }) }, body: good, code: 400, want: "read-only"},
		"Hugging Face is down": {setup: func(_ *Server, h *hubSite) { h.down.Store(true) }, body: good, code: 502, want: "contacting Hugging Face"},
		"no client":            {setup: func(s *Server, _ *hubSite) { s.hfClient = nil }, body: good, code: 409, want: "unavailable"},
		"output is gone":       {job: func(j *radconvert.Job) { j.OutputRelPath = "local--demo/gone.rad" }, body: good, code: 400, want: "not found on disk"},
		// Old job files can hold a path that leaves the rad folder.
		"output outside the rad folder": {job: func(j *radconvert.Job) { j.OutputRelPath = "../../secret" }, body: good, code: 400, want: "not a path in the Radiance models folder"},
		"report outside the rad folder": {job: func(j *radconvert.Job) { j.KLD.ReportRelPath = "../../secret" }, body: good, code: 400, want: "not a path in the Radiance models folder"},
		"report is gone":                {job: func(j *radconvert.Job) { j.KLD.ReportRelPath = "local--demo/gone.json" }, body: good, code: 400, want: "KLD report cannot be read"},
	} {
		t.Run(name, func(t *testing.T) {
			hub := startHub(t, s)
			addPublishable(t, s, tc.job)
			t.Cleanup(func() { s.radConvert.DeleteJob("done") })
			if tc.setup != nil {
				tc.setup(s, hub)
			}
			id := tc.id
			if id == "" {
				id = "done"
			}
			rec := radianceAPI(s, "POST", convertAPI+"/jobs/"+id+"/publish", tc.body)
			if rec.Code != tc.code || !strings.Contains(rec.Body.String(), tc.want) {
				t.Errorf("got %d %s, want %d with %q", rec.Code, rec.Body, tc.code, tc.want)
			}
			if creates, commits := hub.uploads(); len(creates)+len(commits) != 0 {
				t.Errorf("uploaded all the same: %v %v", creates, commits)
			}
		})
	}
}

// Without the KLD report, a job whose report is gone can be published.
func TestConvertPublishWithoutTheLostReport(t *testing.T) {
	s := setupConvertTestServer(t)
	startHub(t, s)
	addPublishable(t, s, func(j *radconvert.Job) { j.KLD.ReportRelPath = "local--demo/gone.json" })
	startPublish(t, s, `{"repo_id":"alice/demo","include_kld":false}`)
	waitPublish(t, s, "done")
}

// A cancel works in both steps, and a second publish waits for the first.
func TestConvertPublishCancel(t *testing.T) {
	for name, step := range map[string]string{
		"while the repo is created": "/repos/create",
		"while the files upload":    "/commit/main",
	} {
		t.Run(name, func(t *testing.T) {
			s := setupConvertTestServer(t)
			hub := startHub(t, s)
			addPublishable(t, s, nil)
			hub.set(func(h *hubSite) { h.hold = step })
			startPublish(t, s, `{"repo_id":"alice/demo"}`)
			<-hub.holding

			if rec := radianceAPI(s, "POST", convertAPI+"/jobs/done/publish", `{"repo_id":"alice/other"}`); rec.Code != http.StatusConflict {
				t.Errorf("second publish: %d %s", rec.Code, rec.Body)
			}
			if st := getPublishStatus(t, s, "done"); st.Status != "uploading" || st.RepoID != "alice/demo" {
				t.Errorf("status = %+v", st)
			}
			if rec := radianceAPI(s, "POST", convertAPI+"/jobs/done/publish/cancel", ""); rec.Code != http.StatusOK {
				t.Fatalf("cancel: %d %s", rec.Code, rec.Body)
			}
			waitPublish(t, s, "canceled")
			if job, _ := s.radConvert.Job("done"); job.Publish != nil {
				t.Errorf("a canceled upload has a record: %+v", job.Publish)
			}

			// Now nothing runs: a cancel is refused and a new publish works.
			if rec := radianceAPI(s, "POST", convertAPI+"/jobs/done/publish/cancel", ""); rec.Code != http.StatusConflict {
				t.Errorf("cancel without an upload: %d %s", rec.Code, rec.Body)
			}
			hub.set(func(h *hubSite) { h.hold = "" })
			startPublish(t, s, `{"repo_id":"alice/demo"}`)
			waitPublish(t, s, "done")
		})
	}
}

func TestConvertPublishFailure(t *testing.T) {
	s := setupConvertTestServer(t)
	hub := startHub(t, s)
	addPublishable(t, s, nil)
	hub.set(func(h *hubSite) { h.fail = "/commit/main" })
	logged := captureSlog(t)
	startPublish(t, s, `{"repo_id":"alice/demo"}`)
	if st := waitPublish(t, s, "failed"); !strings.Contains(st.Error, "HTTP 500") {
		t.Errorf("error = %q", st.Error)
	}
	if !strings.Contains(logged.String(), "upload to Hugging Face failed") {
		t.Error("the failure is not in the log")
	}
}

func TestConvertPublishUnknownJob(t *testing.T) {
	s := setupConvertTestServer(t)
	for _, req := range [][2]string{{"GET", "status"}, {"POST", "cancel"}} {
		if rec := radianceAPI(s, req[0], convertAPI+"/jobs/nope/publish/"+req[1], ""); rec.Code != http.StatusNotFound {
			t.Errorf("%s: %d %s", req[1], rec.Code, rec.Body)
		}
	}
}

func TestConvertPublishWhoAmI(t *testing.T) {
	s := setupConvertTestServer(t)
	hub := startHub(t, s)
	who := func() (int, string) {
		rec := radianceAPI(s, "GET", convertAPI+"/publish/whoami", "")
		return rec.Code, rec.Body.String()
	}
	if code, body := who(); code != http.StatusOK || !strings.Contains(body, `"alice"`) {
		t.Errorf("good token: %d %s", code, body)
	}
	hub.set(func(h *hubSite) { h.role = "read" })
	if code, body := who(); code != http.StatusBadRequest {
		t.Errorf("read-only token: %d %s", code, body)
	}
	hub.down.Store(true)
	if code, body := who(); code != http.StatusBadGateway {
		t.Errorf("no answer: %d %s", code, body)
	}
}

// stubHub is a Hugging Face client for publishConvertJob alone.
type stubHub struct {
	repo   huggingface.RepoInfo
	upload func(context.Context) error
}

func (h stubHub) EnsureRepo(context.Context, string, bool) (huggingface.RepoInfo, error) {
	return h.repo, nil
}

func (h stubHub) UploadFiles(ctx context.Context, repoID, _, _ string, _ []huggingface.UploadFile, _ func(huggingface.UploadProgress)) (huggingface.CommitResult, error) {
	return huggingface.CommitResult{RepoID: repoID}, h.upload(ctx)
}

func runPublish(s *Server, hub hubPublisher, jobID string, private bool) *publishJobState {
	ctx, cancel := context.WithCancel(context.Background())
	st := &publishJobState{Status: publishUploading, RepoID: "alice/demo", cancel: cancel}
	s.publishConvertJob(ctx, hub, st, jobID, private, "Upload", nil)
	return st
}

// A repo that existed keeps its visibility, and the record tells it.
func TestConvertPublishRecordsTheRealVisibility(t *testing.T) {
	s := setupConvertTestServer(t)
	addPublishable(t, s, nil)
	st := runPublish(s, stubHub{
		repo:   huggingface.RepoInfo{Private: true},
		upload: func(context.Context) error { return nil },
	}, "done", false)
	if job, _ := s.radConvert.Job("done"); st.Status != publishDone || job.Publish == nil || !job.Publish.Private {
		t.Errorf("status %s, record %+v, want a private repo", st.Status, job.Publish)
	}
}

// The files are on Hugging Face then, so it is not a failed upload.
func TestConvertPublishRecordNotSaved(t *testing.T) {
	s := setupConvertTestServer(t)
	addPublishable(t, s, nil)
	st := runPublish(s, stubHub{upload: func(context.Context) error { return s.radConvert.DeleteJob("done") }}, "done", true)
	if st.Status != publishDone || st.Result == nil || !strings.Contains(st.Error, "could not be saved") {
		t.Errorf("state = %s %q %+v", st.Status, st.Error, st.Result)
	}
}

func TestConvertReadme(t *testing.T) {
	s := setupConvertTestServer(t)
	addPublishable(t, s, nil)
	for name, tc := range map[string]struct {
		id, body string
		code     int
		want     string
	}{
		"no body":        {"done", "", 200, "demo-w4.rad"},
		"own draft":      {"done", `{"draft":"# Mine"}`, 200, "# Mine"},
		"not JSON":       {"done", `{"repo_id":`, 400, "invalid JSON"},
		"body too large": {"done", `{"draft":"` + strings.Repeat("x", 1<<20) + `"}`, 413, "1 MiB"},
		"unknown job":    {"nope", "", 404, ""},
	} {
		t.Run(name, func(t *testing.T) {
			rec := radianceAPI(s, "POST", convertAPI+"/jobs/"+tc.id+"/readme", tc.body)
			if rec.Code != tc.code || !strings.Contains(rec.Body.String(), tc.want) {
				t.Errorf("got %d %s", rec.Code, rec.Body)
			}
		})
	}
}

var _ hubPublisher = (*huggingface.Client)(nil)
