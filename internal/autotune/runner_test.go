package autotune

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/tmac1973/llama-toolchest/internal/benchmark"
	"github.com/tmac1973/llama-toolchest/internal/evaluate"
	"github.com/tmac1973/llama-toolchest/internal/models"
	"github.com/tmac1973/llama-toolchest/internal/monitor"
	"github.com/tmac1973/llama-toolchest/internal/testutil"
	"github.com/tmac1973/llama-toolchest/internal/testutil/llamatest"
)

// fakeEnv is the job environment the stages run in: it records the config
// each cell applies, and serves a router whose speeds depend on it.
type fakeEnv struct {
	mu      sync.Mutex
	current benchmark.ConfigSnapshot
	saved   benchmark.ConfigSnapshot
	url     string
	// failWhen makes a cell fail, for the case where a setting cannot run
	// on the machine.
	failWhen func(benchmark.ConfigSnapshot) bool
	// delay slows every request, so a test that needs a run to still be
	// going when it does something has time to do it.
	delay   time.Duration
	cleared int
	// tightWhen makes a setting leave the GPU nearly full: it loads and
	// runs, but the monitor then reports less than benchmark.MinCardFreeMiB
	// free on the card.
	tightWhen func(benchmark.ConfigSnapshot) bool
	// gpusReleased lists each ReleaseGPUs call.
	gpusReleased []string
}

func (e *fakeEnv) CheckBuildRunnable(context.Context, string) error { return nil }
func (e *fakeEnv) EnsureBuildActive(context.Context, string, []string, bool) error {
	return nil
}

func (e *fakeEnv) ResolveModel(id string) (benchmark.ModelInfo, error) {
	return benchmark.ModelInfo{
		ID: id, HFRepoID: "org/m-GGUF", Quant: "Q4_K_M", SizeGiB: 5, SizeBytes: 5 << 30,
		DisplayName: "M", RouterName: "m", Config: e.saved,
	}, nil
}

func (e *fakeEnv) ResolveModelPath(id string) (string, error) { return "/models/" + id + ".gguf", nil }

func (e *fakeEnv) ApplyEphemeralConfig(_ context.Context, _ string, cfg benchmark.ConfigSnapshot, _ *models.ModelConfig) error {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.failWhen != nil && e.failWhen(cfg) {
		return errors.New("this machine cannot run that setting")
	}
	e.current = cfg
	return nil
}

func (e *fakeEnv) ClaimGPUs(context.Context, string, benchmark.ConfigSnapshot, *models.ModelConfig, string, string, bool) (func(), error) {
	return func() {}, nil
}

func (e *fakeEnv) ReleaseGPUs(owner string) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.gpusReleased = append(e.gpusReleased, owner)
}

func (e *fakeEnv) ClearEphemeralConfig(context.Context) error {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.cleared++
	return nil
}

// Autotune measures router models only; the instance methods are never
// called.
func (e *fakeEnv) ResolveInstance(t benchmark.Target) (benchmark.InstanceInfo, error) {
	return benchmark.InstanceInfo{}, errors.New("no instances in autotune tests")
}
func (e *fakeEnv) StartInstance(context.Context, benchmark.Target) (bool, error) { return false, nil }
func (e *fakeEnv) StopInstance(context.Context, benchmark.Target) error          { return nil }
func (e *fakeEnv) ClaimInstanceGPUs(context.Context, []int, string, string, bool) (func(), error) {
	return func() {}, nil
}
func (e *fakeEnv) ProxyURL() string                      { return e.url }
func (e *fakeEnv) ProxyAPIKey() string                   { return "" }
func (e *fakeEnv) InstanceLog(benchmark.Target) []string { return nil }

