package api

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/tmac1973/llama-toolchest/internal/basalt"
	"github.com/tmac1973/llama-toolchest/internal/containerrun"
	"github.com/tmac1973/llama-toolchest/internal/endpoints"
	"github.com/tmac1973/llama-toolchest/internal/jsonstore"
	"github.com/tmac1973/llama-toolchest/internal/models"
	"github.com/tmac1973/llama-toolchest/internal/monitor"
	"github.com/tmac1973/llama-toolchest/internal/process"
	"github.com/tmac1973/llama-toolchest/internal/radiance"
)

// Basalt instances (#1010): Basalt servers toolchest runs in their own
// containers, each on one whole GPU. The package internal/basalt has the
// data, the config and the container; this file starts and stops them and
// connects them to the GPU holds, the routing and the model lists.
// basalt_save.go adds and edits them.

const (
	// basaltStartTimeout bounds a start, without the image pull. A start
	// loads no model, so the server answers after about 3 s.
	basaltStartTimeout = 3 * time.Minute
	// basaltLoadTimeout bounds a load asked for with the load action. A
	// pack of 34 GB took 11 s from an NVMe disk; a larger one on a slow
	// disk takes minutes.
	basaltLoadTimeout = 30 * time.Minute
	// basaltLogHistory is how many log lines an instance keeps for new
	// viewers.
	basaltLogHistory = 500
	// basaltLastLogLines is how much of the log a failed instance shows
	// with its status.
	basaltLastLogLines = 20
	// basaltMetricsTimeout and basaltMetricsMax bound the read of a running
	// instance's /metrics for its row.
	basaltMetricsTimeout = 2 * time.Second
	basaltMetricsMax     = 4 << 20
)

// initBasalt loads the store and removes the containers that an earlier
// run left. It does that also while Basalt is off: a container nothing
// knows of would hold its GPU. initRadiance has found the engine before.
func (s *Server) initBasalt(dataDir string) {
	s.basalt = basalt.Load(dataDir)
	s.basaltMgr = process.NewInstances(basaltLogHistory)
	s.removeLeftoverContainers("Basalt", basalt.LabelInstance)
	s.removeLeftoverContainers("Basalt config check", basalt.LabelCheck)
}

// basaltEnabled reports whether Basalt is switched on and its store
// loaded. It does not look at the GPUs, as basaltOn does: a start refuses
// a GPU that cannot run Basalt, and a missing GPU reading must not cut off
// an instance that runs.
func (s *Server) basaltEnabled() bool {
	s.cfgMu.Lock()
	on := s.cfg != nil && s.cfg.BasaltEnabled
	s.cfgMu.Unlock()
	return on && s.basalt != nil && s.basaltMgr != nil
}

// basaltStatus is an instance's state; stopped when it never ran.
func (s *Server) basaltStatus(id string) process.Status {
	if s.basaltMgr == nil {
		return process.Status{State: process.StateStopped}
	}
	return s.basaltMgr.Status(id)
}

func (s *Server) basaltActive(id string) bool {
	return s.basaltMgr != nil && s.basaltMgr.IsActive(id)
}

// hasBasaltInstances reports whether Basalt is on with any instance.
func (s *Server) hasBasaltInstances() bool {
	return s.basaltEnabled() && len(s.basalt.Instances()) > 0
}

// --- GPU holds ---

// basaltHeld lists the instances that hold their GPU: while they start or
// run, and while they are locked, stopped or not. A lock counts only while
// Basalt is on.
func (s *Server) basaltHeld() []basalt.Instance {
	if s.basalt == nil {
		return nil
	}
	on := s.basaltEnabled()
	return slices.DeleteFunc(s.basalt.Instances(), func(inst basalt.Instance) bool {
		return !s.basaltActive(inst.ID) && (!on || !inst.Locked)
	})
}

// basaltGPUOccupants names the instances that hold a GPU, leaving out
// skip.
func (s *Server) basaltGPUOccupants(gpu int, skip string) []string {
	var out []string
	for _, inst := range s.basaltHeld() {
		if inst.GPU == gpu && inst.ID != skip {
			out = append(out, inst.ID+" (Basalt)")
		}
	}
	return out
}

