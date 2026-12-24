package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/tmac1973/llama-toolchest/internal/huggingface"
	"github.com/tmac1973/llama-toolchest/internal/models"
	"github.com/tmac1973/llama-toolchest/internal/radconvert"
	"github.com/tmac1973/llama-toolchest/internal/radiance"
)

type convertPageData struct {
	pageData
	EngineErr   string
	InContainer bool
	ReadOnly    string
	Presets     []radconvert.TargetPreset
	HasHFToken  bool
}

func (s *Server) requireRadianceConvert(w http.ResponseWriter, needEngine bool) bool {
	if !s.radianceOn() {
		respondJSONStatus(w, http.StatusConflict, map[string]string{
			"error": "Radiance support is turned off in Settings.",
		})
		return false
	}
	if s.radConvert == nil || s.radConvertRunner == nil {
		respondJSONStatus(w, http.StatusConflict, map[string]string{
			"error": "Radiance converter is not initialized.",
		})
		return false
	}
	if needEngine && s.engine == nil {
		respondJSONStatus(w, http.StatusConflict, map[string]string{
			"error": radianceEngineNeeded,
		})
		return false
	}
	return true
}

func (s *Server) handleConvertPage(w http.ResponseWriter, r *http.Request) {
	if !s.radianceOn() {
		http.NotFound(w, r)
		return
	}
	cfg := s.cfgCopy()
	engErr := ""
	if s.engine == nil && s.engineErr != nil {
		engErr = s.engineErr.Error()
	} else if s.engine == nil {
		engErr = radianceEngineNeeded
	}
	ro := ""
	if s.radConvert != nil {
		ro = s.radConvert.ReadOnlyReason()
	}
	s.render(w, "convert.html", convertPageData{
		pageData:    pageData{Title: "Convert", Nav: "convert"},
		EngineErr:   engErr,
		InContainer: s.inContainer(),
		ReadOnly:    ro,
		Presets:     radconvert.TargetPresets(s.monitor.Current()),
		HasHFToken:  strings.TrimSpace(cfg.HFToken) != "",
	})
}

func (s *Server) handleConvertImages(w http.ResponseWriter, r *http.Request) {
	if !s.requireRadianceConvert(w, false) {
		return
	}
	tags, tagErr := s.radianceTags(r.Context())
	type imgChoice struct {
		Ref       string `json:"ref"`
		Tag       string `json:"tag"`
		SizeBytes int64  `json:"size_bytes,omitempty"`
	}
	var out []imgChoice
	for _, t := range tags {
		out = append(out, imgChoice{
			Ref:       radianceRepo + ":" + t.Name,
			Tag:       t.Name,
			SizeBytes: t.SizeBytes,
		})
	}
	resp := map[string]any{"images": out}
	if tagErr != nil {
		resp["warning"] = tagErr.Error()
	}
	respondJSON(w, resp)
}

func (s *Server) handleConvertSources(w http.ResponseWriter, r *http.Request) {
	if !s.requireRadianceConvert(w, false) {
		return
	}
	cfg := s.cfgCopy()
	files := radiance.ListModelFiles(cfg.ModelsPath())
	var checkpoints, radFiles []radiance.ModelFile
	for _, f := range files {
		if f.IsDir {
			checkpoints = append(checkpoints, f)
		} else {
			radFiles = append(radFiles, f)
		}
	}
	respondJSON(w, map[string]any{
		"checkpoints": checkpoints,
		"rad_files":   radFiles,
	})
}

