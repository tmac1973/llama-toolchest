package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/tmac1973/llama-toolchest/internal/models"
	"github.com/tmac1973/llama-toolchest/internal/process"
)

// parseOptionalFloat returns a *float64 if s is non-empty and valid, else nil.
func parseOptionalFloat(s string) *float64 {
	s = strings.TrimSpace(s)
	if s == "" {
		return nil
	}
	v, err := strconv.ParseFloat(s, 64)
	if err != nil {
		return nil
	}
	return &v
}

// parseOptionalInt returns a *int if s is non-empty and valid, else nil.
func parseOptionalInt(s string) *int {
	s = strings.TrimSpace(s)
	if s == "" {
		return nil
	}
	v, err := strconv.Atoi(s)
	if err != nil {
		return nil
	}
	return &v
}

// countNonZeroSplit counts the non-zero comma-separated entries in a
// tensor-split string. Used to derive GPU count from legacy configs.
func countNonZeroSplit(s string) int {
	if s == "" {
		return 0
	}
	n := 0
	for _, p := range strings.Split(s, ",") {
		p = strings.TrimSpace(p)
		if p != "" && p != "0" && p != "0.0" {
			n++
		}
	}
	return n
}

// resolveRouterModel finds the registry model (and config) behind a router
// entry, matching the router-section ID first, then each alias. The router's
// primary ID may not equal the registry ID, so both are tried. Shared by
// handlePS and renderLoadedModelsJSON.
func (s *Server) resolveRouterModel(rm process.ModelStatus) (*models.Model, *models.ModelConfig) {
	reg, cfg := s.findModelByAny(rm.ID)
	if reg == nil {
		for _, a := range rm.Aliases {
			if reg, cfg = s.findModelByAny(a); reg != nil {
				break
			}
		}
	}
	return reg, cfg
}

// handlePS returns currently loaded models with resource info, similar to Ollama's /api/ps.
func (s *Server) handlePS(w http.ResponseWriter, r *http.Request) {
	type psModel struct {
		Name        string  `json:"name"`
		Status      string  `json:"status"`
		VRAMEstGB   float64 `json:"vram_est_gb,omitempty"`
		ContextSize int     `json:"context_size,omitempty"`
		Arch        string  `json:"arch,omitempty"`
	}

	var result []psModel

	if s.process.IsRunning() {
		routerModels, err := s.process.ListModels()
		if err == nil {
			for _, rm := range routerModels {
				pm := psModel{
					Name:   rm.ID,
					Status: rm.Status.Value,
				}
				// Enrich with registry metadata if available
				if regModel, cfg := s.resolveRouterModel(rm); regModel != nil {
					pm.Arch = regModel.Arch
					pm.VRAMEstGB = regModel.VRAMEstGB
					if cfg != nil {
						pm.ContextSize = cfg.ContextSize
						pm.VRAMEstGB = models.VRAMEstimateForConfigOn(regModel, cfg, models.DeviceCountForConfig(cfg, len(s.monitor.Current().GPU)))
					}
				}
				result = append(result, pm)
			}
		}
	}

	respondJSON(w, map[string]any{"models": result})
}

// serviceEngine names the inference engine behind the management API.
// vllm-toolchest serves the same API, so clients such as Haruspex read
// this field to tell the two apart. Keep it a short lowercase constant.
const serviceEngine = "llama.cpp"

// serviceStatusResponse is the JSON body of GET /api/service/status: the
// router status with the engine name added at the top level.
type serviceStatusResponse struct {
	process.Status
	Engine string `json:"engine"`
}

func (s *Server) handleServiceStatus(w http.ResponseWriter, r *http.Request) {
	status := s.process.GetStatus()

	if isHTMX(r) {
		respondHTML(w)
		s.renderPartial(w, "service_badge", status)
		return
	}

	respondJSON(w, serviceStatusResponse{Status: status, Engine: serviceEngine})
}

// routerBusyWithJob reports whether a benchmark job is currently running
// and therefore driving the router. Interactive start/stop/restart
// refuses rather than fighting it: restarting mid-cell would leave that
// cell measuring something other than what it reports.
//
// Deliberately sourced from the queue rather than from jobEnv's
// ownership flag. That flag is sticky by design — a failed restore
// leaves it set so cleanup knows work is still owed — and using it here
// meant one failed restore locked the user out of starting the router
// at all, with no job to cancel.
func (s *Server) routerBusyWithJob() bool {
	// Both signals, because each is blind alone. The queue's view goes
	// false if the running job's record is deleted mid-run, which would
	// disarm every guard while the job kept driving the router. jobEnv's
	// ownership covers that window — and it can no longer strand the
	// guards, because cleanup releases it unconditionally, including when
	// the restore restart fails.
	if s.jobs != nil {
		if _, running := s.jobs.Status(); running {
			return true
		}
	}
	if env, ok := s.jobEnv(); ok {
		return env.routerOwnedByJob()
	}
	return false
}

func (s *Server) handleServiceStart(w http.ResponseWriter, r *http.Request) {
	if s.routerBusyWithJob() {
		slog.Debug("refused router action: a benchmark job is using the router", "path", r.URL.Path)
		http.Error(w, "a benchmark job is currently running the router — cancel it first", http.StatusConflict)
		return
	}
	if !s.process.IsRunning() {
		if err := s.startRouter(); err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
	}
	s.handleServiceStatus(w, r)
}

// Stop is deliberately NOT guarded against a running job. It is the
// user's only way out of a hung cell holding all the VRAM, and cleanup
// already handles finding the router stopped. Guards belong on the
// actions that *start* the router, because those are the ones that can
// put a cell on the wrong config while it reports another.
func (s *Server) handleServiceStop(w http.ResponseWriter, r *http.Request) {
	if err := s.process.Stop(); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	s.memoryMode.Store(int32(memoryCount))
	// Nothing is live anymore — drop the snapshot so /info falls back to
	// reporting just the configured value.
	s.setRunningConfigs(make(map[string]*models.ModelConfig))
	s.handleServiceStatus(w, r)
}

func (s *Server) handleServiceRestart(w http.ResponseWriter, r *http.Request) {
	if s.routerBusyWithJob() {
		slog.Debug("refused router action: a benchmark job is using the router", "path", r.URL.Path)
		http.Error(w, "a benchmark job is currently running the router — cancel it first", http.StatusConflict)
		return
	}
	// Stop + startRouter rather than process.Restart(): the latter relaunches
	// with the RouterConfig captured at the original Start, so a build
	// switched in the UI between Start and Restart would be ignored. Going
	// through startRouter re-resolves cfg.ActiveBuild and rewrites the
	// preset INI from the current registry state.
	if s.process.IsRunning() {
		if err := s.process.Stop(); err != nil {
			slog.Warn("failed to stop the router before restart", "error", err)
		}
	}
	if err := s.startRouter(); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	s.handleServiceStatus(w, r)
}

func (s *Server) handleServiceLogs(w http.ResponseWriter, r *http.Request) {
	ch := s.process.Subscribe()
	defer s.process.Unsubscribe(ch)
	StreamLines(w, r.Context(), ch, "Router exited")
}

func (s *Server) handleServiceLogsClear(w http.ResponseWriter, r *http.Request) {
	s.process.ClearLogs()
	w.WriteHeader(http.StatusNoContent)
}

