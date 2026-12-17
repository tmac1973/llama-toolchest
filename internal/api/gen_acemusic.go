package api

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"time"

	"github.com/tmac1973/llama-toolchest/internal/containerrun"
	"github.com/tmac1973/llama-toolchest/internal/generation"
	"github.com/tmac1973/llama-toolchest/internal/monitor"
	"github.com/tmac1973/llama-toolchest/internal/process"
	"github.com/tmac1973/llama-toolchest/internal/radiance"
)

// aceMusicEngineNeeded is the refusal when no engine socket answers.
const aceMusicEngineNeeded = "ACE Music instances run in a container, and no container engine answered. On a host install, start Docker or Podman. On a container install, run setup.sh again and allow llama-toolchest to start containers (--radiance-socket)."

// genBaseURL is where toolchest reaches an instance's server. An ACE
// Music instance in a container install is reached by its container's
// name on the shared network; everything else on its port of 127.0.0.1.
func (s *Server) genBaseURL(inst generation.Instance) string {
	if inst.Image != "" {
		return generation.AceMusicBaseURL(inst, s.inContainer())
	}
	return inst.BaseURL()
}

// launchAceMusic starts an ACE Music instance's container: the image is
// pulled the first time, which the instance's log shows.
func (s *Server) launchAceMusic(inst generation.Instance, set generation.ModelSet) error {
	if s.engine == nil {
		return conflictf("%s", aceMusicEngineNeeded)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	p, err := s.radiancePlacement(ctx)
	if err != nil {
		return err
	}
	place := generation.AceMusicPlace{Access: p.GPUAccess}
	if p.Mode == radiance.PlaceContainer {
		if err := s.radianceMgr.PrepareNetwork(ctx, p.SelfName); err != nil {
			return err
		}
		place.Network = p.Network
	}
	modelDir := generation.AceMusicModelDir(set)
	if modelDir == "" {
		return fmt.Errorf("the files of %s are not all in one folder, so ACE Music cannot load them; delete the set and download it again", set.Name)
	}
	dataDir := generation.AceMusicDataDir(s.cfgCopy().DataDir, inst.ID)
	if err := os.MkdirAll(dataDir, 0o755); err != nil {
		return err
	}
	if place.Models, err = p.MountAt(modelDir, "/models", true); err != nil {
		return err
	}
	if place.Data, err = p.MountAt(dataDir, "/data", false); err != nil {
		return err
	}
	gpu, ok := s.gpuInfo(inst.GPU)
	if !ok {
		return fmt.Errorf("GPU %d not found", inst.GPU)
	}
	spec, err := generation.AceMusicSpec(inst, place, gpu)
	if err != nil {
		return err
	}
	base := generation.AceMusicBaseURL(inst, p.Mode == radiance.PlaceContainer)
	cfg := containerrun.Config{
		Spec:          spec,
		HealthURL:     base + "/api/info",
		HealthReady:   generation.AceMusicReady,
		HealthTimeout: generation.AceMusicHealthTimeout,
		StopTimeout:   generation.AceMusicStopTimeout,
	}
	cfg.OnReady, cfg.OnExit = s.genNotesHooks(inst, set.Kind, imageShortName(spec.Image))
	eng := s.engine
	return process.StartWith(s.genMgr.Instances, inst.ID, func() process.Starter[containerrun.Config] {
		return containerrun.New("ACE Music", eng, s.genMgr.History())
	}, cfg)
}

// gpuInfo is the latest reading of one GPU.
func (s *Server) gpuInfo(index int) (monitor.GPUInfo, bool) {
	for _, g := range s.monitor.Current().GPU {
		if g.Index == index {
			return g, true
		}
	}
	return monitor.GPUInfo{}, false
}

// removeAceMusicLeftovers removes the ACE Music containers an earlier
// run of toolchest left, for example after a crash: none of this run's
// instances has started yet, so every one is a leftover.
func (s *Server) removeAceMusicLeftovers() {
	if s.engine == nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	list, err := s.engine.List(ctx, generation.LabelGenInstance)
	if err != nil {
		slog.Warn("list leftover ACE Music containers", "error", err)
		return
	}
	for _, c := range list {
		if err := s.engine.Remove(ctx, c.ID, true); err != nil && !errors.Is(err, context.Canceled) {
			slog.Warn("remove a leftover ACE Music container", "name", c.Name, "error", err)
			continue
		}
		slog.Info("removed a leftover ACE Music container", "name", c.Name)
	}
}
