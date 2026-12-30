package api

import (
	"context"
	"fmt"
	"log/slog"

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
		Place:        s.strataPlace,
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
		Direct:       strata.Direct,
		Started:      s.findStrata,
		BaseURL:      s.strataBaseURL,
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

// strataPlace is where Strata's containers run. It refuses a container engine
// that can run none of them.
func (s *Server) strataPlace(p radiance.Placement) (managed.Place, error) {
	place := managed.NewPlace(p)
	if strata.Direct(place) && p.Rootless {
		return managed.Place{}, conflictf("Strata needs rootful Docker or Podman on a host install, because rootless Docker cannot give access to a container without internet.")
	}
	if s.strataNVIDIAOnly() {
		if err := p.CheckNVIDIA(); err != nil {
			return managed.Place{}, conflictf("%v.", err)
		}
	}
	return place, nil
}

// strataNVIDIAOnly reports whether each GPU that Strata runs on here is an
// NVIDIA GPU.
func (s *Server) strataNVIDIAOnly() (only bool) {
	for _, gpu := range s.gpuReadings() {
		if flavor, err := strata.FlavorFor(gpu); err == nil {
			if flavor != strata.FlavorCUDA {
				return false
			}
			only = true
		}
	}
	return only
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
// access, and stops to answer there: toolchest has internet access. On a
// container install, toolchest's own container then joins the network.
func (s *Server) joinStrataNetwork(ctx context.Context, inst strata.Instance, p managed.Place) error {
	network, direct := strata.NetworkOf(p), strata.Direct(p)
	subnets, err := s.engine.EnsureInternalNetwork(ctx, network, direct)
	if err != nil {
		return fmt.Errorf("the network for Strata: %w", err)
	}
	if len(subnets) == 0 {
		return fmt.Errorf("the container engine gives no subnet of the network %s", network)
	}
	if direct && !hostIsOn(subnets) {
		return conflictf("This machine has no address on the network %s, so llama-toolchest cannot reach Strata there. A host install needs Docker Engine on this machine, not Docker Desktop. Podman works too.", network)
	}
	if direct {
		s.strataURLs.Set(inst.ID, "") // until the container has started
	} else {
		s.strataURLs.Delete(inst.ID)
	}
	container := p.Mode == radiance.PlaceContainer
	if container || !p.Rootless { // the host has no address on a network of a rootless engine
		s.closedNets.close(network, subnets)
	}
	if container {
		if err := s.engine.ConnectNetwork(ctx, network, p.SelfName); err != nil {
			return fmt.Errorf("connect %s to the network %s: %w", p.SelfName, network, err)
		}
	}
	return nil
}

// findStrata reads the address of an instance's container, when toolchest
// calls it there. It can be another one after each start.
func (s *Server) findStrata(ctx context.Context, inst strata.Instance, p managed.Place, id string) error {
	if !strata.Direct(p) {
		return nil
	}
	info, err := s.engine.Inspect(ctx, id)
	if containerapi.IsNotFound(err) || (err == nil && !info.Running) {
		return nil // it ended already, and its exit status says why
	}
	if err != nil {
		return fmt.Errorf("look for the address of the container: %w", err)
	}
	address := info.Addresses[strata.NetworkOf(p)]
	if address == "" {
		return fmt.Errorf("Docker gives the container no address on the network %s", strata.NetworkOf(p))
	}
	s.strataURLs.Set(inst.ID, strata.DirectURL(address))
	return nil
}

// strataBaseURL is where toolchest reaches an instance's server. It is
// empty while a container that has no port is not there yet.
func (s *Server) strataBaseURL(inst strata.Instance, inContainer bool) string {
	if url, ok := s.strataURLs.Get(inst.ID); ok {
		return url
	}
	return strata.BaseURL(inst, inContainer)
}