// basaltVRAM adds the instances that hold their GPU to the per-GPU
// reservations, each with the whole GPU: Basalt fills it with a model's
// experts. Using is what the GPU shows used while the instance is active,
// since the container's own process is not visible from here.
func (s *Server) basaltVRAM(out map[int]*genVRAM) {
	for _, inst := range s.basaltHeld() {
		using := 0
		if s.basaltActive(inst.ID) {
			using = s.gpuUsedMiB(inst.GPU)
		}
		s.reserveWholeGPU(out, inst.GPU, using, wholeGPUName(inst.ID, "Basalt"))
	}
}

// basaltReservationAllocations adds the instances that hold their GPU to
// the GPU map, each as its whole GPU, striped as reserved.
func (s *Server) basaltReservationAllocations(firstColor int) []models.GPUAllocation {
	var out []models.GPUAllocation
	for _, inst := range s.basaltHeld() {
		if a, ok := s.wholeGPUAllocation(basaltKey(inst.ID), wholeGPUName(inst.ID, "Basalt"), []int{inst.GPU}, firstColor+len(out)); ok {
			out = append(out, a)
		}
	}
	return out
}

// basaltGPU is the reading of an instance's GPU. It refuses a GPU that
// Basalt does not run on.
func (s *Server) basaltGPU(index int) (monitor.GPUInfo, error) {
	for _, g := range s.gpuReadings() {
		if g.Index != index {
			continue
		}
		if g.Arch != basaltArch {
			return g, fmt.Errorf("GPU %d is not an NVIDIA Blackwell GPU, and Basalt runs on no other", index)
		}
		return g, nil
	}
	return monitor.GPUInfo{}, fmt.Errorf("GPU %d does not exist on this host", index)
}

// checkBasaltGPUFree checks that nothing but the instance skipID holds
// gpu. With idleOK, router models that no request uses do not count: the
// start unloads them (unloadIdleRouterLLMsOn).
func (s *Server) checkBasaltGPUFree(gpu int, skipID string, idleOK bool) error {
	if busy := s.gpuOccupants(gpu, "", "", skipID, idleOK); len(busy) > 0 {
		return conflictf("GPU %d holds %s. A Basalt instance uses its GPU whole; unload or stop them first.", gpu, strings.Join(busy, ", "))
	}
	return nil
}

// --- start and stop ---

// basaltPlacement works out where Basalt's containers run, as
// radiancePlacement does for Radiance. It refuses an engine that cannot
// give them the GPU.
func (s *Server) basaltPlacement(ctx context.Context) (basalt.Place, error) {
	p, err := s.enginePlacement(ctx, "Basalt", basaltEngineNeeded)
	if err != nil {
		return basalt.Place{}, err
	}
	if err := p.CheckNVIDIA(); err != nil {
		return basalt.Place{}, conflictf("%v.", err)
	}
	place := basalt.NewPlace(p)
	if s.testBasalt.keepOwner {
		place.OwnerUID, place.OwnerGID = -1, -1
	}
	return place, nil
}

// basaltPort gives inst its port on a host install, where each instance
// answers on its own port of 127.0.0.1: raw when it names one, else the
// port it has, else the lowest free port of the generation port range. A
// container install's instances need none: their port is 0. skipID is the
// stored instance that is being changed.
func (s *Server) basaltPort(inst *basalt.Instance, raw, skipID string) error {
	if s.inContainer() {
		inst.Port = 0
		return nil
	}
	if _, err := s.pickPort(raw, &inst.Port, s.instancePorts("", "", "", skipID)); err != nil {
		return conflictf("%s", capitalize(err.Error()))
	}
	return nil
}

// checkBasaltPort refuses a port that something else uses now. Without
// it, the engine's own message would not name what that is.
func (s *Server) checkBasaltPort(inst basalt.Instance) error {
	if who, ok := s.instancePorts("", "", "", inst.ID)[inst.Port]; ok {
		return conflictf("Port %d is already used by %s. Give the Basalt instance another port.", inst.Port, who)
	}
	l, err := net.Listen("tcp", net.JoinHostPort("127.0.0.1", strconv.Itoa(inst.Port)))
	if err != nil {
		return conflictf("Port %d is already used by another program on this machine. Give the Basalt instance another port. (%v)", inst.Port, err)
	}
	return l.Close()
}

