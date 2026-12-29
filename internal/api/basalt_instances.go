package api

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"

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
// share (managed_engine.go) starts and stops the instances, and this file
// tells it what is Basalt's own. basalt_save.go adds and edits them.

const (
	// basaltStartTimeout bounds a start, without the image pull. A start
	// loads no model, so the server answers after about 3 s.
	basaltStartTimeout = 3 * time.Minute
	// basaltLastLogLines is how much of the log a failed instance shows
	// with its status.
	basaltLastLogLines = 20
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
	}
}

// initBasalt loads the store and removes the containers that an earlier
// run left. It does that also while Basalt is off: a container nothing
// knows of would hold its GPU. initRadiance has found the engine before.
func (s *Server) initBasalt(dataDir string) {
	s.basalt = basalt.Load(dataDir)
	s.basaltEngine = newManagedEngine(s, s.basaltKind(), &s.testBasalt)
	s.basaltMgr = s.basaltEngine.procs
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
	APIKey string         `json:"api_key,omitempty"`
	Status process.Status `json:"status"`
	// LastLog is the end of a failed instance's log, which usually has the
	// reason.
	LastLog []string `json:"last_log,omitempty"`
	// Message says how a save was applied; only an add and an edit set it.
	Message string `json:"message,omitempty"`
}

func (s *Server) basaltInstanceView(inst basalt.Instance) basaltInstanceJSON {
	v := basaltInstanceJSON{Instance: inst, Status: s.basaltStatus(inst.ID)}
	if v.Status.State == process.StateFailed {
		lines := s.basaltMgr.RecentLogs(inst.ID)
		v.LastLog = lines[max(0, len(lines)-basaltLastLogLines):]
	}
	return v
}

// basaltAPIReady refuses the API while Basalt is off.
func (s *Server) basaltAPIReady(w http.ResponseWriter, r *http.Request) bool {
	if !s.basaltEnabled() {
		writeInstanceError(w, r, conflictf("%s.", basaltInfo.off()))
		return false
	}
	return true
}

// handleBasaltInstances lists the instances with their status; for htmx,
// the Server page's Basalt tab.
func (s *Server) handleBasaltInstances(w http.ResponseWriter, r *http.Request) {
	if isHTMX(r) {
		if s.basaltOn() {
			s.renderBasaltSection(w, r)
		} else {
			respondHTML(w)
		}
		return
	}
	if !s.basaltAPIReady(w, r) {
		return
	}
	out := []basaltInstanceJSON{}
	for _, inst := range s.basalt.Instances() {
		out = append(out, s.basaltInstanceView(inst))
	}
	respondJSON(w, out)
}

// handleBasaltAddInstance adds an instance from a JSON body, after an
// image pull when it is needed and Basalt's own check of the config. A new
// instance gets a random API key unless the body has one. The dialog's
// form goes through saveBasaltFromForm instead, in the background.
func (s *Server) handleBasaltAddInstance(w http.ResponseWriter, r *http.Request) {
	s.saveBasaltRequest(w, r, false)
}

// handleBasaltEditInstance replaces an instance from a JSON body, in the
// same way as an add. Without an image, a key or a port it keeps the stored
// one, and another ID renames it. A running instance starts
// again when the change needs it.
func (s *Server) handleBasaltEditInstance(w http.ResponseWriter, r *http.Request) {
	s.saveBasaltRequest(w, r, true)
}

func (s *Server) saveBasaltRequest(w http.ResponseWriter, r *http.Request, editing bool) {
	if !s.basaltAPIReady(w, r) {
		return
	}
	var old basalt.Instance
	if editing {
		var err error
		if old, err = s.basalt.Instance(chi.URLParam(r, "id")); err != nil {
			writeInstanceError(w, r, err)
			return
		}
	}
	if isHTMX(r) {
		s.saveBasaltFromForm(w, r, old)
		return
	}
	var inst basalt.Instance
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(&inst); err != nil {
		writeInstanceError(w, r, fmt.Errorf("read the instance: %w", err))
		return
	}
	s.answerBasaltSave(w, r, &basaltSaveJob{Asked: inst}, old)
}

