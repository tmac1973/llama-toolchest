package api

import (
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"github.com/go-chi/chi/v5"
	"github.com/tmac1973/llama-toolchest/internal/builder"
	"github.com/tmac1973/llama-toolchest/internal/config"
	"github.com/tmac1973/llama-toolchest/internal/forks"
	"github.com/tmac1973/llama-toolchest/internal/generation"
	"github.com/tmac1973/llama-toolchest/internal/models"
	"github.com/tmac1973/llama-toolchest/internal/process"
)

// forkInstanceView is one fork instance as the API reports it.
type forkInstanceView struct {
	forks.Instance
	State string `json:"state"`
	Error string `json:"error,omitempty"`
}

// maskEnvLines returns NAME=value lines with secret-looking values
// replaced by config.EnvSecretMask, as the runtime env is shown.
func maskEnvLines(lines []string) []string {
	if len(lines) == 0 {
		return lines
	}
	return strings.Split(config.MaskEnvText(strings.Join(lines, "\n")), "\n")
}

func (s *Server) forkInstanceViews(store *forks.Store) []forkInstanceView {
	var out []forkInstanceView
	for _, inst := range store.Instances() {
		if !s.forkOn(inst.ForkID) {
			continue
		}
		st := s.forkMgr.Status(inst.ID)
		inst.ExtraEnv = maskEnvLines(inst.ExtraEnv)
		out = append(out, forkInstanceView{Instance: inst, State: string(st.State), Error: st.Error})
	}
	return out
}

func (s *Server) handleForkInstances(w http.ResponseWriter, r *http.Request) {
	store := s.forkStore(w)
	if store == nil {
		return
	}
	if !isHTMX(r) {
		respondJSON(w, s.forkInstanceViews(store))
		return
	}
	rows := s.forkRows(store)
	// ?fork= keeps one fork's instances: each fork has its own tab.
	if fork := r.URL.Query().Get("fork"); fork != "" {
		var kept []forkRow
		for _, row := range rows {
			if row.ForkID == fork {
				kept = append(kept, row)
			}
		}
		rows = kept
	}
	respondHTML(w)
	s.renderPartial(w, "fork_instances_table", rows)
}

