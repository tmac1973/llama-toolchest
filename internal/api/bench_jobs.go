package api

import (
	"encoding/json"
	"errors"
	"fmt"
	"hash/fnv"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/tmac1973/llama-toolchest/internal/benchmark"
	"github.com/tmac1973/llama-toolchest/internal/evaluate"
	"github.com/tmac1973/llama-toolchest/internal/models"
)

// handleListJobs returns all benchmark jobs.
func (s *Server) handleListJobs(w http.ResponseWriter, r *http.Request) {
	jobs := s.bench.ListJobs()
	if isHTMX(r) {
		respondHTML(w)
		s.renderJobList(w, jobs)
		return
	}
	respondJSON(w, jobs)
}

// renderJobList renders the collapsible jobs list partial. Each job row
// shows status + cell-progress; expanding fetches the detail partial via
// HTMX so the matrix view doesn't render on every list refresh.
func (s *Server) renderJobList(w http.ResponseWriter, jobs []benchmark.BenchmarkJob) {
	entries := s.jobListEntries(jobs)
	s.renderPartial(w, "job_list", struct {
		Entries []jobListEntry
		Version string
	}{Entries: entries, Version: jobListVersion(entries)})
}

// handleJobListVersion returns the job list's version: a short summary
// of what the list shows. The page compares it with the version of the
// list it is showing, and reloads the list when they differ — that is
// how a job finishing, or starting from somewhere else (autotune,
// another tab), reaches a page that is only being watched.
func (s *Server) handleJobListVersion(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	fmt.Fprint(w, jobListVersion(s.jobListEntries(s.bench.ListJobs())))
}

// jobListVersion summarises everything a collapsed job row shows that
// can change on its own: which jobs exist, their status and their cell
// and run counts.
func jobListVersion(entries []jobListEntry) string {
	h := fnv.New64a()
	for _, e := range entries {
		fmt.Fprintf(h, "%s|%s|%d|%d|%d|%d|%d\n", e.Job.ID, e.Job.Status, e.Done, e.Failed, e.Total, e.AdhocRuns, e.Runs)
	}
	return strconv.FormatUint(h.Sum64(), 36)
}

// jobListEntries adds to each job what its row shows.
func (s *Server) jobListEntries(jobs []benchmark.BenchmarkJob) []jobListEntry {
	enriched := make([]jobListEntry, 0, len(jobs))
	runCounts := s.bench.RunCountsByJob()
	for _, j := range jobs {
		j := j
		var done, failed, total int
		for _, c := range j.Cells {
			total++
			switch c.Status {
			case benchmark.CellStatusCompleted:
				done++
			case benchmark.CellStatusFailed:
				failed++
			}
		}
		enriched = append(enriched, jobListEntry{
			Job:       &j,
			Done:      done,
			Failed:    failed,
			Total:     total,
			AdhocRuns: 0,
			Runs:      runCounts[j.ID],
		})
	}
	if len(enriched) > 0 {
		// The synthetic adhoc job carries no Cells, so its progress
		// column should show the total run count instead.
		//
		// Its status needs deriving for the same reason. newAdhocJob
		// synthesizes it as "completed" — it is a container for
		// individually-started runs, not something that runs — and nothing
		// revisits that, so the row claimed completed while a run inside it
		// was still going, with the expanded list showing the running run
		// directly under the badge contradicting it.
		for i := range enriched {
			if enriched[i].Job.ID != benchmark.AdhocJobID {
				continue
			}
			runs := s.bench.RunsForJob(benchmark.AdhocJobID)
			enriched[i].AdhocRuns = len(runs)
			enriched[i].Job.Status = benchmark.JobStatusCompleted
			for _, r := range runs {
				if r.Status == benchmark.StatusRunning {
					enriched[i].Job.Status = benchmark.JobStatusRunning
					break
				}
			}
		}
	}
	return enriched
}

type jobListEntry struct {
	Job       *benchmark.BenchmarkJob
	Done      int
	Failed    int
	Total     int
	AdhocRuns int
	// Runs is how many stored runs belong to the job, for the bulk
	// delete confirmation ("delete 5 jobs and their 38 runs").
	Runs int
}

// klRepoGroup is one repo's models in the job form's KL reference
// dropdown (installed models grouped by HF repo).
type klRepoGroup struct {
	Repo   string
	Models []*models.Model
}

// jobFormModel is one model in the job form, with the starting points it
// can be measured from.
type jobFormModel struct {
	*models.Model
	// ActiveProfile names the profile the current settings came from,
	// and ActiveEdited says whether they were changed since; both feed
	// the "Current settings" label.
	ActiveProfile string
	ActiveEdited  bool
	Profiles      []jobFormProfile
}

// jobFormProfile is one saved profile offered as a starting point.
type jobFormProfile struct {
	Name    string
	SavedAt time.Time
	// BuildID is the build it was saved on, for the warning shown when
	// none of the checked builds is that build.
	BuildID string
}

// buildOpt is one build in the job form's build list.
type buildOpt struct {
	ID, Profile, GitRef, Tag string
	// PatchLabel names a patched build's patch set and release; empty on
	// an unpatched build.
	PatchLabel string
}

// jobCreateRequest is the JSON body POST /api/benchmark-jobs accepts.
type jobCreateRequest struct {
	Name        string                     `json:"name"`
	Description string                     `json:"description,omitempty"`
	ModelIDs    []string                   `json:"model_ids"`
	BuildIDs    []string                   `json:"build_ids"`
	Presets     []string                   `json:"presets"`
	Overrides   *benchmark.ConfigOverrides `json:"overrides,omitempty"`
	Sweeps      []benchmark.SweepAxis      `json:"sweeps,omitempty"`
	// Params is the unified shape the job form posts: parameter name →
	// selected values. One value fixes the parameter, two or more sweep
	// it. Supersedes Overrides/Sweeps for form callers; the older fields
	// remain for JSON API callers and already-saved jobs.
	Params map[string][]string `json:"params,omitempty"`
	// KLReference names the registry model the kl-divergence cells
	// compare against; empty = automatic (the largest installed quant of
	// each model's own HF repo). Posted by the job form's KL dropdown.
	KLReference string `json:"kl_reference,omitempty"`
	// Starts names, per model ID, the starting points to measure: ""
	// for the model's current settings, or a saved profile's name. A
	// model left out is measured from its current settings only.
	Starts map[string][]string `json:"starts,omitempty"`
}

