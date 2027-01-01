package api

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"net"
	"path"
	"slices"
	"strings"

	"github.com/tmac1973/llama-toolchest/internal/basalt"
	"github.com/tmac1973/llama-toolchest/internal/benchmark"
	"github.com/tmac1973/llama-toolchest/internal/builder"
	"github.com/tmac1973/llama-toolchest/internal/endpoints"
	"github.com/tmac1973/llama-toolchest/internal/forks"
	"github.com/tmac1973/llama-toolchest/internal/models"
	"github.com/tmac1973/llama-toolchest/internal/process"
	"github.com/tmac1973/llama-toolchest/internal/radiance"
	"github.com/tmac1973/llama-toolchest/internal/strata"
)

// This file is the part of jobEnv that measures fork, Radiance, Basalt and
// Strata models: benchmark cells that go through the toolchest's own /v1
// API instead of the llama.cpp router.

// ResolveInstance describes a fork instance, or a Radiance, Basalt or
// Strata model, for a cell.
func (e *jobEnv) ResolveInstance(t benchmark.Target) (benchmark.InstanceInfo, error) {
	switch t.Kind {
	case benchmark.TargetFork:
		return e.s.forkBenchInfo(t.Instance)
	case benchmark.TargetRadiance:
		return e.s.radianceBenchInfo(t.Instance, t.Model)
	case benchmark.TargetBasalt:
		return e.s.basaltBenchInfo(t.Instance, t.Model)
	case benchmark.TargetStrata:
		return e.s.strataBenchInfo(t.Instance, t.Model)
	}
	return benchmark.InstanceInfo{}, notInstanceModel(t)
}

func notInstanceModel(t benchmark.Target) error {
	return fmt.Errorf("%s is not a fork, Radiance, Basalt or Strata model", t.ID())
}

// forkBenchInfo describes a fork instance: its model, the build it runs
// and the repo of its tokenizer.
func (s *Server) forkBenchInfo(id string) (benchmark.InstanceInfo, error) {
	if !s.forksEnabled() {
		return benchmark.InstanceInfo{}, errors.New("llama.cpp forks are off; switch them on in Settings")
	}
	inst, err := s.onForkInstance(id)
	if err != nil {
		return benchmark.InstanceInfo{}, err
	}
	f, ok := findFork(inst.ForkID)
	if !ok {
		return benchmark.InstanceInfo{}, fmt.Errorf("instance %s uses fork %q, which this toolchest does not know", id, inst.ForkID)
	}
	modelName, repo := s.forkInstanceModel(f, inst)
	info := benchmark.InstanceInfo{
		Engine: benchmark.EngineSnapshot{
			Kind: string(benchmark.TargetFork), Instance: inst.ID, Name: f.Name,
			Model: inst.ID, ForkID: f.ID, GPUs: inst.GPUs(),
		},
		DisplayName: modelName + " · " + inst.ID,
		HFRepoID:    repo,
		ServedName:  inst.ID,
		Speech:      s.forkModelSpeaksOnly(inst.ModelID),
	}
	if b := s.forkRunningBuild(f.ID, inst); b != nil {
		info.Build = builderResolver(s.builder)(b.ID)
	}
	return info, nil
}

// forkModelSpeaksOnly reports whether the instance's router model only
// speaks. A curated set is not a registry model, so it stays false.
// A missing model or config stays false too: the cell then uses chat,
// which is what it did before speech models could be named here.
func (s *Server) forkModelSpeaksOnly(modelID string) bool {
	if modelID == "" || s.registry == nil {
		return false
	}
	m, err := s.registry.Get(modelID)
	if err != nil || m == nil {
		return false
	}
	cfg, err := s.registry.GetConfig(m.ID)
	if err != nil {
		return false
	}
	return m.Speaks(cfg) && !m.CanChat(cfg)
}

// forkInstanceModel is the display name and Hugging Face repo of what a
// fork instance runs: its curated set, or the router model it was given.
func (s *Server) forkInstanceModel(f forks.Fork, inst forks.Instance) (name, repo string) {
	if inst.ModelID != "" {
		name = models.ShortModelName(inst.ModelID)
		if m, err := s.registry.Get(inst.ModelID); err == nil && m != nil {
			repo = m.ModelID
		}
		return name, repo
	}
	if spec, ok := f.Set(inst.SetID); ok {
		return spec.Name, spec.Repo
	}
	return inst.SetID, ""
}