// startBasaltInstance checks a start, then starts the instance in the
// background: the state is starting when it returns. It does nothing when
// the instance starts or runs already.
func (s *Server) startBasaltInstance(ctx context.Context, id string) error {
	s.basaltMu.Lock()
	defer s.basaltMu.Unlock()
	return s.startBasaltLocked(ctx, id)
}

// startBasaltLocked is startBasaltInstance for a caller that has
// basaltMu.
func (s *Server) startBasaltLocked(ctx context.Context, id string) error {
	if !s.basaltEnabled() {
		return conflictf(basaltOff + ".")
	}
	inst, err := s.basalt.Instance(id)
	if err != nil {
		return err
	}
	if s.basaltActive(id) {
		return nil
	}
	// A store file edited by hand can have anything in it.
	if err := basalt.Validate(inst); err != nil {
		return err
	}
	p, err := s.basaltPlacement(ctx)
	if err != nil {
		return err
	}
	if p.Mode == radiance.PlaceHost {
		if inst.Port == 0 {
			// Added on a container install.
			if err := s.basaltPort(&inst, "", id); err != nil {
				return err
			}
			if inst, err = s.basalt.Update(inst); err != nil {
				return err
			}
		}
		if err := s.checkBasaltPort(inst); err != nil {
			return err
		}
	}
	gpu, err := s.basaltGPU(inst.GPU)
	if err != nil {
		return err
	}
	if err := basalt.CheckModelFiles(inst, p.ModelsDir); err != nil {
		return conflictf("%s", err)
	}
	if err := s.checkBasaltGPUFree(inst.GPU, id, true); err != nil {
		return err
	}
	if err := s.unloadIdleRouterLLMsOn(ctx, []int{inst.GPU}, "Basalt instance "+id); err != nil {
		return err
	}
	if err := s.checkBasaltGPUFree(inst.GPU, id, false); err != nil {
		return err
	}
	return s.launchBasalt(ctx, inst, p, gpu)
}

// launchBasalt starts the container of an instance that passed its
// checks. The image is pulled the first time, which the log shows.
func (s *Server) launchBasalt(ctx context.Context, inst basalt.Instance, p basalt.Place, gpu monitor.GPUInfo) error {
	if p.Mode == radiance.PlaceContainer {
		if err := s.radianceMgr.PrepareNetwork(ctx, p.SelfName); err != nil {
			return err
		}
	}
	if err := basalt.Prepare(basalt.Dir(p.DataDir, inst.ID), inst, p.OwnerUID, p.OwnerGID); err != nil {
		return fmt.Errorf("write the instance's folder: %w", err)
	}
	spec, err := basalt.Spec(inst, p, gpu.CDIDevice())
	if err != nil {
		return err
	}
	cfg := containerrun.Config{
		Spec:           spec,
		HealthURL:      s.basaltBaseURL(inst) + "/health",
		HealthReady:    basalt.Ready,
		HealthInterval: s.testBasalt.poll,
		HealthTimeout:  basaltStartTimeout,
		StopTimeout:    basalt.StopTimeout,
		ErrorHint:      containerrun.CDIHint("Basalt"),
		// The list of the run before is no longer true.
		OnReady: func() { s.endpointProber.Forget(basaltKey(inst.ID)) },
		OnExit:  func(info process.ExitInfo) { s.logBasaltExit(inst.ID, info) },
	}
	eng := s.engine
	return process.StartWith(s.basaltMgr, inst.ID, func() process.Starter[containerrun.Config] {
		return containerrun.New("Basalt", eng, s.basaltMgr.History())
	}, cfg)
}

// logBasaltExit writes to the server log that an instance ended, unless
// toolchest stopped it: a failed pull or start, a crash, or a health check
// that did not pass. The instance's own log has the details.
func (s *Server) logBasaltExit(id string, info process.ExitInfo) {
	if info.Stopped {
		return
	}
	// The status first: after a failed health check the container was
	// stopped, so its exit does not say why.
	reason := s.basaltStatus(id).Error
	if reason == "" && info.Err != nil {
		reason = info.Err.Error()
	}
	slog.Warn("a Basalt instance ended", "instance", id, "error", cmp.Or(reason, "it stopped by itself, with exit status 0"))
}