func (e *fakeEnv) ResolveBuild(id string) benchmark.BuildSnapshot {
	return benchmark.BuildSnapshot{ID: id, Profile: "rocm", GitRef: "b1"}
}
func (e *fakeEnv) CurrentMetrics() monitor.Metrics {
	e.mu.Lock()
	defer e.mu.Unlock()
	used := 8000
	if e.tightWhen != nil && e.tightWhen(e.current) {
		used = 15900
	}
	return monitor.Metrics{GPU: []monitor.GPUInfo{{Index: 0, VRAMUsedMiB: used, VRAMTotalMiB: 16376}}}
}
func (e *fakeEnv) RouterURL() string  { return e.url }
func (e *fakeEnv) HFToken() string    { return "" }
func (e *fakeEnv) HFCacheDir() string { return "" }

// Capability cells are never part of an autotune, so these are here only
// to satisfy the interface.
func (e *fakeEnv) StopRouterForEval(context.Context) error { return nil }
func (e *fakeEnv) EvalBinary(string) (string, error)       { return "", errors.New("not used") }
func (e *fakeEnv) EvalEnv(string) []string                 { return nil }
func (e *fakeEnv) EnsureEvalData(context.Context, evaluate.Mode) (string, error) {
	return "", errors.New("not used")
}
func (e *fakeEnv) ResolveKLReference(string, string) (benchmark.ModelInfo, error) {
	return benchmark.ModelInfo{}, errors.New("not used")
}
func (e *fakeEnv) EvalFlags(string, benchmark.ConfigSnapshot, string) ([]string, error) {
	return nil, errors.New("not used")
}
func (e *fakeEnv) EnsureKLBase(context.Context, benchmark.ModelInfo, benchmark.ConfigSnapshot, int, string, func(string)) (string, error) {
	return "", errors.New("not used")
}
func (e *fakeEnv) RunEval(context.Context, evaluate.Spec) (evaluate.Result, error) {
	return evaluate.Result{}, errors.New("not used")
}
func (e *fakeEnv) MeasuredMemory(string) (benchmark.MemorySnapshot, bool) {
	return benchmark.MemorySnapshot{}, false
}
func (e *fakeEnv) RecentServerLog() []string { return nil }

// speeds is the machine this fake models: a prompt batch of 1024 reads
// prompts fastest, MTP writes faster than nothing, and an n-gram assist
// on top of MTP is faster again — the combination autotune exists to
// find.
func (e *fakeEnv) speeds() (pp, tg float64) {
	e.mu.Lock()
	cfg := e.current
	e.mu.Unlock()

	pp = 800
	switch cfg.UBatchSize {
	case 1024:
		pp = 1400
	case 2048, 4096:
		pp = 1200
	case 256:
		pp = 600
	}
	tg = 40
	if cfg.SpecType == "draft-mtp" {
		tg = 60
		if cfg.DraftMax >= 9 {
			tg = 64 // a longer draft helps a little
		}
	}
	if cfg.SpecAssist != "" {
		tg += 15
	}
	return pp, tg
}

// newFakeRouter answers model loads and chat completions with timings
// taken from the config the last cell applied.
func newFakeRouter(t *testing.T, env *fakeEnv) *llamatest.Router {
	t.Helper()
	r := llamatest.NewRouter(t, func(_ *http.Request, raw []byte) any {
		env.mu.Lock()
		delay := env.delay
		env.mu.Unlock()
		if delay > 0 {
			time.Sleep(delay)
		}
		var body struct {
			MaxTokens int `json:"max_tokens"`
			Messages  []struct {
				Content string `json:"content"`
			} `json:"messages"`
		}
		json.Unmarshal(raw, &body)
		promptTokens := 0
		if len(body.Messages) > 0 {
			promptTokens = len(body.Messages[0].Content) / benchmark.BenchPromptCharsPerToken
		}
		pp, tg := env.speeds()
		reply := llamatest.Content("ok")
		reply["timings"] = map[string]any{
			"prompt_n":             promptTokens,
			"prompt_ms":            float64(promptTokens) / pp * 1000,
			"prompt_per_second":    pp,
			"predicted_n":          body.MaxTokens,
			"predicted_ms":         float64(body.MaxTokens) / tg * 1000,
			"predicted_per_second": tg,
		}
		return reply
	})
	env.url = r.URL
	return r
}