// forkRunningBuild is the build a fork instance runs: the one whose
// binary its running process started from, so a run on an instance
// started before a newer build finished names the binary that answered.
// A stopped instance, or a binary no build owns, falls back to the build
// a start would pick.
func (s *Server) forkRunningBuild(forkID string, inst forks.Instance) *builder.BuildResult {
	if bin := s.forkMgr.BinaryPath(inst.ID); bin != "" {
		// ListProject, not List: List holds llama.cpp's own builds only.
		for _, b := range s.builder.ListProject(forkID) {
			if b.BinaryPath == bin {
				return &b
			}
		}
	}
	return s.resolveForkBuild(forkID, inst.BuildID)
}

// radianceBenchInfo describes one model of a Radiance instance.
func (s *Server) radianceBenchInfo(id, model string) (benchmark.InstanceInfo, error) {
	if !s.radianceEnabled() {
		return benchmark.InstanceInfo{}, errors.New(radianceOff)
	}
	inst, err := s.radiance.Instance(id)
	if err != nil {
		return benchmark.InstanceInfo{}, fmt.Errorf("Radiance instance %q does not exist", id)
	}
	entry, ok := radianceEntry(inst, model)
	if !ok {
		return benchmark.InstanceInfo{}, fmt.Errorf("Radiance instance %s does not serve %s", id, model)
	}
	return benchmark.InstanceInfo{
		Engine: benchmark.EngineSnapshot{
			Kind: string(benchmark.TargetRadiance), Instance: inst.ID, Name: "Radiance",
			Model: model, Image: inst.Image, GPUs: inst.GPUs,
		},
		DisplayName: model + " · " + inst.ID,
		HFRepoID:    radianceEntryRepo(entry),
		ServedName:  model,
	}, nil
}

// radianceEntry is the instance's model entry named model.
func radianceEntry(inst radiance.Instance, model string) (radiance.ModelEntry, bool) {
	for _, e := range inst.Models {
		if e.Name == model {
			return e, true
		}
	}
	return radiance.ModelEntry{}, false
}

// radianceEntryRepo is the Hugging Face repo of a Radiance model entry:
// its curated model's repo, else the repo its download folder is named after
// ("<Owner>--<repo>/...", as models.SafeModelID writes it). Owner
// names hold no "--", so the first one is the separator.
func radianceEntryRepo(e radiance.ModelEntry) string {
	if e.Curated != "" {
		if st, ok := radiance.FindCurated(e.Curated); ok && st.Repo != "" {
			return st.Repo
		}
	}
	folder, _, _ := strings.Cut(e.File, "/")
	owner, repo, ok := strings.Cut(folder, "--")
	if !ok || owner == "" || repo == "" {
		return ""
	}
	return owner + "/" + repo
}

// basaltBenchInfo describes one model of a Basalt instance.
func (s *Server) basaltBenchInfo(id, model string) (benchmark.InstanceInfo, error) {
	inst, entry, err := s.basaltBenchEntry(id, model)
	if err != nil {
		return benchmark.InstanceInfo{}, err
	}
	info := benchmark.InstanceInfo{
		Engine: benchmark.EngineSnapshot{
			Kind: string(benchmark.TargetBasalt), Instance: inst.ID, Name: "Basalt",
			Model: model, Image: inst.Image, GPUs: []int{inst.GPU},
			ContextSize: entry.MaxContext, KVCache: entry.KV,
		},
		DisplayName: model + " · " + inst.ID,
		ServedName:  model,
	}
	if t, ok := basaltTargetOf(entry.File); ok {
		info.HFRepoID = t.Repo
	}
	return info, nil
}

// basaltBenchEntry finds a Basalt model that a benchmark names, or says
// what is missing.
func (s *Server) basaltBenchEntry(id, model string) (basalt.Instance, basalt.ModelEntry, error) {
	if !s.basaltEnabled() {
		return basalt.Instance{}, basalt.ModelEntry{}, fmt.Errorf("Basalt instance %q does not exist: Basalt is switched off", id)
	}
	inst, err := s.basalt.Instance(id)
	if err != nil {
		return inst, basalt.ModelEntry{}, fmt.Errorf("Basalt instance %q does not exist", id)
	}
	i := slices.IndexFunc(inst.Models, func(m basalt.ModelEntry) bool { return m.Name == model })
	if i < 0 {
		return inst, basalt.ModelEntry{}, fmt.Errorf("Basalt instance %q does not serve %q", id, model)
	}
	return inst, inst.Models[i], nil
}

