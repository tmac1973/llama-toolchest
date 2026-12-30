package api

import (
	"fmt"
	"log/slog"
	"net/http"
	"net/url"
	"sort"
	"strings"

	"github.com/go-chi/chi/v5"
	"github.com/tmac1973/llama-toolchest/internal/autotune"
	"github.com/tmac1973/llama-toolchest/internal/models"
	"github.com/tmac1973/llama-toolchest/internal/modelsource"
)

func (s *Server) handleListEmbeddingModels(w http.ResponseWriter, r *http.Request) {
	s.listModelsOfKind(w, r, models.KindEmbedding)
}

func (s *Server) handleListRerankModels(w http.ResponseWriter, r *http.Request) {
	s.listModelsOfKind(w, r, models.KindRerank)
}

// listModelsOfKind answers a list request for the embedding or reranking
// models section: JSON, or for htmx the section's cards, and nothing at
// all when there are no models or pending configs of kind. The section's
// heading and its download button are on the page, so they show either way.
func (s *Server) listModelsOfKind(w http.ResponseWriter, r *http.Request, kind models.ModelKind) {
	list := filterModels(s.registry.ListServing(), kind)
	pending := filterPending(s.registry.PendingConfigs(), kind)

	if isHTMX(r) {
		respondHTML(w)
		if len(list) == 0 && len(pending) == 0 {
			return
		}
		s.renderModelList(w, r, list, pending, false)
		return
	}

	respondJSON(w, withPublicNames(list))
}

// handleListHelperModels renders the helper models section: the models
// llama-toolchest downloaded for its own use. Their settings are fixed,
// so the section shows what they are and offers only removal.
func (s *Server) handleListHelperModels(w http.ResponseWriter, r *http.Request) {
	helpers := s.registry.ListHelpers()
	if !isHTMX(r) {
		respondJSON(w, withPublicNames(helpers))
		return
	}
	respondHTML(w)
	if len(helpers) == 0 {
		return // no heading for a section with nothing in it
	}
	type helperRow struct {
		models.Model
		SizeGiB     float64
		ContextSize int
	}
	rows := make([]helperRow, 0, len(helpers))
	for _, m := range helpers {
		rows = append(rows, helperRow{Model: *m, SizeGiB: models.BytesToGiB(m.SizeBytes),
			ContextSize: s.helperConfig(m).ContextSize})
	}
	s.renderPartial(w, "helper_model_list", rows)
}

// handleRemoveHelperFromList removes the helper model from the Models
// page and re-renders the section, which disappears with it.
func (s *Server) handleRemoveHelperFromList(w http.ResponseWriter, r *http.Request) {
	if _, _, err := s.removeHelper(); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	s.handleListHelperModels(w, r)
}

func (s *Server) handleListModels(w http.ResponseWriter, r *http.Request) {
	// Only chat models: embedding and reranking models have their own sections
	modelList := filterModels(s.registry.ListServing(), models.KindChat)
	pending := filterPending(s.registry.PendingConfigs(), models.KindChat)

	if isHTMX(r) {
		respondHTML(w)
		// Pending entries must render even with an empty registry — a
		// fresh target server right after a backup restore is exactly
		// the case ghost cards exist for.
		if len(modelList) == 0 && len(pending) == 0 {
			w.Write([]byte(`<p>No models downloaded yet. <a href="/models/browse">Browse HuggingFace</a> to download models.</p>`))
			return
		}

		s.renderModelList(w, r, modelList, pending, true)
		return
	}

	respondJSON(w, withPublicNames(modelList))
}

// filterPending splits pending backup configs by model kind using the
// same name predicate the real lists use, so a pending embedding model
// ghosts next to its installed siblings.
func filterPending(all []models.PendingConfig, kind models.ModelKind) []models.PendingConfig {
	var out []models.PendingConfig
	for _, p := range all {
		if models.KindFromName(p.ModelID) == kind {
			out = append(out, p)
		}
	}
	return out
}

// filterModels keeps the models of one kind from the registry list.
func filterModels(all []*models.Model, kind models.ModelKind) []*models.Model {
	var out []*models.Model
	for _, m := range all {
		if m.Kind() == kind {
			out = append(out, m)
		}
	}
	return out
}

