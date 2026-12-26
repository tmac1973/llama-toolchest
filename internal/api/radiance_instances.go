package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/tmac1973/llama-toolchest/internal/config"
	"github.com/tmac1973/llama-toolchest/internal/containerapi"
	"github.com/tmac1973/llama-toolchest/internal/endpoints"
	"github.com/tmac1973/llama-toolchest/internal/jsonstore"
	"github.com/tmac1973/llama-toolchest/internal/monitor"
	"github.com/tmac1973/llama-toolchest/internal/process"
	"github.com/tmac1973/llama-toolchest/internal/radiance"
)

// Radiance instances (#746): Radiance servers toolchest runs in their own
// containers on whole GPUs. The manager (internal/radiance) runs them;
// this file connects it to the GPU holds, the routing and the model lists.

// radianceConflict is a refusal that answers 409: the switch is off, the
// engine is missing, a GPU is busy, or the instance runs.
type radianceConflict struct{ msg string }

func (e *radianceConflict) Error() string { return e.msg }

func conflictf(format string, a ...any) error {
	return &radianceConflict{msg: fmt.Sprintf(format, a...)}
}

// radianceEngineNeeded is the refusal when no engine socket answers.
const radianceEngineNeeded = "Radiance instances need access to the container engine, and none answered. Run setup.sh again and allow llama-toolchest to start Radiance containers (--radiance-socket)."

// initRadiance loads the store and looks for the container engine. A
// missing engine is not an error until an instance is started.
func (s *Server) initRadiance(dataDir string) {
	s.radiance = radiance.Load(dataDir)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	c, err := containerapi.Discover(ctx)
	if err != nil {
		s.engineErr = err
	} else {
		s.engine = c
		if v, err := c.Version(ctx); err == nil {
			slog.Info("container engine found", "socket", c.Socket(), "engine", v.Engine, "version", v.Version)
		}
	}
	s.radianceMgr = radiance.NewManager(s.engine)
	s.radianceMgr.SetFitHook(s.radianceFitFromLog)
}

// radianceEnabled reports whether Radiance is on and its store loaded.
func (s *Server) radianceEnabled() bool {
	return s.radianceOn() && s.radiance != nil
}

// radiancePlacement works out where Radiance containers run: beside
// toolchest's own container on a container install, or on the host
// network on a host install.
func (s *Server) radiancePlacement(ctx context.Context) (radiance.Placement, error) {
	return s.enginePlacement(ctx, "Radiance", radianceEngineNeeded)
}

// enginePlacement is radiancePlacement for the containers of any engine,
// which its messages name: noEngine is the refusal when no container
// engine answered.
func (s *Server) enginePlacement(ctx context.Context, name, noEngine string) (radiance.Placement, error) {
	if s.engine == nil {
		return radiance.Placement{}, conflictf("%s", noEngine)
	}
	self, ok, err := s.engine.Self(ctx)
	if err != nil {
		return radiance.Placement{}, fmt.Errorf("find the llama-toolchest container: %w", err)
	}
	cfg := s.cfgCopy()
	if !ok {
		return radiance.NewHostPlacement(ctx, s.engine, cfg.DataDir, cfg.ModelsPath())
	}
	if self.NetworkMode == "host" {
		return radiance.Placement{}, conflictf("%s instances need the llama-toolchest container on a bridge network, not the host network.", name)
	}
	return radiance.NewContainerPlacement(ctx, s.engine, cfg.DataDir, cfg.ModelsPath())
}

// radianceStatus is an instance's state; stopped when there is no
// manager.
func (s *Server) radianceStatus(id string) radiance.Status {
	if s.radianceMgr == nil {
		return radiance.Status{Status: process.Status{State: process.StateStopped}}
	}
	return s.radianceMgr.Status(id)
}

func (s *Server) radianceActive(id string) bool {
	return s.radianceMgr != nil && s.radianceMgr.IsActive(id)
}

// radianceHolds reports whether an instance holds its GPUs: while it
// starts or runs, and while it is locked, stopped or not.
func (s *Server) radianceHolds(inst radiance.Instance) bool {
	return inst.Locked || s.radianceActive(inst.ID)
}

