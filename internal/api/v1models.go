package api

import (
	"encoding/json"
	"fmt"
	"net/http"
	"slices"
	"strings"

	"github.com/go-chi/chi/v5"
	"github.com/tmac1973/llama-toolchest/internal/generation"
	"github.com/tmac1973/llama-toolchest/internal/glb"
	"github.com/tmac1973/llama-toolchest/internal/models"
)

// modelArchitecture is what a model reads and makes, in the shape of
// llama-server's own /v1/models architecture object.
func modelArchitecture(m *models.Model, cfg *models.ModelConfig) map[string]any {
	in, out := m.Modalities(cfg)
	return map[string]any{"input_modalities": in, "output_modalities": out}
}

// openAIModel builds an OpenAI-compatible Model object with a meta extension.
func (s *Server) openAIModel(m *models.Model, cfg *models.ModelConfig) map[string]any {
	meta := map[string]any{
		"arch":         m.Arch,
		"quant":        m.Quant,
		"n_layers":     m.NLayers,
		"n_embd":       m.NEmbd,
		"n_ctx_train":  m.ContextLength,
		"size":         m.SizeBytes,
		"capabilities": m.Capabilities(cfg),
		"architecture": modelArchitecture(m, cfg),
		// The reasoning_effort values the template accepts, lowest first;
		// null until the model has been loaded on a llama.cpp build that
		// reports them.
		"reasoning_effort_levels": m.EffortLevels(),
	}
	if cfg != nil {
		// The same context fields as the capabilities object, so a client
		// that reads only /v1/models compacts against what one
		// conversation can use, not the whole pool.
		layout := s.servedContextLayout(m, cfg)
		meta["context_size"] = layout.Pool
		meta["parallel"] = layout.Slots
		meta["context_shared"] = layout.Shared
		meta["context_per_request"] = layout.PerConversation
	}

	// Only while generation backends, forks, Radiance, a managed engine or external
	// endpoints are on, so the list is unchanged for everyone else.
	if s.generationOn() || s.forksOn() || s.hasEndpoints() || s.hasRadianceInstances() || s.hasManagedInstances() {
		meta["kind"] = "text"
	}

	obj := map[string]any{
		"id":       m.PublicName(),
		"object":   "model",
		"created":  m.DownloadedAt.Unix(),
		"owned_by": "llama-toolchest",
		"meta":     meta,
	}
	if cfg != nil && len(cfg.Aliases) > 0 {
		obj["aliases"] = cfg.Aliases
	}
	return obj
}

// v1ModelKinds are the meta.kind values /v1/models?kind= accepts.
var v1ModelKinds = []string{"text", "image", "video", "music", "upscale", "vupscale", "sound", "3d", "rig"}

// handleV1Models returns an OpenAI-compatible model list with meta extensions.
// ?kind= keeps only the models of one meta.kind.
func (s *Server) handleV1Models(w http.ResponseWriter, r *http.Request) {
	kind := r.URL.Query().Get("kind")
	if kind != "" && !slices.Contains(v1ModelKinds, kind) {
		writeOpenAIError(w, http.StatusBadRequest, "invalid_kind",
			fmt.Sprintf("unknown kind %q: use one of %s", kind, strings.Join(v1ModelKinds, ", ")))
		return
	}

	// Not nil, so an empty list is [] rather than null, which some
	// OpenAI clients cannot read.
	data := []map[string]any{}
	// LLMs carry meta.kind only while generation is on, so they are
	// filtered here rather than by their meta.
	if kind == "" || kind == "text" {
		if obj := s.defaultV1Model(); obj != nil {
			data = append(data, obj)
		}
		for _, m := range s.registry.List() {
			cfg, _ := s.registry.GetConfig(m.ID)
			if advertisedToClients(m, cfg) {
				data = append(data, s.openAIModel(m, cfg))
			}
		}
	}

	for _, obj := range append(s.genV1Models(), s.forkV1Models()...) {
		if kind == "" || obj["meta"].(map[string]any)["kind"] == kind {
			data = append(data, obj)
		}
	}
	if kind == "" || kind == "text" {
		for _, m := range s.upstreamModels(r.Context()) {
			data = append(data, endpointV1Model(m))
		}
	}

	respondJSON(w, map[string]any{
		"object": "list",
		"data":   data,
	})
}

