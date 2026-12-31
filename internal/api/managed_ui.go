package api

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strconv"
	"strings"

	"github.com/tmac1973/llama-toolchest/internal/endpoints"
	"github.com/tmac1973/llama-toolchest/internal/process"
)

// What the pages and the JSON API of the managed engines share. The
// templates are each engine's own: "<kind>_section", "<kind>_form" and
// "<kind>_save".

// managedLastLogLines is how much of the log a failed instance shows with
// its status.
const managedLastLogLines = 20

// --- the JSON API ---

// managedJSON is what the API shows of an instance beside its settings.
type managedJSON struct {
	Status process.Status `json:"status"`
	// LastLog is the end of a failed instance's log, which usually has the
	// reason.
	LastLog []string `json:"last_log,omitempty"`
	// Message says how a save was applied; only an add and an edit set it.
	Message string `json:"message,omitempty"`
}

// json is an instance as the API shows it.
func (e *managedEngine[I]) json(inst I, message string) any {
	id := e.kind.View(inst).ID
	v := managedJSON{Status: e.status(id), Message: message}
	if v.Status.State == process.StateFailed {
		lines := e.procs.RecentLogs(id)
		v.LastLog = lines[max(0, len(lines)-managedLastLogLines):]
	}
	return e.kind.JSON(inst, v)
}

// handleList lists the instances with their status.
func (e *managedEngine[I]) handleList(w http.ResponseWriter, r *http.Request) {
	if !e.apiReady(w, r) {
		return
	}
	out := []any{}
	for _, inst := range e.instances() {
		out = append(out, e.json(inst, ""))
	}
	respondJSON(w, out)
}

// --- the instance table ---

// managedSection is the part of an engine's tab above its rows.
type managedSection struct {
	// Problem says why instances cannot run here: no container engine, or
	// one that does not do what the engine needs.
	Problem string
	// ReadOnly says why the store is not saved; changes are refused then,
	// and the instances it read are still shown and run.
	ReadOnly string
}

func (e *managedEngine[I]) section(ctx context.Context) managedSection {
	v := managedSection{ReadOnly: e.readOnlyReason()}
	if _, err := e.placement(ctx); err != nil {
		v.Problem = err.Error()
	}
	return v
}

// managedRow is what the rows of the engines' instances share.
type managedRow struct {
	// GPUName is the name of the instance's GPU, or of each one.
	GPUName string
	// ImageLabel is the version of the engine's usual image, else its tag,
	// or the whole name of another image. PrevLabel is that of the image
	// before, "" when there is none.
	ImageLabel, PrevLabel string
	// Update is a newer version of the usual image, "" when there is none.
	Update string
	Status process.Status
	// Wakes is set while the instance is stopped and a request would start
	// it (idle stop on, not stopped with the Stop button).
	Wakes bool
	// NoAnswer is set when the instance runs and its server does not
	// answer.
	NoAnswer bool
}

// Active reports whether the instance is starting or running.
func (r managedRow) Active() bool { return activeState(r.Status) }

// row is the shared part of an instance's row, and the models that its
// server lists while it runs.
func (e *managedEngine[I]) row(ctx context.Context, inst I) (row managedRow, listed map[string]endpoints.RemoteModel) {
	v, releases := e.kind.View(inst), e.kind.Releases(inst)
	var names []string
	for _, g := range e.s.gpuReadings() {
		if slices.Contains(v.GPUs, g.Index) {
			names = append(names, g.Name)
		}
	}
	label := func(image string) string {
		if tag := releases.ImageVersion(image); tag != "" {
			return releases.Number(tag)
		}
		return strings.TrimPrefix(image, releases.Repo+":")
	}
	row = managedRow{GPUName: strings.Join(names, ", "), Status: e.status(v.ID), ImageLabel: label(v.Image), PrevLabel: label(v.PrevImage)}
	if releases.ImageVersion(v.Image) != "" {
		versions, _ := e.versions(releases, 0)
		row.Update = releases.Number(releases.NewerVersion(v.Image, versions))
	}
	row.Wakes = !row.Active() && e.s.wakeable(managedWhole(e, v))
	if row.Status.State == process.StateRunning {
		var answers bool
		listed, answers = e.listed(ctx, inst)
		row.NoAnswer = !answers
	}
	return row, listed
}

// listed is what a running instance says of its models. ok is false when it
// does not answer.
func (e *managedEngine[I]) listed(ctx context.Context, inst I) (models map[string]endpoints.RemoteModel, ok bool) {
	st := e.s.endpointProber.Status(ctx, e.probed(inst))
	return st.Models, st.Reachable()
}

// instanceRow is what a row has in common with those of the Radiance and
// fork tables. The engine adds its tooltips.
func (r managedRow) instanceRow(info managedInfo, v managedView) instanceRow {
	return instanceRow{Engine: info.kind(), Kind: info.Name, ID: v.ID,
		URL: "/api/" + info.kind() + "/instances/" + v.ID, Target: "#" + info.kind() + "-instances",
		AutoStart: v.AutoStart, Locked: v.Locked, IdleStopMin: v.IdleStopMin,
		Status: r.Status, Wakes: r.Wakes, WakeHold: info.WakeHold, OneGPU: len(v.GPUs) == 1, OneModel: true,
	}
}