// strataBenchInfo describes the model of a Strata instance. Its context is
// what the running server says: Strata chooses one when the settings have
// none.
func (s *Server) strataBenchInfo(id, model string) (benchmark.InstanceInfo, error) {
	inst, err := s.strataBenchInstance(id, model)
	if err != nil {
		return benchmark.InstanceInfo{}, err
	}
	m := inst.Model
	var listed map[string]endpoints.RemoteModel
	if s.strataEngine.status(id).State == process.StateRunning {
		listed, _ = s.strataEngine.listed(context.Background(), inst)
	}
	info := benchmark.InstanceInfo{
		Engine: benchmark.EngineSnapshot{
			Kind: string(benchmark.TargetStrata), Instance: inst.ID, Name: "Strata",
			Model: m.Name, Image: inst.Image, GPUs: inst.GPUs,
			ContextSize: strataContextSize(inst, listed), KVCache: m.KV,
		},
		Quant:       strataQuant(m),
		DisplayName: m.Name + " · " + inst.ID,
		HFRepoID:    strataModelRepo(m),
		ServedName:  m.Name,
	}
	if on, known := s.strataDraft(inst); known {
		info.Engine.DraftModel = "off"
		if on {
			info.Engine.DraftModel = "on"
		}
	}
	return info, nil
}

// strataBenchInstance finds the Strata instance that a benchmark names, or
// says what is missing.
func (s *Server) strataBenchInstance(id, model string) (strata.Instance, error) {
	if !s.strataOn() {
		return strata.Instance{}, fmt.Errorf("Strata instance %q does not exist: Strata is switched off", id)
	}
	inst, err := s.strata.Instance(id)
	if err != nil {
		return inst, fmt.Errorf("Strata instance %q does not exist", id)
	}
	if inst.Model.Name != model {
		return inst, fmt.Errorf("Strata instance %q does not serve %q", id, model)
	}
	return inst, nil
}

// strataQuant names the quantization of a model. A GGUF file has the name that
// the registry gives it, so a run on llama.cpp with the same file has the same
// one. The other files have Strata's name for the build.
func strataQuant(m strata.Model) string {
	if len(m.Files) > 0 && strings.EqualFold(path.Ext(m.Files[0].Path), ".gguf") {
		if quant := models.ParseQuant(m.Files[0].Path); quant != "unknown" {
			return quant
		}
	}
	if m.Custom {
		return "custom (as " + m.Build + ")"
	}
	return m.Build
}

// strataModelRepo is the Hugging Face repo of a model, from the folder that
// its file was downloaded to; "" for a file from elsewhere.
func strataModelRepo(m strata.Model) string {
	if len(m.Files) == 0 {
		return ""
	}
	folder, _, below := strings.Cut(strings.TrimPrefix(m.Files[0].Path, models.StrataModelsDirName+"/"), "/")
	owner, name, ok := strings.Cut(folder, "--")
	if !below || !ok || owner == "" || name == "" {
		return ""
	}
	return owner + "/" + name
}

// StartInstance starts a stopped instance and waits until it answers.
func (e *jobEnv) StartInstance(ctx context.Context, t benchmark.Target) (bool, error) {
	switch t.Kind {
	case benchmark.TargetFork:
		return e.s.ensureForkStarted(ctx, t.Instance)
	case benchmark.TargetRadiance:
		return e.s.ensureRadianceStarted(ctx, t.Instance)
	case benchmark.TargetBasalt:
		return e.s.basaltEngine.ensureStarted(ctx, t.Instance)
	case benchmark.TargetStrata:
		return e.s.strataEngine.ensureStarted(ctx, t.Instance)
	}
	return false, notInstanceModel(t)
}