// handleLoadedModels returns a list of models known to the router. HTMX
// requests get an HTML fragment for the server page; everything else gets
// a JSON payload suitable for programmatic clients.
func (s *Server) handleLoadedModels(w http.ResponseWriter, r *http.Request) {
	if isHTMX(r) {
		s.renderLoadedModelsHTML(w)
		return
	}
	s.renderLoadedModelsJSON(w)
}

// renderLoadedModelsJSON returns the loaded-models list as JSON.
// Each entry surfaces every name a client might use to address the model
// (router section ID, OpenAI public name, registry ID, aliases) so callers
// can correlate with /v1/models without parsing HTML glyphs.
func (s *Server) renderLoadedModelsJSON(w http.ResponseWriter) {
	type loadedModel struct {
		ID           string         `json:"id"`                    // router section ID (the name /models/load accepts)
		Status       string         `json:"status"`                // "loaded", "loading", "unloaded"
		Aliases      []string       `json:"aliases,omitempty"`     // every other name the router will accept
		PublicName   string         `json:"public_name,omitempty"` // canonical OpenAI-style ID (matches /v1/models)
		RegistryID   string         `json:"registry_id,omitempty"` // long internal ID (matches /api/models/)
		Capabilities map[string]any `json:"capabilities,omitempty"`
	}

	out := struct {
		SchemaVersion int           `json:"schema_version"`
		Running       bool          `json:"running"`
		Models        []loadedModel `json:"models"`
	}{SchemaVersion: CapabilitiesSchemaVersion, Models: []loadedModel{}}

	if s.process.IsRunning() {
		out.Running = true
		routerModels, err := s.process.ListModels()
		if err != nil {
			// Debug, not Warn: this fails for a while on every router
			// start, before it answers, and clients poll it.
			slog.Debug("failed to list router models", "error", err)
		}
		for _, rm := range routerModels {
			entry := loadedModel{
				ID:      rm.ID,
				Status:  rm.Status.Value,
				Aliases: rm.Aliases,
			}
			// Find the registry model behind this router entry so we can surface
			// its canonical IDs and capability block. Folding capabilities in
			// here lets a client auto-configure from this single request instead
			// of fanning out to /info per model.
			reg, cfg := s.resolveRouterModel(rm)
			if reg != nil {
				entry.RegistryID = reg.ID
				entry.PublicName = reg.PublicName()
				entry.Capabilities = s.buildCapabilities(reg, cfg)
			}
			out.Models = append(out.Models, entry)
		}
	}

	// Fork instances run beside the router, often while it is stopped,
	// and /v1/chat/completions serves them, so they are listed too.
	// Running is true while the router or any fork instance runs.
	if s.forksEnabled() {
		for _, inst := range s.forkInstances() {
			if status, caps, ok := s.forkLoadedModel(inst); ok {
				out.Models = append(out.Models, loadedModel{ID: inst.ID, Status: status, PublicName: inst.ID, Capabilities: caps})
				out.Running = true
			}
		}
	}

	// Models routed to external endpoints and Radiance instances that
	// answer, with the state they give (Radiance parks and loads its
	// own); a starting instance's models are loading.
	for _, m := range s.upstreamModels(context.Background()) {
		out.Models = append(out.Models, loadedModel{
			ID: m.Name, Status: endpointModelState(m.Remote.State),
			PublicName: m.Name, Capabilities: endpointCapabilities(m),
		})
		out.Running = true
	}

	respondJSON(w, out)
}

// renderLoadedModelsHTML returns the htmx fragment for the server page.
func (s *Server) renderLoadedModelsHTML(w http.ResponseWriter) {
	respondHTML(w)
	if !s.process.IsRunning() {
		return
	}

	routerModels, err := s.process.ListModels()
	if err != nil {
		// Debug, not Warn: the Server page polls this every 5 s, and it
		// fails for a while on every router start, before it answers.
		slog.Debug("failed to list router models", "error", err)
		return
	}
	if len(routerModels) == 0 {
		return
	}

	s.renderPartial(w, "loaded_models", routerModels)
}

func (s *Server) handleServiceLogTabs(w http.ResponseWriter, r *http.Request) {
	// With the native router, logs are combined — no tabs needed.
	// Return empty to hide the tab bar.
	respondHTML(w)
}

func (s *Server) handleServiceHealth(w http.ResponseWriter, r *http.Request) {
	healthy := s.process.CheckHealth()
	respondJSON(w, map[string]bool{"healthy": healthy})
}

// handleActivateModel loads a model via the router.
func (s *Server) handleActivateModel(w http.ResponseWriter, r *http.Request) {
	id := s.registry.ResolveID(chi.URLParam(r, "id"))

	// Third startRouter caller, and the easiest to miss: it fires only
	// when the router happens to be down, which includes the window
	// between Stop and Start inside a job's own restart. Starting there
	// would launch the user's preset under a job, so the cell would
	// measure saved config while reporting the override.
	if s.routerBusyWithJob() {
		slog.Debug("refused router action: a benchmark job is using the router", "path", r.URL.Path)
		http.Error(w, "a benchmark job is currently running the router — cancel it first", http.StatusConflict)
		return
	}

	// The same check as a load on request, before anything starts: the
	// model must fit beside the GPU memory reserved for image and music
	// backends. With eviction on, the backends in the way are stopped, and
	// their GPUs kept until the load is done.
	release := func() {}
	m, _ := s.registry.Get(id)
	if m != nil && s.toolchestMemory() && s.process.IsRunning() {
		// Unloads the idle LLMs in the way first, then backends, and
		// sends the load itself.
		release, err := s.loadLLMWithRoom(r.Context(), m, s.registry.RouterName(id))
		if err != nil {
			http.Error(w, err.Error(), http.StatusInsufficientStorage)
			return
		}
		go func() {
			ctx, cancel := context.WithTimeout(context.Background(), autoLoadTimeout)
			defer cancel()
			if s.waitForModelLoaded(ctx, s.registry.RouterName(id), m) == nil {
				s.restorePromptCache(ctx, m, s.registry.RouterName(id))
			}
			release()
		}()
		if isHTMX(r) {
			s.handleListModels(w, r)
			return
		}
		respondJSON(w, map[string]string{"status": "loading", "model": id})
		return
	}
	if m != nil {
		var err error
		if release, err = s.makeRoomForLLM(r.Context(), m); err != nil {
			http.Error(w, err.Error(), http.StatusInsufficientStorage)
			return
		}
		defer func() {
			go func() {
				ctx, cancel := context.WithTimeout(context.Background(), autoLoadTimeout)
				defer cancel()
				if s.waitForModelLoaded(ctx, s.registry.RouterName(id), m) == nil {
					s.restorePromptCache(ctx, m, s.registry.RouterName(id))
				}
				release()
			}()
		}()
	}

	// Ensure router is running
	if !s.process.IsRunning() {
		if err := s.startRouter(); err != nil {
			http.Error(w, "Failed to start router: "+err.Error(), http.StatusInternalServerError)
			return
		}
		// Same wait as a job's router restart (jobEnv.restartRouter).
		ctx, cancel := context.WithTimeout(r.Context(), 2*time.Minute)
		err := s.process.WaitRunning(ctx)
		cancel()
		if err != nil {
			http.Error(w, "Router did not become ready: "+err.Error(), http.StatusInternalServerError)
			return
		}
	}

	// Try router name, fall back to file path
	routerName := s.registry.RouterName(id)
	s.prepareNgramCacheForLoad(id)
	if err := s.process.LoadModel(routerName); err != nil {
		filePath := s.registry.ModelFilePath(id)
		if filePath == "" || s.process.LoadModel(filePath) != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
	}

	if isHTMX(r) {
		s.handleListModels(w, r)
		return
	}

	respondJSON(w, map[string]string{"status": "loading", "model": id})
}

