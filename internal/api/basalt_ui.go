package api

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"

	"github.com/go-chi/chi/v5"

	"github.com/tmac1973/llama-toolchest/internal/basalt"
	"github.com/tmac1973/llama-toolchest/internal/endpoints"
	"github.com/tmac1973/llama-toolchest/internal/models"
	"github.com/tmac1973/llama-toolchest/internal/process"
)

// The Server page's Basalt tab (#1010): the instance table, and the add
// and edit dialog with its save progress. The dialog's script is
// web/static/basalt-form.js.

// --- the instance table ---

// basaltSectionView is the Basalt tab's list.
type basaltSectionView struct {
	// Problem says why instances cannot run here: no container engine, or
	// one that does not do what Basalt needs.
	Problem string
	// ReadOnly says why basalt.json is not saved; changes are refused
	// then, and the instances it read are still shown and run.
	ReadOnly string
	Rows     []basaltRow
}

// basaltRow is one instance in the table.
type basaltRow struct {
	basalt.Instance
	GPUName string
	// ImageLabel is the tag of toolchest's own image, else the whole
	// reference, and PrevLabel that of the image before, "" when there is
	// none.
	ImageLabel, PrevLabel string
	// Update is a newer version of toolchest's own image, "" when there is
	// none.
	Update string
	Status process.Status
	// Wakes is set while the instance is stopped and a request would start
	// it (idle stop on, not stopped with the Stop button).
	Wakes bool
	// NoAnswer is set when the instance runs and its server does not
	// answer.
	NoAnswer bool
	Models   []basaltModelRow
	// Memory is what the loaded model uses; nil while none is loaded.
	Memory *basaltMemory
}

// Active reports whether the instance is starting or running.
func (r basaltRow) Active() bool {
	return activeState(r.Status)
}

// Shared is what the row has in common with the other engines' rows.
func (r basaltRow) Shared() instanceRow {
	return instanceRow{Engine: "basalt", Kind: "Basalt", ID: r.ID,
		URL: "/api/basalt/instances/" + r.ID, Target: "#basalt-instances",
		AutoStart: r.AutoStart, Locked: r.Locked, IdleStopMin: r.IdleStopMin,
		Status: r.Status, Wakes: r.Wakes, OneGPU: true, OneModel: true,
		StartTip:    "Start Basalt. It uses the whole GPU, so nothing else may hold it. Idle LLMs on it unload.",
		StartingTip: "Getting the image and starting Basalt. The first pull of an image can take several minutes.",
	}
}

// basaltModelRow is one model of an instance.
type basaltModelRow struct {
	Name string
	// State is "loaded", "asleep", "loading", "unloaded" or "failed"; ""
	// while the instance does not run.
	State string
	// Context is in tokens; 0 is Basalt's default.
	Context int
}

// ContextShort is Context as "128K".
func (m basaltModelRow) ContextShort() string { return contextKShort(int64(m.Context)) }

// CopyButton copies the name clients send.
func (m basaltModelRow) CopyButton() copyButtonData {
	return copyButtonData{Title: "Copy model name", Copy: m.Name}
}

// basaltMemory is where a loaded model is. A figure that is not known is
// 0.
type basaltMemory struct {
	// VRAMMiB is what the whole GPU shows used.
	VRAMMiB int
	// RAMMiB is the size of the experts in RAM, and DiskBytes of those that
	// are only in the model file.
	RAMMiB    int
	DiskBytes int64
}

func (m basaltMemory) VRAMGiB() float64 { return float64(m.VRAMMiB) / 1024 }
func (m basaltMemory) RAMGiB() float64  { return float64(m.RAMMiB) / 1024 }
func (m basaltMemory) DiskGiB() float64 { return models.BytesToGiB(m.DiskBytes) }