// radianceGPUOccupants names the Radiance instances that hold a GPU
// (radianceHolds), leaving out skip.
func (s *Server) radianceGPUOccupants(gpu int, skip string) []string {
	if s.radiance == nil {
		return nil
	}
	var out []string
	for _, inst := range s.radiance.Instances() {
		if inst.ID != skip && slices.Contains(inst.GPUs, gpu) && s.radianceHolds(inst) {
			out = append(out, inst.ID+" (Radiance)")
		}
	}
	if jobID, gpus := s.radConvertActiveGPUs(); jobID != "" && slices.Contains(gpus, gpu) {
		out = append(out, "convert "+jobID+" (Radiance Convert)")
	}
	return out
}

// radianceVRAM adds the Radiance instances that hold their GPUs
// (radianceHolds: active or locked) to the per-GPU reservations: each one reserves each of its GPUs whole, as a fork
// instance does, so the router and generation instances leave them
// alone. Radiance takes nearly all of a GPU's memory once it loads a
// model; Using is what the GPU shows used while the instance is active,
// since the container's own process is not visible from here.
func (s *Server) radianceVRAM(out map[int]*genVRAM, exclude string) {
	if !s.radianceEnabled() {
		return
	}
	readings := s.gpuReadings()
	for _, inst := range s.radiance.Instances() {
		if inst.ID == exclude || !s.radianceHolds(inst) {
			continue
		}
		active := s.radianceActive(inst.ID)
		for _, gpu := range inst.GPUs {
			using := 0
			for _, g := range readings {
				if g.Index == gpu && active {
					using = g.VRAMUsedMiB
				}
			}
			s.reserveWholeGPU(out, gpu, using, wholeGPUName(inst.ID, "Radiance"))
		}
	}
	if jobID, gpus := s.radConvertActiveGPUs(); jobID != "" {
		for _, gpu := range gpus {
			using := 0
			for _, g := range readings {
				if g.Index == gpu {
					using = g.VRAMUsedMiB
				}
			}
			s.reserveWholeGPU(out, gpu, using, wholeGPUName("convert", "Radiance Convert"))
		}
	}
}

// checkRadianceGPUs checks that an instance's GPUs exist and are free:
// no router model, and no generation, fork, Basalt or other Radiance
// instance on any of them. With idleOK, router models that no request
// uses do not count: the start unloads them (unloadIdleRouterLLMsOn).
func (s *Server) checkRadianceGPUs(inst radiance.Instance, idleOK bool) error {
	readings := s.gpuReadings()
	var held []string
	for _, gpu := range inst.GPUs {
		if !slices.ContainsFunc(readings, func(g monitor.GPUInfo) bool { return g.Index == gpu }) {
			return fmt.Errorf("GPU %d does not exist on this host", gpu)
		}
		if busy := s.gpuOccupants(gpu, "", inst.ID, "", idleOK); len(busy) > 0 {
			held = append(held, fmt.Sprintf("GPU %d holds %s.", gpu, strings.Join(busy, ", ")))
		}
	}
	if len(held) > 0 {
		return conflictf("%s A Radiance instance uses each of its GPUs whole; unload or stop them first.", strings.Join(held, " "))
	}
	return nil
}

// radianceIdleLLMs are the loaded router models that no request uses
// and that hold memory on any of gpus, least recently used first.
func (s *Server) radianceIdleLLMs(gpus []int) []idleLLM {
	var out []idleLLM
	for _, idle := range s.idleLLMsByLRU("") {
		if slices.ContainsFunc(gpus, func(g int) bool { return idle.mib[g] > 0 }) {
			out = append(out, idle)
		}
	}
	return out
}

// unloadIdleRouterLLMsOn unloads the idle router models on gpus, and
// waits until the cards show their memory free. who names what needs the
// room ("Radiance instance main"). A model that a request starts to use
// meanwhile stays; the GPU check after the unloads then refuses the
// start. Radiance, Basalt and fork instances take their GPUs whole.
func (s *Server) unloadIdleRouterLLMsOn(ctx context.Context, gpus []int, who string) error {
	for _, idle := range s.radianceIdleLLMs(gpus) {
		m, err := s.registry.Get(idle.id)
		if err != nil || m == nil {
			continue
		}
		done, ok := s.llmUse.tryEvict(idle.id)
		if !ok {
			continue
		}
		var held []int
		for g, mib := range idle.mib {
			if mib > 0 {
				held = append(held, g)
			}
		}
		slices.Sort(held)
		unloaded, err := s.unloadLLMEvicting(ctx, m, "room for "+who, held)
		done()
		if err != nil {
			return fmt.Errorf("unload %s for %s: %w", m.PublicName(), who, err)
		}
		if unloaded {
			slog.Info("unloaded LLM to make room for an instance", "model", m.PublicName(), "for", who)
		}
	}
	return nil
}