// handleDeactivateModel unloads a model via the router.
func (s *Server) handleDeactivateModel(w http.ResponseWriter, r *http.Request) {
	id := s.registry.ResolveID(chi.URLParam(r, "id"))

	// Unloading the model a cell is measuring corrupts that measurement,
	// which makes this more disruptive than Activate — it was left
	// unguarded while Activate was not.
	if s.routerBusyWithJob() {
		slog.Debug("refused model action: a benchmark job is using the router", "path", r.URL.Path)
		http.Error(w, "a benchmark job is currently using the router — cancel it first", http.StatusConflict)
		return
	}

	if err := s.process.UnloadModel(s.registry.RouterName(id)); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}

	if isHTMX(r) {
		s.handleListModels(w, r)
		return
	}

	w.WriteHeader(http.StatusNoContent)
}

// routerOptions describes what one particular router start should run.
//
// The zero value means "the user's saved build and config", which is
// what every interactive path wants. A benchmark job passes its own
// build and config explicitly.
//
// This used to be ambient server state that startRouter consulted, and
// that design was the root of a family of bugs: a user hitting Restart
// during a job got the benchmark's config, the job's build selection was
// persisted to disk, and the launch snapshot had to be suppressed by a
// flag. Making it a parameter means an interactive start structurally
// cannot pick up a job's settings.
type routerOptions struct {
	// buildID overrides which build to launch. Empty uses the user's
	// saved selection. Deliberately not persisted: a job's build choice
	// is transient, so a crash mid-job can't rewrite the user's config.
	buildID string
	// overrides substitutes model configs for this start only. Nil uses
	// the user's saved config, written to the normal preset.
	overrides map[string]*models.ModelConfig
	// job is set for a benchmark or Autotune start: the router then runs
	// one model at a time, without the router memory option.
	job bool
}

// startRouter starts the llama-server on the user's saved build and
// config. Interactive callers use this.
func (s *Server) startRouter() error {
	return s.startRouterWith(routerOptions{})
}

// startRouterWith starts the llama-server under the given options.
func (s *Server) startRouterWith(opt routerOptions) error {
	// Read config under the lock: the benchmark queue and the settings
	// handler both write these fields from other goroutines.
	s.cfgMu.Lock()
	buildID := opt.buildID
	if buildID == "" {
		buildID = s.cfg.ActiveBuild
	}
	modelsMax := s.cfg.ModelsMax
	eviction := s.cfg.EffectiveEviction()
	port := s.cfg.LlamaPort
	extraEnv := s.cfg.RuntimeEnvPairs()
	uiAgent := s.cfg.UIAgent
	s.cfgMu.Unlock()
	if kv := s.promptCacheRouterEnv(); kv != "" {
		extraEnv = append(extraEnv, kv)
	}
	models.SetVRAMDraftSharing(process.DraftSharingOn(extraEnv))

	// Find the build binary. Explicit selection wins; otherwise fall back
	// to the successful build with the newest GitRef.
	build := s.resolveBuild(buildID)
	if build == nil || build.BinaryPath == "" {
		return errors.New("no compiled build available — build llama.cpp first")
	}

	if kv := s.vulkanDevicesEnv(buildBackend(build), extraEnv); kv != "" {
		extraEnv = append(extraEnv, kv)
	}

	// A benchmark start writes its substitute config to a separate preset
	// file; everything else regenerates the user's.
	var presetPath string
	var err error
	if opt.overrides != nil {
		presetPath, err = s.registry.WriteBenchPresetINI(opt.overrides, s.targetFor(build))
		if err != nil {
			// Falling back to the saved preset would silently benchmark
			// the wrong config — the exact failure this mechanism exists
			// to prevent. Refuse to start instead.
			return fmt.Errorf("write benchmark preset: %w", err)
		}
	} else {
		presetPath, err = s.registry.WritePresetINI(s.targetFor(build))
		if err != nil {
			slog.Warn("failed to write preset INI", "error", err)
		}
	}

	overridden := make([]string, 0, len(opt.overrides))
	for id := range opt.overrides {
		overridden = append(overridden, id)
	}
	sort.Strings(overridden)

	modelsMax, marginMiB, mode := routerLimits(modelsMax, eviction, opt.job,
		s.targetFor(build).RouterMemoryOption(), s.routerMemoryMarginMiB())

	slog.Info("starting router",
		"build", build.ID,
		"memory", mode.String(),
		"preset", presetPath,
		"for_benchmark", opt.overrides != nil,
		"substitute_configs", overridden,
		"env", extraEnv,
	)

	// Ports are allocated per model instance and reused freely between
	// router runs, so measurements in flight against the old run's ports
	// must not collect the new run's buffers. Done before the start, not
	// after, so there is no window where a spawn line lands on a mapping
	// that is about to be cleared.
	s.memory.Reset()

	if err := s.process.Start(process.RouterConfig{
		BinaryPath:            build.BinaryPath,
		PresetPath:            presetPath,
		ModelsMax:             modelsMax,
		ModelsMemoryMarginMiB: marginMiB,
		UIAgent:               uiAgent && s.targetFor(build).UIAgentOption(),
		Port:                  port,
		ExtraEnv:              extraEnv,
	}); err != nil {
		return err
	}
	s.memoryMode.Store(int32(mode))

	// Record which build is actually serving, so callers can tell the
	// user's saved selection from what a job temporarily launched.
	s.setRunningBuild(build.ID)
	s.noteRouterStart(opt.job, build.ID)

	// Snapshot each model's launch config so /api/models/{id}/info can
	// report live values for restart-requiring fields vs. a subsequent
	// edit. Value-copy (not a shared pointer) because
	// handleUpdateModelConfig mutates the registry's config struct in
	// place.
	//
	// Built from the configs this start actually used, substitutes
	// included. Returning early for override starts left the previous
	// snapshot in place, so /info reported the user's saved values as
	// live while llama-server ran the job's — the same "recorded config
	// is a lie" failure this mechanism exists to prevent.
	snapshot := make(map[string]*models.ModelConfig)
	for _, m := range s.registry.List() {
		if sub, ok := opt.overrides[m.ID]; ok && sub != nil {
			cp := *sub
			snapshot[m.ID] = &cp
			continue
		}
		cfg, err := s.registry.GetConfig(m.ID)
		if err != nil {
			continue
		}
		cp := *cfg
		snapshot[m.ID] = &cp
	}
	s.setRunningConfigs(snapshot)

	// Pending-reload badges only make sense against the user's own
	// config. A job's start doesn't apply the user's edits, so it must
	// not clear them.
	if opt.overrides == nil {
		s.clearDirty()
	}
	return nil
}