// forkInstanceFromForm reads an instance's fields from the form into
// inst, checking what depends on this host: the fork, its model set, the
// build, the GPUs, the extra arguments and the environment lines. The
// port is set by forkPortFromForm. On an error it returns the HTTP status.
func (s *Server) forkInstanceFromForm(r *http.Request, store *forks.Store, inst *forks.Instance) (int, error) {
	if err := r.ParseForm(); err != nil {
		return http.StatusBadRequest, fmt.Errorf("invalid form: %w", err)
	}
	f, ok := findFork(r.FormValue("fork"))
	if !ok {
		return http.StatusBadRequest, errors.New("choose a fork")
	}
	if !s.forkOn(f.ID) {
		return http.StatusBadRequest, fmt.Errorf("the %s fork is switched off in Settings", f.Name)
	}
	inst.ForkID = f.ID
	// The model field is a set ID, or "model:<id>" for a router chat
	// model. A form without one gets the fork's first set, so API
	// clients that predate sets keep working.
	setID := strings.TrimSpace(r.FormValue("set"))
	inst.SetID, inst.ModelID = "", ""
	if modelID, ok := strings.CutPrefix(setID, forkRouterModelPrefix); ok {
		if !f.AnyModel {
			return http.StatusBadRequest, fmt.Errorf("%s runs only its own model sets", f.Name)
		}
		if _, err := s.forkRouterModel(modelID); err != nil {
			return http.StatusBadRequest, err
		}
		inst.ModelID = modelID
	} else {
		if setID == "" && len(f.Sets) > 0 {
			setID = f.Sets[0].ID
		}
		if _, ok := f.Set(setID); !ok {
			return http.StatusBadRequest, fmt.Errorf("choose a model set of %s", f.Name)
		}
		inst.SetID = setID
	}
	// The store checks the preset against the set.
	inst.Preset, inst.Headless = "", false
	if inst.SetID != "" {
		inst.Preset = strings.TrimSpace(r.FormValue("preset"))
		inst.Headless = inst.Preset != "" && (r.FormValue("headless") == "on" || r.FormValue("headless") == "true")
	}
	buildID := r.FormValue("build")
	if buildID != "" {
		if b := s.resolveForkBuild(f.ID, buildID); b == nil || b.ID != buildID {
			return http.StatusBadRequest, fmt.Errorf("build %s is not a successful %s build; choose another build or Newest", buildID, f.Name)
		}
	}
	inst.BuildID = buildID
	gpu, err := strconv.Atoi(r.FormValue("gpu"))
	if err != nil || gpu < 0 {
		return http.StatusBadRequest, errors.New("choose a GPU")
	}
	inst.GPU, inst.ExtraGPUs = gpu, nil
	// second_gpu is empty for an instance on one GPU.
	if raw := strings.TrimSpace(r.FormValue("second_gpu")); raw != "" {
		second, err := strconv.Atoi(raw)
		if err != nil || second < 0 {
			return http.StatusBadRequest, fmt.Errorf("second GPU %q is not a GPU number", raw)
		}
		if f.GPULimit() < 2 {
			return http.StatusBadRequest, fmt.Errorf("%s runs on one GPU only", f.Name)
		}
		if second == gpu {
			return http.StatusBadRequest, errors.New("choose a second GPU that is not the first one")
		}
		inst.ExtraGPUs = []int{second}
	}
	if gpus := s.monitor.Current().GPU; len(gpus) > 0 {
		for _, g := range inst.GPUs() {
			if g >= len(gpus) {
				return http.StatusBadRequest, fmt.Errorf("this machine has no GPU %d", g)
			}
		}
	}
	args, err := generation.ValidateExtraArgs(r.FormValue("extra_args"))
	if err != nil {
		return http.StatusBadRequest, err
	}
	inst.ExtraArgs = args
	// The form shows secret-looking values masked; a masked line keeps
	// the instance's stored value.
	submitted := config.UnmaskEnvText(r.FormValue("extra_env"), strings.Join(inst.ExtraEnv, "\n"))
	inst.ExtraEnv = nil
	for _, line := range strings.Split(submitted, "\n") {
		if line = strings.TrimSpace(line); line != "" {
			inst.ExtraEnv = append(inst.ExtraEnv, line)
		}
	}
	if err := forks.CheckEnv(inst.ExtraEnv); err != nil {
		return http.StatusBadRequest, err
	}
	inst.AutoStart = r.FormValue("auto_start") == "on" || r.FormValue("auto_start") == "true"
	inst.Decensor = f.Decensor && (r.FormValue("decensor") == "on" || r.FormValue("decensor") == "true")
	// A second GPU is saved with the switch on. Start refuses that pair;
	// dropping the switch here would clear it on every save of a two-GPU
	// instance.
	inst.HRX = f.HRX && (r.FormValue("hrx") == "on" || r.FormValue("hrx") == "true")
	idle, err := idleStopFromForm(r.FormValue("idle_stop_min"))
	if err != nil {
		return http.StatusBadRequest, err
	}
	inst.IdleStopMin = idle
	return 0, nil
}

// forkDecensorDir is where fork instances keep their --decensor maps:
// one small file per model, made on the first start with refusal
// removal on.
func (s *Server) forkDecensorDir() string {
	return filepath.Join(s.cfgCopy().DataDir, "cache", "fork-decensor")
}

// forkRouterModelPrefix marks a router chat model in the instance form's
// model field ("model:<registry ID>").
const forkRouterModelPrefix = "model:"

// forkRouterModel returns a router model a fork instance can run: a
// downloaded chat model that is not one of the app's helper models.
func (s *Server) forkRouterModel(id string) (*models.Model, error) {
	m, err := s.registry.Get(id)
	if err != nil || m.HelperRole || m.Kind() != models.KindChat {
		return nil, fmt.Errorf("%s is not a downloaded chat model; choose another model in the instance", id)
	}
	return m, nil
}