// radianceStart is a start that passed its checks.
type radianceStart struct {
	inst      radiance.Instance
	placement radiance.Placement
}

// prepareRadianceStart runs the checks of a start: switch, engine,
// placement and free GPUs. Idle router models on the instance's GPUs are
// unloaded first. A nil start with no error means the instance is
// already starting or running.
func (s *Server) prepareRadianceStart(ctx context.Context, id string) (*radianceStart, error) {
	if !s.radianceEnabled() {
		return nil, conflictf(radianceOff + ".")
	}
	inst, err := s.radiance.Instance(id)
	if err != nil {
		return nil, err
	}
	if s.radianceActive(id) {
		return nil, nil
	}
	p, err := s.radiancePlacement(ctx)
	if err != nil {
		return nil, err
	}
	if p.Mode == radiance.PlaceHost && inst.Port == 0 {
		// Added on a container install, or through the API without one.
		if err := s.radiancePort(&inst, "", inst.ID); err != nil {
			return nil, err
		}
		if inst, err = s.radiance.Update(inst); err != nil {
			return nil, err
		}
	}
	if err := s.checkRadianceGPUs(inst, true); err != nil {
		return nil, err
	}
	if err := s.unloadIdleRouterLLMsOn(ctx, inst.GPUs, "Radiance instance "+inst.ID); err != nil {
		return nil, err
	}
	if err := s.checkRadianceGPUs(inst, false); err != nil {
		return nil, err
	}
	return &radianceStart{inst: inst, placement: p}, nil
}

// startRadianceInstance checks and starts an instance, and returns once
// its container runs (the image pull included).
func (s *Server) startRadianceInstance(ctx context.Context, id string) error {
	st, err := s.prepareRadianceStart(ctx, id)
	if err != nil || st == nil {
		return err
	}
	return s.radianceMgr.Start(ctx, st.inst, st.placement, s.gpuReadings())
}

// startRadiance runs at toolchest's start. With Radiance on it joins the
// network, takes back matching containers and starts the auto-start
// instances. With it off, containers left from an earlier run are
// removed, so they hold no GPU nothing knows of. Failures are logged and
// shown in the instances' status; toolchest starts anyway.
func (s *Server) startRadiance(afterRouter bool) {
	if s.engine == nil || s.radianceMgr == nil {
		return
	}
	ctx := context.Background()
	if !s.radianceEnabled() {
		if s.radConvertRunner != nil {
			s.recoverRadConvert()
		}
		if err := s.radianceMgr.StopAll(ctx); err != nil {
			slog.Warn("remove Radiance containers", "error", err)
		}
		return
	}
	s.recoverRadConvert()
	p, err := s.radiancePlacement(ctx)
	if err != nil {
		slog.Warn("could not start the Radiance instances", "error", err)
		return
	}
	if p.Mode == radiance.PlaceContainer {
		if err := s.radianceMgr.PrepareNetwork(ctx, p.SelfName); err != nil {
			slog.Warn("could not set up the Radiance network", "error", err)
		}
	}
	insts := s.radiance.Instances()
	if err := s.radianceMgr.Adopt(ctx, insts, p, s.gpuReadings()); err != nil {
		slog.Warn("adopt Radiance containers", "error", err)
	}
	var ids []string
	for _, inst := range insts {
		if inst.AutoStart && !s.radianceActive(inst.ID) {
			ids = append(ids, inst.ID)
		}
	}
	s.autoStartInstances("Radiance", afterRouter, ids, func(id string) error {
		return s.startRadianceInstance(ctx, id)
	})
}

