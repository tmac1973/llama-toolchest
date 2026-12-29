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

	"github.com/tmac1973/llama-toolchest/internal/basalt"
	"github.com/tmac1973/llama-toolchest/internal/models"
)

// The Server page's Basalt tab (#1010): the instance table, and the add
// and edit dialog with its save progress. The dialog's script is
// web/static/basalt-form.js.

// --- the instance table ---

// basaltSectionView is the Basalt tab's list.
type basaltSectionView struct {
	managedSection
	Rows []basaltRow
}

// basaltRow is one instance in the table.
type basaltRow struct {
	basalt.Instance
	managedRow
	Models []basaltModelRow
	// Memory is what the loaded model uses; nil while none is loaded.
	Memory *basaltMemory
	shared instanceRow
}

// Shared is what the row has in common with the other engines' rows.
func (r basaltRow) Shared() instanceRow { return r.shared }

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
	e := s.basaltEngine
	v := basaltSectionView{managedSection: e.section(ctx)}
	for _, inst := range s.basalt.Instances() {
		shared, listed := e.row(ctx, inst)
		row := basaltRow{Instance: inst, managedRow: shared, shared: shared.instanceRow(basaltInfo, e.kind.View(inst))}
		row.shared.StartTip = "Start Basalt. It uses the whole GPU, so nothing else may hold it. Idle LLMs on it unload."
		row.shared.StartingTip = "Getting the image and starting Basalt. The first pull of an image can take several minutes."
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
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, s.basaltEngine.baseURLOf(inst)+"/metrics?model="+url.QueryEscape(model), nil)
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

// --- the dialog ---

// basaltFormView feeds the basalt_form partial.
type basaltFormView struct {
	managedForm
	Inst    basalt.Instance
	Files   []basaltFileChoice
	Entries []basaltEntryView
	// SettingsURL is Basalt's page on its settings, for the version of the
	// instance's image.
	SettingsURL string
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
	inst.Image = cmp.Or(inst.Image, basalt.DefaultImage)
	v := basaltFormView{managedForm: s.basaltEngine.form(inst, originalID), Inst: inst, SettingsURL: basaltSettingsURL(inst.Image)}
	v.Inst.APIKey = ""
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
	if inst.Image == managedOtherImage {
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
		_, err = s.basaltEngine.complete(inst, old)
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
	s.basaltEngine.followSave(w, &managedSave[basalt.Instance]{Phase: managedSaveImage, Asked: inst, OriginalID: old.ID}, old)
}