// tuneFixture is a runner with a model, a starting profile and a fake
// machine to measure on.
type tuneFixture struct {
	runner *Runner
	store  *Store
	reg    *models.Registry
	runs   *benchmark.Store
	env    *fakeEnv
	dir    string
}

const tuneModelID = "org--m-GGUF--m-Q4_K_M"

func newFixture(t *testing.T, mtpLayers int) *tuneFixture {
	t.Helper()
	dir := t.TempDir()
	reg := models.NewRegistry(dir, filepath.Join(dir, "models"))
	m := &models.Model{ID: tuneModelID, ModelID: "org/m-GGUF", Filename: "m-Q4_K_M.gguf", Quant: "Q4_K_M",
		NLayers: 36, ContextLength: 131072, SizeBytes: 5 << 30, NextNLayers: mtpLayers}
	if err := reg.Add(m); err != nil {
		t.Fatal(err)
	}
	if _, err := reg.SaveProfile(tuneModelID, "Autoconfig", models.ProfileSourceAutoconfig, "b1"); err != nil {
		t.Fatal(err)
	}

	env := &fakeEnv{saved: benchmark.ConfigSnapshot{GPULayers: 999, ContextSize: 8192, Threads: 8, FlashAttention: true}}
	newFakeRouter(t, env)
	runs := benchmark.NewStore(dir, nil)
	f := &tuneFixture{
		store: NewStore(dir), reg: reg, runs: runs, env: env, dir: dir,
	}
	f.runner = NewRunner(Deps{
		Store: f.store, Runs: runs, Jobs: benchmark.NewJobQueue(runs, env), Registry: reg,
		ActiveBuild: func() string { return "b1" },
		Hardware:    func(models.ModelConfig) (int, int) { return 1, 16 },
		ReleaseGPUs: env.ReleaseGPUs,
	})
	return f
}

// waitForRun waits for a run to reach a terminal status.
func (f *tuneFixture) waitForRun(t *testing.T, id string) *Autotune {
	t.Helper()
	var rec *Autotune
	testutil.Eventually(t, func() bool {
		r, ok := f.store.Get(id)
		if !ok {
			return false
		}
		switch r.Status {
		case StatusDone, StatusFailed, StatusCancelled:
			rec = r
			return true
		}
		return false
	}, "the autotune run did not finish")
	return rec
}