// ensureForkStarted starts a fork instance unless it is starting or
// running, unloading the idle router models on its GPUs first, and waits
// until it passes its health check. A router model in use on those GPUs
// makes the start refuse, with the reason.
func (s *Server) ensureForkStarted(ctx context.Context, id string) (bool, error) {
	started := false
	if !s.forkMgr.IsActive(id) {
		inst, err := s.onForkInstance(id)
		if err != nil {
			return false, err
		}
		if err := s.unloadIdleRouterLLMsOn(ctx, inst.GPUs(), "fork instance "+id); err != nil {
			return false, err
		}
		if _, err := s.startForkInstance(id); err != nil {
			return false, err
		}
		started = true
	}
	if err := s.forkMgr.WaitRunning(ctx, id); err != nil {
		return started, err
	}
	if !s.forkMgr.IsRunning(id) {
		st := s.forkMgr.Status(id)
		return started, fmt.Errorf("fork instance %s did not start: %s", id, cmp.Or(st.Error, st.State))
	}
	return started, nil
}

// ensureRadianceStarted starts a Radiance instance unless it is starting
// or running (the start unloads idle router models on its GPUs), and
// waits until its /v1/models answers. A cold model is loaded by the
// benchmark's warmup request.
func (s *Server) ensureRadianceStarted(ctx context.Context, id string) (bool, error) {
	if !s.radianceEnabled() {
		return false, errors.New(radianceOff)
	}
	started := false
	if !s.radianceActive(id) {
		if err := s.startRadianceInstance(ctx, id); err != nil {
			// The container may have been created before the failure.
			return s.radianceActive(id), err
		}
		started = true
	}
	return started, s.radianceMgr.WaitRunning(ctx, id)
}

// ensureStarted starts a Basalt or Strata instance unless it is starting or
// running (the start unloads idle router models on its GPUs), and waits
// until its server answers. Strata has its model loaded then. For Basalt,
// the benchmark's warmup request loads the model, also when the instance has
// another one loaded.
func (e *managedEngine[I]) ensureStarted(ctx context.Context, id string) (started bool, err error) {
	if !e.enabled() {
		return false, errors.New(e.kind.off())
	}
	if !e.active(id) {
		if err := e.start(ctx, id); err != nil {
			return false, err
		}
		started = true
	}
	return started, e.waitRunning(ctx, id)
}

// StopInstance stops an instance a job started.
func (e *jobEnv) StopInstance(_ context.Context, t benchmark.Target) error {
	switch t.Kind {
	case benchmark.TargetFork:
		return e.s.forkMgr.Stop(t.Instance)
	case benchmark.TargetRadiance:
		if e.s.radianceMgr == nil {
			return nil
		}
		return e.s.radianceMgr.Stop(t.Instance)
	case benchmark.TargetBasalt:
		if e.s.basaltMgr == nil {
			return nil
		}
		return e.s.basaltMgr.Stop(t.Instance)
	case benchmark.TargetStrata:
		return e.s.strataEngine.stop(t.Instance)
	}
	return nil
}

// ClaimInstanceGPUs holds an instance's GPUs from image and music jobs
// while a cell measures it. The instance holds them whole already, so
// there is no fit check; makeRoom has nothing to stop either, because
// nothing but the instance can be on them.
func (e *jobEnv) ClaimInstanceGPUs(ctx context.Context, gpus []int, who, owner string, _ bool) (func(), error) {
	return e.holdGPUs(ctx, gpus, who, owner)
}

// holdGPUs holds gpus from image and music jobs for a cell, and keeps
// them for owner until ReleaseGPUs. A no-op with generation off.
func (e *jobEnv) holdGPUs(ctx context.Context, gpus []int, who, owner string) (func(), error) {
	s := e.s
	if !s.genEnabled() || s.genQueue == nil || len(gpus) == 0 {
		return func() {}, nil
	}
	if who == "" {
		who = "a benchmark"
	}
	release, err := s.genQueue.Hold(ctx, gpus, who)
	if err != nil {
		return nil, err
	}
	e.keepGPUs(owner, gpus, who)
	return release, nil
}

// ProxyURL is the toolchest's own address, on loopback when it listens
// on every interface.
func (e *jobEnv) ProxyURL() string { return e.s.selfBaseURL() }

// ProxyAPIKey is the key the /v1 API requires.
func (e *jobEnv) ProxyAPIKey() string { return e.s.apiKey() }