// handleModelEnable toggles a model's enabled state and updates the preset.
func (s *Server) handleModelEnable(w http.ResponseWriter, r *http.Request) {
	id := s.registry.ResolveID(chi.URLParam(r, "id"))

	if !parseForm(w, r) {
		return
	}
	enabled := r.FormValue("enabled") == "true"

	cfg, err := s.registry.GetConfig(id)
	if err != nil {
		http.Error(w, err.Error(), http.StatusNotFound)
		return
	}

	cfg.Enabled = enabled
	if err := s.registry.SetConfig(id, cfg); err != nil {
		http.Error(w, err.Error(), registryErrorStatus(err, http.StatusInternalServerError))
		return
	}

	// Regenerate preset so the router picks up the change
	if _, err := s.registry.WritePresetINI(s.activeTarget()); err != nil {
		slog.Warn("failed to regenerate preset INI", "error", err)
	}

	// The router reads preset.ini at startup only. Changing which models
	// are available requires a restart. If the router is running, mark
	// that a restart is needed so the UI can show an indicator.
	// Note: /models/load and /models/unload control VRAM, not the
	// available list, so we don't call them here.

	if isHTMX(r) {
		// Re-render only the toggled row so the rest of the list keeps its
		// expand/collapse state. Initial=false omits display:none so the new
		// row stays visible (the user's click proves the row was visible).
		m, err := s.registry.Get(id)
		if err != nil {
			http.Error(w, err.Error(), http.StatusNotFound)
			return
		}
		isOrphan := false
		for _, om := range s.registry.FindOrphans() {
			if om.ID == id {
				isOrphan = true
				break
			}
		}
		isIncomplete := false
		for _, im := range s.registry.IncompleteRegistered() {
			if im.ID == id {
				isIncomplete = true
				break
			}
		}
		w.Header().Set("HX-Trigger-After-Swap", `{"gpuMapChanged":true}`)
		respondHTML(w)
		defaultID, _ := s.defaultTargetIDs()
		s.renderModelCard(w, m, s.routerKnownStates(), isOrphan, isIncomplete, defaultID)
		return
	}

	respondJSON(w, map[string]bool{"enabled": enabled})
}

// handleModelVRAMEstimate returns a VRAM estimate for a model with given config params.
func (s *Server) handleModelVRAMEstimate(w http.ResponseWriter, r *http.Request) {
	id := s.registry.ResolveID(chi.URLParam(r, "id"))

	model, err := s.registry.Get(id)
	if err != nil {
		http.Error(w, err.Error(), http.StatusNotFound)
		return
	}

	if !parseForm(w, r) {
		return
	}
	contextSize, _ := strconv.Atoi(r.FormValue("context_size"))
	kvCacheQuant := r.FormValue("kv_cache_quant")

	// Start from the saved config so the estimate includes the model's
	// activated auxiliary files (mmproj / MTP head / draft), then apply the
	// context and cache-type the user is currently adjusting. Copy so we don't
	// mutate the registry's live config.
	cfg := &models.ModelConfig{}
	if saved, err := s.registry.GetConfig(id); err == nil && saved != nil {
		*cfg = *saved
	}
	cfg.ContextSize = contextSize
	cfg.KVCacheQuant = kvCacheQuant

	total := models.VRAMEstimateForConfigOn(model, cfg, models.DeviceCountForConfig(cfg, len(s.monitor.Current().GPU)))
	kvGB := model.KVCacheGB(contextSize, kvCacheQuant)
	weightsGB := models.BytesToGiB(model.SizeBytes)
	extraGB := models.AuxFilesVRAMGB(cfg)

	if isHTMX(r) {
		respondHTML(w)
		extra := ""
		if extraGB > 0.05 {
			extra = fmt.Sprintf(" + aux files: %.1f GiB", extraGB)
		}
		fmt.Fprintf(w, `<strong>%.1f GiB</strong> <small>(weights: %.1f GiB + KV cache: %.1f GiB%s + overhead)</small>`,
			total, weightsGB, kvGB, extra)
		return
	}

	respondJSON(w, map[string]any{
		"total_gb":     total,
		"weights_gb":   weightsGB,
		"kv_cache_gb":  kvGB,
		"aux_files_gb": extraGB,
	})
}

// registryErrorStatus is the HTTP status for a failed registry write: 409
// when the registry is read-only (the request was fine; the file on disk
// is what needs attention), otherwise fallback.
func registryErrorStatus(err error, fallback int) int {
	if errors.Is(err, models.ErrRegistryReadOnly) {
		return http.StatusConflict
	}
	return fallback
}

// rerankHeadWarning is shown on a reranker whose file has no
// classification head, on its config page and as the title of its badge
// in the model list, so the two always say the same thing.
const rerankHeadWarning = "This file has no classification head, so its rerank scores are meaningless. Use a reranker conversion made with a recent llama.cpp. The Download Models tab has known-good reranking models."

// rerankHeadWarningFor is rerankHeadWarning for a model that needs it, and
// "" otherwise (or for no model).
// cpuOnlyWarning says why a model with PTQ1_0 weights is slow, and what
// to download instead.
const cpuOnlyWarning = "This file has PTQ1_0 weights. llama.cpp runs this type only on the CPU, so the model stays in system memory and is slow, whatever the GPU layers setting. Toolchest runs it on one GPU only. For a GPU, download the Q2_0 file of the same model."

// cpuOnlyWarningFor is cpuOnlyWarning for a model with such weights, else
// empty.
func cpuOnlyWarningFor(m *models.Model) string {
	if m != nil && m.RunsOnCPUOnly() {
		return cpuOnlyWarning
	}
	return ""
}

func rerankHeadWarningFor(m *models.Model) string {
	if m != nil && m.RerankHeadMissing() {
		return rerankHeadWarning
	}
	return ""
}