// A whole run on a machine where MTP plus an n-gram assist is fastest:
// four stages, and a profile per goal.
func TestRunnerFindsTheFastestSettings(t *testing.T) {
	f := newFixture(t, 1) // the model has its own MTP draft layers

	rec, err := f.runner.Start(tuneModelID, "Autoconfig", UseCode, DepthThorough)
	if err != nil {
		t.Fatal(err)
	}
	rec = f.waitForRun(t, rec.ID)
	if rec.Status != StatusDone {
		t.Fatalf("status = %s (%s)", rec.Status, rec.Error)
	}
	if len(rec.Stages) != len(StageOrder) {
		t.Fatalf("stages = %v", stageKeys(rec))
	}
	// The stages kept their GPUs; the run gives them back once, at the end.
	testutil.Eventually(t, func() bool {
		f.env.mu.Lock()
		defer f.env.mu.Unlock()
		return len(f.env.gpusReleased) > 0
	}, "the run never gave its GPUs back")
	f.env.mu.Lock()
	if want := []string{benchmark.AutotuneGPUOwner(rec.ID)}; !slices.Equal(f.env.gpusReleased, want) {
		t.Errorf("GPUs released for %v, want %v", f.env.gpusReleased, want)
	}
	f.env.mu.Unlock()
	for _, st := range rec.Stages {
		if st.Status != StatusDone {
			t.Errorf("stage %s = %s", st.Key, st.Status)
		}
	}

	// Generation: MTP with an assist, as the fake machine is built.
	gen := rec.Results[GoalGeneration]
	if !gen.Saved {
		t.Fatalf("generation outcome = %+v", gen)
	}
	if !strings.Contains(gen.Winner.Config.SpecType, "draft-mtp") || gen.Winner.Config.SpecAssist == "" {
		t.Errorf("generation winner = %+v, want MTP with an assist", gen.Winner.Values)
	}
	// Prompt speed: the 1024 prompt batch.
	prompt := rec.Results[GoalPrompt]
	if !prompt.Saved || prompt.Winner.Config.UBatchSize != 1024 {
		t.Errorf("prompt winner = %+v", prompt.Winner.Values)
	}

	// The profiles are saved, with what was measured.
	profiles := f.reg.Profiles(tuneModelID)
	var autotuned []models.ConfigProfile
	for _, p := range profiles {
		if p.Source == models.ProfileSourceAutotune {
			autotuned = append(autotuned, p)
		}
	}
	if len(autotuned) == 0 {
		t.Fatalf("no autotune profile was saved; profiles = %v", profileNames(profiles))
	}
	for _, p := range autotuned {
		if !strings.HasPrefix(p.Name, "Autotune – fastest ") {
			t.Errorf("profile name = %q", p.Name)
		}
		if p.Measured == nil || p.Measured.Workload != string(UseCode) || p.Measured.AutotuneID != rec.ID {
			t.Errorf("profile %q measurements = %+v", p.Name, p.Measured)
		}
		if p.Measured.TGTokPerSec <= p.Measured.BaselineTG && p.Measured.PPTokPerSec <= p.Measured.BaselinePP {
			t.Errorf("profile %q is not faster than the baseline: %+v", p.Name, p.Measured)
		}
		if len(p.Notes) == 0 {
			t.Errorf("profile %q has no explanation", p.Name)
		}
	}

	// The live config is untouched: autotune saves profiles, it does not
	// apply them.
	cfg, _ := f.reg.GetConfig(tuneModelID)
	if cfg.SpecType != "" || cfg.UBatchSize != 0 {
		t.Errorf("the live config was changed: %+v", cfg)
	}
}

// A machine where nothing beats the starting profile saves nothing, and
// says so.
func TestRunnerKeepsQuietWhenNothingIsFaster(t *testing.T) {
	f := newFixture(t, 0) // no MTP: nothing to gain on this fake machine
	f.env.saved.UBatchSize = 1024

	rec, err := f.runner.Start(tuneModelID, "Autoconfig", UseChat, DepthThorough)
	if err != nil {
		t.Fatal(err)
	}
	rec = f.waitForRun(t, rec.ID)
	if rec.Status != StatusDone {
		t.Fatalf("status = %s (%s)", rec.Status, rec.Error)
	}
	for _, g := range Goals {
		out, ok := rec.Results[g]
		if !ok {
			continue
		}
		if !out.Saved && !strings.Contains(out.Message, "already the") {
			t.Errorf("%s: message = %q", g, out.Message)
		}
	}
	// Whatever it decided, it never saved a profile that is not faster.
	for _, p := range f.reg.Profiles(tuneModelID) {
		if p.Source != models.ProfileSourceAutotune || p.Measured == nil {
			continue
		}
		m := p.Measured
		if m.TGTokPerSec <= m.BaselineTG && m.PPTokPerSec <= m.BaselinePP && m.ResponseSec >= m.BaselineResponseSec {
			t.Errorf("profile %q was saved without being faster: %+v", p.Name, m)
		}
	}
}