func (s *Server) basaltSection(ctx context.Context) basaltSectionView {
	var v basaltSectionView
	if s.basalt == nil {
		return v
	}
	v.ReadOnly = s.basalt.ReadOnlyReason()
	if _, err := s.basaltPlacement(ctx); err != nil {
		v.Problem = err.Error()
	}
	names := map[int]string{}
	for _, g := range s.gpuReadings() {
		names[g.Index] = g.Name
	}
	instances := s.basalt.Instances()
	var versions []string
	if slices.ContainsFunc(instances, func(inst basalt.Instance) bool { return basalt.ImageVersion(inst.Image) != "" }) {
		versions, _ = s.basaltVersions(0)
	}
	for _, inst := range instances {
		row := basaltRow{Instance: inst, GPUName: names[inst.GPU], Status: s.basaltStatus(inst.ID),
			ImageLabel: basaltImageLabel(inst.Image), PrevLabel: basaltImageLabel(inst.PrevImage), Update: basalt.NewerVersion(inst.Image, versions)}
		row.Wakes = !row.Active() && s.wakeable(s.basaltWhole(inst))
		var listed map[string]endpoints.RemoteModel
		if row.Status.State == process.StateRunning {
			st := s.endpointProber.Status(ctx, endpoints.Endpoint{ID: basaltKey(inst.ID), BaseURL: s.basaltBaseURL(inst), APIKey: inst.APIKey})
			listed, row.NoAnswer = st.Models, !st.Reachable()
		}
		for _, m := range inst.Models {
			mr := basaltModelRow{Name: m.Name, Context: m.MaxContext}
			if rm, ok := listed[m.Name]; ok {
				mr.State, mr.Context = basaltModelState(rm.State), cmp.Or(rm.MaxModelLen, m.MaxContext)
				if mr.State == "loaded" || mr.State == "asleep" {
					mem := s.basaltModelMemory(ctx, inst, m.Name)
					row.Memory = &mem
				}
			}
			row.Models = append(row.Models, mr)
		}
		row.APIKey = ""
		v.Rows = append(v.Rows, row)
	}
	return v
}

// basaltModelState is a model's state for the table: endpointModelState's
// word, but with the two that say more.
func basaltModelState(remote string) string {
	if remote == "failed" || remote == "asleep" {
		return remote
	}
	return endpointModelState(remote)
}

// basaltModelMemory reads where a loaded model is from Basalt's /metrics,
// and the GPU's own figure from the monitor.
func (s *Server) basaltModelMemory(ctx context.Context, inst basalt.Instance, model string) basaltMemory {
	mem := basaltMemory{VRAMMiB: s.gpuUsedMiB(inst.GPU)}
	ctx, cancel := context.WithTimeout(ctx, basaltMetricsTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, s.basaltBaseURL(inst)+"/metrics?model="+url.QueryEscape(model), nil)
	if err != nil {
		return mem
	}
	req.Header.Set("Accept", "application/json")
	req.Header.Set("Authorization", "Bearer "+inst.APIKey)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return mem
	}
	defer resp.Body.Close()
	var out struct {
		Engine struct {
			RAMExpertsMiB int `json:"ram_experts_mib"`
			Spill         struct {
				Bytes int64 `json:"bytes"`
			} `json:"spill"`
		} `json:"engine"`
	}
	if resp.StatusCode != http.StatusOK || json.NewDecoder(io.LimitReader(resp.Body, basaltMetricsMax)).Decode(&out) != nil {
		return mem
	}
	mem.RAMMiB, mem.DiskBytes = max(0, out.Engine.RAMExpertsMiB), max(0, out.Engine.Spill.Bytes)
	return mem
}

// basaltImageLabel is an image's tag when it is toolchest's own image.
func basaltImageLabel(image string) string {
	return strings.TrimPrefix(image, basalt.ImageRepo+":")
}

func (s *Server) renderBasaltSection(w http.ResponseWriter, r *http.Request) {
	respondHTML(w)
	s.renderPartial(w, "basalt_section", s.basaltSection(r.Context()))
}

// basaltChanged answers an htmx change with the section, and tells the
// page that something changed.
func (s *Server) basaltChanged(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("HX-Trigger", "basaltInstancesChanged")
	s.renderBasaltSection(w, r)
}

// --- the dialog ---

// basaltFormView feeds the basalt_form partial.
type basaltFormView struct {
	Editing    bool
	OriginalID string
	// Active is set while the instance runs: the dialog then asks before
	// it saves.
	Active bool
	Inst   basalt.Instance
	// Port and IdleStop are the texts of the number fields.
	Port, IdleStop string
	GPUs           []basaltGPUChoice
	Files          []basaltFileChoice
	Entries        []basaltEntryView
	// Error is a refusal or a failed check, shown at the top, one problem
	// per line.
	Error string
	// HostInstall shows the Port field: on a host install each instance
	// has its own port, from PortStart to PortEnd.
	HostInstall        bool
	PortStart, PortEnd int
	// Images are the versions of toolchest's own image. OtherImage is any
	// other image the instance has, and ImagesErr says why the published
	// versions are not in the list.
	Images     []basaltImageChoice
	OtherImage string
	ImagesErr  string
	// SettingsURL is Basalt's page on its settings, for the version of the
	// instance's image.
	SettingsURL string
}