// modelConfigPanelData is what the model_config partial renders. It is a
// named type so the render tests build the same shape the handler does.
type modelConfigPanelData struct {
	ModelID        string
	Config         *models.ModelConfig
	EffectiveFlags string
	MaxContext     int
	HasMMProj      bool
	// ProjectorChoices lists the projector files on disk for the
	// Projector field, shown for every chat model without built-in
	// vision. ProjectorLookup asks for an offer to download one from
	// another repository (projector.go).
	ProjectorChoices []projectorChoice
	ProjectorLookup  bool
	HasMTP           bool
	HasBuiltinVision bool
	// OneBatch is set for a decision model that reads its whole request
	// in one micro-batch (Model.ReadsInOneBatch).
	OneBatch          bool
	IsEmbedding       bool
	IsEncoder         bool // not a chat model: chat-only fields are hidden
	DraftCandidates   []models.DraftCandidate
	DraftModes        []models.SpecMode
	AssistModes       []models.SpecMode
	DraftParams       []models.SpecModeParam
	AssistParams      []models.SpecModeParam
	EffectiveSpecType string
	GPUOptions        []models.GPUOption
	GPUAssignWarning  string
	RerankHeadWarning string // see models.Model.RerankHeadMissing
	CPUOnlyWarning    string // see models.Model.RunsOnCPUOnly
	// VRAMOverWarning says the settings plan more memory on a GPU than it
	// has for models (vramOverWarning).
	VRAMOverWarning string
	NumGPUs         int
	// EffectiveSplit is the split balanced by each card's room that the
	// launch flags carry (models.BalancedSplit). The saved GPU assignment
	// does not show it, so the panel lists it under the picker.
	EffectiveSplit []models.CardSplit
	// Speaks shows the speech defaults; TTSVoices are the model's
	// predefined voices, once read from llama-server, and TTSOptions
	// whether the active build takes --tts-voice / --tts-lang.
	Speaks              bool
	TTSVoices           []string
	TTSOptions          bool
	SamplingPresets     []models.SamplingPreset
	SamplingPresetsJSON string
	HasEmbeddedDefault  bool
	HasPLE              bool
	PLESizeLabel        string
	// ContextLayoutText says how the context is divided between
	// conversations; ContextLayoutWarning flags a setting that can fail
	// or does nothing.
	ContextLayoutText    string
	ContextLayoutWarning string
	// HasReasoning shows the reasoning history control (models with a
	// reasoning mode). ReasoningPreserveDefault names what the active
	// build does when it is left at default, and ReasoningPreserveNote
	// says when the build is too old for the option.
	// NgramCache describes the learned n-gram file of a model that uses
	// the N-gram Cache method (ngram_cache.go).
	NgramCache               ngramCacheInfo
	HasReasoning             bool
	ReasoningPreserveDefault string
	ReasoningPreserveNote    string
	// ReadsImages shows the image token limit: the projector reads
	// images. ImageMaxTokensNote says when the active build does not use
	// the limit.
	ReadsImages        bool
	ImageMaxTokensNote string
	// EffortLevels fills the Default Reasoning Effort dropdown: the
	// levels the template accepts, read from llama-server after a load.
	// The dropdown is shown when there are some, or when a default is
	// saved, so it can be cleared.
	EffortLevels []string
	// HasExperts shows the CPU Expert Layers field (mixture-of-experts
	// models only); NLayers bounds it.
	HasExperts bool
	NLayers    int
	// Looped shows the "Loop core on one GPU" switch (looped models on a
	// machine with two or more GPUs); LoopLayoutOff says why the switch,
	// though on, does nothing with the settings as they are.
	Looped        bool
	LoopLayoutOff string
	// MoECacheNote says why the MoE cache setting is not used: a build
	// too old for it. Empty when it is.
	MoECacheNote string
	// MoECacheCPUShareNote says why the MoE cache CPU share is not used:
	// a build too old for it. Empty when it is.
	MoECacheCPUShareNote string
	// DraftSamplingNote and DraftUBatchNote say why those draft settings
	// are not used: a build too old for them. Empty when they are.
	DraftSamplingNote string
	DraftUBatchNote   string
	// F8KVCache offers f8_e4m3 in the two KV cache dropdowns: the build
	// takes it, or a saved config already names it. F8KVCacheNote says
	// why a saved f8_e4m3 is not used: a build too old for it.
	F8KVCache     bool
	F8KVCacheNote string
	// CPURAMLabel says how much of the weights stay in system memory with
	// these settings, or is empty when everything is on the GPU.
	CPURAMLabel string
	// SharedMemory says the GPU's memory is the machine's RAM (Apple
	// Silicon): the tooltips then say the CPU runs what the GPU has no
	// room for, not that it moves to system memory.
	SharedMemory bool
	// ReadOnlyReason is set when models.json cannot be saved; the panel
	// says why before the user edits anything.
	ReadOnlyReason string
	// NeedsRestart is set while a config change waits for the server to
	// restart, the condition the card's restart icon shows.
	NeedsRestart bool
	// SeededText says the settings were filled in from a recommendation,
	// until the first change; SeededTip gives the plan's reasons.
	SeededText string
	SeededTip  string

	// Saved-profile bar (see models_profiles.go).
	Profiles      []profileOption
	ActiveProfile string // "" when the config is not from a saved profile
	ProfileEdited bool   // the config was changed since that profile
	// ProfileNotes explain the active profile's settings, when
	// autoconfigure or autotune wrote it.
	ProfileNotes []models.ProfileNote
	// Banner reports the result of the last profile action.
	Banner *panelBanner
	// StatusOOB marks the profile status line for an out-of-band swap, in
	// the autosave response only.
	StatusOOB bool

	// DefaultContext is the context "Model Default" gives, when it is not
	// MaxContext: an embedding or reranking model that reads each input in
	// one micro-batch (see models.EmbeddingLaunchConfig). Zero otherwise.
	DefaultContext int
}

// handleGetModelConfig returns the launch config for a model.
func (s *Server) handleGetModelConfig(w http.ResponseWriter, r *http.Request) {
	id := s.registry.ResolveID(chi.URLParam(r, "id"))

	cfg, err := s.registry.GetConfig(id)
	if err != nil {
		http.Error(w, err.Error(), http.StatusNotFound)
		return
	}

	if isHTMX(r) {
		data, err := s.configPanelData(id)
		if err != nil {
			http.Error(w, err.Error(), http.StatusNotFound)
			return
		}
		respondHTML(w)
		// The config form's own autosave (a PUT that ends here) swaps only
		// the form, and refreshes the profile status line out of band.
		if r.Method == http.MethodPut {
			data.StatusOOB = true
			s.renderPartial(w, "model_config_autosave", data)
			return
		}
		s.renderPartial(w, "model_config", data)
		return
	}

	respondJSON(w, cfg)
}

