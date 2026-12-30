package api

import (
	"context"
	"fmt"
	"log/slog"
	"net"

	"github.com/tmac1973/llama-toolchest/internal/containerapi"
	"github.com/tmac1973/llama-toolchest/internal/containerrun"
	"github.com/tmac1973/llama-toolchest/internal/managed"
	"github.com/tmac1973/llama-toolchest/internal/monitor"
	"github.com/tmac1973/llama-toolchest/internal/radiance"
	"github.com/tmac1973/llama-toolchest/internal/strata"
)

// Strata instances (#1046): Strata servers that toolchest runs in their own
// containers without internet access, each with one model on one whole GPU.
// The package internal/strata has the data, the work on the model files and
// the container. The code that the managed engines share
// (managed_engine.go) starts and stops the instances. This file tells it
// what is Strata's own, strata_save.go adds and edits them, and strata_ui.go
// is their page.

// strataKind is what the shared code needs to know of Strata.
func (s *Server) strataKind() managedKind[strata.Instance] {
	return managedKind[strata.Instance]{
		managedInfo: strataInfo,
		Store:       func() *strata.Store { return s.strata },
		View: func(inst strata.Instance) managedView {
			return managedView{ID: inst.ID, GPUs: inst.GPUs, Image: inst.Image, PrevImage: inst.PrevImage,
				APIKey: inst.APIKey, Port: inst.Port, AutoStart: inst.AutoStart, IdleStopMin: inst.IdleStopMin,
				Locked: inst.Locked, Models: inst.ModelNames()}
		},
		Set: func(inst *strata.Instance, v managedView) {
			inst.ID, inst.Image, inst.PrevImage = v.ID, v.Image, v.PrevImage
			inst.APIKey, inst.Port, inst.Locked = v.APIKey, v.Port, v.Locked
		},
		Validate: strata.ValidateAsked,
		Served: func(inst strata.Instance) []managedServed {
			tested, _ := strata.CuratedFor(inst.Model.Family, inst.Model.Build, inst.Model.Files)
			return []managedServed{{Name: inst.Model.Name, Context: inst.Model.Context,
				Image: inst.Model.ReadsImages(), Parallel: inst.Parallel(), Efforts: tested.ReasoningEfforts}}
		},

		EngineNeeded: strataEngineNeeded,
		Place:        strataPlace,
		CheckGPU: func(g monitor.GPUInfo) error {
			if _, err := strata.FlavorFor(g); err != nil {
				return fmt.Errorf("GPU %d: %w", g.Index, err)
			}
			return nil
		},
		CheckImage: strata.CheckImage,
		CheckStart: func(inst strata.Instance, p managed.Place) error {
			if err := s.checkStrataAccess(inst, p); err != nil {
				return err
			}
			if err := strata.CheckFiles(inst, p.DataDir, p.ModelsDir); err != nil {
				return conflictf("%s.", capitalize(err.Error()))
			}
			return nil
		},
		BeforeLaunch: s.joinStrataNetwork,
		Spec: func(inst strata.Instance, p managed.Place, gpus []monitor.GPUInfo) (containerapi.CreateSpec, error) {
			return strata.Spec(inst, p, gpus[0])
		},
		BaseURL:      strata.BaseURL,
		HealthReady:  strata.Ready,
		StartTimeout: strata.StartTimeout,
		StopTimeout:  strata.StopTimeout,
		ErrorHint:    containerrun.CDIHint("Strata"),

		Releases: func(inst strata.Instance) managed.Releases { return strata.Releases(s.strataFlavor(inst)) },
		DefaultImage: func(inst strata.Instance) string {
			return strata.Image(strata.TestedVersion, s.strataFlavor(inst))
		},
		Folders: strata.Folders,
		Save:    s.saveStrata,
		NeedsRestart: func(old, now strata.Instance) bool {
			return old.ID != now.ID || old.Port != now.Port || old.APIKey != now.APIKey || strata.NeedsPrepare(old, now)
		},
		// A save that changes the model forgets all that is remembered.
		ChangedModels: func(_, _ strata.Instance) []string { return nil },
		OwnModelName:  true,
		Deleted: func(inst strata.Instance) any {
			return map[string]int64{"freed_bytes": s.dropPrepared(inst.Model.Prepared)}
		},

		SaveForm: s.saveStrataFromForm,
		JSON: func(inst strata.Instance, v managedJSON) any {
			return strataInstanceJSON{Instance: inst, managedJSON: v}
		},
		Section: func(ctx context.Context) any { return s.strataSection(ctx) },
		Form: func(inst strata.Instance, originalID, problem string, output []string) any {
			v := s.strataFormData(inst, originalID)
			v.Error, v.Output = problem, output
			return v
		},
		CheckText:   "Strata looks at the model files…",
		PrepareText: "Strata prepares the model. The first time for a model can take several minutes…",
	}
}