// radianceSwitched follows the Radiance switch: off stops every
// instance, on adopts and starts the auto-start ones. In the background,
// since a stop waits up to a minute per container.
func (s *Server) radianceSwitched(was, now bool) {
	if was == now {
		return
	}
	go func() {
		s.radianceSwitchMu.Lock()
		defer s.radianceSwitchMu.Unlock()
		if s.radianceSwitchFn != nil {
			s.radianceSwitchFn(now)
			return
		}
		if !now {
			if s.radConvertRunner != nil {
				if activeID, _ := s.radConvertRunner.Status(); activeID != "" {
					_ = s.radConvertRunner.Cancel(activeID)
				}
			}
			if s.radianceMgr != nil && s.engine != nil {
				if err := s.radianceMgr.StopAll(context.Background()); err != nil {
					slog.Warn("stop Radiance instances", "error", err)
				}
			}
			return
		}
		s.startRadiance(false)
	}()
}

// --- routing ---

// upstream is where a request for a model name goes past the router: an
// external endpoint, a Radiance instance or a Basalt instance.
type upstream struct {
	// Kind is upstreamEndpoint, upstreamRadiance or upstreamBasalt.
	Kind string
	// ID is the endpoint's or the instance's.
	ID      string
	BaseURL string
	APIKey  string
	// NotReady, when set, is the 503 answer: the instance is starting
	// (Loading) or not running.
	NotReady string
	Loading  bool
}

// Target is the upstream's name in the traffic viewer and messages:
// "endpoint:<id>", "radiance:<id>" or "basalt:<id>".
func (u upstream) Target() string {
	switch u.Kind {
	case upstreamRadiance:
		return radianceKey(u.ID)
	case upstreamBasalt:
		return basaltKey(u.ID)
	}
	return endpointKey(u.ID)
}

// routeTarget returns where a model name goes past the router: an
// enabled endpoint first, then a Radiance instance while Radiance is on,
// then a Basalt instance while Basalt is on.
func (s *Server) routeTarget(model string) (upstream, bool) {
	if ep, ok := s.endpointForModel(model); ok {
		return upstream{Kind: upstreamEndpoint, ID: ep.ID, BaseURL: ep.BaseURL, APIKey: ep.APIKey}, true
	}
	if s.radianceEnabled() {
		if inst, ok := s.radiance.ModelOwner(model); ok {
			u := upstream{Kind: upstreamRadiance, ID: inst.ID, APIKey: inst.APIKey}
			u.setState(s.radianceStatus(inst.ID).State, func() string { return s.radianceBaseURL(inst) })
			return u, true
		}
	}
	if s.basaltEnabled() {
		if inst, ok := s.basalt.ModelOwner(model); ok {
			u := upstream{Kind: upstreamBasalt, ID: inst.ID, APIKey: inst.APIKey}
			u.setState(s.basaltStatus(inst.ID).State, func() string { return s.basaltBaseURL(inst) })
			return u, true
		}
	}
	return upstream{}, false
}

// setState fills in the address of an instance that runs, or the 503
// answer of one that does not.
func (u *upstream) setState(state string, baseURL func() string) {
	switch state {
	case process.StateRunning:
		u.BaseURL = baseURL()
	case process.StateStarting:
		u.Loading = true
		u.NotReady = u.what() + " is loading. Try again in a few minutes."
	default:
		u.NotReady = u.what() + " is not running. Start it on the Server page."
	}
}

// radianceBaseURL is where toolchest reaches a running instance: the
// container's name on the Radiance network, or 127.0.0.1:<port> on a host
// install. Neither needs an engine call.
func (s *Server) radianceBaseURL(inst radiance.Instance) string {
	return s.radianceMgr.BaseURL(inst, s.radianceReach())
}

// radianceReach is the placement that says how toolchest reaches an
// instance: by container name, or on a port of 127.0.0.1.
func (s *Server) radianceReach() radiance.Placement {
	if s.inContainer() {
		return radiance.Placement{Mode: radiance.PlaceContainer}
	}
	return radiance.Placement{Mode: radiance.PlaceHost}
}

// radianceGet sends a GET with the instance's API key to path on its
// server; the caller closes the body.
func (s *Server) radianceGet(ctx context.Context, inst radiance.Instance, path string) (*http.Response, error) {
	return s.radianceMgr.Do(ctx, inst, s.radianceReach(), http.MethodGet, path)
}

// radiancePort gives inst its port on a host install, where each
// instance listens on its own port of 127.0.0.1: raw when it names one,
// else the port it has, else the lowest free port of the generation port
// range. A container install's instances need none: their port is 0.
func (s *Server) radiancePort(inst *radiance.Instance, raw, skipID string) error {
	if s.inContainer() {
		inst.Port = 0
		return nil
	}
	if skipID == "" {
		skipID = inst.ID
	}
	if _, err := s.pickPort(raw, &inst.Port, s.instancePorts("", "", skipID, "")); err != nil {
		return conflictf("%s", capitalize(err.Error()))
	}
	return nil
}