// basaltImageChoice is one version of the image select. Default marks the
// one of a new instance.
type basaltImageChoice struct {
	Image, Version   string
	Checked, Default bool
}

// basaltOtherImage is the value of the image select that stands for the
// name in the field beside it.
const basaltOtherImage = "other"

// basaltImageChoices lists the published versions, and also the default
// one and the one of image, which are known when the list cannot be read.
func (s *Server) basaltImageChoices(image string) ([]basaltImageChoice, error) {
	versions, err := s.basaltVersions(basaltTagsWait)
	var out []basaltImageChoice
	for _, v := range basalt.Versions(append(versions, basalt.ImageVersion(basalt.DefaultImage), basalt.ImageVersion(image))) {
		ref := basalt.ImageRepo + ":" + v
		out = append(out, basaltImageChoice{Image: ref, Version: v, Checked: ref == image, Default: ref == basalt.DefaultImage})
	}
	return out, err
}

// basaltGPUChoice is one GPU of the select. Holds names what holds it now;
// Idle names the idle router models that a start unloads.
type basaltGPUChoice struct {
	Index       int
	Name        string
	Checked     bool
	Holds, Idle string
	// Gone marks the GPU of an instance that this host does not have, or
	// that cannot run Basalt.
	Gone bool
}

// basaltFileChoice is a model file on disk, with the tested values when it
// is a curated pack.
type basaltFileChoice struct {
	basalt.ModelFile
	Curated basalt.Curated
}

// Context is the tested context as the context field shows it.
func (f basaltFileChoice) Context() string { return contextK(int64(f.Curated.Entry.MaxContext)) }

// basaltEntryView is one model row. Context is the text of its field.
type basaltEntryView struct {
	basalt.ModelEntry
	Context string
	// FileKnown is false when the entry's file is not on disk.
	FileKnown bool
}

// basaltNewContext is the context in the row of a new model, in tokens.
// Basalt's own default of 8,192 is short for a chat with tools.
const basaltNewContext = 32768

func (s *Server) basaltFormData(inst basalt.Instance, originalID string) basaltFormView {
	v := basaltFormView{
		Editing: originalID != "", OriginalID: originalID, Active: originalID != "" && s.basaltActive(originalID),
		Inst: inst, SettingsURL: basaltSettingsURL(cmp.Or(inst.Image, basalt.DefaultImage)),
	}
	v.Inst.APIKey = ""
	v.Inst.Image = cmp.Or(inst.Image, basalt.DefaultImage)
	var err error
	if v.Images, err = s.basaltImageChoices(v.Inst.Image); err != nil {
		v.ImagesErr = err.Error()
	}
	if basalt.ImageVersion(v.Inst.Image) == "" {
		v.OtherImage = v.Inst.Image
	}
	if inst.IdleStopMin != 0 {
		v.IdleStop = strconv.Itoa(inst.IdleStopMin)
	}
	v.Port = portText(inst.Port)
	v.GPUs = s.basaltGPUChoices(inst.GPU, originalID)
	cfg := s.cfgCopy()
	if !s.inContainer() {
		start, count := cfg.GenPorts(false)
		v.HostInstall, v.PortStart, v.PortEnd = true, start, start+count-1
	}
	for _, f := range s.basaltFilesOnDisk() {
		if f.Unfinished {
			continue
		}
		c, _ := basalt.FindCurated(f.Path, f.SizeBytes)
		v.Files = append(v.Files, basaltFileChoice{ModelFile: f, Curated: c})
	}
	for _, m := range inst.Models {
		v.Entries = append(v.Entries, basaltEntryView{ModelEntry: m, Context: contextK(int64(m.MaxContext)),
			FileKnown: slices.ContainsFunc(v.Files, func(f basaltFileChoice) bool { return f.Path == m.File })})
	}
	if len(v.Entries) == 0 {
		v.Entries = []basaltEntryView{v.blankEntry()}
	}
	return v
}

