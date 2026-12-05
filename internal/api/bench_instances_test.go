package api

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/tmac1973/llama-toolchest/internal/benchmark"
	"github.com/tmac1973/llama-toolchest/internal/process"
	"github.com/tmac1973/llama-toolchest/internal/radiance"
	"github.com/tmac1973/llama-toolchest/internal/testutil"
)

func TestSelfURLFor(t *testing.T) {
	cases := map[string]string{
		"":               "http://127.0.0.1:3000",
		":3000":          "http://127.0.0.1:3000",
		"0.0.0.0:3000":   "http://127.0.0.1:3000",
		"[::]:3000":      "http://127.0.0.1:3000",
		"127.0.0.1:8080": "http://127.0.0.1:8080",
		"10.0.0.5:3000":  "http://10.0.0.5:3000",
	}
	for in, want := range cases {
		if got := selfURLFor(in); got != want {
			t.Errorf("selfURLFor(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestRadianceEntryRepo(t *testing.T) {
	cases := []struct {
		e    radiance.ModelEntry
		want string
	}{
		{radiance.ModelEntry{File: "StillDeadcode--inkling-2-mini-iq4r-v4/inkling-2-mini-iq4r-v4.rad"}, "StillDeadcode/inkling-2-mini-iq4r-v4"},
		// A repo name may hold "--"; the owner never does.
		{radiance.ModelEntry{File: "org--my--model/x.rad"}, "org/my--model"},
		{radiance.ModelEntry{File: "loose.rad"}, ""},
	}
	for _, c := range cases {
		if got := radianceEntryRepo(c.e); got != c.want {
			t.Errorf("radianceEntryRepo(%q) = %q, want %q", c.e.File, got, c.want)
		}
	}
	if st := radiance.Starters(); len(st) > 0 {
		e := radiance.ModelEntry{File: "x--y/z.rad", Starter: st[0].ID}
		if got := radianceEntryRepo(e); got != st[0].Repo {
			t.Errorf("starter entry repo = %q, want %q", got, st[0].Repo)
		}
	}
}

// ResolveInstance names what is wrong with a target that cannot run.
func TestResolveRadianceInstanceErrors(t *testing.T) {
	s, _, _ := radianceServer(t)
	addAndStartRadiance(t, s)
	env := newJobEnv(s)
	if _, err := env.ResolveInstance(benchmark.ParseTarget("radiance:nope/minicpm")); err == nil || !strings.Contains(err.Error(), "does not exist") {
		t.Errorf("missing instance: %v", err)
	}
	if _, err := env.ResolveInstance(benchmark.ParseTarget("radiance:main/other")); err == nil || !strings.Contains(err.Error(), "does not serve") {
		t.Errorf("missing model: %v", err)
	}
	// The fake says inkling makes images.
	if _, err := env.ResolveInstance(benchmark.ParseTarget("radiance:main/inkling")); err == nil || !strings.Contains(err.Error(), "image model") {
		t.Errorf("image model: %v", err)
	}
	info, err := env.ResolveInstance(benchmark.ParseTarget("radiance:main/minicpm"))
	if err != nil {
		t.Fatal(err)
	}
	if info.Engine.Image != "radiance:1" || info.Engine.Name != "Radiance" || info.HFRepoID != "o/r" || info.ServedName != "minicpm" {
		t.Errorf("info = %+v", info)
	}
	if _, err := env.ResolveInstance(benchmark.ParseTarget("fork:f1")); err == nil || !strings.Contains(err.Error(), "forks are off") {
		t.Errorf("fork with forks off: %v", err)
	}
}

// A job cell for a stopped Radiance model goes through the toolchest's own
// /v1 API with its key: the instance is started, measured with its own
// key added by the proxy, and stopped again.
func TestBenchmarkJobMeasuresARadianceModel(t *testing.T) {
	s, _, fake := radianceServer(t)
	if rec := radianceAPI(s, "POST", "/api/radiance/instances", radianceMainJSON); rec.Code != http.StatusCreated {
		t.Fatalf("add: %d %s", rec.Code, rec.Body)
	}
	s.cfg.APIKey = "toolchest-key"
	srv := httptest.NewServer(s.buildRouter())
	t.Cleanup(srv.Close)
	s.cfg.ListenAddr = srv.Listener.Addr().String()

	store := benchmark.NewStore(t.TempDir(), nil)
	q := benchmark.NewJobQueue(store, newJobEnv(s))
	models := []string{"radiance:main/minicpm"}
	job := benchmark.BenchmarkJob{
		ID: "job-rad", Name: "rad", Kind: benchmark.JobKindBatch,
		ModelIDs: models, Presets: []string{"internal-quick"},
		Cells: benchmark.ExpandCells(models, nil, []string{"internal-quick"}),
	}
	if err := q.Submit(job); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), testutil.EventuallyTimeout)
	defer cancel()
	done, err := q.Wait(ctx, job.ID)
	if err != nil {
		t.Fatal(err)
	}
	if done.Status != benchmark.JobStatusCompleted {
		t.Fatalf("job = %s, cell %q", done.Status, done.Cells[0].Error)
	}
	run, err := store.Get(done.Cells[0].BenchmarkRunID)
	if err != nil {
		t.Fatal(err)
	}
	if run.Engine == nil || run.Engine.Instance != "main" || run.Summary == nil || run.Summary.AvgGenTokPerSec != 200 {
		t.Errorf("run = %+v engine %+v summary %+v", run, run.Engine, run.Summary)
	}
	var chats int
	for _, r := range fake.requests() {
		if r.Path == "/v1/chat/completions" {
			chats++
			if r.Auth != "Bearer remote-key" {
				t.Errorf("Radiance got auth %q", r.Auth)
			}
		}
	}
	if chats < 2 {
		t.Errorf("Radiance got %d chat requests, want the warmup and the tests", chats)
	}
	// The job started it, so the job stopped it.
	waitRadianceState(t, s, "main", process.StateStopped)
}