// startBasalt starts the auto-start instances, when toolchest starts and
// when Basalt is switched on. A failure is logged and shown in the
// instance's status.
func (s *Server) startBasalt(afterRouter bool) {
	if !s.basaltEnabled() {
		return
	}
	var ids []string
	for _, inst := range s.basalt.Instances() {
		if inst.AutoStart && !s.basaltActive(inst.ID) {
			ids = append(ids, inst.ID)
		}
	}
	s.autoStartInstances("Basalt", afterRouter, ids, func(id string) error {
		return s.startBasaltInstance(context.Background(), id)
	})
}

// basaltSwitched follows the Basalt switch: off stops every instance, on
// starts the auto-start ones. In the background, since a stop can take
// half a minute.
func (s *Server) basaltSwitched(was, now bool) {
	if was == now || s.basaltMgr == nil {
		return
	}
	go func() {
		s.basaltSwitchMu.Lock()
		defer s.basaltSwitchMu.Unlock()
		// As the switch is now, not as it was for this change: two quick
		// changes can get here in the other order.
		if s.basaltEnabled() {
			s.startBasalt(false)
			return
		}
		// With the lock of a start, so none that began before the switch
		// comes after the stop.
		s.basaltMu.Lock()
		defer s.basaltMu.Unlock()
		s.basaltMgr.StopAll()
	}()
}

// --- routing and model lists ---

// basaltBaseURL is where toolchest reaches an instance's server: its
// container's name on the shared network, or its port of 127.0.0.1 on a
// host install.
func (s *Server) basaltBaseURL(inst basalt.Instance) string {
	if s.testBasalt.url != "" {
		return s.testBasalt.url
	}
	return basalt.BaseURL(inst, s.inContainer())
}

// basaltModels lists the model names of the instances that take requests:
// a running one's with what its /v1/models says, a starting one's as
// loading, and as unloaded those of a stopped one that a request wakes. An
// instance that the user stopped, or that does not answer, is left out.
func (s *Server) basaltModels(ctx context.Context) []endpointModel {
	if !s.basaltEnabled() {
		return nil
	}
	var out []endpointModel
	for _, inst := range s.basalt.Instances() {
		key := basaltKey(inst.ID)
		add := func(m basalt.ModelEntry, rm endpoints.RemoteModel, listed bool) {
			// Not listed in full yet: what the instance's settings say.
			if rm.MaxModelLen <= 0 {
				rm.MaxModelLen = m.MaxContext
				rm.Capabilities.Image = rm.Capabilities.Image || (m.Vision != "" && m.Vision != basalt.VisionOff)
			}
			out = append(out, endpointModel{Name: m.Name, Kind: upstreamBasalt, Basalt: inst, Remote: rm, Listed: listed})
		}
		state := "loading"
		switch s.basaltStatus(inst.ID).State {
		case process.StateRunning:
			st := s.endpointProber.Status(ctx, endpoints.Endpoint{ID: key, BaseURL: s.basaltBaseURL(inst), APIKey: inst.APIKey})
			if st.Reachable() {
				for _, m := range inst.Models {
					rm, listed := st.Models[m.Name]
					add(m, rm, listed)
				}
			}
			continue
		case process.StateStarting:
		default:
			if !s.wakeable(s.basaltWhole(inst)) {
				continue
			}
			state = "unloaded"
		}
		for _, m := range inst.Models {
			rm := s.endpointProber.Remembered(key, m.Name)
			rm.State = state
			add(m, rm, true)
		}
	}
	return out
}