// basaltGPUChoices lists the GPUs that can run Basalt, with what holds
// each one now. A GPU in use can be chosen, since an instance only needs
// it at a start. chosen is the instance's GPU and skipID its name.
func (s *Server) basaltGPUChoices(chosen int, skipID string) []basaltGPUChoice {
	var out []basaltGPUChoice
	for _, g := range s.gpuReadings() {
		if g.Arch != basaltArch {
			continue
		}
		c := basaltGPUChoice{Index: g.Index, Name: g.Name, Checked: g.Index == chosen,
			Holds: strings.Join(s.gpuOccupants(g.Index, "", "", skipID, true), ", ")}
		if c.Holds == "" {
			c.Idle = strings.Join(s.idleModelNames(g.Index), ", ")
		}
		out = append(out, c)
	}
	if skipID != "" && !slices.ContainsFunc(out, func(c basaltGPUChoice) bool { return c.Checked }) {
		out = append(out, basaltGPUChoice{Index: chosen, Checked: true, Gone: true})
	}
	return out
}

func (v basaltFormView) blankEntry() basaltEntryView {
	return basaltEntryView{ModelEntry: basalt.ModelEntry{Vision: basalt.VisionOff}, Context: contextK(basaltNewContext)}
}

// basaltEntryRow is what the basalt_entry_row partial gets: the form (for
// its files) and the entry.
type basaltEntryRow struct {
	View  basaltFormView
	Entry basaltEntryView
}

// Row is an entry row of the form.
func (v basaltFormView) Row(e basaltEntryView) basaltEntryRow {
	return basaltEntryRow{View: v, Entry: e}
}

// BlankRow is the row that Add model adds.
func (v basaltFormView) BlankRow() basaltEntryRow { return v.Row(v.blankEntry()) }

// KVFormats are the KV cache formats that the field suggests. A model may
// not have all of them.
func (v basaltFormView) KVFormats() []string {
	return []string{"fp16", "fp8", "int8", "nvfp4", "k8v4", "k8v5"}
}

// basaltSettingsURL is the page on Basalt's settings in its repository, at
// the release of the image, or the newest one when the image's tag is not
// a release.
func basaltSettingsURL(image string) string {
	ref := "main"
	if i := strings.LastIndex(image, ":"); i > strings.LastIndex(image, "/") && basalt.IsVersion(image[i+1:]) {
		ref = "v" + image[i+1:]
	}
	return "https://github.com/jesdga95/basalt/blob/" + ref + "/docs/configuration/index.md"
}

// basaltNewEntry is a new model that loads file, with the tested settings
// when it is a curated pack.
func (s *Server) basaltNewEntry(file string) basalt.ModelEntry {
	for _, f := range s.basaltFilesOnDisk() {
		if c, ok := basalt.FindCurated(f.Path, f.SizeBytes); ok && f.Path == file {
			m := c.Entry
			m.File = file
			return m
		}
	}
	return basalt.ModelEntry{File: file, MaxContext: basaltNewContext, Vision: basalt.VisionOff}
}

// handleBasaltForm is the Add dialog, or with ?id= the Edit dialog. ?file=
// adds one more model to it, which loads that file.
func (s *Server) handleBasaltForm(w http.ResponseWriter, r *http.Request) {
	if !s.basaltAPIReady(w, r) {
		return
	}
	var inst basalt.Instance
	id := r.URL.Query().Get("id")
	if id != "" {
		var err error
		if inst, err = s.basalt.Instance(id); err != nil {
			writeInstanceError(w, r, err)
			return
		}
	}
	if file := r.URL.Query().Get("file"); file != "" {
		inst.Models = append(inst.Models, s.basaltNewEntry(file))
	}
	respondHTML(w)
	s.renderPartial(w, "basalt_form", s.basaltFormData(inst, id))
}