// forkLaunchModel is what an instance launches: its downloaded set, or
// its router model's file and vision projector with the fork's options
// for any model. The set is nil for a router model.
func (s *Server) forkLaunchModel(f forks.Fork, inst forks.Instance) (forks.Model, *forks.SetSpec, string, error) {
	if inst.ModelID != "" {
		m, err := s.forkRouterModel(inst.ModelID)
		if err != nil {
			return forks.Model{}, nil, "", err
		}
		model := forks.Model{Path: m.FilePath, Args: f.AnyModelArgs}
		if cfg, err := s.registry.GetConfig(m.ID); err == nil && cfg.MmprojPath != "" && !cfg.MmprojDisabled {
			model.MmprojPath = cfg.MmprojPath
		}
		return model, nil, filepath.Dir(m.FilePath), nil
	}
	spec, ok := f.Set(inst.SetID)
	if !ok {
		return forks.Model{}, nil, "", fmt.Errorf("instance %s uses model set %q, which %s does not have", inst.ID, inst.SetID, f.Name)
	}
	set, err := s.forks.ModelSet(f.ID, spec.ID)
	if err != nil {
		return forks.Model{}, nil, "", fmt.Errorf("%s is not fully downloaded yet; download it on Download Models, on the Model sets (Forks) tab", spec.Name)
	}
	set = s.reconcileForkSet(set, spec)
	if !set.Complete {
		return forks.Model{}, nil, "", fmt.Errorf("%s is not fully downloaded yet; download it on Download Models, on the Model sets (Forks) tab", spec.Name)
	}
	return forks.SetModel(spec, set.Dir, s.forkModelsDir()), &spec, set.Dir, nil
}

// instancePorts is portHolders for an instance given by its ID: skipGen,
// skipFork, skipRadiance or skipBasalt ("" for the other kinds).
func (s *Server) instancePorts(skipGen, skipFork, skipRadiance, skipBasalt string) map[int]string {
	return s.portHolders(instanceKey(skipGen, skipFork, skipRadiance, skipBasalt))
}

// instanceKey is the key of the one instance whose ID is not "", and "" when
// there is none.
func instanceKey(gen, fork, radiance, basalt string) string {
	switch {
	case gen != "":
		return genTarget(gen)
	case fork != "":
		return forkKey(fork)
	case radiance != "":
		return radianceKey(radiance)
	case basalt != "":
		return basaltKey(basalt)
	}
	return ""
}

// portHolders maps each port that a generation, fork, Radiance or managed
// instance holds to a label for messages, leaving out the instance being
// saved, which has the key skipKey. Callers leave an instance out by its
// key here, never by comparing labels.
func (s *Server) portHolders(skipKey string) map[int]string {
	used := map[int]string{}
	if s.gen != nil {
		for _, inst := range s.gen.Instances() {
			// A rigging instance has no port.
			if inst.Port != 0 && genTarget(inst.ID) != skipKey {
				used[inst.Port] = inst.ID
			}
		}
	}
	if s.forks != nil {
		for _, inst := range s.forks.Instances() {
			if forkKey(inst.ID) != skipKey {
				used[inst.Port] = inst.ID + " (fork)"
			}
		}
	}
	// A Radiance instance has a port only on a host install.
	if s.radiance != nil {
		for _, inst := range s.radiance.Instances() {
			if inst.Port != 0 && radianceKey(inst.ID) != skipKey {
				used[inst.Port] = inst.ID + " (Radiance)"
			}
		}
	}
	s.managedPorts(used, skipKey)
	return used
}

// forkPortFromForm is portFromForm for a fork instance.
func (s *Server) forkPortFromForm(r *http.Request, inst *forks.Instance) (int, error) {
	return s.portFromForm(r, &inst.Port, "", inst.ID)
}

// portFromForm sets *port from the form's port field, for the generation
// or fork instance skipGen or skipFork ("" for the other kind). Empty
// keeps the instance's port, or gives a new instance the lowest port of
// the generation port range that no generation or fork instance uses. A
// chosen port must be in that range and not used by another instance; the
// instance's own port is always kept, also when the range changed so that
// it is now outside. On an error it returns the HTTP status to send.
func (s *Server) portFromForm(r *http.Request, port *int, skipGen, skipFork string) (int, error) {
	return s.pickPort(r.FormValue("port"), port, s.instancePorts(skipGen, skipFork, "", ""))
}