// genV1Models lists the generation instances that can take requests as
// models, with a meta.kind other than "text": enabled, with a VRAM
// reservation (pickInstance refuses any other). Clients that only chat
// should skip kinds other than "text". Empty while generation backends are
// off.
func (s *Server) genV1Models() []map[string]any {
	if !s.genEnabled() {
		return nil
	}
	var out []map[string]any
	for _, inst := range s.gen.Instances() {
		if !genServed(inst) {
			continue
		}
		if obj := s.genV1Model(inst); obj != nil {
			out = append(out, obj)
		}
	}
	return out
}

func (s *Server) genV1Model(inst generation.Instance) map[string]any {
	set, err := s.gen.ModelSet(inst.ModelSetID)
	if err != nil {
		return nil
	}
	set = s.setOnBuild(inst, set)
	caps := slices.Clone(set.CurrentCapabilities())
	if caps == nil {
		caps = []string{}
	}
	canContinue := s.canContinue(inst, set)
	if canContinue {
		caps = append(caps, generation.CapContinue)
	}
	// api lists the route groups that serve this model, so a client can
	// tell what this build supports without trying each route.
	kind, api := genKindLabel(set.Kind), []string{"images.sync", "images.jobs"}
	if slices.Contains(caps, generation.CapEdit) {
		// images.jobs.edits: /v1/images/jobs takes edits as multipart
		// forms. Builds that refused them do not list it.
		api = append(api, "images.edits", "images.jobs.edits")
	}
	switch set.Kind {
	case generation.KindAce:
		api = []string{"music.jobs", "music.ace_step"}
	case generation.KindAceMusic:
		// The ACE-Step routes reach ACE Music when the model names it, or
		// when there is no ACE-Step instance (pickAceStepInstance).
		api = []string{"music.jobs", "music.ace_step"}
	case generation.KindVideo:
		api = []string{"video.jobs", "video.sync"}
	case generation.KindUpscale:
		api = []string{"images.upscale"}
	case generation.KindVUpscale:
		api = []string{"video.upscale.jobs"}
	case generation.KindAudioCpp:
		api = []string{"sound.jobs"}
	case generation.KindTrellis:
		api = []string{"3d.jobs"}
	case generation.KindSkinTokens:
		api = []string{"3d.rig.jobs"}
	}
	status := s.genMgr.Status(inst.ID)
	if set.Kind.PerJob() {
		status = rigStatus(status)
	}
	meta := map[string]any{
		"kind":         kind,
		"model_set":    set.ID,
		"recipe":       set.Recipe,
		"capabilities": caps,
		"gpu":          inst.GPU,
		"reserved_mib": inst.ReservedMiB,
		"state":        status.State,
		// measuring is true while a measured test run has the instance;
		// requests are refused with backend_unavailable until it ends.
		"measuring": s.genMgr.IsMeasuring(inst.ID),
		"api":       api,
	}
	// max_edit_images is how many image[] parts one edit takes; left out
	// when no limit is known.
	if n := generation.EditImageLimit(inst, set); n > 0 {
		meta["max_edit_images"] = n
	}
	// scale is how many times larger an upscaler makes an image; left out
	// for a custom upscaler set.
	if n := set.UpscaleScale(); n > 0 {
		meta["scale"] = n
	}
	if set.Kind == generation.KindAce {
		// tasks lists the music task_type values this model runs, and
		// tracks the stems lego, extract and complete take.
		tasks := aceTasks(set)
		meta["tasks"] = tasks
		if slices.Contains(tasks, taskLego) {
			meta["tracks"] = musicTracks
		}
		// uploads: takes audio and ref_audio parts. score: a cover takes
		// an ABC score and jobs keep one. Every music model reports both,
		// so a client can tell "no" from an older toolchest.
		meta["uploads"], meta["score"] = true, false
		meta["max_duration"] = aceStepMaxSeconds
	}
	if set.Kind == generation.KindAceMusic {
		meta["tasks"] = []string{taskText2Music, taskCover, taskRetake}
		meta["uploads"], meta["score"] = false, true
		meta["max_duration"] = aceMusicMaxSeconds
		// max_request_bytes is the largest body the service reads; the
		// caption, lyrics and score together must fit in it.
		meta["max_request_bytes"] = aceMusicBodyLimit
	}
	if m, ok := generation.AudioCppModelFor(set); ok {
		// What a /v1/sound/jobs request may ask of this model.
		meta["duration"] = map[string]float64{"min": m.MinSeconds, "max": m.MaxSeconds}
		meta["sample_rate"], meta["channels"] = m.SampleRate, m.Channels
		meta["max_takes"] = soundMaxTakes
		meta["defaults"] = map[string]any{"steps": m.DefaultSteps, "guidance_scale": m.DefaultGuidance}
	}
	if set.Kind == generation.KindTrellis {
		// What a /v1/3d/jobs request may ask for. max_resolution is this
		// instance's limit; a higher resolution is refused.
		meta["resolutions"] = generation.TrellisResolutions
		meta["max_resolution"], _ = generation.TrellisLimit(inst)
		meta["faces"] = map[string]int{"min": model3DMinFaces, "max": model3DMaxFaces}
		meta["input_formats"] = picture3DFormats
	}
	if set.Kind == generation.KindSkinTokens {
		// What a /v1/3d/rig/jobs request may send and ask for.
		meta["input_formats"] = []string{"glb"}
		meta["bone_names"] = glb.Schemes
		meta["max_file_bytes"] = rigFileLimit
		meta["max_vertices"] = glb.MaxVertices
	}
	// attribution is the credit the model's license asks a client to show
	// where people make or play its output: text linked to url.
	if a := generation.SetAttribution(set); a != nil {
		meta["attribution"] = a
	}
	if set.Kind == generation.KindVUpscale {
		meta["vupscale"] = vupscaleMeta(inst, set)
	}
	if set.Kind == generation.KindVideo {
		// video gives the defaults a request gets and the largest video it
		// may ask for (left out when the set has no ceiling).
		video := map[string]any{
			"default_size":   fmt.Sprintf("%dx%d", set.DefaultWidth, set.DefaultHeight),
			"default_frames": set.DefaultFrames,
			"default_fps":    set.DefaultFPS,
		}
		// fixed_fps is the only frame rate the model makes; a request's
		// fps is replaced by it.
		if f := set.FixedFPS(); f > 0 {
			video["fixed_fps"] = f
		}
		if set.MaxFrames > 0 {
			video["max_frames"] = set.MaxFrames
		}
		if set.MaxWidth > 0 && set.MaxHeight > 0 {
			video["max_size"] = fmt.Sprintf("%dx%d", set.MaxWidth, set.MaxHeight)
		}
		// size_multiple is what sd-server rounds width and height up to.
		if n := set.SizeMultiple(); n > 0 {
			video["size_multiple"] = n
		}
		// measured_* is what this instance will take: the size it was
		// measured for; larger requests are refused.
		limit, _ := generation.VideoLimit(inst, set)
		video["measured_frames"] = limit.Frames
		video["measured_size"] = fmt.Sprintf("%dx%d", limit.Width, limit.Height)
		video["measured_pixel_frames"] = generation.PixelFrames(limit.Frames, limit.Width, limit.Height)
		// continue says how keep_latent and continue_from work here: the
		// held frames by default, their step (1 + 8k), and the formats.
		if canContinue {
			video["continue"] = map[string]any{
				"overlap_frames": generation.DefaultContinueOverlap,
				"overlap_step":   generation.ContinueOverlapStep,
				"formats":        []string{"avi"},
			}
		}
		meta["video"] = video
	}
	return map[string]any{
		"id":       inst.ID,
		"object":   "model",
		"created":  set.Created.Unix(),
		"owned_by": "llama-toolchest",
		"meta":     meta,
	}
}