// radianceModels lists the model names of the starting and running
// instances: a starting one's as loading, a running one's with what its
// /v1/models says. An instance that does not answer is left out.
func (s *Server) radianceModels(ctx context.Context) []endpointModel {
	if !s.radianceEnabled() {
		return nil
	}
	var out []endpointModel
	for _, inst := range s.radiance.Instances() {
		state := s.radianceStatus(inst.ID).State
		switch state {
		case process.StateStarting:
			for _, m := range inst.Models {
				out = append(out, endpointModel{Name: m.Name, Kind: upstreamRadiance, Radiance: inst,
					Remote: endpoints.RemoteModel{State: "loading"}, Listed: true})
			}
		case process.StateRunning:
			ep := radianceProbeEndpoint(inst, s.radianceBaseURL(inst))
			st := s.endpointProber.Status(ctx, ep)
			if !st.Reachable() {
				continue
			}
			for _, m := range inst.Models {
				rm, listed := st.Models[m.Name]
				rm.MaxModelLen = s.radianceHeldContext(inst, m, rm.MaxModelLen)
				out = append(out, endpointModel{Name: m.Name, Kind: upstreamRadiance, Radiance: inst, Remote: rm, Listed: listed})
			}
		}
	}
	return out
}

// radianceProbeEndpoint is an instance as the prober sees it, keyed
// "radiance:<id>" so it never meets an endpoint's ID.
func radianceProbeEndpoint(inst radiance.Instance, baseURL string) endpoints.Endpoint {
	ep := endpoints.Endpoint{ID: radianceKey(inst.ID), BaseURL: baseURL, APIKey: inst.APIKey}
	for _, m := range inst.Models {
		ep.Models = append(ep.Models, m.Name)
	}
	return ep
}

// hasRadianceInstances reports whether Radiance is on with any instance.
func (s *Server) hasRadianceInstances() bool {
	return s.radianceEnabled() && len(s.radiance.Instances()) > 0
}

// --- JSON API ---

// radianceInstanceJSON is an instance as the API shows it: no key.
type radianceInstanceJSON struct {
	radiance.Instance
	APIKey string          `json:"api_key,omitempty"`
	Status radiance.Status `json:"status"`
	// Message says how an edit was applied to a running instance; only
	// PUT sets it.
	Message string `json:"message,omitempty"`
}

// radianceInstanceView shows secret-looking Env values masked, as fork
// ExtraEnv is shown; an edit that sends a masked line back keeps the
// stored value (carryStoredFields).
func (s *Server) radianceInstanceView(inst radiance.Instance) radianceInstanceJSON {
	inst.Env = maskEnvLines(inst.Env)
	return radianceInstanceJSON{Instance: inst, Status: s.radianceStatus(inst.ID)}
}

// carryStoredFields gives an edited instance what an edit does not set
// from the stored instance old: the lock (only lock and unlock change
// it), the port (radiancePort then applies a new one), the API key when
// the edit sends none, the values of Env lines sent masked, and the image
// Roll back goes to: the one before this edit.
func carryStoredFields(inst *radiance.Instance, old radiance.Instance) {
	inst.Locked = old.Locked
	inst.Port = old.Port
	if inst.APIKey == "" {
		inst.APIKey = old.APIKey
	}
	if len(inst.Env) > 0 {
		inst.Env = radiance.ParseEnv(config.UnmaskEnvText(strings.Join(inst.Env, "\n"), strings.Join(old.Env, "\n")))
	}
	inst.PrevImage = old.PrevImage
	if inst.Image != old.Image {
		inst.PrevImage = old.Image
	}
}

// writeRadianceError answers a refused Radiance request: 409 for a
// conflict or a read-only store, 404 for an unknown instance, 400
// otherwise.
func writeRadianceError(w http.ResponseWriter, r *http.Request, err error) {
	var conflict *radianceConflict
	code := http.StatusBadRequest
	switch {
	case errors.As(err, &conflict), errors.Is(err, radiance.ErrIDTaken), errors.Is(err, jsonstore.ErrReadOnly):
		code = http.StatusConflict
	case errors.Is(err, radiance.ErrNotFound):
		code = http.StatusNotFound
	}
	if isHTMX(r) {
		http.Error(w, capitalize(err.Error()), code)
		return
	}
	respondJSONStatus(w, code, map[string]string{"error": err.Error()})
}