// pickPort is portFromForm with the asked-for port raw ("" or "0" for any)
// and the ports used by the other instances.
func (s *Server) pickPort(raw string, port *int, used map[int]string) (int, error) {
	cfg := s.cfgCopy()
	start, count := cfg.GenPorts(s.inContainer())
	raw = strings.TrimSpace(raw)
	if raw == "" || raw == "0" {
		if *port != 0 {
			return 0, nil
		}
		for p := start; p < start+count; p++ {
			if _, ok := used[p]; !ok {
				*port = p
				return 0, nil
			}
		}
		return http.StatusConflict, fmt.Errorf("%d–%d: %w; widen the range in Settings, or delete an instance", start, start+count-1, generation.ErrNoPort)
	}
	p, err := strconv.Atoi(raw)
	if err != nil {
		return http.StatusBadRequest, fmt.Errorf("port %q is not a number", raw)
	}
	if p == *port {
		return 0, nil
	}
	if p < start || p >= start+count {
		return http.StatusBadRequest, fmt.Errorf("port %d is outside the generation port range %d–%d", p, start, start+count-1)
	}
	if who, ok := used[p]; ok {
		return http.StatusConflict, fmt.Errorf("port %d is %w (%s)", p, generation.ErrPortUsed, who)
	}
	*port = p
	return 0, nil
}

func (s *Server) handleForkAddInstance(w http.ResponseWriter, r *http.Request) {
	store := s.forkStore(w)
	if store == nil {
		return
	}
	var inst forks.Instance
	if code, err := s.forkInstanceFromForm(r, store, &inst); err != nil {
		http.Error(w, err.Error(), code)
		return
	}
	inst.ID = strings.TrimSpace(r.FormValue("id"))
	// The ID is the model name clients send, so it must not be a name
	// anything else already answers to.
	if what := s.modelNameOwner(inst.ID, ""); what != "" {
		http.Error(w, fmt.Sprintf("The name %q is already %s. Use another name.", inst.ID, what), http.StatusConflict)
		return
	}
	if code, err := s.forkPortFromForm(r, &inst); err != nil {
		http.Error(w, err.Error(), code)
		return
	}
	if err := store.AddInstance(inst); err != nil {
		code := http.StatusBadRequest
		if errors.Is(err, forks.ErrIDTaken) {
			code = http.StatusConflict
		}
		http.Error(w, err.Error(), code)
		return
	}
	// The event names the fork, so the Server page can open its tab (a
	// fork's first instance gives it one).
	if isHTMX(r) {
		if b, err := json.Marshal(map[string]any{"forkInstancesChanged": map[string]string{"fork": inst.ForkID}}); err == nil {
			w.Header().Set("HX-Trigger", string(b))
		}
	}
	s.handleForkInstances(w, r)
}

func (s *Server) handleForkEditInstance(w http.ResponseWriter, r *http.Request) {
	store := s.forkStore(w)
	if store == nil {
		return
	}
	inst, ok := s.forkInstance(w, r, store)
	if !ok {
		return
	}
	if s.forkMgr.IsActive(inst.ID) {
		http.Error(w, "stop the instance before editing it", http.StatusConflict)
		return
	}
	if code, err := s.forkInstanceFromForm(r, store, &inst); err != nil {
		http.Error(w, err.Error(), code)
		return
	}
	if code, err := s.forkPortFromForm(r, &inst); err != nil {
		http.Error(w, err.Error(), code)
		return
	}
	if err := store.UpdateInstance(inst); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	s.forkInstancesChanged(w, r)
}

func (s *Server) handleForkDeleteInstance(w http.ResponseWriter, r *http.Request) {
	store := s.forkStore(w)
	if store == nil {
		return
	}
	inst, ok := s.forkInstance(w, r, store)
	if !ok {
		return
	}
	if deleteStoppedInstance(w, s.forkMgr.Instances, inst.ID, store.DeleteInstance) {
		// A new instance with this name must not inherit the user's stop.
		s.wholeUse.setUserStopped(forkKey(inst.ID), false)
		s.forkInstancesChanged(w, r)
	}
}

// forkInstance reads the {id} instance, writing a 404 when it is unknown
// or its fork is switched off.
func (s *Server) forkInstance(w http.ResponseWriter, r *http.Request, store *forks.Store) (forks.Instance, bool) {
	return urlInstance(w, r, func(id string) (forks.Instance, error) {
		inst, err := store.Instance(id)
		if err == nil && !s.forkOn(inst.ForkID) {
			err = fmt.Errorf("fork instance %q: the %s fork is switched off in Settings", id, forkName(inst.ForkID))
		}
		return inst, err
	})
}