// InstanceLog is the instance's recent log.
func (e *jobEnv) InstanceLog(t benchmark.Target) []string {
	switch t.Kind {
	case benchmark.TargetFork:
		return e.s.forkMgr.RecentLogs(t.Instance)
	case benchmark.TargetRadiance:
		if e.s.radianceMgr != nil {
			return e.s.radianceMgr.RecentLogs(t.Instance)
		}
	case benchmark.TargetBasalt:
		if e.s.basaltMgr != nil {
			return e.s.basaltMgr.RecentLogs(t.Instance)
		}
	case benchmark.TargetStrata:
		return e.s.strataEngine.procs.RecentLogs(t.Instance)
	}
	return nil
}

// selfBaseURL is the URL the toolchest reaches its own HTTP server at.
func (s *Server) selfBaseURL() string {
	return selfURLFor(s.cfgCopy().ListenAddr)
}

// selfURLFor turns a listen address into a URL to call it at: an empty
// or unspecified host becomes 127.0.0.1.
func selfURLFor(listen string) string {
	if listen == "" {
		listen = ":3000"
	}
	host, port, err := net.SplitHostPort(listen)
	if err != nil {
		return "http://" + listen
	}
	if host == "" || host == "0.0.0.0" || host == "::" {
		host = "127.0.0.1"
	}
	return "http://" + net.JoinHostPort(host, port)
}

// splitJobModels separates a job's registry models from its fork,
// Radiance, Basalt and Strata models.
func splitJobModels(ids []string) (router, instance []string) {
	for _, id := range ids {
		if benchmark.IsInstanceID(id) {
			instance = append(instance, id)
		} else {
			router = append(router, id)
		}
	}
	return router, instance
}

// validateInstanceTargets checks a job's fork, Radiance, Basalt and Strata
// models: each exists, and the job asks nothing of them that only the
// router can do. It runs after resolveSweeps, so the overrides and sweeps are final.
func (s *Server) validateInstanceTargets(req jobCreateRequest) error {
	_, instanceIDs := splitJobModels(req.ModelIDs)
	if len(instanceIDs) == 0 {
		return nil
	}
	for _, id := range instanceIDs {
		t := benchmark.ParseTarget(id)
		switch t.Kind {
		case benchmark.TargetFork:
			if !s.forksEnabled() {
				return fmt.Errorf("fork instance %q does not exist: llama.cpp forks are off", t.Instance)
			}
			if _, err := s.onForkInstance(t.Instance); err != nil {
				return err
			}
		case benchmark.TargetRadiance:
			if !s.radianceEnabled() {
				return fmt.Errorf("Radiance instance %q does not exist: Radiance is switched off", t.Instance)
			}
			inst, err := s.radiance.Instance(t.Instance)
			if err != nil {
				return fmt.Errorf("Radiance instance %q does not exist", t.Instance)
			}
			if _, ok := radianceEntry(inst, t.Model); !ok {
				return fmt.Errorf("Radiance instance %q does not serve %q", t.Instance, t.Model)
			}
		case benchmark.TargetBasalt:
			if _, _, err := s.basaltBenchEntry(t.Instance, t.Model); err != nil {
				return err
			}
		case benchmark.TargetStrata:
			if _, err := s.strataBenchInstance(t.Instance, t.Model); err != nil {
				return err
			}
		}
	}
	// Lowercase and without a final period, like the other job checks;
	// the form shows the text as it is.
	const remove = "; remove the fork, Radiance, Basalt and Strata models, or "
	if len(req.Sweeps) > 0 {
		return errors.New("sweeps need llama.cpp router models only" + remove + "the sweep")
	}
	for _, p := range req.Presets {
		preset := benchmark.GetPreset(p)
		if preset.EffectiveSource() == benchmark.PresetSourceCapability {
			return errors.New("capability benchmarks need llama.cpp router models only" + remove + "the capability preset")
		}
		// The recall and edit workloads turn the model's thinking off the
		// way its chat template says, which only a registry model has.
		if preset.PromptStyle != benchmark.PromptStyleAnalyze {
			return fmt.Errorf("%s needs llama.cpp router models only, because it turns thinking off through the model's chat template%sthe preset", preset.Name, remove)
		}
	}
	if names := req.Overrides.ServerSettingLabels(); len(names) > 0 {
		return fmt.Errorf("fork, Radiance, Basalt and Strata models take sampling settings only; remove %s, or the fork, Radiance, Basalt and Strata models", strings.Join(names, ", "))
	}
	for _, names := range req.Starts {
		if slices.ContainsFunc(names, func(n string) bool { return n != "" }) {
			return errors.New("saved profiles need llama.cpp router models only" + remove + "the saved profiles")
		}
	}
	return nil
}