// loadBasaltModel asks a running instance to load one of its models now,
// as a request for it would, and returns at once: the load goes on in the
// background. The load counts as a request in flight, so idle stop and
// room-making leave the instance alone while it runs.
func (s *Server) loadBasaltModel(id, model string) error {
	inst, err := s.basalt.Instance(id)
	if err != nil {
		return err
	}
	if !inst.Serves(model) {
		return conflictf("Basalt instance %s has no model %q", id, model)
	}
	if s.basaltStatus(id).State != process.StateRunning {
		return conflictf("Basalt instance %s is not running; start it first", id)
	}
	end, notReady, _ := s.enterWhole(context.Background(), s.basaltWhole(inst))
	if notReady != "" {
		end()
		return conflictf("%s", notReady)
	}
	key := basaltKey(id)
	s.endpointProber.Forget(key)
	go func() {
		defer end()
		ctx, cancel := context.WithTimeout(context.Background(), basaltLoadTimeout)
		defer cancel()
		slog.Info("loading a Basalt model", "instance", id, "model", model)
		if err := s.postBasaltLoad(ctx, inst, model); err != nil {
			slog.Warn("could not load a Basalt model", "instance", id, "model", model, "error", err)
		}
		s.endpointProber.Forget(key)
	}()
	return nil
}

// postBasaltLoad sends the load to the instance's server, which answers
// once the model is loaded.
func (s *Server) postBasaltLoad(ctx context.Context, inst basalt.Instance, model string) error {
	body, err := json.Marshal(map[string]string{"model": model})
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, s.basaltBaseURL(inst)+"/v1/load", bytes.NewReader(body))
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

// writeBasaltError answers a refused Basalt request: 409 for a conflict,
// a name in use or a read-only store, 404 for an unknown instance, 400
// otherwise. The page gets the text alone.
func writeBasaltError(w http.ResponseWriter, r *http.Request, err error) {
	var conflict *radianceConflict
	code := http.StatusBadRequest
	switch {
	case errors.As(err, &conflict), errors.Is(err, basalt.ErrIDTaken), errors.Is(err, jsonstore.ErrReadOnly):
		code = http.StatusConflict
	case errors.Is(err, basalt.ErrNotFound):
		code = http.StatusNotFound
	}
	answerError(w, r, code, err)
}

// basaltAPIReady refuses the API while Basalt is off.
func (s *Server) basaltAPIReady(w http.ResponseWriter, r *http.Request) bool {
	if !s.basaltEnabled() {
		writeBasaltError(w, r, conflictf(basaltOff+"."))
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
			writeBasaltError(w, r, err)
			return
		}
	}
	if isHTMX(r) {
		s.saveBasaltFromForm(w, r, old)
		return
	}
	var inst basalt.Instance
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(&inst); err != nil {
		writeBasaltError(w, r, fmt.Errorf("read the instance: %w", err))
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
	s.basaltMu.Lock()
	defer s.basaltMu.Unlock()
	if s.basaltActive(id) {
		writeBasaltError(w, r, conflictf("Basalt instance %s is running; stop it first.", id))
		return
	}
	if err := s.basalt.Delete(id); err != nil {
		writeBasaltError(w, r, err)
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
		writeBasaltError(w, r, err)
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
			writeBasaltError(w, r, err)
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
		writeBasaltError(w, r, err)
		return
	}
	if isHTMX(r) {
		s.basaltChanged(w, r)
		return
	}
	if inst, err = s.basalt.Instance(id); err != nil {
		writeBasaltError(w, r, err)
		return
	}
	respondJSONStatus(w, code, s.basaltInstanceView(inst))
}

// startBasaltAgain starts an instance for the user, with stop after a stop
// of the run it has.
func (s *Server) startBasaltAgain(ctx context.Context, id string, stop bool) error {
	s.basaltMu.Lock()
	defer s.basaltMu.Unlock()
	if stop {
		if err := s.basaltMgr.Stop(id); err != nil {
			return err
		}
	}
	if err := s.startBasaltLocked(ctx, id); err != nil {
		return err
	}
	s.wholeUse.setUserStopped(basaltKey(id), false)
	return nil
}

// lockBasalt locks or unlocks an instance. A locked one keeps its GPU
// reserved while it is stopped, so a stopped one has to find it free. A
// running one holds it already.
func (s *Server) lockBasalt(id string, lock bool) error {
	s.basaltMu.Lock()
	defer s.basaltMu.Unlock()
	inst, err := s.basalt.Instance(id)
	if err != nil {
		return err
	}
	if lock && !s.basaltActive(id) {
		if err := s.checkBasaltGPUFree(inst.GPU, id, false); err != nil {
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
		writeBasaltError(w, r, err)
		return
	}
	streamInstanceLogs(w, r, s.basaltMgr)
}