// forkStartResult is a start's answer: the needs the host falls short of
// (the start goes on regardless) and the instance's state.
type forkStartResult struct {
	Warnings []string `json:"warnings,omitempty"`
	State    string   `json:"state"`
}

func (s *Server) handleForkInstanceAction(w http.ResponseWriter, r *http.Request) {
	store := s.forkStore(w)
	if store == nil {
		return
	}
	inst, ok := s.forkInstance(w, r, store)
	if !ok {
		return
	}
	var res forkStartResult
	switch chi.URLParam(r, "action") {
	case "start":
		warnings, err := s.startForkInstance(inst.ID)
		if err != nil {
			code := http.StatusBadRequest
			var busy *forkGPUBusyError
			if errors.As(err, &busy) {
				code = http.StatusConflict
			}
			http.Error(w, err.Error(), code)
			return
		}
		res.Warnings = warnings
		s.forkNotes.set(inst.ID, warnings)
		s.wholeUse.setUserStopped(forkKey(inst.ID), false)
	case "stop":
		// A request does not wake an instance stopped here.
		s.wholeUse.setUserStopped(forkKey(inst.ID), true)
		if err := s.forkMgr.Stop(inst.ID); err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		s.forkNotes.set(inst.ID, nil)
	case "lock":
		// Its GPUs now stay reserved while it is stopped, so a stopped
		// instance has to find them free.
		if !s.forkMgr.IsActive(inst.ID) {
			var held []string
			for _, gpu := range inst.GPUs() {
				if busy := s.gpuOccupants(gpu, inst.ID, "", "", false); len(busy) > 0 {
					held = append(held, fmt.Sprintf("GPU %d holds %s.", gpu, strings.Join(busy, ", ")))
				}
			}
			if len(held) > 0 {
				http.Error(w, strings.Join(held, " ")+" A locked instance keeps its GPUs whole; unload or stop them first.", http.StatusConflict)
				return
			}
		}
		inst.Locked = true
		if err := store.UpdateInstance(inst); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
	case "unlock":
		inst.Locked = false
		if err := store.UpdateInstance(inst); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
	default:
		http.Error(w, "unknown action", http.StatusNotFound)
		return
	}
	res.State = string(s.forkMgr.Status(inst.ID).State)
	if isHTMX(r) {
		// The card's table, with the start's warnings under the state.
		respondHTML(w)
		s.renderPartial(w, "fork_instances_table", s.forkRows(store))
		return
	}
	respondJSON(w, res)
}

func (s *Server) handleForkInstanceLogs(w http.ResponseWriter, r *http.Request) {
	if s.forkStore(w) == nil {
		return
	}
	streamInstanceLogs(w, r, s.forkMgr.Instances)
}

// forkInstancesChanged answers a change with the instance list, and tells
// htmx pages to refresh it.
func (s *Server) forkInstancesChanged(w http.ResponseWriter, r *http.Request) {
	instancesChanged(w, r, "forkInstancesChanged", s.handleForkInstances)
}

// forkGPUBusyError is a start refused because something else is on one
// of the instance's GPUs.
type forkGPUBusyError struct{ msg string }

func (e *forkGPUBusyError) Error() string { return e.msg }

// gpuOccupants is gpuHolders for the start of an instance given by its ID:
// skipFork, skipRadiance or skipBasalt ("" for the other kinds).
func (s *Server) gpuOccupants(gpu int, skipFork, skipRadiance, skipBasalt string, skipIdleLLMs bool) []string {
	return s.gpuHolders(gpu, instanceKey("", skipFork, skipRadiance, skipBasalt), skipIdleLLMs)
}