// basaltFromForm reads an instance from the dialog. Each model row sends
// each of its fields once, so the values go by the row's number. contexts
// are the texts of the context fields. The instance has what could be read
// also when there is an error.
func basaltFromForm(r *http.Request) (inst basalt.Instance, contexts []string, err error) {
	if err := r.ParseForm(); err != nil {
		return inst, nil, err
	}
	text := func(s string) string { return strings.TrimSpace(strings.ReplaceAll(s, "\r\n", "\n")) }
	inst = basalt.Instance{
		ID:        text(r.FormValue("id")),
		Image:     text(r.FormValue("image")),
		AutoStart: r.FormValue("auto_start") == "on",
		ExtraJSON: text(r.FormValue("extra_json")),
	}
	// The first problem is the one to show.
	keep := func(e error) {
		if err == nil {
			err = e
		}
	}
	number := func(name, what string) int {
		raw := text(r.FormValue(name))
		if raw == "" {
			return 0
		}
		n, e := strconv.Atoi(raw)
		if e != nil {
			keep(fmt.Errorf("%s %q is not a number", what, raw))
		}
		return n
	}
	if inst.Image == basaltOtherImage {
		if inst.Image = text(r.FormValue("image_other")); inst.Image == "" {
			keep(errors.New("type the name of the other image"))
		}
	}
	if text(r.FormValue("gpu")) == "" {
		keep(errors.New("choose a GPU"))
	}
	inst.GPU = number("gpu", "GPU")
	inst.Port = number("port", "port")
	idle, e := idleStopFromForm(r.FormValue("idle_stop_min"))
	inst.IdleStopMin = idle
	keep(e)

	for i := range r.Form["model_name"] {
		field := func(name string) string {
			if vals := r.Form[name]; i < len(vals) {
				return text(vals[i])
			}
			return ""
		}
		m := basalt.ModelEntry{
			Name: field("model_name"), File: field("model_file"), KV: field("model_kv"),
			Vision: field("model_vision"), ExtraJSON: field("model_json"), Curated: field("model_curated"),
		}
		context := field("model_context_k")
		n, e := parseContextK(context)
		if e != nil {
			keep(fmt.Errorf("model %s: %w", m.Name, e))
		}
		m.MaxContext = n
		inst.Models = append(inst.Models, m)
		contexts = append(contexts, context)
	}
	return inst, contexts, err
}

// saveBasaltFromForm checks the dialog, then saves in the background and
// answers with the progress. A refusal shows the dialog again with it, and
// with all that was typed. old is the stored instance, or the zero value
// for a new one.
func (s *Server) saveBasaltFromForm(w http.ResponseWriter, r *http.Request, old basalt.Instance) {
	inst, contexts, err := basaltFromForm(r)
	if err == nil {
		// The save does this again. Here it refuses at once, without a
		// view of the progress first.
		_, err = s.completeBasalt(inst, old)
	}
	if err != nil {
		v := s.basaltFormData(inst, old.ID)
		v.Error = capitalize(err.Error())
		v.Port, v.IdleStop = r.FormValue("port"), r.FormValue("idle_stop_min")
		for i := range contexts {
			v.Entries[i].Context = contexts[i]
		}
		respondHTML(w)
		s.renderPartial(w, "basalt_form", v)
		return
	}
	s.followBasaltSave(w, &basaltSaveJob{Phase: basaltSaveImage, Asked: inst, OriginalID: old.ID}, old)
}

// handleBasaltSaveStatus answers a save's progress. A failed one shows the
// dialog again, with what was typed and the reason.
func (s *Server) handleBasaltSaveStatus(w http.ResponseWriter, r *http.Request) {
	token := chi.URLParam(r, "token")
	job, ok := s.basaltSaves.get(token)
	if !ok {
		http.Error(w, "This save is no longer known. Open the dialog again.", http.StatusNotFound)
		return
	}
	s.renderBasaltSave(w, token, job)
}

func (s *Server) renderBasaltSave(w http.ResponseWriter, token string, job *basaltSaveJob) {
	job.mu.Lock()
	v := instanceSaveView{Engine: "basalt", Token: token, Phase: job.Phase, Line: job.Line,
		Image: cmp.Or(job.Asked.Image, basalt.DefaultImage), CheckText: "Basalt checks the settings…",
		ID: job.Asked.ID, Message: job.Saved.Message}
	err, notStarted := job.Err, job.Saved.NotStarted
	job.mu.Unlock()
	respondHTML(w)
	switch {
	case err != nil:
		form := s.basaltFormData(job.Asked, job.OriginalID)
		form.Error = capitalize(err.Error())
		w.Header().Set("HX-Trigger", "basaltSaveFailed")
		s.renderPartial(w, "basalt_form", form)
		return
	case v.Phase == basaltSaveDone && notStarted:
		// The dialog stays open, with the reason.
		w.Header().Set("HX-Trigger", "basaltInstancesChanged")
	case v.Phase == basaltSaveDone:
		w.Header().Set("HX-Trigger", "basaltInstancesChanged, basaltFormDone")
	}
	s.renderPartial(w, "basalt_save", v)
}