// A setting this machine cannot run is reported, not silently dropped.
func TestRunnerRecordsSettingsThatCannotRun(t *testing.T) {
	f := newFixture(t, 1)
	f.env.failWhen = func(cfg benchmark.ConfigSnapshot) bool { return cfg.UBatchSize == 4096 }

	rec, err := f.runner.Start(tuneModelID, "Autoconfig", UseChat, DepthThorough)
	if err != nil {
		t.Fatal(err)
	}
	rec = f.waitForRun(t, rec.ID)
	if rec.Status != StatusDone {
		t.Fatalf("status = %s (%s)", rec.Status, rec.Error)
	}
	batch, _ := rec.Stage(StageBatch)
	if len(batch.Failed) == 0 {
		t.Fatal("a setting that could not run was not recorded")
	}
	found := false
	for _, fc := range batch.Failed {
		if strings.Contains(fc.Label, "4096") {
			found = true
			if fc.Error == "" {
				t.Error("the failure has no reason")
			}
		}
	}
	if !found {
		t.Errorf("failed settings = %+v", batch.Failed)
	}
}

// The fastest prompt batch on this fake machine leaves the GPU nearly
// full. It runs every test, but normal use would run out of memory, so
// it must not win, and the review says why.
func TestRunnerRejectsSettingsThatLeaveAGPUNearlyFull(t *testing.T) {
	f := newFixture(t, 1)
	f.env.tightWhen = func(cfg benchmark.ConfigSnapshot) bool { return cfg.UBatchSize == 1024 }

	rec, err := f.runner.Start(tuneModelID, "Autoconfig", UseCode, DepthThorough)
	if err != nil {
		t.Fatal(err)
	}
	rec = f.waitForRun(t, rec.ID)
	if rec.Status != StatusDone {
		t.Fatalf("status = %s (%s)", rec.Status, rec.Error)
	}
	for g, o := range rec.Results {
		if o.Winner.Config.UBatchSize == 1024 {
			t.Errorf("%s winner = %+v, which leaves the GPU nearly full", g, o.Winner.Values)
		}
	}
	batch, _ := rec.Stage(StageBatch)
	found := false
	for _, fc := range batch.Failed {
		if strings.Contains(fc.Label, "1024") {
			found = true
			if !strings.Contains(fc.Error, "MiB free on GPU 0") {
				t.Errorf("reason = %q, want it to say how much was left on which GPU", fc.Error)
			}
		}
	}
	if !found {
		t.Errorf("the setting that left the GPU nearly full is not listed; failed = %+v", batch.Failed)
	}
}

// Start refuses what it cannot measure.
func TestRunnerStartRefusals(t *testing.T) {
	f := newFixture(t, 1)
	if _, err := f.runner.Start(tuneModelID, "No Such Profile", UseChat, DepthThorough); err == nil {
		t.Error("a missing profile was accepted")
	}
	if _, err := f.runner.Start(tuneModelID, "Autoconfig", "nonsense", DepthThorough); err == nil {
		t.Error("an unknown use case was accepted")
	}
	f2 := newFixture(t, 1)
	f2.runner.deps.Busy = func() string { return "A benchmark is running." }
	_, err := f2.runner.Start(tuneModelID, "Autoconfig", UseChat, DepthThorough)
	if err == nil || !strings.Contains(err.Error(), "benchmark") {
		t.Errorf("err = %v, want the busy reason", err)
	}
}