// gpuHolders names what holds memory on a GPU, for a fork, Radiance or
// managed start: the router's loaded models planned there, generation
// instances that run or reserve memory there, and fork, Radiance and
// managed instances starting or running there. skipKey is the key of the
// instance being started. With skipIdleLLMs, loaded router models that no
// request uses are left out: a Radiance or managed start unloads them.
func (s *Server) gpuHolders(gpu int, skipKey string, skipIdleLLMs bool) []string {
	var out []string
	if s.process != nil && s.process.IsRunning() {
		room := models.RoomOf(s.idleHardware())
		if list, err := s.process.ListModels(); err == nil {
			for _, rm := range list {
				if rm.Status.Value != "loaded" && rm.Status.Value != "loading" {
					continue
				}
				m, cfg := s.resolveRouterModel(rm)
				if m == nil || cfg == nil {
					continue
				}
				if skipIdleLLMs && rm.Status.Value == "loaded" && !s.llmUse.busy(m.ID) {
					continue
				}
				if models.CardLoadsMiB(m, cfg, room.For(m, cfg))[gpu] > 0 {
					out = append(out, m.ID+" (router)")
				}
			}
		}
	}
	out = append(out, s.genOccupants(gpu)...)
	if s.forks != nil {
		for _, inst := range s.forks.Instances() {
			if forkKey(inst.ID) != skipKey && slices.Contains(inst.GPUs(), gpu) && s.forkHolds(inst) {
				out = append(out, inst.ID+" (fork)")
			}
		}
	}
	out = append(out, s.radianceGPUOccupants(gpu, skipKey)...)
	return append(out, s.managedGPUOccupants(gpu, skipKey)...)
}

// genOccupants names the generation instances that hold gpu. A stopped
// instance holds its GPU only when its reservation counts while stopped:
// always with auto-evict off, and with it on only when the instance is
// locked (kept running). With auto-evict on, an unlocked one reserves
// only while it runs, and a whole-GPU reservation then keeps it from
// starting.
func (s *Server) genOccupants(gpu int) []string {
	if !s.genEnabled() || s.genMgr == nil {
		return nil
	}
	var out []string
	evict := s.genEvictOn()
	for _, inst := range s.gen.Instances() {
		if inst.GPU != gpu {
			continue
		}
		// "Stop it" does not help with one that is stopped, so its name
		// says what does.
		switch {
		case s.genMgr.IsActive(inst.ID):
			out = append(out, inst.Name+" (generation)")
		case inst.Enabled && !evict:
			out = append(out, inst.Name+" (generation, stopped, but its memory stays reserved: disable it, or turn on eviction in Settings)")
		case inst.Enabled && inst.KeepRunning:
			out = append(out, inst.Name+" (generation, stopped, but its memory stays reserved: unlock it)")
		}
	}
	return out
}

// forkHolds reports whether a fork instance holds its GPUs: while it
// starts or runs, and while it is locked, stopped or not, as long as its
// fork is on.
func (s *Server) forkHolds(inst forks.Instance) bool {
	if s.forkMgr != nil && s.forkMgr.IsActive(inst.ID) {
		return true
	}
	return inst.Locked && s.forkOn(inst.ForkID)
}

// forkHostInfo describes this host for a fork's needs: RAM, AVX2 and the
// architectures of the GPUs. Disk space is left out: it only matters for
// the download, which is done by the time an instance starts.
func (s *Server) forkHostInfo(gpus []int, backend string) forks.HostInfo {
	if s.testForkHostInfo != nil {
		info := *s.testForkHostInfo
		info.Backend = backend
		return info
	}
	info := forks.HostInfo{Backend: backend}
	if s.monitor != nil {
		m := s.monitor.Current()
		info.RAMGiB = m.Memory.TotalMiB / 1024
		for _, gpu := range gpus {
			arch := ""
			for _, g := range m.GPU {
				if g.Index == gpu {
					arch = g.Arch
				}
			}
			info.GPUArchs = append(info.GPUArchs, arch)
		}
	}
	if raw, err := os.ReadFile("/proc/cpuinfo"); err == nil {
		info.AVX2Known = true
		info.AVX2 = strings.Contains(string(raw), " avx2")
	}
	return info
}