// handleInstances lists the instances with their status; for htmx, the
// engine's tab on the Server page. shown reports whether the page has that
// tab.
func (e *managedEngine[I]) handleInstances(shown func() bool) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		switch {
		case !e.forPage(r):
			e.handleList(w, r)
		case shown():
			e.renderSection(w, r)
		default:
			respondHTML(w)
		}
	}
}

func (e *managedEngine[I]) renderSection(w http.ResponseWriter, r *http.Request) {
	respondHTML(w)
	e.s.renderPartial(w, e.kind.kind()+"_section", e.kind.Section(r.Context()))
}

// changed answers an htmx change with the section, and tells the page that
// something changed.
func (e *managedEngine[I]) changed(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("HX-Trigger", e.kind.kind()+"InstancesChanged")
	e.renderSection(w, r)
}

// --- the dialog ---

// managedForm is what the engines' dialogs share.
type managedForm struct {
	Editing    bool
	OriginalID string
	// Active is set while the instance runs: the dialog then asks before
	// it saves.
	Active bool
	// Port and IdleStop are the texts of the number fields.
	Port, IdleStop string
	GPUs           []managedGPUChoice
	// Error is a refusal or a failed check, shown at the top, one problem
	// per line.
	Error string
	// HostInstall shows the Port field: on a host install each instance
	// has its own port, from PortStart to PortEnd. It is not set when the
	// instances need none (managedKind.Direct).
	HostInstall        bool
	PortStart, PortEnd int
	// Images are the versions of the engine's usual image. OtherImage is
	// any other image the instance has, and ImagesErr says why the
	// published versions are not in the list.
	Images     []managedImageChoice
	OtherImage string
	ImagesErr  string
}

// managedImageChoice is one version of the image select. Default marks the
// one of a new instance, which this toolchest was tested with.
type managedImageChoice struct {
	Image, Version   string
	Checked, Default bool
}

// managedOtherImage is the value of the image select that stands for the
// name in the field beside it.
const managedOtherImage = "other"

// managedGPUChoice is one GPU of the dialog. Holds names what holds it now;
// Idle names the idle router models that a start unloads.
type managedGPUChoice struct {
	Index       int
	Name        string
	Checked     bool
	Holds, Idle string
	// Gone marks a GPU of an instance that this host does not have, or
	// that cannot run the engine.
	Gone bool
}

// form is the shared part of the dialog for inst, which has an image.
// originalID is the name of the stored instance, "" for a new one.
func (e *managedEngine[I]) form(inst I, originalID string) managedForm {
	v := e.kind.View(inst)
	f := managedForm{
		Editing: originalID != "", OriginalID: originalID, Active: originalID != "" && e.active(originalID),
		Port: portText(v.Port), GPUs: e.gpuChoices(v.GPUs, originalID),
	}
	var err error
	if f.Images, err = e.imageChoices(inst); err != nil {
		f.ImagesErr = err.Error()
	}
	if e.kind.Releases(inst).ImageVersion(v.Image) == "" {
		f.OtherImage = v.Image
	}
	if v.IdleStopMin != 0 {
		f.IdleStop = strconv.Itoa(v.IdleStopMin)
	}
	if !e.s.inContainer() && !e.direct() {
		cfg := e.s.cfgCopy()
		start, count := cfg.GenPorts(false)
		f.HostInstall, f.PortStart, f.PortEnd = true, start, start+count-1
	}
	return f
}

// imageChoices lists the published versions, and also the default one and
// the instance's own, which are known when the list cannot be read.
func (e *managedEngine[I]) imageChoices(inst I) ([]managedImageChoice, error) {
	releases, image, byDefault := e.kind.Releases(inst), e.kind.View(inst).Image, e.kind.DefaultImage(inst)
	versions, err := e.versions(releases, managedTagsWait)
	var out []managedImageChoice
	for _, version := range releases.Versions(append(versions, releases.ImageVersion(byDefault), releases.ImageVersion(image))) {
		ref := releases.Image(version)
		out = append(out, managedImageChoice{Image: ref, Version: releases.Number(version), Checked: ref == image, Default: ref == byDefault})
	}
	return out, err
}

// gpuChoices lists the GPUs that can run the engine, with what holds each
// one now. A GPU in use can be chosen, since an instance only needs it at a
// start. chosen are the instance's GPUs and skipID its name.
func (e *managedEngine[I]) gpuChoices(chosen []int, skipID string) []managedGPUChoice {
	var out []managedGPUChoice
	for _, g := range e.s.gpuReadings() {
		if e.kind.CheckGPU(g) != nil {
			continue
		}
		c := managedGPUChoice{Index: g.Index, Name: g.Name, Checked: slices.Contains(chosen, g.Index),
			Holds: strings.Join(e.s.gpuHolders(g.Index, e.key(skipID), true), ", ")}
		if c.Holds == "" {
			c.Idle = strings.Join(e.s.idleModelNames(g.Index), ", ")
		}
		out = append(out, c)
	}
	if skipID == "" {
		return out
	}
	for _, gpu := range chosen {
		if !slices.ContainsFunc(out, func(c managedGPUChoice) bool { return c.Index == gpu }) {
			out = append(out, managedGPUChoice{Index: gpu, Checked: true, Gone: true})
		}
	}
	return out
}

