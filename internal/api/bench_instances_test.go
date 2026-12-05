package api

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/tmac1973/llama-toolchest/internal/benchmark"
	"github.com/tmac1973/llama-toolchest/internal/forks"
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
	// The fake says inkling takes images. That is vision input, not image
	// output: the model is still a chat model.
	if _, err := env.ResolveInstance(benchmark.ParseTarget("radiance:main/inkling")); err != nil {
		t.Errorf("vision model refused: %v", err)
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

// instanceJobServer has Radiance (instance "main" running, chat model
// "minicpm", image model "inkling") and forks on with instance "f1".
func instanceJobServer(t *testing.T) *Server {
	t.Helper()
	s, _, _ := radianceServer(t)
	addAndStartRadiance(t, s)
	s.cfg.ForksEnabled = true
	s.forks = forks.Load(s.cfg.DataDir)
	if err := s.forks.AddInstance(forks.Instance{ID: "f1", ForkID: "avalon", SetID: "iq3ks", GPU: 1, Port: 18080}); err != nil {
		t.Fatal(err)
	}
	return s
}

func decodeJob(s *Server, body string) (jobCreateRequest, error) {
	req, _, err := s.decodeJobRequest(httptest.NewRequest(http.MethodPost, "/x", strings.NewReader(body)))
	return req, err
}

func TestJobRequestWithInstanceModels(t *testing.T) {
	s := instanceJobServer(t)

	// Instance models alone need no build.
	if _, err := decodeJob(s, `{"name":"j","model_ids":["fork:f1"],"presets":["internal-quick"]}`); err != nil {
		t.Errorf("fork only: %v", err)
	}
	// Mixed, with a sampling setting.
	req, err := decodeJob(s, `{"name":"j","model_ids":["m1","fork:f1","radiance:main/minicpm"],"build_ids":["b1"],"presets":["internal-quick","internal-standard"],"params":{"temperature":["0.7"]}}`)
	if err != nil {
		t.Fatalf("mixed: %v", err)
	}
	cells := benchmark.ExpandCellsWithStarts(req.ModelIDs, req.Starts, req.BuildIDs, req.Presets, req.Sweeps)
	if len(cells) != 6 || cells[0].ModelID != "m1" || cells[5].ModelID != "radiance:main/minicpm" {
		t.Errorf("cells = %+v", cells)
	}
	// Router models still need a build.
	if _, err := decodeJob(s, `{"name":"j","model_ids":["m1","fork:f1"],"presets":["internal-quick"]}`); err == nil || !strings.Contains(err.Error(), "build_ids") {
		t.Errorf("router model without a build: %v", err)
	}

	refused := map[string]string{
		`{"name":"j","model_ids":["fork:f1"],"presets":["internal-quick"],"params":{"temperature":["0.5","0.7"]}}`:           "Sweeps need llama.cpp router models only",
		`{"name":"j","model_ids":["m1","fork:f1"],"build_ids":["b1"],"presets":["perplexity-quick"]}`:                        "Capability benchmarks need",
		`{"name":"j","model_ids":["fork:f1"],"presets":["internal-quick"],"params":{"context_size":["8192"]}}`:               "Remove Context Size",
		`{"name":"j","model_ids":["m1","fork:f1"],"build_ids":["b1"],"presets":["internal-quick"],"starts":{"m1":["fast"]}}`: "Saved profiles need",
		`{"name":"j","model_ids":["fork:nope"],"presets":["internal-quick"]}`:                                                `fork instance "nope" does not exist`,
		`{"name":"j","model_ids":["radiance:main/other"],"presets":["internal-quick"]}`:                                      `does not serve "other"`,
		`{"name":"j","model_ids":["radiance:main/minicpm"],"presets":["internal-echo"]}`:                                     "internal-echo needs llama.cpp router models only",
		`{"name":"j","model_ids":["radiance:gone/minicpm"],"presets":["internal-quick"]}`:                                    `Radiance instance "gone" does not exist`,
	}
	for body, want := range refused {
		if _, err := decodeJob(s, body); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s:\n got %v\nwant %q", body, err, want)
		}
	}

	// Forks switched off: the fork model is refused.
	s.cfg.ForksEnabled = false
	if _, err := decodeJob(s, `{"name":"j","model_ids":["fork:f1"],"presets":["internal-quick"]}`); err == nil || !strings.Contains(err.Error(), "forks are off") {
		t.Errorf("forks off: %v", err)
	}
}

// The job form offers each fork instance and each Radiance model.
func TestJobFormInstanceTargets(t *testing.T) {
	s := instanceJobServer(t)
	forkT, radT := s.jobFormInstanceTargets()
	if len(forkT) != 1 || forkT[0].ID != "fork:f1" || forkT[0].Running {
		t.Errorf("fork targets = %+v", forkT)
	}
	if len(radT) != 2 || radT[0].ID != "radiance:main/inkling" || radT[1].ID != "radiance:main/minicpm" || !radT[1].Running || radT[1].Label != "minicpm · main" {
		t.Errorf("Radiance targets = %+v", radT)
	}
}