// withPublicNames wraps each model with its OpenAI-style public name so
// the JSON listing surfaces the same ID that /v1/models advertises. Without
// this, a client that discovers models via /api/models/ has no way to map
// them to /v1/chat/completions request bodies.
func withPublicNames(list []*models.Model) []map[string]any {
	out := make([]map[string]any, 0, len(list))
	for _, m := range list {
		entry := map[string]any{
			"id":                 m.ID,
			"public_name":        m.PublicName(),
			"model_id":           m.ModelID,
			"filename":           m.Filename,
			"quant":              m.Quant,
			"size_bytes":         m.SizeBytes,
			"file_path":          m.FilePath,
			"vram_est_gb":        m.VRAMEstGB,
			"downloaded_at":      m.DownloadedAt,
			"arch":               m.Arch,
			"n_layers":           m.NLayers,
			"n_embd":             m.NEmbd,
			"n_head":             m.NHead,
			"n_kv_head":          m.NKVHead,
			"context_length":     m.ContextLength,
			"supports_tools":     m.SupportsTools,
			"has_builtin_vision": m.HasBuiltinVision,
			// The per-layer embedding table drives both the config
			// selector's visibility and the VRAM estimate, so a client
			// reading this list cannot explain either number without it.
			"ple_bytes":   m.PLEBytes,
			"ple_checked": m.PLEChecked,
		}
		out = append(out, entry)
	}
	return out
}

func (s *Server) handleEmbeddingPresets(w http.ResponseWriter, r *http.Request) {
	listPresets(s, w, r, "embedding_presets", models.CuratedEmbeddingModels(), nil)
}

func (s *Server) handleRerankPresets(w http.ResponseWriter, r *http.Request) {
	listPresets(s, w, r, "rerank_presets", models.CuratedRerankModels(), nil)
}

func (s *Server) handleSpeechPresets(w http.ResponseWriter, r *http.Request) {
	listPresets(s, w, r, "preset_card", models.CuratedSpeechModels(), func(p []models.SpeechModelPreset, downloaded map[string]bool) any {
		return speechCard(p, downloaded, s.activeTarget().Version)
	})
}

func (s *Server) handleDecisionPresets(w http.ResponseWriter, r *http.Request) {
	listPresets(s, w, r, "preset_card", models.CuratedDecisionModels(), func(p []models.DecisionModelPreset, downloaded map[string]bool) any {
		return decisionCard(p, downloaded, s.activeTarget().Version)
	})
}

// presetList is the data of a curated list's partial.
type presetList[P any] struct {
	Presets    []P
	Downloaded map[string]bool
}

// listPresets answers a curated list: as JSON, or for HTMX as the partial.
// card, when set, makes the partial's data from the presets and the repos
// already downloaded; without it the partial gets a presetList.
func listPresets[P any](s *Server, w http.ResponseWriter, r *http.Request, partial string, presets []P, card func([]P, map[string]bool) any) {
	if !isHTMX(r) {
		respondJSON(w, presets)
		return
	}
	downloaded := s.downloadedRepos()
	var data any = presetList[P]{Presets: presets, Downloaded: downloaded}
	if card != nil {
		data = card(presets, downloaded)
	}
	respondHTML(w)
	s.renderPartial(w, partial, data)
}

// handleDownloadSpeechPreset downloads a curated speech model and its
// projector into the repo's folder. Whichever file ends last, the
// projector is then set on the model (see onDownloadComplete).
func (s *Server) handleDownloadSpeechPreset(w http.ResponseWriter, r *http.Request) {
	downloadWithProjector(s, w, r, "speech", models.CuratedSpeechModels(), func(p models.SpeechModelPreset) (string, string, string) {
		return p.Repo, p.Filename, p.MmprojFilename
	})
}

// handleDownloadDecisionPreset downloads a curated decision model and, if
// it has one, its projector, into the repo's folder. The projector is set
// on the model when the later of the two ends (see onDownloadComplete).
func (s *Server) handleDownloadDecisionPreset(w http.ResponseWriter, r *http.Request) {
	downloadWithProjector(s, w, r, "decision", models.CuratedDecisionModels(), func(p models.DecisionModelPreset) (string, string, string) {
		return p.Repo, p.Filename, p.MmprojFilename
	})
}