// instanceCellLabels names a fork, Radiance, Basalt or Strata cell before it has a
// run: its model (as the run will) and its engine. Unknown instances keep
// their target ID, so a cell whose instance was deleted still reads.
func (s *Server) instanceCellLabels(t benchmark.Target) (model, engine string) {
	switch t.Kind {
	case benchmark.TargetFork:
		engine = "fork · " + t.Instance
		model = t.Instance
		if inst, f, ok := s.instanceFork(t.Instance); ok {
			name, _ := s.forkInstanceModel(f, inst)
			return name + " · " + inst.ID, f.Name + " · " + inst.ID
		}
		return model, engine
	case benchmark.TargetRadiance:
		return t.Model + " · " + t.Instance, "Radiance · " + t.Instance
	case benchmark.TargetBasalt:
		return t.Model + " · " + t.Instance, "Basalt · " + t.Instance
	case benchmark.TargetStrata:
		return t.Model + " · " + t.Instance, "Strata · " + t.Instance
	}
	return t.ID(), "llama.cpp"
}

// jobFormTarget is a fork instance, or a Radiance, Basalt or Strata model,
// in the job form.
type jobFormTarget struct {
	ID    string // the job model ID, such as fork:<instance> or strata:<instance>/<model>
	Label string // "<model> · <instance>"
	// Engine is "fork", "radiance", "basalt" or "strata", the form's
	// data-engine.
	Engine string
	// Running is false when the job will start the instance itself.
	Running bool
}

// jobFormGroup is the models of one engine in the benchmark forms.
type jobFormGroup struct {
	Title  string
	Models []jobFormTarget
}

// jobFormInstanceGroups lists what the benchmark forms offer next to the
// llama.cpp models: the fork instances, then the Radiance, the Basalt and
// the Strata models, in instance order. An engine with none is left out. So
// is a Radiance model that Radiance says does not chat (an embedding or an
// image model), because every preset sends chat requests. Radiance says it
// when it has loaded the model once; before that the model is listed, and its
// cell fails on the first request, with Radiance's reason.
func (s *Server) jobFormInstanceGroups() []jobFormGroup {
	forkGroup := jobFormGroup{Title: "Fork instances"}
	radianceGroup := jobFormGroup{Title: "Radiance models"}
	basaltGroup := jobFormGroup{Title: "Basalt models"}
	strataGroup := jobFormGroup{Title: "Strata models"}
	if s.forksEnabled() {
		for _, inst := range s.forkInstances() {
			forkGroup.add(s, benchmark.Target{Kind: benchmark.TargetFork, Instance: inst.ID}, s.forkMgr.IsRunning(inst.ID))
		}
	}
	if s.radianceEnabled() {
		for _, inst := range s.radiance.Instances() {
			running := s.radianceStatus(inst.ID).State == process.StateRunning
			for _, e := range inst.Models {
				if !s.upstreamChats(radianceKey(inst.ID), e.Name) {
					continue
				}
				radianceGroup.add(s, benchmark.Target{Kind: benchmark.TargetRadiance, Instance: inst.ID, Model: e.Name}, running)
			}
		}
	}
	if s.basaltEnabled() {
		for _, inst := range s.basalt.Instances() {
			running := s.basaltStatus(inst.ID).State == process.StateRunning
			for _, e := range inst.Models {
				basaltGroup.add(s, benchmark.Target{Kind: benchmark.TargetBasalt, Instance: inst.ID, Model: e.Name}, running)
			}
		}
	}
	if s.strataOn() {
		for _, inst := range s.strata.Instances() {
			running := s.strataEngine.status(inst.ID).State == process.StateRunning
			strataGroup.add(s, benchmark.Target{Kind: benchmark.TargetStrata, Instance: inst.ID, Model: inst.Model.Name}, running)
		}
	}
	return slices.DeleteFunc([]jobFormGroup{forkGroup, radianceGroup, basaltGroup, strataGroup}, func(g jobFormGroup) bool {
		return len(g.Models) == 0
	})
}

func (g *jobFormGroup) add(s *Server, t benchmark.Target, running bool) {
	label, _ := s.instanceCellLabels(t)
	g.Models = append(g.Models, jobFormTarget{ID: t.ID(), Label: label, Engine: string(t.Kind), Running: running})
}
