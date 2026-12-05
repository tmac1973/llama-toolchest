package api

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"net"
	"slices"
	"strings"
	"time"

	"github.com/tmac1973/llama-toolchest/internal/benchmark"
	"github.com/tmac1973/llama-toolchest/internal/builder"
	"github.com/tmac1973/llama-toolchest/internal/forks"
	"github.com/tmac1973/llama-toolchest/internal/models"
	"github.com/tmac1973/llama-toolchest/internal/process"
	"github.com/tmac1973/llama-toolchest/internal/radiance"
)

// This file is the part of jobEnv that measures fork and Radiance models:
// benchmark cells that go through the toolchest's own /v1 API instead of
// the llama.cpp router.

// ResolveInstance describes a fork instance or a Radiance model for a
// cell.
func (e *jobEnv) ResolveInstance(t benchmark.Target) (benchmark.InstanceInfo, error) {
	switch t.Kind {
	case benchmark.TargetFork:
		return e.s.forkBenchInfo(t.Instance)
	case benchmark.TargetRadiance:
		return e.s.radianceBenchInfo(t.Instance, t.Model)
	}
	return benchmark.InstanceInfo{}, fmt.Errorf("%s is not a fork or Radiance model", t.ID())
}

// forkBenchInfo describes a fork instance: its model, the build it runs
// and the repo of its tokenizer.
func (s *Server) forkBenchInfo(id string) (benchmark.InstanceInfo, error) {
	if !s.forksEnabled() {
		return benchmark.InstanceInfo{}, errors.New("llama.cpp forks are off; switch them on in Settings")
	}
	inst, err := s.forks.Instance(id)
	if err != nil {
		return benchmark.InstanceInfo{}, fmt.Errorf("fork instance %q does not exist", id)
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
	}
	if b := s.forkRunningBuild(f.ID, inst); b != nil {
		info.Build = builderResolver(s.builder)(b.ID)
	}
	return info, nil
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
		for _, b := range s.builder.List() {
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
		return benchmark.InstanceInfo{}, errors.New("Radiance is switched off; switch it on in Settings")
	}
	inst, err := s.radiance.Instance(id)
	if err != nil {
		return benchmark.InstanceInfo{}, fmt.Errorf("Radiance instance %q does not exist", id)
	}
	entry, ok := radianceEntry(inst, model)
	if !ok {
		return benchmark.InstanceInfo{}, fmt.Errorf("Radiance instance %s does not serve %s", id, model)
	}
	if s.radianceImageModel(inst, model) {
		return benchmark.InstanceInfo{}, fmt.Errorf("%s is an image model; benchmarks measure chat models", model)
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
// its starter's repo, else the repo its download folder is named after
// ("<Owner>--<repo>/...", as huggingface.SafeModelID writes it). Owner
// names hold no "--", so the first one is the separator.
func radianceEntryRepo(e radiance.ModelEntry) string {
	if e.Starter != "" {
		if st, ok := radiance.FindStarter(e.Starter); ok && st.Repo != "" {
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

// radianceImageModel reports whether a running instance says model makes
// images. A stopped instance cannot say, so this is false for it; the
// cell then fails on its first request instead.
func (s *Server) radianceImageModel(inst radiance.Instance, model string) bool {
	if s.radianceStatus(inst.ID).State != process.StateRunning {
		return false
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	for _, m := range s.radianceModels(ctx) {
		if m.Radiance.ID == inst.ID && m.Name == model {
			return m.Remote.Capabilities.Image
		}
	}
	return false
}

// StartInstance starts a stopped instance and waits until it answers.
func (e *jobEnv) StartInstance(ctx context.Context, t benchmark.Target) (bool, error) {
	switch t.Kind {
	case benchmark.TargetFork:
		return e.s.ensureForkStarted(ctx, t.Instance)
	case benchmark.TargetRadiance:
		return e.s.ensureRadianceStarted(ctx, t.Instance)
	}
	return false, fmt.Errorf("%s is not a fork or Radiance model", t.ID())
}

// ensureForkStarted starts a fork instance unless it is starting or
// running, unloading the idle router models on its GPUs first, and waits
// until it passes its health check. A router model in use on those GPUs
// makes the start refuse, with the reason.
func (s *Server) ensureForkStarted(ctx context.Context, id string) (bool, error) {
	started := false
	if !s.forkMgr.IsActive(id) {
		inst, err := s.forks.Instance(id)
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
		return false, errors.New("Radiance is switched off; switch it on in Settings")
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
	if !s.generationOn() || s.gen == nil || s.genQueue == nil || len(gpus) == 0 {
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

// splitJobModels separates a job's registry models from its fork and
// Radiance models.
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

// validateInstanceTargets checks a job's fork and Radiance models: each
// exists, and the job asks nothing of them that only the router can do.
// It runs after resolveSweeps, so the overrides and sweeps are final.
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
			if _, err := s.forks.Instance(t.Instance); err != nil {
				return fmt.Errorf("fork instance %q does not exist", t.Instance)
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
			// A stopped instance cannot say; its cell fails instead.
			if s.radianceImageModel(inst, t.Model) {
				return fmt.Errorf("%s is an image model; benchmarks measure chat models", t.Model)
			}
		}
	}
	const remove = "Remove the fork and Radiance models, or "
	if len(req.Sweeps) > 0 {
		return errors.New("Sweeps need llama.cpp router models only. " + remove + "the sweep.")
	}
	for _, p := range req.Presets {
		if benchmark.GetPreset(p).EffectiveSource() == benchmark.PresetSourceCapability {
			return errors.New("Capability benchmarks need llama.cpp router models only. " + remove + "the capability preset.")
		}
	}
	if names := req.Overrides.ServerSettingLabels(); len(names) > 0 {
		return fmt.Errorf("Fork and Radiance models take sampling settings only. Remove %s, or the fork and Radiance models.", strings.Join(names, ", "))
	}
	for _, names := range req.Starts {
		if slices.ContainsFunc(names, func(n string) bool { return n != "" }) {
			return errors.New("Saved profiles need llama.cpp router models only. " + remove + "the saved profiles.")
		}
	}
	return nil
}

// instanceCellLabels names a fork or Radiance cell before it has a run:
// its model (as the run will) and its engine. Unknown instances keep
// their target ID, so a cell whose instance was deleted still reads.
func (s *Server) instanceCellLabels(t benchmark.Target) (model, engine string) {
	switch t.Kind {
	case benchmark.TargetFork:
		engine = "fork · " + t.Instance
		model = t.Instance
		if s.forks == nil {
			return model, engine
		}
		if inst, err := s.forks.Instance(t.Instance); err == nil {
			if f, ok := findFork(inst.ForkID); ok {
				name, _ := s.forkInstanceModel(f, inst)
				return name + " · " + inst.ID, f.Name + " · " + inst.ID
			}
		}
		return model, engine
	case benchmark.TargetRadiance:
		return t.Model + " · " + t.Instance, "Radiance · " + t.Instance
	}
	return t.ID(), "llama.cpp"
}

// jobFormTarget is a fork instance or a Radiance model in the job form.
type jobFormTarget struct {
	ID    string // the job model ID: fork:<instance> or radiance:<instance>/<model>
	Label string // "<model> · <instance>"
	// Engine is "fork" or "radiance", the form's data-engine.
	Engine string
	// Running is false when the job will start the instance itself.
	Running bool
}

// jobFormInstanceTargets lists the fork instances and Radiance chat
// models the job form offers, in instance order. Radiance image models
// are left out when the running instance says which they are.
func (s *Server) jobFormInstanceTargets(ctx context.Context) (forkTargets, radianceTargets []jobFormTarget) {
	if s.forksEnabled() {
		for _, inst := range s.forks.Instances() {
			model, _ := s.instanceCellLabels(benchmark.Target{Kind: benchmark.TargetFork, Instance: inst.ID})
			forkTargets = append(forkTargets, jobFormTarget{
				ID: benchmark.ForkTargetID(inst.ID), Label: model, Engine: string(benchmark.TargetFork),
				Running: s.forkMgr.IsRunning(inst.ID),
			})
		}
	}
	if s.radianceEnabled() {
		image := map[string]bool{}
		ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
		defer cancel()
		for _, m := range s.radianceModels(ctx) {
			if m.Remote.Capabilities.Image {
				image[m.Radiance.ID+"/"+m.Name] = true
			}
		}
		for _, inst := range s.radiance.Instances() {
			running := s.radianceStatus(inst.ID).State == process.StateRunning
			for _, e := range inst.Models {
				if image[inst.ID+"/"+e.Name] {
					continue
				}
				radianceTargets = append(radianceTargets, jobFormTarget{
					ID: benchmark.RadianceTargetID(inst.ID, e.Name), Label: e.Name + " · " + inst.ID,
					Engine: string(benchmark.TargetRadiance), Running: running,
				})
			}
		}
	}
	return forkTargets, radianceTargets
}