// downloadWithProjector starts the download of the curated preset named by
// the form's repo: its model file and, when files gives one, its
// projector. kind names the list in the refusal ("not a curated speech
// model"). The answer is the model's progress row for HTMX, or both
// download IDs as JSON.
func downloadWithProjector[P any](s *Server, w http.ResponseWriter, r *http.Request, kind string, presets []P, files func(P) (repo, filename, mmproj string)) {
	if !parseForm(w, r) {
		return
	}
	var repo, filename, mmproj string
	found := false
	for _, p := range presets {
		if repo, filename, mmproj = files(p); repo == r.FormValue("repo") {
			found = true
			break
		}
	}
	if !found {
		http.Error(w, "not a curated "+kind+" model", http.StatusBadRequest)
		return
	}
	downloadID, err := s.downloader.Start(r.Context(), modelsource.SourceHuggingFace, repo, filename, 0)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	ids := map[string]string{"download_id": downloadID}
	if mmproj != "" {
		mmprojID, err := s.downloader.Start(r.Context(), modelsource.SourceHuggingFace, repo, mmproj, 0)
		if err != nil {
			http.Error(w, "the model is downloading, but its projector could not start: "+err.Error(), http.StatusBadRequest)
			return
		}
		ids["mmproj_download_id"] = mmprojID
	}
	s.respondDownloadStarted(w, r, filename, ids)
}

// respondDownloadStarted answers a started curated download: the
// progress row of ids["download_id"] for HTMX, or ids as JSON.
func (s *Server) respondDownloadStarted(w http.ResponseWriter, r *http.Request, filename string, ids map[string]string) {
	if isHTMX(r) {
		respondHTML(w)
		s.renderPartial(w, "download_progress", struct {
			DownloadID string
			Filename   string
		}{DownloadID: ids["download_id"], Filename: filename})
		return
	}
	respondJSON(w, ids)
}

// downloadedRepos are the repos of every registered model, so a curated
// card can mark the ones already downloaded.
func (s *Server) downloadedRepos() map[string]bool {
	downloaded := make(map[string]bool)
	for _, m := range s.registry.List() {
		downloaded[m.ModelID] = true
	}
	return downloaded
}

func (s *Server) handleDownloadEmbeddingPreset(w http.ResponseWriter, r *http.Request) {
	s.downloadPreset(w, r, nil)
}

// handleDownloadRerankPreset downloads one of the curated rerankers, and
// only those: each was checked for a classification head and a correct
// ranking (see models.CuratedRerankModels).
func (s *Server) handleDownloadRerankPreset(w http.ResponseWriter, r *http.Request) {
	s.downloadPreset(w, r, func(repo, filename string) bool {
		for _, p := range models.CuratedRerankModels() {
			if p.Repo == repo && p.Filename == filename {
				return true
			}
		}
		return false
	})
}

// downloadPreset starts the download of a curated card's file, named by
// the form's repo and filename. curated, when set, refuses any file it
// does not know.
func (s *Server) downloadPreset(w http.ResponseWriter, r *http.Request, curated func(repo, filename string) bool) {
	if !parseForm(w, r) {
		return
	}
	repo := r.FormValue("repo")
	filename := r.FormValue("filename")

	if repo == "" || filename == "" {
		http.Error(w, "missing repo or filename", http.StatusBadRequest)
		return
	}
	if curated != nil && !curated(repo, filename) {
		http.Error(w, "not a curated model", http.StatusBadRequest)
		return
	}

	// Curated presets are HuggingFace repos by construction.
	downloadID, err := s.downloader.Start(r.Context(), modelsource.SourceHuggingFace, repo, filename, 0)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	s.respondDownloadStarted(w, r, filename, map[string]string{"download_id": downloadID})
}

// scanModels adds GGUF files on disk that are not in the registry yet,
// and sets up what new models need. It returns how many it added.
func (s *Server) scanModels() int {
	found := s.registry.ScanModels()
	if found > 0 {
		s.startPresetBackfill()
		s.placeEmbeddingModels()
	}
	return found
}

func (s *Server) handleScanModels(w http.ResponseWriter, r *http.Request) {
	found := s.scanModels()

	if isHTMX(r) {
		// Re-render the model list with any newly discovered models
		s.handleListModels(w, r)
		return
	}

	respondJSON(w, map[string]int{"new_models": found})
}