// handleV1Model returns a single OpenAI-compatible model object with meta extensions.
func (s *Server) handleV1Model(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "model")

	m, cfg := s.findModelByAny(id)
	cur := s.cfgCopy()
	if m == nil && id == cur.DefaultModelName() {
		if obj := s.defaultV1Model(); obj != nil {
			respondJSON(w, obj)
			return
		}
	}
	if inst, ok := s.forkForModel(id); m == nil && ok {
		if obj := s.forkV1Model(inst); obj != nil {
			respondJSON(w, obj)
			return
		}
	}
	if u, ok := s.routeTarget(id); m == nil && ok {
		for _, em := range s.upstreamModels(r.Context()) {
			if em.Name == id && em.Kind == u.Kind && em.upstreamID() == u.ID {
				respondJSON(w, endpointV1Model(em))
				return
			}
		}
	}
	if m == nil && s.genEnabled() {
		if inst, err := s.gen.Instance(id); err == nil && genServed(inst) {
			if obj := s.genV1Model(inst); obj != nil {
				respondJSON(w, obj)
				return
			}
		}
	}
	if m == nil || !advertisedToClients(m, cfg) {
		respondJSONStatus(w, http.StatusNotFound, map[string]any{
			"error": map[string]any{
				"message": "model not found: " + id,
				"type":    "invalid_request_error",
				"code":    "model_not_found",
			},
		})
		return
	}

	respondJSON(w, s.openAIModel(m, cfg))
}