func (s *Server) handleConvertProbe(w http.ResponseWriter, r *http.Request) {
	if !s.requireRadianceConvert(w, true) {
		return
	}
	var req struct {
		Image string `json:"image"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 1<<20)).Decode(&req); err != nil {
		respondJSONStatus(w, http.StatusBadRequest, map[string]string{"error": "invalid JSON: " + err.Error()})
		return
	}
	p, err := s.radiancePlacement(r.Context())
	if err != nil {
		respondJSONStatus(w, http.StatusConflict, map[string]string{"error": err.Error()})
		return
	}
	cacheDir := radconvert.ImageCacheDir(s.cfgCopy().DataDir)
	info, err := radconvert.ProbeImage(r.Context(), s.engine, p, cacheDir, strings.TrimSpace(req.Image), nil)
	if err != nil {
		respondJSONStatus(w, http.StatusBadGateway, map[string]string{"error": err.Error()})
		return
	}
	respondJSON(w, info)
}

func (s *Server) handleConvertDiscover(w http.ResponseWriter, r *http.Request) {
	if !s.requireRadianceConvert(w, false) {
		return
	}
	cfg := s.cfgCopy()
	imgRef := strings.TrimSpace(r.URL.Query().Get("image"))
	q := strings.TrimSpace(r.URL.Query().Get("q"))

	var imgInfo radconvert.ImageInfo
	var probeErr string
	if imgRef != "" && s.engine != nil {
		if p, perr := s.radiancePlacement(r.Context()); perr == nil {
			if pi, err := radconvert.ProbeImage(r.Context(), s.engine, p, radconvert.ImageCacheDir(cfg.DataDir), imgRef, nil); err == nil {
				imgInfo = pi
			} else {
				probeErr = err.Error()
			}
		}
	}

	curated := radconvert.CuratedCompatibleModels(imgInfo, q)
	var hfResults []radconvert.DiscoverModel
	var searchErr string
	if q != "" && s.hfClient != nil {
		raw, err := s.hfClient.SearchTag(r.Context(), "safetensors", q, huggingface.SortDownloads, 25)
		if err != nil {
			searchErr = err.Error()
		} else {
			hfResults = radconvert.AnnotateHFSearchForRadiance(raw, imgInfo)
		}
	}

	respondJSON(w, map[string]any{
		"image":           imgRef,
		"supported_archs": radconvert.SupportedLLMArchFamilies(imgInfo),
		"curated":         curated,
		"hf_results":      hfResults,
		"probe_warning":   probeErr,
		"search_error":    searchErr,
	})
}

func (s *Server) handleConvertInspect(w http.ResponseWriter, r *http.Request) {
	if !s.requireRadianceConvert(w, false) {
		return
	}
	var req struct {
		Image            string                `json:"image"`
		Source           radconvert.SourceSpec `json:"source"`
		Target           radconvert.TargetSpec `json:"target"`
		CustomRecipeText string                `json:"custom_recipe_text,omitempty"`
		GPUs             []int                 `json:"gpus,omitempty"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 2<<20)).Decode(&req); err != nil {
		respondJSONStatus(w, http.StatusBadRequest, map[string]string{"error": "invalid JSON: " + err.Error()})
		return
	}

	cfg := s.cfgCopy()
	var spec radconvert.ModelSpec
	var cardText string
	var err error
	var estDownloadBytes int64

	switch req.Source.Kind {
	case radconvert.SourceLocalCheckpoint:
		dir := filepath.Join(cfg.ModelsPath(), models.RadModelsDirName, req.Source.LocalPath)
		spec, err = radconvert.ReadLocalConfigJSON(dir)
		if err != nil {
			respondJSONStatus(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
			return
		}
		spec.SourceRepo = req.Source.LocalPath
		if raw, rerr := os.ReadFile(filepath.Join(dir, "README.md")); rerr == nil {
			cardText = string(raw)
		}
	case radconvert.SourceHFRepo:
		repo := strings.TrimSpace(req.Source.Repo)
		if repo == "" {
			respondJSONStatus(w, http.StatusBadRequest, map[string]string{"error": "Hugging Face repository is required"})
			return
		}
		if s.hfClient == nil {
			respondJSONStatus(w, http.StatusConflict, map[string]string{"error": "Hugging Face client is unavailable"})
			return
		}
		rawCfg, ferr := s.hfClient.FetchRawFile(r.Context(), repo, "main", "config.json", 4<<20)
		if ferr != nil {
			respondJSONStatus(w, http.StatusBadGateway, map[string]string{"error": ferr.Error()})
			return
		}
		spec, err = radconvert.ParseConfigJSON(rawCfg)
		if err != nil {
			respondJSONStatus(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
			return
		}
		spec.SourceRepo = repo
		if idxRaw, ierr := s.hfClient.FetchRawFile(r.Context(), repo, "main", "model.safetensors.index.json", 8<<20); ierr == nil {
			spec.ApplySafetensorsIndex(idxRaw)
		}
		if readmeRaw, rerr := s.hfClient.FetchRawFile(r.Context(), repo, "main", "README.md", 256<<10); rerr == nil {
			cardText = string(readmeRaw)
		}
		localDir := filepath.Join(cfg.ModelsPath(), models.RadModelsDirName, models.SafeModelID(repo))
		if !radiance.CheckpointComplete(localDir) {
			bf16Est := spec.EstimatedDenseBytesBF16 + spec.EstimatedExpertBytesBF16
			estDownloadBytes = spec.IndexTotalBytes
			if estDownloadBytes <= 0 || (bf16Est > 0 && estDownloadBytes > bf16Est*3) {
				estDownloadBytes = bf16Est
			}
		}
	default:
		respondJSONStatus(w, http.StatusBadRequest, map[string]string{"error": "source.kind must be local_checkpoint or hf_repo"})
		return
	}

	var imgInfo radconvert.ImageInfo
	var probeErr string
	if strings.TrimSpace(req.Image) != "" && s.engine != nil {
		if p, perr := s.radiancePlacement(r.Context()); perr == nil {
			if pi, err := radconvert.ProbeImage(r.Context(), s.engine, p, radconvert.ImageCacheDir(cfg.DataDir), strings.TrimSpace(req.Image), nil); err == nil {
				imgInfo = pi
			} else {
				probeErr = err.Error()
			}
		}
	}

	var custom []radconvert.StockRecipe
	if strings.TrimSpace(req.CustomRecipeText) != "" {
		if verr := radconvert.ValidateRecipe(req.CustomRecipeText); verr != nil {
			respondJSONStatus(w, http.StatusBadRequest, map[string]string{"error": "custom recipe: " + verr.Error()})
			return
		}
		custom = []radconvert.StockRecipe{radconvert.ParseStockRecipe("custom.recipe", "", req.CustomRecipeText)}
	}

	presets := radconvert.TargetPresets(s.monitor.Current())
	target := req.Target
	if target.TP <= 0 && len(presets) > 0 {
		target = presets[0].Target
	}
	fitPlan := radconvert.Plan(spec, imgInfo, target, custom)

	// Disk space preflight estimate.
	var estRAD int64
	if len(fitPlan.Candidates) > 0 {
		estRAD = fitPlan.Candidates[0].EstimatedRADBytes
	}
	diskRes, diskErr := radconvert.CheckDiskSpace(cfg.ModelsPath(), cfg.DataDir, radconvert.DiskRequirement{
		ModelsBytes: estDownloadBytes + estRAD,
		DataBytes:   fitPlan.EstimatedCalibRAMMiB << 20,
	})
	diskErrMsg := ""
	if diskErr != nil {
		diskErrMsg = diskErr.Error()
	}

	// GPU conflict check for selected GPUs (defaulting to all detected GPUs).
	checkGPUs := req.GPUs
	if len(checkGPUs) == 0 {
		for _, pr := range presets {
			if len(pr.GPUIndices) > len(checkGPUs) {
				checkGPUs = pr.GPUIndices
			}
		}
	}
	var conflicts radconvert.GPUConflictReport
	if len(checkGPUs) > 0 && s.radConvertCoord != nil {
		conflicts, _ = s.radConvertCoord.CheckConflicts(checkGPUs)
	}

	respondJSON(w, map[string]any{
		"model_spec":      spec,
		"card_preview":    truncateText(cardText, 4000),
		"has_card":        strings.TrimSpace(cardText) != "",
		"image_info":      imgInfo,
		"probe_warning":   probeErr,
		"presets":         presets,
		"fit_plan":        fitPlan,
		"disk":            diskRes,
		"disk_error":      diskErrMsg,
		"gpu_conflicts":   conflicts,
		"download_bytes":  estDownloadBytes,
	})
}

func (s *Server) handleConvertJobsList(w http.ResponseWriter, r *http.Request) {
	if !s.requireRadianceConvert(w, false) {
		return
	}
	jobs := s.radConvert.Jobs()
	activeID, queued := s.radConvertRunner.Status()
	if isHTMX(r) {
		respondHTML(w)
		s.renderPartial(w, "convert_jobs", map[string]any{
			"Jobs":            jobs,
			"ActiveID":        activeID,
			"Queued":          queued,
			"ActivePublishes": s.radConvertPubs.activeSnapshots(),
		})
		return
	}
	respondJSON(w, map[string]any{
		"jobs":      jobs,
		"active_id": activeID,
		"queued":    queued,
	})
}

func (s *Server) handleConvertJobCreate(w http.ResponseWriter, r *http.Request) {
	if !s.requireRadianceConvert(w, true) {
		return
	}
	var job radconvert.Job
	if err := json.NewDecoder(io.LimitReader(r.Body, 2<<20)).Decode(&job); err != nil {
		respondJSONStatus(w, http.StatusBadRequest, map[string]string{"error": "invalid JSON: " + err.Error()})
		return
	}
	// Pre-check locked GPU conflicts when GPU stages are requested.
	if radconvert.NeedsGPUWindow(job) && s.radConvertCoord != nil && len(job.GPUs) > 0 {
		rep, err := s.radConvertCoord.CheckConflicts(job.GPUs)
		if err != nil {
			respondJSONStatus(w, http.StatusConflict, map[string]string{"error": err.Error()})
			return
		}
		if rep.HasLockedRadiance {
			respondJSONStatus(w, http.StatusConflict, map[string]string{"error": "One or more selected GPUs are held by a locked Radiance instance. Unlock it on the Server page first."})
			return
		}
	}
	created, err := s.radConvertRunner.Enqueue(job)
	if err != nil {
		respondJSONStatus(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	respondJSONStatus(w, http.StatusCreated, created)
}

func (s *Server) handleConvertJobGet(w http.ResponseWriter, r *http.Request) {
	if !s.requireRadianceConvert(w, false) {
		return
	}
	job, err := s.radConvert.Job(chi.URLParam(r, "id"))
	if errors.Is(err, radconvert.ErrNotFound) {
		respondJSONStatus(w, http.StatusNotFound, map[string]string{"error": "job not found"})
		return
	}
	if err != nil {
		respondJSONStatus(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	respondJSON(w, job)
}

func (s *Server) handleConvertJobPatch(w http.ResponseWriter, r *http.Request) {
	if !s.requireRadianceConvert(w, false) {
		return
	}
	var patch radconvert.JobPatch
	if err := json.NewDecoder(io.LimitReader(r.Body, 2<<20)).Decode(&patch); err != nil {
		respondJSONStatus(w, http.StatusBadRequest, map[string]string{"error": "invalid JSON: " + err.Error()})
		return
	}
	updated, err := s.radConvertRunner.UpdateJobForResume(chi.URLParam(r, "id"), patch)
	if errors.Is(err, radconvert.ErrNotFound) {
		respondJSONStatus(w, http.StatusNotFound, map[string]string{"error": "job not found"})
		return
	}
	if err != nil {
		respondJSONStatus(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	respondJSON(w, updated)
}

func (s *Server) handleConvertJobCancel(w http.ResponseWriter, r *http.Request) {
	if !s.requireRadianceConvert(w, false) {
		return
	}
	if err := s.radConvertRunner.Cancel(chi.URLParam(r, "id")); err != nil {
		respondJSONStatus(w, http.StatusConflict, map[string]string{"error": err.Error()})
		return
	}
	respondJSON(w, map[string]string{"status": "canceled"})
}

func (s *Server) handleConvertJobResume(w http.ResponseWriter, r *http.Request) {
	if !s.requireRadianceConvert(w, true) {
		return
	}
	updated, err := s.radConvertRunner.Resume(chi.URLParam(r, "id"))
	if errors.Is(err, radconvert.ErrNotFound) {
		respondJSONStatus(w, http.StatusNotFound, map[string]string{"error": "job not found"})
		return
	}
	if err != nil {
		respondJSONStatus(w, http.StatusConflict, map[string]string{"error": err.Error()})
		return
	}
	respondJSON(w, updated)
}

func (s *Server) handleConvertJobRestoreGPUs(w http.ResponseWriter, r *http.Request) {
	if !s.requireRadianceConvert(w, false) {
		return
	}
	if err := s.radConvertRunner.RestoreJobGPUs(r.Context(), chi.URLParam(r, "id")); err != nil {
		respondJSONStatus(w, http.StatusConflict, map[string]string{"error": err.Error()})
		return
	}
	respondJSON(w, map[string]string{"status": "restoring"})
}

func (s *Server) handleConvertJobDelete(w http.ResponseWriter, r *http.Request) {
	if !s.requireRadianceConvert(w, false) {
		return
	}
	if err := s.radConvertRunner.Delete(chi.URLParam(r, "id")); err != nil {
		respondJSONStatus(w, http.StatusConflict, map[string]string{"error": err.Error()})
		return
	}
	if isHTMX(r) {
		s.handleConvertJobsList(w, r)
		return
	}
	respondJSON(w, map[string]string{"status": "deleted"})
}

func (s *Server) handleConvertJobLogs(w http.ResponseWriter, r *http.Request) {
	if !s.requireRadianceConvert(w, false) {
		return
	}
	id := chi.URLParam(r, "id")
	if _, err := s.radConvert.Job(id); err != nil {
		http.NotFound(w, r)
		return
	}
	flusher, ok := w.(http.Flusher)
	if !ok {
		http.Error(w, "streaming unsupported", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("Connection", "keep-alive")

	// Send persisted/recent history first if broadcaster history is empty.
	ch := s.radConvertRunner.SubscribeLogs(id)
	defer s.radConvertRunner.UnsubscribeLogs(id, ch)

	sendLine := func(line string) {
		fmt.Fprintf(w, "data: %s\n\n", strings.ReplaceAll(line, "\n", " "))
		flusher.Flush()
	}
	// If job already finished and broadcaster had no lines, replay from log file.
	if j, err := s.radConvert.Job(id); err == nil && j.Status != radconvert.JobStatusRunning && j.Status != radconvert.JobStatusQueued {
		for _, line := range s.radConvertRunner.RecentLogs(id) {
			sendLine(line)
		}
		return
	}

	keepalive := time.NewTicker(15 * time.Second)
	defer keepalive.Stop()
	for {
		select {
		case <-r.Context().Done():
			return
		case line, ok := <-ch:
			if !ok {
				return
			}
			sendLine(line)
		case <-keepalive.C:
			fmt.Fprint(w, ": ping\n\n")
			flusher.Flush()
		}
	}
}

func (s *Server) handleConvertDeleteSourceCheckpoint(w http.ResponseWriter, r *http.Request) {
	if !s.requireRadianceConvert(w, false) {
		return
	}
	job, err := s.radConvert.Job(chi.URLParam(r, "id"))
	if errors.Is(err, radconvert.ErrNotFound) {
		respondJSONStatus(w, http.StatusNotFound, map[string]string{"error": "job not found"})
		return
	}
	if err != nil {
		respondJSONStatus(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	rel := strings.TrimSpace(job.Source.LocalPath)
	if rel == "" && job.Source.Repo != "" {
		rel = models.SafeModelID(job.Source.Repo)
	}
	if rel == "" || strings.Contains(rel, "..") || strings.HasPrefix(rel, "/") || strings.HasPrefix(rel, "local--") {
		respondJSONStatus(w, http.StatusBadRequest, map[string]string{"error": "no removable source checkpoint path recorded for this job"})
		return
	}

	// Refuse if any running/starting Radiance instance uses this checkpoint.
	if s.radiance != nil {
		for _, inst := range s.radiance.Instances() {
			if !s.radianceActive(inst.ID) {
				continue
			}
			for _, m := range inst.Models {
				if m.File == rel || strings.HasPrefix(m.File, rel+"/") {
					respondJSONStatus(w, http.StatusConflict, map[string]string{
						"error": fmt.Sprintf("Cannot delete source checkpoint %s: Radiance instance %s is currently serving it.", rel, inst.ID),
					})
					return
				}
			}
		}
	}
	// Refuse if any active/queued converter job uses it.
	for _, j := range s.radConvert.Jobs() {
		if j.ID == job.ID || (j.Status != radconvert.JobStatusQueued && j.Status != radconvert.JobStatusRunning) {
			continue
		}
		if j.Source.LocalPath == rel || (j.Source.Repo != "" && models.SafeModelID(j.Source.Repo) == rel) {
			respondJSONStatus(w, http.StatusConflict, map[string]string{
				"error": fmt.Sprintf("Cannot delete source checkpoint %s: job %s is currently using it.", rel, j.ID),
			})
			return
		}
	}

	fullPath := filepath.Join(s.radModelsDir(), rel)
	freed := radconvert.DirSize(fullPath)
	if err := os.RemoveAll(fullPath); err != nil {
		respondJSONStatus(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	respondJSON(w, map[string]any{
		"status":      "deleted",
		"path":        rel,
		"freed_bytes": freed,
	})
}

func (s *Server) handleConvertCalibrationsList(w http.ResponseWriter, r *http.Request) {
	if !s.requireRadianceConvert(w, false) {
		return
	}
	cals := s.radConvert.Calibrations()
	corpora := append([]radconvert.CorpusEntry{radconvert.StarterCorpusEntry()}, s.radConvert.Corpora()...)
	if isHTMX(r) {
		respondHTML(w)
		s.renderPartial(w, "convert_calibrations", map[string]any{
			"Calibrations": cals,
			"Corpora":      corpora,
		})
		return
	}
	respondJSON(w, map[string]any{"calibrations": cals})
}

func (s *Server) handleConvertCalibrationDelete(w http.ResponseWriter, r *http.Request) {
	if !s.requireRadianceConvert(w, false) {
		return
	}
	if err := s.radConvertRunner.DeleteCalibration(chi.URLParam(r, "id")); err != nil {
		respondJSONStatus(w, http.StatusConflict, map[string]string{"error": err.Error()})
		return
	}
	if isHTMX(r) {
		s.handleConvertCalibrationsList(w, r)
		return
	}
	respondJSON(w, map[string]string{"status": "deleted"})
}

func (s *Server) handleConvertCorporaList(w http.ResponseWriter, r *http.Request) {
	if !s.requireRadianceConvert(w, false) {
		return
	}
	corpora := append([]radconvert.CorpusEntry{radconvert.StarterCorpusEntry()}, s.radConvert.Corpora()...)
	respondJSON(w, map[string]any{"corpora": corpora})
}

func (s *Server) handleConvertCorpusCreate(w http.ResponseWriter, r *http.Request) {
	if !s.requireRadianceConvert(w, false) {
		return
	}
	var req struct {
		Name        string `json:"name"`
		JSONL       string `json:"jsonl"`
		BlendBaseID string `json:"blend_base_id,omitempty"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 8<<20)).Decode(&req); err != nil {
		respondJSONStatus(w, http.StatusBadRequest, map[string]string{"error": "invalid JSON: " + err.Error()})
		return
	}
	id := radconvert.NewJobID("corpus")
	var entry radconvert.CorpusEntry
	var err error
	if strings.TrimSpace(req.BlendBaseID) != "" {
		entry, err = radconvert.BlendCorpora(s.cfgCopy().DataDir, s.radConvert, req.BlendBaseID, []byte(req.JSONL), id, req.Name)
	} else {
		entry, err = radconvert.SaveCustomCorpus(s.cfgCopy().DataDir, s.radConvert, id, req.Name, radconvert.CorpusCustom, []byte(req.JSONL))
	}
	if err != nil {
		respondJSONStatus(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	respondJSONStatus(w, http.StatusCreated, entry)
}

func (s *Server) handleConvertCorpusDelete(w http.ResponseWriter, r *http.Request) {
	if !s.requireRadianceConvert(w, false) {
		return
	}
	if err := s.radConvertRunner.DeleteCorpus(chi.URLParam(r, "id")); err != nil {
		respondJSONStatus(w, http.StatusConflict, map[string]string{"error": err.Error()})
		return
	}
	if isHTMX(r) {
		s.handleConvertCalibrationsList(w, r)
		return
	}
	respondJSON(w, map[string]string{"status": "deleted"})
}

func (s *Server) handleConvertAssistantModels(w http.ResponseWriter, r *http.Request) {
	if !s.requireRadianceConvert(w, false) {
		return
	}
	respondJSON(w, map[string]any{"models": s.ListAssistantModels()})
}

func (s *Server) handleConvertAssistantReadiness(w http.ResponseWriter, r *http.Request) {
	if !s.requireRadianceConvert(w, false) {
		return
	}
	modelRef := r.URL.Query().Get("model")
	respondJSON(w, s.AssistantReadiness(r.Context(), modelRef))
}

func writeAssistantError(w http.ResponseWriter, err error) {
	var restoring *ErrModelRestoring
	if errors.As(err, &restoring) {
		respondJSONStatus(w, http.StatusAccepted, map[string]string{
			"status":   AssistantStatusRestoring,
			"instance": restoring.InstanceID,
			"reason":   err.Error(),
		})
		return
	}
	respondJSONStatus(w, http.StatusBadGateway, map[string]string{"error": err.Error()})
}

func (s *Server) handleConvertAssistantAdvise(w http.ResponseWriter, r *http.Request) {
	if !s.requireRadianceConvert(w, false) {
		return
	}
	var req struct {
		Model     string               `json:"model"`
		Mode      string               `json:"mode"` // explain | draft_recipe
		Goal      string               `json:"goal"`
		ModelSpec radconvert.ModelSpec `json:"model_spec"`
		FitPlan   radconvert.FitPlan   `json:"fit_plan"`
		ImageInfo radconvert.ImageInfo `json:"image_info"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 4<<20)).Decode(&req); err != nil {
		respondJSONStatus(w, http.StatusBadRequest, map[string]string{"error": "invalid JSON: " + err.Error()})
		return
	}
	availableGPUs := 0
	for _, pr := range radconvert.TargetPresets(s.monitor.Current()) {
		if len(pr.GPUIndices) > availableGPUs {
			availableGPUs = len(pr.GPUIndices)
		}
	}
	adv, err := radconvert.AdviseRecipe(r.Context(), s.convertLLMClient(), req.Model, req.Mode, req.ModelSpec, req.FitPlan, req.ImageInfo, req.Goal, availableGPUs)
	if err != nil {
		writeAssistantError(w, err)
		return
	}
	respondJSON(w, adv)
}

func (s *Server) handleConvertAssistantCard(w http.ResponseWriter, r *http.Request) {
	if !s.requireRadianceConvert(w, false) {
		return
	}
	var req struct {
		Model     string               `json:"model"`
		CardText  string               `json:"card_text"`
		Repo      string               `json:"repo,omitempty"`
		ModelSpec radconvert.ModelSpec `json:"model_spec"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 4<<20)).Decode(&req); err != nil {
		respondJSONStatus(w, http.StatusBadRequest, map[string]string{"error": "invalid JSON: " + err.Error()})
		return
	}
	cardText := req.CardText
	if strings.TrimSpace(cardText) == "" && strings.TrimSpace(req.Repo) != "" && s.hfClient != nil {
		if raw, err := s.hfClient.FetchRawFile(r.Context(), strings.TrimSpace(req.Repo), "main", "README.md", 256<<10); err == nil {
			cardText = string(raw)
		}
	}
	hints, err := radconvert.ExtractModelCard(r.Context(), s.convertLLMClient(), req.Model, cardText, req.ModelSpec)
	if err != nil {
		writeAssistantError(w, err)
		return
	}
	respondJSON(w, hints)
}

func (s *Server) handleConvertAssistantDiagnose(w http.ResponseWriter, r *http.Request) {
	if !s.requireRadianceConvert(w, false) {
		return
	}
	var req struct {
		Model string `json:"model"`
		JobID string `json:"job_id"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 1<<20)).Decode(&req); err != nil {
		respondJSONStatus(w, http.StatusBadRequest, map[string]string{"error": "invalid JSON: " + err.Error()})
		return
	}
	job, err := s.radConvert.Job(req.JobID)
	if errors.Is(err, radconvert.ErrNotFound) {
		respondJSONStatus(w, http.StatusNotFound, map[string]string{"error": "job not found"})
		return
	}
	if err != nil {
		respondJSONStatus(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	logTail := strings.Join(s.radConvertRunner.RecentLogs(job.ID), "\n")
	var specPtr *radconvert.ModelSpec
	if job.Source.LocalPath != "" {
		if sp, serr := radconvert.ReadLocalConfigJSON(filepath.Join(s.radModelsDir(), job.Source.LocalPath)); serr == nil {
			specPtr = &sp
		}
	}
	diag, err := radconvert.DiagnoseFailure(r.Context(), s.convertLLMClient(), req.Model, job, logTail, specPtr)
	if err != nil {
		writeAssistantError(w, err)
		return
	}
	respondJSON(w, diag)
}

func (s *Server) handleConvertAssistantCorpus(w http.ResponseWriter, r *http.Request) {
	if !s.requireRadianceConvert(w, false) {
		return
	}
	var req struct {
		Model             string `json:"model"`
		Mode              string `json:"mode"` // generate | format
		DomainDescription string `json:"domain_description,omitempty"`
		Count             int    `json:"count,omitempty"`
		RawText           string `json:"raw_text,omitempty"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 4<<20)).Decode(&req); err != nil {
		respondJSONStatus(w, http.StatusBadRequest, map[string]string{"error": "invalid JSON: " + err.Error()})
		return
	}
	var lines []string
	var err error
	if req.Mode == "format" {
		lines, err = radconvert.FormatCorpusText(r.Context(), s.convertLLMClient(), req.Model, req.RawText)
	} else {
		lines, err = radconvert.GenerateCorpus(r.Context(), s.convertLLMClient(), req.Model, req.DomainDescription, req.Count)
	}
	if err != nil {
		writeAssistantError(w, err)
		return
	}
	respondJSON(w, map[string]any{
		"lines": lines,
		"jsonl": strings.Join(lines, "\n") + "\n",
		"count": len(lines),
	})
}

func truncateText(s string, maxLen int) string {
	if len(s) <= maxLen {
		return s
	}
	return s[:maxLen]
}

// Helper used by tests and future callers to check if an instance ID is in a slice.
func containsString(list []string, target string) bool {
	return slices.Contains(list, target)
}

// Unused context import safeguard for future extensions.
var _ = context.Background