// radianceAPIReady refuses the API while Radiance is off.
func (s *Server) radianceAPIReady(w http.ResponseWriter, r *http.Request) bool {
	switch {
	case !s.radianceEnabled():
		writeRadianceError(w, r, conflictf(radianceOff+"."))
	default:
		return true
	}
	return false
}

// handleRadianceInstances lists the instances with their status; for
// htmx, the Server page's Radiance section.
func (s *Server) handleRadianceInstances(w http.ResponseWriter, r *http.Request) {
	if isHTMX(r) {
		if s.radianceOn() {
			s.renderRadianceSection(w, r)
		} else {
			respondHTML(w)
		}
		return
	}
	if !s.radianceAPIReady(w, r) {
		return
	}
	out := []radianceInstanceJSON{}
	for _, inst := range s.radiance.Instances() {
		out = append(out, s.radianceInstanceView(inst))
	}
	respondJSON(w, out)
}

// checkRadianceInstance checks what the store cannot: model names other
// things already use, GPUs that exist, and a free port. skipID is the
// instance's existing ID when editing (or renaming), so its own models
// and port do not clash with itself.
func (s *Server) checkRadianceInstance(inst radiance.Instance, skipID string) error {
	if skipID == "" {
		skipID = inst.ID
	}
	for _, m := range inst.Models {
		if what := s.modelNameOwner(m.Name, radianceKey(skipID)); what != "" {
			return conflictf("The model name %q is already %s. Use another name.", m.Name, what)
		}
	}
	if f := s.radianceStillDownloading(inst); f != "" {
		return conflictf("%s is still downloading.", f)
	}
	readings := s.gpuReadings()
	for _, gpu := range inst.GPUs {
		if !slices.ContainsFunc(readings, func(g monitor.GPUInfo) bool { return g.Index == gpu }) {
			return fmt.Errorf("GPU %d does not exist on this host", gpu)
		}
	}
	if inst.Port != 0 {
		if who, ok := s.instancePorts("", "", skipID, "")[inst.Port]; ok {
			return conflictf("Port %d is already used by %s.", inst.Port, who)
		}
	}
	return nil
}

// checkRadianceRename validates renaming oldID to newID.
func (s *Server) checkRadianceRename(oldID, newID string) error {
	if newID == oldID {
		return nil
	}
	if err := radiance.CheckNewID(newID); err != nil {
		return err
	}
	if _, err := s.radiance.Instance(newID); err == nil {
		return conflictf("An instance named %q exists already.", newID)
	}
	if s.radConvert != nil {
		for _, job := range s.radConvert.Jobs() {
			if slices.Contains(job.SuspendedRadianceIDs, oldID) {
				return conflictf("Radiance instance %s is paused by conversion job %s; restore GPUs or finish the job before renaming it.", oldID, job.ID)
			}
		}
	}
	return nil
}

// portText is a port as a form would send it: "" for none.
func portText(port int) string {
	if port == 0 {
		return ""
	}
	return strconv.Itoa(port)
}

func decodeRadianceInstance(r *http.Request) (radiance.Instance, error) {
	var inst radiance.Instance
	dec := json.NewDecoder(http.MaxBytesReader(nil, r.Body, 1<<20))
	if err := dec.Decode(&inst); err != nil {
		return inst, fmt.Errorf("read the instance: %w", err)
	}
	return inst, nil
}

// handleRadianceAddInstance adds an instance from a JSON body. A new
// instance gets a random API key unless the body has one.
func (s *Server) handleRadianceAddInstance(w http.ResponseWriter, r *http.Request) {
	if !s.radianceAPIReady(w, r) {
		return
	}
	if isHTMX(r) {
		s.handleRadianceSaveForm(w, r, false)
		return
	}
	inst, err := decodeRadianceInstance(r)
	if err == nil {
		raw := portText(inst.Port)
		inst.Port = 0
		err = s.radiancePort(&inst, raw, inst.ID)
	}
	if err == nil {
		err = s.checkRadianceInstance(inst, inst.ID)
	}
	if err == nil {
		inst, err = s.radiance.Add(inst)
	}
	if err != nil {
		writeRadianceError(w, r, err)
		return
	}
	respondJSONStatus(w, http.StatusCreated, s.radianceInstanceView(inst))
}