// startForkInstance starts a fork instance after its checks. Every start
// goes through here (the button and auto-start). It returns the needs the
// host falls short of, which do not stop the start.
func (s *Server) startForkInstance(id string) ([]string, error) {
	inst, err := s.onForkInstance(id)
	if err != nil {
		return nil, err
	}
	if s.forkMgr.IsActive(id) {
		return nil, nil
	}
	f, ok := findFork(inst.ForkID)
	if !ok {
		return nil, fmt.Errorf("instance %s uses fork %q, which this toolchest does not know", id, inst.ForkID)
	}
	model, spec, workDir, err := s.forkLaunchModel(f, inst)
	if err != nil {
		return nil, err
	}
	build := s.resolveForkBuild(f.ID, inst.BuildID)
	if build == nil {
		return nil, fmt.Errorf("there is no successful %s build; build one on the Builds page", f.Name)
	}
	backend, err := generation.BuildBackend(*build)
	if err != nil {
		return nil, err
	}
	if err := generation.CheckGPUVendor(backend, s.monitor.GPUVendor()); err != nil {
		return nil, err
	}
	var held []string
	for _, gpu := range inst.GPUs() {
		if busy := s.gpuOccupants(gpu, id, "", "", false); len(busy) > 0 {
			held = append(held, fmt.Sprintf("GPU %d holds %s.", gpu, strings.Join(busy, ", ")))
		}
	}
	if len(held) > 0 {
		return nil, &forkGPUBusyError{msg: strings.Join(held, " ") + " A fork instance uses each of its GPUs whole; unload or stop them first."}
	}
	warnings := forks.CheckNeeds(f, spec, s.forkHostInfo(inst.GPUs(), backend))
	if err := f.HRXReady(inst, backend, len(inst.GPUs())); err != nil {
		return nil, err
	}
	if inst.HRX {
		dataDir := s.cfgCopy().DataDir
		spec, err := forks.ReadHRXSpec(filepath.Dir(build.BinaryPath))
		if err != nil {
			return nil, fmt.Errorf("this Avalon build has no HRX release from its installer; build Avalon again: %w", err)
		}
		if err := installForkHRX(dataDir, spec); err != nil {
			return nil, err
		}
		if err := forks.BinarySupportsHRX(build.BinaryPath); err != nil {
			return nil, err
		}
		model.HRXLib = forks.HRXPath(dataDir, spec)
	}

	env := process.BuildEnv(filepath.Dir(build.BinaryPath), nil)
	// The GPU selector and the instance's own lines must not follow
	// BuildEnv's "inherited wins" rule: a stray HIP_VISIBLE_DEVICES around
	// toolchest would put the instance on the wrong GPU.
	var devices []int
	for _, gpu := range inst.GPUs() {
		devices = append(devices, models.BackendDeviceIndex(backend, gpu))
	}
	ids := make([]string, len(devices))
	if s.monitor != nil {
		byIndex := map[int]string{}
		for _, g := range s.monitor.Current().GPU {
			byIndex[g.Index] = g.UniqueID
		}
		for i, gpu := range inst.GPUs() {
			ids[i] = byIndex[gpu]
		}
	}
	for _, line := range forks.Env(model, inst, backend, devices, ids) {
		name, value, _ := strings.Cut(line, "=")
		env = builder.SetEnv(env, name, value)
	}
	if inst.Decensor {
		// In the data folder, so a container keeps the maps.
		model.DecensorDir = s.forkDecensorDir()
		if err := os.MkdirAll(model.DecensorDir, 0o755); err != nil {
			return nil, fmt.Errorf("making the folder for refusal removal maps: %w", err)
		}
	}
	if err := s.applyDraftVocab(&model, spec, inst, build); err != nil {
		return nil, err
	}
	cfg := process.SupervisorConfig{
		Name:          forkKey(inst.ID),
		BinaryPath:    build.BinaryPath,
		Args:          forks.Args(model, inst),
		Env:           env,
		WorkDir:       workDir,
		HealthURL:     inst.BaseURL() + "/health",
		HealthTimeout: forks.StartTimeout,
	}
	if err := s.forkMgr.Start(inst.ID, cfg); err != nil {
		return warnings, err
	}
	for _, w := range warnings {
		slog.Warn("fork instance started on a host short of its needs", "instance", id, "warning", w)
	}
	return warnings, nil
}

// forkSwitches is which curated forks cfg switches on, by fork ID.
func forkSwitches(cfg *config.Config) map[string]bool {
	out := map[string]bool{}
	for _, f := range curatedForks() {
		out[f.ID] = cfg.ForkOn(f.ID)
	}
	return out
}