// configPanelData builds everything the model config panel renders: the
// form and the saved-profile bar.
func (s *Server) configPanelData(id string) (modelConfigPanelData, error) {
	cfg, err := s.registry.GetConfig(id)
	if err != nil {
		return modelConfigPanelData{}, err
	}
	model, _ := s.registry.Get(id)

	maxContext := 0
	detectedMMProj := ""
	detectedMTP := ""
	kind := models.KindChat
	var draftCandidates []models.DraftCandidate
	if model != nil {
		maxContext = model.ContextLength
		detectedMMProj = models.FindMMProj(model.FilePath)
		detectedMTP = models.FindMTP(model.FilePath)
		kind = model.Kind()
		if kind == models.KindChat {
			draftCandidates = s.registry.FindDraftCandidates(id, cfg.SpecType)
		}
	}

	hasBuiltinVision := model != nil && model.HasBuiltinVision

	// GPU assignment options
	metrics := s.monitor.Current()
	numGPUs := len(metrics.GPU)
	gpuOptions := withGPULinks(models.GPUAssignOptions(numGPUs, igpuFlags(metrics.GPU)), metrics.GPU)

	// Migration: map legacy and pre-iGPU-audit configs onto the
	// current dropdown values.
	migrateGPUAssign(cfg, gpuOptions, numGPUs)
	if model != nil && s.tensorSplitRefused(model.Arch) {
		models.DisableTensorOptions(gpuOptions, cfg.GPUAssign, model.Arch)
	}

	// Mark disabled/recommended options
	if numGPUs > 0 && model != nil {
		perGPUGB := float64(metrics.GPU[0].VRAMTotalMiB) / 1024.0
		modelVRAM := models.VRAMEstimateForConfigOn(model, cfg, models.DeviceCountForConfig(cfg, len(s.monitor.Current().GPU)))
		allModels := s.registry.List()
		allConfigs := make(map[string]*models.ModelConfig)
		for _, m := range allModels {
			if c, err := s.registry.GetConfig(m.ID); err == nil {
				allConfigs[m.ID] = c
			}
		}
		existing := models.ComputeAllocations(allModels, allConfigs, numGPUs)
		// Exclude the current model from existing allocations
		var filtered []models.GPUAllocation
		for _, a := range existing {
			if a.ModelID != id {
				filtered = append(filtered, a)
			}
		}
		models.MarkRecommended(gpuOptions, modelVRAM, perGPUGB, filtered)
	}

	var samplingPresets []models.SamplingPreset
	var samplingPresetsJSON string
	var hasEmbeddedDefault bool
	if model != nil && kind == models.KindChat {
		samplingPresets = model.EffectiveSamplingPresets()
		if len(samplingPresets) > 0 {
			if b, err := json.Marshal(samplingPresets); err == nil {
				samplingPresetsJSON = string(b)
			}
		}
		for _, p := range samplingPresets {
			if p.Source == "gguf" {
				hasEmbeddedDefault = true
				break
			}
		}
	}

	data := modelConfigPanelData{
		ModelID:             id,
		Config:              cfg,
		EffectiveFlags:      effectiveFlags(cfg, model, kind, s.activeTarget()),
		MaxContext:          maxContext,
		HasMMProj:           cfg.MmprojPath != "" || detectedMMProj != "",
		HasMTP:              cfg.MtpPath != "" || detectedMTP != "",
		HasBuiltinVision:    hasBuiltinVision,
		OneBatch:            model != nil && model.ReadsInOneBatch(),
		IsEmbedding:         kind == models.KindEmbedding,
		IsEncoder:           kind != models.KindChat,
		DraftCandidates:     draftCandidates,
		DraftModes:          models.DraftModes(),
		AssistModes:         models.AssistModes(),
		DraftParams:         models.SpecDraftParams(cfg.SpecType),
		AssistParams:        models.SpecAssistParams(cfg.SpecAssist),
		EffectiveSpecType:   cfg.EffectiveSpecType(),
		GPUOptions:          gpuOptions,
		GPUAssignWarning:    s.gpuAssignWarning(cfg, model, metrics.GPU),
		RerankHeadWarning:   rerankHeadWarningFor(model),
		CPUOnlyWarning:      cpuOnlyWarningFor(model),
		NumGPUs:             numGPUs,
		SamplingPresets:     samplingPresets,
		SamplingPresetsJSON: samplingPresetsJSON,
		HasEmbeddedDefault:  hasEmbeddedDefault,
		// The per-layer embedding control is only meaningful for the
		// handful of architectures that carry such a table, so it is
		// rendered only when this model actually has one.
		HasPLE:         model != nil && model.PLEBytes > 0,
		PLESizeLabel:   pleSizeLabel(model),
		ReadOnlyReason: s.registry.ReadOnlyReason(),
		NeedsRestart:   s.isDirty(id) && s.process != nil && s.process.IsRunning(),
	}
	if kind != models.KindChat && model != nil {
		def := *cfg
		def.ContextSize = 0
		if c := models.EmbeddingLaunchConfig(&def, model).ContextSize; c != maxContext {
			data.DefaultContext = c
		}
	}
	if model != nil && kind == models.KindChat && model.Speaks(cfg) {
		data.Speaks = true
		data.TTSVoices = model.TTSVoices
		data.TTSOptions = s.activeTarget().TTSOptions()
	}
	if model != nil {
		data.SeededText, data.SeededTip = seededNote(model.Seeded)
		if kind == models.KindChat && !hasBuiltinVision {
			data.ProjectorChoices = projectorChoices(s.cfg.ModelsPath())
			data.ProjectorLookup = wantsProjectorLookup(model, cfg)
		}
		data.HasExperts = model.ExpertCount > 0
		data.NLayers = model.NLayers
		data.Looped = model.IsLooped() && data.NumGPUs >= 2
		if data.Looped && cfg.LoopCoreOneGPU && !models.LoopLayoutApplies(model, cfg, data.NumGPUs) {
			data.LoopLayoutOff = "Not used with these settings: it needs two or more GPUs, a GPU Assignment other than Custom and Tensor Parallelism, no CPU Expert Layers, all layers on the GPU, and no --override-tensor in Extra Flags."
		}
		data.HasReasoning = model.EffectiveReasoning(cfg).Supported
		data.NgramCache = s.ngramCacheView(model.ID, cfg)
		data.EffortLevels = model.EffortLevels()
		if cfg.ReasoningEffort != "" && !slices.Contains(data.EffortLevels, cfg.ReasoningEffort) {
			// Kept as a choice, so saving the dialog does not drop it.
			data.EffortLevels = append(data.EffortLevels, cfg.ReasoningEffort)
		}
		data.EffectiveSplit = models.BalancedSplit(model, cfg, s.activeTarget().Room().For(model, cfg))
		data.VRAMOverWarning = vramOverWarning(models.OverBudgetCards(model, cfg, s.activeTarget().Room()), cfg)
		data.SharedMemory = s.sharedMemory()
		if gib := models.VRAMBreakdownForConfigOn(model, cfg, models.DeviceCountForConfig(cfg, numGPUs)).CPURAM; gib >= 0.05 && data.SharedMemory {
			data.CPURAMLabel = fmt.Sprintf("The CPU runs about %.1f GiB of the model's weights with these settings.", gib)
		} else if gib >= 0.05 {
			data.CPURAMLabel = fmt.Sprintf("About %.1f GiB of the model's weights stay in system memory with these settings.", gib)
		}
	}
	if model != nil && kind == models.KindChat {
		data.ContextLayoutText, data.ContextLayoutWarning = contextLayoutText(cfg, model.ContextLength, s.activeTarget())
	}
	if t := s.activeTarget(); models.IsDraftMode(cfg.SpecType) {
		if !t.DraftSamplingOption() {
			data.DraftSamplingNote = "The active llama.cpp build is older than b11368 and does not use this setting."
		}
		if !t.DraftUBatchOption() {
			data.DraftUBatchNote = "The active llama.cpp build is older than b11630 and does not use this setting."
		}
	}
	if s.activeTarget().F8KVCacheOption() {
		data.F8KVCache = true
	} else if cfg.KVCacheQuant == models.KVCacheF8 || cfg.DraftKVCacheQuant == models.KVCacheF8 {
		// Kept as a choice, so saving the dialog does not drop it.
		data.F8KVCache = true
		data.F8KVCacheNote = "The active llama.cpp build is older than b12274 and does not use f8_e4m3; the cache stays at f16."
	}
	if data.HasExperts && !s.activeTarget().MoECacheOption() {
		data.MoECacheNote = "The active llama.cpp build is older than b11507 and does not use this setting."
	}
	if data.HasExperts && !s.activeTarget().MoECacheCPUShareOption() {
		data.MoECacheCPUShareNote = "The active llama.cpp build is older than b12191 and does not use this setting."
	}
	if model != nil && cfg.MmprojPath != "" && models.ReadProjectorCaps(cfg.MmprojPath).Vision {
		data.ReadsImages = true
		if !s.activeTarget().ImageMaxTokensOption() {
			data.ImageMaxTokensNote = "The active llama.cpp build is older than b13013 and does not use this setting."
		}
	}
	if data.HasReasoning {
		t := s.activeTarget()
		data.ReasoningPreserveDefault = "drop"
		if t.ReasoningPreservedByDefault() {
			data.ReasoningPreserveDefault = "keep"
		}
		if !t.ReasoningPreserveOption() {
			data.ReasoningPreserveNote = "The active llama.cpp build is older than b9837 and does not use this setting."
		}
	}
	data.Profiles, data.ActiveProfile, data.ProfileEdited = s.profileBarData(id)
	if data.ActiveProfile != "" {
		if p, err := s.registry.GetProfile(id, data.ActiveProfile); err == nil {
			data.ProfileNotes = p.Notes
		}
	}
	return data, nil
}