// handleRadianceEditInstance replaces an instance from a JSON body. An
// empty key keeps the stored one. It is checked, saved and applied as the
// dialog does it (runRadianceSave).
func (s *Server) handleRadianceEditInstance(w http.ResponseWriter, r *http.Request) {
	if !s.radianceAPIReady(w, r) {
		return
	}
	if isHTMX(r) {
		s.handleRadianceSaveForm(w, r, true)
		return
	}
	inst, err := decodeRadianceInstance(r)
	oldID := chi.URLParam(r, "id")
	inst.ID = strings.TrimSpace(inst.ID)
	if inst.ID == "" {
		inst.ID = oldID
	}
	var old radiance.Instance
	if err == nil {
		// No port in the body keeps the instance's own.
		if old, err = s.radiance.Instance(oldID); err == nil {
			raw := portText(inst.Port)
			carryStoredFields(&inst, old)
			err = s.radiancePort(&inst, raw, oldID)
		}
	}
	if err == nil {
		err = radiance.Validate(inst)
	}
	if err == nil {
		err = s.checkRadianceRename(oldID, inst.ID)
	}
	var p radiance.Placement
	if err == nil {
		err = s.checkRadianceInstance(inst, oldID)
	}
	if err == nil {
		p, err = s.radiancePlacement(r.Context())
	}
	if err != nil {
		writeRadianceError(w, r, err)
		return
	}
	// The same check, save and apply as the dialog: a running instance
	// reloads its config, or restarts on a new image.
	job := &radianceSaveJob{}
	s.runRadianceSave(job, inst, old, true, p)
	if job.Err != "" {
		writeRadianceError(w, r, errors.New(job.Err))
		return
	}
	saved, err := s.radiance.Instance(inst.ID)
	if err != nil {
		writeRadianceError(w, r, err)
		return
	}
	view := s.radianceInstanceView(saved)
	view.Message = job.Message
	if job.AskRestart {
		view.Message = "Saved. Restart the instance to apply the change."
	}
	respondJSON(w, view)
}