// strataInstanceJSON is an instance as the API shows it: no key.
type strataInstanceJSON struct {
	strata.Instance
	APIKey string `json:"api_key,omitempty"`
	managedJSON
}

// initStrata loads the store and removes the containers and the unfinished
// folders that an earlier run left. It does that also while Strata is off: a
// container nothing knows of would hold its GPU. initRadiance has found the
// engine before.
func (s *Server) initStrata(dataDir string) {
	s.strata = strata.Load(dataDir)
	s.strataLibrary.scanner = strata.NewScanner()
	s.strataEngine = newManagedEngine(s, s.strataKind(), &s.testStrata)
	s.removeLeftoverContainers("Strata", strata.LabelInstance)
	s.removeLeftoverContainers("Strata preparation", strata.LabelPrepare)
	s.removeLeftoverContainers("Strata scan", strata.LabelScan)
	if s.engine == nil || s.strata.ReadOnlyReason() != "" {
		return // containers may run, or the instances are not known
	}
	if err := strata.Recover(dataDir, s.cfg.ModelsPath(), s.strata.Instances()); err != nil {
		slog.Warn("cannot remove all unfinished Strata folders", "error", err)
	}
}

// strataSwitched follows the switch (managedEngine.switched), and looks at
// the library when Strata is on now. The caller holds cfgMu, which a scan
// takes too, so the scan starts in the background.
func (s *Server) strataSwitched(was, now bool) {
	s.strataEngine.switched(was, now)
	if now && !was {
		go s.scanStrataLibrary()
	}
}

// strataPlace is where Strata's containers run.
func strataPlace(p radiance.Placement) (managed.Place, error) {
	if p.Mode == radiance.PlaceHost && p.Engine.Engine != "podman" {
		return managed.Place{}, conflictf("Strata does not run with Docker on a host install yet. Use Podman, or run llama-toolchest in a container.")
	}
	return managed.NewPlace(p), nil
}

// strataGPU is the reading of an instance's GPU. ok is false when this host
// does not have the GPU.
func (s *Server) strataGPU(inst strata.Instance) (gpu monitor.GPUInfo, ok bool) {
	for _, g := range s.gpuReadings() {
		if len(inst.GPUs) > 0 && g.Index == inst.GPUs[0] {
			return g, true
		}
	}
	return monitor.GPUInfo{}, false
}

// strataFlavor is the flavor of the image that an instance needs: that of its
// GPU. Without one that Strata runs on, which a save and a start refuse, it
// is the flavor that the instance has.
func (s *Server) strataFlavor(inst strata.Instance) string {
	if gpu, ok := s.strataGPU(inst); ok {
		if flavor, err := strata.FlavorFor(gpu); err == nil {
			return flavor
		}
	}
	if flavor := strata.ImageFlavor(inst.Image); flavor != "" {
		return flavor
	}
	return strata.FlavorCUDA
}

// checkStrataAccess refuses a container engine that cannot give a container
// the GPU of the instance.
func (s *Server) checkStrataAccess(inst strata.Instance, p managed.Place) error {
	if s.strataFlavor(inst) != strata.FlavorCUDA {
		return nil
	}
	if err := p.CheckNVIDIA(); err != nil {
		return conflictf("%v.", err)
	}
	return nil
}

// joinStrataNetwork makes the network of the servers, which has no internet
// access. On a container install, toolchest's own container joins it, and
// stops to answer there: toolchest has internet access.
func (s *Server) joinStrataNetwork(ctx context.Context, _ strata.Instance, p managed.Place) error {
	if err := s.engine.EnsureInternalNetwork(ctx, strata.Network, false); err != nil {
		return fmt.Errorf("the network for Strata: %w", err)
	}
	if p.Mode != radiance.PlaceContainer {
		return nil
	}
	if err := s.engine.ConnectNetwork(ctx, strata.Network, p.SelfName); err != nil {
		return fmt.Errorf("connect %s to the network %s: %w", p.SelfName, strata.Network, err)
	}
	self, err := s.engine.Inspect(ctx, p.SelfName)
	if err != nil {
		return fmt.Errorf("look for the address of %s on the network %s: %w", p.SelfName, strata.Network, err)
	}
	ip := net.ParseIP(self.Addresses[strata.Network])
	if ip == nil {
		return fmt.Errorf("the container engine gives no address of %s on the network %s", p.SelfName, strata.Network)
	}
	s.closedAddrs.close(strata.Network, ip)
	return nil
}