// errProfilesWithParams is the refusal for a job that chooses saved
// profiles and also sets or sweeps parameters.
var errProfilesWithParams = errors.New("comparing saved profiles runs each profile exactly as saved, so parameters cannot be set or swept in the same job — clear the parameters, or uncheck the profiles")

// startCount is how many starting points the job measures, summed over
// its models: the multiplier the model count used to be.
func startCount(req jobCreateRequest) int {
	n := 0
	for _, id := range req.ModelIDs {
		n += len(benchmark.StartsFor(req.Starts, id))
	}
	return n
}

// validateStarts checks the starting points without the registry: each
// belongs to a chosen model, none is listed twice, and saved profiles
// are not combined with parameters.
func validateStarts(req jobCreateRequest) error {
	chosen := make(map[string]bool, len(req.ModelIDs))
	for _, id := range req.ModelIDs {
		chosen[id] = true
	}
	anyProfile := false
	for id, names := range req.Starts {
		if !chosen[id] {
			return fmt.Errorf("starting points are given for %s, which is not one of the job's models", id)
		}
		if len(names) == 0 {
			return fmt.Errorf("%s has no starting point — choose its current settings or at least one saved profile", id)
		}
		seen := map[string]bool{}
		for _, n := range names {
			if seen[n] {
				return fmt.Errorf("%s lists the starting point %q twice", id, n)
			}
			seen[n] = true
			if n != "" {
				anyProfile = true
			}
		}
	}
	if anyProfile && (!req.Overrides.IsEmpty() || len(req.Sweeps) > 0) {
		return errProfilesWithParams
	}
	return nil
}

// copyJobProfiles takes a copy of every saved profile the starting
// points name, and rewrites each name to the stored spelling so the
// cells and the copies match. A profile that does not exist is refused
// here, not when its cells are reached.
func (s *Server) copyJobProfiles(req *jobCreateRequest) ([]benchmark.JobProfile, error) {
	var out []benchmark.JobProfile
	now := time.Now()
	for _, id := range req.ModelIDs {
		names := req.Starts[id]
		for i, name := range names {
			if name == "" {
				continue
			}
			p, err := s.registry.GetProfile(id, name)
			if err != nil {
				if errors.Is(err, models.ErrProfileNotFound) {
					return nil, fmt.Errorf("%s has no saved profile named %q — it may have been renamed or deleted", id, name)
				}
				return nil, err
			}
			names[i] = p.Name
			out = append(out, benchmark.JobProfile{
				ModelID:  id,
				Name:     p.Name,
				Config:   p.Config,
				SavedAt:  p.SavedAt,
				CopiedAt: now,
				BuildID:  p.BuildID,
			})
		}
	}
	return out, nil
}

// resolveSweeps normalizes the accepted input shapes into overrides and
// axes. Params wins when present, since it is what the form sends and it
// expresses both concepts at once.
func resolveSweeps(req *jobCreateRequest) error {
	if len(req.Params) > 0 {
		derived, axes, err := benchmark.SplitParams(req.Params)
		if err != nil {
			return err
		}
		// Merge rather than replace, so any override field the form has
		// no control for would survive an edit. Every field currently
		// has a form control, making this a no-op, but the rule stays:
		// a field the params map can express is params' to decide,
		// including deciding to leave it unset.
		req.Overrides = benchmark.MergeOverrides(
			benchmark.KeepUnsweepable(req.Overrides), derived)
		req.Sweeps = axes
		return nil
	}
	return nil
}

// validateJobRequest checks the parts both create and update share.
// Sweeps are validated up front so a bad value fails at definition time
// rather than partway through a run that may already have taken hours.
func validateJobRequest(req jobCreateRequest) error {
	if strings.TrimSpace(req.Name) == "" {
		return errors.New("name is required")
	}
	routerIDs, instanceIDs := splitJobModels(req.ModelIDs)
	if len(req.ModelIDs) == 0 || len(req.Presets) == 0 {
		return errors.New("model_ids and presets are both required")
	}
	// Fork and Radiance models run on their instance's own build, so a
	// job of only those needs none.
	if len(routerIDs) > 0 && len(req.BuildIDs) == 0 {
		return errors.New("build_ids is required for llama.cpp router models")
	}
	if err := benchmark.ValidateSweeps(req.Sweeps); err != nil {
		return err
	}
	if err := validateStarts(req); err != nil {
		return err
	}
	if err := benchmark.ValidateSamplingSupport(req.Presets, req.Overrides, req.Sweeps); err != nil {
		return err
	}
	// A sweep of every axis multiplies fast. Refuse obviously runaway
	// matrices rather than letting someone queue a week of work by
	// pasting a long list. The count applies the capability collapse
	// rule: a capability preset gets one cell per distinct eval-reaching
	// configuration, so axes without AffectsEval do not multiply it.
	cells := 0
	for _, name := range req.Presets {
		mult := 1
		capability := benchmark.GetPreset(name).EffectiveSource() == benchmark.PresetSourceCapability
		for _, sw := range req.Sweeps {
			if capability {
				if f, ok := benchmark.LookupSweepField(sw.Field); ok && !f.AffectsEval {
					continue
				}
			}
			mult *= len(sw.Values)
		}
		routerReq := req
		routerReq.ModelIDs = routerIDs
		cells += startCount(routerReq)*len(req.BuildIDs)*mult + len(instanceIDs)
	}
	if cells > maxJobCells {
		return fmt.Errorf("this matrix expands to %d cells, above the %d limit — narrow a sweep or split the job", cells, maxJobCells)
	}
	if err := validateCapabilitySweeps(req); err != nil {
		return err
	}
	return nil
}