// formReader reads the fields that the engines' dialogs share. err is the
// first problem, the one to show; the fields have what could be read also
// when there is one.
type formReader struct {
	r   *http.Request
	err error
}

func newFormReader(r *http.Request) *formReader { return &formReader{r: r, err: r.ParseForm()} }

// keep records a problem.
func (f *formReader) keep(err error) {
	if f.err == nil {
		f.err = err
	}
}

func formText(s string) string { return strings.TrimSpace(strings.ReplaceAll(s, "\r\n", "\n")) }

func (f *formReader) text(name string) string { return formText(f.r.FormValue(name)) }

func (f *formReader) on(name string) bool { return f.r.FormValue(name) == "on" }

// number reads a whole number, 0 for an empty field. what names the field
// in the message.
func (f *formReader) number(name, what string) int {
	raw := f.text(name)
	if raw == "" {
		return 0
	}
	n, err := strconv.Atoi(raw)
	if err != nil {
		f.keep(fmt.Errorf("%s %q is not a number", what, raw))
	}
	return n
}

func (f *formReader) gpu() int {
	if f.text("gpu") == "" {
		f.keep(errors.New("choose a GPU"))
	}
	return f.number("gpu", "GPU")
}

// gpus reads the check boxes of a dialog whose instances can have several
// GPUs.
func (f *formReader) gpus() (gpus []int) {
	for _, raw := range f.r.Form["gpu"] {
		gpu, err := strconv.Atoi(formText(raw))
		if err != nil {
			f.keep(fmt.Errorf("GPU %q is not a number", raw))
			continue
		}
		gpus = append(gpus, gpu)
	}
	if len(gpus) == 0 {
		f.keep(errors.New("choose a GPU"))
	}
	return gpus
}

// image is the chosen image, or the one that the user typed.
func (f *formReader) image() string {
	image := f.text("image")
	if image == managedOtherImage {
		if image = f.text("image_other"); image == "" {
			f.keep(errors.New("type the name of the other image"))
		}
	}
	return image
}

func (f *formReader) idleStop() int {
	min, err := idleStopFromForm(f.r.FormValue("idle_stop_min"))
	f.keep(err)
	return min
}

// refused puts a problem in the dialog, and the number fields as the user
// typed them.
func (v *managedForm) refused(r *http.Request, err error) {
	v.Error = capitalize(err.Error())
	v.Port, v.IdleStop = r.FormValue("port"), r.FormValue("idle_stop_min")
}

// renderSave shows the progress of a save. A failed one shows the dialog
// again, with what was typed and the reason.
func (e *managedEngine[I]) renderSave(w http.ResponseWriter, token string, job *managedSave[I]) {
	job.mu.Lock()
	asked := e.kind.View(job.Asked)
	v := instanceSaveView{Engine: e.kind.kind(), Token: token, Phase: job.Phase, Line: job.Line, Output: slices.Clone(job.Output),
		Image: asked.Image, CheckText: e.kind.CheckText, PrepareText: e.kind.PrepareText, Note: job.Note, ID: asked.ID, Message: job.Saved.Message}
	if v.Image == "" {
		v.Image = e.kind.DefaultImage(job.Asked)
	}
	err, stay := job.Err, job.Saved.Stay
	job.mu.Unlock()
	respondHTML(w)
	changed := e.kind.kind() + "InstancesChanged"
	switch {
	case err != nil:
		w.Header().Set("HX-Trigger", e.kind.kind()+"SaveFailed")
		e.s.renderPartial(w, e.kind.kind()+"_form", e.kind.Form(job.Asked, job.OriginalID, capitalize(err.Error()), v.Output))
		return
	case v.Phase == managedSaveDone && stay:
		// The dialog stays open, with the message.
		w.Header().Set("HX-Trigger", changed)
	case v.Phase == managedSaveDone:
		w.Header().Set("HX-Trigger", changed+", "+e.kind.kind()+"FormDone")
	}
	e.s.renderPartial(w, e.kind.kind()+"_save", v)
}

// --- the Settings page ---

// managedCard is an engine's card on the Settings page. It shows on a host
// that can run the engine, and also where the switch is on without such a
// GPU: the switch changes who decides what to unload, so the user must be
// able to turn it off.
type managedCard struct {
	Show, Enabled bool
	// Note is what keeps the engine from running here, or "".
	Note string
}

// managedCardFor is the card of an engine for the switch's saved state.
func (s *Server) managedCardFor(enabled, supported bool, noGPU, noEngine string) managedCard {
	c := managedCard{Show: supported || enabled, Enabled: enabled}
	switch {
	case !supported:
		c.Note = noGPU
	case s.engine == nil:
		c.Note = noEngine
	}
	return c
}