// handleUpdateModelConfig updates the launch config for a model.
func (s *Server) handleUpdateModelConfig(w http.ResponseWriter, r *http.Request) {
	id := s.registry.ResolveID(chi.URLParam(r, "id"))

	// Fetch existing config to preserve fields not in the form (e.g. Enabled).
	cfg, err := s.registry.GetConfig(id)
	if err != nil {
		http.Error(w, err.Error(), http.StatusNotFound)
		return
	}

	if isJSONRequest(r) {
		if !decodeJSONBody(w, r, cfg) {
			return
		}
	} else {
		if !parseForm(w, r) {
			return
		}
		cfg.GPULayers, _ = strconv.Atoi(r.FormValue("gpu_layers"))

		// GPU assignment — single dropdown drives tensor-split, split-mode,
		// and main-gpu. "custom" preserves the raw tensor_split.
		gpuAssign := r.FormValue("gpu_assign")
		cfg.GPUAssign = gpuAssign
		numGPUs := len(s.monitor.Current().GPU)
		if gpuAssign == "custom" {
			cfg.TensorSplit = r.FormValue("tensor_split")
			cfg.SplitMode = ""
			cfg.MainGPU = 0
		} else {
			ts, sm, mg := models.ResolveGPUAssign(gpuAssign, numGPUs)
			cfg.TensorSplit = ts
			cfg.SplitMode = sm
			cfg.MainGPU = mg
		}
		cfg.ContextSize, _ = strconv.Atoi(r.FormValue("context_size"))
		cfg.Parallel, _ = strconv.Atoi(r.FormValue("parallel"))
		// Sharing only applies from two conversations; below that the
		// stored values would be left behind unseen.
		cfg.SharedContext = cfg.Parallel > 1 && r.FormValue("shared_context") == "on"
		cfg.ContextPerSlot = 0
		if cfg.SharedContext {
			cfg.ContextPerSlot, _ = strconv.Atoi(r.FormValue("context_per_slot"))
			cfg.ContextPerSlot = max(0, cfg.ContextPerSlot)
		}
		cfg.BatchSize, _ = strconv.Atoi(r.FormValue("batch_size"))
		cfg.UBatchSize, _ = strconv.Atoi(r.FormValue("ubatch_size"))
		cfg.CPUMoE, _ = strconv.Atoi(r.FormValue("cpu_moe"))
		cfg.MoECacheMiB, _ = strconv.Atoi(r.FormValue("moe_cache_mib"))
		// The share is only shown with the cache on; with it off, the
		// stored value would be left behind unseen.
		cfg.MoECacheCPUShare = 0
		if cfg.MoECacheMiB > 0 {
			cfg.MoECacheCPUShare, _ = strconv.ParseFloat(r.FormValue("moe_cache_cpu_share"), 64)
		}
		cfg.Threads, _ = strconv.Atoi(r.FormValue("threads"))
		cfg.FlashAttention = r.FormValue("flash_attention") == "on"
		cfg.Jinja = r.FormValue("jinja") == "on"
		cfg.KVCacheQuant = r.FormValue("kv_cache_quant")
		cfg.DirectIO = r.FormValue("direct_io") == "on"
		if r.Form.Has("loop_core_choice") {
			cfg.LoopCoreOneGPU = r.FormValue("loop_core_one_gpu") == "on"
		}
		// Anything other than the two explicit modes means auto, which is
		// stored as empty so the preset omits the flag entirely.
		switch v := r.FormValue("ple_mode"); v {
		case "on", "off":
			cfg.PLEMode = v
		default:
			cfg.PLEMode = ""
		}
		switch v := r.FormValue("reasoning_preserve"); v {
		case "on", "off":
			cfg.ReasoningPreserve = v
		default:
			cfg.ReasoningPreserve = ""
		}
		// Only a level the template accepts, or "" for its own default.
		// A form without the dropdown keeps what is saved.
		if r.Form.Has("reasoning_effort") {
			saved := cfg.ReasoningEffort
			cfg.ReasoningEffort = ""
			if v := r.FormValue("reasoning_effort"); v != "" {
				if m, err := s.registry.Get(id); err == nil && m != nil && (slices.Contains(m.EffortLevels(), v) || v == saved) {
					cfg.ReasoningEffort = v
				}
			}
		}
		cfg.ExtraFlags = r.FormValue("extra_flags")

		// "__clear__" is the picker's action entry, not a preset name; it
		// never reaches here in normal flow (the JS resets the picker before
		// the save fires) but must not be stored if it does.
		if preset := r.FormValue("sampling_preset"); preset != "__clear__" {
			cfg.SamplingPreset = preset
		} else {
			cfg.SamplingPreset = ""
		}
		cfg.Temperature = parseOptionalFloat(r.FormValue("temperature"))
		cfg.TopP = parseOptionalFloat(r.FormValue("top_p"))
		cfg.TopK = parseOptionalInt(r.FormValue("top_k"))
		cfg.MinP = parseOptionalFloat(r.FormValue("min_p"))
		cfg.PresencePenalty = parseOptionalFloat(r.FormValue("presence_penalty"))
		cfg.RepeatPenalty = parseOptionalFloat(r.FormValue("repeat_penalty"))
		if r.Form.Has("system_prompt") {
			cfg.SystemPrompt = strings.TrimSpace(r.FormValue("system_prompt"))
		}
		// One line each: they become preset values, where a line break
		// would start a new key.
		if r.Form.Has("tts_voice") {
			cfg.TTSVoice = strings.Join(strings.Fields(r.FormValue("tts_voice")), " ")
		}
		if r.Form.Has("tts_lang") {
			cfg.TTSLang = strings.Join(strings.Fields(r.FormValue("tts_lang")), " ")
		}

		if r.Form.Has("mmproj_path") {
			cfg.MmprojPath = r.FormValue("mmproj_path")
			// Inverted storage: form sends mmproj_enabled=on when checked.
			// Default-false on a missing checkbox means "disabled", which is
			// exactly the unchecked state.
			cfg.MmprojDisabled = r.FormValue("mmproj_enabled") != "on"
			cfg.MmprojInRAM = r.FormValue("mmproj_in_ram") == "on"
		}
		if r.Form.Has("image_max_tokens") {
			cfg.ImageMaxTokens = 0
			if n, err := strconv.Atoi(strings.TrimSpace(r.FormValue("image_max_tokens"))); err == nil && n > 0 {
				cfg.ImageMaxTokens = n
			}
		}
		if r.Form.Has("mtp_path") {
			cfg.MtpPath = r.FormValue("mtp_path")
			// Inverted storage, same as mmproj: form sends mtp_enabled=on when
			// checked; a missing checkbox means disabled.
			cfg.MtpDisabled = r.FormValue("mtp_enabled") != "on"
		}
		// Parse aliases (comma-separated, trimmed)
		if aliasStr := strings.TrimSpace(r.FormValue("aliases")); aliasStr != "" {
			var aliases []string
			for _, a := range strings.Split(aliasStr, ",") {
				a = strings.TrimSpace(a)
				if a != "" {
					aliases = append(aliases, a)
				}
			}
			cfg.Aliases = aliases
		} else {
			cfg.Aliases = nil
		}

		// Speculative decoding. Capture the previous mode of each slot so
		// we can tell whether the user just switched modes vs. is saving
		// an existing one — the applyDefaults functions wipe user-tuned
		// values, so we only want to run them on a mode change. Splitting
		// them per slot is what stops a change to one wiping the other.
		prevSpecType, prevSpecAssist := cfg.SpecType, cfg.SpecAssist
		cfg.SpecType = r.FormValue("spec_type")
		if r.Form.Has("draft_model_path") {
			cfg.DraftModelPath = r.FormValue("draft_model_path")
		}
		atoiField := func(name string) int {
			if v, err := strconv.Atoi(r.FormValue(name)); err == nil && v > 0 {
				return v
			}
			return 0
		}
		cfg.DraftMax = atoiField("draft_max")
		cfg.DraftMin = atoiField("draft_min")
		cfg.DraftPMin = r.FormValue("draft_p_min")
		cfg.DraftSampling = ""
		if v := r.FormValue("draft_sampling"); slices.Contains(models.DraftSamplingModes, v) {
			cfg.DraftSampling = v
		}
		cfg.DraftUBatchSize = atoiField("draft_ubatch_size")
		cfg.SpecAssist = r.FormValue("spec_assist")
		cfg.AssistNMax = atoiField("assist_n_max")
		cfg.AssistNMin = atoiField("assist_n_min")
		cfg.AssistNMatch = atoiField("assist_n_match")
		cfg.AssistSizeN = atoiField("assist_size_n")
		cfg.AssistSizeM = atoiField("assist_size_m")
		cfg.AssistMinHits = atoiField("assist_min_hits")
		// The legacy n-gram inputs are gone from the form; clear any value
		// a config still carries so nothing reads them again.
		cfg.NgramSizeN = 0
		cfg.NgramSizeM = 0

		// Draft model resource overrides (spec_type=draft only).
		cfg.DraftCtxSize = atoiField("draft_ctx_size")
		cfg.DraftGPULayers = atoiField("draft_gpu_layers")
		cfg.DraftDevice = strings.TrimSpace(r.FormValue("draft_device"))
		cfg.DraftCPUMoE = atoiField("draft_cpu_moe")
		cfg.DraftKVCacheQuant = r.FormValue("draft_kv_cache_quant")

		// Populate recommended defaults only when the user actually switched
		// modes — preserves any custom values they tuned within an existing
		// mode (e.g. lowering ngram-mod's n-min from 48 to 12).
		if cfg.SpecType != prevSpecType {
			cfg.ApplyDraftDefaults()
		}
		if cfg.SpecAssist != prevSpecAssist {
			cfg.ApplyAssistDefaults()
		}
	}

	// Reject an unusable batch pair here rather than letting llama-server
	// clamp or fail at model load, where the cause is far less obvious.
	if cfg.CPUMoE < 0 {
		http.Error(w, "CPU expert layers cannot be negative", http.StatusBadRequest)
		return
	}
	if cfg.MoECacheMiB < 0 {
		http.Error(w, "The MoE cache size cannot be negative", http.StatusBadRequest)
		return
	}
	if !(cfg.MoECacheCPUShare >= 0 && cfg.MoECacheCPUShare <= 1) {
		http.Error(w, "The MoE cache CPU share must be from 0 to 1", http.StatusBadRequest)
		return
	}
	if m, err := s.registry.Get(id); err == nil && m.NLayers > 0 && cfg.CPUMoE > m.NLayers {
		http.Error(w, fmt.Sprintf("CPU expert layers can be at most %d, the number of layers in this model", m.NLayers), http.StatusBadRequest)
		return
	}
	if err := cfg.ValidateBatchSizes(); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	if err := cfg.ValidateFlashAttention(); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	// The two pickers cannot put a mode in the wrong slot, but a crafted
	// POST or a hand-edited registry can, and llama-server treats an
	// unknown --spec-type name as a fatal startup error.
	if err := cfg.ValidateSpec(); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}

	if err := s.registry.SetConfig(id, cfg); err != nil {
		http.Error(w, err.Error(), registryErrorStatus(err, http.StatusInternalServerError))
		return
	}
	// A change made here makes the config the user's own, whatever
	// filled it in first.
	if err := s.registry.ClearSeeded(id); err != nil {
		slog.Warn("failed to clear the recommendation mark", "model", id, "error", err)
	}

	s.afterConfigChange(w, r, id, cfg)
	s.handleGetModelConfig(w, r)
}