// validateCapabilitySweeps refuses a capability-only job whose only
// variation is a sweep that never reaches the evaluation: after the
// collapse every cell would be one identical run per preset.
//
// Refused ONLY when ALL FOUR hold — capability-only presets, at least
// one sweep axis configured, no configured axis has AffectsEval, and
// models × builds == 1. Precisely NOT refused: sweep-free capability
// jobs (the flagship four-quant job — zero sweeps is the normal case),
// and multi-model or multi-build jobs with inert sweeps (after collapse
// the cells still vary by model/build — meaningful).
//
// A job mixing benchy, capability, and a sampling axis gets the benchy
// refusal first (ValidateSamplingSupport), unchanged.
func validateCapabilitySweeps(req jobCreateRequest) error {
	allCapability := len(req.Presets) > 0
	for _, name := range req.Presets {
		if benchmark.GetPreset(name).EffectiveSource() != benchmark.PresetSourceCapability {
			allCapability = false
			break
		}
	}
	if !allCapability || len(req.Sweeps) == 0 || len(req.ModelIDs)*len(req.BuildIDs) != 1 {
		return nil
	}
	for _, sw := range req.Sweeps {
		if f, ok := benchmark.LookupSweepField(sw.Field); ok && f.AffectsEval {
			return nil
		}
	}
	return errors.New("the swept parameters do not affect capability evaluations — nothing would vary between cells; drop the sweeps or add a performance preset that uses them")
}

// maxJobCells caps matrix size. Each cell is a full benchmark and most
// carry a router reload, so four figures of them is a runaway job, not
// an experiment.
const maxJobCells = 500

// validateBatchMatrix rejects a job whose batch/micro-batch combinations
// can't load, before any of it runs.
//
// The apply-time check catches these too, but only once the cell is
// reached — a long sweep would run for an hour and then fail every cell
// above the batch size. Effective values depend on each model's saved
// config, so this needs the registry and can't live in the pure
// request validator.
func (s *Server) validateBatchMatrix(modelIDs []string, overrides *benchmark.ConfigOverrides, sweeps []benchmark.SweepAxis) error {
	// A parse failure here would silently degrade the check to "field not
	// set" and let a job through that fails every cell hours later.
	// ValidateSweeps has already parsed these, so an error is a bug.
	candidates := func(field string, fixed *int) ([]int, error) {
		for _, sw := range sweeps {
			if sw.Field != field {
				continue
			}
			out := make([]int, 0, len(sw.Values))
			for _, v := range sw.Values {
				n, err := strconv.Atoi(v)
				if err != nil {
					return nil, fmt.Errorf("%s: %q is not an integer", field, v)
				}
				out = append(out, n)
			}
			return out, nil
		}
		if fixed != nil {
			return []int{*fixed}, nil
		}
		return nil, nil // not set: fall back to the model's saved value
	}

	var fixedBatch, fixedUBatch *int
	if overrides != nil {
		fixedBatch, fixedUBatch = overrides.BatchSize, overrides.UBatchSize
	}
	batches, err := candidates("batch_size", fixedBatch)
	if err != nil {
		return err
	}
	ubatches, err := candidates("ubatch_size", fixedUBatch)
	if err != nil {
		return err
	}
	if len(batches) == 0 && len(ubatches) == 0 {
		return nil
	}

	// Reject only when *no* combination can run.
	//
	// A batch × micro-batch matrix legitimately contains invalid corners
	// — sweeping b=[1024,2048] against ub=[512,2048] means (1024, 2048)
	// can't load while the other three can. Failing the whole job for one
	// bad corner made that experiment impossible to create. Those cells
	// still fail individually at apply time, with a message naming the
	// pair, which is the right granularity.
	viable := func(bs, ubs []int) (int, int) {
		ok, total := 0, 0
		for _, b := range bs {
			for _, ub := range ubs {
				total++
				probe := models.ModelConfig{BatchSize: b, UBatchSize: ub}
				if probe.ValidateBatchSizes() == nil {
					ok++
				}
			}
		}
		return ok, total
	}

	if len(batches) > 0 && len(ubatches) > 0 {
		if ok, total := viable(batches, ubatches); ok == 0 && total > 0 {
			return errors.New("no batch / micro-batch combination in this job can run: every micro-batch value exceeds every batch value")
		}
	}

	// Then against each model's saved values, which fill in whichever
	// side the job left alone.
	for _, id := range modelIDs {
		if benchmark.IsInstanceID(id) {
			continue // fork and Radiance models take no batch settings
		}
		saved, err := s.registry.GetConfig(id)
		if err != nil {
			continue // a missing model fails later with a clearer error
		}
		bs, ubs := batches, ubatches
		if len(bs) == 0 {
			bs = []int{saved.BatchSize}
		}
		if len(ubs) == 0 {
			ubs = []int{saved.UBatchSize}
		}
		if ok, total := viable(bs, ubs); ok == 0 && total > 0 {
			probe := models.ModelConfig{BatchSize: bs[0], UBatchSize: ubs[0]}
			return fmt.Errorf("%s: %w", id, probe.ValidateBatchSizes())
		}
	}
	return nil
}

// validateGPUAssignment refuses jobs whose GPU placement cannot produce
// distinct, correctly-labelled cells.
//
// gpu_assign and tensor_split are two ways to express the same thing:
// only tensor_split / split_mode / main_gpu reach llama-server, and
// gpu_assign is resolved into them. Setting both is contradictory, and
// whichever way it was resolved silently, some cells ended up
// byte-identical while being reported under different labels.
//
// A gpu_assign job also needs a GPU count to resolve against. Refusing
// here beats failing every cell partway through a run.
func (s *Server) validateGPUAssignment(overrides *benchmark.ConfigOverrides, sweeps []benchmark.SweepAxis) error {
	set := func(field string, fixed *string) bool {
		for _, sw := range sweeps {
			if sw.Field == field {
				return true
			}
		}
		return fixed != nil && *fixed != ""
	}
	var fixedAssign, fixedSplit *string
	if overrides != nil {
		fixedAssign, fixedSplit = overrides.GPUAssign, overrides.TensorSplit
	}
	assign := set("gpu_assign", fixedAssign)
	if !assign {
		return nil
	}
	if set("tensor_split", fixedSplit) {
		return errors.New("set GPU Assignment or Tensor Split, not both — GPU Assignment is resolved into a tensor split, so setting both makes some cells identical while reporting different values")
	}
	if len(s.monitor.Current().GPU) == 0 {
		return errors.New("cannot use GPU Assignment: no GPUs detected, so every value would resolve to the same configuration. Use Tensor Split directly, or check that GPU monitoring is working")
	}
	return nil
}

