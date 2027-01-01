package api

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/tmac1973/llama-toolchest/internal/huggingface"
	"github.com/tmac1973/llama-toolchest/internal/llmcall"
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

// DefaultVRAMGiB and DefaultHostRAMGiB are what the wizard starts with: what
// this host has, or common sizes when that is not known.
func (d convertPageData) DefaultVRAMGiB() int64 {
	if len(d.Presets) == 0 {
		return 32
	}
	return (d.Presets[0].Target.VRAMPerGPUMiB + 512) / 1024
}

func (d convertPageData) DefaultHostRAMGiB() int64 {
	if len(d.Presets) == 0 || d.Presets[0].Target.HostRAMBudgetMiB == 0 {
		return 64
	}
	return (d.Presets[0].Target.HostRAMBudgetMiB + 512) / 1024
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
	if !s.requireRadianceConvert(w, r, false) {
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
	if !s.requireRadianceConvert(w, r, false) {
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
	if !s.requireRadianceConvert(w, r, true) {
		return
	}
	var req struct {
		Image string `json:"image"`
	}
	if !decodeConvertBody(w, r, 1<<20, &req) {
		return
	}
	info, err := s.probeConvertImage(r.Context(), strings.TrimSpace(req.Image))
	if err != nil {
		writeConvertError(w, r, err, http.StatusBadGateway)
		return
	}
	respondJSON(w, info)
}

func (s *Server) handleConvertDiscover(w http.ResponseWriter, r *http.Request) {
	if !s.requireRadianceConvert(w, r, false) {
		return
	}
	imgRef := strings.TrimSpace(r.URL.Query().Get("image"))
	q := strings.TrimSpace(r.URL.Query().Get("q"))

	imgInfo, probeErr := s.tryProbeConvertImage(r.Context(), imgRef)
	curated := radconvert.CuratedCompatibleModels(imgInfo, q)
	var hfResults []radconvert.DiscoverModel
	var searchErr string
	if q != "" && s.hfClient != nil {
		raw, err := s.hfClient.SearchTag(r.Context(), huggingface.TagSearch{
			Tag: "safetensors", Query: q, Sort: huggingface.SortDownloads, Limit: 25})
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

// convertSource is what /inspect reads of a model before a conversion.
type convertSource struct {
	spec radconvert.ModelSpec
	// card is the text of the model card, "" when there is none.
	card string
	// downloadBytes estimates what is still to download.
	downloadBytes int64
}

// readConvertSource reads the config and the model card of a checkpoint on
// disk or on Hugging Face.
func (s *Server) readConvertSource(ctx context.Context, src radconvert.SourceSpec) (convertSource, error) {
	switch src.Kind {
	case radconvert.SourceLocalCheckpoint:
		return s.readLocalConvertSource(src.LocalPath)
	case radconvert.SourceHFRepo:
		return s.readHubConvertSource(ctx, strings.TrimSpace(src.Repo))
	}
	return convertSource{}, errors.New("source.kind must be local_checkpoint or hf_repo")
}

func (s *Server) readLocalConvertSource(rel string) (out convertSource, err error) {
	dir, err := s.radPath(rel)
	if err != nil {
		return out, err
	}
	if out.spec, err = radconvert.ReadLocalConfigJSON(dir); err != nil {
		return out, err
	}
	out.spec.SourceRepo = rel
	if raw, err := os.ReadFile(filepath.Join(dir, "README.md")); err == nil {
		out.card = string(raw)
	}
	return out, nil
}

func (s *Server) readHubConvertSource(ctx context.Context, repo string) (out convertSource, err error) {
	if repo == "" {
		return out, errors.New("Hugging Face repository is required")
	}
	if err := checkConvertRepo(repo); err != nil {
		return out, err
	}
	if s.hfClient == nil {
		return out, conflictf("Hugging Face client is unavailable")
	}
	raw, err := s.hfClient.FetchRawFile(ctx, repo, "main", "config.json", 4<<20)
	if err != nil {
		return out, hubError(err)
	}
	if out.spec, err = radconvert.ParseConfigJSON(raw); err != nil {
		return out, err
	}
	out.spec.SourceRepo = repo
	if raw, err := s.hfClient.FetchRawFile(ctx, repo, "main", "model.safetensors.index.json", 8<<20); err == nil {
		out.spec.ApplySafetensorsIndex(raw)
	}
	if raw, err := s.hfClient.FetchRawFile(ctx, repo, "main", "README.md", 256<<10); err == nil {
		out.card = string(raw)
	}
	if !radiance.CheckpointComplete(filepath.Join(s.radModelsDir(), models.SafeModelID(repo))) {
		bf16 := out.spec.EstimatedDenseBytesBF16 + out.spec.EstimatedExpertBytesBF16
		out.downloadBytes = out.spec.IndexTotalBytes
		if out.downloadBytes <= 0 || (bf16 > 0 && out.downloadBytes > bf16*3) {
			out.downloadBytes = bf16
		}
	}
	return out, nil
}

func (s *Server) handleConvertInspect(w http.ResponseWriter, r *http.Request) {
	if !s.requireRadianceConvert(w, r, false) {
		return
	}
	var req struct {
		Image            string                `json:"image"`
		Source           radconvert.SourceSpec `json:"source"`
		Target           radconvert.TargetSpec `json:"target"`
		CustomRecipeText string                `json:"custom_recipe_text,omitempty"`
		GPUs             []int                 `json:"gpus,omitempty"`
	}
	if !decodeConvertBody(w, r, 2<<20, &req) {
		return
	}

	cfg := s.cfgCopy()
	src, err := s.readConvertSource(r.Context(), req.Source)
	if err != nil {
		writeConvertError(w, r, err, http.StatusBadRequest)
		return
	}

	imgInfo, probeErr := s.tryProbeConvertImage(r.Context(), strings.TrimSpace(req.Image))

	var custom []radconvert.StockRecipe
	if strings.TrimSpace(req.CustomRecipeText) != "" {
		if verr := radconvert.ValidateRecipe(req.CustomRecipeText); verr != nil {
			writeConvertError(w, r, fmt.Errorf("custom recipe: %w", verr), http.StatusBadRequest)
			return
		}
		custom = []radconvert.StockRecipe{radconvert.ParseStockRecipe("custom.recipe", "", req.CustomRecipeText)}
	}

	presets := radconvert.TargetPresets(s.monitor.Current())
	target := req.Target
	if target.TP <= 0 && len(presets) > 0 {
		target = presets[0].Target
	}
	fitPlan := radconvert.Plan(src.spec, imgInfo, target, custom)

	// Disk space preflight estimate.
	var estRAD int64
	if len(fitPlan.Candidates) > 0 {
		estRAD = fitPlan.Candidates[0].EstimatedRADBytes
	}
	diskRes, diskErr := radconvert.CheckDiskSpace(cfg.ModelsPath(), cfg.DataDir, radconvert.DiskRequirement{
		ModelsBytes: src.downloadBytes + estRAD,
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
		var err error
		if conflicts, err = s.radConvertCoord.CheckConflicts(checkGPUs); err != nil {
			conflicts.BlockingOccupants = append(conflicts.BlockingOccupants, err.Error())
		}
	}

	respondJSON(w, map[string]any{
		"model_spec":     src.spec,
		"card_preview":   truncateText(src.card, 4000),
		"has_card":       strings.TrimSpace(src.card) != "",
		"image_info":     imgInfo,
		"probe_warning":  probeErr,
		"presets":        presets,
		"fit_plan":       fitPlan,
		"disk":           diskRes,
		"disk_error":     diskErrMsg,
		"gpu_conflicts":  conflicts,
		"download_bytes": src.downloadBytes,
	})
}

func (s *Server) handleConvertJobsList(w http.ResponseWriter, r *http.Request) {
	if !s.requireRadianceConvert(w, r, false) {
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
	if !s.requireRadianceConvert(w, r, true) {
		return
	}
	var job radconvert.Job
	if !decodeConvertBody(w, r, 2<<20, &job) {
		return
	}
	// Pre-check locked GPU conflicts when GPU stages are requested.
	if radconvert.NeedsGPUWindow(job) && s.radConvertCoord != nil && len(job.GPUs) > 0 {
		rep, err := s.radConvertCoord.CheckConflicts(job.GPUs)
		if err == nil && rep.HasLockedRadiance {
			err = errors.New("One or more selected GPUs are held by a locked Radiance instance. Unlock it on the Server page first.")
		}
		if err != nil {
			writeConvertError(w, r, err, http.StatusConflict)
			return
		}
	}
	created, err := s.radConvertRunner.Enqueue(job)
	if err != nil {
		writeConvertError(w, r, err, http.StatusBadRequest)
		return
	}
	respondJSONStatus(w, http.StatusCreated, created)
}

func (s *Server) handleConvertJobGet(w http.ResponseWriter, r *http.Request) {
	if !s.requireRadianceConvert(w, r, false) {
		return
	}
	job, ok := s.convertJob(w, r)
	if !ok {
		return
	}
	respondJSON(w, job)
}

func (s *Server) handleConvertJobPatch(w http.ResponseWriter, r *http.Request) {
	if !s.requireRadianceConvert(w, r, false) {
		return
	}
	var patch radconvert.JobPatch
	if !decodeConvertBody(w, r, 2<<20, &patch) {
		return
	}
	job, ok := s.convertJob(w, r)
	if !ok {
		return
	}
	updated, err := s.radConvertRunner.UpdateJobForResume(job.ID, patch)
	if err != nil {
		// A job in another state cannot change; else the patch is wrong.
		other := http.StatusBadRequest
		if job.Status != radconvert.JobStatusFailed && job.Status != radconvert.JobStatusCanceled {
			other = http.StatusConflict
		}
		writeConvertError(w, r, err, other)
		return
	}
	respondJSON(w, updated)
}

func (s *Server) handleConvertJobCancel(w http.ResponseWriter, r *http.Request) {
	if !s.requireRadianceConvert(w, r, false) {
		return
	}
	if err := s.radConvertRunner.Cancel(chi.URLParam(r, "id")); err != nil {
		writeConvertError(w, r, err, http.StatusConflict)
		return
	}
	respondJSON(w, map[string]string{"status": "canceled"})
}

func (s *Server) handleConvertJobResume(w http.ResponseWriter, r *http.Request) {
	if !s.requireRadianceConvert(w, r, true) {
		return
	}
	updated, err := s.radConvertRunner.Resume(chi.URLParam(r, "id"))
	if err != nil {
		writeConvertError(w, r, err, http.StatusConflict)
		return
	}
	respondJSON(w, updated)
}

func (s *Server) handleConvertJobRestoreGPUs(w http.ResponseWriter, r *http.Request) {
	if !s.requireRadianceConvert(w, r, false) {
		return
	}
	if err := s.radConvertRunner.RestoreJobGPUs(r.Context(), chi.URLParam(r, "id")); err != nil {
		writeConvertError(w, r, err, http.StatusConflict)
		return
	}
	respondJSON(w, map[string]string{"status": "restoring"})
}

func (s *Server) handleConvertJobDelete(w http.ResponseWriter, r *http.Request) {
	if !s.requireRadianceConvert(w, r, false) {
		return
	}
	if err := s.radConvertRunner.Delete(chi.URLParam(r, "id")); err != nil {
		writeConvertError(w, r, err, http.StatusConflict)
		return
	}
	if isHTMX(r) {
		s.handleConvertJobsList(w, r)
		return
	}
	respondJSON(w, map[string]string{"status": "deleted"})
}

func (s *Server) handleConvertJobLogs(w http.ResponseWriter, r *http.Request) {
	if !s.requireRadianceConvert(w, r, false) {
		return
	}
	job, ok := s.convertJob(w, r)
	if !ok {
		return
	}
	// Subscribe before the look at the state, so no line is lost between.
	ch := s.radConvertRunner.SubscribeLogs(job.ID)
	defer s.radConvertRunner.UnsubscribeLogs(job.ID, ch)
	sse, err := NewSSEWriter(w, r.Context())
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	if state, over := s.convertJobOver(job.ID); over {
		// The job file has the log of a job from before a restart too.
		for _, line := range s.radConvertRunner.RecentLogs(job.ID) {
			sse.sendConvertLine(line)
		}
		sse.SendEvent("done", state)
		return
	}
	s.streamConvertLogs(r.Context(), sse, job.ID, ch)
}

// convertLogPoll is how often a log stream looks if its job has ended: the
// runner does not close the stream itself.
const convertLogPoll = 500 * time.Millisecond

// streamConvertLogs sends the log lines of a job until the job ends, and
// then the "done" event with the job's last status.
func (s *Server) streamConvertLogs(ctx context.Context, sse *SSEWriter, id string, ch <-chan string) {
	keepAlive := time.NewTicker(sseKeepAliveInterval)
	defer keepAlive.Stop()
	poll := time.NewTicker(convertLogPoll)
	defer poll.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case line, ok := <-ch:
			if !ok {
				ch = nil // no more lines; the state comes from the job
				continue
			}
			sse.sendConvertLine(line)
		case <-keepAlive.C:
			if sse.SendKeepAlive() != nil {
				return
			}
		case <-poll.C:
			state, over := s.convertJobOver(id)
			if !over {
				continue
			}
			// The runner logs its last line before it saves the state.
			for len(ch) > 0 {
				if line, ok := <-ch; ok {
					sse.sendConvertLine(line)
				}
			}
			sse.SendEvent("done", state)
			return
		}
	}
}

// convertJobOver returns a job's status and whether the job has ended. A
// job that is gone was deleted.
func (s *Server) convertJobOver(id string) (state string, over bool) {
	job, err := s.radConvert.Job(id)
	if err != nil {
		return "deleted", true
	}
	return job.Status, job.Status != radconvert.JobStatusQueued && job.Status != radconvert.JobStatusRunning
}

// sendConvertLine sends one log line as one data line: the page adds the
// line break itself.
func (s *SSEWriter) sendConvertLine(line string) {
	s.SendData(strings.ReplaceAll(line, "\n", " "))
}

func (s *Server) handleConvertDeleteSourceCheckpoint(w http.ResponseWriter, r *http.Request) {
	if !s.requireRadianceConvert(w, r, false) {
		return
	}
	job, ok := s.convertJob(w, r)
	if !ok {
		return
	}
	rel, err := removableCheckpoint(job)
	if err == nil {
		err = s.checkpointInUse(rel)
	}
	if err != nil {
		writeConvertError(w, r, err, http.StatusBadRequest)
		return
	}
	fullPath := filepath.Join(s.radModelsDir(), rel)
	freed := radconvert.DirSize(fullPath)
	if err := os.RemoveAll(fullPath); err != nil {
		writeConvertError(w, r, err, http.StatusInternalServerError)
		return
	}
	respondJSON(w, map[string]any{
		"status":      "deleted",
		"path":        rel,
		"freed_bytes": freed,
	})
}

// removableCheckpoint is the clean path of a job's source checkpoint. It
// refuses the paths that hold something else: the whole rad folder, the
// converted models (local--<name>) and hidden folders such as the staging
// folder.
func removableCheckpoint(job radconvert.Job) (string, error) {
	rel := job.Source.LocalPath
	if strings.TrimSpace(rel) == "" && job.Source.Repo != "" {
		rel = models.SafeModelID(job.Source.Repo)
	}
	clean, err := cleanRadPath(rel)
	if err != nil || strings.HasPrefix(clean, "local--") || strings.HasPrefix(clean, ".") {
		return "", fmt.Errorf("This job has no source checkpoint that can be deleted (path %q).", rel)
	}
	return clean, nil
}

func (s *Server) handleConvertCalibrationsList(w http.ResponseWriter, r *http.Request) {
	if !s.requireRadianceConvert(w, r, false) {
		return
	}
	cals := s.radConvert.Calibrations()
	corpora := append(radconvert.BuiltinCorpora(), s.radConvert.Corpora()...)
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
	if !s.requireRadianceConvert(w, r, false) {
		return
	}
	if err := s.radConvertRunner.DeleteCalibration(chi.URLParam(r, "id")); err != nil {
		writeConvertError(w, r, err, http.StatusConflict)
		return
	}
	if isHTMX(r) {
		s.handleConvertCalibrationsList(w, r)
		return
	}
	respondJSON(w, map[string]string{"status": "deleted"})
}

func (s *Server) handleConvertCorporaList(w http.ResponseWriter, r *http.Request) {
	if !s.requireRadianceConvert(w, r, false) {
		return
	}
	corpora := append(radconvert.BuiltinCorpora(), s.radConvert.Corpora()...)
	respondJSON(w, map[string]any{"corpora": corpora})
}

func (s *Server) handleConvertCorpusCreate(w http.ResponseWriter, r *http.Request) {
	if !s.requireRadianceConvert(w, r, false) {
		return
	}
	var req struct {
		Name        string `json:"name"`
		JSONL       string `json:"jsonl"`
		BlendBaseID string `json:"blend_base_id,omitempty"`
	}
	if !decodeConvertBody(w, r, 8<<20, &req) {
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
		writeConvertError(w, r, err, http.StatusBadRequest)
		return
	}
	respondJSONStatus(w, http.StatusCreated, entry)
}

func (s *Server) handleConvertCorpusDelete(w http.ResponseWriter, r *http.Request) {
	if !s.requireRadianceConvert(w, r, false) {
		return
	}
	if err := s.radConvertRunner.DeleteCorpus(chi.URLParam(r, "id")); err != nil {
		writeConvertError(w, r, err, http.StatusConflict)
		return
	}
	if isHTMX(r) {
		s.handleConvertCalibrationsList(w, r)
		return
	}
	respondJSON(w, map[string]string{"status": "deleted"})
}

func (s *Server) handleConvertAssistantModels(w http.ResponseWriter, r *http.Request) {
	if !s.requireRadianceConvert(w, r, false) {
		return
	}
	respondJSON(w, map[string]any{"models": s.ListAssistantModels()})
}

func (s *Server) handleConvertAssistantReadiness(w http.ResponseWriter, r *http.Request) {
	if !s.requireRadianceConvert(w, r, false) {
		return
	}
	modelRef := r.URL.Query().Get("model")
	respondJSON(w, s.AssistantReadiness(r.Context(), modelRef))
}

func writeAssistantError(w http.ResponseWriter, r *http.Request, err error) {
	var restoring *ErrModelRestoring
	if errors.As(err, &restoring) {
		respondJSONStatus(w, http.StatusAccepted, map[string]string{
			"status":   AssistantStatusRestoring,
			"instance": restoring.InstanceID,
			"reason":   err.Error(),
		})
		return
	}
	if errors.Is(err, llmcall.ErrBusy) {
		writeConvertError(w, r, err, http.StatusConflict)
		return
	}
	writeConvertError(w, r, err, http.StatusBadGateway)
}

func (s *Server) handleConvertAssistantAdvise(w http.ResponseWriter, r *http.Request) {
	if !s.requireRadianceConvert(w, r, false) {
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
	if !decodeConvertBody(w, r, 4<<20, &req) {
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
		writeAssistantError(w, r, err)
		return
	}
	respondJSON(w, adv)
}

func (s *Server) handleConvertAssistantCard(w http.ResponseWriter, r *http.Request) {
	if !s.requireRadianceConvert(w, r, false) {
		return
	}
	var req struct {
		Model     string               `json:"model"`
		CardText  string               `json:"card_text"`
		Repo      string               `json:"repo,omitempty"`
		ModelSpec radconvert.ModelSpec `json:"model_spec"`
	}
	if !decodeConvertBody(w, r, 4<<20, &req) {
		return
	}
	cardText := req.CardText
	if repo := strings.TrimSpace(req.Repo); strings.TrimSpace(cardText) == "" && repo != "" && s.hfClient != nil {
		if err := checkConvertRepo(repo); err != nil {
			writeConvertError(w, r, err, http.StatusBadRequest)
			return
		}
		raw, err := s.hfClient.FetchRawFile(r.Context(), repo, "main", "README.md", 256<<10)
		if err != nil {
			writeConvertError(w, r, hubError(err), http.StatusBadGateway)
			return
		}
		cardText = string(raw)
	}
	hints, err := radconvert.ExtractModelCard(r.Context(), s.convertLLMClient(), req.Model, cardText, req.ModelSpec)
	if err != nil {
		writeAssistantError(w, r, err)
		return
	}
	respondJSON(w, hints)
}

func (s *Server) handleConvertAssistantDiagnose(w http.ResponseWriter, r *http.Request) {
	if !s.requireRadianceConvert(w, r, false) {
		return
	}
	var req struct {
		Model string `json:"model"`
		JobID string `json:"job_id"`
	}
	if !decodeConvertBody(w, r, 1<<20, &req) {
		return
	}
	job, ok := s.convertJobByID(w, r, req.JobID)
	if !ok {
		return
	}
	logTail := strings.Join(s.radConvertRunner.RecentLogs(job.ID), "\n")
	var specPtr *radconvert.ModelSpec
	if dir, perr := s.radPath(job.Source.LocalPath); perr == nil {
		if sp, serr := radconvert.ReadLocalConfigJSON(dir); serr == nil {
			specPtr = &sp
		}
	}
	diag, err := radconvert.DiagnoseFailure(r.Context(), s.convertLLMClient(), req.Model, job, logTail, specPtr)
	if err != nil {
		writeAssistantError(w, r, err)
		return
	}
	respondJSON(w, diag)
}

func (s *Server) handleConvertAssistantCorpus(w http.ResponseWriter, r *http.Request) {
	if !s.requireRadianceConvert(w, r, false) {
		return
	}
	var req struct {
		Model             string `json:"model"`
		Mode              string `json:"mode"` // generate | format
		DomainDescription string `json:"domain_description,omitempty"`
		Count             int    `json:"count,omitempty"`
		RawText           string `json:"raw_text,omitempty"`
	}
	if !decodeConvertBody(w, r, 4<<20, &req) {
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
		writeAssistantError(w, r, err)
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