// forksSwitched follows the llama.cpp forks switches, before (was) and
// after (now) a save, as forkSwitches gives them: a fork switched off has
// its instances stopped, and a fork switched on has its auto-start ones
// started. In the background: a stop can wait for a server to exit, and a
// start for a long model load.
func (s *Server) forksSwitched(was, now map[string]bool) {
	var off, on []string
	for id, wasOn := range was {
		switch {
		case wasOn && !now[id]:
			off = append(off, id)
		case !wasOn && now[id]:
			on = append(on, id)
		}
	}
	if len(off) > 0 && s.forkMgr != nil && s.forks != nil {
		go func() {
			s.forkSwitchMu.Lock()
			defer s.forkSwitchMu.Unlock()
			for _, inst := range s.forks.Instances() {
				if slices.Contains(off, inst.ForkID) {
					_ = s.forkMgr.Stop(inst.ID)
				}
			}
		}()
	}
	if len(on) > 0 {
		go func() {
			s.forkSwitchMu.Lock()
			defer s.forkSwitchMu.Unlock()
			if s.forkAutoStartFn != nil {
				s.forkAutoStartFn()
				return
			}
			s.autoStartForkInstancesOf(false, on)
		}()
	}
}

// autoStartForkInstances starts every fork instance set to start with
// toolchest, one after another. When the router is auto-starting too, it
// waits until the router is running or has failed, so the router's GPU
// use is known to the busy-GPU check.
func (s *Server) autoStartForkInstances(afterRouter bool) {
	s.autoStartForkInstancesOf(afterRouter, nil)
}

// autoStartForkInstancesOf is autoStartForkInstances for the instances of
// the given forks only; nil means every fork that is on.
func (s *Server) autoStartForkInstancesOf(afterRouter bool, forkIDs []string) {
	if !s.forksEnabled() {
		return
	}
	var ids []string
	for _, inst := range s.forkInstances() {
		if inst.AutoStart && (forkIDs == nil || slices.Contains(forkIDs, inst.ForkID)) {
			ids = append(ids, inst.ID)
		}
	}
	s.autoStartInstances("fork", afterRouter, ids, func(id string) error {
		warnings, err := s.startForkInstance(id)
		if err == nil {
			s.forkNotes.set(id, warnings)
		}
		return err
	})
}

// forkVRAM adds the fork instances that hold their GPUs (forkHolds:
// starting, running or locked) to the per-GPU reservations: each one
// reserves each of its GPUs whole, and is never stopped to make room.
// exclude is left out.
func (s *Server) forkVRAM(out map[int]*genVRAM, exclude string) {
	if !s.forksEnabled() || s.forkMgr == nil {
		return
	}
	for _, inst := range s.forks.Instances() {
		if inst.ID == exclude || !s.forkHolds(inst) {
			continue
		}
		// The process's memory is one number for all its GPUs; on two it
		// is split evenly, which is close enough under a whole-GPU hold.
		gpus := inst.GPUs()
		using := 0
		if pid := s.forkMgr.PID(inst.ID); pid > 0 {
			using, _ = s.genProcVRAM.read(pid)
		}
		using /= len(gpus)
		for _, gpu := range gpus {
			s.reserveWholeGPU(out, gpu, using, wholeGPUName(inst.ID, "fork"))
		}
	}
}

// gpuTotalMiB is a GPU's memory, from the test hardware or the monitor;
// 0 when unknown. Not from hardware(), which counts the reservations and
// so calls back into genVRAM.
func (s *Server) gpuTotalMiB(gpu int) int {
	for _, g := range s.machine().GPUs {
		if g.Index == gpu {
			return g.VRAMTotalMiB
		}
	}
	return 0
}

// machine is the hardware as found, without reservations or margins: the
// test hardware, or the monitor's last reading of the GPUs' memory and
// the RAM. Empty when neither is there.
func (s *Server) machine() models.Hardware {
	if s.testHardware != nil {
		return *s.testHardware
	}
	if s.monitor == nil {
		return models.Hardware{}
	}
	m := s.monitor.Current()
	hw := models.Hardware{RAMTotalMiB: m.Memory.TotalMiB}
	for _, g := range m.GPU {
		hw.GPUs = append(hw.GPUs, models.GPUSpec{Index: g.Index, Name: g.Name, VRAMTotalMiB: g.VRAMTotalMiB, IsIGPU: g.IsIGPU, SharesRAM: g.SharesRAM})
	}
	return hw
}