// A run interrupted by a restart resumes without measuring the stages it
// already finished.
func TestRunnerResumesAfterARestart(t *testing.T) {
	f := newFixture(t, 1)
	rec, err := f.runner.Start(tuneModelID, "Autoconfig", UseChat, DepthThorough)
	if err != nil {
		t.Fatal(err)
	}
	rec = f.waitForRun(t, rec.ID)
	if rec.Status != StatusDone {
		t.Fatalf("status = %s (%s)", rec.Status, rec.Error)
	}
	batchJob, _ := rec.Stage(StageBatch)
	cellsBefore := jobCellCount(t, f.runs, batchJob.JobID)

	// Pretend the server stopped during the confirming stage.
	rec.Status = StatusRunning
	confirm, _ := rec.Stage(StageConfirm)
	confirm.Status = StatusRunning
	rec.SetStage(*confirm)
	rec.Results = nil
	if err := f.store.Save(rec); err != nil {
		t.Fatal(err)
	}
	reloaded := NewStore(f.dir)
	again, ok := reloaded.Get(rec.ID)
	if !ok || again.Status != StatusInterrupted {
		t.Fatalf("after a restart: %+v", again)
	}

	f.runner.deps.Store = reloaded
	if _, err := f.runner.Resume(again.ID); err != nil {
		t.Fatal(err)
	}
	f.store = reloaded
	done := f.waitForRun(t, again.ID)
	if done.Status != StatusDone {
		t.Fatalf("resumed status = %s (%s)", done.Status, done.Error)
	}
	if got := jobCellCount(t, f.runs, batchJob.JobID); got != cellsBefore {
		t.Errorf("the first stage was measured again: %d cells, was %d", got, cellsBefore)
	}
	if len(done.Results) == 0 {
		t.Error("the resumed run produced no results")
	}
}

func jobCellCount(t *testing.T, store *benchmark.Store, jobID string) int {
	t.Helper()
	job, err := store.GetJob(jobID)
	if err != nil {
		t.Fatalf("job %s: %v", jobID, err)
	}
	n := 0
	for _, c := range job.Cells {
		n += c.Attempt
	}
	return n
}

func profileNames(ps []models.ConfigProfile) []string {
	var out []string
	for _, p := range ps {
		out = append(out, p.Name)
	}
	return out
}

func TestProfileName(t *testing.T) {
	cases := map[string][]Goal{
		"Autotune – fastest generation":                      {GoalGeneration},
		"Autotune – fastest generation and response":         {GoalGeneration, GoalResponse},
		"Autotune – fastest generation, prompt and response": {GoalGeneration, GoalPrompt, GoalResponse},
	}
	for want, goals := range cases {
		if got := profileName(goals); got != want {
			t.Errorf("profileName(%v) = %q, want %q", goals, got, want)
		}
	}
}

func TestPercentFaster(t *testing.T) {
	if got := percentFaster(40, 60, false); got != "50% faster" {
		t.Errorf("speed 40→60 = %q", got)
	}
	if got := percentFaster(10, 5, true); got != "50% faster" {
		t.Errorf("seconds 10→5 = %q", got)
	}
	if got := percentFaster(60, 40, false); got != "33% slower" {
		t.Errorf("speed 60→40 = %q", got)
	}
}

// Cancelling stops the run and keeps what it had measured, so Resume
// continues rather than starting again.
func TestRunnerCancelKeepsFinishedStages(t *testing.T) {
	f := newFixture(t, 1)
	// Slow enough that the run is still going when the cancel arrives.
	f.env.mu.Lock()
	f.env.delay = 5 * time.Millisecond
	f.env.mu.Unlock()
	rec, err := f.runner.Start(tuneModelID, "Autoconfig", UseChat, DepthThorough)
	if err != nil {
		t.Fatal(err)
	}

	// Cancel as soon as the first stage has a job to cancel.
	testutil.Eventually(t, func() bool {
		cur, _ := f.store.Get(rec.ID)
		st, ok := cur.Stage(StageBatch)
		return ok && st.JobID != ""
	}, "the first stage never had a job")
	if err := f.runner.Cancel(rec.ID); err != nil {
		t.Fatalf("cancel: %v", err)
	}
	f.env.mu.Lock()
	f.env.delay = 0 // let the resumed run finish quickly
	f.env.mu.Unlock()
	done := f.waitForRun(t, rec.ID)
	if done.Status != StatusCancelled {
		t.Fatalf("status = %s (%s)", done.Status, done.Error)
	}
	if f.runner.Active() != "" {
		t.Error("the runner still holds the run slot after cancelling")
	}
	if len(done.Results) != 0 {
		t.Error("a cancelled run produced results")
	}

	// Resume finishes it.
	if _, err := f.runner.Resume(done.ID); err != nil {
		t.Fatalf("resume: %v", err)
	}
	final := f.waitForRun(t, done.ID)
	if final.Status != StatusDone {
		t.Fatalf("resumed status = %s (%s)", final.Status, final.Error)
	}
}

