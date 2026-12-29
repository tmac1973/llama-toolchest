package api

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/tmac1973/llama-toolchest/internal/basalt"
	"github.com/tmac1973/llama-toolchest/internal/containerapi"
	"github.com/tmac1973/llama-toolchest/internal/containerrun"
	"github.com/tmac1973/llama-toolchest/internal/managed"
	"github.com/tmac1973/llama-toolchest/internal/monitor"
	"github.com/tmac1973/llama-toolchest/internal/process"
	"github.com/tmac1973/llama-toolchest/internal/radiance"
)

// Basalt instances (#1010): Basalt servers toolchest runs in their own
// containers, each on one whole GPU. The package internal/basalt has the
// data, the config and the container. The code that the managed engines
// share (managed_engine.go) starts, stops and saves the instances, and this
// file tells it what is Basalt's own.

const (
	// basaltStartTimeout bounds a start, without the image pull. A start
	// loads no model, so the server answers after about 3 s.
	basaltStartTimeout = 3 * time.Minute
	// basaltMetricsTimeout and basaltMetricsMax bound the read of a running
	// instance's /metrics for its row.
	basaltMetricsTimeout = 2 * time.Second
	basaltMetricsMax     = 4 << 20
)

// basaltKind is what the shared code needs to know of Basalt.
func (s *Server) basaltKind() managedKind[basalt.Instance] {
	return managedKind[basalt.Instance]{
		managedInfo: basaltInfo,
		Store:       func() *basalt.Store { return s.basalt },
		View: func(inst basalt.Instance) managedView {
			return managedView{ID: inst.ID, GPUs: []int{inst.GPU}, Image: inst.Image, PrevImage: inst.PrevImage,
				APIKey: inst.APIKey, Port: inst.Port, AutoStart: inst.AutoStart, IdleStopMin: inst.IdleStopMin,
				Locked: inst.Locked, Models: inst.ModelNames()}
		},
		Set: func(inst *basalt.Instance, v managedView) {
			inst.ID, inst.Image, inst.PrevImage = v.ID, v.Image, v.PrevImage
			inst.APIKey, inst.Port, inst.Locked = v.APIKey, v.Port, v.Locked
		},
		Validate: basalt.Validate,
		Served: func(inst basalt.Instance) []managedServed {
			var out []managedServed
			for _, m := range inst.Models {
				out = append(out, managedServed{Name: m.Name, Context: m.MaxContext,
					Image: m.Vision != "" && m.Vision != basalt.VisionOff, Parallel: inst.Parallel(m.Name)})
			}
			return out
		},

		EngineNeeded: basaltEngineNeeded,
		Place: func(p radiance.Placement) (managed.Place, error) {
			if err := p.CheckNVIDIA(); err != nil {
				return managed.Place{}, conflictf("%v.", err)
			}
			return basalt.NewPlace(p), nil
		},
		CheckGPU: func(g monitor.GPUInfo) error {
			if g.Arch != basaltArch {
				return fmt.Errorf("GPU %d is not an NVIDIA Blackwell GPU, and Basalt runs on no other", g.Index)
			}
			return nil
		},
		CheckStart: func(inst basalt.Instance, p managed.Place) error {
			if err := basalt.CheckModelFiles(inst, p.ModelsDir); err != nil {
				return conflictf("%s", err)
			}
			return nil
		},
		BeforeLaunch: s.beforeBasaltLaunch,
		Spec: func(inst basalt.Instance, p managed.Place, gpus []monitor.GPUInfo) (containerapi.CreateSpec, error) {
			return basalt.Spec(inst, p, gpus[0].CDIDevice())
		},
		BaseURL:      basalt.BaseURL,
		HealthReady:  basalt.Ready,
		StartTimeout: basaltStartTimeout,
		StopTimeout:  basalt.StopTimeout,
		ErrorHint:    containerrun.CDIHint("Basalt"),

		Releases:     func(basalt.Instance) managed.Releases { return basalt.Releases },
		DefaultImage: func(basalt.Instance) string { return basalt.DefaultImage },
		Folders:      basalt.Folders,
		Prepare: func(ctx context.Context, inst basalt.Instance, p managed.Place) error {
			return basalt.Check(ctx, s.engine, inst, p, nil)
		},
		NeedsRestart:  basalt.NeedsRestart,
		ChangedModels: basaltChangedModels,
		Load:          s.loadBasaltModel,

		SaveForm: s.saveBasaltFromForm,
		JSON: func(inst basalt.Instance, v managedJSON) any {
			return basaltInstanceJSON{Instance: inst, managedJSON: v}
		},
		Section: func(ctx context.Context) any { return s.basaltSection(ctx) },
		Form: func(inst basalt.Instance, originalID, problem string) any {
			v := s.basaltFormData(inst, originalID)
			v.Error = problem
			return v
		},
		CheckText: "Basalt checks the settings…",
	}
}