// validateKLJob refuses a KL job whose every cell would be skipped at
// run time (the runner skips a KL cell whose resolved reference IS the
// cell's own model — an expensive eval whose answer is known is waste).
//
// A reference that is merely AMONG the job's models is fine — that is
// the primary all-quants flow; only its own cell skips. Refused when
// every selected model resolves to itself: a single-model job whose
// model is the only installed quant of its repo, an explicit reference
// naming the only model, or every model being its own repo's largest
// (and only) quant. The message names what to add.
func (s *Server) validateKLJob(req jobCreateRequest) error {
	hasKL := false
	for _, name := range req.Presets {
		p := benchmark.GetPreset(name)
		if p.EffectiveSource() == benchmark.PresetSourceCapability && p.EvalMode == evaluate.ModeKLDiv {
			hasKL = true
			break
		}
	}
	if !hasKL {
		return nil
	}
	if req.KLReference != "" {
		if _, err := s.registry.Get(req.KLReference); err != nil {
			return fmt.Errorf("KL reference model %q is not an installed model", req.KLReference)
		}
		for _, id := range req.ModelIDs {
			if err := s.checkKLReferenceIsSameModel(id, req.KLReference); err != nil {
				return err
			}
		}
	}
	// A fresh env: the resolution only reads the registry, and s.env
	// may be unwired (tests) while the router is not job-controlled.
	env := newJobEnv(s)
	for _, id := range req.ModelIDs {
		ref, err := env.resolveKLReference(id, req.KLReference)
		if err == nil && ref.ID != id {
			return nil // at least one model's cells would run
		}
	}
	return errors.New("every KL-divergence cell in this job would be the reference model's own cell — each selected model resolves to itself as its reference. Add a second quant of one of the repos, or pick a different KL reference model")
}

// checkKLReferenceIsSameModel refuses a KL reference that is provably a
// DIFFERENT model rather than another quantization of the same one.
//
// KL divergence answers "how much did compressing this model change
// it?". Between two different models the number is not a worse
// measurement, it is not a measurement at all — a Qwen3.5-9B scored
// against a Qwen3.5-4B produced 0.321 where the correct reference gave
// 0.038, and nothing in the result said which one was meaningful. The
// reference dropdown lists every installed model, so picking one from
// another repository takes a single click.
//
// It refuses only on evidence, never on suspicion, because a legitimate
// reference can live in a different repository — a re-quantization by
// another packager, or a fine-tune measured against the model it came
// from. In order of confidence:
//
//   - same HuggingFace repository: always allowed, no question.
//   - both records name a base model and the names differ: different
//     models. This is what catches the 4B-versus-9B case, since the two
//     are packaged in separate repositories by the same publisher.
//   - vocabulary sizes differ: KL divergence compares two probability
//     distributions position by position. Over different vocabularies
//     there is no shared distribution to compare, so the number is
//     undefined rather than merely wrong.
//   - architectures differ: different model families.
//
// Anything the registry cannot tell apart is allowed through. A missing
// field means "unknown", never "different".
func (s *Server) checkKLReferenceIsSameModel(modelID, refID string) error {
	model, err := s.registry.Get(modelID)
	if err != nil {
		return nil // resolved elsewhere; not this check's business
	}
	ref, err := s.registry.Get(refID)
	if err != nil {
		return nil
	}
	if model.ModelID == ref.ModelID {
		return nil
	}

	refuse := func(because string) error {
		return fmt.Errorf(
			"%s cannot be the KL reference for %s — %s. KL divergence compares a model with a compressed copy of ITSELF; between two different models the result does not mean anything. Pick another quantization of %s, or leave the reference on automatic",
			models.ShortModelName(ref.ModelID), models.ShortModelName(model.ModelID), because, models.ShortModelName(model.ModelID))
	}

	if model.BaseModelRepo != "" && ref.BaseModelRepo != "" && model.BaseModelRepo != ref.BaseModelRepo {
		return refuse(fmt.Sprintf("they are built from different models (%s and %s)", model.BaseModelRepo, ref.BaseModelRepo))
	}
	if model.VocabSize > 0 && ref.VocabSize > 0 && model.VocabSize != ref.VocabSize {
		return refuse(fmt.Sprintf("they use different vocabularies (%d and %d tokens), so there is nothing to compare position by position",
			model.VocabSize, ref.VocabSize))
	}
	if model.Arch != "" && ref.Arch != "" && model.Arch != ref.Arch {
		return refuse(fmt.Sprintf("they are different model families (%s and %s)", model.Arch, ref.Arch))
	}
	return nil
}

// decodeJobRequest reads a job definition from the request body and runs
// every check a job must pass, for both create and edit, so the two can
// never accept different jobs. It also takes a fresh copy of each profile
// the job measures: on an edit the cell identity compares it with the
// job's previous copy, so only a profile that changed runs again.
func (s *Server) decodeJobRequest(r *http.Request) (jobCreateRequest, []benchmark.JobProfile, error) {
	var req jobCreateRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		return req, nil, fmt.Errorf("invalid JSON: %w", err)
	}
	if err := resolveSweeps(&req); err != nil {
		return req, nil, err
	}
	if err := s.validateInstanceTargets(req); err != nil {
		return req, nil, err
	}
	if err := validateJobRequest(req); err != nil {
		return req, nil, err
	}
	if err := s.validateBatchMatrix(req.ModelIDs, req.Overrides, req.Sweeps); err != nil {
		return req, nil, err
	}
	if err := s.validateGPUAssignment(req.Overrides, req.Sweeps); err != nil {
		return req, nil, err
	}
	if err := s.validateKLJob(req); err != nil {
		return req, nil, err
	}
	profiles, err := s.copyJobProfiles(&req)
	if err != nil {
		return req, nil, err
	}
	return req, profiles, nil
}