func (s *Server) handleGetModel(w http.ResponseWriter, r *http.Request) {
	id := s.registry.ResolveID(chi.URLParam(r, "id"))
	m, err := s.registry.Get(id)
	if err != nil {
		http.Error(w, err.Error(), http.StatusNotFound)
		return
	}

	respondJSON(w, m)
}

// handleModelInfo returns enriched model metadata with capabilities and config.
func (s *Server) handleModelInfo(w http.ResponseWriter, r *http.Request) {
	id := s.registry.ResolveID(chi.URLParam(r, "id"))
	m, err := s.registry.Get(id)
	if err != nil {
		http.Error(w, err.Error(), http.StatusNotFound)
		return
	}

	cfg, _ := s.registry.GetConfig(id)

	info := map[string]any{
		"id":             m.ID,
		"public_name":    m.PublicName(),
		"model_id":       m.ModelID,
		"filename":       m.Filename,
		"arch":           m.Arch,
		"quant":          m.Quant,
		"context_length": m.ContextLength,
		"size_bytes":     m.SizeBytes,
		"vram_est_gb":    m.VRAMEstGB,
		"capabilities":   m.Capabilities(cfg),
		"downloaded_at":  m.DownloadedAt,
	}

	if cfg != nil {
		// The router reads preset.ini only at startup, so any field that's
		// baked into the launch command line is "what will be live after
		// the next restart" — not necessarily what's live now. When we have
		// a snapshot from the last router start, prefer it as the primary
		// value and add a `<field>_pending` key whenever the configured
		// value differs. Sampling params and aliases are not snapshotted
		// because the proxy applies them per-request.
		live := cfg
		hasSnapshot := false
		if snap, ok := s.runningConfigFor(id); ok && s.process.IsRunning() {
			live = snap
			hasSnapshot = true
		}

		// context_size resolves 0 → model's trained context length in every
		// other surface (see f6be200). Do the same on both sides so we don't
		// flag a spurious "pending" diff between e.g. configured=0 and
		// live=131072 when they mean the same thing.
		resolveCtx := func(v int) int {
			if v == 0 {
				return m.ContextLength
			}
			return v
		}
		liveCtx := resolveCtx(live.ContextSize)
		configuredCtx := resolveCtx(cfg.ContextSize)

		// How the context is divided between conversations served at once
		// (see ModelConfig.ContextLayoutFor): context_per_request is the
		// most one conversation can use, which clients compact on.
		target := s.activeTarget()
		liveLayout := live.ContextLayoutFor(m.ContextLength, target)
		configuredLayout := cfg.ContextLayoutFor(m.ContextLength, target)

		configMap := map[string]any{
			"enabled":             live.Enabled,
			"gpu_layers":          live.GPULayers,
			"context_size":        liveCtx,
			"parallel":            liveLayout.Slots,
			"context_shared":      liveLayout.Shared,
			"context_pool":        liveLayout.Pool,
			"context_per_request": liveLayout.PerConversation,
			"threads":             live.Threads,
			"flash_attention":     live.FlashAttention,
		}
		// Optional string fields: include the key when either side has a
		// value, so an edit that *clears* the field still shows up as a
		// pending change rather than silently disappearing.
		if live.TensorSplit != "" || cfg.TensorSplit != "" {
			configMap["tensor_split"] = live.TensorSplit
		}
		if live.KVCacheQuant != "" || cfg.KVCacheQuant != "" {
			configMap["kv_cache_quant"] = live.KVCacheQuant
		}
		if live.MmprojPath != "" || cfg.MmprojPath != "" {
			configMap["mmproj_path"] = live.MmprojPath
		}

		if hasSnapshot {
			if cfg.Enabled != live.Enabled {
				configMap["enabled_pending"] = cfg.Enabled
			}
			if cfg.GPULayers != live.GPULayers {
				configMap["gpu_layers_pending"] = cfg.GPULayers
			}
			if liveCtx != configuredCtx {
				configMap["context_size_pending"] = configuredCtx
			}
			if liveLayout.Slots != configuredLayout.Slots {
				configMap["parallel_pending"] = configuredLayout.Slots
			}
			if liveLayout.Shared != configuredLayout.Shared {
				configMap["context_shared_pending"] = configuredLayout.Shared
			}
			if liveLayout.Pool != configuredLayout.Pool {
				configMap["context_pool_pending"] = configuredLayout.Pool
			}
			if liveLayout.PerConversation != configuredLayout.PerConversation {
				configMap["context_per_request_pending"] = configuredLayout.PerConversation
			}
			if cfg.Threads != live.Threads {
				configMap["threads_pending"] = cfg.Threads
			}
			if cfg.FlashAttention != live.FlashAttention {
				configMap["flash_attention_pending"] = cfg.FlashAttention
			}
			if cfg.TensorSplit != live.TensorSplit {
				configMap["tensor_split_pending"] = cfg.TensorSplit
			}
			if cfg.KVCacheQuant != live.KVCacheQuant {
				configMap["kv_cache_quant_pending"] = cfg.KVCacheQuant
			}
			if cfg.MmprojPath != live.MmprojPath {
				configMap["mmproj_path_pending"] = cfg.MmprojPath
			}
		}
		info["config"] = configMap
	}

	respondJSON(w, info)
}