// Cancelling something that is not going says so.
func TestRunnerCancelUnknown(t *testing.T) {
	f := newFixture(t, 1)
	if err := f.runner.Cancel("at-nope"); err == nil {
		t.Error("cancelling a run that is not going was accepted")
	}
}

// startingProfileCannotRun makes the fixture's machine one where the
// starting profile itself fails — it sets no micro-batch, and the
// llama.cpp default does not run there — while every setting autotune
// tries with a micro-batch of its own works.
func startingProfileCannotRun(f *tuneFixture) {
	f.env.failWhen = func(cfg benchmark.ConfigSnapshot) bool { return cfg.UBatchSize == 0 }
}

// A starting profile that cannot run is not a reason to throw away what
// was measured. The run this is from measured for two hours, found its
// fastest settings, and saved nothing, because there was no number for
// the starting profile to compare them with.
func TestRunnerSavesTheWinnerWhenTheStartingProfileCannotRun(t *testing.T) {
	f := newFixture(t, 1)
	startingProfileCannotRun(f)

	rec, err := f.runner.Start(tuneModelID, "Autoconfig", UseChat, DepthThorough)
	if err != nil {
		t.Fatal(err)
	}
	rec = f.waitForRun(t, rec.ID)
	if rec.Status != StatusDone {
		t.Fatalf("status = %s (%s)", rec.Status, rec.Error)
	}

	for _, g := range Goals {
		out, ok := rec.Results[g]
		if !ok {
			t.Fatalf("no result for %s", g)
		}
		if !out.Saved || out.ProfileName == "" {
			t.Errorf("%s: the measured winner was not saved (message: %q)", g, out.Message)
			continue
		}
		if !strings.Contains(out.Message, "could not be measured, so there is no comparison") {
			t.Errorf("%s: message %q does not say why there is no comparison", g, out.Message)
		}
		// No comparison may be claimed: no arrow, no percentage.
		for _, claim := range []string{"→", "faster", "slower"} {
			if strings.Contains(out.Message, claim) {
				t.Errorf("%s: message %q claims a comparison that was never measured", g, out.Message)
			}
		}
		p, err := f.reg.GetProfile(tuneModelID, out.ProfileName)
		if err != nil {
			t.Errorf("%s: profile %q was not written: %v", g, out.ProfileName, err)
			continue
		}
		if p.Config.UBatchSize == 0 {
			t.Errorf("%s: the saved profile has the setting that could not run", g)
		}
		for _, n := range p.Notes {
			if strings.Contains(n.Reason, "→") || strings.Contains(n.Reason, "faster here") || strings.Contains(n.Reason, " 0.0 ") {
				t.Errorf("%s: note %q claims a comparison that was never measured", g, n.Reason)
			}
		}
	}

	// The starting profile is still listed as something that could not
	// be measured.
	confirm, _ := rec.Stage(StageConfirm)
	if len(confirm.Failed) == 0 {
		t.Error("the starting profile's failure is not recorded on the confirming stage")
	}
}