// submitJob queues a job and answers the error if it cannot: 409 when
// another job is already running, 400 otherwise. It returns false when it
// has written the error.
func (s *Server) submitJob(w http.ResponseWriter, job benchmark.BenchmarkJob) bool {
	if err := s.jobs.Submit(job); err != nil {
		if errors.Is(err, benchmark.ErrJobAlreadyRunning) {
			http.Error(w, err.Error(), http.StatusConflict)
		} else {
			http.Error(w, err.Error(), http.StatusBadRequest)
		}
		return false
	}
	return true
}

// handleCreateJob expands the matrix and submits the job to the queue.
// Returns 409 when another job is already running.
func (s *Server) handleCreateJob(w http.ResponseWriter, r *http.Request) {
	req, profiles, err := s.decodeJobRequest(r)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}

	job := benchmark.BenchmarkJob{
		ID:          newJobID(),
		Name:        req.Name,
		Description: req.Description,
		Kind:        benchmark.JobKindBatch,
		Status:      benchmark.JobStatusPending,
		CreatedAt:   time.Now(),
		ModelIDs:    req.ModelIDs,
		BuildIDs:    req.BuildIDs,
		Presets:     req.Presets,
		Overrides:   req.Overrides,
		Sweeps:      req.Sweeps,
		KLReference: req.KLReference,
		Starts:      req.Starts,
		Profiles:    profiles,
		Cells:       benchmark.ExpandCellsWithStarts(req.ModelIDs, req.Starts, req.BuildIDs, req.Presets, req.Sweeps),
	}

	if !s.submitJob(w, job) {
		return
	}

	w.WriteHeader(http.StatusCreated)
	respondJSON(w, job)
}