func (s *Server) handleDeleteModel(w http.ResponseWriter, r *http.Request) {
	id := s.registry.ResolveID(chi.URLParam(r, "id"))
	// A fork instance runs the model's files; deleting them would break
	// it, and removing the record would leave it with no model.
	if s.forks != nil {
		for _, inst := range s.forks.Instances() {
			if inst.ModelID == id {
				http.Error(w, fmt.Sprintf("Fork instance %s runs this model. Change or delete the instance first.", inst.ID), http.StatusConflict)
				return
			}
		}
	}

	var err error
	if r.URL.Query().Get("keep_files") == "true" {
		err = s.registry.Remove(id)
	} else {
		if users := s.strataModelUsers(id); len(users) > 0 {
			http.Error(w, fmt.Sprintf("The Strata instance %s uses the files of this model. Delete the instance, or give it another model.", joinAnd(users)), http.StatusConflict)
			return
		}
		err = s.registry.Delete(id)
	}
	if err != nil {
		http.Error(w, err.Error(), registryErrorStatus(err, http.StatusNotFound))
		return
	}
	if err := s.registry.RemoveNgramCacheFile(id); err != nil {
		slog.Warn("failed to remove the learned n-gram file", "model", id, "error", err)
	}

	s.scanStrataLibrary()

	// Regenerate preset INI so the router doesn't reference a deleted model
	if _, err := s.registry.WritePresetINI(s.activeTarget()); err != nil {
		slog.Warn("failed to regenerate preset INI after delete", "error", err)
	}

	if isHTMX(r) {
		w.Header().Set("HX-Trigger", `{"gpuMapChanged":true,"modelsChanged":true}`)
		w.WriteHeader(http.StatusOK)
		return
	}

	w.WriteHeader(http.StatusNoContent)
}

// routerKnownStates queries the router for all known models and returns a map
// from {model ID, name, alias} → status value. Empty map if the router is down.
func (s *Server) routerKnownStates() map[string]string {
	routerKnown := make(map[string]string)
	routerModels, err := s.process.ListModels()
	if err != nil {
		return routerKnown
	}
	for _, rm := range routerModels {
		routerKnown[rm.ID] = rm.Status.Value
		if rm.Model != "" {
			routerKnown[rm.Model] = rm.Status.Value
		}
		for _, alias := range rm.Aliases {
			routerKnown[alias] = rm.Status.Value
		}
	}
	return routerKnown
}

// routerStateFor returns the status for the first of names present in a
// routerKnownStates() map, and whether any of the names was found.
func routerStateFor(states map[string]string, names ...string) (string, bool) {
	for _, n := range names {
		if st, ok := states[n]; ok {
			return st, true
		}
	}
	return "", false
}