// initBasalt loads the store and removes the containers that an earlier
// run left. It does that also while Basalt is off: a container nothing
// knows of would hold its GPU. initRadiance has found the engine before.
func (s *Server) initBasalt(dataDir string) {
	s.basalt = basalt.Load(dataDir)
	s.basaltEngine = newManagedEngine(s, s.basaltKind(), &s.testBasalt)
	s.basaltMgr, s.basaltTags = s.basaltEngine.procs, &s.basaltEngine.tags
	s.removeLeftoverContainers("Basalt", basalt.LabelInstance)
	s.removeLeftoverContainers("Basalt config check", basalt.LabelCheck)
}

// beforeBasaltLaunch joins toolchest's container to the network of the
// instances, on a container install, and writes the instance's folder.
func (s *Server) beforeBasaltLaunch(ctx context.Context, inst basalt.Instance, p managed.Place) error {
	if p.Mode == radiance.PlaceContainer {
		if err := s.radianceMgr.PrepareNetwork(ctx, p.SelfName); err != nil {
			return err
		}
	}
	if err := basalt.Prepare(basalt.Dir(p.DataDir, inst.ID), inst, p.OwnerUID, p.OwnerGID); err != nil {
		return fmt.Errorf("write the instance's folder: %w", err)
	}
	return nil
}

// Short names for what Basalt's own code asks the engine.

func (s *Server) basaltEnabled() bool                   { return s.basaltEngine.enabled() }
func (s *Server) basaltStatus(id string) process.Status { return s.basaltEngine.status(id) }
func (s *Server) basaltActive(id string) bool           { return s.basaltEngine.active(id) }
func (s *Server) startBasalt(afterRouter bool)          { s.basaltEngine.autoStart(afterRouter) }
func (s *Server) basaltSwitched(was, now bool)          { s.basaltEngine.switched(was, now) }

// basaltAPIReady refuses the API while Basalt is off.
func (s *Server) basaltAPIReady(w http.ResponseWriter, r *http.Request) bool {
	return s.basaltEngine.apiReady(w, r)
}

// basaltVersions lists the published versions, the newest first. It waits
// at most wait for a new list, when the one it has is old.
func (s *Server) basaltVersions(wait time.Duration) ([]string, error) {
	return s.basaltEngine.versions(basalt.Releases, wait)
}

// basaltChangedModels names the models of old that are gone from now or
// have other settings there; all of them when the image or a setting for
// all models changed. The prober drops what it remembers of them, so a
// stopped instance does not list a context it no longer has.
func basaltChangedModels(old, now basalt.Instance) []string {
	all := old.Image != now.Image || old.ExtraJSON != now.ExtraJSON
	kept := map[basalt.ModelEntry]bool{}
	for _, m := range now.Models {
		kept[m] = true
	}
	var names []string
	for _, m := range old.Models {
		if all || !kept[m] {
			names = append(names, m.Name)
		}
	}
	return names
}

// loadBasaltModel asks a running instance to load one of its models now
// (loadWhole).
func (s *Server) loadBasaltModel(id, model string) error {
	inst, err := s.basalt.Instance(id)
	if err != nil {
		return err
	}
	wi := managedWhole(s.basaltEngine, s.basaltEngine.kind.View(inst))
	return s.loadWhole(wi, model, inst.Serves(model), func(ctx context.Context) error {
		return s.postBasaltLoad(ctx, inst, model)
	})
}

// postBasaltLoad sends the load to the instance's server, which answers
// once the model is loaded.
func (s *Server) postBasaltLoad(ctx context.Context, inst basalt.Instance, model string) error {
	body, err := json.Marshal(map[string]string{"model": model})
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, s.basaltEngine.baseURLOf(inst)+"/v1/load", bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+inst.APIKey)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode/100 != 2 {
		msg, _ := io.ReadAll(io.LimitReader(resp.Body, 2048))
		return fmt.Errorf("Basalt answered HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(msg)))
	}
	return nil
}

// --- JSON API ---

// basaltInstanceJSON is an instance as the API shows it: no key.
type basaltInstanceJSON struct {
	basalt.Instance
	APIKey string `json:"api_key,omitempty"`
	managedJSON
}

// handleBasaltInstances lists the instances with their status; for htmx,
// the Server page's Basalt tab.
func (s *Server) handleBasaltInstances(w http.ResponseWriter, r *http.Request) {
	switch {
	case !isHTMX(r):
		s.basaltEngine.handleList(w, r)
	case s.basaltOn():
		s.basaltEngine.renderSection(w, r)
	default:
		respondHTML(w)
	}
}
