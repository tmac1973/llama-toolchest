package api

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/tmac1973/llama-toolchest/internal/benchmark"
	"github.com/tmac1973/llama-toolchest/internal/forks"
	"github.com/tmac1973/llama-toolchest/internal/process"
	"github.com/tmac1973/llama-toolchest/internal/radiance"
	"github.com/tmac1973/llama-toolchest/internal/strata"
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
	if st := radiance.CuratedModels(); len(st) > 0 {
		e := radiance.ModelEntry{File: "x--y/z.rad", Curated: st[0].ID}
		if got := radianceEntryRepo(e); got != st[0].Repo {
			t.Errorf("curated entry repo = %q, want %q", got, st[0].Repo)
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

// runInstanceJob runs a quick job of models that go through the
// toolchest's own /v1 API, which needs a key, and returns the job and the
// run of each cell.
func runInstanceJob(t *testing.T, s *Server, models ...string) (*benchmark.BenchmarkJob, []*benchmark.BenchmarkRun) {
	t.Helper()
	s.cfg.APIKey = "toolchest-key"
	srv := httptest.NewServer(s.buildRouter())
	t.Cleanup(srv.Close)
	s.cfg.ListenAddr = srv.Listener.Addr().String()

	store := benchmark.NewStore(t.TempDir(), nil)
	q := benchmark.NewJobQueue(store, newJobEnv(s))
	job := benchmark.BenchmarkJob{
		ID: "job-inst", Name: "inst", Kind: benchmark.JobKindBatch,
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
	var runs []*benchmark.BenchmarkRun
	for _, c := range done.Cells {
		if c.Status != benchmark.CellStatusCompleted {
			t.Fatalf("job = %s, cell %s = %s %q", done.Status, c.ModelID, c.Status, c.Error)
		}
		run, err := store.Get(c.BenchmarkRunID)
		if err != nil {
			t.Fatal(err)
		}
		runs = append(runs, run)
	}
	return done, runs
}

// A job cell for a stopped Radiance model goes through the toolchest's own
// /v1 API with its key: the instance is started, measured with its own
// key added by the proxy, and stopped again.
func TestBenchmarkJobMeasuresARadianceModel(t *testing.T) {
	s, _, fake := radianceServer(t)
	if rec := radianceAPI(s, "POST", "/api/radiance/instances", radianceMainJSON); rec.Code != http.StatusCreated {
		t.Fatalf("add: %d %s", rec.Code, rec.Body)
	}
	_, runs := runInstanceJob(t, s, "radiance:main/minicpm")
	run := runs[0]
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

// ResolveInstance describes a Basalt model, or says what is missing.
func TestResolveBasaltInstance(t *testing.T) {
	r := newBasaltRig(t)
	writeBasaltFile(t, r.Server, "q4.basalt")
	r.call(t, "POST", "", basaltMainJSON, http.StatusCreated, "")
	env := newJobEnv(r.Server)
	for id, want := range map[string]string{
		"basalt:nope/qwen4": `Basalt instance "nope" does not exist`,
		"basalt:main/other": `Basalt instance "main" does not serve "other"`,
	} {
		if _, err := env.ResolveInstance(benchmark.ParseTarget(id)); err == nil || err.Error() != want {
			t.Errorf("%s: %v, want %q", id, err, want)
		}
	}
	info, err := env.ResolveInstance(benchmark.ParseTarget("basalt:main/qwen4"))
	if err != nil {
		t.Fatal(err)
	}
	want := benchmark.EngineSnapshot{Kind: "basalt", Instance: "main", Name: "Basalt", Model: "qwen4", Image: "basalt:1", GPUs: []int{0}, ContextSize: 131072, KVCache: "int8"}
	if !reflect.DeepEqual(info.Engine, want) || info.DisplayName != "qwen4 · main" || info.ServedName != "qwen4" || info.HFRepoID != "" {
		t.Errorf("info = %+v", info)
	}

	// A pack in the folder of a repo names the repo.
	inst, err := r.basalt.Instance("main")
	if err != nil {
		t.Fatal(err)
	}
	inst.Models[1].File = "org--my-repo/gemma.basalt"
	if _, err := r.basalt.Update(inst); err != nil {
		t.Fatal(err)
	}
	if info, err := env.ResolveInstance(benchmark.ParseTarget("basalt:main/gemma")); err != nil || info.HFRepoID != "org/my-repo" || info.Engine.ContextSize != 0 {
		t.Errorf("info = %+v, %v", info, err)
	}

	r.cfg.BasaltEnabled = false
	if _, err := env.ResolveInstance(benchmark.ParseTarget("basalt:main/qwen4")); err == nil || !strings.Contains(err.Error(), "Basalt is switched off") {
		t.Errorf("Basalt off: %v", err)
	}
	if started, err := env.StartInstance(context.Background(), benchmark.ParseTarget("basalt:main/qwen4")); started || err == nil {
		t.Errorf("start with Basalt off = %v, %v", started, err)
	}
}

// Two models of a stopped Basalt instance: the job starts it once, warms up
// each model with a request that is not in the results, and stops it. An
// instance that ran before the job goes on running.
func TestBenchmarkJobMeasuresBasaltModels(t *testing.T) {
	r := newBasaltRig(t)
	r.fake.timings = func(body map[string]any) string {
		if body["max_tokens"] == float64(16) { // the warmup, slowed by the load
			return `{"prompt_n":50,"prompt_per_second":10,"predicted_n":16,"predicted_per_second":1}`
		}
		return `{"prompt_n":200,"prompt_ms":10,"prompt_per_second":20000,"predicted_n":128,"predicted_ms":400,"predicted_per_second":320}`
	}
	r.call(t, "POST", "", basaltMainJSON, http.StatusCreated, "")
	models := []string{"basalt:main/qwen4", "basalt:main/gemma"}
	_, runs := runInstanceJob(t, r.Server, models...)
	for i, run := range runs {
		if run.Engine == nil || run.Engine.Name != "Basalt" || len(run.Results) != 1 || run.Results[0].GenTokPerSec != 320 || run.Results[0].PromptTokPerSec != 20000 {
			t.Errorf("run %d = %+v engine %+v", i, run, run.Engine)
		}
	}
	var asked []string
	for _, req := range r.fake.requests() {
		if req.Path != "/v1/chat/completions" {
			continue
		}
		asked = append(asked, fmt.Sprint(req.Body["model"], " ", req.Body["max_tokens"]))
		if req.Auth != "Bearer remote-key" {
			t.Errorf("Basalt got auth %q", req.Auth)
		}
	}
	if want := []string{"qwen4 16", "qwen4 128", "gemma 16", "gemma 128"}; !slices.Equal(asked, want) {
		t.Errorf("Basalt got %v, want %v", asked, want)
	}
	r.wait(t, "main", process.StateStopped)
	if n := r.starts("main"); n != 1 {
		t.Errorf("the job started the instance %d times", n)
	}

	r.call(t, "POST", "/main/start", "", http.StatusAccepted, "")
	r.wait(t, "main", process.StateRunning)
	runInstanceJob(t, r.Server, models[0])
	if st := r.basaltStatus("main"); st.State != process.StateRunning {
		t.Errorf("an instance that ran before the job is %s after it", st.State)
	}
}

// ResolveInstance describes the model of a Strata instance, or says what is
// missing. A running instance names the context that Strata gave it.
func TestResolveStrataInstance(t *testing.T) {
	r := newStrataRig(t)
	r.add(strataMain)
	env := newJobEnv(r.Server)
	for id, want := range map[string]string{
		"strata:nope/qwen":  `Strata instance "nope" does not exist`,
		"strata:main/other": `Strata instance "main" does not serve "other"`,
	} {
		if _, err := env.ResolveInstance(benchmark.ParseTarget(id)); err == nil || err.Error() != want {
			t.Errorf("%s: %v, want %q", id, err, want)
		}
	}
	target := benchmark.ParseTarget("strata:main/qwen")
	resolve := func() benchmark.InstanceInfo {
		t.Helper()
		info, err := env.ResolveInstance(target)
		if err != nil {
			t.Fatal(err)
		}
		return info
	}
	info := resolve()
	want := benchmark.EngineSnapshot{Kind: "strata", Instance: "main", Name: "Strata", Model: "qwen", Image: strataImage, GPUs: []int{0}, ContextSize: 65536, DraftModel: "on"}
	if !reflect.DeepEqual(info.Engine, want) || info.DisplayName != "qwen · main" || info.ServedName != "qwen" || info.Quant != "UD-Q4" || info.HFRepoID != "" {
		t.Errorf("info = %+v", info)
	}
	r.start("main")
	if got := resolve().Engine.ContextSize; got != 98304 {
		t.Errorf("context of the running instance = %d, want what Strata lists", got)
	}

	// Another build with the layout of a published one, and the settings that
	// the user gave.
	inst := r.instance("main")
	inst.Model.Custom, inst.Model.KV = true, "int8"
	if _, err := r.strata.Update(inst); err != nil {
		t.Fatal(err)
	}
	if info := resolve(); info.Quant != "custom (as UD-Q4)" || info.Engine.KVCache != "int8" {
		t.Errorf("info = %+v", info)
	}

	r.cfg.StrataEnabled = false
	if _, err := env.ResolveInstance(target); err == nil || !strings.Contains(err.Error(), "Strata is switched off") {
		t.Errorf("Strata off: %v", err)
	}
	r.strataEngine.stopAll()
	if started, err := env.StartInstance(context.Background(), target); started || err == nil {
		t.Errorf("start with Strata off = %v, %v", started, err)
	}
}

// The same GGUF file has the same quant on llama.cpp and on Strata.
func TestStrataQuant(t *testing.T) {
	for _, c := range []struct {
		file, build string
		custom      bool
		want        string
	}{
		{"unsloth--Qwen4-35B-A3B-GGUF/UD-Q4_K_XL/Qwen4-35B-A3B-UD-Q4_K_XL-00001-of-00002.gguf", "UD-Q4_K_XL", false, "UD_Q4_K_XL"},
		{"me/tuned-Q4_K_M.gguf", "UD-Q4_K_XL", true, "Q4_K_M"},
		{"me/tuned.gguf", "UD-Q4_K_XL", true, "custom (as UD-Q4_K_XL)"},
		{"strata/strata-engine--Qwen4-35B-A3B-Strata/Q4_0/compact.strata", "Compact", false, "Compact"},
	} {
		m := strata.Model{Build: c.build, Custom: c.custom, Files: []strata.File{{Path: c.file}}}
		if got := strataQuant(m); got != c.want {
			t.Errorf("quant of %s = %q, want %q", c.file, got, c.want)
		}
	}
	if got := strataQuant(strata.Model{Build: "Ultra"}); got != "Ultra" {
		t.Errorf("quant without files = %q", got)
	}
}

func TestStrataModelRepo(t *testing.T) {
	for file, want := range map[string]string{
		strata.HubPath("org/my-repo", "sub/model.strata"): "org/my-repo",
		"unsloth--Qwen4-35B-A3B-GGUF/UD-Q4_K_XL.gguf":     "unsloth/Qwen4-35B-A3B-GGUF",
		"org--my--model/x.gguf":                           "org/my--model",
		"mine/x.gguf":                                     "",
		"loose--file.gguf":                                "",
	} {
		if got := strataModelRepo(strata.Model{Files: []strata.File{{Path: file}}}); got != want {
			t.Errorf("repo of %s = %q, want %q", file, got, want)
		}
	}
	if got := strataModelRepo(strata.Model{}); got != "" {
		t.Errorf("repo of no file = %q", got)
	}
}

// A job starts a stopped Strata instance, leaves the warmup out of the
// result, records what the running server says, and stops the instance. One
// that ran before the job goes on running.
func TestBenchmarkJobMeasuresAStrataModel(t *testing.T) {
	r := newStrataRig(t)
	r.timings = func(body map[string]any) string {
		if body["max_tokens"] == float64(16) { // the warmup
			return `{"prompt_n":50,"prompt_per_second":10,"predicted_n":16,"predicted_per_second":1}`
		}
		return `{"cache_n":0,"prompt_n":200,"prompt_ms":10,"prompt_per_second":20000,"predicted_n":128,"predicted_ms":400,"predicted_per_second":320}`
	}
	r.add(strataMain)
	job, runs := runInstanceJob(t, r.Server, "strata:main/qwen")
	run := runs[0]
	if run.Engine == nil || run.Engine.Name != "Strata" || run.Engine.ContextSize != 98304 || run.Quant != "UD-Q4" ||
		len(run.Results) != 1 || run.Results[0].GenTokPerSec != 320 || run.Results[0].PromptTokPerSec != 20000 || run.MeasuredFromStream() {
		t.Errorf("run = %+v engine %+v", run, run.Engine)
	}
	var asked []string
	for _, req := range r.requests() {
		if req.Path == "/v1/chat/completions" {
			asked = append(asked, fmt.Sprint(req.Body["max_tokens"]))
			if req.Auth != "Bearer remote-key" {
				t.Errorf("Strata got auth %q", req.Auth)
			}
		}
	}
	if want := []string{"16", "128"}; !slices.Equal(asked, want) {
		t.Errorf("Strata got %v, want the warmup and one test", asked)
	}
	r.wait("main", process.StateStopped)
	if n := r.starts("main"); n != 1 {
		t.Errorf("the job started the instance %d times", n)
	}
	// The job's page names the engine and the image of the run.
	r.bench.Save(*run)
	rec := httptest.NewRecorder()
	r.renderJobDetail(rec, job)
	for _, want := range []string{"Strata · main", "UD-Q4", benchmark.ImageTag(strataImage)} {
		if !strings.Contains(rec.Body.String(), want) {
			t.Errorf("the job's page is missing %q", want)
		}
	}

	r.start("main")
	runInstanceJob(t, r.Server, "strata:main/qwen")
	if st := r.strataEngine.status("main"); st.State != process.StateRunning {
		t.Errorf("an instance that ran before the job is %s after it", st.State)
	}
}

// instanceJobServer has Radiance (instance "main" running, chat model
// "minicpm", image model "inkling") and forks on with instance "f1".
func instanceJobServer(t *testing.T) *Server {
	t.Helper()
	s, _, _ := radianceServer(t)
	addAndStartRadiance(t, s)
	enableForks(t, s)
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
		`{"name":"j","model_ids":["fork:f1"],"presets":["internal-quick"],"params":{"temperature":["0.5","0.7"]}}`:           "sweeps need llama.cpp router models only",
		`{"name":"j","model_ids":["m1","fork:f1"],"build_ids":["b1"],"presets":["perplexity-quick"]}`:                        "capability benchmarks need",
		`{"name":"j","model_ids":["fork:f1"],"presets":["internal-quick"],"params":{"context_size":["8192"]}}`:               "remove Context Size",
		`{"name":"j","model_ids":["m1","fork:f1"],"build_ids":["b1"],"presets":["internal-quick"],"starts":{"m1":["fast"]}}`: "saved profiles need",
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

// The benchmark forms offer each fork instance, and each Radiance,
// Basalt and Strata model.
func TestJobFormInstanceGroups(t *testing.T) {
	s := instanceJobServer(t)
	got := s.jobFormInstanceGroups()
	if len(got) != 2 || got[0].Title != "Fork instances" || got[1].Title != "Radiance models" {
		t.Fatalf("groups = %+v", got)
	}
	if forkT := got[0].Models; len(forkT) != 1 || forkT[0].ID != "fork:f1" || forkT[0].Running {
		t.Errorf("fork targets = %+v", forkT)
	}
	if radT := got[1].Models; len(radT) != 2 || radT[0].ID != "radiance:main/inkling" || radT[1].ID != "radiance:main/minicpm" || !radT[1].Running || radT[1].Label != "minicpm · main" {
		t.Errorf("Radiance targets = %+v", radT)
	}

	r := newBasaltRig(t)
	if got := r.jobFormInstanceGroups(); len(got) != 0 {
		t.Errorf("groups with no instance = %+v", got)
	}
	r.run(t, "main", basaltMainJSON)
	want := []jobFormGroup{{Title: "Basalt models", Models: []jobFormTarget{
		{ID: "basalt:main/qwen4", Label: "qwen4 · main", Engine: "basalt", Running: true},
		{ID: "basalt:main/gemma", Label: "gemma · main", Engine: "basalt", Running: true},
	}}}
	if got := r.jobFormInstanceGroups(); !reflect.DeepEqual(got, want) {
		t.Errorf("groups = %+v, want %+v", got, want)
	}
	r.cfg.BasaltEnabled = false
	if got := r.jobFormInstanceGroups(); len(got) != 0 {
		t.Errorf("groups with Basalt off = %+v", got)
	}

	st := newStrataRig(t)
	st.add(strataMain)
	want = []jobFormGroup{{Title: "Strata models", Models: []jobFormTarget{{ID: "strata:main/qwen", Label: "qwen · main", Engine: "strata"}}}}
	if got := st.jobFormInstanceGroups(); !reflect.DeepEqual(got, want) {
		t.Errorf("groups = %+v, want %+v", got, want)
	}
	st.start("main")
	if got := st.jobFormInstanceGroups(); len(got) != 1 || !got[0].Models[0].Running {
		t.Errorf("groups with a running instance = %+v", got)
	}
	st.cfg.StrataEnabled = false
	if got := st.jobFormInstanceGroups(); len(got) != 0 {
		t.Errorf("groups with Strata off = %+v", got)
	}
}

// A job takes Strata models with the limits of the other instance models.
func TestJobRequestWithStrataModels(t *testing.T) {
	r := newStrataRig(t)
	r.add(strataMain)
	job := func(model, rest string) string {
		return `{"name":"j","model_ids":["` + model + `"],` + rest + `}`
	}
	for _, rest := range []string{`"presets":["internal-quick"],"params":{"temperature":["0.7"]}`, `"presets":["benchy-quick","benchy-concurrency"]`} {
		if _, err := decodeJob(r.Server, job("strata:main/qwen", rest)); err != nil {
			t.Errorf("%s: %v", rest, err)
		}
	}
	const quick = `"presets":["internal-quick"]`
	for body, want := range map[string]string{
		job("strata:main/qwen", quick+`,"params":{"temperature":["0.5","0.7"]}`): "or the sweep",
		job("strata:main/qwen", `"presets":["perplexity-quick"]`):                "capability benchmarks need",
		job("strata:main/qwen", `"presets":["internal-echo"]`):                   "internal-echo needs llama.cpp router models only",
		job("strata:main/qwen", quick+`,"params":{"context_size":["8192"]}`):     "take sampling settings only",
		job("strata:gone/qwen", quick):                                           `Strata instance "gone" does not exist`,
		job("strata:main/other", quick):                                          `Strata instance "main" does not serve "other"`,
	} {
		if _, err := decodeJob(r.Server, body); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s:\n got %v\nwant %q", body, err, want)
		}
	}
	r.cfg.StrataEnabled = false
	if _, err := decodeJob(r.Server, job("strata:main/qwen", quick)); err == nil || !strings.Contains(err.Error(), "Strata is switched off") {
		t.Errorf("Strata off: %v", err)
	}
}

// A job takes Basalt models with the limits of the other instance models.
func TestJobRequestWithBasaltModels(t *testing.T) {
	r := newBasaltRig(t)
	r.call(t, "POST", "", basaltMainJSON, http.StatusCreated, "")
	if _, err := decodeJob(r.Server, `{"name":"j","model_ids":["basalt:main/qwen4"],"presets":["internal-quick"],"params":{"temperature":["0.7"]}}`); err != nil {
		t.Errorf("Basalt only: %v", err)
	}
	for body, want := range map[string]string{
		`{"name":"j","model_ids":["basalt:main/qwen4"],"presets":["internal-quick"],"params":{"temperature":["0.5","0.7"]}}`: "remove the fork, Radiance, Basalt and Strata models, or the sweep",
		`{"name":"j","model_ids":["basalt:main/qwen4"],"presets":["perplexity-quick"]}`:                                      "capability benchmarks need",
		`{"name":"j","model_ids":["basalt:main/qwen4"],"presets":["internal-quick"],"params":{"context_size":["8192"]}}`:     "fork, Radiance, Basalt and Strata models take sampling settings only",
		`{"name":"j","model_ids":["basalt:gone/qwen4"],"presets":["internal-quick"]}`:                                        `Basalt instance "gone" does not exist`,
		`{"name":"j","model_ids":["basalt:main/other"],"presets":["internal-quick"]}`:                                        `Basalt instance "main" does not serve "other"`,
	} {
		if _, err := decodeJob(r.Server, body); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s:\n got %v\nwant %q", body, err, want)
		}
	}
	r.cfg.BasaltEnabled = false
	if _, err := decodeJob(r.Server, `{"name":"j","model_ids":["basalt:main/qwen4"],"presets":["internal-quick"]}`); err == nil || !strings.Contains(err.Error(), "Basalt is switched off") {
		t.Errorf("Basalt off: %v", err)
	}
}

// Quick Benchmark takes a fork, Radiance, Basalt or Strata model like a batch job
// does:
// a one-cell job with no build, which needs no running router, and the
// same refusals.
func TestQuickBenchmarkInstanceModel(t *testing.T) {
	s, _, _ := radianceServer(t)
	if rec := radianceAPI(s, "POST", "/api/radiance/instances", radianceMainJSON); rec.Code != http.StatusCreated {
		t.Fatalf("add: %d %s", rec.Code, rec.Body)
	}
	srv := httptest.NewServer(s.buildRouter())
	t.Cleanup(srv.Close)
	s.cfg.ListenAddr = srv.Listener.Addr().String()
	s.jobs = benchmark.NewJobQueue(s.bench, newJobEnv(s))
	post := func(model, preset string) *httptest.ResponseRecorder {
		form := url.Values{"model_id": {model}, "preset": {preset}}
		req := httptest.NewRequest(http.MethodPost, "/api/benchmarks", strings.NewReader(form.Encode()))
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		rec := httptest.NewRecorder()
		s.handleStartBenchmark(rec, req)
		return rec
	}

	for model, want := range map[string]string{
		"radiance:gone/minicpm": `Radiance instance "gone" does not exist`,
		"fork:nope":             `fork instance "nope" does not exist: llama.cpp forks are off`,
	} {
		if rec := post(model, "internal-quick"); rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), want) {
			t.Errorf("%s: %d %q, want 400 %q", model, rec.Code, rec.Body, want)
		}
	}
	if rec := post("radiance:main/minicpm", "internal-echo"); rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), "needs llama.cpp router models only") {
		t.Errorf("echo preset: %d %q", rec.Code, rec.Body)
	}

	// The router is not running in the test server.
	rec := post("radiance:main/minicpm", "internal-quick")
	if rec.Code != http.StatusOK {
		t.Fatalf("start: %d %s", rec.Code, rec.Body)
	}
	var job benchmark.BenchmarkJob
	if err := json.Unmarshal(rec.Body.Bytes(), &job); err != nil {
		t.Fatal(err)
	}
	if len(job.BuildIDs) != 0 || len(job.Cells) != 1 || job.Cells[0].ModelID != "radiance:main/minicpm" || job.Cells[0].BuildID != "" {
		t.Errorf("job = %+v", job)
	}
	if job.Name != "Quick: minicpm · main / internal-quick" {
		t.Errorf("name = %q", job.Name)
	}
	ctx, cancel := context.WithTimeout(context.Background(), testutil.EventuallyTimeout)
	defer cancel()
	done, err := s.jobs.Wait(ctx, job.ID)
	if err != nil {
		t.Fatal(err)
	}
	if done.Status != benchmark.JobStatusCompleted {
		t.Fatalf("job = %s, cell %q", done.Status, done.Cells[0].Error)
	}
	waitRadianceState(t, s, "main", process.StateStopped)
}