// handleBasaltDeleteInstance removes a stopped instance and its folder.
func (s *Server) handleBasaltDeleteInstance(w http.ResponseWriter, r *http.Request) {
	if !s.basaltAPIReady(w, r) {
		return
	}
	id := chi.URLParam(r, "id")
	s.basaltEngine.mu.Lock()
	defer s.basaltEngine.mu.Unlock()
	if s.basaltActive(id) {
		writeInstanceError(w, r, conflictf("Basalt instance %s is running; stop it first.", id))
		return
	}
	if err := s.basalt.Delete(id); err != nil {
		writeInstanceError(w, r, err)
		return
	}
	if err := basalt.RemoveDir(s.cfgCopy().DataDir, id); err != nil {
		slog.Warn("remove a Basalt instance's folder", "instance", id, "error", err)
	}
	s.forgetBasalt(id)
	if isHTMX(r) {
		s.basaltChanged(w, r)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// forgetBasalt drops what toolchest keeps outside the store of an
// instance that is deleted or has another name now.
func (s *Server) forgetBasalt(id string) {
	s.basaltMgr.Forget(id)
	s.endpointProber.ForgetEndpoint(basaltKey(id))
	s.wholeUse.setUserStopped(basaltKey(id), false)
}

// handleBasaltInstanceAction starts, stops, restarts, locks, unlocks,
// updates or rolls back an instance, or loads one of its models. A start
// answers 202 once its checks pass; the pull and the container's start go
// on in the background, and the status says how they went.
func (s *Server) handleBasaltInstanceAction(w http.ResponseWriter, r *http.Request) {
	if !s.basaltAPIReady(w, r) {
		return
	}
	id := chi.URLParam(r, "id")
	inst, err := s.basalt.Instance(id)
	if err != nil {
		writeInstanceError(w, r, err)
		return
	}
	code := http.StatusOK
	switch action := chi.URLParam(r, "action"); action {
	case "start", "restart":
		code = http.StatusAccepted
		// The first start joins toolchest's container to a network, and
		// Docker before 28 then drops this very connection.
		err = s.startBasaltAgain(context.WithoutCancel(r.Context()), id, action == "restart")
	case "stop":
		// A request does not wake an instance stopped here.
		s.wholeUse.setUserStopped(basaltKey(id), true)
		err = s.basaltMgr.Stop(id)
	case "load":
		if err := s.loadBasaltModel(id, r.FormValue("model")); err != nil {
			writeInstanceError(w, r, err)
			return
		}
		w.WriteHeader(http.StatusAccepted)
		return
	case "lock", "unlock":
		err = s.lockBasalt(id, action == "lock")
	case "update", "rollback":
		s.changeBasaltImage(w, r, inst, action == "rollback")
		return
	default:
		http.Error(w, "unknown action "+action, http.StatusNotFound)
		return
	}
	if err != nil {
		writeInstanceError(w, r, err)
		return
	}
	if isHTMX(r) {
		s.basaltChanged(w, r)
		return
	}
	if inst, err = s.basalt.Instance(id); err != nil {
		writeInstanceError(w, r, err)
		return
	}
	respondJSONStatus(w, code, s.basaltInstanceView(inst))
}

// startBasaltAgain starts an instance for the user, with stop after a stop
// of the run it has.
func (s *Server) startBasaltAgain(ctx context.Context, id string, stop bool) error {
	s.basaltEngine.mu.Lock()
	defer s.basaltEngine.mu.Unlock()
	if stop {
		if err := s.basaltMgr.Stop(id); err != nil {
			return err
		}
	}
	if err := s.basaltEngine.startLocked(ctx, id); err != nil {
		return err
	}
	s.wholeUse.setUserStopped(basaltKey(id), false)
	return nil
}

// lockBasalt locks or unlocks an instance. A locked one keeps its GPU
// reserved while it is stopped, so a stopped one has to find it free. A
// running one holds it already.
func (s *Server) lockBasalt(id string, lock bool) error {
	s.basaltEngine.mu.Lock()
	defer s.basaltEngine.mu.Unlock()
	inst, err := s.basalt.Instance(id)
	if err != nil {
		return err
	}
	if lock && !s.basaltActive(id) {
		if err := s.basaltEngine.checkFree([]int{inst.GPU}, id, false); err != nil {
			return err
		}
	}
	inst.Locked = lock
	_, err = s.basalt.Update(inst)
	return err
}

func (s *Server) handleBasaltInstanceLogs(w http.ResponseWriter, r *http.Request) {
	if !s.basaltAPIReady(w, r) {
		return
	}
	if _, err := s.basalt.Instance(chi.URLParam(r, "id")); err != nil {
		writeInstanceError(w, r, err)
		return
	}
	streamInstanceLogs(w, r, s.basaltMgr)
}