// handleRadianceDeleteInstance removes a stopped instance and its config
// folder.
func (s *Server) handleRadianceDeleteInstance(w http.ResponseWriter, r *http.Request) {
	if !s.radianceAPIReady(w, r) {
		return
	}
	id := chi.URLParam(r, "id")
	if s.radianceActive(id) {
		writeRadianceError(w, r, conflictf("Radiance instance %s is running; stop it first.", id))
		return
	}
	if err := s.radiance.Delete(id); err != nil {
		writeRadianceError(w, r, err)
		return
	}
	if err := radiance.RemoveConfigDir(s.cfgCopy().DataDir, id); err != nil {
		slog.Warn("remove Radiance config folder", "instance", id, "error", err)
	}
	s.forgetRadiance(id)
	if isHTMX(r) {
		s.radianceChanged(w, r)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// forgetRadiance drops what toolchest keeps outside the store of an
// instance that is deleted or has another name now.
func (s *Server) forgetRadiance(id string) {
	s.endpointProber.ForgetEndpoint(radianceKey(id))
	s.wholeUse.setUserStopped(radianceKey(id), false)
}

// handleRadianceInstanceAction starts, stops, restarts, locks, unlocks
// or rolls back an instance. A start answers 202 once its checks pass; the pull and the
// container start go on in the background, and the status says how they
// went. Roll back swaps the image with the one before it, and replaces a
// running container.
func (s *Server) handleRadianceInstanceAction(w http.ResponseWriter, r *http.Request) {
	if !s.radianceAPIReady(w, r) {
		return
	}
	id := chi.URLParam(r, "id")
	inst, err := s.radiance.Instance(id)
	if err != nil {
		writeRadianceError(w, r, err)
		return
	}
	code := http.StatusOK
	switch action := chi.URLParam(r, "action"); action {
	case "start", "restart":
		if action == "restart" && s.radianceActive(id) {
			if err := s.radianceMgr.Stop(id); err != nil {
				writeRadianceError(w, r, err)
				return
			}
		}
		if err := s.startRadianceAsync(r.Context(), id); err != nil {
			writeRadianceError(w, r, err)
			return
		}
		s.wholeUse.setUserStopped(radianceKey(id), false)
		code = http.StatusAccepted
	case "stop":
		// A request does not wake an instance stopped here.
		s.wholeUse.setUserStopped(radianceKey(id), true)
		if err := s.radianceMgr.Stop(id); err != nil {
			writeRadianceError(w, r, err)
			return
		}
	case "load":
		if err := s.loadRadianceModel(id, r.FormValue("model")); err != nil {
			writeRadianceError(w, r, err)
			return
		}
		w.WriteHeader(http.StatusAccepted)
		return
	case "lock":
		// Its GPUs now stay reserved while it is stopped, so a stopped
		// instance has to find them free. A running one holds them
		// already.
		if !s.radianceActive(id) {
			if err := s.checkRadianceGPUs(inst, false); err != nil {
				writeRadianceError(w, r, err)
				return
			}
		}
		inst.Locked = true
		if _, err := s.radiance.Update(inst); err != nil {
			writeRadianceError(w, r, err)
			return
		}
	case "unlock":
		inst.Locked = false
		if _, err := s.radiance.Update(inst); err != nil {
			writeRadianceError(w, r, err)
			return
		}
	case "rollback":
		if inst.PrevImage == "" {
			writeRadianceError(w, r, errRadianceNoPrev)
			return
		}
		inst.Image, inst.PrevImage = inst.PrevImage, inst.Image
		if inst, err = s.radiance.Update(inst); err != nil {
			writeRadianceError(w, r, err)
			return
		}
		if s.radianceActive(id) {
			p, err := s.radiancePlacement(r.Context())
			if err == nil {
				err = s.radianceMgr.RestartAsync(inst, p, s.gpuReadings())
			}
			if err != nil {
				writeRadianceError(w, r, err)
				return
			}
		}
	default:
		http.Error(w, "unknown action "+action, http.StatusNotFound)
		return
	}
	if isHTMX(r) {
		s.radianceChanged(w, r)
		return
	}
	inst, _ = s.radiance.Instance(id)
	respondJSONStatus(w, code, s.radianceInstanceView(inst))
}

// radianceLoadTimeout bounds a load started from the Available Models
// card. GLM-5.3-Flash takes about four minutes; a slow disk takes longer.
const radianceLoadTimeout = 30 * time.Minute

// loadRadianceModel asks a running instance to load one of its models
// now, as a request for it would, and returns at once: the load goes on
// in the background. The load counts as a request in flight, so idle stop
// and room-making leave the instance alone while it runs.
func (s *Server) loadRadianceModel(id, model string) error {
	inst, err := s.radiance.Instance(id)
	if err != nil {
		return err
	}
	if !slices.ContainsFunc(inst.Models, func(m radiance.ModelEntry) bool { return m.Name == model }) {
		return conflictf("Radiance instance %s has no model %q", id, model)
	}
	if s.radianceStatus(id).State != process.StateRunning {
		return conflictf("Radiance instance %s is not running. Start it on the Server page", id)
	}
	p, err := s.radiancePlacement(context.Background())
	if err != nil {
		return err
	}
	end, notReady, _ := s.enterWhole(context.Background(), s.radianceWhole(inst))
	if notReady != "" {
		end()
		return conflictf("%s", notReady)
	}
	s.endpointProber.Forget(radianceKey(id))
	go func() {
		defer end()
		ctx, cancel := context.WithTimeout(context.Background(), radianceLoadTimeout)
		defer cancel()
		slog.Info("loading a Radiance model", "instance", id, "model", model)
		if err := s.radianceMgr.LoadModel(ctx, inst, p, model); err != nil {
			slog.Warn("could not load a Radiance model", "instance", id, "model", model, "error", err)
		}
		s.endpointProber.Forget(radianceKey(id))
	}()
	return nil
}

// startRadianceAsync checks a start, then starts the instance in the
// background; the state is starting when it returns.
func (s *Server) startRadianceAsync(ctx context.Context, id string) error {
	st, err := s.prepareRadianceStart(ctx, id)
	if err != nil || st == nil {
		return err
	}
	return s.radianceMgr.StartAsync(st.inst, st.placement, s.gpuReadings())
}