// defaultV1Model is the /v1/models entry for the virtual model name,
// with its current target in meta, or nil when the name is switched off,
// clashes with a real name, or has no target. It never loads a model or
// changes the config.
func (s *Server) defaultV1Model() map[string]any {
	cfg := s.cfgCopy()
	name := cfg.DefaultModelName()
	if !cfg.DefaultModelOn() || s.defaultNameClash(name) != "" {
		return nil
	}
	t, ok := s.resolveDefaultModel()
	if !ok {
		return nil
	}
	return map[string]any{
		"id":       name,
		"object":   "model",
		"created":  0,
		"owned_by": "llama-toolchest",
		"meta": map[string]any{
			"kind":          "text",
			"virtual":       true,
			"target":        t.Name,
			"target_reason": t.Reason,
		},
	}
}

// advertisedToClients reports whether the OpenAI-compatible API offers a
// model: enabled, and neither one of the app's own helper models nor a
// draft head, which only another model can load. The list and
// the single-model lookup both use it, so a client sees the same set of
// models either way; a hidden model answers 404 like an unknown name.
func advertisedToClients(m *models.Model, cfg *models.ModelConfig) bool {
	return !m.HelperRole && !m.IsDraftHead() && (cfg == nil || cfg.Enabled)
}

// findModelByAny looks up a model by registry ID, public name, router name,
// or user-defined alias. Thin wrapper around registry.FindByAny so existing
// API-package call sites stay readable.
func (s *Server) findModelByAny(name string) (*models.Model, *models.ModelConfig) {
	return s.registry.FindByAny(name)
}

// modelFromBody finds the model a JSON request body's "model" field names,
// as findModelByAny does. Both are nil when the body is not JSON, names no
// model or names one we do not know.
func (s *Server) modelFromBody(body []byte) (*models.Model, *models.ModelConfig) {
	var req struct {
		Model string `json:"model"`
	}
	if json.Unmarshal(body, &req) != nil || req.Model == "" {
		return nil, nil
	}
	return s.findModelByAny(req.Model)
}

// genKindText names a set's kind for people: genKindLabel, but "video
// upscale" for a video upscaler set, whose API name is "vupscale", "3D" for
// a TRELLIS.2 set, whose API name is "3d", and "rigging" for a SkinTokens
// set, whose API name is "rig".
func genKindText(k generation.BackendKind) string {
	switch k {
	case generation.KindVUpscale:
		return "video upscale"
	case generation.KindTrellis:
		return "3D"
	case generation.KindSkinTokens:
		return "rigging"
	}
	return genKindLabel(k)
}

// genKindLabel names a set's kind as /v1/models and the UI show it.
func genKindLabel(k generation.BackendKind) string {
	switch k {
	case generation.KindAce, generation.KindAceMusic:
		return "music"
	case generation.KindVideo:
		return "video"
	case generation.KindUpscale:
		return "upscale"
	case generation.KindVUpscale:
		return "vupscale"
	case generation.KindAudioCpp:
		return "sound"
	case generation.KindTrellis:
		return "3d"
	case generation.KindSkinTokens:
		return "rig"
	}
	return "image"
}

// vupscaleMeta is a video upscaler instance's meta.vupscale: what a
// request may send and the limits it is checked against.
func vupscaleMeta(inst generation.Instance, set generation.ModelSet) map[string]any {
	m := map[string]any{
		"scale":               set.UpscaleScale(),
		"script":              set.Recipe,
		"default_window_size": vupscaleDefaultWindow(set, inst),
		"input_formats":       []string{"avi", "webm", "webp"},
		"output_formats":      []string{"webm", "avi"},
		"max_decoded_bytes":   vupscaleMaxDecoded,
	}
	// measured_* is the largest clip the instance takes: the one it was
	// measured with; larger ones are refused.
	if inst.MeasuredWindow > 0 {
		m["measured_size"] = fmt.Sprintf("%dx%d", inst.MeasuredWidth, inst.MeasuredHeight)
		m["measured_frames"] = inst.MeasuredFrames
		m["measured_window"] = inst.MeasuredWindow
	}
	if set.Recipe == "seedvr2" {
		m["window_sizes"] = []int{1, 5, 9, 13, 17, 21, 25, 29, 33}
	} else {
		m["window_sizes"] = map[string]int{"min": 2, "max": 32}
	}
	return m
}