// handleUpdateJob edits a job's definition (name/description/matrix/
// overrides) and re-submits it. Completed cells survive any matrix
// change that still includes their (model, build, preset) point; runs
// behind cells that no longer exist are reassigned to Ad-Hoc.
func (s *Server) handleUpdateJob(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")
	if id == benchmark.AdhocJobID {
		http.Error(w, "the Ad-Hoc job cannot be edited", http.StatusBadRequest)
		return
	}
	req, profiles, err := s.decodeJobRequest(r)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	// Refuse before saving: the edit resets the job to pending and moves
	// runs to Ad-Hoc, so saving it and then failing to submit it would
	// change the job while answering an error.
	if _, running := s.jobs.Status(); running {
		http.Error(w, benchmark.ErrJobAlreadyRunning.Error(), http.StatusConflict)
		return
	}

	updated, err := s.bench.UpdateJobDefinition(id, benchmark.JobDefinition{
		Name:        req.Name,
		Description: req.Description,
		ModelIDs:    req.ModelIDs,
		BuildIDs:    req.BuildIDs,
		Presets:     req.Presets,
		Overrides:   req.Overrides,
		Sweeps:      req.Sweeps,
		KLReference: req.KLReference,
		Starts:      req.Starts,
		Profiles:    profiles,
	})
	if err != nil {
		// "synthetic" is the adhoc-edit refusal; anything else means the
		// job wasn't found.
		if strings.Contains(err.Error(), "synthetic") {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		http.Error(w, err.Error(), benchErrorStatus(err, http.StatusNotFound))
		return
	}

	if !s.submitJob(w, *updated) {
		return
	}

	respondJSON(w, updated)
}

// handleGetJob returns one job (with its cells).
func (s *Server) handleGetJob(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")
	job, err := s.bench.GetJob(id)
	if err != nil {
		http.Error(w, err.Error(), http.StatusNotFound)
		return
	}
	if isHTMX(r) {
		respondHTML(w)
		// The synthetic adhoc job has no cell matrix — render the
		// existing flat run list instead so legacy + quick-bench runs
		// stay visible.
		if job.ID == benchmark.AdhocJobID {
			s.renderAdhocDetail(w)
			return
		}
		s.renderJobDetail(w, job)
		return
	}
	respondJSON(w, job)
}

// renderAdhocDetail renders the adhoc job's expanded view: the shared run
// list, wrapped in the bits that keep its collapsed row honest.
//
// The row is drawn by the job list, which has no idea a run has started, so
// without the out-of-band updates below it keeps whatever badge it was
// rendered with — "completed" over a running run, which the list underneath
// then contradicts. Polling while a run is in flight is what keeps both
// current; an idle list does not poll, since a history of hundreds of runs
// should not re-render itself every two seconds forever.
//
// This lives here rather than inside renderBenchmarkList because that
// renderer also serves GET /api/benchmarks/, and these updates are specific
// to being the adhoc job's detail.
func (s *Server) renderAdhocDetail(w http.ResponseWriter) {
	runs := s.bench.RunsForJob(benchmark.AdhocJobID)

	running := false
	for _, r := range runs {
		if r.Status == benchmark.StatusRunning {
			running = true
			break
		}
	}

	status := benchmark.JobStatusCompleted
	if running {
		status = benchmark.JobStatusRunning
	}
	fmt.Fprintf(w,
		`<span id="job-status-%[1]s" hx-swap-oob="true" class="job-status status-%[2]s" title="status: %[2]s">%[2]s</span>`,
		benchmark.AdhocJobID, status)
	fmt.Fprintf(w,
		`<span id="job-progress-%s" hx-swap-oob="true" class="job-progress">%d %s</span>`,
		benchmark.AdhocJobID, len(runs), plural(len(runs), "run", "runs"))

	if running {
		fmt.Fprintf(w,
			`<div hx-get="/api/benchmark-jobs/%s" hx-trigger="every 2s" hx-swap="outerHTML">`,
			benchmark.AdhocJobID)
		defer w.Write([]byte(`</div>`))
	}

	s.renderBenchmarkList(w, runs)
}

// renderJobDetail enriches a job's cells with their linked run summary
// before rendering, so the matrix view can show TG t/s without a second
// round-trip per cell. Also tallies done/failed/total so the OOB
// summary update fragments at the top of the partial can patch the
// parent list row without re-rendering the entire list.
func (s *Server) renderJobDetail(w http.ResponseWriter, job *benchmark.BenchmarkJob) {
	type cellRow struct {
		Idx        int
		Cell       benchmark.JobCell
		ModelName  string
		Quant      string
		BuildLbl   string
		EngineLbl  string // "llama.cpp", or the fork or Radiance instance
		TGTPS      string // formatted, "—" when no summary
		PPTPS      string
		Peak       string // "344 · c8" for a run at several concurrencies, "—" otherwise
		Score      string // formatted capability score, "—" for performance cells
		ScoreWarn  string // why the score is not comparable; "" when it is
		ErrorShort string
		SkipShort  string
		// ProfileLbl is the starting point the cell measures, and
		// ProfileTip says when the job copied that profile.
		ProfileLbl string
		ProfileTip string
		// CanUse offers to save the run's settings as a profile, and
		// UseTip says what that does or why it cannot. No tip, no
		// button: a cell with no completed run has nothing to save.
		CanUse bool
		UseTip string
	}
	rows := make([]cellRow, 0, len(job.Cells))
	var done, failed int
	hasEval := false
	// Whether any cell measured a sweep point at all. The sweep column
	// has a minimum width so its labels stay readable (see .sweep-cell);
	// a job with no sweep has nothing to put there, and would be paying
	// that width for a column of em-dashes.
	hasSweep := false
	// Whether any cell measures a fork or Radiance model: only then is
	// the Engine column worth its width.
	hasEngine := false
	// Whether any run measured several numbers of requests at once: only
	// then is the Peak column shown.
	hasPeak := false
	for i, c := range job.Cells {
		if len(c.SweepValues) > 0 {
			hasSweep = true
		}
		switch c.Status {
		case benchmark.CellStatusCompleted:
			done++
		case benchmark.CellStatusFailed:
			failed++
		}
		row := cellRow{Idx: i, Cell: c, ModelName: models.ShortModelName(c.ModelID), BuildLbl: c.BuildID, EngineLbl: "llama.cpp", TGTPS: "—", PPTPS: "—", Peak: "—", Score: "—"}
		row.ProfileLbl, row.ProfileTip = cellProfileLabel(job, c)
		if t := benchmark.ParseTarget(c.ModelID); t.IsInstance() {
			// Named from the instance until the run names it.
			hasEngine = true
			row.ModelName, row.EngineLbl = s.instanceCellLabels(t)
			row.BuildLbl = "—"
		} else if m, err := s.registry.Get(c.ModelID); err == nil {
			// Pull Quant from the registry first so pending cells (no run
			// yet) still show it; the run's value wins once it exists.
			row.Quant = m.Quant
		}
		if c.BenchmarkRunID != "" {
			if run, err := s.bench.Get(c.BenchmarkRunID); err == nil {
				if run.ModelName != "" {
					row.ModelName = run.ModelName
				}
				if run.Quant != "" {
					row.Quant = run.Quant
				}
				if run.Engine != nil {
					row.EngineLbl = run.EngineLabel()
					if v := run.VersionLabel(); v != "" {
						row.BuildLbl = v
					}
				} else if run.BuildID != "" {
					row.BuildLbl = run.BuildID
				}
				if run.Status == benchmark.StatusCompleted {
					row.CanUse, row.UseTip = s.benchUseOffer(run)
				}
				if run.Eval != nil {
					// Capability cell: the score column is where its
					// result lives; the timing columns stay em-dash
					// (the model ran offline through llama-perplexity,
					// so it produced no t/s).
					hasEval = true
					if e := evalScoreText(run.Eval); e != "" {
						row.Score = e
					} else {
						row.Score = "score unavailable"
					}
					row.ScoreWarn = evalComparabilityNote(run.Config)
				} else if run.Summary != nil {
					row.TGTPS = fmt.Sprintf("%.1f", run.Summary.AvgGenTokPerSec)
					row.PPTPS = fmt.Sprintf("%.0f", run.Summary.AvgPromptTokPerSec)
					if p := run.Summary.PeakText(); p != "" {
						row.Peak = p
						hasPeak = true
					}
				}
			}
		}
		if c.Error != "" {
			row.ErrorShort = models.TruncateText(c.Error, 80)
		}
		if c.SkipReason != "" {
			// Informational, not an error: the cell completed with a
			// known answer (the KL reference model's own cell).
			row.SkipShort = models.TruncateText(c.SkipReason, 80)
		}
		rows = append(rows, row)
	}
	s.renderPartial(w, "job_detail", struct {
		Job      *benchmark.BenchmarkJob
		Rows     []cellRow
		Done     int
		Failed   int
		Total    int
		HasEval  bool
		HasSweep bool
		// HasProfiles adds the Profile column: only a job comparing
		// saved profiles has one worth showing.
		HasProfiles bool
		// HasEngine adds the Engine column: only a job with a fork or
		// Radiance model has more than one engine.
		HasEngine bool
		// HasPeak adds the Peak gen t/s column.
		HasPeak bool
	}{Job: job, Rows: rows, Done: done, Failed: failed, Total: len(job.Cells), HasEval: hasEval, HasSweep: hasSweep,
		HasProfiles: len(job.Profiles) > 0, HasEngine: hasEngine, HasPeak: hasPeak})
}

// cellProfileLabel names the starting point a cell measures, for the
// job detail's Profile column, with a tooltip saying when the job copied
// the profile.
func cellProfileLabel(job *benchmark.BenchmarkJob, c benchmark.JobCell) (label, tip string) {
	if c.Profile == "" {
		return "Current settings", "The settings the model loaded when this cell ran."
	}
	for _, p := range job.Profiles {
		if p.ModelID == c.ModelID && p.Name == c.Profile {
			return p.Name, fmt.Sprintf("A copy of the saved profile, taken %s. Changes made to the profile after that are not measured.",
				p.CopiedAt.Format("Jan 2 2006 15:04"))
		}
	}
	return c.Profile, ""
}

// handleJobForm renders the new-job modal contents (multi-select models,
// builds, presets, optional overrides, live cell-count preview).
func (s *Server) handleJobForm(w http.ResponseWriter, r *http.Request) {
	respondHTML(w)
	var enabled []*models.Model
	// Helper models are not benchmark targets (see handleBenchmarkForm).
	for _, m := range s.registry.ListServing() {
		if cfg, err := s.registry.GetConfig(m.ID); err == nil && cfg.Enabled && !m.IsDraftHead() {
			enabled = append(enabled, m)
		}
	}
	var builds []buildOpt
	for _, b := range s.builder.List() {
		if b.Status != "success" {
			continue
		}
		label, _ := patchLabel(&b)
		builds = append(builds, buildOpt{ID: b.ID, Profile: b.Profile, GitRef: b.GitRef, Tag: b.Tag, PatchLabel: label})
	}
	gpuList := s.monitor.Current().GPU
	numGPUs := len(gpuList)

	// The KL reference dropdown lists every installed model, grouped by
	// HF repo, so "the other quant of this repo" is one glance away.
	groups := map[string]*klRepoGroup{}
	var groupOrder []string
	for _, m := range enabled {
		g, ok := groups[m.ModelID]
		if !ok {
			g = &klRepoGroup{Repo: m.ModelID}
			groups[m.ModelID] = g
			groupOrder = append(groupOrder, m.ModelID)
		}
		g.Models = append(g.Models, m)
	}
	sort.Slice(groupOrder, func(i, j int) bool { return groupOrder[i] < groupOrder[j] })
	klOptions := make([]klRepoGroup, 0, len(groupOrder))
	for _, repo := range groupOrder {
		klOptions = append(klOptions, *groups[repo])
	}

	formModels := make([]jobFormModel, 0, len(enabled))
	for _, m := range enabled {
		fm := jobFormModel{Model: m}
		fm.ActiveProfile, fm.ActiveEdited = s.registry.ActiveProfileState(m.ID)
		for _, p := range s.registry.Profiles(m.ID) {
			fm.Profiles = append(fm.Profiles, jobFormProfile{Name: p.Name, SavedAt: p.SavedAt, BuildID: p.BuildID})
		}
		formModels = append(formModels, fm)
	}

	forkTargets, radianceTargets := s.jobFormInstanceTargets(r.Context())
	s.renderPartial(w, "job_form", struct {
		Models      []jobFormModel
		Forks       []jobFormTarget
		Radiance    []jobFormTarget
		Builds      []buildOpt
		Presets     []benchmark.Preset
		GPUOptions  []models.GPUOption
		Params      []paramView
		MaxCells    int
		Running     bool
		KLReference []klRepoGroup
	}{
		Models:      formModels,
		Forks:       forkTargets,
		Radiance:    radianceTargets,
		Builds:      builds,
		Presets:     benchmark.VisiblePresets(),
		GPUOptions:  withGPULinks(models.GPUAssignOptions(numGPUs, igpuFlags(gpuList)), gpuList),
		Params:      paramViews(numGPUs, igpuFlags(gpuList)),
		MaxCells:    maxJobCells,
		Running:     s.process.IsRunning(),
		KLReference: klOptions,
	})
}

// parseRunsDisposition reads the "runs" choice of a job delete: what
// happens to the job's runs. Empty means cascade.
func parseRunsDisposition(v string) (benchmark.DeleteDisposition, error) {
	switch v {
	case "", "cascade":
		return benchmark.DeleteCascade, nil
	case "orphan":
		return benchmark.DeleteOrphan, nil
	}
	return "", errors.New("runs must be 'cascade' or 'orphan'")
}

// handleDeleteJob removes a job. The runs query param controls what
// happens to its runs:
//   - cascade (default): runs deleted with the job
//   - orphan: runs reassigned to the synthetic adhoc job
func (s *Server) handleDeleteJob(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")

	// Deleting the record does not stop the run — the queue holds the job
	// in memory — so the job would keep driving the router while every
	// lookup by id failed. Cancel first.
	if cur, running := s.jobs.Status(); running && cur != nil && cur.ID == id {
		http.Error(w, "this job is running — cancel it before deleting", http.StatusConflict)
		return
	}
	disposition, err := parseRunsDisposition(r.URL.Query().Get("runs"))
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	if err := s.bench.DeleteJob(id, disposition); err != nil {
		// Refusing to delete the synthetic adhoc job is a 400 (the
		// caller passed something they shouldn't); not-found is a 404.
		if strings.Contains(err.Error(), "synthetic") {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		http.Error(w, err.Error(), benchErrorStatus(err, http.StatusNotFound))
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// jobBulkDeleteRequest is the JSON body POST /api/benchmark-jobs/delete
// accepts. Runs is "cascade" (the default) or "orphan", as for a single
// delete.
type jobBulkDeleteRequest struct {
	IDs  []string `json:"ids"`
	Runs string   `json:"runs,omitempty"`
}

// jobBulkDeleteResponse lists what was deleted and, for each job that
// was not, the reason.
type jobBulkDeleteResponse struct {
	Deleted []string          `json:"deleted"`
	Skipped map[string]string `json:"skipped,omitempty"`
}

// handleBulkDeleteJobs removes several jobs in one request and one write
// of benchmarks.json. Jobs that cannot be deleted are skipped, not
// treated as an error, so one running job does not block clearing the
// rest of the list:
//   - the running job (the queue would keep driving it, as for a single
//     delete);
//   - a stage of an autotune run that is still going, which looks its
//     stage jobs up as it moves on.
func (s *Server) handleBulkDeleteJobs(w http.ResponseWriter, r *http.Request) {
	var req jobBulkDeleteRequest
	if !decodeJSONBody(w, r, &req) {
		return
	}
	if len(req.IDs) == 0 {
		http.Error(w, "ids is required", http.StatusBadRequest)
		return
	}
	disposition, err := parseRunsDisposition(req.Runs)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}

	skipped := map[string]string{}
	runningID := ""
	if cur, running := s.jobs.Status(); running && cur != nil {
		runningID = cur.ID
	}
	activeTune := ""
	if s.tuneStore != nil {
		if rec, ok := s.tuneStore.Active(); ok {
			activeTune = rec.ID
		}
	}
	var ids []string
	for _, id := range req.IDs {
		if id == runningID {
			skipped[id] = "this job is running — cancel it before deleting"
			continue
		}
		if activeTune != "" {
			if job, err := s.bench.GetJob(id); err == nil && job.AutotuneID == activeTune {
				skipped[id] = "this job is a stage of the autotune run that is going now"
				continue
			}
		}
		ids = append(ids, id)
	}

	deleted, notDeleted, err := s.bench.DeleteJobs(ids, disposition)
	if err != nil {
		http.Error(w, err.Error(), benchErrorStatus(err, http.StatusConflict))
		return
	}
	for id, reason := range notDeleted {
		skipped[id] = reason
	}
	if deleted == nil {
		deleted = []string{}
	}
	respondJSON(w, jobBulkDeleteResponse{Deleted: deleted, Skipped: skipped})
}

// handleCancelJob signals the queue to cancel the running job.
func (s *Server) handleCancelJob(w http.ResponseWriter, r *http.Request) {
	if err := s.jobs.Cancel(chi.URLParam(r, "id")); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// handleRetryFailedCells re-queues only failed cells of the given job.
func (s *Server) handleRetryFailedCells(w http.ResponseWriter, r *http.Request) {
	if err := s.jobs.RetryFailed(chi.URLParam(r, "id")); err != nil {
		if errors.Is(err, benchmark.ErrJobAlreadyRunning) {
			http.Error(w, err.Error(), http.StatusConflict)
			return
		}
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	w.WriteHeader(http.StatusAccepted)
}

// handleJobProgress streams job snapshots over SSE. Uses a 500ms poll
// interval for now — the cell loop saves on every status transition, so
// polling the store is sufficient signal. A full pub/sub upgrade can
// land later if the dashboard ever shows multiple jobs at once.
//
// One event type:
//   - "snapshot": JSON-encoded BenchmarkJob with cells. Emitted only
//     when something changed since the previous send.
//
// Stream ends when the job reaches a terminal state.
func (s *Server) handleJobProgress(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")
	if _, err := s.bench.GetJob(id); err != nil {
		http.Error(w, err.Error(), http.StatusNotFound)
		return
	}
	sse, err := NewSSEWriter(w)
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}

	ctx := r.Context()
	ticker := time.NewTicker(500 * time.Millisecond)
	defer ticker.Stop()

	var lastSerialized []byte
	emit := func() bool {
		job, err := s.bench.GetJob(id)
		if err != nil {
			return false
		}
		data, err := json.Marshal(job)
		if err != nil {
			return false
		}
		if string(data) != string(lastSerialized) {
			lastSerialized = data
			_ = sse.SendEvent("snapshot", string(data))
		}
		return jobInTerminalState(job.Status)
	}

	if emit() {
		return
	}
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			if emit() {
				return
			}
		}
	}
}

// handleExportJob serves a per-job export. Both formats accept the
// same scope param (?scope=cells|summary) since CSV honours it and
// JSON is always full-fidelity.
func (s *Server) handleExportJob(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")
	job, err := s.bench.GetJob(id)
	if err != nil {
		http.Error(w, err.Error(), http.StatusNotFound)
		return
	}
	format, err := parseExportFormat(r)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	scope, err := parseExportScope(r)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	runs := s.bench.RunsForJob(id)
	jobs := newJobLookup([]*benchmark.BenchmarkJob{job})

	switch format {
	case exportFormatJSON:
		_ = writeJSONExport(w, fmt.Sprintf("job-%s.json", id), ExportEnvelope{
			Version: exportEnvelopeVersion,
			Jobs:    []*benchmark.BenchmarkJob{job},
			Runs:    runs,
		})
	default: // csv
		_ = writeCSVExport(w, fmt.Sprintf("job-%s-%s.csv", id, scope), runs, jobs, scope)
	}
}

func jobInTerminalState(status string) bool {
	switch status {
	case benchmark.JobStatusCompleted, benchmark.JobStatusFailed, benchmark.JobStatusCanceled:
		return true
	}
	return false
}

// newJobID returns a short, time-prefixed random ID. Time prefix keeps
// IDs sortable; the random suffix avoids collisions when a UI submits
// twice within the same millisecond.
func newJobID() string {
	return fmt.Sprintf("job-%d-%s", time.Now().UnixMilli(), randomHex(4))
}

// paramView is a sweep field with its choices resolved for rendering.
type paramView struct {
	benchmark.SweepField
	Choices []benchmark.SweepChoice
}

// paramViews resolves each parameter's choice list, filling in the sets
// that depend on the host — currently just GPU assignment, which can't
// be a static table because it depends on how many GPUs are installed.
func paramViews(numGPUs int, igpu []bool) []paramView {
	fields := benchmark.SweepFields()
	out := make([]paramView, 0, len(fields))
	for _, f := range fields {
		pv := paramView{SweepField: f, Choices: f.Choices}
		if f.DynamicChoices == "gpu_assign" {
			for _, o := range models.GPUAssignOptions(numGPUs, igpu) {
				if o.Disabled {
					continue
				}
				pv.Choices = append(pv.Choices, benchmark.SweepChoice{Value: o.Value, Label: o.Label})
			}
		}
		out = append(out, pv)
	}
	return out
}