// A run an older version finished without saving anything keeps all its
// measurements. Starting the new version turns them into profiles, with
// nothing measured again.
func TestSaveUnsavedWinnersFinishesAnOlderRun(t *testing.T) {
	f := newFixture(t, 1)
	startingProfileCannotRun(f)

	rec, err := f.runner.Start(tuneModelID, "Autoconfig", UseChat, DepthThorough)
	if err != nil {
		t.Fatal(err)
	}
	rec = f.waitForRun(t, rec.ID)

	// Put the record and the registry back to what the older version
	// left: every goal unsaved with its message, and no profile written.
	for g, out := range rec.Results {
		// Two goals can share one profile, so the second delete finds it
		// already gone; that error is expected.
		_ = f.reg.DeleteProfile(tuneModelID, out.ProfileName)
		out.Saved, out.ProfileName = false, ""
		out.Message = `The "Autoconfig" profile could not be measured, so there is nothing to compare against.`
		rec.Results[g] = out
	}
	if err := f.store.Save(rec); err != nil {
		t.Fatal(err)
	}
	cellsBefore := len(f.runs.List())

	if n := f.runner.SaveUnsavedWinners(); n != 1 {
		t.Fatalf("concluded %d runs again, want 1", n)
	}
	after, _ := f.store.Get(rec.ID)
	for _, g := range Goals {
		out := after.Results[g]
		if !out.Saved || out.ProfileName == "" {
			t.Errorf("%s: still not saved (message: %q)", g, out.Message)
			continue
		}
		if _, err := f.reg.GetProfile(tuneModelID, out.ProfileName); err != nil {
			t.Errorf("%s: profile %q was not written: %v", g, out.ProfileName, err)
		}
	}
	if got := len(f.runs.List()); got != cellsBefore {
		t.Errorf("%d new measurements were taken; concluding again must measure nothing", got-cellsBefore)
	}

	// A second start has nothing left to do.
	if n := f.runner.SaveUnsavedWinners(); n != 0 {
		t.Errorf("concluded %d runs again on the second call, want 0", n)
	}
}

// A run where the starting profile was measured and was already the
// fastest saved nothing on purpose. That is not an unsaved winner.
func TestSaveUnsavedWinnersLeavesADeliberateNoChangeAlone(t *testing.T) {
	score := map[Goal]Score{GoalGeneration: {Value: 40}}
	rec := &Autotune{Status: StatusDone, Results: map[Goal]Outcome{
		GoalGeneration: {Goal: GoalGeneration, Winner: Candidate{Scores: score}, Baseline: Candidate{Scores: score}},
	}}
	if hasUnsavedWinner(rec) {
		t.Error("a run whose starting profile was already the fastest was picked for saving")
	}
}

// A stage's job stopped from outside Autotune — from the Benchmarks page,
// or by the server shutting down for an upgrade — leaves the run stopped
// and resumable, not failed with "context canceled".
func TestRunnerTreatsAJobCancelledElsewhereAsAStop(t *testing.T) {
	f := newFixture(t, 1)
	f.env.mu.Lock()
	f.env.delay = 5 * time.Millisecond
	f.env.mu.Unlock()
	rec, err := f.runner.Start(tuneModelID, "Autoconfig", UseChat, DepthThorough)
	if err != nil {
		t.Fatal(err)
	}
	var jobID string
	testutil.Eventually(t, func() bool {
		cur, _ := f.store.Get(rec.ID)
		if st, ok := cur.Stage(StageBatch); ok {
			jobID = st.JobID
		}
		return jobID != ""
	}, "the first stage never started")
	if err := f.runner.deps.Jobs.Cancel(jobID); err != nil {
		t.Fatalf("cancelling the stage's job: %v", err)
	}
	f.env.mu.Lock()
	f.env.delay = 0
	f.env.mu.Unlock()
	done := f.waitForRun(t, rec.ID)
	if done.Status != StatusCancelled || done.Error != "" {
		t.Fatalf("status = %s, error = %q; want a stop, resumable", done.Status, done.Error)
	}
	if _, err := f.runner.Resume(done.ID); err != nil {
		t.Fatalf("resume: %v", err)
	}
	if final := f.waitForRun(t, done.ID); final.Status != StatusDone {
		t.Fatalf("resumed status = %s (%s)", final.Status, final.Error)
	}
}