// renderModelCard writes one model_card partial. defaultID is the model
// requests to the virtual model name go to now (defaultTargetIDs), which
// gets a badge.
func (s *Server) renderModelCard(w http.ResponseWriter, m *models.Model, routerKnown map[string]string, isOrphan, isIncomplete bool, defaultID string) {
	// Look up router state under any of the names the router might know this
	// model by. The router's primary ID is the auto-discovery section name
	// (RouterName), but it may also surface m.ID or PublicName via aliases.
	// Falling back through all three avoids a false-positive "restart needed"
	// indicator when the router does know about the model under a different key.
	routerName := s.registry.RouterName(m.ID)
	state := routerKnown[routerName]
	if state == "" {
		state = routerKnown[m.ID]
	}
	if state == "" {
		state = routerKnown[m.PublicName()]
	}

	vramGB := models.BytesToGiB(m.SizeBytes) + 0.2
	enabled := true
	gpuLabel := ""
	var aliases []string
	cfg, err := s.registry.GetConfig(m.ID)
	if err != nil {
		cfg = nil
	}
	if cfg != nil {
		vramGB = models.VRAMEstimateForConfigOn(m, cfg, models.DeviceCountForConfig(cfg, len(s.monitor.Current().GPU)))
		enabled = cfg.Enabled
		if cfg.GPUAssign != "" && cfg.GPUAssign != "all" {
			gpuLabel = models.GPUAssignLabel(cfg.GPUAssign)
		}
		aliases = cfg.Aliases
	}

	pendingEnable := enabled && state == "" && s.process.IsRunning()
	pendingDisable := !enabled && state != "" && s.process.IsRunning()
	configChanged := s.isDirty(m.ID) && state != "" && s.process.IsRunning()

	org, base := m.OrgAndBase()
	searchText := strings.ToLower(strings.Join([]string{
		org, base, m.Quant, m.PublicName(), m.ModelID, m.Arch,
		strings.Join(aliases, " "),
	}, " "))

	data := modelCardView{
		Model:             *m,
		IsActive:          state == "loaded" || state == "loading",
		IsEnabled:         enabled,
		PendingEnable:     pendingEnable,
		PendingDisable:    pendingDisable,
		NeedsReload:       configChanged,
		HasVision:         m.HasVision(cfg),
		CallsTools:        m.CallsTools(cfg),
		HasAudio:          m.UnderstandsAudio(cfg),
		Speaks:            m.Speaks(cfg),
		Decides:           m.Decides(),
		ChatsToo:          m.CanChat(cfg),
		GPULabel:          gpuLabel,
		ServiceState:      state,
		VRAMGB:            vramGB,
		IsOrphan:          isOrphan,
		IsIncomplete:      isIncomplete,
		ResumeFilename:    m.Filename,
		SearchText:        searchText,
		CanAutoconfig:     m.Kind() == models.KindChat && !isOrphan && !isIncomplete,
		RerankHeadWarning: rerankHeadWarningFor(m),
		CPUOnlyWarning:    cpuOnlyWarningFor(m),
	}
	if m.ID == defaultID {
		data.DefaultBadge = s.defaultBadgeTitle()
	}
	_, data.CanUpdate = s.updateTargets(m)
	data.BrowseRepoURL = s.browseRepoURL(m)
	// nil in the render tests, which build a server without the store.
	var latest *autotune.Autotune
	if s.tuneStore != nil {
		if rec, ok := s.tuneStore.LatestForModel(m.ID); ok {
			latest = rec
		}
	}
	data.Autotune = latest.Card()
	s.renderPartial(w, "model_card", data)
}

// modelCardView is what the model_card partial renders. Named so the
// render tests build the same shape.
type modelCardView struct {
	models.Model
	IsActive       bool
	IsEnabled      bool
	PendingEnable  bool
	PendingDisable bool
	NeedsReload    bool
	HasVision      bool
	CallsTools     bool // see models.Model.CallsTools
	HasAudio       bool // understands speech
	Speaks         bool // makes speech
	// Decides is a decision model (/v1/systemone); ChatsToo says it also
	// answers chat (granite-switch).
	Decides        bool
	ChatsToo       bool
	GPULabel       string
	ServiceState   string
	VRAMGB         float64
	IsOrphan       bool
	IsIncomplete   bool
	ResumeFilename string
	SearchText     string
	CanAutoconfig  bool
	// RerankHeadWarning titles the "check file" badge (see rerankHeadWarning).
	RerankHeadWarning string
	// CPUOnlyWarning titles the "CPU only" badge (see cpuOnlyWarning).
	CPUOnlyWarning string
	// DefaultBadge titles the "default" badge of the model requests to
	// the virtual model name go to now; "" for every other model.
	DefaultBadge string
	// CanUpdate is set for a model downloaded from a repository, which
	// the Update button can check against it.
	CanUpdate bool
	// BrowseRepoURL opens the model's repository on the Download page,
	// to get another quant or the mmproj file. "" for embedding and
	// reranking models and for models without a repository.
	BrowseRepoURL string
	// Autotune is the state of this model's latest autotune run, so a
	// finished run is visible on the card rather than only behind the
	// button that started it.
	Autotune autotune.CardState
}