// addHXTrigger adds one event to the response's HX-Trigger header without
// dropping any event already there. Several steps of one request can each
// have something to tell the page — a VRAM estimate and a stale panel, say
// — and the header holds only one value.
func addHXTrigger(w http.ResponseWriter, name string, detail any) {
	events := map[string]any{}
	if cur := w.Header().Get("HX-Trigger"); cur != "" {
		if err := json.Unmarshal([]byte(cur), &events); err != nil {
			// A bare event name rather than a JSON object.
			events = map[string]any{cur: true}
		}
	}
	events[name] = detail
	b, err := json.Marshal(events)
	if err != nil {
		slog.Warn("failed to encode HX-Trigger", "event", name, "error", err)
		return
	}
	w.Header().Set("HX-Trigger", string(b))
}

// markConfigPanelStale tells the page that model id's settings have
// changed underneath an open Configure panel, so it can reload that panel
// in place. Autoconfigure and Autotune save profiles and change the live
// config from their own panels; without this the Configure panel below
// them keeps showing the settings from before the save, and the new
// profile is missing from its picker, until the page is reloaded.
func (s *Server) markConfigPanelStale(w http.ResponseWriter, r *http.Request, id string) {
	if !isHTMX(r) {
		return
	}
	addHXTrigger(w, "modelConfigStale", map[string]string{"id": id, "dom": domID(id)})
}

// afterConfigChange does what every change to a model's live config needs
// once it is saved: regenerate the preset INI, mark the model as needing a
// reload, and tell the page the VRAM estimate changed.
func (s *Server) afterConfigChange(w http.ResponseWriter, r *http.Request, id string, cfg *models.ModelConfig) {
	// Regenerate preset INI so the router picks up changes on next load/reload
	if _, err := s.registry.WritePresetINI(s.activeTarget()); err != nil {
		slog.Warn("failed to regenerate preset INI", "error", err)
	}

	// Mark model as needing reload (config changed but model not reloaded yet).
	// Sampling params are injected at the proxy layer and don't need a reload.
	if cfg.Enabled && s.process.IsRunning() {
		s.markDirty(id)
		// The model list is not re-rendered after a config change (that
		// would close an open Configure panel), so its card is told to show
		// the restart icon in place. Without this the icon appeared only
		// after a page reload — after Autotune's "Use these settings" as
		// much as after an edit in the form.
		if isHTMX(r) {
			addHXTrigger(w, "restartNeeded", map[string]string{"dom": domID(id)})
		}
	}

	// Update VRAM estimate in model list
	if isHTMX(r) {
		if model, err := s.registry.Get(id); err == nil {
			vramGB := models.VRAMEstimateForConfigOn(model, cfg, models.DeviceCountForConfig(cfg, len(s.monitor.Current().GPU)))
			addHXTrigger(w, "vramUpdated", map[string]string{"id": id, "vram": fmt.Sprintf("%.1f GiB", vramGB)})
			addHXTrigger(w, "gpuMapChanged", true)
		}
	}
}

// pleSizeLabel renders the per-layer embedding table's size for the model
// config form, e.g. "28.8 GB". Empty when the model has no such table.
func pleSizeLabel(m *models.Model) string {
	if m == nil || m.PLEBytes <= 0 {
		return ""
	}
	return models.FormatVRAM(models.BytesToGiB(m.PLEBytes))
}

// effectiveFlags are the flags the preset gives the model, including a
// split balanced by size when experts are kept in system memory, and an
// embedding model's context and micro-batch (see EmbeddingLaunchConfig).
func effectiveFlags(cfg *models.ModelConfig, m *models.Model, kind models.ModelKind, t models.Target) string {
	launch := models.MoESplitConfig(cfg, m, t.Room().For(m, cfg))
	if kind != models.KindChat && m != nil {
		launch = models.EmbeddingLaunchConfig(launch, m)
	}
	return launch.EffectiveFlagsFor(kind, t)
}