// browseRepoURL is the Download page link that opens the file list of
// the repository m came from. Only chat models get one: the Download
// page lists other quants and the mmproj file, which matter for chat
// models only.
func (s *Server) browseRepoURL(m *models.Model) string {
	if m.Kind() != models.KindChat {
		return ""
	}
	source := modelsource.NormalizeSource(m.Source)
	if s.sourceClient(source).ModelURL(m.ModelID) == "" {
		return ""
	}
	return "/models/browse?" + url.Values{"repo": {m.ModelID}, "source": {source}}.Encode()
}

// renderModelList renders the shared model list used by the chat, embedding
// and reranking sections as a flat list of cards, sorted by base name then quant. When
// withFilter is true, a filter input is emitted above the list.
func (s *Server) renderModelList(w http.ResponseWriter, r *http.Request, modelList []*models.Model, pending []models.PendingConfig, withFilter bool) {
	routerKnown := s.routerKnownStates()

	orphanSet := make(map[string]bool)
	for _, m := range s.registry.FindOrphans() {
		orphanSet[m.ID] = true
	}

	incompleteSet := make(map[string]bool)
	for _, m := range s.registry.IncompleteRegistered() {
		incompleteSet[m.ID] = true
	}

	// Merge installed models and pending ghost entries into one sequence
	// sorted by the same (base, quant) key, so a ghost sits next to
	// installed quants of its base model or stands alone for an absent
	// one. OrgAndBase is pure ModelID text, so a stub Model computes the
	// key for pending entries.
	type listEntry struct {
		base, quant string
		m           *models.Model
		p           *models.PendingConfig
	}
	entries := make([]listEntry, 0, len(modelList)+len(pending))
	for _, m := range modelList {
		_, base := m.OrgAndBase()
		entries = append(entries, listEntry{base: strings.ToLower(base), quant: strings.ToLower(m.Quant), m: m})
	}
	for i := range pending {
		p := &pending[i]
		_, base := (&models.Model{ModelID: p.ModelID}).OrgAndBase()
		entries = append(entries, listEntry{base: strings.ToLower(base), quant: strings.ToLower(p.Quant), p: p})
	}
	sort.SliceStable(entries, func(i, j int) bool {
		if entries[i].base != entries[j].base {
			return entries[i].base < entries[j].base
		}
		return entries[i].quant < entries[j].quant
	})

	if withFilter {
		w.Write([]byte(`<div class="model-list-controls"><input type="search" class="model-filter" placeholder="Filter by name, quant, architecture…" oninput="filterModels(this.value)" autocomplete="off"></div>`))
	}

	defaultID, _ := s.defaultTargetIDs()
	w.Write([]byte(`<div class="model-card-list">`))
	w.Write([]byte(`<div class="model-card-header"><span></span><span>Model</span><span>Quant</span><span title="Estimated VRAM at the configured context size">VRAM Est.</span><span>Size</span><span></span></div>`))
	for _, e := range entries {
		if e.m != nil {
			s.renderModelCard(w, e.m, routerKnown, orphanSet[e.m.ID], incompleteSet[e.m.ID], defaultID)
		} else {
			s.renderPendingCard(w, e.p)
		}
	}
	w.Write([]byte(`</div>`))
}

// pendingCardData feeds the pending_card partial.
type pendingCardData struct {
	*models.PendingConfig
	Ident  string // DOM id suffix for the card and its download slot
	Search string // lower-cased text the list filter matches
}

// renderPendingCard renders a ghost card for a backup-imported config
// whose model isn't installed yet: greyed, identity + imported date, a
// Download button (inline response mode — the table-shaped progress
// partial can't live in a card) and a Discard button whose 204 +
// HX-Trigger response refreshes the whole listing.
func (s *Server) renderPendingCard(w http.ResponseWriter, p *models.PendingConfig) {
	s.renderPartial(w, "pending_card", pendingCardData{
		PendingConfig: p,
		Ident:         domID(p.ModelID + "-" + p.Quant),
		Search:        strings.ToLower(p.ModelID + " " + p.Quant + " pending"),
	})
}
